package main

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOptionalSaltedPINAndWizard(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(st, NewModem(&simRouter{}), &fakeDM{})
	if err != nil {
		t.Fatal(err)
	}
	s.tmp = t.TempDir()
	h := httptest.NewServer(s.Handler())
	t.Cleanup(h.Close)

	// 1. Fresh install without PIN: authorized without PIN, pin_setup_pending=true
	code, b := call(t, h, "GET", "/api/auth/check", "", "")
	if code != 200 || !strings.Contains(b, `"pin_required":false`) || !strings.Contains(b, `"authorized":true`) || !strings.Contains(b, `"pin_setup_pending":true`) {
		t.Fatalf("fresh auth check: %d %s", code, b)
	}
	code, b = call(t, h, "GET", "/api/bootstrap", "", "")
	if code != 200 || !strings.Contains(b, `"ui_pin":""`) || !strings.Contains(b, `"pin_setup_pending":true`) {
		t.Fatalf("fresh bootstrap: %d %s", code, b)
	}

	// 2. User skips PIN in first-run wizard
	code, _ = call(t, h, "POST", "/api/settings", "", `{"pin_setup_done":true}`)
	if code != 200 {
		t.Fatalf("skip pin wizard: %d", code)
	}
	code, b = call(t, h, "GET", "/api/auth/check", "", "")
	if code != 200 || !strings.Contains(b, `"pin_setup_pending":false`) || !strings.Contains(b, `"pin_required":false`) {
		t.Fatalf("after skip wizard: %d %s", code, b)
	}

	// 3. User sets PIN -> stored as PBKDF2-SHA256 hash, never plaintext
	code, _ = call(t, h, "POST", "/api/settings", "", `{"ui_pin":"4321"}`)
	if code != 200 {
		t.Fatalf("set pin: %d", code)
	}
	cfg := st.Get()
	if cfg.PIN != "" || !strings.HasPrefix(cfg.PINHash, "pbkdf2-sha256$") {
		t.Fatalf("expected salted PBKDF2 hash and empty plaintext PIN, got pin=%q hash=%q", cfg.PIN, cfg.PINHash)
	}
	if code, _ = call(t, h, "GET", "/api/bootstrap", "", ""); code != 401 {
		t.Fatalf("expected 401 without PIN, got %d", code)
	}
	if code, _ = call(t, h, "GET", "/api/bootstrap", "4321", ""); code != 200 {
		t.Fatalf("expected 200 with valid PIN, got %d", code)
	}

	// 4. User removes PIN via empty ui_pin
	if code, _ = call(t, h, "POST", "/api/settings", "4321", `{"ui_pin":""}`); code != 200 {
		t.Fatalf("remove pin: %d", code)
	}
	if code, _ = call(t, h, "GET", "/api/bootstrap", "", ""); code != 200 {
		t.Fatalf("expected 200 after removing PIN, got %d", code)
	}
}

func TestDualHTTPSAndHTTPOnSinglePort(t *testing.T) {
	dir := t.TempDir()
	tlsCfg, info, err := ensureTLS(dir, []string{"192.168.1.1"})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Enabled || info.Fingerprint == "" || info.SPKIPinB64 == "" || len(info.CertPEM) == 0 {
		t.Fatalf("incomplete TLSInfo: %+v", info)
	}
	// Reloading should reuse existing cert without regenerating
	_, info2, err := ensureTLS(dir, []string{"192.168.1.1"})
	if err != nil || info2.Fingerprint != info.Fingerprint {
		t.Fatalf("expected cert reuse: err=%v fp1=%s fp2=%s", err, info.Fingerprint, info2.Fingerprint)
	}

	st, err := openStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(st, NewModem(&simRouter{}), &fakeDM{})
	if err != nil {
		t.Fatal(err)
	}
	s.tlsInfo = info

	rawLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dl := newDualListener(rawLn, tlsCfg)
	hs := &http.Server{Handler: s.Handler()}
	go hs.Serve(dl)
	t.Cleanup(func() { hs.Close() })

	addr := rawLn.Addr().String()

	// Plain HTTP on same port works
	resHTTP, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("HTTP healthz failed: %v", err)
	}
	bHTTP, _ := io.ReadAll(resHTTP.Body)
	resHTTP.Body.Close()
	if resHTTP.StatusCode != 200 || !strings.HasPrefix(string(bHTTP), "nx-router ok") {
		t.Fatalf("unexpected HTTP healthz: %d %q", resHTTP.StatusCode, bHTTP)
	}

	// HTTPS TLS 1.3 on exact same port works
	httpsCli := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	resHTTPS, err := httpsCli.Get("https://" + addr + "/api/tls/info")
	if err != nil {
		t.Fatalf("HTTPS /api/tls/info failed: %v", err)
	}
	bHTTPS, _ := io.ReadAll(resHTTPS.Body)
	resHTTPS.Body.Close()
	if resHTTPS.StatusCode != 200 || !strings.Contains(string(bHTTPS), info.SPKIPinB64) {
		t.Fatalf("unexpected HTTPS tls info: %d %s", resHTTPS.StatusCode, bHTTPS)
	}
}

