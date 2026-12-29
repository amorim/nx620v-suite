package main

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	remoteNetloadBin   = "/var/tmp/nx_netload_bin"
	remoteNetloadState = "/var/tmp/nx_netload/state.json"
	remoteNetloadPID   = "/var/tmp/nx_netload/lockdir/pid"
)

type NetloadServer struct {
	Code    string `json:"code"`
	City    string `json:"city"`
	Country string `json:"country"`
	ISO     string `json:"iso"`
	IP      string `json:"ip"`
	Region  string `json:"region"`
	Label   string `json:"label"`
	URL     string `json:"url"`
}

type NetloadRegion struct {
	Slug    string          `json:"slug"`
	Name    string          `json:"name"`
	Servers []NetloadServer `json:"servers"`
}

func nlSrv(city, country, iso, code, ip, region string) NetloadServer {
	c := strings.ToLower(code)
	return NetloadServer{
		Code: c, City: city, Country: country, ISO: iso, IP: ip, Region: region,
		Label: fmt.Sprintf("%s (%s)", city, iso),
		URL:   fmt.Sprintf("https://%s.download.datapacket.com/10000mb.bin", c),
	}
}

var netloadRegions = []NetloadRegion{
	{
		Slug: "latin-america", Name: "América Latina",
		Servers: []NetloadServer{
			nlSrv("São Paulo", "Brazil", "BR", "sao", "138.199.4.1", "latin-america"),
			nlSrv("Buenos Aires", "Argentina", "AR", "eze", "169.150.214.140", "latin-america"),
			nlSrv("Santiago", "Chile", "CL", "scl", "79.127.209.1", "latin-america"),
			nlSrv("Bogotá", "Colombia", "CO", "bog", "169.150.228.129", "latin-america"),
			nlSrv("Lima", "Peru", "PE", "lim", "79.127.252.129", "latin-america"),
			nlSrv("Querétaro", "Mexico", "MX", "qro", "121.127.43.65", "latin-america"),
		},
	},
	{
		Slug: "north-america", Name: "América do Norte",
		Servers: []NetloadServer{
			nlSrv("Miami", "United States", "US", "mia", "195.181.162.195", "north-america"),
			nlSrv("Ashburn", "United States", "US", "ash", "37.19.206.20", "north-america"),
			nlSrv("Atlanta", "United States", "US", "atl", "185.152.66.67", "north-america"),
			nlSrv("Boston", "United States", "US", "bos", "109.61.86.65", "north-america"),
			nlSrv("Chicago", "United States", "US", "chi", "185.93.1.65", "north-america"),
			nlSrv("Dallas", "United States", "US", "dal", "89.187.164.1", "north-america"),
			nlSrv("Denver", "United States", "US", "den", "84.17.63.68", "north-america"),
			nlSrv("Houston", "United States", "US", "hou", "37.19.216.1", "north-america"),
			nlSrv("Los Angeles", "United States", "US", "lax", "185.152.67.2", "north-america"),
			nlSrv("McAllen", "United States", "US", "mca", "79.127.222.33", "north-america"),
			nlSrv("Montréal", "Canada", "CA", "mtl", "79.127.177.1", "north-america"),
			nlSrv("New York", "United States", "US", "nyc", "185.59.223.8", "north-america"),
			nlSrv("San Jose", "United States", "US", "sjc", "156.146.53.53", "north-america"),
			nlSrv("Seattle", "United States", "US", "sea", "84.17.41.11", "north-america"),
			nlSrv("Toronto", "Canada", "CA", "tor", "138.199.57.129", "north-america"),
			nlSrv("Vancouver", "Canada", "CA", "van", "79.127.233.65", "north-america"),
		},
	},
	{
		Slug: "europe", Name: "Europa",
		Servers: []NetloadServer{
			nlSrv("Frankfurt", "Germany", "DE", "fra", "185.102.219.93", "europe"),
			nlSrv("Amsterdam", "Netherlands", "NL", "ams", "185.102.218.1", "europe"),
			nlSrv("London", "United Kingdom", "GB", "lon", "185.59.221.51", "europe"),
			nlSrv("Lisbon", "Portugal", "PT", "lis", "109.61.94.65", "europe"),
			nlSrv("Madrid", "Spain", "ES", "mad", "185.93.3.50", "europe"),
			nlSrv("Paris", "France", "FR", "par", "185.93.2.193", "europe"),
			nlSrv("Milan", "Italy", "IT", "mil", "84.17.59.129", "europe"),
			nlSrv("Zürich", "Switzerland", "CH", "zur", "89.187.165.1", "europe"),
			nlSrv("Athens", "Greece", "GR", "ath", "169.150.252.2", "europe"),
			nlSrv("Berlin", "Germany", "DE", "ber", "79.127.123.1", "europe"),
			nlSrv("Bordeaux", "France", "FR", "bor", "152.233.38.1", "europe"),
			nlSrv("Bratislava", "Slovakia", "SK", "bra", "156.146.40.65", "europe"),
			nlSrv("Brussels", "Belgium", "BE", "bru", "207.211.214.65", "europe"),
			nlSrv("Bucharest", "Romania", "RO", "buc", "185.102.217.170", "europe"),
			nlSrv("Budapest", "Hungary", "HU", "bud", "79.127.133.1", "europe"),
			nlSrv("Copenhagen", "Denmark", "DK", "cph", "121.127.45.65", "europe"),
			nlSrv("Dublin", "Ireland", "IE", "dub", "87.249.137.8", "europe"),
			nlSrv("Kyiv", "Ukraine", "UA", "kyi", "37.19.218.65", "europe"),
			nlSrv("Manchester", "United Kingdom", "GB", "man", "152.233.2.1", "europe"),
			nlSrv("Marseille", "France", "FR", "mrs", "138.199.14.66", "europe"),
			nlSrv("Oslo", "Norway", "NO", "osl", "95.173.205.1", "europe"),
			nlSrv("Palermo", "Italy", "IT", "plm", "79.127.246.1", "europe"),
			nlSrv("Prague", "Czechia", "CZ", "prg", "185.152.65.113", "europe"),
			nlSrv("Sofia", "Bulgaria", "BG", "sof", "138.199.203.1", "europe"),
			nlSrv("Stockholm", "Sweden", "SE", "sto", "185.76.9.135", "europe"),
			nlSrv("Vienna", "Austria", "AT", "vie", "185.180.12.40", "europe"),
			nlSrv("Warsaw", "Poland", "PL", "war", "185.246.208.67", "europe"),
			nlSrv("Zagreb", "Croatia", "HR", "zag", "169.150.242.129", "europe"),
		},
	},
	{
		Slug: "asia-pacific", Name: "Ásia-Pacífico",
		Servers: []NetloadServer{
			nlSrv("Tokyo", "Japan", "JP", "tyo", "89.187.160.1", "asia-pacific"),
			nlSrv("Singapore", "Singapore", "SG", "sgp", "89.187.162.1", "asia-pacific"),
			nlSrv("Sydney", "Australia", "AU", "syd", "143.244.63.144", "asia-pacific"),
			nlSrv("Hong Kong", "Hong Kong", "HK", "hkg", "84.17.57.129", "asia-pacific"),
			nlSrv("Seoul", "South Korea", "KR", "seo", "89.222.116.1", "asia-pacific"),
			nlSrv("Melbourne", "Australia", "AU", "mel", "79.127.130.1", "asia-pacific"),
			nlSrv("Kuala Lumpur", "Malaysia", "MY", "kul", "89.222.110.1", "asia-pacific"),
			nlSrv("Auckland", "New Zealand", "NZ", "akl", "79.127.173.1", "asia-pacific"),
		},
	},
	{
		Slug: "middle-east-and-africa", Name: "Oriente Médio e África",
		Servers: []NetloadServer{
			nlSrv("Johannesburg", "South Africa", "ZA", "jnb", "169.150.238.161", "middle-east-and-africa"),
			nlSrv("Istanbul", "Turkey", "TR", "ist", "156.146.52.1", "middle-east-and-africa"),
			nlSrv("Fujairah", "United Arab Emirates", "AE", "fjr", "89.222.117.129", "middle-east-and-africa"),
			nlSrv("Lagos", "Nigeria", "NG", "los", "185.111.108.65", "middle-east-and-africa"),
			nlSrv("Tel Aviv", "Israel", "IL", "tlv", "169.150.202.193", "middle-east-and-africa"),
		},
	},
}

