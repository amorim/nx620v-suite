package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	ooklaVersion      = "1.2.0"
	ooklaTgzURL       = "https://install.speedtest.net/app/cli/ookla-speedtest-1.2.0-linux-aarch64.tgz"
	ooklaTgzSHA256    = "3953d231da3783e2bf8904b6dd72767c5c6e533e163d3742fd0437affa431bd3"
	ooklaBinSHA256    = "d99fa13293f658b53eaa79fe81f4b210db39fdfc1e9698f33da3f234a6008df7"
	ooklaBinMD5       = "8ca30d165d5119f0c9fc38f4de484e81"
	ooklaMaxTgzBytes  = 8 * 1024 * 1024
	ooklaServersURL   = "https://gist.githubusercontent.com/stas-sl/eecfbf3ba2497d1171dcb28cc0fb73ee/raw/242ea6054340e0019fab135cd5e4d5ec6120c37a/speedtest-servers.csv"
	ooklaCacertURL    = "https://curl.se/ca/cacert.pem"
	remoteOoklaDir    = "/data/nx620v"
	remoteOoklaBin    = "/data/nx620v/speedtest"
	remoteOoklaCA     = "/data/nx620v/cacert.pem"
	remoteOoklaCSV    = "/data/nx620v/speedtest-servers.csv"
	remoteSpeeddBin   = "/var/tmp/nx_speedd"
	remoteSpeeddPort  = 5201
)

var (
	reStIface  = regexp.MustCompile(`^[a-zA-Z0-9_.-]{2,24}$`)
	reGovSafe  = regexp.MustCompile(`^[a-zA-Z0-9_-]{2,32}$`)
	reMAC17    = regexp.MustCompile(`^[0-9a-fA-F:]{17}$`)
	lanDLChunk = func() []byte {
		b := make([]byte, 256*1024)
		_, _ = rand.Read(b)
		return b
	}()
)

type ooklaServer struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Location string `json:"location"`
	Country  string `json:"country"`
	CC       string `json:"cc,omitempty"`
	Host     string `json:"host,omitempty"`
	Source   string `json:"source"`
	key      string
}

type Speedtest struct {
	db     *DataDB
	st     *Store
	modem  *Modem
	fan    *Fan
	wg     *WireGuard
	sh     Runner
	getTel func() M

	ooklaDir string
	ooklaBin string
	ooklaCA  string
	csvPath  string

	catMu      sync.Mutex
	nearby     []ooklaServer
	nearbyIface string
	nearbyTS   time.Time
	csvRows    []ooklaServer
	csvLoaded  bool

	mu      sync.Mutex
	active  M
	cancelF context.CancelFunc
	subs    map[chan M]bool
}

func NewSpeedtest(db *DataDB, st *Store, m *Modem, fan *Fan, getTel func() M) *Speedtest {
	return &Speedtest{
		db: db, st: st, modem: m, fan: fan, sh: m.sh, getTel: getTel,
		ooklaDir: remoteOoklaDir, ooklaBin: remoteOoklaBin, ooklaCA: remoteOoklaCA, csvPath: remoteOoklaCSV,
		subs: map[chan M]bool{},
	}
}

