package main

import (
	"bytes"
	"context"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"nx-acs/pkg/pqc"
)

type CoreApp struct {
	store           *Store
	triggers        *TriggerManager
	edge            *EdgeClient
	coreSigner      *mldsa.PrivateKey
	edgeVerify      *mldsa.PublicKey
	enrollKey       hpke.PrivateKey
	replay          *pqc.ReplayGuard
	publicGW        string
	serverID        string
	enrollPublicURL string
	inviteBaseURL   string
	adminToken      string

	metaMu         sync.RWMutex
	edgeCertSHA256 string
}

func (a *CoreApp) currentEnrollWindow() pqc.EnrollWindowReq {
	active, latest, cnt, err := a.store.ActiveInviteWindow()
	if err != nil || !active {
		return pqc.EnrollWindowReq{Active: false, OpenCount: 0}
	}
	return pqc.EnrollWindowReq{
		Active:    true,
		Until:     latest.UTC().Format(time.RFC3339),
		OpenCount: cnt,
	}
}

func (a *CoreApp) syncEnrollWindow(ctx context.Context) (*pqc.EnrollWindowResp, error) {
	if a.edge == nil {
		return nil, nil
	}
	win := a.currentEnrollWindow()
	resp, err := a.edge.SetEnrollWindow(ctx, win)
	if err == nil && resp != nil && resp.CertSHA256 != "" {
		a.metaMu.Lock()
		a.edgeCertSHA256 = resp.CertSHA256
		a.metaMu.Unlock()
	}
	return resp, err
}

func (a *CoreApp) getEdgeCertSHA256() string {
	a.metaMu.RLock()
	s := a.edgeCertSHA256
	a.metaMu.RUnlock()
	return s
}

func (a *CoreApp) mldsaSHA256() string {
	if a.coreSigner == nil {
		return ""
	}
	return pqc.SHA256Hex(a.coreSigner.PublicKey().Bytes())
}

func (a *CoreApp) effectiveEnrollURL() string {
	if s := strings.TrimRight(strings.TrimSpace(a.enrollPublicURL), "/"); s != "" {
		return s
	}
	if a.publicGW != "" {
		return "https://" + a.publicGW + ":8443"
	}
	return ""
}

func (a *CoreApp) verifyEdge(h func(w http.ResponseWriter, r *http.Request, body []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 8<<10+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "read body failed"})
			return
		}
		if len(body) > 8<<10 {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "body exceeds 8KB limit"})
			return
		}
		if err := pqc.VerifySignedRequest(a.edgeVerify, a.replay, r, body); err != nil {
			a.store.AddAudit("edge", "pqc_auth_failed", "denied", err.Error())
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
			return
		}
		h(w, r, body)
	}
}

func (a *CoreApp) expirePendingAndSync(ctx context.Context) {
	expired, err := a.store.ExpirePendingDevices()
	if err != nil {
		log.Printf("expirePendingDevices err: %v", err)
		return
	}
	if len(expired) == 0 {
		return
	}
	if a.edge != nil {
		for _, uid := range expired {
			_ = a.edge.TerminateSA(ctx, uid)
		}
	}
	a.syncEdgeAsync()
}

func (a *CoreApp) syncEdgeAsync() {
	if a.edge == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		peers, err := a.store.ActivePeerSpecs()
		if err != nil {
			log.Printf("syncEdge list peers err: %v", err)
			return
		}
		win := a.currentEnrollWindow()
		if err := a.edge.SyncPeers(ctx, peers, &win); err != nil {
			log.Printf("syncEdge push err: %v", err)
		}
		if _, err := a.syncEnrollWindow(ctx); err != nil {
			log.Printf("syncEdge enroll-window err: %v", err)
		}
	}()
}

