package main

import (
	"bytes"
	"context"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stubDM struct {
	calls []string
}

func (d *stubDM) DM(oid, op string, f Fields) (M, error) {
	d.calls = append(d.calls, oid+":"+op)
	return M{"success": true, "data": []any{}}, nil
}

func (d *stubDM) Session(fn func(dmFunc)) {
	fn(d.DM)
}

func TestACSTicketExtractAndHPKEEnrollAndKillSwitch(t *testing.T) {
	// Generate real PQC keys (ML-DSA-65 + HPKE ML-KEM-768+X25519)
	mldsaSK, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	hpkeSK, err := hpke.MLKEM768X25519().GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	hpkePub := hpkeSK.PublicKey().Bytes()
	mldsaPub := mldsaSK.PublicKey().Bytes()
	mldsaHash := sha256.Sum256(mldsaPub)

	sig, err := mldsaSK.Sign(nil, append([]byte("nx-acs-enroll-pubkey-v2\n"), hpkePub...), nil)
	if err != nil {
		t.Fatal(err)
	}

	var gotPass string
	var gotConfirm bool
	var gotRevoke bool
	edgeSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/enroll/pubkey":
			_ = json.NewEncoder(w).Encode(acsEnrollPubKeyBundle{
				Version:        2,
				Suite:          "HPKE-MLKEM768X25519-HKDFSHA256-AES256GCM+MLDSA65",
				HPKEPubKeyB64:  base64.RawURLEncoding.EncodeToString(hpkePub),
				MLDSAPubKeyB64: base64.RawURLEncoding.EncodeToString(mldsaPub),
				SignatureB64:   base64.RawURLEncoding.EncodeToString(sig),
			})
		case "/v1/enroll":
			var req struct {
				SealedB64 string `json:"sealed_b64"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			ct, err := base64.RawURLEncoding.DecodeString(req.SealedB64)
			if err != nil {
				http.Error(w, `{"error":"bad sealed"}`, 400)
				return
			}
			plain, err := hpke.Open(hpkeSK, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte(acsHPKEInfo), ct)
			if err != nil {
				http.Error(w, `{"error":"hpke open failed"}`, 400)
				return
			}
			var p map[string]string
			_ = json.Unmarshal(plain, &p)
			if p["invite_code"] != "NXINV-LIVE123" {
				http.Error(w, `{"error":"bad invite"}`, 403)
				return
			}
			gotPass = p["ssh_pass"]
			var bundle acsSignedBundleExact
			bundle.SchemaVersion = 2
			bundle.DeviceUID = "aabbcc112233"
			bundle.Name = p["name"]
			bundle.RevokeToken = "rvk_secret_token"
			bundle.IPSec.RemoteGWAddress = "203.0.113.10"
			bundle.IPSec.RemoteIPAddress = "10.210.0.5"
			bundle.IPSec.PSK = "psk-256bit-value"
			bundle.IPSec.Ph1MyId = "nx-aabbcc112233.nxacs.local"
			bundle.CWMP.URL = "http://10.210.0.5:7547/tr069"
			bundle.SSH.RemoteHost = "10.210.0.5/32"
			bundle.SSH.RemotePort = "22"
			bundle.HTTP.RemoteHost = "10.210.0.5/32"
			bundle.HTTP.RemotePort = "80"
			unsigned, _ := json.Marshal(bundle)
			bSig, _ := mldsaSK.Sign(nil, append([]byte("nx-acs-provision-bundle-v2\n"), unsigned...), nil)
			bundle.SignatureB64 = base64.RawURLEncoding.EncodeToString(bSig)
			_ = json.NewEncoder(w).Encode(bundle)
		case "/v1/enroll/confirm":
			gotConfirm = true
			_, _ = w.Write([]byte(`{"ok":true,"confirmed":true}`))
		case "/v1/revoke":
			gotRevoke = true
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer edgeSrv.Close()

	certSum := sha256.Sum256(edgeSrv.Certificate().Raw)
	ticketObj := acsInviteTicket{
		V:           2,
		Code:        "NXINV-LIVE123",
		EnrollURL:   edgeSrv.URL,
		CertSHA256:  hex.EncodeToString(certSum[:]),
		MLDSASHA256: hex.EncodeToString(mldsaHash[:]),
		ExpiresAt:   time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		Label:       "Casa Teste",
	}
	rawT, _ := json.Marshal(ticketObj)
	link := "https://192.168.1.1:8620/#/enroll?t=" + acsTicketPrefix + base64.RawURLEncoding.EncodeToString(rawT)

	st, err := openStore(filepath.Join(t.TempDir(), "cfg.json"))
	if err != nil {
		t.Fatal(err)
	}
	dm := &stubDM{}
	srv := &Server{store: st, api: dm, clients: map[*client]bool{}}

	// Test enroll via clickable link (also verify /enroll serves SPA index.html)
	recHTML := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recHTML, httptest.NewRequest(http.MethodGet, "/enroll?t=nxinv1.test", nil))
	if recHTML.Code != 200 || !strings.Contains(recHTML.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET /enroll expected 200 text/html, got %d %q", recHTML.Code, recHTML.Header().Get("Content-Type"))
	}
	if _, err := extractACSTicket("nx620v://enroll?t=" + acsTicketPrefix + base64.RawURLEncoding.EncodeToString(rawT) + "&host=192.168.1.1"); err != nil {
		t.Fatalf("extractACSTicket(nx620v://): %v", err)
	}

	rec := httptest.NewRecorder()
	bodyBytes, _ := json.Marshal(M{"ticket": link, "name": "NX Casa", "admin_pass": "RouterPass123!"})
	req := httptest.NewRequest(http.MethodPost, "/api/acs/enroll", bytes.NewReader(bodyBytes))
	srv.acsEnroll(rec, req)
	if rec.Code != 200 {
		t.Fatalf("acsEnroll HTTP %d: %s", rec.Code, rec.Body.String())
	}
	if gotPass != "RouterPass123!" {
		t.Fatalf("decrypted password mismatch: got %q", gotPass)
	}
	if !gotConfirm {
		t.Fatal("expected phase-2 POST /v1/enroll/confirm after applyProvisionBundle")
	}
	if !srv.acsStatus().Enrolled || srv.acsStatus().DeviceUID != "aabbcc112233" {
		t.Fatalf("unexpected acs status after enroll: %+v", srv.acsStatus())
	}
	if !strings.Contains(strings.Join(dm.calls, ","), "DEV2_IPSEC_CFG:ao") {
		t.Fatalf("expected DEV2_IPSEC_CFG:ao call, got %v", dm.calls)
	}

	// Test Kill Switch revoke
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/acs/revoke", bytes.NewReader([]byte("{}")))
	srv.acsRevoke(rec2, req2)
	if rec2.Code != 200 {
		t.Fatalf("acsRevoke HTTP %d: %s", rec2.Code, rec2.Body.String())
	}
	if !gotRevoke {
		t.Fatal("expected remote Kill Switch revoke call to edge")
	}
	if srv.acsStatus().Enrolled {
		t.Fatal("expected acs status enrolled=false after revoke")
	}
}

type stubDMLanIP struct {
	localIP string
	calls   []string
}

func (d *stubDMLanIP) DM(oid, op string, f Fields) (M, error) {
	d.calls = append(d.calls, oid+":"+op)
	if oid == "DEV2_IPSEC_CFG" && op == "gl" {
		return M{"success": true, "data": []any{
			M{"stack": "1,0,0,0,0,0", "connName": "nxacs_aabbcc112233", "localIPAddress": d.localIP},
		}}, nil
	}
	if oid == "DEV2_IPSEC_CFG" && op == "so" {
		for _, kv := range f {
			if kv.K == "localIPAddress" {
				d.localIP = text(kv.V)
			}
		}
		return M{"success": true, "data": []any{}}, nil
	}
	return M{"success": true, "data": []any{}}, nil
}

func (d *stubDMLanIP) Session(fn func(dmFunc)) { fn(d.DM) }

func TestACSAutoRepairLanIPChange(t *testing.T) {
	var gotUID, gotTok, gotNewIP string
	mockEdge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/update-lan-ip" {
			http.NotFound(w, r)
			return
		}
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotUID = req["device_uid"]
		gotTok = req["revoke_token"]
		gotNewIP = req["new_lan_ip"]
		_, _ = w.Write([]byte(`{"ok":true,"router_lan_ip":"` + gotNewIP + `"}`))
	}))
	defer mockEdge.Close()

	st, err := openStore(filepath.Join(t.TempDir(), "cfg.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Set(map[string]string{
		"acs_enrolled":     "1",
		"acs_device_uid":   "aabbcc112233",
		"acs_device_name":  "NX Casa",
		"acs_mgmt_ip":      mockEdge.URL,
		"acs_lan_ip":       "192.168.1.1",
		"acs_revoke_token": "rvk_secret_token",
	})
	dm := &stubDMLanIP{localIP: "192.168.1.1"}
	srv := &Server{store: st, api: dm, clients: map[*client]bool{}}

	prevDetect := detectLanIPv4
	defer func() { detectLanIPv4 = prevDetect }()
	detectLanIPv4 = func() string { return "192.168.50.1" }

	changed, err := srv.reconcileACSLanIP(context.Background())
	if err != nil {
		t.Fatalf("reconcileACSLanIP failed: %v", err)
	}
	if !changed {
		t.Fatal("expected changed=true on LAN IP drift")
	}
	if gotUID != "aabbcc112233" || gotTok != "rvk_secret_token" || gotNewIP != "192.168.50.1" {
		t.Fatalf("unexpected remote payload: uid=%q tok=%q ip=%q", gotUID, gotTok, gotNewIP)
	}
	if dm.localIP != "192.168.50.1" {
		t.Fatalf("expected local DEV2_IPSEC_CFG localIPAddress=192.168.50.1, got %q", dm.localIP)
	}
	if srv.acsStatus().LanIP != "192.168.50.1" {
		t.Fatalf("expected store acs_lan_ip=192.168.50.1, got %q", srv.acsStatus().LanIP)
	}

	// Second call with same IP must be a zero-op
	changed2, err := srv.reconcileACSLanIP(context.Background())
	if err != nil || changed2 {
		t.Fatalf("expected no-op on matching IP, got changed=%v err=%v", changed2, err)
	}
}

func TestStabilizeEthPortsSuppressesMDIORaceFlicker(t *testing.T) {
	bridge := "port=1 dev=eth0.3 group=37 iso=0\nport=2 dev=eth0.4 group=37 iso=0\n"
	// Simulated MDIO race: phy_status erroneously reports link=1 on eth0.3 & eth0.4 while carrier=0
	spuriousPhy := "0 1 1 0 0\n10M 10M 10M 10M 10M\nHD HD HD HD HD\n"
	ports := stabilizeEthPorts(parseEthPorts(spuriousPhy, bridge, "link:1\nspeed:1000\nduplex:1\n"), nil, func(dev string) (bool, bool) {
		return false, true // both LAN ports unplugged in sysfs carrier
	})
	if boolean(ports[0]["up"]) || boolean(ports[1]["up"]) {
		t.Fatalf("expected spurious MDIO link=1 to be suppressed when carrier=0: %+v", ports)
	}
	if !boolean(ports[2]["up"]) {
		t.Fatalf("expected eth1 (2.5G) to remain up: %+v", ports[2])
	}

	// Simulated MDIO false-negative while genuinely plugged in (carrier=1): preserves previous speed
	prev := []M{{"id": "lan1", "up": true, "speed": "1000Mb/s", "speed_short": "1G", "speed_mbps": 1000, "duplex": "Full"}}
	dropPhy := "0 0 0 0 0\n10M 10M 10M 10M 10M\nHD HD HD HD HD\n"
	ports2 := stabilizeEthPorts(parseEthPorts(dropPhy, bridge, ""), prev, func(dev string) (bool, bool) {
		return dev == "eth0.3", true
	})
	if !boolean(ports2[0]["up"]) || ports2[0]["speed_short"] != "1G" {
		t.Fatalf("expected plugged LAN 1 to stay up at 1G on MDIO race: %+v", ports2[0])
	}
	if boolean(ports2[1]["up"]) {
		t.Fatalf("expected unplugged LAN 2 to stay down: %+v", ports2[1])
	}
}

func TestACSAutoReapplyOnBoot(t *testing.T) {
	prevDelay, prevRetry := bootAutoApplyDelay, bootAutoRetryDelay
	bootAutoApplyDelay, bootAutoRetryDelay = 0, 0
	defer func() { bootAutoApplyDelay, bootAutoRetryDelay = prevDelay, prevRetry }()

	s, _, h := newFull(t)
	id := "boot-1"
	s.bootID = func() string { return id }
	s.checkBoot()

	// Save personal settings (fan manual + CPU governor)
	okJSON(t, h, "POST", "/api/fan/config", `{"mode":"manual","manual_gear":2}`)
	okJSON(t, h, "POST", "/api/suites/cpu-governor", `{"governor":"performance"}`)

	// Simulate an already-enrolled user (acs_enrolled="1", acs_auto_reapply="" unset -> default ON!)
	if err := s.store.Set(map[string]string{"acs_enrolled": "1", "acs_device_uid": "aabbcc112233"}); err != nil {
		t.Fatal(err)
	}
	if !s.acsStatus().AutoReapplyOnBoot {
		t.Fatal("expected AutoReapplyOnBoot=true by default for enrolled routers")
	}

	// Simulate reboot -> checkBoot + runAutoReapplyOnBoot must auto-apply without leaving prompt pending
	id = "boot-2"
	s.fan = NewFan(s.modem, s.store)
	s.checkBoot()
	s.runAutoReapplyOnBoot(context.Background())

	if s.rebootPrompt()["pending"] != false {
		t.Fatalf("expected reboot prompt dismissed after auto-reapply, got %+v", s.rebootPrompt())
	}
	if !s.fan.On() {
		t.Fatal("expected fan manual mode to be reapplied automatically on boot")
	}

	// User turns OFF auto_reapply_on_boot via /api/acs/settings
	res := okJSON(t, h, "POST", "/api/acs/settings", `{"auto_reapply_on_boot":false}`)
	acsObj, _ := res["acs"].(map[string]any)
	if acsObj["auto_reapply_on_boot"] != false {
		t.Fatalf("expected auto_reapply_on_boot=false after toggle, got %+v", res)
	}

	// On the next reboot, prompt MUST stay pending and NOT auto-apply
	id = "boot-3"
	s.fan = NewFan(s.modem, s.store)
	s.checkBoot()
	s.runAutoReapplyOnBoot(context.Background())

	if s.rebootPrompt()["pending"] != true {
		t.Fatalf("expected reboot prompt pending when auto_reapply_on_boot=false, got %+v", s.rebootPrompt())
	}
	if s.fan.On() {
		t.Fatal("expected fan NOT to auto-apply when auto_reapply_on_boot=false")
	}
}

type failingDM struct {
	failIPSecAdd bool
	failPreflight error
	calls        []string
}

func (d *failingDM) DM(oid, op string, f Fields) (M, error) {
	d.calls = append(d.calls, oid+":"+op)
	if d.failPreflight != nil {
		return nil, d.failPreflight
	}
	if d.failIPSecAdd && oid == "DEV2_IPSEC_CFG" && op == "ao" {
		// Simulates router returning !dmOK with err == nil and an explicit errorcode
		return M{"success": false, "errorcode": float64(9003)}, nil
	}
	return M{"success": true, "data": []any{}}, nil
}

func (d *failingDM) Session(fn func(dmFunc)) { fn(d.DM) }

func TestACSEnrollPreflightBlocksServerAndRollbackOnApplyFailure(t *testing.T) {
	mldsaSK, _ := mldsa.GenerateKey(mldsa.MLDSA65())
	hpkeSK, _ := hpke.MLKEM768X25519().GenerateKey()
	hpkePub := hpkeSK.PublicKey().Bytes()
	mldsaPub := mldsaSK.PublicKey().Bytes()
	mldsaHash := sha256.Sum256(mldsaPub)
	sig, _ := mldsaSK.Sign(nil, append([]byte("nx-acs-enroll-pubkey-v2\n"), hpkePub...), nil)

	var serverHits int
	var rollbackUID, rollbackTok string
	edgeSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverHits++
		switch r.URL.Path {
		case "/v1/enroll/pubkey":
			_ = json.NewEncoder(w).Encode(acsEnrollPubKeyBundle{
				Version:        2,
				Suite:          "HPKE-MLKEM768X25519-HKDFSHA256-AES256GCM+MLDSA65",
				HPKEPubKeyB64:  base64.RawURLEncoding.EncodeToString(hpkePub),
				MLDSAPubKeyB64: base64.RawURLEncoding.EncodeToString(mldsaPub),
				SignatureB64:   base64.RawURLEncoding.EncodeToString(sig),
			})
		case "/v1/enroll":
			var bundle acsSignedBundleExact
			bundle.SchemaVersion = 2
			bundle.DeviceUID = "deadbeef0001"
			bundle.Name = "RollbackRouter"
			bundle.RevokeToken = "rvk_rollback_tok"
			bundle.IPSec.RemoteGWAddress = "203.0.113.10"
			bundle.IPSec.RemoteIPAddress = "10.210.0.9"
			bundle.IPSec.PSK = "psk-256bit-value"
			bundle.IPSec.Ph1MyId = "nx-deadbeef0001.nxacs.local"
			bundle.CWMP.URL = "http://10.210.0.9:7547/tr069"
			unsigned, _ := json.Marshal(bundle)
			bSig, _ := mldsaSK.Sign(nil, append([]byte("nx-acs-provision-bundle-v2\n"), unsigned...), nil)
			bundle.SignatureB64 = base64.RawURLEncoding.EncodeToString(bSig)
			_ = json.NewEncoder(w).Encode(bundle)
		case "/v1/revoke":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			rollbackUID = req["device_uid"]
			rollbackTok = req["revoke_token"]
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer edgeSrv.Close()

	certSum := sha256.Sum256(edgeSrv.Certificate().Raw)
	rawT, _ := json.Marshal(acsInviteTicket{
		V: 2, Code: "NXINV-PREFLIGHT", EnrollURL: edgeSrv.URL,
		CertSHA256: hex.EncodeToString(certSum[:]), MLDSASHA256: hex.EncodeToString(mldsaHash[:]),
		ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339), Label: "Casa",
	})
	ticket := acsTicketPrefix + base64.RawURLEncoding.EncodeToString(rawT)

	// 1. Pre-flight rejects wrong password WITHOUT touching server or persisting admin_pass!
	st1, _ := openStore(filepath.Join(t.TempDir(), "cfg1.json"))
	srv1 := &Server{store: st1, api: &failingDM{failPreflight: errBadAdminPass}, clients: map[*client]bool{}}
	rec1 := httptest.NewRecorder()
	b1, _ := json.Marshal(M{"ticket": ticket, "name": "NX", "admin_pass": "WrongPass!"})
	srv1.acsEnroll(rec1, httptest.NewRequest(http.MethodPost, "/api/acs/enroll", bytes.NewReader(b1)))
	if rec1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on bad admin password pre-flight, got %d: %s", rec1.Code, rec1.Body.String())
	}
	if serverHits != 0 {
		t.Fatalf("pre-flight failure must NOT contact remote server, got %d hits", serverHits)
	}
	if st1.Get().Pass != "" {
		t.Fatalf("pre-flight failure must NOT save admin_pass, got %q", st1.Get().Pass)
	}

	// 2. applyProvisionBundle failure (!dmOK with err==nil) reports real errorcode=9003 (never <nil>) and rolls back server reservation!
	st2, _ := openStore(filepath.Join(t.TempDir(), "cfg2.json"))
	srv2 := &Server{store: st2, api: &failingDM{failIPSecAdd: true}, clients: map[*client]bool{}}
	rec2 := httptest.NewRecorder()
	b2, _ := json.Marshal(M{"ticket": ticket, "name": "NX", "admin_pass": "GoodPass!"})
	srv2.acsEnroll(rec2, httptest.NewRequest(http.MethodPost, "/api/acs/enroll", bytes.NewReader(b2)))
	if rec2.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on applyProvisionBundle failure, got %d: %s", rec2.Code, rec2.Body.String())
	}
	bodyStr := rec2.Body.String()
	if !strings.Contains(bodyStr, "errorcode=9003") || strings.Contains(bodyStr, "<nil>") {
		t.Fatalf("expected real errorcode=9003 without <nil>, got: %s", bodyStr)
	}
	if rollbackUID != "deadbeef0001" || rollbackTok != "rvk_rollback_tok" {
		t.Fatalf("expected automatic rollback of pending reservation, got uid=%q tok=%q", rollbackUID, rollbackTok)
	}
	if srv2.acsStatus().Enrolled {
		t.Fatal("router must NOT be marked enrolled after applyProvisionBundle failure")
	}
}

func TestTPLinkForceLogoutOn415AndCleanLogout(t *testing.T) {
	prevDigits := newDigits
	newDigits = func() string { return "0123456789012345" }
	defer func() { newDigits = prevDigits }()

	f := &fakeRouterWeb{key: "0123456789012345", iv: "0123456789012345", pass: base64.StdEncoding.EncodeToString([]byte("GoodPass!"))}
	sessionLocked := true
	forceLogouts := 0
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/superadmin":
			if sessionLocked && r.Header.Get("Cookie") == "" {
				w.WriteHeader(415)
				_, _ = w.Write([]byte("Another user account has logged in"))
				return
			}
		case "/cgi/getGDPRParm":
			if sessionLocked {
				w.WriteHeader(415)
				_, _ = w.Write([]byte("Another user account has logged in"))
				return
			}
		case "/cgi/getBusy":
			_, _ = w.Write([]byte("var isLogined=0;\nvar isBusy=0;\n"))
			return
		case "/cgi/logout":
			forceLogouts++
			sessionLocked = false
			w.WriteHeader(200)
			return
		}
		f.ServeHTTP(w, r)
	}))
	defer wrapped.Close()
	host := strings.TrimPrefix(wrapped.URL, "http://")

	tp := NewTPLink(func() (string, string) { return host, "StoredWrongPass" })

	// Normal (non-force) Session must still return errInUse without kicking the stock browser
	var normalErr error
	tp.Session(func(dm dmFunc) {
		_, normalErr = dm("DEV2_IPSEC_CFG", "gl", Fields{{"stack", stack0}})
	})
	if !errors.Is(normalErr, errInUse) {
		t.Fatalf("expected non-force session to return errInUse, got %v", normalErr)
	}
	if !sessionLocked {
		t.Fatal("non-force session must NOT unlock stock web session")
	}

	// Enroll forced session with wrong override password -> unlocks stock session, rejects password with errBadAdminPass
	var badPassErr error
	tp.SessionWithOptions("WrongPass!", true, func(dm dmFunc) {
		_, badPassErr = dm("DEV2_IPSEC_CFG", "gl", Fields{{"stack", stack0}})
	})
	if !errors.Is(badPassErr, errBadAdminPass) {
		t.Fatalf("expected errBadAdminPass on wrong override password, got %v", badPassErr)
	}
	if forceLogouts == 0 {
		t.Fatal("expected forced /cgi/logout call when HTTP 415 detected")
	}

	// Re-lock stock session and run forced session with correct password -> succeeds and calls clean /cgi/logout at end!
	sessionLocked = true
	prevLogouts := f.logouts
	var okResp M
	var okErr error
	tp.SessionWithOptions("GoodPass!", true, func(dm dmFunc) {
		okResp, okErr = dm("DEV2_IPSEC_CFG", "gl", Fields{{"stack", stack0}})
	})
	if okErr != nil || !dmOK(okResp) {
		t.Fatalf("expected forced enroll session to succeed after clearing 415, got resp=%v err=%v", okResp, okErr)
	}
	if f.logouts != prevLogouts+1 {
		t.Fatalf("expected clean GDPR /cgi/logout at end of forced session, got logouts=%d (prev=%d)", f.logouts, prevLogouts)
	}
}

func TestUnifiedBootPersistenceModes(t *testing.T) {
	prevDelay, prevRetry := bootAutoApplyDelay, bootAutoRetryDelay
	bootAutoApplyDelay, bootAutoRetryDelay = 0, 0
	defer func() { bootAutoApplyDelay, bootAutoRetryDelay = prevDelay, prevRetry }()

	s, r, h := newFull(t)
	id := "boot-u1"
	s.bootID = func() string { return id }
	if s.checkBoot() {
		t.Fatal("first boot should not report rebooted=true")
	}

	// Non-enrolled user saves fan manual and CPU governor.
	okJSON(t, h, "POST", "/api/fan/config", `{"mode":"manual","manual_gear":2}`)
	okJSON(t, h, "POST", "/api/suites/cpu-governor", `{"governor":"performance"}`)

	st := okJSON(t, h, "GET", "/api/boot-profile/status", "")
	if st["mode"] != "auto" {
		t.Fatalf("expected default mode=auto for non-enrolled user, got %+v", st)
	}

	// 1) Mode "auto" (without nx-acs): kernel reboot auto-applies silently and records last_run.
	id = "boot-u2"
	s.fan = NewFan(s.modem, s.store)
	if !s.checkBoot() {
		t.Fatal("expected rebooted=true on new boot_id")
	}
	s.runAutoReapplyOnBoot(context.Background())

	st = okJSON(t, h, "GET", "/api/boot-profile/status", "")
	if st["pending"] != false {
		t.Fatalf("expected pending=false after auto reapply, got %+v", st)
	}
	if !s.fan.On() {
		t.Fatal("expected fan manual mode reapplied automatically without nx-acs")
	}
	lastRun, _ := st["last_run"].(map[string]any)
	if lastRun == nil || lastRun["trigger"] != "auto" || lastRun["ok"] != true {
		t.Fatalf("expected last_run trigger=auto ok=true, got %+v", lastRun)
	}

	// 2) Mode "prompt": next reboot keeps pending=true and does NOT auto-apply.
	res := okJSON(t, h, "POST", "/api/boot-profile/mode", `{"mode":"prompt"}`)
	if res["mode"] != "prompt" {
		t.Fatalf("expected mode=prompt, got %+v", res)
	}
	id = "boot-u3"
	s.fan = NewFan(s.modem, s.store)
	s.checkBoot()
	s.runAutoReapplyOnBoot(context.Background())

	st = okJSON(t, h, "GET", "/api/boot-profile/status", "")
	if st["pending"] != true {
		t.Fatalf("expected pending=true in prompt mode, got %+v", st)
	}
	if s.fan.On() {
		t.Fatal("expected fan NOT to auto-apply in prompt mode")
	}

	// 3) Mode "off": dismisses immediately, does NOT auto-apply, and suppresses wifi.Check() for this boot.
	okJSON(t, h, "POST", "/api/wifi/guard-160", `{"enabled":true,"channel":44}`)
	res = okJSON(t, h, "POST", "/api/boot-profile/mode", `{"mode":"off"}`)
	if res["mode"] != "off" {
		t.Fatalf("expected mode=off, got %+v", res)
	}
	id = "boot-u4"
	s.fan = NewFan(s.modem, s.store)
	s.checkBoot()
	s.runAutoReapplyOnBoot(context.Background())

	st = okJSON(t, h, "GET", "/api/boot-profile/status", "")
	if st["pending"] != false {
		t.Fatalf("expected pending=false in off mode, got %+v", st)
	}
	if s.fan.On() {
		t.Fatal("expected fan NOT to auto-apply in off mode")
	}
	r.take()
	s.wifi.Check()
	if cmds := r.take(); len(cmds) != 0 {
		t.Fatalf("expected wifi.Check() suppressed in off mode, got commands: %v", cmds)
	}

	// 4) Remove individual items cleanly (including fan and wifi_160).
	okJSON(t, h, "POST", "/api/boot-profile/remove", `{"key":"fan"}`)
	okJSON(t, h, "POST", "/api/boot-profile/remove", `{"key":"wifi_160"}`)
	okJSON(t, h, "POST", "/api/boot-profile/remove", `{"key":"cpu_governor"}`)
	st = okJSON(t, h, "GET", "/api/boot-profile/status", "")
	if items, _ := st["items"].([]any); len(items) != 0 {
		t.Fatalf("expected all saved items removed, got %+v", items)
	}
}