func foldASCII(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch r {
		case 'á', 'à', 'â', 'ã', 'ä':
			b.WriteByte('a')
		case 'é', 'è', 'ê', 'ë':
			b.WriteByte('e')
		case 'í', 'ì', 'î', 'ï':
			b.WriteByte('i')
		case 'ó', 'ò', 'ô', 'õ', 'ö':
			b.WriteByte('o')
		case 'ú', 'ù', 'û', 'ü':
			b.WriteByte('u')
		case 'ç':
			b.WriteByte('c')
		case 'ñ':
			b.WriteByte('n')
		default:
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '.' || r == '-' || r == '_' {
				b.WriteRune(r)
			} else {
				b.WriteByte(' ')
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func (sp *Speedtest) IsRunning() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.active != nil && str(sp.active["status"]) == "running"
}

func (sp *Speedtest) ActiveState() any {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.active == nil {
		return nil
	}
	return clone(sp.active)
}

func (sp *Speedtest) Subscribe() chan M {
	ch := make(chan M, 128)
	sp.mu.Lock()
	sp.subs[ch] = true
	var snap M
	if sp.active != nil {
		snap = clone(sp.active)
	}
	sp.mu.Unlock()
	if snap != nil {
		select {
		case ch <- M{"type": "snapshot", "state": snap}:
		default:
		}
	}
	return ch
}

func (sp *Speedtest) Unsubscribe(ch chan M) {
	sp.mu.Lock()
	delete(sp.subs, ch)
	sp.mu.Unlock()
}

func (sp *Speedtest) publish(ev M) {
	sp.mu.Lock()
	if sp.active != nil {
		evType := str(ev["type"])
		switch evType {
		case "phase":
			if ph := str(ev["phase"]); ph != "" {
				sp.active["phase"] = ph
			}
			if ifc := str(ev["iface"]); ifc != "" {
				meta, _ := sp.active["meta"].(M)
				if meta == nil {
					meta = M{}
					sp.active["meta"] = meta
				}
				meta["iface"] = ifc
			}
		case "start":
			sp.active["phase"] = "ping"
			meta, _ := sp.active["meta"].(M)
			if meta == nil {
				meta = M{}
				sp.active["meta"] = meta
			}
			meta["isp"] = str(ev["isp"])
			meta["iface"] = str(ev["interface"])
			meta["server"] = ev["server"]
		case "ping":
			sp.active["phase"] = "ping"
			sp.active["ping"] = M{"latency_ms": ev["latency_ms"], "jitter_ms": ev["jitter_ms"], "progress": ev["progress"]}
		case "download":
			sp.active["phase"] = "download"
			curve, _ := sp.active["dl_curve"].([]M)
			sp.active["dl_curve"] = append(curve, M{
				"mbps": ev["mbps"], "instant_mbps": ev["instant_mbps"], "elapsed_ms": ev["elapsed_ms"],
				"progress": ev["progress"], "latency_iqm": ev["latency_iqm"],
			})
		case "upload":
			sp.active["phase"] = "upload"
			curve, _ := sp.active["ul_curve"].([]M)
			sp.active["ul_curve"] = append(curve, M{
				"mbps": ev["mbps"], "instant_mbps": ev["instant_mbps"], "elapsed_ms": ev["elapsed_ms"],
				"progress": ev["progress"], "latency_iqm": ev["latency_iqm"],
			})
		case "rf_sample":
			if s, ok := ev["sample"].(M); ok {
				tl, _ := sp.active["rf_timeline"].([]M)
				sp.active["rf_timeline"] = append(tl, s)
			}
			if ev["rank_distribution"] != nil {
				sp.active["rank_distribution"] = ev["rank_distribution"]
			}
			if ev["dl_mod_distribution"] != nil {
				sp.active["dl_mod_distribution"] = ev["dl_mod_distribution"]
			}
			if ev["ul_mod_distribution"] != nil {
				sp.active["ul_mod_distribution"] = ev["ul_mod_distribution"]
			}
		}
	}
	subs := make([]chan M, 0, len(sp.subs))
	for ch := range sp.subs {
		subs = append(subs, ch)
	}
	sp.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

// --- Status, Install, Remove ---

func (sp *Speedtest) detectWANInterface() string {
	raw, err := sp.sh.Run(`for f in /sys/class/net/ccmni*; do [ -d "$f" ] || continue; n="${f##*/}"; if ip -4 addr show dev "$n" 2>/dev/null | grep -q "inet "; then echo "$n"; exit 0; fi; done; for f in /sys/class/net/ccmni*; do [ -d "$f" ] || continue; n="${f##*/}"; if ip -6 addr show dev "$n" 2>/dev/null | grep -q "inet6 .* scope global"; then echo "$n"; exit 0; fi; done; ip -4 route 2>/dev/null | awk '/^default/{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}'; ip -6 route 2>/dev/null | awk '/^default/{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}'`, 5*time.Second)
	if err != nil {
		return ""
	}
	for _, ln := range lines(raw) {
		s := strings.TrimSpace(ln)
		if reStIface.MatchString(s) {
			return s
		}
	}
	return ""
}

func (sp *Speedtest) dataFreeMB() any {
	raw, err := sp.sh.Run("df -Pk /data 2>/dev/null | awk 'NR==2 {print $4}'", 5*time.Second)
	if err != nil {
		return nil
	}
	s := strings.TrimSpace(raw)
	if isDigits(s) {
		return roundN(float64(atoi(s))/1024.0, 1)
	}
	return nil
}

func (sp *Speedtest) DetectLANClient(clientIP string) M {
	ip := strings.TrimSpace(clientIP)
	if h, _, err := net.SplitHostPort(ip); err == nil {
		ip = h
	}
	if sp.wg != nil && sp.wg.ContainsIP(ip) {
		return M{"iface": wgIfaceName, "kind": "wireguard", "label": "WireGuard (wg0)", "client_ip": ip, "client_mac": "", "detected": true}
	}
	raw, err := sp.sh.Run(`echo "__ARP__"; cat /proc/net/arp 2>/dev/null; echo "__BRSHOW__"; brctl show 2>/dev/null; echo "__MACS__"; brctl showmacs br0 2>/dev/null; echo "__IFUP__"; for nm in rai0 ra0 eth0 eth1; do [ -d "/sys/class/net/$nm" ] && echo "$nm:$(cat /sys/class/net/$nm/flags 2>/dev/null):$(cat /sys/class/net/$nm/address 2>/dev/null)"; done`, 6*time.Second)
	if err != nil {
		return M{"iface": "rai0", "kind": "wifi_5g", "label": "Wi-Fi 5 GHz (rai0)", "client_ip": ip, "client_mac": "", "detected": false}
	}
	sec := func(tag string) string {
		start := "__" + tag + "__"
		i := strings.Index(raw, start)
		if i < 0 {
			return ""
		}
		rest := raw[i+len(start):]
		if j := strings.Index(rest, "\n__"); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	pcMAC := ""
	for _, ln := range lines(sec("ARP")) {
		p := strings.Fields(ln)
		if len(p) >= 4 && p[0] == ip && reMAC17.MatchString(p[3]) {
			pcMAC = strings.ToLower(p[3])
			break
		}
	}
	var brIfaces []string
	inBr0 := false
	for _, ln := range lines(sec("BRSHOW")) {
		if strings.HasPrefix(ln, "br0") {
			inBr0 = true
			p := strings.Fields(ln)
			if len(p) >= 4 {
				brIfaces = append(brIfaces, p[3])
			}
		} else if inBr0 {
			if ln != "" && ln[0] != ' ' && ln[0] != '\t' {
				break
			}
			if tok := strings.TrimSpace(ln); tok != "" {
				brIfaces = append(brIfaces, tok)
			}
		}
	}
	clientPort := -1
	portLocalMAC := map[int]string{}
	for _, ln := range lines(sec("MACS")) {
		p := strings.Fields(ln)
		if len(p) >= 3 && isDigits(p[0]) {
			pno := atoi(p[0])
			mac := strings.ToLower(p[1])
			if strings.EqualFold(p[2], "yes") {
				if _, ok := portLocalMAC[pno]; !ok {
					portLocalMAC[pno] = mac
				}
			} else if pcMAC != "" && mac == pcMAC {
				clientPort = pno
			}
		}
	}
	ifMACs := map[string]string{}
	ifUp := map[string]bool{}
	for _, ln := range lines(sec("IFUP")) {
		p := strings.SplitN(strings.TrimSpace(ln), ":", 3)
		if len(p) == 3 {
			ifMACs[p[0]] = strings.ToLower(p[2])
			if v, err := strconv.ParseInt(p[1], 0, 64); err == nil {
				ifUp[p[0]] = (v & 1) != 0
			}
		}
	}
	resolved := ""
	if clientPort >= 0 {
		if lmac := portLocalMAC[clientPort]; lmac != "" {
			for _, nm := range []string{"rai0", "ra0", "eth0", "eth1"} {
				if ifMACs[nm] == lmac && ifUp[nm] {
					resolved = nm
					break
				}
			}
		}
		if resolved == "" && clientPort >= 1 && clientPort <= len(brIfaces) {
			resolved = brIfaces[clientPort-1]
		}
	}
	if resolved == "" {
		if ifUp["rai0"] {
			resolved = "rai0"
		} else if ifUp["ra0"] {
			resolved = "ra0"
		} else {
			resolved = "eth0"
		}
	}
	switch {
	case strings.HasPrefix(resolved, "rai"):
		return M{"iface": "rai0", "kind": "wifi_5g", "label": "Wi-Fi 5 GHz (rai0)", "client_ip": ip, "client_mac": pcMAC, "detected": clientPort >= 0}
	case strings.HasPrefix(resolved, "ra"):
		return M{"iface": "ra0", "kind": "wifi_2g", "label": "Wi-Fi 2.4 GHz (ra0)", "client_ip": ip, "client_mac": pcMAC, "detected": clientPort >= 0}
	default:
		eth := "eth0"
		if strings.HasPrefix(resolved, "eth1") {
			eth = "eth1"
		}
		return M{"iface": eth, "kind": "ethernet", "label": fmt.Sprintf("Ethernet (%s)", eth), "client_ip": ip, "client_mac": pcMAC, "detected": clientPort >= 0}
	}
}

func (sp *Speedtest) Status(clientIP string) M {
	binOK := false
	if fi, err := os.Stat(sp.ooklaBin); err == nil && fi.Mode().IsRegular() && fi.Size() > 100000 {
		if _, m5, err := fileSHA256AndMD5(sp.ooklaBin); err == nil && strings.EqualFold(m5, ooklaBinMD5) {
			binOK = true
		}
	}
	caOK := false
	if fi, err := os.Stat(sp.ooklaCA); err == nil && fi.Size() > 10000 {
		caOK = true
	}
	var lastSrv any
	if rawSrv := sp.st.S("speedtest_last_server_json"); rawSrv != "" {
		var parsed M
		if json.Unmarshal([]byte(rawSrv), &parsed) == nil && parsed["id"] != nil {
			lastSrv = parsed
		}
	}
	return M{
		"version":           ooklaVersion,
		"installed":         binOK && caOK,
		"binary_ok":         binOK,
		"ca_ok":             caOK,
		"remote_path":       sp.ooklaBin,
		"ca_path":           sp.ooklaCA,
		"eula_accepted":     sp.st.S("ookla_eula_accepted") == "1",
		"local_cached":      binOK,
		"data_free_mb":      sp.dataFreeMB(),
		"wan_iface":         sp.detectWANInterface(),
		"router_reachable":  true,
		"csv_catalog_count": len(sp.cachedCSV()),
		"last_server":       lastSrv,
		"detected_lan":      sp.DetectLANClient(clientIP),
		"lan_mode":          "browser",
		"running":           sp.IsRunning(),
		"active":            sp.ActiveState(),
	}
}

func (sp *Speedtest) InstallOokla(force bool) (M, error) {
	t0 := time.Now()
	if !force {
		cur := sp.Status("")
		if boolean(cur["installed"]) {
			cur["elapsed_sec"] = roundN(time.Since(t0).Seconds(), 2)
			cur["already_installed"] = true
			return cur, nil
		}
	}
	if err := os.MkdirAll(sp.ooklaDir, 0o755); err != nil {
		return nil, err
	}
	cli := &http.Client{Timeout: 90 * time.Second}

	// 1. Download official Ookla aarch64 tarball and verify SHA-256
	resp, err := cli.Get(ooklaTgzURL)
	if err != nil {
		return nil, fmt.Errorf("falha ao baixar Ookla CLI: %w", err)
	}
	tgz, err := io.ReadAll(io.LimitReader(resp.Body, ooklaMaxTgzBytes+1))
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || len(tgz) > ooklaMaxTgzBytes {
		return nil, fmt.Errorf("download Ookla inválido (HTTP %d, %d bytes)", resp.StatusCode, len(tgz))
	}
	tgzHash := sha256.Sum256(tgz)
	if !strings.EqualFold(hex.EncodeToString(tgzHash[:]), ooklaTgzSHA256) {
		return nil, errors.New("SHA-256 do pacote Ookla baixado não confere")
	}

	// 2. Extract `speedtest` binary and verify SHA-256 + MD5
	gz, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var binBytes []byte
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == "speedtest" && hdr.Typeflag == tar.TypeReg {
			binBytes, err = io.ReadAll(io.LimitReader(tr, 12*1024*1024))
			if err != nil {
				return nil, err
			}
			break
		}
	}
	if len(binBytes) == 0 {
		return nil, errors.New("binário speedtest não encontrado no pacote Ookla")
	}
	bSHA := sha256.Sum256(binBytes)
	bMD5 := md5.Sum(binBytes)
	if !strings.EqualFold(hex.EncodeToString(bSHA[:]), ooklaBinSHA256) || !strings.EqualFold(hex.EncodeToString(bMD5[:]), ooklaBinMD5) {
		return nil, errors.New("checksum do binário speedtest extraído não confere")
	}
	_, _ = sp.sh.Run("killall speedtest 2>/dev/null || true", 5*time.Second)
	if err := writeAtomic(sp.ooklaBin, binBytes, 0o755); err != nil {
		return nil, err
	}

	// 3. Download CA bundle (cacert.pem) if missing or forced
	if force || !exists(sp.ooklaCA) {
		caResp, err := cli.Get(ooklaCacertURL)
		if err != nil {
			return nil, fmt.Errorf("falha ao baixar cacert.pem: %w", err)
		}
		caBytes, err := io.ReadAll(io.LimitReader(caResp.Body, 2*1024*1024))
		caResp.Body.Close()
		if err != nil || caResp.StatusCode != 200 || !bytes.Contains(caBytes, []byte("BEGIN CERTIFICATE")) {
			return nil, fmt.Errorf("cacert.pem inválido (HTTP %d)", caResp.StatusCode)
		}
		if err := writeAtomic(sp.ooklaCA, caBytes, 0o644); err != nil {
			return nil, err
		}
	}
	st := sp.Status("")
	st["elapsed_sec"] = roundN(time.Since(t0).Seconds(), 2)
	st["already_installed"] = false
	return st, nil
}

func (sp *Speedtest) RemoveOokla() M {
	_, _ = sp.sh.Run("killall speedtest 2>/dev/null || true", 5*time.Second)
	_ = os.Remove(sp.ooklaBin)
	_ = os.Remove(sp.ooklaCA)
	_ = os.RemoveAll(filepath.Join(sp.ooklaDir, ".config"))
	return sp.Status("")
}

// --- Server Catalog (Nearby + CSV) ---

func (sp *Speedtest) loadCSVLocked() {
	f, err := os.Open(sp.csvPath)
	if err != nil {
		return
	}
	defer f.Close()
	r := csv.NewReader(f)
	hdr, err := r.Read()
	if err != nil {
		return
	}
	col := map[string]int{}
	for i, h := range hdr {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	get := func(row []string, name string) string {
		if idx, ok := col[name]; ok && idx < len(row) {
			return strings.TrimSpace(row[idx])
		}
		return ""
	}
	var rows []ooklaServer
	for {
		rec, err := r.Read()
		if err != nil {
			break
		}
		sidStr := get(rec, "id")
		if !isDigits(sidStr) {
			continue
		}
		sid := atoi(sidStr)
		sponsor := get(rec, "sponsor")
		loc := get(rec, "name")
		country := get(rec, "country")
		cc := strings.ToUpper(get(rec, "cc"))
		host := get(rec, "host")
		name := sponsor
		if name == "" {
			name = loc
		}
		rows = append(rows, ooklaServer{
			ID: sid, Name: name, Location: loc, Country: country, CC: cc, Host: host, Source: "catalog",
			key: foldASCII(fmt.Sprintf("%d %s %s %s %s %s", sid, sponsor, loc, country, cc, host)),
		})
	}
	sp.csvRows = rows
	sp.csvLoaded = true
}

func (sp *Speedtest) cachedCSV() []ooklaServer {
	sp.catMu.Lock()
	defer sp.catMu.Unlock()
	if !sp.csvLoaded {
		sp.loadCSVLocked()
	}
	return sp.csvRows
}

func (sp *Speedtest) SyncServersCSV(force bool) (M, error) {
	sp.catMu.Lock()
	defer sp.catMu.Unlock()
	need := force
	if fi, err := os.Stat(sp.csvPath); err != nil {
		need = true
	} else if time.Since(fi.ModTime()) > 7*24*time.Hour {
		need = true
	}
	if need {
		_ = os.MkdirAll(filepath.Dir(sp.csvPath), 0o755)
		req, _ := http.NewRequest("GET", ooklaServersURL, nil)
		req.Header.Set("User-Agent", "nx620v-suite/3.0")
		resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 12*1024*1024))
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 {
			return nil, fmt.Errorf("HTTP %d ao baixar catálogo CSV", resp.StatusCode)
		}
		if err := writeAtomic(sp.csvPath, raw, 0o644); err != nil {
			return nil, err
		}
		sp.csvLoaded = false
	}
	sp.loadCSVLocked()
	return M{"count": len(sp.csvRows), "synced": need}, nil
}

func (sp *Speedtest) listNearby(refresh bool, iface string) ([]ooklaServer, error) {
	cleanIf := strings.TrimSpace(iface)
	sp.catMu.Lock()
	if !refresh && len(sp.nearby) > 0 && sp.nearbyIface == cleanIf && time.Since(sp.nearbyTS) < 120*time.Second {
		out := append([]ooklaServer{}, sp.nearby...)
		sp.catMu.Unlock()
		return out, nil
	}
	sp.catMu.Unlock()

	if !exists(sp.ooklaBin) {
		return nil, errors.New("Ookla CLI não instalado")
	}
	args := []string{"--accept-license", "--accept-gdpr", "--ca-certificate=" + sp.ooklaCA, "--servers", "--format=json"}
	if cleanIf != "" && reStIface.MatchString(cleanIf) {
		args = append(args, "--interface="+cleanIf)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sp.ooklaBin, args...)
	cmd.Env = append(os.Environ(), "HOME="+sp.ooklaDir)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return nil, err
	}
	var parsed []ooklaServer
	for _, ln := range lines(string(out)) {
		s := strings.TrimSpace(ln)
		if strings.HasPrefix(s, "{") && strings.Contains(s, `"serverList"`) {
			var obj struct {
				Servers []struct {
					ID       int    `json:"id"`
					Name     string `json:"name"`
					Location string `json:"location"`
					Country  string `json:"country"`
					Host     string `json:"host"`
				} `json:"servers"`
			}
			if json.Unmarshal([]byte(s), &obj) == nil {
				for _, srv := range obj.Servers {
					if srv.ID <= 0 {
						continue
					}
					cc := ""
					if strings.EqualFold(srv.Country, "brazil") {
						cc = "BR"
					}
					parsed = append(parsed, ooklaServer{
						ID: srv.ID, Name: srv.Name, Location: srv.Location, Country: srv.Country,
						CC: cc, Host: srv.Host, Source: "nearby",
						key: foldASCII(fmt.Sprintf("%d %s %s %s %s", srv.ID, srv.Name, srv.Location, srv.Country, srv.Host)),
					})
				}
			}
		}
	}
	sp.catMu.Lock()
	if len(parsed) > 0 {
		sp.nearby = parsed
		sp.nearbyIface = cleanIf
		sp.nearbyTS = time.Now()
	}
	sp.catMu.Unlock()
	return parsed, nil
}

func (sp *Speedtest) SearchServers(q string, refresh bool, limit int) M {
	limit = max(5, min(100, limit))
	nearby, nerr := sp.listNearby(refresh, "")
	nearbyErr := ""
	if nerr != nil {
		nearbyErr = nerr.Error()
	}
	nq := foldASCII(q)
	if nq == "" {
		out := nearby
		if len(out) > limit {
			out = out[:limit]
		}
		if out == nil {
			out = []ooklaServer{}
		}
		return M{"servers": out, "nearby_count": len(nearby), "catalog_count": len(sp.cachedCSV()), "nearby_error": nearbyErr}
	}
	csvRows := sp.cachedCSV()
	if len(csvRows) == 0 {
		_, _ = sp.SyncServersCSV(false)
		csvRows = sp.cachedCSV()
	}
	tokens := strings.Fields(nq)
	matchAll := func(hay string) bool {
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				return false
			}
		}
		return true
	}
	seen := map[int]bool{}
	var res, exact, br, other []ooklaServer
	for _, srv := range nearby {
		if matchAll(srv.key) {
			res = append(res, srv)
			seen[srv.ID] = true
		}
	}
	qID := -1
	if isDigits(nq) {
		qID = atoi(nq)
	}
	for _, row := range csvRows {
		if seen[row.ID] {
			continue
		}
		if qID > 0 && row.ID == qID {
			exact = append(exact, row)
			seen[row.ID] = true
			continue
		}
		if matchAll(row.key) {
			if row.CC == "BR" {
				br = append(br, row)
			} else {
				other = append(other, row)
			}
			if len(exact)+len(br) >= limit*2 && len(other) >= limit {
				break
			}
		}
	}
	combined := append(append(append(res, exact...), br...), other...)
	if len(combined) > limit {
		combined = combined[:limit]
	}
	if combined == nil {
		combined = []ooklaServer{}
	}
	return M{"servers": combined, "nearby_count": len(nearby), "catalog_count": len(csvRows), "nearby_error": nearbyErr}
}