func TestWebSocketStateSyncBroadcast(t *testing.T) {
	_, _, h := newTest(t)
	_, r := dialWS(t, h, testPIN)

	// Trigger a settings change from another client -> WS must receive state_sync immediately
	code, _ := call(t, h, "POST", "/api/settings", testPIN, `{"status_led_phone":false,"tls_force_https":true}`)
	if code != 200 {
		t.Fatalf("settings update failed: %d", code)
	}

	op, p := readFrame(t, r)
	if op != 1 {
		t.Fatalf("expected text frame, got op=%d", op)
	}
	var msg struct {
		Type     string `json:"type"`
		Reason   string `json:"reason"`
		Settings struct {
			StatusLedPhone string `json:"status_led_phone"`
			TLSForceHTTPS  string `json:"tls_force_https"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(p, &msg); err != nil {
		t.Fatalf("unmarshal state_sync: %v (%s)", err, p)
	}
	if msg.Type != "state_sync" || msg.Reason != "settings" || msg.Settings.StatusLedPhone != "0" || msg.Settings.TLSForceHTTPS != "1" {
		t.Fatalf("unexpected state_sync payload: %+v", msg)
	}
}

type acsPrivacyDM struct {
	written map[string]map[string]string
}

func (a *acsPrivacyDM) DM(oid, op string, d Fields) (M, error) {
	if op == "go" {
		if oid == "DEV2_MANAGEMENT_SERVER" {
			return M{"success": true, "errorcode": float64(0), "data": M{
				"enableCWMP": "1", "periodicInformEnable": "0", "upgradesManaged": "0",
				"URL": "http://10.210.0.1:7547/tr069",
			}}, nil
		}
		return M{"success": true, "errorcode": float64(0), "data": M{"enable": "1"}}, nil
	}
	if op == "so" {
		if a.written == nil {
			a.written = map[string]map[string]string{}
		}
		m := map[string]string{}
		for _, f := range d {
			m[f.K] = text(f.V)
		}
		a.written[oid] = m
	}
	return M{"success": true, "errorcode": float64(0), "data": M{}}, nil
}

func (a *acsPrivacyDM) Session(g func(dmFunc)) { g(a.DM) }

func TestPrivacyPreservesNxAcsCWMP(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	dm := &acsPrivacyDM{}
	sys := NewSuites(NewModem(&simRouter{}), dm, st)
	res, err := sys.privacyOff()
	if err != nil {
		t.Fatal(err)
	}
	if !boolean(res["acs_preserved"]) {
		t.Fatalf("expected acs_preserved=true, got %+v", res)
	}
	ms := dm.written["DEV2_MANAGEMENT_SERVER"]
	if ms["enableCWMP"] != "1" || ms["periodicInformEnable"] != "0" || ms["upgradesManaged"] != "0" {
		t.Fatalf("DEV2_MANAGEMENT_SERVER should preserve enableCWMP=1 for nx-acs, got %+v", ms)
	}
	if dm.written["FW_CHECK"]["enable"] != "0" || dm.written["DEV2_BULKDATA"]["enable"] != "0" {
		t.Fatalf("other telemetry OIDs must still be disabled: %+v", dm.written)
	}
}
