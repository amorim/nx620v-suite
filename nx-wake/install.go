package main

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	defaultRepo      = "londresarthur/nx620v-suite"
	routerAssetName  = "nx-router-linux-arm64"
	minDataFreeKB    = 35 * 1024
	maxRouterBinSize = 48 << 20
)

var (
	reTagVer    = regexp.MustCompile(`^(?:nx-router-)?v?(\d+)\.(\d+)\.(\d+)(?:-(\d+))?$`)
	reSHA256    = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	errNotFound = errors.New("nx-router nao instalado em /data/nx-router/")
)

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
	Size               int64  `json:"size"`
}

type releaseInfo struct {
	TagName string         `json:"tag_name"`
	Draft   bool           `json:"draft"`
	Assets  []releaseAsset `json:"assets"`
}

// detectGatewayHost probes local /24 gateways (plus 192.168.1.1) in parallel to locate
// an NX620v automatically (either already running nx-router :8620 or responding to /cgi/getGDPRParm).
func detectGatewayHost(port int) string {
	seen := map[string]bool{}
	var candidates []string
	add := func(ip string) {
		if ip != "" && !seen[ip] {
			seen[ip] = true
			candidates = append(candidates, ip)
		}
	}
	add("192.168.1.1")
	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				ip4 := ipNet.IP.To4()
				if ip4 == nil || !ip4.IsPrivate() {
					continue
				}
				// Typical LAN gateway is x.x.x.1
				gw := net.IPv4(ip4[0], ip4[1], ip4[2], 1).String()
				add(gw)
			}
		}
	}
	add("192.168.0.1")

	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()

	found := make(chan string, len(candidates))
	var wg sync.WaitGroup
	for _, host := range candidates {
		wg.Add(1)
		go func(h string) {
			defer wg.Done()
			if probeHealth(h, port, 500*time.Millisecond) || probeTPLinkGDPR(ctx, h) {
				select {
				case found <- h:
				default:
				}
			}
		}(host)
	}
	go func() {
		wg.Wait()
		close(found)
	}()

	if h, ok := <-found; ok && h != "" {
		return h
	}
	return "192.168.1.1"
}

func probeTPLinkGDPR(ctx context.Context, host string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+host+"/cgi/getGDPRParm", strings.NewReader(""))
	if err != nil {
		return false
	}
	req.Header.Set("Referer", "http://"+host+"/superadmin")
	req.Header.Set("Content-Type", "text/plain")
	cli := &http.Client{Timeout: 650 * time.Millisecond}
	resp, err := cli.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode == 415 {
		return true // TP-Link httpd responding with active session notice
	}
	if resp.StatusCode != 200 {
		return false
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return strings.Contains(string(b), "var nn=")
}

func parseVerTuple(tag string) ([4]int, string, bool) {
	m := reTagVer.FindStringSubmatch(strings.TrimSpace(tag))
	if m == nil {
		return [4]int{}, "", false
	}
	var t [4]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [4]int{}, "", false
		}
		t[i] = n
	}
	v := fmt.Sprintf("%d.%d.%d", t[0], t[1], t[2])
	if m[4] != "" {
		if n, err := strconv.Atoi(m[4]); err == nil {
			t[3] = n
			v += "-" + m[4]
		}
	}
	return t, v, true
}

