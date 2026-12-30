package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type wgMockShell struct {
	cmds []string
	wan  string
}

func (s *wgMockShell) Run(script string, _ time.Duration) (string, error) {
	s.cmds = append(s.cmds, script)
	if strings.Contains(script, `echo "WAN=$WAN"`) {
		if s.wan != "" {
			return s.wan, nil
		}
		return "WAN=ccmni2\nV4=100.64.10.5\nV6=2804:14d:1234::1\nMTU=1500\nLAN=192.168.1.1\n", nil
	}
	return "OK", nil
}

func TestWireGuardKeysAndConfRoundTrip(t *testing.T) {
	priv, pub, err := wgGenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	derived, err := wgPublicKeyFromPrivate(priv)
	if err != nil || derived != pub {
		t.Fatalf("public key mismatch: got %q want %q (err=%v)", derived, pub, err)
	}
	psk, err := wgGeneratePSK()
	if err != nil {
		t.Fatal(err)
	}
	if h, err := wgKeyToHex(psk); err != nil || len(h) != 64 {
		t.Fatalf("unexpected psk hex: len=%d err=%v", len(h), err)
	}

	_, srvPub, _ := wgGenerateKeyPair()
	rawConf := "[Interface]\nPrivateKey = " + priv + "\nAddress = 10.66.66.2/32, fd42:62:62::2/128\nDNS = 1.1.1.1\nMTU = 1360\n\n[Peer]\nPublicKey = " + srvPub + "\nPresharedKey = " + psk + "\nEndpoint = vpn.example.com:51820\nAllowedIPs = 0.0.0.0/0, ::/0\nPersistentKeepalive = 25\n"
	parsed, err := parseWGClientConf(rawConf)
	if err != nil {
		t.Fatalf("parseWGClientConf failed: %v", err)
	}
	if parsed.PublicKey != pub || parsed.AddressV4 != "10.66.66.2/32" || parsed.AddressV6 != "fd42:62:62::2/128" || parsed.Endpoint != "vpn.example.com:51820" {
		t.Fatalf("unexpected parsed config: %+v", parsed)
	}

	// Metacaracteres no endpoint devem ser rejeitados
	badConf := strings.Replace(rawConf, "vpn.example.com:51820", "vpn.example.com;rm -rf /:51820", 1)
	if _, err := parseWGClientConf(badConf); err == nil {
		t.Fatal("expected error for malicious endpoint")
	}
}

func TestWireGuardClassifyWANAndCGNAT(t *testing.T) {
	cgnat := classifyWAN("100.64.1.2", "2001:db8:abcd::1", "ccmni2", 1500, "192.168.1.1")
	if cgnat.Type != "cgnat" || !cgnat.IPv6Direct || cgnat.SuggestedMTU != 1420 || cgnat.LanCIDR != "192.168.1.0/24" {
		t.Fatalf("unexpected CGNAT classification: %+v", cgnat)
	}
	pub := classifyWAN("198.51.100.10", "", "ccmni2", 1430, "192.168.10.1")
	if pub.Type != "public_ipv4" || pub.IPv6Direct || pub.SuggestedMTU != 1350 || pub.LanCIDR != "192.168.10.0/24" {
		t.Fatalf("unexpected public_ipv4 classification: %+v", pub)
	}
	off := classifyWAN("", "", "", 0, "")
	if off.Type != "offline" || off.SuggestedMTU != 1420 {
		t.Fatalf("unexpected offline classification: %+v", off)
	}
}

type fakeWGEngine struct {
	running bool
	uapi    string
}

func (e *fakeWGEngine) Name() string                      { return "wireguard-test" }
func (e *fakeWGEngine) Available() (bool, string)         { return true, "mock" }
func (e *fakeWGEngine) Start(_ string, _ int, u string) error { e.running = true; e.uapi = u; return nil }
func (e *fakeWGEngine) Reconfigure(u string) error        { e.uapi = u; return nil }
func (e *fakeWGEngine) Stop() error                       { e.running = false; e.uapi = ""; return nil }
func (e *fakeWGEngine) Stats() (map[string]wgPeerRuntime, error) {
	return map[string]wgPeerRuntime{}, nil
}

