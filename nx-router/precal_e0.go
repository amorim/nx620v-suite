package main

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed all:bin
var binFS embed.FS

const (
	e0RemoteKOPath         = "/tmp/nx_precal_bridge.ko"
	e0RemoteBinPath        = "/tmp/nx_dpd_identity.bin"
	e0ExpectedN9BuildDate  = "20231012183104"
	e05GEPAMaskAddr        = "002456ac"
	e05GEPAMaskFactory     = uint32(0x00000020)
)

var e0WantSyms = [][2]string{
	{"a_put_dev", "RtmpOSNetDeviceRefPut"},
	{"a_get_priv", "RtmpOsGetNetDevPriv"},
	{"a_alloc_msg", "AndesAllocCmdMsg"},
	{"a_init_msg", "AndesInitCmdMsg"},
	{"a_append_msg", "AndesAppendCmdMsg"},
	{"a_chip_tx", "chip_cmd_tx"},
	{"a_rftest", "MtCmdRfTestSwitchMode"},
	{"a_docal", "MtCmdDoCalibration"},
	{"a_temp", "MtCmdGetThermalSensorResult"},
	{"a_evt_cb", "mt_op_evt_rf_test_cb"},
}

var e0DLMTableFixed = []struct {
	addr string
	val  uint32
}{
	{"00245698", 0x00000302},
	{"0024569c", 0x00000004},
	{"002456a0", 0x00000008},
	{"002456a4", 0x00000504},
	{"002456a8", 0x00000010},
}

type e0ABI struct {
	Vermagic    string `json:"vermagic"`
	RefSHA256   string `json:"ref_sha256"`
	RefMD5      string `json:"ref_md5"`
	N9BuildDate string `json:"n9_build_date"`
}

var reMacReg = regexp.MustCompile(`mac:\[0x([0-9a-fA-F]+)\]:([0-9a-fA-F]{8})`)

// buildIdentityDPDBlob builds the 2048-byte pure-identity DPD + unity Flatness FIR blob
// (matching precal_manager.py:build_identity_dpd_blob(bytes(2048))).
func buildIdentityDPDBlob() []byte {
	out := make([]byte, 2048)
	for a := 0; a < 4; a++ {
		base := a * 0x1C4
		// Pure unity Flatness FIR: flat[0] = 0x00000200 (1.0x / 0 dB), flat[1..4] = 0
		binary.LittleEndian.PutUint32(out[base+0x1B0:], 0x00000200)
	}
	return out
}

func readEmbeddedGzip(name string) ([]byte, error) {
	raw, err := binFS.ReadFile(name)
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func loadE0BridgeAndABI(baseDir string) ([]byte, *e0ABI, error) {
	// Allow optional external override in /data/nx-router/nx_precal_bridge.ko + nx_precal_abi.json
	if baseDir != "" {
		if ko, err := os.ReadFile(filepath.Join(baseDir, "nx_precal_bridge.ko")); err == nil && len(ko) > 1024 {
			if rawABI, err := os.ReadFile(filepath.Join(baseDir, "nx_precal_abi.json")); err == nil {
				var abi e0ABI
				if json.Unmarshal(rawABI, &abi) == nil && abi.Vermagic != "" {
					return ko, &abi, nil
				}
			}
		}
	}
	ko, err := readEmbeddedGzip("bin/nx_precal_bridge.ko.gz")
	if err != nil {
		return nil, nil, err
	}
	rawABI, err := binFS.ReadFile("bin/nx_precal_abi.json")
	if err != nil {
		return nil, nil, err
	}
	var abi e0ABI
	if err := json.Unmarshal(rawABI, &abi); err != nil {
		return nil, nil, err
	}
	if abi.Vermagic == "" {
		return nil, nil, errors.New("ABI vermagic vazio")
	}
	return ko, &abi, nil
}

func parseKallsymsForE0(raw string) (string, error) {
	want := map[string]bool{}
	for _, pair := range e0WantSyms {
		want[pair[1]] = true
	}
	found := map[string]string{}
	for _, ln := range strings.Split(raw, "\n") {
		f := strings.Fields(ln)
		if len(f) >= 3 && want[f[2]] {
			found[f[2]] = f[0]
		}
	}
	var parts []string
	var missing []string
	for _, pair := range e0WantSyms {
		addr, ok := found[pair[1]]
		if !ok {
			missing = append(missing, pair[1])
			continue
		}
		parts = append(parts, pair[0]+"="+addr)
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("simbolos ausentes em /proc/kallsyms: %s", strings.Join(missing, ", "))
	}
	return strings.Join(parts, " "), nil
}

func verifyE0DLMRegs(raw string) bool {
	regs := map[string]uint32{}
	for _, g := range reMacReg.FindAllStringSubmatch(raw, -1) {
		addr := strings.ToLower(g[1])
		for len(addr) < 8 {
			addr = "0" + addr
		}
		var v uint32
		if _, err := fmt.Sscanf(g[2], "%x", &v); err == nil {
			regs[addr] = v
		}
	}
	for _, exp := range e0DLMTableFixed {
		got, ok := regs[exp.addr]
		if !ok || got != exp.val {
			return false
		}
	}
	mask, ok := regs[e05GEPAMaskAddr]
	return ok && (mask == e05GEPAMaskFactory || mask == 0)
}

func fileSHA256AndMD5(path string) (string, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	h256 := sha256.New()
	hmd5 := md5.New()
	if _, err := io.Copy(io.MultiWriter(h256, hmd5), f); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(h256.Sum(nil)), hex.EncodeToString(hmd5.Sum(nil)), nil
}

func findLocalMtWifiKO() string {
	candidates := []string{
		"/lib/modules/kmdir/kernel/lib/mt_wifi.ko",
		"/lib/modules/4.19.205/extra/mt_wifi.ko",
		"/lib/modules/4.19.205/mt_wifi.ko",
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	var found string
	for _, root := range []string{"/lib/modules", "/lib"} {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || found != "" {
				return nil
			}
			if !d.IsDir() && d.Name() == "mt_wifi.ko" {
				found = p
			}
			return nil
		})
		if found != "" {
			return found
		}
	}
	return ""
}

