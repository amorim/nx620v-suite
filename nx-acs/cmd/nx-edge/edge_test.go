package main

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"nx-acs/pkg/pqc"
)

func TestEdgeScopedDialAndFailoverAndRateLimit(t *testing.T) {
	ca, coreCert, coreKey, edgeCert, edgeKey, err := pqc.GenerateInternalPKI([]string{"127.0.0.1"}, []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	coreTLS, _ := pqc.ServerMTLSConfig(coreCert, coreKey, ca)
	edgeCliTLS, _ := pqc.ClientMTLSConfig(edgeCert, edgeKey, ca, "nx-core.internal")

	coreSeed, corePub, _ := pqc.GenerateMLDSAKeyPair()
	coreSk, _ := mldsa.NewPrivateKey(mldsa.MLDSA65(), coreSeed)
	corePk, _ := mldsa.NewPublicKey(mldsa.MLDSA65(), corePub)

	edgeSeed, edgePub, _ := pqc.GenerateMLDSAKeyPair()
	edgeSk, _ := mldsa.NewPrivateKey(mldsa.MLDSA65(), edgeSeed)
	edgePk, _ := mldsa.NewPublicKey(mldsa.MLDSA65(), edgePub)

	// Replica #1 fails (503), Replica #2 succeeds over PQC mTLS 1.3!
	var rep2Hits atomic.Int64
	rep1 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	rep1.TLS = coreTLS
	rep1.StartTLS()
	defer rep1.Close()

	rgCore := pqc.NewReplayGuard()
	rep2 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.Version != tls.VersionTLS13 {
			w.WriteHeader(400)
			return
		}
		if r.TLS.CurveID != tls.X25519MLKEM768 && r.TLS.CurveID != tls.SecP384r1MLKEM1024 {
			w.WriteHeader(400)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if err := pqc.VerifySignedRequest(edgePk, rgCore, r, b); err != nil {
			w.WriteHeader(401)
			return
		}
		rep2Hits.Add(1)
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	rep2.TLS = coreTLS
	rep2.StartTLS()
	defer rep2.Close()

	coreCli := NewCoreClient([]string{rep1.URL, rep2.URL}, edgeCliTLS, edgeSk)
	for i := 0; i < 10; i++ {
		code, _, err := coreCli.doFailover(context.Background(), http.MethodPost, "/core/sa-up", []byte(`{"peer_id":"a","remote_ip":"1.1.1.1"}`))
		if err != nil || code != 200 {
			t.Fatalf("failover iter %d failed: code=%d err=%v", i, code, err)
		}
	}
	if rep2Hits.Load() != 10 {
		t.Fatalf("expected 10 failover hits on replica 2, got %d", rep2Hits.Load())
	}

	// Scoped /edge/dial rejects forbidden ports (e.g. 443, 8620) and unknown peers
	mgr := NewIPSecManager("nx-acs.local", "eth0", "", "", true)
	_ = mgr.Sync([]pqc.PeerSpec{{ID: 1, UID: "u1", FQDN: "nx-u1.nxacs.local", MgmtIP: "10.210.0.1", RouterLanIP: "192.168.1.1", IPSecPSK: "k"}})
	edgeApp := &EdgeApp{
		ipsec:      mgr,
		core:       coreCli,
		coreVerify: corePk,
		replay:     pqc.NewReplayGuard(),
		hookToken:  "tok",
		enrollRL:   newRateLimiter(3, time.Minute),
	}
	ctrlSrv := httptest.NewServer(edgeApp.ControlHandler())
	defer ctrlSrv.Close()

	for _, tc := range []struct {
		path string
		want int
	}{
		{"/edge/dial?uid=u1&port=443", 403},
		{"/edge/dial?uid=u1&port=8620", 403},
		{"/edge/dial?uid=unknown&port=22", 404},
	} {
		req, _ := http.NewRequest(http.MethodPost, ctrlSrv.URL+tc.path, nil)
		_ = pqc.SignRequest(coreSk, req, nil)
		resp, err := ctrlSrv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("dial %s got %d, want %d", tc.path, resp.StatusCode, tc.want)
		}
	}

	// Rate-limiter on public enrollment triggers 429 on 4th request, and /v1/enroll/confirm forwards cleanly
	enrSrv := httptest.NewServer(edgeApp.PublicEnrollHandler())
	defer enrSrv.Close()
	respConf, err := enrSrv.Client().Post(enrSrv.URL+"/v1/enroll/confirm", "application/json", bytes.NewReader([]byte(`{"device_uid":"u1","revoke_token":"rvk_test"}`)))
	if err != nil {
		t.Fatalf("POST /v1/enroll/confirm err: %v", err)
	}
	respConf.Body.Close()
	if respConf.StatusCode != 200 {
		t.Fatalf("POST /v1/enroll/confirm got %d, want 200", respConf.StatusCode)
	}
	for i := 0; i < 3; i++ {
		resp, _ := enrSrv.Client().Post(enrSrv.URL+"/v1/enroll", "application/json", bytes.NewReader([]byte(`{"sealed_b64":"x"}`)))
		resp.Body.Close()
		if i == 2 && resp.StatusCode != 429 {
			t.Fatalf("expected 429 on 4th request, got %d", resp.StatusCode)
		}
	}
}