// --- Boost + RF timeline helpers ---

func (sp *Speedtest) readGovernor() string {
	raw, err := os.ReadFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor")
	if err != nil {
		return "schedutil"
	}
	g := strings.TrimSpace(string(raw))
	if !reGovSafe.MatchString(g) {
		return "schedutil"
	}
	return g
}

func (sp *Speedtest) setGovernor(gov string) {
	if !reGovSafe.MatchString(gov) {
		return
	}
	_, _ = sp.sh.Run(`for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo `+gov+` > "$g" 2>/dev/null || true; done`, 5*time.Second)
}

func summarizeRFTimeline(samples []M) M {
	riCounts := map[string]int{"1": 0, "2": 0, "3": 0, "4": 0}
	riSum, riN, riMax := 0, 0, 0
	dlMod := map[string]int{"BPSK": 0, "QPSK": 0, "16QAM": 0, "64QAM": 0, "256QAM": 0}
	ulMod := map[string]int{"BPSK": 0, "QPSK": 0, "16QAM": 0, "64QAM": 0, "256QAM": 0}
	dlN, ulN := 0, 0
	var socMax, paMax, peakMax float64
	hasSoc, hasPA, hasPeak := false, false, false

	for _, s := range samples {
		if ri := integer(s["ri"]); ri >= 1 && ri <= 4 {
			riCounts[strconv.Itoa(ri)]++
			riSum += ri
			riN++
			if ri > riMax {
				riMax = ri
			}
		}
		if dm := str(s["dl_mod_name"]); dm != "" {
			if _, ok := dlMod[dm]; ok {
				dlMod[dm]++
				dlN++
			}
		}
		if um := str(s["ul_mod_name"]); um != "" {
			if _, ok := ulMod[um]; ok {
				ulMod[um]++
				ulN++
			}
		}
		if v, ok := toFloat(s["soc_temp"]); ok {
			if !hasSoc || v > socMax {
				socMax, hasSoc = v, true
			}
		}
		if v, ok := toFloat(s["pa_temp"]); ok {
			if !hasPA || v > paMax {
				paMax, hasPA = v, true
			}
		}
		if v, ok := toFloat(s["peak_temp"]); ok {
			if !hasPeak || v > peakMax {
				peakMax, hasPeak = v, true
			}
		}
	}
	pct := func(c, n int) float64 {
		if n == 0 {
			return 0
		}
		return roundN(float64(c)*100.0/float64(n), 1)
	}
	var avgRank, maxRank any
	if riN > 0 {
		avgRank = roundN(float64(riSum)/float64(riN), 2)
		maxRank = riMax
	}
	optFloat := func(v float64, ok bool) any {
		if !ok {
			return nil
		}
		return roundN(v, 1)
	}
	return M{
		"rank_distribution": M{
			"1": pct(riCounts["1"], riN), "2": pct(riCounts["2"], riN), "3": pct(riCounts["3"], riN), "4": pct(riCounts["4"], riN),
			"counts": riCounts, "samples": riN, "avg_rank": avgRank, "max_rank": maxRank,
		},
		"dl_mod_distribution": M{
			"BPSK": pct(dlMod["BPSK"], dlN), "QPSK": pct(dlMod["QPSK"], dlN), "16QAM": pct(dlMod["16QAM"], dlN),
			"64QAM": pct(dlMod["64QAM"], dlN), "256QAM": pct(dlMod["256QAM"], dlN), "counts": dlMod, "samples": dlN,
		},
		"ul_mod_distribution": M{
			"BPSK": pct(ulMod["BPSK"], ulN), "QPSK": pct(ulMod["QPSK"], ulN), "16QAM": pct(ulMod["16QAM"], ulN),
			"64QAM": pct(ulMod["64QAM"], ulN), "256QAM": pct(ulMod["256QAM"], ulN), "counts": ulMod, "samples": ulN,
		},
		"thermal_profile": M{
			"soc_max_c": optFloat(socMax, hasSoc), "pa_max_c": optFloat(paMax, hasPA), "peak_max_c": optFloat(peakMax, hasPeak),
		},
	}
}

