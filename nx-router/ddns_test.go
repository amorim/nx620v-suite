package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestComputeDesiredIPsCGNAT(t *testing.T) {
	cgnatDual := classifyWAN("100.67.10.5", "2804:214:1234::1", "ccmni2", 1500, "192.168.1.1")
	v4, v6, clr4, clr6, reason := computeDesiredIPs("auto", cgnatDual)
	if v4 != "" || v6 != "2804:214:1234::1" || !clr4 || clr6 || reason != "" {
		t.Fatalf("CGNAT auto falhou: v4=%q v6=%q clr4=%v clr6=%v reason=%q", v4, v6, clr4, clr6, reason)
	}

	pubDual := classifyWAN("177.10.20.30", "2804:214:5678::2", "ccmni1", 1500, "192.168.1.1")
	v4, v6, clr4, clr6, reason = computeDesiredIPs("auto", pubDual)
	if v4 != "177.10.20.30" || v6 != "2804:214:5678::2" || clr4 || clr6 || reason != "" {
		t.Fatalf("Public dual auto falhou: v4=%q v6=%q clr4=%v clr6=%v reason=%q", v4, v6, clr4, clr6, reason)
	}

	v4, v6, clr4, clr6, reason = computeDesiredIPs("ipv6", pubDual)
	if v4 != "" || v6 != "2804:214:5678::2" || !clr4 || clr6 || reason != "" {
		t.Fatalf("ipv6-only falhou: v4=%q v6=%q clr4=%v clr6=%v reason=%q", v4, v6, clr4, clr6, reason)
	}

	v4, v6, clr4, clr6, reason = computeDesiredIPs("ipv4", pubDual)
	if v4 != "177.10.20.30" || v6 != "" || clr4 || !clr6 || reason != "" {
		t.Fatalf("ipv4-only falhou: v4=%q v6=%q clr4=%v clr6=%v reason=%q", v4, v6, clr4, clr6, reason)
	}
}

func TestDDNSDuckDNSAndCGNATClear(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.URL.RawQuery)
		mu.Unlock()
		if r.URL.Query().Get("token") != "tok-test-123" {
			w.WriteHeader(200)
			_, _ = w.Write([]byte("KO"))
			return
		}
		_, _ = w.Write([]byte("OK\n\n2804:db8::1\nUPDATED"))
	}))
	defer ts.Close()

	wan := classifyWAN("100.67.5.5", "2804:db8::1", "ccmni2", 1500, "192.168.1.1")
	d := NewDDNS(nil, t.TempDir(), func() WGWanInfo { return wan })
	d.duckBaseURL = ts.URL
	d.lookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("2804:db8::1")}, nil
	}

	prov, dom, tok := "duckdns", "meunx", "tok-test-123"
	res, err := d.CreateProfile(context.Background(), ddnsProfileReq{
		Provider: &prov,
		Domain:   &dom,
		Token:    &tok,
		Test:     true,
	})
	if err != nil {
		t.Fatalf("CreateProfile erro: %v", err)
	}
	if res["test_error"] != nil {
		t.Fatalf("test_error inesperado: %v", res["test_error"])
	}
	if got := d.DefaultWireGuardDomain(); got != "meunx.duckdns.org" {
		t.Fatalf("DefaultWireGuardDomain = %q, esperado meunx.duckdns.org", got)
	}
	// Deve ter chamado clear=true primeiro e depois ipv6 sem ip (CGNAT)
	mu.Lock()
	gotCalls := append([]string{}, calls...)
	mu.Unlock()
	if len(gotCalls) != 2 || !strings.Contains(gotCalls[0], "clear=true") || !strings.Contains(gotCalls[1], "ipv6=2804") || strings.Contains(gotCalls[1], "&ip=") {
		t.Fatalf("Sequencia DuckDNS CGNAT incorreta: %v", gotCalls)
	}

	// Token nunca deve vazar na resposta mascarada
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "tok-test-123") {
		t.Fatalf("Token vazou na resposta Status()")
	}
}

