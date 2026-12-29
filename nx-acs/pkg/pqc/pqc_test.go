package pqc

import (
	"bytes"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHPKEPostQuantumEnrollmentRoundtrip(t *testing.T) {
	privBytes, pubBytes, err := GenerateHPKEKeyPair()
	if err != nil {
		t.Fatalf("GenerateHPKEKeyPair: %v", err)
	}
	sk, err := hpke.MLKEM768X25519().NewPrivateKey(privBytes)
	if err != nil {
		t.Fatalf("NewPrivateKey: %v", err)
	}
	secret := []byte(`{"invite_code":"INV-123","ssh_pass":"super-secret-router-pass"}`)
	sealed, err := SealEnrollment(pubBytes, secret)
	if err != nil {
		t.Fatalf("SealEnrollment: %v", err)
	}
	if bytes.Contains(sealed, []byte("super-secret")) {
		t.Fatalf("plaintext leaked inside sealed ciphertext")
	}
	opened, err := OpenEnrollment(sk, sealed)
	if err != nil {
		t.Fatalf("OpenEnrollment: %v", err)
	}
	if !bytes.Equal(opened, secret) {
		t.Fatalf("roundtrip mismatch")
	}
	sealed[len(sealed)-1] ^= 0x01
	if _, err := OpenEnrollment(sk, sealed); err == nil {
		t.Fatalf("tampered ciphertext was accepted!")
	}
}

func TestMLDSASignVerifyAndReplayProtection(t *testing.T) {
	seed, pub, err := GenerateMLDSAKeyPair()
	if err != nil {
		t.Fatalf("GenerateMLDSAKeyPair: %v", err)
	}
	sk, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
	if err != nil {
		t.Fatalf("NewPrivateKey: %v", err)
	}
	pk, err := mldsa.NewPublicKey(mldsa.MLDSA65(), pub)
	if err != nil {
		t.Fatalf("NewPublicKey: %v", err)
	}
	body := []byte(`{"peer_id":"nx-abc.nxacs.local","remote_ip":"1.2.3.4"}`)
	req, _ := http.NewRequest(http.MethodPost, "https://nx-core.internal:7548/core/sa-up", bytes.NewReader(body))
	if err := SignRequest(sk, req, body); err != nil {
		t.Fatalf("SignRequest: %v", err)
	}
	rg := NewReplayGuard()
	if err := VerifySignedRequest(pk, rg, req, body); err != nil {
		t.Fatalf("first verify failed: %v", err)
	}
	// Replay same request must fail!
	if err := VerifySignedRequest(pk, rg, req, body); err == nil {
		t.Fatalf("replayed request was accepted!")
	}
	// Tampered body must fail!
	req2, _ := http.NewRequest(http.MethodPost, "https://nx-core.internal:7548/core/sa-up", bytes.NewReader(body))
	_ = SignRequest(sk, req2, body)
	if err := VerifySignedRequest(pk, rg, req2, []byte(`{"peer_id":"evil"}`)); err == nil {
		t.Fatalf("tampered body was accepted!")
	}
}

func TestVaultEnvelopeAADBinding(t *testing.T) {
	v, err := NewVaultFromKey(RandomBytes(32))
	if err != nil {
		t.Fatalf("NewVaultFromKey: %v", err)
	}
	enc, err := v.SealSecret([]byte("my-router-pass"), "uid1|nx-uid1.nxacs.local")
	if err != nil {
		t.Fatalf("SealSecret: %v", err)
	}
	plain, err := v.OpenSecret(enc, "uid1|nx-uid1.nxacs.local")
	if err != nil || string(plain) != "my-router-pass" {
		t.Fatalf("OpenSecret failed: %v / %q", err, string(plain))
	}
	// Swapping ciphertext to another device row (different AAD) MUST fail!
	if _, err := v.OpenSecret(enc, "uid2|nx-uid2.nxacs.local"); err == nil {
		t.Fatalf("AAD swap was accepted!")
	}
}

func TestPostQuantumMTLSHandshake(t *testing.T) {
	ca, coreCert, coreKey, edgeCert, edgeKey, err := GenerateInternalPKI([]string{"127.0.0.1"}, []string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("GenerateInternalPKI: %v", err)
	}
	srvTLS, err := ServerMTLSConfig(coreCert, coreKey, ca)
	if err != nil {
		t.Fatalf("ServerMTLSConfig: %v", err)
	}
	cliTLS, err := ClientMTLSConfig(edgeCert, edgeKey, ca, "nx-core.internal")
	if err != nil {
		t.Fatalf("ClientMTLSConfig: %v", err)
	}
	var negotiatedCurve tls.CurveID
	var negotiatedVer uint16
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		negotiatedCurve = r.TLS.CurveID
		negotiatedVer = r.TLS.Version
		_, _ = io.WriteString(w, "pqc-ok")
	}))
	srv.TLS = srvTLS
	srv.StartTLS()
	defer srv.Close()

	cli := &http.Client{Transport: &http.Transport{TLSClientConfig: cliTLS}}
	resp, err := cli.Get(srv.URL)
	if err != nil {
		t.Fatalf("mTLS GET failed: %v", err)
	}
	defer resp.Body.Close()
	if negotiatedVer != tls.VersionTLS13 {
		t.Fatalf("expected TLS 1.3, got 0x%x", negotiatedVer)
	}
	if negotiatedCurve != tls.X25519MLKEM768 && negotiatedCurve != tls.SecP384r1MLKEM1024 {
		t.Fatalf("expected PQ hybrid CurveID (X25519MLKEM768/SecP384r1MLKEM1024), got %v", negotiatedCurve)
	}
}
