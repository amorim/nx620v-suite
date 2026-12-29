package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fwCaptureRunner struct {
	cmds []string
}

func (c *fwCaptureRunner) Run(cmd string, _ time.Duration) (string, error) {
	c.cmds = append(c.cmds, cmd)
	return "", nil
}

func TestLANFirewallAndAntiRebindingGuards(t *testing.T) {
	// Client IP checks
	for _, okIP := range []string{"127.0.0.1:54321", "[::1]:54321", "192.168.1.10:4444", "10.0.0.5:8080", "172.16.4.2:9000", "169.254.1.2:1234"} {
		if !isAllowedLanClient(okIP, "10.210.0.1") {
			t.Fatalf("expected LAN client %q to be allowed", okIP)
		}
	}
	for _, badIP := range []string{"8.8.8.8:1234", "203.0.113.9:443", "10.210.0.1:5555", "2001:db8::1", "invalid"} {
		if isAllowedLanClient(badIP, "10.210.0.1") {
			t.Fatalf("expected non-LAN or tunnel client %q to be blocked", badIP)
		}
	}

	// Host header (DNS Rebinding) checks
	for _, okHost := range []string{"192.168.1.1:8620", "192.168.50.1:8620", "10.0.0.1:8620", "127.0.0.1:8620", "[::1]:8620", "localhost:8620", "tplinkmodem.net:8620", "nx620v.local:8620"} {
		if !allowedHostHeader(okHost) {
			t.Fatalf("expected local Host %q to be allowed", okHost)
		}
	}
	for _, badHost := range []string{"evil.com:8620", "rebind.attacker.io:8620", "8.8.8.8:8620", "203.0.113.10:8620"} {
		if allowedHostHeader(badHost) {
			t.Fatalf("expected DNS rebinding Host %q to be blocked", badHost)
		}
	}

	// Middleware enforcement when enforceLanGuard=true
	st, err := openStore(filepath.Join(t.TempDir(), "cfg.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Set(map[string]string{"acs_mgmt_ip": "10.210.0.1"})
	srv := &Server{store: st, clients: map[*client]bool{}, enforceLanGuard: true}
	h := srv.Handler()

	// Public client IP -> 403
	reqPub := httptest.NewRequest(http.MethodGet, "http://192.168.1.1:8620/healthz", nil)
	reqPub.RemoteAddr = "203.0.113.9:50000"
	recPub := httptest.NewRecorder()
	h.ServeHTTP(recPub, reqPub)
	if recPub.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for public client IP, got %d", recPub.Code)
	}

	// Tunnel management IP -> 403
	reqMgmt := httptest.NewRequest(http.MethodGet, "http://192.168.1.1:8620/healthz", nil)
	reqMgmt.RemoteAddr = "10.210.0.1:50000"
	recMgmt := httptest.NewRecorder()
	h.ServeHTTP(recMgmt, reqMgmt)
	if recMgmt.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for acs_mgmt_ip on panel port, got %d", recMgmt.Code)
	}

	// DNS Rebinding Host header from LAN IP -> 403
	reqRebind := httptest.NewRequest(http.MethodGet, "http://evil.com:8620/healthz", nil)
	reqRebind.RemoteAddr = "192.168.1.15:50000"
	recRebind := httptest.NewRecorder()
	h.ServeHTTP(recRebind, reqRebind)
	if recRebind.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for DNS rebinding Host, got %d", recRebind.Code)
	}

	// Legitimate LAN client + LAN Host -> 200
	reqOK := httptest.NewRequest(http.MethodGet, "http://192.168.1.1:8620/healthz", nil)
	reqOK.RemoteAddr = "192.168.1.15:50000"
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for legitimate LAN client, got %d (%s)", recOK.Code, recOK.Body.String())
	}

	// Firewall script command generation
	cr := &fwCaptureRunner{}
	installLANFirewall(cr, 8620)
	removeLANFirewall(cr, 8620)
	if len(cr.cmds) != 2 || !strings.Contains(cr.cmds[0], "NX_ROUTER_GUARD") || !strings.Contains(cr.cmds[0], "ip6tables") || !strings.Contains(cr.cmds[1], "-X NX_ROUTER_GUARD") {
		t.Fatalf("unexpected firewall commands: %+v", cr.cmds)
	}
}