// --- WAN Speedtest execution (Direct local exec of /data/nx620v/speedtest) ---

func (sp *Speedtest) StartWAN(serverID *int, iface, note string) (M, error) {
	if sp.st.S("ookla_eula_accepted") != "1" {
		return nil, bad("Aceite a licença (EULA/GDPR) da Ookla antes de iniciar o teste WAN.")
	}
	cleanIf := strings.TrimSpace(iface)
	if cleanIf != "" && !reStIface.MatchString(cleanIf) {
		return nil, bad("Interface inválida: %s", cleanIf)
	}
	if serverID != nil && *serverID <= 0 {
		serverID = nil
	}
	if !exists(sp.ooklaBin) || !exists(sp.ooklaCA) {
		return nil, bad("Ookla Speedtest CLI não está instalado em /data/nx620v/. Clique em Instalar primeiro.")
	}
	sp.mu.Lock()
	if sp.active != nil && str(sp.active["status"]) == "running" {
		sp.mu.Unlock()
		return nil, bad("Já existe um Speedtest em execução. Aguarde concluir ou cancele primeiro.")
	}
	runID := randHex()
	ctx, cancel := context.WithCancel(context.Background())
	sp.cancelF = cancel
	noteClean := strings.TrimSpace(note)
	if len(noteClean) > 300 {
		noteClean = noteClean[:300]
	}
	sp.active = M{
		"run_id": runID, "kind": "wan", "status": "running", "phase": "preparing",
		"started_at": unixNow(time.Now()), "note": noteClean,
		"meta": M{"server_id": serverID, "iface": cleanIf},
		"ping": nil, "dl_curve": []M{}, "ul_curve": []M{}, "rf_timeline": []M{},
		"rank_distribution": nil, "dl_mod_distribution": nil, "ul_mod_distribution": nil,
		"saved_run": nil, "error": "",
	}
	snap := clone(sp.active)
	sp.mu.Unlock()

	go sp.runWANWorker(ctx, runID, serverID, cleanIf, noteClean)
	return snap, nil
}