func isNewerTuple(a, b [4]int) bool {
	for i := 0; i < 4; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func parseSumsLine(body, asset string) string {
	for _, ln := range strings.Split(body, "\n") {
		fs := strings.Fields(strings.TrimSpace(ln))
		if len(fs) < 2 {
			continue
		}
		if filepath.Base(strings.TrimPrefix(fs[1], "*")) == asset && reSHA256.MatchString(fs[0]) {
			return strings.ToLower(fs[0])
		}
	}
	return ""
}

func checkELFARM64(data []byte) error {
	if len(data) < 64 || string(data[:4]) != "\x7fELF" || data[4] != 2 || data[5] != 1 || data[18] != 0xb7 || data[19] != 0x00 {
		return errors.New("arquivo nao e um binario ELF AArch64 valido para o NX620v")
	}
	return nil
}

func fetchLatestRouterBinary(ctx context.Context, apiBase, repo string) (ver string, data []byte, shaHex string, err error) {
	if repo == "" {
		repo = defaultRepo
	}
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	cli := &http.Client{Timeout: 30 * time.Second}
	url := strings.TrimRight(apiBase, "/") + "/repos/" + repo + "/releases?per_page=15"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", nil, "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "nx-wake/"+version)

	resp, err := cli.Do(req)
	if err != nil {
		return "", nil, "", fmt.Errorf("falha ao consultar GitHub Releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", nil, "", fmt.Errorf("GitHub Releases retornou HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", nil, "", err
	}
	var rels []releaseInfo
	if err := json.Unmarshal(raw, &rels); err != nil {
		return "", nil, "", err
	}

	var bestT [4]int
	var bestVer string
	var bestBin, bestSums *releaseAsset
	for i := range rels {
		r := &rels[i]
		if r.Draft {
			continue
		}
		tup, v, ok := parseVerTuple(r.TagName)
		if !ok {
			continue
		}
		var bA, sA *releaseAsset
		for j := range r.Assets {
			switch r.Assets[j].Name {
			case routerAssetName:
				bA = &r.Assets[j]
			case "SHA256SUMS.txt":
				sA = &r.Assets[j]
			}
		}
		if bA == nil {
			continue
		}
		if bestBin == nil || isNewerTuple(tup, bestT) {
			bestT, bestVer, bestBin, bestSums = tup, v, bA, sA
		}
	}
	if bestBin == nil {
		return "", nil, "", fmt.Errorf("nenhuma release com %s encontrada em %s (use --file para instalacao offline)", routerAssetName, repo)
	}

	wantSHA := ""
	if strings.HasPrefix(strings.ToLower(bestBin.Digest), "sha256:") {
		c := strings.ToLower(strings.TrimPrefix(bestBin.Digest, "sha256:"))
		if reSHA256.MatchString(c) {
			wantSHA = c
		}
	}
	if wantSHA == "" && bestSums != nil && bestSums.BrowserDownloadURL != "" {
		sReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, bestSums.BrowserDownloadURL, nil)
		sReq.Header.Set("User-Agent", "nx-wake/"+version)
		if sResp, serr := cli.Do(sReq); serr == nil {
			sb, _ := io.ReadAll(io.LimitReader(sResp.Body, 256<<10))
			sResp.Body.Close()
			wantSHA = parseSumsLine(string(sb), routerAssetName)
		}
	}
	if wantSHA == "" {
		return "", nil, "", errors.New("release sem SHA-256 verificavel; instalacao abortada por seguranca")
	}

	fmt.Printf("Baixando nx-router v%s de %s...\n", bestVer, repo)
	dlCli := &http.Client{Timeout: 3 * time.Minute}
	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, bestBin.BrowserDownloadURL, nil)
	if err != nil {
		return "", nil, "", err
	}
	dlReq.Header.Set("User-Agent", "nx-wake/"+version)
	dlResp, err := dlCli.Do(dlReq)
	if err != nil {
		return "", nil, "", fmt.Errorf("falha ao baixar %s: %w", routerAssetName, err)
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode != 200 {
		return "", nil, "", fmt.Errorf("download retornou HTTP %d", dlResp.StatusCode)
	}
	data, err = io.ReadAll(io.LimitReader(dlResp.Body, maxRouterBinSize+1))
	if err != nil {
		return "", nil, "", err
	}
	if len(data) > maxRouterBinSize {
		return "", nil, "", errors.New("binario excede o limite de tamanho")
	}
	if err := checkELFARM64(data); err != nil {
		return "", nil, "", err
	}
	sum := sha256.Sum256(data)
	gotSHA := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotSHA, wantSHA) {
		return "", nil, "", fmt.Errorf("SHA-256 divergente (baixado %s, esperado %s)", gotSHA[:12], wantSHA[:12])
	}
	return bestVer, data, gotSHA, nil
}