var netloadByCode = func() map[string]NetloadServer {
	m := map[string]NetloadServer{}
	for _, r := range netloadRegions {
		for _, s := range r.Servers {
			m[s.Code] = s
		}
	}
	return m
}()

func findNetloadServer(code string) NetloadServer {
	k := strings.ToLower(strings.TrimSpace(code))
	if s, ok := netloadByCode[k]; ok {
		return s
	}
	return netloadByCode["sao"]
}

var reNetloadIface = regexp.MustCompile(`^[A-Za-z0-9._-]{1,15}$`)

func validateNetloadCustomURL(rawURL string) (string, string, error) {
	uStr := strings.TrimSpace(rawURL)
	if uStr == "" {
		return "", "", bad("URL personalizada vazia.")
	}
	if len(uStr) >= 512 {
		return "", "", bad("URL personalizada excede o limite de 511 caracteres.")
	}
	for _, r := range uStr {
		if r <= 0x20 || r == 0x7F {
			return "", "", bad("URL personalizada contém espaços ou caracteres de controle inválidos.")
		}
	}
	u, err := url.Parse(uStr)
	if err != nil {
		return "", "", bad("URL personalizada inválida.")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", "", bad("URL personalizada deve começar com http:// ou https://")
	}
	if u.User != nil || strings.Contains(u.Host, "@") {
		return "", "", bad("URL personalizada não pode conter credenciais (user:pass@).")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "", "", bad("URL personalizada sem host válido.")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return "", "", bad("URL personalizada não pode apontar para localhost/rede local.")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || isCGNATOrReserved(ip) {
			return "", "", bad("URL personalizada não pode apontar para IP privado, loopback ou reservado.")
		}
	}
	if p := u.Port(); p != "" {
		pn, err := strconv.Atoi(p)
		if err != nil || pn < 1 || pn > 65535 {
			return "", "", bad("Porta inválida na URL personalizada.")
		}
	}
	label := host
	if len(label) > 48 {
		label = label[:48]
	}
	return uStr, label, nil
}