func (sp *Speedtest) runWANWorker(ctx context.Context, runID string, serverID *int, iface, note string) {
	finishErr := func(err error) {
		status := "error"
		if ctx.Err() != nil {
			status = "cancelled"
		}
		sp.mu.Lock()
		if sp.active != nil && str(sp.active["run_id"]) == runID {
			sp.active["status"] = status
			sp.active["phase"] = status
			sp.active["error"] = err.Error()
		}
		sp.cancelF = nil
		sp.mu.Unlock()
		sp.publish(M{"type": status, "run_id": runID, "kind": "wan", "error": err.Error()})
	}

	sp.publish(M{"type": "run_started", "run_id": runID, "kind": "wan"})
	targetIf := iface
	if targetIf == "" {
		targetIf = sp.detectWANInterface()
	}

	// Auto Performance Boost: CPU performance + Fan TURBO, guaranteed restored in defer
	prevGov := sp.readGovernor()
	if prevGov != "performance" {
		sp.setGovernor("performance")
	}
	fanInfo, fanErr := sp.fan.acquireTurboBoost()
	defer func() {
		if prevGov != "" && prevGov != "performance" {
			sp.setGovernor(prevGov)
		}
		if fanErr == nil {
			_ = sp.fan.releaseTurboBoost()
		}
	}()

	boostMeta := M{"prev_governor": prevGov, "cpu_boosted": true, "fan_boosted": fanErr == nil}
	if fanInfo != nil {
		boostMeta["prev_fan_mode"] = fanInfo["prev_mode"]
		boostMeta["prev_fan_gear"] = fanInfo["prev_gear"]
	}
	sp.publish(M{"type": "phase", "run_id": runID, "kind": "wan", "phase": "preparing", "iface": targetIf, "server_id": serverID, "boost": boostMeta})

	// Background RF + thermal timeline sampler (1s cadence)
	var rfMu sync.Mutex
	var rfTimeline []M
	phaseNow := "preparing"
	t0 := time.Now()
	sampleStop := make(chan struct{})
	var sampleWG sync.WaitGroup
	sampleWG.Add(1)
	go func() {
		defer sampleWG.Done()
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		for {
			select {
			case <-sampleStop:
				return
			case <-ctx.Done():
				return
			case <-tk.C:
				sp.collectRFSample(runID, t0, &rfMu, &phaseNow, &rfTimeline)
			}
		}
	}()

	var dlCurve, ulCurve []M
	var startObj, finalObj M
	var errLines []string

	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				break
			case <-time.After(2 * time.Second):
			}
			if ctx.Err() != nil {
				break
			}
			if iface == "" {
				if fresh := sp.detectWANInterface(); fresh != "" {
					targetIf = fresh
				}
			}
			dlCurve, ulCurve = nil, nil
			startObj, finalObj = nil, nil
			errLines = nil
		}

		args := []string{
			"--accept-license", "--accept-gdpr", "--ca-certificate=" + sp.ooklaCA,
			"--format=jsonl", "--progress=yes", "--progress-update-interval=250",
		}
		if targetIf != "" {
			args = append(args, "--interface="+targetIf)
		}
		if serverID != nil && *serverID > 0 {
			args = append(args, fmt.Sprintf("--server-id=%d", *serverID))
		}

		cmd := exec.CommandContext(ctx, sp.ooklaBin, args...)
		cmd.Env = append(os.Environ(), "HOME="+sp.ooklaDir, "SSL_CERT_FILE="+sp.ooklaCA)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			close(sampleStop)
			sampleWG.Wait()
			finishErr(err)
			return
		}
		cmd.Stderr = cmd.Stdout
		if err := cmd.Start(); err != nil {
			close(sampleStop)
			sampleWG.Wait()
			finishErr(err)
			return
		}

		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 512*1024)
		for sc.Scan() {
			if ctx.Err() != nil {
				break
			}
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if !strings.HasPrefix(line, "{") {
				if strings.Contains(strings.ToLower(line), "error") {
					errLines = append(errLines, line)
				}
				continue
			}
			var obj M
			if json.Unmarshal([]byte(line), &obj) != nil {
				continue
			}
			switch str(obj["type"]) {
			case "testStart":
				startObj = obj
				srv, _ := obj["server"].(map[string]any)
				ifc, _ := obj["interface"].(map[string]any)
				sp.publish(M{
					"type": "start", "run_id": runID, "kind": "wan",
					"isp": str(obj["isp"]), "interface": or(str(ifc["name"]), targetIf),
					"internal_ip": str(ifc["internalIp"]), "external_ip": str(ifc["externalIp"]),
					"server": M{
						"id": srv["id"], "name": str(srv["name"]), "location": str(srv["location"]),
						"country": str(srv["country"]), "host": str(srv["host"]), "ip": str(srv["ip"]),
					},
				})
			case "ping":
				rfMu.Lock()
				phaseNow = "ping"
				rfMu.Unlock()
				p, _ := obj["ping"].(map[string]any)
				lat, _ := toFloat(p["latency"])
				jit, _ := toFloat(p["jitter"])
				prog, _ := toFloat(p["progress"])
				sp.publish(M{"type": "ping", "run_id": runID, "kind": "wan", "latency_ms": roundN(lat, 2), "jitter_ms": roundN(jit, 2), "progress": roundN(prog, 3)})
			case "download":
				rfMu.Lock()
				phaseNow = "download"
				rfMu.Unlock()
				d, _ := obj["download"].(map[string]any)
				bw, _ := toFloat(d["bandwidth"])
				prog, _ := toFloat(d["progress"])
				latMap, _ := d["latency"].(map[string]any)
				var iqm any
				if v, ok := toFloat(latMap["iqm"]); ok {
					iqm = roundN(v, 2)
				}
				pt := M{"mbps": roundN(bw*8.0/1e6, 2), "bytes": integer(d["bytes"]), "elapsed_ms": integer(d["elapsed"]), "latency_iqm": iqm, "progress": roundN(prog, 3)}
				dlCurve = append(dlCurve, pt)
				ev := clone(pt)
				ev["type"], ev["run_id"], ev["kind"] = "download", runID, "wan"
				sp.publish(ev)
			case "upload":
				rfMu.Lock()
				phaseNow = "upload"
				rfMu.Unlock()
				u, _ := obj["upload"].(map[string]any)
				bw, _ := toFloat(u["bandwidth"])
				prog, _ := toFloat(u["progress"])
				latMap, _ := u["latency"].(map[string]any)
				var iqm any
				if v, ok := toFloat(latMap["iqm"]); ok {
					iqm = roundN(v, 2)
				}
				pt := M{"mbps": roundN(bw*8.0/1e6, 2), "bytes": integer(u["bytes"]), "elapsed_ms": integer(u["elapsed"]), "latency_iqm": iqm, "progress": roundN(prog, 3)}
				ulCurve = append(ulCurve, pt)
				ev := clone(pt)
				ev["type"], ev["run_id"], ev["kind"] = "upload", runID, "wan"
				sp.publish(ev)
			case "result":
				finalObj = obj
			case "log":
				if strings.EqualFold(str(obj["level"]), "error") {
					errLines = append(errLines, str(obj["message"]))
				}
			}
		}
		_ = cmd.Wait()
		if finalObj != nil || startObj != nil || ctx.Err() != nil {
			break
		}
		joined := strings.ToLower(strings.Join(errLines, " "))
		if !strings.Contains(joined, "configurationerror") && !strings.Contains(joined, "retrieve or read configuration") {
			break
		}
	}
	close(sampleStop)
	sampleWG.Wait()

	if ctx.Err() != nil {
		finishErr(errors.New("Teste WAN cancelado pelo usuário."))
		return
	}
	if finalObj == nil {
		detail := "Nenhum resultado final retornado pelo speedtest CLI."
		if len(errLines) > 0 {
			detail = strings.Join(errLines[max(0, len(errLines)-3):], " | ")
		}
		finishErr(errors.New("Speedtest WAN falhou: " + detail))
		return
	}

	rfMu.Lock()
	tlCopy := append([]M{}, rfTimeline...)
	rfMu.Unlock()
	rfAgg := summarizeRFTimeline(tlCopy)

	pingD, _ := finalObj["ping"].(map[string]any)
	dlD, _ := finalObj["download"].(map[string]any)
	ulD, _ := finalObj["upload"].(map[string]any)
	dlLat, _ := dlD["latency"].(map[string]any)
	ulLat, _ := ulD["latency"].(map[string]any)
	srvD, _ := finalObj["server"].(map[string]any)
	if srvD == nil && startObj != nil {
		srvD, _ = startObj["server"].(map[string]any)
	}
	ifD, _ := finalObj["interface"].(map[string]any)
	if ifD == nil && startObj != nil {
		ifD, _ = startObj["interface"].(map[string]any)
	}
	resD, _ := finalObj["result"].(map[string]any)

	dlBW, _ := toFloat(dlD["bandwidth"])
	ulBW, _ := toFloat(ulD["bandwidth"])
	pingLat, _ := toFloat(pingD["latency"])
	pingJit, _ := toFloat(pingD["jitter"])
	pingLo, _ := toFloat(pingD["low"])
	pingHi, _ := toFloat(pingD["high"])
	dlMbps := roundN(dlBW*8.0/1e6, 2)
	ulMbps := roundN(ulBW*8.0/1e6, 2)
	var pktLoss any
	if v, ok := toFloat(finalObj["packetLoss"]); ok {
		pktLoss = roundN(v, 2)
	}
	optLat := func(m map[string]any, k string) any {
		if v, ok := toFloat(m[k]); ok {
			return roundN(v, 2)
		}
		return nil
	}

	telNow := M{}
	if sp.getTel != nil {
		telNow = sp.getTel()
	}
	rfSnap, rfSummary := buildWANRFSnapshot(telNow, tlCopy, rfAgg)

	result := M{
		"timestamp": str(finalObj["timestamp"]), "isp": str(finalObj["isp"]),
		"iface": or(str(ifD["name"]), targetIf), "internal_ip": str(ifD["internalIp"]), "external_ip": str(ifD["externalIp"]),
		"server": M{
			"id": srvD["id"], "name": str(srvD["name"]), "location": str(srvD["location"]),
			"country": str(srvD["country"]), "host": str(srvD["host"]), "ip": str(srvD["ip"]),
		},
		"ping": M{"latency_ms": roundN(pingLat, 2), "jitter_ms": roundN(pingJit, 2), "low_ms": roundN(pingLo, 2), "high_ms": roundN(pingHi, 2)},
		"download": M{
			"mbps": dlMbps, "bandwidth_bps": integer(dlD["bandwidth"]), "bytes": integer(dlD["bytes"]), "elapsed_ms": integer(dlD["elapsed"]),
			"latency_iqm": optLat(dlLat, "iqm"), "latency_low": optLat(dlLat, "low"), "latency_high": optLat(dlLat, "high"), "latency_jitter": optLat(dlLat, "jitter"),
			"curve": dlCurve,
		},
		"upload": M{
			"mbps": ulMbps, "bandwidth_bps": integer(ulD["bandwidth"]), "bytes": integer(ulD["bytes"]), "elapsed_ms": integer(ulD["elapsed"]),
			"latency_iqm": optLat(ulLat, "iqm"), "latency_low": optLat(ulLat, "low"), "latency_high": optLat(ulLat, "high"), "latency_jitter": optLat(ulLat, "jitter"),
			"curve": ulCurve,
		},
		"packet_loss": pktLoss, "result_id": str(resD["id"]), "result_url": str(resD["url"]),
		"boost": boostMeta, "rf_snapshot": rfSnap, "rf_summary": rfSummary, "rf_timeline": tlCopy,
		"rank_distribution": rfAgg["rank_distribution"], "dl_mod_distribution": rfAgg["dl_mod_distribution"],
		"ul_mod_distribution": rfAgg["ul_mod_distribution"], "thermal_profile": rfAgg["thermal_profile"],
	}

	locParts := strings.Trim(str(srvD["location"])+", "+str(srvD["country"]), ", ")
	saved, err := sp.db.AddSpeedtestRun(M{
		"ts": unixNow(time.Now()), "kind": "wan", "dl_mbps": dlMbps, "ul_mbps": ulMbps,
		"ping_ms": roundN(pingLat, 2), "jitter_ms": roundN(pingJit, 2), "packet_loss": pktLoss,
		"dl_latency_ms": optLat(dlLat, "iqm"), "ul_latency_ms": optLat(ulLat, "iqm"),
		"iface": or(str(ifD["name"]), targetIf), "server_id": srvD["id"],
		"server_name": str(srvD["name"]), "server_location": locParts,
		"isp": str(finalObj["isp"]), "result_url": str(resD["url"]),
		"note": note, "rf_summary": rfSummary, "result": result,
	})
	if err != nil {
		log.Printf("speedtest save err: %v", err)
	}
	sp.mu.Lock()
	if sp.active != nil && str(sp.active["run_id"]) == runID {
		sp.active["status"] = "done"
		sp.active["phase"] = "done"
		sp.active["saved_run"] = saved
	}
	sp.cancelF = nil
	sp.mu.Unlock()
	sp.publish(M{"type": "done", "run_id": runID, "kind": "wan", "saved_run": saved})
}