func dialSSHClient(ctx context.Context, host string, sshPort int, user, pass string, timeout time.Duration) (*ssh.Client, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(sshPort))
	var d net.Dialer
	d.Timeout = 2500 * time.Millisecond
	conn, err := d.DialContext(ctx, "tcp4", addr)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	sshCfg := &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{
			ssh.Password(pass),
			ssh.KeyboardInteractive(func(u, instr string, qs []string, echos []bool) ([]string, error) {
				ans := make([]string, len(qs))
				for i := range qs {
					ans[i] = pass
				}
				return ans, nil
			}),
		},
		HostKeyAlgorithms: []string{
			ssh.KeyAlgoED25519,
			ssh.KeyAlgoRSASHA512,
			ssh.KeyAlgoRSASHA256,
			ssh.KeyAlgoRSA,
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         8 * time.Second,
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, sshCfg)
	if err != nil {
		conn.Close()
		if isSSHAuthFailure(err) {
			return nil, fmt.Errorf("%w: %v", errAuthRejected, err)
		}
		return nil, fmt.Errorf("autenticacao SSH falhou: %w", err)
	}
	return ssh.NewClient(c, chans, reqs), nil
}

func runShellOnClient(ctx context.Context, client *ssh.Client, script string, timeout time.Duration) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()

	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	stdin, err := sess.StdinPipe()
	if err != nil {
		return "", err
	}
	if err := sess.Shell(); err != nil {
		return "", err
	}
	if _, err := io.WriteString(stdin, script); err != nil {
		return "", err
	}
	_ = stdin.Close()

	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case <-done:
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(timeout):
		return "", errors.New("timeout aguardando execucao no roteador")
	}
	return strings.ReplaceAll(stdout.String(), "\r", ""), nil
}

func runSSHShellScript(ctx context.Context, host string, sshPort int, user, pass, script string, timeout time.Duration) (string, error) {
	client, err := dialSSHClient(ctx, host, sshPort, user, pass, timeout)
	if err != nil {
		return "", err
	}
	defer client.Close()
	return runShellOnClient(ctx, client, script, timeout)
}