func TestDDNSCloudflareAndDeSECAndDynuAndNoIPAndCustom(t *testing.T) {
	var cfDeletedA, cfCreatedAAAA bool
	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cf-tok" {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"bad token"}]}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/zones") && !strings.Contains(r.URL.Path, "dns_records"):
			if r.URL.Query().Get("name") == "example.com" {
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"z1","name":"example.com"}]}`))
			} else {
				_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
			}
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "dns_records"):
			if r.URL.Query().Get("type") == "A" {
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"recA","content":"1.2.3.4","proxied":false}]}`))
			} else {
				_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
			}
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/recA"):
			cfDeletedA = true
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"recA"}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dns_records"):
			cfCreatedAAAA = true
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"recAAAA"}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer cfSrv.Close()

	genericSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("good 203.0.113.10"))
	}))
	defer genericSrv.Close()

	cgnatWAN := classifyWAN("100.64.0.1", "2001:db8::99", "ccmni2", 1500, "192.168.1.1")
	d := NewDDNS(nil, t.TempDir(), func() WGWanInfo { return cgnatWAN })
	d.cloudflareBaseURL = cfSrv.URL
	d.desecBaseURL = genericSrv.URL
	d.dynuBaseURL = genericSrv.URL
	d.noipBaseURL = genericSrv.URL
	d.freednsBaseURL = genericSrv.URL
	d.lookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("2001:db8::99")}, nil
	}

	// Cloudflare em CGNAT deve deletar A antigo e criar AAAA
	pCF, dCF, tCF := "cloudflare", "vpn.example.com", "cf-tok"
	if res, err := d.CreateProfile(context.Background(), ddnsProfileReq{Provider: &pCF, Domain: &dCF, Token: &tCF, Test: true}); err != nil || res["test_error"] != nil {
		t.Fatalf("Cloudflare falhou: err=%v test_error=%v", err, res["test_error"])
	}
	if !cfDeletedA || !cfCreatedAAAA {
		t.Fatalf("Cloudflare deveria deletar A (%v) e criar AAAA (%v)", cfDeletedA, cfCreatedAAAA)
	}

	// deSEC
	pDS, dDS, tDS := "desec", "meunx", "ds-tok"
	if res, err := d.CreateProfile(context.Background(), ddnsProfileReq{Provider: &pDS, Domain: &dDS, Token: &tDS, Test: true}); err != nil || res["test_error"] != nil {
		t.Fatalf("deSEC falhou: err=%v test_error=%v", err, res["test_error"])
	}

	// Dynu
	pDY, dDY, uDY, pwDY := "dynu", "meunx.ddnsfree.com", "user1", "pass1"
	if res, err := d.CreateProfile(context.Background(), ddnsProfileReq{Provider: &pDY, Domain: &dDY, Username: &uDY, Password: &pwDY, Test: true}); err != nil || res["test_error"] != nil {
		t.Fatalf("Dynu falhou: err=%v test_error=%v", err, res["test_error"])
	}

	// No-IP
	pNI, dNI := "noip", "meunx.ddns.net"
	if res, err := d.CreateProfile(context.Background(), ddnsProfileReq{Provider: &pNI, Domain: &dNI, Username: &uDY, Password: &pwDY, Test: true}); err != nil || res["test_error"] != nil {
		t.Fatalf("No-IP falhou: err=%v test_error=%v", err, res["test_error"])
	}

	// Custom webhook
	pCU, dCU := "custom", "custom.example.org"
	uCU := genericSrv.URL + "/hook?h={domain}&v4={ipv4}&v6={ipv6}"
	if res, err := d.CreateProfile(context.Background(), ddnsProfileReq{Provider: &pCU, Domain: &dCU, CustomURL: &uCU, Test: true}); err != nil || res["test_error"] != nil {
		t.Fatalf("Custom falhou: err=%v test_error=%v", err, res["test_error"])
	}
}

