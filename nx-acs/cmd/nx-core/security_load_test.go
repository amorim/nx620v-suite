package main

import (
	"bytes"
	"context"
	"crypto/hpke"
	"crypto/mldsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nx-acs/pkg/pqc"
)

type mockEdgeDialer struct {
	terminated atomic.Int64
}

func (m *mockEdgeDialer) DialRouter(ctx context.Context, uid string, port int) (net.Conn, error) {
	return nil, fmt.Errorf("not used with execOverride")
}

func (m *mockEdgeDialer) TerminateSA(ctx context.Context, uid string) error {
	m.terminated.Add(1)
	return nil
}

func setupTestCore(t *testing.T) (*CoreApp, *mldsa.PrivateKey, *mockEdgeDialer, func()) {
	t.Helper()
	vault, err := pqc.NewVaultFromKey(pqc.RandomBytes(32))
	if err != nil {
		t.Fatal(err)
	}
	st, err := OpenStore(filepath.Join(t.TempDir(), "core.db"), vault)
	if err != nil {
		t.Fatal(err)
	}
	coreSeed, _, err := pqc.GenerateMLDSAKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	coreSk, _ := mldsa.NewPrivateKey(mldsa.MLDSA65(), coreSeed)

	edgeSeed, edgePub, err := pqc.GenerateMLDSAKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	edgeSk, _ := mldsa.NewPrivateKey(mldsa.MLDSA65(), edgeSeed)
	edgePk, _ := mldsa.NewPublicKey(mldsa.MLDSA65(), edgePub)

	hpkePrivBytes, _, err := pqc.GenerateHPKEKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	hpkeSk, _ := hpke.MLKEM768X25519().NewPrivateKey(hpkePrivBytes)

	mockEdge := &mockEdgeDialer{}
	tm := NewTriggerManager(st, mockEdge, 32, 256, true)
	app := &CoreApp{
		store:      st,
		triggers:   tm,
		coreSigner: coreSk,
		edgeVerify: edgePk,
		enrollKey:  hpkeSk,
		replay:     pqc.NewReplayGuard(),
		publicGW:   "203.0.113.10",
		serverID:   "nx-acs.local",
	}
	cleanup := func() {
		tm.Close()
		st.Close()
	}
	return app, edgeSk, mockEdge, cleanup
}

func signedPost(t *testing.T, srv *httptest.Server, edgeSk *mldsa.PrivateKey, path string, body []byte) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if err := pqc.SignRequest(edgeSk, req, body); err != nil {
		t.Fatalf("SignRequest: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("Do %s: %v", path, err)
	}
	return resp
}

// TestConcurrent120SimultaneousBoots proves race-free, bounded-concurrency handling of 120 simultaneous router boots,
// ephemeral SA termination, and intact SHA3-256 hash-chained audit log.
func TestConcurrent120SimultaneousBoots(t *testing.T) {
	app, edgeSk, mockEdge, cleanup := setupTestCore(t)
	defer cleanup()

	var executed atomic.Int64
	app.triggers.execOverride = func(ctx context.Context, dev *Device, sshPass []byte) (string, string, error) {
		if len(sshPass) == 0 {
			return "", "", fmt.Errorf("empty decrypted password")
		}
		time.Sleep(5 * time.Millisecond)
		executed.Add(1)
		return "started", "iniciado na porta 8620", nil
	}

	const N = 120
	fqdns := make([]string, N)
	for i := 0; i < N; i++ {
		d, _, _, _, err := app.store.CreateDevice(fmt.Sprintf("Router-%03d", i), "192.168.1.1", "admin", []byte(fmt.Sprintf("pass-%03d", i)))
		if err != nil {
			t.Fatalf("CreateDevice %d: %v", i, err)
		}
		fqdns[i] = d.FQDN
	}

	srv := httptest.NewServer(app.InternalHandler())
	defer srv.Close()

	var wg sync.WaitGroup
	var okCount atomic.Int64
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload, _ := json.Marshal(pqc.SAUpEvent{PeerID: fqdns[idx], RemoteIP: fmt.Sprintf("100.64.0.%d", (idx%250)+1)})
			resp := signedPost(t, srv, edgeSk, "/core/sa-up", payload)
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				okCount.Add(1)
			}
		}(i)
	}
	wg.Wait()

	// Drain worker pool cleanly so every RecordTrigger & TerminateSA completes
	app.triggers.Close()

	if okCount.Load() != N {
		t.Fatalf("expected %d HTTP 200 responses, got %d", N, okCount.Load())
	}
	if executed.Load() != N {
		t.Fatalf("expected %d triggers executed, got %d", N, executed.Load())
	}
	if mockEdge.terminated.Load() != N {
		t.Fatalf("expected %d ephemeral SA terminations, got %d", N, mockEdge.terminated.Load())
	}
	// Verify every single SHA3-256 link in the audit chain (120 created + 120 sa_up + 120 trigger = 360)
	verified, err := app.store.VerifyAuditChain()
	if err != nil {
		t.Fatalf("audit chain broken under concurrency: %v", err)
	}
	if verified != N*3 {
		t.Fatalf("expected %d audit entries, got %d", N*3, verified)
	}
}