func isCGNATOrReserved(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	// 100.64.0.0/10 (CGNAT), 0.0.0.0/8, 240.0.0.0/4
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return true
	}
	return v4[0] == 0 || v4[0] >= 240
}

func emptyNetloadState() M {
	s := findNetloadServer("sao")
	return M{
		"running": false, "paused": false, "status": "idle", "run_id": "", "pid": 0,
		"server_code": s.Code, "server_label": s.Label, "server_ip": s.IP, "url": s.URL,
		"iface": "", "threads": 8, "active_threads": 0, "rate_limit_mbps": 0.0,
		"duration_sec": 300, "elapsed_sec": 0.0, "remaining_sec": 0.0,
		"target_bytes": 0, "total_bytes": 0, "current_mbps": 0.0, "avg_mbps": 0.0, "peak_mbps": 0.0,
		"ping_ms": nil, "jitter_ms": nil, "ping_sent": 0, "ping_ok": 0, "packet_loss_pct": 0.0,
		"errors": 0, "reconnects": 0, "started_at": 0, "updated_at": 0, "error_msg": "", "history": []float64{},
	}
}

func parseNetloadStatus(raw string) M {
	state := emptyNetloadState()
	if strings.TrimSpace(raw) == "" {
		return state
	}
	alive := false
	jsonLine := ""
	for _, ln := range lines(raw) {
		s := strings.TrimSpace(ln)
		switch {
		case s == "ALIVE=1":
			alive = true
		case s == "ALIVE=0":
			alive = false
		case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"):
			jsonLine = s
		}
	}
	if jsonLine == "" {
		return state
	}
	var parsed M
	if json.Unmarshal([]byte(jsonLine), &parsed) != nil || parsed == nil {
		return state
	}
	for k, v := range parsed {
		state[k] = v
	}
	rawStatus := strings.ToLower(or(str(parsed["status"]), "idle"))
	if (rawStatus == "running" || rawStatus == "paused") && !alive {
		state["status"] = "stopped"
		state["running"] = false
		state["paused"] = false
		state["current_mbps"] = 0.0
		state["active_threads"] = 0
	} else {
		state["status"] = rawStatus
		state["running"] = alive && (rawStatus == "running" || rawStatus == "paused")
		state["paused"] = alive && rawStatus == "paused"
	}
	hist := []float64{}
	if arr, ok := parsed["history"].([]any); ok {
		if len(arr) > 60 {
			arr = arr[len(arr)-60:]
		}
		for _, x := range arr {
			if f, ok := x.(float64); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
				hist = append(hist, f)
			}
		}
	}
	state["history"] = hist
	return state
}

