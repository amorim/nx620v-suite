package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAnatelProxyRejectsTraversal(t *testing.T) {
	_, _, h := newTest(t)
	code, _ := call(t, h, "GET", "/api/anatel/cache/archive?file=../secret", testPIN, "")
	if code == 200 {
		t.Fatalf("expected path traversal rejection, got %d", code)
	}
}

func TestSpeedtestStatusHistoryAndLANEndpoints(t *testing.T) {
	s, _, h := newTest(t)
	s.sp.ooklaBin = s.tmp + "/speedtest"
	s.sp.ooklaCA = s.tmp + "/cacert.pem"

	// Status & EULA
	code, b := call(t, h, "GET", "/api/speedtest/status", testPIN, "")
	if code != 200 || !strings.Contains(b, `"lan_mode":"browser"`) {
		t.Fatalf("speedtest status: %d %s", code, b)
	}
	code, b = call(t, h, "POST", "/api/speedtest/eula", testPIN, `{"accepted":true}`)
	if code != 200 || !strings.Contains(b, `"eula_accepted":true`) {
		t.Fatalf("eula: %d %s", code, b)
	}

	// Browser LAN endpoints: ping, dl, ul, record
	code, b = call(t, h, "GET", "/api/speedtest/lan/ping", testPIN, "")
	if code != 200 || !strings.Contains(b, `"ok":true`) {
		t.Fatalf("lan ping: %d %s", code, b)
	}
	code, b = call(t, h, "GET", "/api/speedtest/lan/dl?mb=1", testPIN, "")
	if code != 200 || len(b) != 1024*1024 {
		t.Fatalf("lan dl: %d len=%d", code, len(b))
	}
	code, b = call(t, h, "POST", "/api/speedtest/lan/ul", testPIN, strings.Repeat("A", 128*1024))
	if code != 200 || !strings.Contains(b, `"bytes":131072`) {
		t.Fatalf("lan ul: %d %s", code, b)
	}
	code, b = call(t, h, "POST", "/api/speedtest/lan/record", testPIN, `{"iface":"rai0","dl_mbps":912.5,"ul_mbps":845.2,"ping_ms":2.1,"jitter_ms":0.4,"duration_secs":5,"streams":4,"note":"teste 160mhz"}`)
	if code != 200 || !strings.Contains(b, `"dl_mbps":912.5`) {
		t.Fatalf("lan record: %d %s", code, b)
	}

	// History list, patch note, export CSV & JSON, delete
	code, b = call(t, h, "GET", "/api/speedtest/history?kind=lan", testPIN, "")
	if code != 200 || !strings.Contains(b, `"teste 160mhz"`) {
		t.Fatalf("history list: %d %s", code, b)
	}
	var hist struct {
		Runs []struct{ ID int64 } `json:"runs"`
	}
	_ = json.Unmarshal([]byte(b), &hist)
	if len(hist.Runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(hist.Runs))
	}
	code, _ = call(t, h, "PATCH", "/api/speedtest/history/1", testPIN, `{"note":"atualizada"}`)
	if code != 200 {
		t.Fatalf("patch note: %d", code)
	}
	code, b = call(t, h, "GET", "/api/speedtest/history/export?format=csv", testPIN, "")
	if code != 200 || !strings.Contains(b, "atualizada") || !strings.Contains(b, "912.5") {
		t.Fatalf("export csv: %d %s", code, b)
	}
	code, _ = call(t, h, "DELETE", "/api/speedtest/history/1", testPIN, "")
	if code != 200 {
		t.Fatalf("delete run: %d", code)
	}
	code, b = call(t, h, "GET", "/api/speedtest/history", testPIN, "")
	if code != 200 || !strings.Contains(b, `"runs":[]`) {
		t.Fatalf("history empty after delete: %d %s", code, b)
	}
}

func TestSpeeddStartCmdPositionalArgs(t *testing.T) {
	cmd := speeddStartCmd("/var/tmp/nx_speedd", 5201, "192.168.1.1")
	if strings.Contains(cmd, " -p ") {
		t.Fatalf("nx_speedd does not accept -p flag: %s", cmd)
	}
	if !strings.Contains(cmd, "/var/tmp/nx_speedd 5201 192.168.1.1 180") {
		t.Fatalf("unexpected positional invocation: %s", cmd)
	}
	fallback := speeddStartCmd("/var/tmp/nx_speedd", 0, "")
	if !strings.Contains(fallback, "/var/tmp/nx_speedd 5201 0.0.0.0 180") {
		t.Fatalf("unexpected fallback invocation: %s", fallback)
	}
}