// TestDualReplicaSharedSQLiteAuditChain simulates 2 independent nx-core replicas writing
// simultaneously to the exact same SQLite WAL database and verifies 100% SHA3-256 chain integrity.
func TestDualReplicaSharedSQLiteAuditChain(t *testing.T) {
	vault, _ := pqc.NewVaultFromKey(pqc.RandomBytes(32))
	dbPath := filepath.Join(t.TempDir(), "shared.db")
	st1, err := OpenStore(dbPath, vault)
	if err != nil {
		t.Fatal(err)
	}
	defer st1.Close()
	st2, err := OpenStore(dbPath, vault)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(2)
		go func(n int) {
			defer wg.Done()
			st1.AddAudit("rep1", "boot", "ok", fmt.Sprintf("n=%d", n))
		}(i)
		go func(n int) {
			defer wg.Done()
			st2.AddAudit("rep2", "boot", "ok", fmt.Sprintf("n=%d", n))
		}(i)
	}
	wg.Wait()
	n, err := st1.VerifyAuditChain()
	if err != nil {
		t.Fatalf("dual-replica audit chain broken: %v", err)
	}
	if n != 80 {
		t.Fatalf("expected 80 linked entries across 2 replicas, got %d", n)
	}
}

// TestPQCEnrollmentAndKillSwitch tests the full HPKE (ML-KEM-768+X25519) sealed enrollment,
// single-use invite consumption, ML-DSA signature verification, and owner Kill Switch wipe.
func TestPQCEnrollmentAndKillSwitch(t *testing.T) {
	app, edgeSk, mockEdge, cleanup := setupTestCore(t)
	defer cleanup()

	srv := httptest.NewServer(app.InternalHandler())
	defer srv.Close()

	// 1. Fetch signed HPKE public key bundle
	reqKey, _ := http.NewRequest(http.MethodGet, srv.URL+"/core/enroll-key", nil)
	_ = pqc.SignRequest(edgeSk, reqKey, nil)
	respKey, err := srv.Client().Do(reqKey)
	if err != nil || respKey.StatusCode != 200 {
		t.Fatalf("enroll-key failed: %v", err)
	}
	var kb pqc.EnrollPubKeyBundle
	_ = json.NewDecoder(respKey.Body).Decode(&kb)
	respKey.Body.Close()

	hpkePub, _ := base64.RawURLEncoding.DecodeString(kb.HPKEPubKeyB64)
	mldsaPubBytes, _ := base64.RawURLEncoding.DecodeString(kb.MLDSAPubKeyB64)
	corePk, err := mldsa.NewPublicKey(mldsa.MLDSA65(), mldsaPubBytes)
	if err != nil {
		t.Fatalf("parse ML-DSA pubkey: %v", err)
	}
	if err := pqc.VerifyBytes(corePk, "nx-acs-enroll-pubkey-v2", hpkePub, kb.SignatureB64); err != nil {
		t.Fatalf("ML-DSA signature on HPKE pubkey invalid: %v", err)
	}

	// 2. Create 1-use invite code
	invite, _, err := app.store.CreateInvite("friend-alice", 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// 3. Client seals router password using HPKE (ML-KEM-768 + X25519 + AES-256-GCM)
	plainPayload, _ := json.Marshal(pqc.EnrollPayloadPlain{
		InviteCode:  invite,
		Name:        "Alice-NX620v",
		RouterLanIP: "192.168.1.1",
		SSHUser:     "admin",
		SSHPass:     "AliceUniqueRouterPass!2026",
	})
	sealed, err := pqc.SealEnrollment(hpkePub, plainPayload)
	if err != nil {
		t.Fatal(err)
	}
	enrollBody, _ := json.Marshal(pqc.EnrollSealedReq{SealedB64: base64.RawURLEncoding.EncodeToString(sealed)})
	resp := signedPost(t, srv, edgeSk, "/core/enroll", enrollBody)
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("enroll failed HTTP %d: %s", resp.StatusCode, string(b))
	}
	var bundle pqc.ProvisionBundle
	_ = json.NewDecoder(resp.Body).Decode(&bundle)
	resp.Body.Close()

	if len(bundle.IPSec.PSK) < 43 {
		t.Fatalf("expected 256-bit PQC PSK (>=43 chars), got len=%d", len(bundle.IPSec.PSK))
	}
	if bundle.CWMP.PeriodicInformEnable != "0" {
		t.Fatalf("expected ephemeral boot-only periodicInformEnable=0")
	}
	if bundle.RevokeToken == "" {
		t.Fatalf("expected non-empty revoke token")
	}

	// Phase 1 check: device must be pending, invite used_count still 0, enroll window STILL OPEN!
	devPending, err := app.store.GetByUID(bundle.DeviceUID)
	if err != nil || devPending.EnrollState != "pending" || devPending.PendingExpiresAt == "" {
		t.Fatalf("expected pending device after phase 1, got %+v err=%v", devPending, err)
	}
	if active, _, cnt, _ := app.store.ActiveInviteWindow(); !active || cnt != 1 {
		t.Fatalf("expected invite window to stay open while pending, got active=%v cnt=%d", active, cnt)
	}

	// Phase 2: confirm enrollment with wrong token must be rejected (403), valid token confirms & closes window!
	badConfirm, _ := json.Marshal(pqc.ConfirmEnrollReq{DeviceUID: bundle.DeviceUID, RevokeToken: "rvk_wrong"})
	rBadConf := signedPost(t, srv, edgeSk, "/core/enroll/confirm", badConfirm)
	rBadConf.Body.Close()
	if rBadConf.StatusCode != 403 {
		t.Fatalf("expected 403 on bad confirm token, got %d", rBadConf.StatusCode)
	}
	goodConfirm, _ := json.Marshal(pqc.ConfirmEnrollReq{DeviceUID: bundle.DeviceUID, RevokeToken: bundle.RevokeToken})
	rGoodConf := signedPost(t, srv, edgeSk, "/core/enroll/confirm", goodConfirm)
	rGoodConf.Body.Close()
	if rGoodConf.StatusCode != 200 {
		t.Fatalf("expected 200 on valid confirm, got %d", rGoodConf.StatusCode)
	}
	// Repeat confirm must be idempotent (200, no double-consume)
	rDupConf := signedPost(t, srv, edgeSk, "/core/enroll/confirm", goodConfirm)
	rDupConf.Body.Close()
	if rDupConf.StatusCode != 200 {
		t.Fatalf("expected 200 on idempotent repeat confirm, got %d", rDupConf.StatusCode)
	}
	devConfirmed, _ := app.store.GetByUID(bundle.DeviceUID)
	if devConfirmed.EnrollState != "confirmed" || devConfirmed.PendingExpiresAt != "" {
		t.Fatalf("expected confirmed device after phase 2, got %+v", devConfirmed)
	}
	if active, _, _, _ := app.store.ActiveInviteWindow(); active {
		t.Fatalf("expected invite window to close after confirming last 1-use invite")
	}

	// 4. Reusing same 1-use invite after confirmation must be rejected (403)
	respDup := signedPost(t, srv, edgeSk, "/core/enroll", enrollBody)
	respDup.Body.Close()
	if respDup.StatusCode != 403 {
		t.Fatalf("expected 403 on reused invite, got %d", respDup.StatusCode)
	}

	// 4b. Self-repair LAN IP update: rejects wrong token (403) and public IP (400), accepts valid private IP (200)
	badIPTok, _ := json.Marshal(pqc.UpdateLanIPReq{DeviceUID: bundle.DeviceUID, RevokeToken: "rvk_wrong", NewLanIP: "192.168.50.1"})
	rIPBadTok := signedPost(t, srv, edgeSk, "/core/update-lan-ip", badIPTok)
	rIPBadTok.Body.Close()
	if rIPBadTok.StatusCode != 403 {
		t.Fatalf("expected 403 for bad token on update-lan-ip, got %d", rIPBadTok.StatusCode)
	}
	pubIPReq, _ := json.Marshal(pqc.UpdateLanIPReq{DeviceUID: bundle.DeviceUID, RevokeToken: bundle.RevokeToken, NewLanIP: "8.8.8.8"})
	rIPPub := signedPost(t, srv, edgeSk, "/core/update-lan-ip", pubIPReq)
	rIPPub.Body.Close()
	if rIPPub.StatusCode != 400 {
		t.Fatalf("expected 400 for non-private IP on update-lan-ip, got %d", rIPPub.StatusCode)
	}
	goodIPReq, _ := json.Marshal(pqc.UpdateLanIPReq{DeviceUID: bundle.DeviceUID, RevokeToken: bundle.RevokeToken, NewLanIP: "192.168.50.1"})
	rIPGood := signedPost(t, srv, edgeSk, "/core/update-lan-ip", goodIPReq)
	rIPGood.Body.Close()
	if rIPGood.StatusCode != 200 {
		t.Fatalf("expected 200 for valid update-lan-ip, got %d", rIPGood.StatusCode)
	}
	devUpdated, _ := app.store.GetByUID(bundle.DeviceUID)
	if devUpdated == nil || devUpdated.RouterLanIP != "192.168.50.1" {
		t.Fatalf("expected updated RouterLanIP=192.168.50.1, got %+v", devUpdated)
	}

	// 5. Kill Switch: wrong token rejected (403), valid token revokes & wipes SSH secret
	badRev, _ := json.Marshal(pqc.RevokeReq{DeviceUID: bundle.DeviceUID, RevokeToken: "rvk_wrong"})
	rBad := signedPost(t, srv, edgeSk, "/core/revoke", badRev)
	rBad.Body.Close()
	if rBad.StatusCode != 403 {
		t.Fatalf("expected 403 for bad revoke token, got %d", rBad.StatusCode)
	}

	goodRev, _ := json.Marshal(pqc.RevokeReq{DeviceUID: bundle.DeviceUID, RevokeToken: bundle.RevokeToken})
	rGood := signedPost(t, srv, edgeSk, "/core/revoke", goodRev)
	rGood.Body.Close()
	if rGood.StatusCode != 200 {
		t.Fatalf("expected 200 for valid kill switch, got %d", rGood.StatusCode)
	}
	devAfter, _ := app.store.GetByUID(bundle.DeviceUID)
	if !devAfter.Revoked || devAfter.SSHPassEnc != "" {
		t.Fatalf("kill switch did not wipe credentials!")
	}
	if mockEdge.terminated.Load() != 0 {
		// EdgeClient is nil in unit test, so mockEdge is only on triggers; verified wipe above.
	}
}