const safeNetloadPidAliveSh = `is_nl_pid() { ` +
	`_p="$1"; ` +
	`case "$_p" in ""|*[!0-9]*) return 1;; esac; ` +
	`[ "$_p" -gt 1 ] || return 1; ` +
	`kill -0 "$_p" 2>/dev/null || return 1; ` +
	`_exe=$(readlink "/proc/$_p/exe" 2>/dev/null || true); ` +
	`case "${_exe##*/}" in nx_netload|nx_netload_*) return 0;; esac; ` +
	`_a0=$(tr "\0" "\n" < "/proc/$_p/cmdline" 2>/dev/null | head -n 1 || true); ` +
	`case "${_a0##*/}" in nx_netload|nx_netload_*) return 0;; esac; ` +
	`return 1; ` +
	`}; `

type Netload struct {
	sh       Runner
	binPath  string
	mu       sync.Mutex
	deployed bool
}

func NewNetload(sh Runner) *Netload {
	return &Netload{sh: sh, binPath: remoteNetloadBin}
}

func (n *Netload) ensureDeployed() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	raw, err := readEmbeddedGzip("bin/nx_netload.gz")
	if err != nil {
		return fmt.Errorf("binário nx_netload embutido ausente: %w", err)
	}
	wantSum := md5.Sum(raw)
	wantMD5 := hex.EncodeToString(wantSum[:])

	if cur, err := os.ReadFile(n.binPath); err == nil {
		curSum := md5.Sum(cur)
		if hex.EncodeToString(curSum[:]) == wantMD5 {
			n.deployed = true
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(n.binPath), 0o755); err != nil {
		return err
	}
	if err := writeAtomic(n.binPath, raw, 0o755); err != nil {
		return fmt.Errorf("falha ao implantar nx_netload em %s: %w", n.binPath, err)
	}
	n.deployed = true
	return nil
}

func (n *Netload) Status() (M, error) {
	cmd := fmt.Sprintf(
		`if [ -x %s ]; then %s --status; else %s ALIVE=0; if [ -f %s ]; then P=$(cat %s 2>/dev/null); if is_nl_pid "$P"; then ALIVE=1; fi; fi; echo "ALIVE=$ALIVE"; [ -f %s ] && cat %s 2>/dev/null || true; fi`,
		n.binPath, n.binPath, safeNetloadPidAliveSh, remoteNetloadPID, remoteNetloadPID, remoteNetloadState, remoteNetloadState,
	)
	raw, err := n.sh.Run(cmd, 5*time.Second)
	if err != nil {
		return emptyNetloadState(), err
	}
	return parseNetloadStatus(raw), nil
}

type netloadStartReq struct {
	ServerCode  string  `json:"server_code"`
	CustomURL   string  `json:"custom_url"`
	Threads     int     `json:"threads"`
	RateMbps    float64 `json:"rate_mbps"`
	DurationSec int     `json:"duration_sec"`
	TargetMB    int     `json:"target_mb"`
	Iface       string  `json:"iface"`
}

func (n *Netload) Start(q netloadStartReq) (M, error) {
	if math.IsNaN(q.RateMbps) || math.IsInf(q.RateMbps, 0) {
		return nil, bad("rate_mbps inválido (não finito).")
	}
	var targetURL, code, label, ip string
	if rawCustom := strings.TrimSpace(q.CustomURL); rawCustom != "" {
		var err error
		targetURL, label, err = validateNetloadCustomURL(rawCustom)
		if err != nil {
			return nil, err
		}
		code = "custom"
	} else {
		srv := findNetloadServer(q.ServerCode)
		targetURL, code, label, ip = srv.URL, srv.Code, srv.Label, srv.IP
	}
	iface := strings.TrimSpace(q.Iface)
	if iface != "" && !reNetloadIface.MatchString(iface) {
		return nil, bad("Interface inválida: '%s'.", iface)
	}
	if err := n.ensureDeployed(); err != nil {
		return nil, err
	}

	thr := max(1, min(32, q.Threads))
	rate := max(0.0, min(10000.0, q.RateMbps))
	dur := max(0, min(86400, q.DurationSec))
	tmb := max(0, min(1048576, q.TargetMB))

	args := []string{
		n.binPath, "--daemon",
		"--url", targetURL,
		"--code", code,
		"--label", label,
		"--threads", strconv.Itoa(thr),
		"--rate", fmt.Sprintf("%.2f", rate),
		"--duration", strconv.Itoa(dur),
		"--target-mb", strconv.Itoa(tmb),
	}
	if ip != "" {
		args = append(args, "--ip", ip)
	}
	if iface != "" {
		args = append(args, "--iface", iface)
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shArg(a)
	}
	out, err := n.sh.Run(strings.Join(quoted, " ")+" 2>&1", 10*time.Second)
	if err != nil {
		return nil, err
	}
	alreadyRunning := false
	sawOK := false
	for _, ln := range lines(out) {
		s := strings.TrimSpace(ln)
		if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
			var j M
			if json.Unmarshal([]byte(s), &j) == nil {
				if okv, has := j["ok"].(bool); has && !okv {
					return nil, fmt.Errorf("nx_netload falhou: %v", j["error"])
				}
				sawOK = true
				alreadyRunning = boolean(j["already_running"])
			}
		}
	}
	if !sawOK {
		return nil, fmt.Errorf("nx_netload não confirmou inicialização: %s", or(strings.TrimSpace(out), "saída vazia"))
	}
	time.Sleep(350 * time.Millisecond)
	st, err := n.Status()
	if err != nil {
		return nil, err
	}
	st["already_running"] = alreadyRunning
	return st, nil
}