// prepareE0Artifacts runs the strict composite fail-safe guard (kernel release, mt_wifi.ko digest,
// N9 build date, 6-word N9 DLM signature, and /proc/kallsyms resolution) and writes
// /tmp/nx_precal_bridge.ko + /tmp/nx_dpd_identity.bin strictly in RAM.
// Returns "" on any mismatch/unavailability so apply160 safely falls back to T4,
// recording the exact reason in w.e0FallbackReason for UI & debug visibility.
func (w *Wifi) prepareE0Artifacts() string {
	setReason := func(r string) string {
		w.e0FallbackReason = r
		if r != "" {
			log.Printf("E0 guard: %s (fallback T4)", r)
		}
		return ""
	}
	if _, err := os.Stat("/proc/kallsyms"); err != nil {
		return setReason("/proc/kallsyms indisponivel")
	}
	koBytes, abi, err := loadE0BridgeAndABI(filepath.Dir(w.st.path))
	if err != nil {
		return setReason("modulo E0/ABI nao disponivel: " + err.Error())
	}
	if abi.N9BuildDate != "" && abi.N9BuildDate != e0ExpectedN9BuildDate {
		return setReason(fmt.Sprintf("n9_build_date divergente (%s)", abi.N9BuildDate))
	}
	// 1. Check live kernel release against vermagic prefix
	relBytes, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return setReason("nao foi possivel ler versao do kernel")
	}
	unameR := strings.TrimSpace(string(relBytes))
	if unameR == "" || !strings.HasPrefix(abi.Vermagic, unameR) {
		return setReason(fmt.Sprintf("kernel %q diverge do vermagic %q", unameR, abi.Vermagic))
	}
	// 2. Verify live mt_wifi.ko cryptographic digest against cached ABI
	mtPath := findLocalMtWifiKO()
	if mtPath == "" {
		return setReason("mt_wifi.ko nao encontrado")
	}
	live256, liveMD5, err := fileSHA256AndMD5(mtPath)
	if err != nil {
		return setReason("erro ao ler mt_wifi.ko: " + err.Error())
	}
	if abi.RefSHA256 != "" && !strings.EqualFold(live256, abi.RefSHA256) {
		return setReason(fmt.Sprintf("mt_wifi.ko SHA-256 divergente (%s… != %s…) — firmware diferente", shortHex(live256, 12), shortHex(abi.RefSHA256, 12)))
	}
	if abi.RefMD5 != "" && !strings.EqualFold(liveMD5, abi.RefMD5) {
		return setReason("mt_wifi.ko MD5 divergente — firmware diferente")
	}
	// 3. Verify 6-word N9 DLM bypass table signature via iwpriv rai0 mac
	var macCmds []string
	for _, e := range e0DLMTableFixed {
		macCmds = append(macCmds, "/usr/sbin/iwpriv rai0 mac "+e.addr)
	}
	macCmds = append(macCmds, "/usr/sbin/iwpriv rai0 mac "+e05GEPAMaskAddr)
	macOut, err := w.m.run(strings.Join(macCmds, "; "), 12)
	if err != nil || !verifyE0DLMRegs(macOut) {
		return setReason("assinatura DLM N9 divergente")
	}
	// 4. Resolve all 10 required kernel symbols from /proc/kallsyms
	ksBytes, err := os.ReadFile("/proc/kallsyms")
	if err != nil {
		return setReason("nao foi possivel ler /proc/kallsyms")
	}
	params, err := parseKallsymsForE0(string(ksBytes))
	if err != nil {
		return setReason(err.Error())
	}
	// 5. Stage bridge .ko and 2048 B pure-identity DPD blob strictly in /tmp (RAM)
	if err := writeAtomic(e0RemoteKOPath, koBytes, 0o600); err != nil {
		return setReason("erro ao gravar " + e0RemoteKOPath + ": " + err.Error())
	}
	if err := writeAtomic(e0RemoteBinPath, buildIdentityDPDBlob(), 0o600); err != nil {
		return setReason("erro ao gravar " + e0RemoteBinPath + ": " + err.Error())
	}
	w.e0FallbackReason = ""
	log.Printf("E0: artefatos preparados em RAM (/tmp) com guarda composta N9/DLM/mt_wifi.ko validada")
	return params
}
