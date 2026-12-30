package main

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

func TestE0IdentityDPDBlobAndGuards(t *testing.T) {
	blob := buildIdentityDPDBlob()
	if len(blob) != 2048 {
		t.Fatalf("expected 2048 bytes, got %d", len(blob))
	}
	for a := 0; a < 4; a++ {
		off := a*0x1C4 + 0x1B0
		if got := binary.LittleEndian.Uint32(blob[off : off+4]); got != 0x00000200 {
			t.Fatalf("antenna %d flat[0] = 0x%x, want 0x200", a, got)
		}
		for i := 1; i < 5; i++ {
			if got := binary.LittleEndian.Uint32(blob[off+i*4 : off+(i+1)*4]); got != 0 {
				t.Fatalf("antenna %d flat[%d] = 0x%x, want 0", a, i, got)
			}
		}
	}

	validDLM := `
mac:[0x00245698]:00000302
mac:[0x0024569c]:00000004
mac:[0x002456a0]:00000008
mac:[0x002456a4]:00000504
mac:[0x002456a8]:00000010
mac:[0x002456ac]:00000020
`
	if !verifyE0DLMRegs(validDLM) {
		t.Fatal("expected valid factory DLM signature to pass")
	}
	unlockedDLM := strings.Replace(validDLM, ":00000020", ":00000000", 1)
	if !verifyE0DLMRegs(unlockedDLM) {
		t.Fatal("expected already-unlocked DLM mask (0x0) to pass")
	}
	badDLM := strings.Replace(validDLM, ":00000302", ":deadbeef", 1)
	if verifyE0DLMRegs(badDLM) {
		t.Fatal("corrupted DLM signature must be rejected")
	}
	badMask := strings.Replace(validDLM, ":00000020", ":000000ff", 1)
	if verifyE0DLMRegs(badMask) {
		t.Fatal("unexpected 5G EPA mask must be rejected")
	}

	var ks strings.Builder
	for i, pair := range e0WantSyms {
		ks.WriteString("ffffff800800000" + string(rune('0'+i)) + " T " + pair[1] + "\t[mt_wifi]\n")
	}
	params, err := parseKallsymsForE0(ks.String())
	if err != nil {
		t.Fatalf("parseKallsymsForE0 failed: %v", err)
	}
	if !strings.Contains(params, "a_put_dev=ffffff8008000000") || !strings.Contains(params, "a_evt_cb=ffffff8008000009") {
		t.Fatalf("unexpected params: %s", params)
	}
	if _, err := parseKallsymsForE0("ffffff8008000000 T RtmpOSNetDeviceRefPut\n"); err == nil {
		t.Fatal("expected error when kallsyms is missing symbols")
	}
}

func TestEmbeddedHelperBinsReadable(t *testing.T) {
	nl, err := readEmbeddedGzip("bin/nx_netload.gz")
	if err != nil || len(nl) < 10000 || string(nl[:4]) != "\x7fELF" {
		t.Fatalf("embedded nx_netload.gz invalid: len=%d err=%v", len(nl), err)
	}
	sp, err := readEmbeddedGzip("bin/nx_speedd.gz")
	if err != nil || len(sp) < 10000 || string(sp[:4]) != "\x7fELF" {
		t.Fatalf("embedded nx_speedd.gz invalid: len=%d err=%v", len(sp), err)
	}
	ko, abi, err := loadE0BridgeAndABI("")
	if err != nil {
		t.Fatalf("embedded E0 module/ABI missing or invalid: %v", err)
	}
	if len(ko) < 4096 || string(ko[:4]) != "\x7fELF" || ko[4] != 2 || ko[5] != 1 {
		t.Fatalf("embedded nx_precal_bridge.ko is not a valid 64-bit LE ELF (len=%d)", len(ko))
	}
	eType := binary.LittleEndian.Uint16(ko[16:18])
	eMachine := binary.LittleEndian.Uint16(ko[18:20])
	if eType != 1 || eMachine != 183 {
		t.Fatalf("embedded nx_precal_bridge.ko unexpected ELF type=%d machine=%d (want ET_REL=1, EM_AARCH64=183)", eType, eMachine)
	}
	if !bytes.Contains(ko, []byte("vermagic="+abi.Vermagic)) {
		t.Fatalf("embedded nx_precal_bridge.ko missing vermagic %q", abi.Vermagic)
	}
	if abi.N9BuildDate != e0ExpectedN9BuildDate || abi.RefSHA256 == "" || abi.RefMD5 == "" {
		t.Fatalf("embedded nx_precal_abi.json incomplete: %+v", abi)
	}
	for _, forbidden := range []string{"C:\\Users\\", "C:/Users/", "Londero", "AppData"} {
		if bytes.Contains(ko, []byte(forbidden)) {
			t.Fatalf("embedded nx_precal_bridge.ko leaked local path marker %q", forbidden)
		}
	}
}