func (sp *Speedtest) collectRFSample(runID string, t0 time.Time, rfMu *sync.Mutex, phaseNow *string, timeline *[]M) {
	o, err := sp.modem.atBatch([]string{"AT+EDMFAPP=6,4", "AT+EDMFAPP=6,10"}, nil, 6*time.Second)
	if err != nil || len(o) < 2 {
		return
	}
	ca := parseCA(o[0], o[1])
	var pcc M
	if carriers, ok := ca["carriers"].([]M); ok && len(carriers) > 0 {
		for _, c := range carriers {
			if boolean(ca["is_endc"]) && str(c["tech"]) == "NR" && boolean(c["is_pcc"]) {
				pcc = c
				break
			}
		}
		if pcc == nil {
			for _, c := range carriers {
				if boolean(c["is_pcc"]) {
					pcc = c
					break
				}
			}
		}
		if pcc == nil {
			pcc = carriers[0]
		}
	}
	if pcc == nil {
		pcc = M{}
	}
	th := readLocalThermals()
	rfMu.Lock()
	ph := *phaseNow
	sample := M{
		"t_s": roundN(time.Since(t0).Seconds(), 1), "phase": ph,
		"rf_band": or(str(ca["rf_band"]), str(pcc["band"])),
		"ri": ca["ri"], "ul_ri": ca["ul_ri"], "dl_mod": ca["dl_mod"], "dl_mod_name": ca["dl_mod_name"],
		"ul_mod": ca["ul_mod"], "ul_mod_name": ca["ul_mod_name"], "dl_mcs": ca["dl_mcs"], "ul_mcs": ca["ul_mcs"],
		"dl_prb": ca["dl_prb"], "cqi": ca["cqi"], "rsrp": pcc["rsrp"], "rsrq": pcc["rsrq"], "sinr": pcc["sinr"],
		"tx_pwr": ca["tx_pwr"], "soc_temp": th["soc_temp"], "pa_temp": th["pa_temp"], "peak_temp": th["peak_temp"],
	}
	*timeline = append(*timeline, sample)
	agg := summarizeRFTimeline(*timeline)
	rfMu.Unlock()

	sp.publish(M{
		"type": "rf_sample", "run_id": runID, "kind": "wan", "sample": sample,
		"rank_distribution": agg["rank_distribution"],
		"dl_mod_distribution": agg["dl_mod_distribution"],
		"ul_mod_distribution": agg["ul_mod_distribution"],
	})
}

