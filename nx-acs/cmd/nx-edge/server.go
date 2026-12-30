package main

import (
	"bytes"
	"crypto/mldsa"
	"crypto/subtle"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"nx-acs/pkg/pqc"
)

const informRespXML = `<?xml version="1.0" encoding="UTF-8"?>
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" xmlns:cwmp="urn:dslforum-org:cwmp-1-0">
  <soap:Header><cwmp:ID soap:mustUnderstand="1">%s</cwmp:ID></soap:Header>
  <soap:Body><cwmp:InformResponse><MaxEnvelopes>1</MaxEnvelopes></cwmp:InformResponse></soap:Body>
</soap:Envelope>`

type rateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*ipBucket
	limit   int
	window  time.Duration
}

type ipBucket struct {
	count int
	reset time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{buckets: map[string]*ipBucket{}, limit: limit, window: window}
}

func (rl *rateLimiter) Allow(ip string) bool {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if len(rl.buckets) > 4096 {
		clear(rl.buckets)
	}
	b := rl.buckets[ip]
	if b == nil || now.After(b.reset) {
		rl.buckets[ip] = &ipBucket{count: 1, reset: now.Add(rl.window)}
		return true
	}
	if b.count >= rl.limit {
		return false
	}
	b.count++
	return true
}

type EdgeApp struct {
	ipsec      *IPSecManager
	core       *CoreClient
	coreVerify *mldsa.PublicKey
	replay     *pqc.ReplayGuard
	hookToken  string
	enrollRL   *rateLimiter
	enrollWin  *EnrollWindowManager
}

func (e *EdgeApp) verifyCore(h func(w http.ResponseWriter, r *http.Request, body []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10+1))
		if err != nil || len(body) > 256<<10 {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		if err := pqc.VerifySignedRequest(e.coreVerify, e.replay, r, body); err != nil {
			log.Printf("nx-edge rejected unsigned/replayed core req %s: %v", r.URL.Path, err)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h(w, r, body)
	}
}

// ControlHandler serves mTLS 1.3 PQC + ML-DSA-65 signed RPCs from nx-core ONLY.
func (e *EdgeApp) ControlHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /edge/sync-peers", e.verifyCore(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req pqc.SyncPeersReq
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 256<<10, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := e.ipsec.Sync(req.Peers); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if req.EnrollWindow != nil && e.enrollWin != nil {
			e.enrollWin.Apply(*req.EnrollWindow)
		}
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))

	mux.HandleFunc("POST /edge/enroll-window", e.verifyCore(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req pqc.EnrollWindowReq
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 2<<10, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var resp pqc.EnrollWindowResp
		if e.enrollWin != nil {
			resp = e.enrollWin.Apply(req)
		} else {
			resp = pqc.EnrollWindowResp{OK: true, Active: false}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_ = json.NewEncoder(w).Encode(resp)
	}))

	mux.HandleFunc("POST /edge/terminate", e.verifyCore(func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req pqc.TerminateSAReq
		if err := pqc.DecodeStrictJSON(bytes.NewReader(body), 2<<10, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := e.ipsec.TerminateSA(req.UID); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))

	// Scoped TCP Tunnel Proxy: allows nx-core to dial ONLY <peer.RouterLanIP>:<22|80> bound to peer.MgmtIP (xfrm<id>).
	mux.HandleFunc("POST /edge/dial", e.verifyCore(func(w http.ResponseWriter, r *http.Request, _ []byte) {
		uid := strings.TrimSpace(r.URL.Query().Get("uid"))
		port, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("port")))
		if err != nil || (port != 22 && port != 80) {
			http.Error(w, "only ports 22 and 80 allowed", http.StatusForbidden)
			return
		}
		peer, ok := e.ipsec.LookupPeer(uid)
		if !ok {
			http.Error(w, "unknown peer", http.StatusNotFound)
			return
		}
		localIP := net.ParseIP(peer.MgmtIP)
		if localIP == nil {
			http.Error(w, "invalid peer mgmt ip", http.StatusInternalServerError)
			return
		}
		dialer := &net.Dialer{
			LocalAddr: &net.TCPAddr{IP: localIP, Port: 0},
			Timeout:   8 * time.Second,
		}
		target := net.JoinHostPort(peer.RouterLanIP, strconv.Itoa(port))
		upstream, err := dialer.DialContext(r.Context(), "tcp4", target)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		clientConn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			upstream.Close()
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		defer clientConn.Close()
		defer upstream.Close()

		_, _ = io.WriteString(clientConn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: nx-tunnel\r\n\r\n")
		// Hard 50s total ceiling per trigger tunnel stream
		deadline := time.Now().Add(50 * time.Second)
		_ = clientConn.SetDeadline(deadline)
		_ = upstream.SetDeadline(deadline)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if brw.Reader.Buffered() > 0 {
				_, _ = io.CopyN(upstream, brw.Reader, int64(brw.Reader.Buffered()))
			}
			_, _ = io.Copy(upstream, clientConn)
			if tc, ok := upstream.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
		}()
		go func() {
			defer wg.Done()
			_, _ = io.Copy(clientConn, upstream)
		}()
		wg.Wait()
	}))

	return mux
}