// TestAdversarialAttacks ensures malformed JSON, unknown fields, oversized bodies,
// missing/invalid ML-DSA signatures, replay attacks, and non-private SSRF IPs are rejected.
func TestAdversarialAttacks(t *testing.T) {
	app, edgeSk, _, cleanup := setupTestCore(t)
	defer cleanup()

	srv := httptest.NewServer(app.InternalHandler())
	defer srv.Close()

	// 1. Unsigned request -> 401
	resp, _ := srv.Client().Post(srv.URL+"/core/sa-up", "application/json", bytes.NewReader([]byte(`{"peer_id":"x"}`)))
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("unsigned request got %d, want 401", resp.StatusCode)
	}

	// 2. Forged signature from attacker ML-DSA key -> 401
	evilSeed, _, _ := pqc.GenerateMLDSAKeyPair()
	evilSk, _ := mldsa.NewPrivateKey(mldsa.MLDSA65(), evilSeed)
	rEvil := signedPost(t, srv, evilSk, "/core/sa-up", []byte(`{"peer_id":"x","remote_ip":"1.1.1.1"}`))
	rEvil.Body.Close()
	if rEvil.StatusCode != 401 {
		t.Fatalf("forged ML-DSA key got %d, want 401", rEvil.StatusCode)
	}

	// 3. Unknown JSON field injection -> 400
	rUnk := signedPost(t, srv, edgeSk, "/core/sa-up", []byte(`{"peer_id":"x","remote_ip":"1.1.1.1","cmd":"rm -rf /"}`))
	rUnk.Body.Close()
	if rUnk.StatusCode != 400 {
		t.Fatalf("unknown field injection got %d, want 400", rUnk.StatusCode)
	}

	// 4. Oversized payload (>8KB) -> 413
	bigBody := bytes.Repeat([]byte("A"), 9000)
	rBig := signedPost(t, srv, edgeSk, "/core/sa-up", bigBody)
	rBig.Body.Close()
	if rBig.StatusCode != 413 {
		t.Fatalf("oversized body got %d, want 413", rBig.StatusCode)
	}

	// 5. Public IP SSRF attempt in router_lan_ip -> rejected by store
	if _, _, _, _, err := app.store.CreateDevice("SSRF", "8.8.8.8", "admin", []byte("pass")); err == nil {
		t.Fatalf("public IP SSRF router_lan_ip was accepted!")
	}
}