// compressZipSingle builds a minimal PKZIP 2.0 single-entry archive with flags=0x0000
// (no data descriptor), because BusyBox unzip on the NX620v rejects flag bit 3 (0x0008).
func compressZipSingle(entryName string, data []byte) ([]byte, error) {
	var comp bytes.Buffer
	comp.Grow(len(data) / 2)
	fw, err := flate.NewWriter(&comp, flate.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := fw.Write(data); err != nil {
		return nil, err
	}
	if err := fw.Close(); err != nil {
		return nil, err
	}

	compBytes := comp.Bytes()
	crc := crc32.ChecksumIEEE(data)
	nameBytes := []byte(entryName)
	compLen := uint32(len(compBytes))
	rawLen := uint32(len(data))
	nameLen := uint16(len(nameBytes))

	var out bytes.Buffer
	out.Grow(30 + len(nameBytes) + len(compBytes) + 46 + len(nameBytes) + 22)

	// Local File Header (flags = 0x0000, method = 8 deflate)
	var lfh [30]byte
	binary.LittleEndian.PutUint32(lfh[0:4], 0x04034b50)
	binary.LittleEndian.PutUint16(lfh[4:6], 20)
	binary.LittleEndian.PutUint16(lfh[6:8], 0)
	binary.LittleEndian.PutUint16(lfh[8:10], 8)
	binary.LittleEndian.PutUint32(lfh[14:18], crc)
	binary.LittleEndian.PutUint32(lfh[18:22], compLen)
	binary.LittleEndian.PutUint32(lfh[22:26], rawLen)
	binary.LittleEndian.PutUint16(lfh[26:28], nameLen)
	out.Write(lfh[:])
	out.Write(nameBytes)
	out.Write(compBytes)

	cdOffset := uint32(out.Len())

	// Central Directory File Header
	var cdh [46]byte
	binary.LittleEndian.PutUint32(cdh[0:4], 0x02014b50)
	binary.LittleEndian.PutUint16(cdh[4:6], 20)
	binary.LittleEndian.PutUint16(cdh[6:8], 20)
	binary.LittleEndian.PutUint16(cdh[8:10], 0)
	binary.LittleEndian.PutUint16(cdh[10:12], 8)
	binary.LittleEndian.PutUint32(cdh[16:20], crc)
	binary.LittleEndian.PutUint32(cdh[20:24], compLen)
	binary.LittleEndian.PutUint32(cdh[24:28], rawLen)
	binary.LittleEndian.PutUint16(cdh[28:30], nameLen)
	out.Write(cdh[:])
	out.Write(nameBytes)

	cdSize := uint32(out.Len()) - cdOffset

	// End of Central Directory Record
	var eocd [22]byte
	binary.LittleEndian.PutUint32(eocd[0:4], 0x06054b50)
	binary.LittleEndian.PutUint16(eocd[8:10], 1)
	binary.LittleEndian.PutUint16(eocd[10:12], 1)
	binary.LittleEndian.PutUint32(eocd[12:16], cdSize)
	binary.LittleEndian.PutUint32(eocd[16:20], cdOffset)
	out.Write(eocd[:])

	return out.Bytes(), nil
}

func readScpAck(r *bufio.Reader) error {
	b, err := r.ReadByte()
	if err != nil {
		return fmt.Errorf("falha ao ler resposta do scp: %w", err)
	}
	switch b {
	case 0:
		return nil
	case 1, 2:
		msg, _ := r.ReadString('\n')
		return fmt.Errorf("scp retornou erro: %s", strings.TrimSpace(msg))
	default:
		return fmt.Errorf("resposta inesperada do scp (0x%02x)", b)
	}
}

// scpUploadOnClient streams raw binary bytes over a non-PTY Dropbear shell via `scp -t`.
func scpUploadOnClient(ctx context.Context, client *ssh.Client, remotePath string, payload []byte, onProgress func(sent, total int64)) error {
	sess, err := client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()

	stdout, err := sess.StdoutPipe()
	if err != nil {
		return err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		return err
	}
	if err := sess.Shell(); err != nil {
		return err
	}

	br := bufio.NewReaderSize(stdout, 4096)
	const readyMarker = "__NX_SCP_READY__"
	if _, err := io.WriteString(stdin, "echo \"__NX_SCP\"\"_READY__\"\n"); err != nil {
		return err
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return fmt.Errorf("falha ao sincronizar shell para scp: %w", err)
		}
		if strings.TrimRight(line, "\r\n") == readyMarker {
			break
		}
	}

	if _, err := fmt.Fprintf(stdin, "export PATH=/sbin:/usr/sbin:/bin:/usr/bin\nscp -t %s\n", remotePath); err != nil {
		return err
	}
	if err := readScpAck(br); err != nil {
		return err
	}

	fname := path.Base(remotePath)
	if _, err := fmt.Fprintf(stdin, "C0644 %d %s\n", len(payload), fname); err != nil {
		return err
	}
	if err := readScpAck(br); err != nil {
		return err
	}

	total := int64(len(payload))
	var sent int64
	const step = 32 * 1024
	for offset := 0; offset < len(payload); offset += step {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := offset + step
		if end > len(payload) {
			end = len(payload)
		}
		n, err := stdin.Write(payload[offset:end])
		sent += int64(n)
		if onProgress != nil {
			onProgress(sent, total)
		}
		if err != nil {
			return fmt.Errorf("erro durante transferencia scp: %w", err)
		}
	}
	if _, err := stdin.Write([]byte{0}); err != nil {
		return err
	}
	if err := readScpAck(br); err != nil {
		return err
	}
	_ = stdin.Close()
	return nil
}