func TestWireGuardServerPeersExportWipeAndClientFlow(t *testing.T) {
	dir := t.TempDir()
	sh := &wgMockShell{}
	st, err := openStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	wg := NewWireGuard(sh, st, dir)
	wg.eng = &fakeWGEngine{}
	var hookIP string
	var hookAllow bool
	wg.SetPanelHook(8620, func(wgIP string, allow bool) {
		hookIP, hookAllow = wgIP, allow
	})

	en := true
	allowPanel := true
	port := 51821
	if _, err := wg.UpdateServerConfig(wgServerConfigReq{
		Enabled:          &en,
		ListenPort:       &port,
		AllowPanelAccess: &allowPanel,
	}); err != nil {
		t.Fatalf("UpdateServerConfig: %v", err)
	}
	// Sem peers autorizados ainda, hook do painel fica fechado ate existir peer autorizado
	if hookAllow {
		t.Fatalf("expected panel hook inactive with 0 peers, got allow=%v ip=%q", hookAllow, hookIP)
	}
	if !wg.ContainsIP("10.66.66.2") || wg.ContainsIP("192.168.1.50") {
		t.Fatalf("ContainsIP failed for wg0 subnet")
	}

	// Adiciona peer split (autorizado no painel por heranca) e peer full (sem acesso ao painel)
	allowFalse := false
	res1, err := wg.AddPeer(wgAddPeerReq{Name: "Celular", AccessMode: "split", UsePSK: true})
	if err != nil {
		t.Fatalf("AddPeer split: %v", err)
	}
	if !hookAllow || hookIP != "10.66.66.1" {
		t.Fatalf("expected panel hook active after adding allowed peer, got allow=%v ip=%q", hookAllow, hookIP)
	}
	p1ID := str(res1["peer_id"])
	conf1 := str(res1["conf"])
	if !strings.Contains(conf1, "AllowedIPs = 10.66.66.0/24, 192.168.1.0/24") || !strings.Contains(conf1, "PresharedKey = ") {
		t.Fatalf("unexpected split peer conf:\n%s", conf1)
	}

	res2, err := wg.AddPeer(wgAddPeerReq{Name: "Notebook", AccessMode: "full", UsePSK: false, AllowPanelAccess: &allowFalse})
	if err != nil {
		t.Fatalf("AddPeer full: %v", err)
	}
	// Revogar acesso do unico peer autorizado fecha o hook do painel
	if _, err := wg.UpdatePeer(p1ID, wgUpdatePeerReq{AllowPanelAccess: &allowFalse}); err != nil {
		t.Fatalf("UpdatePeer revoke panel: %v", err)
	}
	if hookAllow {
		t.Fatalf("expected panel hook closed after revoking panel access from all peers")
	}
	allowTrue := true
	if _, err := wg.UpdatePeer(p1ID, wgUpdatePeerReq{AllowPanelAccess: &allowTrue}); err != nil {
		t.Fatalf("UpdatePeer grant panel: %v", err)
	}
	if !hookAllow {
		t.Fatalf("expected panel hook re-enabled after granting panel access to peer")
	}
	conf2 := str(res2["conf"])
	if !strings.Contains(conf2, "AllowedIPs = 0.0.0.0/0, ::/0") || !strings.Contains(conf2, "DNS = 1.1.1.1, 8.8.8.8") {
		t.Fatalf("unexpected full peer conf:\n%s", conf2)
	}

	// Export + Wipe Private Key
	if exp, err := wg.ExportPeer(p1ID); err != nil || str(exp["conf"]) == "" {
		t.Fatalf("ExportPeer before wipe failed: %v", err)
	}
	if _, err := wg.WipePeerPrivateKey(p1ID); err != nil {
		t.Fatalf("WipePeerPrivateKey: %v", err)
	}
	if _, err := wg.ExportPeer(p1ID); err == nil {
		t.Fatal("expected ExportPeer to fail after privkey wipe")
	}
	if _, err := os.Stat(filepath.Join(dir, "wireguard.json")); err != nil {
		t.Fatalf("wireguard.json missing: %v", err)
	}

	// Modo Cliente
	cPriv, _, _ := wgGenerateKeyPair()
	_, rPub, _ := wgGenerateKeyPair()
	cliConf := "[Interface]\nPrivateKey = " + cPriv + "\nAddress = 10.77.0.2/32\n\n[Peer]\nPublicKey = " + rPub + "\nEndpoint = 198.51.100.20:51820\nAllowedIPs = 0.0.0.0/0\nPersistentKeepalive = 25\n"
	if _, err := wg.UpdateClientConfig(wgClientConfigReq{Conf: &cliConf, Enabled: &en}); err != nil {
		t.Fatalf("UpdateClientConfig: %v", err)
	}
	if hookAllow {
		t.Fatal("panel access hook should be disabled in client mode")
	}
	if _, err := wg.SetBootReapply(true); err != nil {
		t.Fatal(err)
	}
	if ok, det := wg.BootSummary(); !ok || !strings.Contains(det, "198.51.100.20:51820") {
		t.Fatalf("unexpected BootSummary: ok=%v det=%q", ok, det)
	}
	if _, err := wg.DeleteClientConfig(); err != nil {
		t.Fatal(err)
	}
	wg.Stop()
}