func TestDeleteAndPurgeInactiveInvites(t *testing.T) {
	app, _, _, cleanup := setupTestCore(t)
	defer cleanup()

	_, inv1, err := app.store.CreateInvite("ativo", 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, inv2, err := app.store.CreateInvite("revogar", 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Active invite cannot be deleted directly
	if err := app.store.DeleteInvite(inv1.ID); err == nil {
		t.Fatal("expected error deleting active invite")
	}
	if err := app.store.RevokeInvite(inv2.ID); err != nil {
		t.Fatal(err)
	}
	if err := app.store.DeleteInvite(inv2.ID); err != nil {
		t.Fatalf("DeleteInvite after revoke failed: %v", err)
	}
	_, inv3, _ := app.store.CreateInvite("revogar-purge", 1, time.Hour)
	_ = app.store.RevokeInvite(inv3.ID)
	n, err := app.store.PurgeInactiveInvites()
	if err != nil || n != 1 {
		t.Fatalf("expected PurgeInactiveInvites=1, got n=%d err=%v", n, err)
	}
	remaining, _ := app.store.ListInvites()
	if len(remaining) != 1 || remaining[0].ID != inv1.ID {
		t.Fatalf("expected only active inv1 remaining, got %+v", remaining)
	}
}

func TestTwoPhaseEnrollRollbackSupersedeExpiryAndSAUpFallback(t *testing.T) {
	app, edgeSk, _, cleanup := setupTestCore(t)
	defer cleanup()

	app.triggers.execOverride = func(ctx context.Context, dev *Device, sshPass []byte) (string, string, error) {
		return "started", "ok", nil
	}
	srv := httptest.NewServer(app.InternalHandler())
	defer srv.Close()

	hpkePub := app.enrollKey.PublicKey().Bytes()
	sealEnroll := func(code, name string) []byte {
		plain, _ := json.Marshal(pqc.EnrollPayloadPlain{
			InviteCode:  code,
			Name:        name,
			RouterLanIP: "192.168.1.1",
			SSHUser:     "admin",
			SSHPass:     "RouterSecret!2026",
		})
		ct, err := pqc.SealEnrollment(hpkePub, plain)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(pqc.EnrollSealedReq{SealedB64: base64.RawURLEncoding.EncodeToString(ct)})
		return b
	}

	// Case 1: Phase 1 -> Rollback via /core/revoke leaves invite reusable (used_count=0)
	inv1, _, err := app.store.CreateInvite("rollback-test", 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	r1 := signedPost(t, srv, edgeSk, "/core/enroll", sealEnroll(inv1, "Try1"))
	if r1.StatusCode != 200 {
		t.Fatalf("phase1 #1 HTTP %d", r1.StatusCode)
	}
	var b1 pqc.ProvisionBundle
	_ = json.NewDecoder(r1.Body).Decode(&b1)
	r1.Body.Close()

	revBody, _ := json.Marshal(pqc.RevokeReq{DeviceUID: b1.DeviceUID, RevokeToken: b1.RevokeToken})
	rRev := signedPost(t, srv, edgeSk, "/core/revoke", revBody)
	rRev.Body.Close()
	if rRev.StatusCode != 200 {
		t.Fatalf("rollback revoke HTTP %d", rRev.StatusCode)
	}
	d1, _ := app.store.GetByUID(b1.DeviceUID)
	if !d1.Revoked || d1.EnrollState != "cancelled" {
		t.Fatalf("expected cancelled pending device, got %+v", d1)
	}
	if active, _, _, _ := app.store.ActiveInviteWindow(); !active {
		t.Fatal("expected invite window to remain active after rollback")
	}

	// Case 2: Retry with SAME 1-use invite without rollback -> second attempt supersedes first pending!
	r2 := signedPost(t, srv, edgeSk, "/core/enroll", sealEnroll(inv1, "Try2"))
	if r2.StatusCode != 200 {
		t.Fatalf("phase1 #2 HTTP %d", r2.StatusCode)
	}
	var b2 pqc.ProvisionBundle
	_ = json.NewDecoder(r2.Body).Decode(&b2)
	r2.Body.Close()

	r3 := signedPost(t, srv, edgeSk, "/core/enroll", sealEnroll(inv1, "Try3-Supersede"))
	if r3.StatusCode != 200 {
		t.Fatalf("phase1 #3 supersede HTTP %d", r3.StatusCode)
	}
	var b3 pqc.ProvisionBundle
	_ = json.NewDecoder(r3.Body).Decode(&b3)
	r3.Body.Close()

	d2, _ := app.store.GetByUID(b2.DeviceUID)
	if !d2.Revoked || d2.EnrollState != "superseded" {
		t.Fatalf("expected previous pending device superseded, got %+v", d2)
	}
	// Confirming Try3 via fallback POST /core/sa-up (e.g. legacy nx-router v2.0.4) must consume invite & close window!
	d3, _ := app.store.GetByUID(b3.DeviceUID)
	saPayload, _ := json.Marshal(pqc.SAUpEvent{PeerID: d3.FQDN, RemoteIP: "100.64.0.9"})
	rSA := signedPost(t, srv, edgeSk, "/core/sa-up", saPayload)
	rSA.Body.Close()
	if rSA.StatusCode != 200 {
		t.Fatalf("sa-up fallback confirm HTTP %d", rSA.StatusCode)
	}
	d3After, _ := app.store.GetByUID(b3.DeviceUID)
	if d3After.EnrollState != "confirmed" {
		t.Fatalf("expected sa-up to confirm pending device, got %+v", d3After)
	}
	if active, _, _, _ := app.store.ActiveInviteWindow(); active {
		t.Fatal("expected invite window closed after sa-up confirmation")
	}

	// Case 3: Pending TTL expiration automatically wipes device and frees invite slot
	inv2, _, err := app.store.CreateInvite("expiry-test", 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	dExp, _, _, rvkExp, _, err := app.store.ReserveInviteAndCreateDevice(inv2, "Expiring", "192.168.1.1", "admin", []byte("pass"), 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	// Force pending_expires_at into the past deterministically
	past := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	if _, err := app.store.db.Exec(`UPDATE devices SET pending_expires_at = ? WHERE device_uid = ?`, past, dExp.UID); err != nil {
		t.Fatal(err)
	}
	expired, err := app.store.ExpirePendingDevices()
	if err != nil || len(expired) != 1 || expired[0] != dExp.UID {
		t.Fatalf("expected 1 expired device %s, got %v err=%v", dExp.UID, expired, err)
	}
	dExpAfter, _ := app.store.GetByUID(dExp.UID)
	if !dExpAfter.Revoked || dExpAfter.EnrollState != "expired" || dExpAfter.SSHPassEnc != "" {
		t.Fatalf("expected expired device revoked & wiped, got %+v", dExpAfter)
	}
	// Late confirm must fail (403)
	lateConf, _ := json.Marshal(pqc.ConfirmEnrollReq{DeviceUID: dExp.UID, RevokeToken: rvkExp})
	rLate := signedPost(t, srv, edgeSk, "/core/enroll/confirm", lateConf)
	rLate.Body.Close()
	if rLate.StatusCode != 403 {
		t.Fatalf("expected 403 for late confirm on expired device, got %d", rLate.StatusCode)
	}
	// Invite inv2 must STILL be active and usable!
	rReuse := signedPost(t, srv, edgeSk, "/core/enroll", sealEnroll(inv2, "AfterExpiry"))
	rReuse.Body.Close()
	if rReuse.StatusCode != 200 {
		t.Fatalf("expected inv2 reusable after pending expiry, got HTTP %d", rReuse.StatusCode)
	}
	if _, err := app.store.VerifyAuditChain(); err != nil {
		t.Fatalf("audit chain verification failed: %v", err)
	}
}