func TestNetloadCustomURLValidationAndParsing(t *testing.T) {
	u, lbl, err := validateNetloadCustomURL("https://speed.cloudflare.com/__down?bytes=100000000")
	if err != nil || u == "" || lbl != "speed.cloudflare.com" {
		t.Fatalf("expected valid public URL, got u=%q lbl=%q err=%v", u, lbl, err)
	}
	for _, badURL := range []string{
		"",
		"ftp://example.com/file",
		"http://localhost/file",
		"http://router.local/file",
		"http://192.168.1.1/file",
		"http://10.0.0.1/file",
		"http://100.64.0.1/file",
		"http://127.0.0.1:8620/healthz",
		"https://user:pass@example.com/file",
		"https://example.com/a b",
		"https://example.com/a\r\nb",
		"https://example.com/" + strings.Repeat("a", 520),
	} {
		if _, _, err := validateNetloadCustomURL(badURL); err == nil {
			t.Errorf("expected rejection for %q", badURL)
		}
	}

	stAlive := parseNetloadStatus("ALIVE=1\n{\"status\":\"running\",\"current_mbps\":412.5,\"history\":[100,200,412.5]}\n")
	if !boolean(stAlive["running"]) || str(stAlive["status"]) != "running" {
		t.Fatalf("unexpected alive state: %+v", stAlive)
	}
	stDead := parseNetloadStatus("ALIVE=0\n{\"status\":\"running\",\"current_mbps\":412.5,\"active_threads\":8}\n")
	if boolean(stDead["running"]) || str(stDead["status"]) != "stopped" || stDead["current_mbps"] != 0.0 {
		t.Fatalf("stale running PID with ALIVE=0 must transition to stopped: %+v", stDead)
	}
}

type mockNetloadRunner struct {
	cmds []string
}

func (r *mockNetloadRunner) Run(script string, _ time.Duration) (string, error) {
	r.cmds = append(r.cmds, script)
	if strings.Contains(script, "--daemon") {
		return "{\"ok\":true,\"already_running\":false,\"pid\":1234}\n", nil
	}
	if strings.Contains(script, "--ctl") {
		return "{\"ok\":true}\n", nil
	}
	if strings.Contains(script, "RESET_OK") {
		return "RESET_OK\n", nil
	}
	return "ALIVE=1\n{\"status\":\"running\",\"pid\":1234,\"current_mbps\":250.5,\"threads\":8}\n", nil
}

func TestNetloadHTTPRoutes(t *testing.T) {
	s, _, h := newTest(t)
	mr := &mockNetloadRunner{}
	s.nl = &Netload{sh: mr, binPath: s.tmp + "/nx_netload_bin"}

	code, b := call(t, h, "GET", "/api/speedtest/netload/servers", testPIN, "")
	if code != 200 || !strings.Contains(b, `"default_code":"sao"`) || !strings.Contains(b, `"latin-america"`) {
		t.Fatalf("servers: %d %s", code, b)
	}
	code, b = call(t, h, "GET", "/api/speedtest/netload/status", testPIN, "")
	if code != 200 || !strings.Contains(b, `"current_mbps":250.5`) {
		t.Fatalf("status: %d %s", code, b)
	}
	code, b = call(t, h, "POST", "/api/speedtest/netload/start", testPIN, `{"custom_url":"http://192.168.1.1/x"}`)
	if code != 400 {
		t.Fatalf("expected 400 SSRF rejection, got %d %s", code, b)
	}
	code, b = call(t, h, "POST", "/api/speedtest/netload/start", testPIN, `{"server_code":"sao","threads":8,"duration_sec":60}`)
	if code != 200 || !strings.Contains(b, `"ok":true`) {
		t.Fatalf("start: %d %s", code, b)
	}
	code, b = call(t, h, "POST", "/api/speedtest/netload/control", testPIN, `{"pause":true,"rate_mbps":50,"threads":4}`)
	if code != 200 || !strings.Contains(b, `"ok":true`) {
		t.Fatalf("control: %d %s", code, b)
	}
	code, b = call(t, h, "POST", "/api/speedtest/netload/reset", testPIN, "")
	if code != 200 || !strings.Contains(b, `"status":"idle"`) {
		t.Fatalf("reset: %d %s", code, b)
	}
}
