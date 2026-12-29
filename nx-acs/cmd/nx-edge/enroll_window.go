package main

import (
	"context"
	"crypto/tls"
	"log"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"time"

	"nx-acs/pkg/pqc"
)

// EnrollWindowManager implements an invite-gated Black-Hole TLS 1.3 listener on nx-edge.
// When no active invites exist, the TCP port is completely closed (and optionally dropped
// at kernel level via the NX_ENROLL_GATE iptables chain -> 0 bytes returned to scanners).
type EnrollWindowManager struct {
	addr         string
	port         int
	tlsCfg       *tls.Config
	certSHA256   string
	handler      http.Handler
	gated        bool
	iptablesGate bool

	mu     sync.Mutex
	active bool
	srv    *http.Server
	ln     net.Listener
	timer  *time.Timer
	until  time.Time
}

func NewEnrollWindowManager(addr string, tlsCfg *tls.Config, certSHA256 string, handler http.Handler, gated, iptablesGate bool) *EnrollWindowManager {
	port := 8443
	if _, p, err := net.SplitHostPort(addr); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			port = n
		}
	}
	m := &EnrollWindowManager{
		addr:         addr,
		port:         port,
		tlsCfg:       tlsCfg,
		certSHA256:   certSHA256,
		handler:      handler,
		gated:        gated,
		iptablesGate: iptablesGate && runtime.GOOS == "linux",
	}
	if m.iptablesGate && m.gated {
		m.setIPTablesOpen(false)
	}
	return m
}

func (m *EnrollWindowManager) StartStaticIfUngated() error {
	if m.addr == "" || m.gated {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.openLocked(time.Time{})
}

func (m *EnrollWindowManager) Apply(req pqc.EnrollWindowReq) pqc.EnrollWindowResp {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.addr == "" {
		return pqc.EnrollWindowResp{OK: true, Active: false, CertSHA256: m.certSHA256}
	}
	if !m.gated {
		if !m.active {
			_ = m.openLocked(time.Time{})
		}
		return pqc.EnrollWindowResp{OK: true, Active: m.active, CertSHA256: m.certSHA256, ListenAddr: m.addr}
	}

	var until time.Time
	if req.Until != "" {
		if t, err := time.Parse(time.RFC3339, req.Until); err == nil {
			until = t
		}
	}
	if !req.Active || (!until.IsZero() && !until.After(time.Now())) {
		m.closeLocked("invite window closed")
		return pqc.EnrollWindowResp{OK: true, Active: false, CertSHA256: m.certSHA256, ListenAddr: m.addr}
	}

	if err := m.openLocked(until); err != nil {
		log.Printf("nx-edge enroll-window open err: %v", err)
		return pqc.EnrollWindowResp{OK: false, Active: m.active, CertSHA256: m.certSHA256, ListenAddr: m.addr}
	}
	return pqc.EnrollWindowResp{OK: true, Active: true, CertSHA256: m.certSHA256, ListenAddr: m.addr}
}

func (m *EnrollWindowManager) openLocked(until time.Time) error {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.until = until
	if !m.active {
		rawLn, err := net.Listen("tcp4", m.addr)
		if err != nil {
			return err
		}
		tlsLn := tls.NewListener(rawLn, m.tlsCfg.Clone())
		srv := &http.Server{
			Handler:           m.handler,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       20 * time.Second,
			IdleTimeout:       30 * time.Second,
		}
		m.ln = tlsLn
		m.srv = srv
		m.active = true
		if m.iptablesGate {
			m.setIPTablesOpen(true)
		}
		log.Printf("nx-edge invite-gated TLS 1.3 enrollment OPEN on %s (until=%s)", m.addr, until.Format(time.RFC3339))
		go func(s *http.Server, l net.Listener) {
			if err := s.Serve(l); err != nil && err != http.ErrServerClosed {
				log.Printf("nx-edge enroll server stopped: %v", err)
			}
		}(srv, tlsLn)
	}
	if !until.IsZero() {
		dur := time.Until(until) + 2*time.Second
		if dur < time.Second {
			dur = time.Second
		}
		m.timer = time.AfterFunc(dur, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.active && !m.until.IsZero() && time.Now().After(m.until) {
				m.closeLocked("invite window expired")
			}
		})
	}
	return nil
}

func (m *EnrollWindowManager) closeLocked(reason string) {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	if m.iptablesGate {
		m.setIPTablesOpen(false)
	}
	if !m.active {
		return
	}
	m.active = false
	m.until = time.Time{}
	srv := m.srv
	m.srv = nil
	m.ln = nil
	log.Printf("nx-edge invite-gated TLS 1.3 enrollment CLOSED (%s)", reason)
	if srv != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
		}()
	}
}

func (m *EnrollWindowManager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeLocked("shutdown")
}

func (m *EnrollWindowManager) setIPTablesOpen(open bool) {
	// Dedicated chain NX_ENROLL_GATE jumped from INPUT for TCP --dport <port>.
	// Flushed = 0-byte silent DROP (Black-Hole); Open = strict hashlimit ACCEPT.
	_ = exec.Command("iptables", "-N", "NX_ENROLL_GATE").Run()
	_ = exec.Command("iptables", "-F", "NX_ENROLL_GATE").Run()
	if open {
		p := strconv.Itoa(m.port)
		_ = exec.Command("iptables", "-A", "NX_ENROLL_GATE",
			"-p", "tcp", "--dport", p, "--syn",
			"-m", "hashlimit",
			"--hashlimit-name", "nx_enroll",
			"--hashlimit-mode", "srcip",
			"--hashlimit-above", "6/min",
			"--hashlimit-burst", "6",
			"-j", "DROP").Run()
		_ = exec.Command("iptables", "-A", "NX_ENROLL_GATE",
			"-p", "tcp", "--dport", p, "-j", "ACCEPT").Run()
	}
}