// installRouterOnDevice uploads nx-router (from localFile or GitHub Releases) to /data/nx-router/
// over native Go SSH (fast ZIP + raw SCP stream with base64 fallback) + SHA-256 verification
// and runs atomic `install` + RAM watchdog.
func installRouterOnDevice(ctx context.Context, cfg Config, localFile, repo string) error {
	var data []byte
	var shaHex, verLabel string
	var err error
	if localFile != "" {
		data, err = os.ReadFile(localFile)
		if err != nil {
			return fmt.Errorf("nao foi possivel ler %s: %w", localFile, err)
		}
		if err := checkELFARM64(data); err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		shaHex = hex.EncodeToString(sum[:])
		verLabel = filepath.Base(localFile)
	} else {
		verLabel, data, shaHex, err = fetchLatestRouterBinary(ctx, "", repo)
		if err != nil {
			return err
		}
	}

	// Open a single persistent SSH client (waking Dropbear via GDPR if needed)
	client, err := dialSSHClient(ctx, cfg.Host, cfg.SSHPort, cfg.User, cfg.Pass, 3*time.Minute)
	if err != nil && isSSHUnreachable(err) {
		fmt.Printf("Habilitando SSH local em %s para primeira instalacao...\n", cfg.Host)
		if werr := wakeDropbearLAN(ctx, cfg.Host, cfg.User, cfg.Pass, cfg.SSHPort); werr != nil {
			return werr
		}
		time.Sleep(400 * time.Millisecond)
		client, err = dialSSHClient(ctx, cfg.Host, cfg.SSHPort, cfg.User, cfg.Pass, 3*time.Minute)
	}
	if err != nil {
		return err
	}
	defer client.Close()

	probeCmd := "export PATH=/sbin:/usr/sbin:/bin:/usr/bin\necho __NX_CHK_BEGIN__\nuname -m\n[ -x /usr/sbin/mobile_cli ] && echo MODEM=1\ncommand -v scp >/dev/null 2>&1 && echo HAS_SCP=1\ncommand -v unzip >/dev/null 2>&1 && echo HAS_UNZIP=1\ndf -P /data | tail -n 1\necho __NX_CHK_END__\nexit\n"
	out, err := runShellOnClient(ctx, client, probeCmd, 20*time.Second)
	if err != nil {
		return err
	}
	if !strings.Contains(out, "aarch64") || !strings.Contains(out, "MODEM=1") {
		return errors.New("o aparelho em " + cfg.Host + " nao parece ser um TP-Link NX620v")
	}
	for _, ln := range strings.Split(out, "\n") {
		if strings.Contains(ln, "/data") {
			fs := strings.Fields(ln)
			if len(fs) >= 4 {
				if freeKB, err := strconv.Atoi(fs[3]); err == nil && freeKB > 0 && freeKB < minDataFreeKB {
					return fmt.Errorf("espaco insuficiente em /data (%d MB livres; minimo 35 MB)", freeKB/1024)
				}
			}
		}
	}

	hasScp := strings.Contains(out, "HAS_SCP=1")
	hasUnzip := strings.Contains(out, "HAS_UNZIP=1")
	var upOut string
	uploadStart := time.Now()

	printProgress := func(label string, totalBytes int64) func(sent, total int64) {
		lastPct := -1
		t0 := time.Now()
		return func(sent, total int64) {
			if total <= 0 {
				return
			}
			pct := int(sent * 100 / total)
			if pct == lastPct && sent < total {
				return
			}
			lastPct = pct
			elapsed := time.Since(t0).Seconds()
			mbps := 0.0
			if elapsed > 0.05 {
				mbps = (float64(sent) / (1024 * 1024)) / elapsed
			}
			fmt.Printf("\r%s %3d%% (%.1f/%.1f MB · %.1f MB/s)", label, pct, float64(sent)/(1024*1024), float64(totalBytes)/(1024*1024), mbps)
		}
	}

	if hasScp && hasUnzip {
		zipBytes, zerr := compressZipSingle("nx-router.new", data)
		if zerr != nil {
			return fmt.Errorf("falha ao comprimir binario: %w", zerr)
		}
		label := fmt.Sprintf("Enviando nx-router (%s · %.1f MB zip):", verLabel, float64(len(zipBytes))/(1024*1024))
		if err := scpUploadOnClient(ctx, client, "/tmp/nx-router-upload.zip", zipBytes, printProgress(label, int64(len(zipBytes)))); err != nil {
			fmt.Println()
			return fmt.Errorf("falha ao enviar binario via scp: %w", err)
		}
		fmt.Println()
		extractCmd := "export PATH=/sbin:/usr/sbin:/bin:/usr/bin\nmkdir -p /data/nx-router\nrm -f /data/nx-router/nx-router.new\nunzip -o /tmp/nx-router-upload.zip -d /data/nx-router >/dev/null 2>&1\nRC=$?\nrm -f /tmp/nx-router-upload.zip\necho __NX_UZ_RC=${RC}__\nif [ \"$RC\" -eq 0 ]; then echo __NX_SHA__$(openssl dgst -sha256 /data/nx-router/nx-router.new); fi\nexit\n"
		upOut, err = runShellOnClient(ctx, client, extractCmd, 45*time.Second)
		if err != nil {
			return fmt.Errorf("falha ao extrair binario no roteador: %w", err)
		}
	} else if hasScp {
		if _, err := runShellOnClient(ctx, client, "mkdir -p /data/nx-router && rm -f /data/nx-router/nx-router.new\nexit\n", 10*time.Second); err != nil {
			return err
		}
		label := fmt.Sprintf("Enviando nx-router (%s · %.1f MB):", verLabel, float64(len(data))/(1024*1024))
		if err := scpUploadOnClient(ctx, client, "/data/nx-router/nx-router.new", data, printProgress(label, int64(len(data)))); err != nil {
			fmt.Println()
			return fmt.Errorf("falha ao enviar binario via scp: %w", err)
		}
		fmt.Println()
		upOut, err = runShellOnClient(ctx, client, "export PATH=/sbin:/usr/sbin:/bin:/usr/bin\necho __NX_SHA__$(openssl dgst -sha256 /data/nx-router/nx-router.new)\nexit\n", 20*time.Second)
		if err != nil {
			return fmt.Errorf("falha ao verificar SHA-256 no roteador: %w", err)
		}
	} else {
		fmt.Printf("Enviando nx-router (%s · %.2f MB) para /data/nx-router/ no NX620v...\n", verLabel, float64(len(data))/(1024*1024))
		b64Raw := base64.StdEncoding.EncodeToString(data)
		var b64Buf strings.Builder
		b64Buf.Grow(len(b64Raw) + len(b64Raw)/76 + 128)
		for i := 0; i < len(b64Raw); i += 76 {
			end := i + 76
			if end > len(b64Raw) {
				end = len(b64Raw)
			}
			b64Buf.WriteString(b64Raw[i:end])
			b64Buf.WriteByte('\n')
		}

		uploadScript := fmt.Sprintf(
			"export PATH=/sbin:/usr/sbin:/bin:/usr/bin\nmkdir -p /data/nx-router\nopenssl enc -d -base64 > /data/nx-router/nx-router.new <<'NXEOF'\n%sNXEOF\necho __NX_SHA__$(openssl dgst -sha256 /data/nx-router/nx-router.new)\nexit\n",
			b64Buf.String(),
		)
		upOut, err = runShellOnClient(ctx, client, uploadScript, 3*time.Minute)
		if err != nil {
			return fmt.Errorf("falha ao enviar binario para o roteador: %w", err)
		}
	}

	if !strings.Contains(strings.ToLower(upOut), strings.ToLower(shaHex)) {
		_, _ = runShellOnClient(ctx, client, "rm -f /data/nx-router/nx-router.new /tmp/nx-router-upload.zip\nexit\n", 10*time.Second)
		return errors.New("SHA-256 no roteador nao conferiu apos upload; instalacao cancelada")
	}

	fmt.Printf("SHA-256 verificado em %.1fs. Instalando e iniciando nx-router...\n", time.Since(uploadStart).Seconds())
	installScript := `export PATH=/sbin:/usr/sbin:/bin:/usr/bin
echo __NX_INST_BEGIN__
chmod 755 /data/nx-router/nx-router.new
/data/nx-router/nx-router.new install 2>&1
RC=$?
if [ "$RC" -eq 0 ]; then
  if [ ! -f /tmp/nx-router-wd.pid ] || ! kill -0 "$(cat /tmp/nx-router-wd.pid 2>/dev/null)" 2>/dev/null; then
    cat > /tmp/nx-router-wd.sh <<'NXWD'
#!/bin/sh
trap '' HUP
echo $$ > /tmp/nx-router-wd.pid
while true; do
  sleep 30
  /data/nx-router/nx-router status >/dev/null 2>&1 || /data/nx-router/nx-router start >/dev/null 2>&1
done
NXWD
    chmod 700 /tmp/nx-router-wd.sh
    trap '' HUP
    (/bin/sh /tmp/nx-router-wd.sh </dev/null >/dev/null 2>&1 &)
  fi
fi
echo __NX_INST_RC=${RC}__
exit
`
	instOut, err := runShellOnClient(ctx, client, installScript, 45*time.Second)
	if err != nil {
		return fmt.Errorf("falha na instalacao no roteador: %w", err)
	}
	if !strings.Contains(instOut, "__NX_INST_RC=0__") {
		return fmt.Errorf("instalador no roteador retornou erro:\n%s", strings.TrimSpace(instOut))
	}

	for i := 0; i < 30; i++ {
		if probeHealth(cfg.Host, cfg.Port, 1000*time.Millisecond) {
			seedRouterAdminPassIfEmpty(ctx, cfg)
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("nx-router instalado mas nao respondeu em http://%s:%d/healthz", cfg.Host, cfg.Port)
}

// seedRouterAdminPassIfEmpty preenche admin_pass no nx-router recem-instalado caso esteja vazio
// e nenhum PIN esteja ativo, evitando que Wi-Fi/DHCP/WAN/Privacidade TR-181 exijam redigitar a senha.
func seedRouterAdminPassIfEmpty(ctx context.Context, cfg Config) {
	if strings.TrimSpace(cfg.Pass) == "" {
		return
	}
	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	cli := &http.Client{Timeout: 3 * time.Second, Transport: tr}
	for _, scheme := range []string{"http", "https"} {
		base := fmt.Sprintf("%s://%s:%d", scheme, cfg.Host, cfg.Port)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/bootstrap", nil)
		if err != nil {
			continue
		}
		resp, err := cli.Do(req)
		if err != nil {
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return
		}
		var boot struct {
			PinRequired bool `json:"pin_required"`
			Settings    struct {
				AdminPass string `json:"admin_pass"`
			} `json:"settings"`
		}
		if json.Unmarshal(raw, &boot) != nil || boot.PinRequired || strings.TrimSpace(boot.Settings.AdminPass) != "" {
			return
		}
		payload, _ := json.Marshal(map[string]string{"admin_pass": cfg.Pass})
		pReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/settings", bytes.NewReader(payload))
		if err != nil {
			return
		}
		pReq.Header.Set("Content-Type", "application/json")
		pReq.Header.Set("Origin", base)
		if pResp, perr := cli.Do(pReq); perr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(pResp.Body, 4096))
			pResp.Body.Close()
		}
		return
	}
}
