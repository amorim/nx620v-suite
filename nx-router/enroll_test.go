package main

import (
	"bytes"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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

	// Test enroll via clickable link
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