// HookHandler runs strictly on 127.0.0.1:7546 for the strongSwan updown script.
func (e *EdgeApp) HookHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "nx-edge ok\n")
	})
	mux.HandleFunc("POST /internal/sa-up", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if host != "127.0.0.1" && host != "::1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if e.hookToken != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Hook-Token")), []byte(e.hookToken)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ev := pqc.SAUpEvent{
			PeerID:   strings.TrimSpace(r.URL.Query().Get("peer_id")),
			RemoteIP: strings.TrimSpace(r.URL.Query().Get("remote_ip")),
		}
		raw, _ := json.Marshal(ev)
		code, respBody, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/sa-up", raw)
		if err != nil {
			log.Printf("nx-edge forward sa-up failed: %v", err)
			http.Error(w, "core unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	})
	return mux
}

// CWMPHandler listens on :7547 (UFW allows ONLY xfrm+ decrypted IPSec interfaces).
// Also serves POST /v1/revoke so enrolled routers can execute Kill Switch over their
// own IPSec tunnel even while the public enrollment port is 100% closed (Black-Hole).
func (e *EdgeApp) CWMPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/revoke", func(w http.ResponseWriter, r *http.Request) {
		localAddr, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		mgmtIP := ""
		if ta, ok := localAddr.(*net.TCPAddr); ok && ta.IP != nil {
			mgmtIP = ta.IP.String()
		}
		peer, ok := e.ipsec.LookupByMgmtIP(mgmtIP)
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		var req pqc.RevokeReq
		if err := pqc.DecodeStrictJSON(r.Body, 2<<10, &req); err != nil {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		// Prevent cross-device revocation attempts from inside another peer's tunnel
		if req.DeviceUID != peer.UID {
			http.Error(w, `{"error":"uid mismatch"}`, http.StatusForbidden)
			return
		}
		raw, _ := json.Marshal(req)
		code, respBody, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/revoke", raw)
		if err != nil {
			http.Error(w, `{"error":"core unavailable"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	})
	mux.HandleFunc("POST /v1/enroll/confirm", func(w http.ResponseWriter, r *http.Request) {
		localAddr, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		mgmtIP := ""
		if ta, ok := localAddr.(*net.TCPAddr); ok && ta.IP != nil {
			mgmtIP = ta.IP.String()
		}
		peer, ok := e.ipsec.LookupByMgmtIP(mgmtIP)
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		var req pqc.ConfirmEnrollReq
		if err := pqc.DecodeStrictJSON(r.Body, 2<<10, &req); err != nil {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		if req.DeviceUID != peer.UID {
			http.Error(w, `{"error":"uid mismatch"}`, http.StatusForbidden)
			return
		}
		raw, _ := json.Marshal(req)
		code, respBody, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/enroll/confirm", raw)
		if err != nil {
			http.Error(w, `{"error":"core unavailable"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	})
	mux.HandleFunc("POST /v1/update-lan-ip", func(w http.ResponseWriter, r *http.Request) {
		localAddr, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		mgmtIP := ""
		if ta, ok := localAddr.(*net.TCPAddr); ok && ta.IP != nil {
			mgmtIP = ta.IP.String()
		}
		peer, ok := e.ipsec.LookupByMgmtIP(mgmtIP)
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		var req pqc.UpdateLanIPReq
		if err := pqc.DecodeStrictJSON(r.Body, 2<<10, &req); err != nil {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		if req.DeviceUID != peer.UID {
			http.Error(w, `{"error":"uid mismatch"}`, http.StatusForbidden)
			return
		}
		raw, _ := json.Marshal(req)
		code, respBody, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/update-lan-ip", raw)
		if err != nil {
			http.Error(w, `{"error":"core unavailable"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		localAddr, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		mgmtIP := ""
		if ta, ok := localAddr.(*net.TCPAddr); ok && ta.IP != nil {
			mgmtIP = ta.IP.String()
		}
		if _, ok := e.ipsec.LookupByMgmtIP(mgmtIP); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		if err != nil || len(bytes.TrimSpace(body)) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		msgID, oui, prod, sn, events, isInf := parseInform(body)
		if !isInf {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		u, p, _ := r.BasicAuth()
		ev := pqc.InformEvent{
			MgmtIP: mgmtIP, OUI: oui, ProductClass: prod, SerialNumber: sn, Events: events, CWMPUser: u, CWMPPass: p,
		}
		raw, _ := json.Marshal(ev)
		code, _, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/inform", raw)
		if err != nil || code >= 400 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		w.WriteHeader(200)
		_, _ = fmt.Fprintf(w, informRespXML, msgID)
	})
	return mux
}

// PublicEnrollHandler is a blind, rate-limited PQC HPKE pass-through (nx-edge cannot decrypt enrollment secrets).
func (e *EdgeApp) PublicEnrollHandler() http.Handler {
	mux := http.NewServeMux()
	limit := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ip, _, _ := net.SplitHostPort(r.RemoteAddr)
			if !e.enrollRL.Allow(ip) {
				w.Header().Set("Retry-After", "60")
				http.Error(w, `{"error":"rate limit exceeded"}`, http.StatusTooManyRequests)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /v1/enroll/pubkey", limit(func(w http.ResponseWriter, r *http.Request) {
		code, raw, err := e.core.doFailover(r.Context(), http.MethodGet, "/core/enroll-key", nil)
		if err != nil {
			http.Error(w, `{"error":"core unavailable"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(raw)
	}))
	mux.HandleFunc("POST /v1/enroll", limit(func(w http.ResponseWriter, r *http.Request) {
		var req pqc.EnrollSealedReq
		if err := pqc.DecodeStrictJSON(r.Body, 8<<10, &req); err != nil {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		raw, _ := json.Marshal(req)
		code, respBody, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/enroll", raw)
		if err != nil {
			http.Error(w, `{"error":"core unavailable"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	}))
	mux.HandleFunc("POST /v1/enroll/confirm", limit(func(w http.ResponseWriter, r *http.Request) {
		var req pqc.ConfirmEnrollReq
		if err := pqc.DecodeStrictJSON(r.Body, 2<<10, &req); err != nil {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		raw, _ := json.Marshal(req)
		code, respBody, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/enroll/confirm", raw)
		if err != nil {
			http.Error(w, `{"error":"core unavailable"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	}))
	mux.HandleFunc("POST /v1/revoke", limit(func(w http.ResponseWriter, r *http.Request) {
		var req pqc.RevokeReq
		if err := pqc.DecodeStrictJSON(r.Body, 2<<10, &req); err != nil {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		raw, _ := json.Marshal(req)
		code, respBody, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/revoke", raw)
		if err != nil {
			http.Error(w, `{"error":"core unavailable"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	}))
	mux.HandleFunc("POST /v1/update-lan-ip", limit(func(w http.ResponseWriter, r *http.Request) {
		var req pqc.UpdateLanIPReq
		if err := pqc.DecodeStrictJSON(r.Body, 2<<10, &req); err != nil {
			http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
			return
		}
		raw, _ := json.Marshal(req)
		code, respBody, err := e.core.doFailover(r.Context(), http.MethodPost, "/core/update-lan-ip", raw)
		if err != nil {
			http.Error(w, `{"error":"core unavailable"}`, http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	}))
	return mux
}

func parseInform(body []byte) (msgID, oui, prod, sn string, events []string, isInf bool) {
	dec := xml.NewDecoder(bytes.NewReader(body))
	inDev, inEv := false, false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "ID":
				var v string
				if dec.DecodeElement(&v, &t) == nil {
					msgID = strings.TrimSpace(v)
				}
			case "Inform":
				isInf = true
			case "DeviceId":
				inDev = true
			case "Event":
				inEv = true
			case "OUI":
				if inDev {
					var v string
					_ = dec.DecodeElement(&v, &t)
					oui = strings.TrimSpace(v)
				}
			case "ProductClass":
				if inDev {
					var v string
					_ = dec.DecodeElement(&v, &t)
					prod = strings.TrimSpace(v)
				}
			case "SerialNumber":
				if inDev {
					var v string
					_ = dec.DecodeElement(&v, &t)
					sn = strings.TrimSpace(v)
				}
			case "EventCode":
				if inEv {
					var v string
					if dec.DecodeElement(&v, &t) == nil && strings.TrimSpace(v) != "" {
						events = append(events, strings.TrimSpace(v))
					}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "DeviceId" {
				inDev = false
			}
			if t.Name.Local == "Event" {
				inEv = false
			}
		}
	}
	if msgID == "" {
		msgID = "1"
	}
	return
}