// InternalHandler serves ONLY mTLS 1.3 PQC + ML-DSA-65 signed RPCs from nx-edge.
func (a *CoreApp) InternalHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /core/healthz", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, _ []byte) {
		writeJSON(w, 200, map[string]any{"ok": true, "service": "nx-core"})
	}))

	// Stateless edge cold-start reconciliation
	mux.HandleFunc("GET /core/peers", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, _ []byte) {
		_, _ = a.store.ExpirePendingDevices()
		peers, err := a.store.ActivePeerSpecs()
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": "peer list failed"})
			return
		}
		win := a.currentEnrollWindow()
		writeJSON(w, 200, pqc.SyncPeersReq{Peers: peers, EnrollWindow: &win})
	}))

	// Fixed hook event #1: strongSwan SA-up from nx-edge
	mux.HandleFunc("POST /core/sa-up", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var ev pqc.SAUpEvent
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 4<<10, &ev); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		dev, err := a.store.GetByFQDN(strings.TrimSpace(ev.PeerID))
		if err != nil || dev.Revoked || dev.Paused {
			writeJSON(w, 404, map[string]any{"error": "unknown, paused, or revoked peer"})
			return
		}
		if dev.EnrollState == "pending" {
			confirmedNow, cerr := a.store.ConfirmPendingDevice(dev.UID, "ipsec_sa_up")
			if cerr != nil {
				a.syncEdgeAsync()
				writeJSON(w, 403, map[string]any{"error": cerr.Error()})
				return
			}
			if confirmedNow {
				a.syncEdgeAsync()
			}
		}
		a.store.MarkSAUp(dev.UID)
		a.store.AddAudit(dev.UID, "ipsec_sa_up", "ok", "remote_ip="+ev.RemoteIP)
		queued, saturated := a.triggers.Enqueue(dev.UID, "ipsec_sa_up")
		if saturated {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "trigger queue saturated"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "uid": dev.UID, "queued": queued})
	}))

	// Fixed hook event #2: TR-069 Inform forwarded from nx-edge over xfrm<id>
	mux.HandleFunc("POST /core/inform", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var ev pqc.InformEvent
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 4<<10, &ev); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		dev, err := a.store.GetByMgmtIP(strings.TrimSpace(ev.MgmtIP))
		if err != nil || dev.Revoked || dev.Paused {
			writeJSON(w, 404, map[string]any{"error": "unknown, paused, or revoked device"})
			return
		}
		if ev.CWMPUser != "" {
			wantPass, err := a.store.OpenCWMPPass(dev)
			if err != nil || subtle.ConstantTimeCompare([]byte(ev.CWMPUser), []byte(dev.CWMPUser)) != 1 || subtle.ConstantTimeCompare([]byte(ev.CWMPPass), []byte(wantPass)) != 1 {
				a.store.AddAudit(dev.UID, "cwmp_auth_failed", "denied", "mgmt_ip="+ev.MgmtIP)
				writeJSON(w, 401, map[string]any{"error": "invalid cwmp credentials"})
				return
			}
		}
		if dev.EnrollState == "pending" {
			confirmedNow, cerr := a.store.ConfirmPendingDevice(dev.UID, "tr069_inform")
			if cerr != nil {
				a.syncEdgeAsync()
				writeJSON(w, 403, map[string]any{"error": cerr.Error()})
				return
			}
			if confirmedNow {
				a.syncEdgeAsync()
			}
		}
		if err := a.store.PinHardware(dev.UID, ev.OUI, ev.SerialNumber); err != nil {
			writeJSON(w, 403, map[string]any{"error": err.Error()})
			return
		}
		a.store.MarkInform(dev.UID)
		a.store.AddAudit(dev.UID, "tr069_inform", "ok", "sn="+ev.SerialNumber+" events="+strings.Join(ev.Events, ","))
		queued, saturated := a.triggers.Enqueue(dev.UID, "tr069_inform")
		if saturated {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "trigger queue saturated"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "uid": dev.UID, "queued": queued})
	}))

	// PQC Enrollment Public Key Bundle (HPKE ML-KEM-768+X25519 signed with ML-DSA-65)
	mux.HandleFunc("GET /core/enroll-key", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, _ []byte) {
		hpkePub := a.enrollKey.PublicKey().Bytes()
		mldsaPub := a.coreSigner.PublicKey().Bytes()
		sig, err := pqc.SignBytes(a.coreSigner, "nx-acs-enroll-pubkey-v2", hpkePub)
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": "sign failed"})
			return
		}
		writeJSON(w, 200, pqc.EnrollPubKeyBundle{
			Version:        2,
			Suite:          "HPKE-MLKEM768X25519-HKDFSHA256-AES256GCM+MLDSA65",
			HPKEPubKeyB64:  base64.RawURLEncoding.EncodeToString(hpkePub),
			MLDSAPubKeyB64: base64.RawURLEncoding.EncodeToString(mldsaPub),
			SignatureB64:   sig,
		})
	}))

	// PQC Sealed Enrollment Phase 1: create pending device WITHOUT consuming the invite or closing edge enroll window.
	mux.HandleFunc("POST /core/enroll", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req pqc.EnrollSealedReq
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 8<<10, &req); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		ct, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(req.SealedB64))
		if err != nil || len(ct) < 64 {
			writeJSON(w, 400, map[string]any{"error": "invalid sealed_b64"})
			return
		}
		plain, err := pqc.OpenEnrollment(a.enrollKey, ct)
		if err != nil {
			a.store.AddAudit("enroll", "hpke_open_failed", "denied", "invalid sealed envelope")
			writeJSON(w, 400, map[string]any{"error": "HPKE decryption failed"})
			return
		}
		defer clear(plain)

		var p pqc.EnrollPayloadPlain
		if err := pqc.DecodeStrictJSON(bytes.NewReader(plain), 2<<10, &p); err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid enrollment payload: " + err.Error()})
			return
		}
		passBytes := []byte(p.SSHPass)
		defer clear(passBytes)

		dev, psk, cwmpPass, revokeToken, superseded, err := a.store.ReserveInviteAndCreateDevice(p.InviteCode, p.Name, p.RouterLanIP, p.SSHUser, passBytes, PendingEnrollTTL)
		if err != nil {
			code := 400
			if strings.Contains(err.Error(), "invite") {
				code = 403
			}
			writeJSON(w, code, map[string]any{"error": err.Error()})
			return
		}
		// Sync peer table to nx-edge immediately (keeping the invite window open until phase 2 confirm!)
		if a.edge != nil {
			for _, oldUID := range superseded {
				_ = a.edge.TerminateSA(r.Context(), oldUID)
			}
			if peers, err := a.store.ActivePeerSpecs(); err == nil {
				win := a.currentEnrollWindow()
				_ = a.edge.SyncPeers(r.Context(), peers, &win)
			}
		}
		bundle := a.signedBundle(dev, psk, cwmpPass, revokeToken)
		writeJSON(w, 200, bundle)
	}))

	// PQC Sealed Enrollment Phase 2: router confirms local setup succeeded -> consume invite & close edge window if last.
	mux.HandleFunc("POST /core/enroll/confirm", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req pqc.ConfirmEnrollReq
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 2<<10, &req); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		dev, err := a.store.VerifyRevokeToken(req.DeviceUID, req.RevokeToken)
		if err != nil {
			writeJSON(w, 403, map[string]any{"error": err.Error()})
			return
		}
		confirmedNow, err := a.store.ConfirmPendingDevice(dev.UID, "router_confirm")
		if err != nil {
			a.syncEdgeAsync()
			writeJSON(w, 403, map[string]any{"error": err.Error()})
			return
		}
		if a.edge != nil && confirmedNow {
			if peers, err := a.store.ActivePeerSpecs(); err == nil {
				win := a.currentEnrollWindow()
				_ = a.edge.SyncPeers(r.Context(), peers, &win)
			}
			_, _ = a.syncEnrollWindow(r.Context())
		}
		writeJSON(w, 200, map[string]any{"ok": true, "uid": dev.UID, "confirmed": true})
	}))

	// Kill Switch: owner deletes their device + wipes encrypted credentials using revoke_token
	mux.HandleFunc("POST /core/revoke", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req pqc.RevokeReq
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 2<<10, &req); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		dev, err := a.store.VerifyRevokeToken(req.DeviceUID, req.RevokeToken)
		if err != nil {
			writeJSON(w, 403, map[string]any{"error": err.Error()})
			return
		}
		if err := a.store.RevokeAndWipe(dev.UID, "owner_kill_switch"); err != nil {
			writeJSON(w, 500, map[string]any{"error": "revoke failed"})
			return
		}
		if a.edge != nil {
			_ = a.edge.TerminateSA(r.Context(), dev.UID)
		}
		a.syncEdgeAsync()
		writeJSON(w, 200, map[string]any{"ok": true, "revoked": dev.UID})
	}))

	// Self-repair: enrolled router notifies a changed br0 LAN IP over its existing IPSec tunnel
	mux.HandleFunc("POST /core/update-lan-ip", a.verifyEdge(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req pqc.UpdateLanIPReq
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 2<<10, &req); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		dev, err := a.store.VerifyRevokeToken(req.DeviceUID, req.RevokeToken)
		if err != nil {
			writeJSON(w, 403, map[string]any{"error": err.Error()})
			return
		}
		newIP := strings.TrimSpace(req.NewLanIP)
		if err := a.store.UpdateDeviceLanIP(dev.UID, newIP); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		// Reply 200 FIRST so the HTTP response cleanly crosses the old IPSec SA before edge swaps remote_ts!
		writeJSON(w, 200, map[string]any{"ok": true, "uid": dev.UID, "router_lan_ip": newIP})
		go func() {
			time.Sleep(1500 * time.Millisecond)
			a.syncEdgeAsync()
		}()
	}))

	return mux
}