func readLocalThermals() M {
	entries, err := filepath.Glob("/sys/class/thermal/thermal_zone*")
	if err != nil {
		return M{"soc_temp": nil, "pa_temp": nil, "peak_temp": nil}
	}
	temps := map[string]float64{}
	var peak float64
	hasPeak := false
	for _, z := range entries {
		tb, _ := os.ReadFile(filepath.Join(z, "type"))
		vb, err := os.ReadFile(filepath.Join(z, "temp"))
		if err != nil {
			continue
		}
		k := strings.TrimSpace(string(tb))
		vStr := strings.TrimSpace(string(vb))
		if k == "" || !reInt.MatchString(vStr) {
			continue
		}
		c := roundN(float64(atoi(vStr))/1000.0, 1)
		if c >= -20 && c <= 140 {
			temps[k] = c
			if !hasPeak || c > peak {
				peak, hasPeak = c, true
			}
		}
	}
	var soc, pa, pk any
	if v, ok := temps["soc_max"]; ok {
		soc = v
	}
	var paMax float64
	hasPA := false
	for _, k := range []string{"nrpa_ntc", "ltepa_ntc", "md_5g", "md_4g"} {
		if v, ok := temps[k]; ok && (!hasPA || v > paMax) {
			paMax, hasPA = v, true
		}
	}
	if hasPA {
		pa = paMax
	}
	if hasPeak {
		pk = peak
	}
	return M{"soc_temp": soc, "pa_temp": pa, "peak_temp": pk}
}