func TestWireGuardFirewallRuleAndHTTPAPI(t *testing.T) {
	sh := &wgMockShell{}
	syncWireGuardPanelRule(sh, 8620, true, "10.66.66.1", "192.168.1.1", []string{"10.66.66.2/32"}, []string{"fd42:62:62::2/128"})
	if len(sh.cmds) == 0 ||
		!strings.Contains(sh.cmds[0], "-i wg0 -s 10.66.66.2/32 -j ACCEPT") ||
		!strings.Contains(sh.cmds[0], "-i wg0 -s fd42:62:62::2/128 -j ACCEPT") ||
		!strings.Contains(sh.cmds[0], "NX_WG_PANEL_NAT") {
		t.Fatalf("expected per-peer wg0 ACCEPT and NX_WG_PANEL_NAT DNAT rules when allowWG=true, got: %v", sh.cmds)
	}
	sh.cmds = nil
	syncWireGuardPanelRule(sh, 8620, false, "", "", nil, nil)
	if len(sh.cmds) == 0 || strings.Contains(sh.cmds[0], "-i wg0 -s ") || strings.Contains(sh.cmds[0], "--to-destination") {
		t.Fatalf("did not expect wg0 ACCEPT or DNAT rule when allowWG=false, got: %v", sh.cmds)
	}

	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(st, NewModem(sh), &fakeDM{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	h := srv.Handler()

	// GET /api/wireguard/status
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/wireguard/status", nil))
	if rec.Code != 200 {
		t.Fatalf("GET /api/wireguard/status = %d (%s)", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["iface"] != "wg0" {
		t.Fatalf("unexpected iface: %v", out["iface"])
	}

	// POST /api/wireguard/server/peers
	rec2 := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/wireguard/server/peers", bytes.NewBufferString(`{"name":"Teste","access_mode":"split","use_psk":true}`))
	h.ServeHTTP(rec2, req)
	if rec2.Code != 200 {
		t.Fatalf("POST /api/wireguard/server/peers = %d (%s)", rec2.Code, rec2.Body.String())
	}
}

func TestWireGuardMultiClientProfilesAndAntiLeak(t *testing.T) {
	sh := &wgMockShell{}
	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	w := NewWireGuard(sh, st, dir)
	w.eng = &ddnsFakeWGEngine{}

	priv1, _, _ := wgGenerateKeyPair()
	_, pub1, _ := wgGenerateKeyPair()
	priv2, _, _ := wgGenerateKeyPair()
	_, pub2, _ := wgGenerateKeyPair()

	// Perfil 1: IPv4-only com DNS 10.64.0.1 -> deve ativar Anti-IPv6 Leak e Anti-DNS Leak por padrao
	confV4Only := "[Interface]\nPrivateKey = " + priv1 + "\nAddress = 10.64.0.2/32\nDNS = 10.64.0.1\n\n[Peer]\nPublicKey = " + pub1 + "\nEndpoint = 198.51.100.10:51820\nAllowedIPs = 0.0.0.0/0\n"
	n1, connTrue, ksTrue := "Mullvad V4", true, true
	res1, err := w.AddClientProfile(wgClientConfigReq{
		Name:       &n1,
		Conf:       &confV4Only,
		Connect:    &connTrue,
		KillSwitch: &ksTrue,
	})
	if err != nil {
		t.Fatalf("AddClientProfile 1 erro: %v", err)
	}
	id1 := res1["profile_id"].(string)
	joined := strings.Join(sh.cmds, "\n")
	if !strings.Contains(joined, "NX_WG_V6LEAK") || !strings.Contains(joined, "NX_WG_V6DNS") {
		t.Fatalf("esperava regras anti-IPv6 leak para perfil IPv4-only, obtido:\n%s", joined)
	}
	if !strings.Contains(joined, "NX_WG_DNS") || !strings.Contains(joined, "10.64.0.1:53") {
		t.Fatalf("esperava DNAT anti-DNS leak para 10.64.0.1:53, obtido:\n%s", joined)
	}
	if !strings.Contains(joined, "NX_WG_KS") {
		t.Fatalf("esperava regra Kill-Switch NX_WG_KS, obtido:\n%s", joined)
	}

	// Perfil 2: Dual-stack (IPv4 + IPv6) salvo sem desconectar perfil 1
	confDual := "[Interface]\nPrivateKey = " + priv2 + "\nAddress = 10.66.66.2/32, fd42:62:62::2/128\nDNS = 1.1.1.1\n\n[Peer]\nPublicKey = " + pub2 + "\nEndpoint = 198.51.100.20:51820\nAllowedIPs = 0.0.0.0/0, ::/0\n"
	n2 := "Casa Dual"
	res2, err := w.AddClientProfile(wgClientConfigReq{Name: &n2, Conf: &confDual})
	if err != nil {
		t.Fatalf("AddClientProfile 2 erro: %v", err)
	}
	id2 := res2["profile_id"].(string)
	profs := res2["client_profiles"].([]M)
	if len(profs) != 2 {
		t.Fatalf("esperava 2 perfis cliente salvos, obtido %d", len(profs))
	}

	// Troca em 1 clique para o perfil 2 (dual-stack: NAO deve aplicar NX_WG_V6LEAK)
	sh.cmds = nil
	resSw, err := w.ConnectClientProfile(id2)
	if err != nil {
		t.Fatalf("ConnectClientProfile 2 erro: %v", err)
	}
	if resSw["active_client_id"] != id2 {
		t.Fatalf("active_client_id = %v, esperado %s", resSw["active_client_id"], id2)
	}
	swCmd := sh.cmds[len(sh.cmds)-1]
	if strings.Contains(swCmd, "NX_WG_V6LEAK") {
		t.Fatalf("perfil dual-stack nao deveria aplicar NX_WG_V6LEAK:\n%s", swCmd)
	}

	// Desconectar mantem ambos os perfis salvos e limpa regras
	resDisc, err := w.DisconnectClient()
	if err != nil {
		t.Fatalf("DisconnectClient erro: %v", err)
	}
	if resDisc["active"].(bool) {
		t.Fatalf("esperava active=false apos DisconnectClient")
	}
	if len(resDisc["client_profiles"].([]M)) != 2 {
		t.Fatalf("desconectar nao pode apagar perfis salvos")
	}

	// Remover perfil 1 preserva perfil 2
	resDel, err := w.DeleteClientProfile(id1)
	if err != nil {
		t.Fatalf("DeleteClientProfile erro: %v", err)
	}
	if len(resDel["client_profiles"].([]M)) != 1 {
		t.Fatalf("esperava 1 perfil restante apos remocao")
	}

	// Recarrega do disco e verifica persistencia
	w2 := NewWireGuard(sh, st, dir)
	w2.eng = &ddnsFakeWGEngine{}
	st2 := w2.Status()
	if len(st2["client_profiles"].([]M)) != 1 {
		t.Fatalf("perfil cliente nao persistiu em wireguard.json")
	}
}