type netloadControlReq struct {
	Pause     *bool    `json:"pause"`
	RateMbps  *float64 `json:"rate_mbps"`
	Threads   *int     `json:"threads"`
	ExtendSec *int     `json:"extend_sec"`
	Stop      bool     `json:"stop"`
}

func buildNetloadControlSpec(q netloadControlReq) (string, error) {
	var parts []string
	if q.Stop {
		parts = append(parts, "stop=1")
	}
	if q.Pause != nil {
		parts = append(parts, "pause="+bit(*q.Pause))
	}
	if q.RateMbps != nil {
		if math.IsNaN(*q.RateMbps) || math.IsInf(*q.RateMbps, 0) {
			return "", bad("rate_mbps inválido (não finito).")
		}
		parts = append(parts, fmt.Sprintf("rate_mbps=%.2f", max(0.0, min(10000.0, *q.RateMbps))))
	}
	if q.Threads != nil {
		parts = append(parts, fmt.Sprintf("threads=%d", max(1, min(32, *q.Threads))))
	}
	if q.ExtendSec != nil && *q.ExtendSec > 0 {
		parts = append(parts, fmt.Sprintf("extend_sec=%d", min(86400, *q.ExtendSec)))
	}
	return strings.Join(parts, ";"), nil
}

func (n *Netload) Control(q netloadControlReq) (M, error) {
	spec, err := buildNetloadControlSpec(q)
	if err != nil {
		return nil, err
	}
	if spec != "" {
		out, err := n.sh.Run(n.binPath+" --ctl "+shArg(spec)+" 2>&1", 5*time.Second)
		if err != nil {
			return nil, err
		}
		if strings.Contains(strings.ReplaceAll(out, " ", ""), `"ok":false`) {
			return nil, fmt.Errorf("nx_netload --ctl falhou: %s", strings.TrimSpace(out))
		}
	}
	if q.Stop {
		for range 12 {
			time.Sleep(250 * time.Millisecond)
			st, err := n.Status()
			if err == nil && !boolean(st["running"]) {
				return st, nil
			}
		}
		_, _ = n.sh.Run(fmt.Sprintf(
			`%s if [ -f %s ]; then P=$(cat %s 2>/dev/null); if is_nl_pid "$P"; then kill -TERM "$P" 2>/dev/null || true; fi; fi`,
			safeNetloadPidAliveSh, remoteNetloadPID, remoteNetloadPID,
		), 4*time.Second)
		time.Sleep(500 * time.Millisecond)
		return n.Status()
	}
	time.Sleep(250 * time.Millisecond)
	return n.Status()
}

func (n *Netload) ResetIdle() (M, error) {
	cmd := fmt.Sprintf(
		`%s ALIVE=0; if [ -f %s ]; then P=$(cat %s 2>/dev/null); if is_nl_pid "$P"; then ALIVE=1; fi; fi; if [ "$ALIVE" = "0" ]; then rm -f %s; echo RESET_OK; else echo STILL_RUNNING; fi`,
		safeNetloadPidAliveSh, remoteNetloadPID, remoteNetloadPID, remoteNetloadState,
	)
	out, err := n.sh.Run(cmd, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if strings.Contains(out, "STILL_RUNNING") {
		return n.Status()
	}
	return emptyNetloadState(), nil
}