func buildWANRFSnapshot(tel M, tl []M, agg M) (M, string) {
	serving, _ := tel["serving"].(map[string]any)
	ca, _ := tel["ca"].(map[string]any)
	therms, _ := tel["thermals"].(map[string]any)
	fan, _ := tel["fan"].(map[string]any)
	rat := or(str(tel["tech_badge"]), str(serving["rat_name"]))
	combo := or(str(ca["combo"]), str(serving["band"]))
	totalBW := ca["total_dl_bw_mhz"]
	if totalBW == nil {
		totalBW = serving["dl_bw_mhz"]
	}
	snap := M{
		"rat": rat, "is_endc": boolean(ca["is_endc"]), "operator": str(serving["operator"]),
		"band": str(serving["band"]), "ca_combo": combo, "total_dl_bw_mhz": totalBW,
		"pci": serving["pci"], "arfcn": serving["arfcn"], "rsrp": serving["rsrp"],
		"rsrq": serving["rsrq"], "sinr": serving["sinr"], "cqi": ca["cqi"], "ri": ca["ri"],
		"soc_temp": therms["soc_max"], "peak_temp": fan["peak_temp"], "fan_rpm": fan["rpm"],
	}
	var parts []string
	if rat != "" {
		parts = append(parts, rat)
	}
	if combo != "" {
		if totalBW != nil {
			parts = append(parts, fmt.Sprintf("%s (%vMHz)", combo, totalBW))
		} else {
			parts = append(parts, combo)
		}
	}
	if serving["pci"] != nil {
		parts = append(parts, fmt.Sprintf("PCI %v", serving["pci"]))
	}
	if serving["rsrp"] != nil {
		parts = append(parts, fmt.Sprintf("RSRP %v", serving["rsrp"]))
	}
	if serving["sinr"] != nil {
		parts = append(parts, fmt.Sprintf("SINR %v", serving["sinr"]))
	}
	if rd, ok := agg["rank_distribution"].(M); ok && rd["avg_rank"] != nil {
		snap["avg_rank"] = rd["avg_rank"]
		snap["max_rank"] = rd["max_rank"]
		parts = append(parts, fmt.Sprintf("RI %v", rd["avg_rank"]))
	}
	return snap, strings.Join(parts, " · ")
}

func (sp *Speedtest) Cancel() M {
	sp.mu.Lock()
	cf := sp.cancelF
	sp.mu.Unlock()
	if cf != nil {
		cf()
	}
	_, _ = sp.sh.Run("killall speedtest 2>/dev/null || true", 5*time.Second)
	return M{"ok": true, "cancelled": cf != nil}
}

// --- Embedded nx_speedd daemon (for Android / CLI TCP LAN tests) + Browser HTTP LAN endpoints ---

func speeddStartCmd(binPath string, port int, bindIP string) string {
	if port < 1024 || port > 65535 {
		port = remoteSpeeddPort
	}
	if strings.TrimSpace(bindIP) == "" {
		bindIP = "0.0.0.0"
	}
	// nx_speedd takes positional arguments: <port> <bind_ip> <idle_timeout_s>
	return fmt.Sprintf(`killall nx_speedd 2>/dev/null || true; (%s %d %s 180 </dev/null >/var/tmp/nx_speedd.log 2>&1 &); sleep 1`, binPath, port, bindIP)
}

func (sp *Speedtest) EnsureSpeeddDaemon(port int) (M, error) {
	if port < 1024 || port > 65535 {
		port = remoteSpeeddPort
	}
	raw, err := readEmbeddedGzip("bin/nx_speedd.gz")
	if err != nil {
		return nil, err
	}
	if err := writeAtomic(remoteSpeeddBin, raw, 0o755); err != nil {
		return nil, err
	}
	bindIP, err := lanIP()
	if err != nil || strings.TrimSpace(bindIP) == "" {
		bindIP = "0.0.0.0"
	}
	_, err = sp.sh.Run(speeddStartCmd(remoteSpeeddBin, port, bindIP), 6*time.Second)
	if err != nil {
		return nil, err
	}
	return M{"ok": true, "port": port, "bind_ip": bindIP, "bin": remoteSpeeddBin}, nil
}

func (sp *Speedtest) RecordLANRun(rec M, clientIP string) (M, error) {
	iface := str(rec["iface"])
	if iface == "" || iface == "auto" {
		det := sp.DetectLANClient(clientIP)
		iface = str(det["iface"])
	}
	isp := "LAN Wi-Fi 5 GHz"
	if strings.HasPrefix(iface, "eth") {
		isp = "LAN Ethernet"
	} else if iface == "ra0" {
		isp = "LAN Wi-Fi 2.4 GHz"
	}
	dur := integer(rec["duration_secs"])
	if dur <= 0 {
		dur = 5
	}
	streams := integer(rec["streams"])
	if streams <= 0 {
		streams = 4
	}
	saved, err := sp.db.AddSpeedtestRun(M{
		"ts": unixNow(time.Now()), "kind": "lan",
		"dl_mbps": rec["dl_mbps"], "ul_mbps": rec["ul_mbps"],
		"ping_ms": rec["ping_ms"], "jitter_ms": rec["jitter_ms"],
		"iface": iface, "server_name": fmt.Sprintf("NX620v LAN (%s)", iface),
		"server_location": fmt.Sprintf("%d fluxos · %ds", streams, dur),
		"isp": isp, "note": str(rec["note"]), "rf_summary": iface,
		"result": rec,
	})
	if err != nil {
		return nil, err
	}
	sp.mu.Lock()
	sp.active = M{
		"run_id": randHex(), "kind": "lan", "status": "done", "phase": "done",
		"started_at": unixNow(time.Now()), "note": str(rec["note"]),
		"meta": M{"iface": iface, "duration_secs": dur, "streams": streams},
		"ping": M{"latency_ms": rec["ping_ms"], "jitter_ms": rec["jitter_ms"]},
		"dl_curve": rec["dl_curve"], "ul_curve": rec["ul_curve"],
		"saved_run": saved, "error": "",
	}
	sp.mu.Unlock()
	return saved, nil
}

func writeSpeedtestHistoryCSV(w io.Writer, runs []M) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"id", "timestamp_iso", "kind", "dl_mbps", "ul_mbps", "ping_ms", "jitter_ms",
		"packet_loss_pct", "dl_latency_iqm_ms", "ul_latency_iqm_ms", "iface",
		"server_id", "server_name", "server_location", "isp", "rf_summary", "note", "result_url",
	})
	fstr := func(v any) string {
		if v == nil {
			return ""
		}
		return fmt.Sprint(v)
	}
	for _, r := range runs {
		ts, _ := toFloat(r["ts"])
		iso := time.Unix(int64(ts), 0).UTC().Format(time.RFC3339)
		_ = cw.Write([]string{
			fstr(r["id"]), iso, str(r["kind"]), fstr(r["dl_mbps"]), fstr(r["ul_mbps"]),
			fstr(r["ping_ms"]), fstr(r["jitter_ms"]), fstr(r["packet_loss"]),
			fstr(r["dl_latency_ms"]), fstr(r["ul_latency_ms"]), str(r["iface"]),
			fstr(r["server_id"]), str(r["server_name"]), str(r["server_location"]),
			str(r["isp"]), str(r["rf_summary"]), str(r["note"]), str(r["result_url"]),
		})
	}
	cw.Flush()
	return cw.Error()
}

// Keep unused-import guard for slices/math
var _ = slices.Contains[[]string, string]
var _ = math.IsNaN