// AdminHandler serves ONLY WireGuard (wg0) + localhost management API, optionally protected by Bearer token.
func (a *CoreApp) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if a.adminToken != "" {
				got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
				if subtle.ConstantTimeCompare([]byte(got), []byte(a.adminToken)) != 1 {
					writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "admin bearer token required"})
					return
				}
			}
			h(w, r)
		}
	}

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "nx-core ok\n")
	})

	mux.HandleFunc("GET /api/overview", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = a.store.ExpirePendingDevices()
		devs, _ := a.store.ListDevices(true)
		var activeDev, pendingDev, pausedDev, revokedDev int
		for _, d := range devs {
			switch {
			case d.Revoked:
				revokedDev++
			case d.EnrollState == "pending":
				pendingDev++
			case d.Paused:
				pausedDev++
			default:
				activeDev++
			}
		}
		win := a.currentEnrollWindow()
		edgeCert := a.getEdgeCertSHA256()
		if edgeCert == "" && a.edge != nil {
			if resp, err := a.syncEnrollWindow(r.Context()); err == nil && resp != nil {
				edgeCert = resp.CertSHA256
			}
		}
		writeJSON(w, 200, map[string]any{
			"version":          coreVersion,
			"devices_active":   activeDev,
			"devices_pending":  pendingDev,
			"devices_paused":   pausedDev,
			"devices_revoked":  revokedDev,
			"enroll_window":    win,
			"enroll_url":       a.effectiveEnrollURL(),
			"edge_cert_sha256": edgeCert,
			"mldsa_sha256":     a.mldsaSHA256(),
			"public_gw":        a.publicGW,
			"server_id":        a.serverID,
			"peer_domain":      a.store.peerDomain,
		})
	}))

	mux.HandleFunc("GET /api/devices", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = a.store.ExpirePendingDevices()
		devs, err := a.store.ListDevices(true)
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"devices": devs})
	}))

	mux.HandleFunc("POST /api/devices", auth(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Name        string `json:"name"`
			RouterLanIP string `json:"router_lan_ip"`
			SSHUser     string `json:"ssh_user"`
			SSHPass     string `json:"ssh_pass"`
		}
		if err := pqc.DecodeStrictJSON(r.Body, 4<<10, &q); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		passBytes := []byte(q.SSHPass)
		defer clear(passBytes)
		dev, psk, cwmpPass, revokeToken, err := a.store.CreateDevice(q.Name, q.RouterLanIP, q.SSHUser, passBytes)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		a.syncEdgeAsync()
		bundle := a.signedBundle(dev, psk, cwmpPass, revokeToken)
		writeJSON(w, 200, map[string]any{"device": dev, "bundle": bundle})
	}))

	mux.HandleFunc("GET /api/devices/{uid}/bundle", auth(func(w http.ResponseWriter, r *http.Request) {
		uid := r.PathValue("uid")
		d, err := a.store.GetByUID(uid)
		if err != nil || d.Revoked {
			writeJSON(w, 404, map[string]any{"error": "device not found or revoked"})
			return
		}
		psk, err := a.store.OpenPSK(d)
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": "open psk failed"})
			return
		}
		cwmpPass, err := a.store.OpenCWMPPass(d)
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": "open cwmp failed"})
			return
		}
		writeJSON(w, 200, a.signedBundle(d, psk, cwmpPass, ""))
	}))

	mux.HandleFunc("POST /api/devices/{uid}/pause", auth(func(w http.ResponseWriter, r *http.Request) {
		uid := r.PathValue("uid")
		var q struct {
			Paused bool `json:"paused"`
		}
		if err := pqc.DecodeStrictJSON(r.Body, 1<<10, &q); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		if err := a.store.SetDevicePaused(uid, q.Paused); err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		if q.Paused && a.edge != nil {
			_ = a.edge.TerminateSA(r.Context(), uid)
		}
		a.syncEdgeAsync()
		writeJSON(w, 200, map[string]any{"ok": true, "uid": uid, "paused": q.Paused})
	}))

	mux.HandleFunc("POST /api/devices/{uid}/rename", auth(func(w http.ResponseWriter, r *http.Request) {
		uid := r.PathValue("uid")
		var q struct {
			Name string `json:"name"`
		}
		if err := pqc.DecodeStrictJSON(r.Body, 1<<10, &q); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		if err := a.store.RenameDevice(uid, q.Name); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "uid": uid, "name": strings.TrimSpace(q.Name)})
	}))

	mux.HandleFunc("POST /api/devices/{uid}/reset-circuit", auth(func(w http.ResponseWriter, r *http.Request) {
		uid := r.PathValue("uid")
		if err := a.store.ResetDeviceCircuit(uid); err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "uid": uid})
	}))

	mux.HandleFunc("GET /api/audit", auth(func(w http.ResponseWriter, r *http.Request) {
		uid := strings.TrimSpace(r.URL.Query().Get("uid"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 80
		}
		items, err := a.store.FilteredAudit(uid, limit)
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"audit": items})
	}))

	mux.HandleFunc("GET /api/audit/verify", auth(func(w http.ResponseWriter, r *http.Request) {
		n, err := a.store.VerifyAuditChain()
		if err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "verified": n, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "verified_entries": n})
	}))

	mux.HandleFunc("GET /api/invites", auth(func(w http.ResponseWriter, r *http.Request) {
		list, err := a.store.ListInvites()
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{
			"invites":       list,
			"enroll_window": a.currentEnrollWindow(),
		})
	}))

	mux.HandleFunc("POST /api/invites", auth(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Label      string `json:"label"`
			MaxUses    int    `json:"max_uses"`
			TTLHours   int    `json:"ttl_hours"`
			TTLMinutes int    `json:"ttl_minutes"`
		}
		if err := pqc.DecodeStrictJSON(r.Body, 2<<10, &q); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		var ttl time.Duration
		if q.TTLMinutes > 0 {
			ttl = time.Duration(q.TTLMinutes) * time.Minute
		} else if q.TTLHours > 0 {
			ttl = time.Duration(q.TTLHours) * time.Hour
		} else {
			ttl = 24 * time.Hour
		}
		code, inv, err := a.store.CreateInvite(q.Label, q.MaxUses, ttl)
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		// Immediately open/extend the invite-gated TLS listener on nx-edge and fetch its pinned cert SHA-256
		if resp, err := a.syncEnrollWindow(r.Context()); err != nil {
			log.Printf("warning: open edge enroll window failed: %v", err)
		} else if resp != nil && resp.CertSHA256 != "" {
			a.metaMu.Lock()
			a.edgeCertSHA256 = resp.CertSHA256
			a.metaMu.Unlock()
		}
		ticketObj := pqc.InviteTicket{
			V:           2,
			Code:        code,
			EnrollURL:   a.effectiveEnrollURL(),
			CertSHA256:  a.getEdgeCertSHA256(),
			MLDSASHA256: a.mldsaSHA256(),
			ExpiresAt:   inv.ExpiresAt,
			Label:       inv.Label,
		}
		ticket, _ := pqc.EncodeInviteTicket(ticketObj)
		lanEnrollLink := "http://192.168.1.1:8620/enroll?t=" + url.QueryEscape(ticket)
		appEnrollLink := "nx620v://enroll?t=" + url.QueryEscape(ticket)
		enrollLink := lanEnrollLink
		if base := strings.TrimSpace(a.inviteBaseURL); base != "" && !strings.EqualFold(base, "local") {
			enrollLink = strings.TrimRight(base, "/") + "/#t=" + url.QueryEscape(ticket)
		}
		writeJSON(w, 200, map[string]any{
			"invite_code":     code,
			"invite":          inv,
			"ticket":          ticket,
			"enroll_link":     enrollLink,
			"lan_enroll_link": lanEnrollLink,
			"app_enroll_link": appEnrollLink,
			"enroll_window":   a.currentEnrollWindow(),
		})
	}))

	mux.HandleFunc("POST /api/invites/{id}/revoke", auth(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid invite id"})
			return
		}
		if err := a.store.RevokeInvite(id); err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		_, _ = a.syncEnrollWindow(r.Context())
		writeJSON(w, 200, map[string]any{
			"ok":            true,
			"revoked_id":    id,
			"enroll_window": a.currentEnrollWindow(),
		})
	}))

	mux.HandleFunc("POST /api/invites/{id}/delete", auth(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid invite id"})
			return
		}
		if err := a.store.DeleteInvite(id); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "deleted_id": id})
	}))

	mux.HandleFunc("POST /api/invites/purge", auth(func(w http.ResponseWriter, r *http.Request) {
		n, err := a.store.PurgeInactiveInvites()
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "deleted": n})
	}))

	mux.HandleFunc("POST /api/devices/{uid}/trigger", auth(func(w http.ResponseWriter, r *http.Request) {
		res := a.triggers.TriggerNow(r.Context(), r.PathValue("uid"), "admin_api")
		code := 200
		if !res.OK {
			code = 502
		}
		writeJSON(w, code, res)
	}))

	mux.HandleFunc("POST /api/devices/{uid}/revoke", auth(func(w http.ResponseWriter, r *http.Request) {
		uid := r.PathValue("uid")
		if err := a.store.RevokeAndWipe(uid, "admin_revoke"); err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		if a.edge != nil {
			_ = a.edge.TerminateSA(r.Context(), uid)
		}
		a.syncEdgeAsync()
		writeJSON(w, 200, map[string]any{"ok": true, "revoked": uid})
	}))
	return mux
}

func (a *CoreApp) signedBundle(d *Device, psk, cwmpPass, revokeToken string) pqc.ProvisionBundle {
	b := pqc.BuildProvisionBundle(d.ID, d.UID, d.Name, d.FQDN, d.MgmtIP, d.RouterLanIP, psk, d.CWMPUser, cwmpPass, revokeToken, a.publicGW, a.serverID)
	unsigned, _ := json.Marshal(b)
	if a.coreSigner != nil {
		if sig, err := pqc.SignBytes(a.coreSigner, "nx-acs-provision-bundle-v2", unsigned); err == nil {
			b.SignatureB64 = sig
		}
	}
	return b
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