type ddnsFakeWGEngine struct {
	stats    map[string]wgPeerRuntime
	lastUAPI string
}

func (f *ddnsFakeWGEngine) Name() string                               { return "fake" }
func (f *ddnsFakeWGEngine) Available() (bool, string)                  { return true, "fake" }
func (f *ddnsFakeWGEngine) Start(_ string, _ int, uapi string) error   { f.lastUAPI = uapi; return nil }
func (f *ddnsFakeWGEngine) Reconfigure(uapi string) error              { f.lastUAPI = uapi; return nil }
func (f *ddnsFakeWGEngine) Stop() error                                { return nil }
func (f *ddnsFakeWGEngine) Stats() (map[string]wgPeerRuntime, error)   { return f.stats, nil }

func TestWireGuardDDNSEndpointAndClientWatchdog(t *testing.T) {
	dir := t.TempDir()
	st, err := openStore(dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	w := NewWireGuard(nil, st, dir)
	eng := &ddnsFakeWGEngine{}
	w.eng = eng

	// Peer criado antes do DDNS
	addRes, err := w.AddPeer(wgAddPeerReq{Name: "Celular", AccessMode: "full"})
	if err != nil {
		t.Fatal(err)
	}
	peerID := addRes["peer_id"].(string)

	// Agora conecta DDNS
	w.SetDDNSHooks(func() string { return "meu-roteador.duckdns.org" }, func() M {
		return M{"configured": true, "active_profiles": 1, "domain": "meu-roteador.duckdns.org", "status": "ok"}
	})
	status := w.Status()
	if status["effective_endpoint"] != "meu-roteador.duckdns.org:51820" {
		t.Fatalf("effective_endpoint = %v, esperado meu-roteador.duckdns.org:51820", status["effective_endpoint"])
	}
	if status["peers_outdated_endpoint"] != 1 {
		t.Fatalf("peers_outdated_endpoint = %v, esperado 1", status["peers_outdated_endpoint"])
	}

	// Re-exporta peer: deve usar DDNS e zerar outdated
	exp, err := w.ExportPeer(peerID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(exp["conf"].(string), "Endpoint = meu-roteador.duckdns.org:51820") {
		t.Fatalf("ExportPeer nao usou DDNS:\n%s", exp["conf"])
	}
	status2 := w.Status()
	if status2["peers_outdated_endpoint"] != 0 {
		t.Fatalf("peers_outdated_endpoint apos export = %v, esperado 0", status2["peers_outdated_endpoint"])
	}

	// Watchdog DNS no modo cliente quando handshake fica velho (>180s)
	priv, _, _ := wgGenerateKeyPair()
	_, peerPub, _ := wgGenerateKeyPair()
	pubHex, _ := wgKeyToHex(peerPub)
	w.mu.Lock()
	w.active = true
	w.activeMode = "client"
	w.startedAt = float64(time.Now().Unix() - 300)
	w.cfg.Client = WGClientConfig{
		Enabled:       true,
		PrivateKey:    priv,
		PeerPublicKey: peerPub,
		Endpoint:      "remoto.duckdns.org:51820",
	}
	w.mu.Unlock()
	eng.stats = map[string]wgPeerRuntime{
		pubHex: {PublicKeyHex: pubHex, Endpoint: "198.51.100.1:51820", LastHandshakeSec: time.Now().Unix() - 250},
	}
	updated := w.checkClientEndpointDNS(func(ep string) string { return "203.0.113.55:51820" })
	if !updated {
		t.Fatalf("Watchdog deveria ter re-resolvido endpoint antigo")
	}
	if !strings.Contains(eng.lastUAPI, "endpoint=203.0.113.55:51820") {
		t.Fatalf("Reconfigure nao recebeu novo endpoint: %q", eng.lastUAPI)
	}
}
