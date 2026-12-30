package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	ddnsPollInterval    = 20 * time.Second
	ddnsRefreshInterval = 6 * time.Hour
	ddnsHTTPTimeout     = 15 * time.Second
	ddnsUserAgent       = "NX620v-Suite/" + version + " (DDNS)"
)

var reDDNSDomain = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

type DDNSProviderMeta struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Category        string `json:"category"` // "free", "opensource", "custom"
	Recommended     bool   `json:"recommended,omitempty"`
	SupportsIPv4    bool   `json:"supports_ipv4"`
	SupportsIPv6    bool   `json:"supports_ipv6"`
	SupportsClearA  bool   `json:"supports_clear_a"`
	SignupURL       string `json:"signup_url"`
	DomainSuffix    string `json:"domain_suffix,omitempty"`
	NeedsToken      bool   `json:"needs_token"`
	NeedsUserPass   bool   `json:"needs_user_pass"`
	NeedsServerURL  bool   `json:"needs_server_url,omitempty"`
	NeedsCustomURL  bool   `json:"needs_custom_url,omitempty"`
	OptionalZoneID  bool   `json:"optional_zone_id,omitempty"`
	Hint            string `json:"hint"`
}

var ddnsProvidersCatalog = []DDNSProviderMeta{
	{
		ID: "duckdns", Name: "DuckDNS", Category: "free", Recommended: true,
		SupportsIPv4: true, SupportsIPv6: true, SupportsClearA: true,
		SignupURL: "https://www.duckdns.org/", DomainSuffix: ".duckdns.org",
		NeedsToken: true,
		Hint: "Gratuito, sem expiração. Informe o subdomínio (ex.: meu-nx) e o token copiado de duckdns.org.",
	},
	{
		ID: "desec", Name: "deSEC (dedyn.io)", Category: "opensource",
		SupportsIPv4: true, SupportsIPv6: true, SupportsClearA: true,
		SignupURL: "https://desec.io/", DomainSuffix: ".dedyn.io",
		NeedsToken: true,
		Hint: "Open-source e sem fins lucrativos. Informe o domínio completo (ex.: meu-nx.dedyn.io) e o token.",
	},
	{
		ID: "dynu", Name: "Dynu", Category: "free",
		SupportsIPv4: true, SupportsIPv6: true, SupportsClearA: true,
		SignupURL: "https://www.dynu.com/",
		NeedsUserPass: true,
		Hint: "Gratuito e sem expiração mensal. Informe domínio, usuário e senha (ou IP Update Password).",
	},
	{
		ID: "cloudflare", Name: "Cloudflare DNS", Category: "free",
		SupportsIPv4: true, SupportsIPv6: true, SupportsClearA: true,
		SignupURL: "https://dash.cloudflare.com/profile/api-tokens",
		NeedsToken: true, OptionalZoneID: true,
		Hint: "Use um API Token com permissão Zone:DNS:Edit. A Zona é descoberta automaticamente pelo domínio.",
	},
	{
		ID: "freedns", Name: "FreeDNS (afraid.org)", Category: "free",
		SupportsIPv4: true, SupportsIPv6: true, SupportsClearA: false,
		SignupURL: "https://freedns.afraid.org/dynamic/v2/",
		NeedsToken: true,
		Hint: "Gratuito. Informe seu domínio e o token (ou a URL direta v2 de sync.afraid.org).",
	},
	{
		ID: "noip", Name: "No-IP", Category: "free",
		SupportsIPv4: true, SupportsIPv6: true, SupportsClearA: false,
		SignupURL: "https://www.noip.com/",
		NeedsUserPass: true,
		Hint: "Protocolo DynDNS2 com suporte a IPv4 e IPv6. Informe hostname, usuário/e-mail e senha.",
	},
	{
		ID: "dyndns2", Name: "DynDNS2 Genérico", Category: "custom",
		SupportsIPv4: true, SupportsIPv6: true, SupportsClearA: false,
		SignupURL: "",
		NeedsUserPass: true, NeedsServerURL: true,
		Hint: "Compatível com provedores padrão /nic/update (OVH, Namecheap, Dyn, etc.).",
	},
	{
		ID: "custom", Name: "URL Customizada (Webhook)", Category: "custom",
		SupportsIPv4: true, SupportsIPv6: true, SupportsClearA: false,
		SignupURL: "",
		NeedsCustomURL: true,
		Hint: "Chama qualquer URL HTTPS com placeholders {ipv4}, {ipv6} e {domain}. Auth básica ou Bearer opcional.",
	},
}

func isValidDDNSProvider(id string) bool {
	return slices.ContainsFunc(ddnsProvidersCatalog, func(p DDNSProviderMeta) bool { return p.ID == id })
}

type DDNSProfile struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Provider        string  `json:"provider"`
	Enabled         bool    `json:"enabled"`
	UseForWireGuard bool    `json:"use_for_wireguard"`
	Domain          string  `json:"domain"`
	IPMode          string  `json:"ip_mode"` // "auto", "ipv6", "ipv4", "dual"
	Token           string  `json:"token,omitempty"`
	Username        string  `json:"username,omitempty"`
	Password        string  `json:"password,omitempty"`
	ZoneID          string  `json:"zone_id,omitempty"`
	ServerURL       string  `json:"server_url,omitempty"`
	CustomURL       string  `json:"custom_url,omitempty"`
	CreatedAt       float64 `json:"created_at"`
}

type DDNSRuntime struct {
	Status       string   `json:"status"` // "idle", "ok", "error", "disabled", "waiting_wan"
	Message      string   `json:"message"`
	LastUpdateAt float64  `json:"last_update_at"`
	LastOKAt     float64  `json:"last_ok_at"`
	LastIPv4     string   `json:"last_ipv4"`
	LastIPv6     string   `json:"last_ipv6"`
	DNSIPv4      []string `json:"dns_ipv4"`
	DNSIPv6      []string `json:"dns_ipv6"`
	DNSCheckedAt float64  `json:"dns_checked_at"`
	DNSMatches   bool     `json:"dns_matches"`
	LatencyMs    int64    `json:"latency_ms"`
	NextRetryAt  float64  `json:"next_retry_at"`
	FailCount    int      `json:"fail_count"`
}

type ddnsFile struct {
	Profiles []DDNSProfile `json:"profiles"`
}

type DDNS struct {
	sh   Runner
	path string

	httpClient *http.Client
	lookupIP   func(ctx context.Context, host string) ([]net.IP, error)
	wanDetect  func() WGWanInfo
	onChange   func()

	// Base URLs sobrescritas apenas em testes unitarios
	duckBaseURL       string
	desecBaseURL      string
	dynuBaseURL       string
	cloudflareBaseURL string
	freednsBaseURL    string
	noipBaseURL       string

	mu       sync.Mutex
	profiles []DDNSProfile
	rt       map[string]*DDNSRuntime
	lastWAN  WGWanInfo
	wake     chan struct{}
}

func NewDDNS(sh Runner, dir string, wanDetect func() WGWanInfo) *DDNS {
	d := &DDNS{
		sh:                sh,
		path:              filepath.Join(dir, "ddns.json"),
		httpClient:        &http.Client{Timeout: ddnsHTTPTimeout},
		lookupIP:          defaultDNSLookup,
		wanDetect:         wanDetect,
		duckBaseURL:       "https://www.duckdns.org/update",
		desecBaseURL:      "https://update.dedyn.io/",
		dynuBaseURL:       "https://api.dynu.com/nic/update",
		cloudflareBaseURL: "https://api.cloudflare.com/client/v4",
		freednsBaseURL:    "https://sync.afraid.org/u",
		noipBaseURL:       "https://dynupdate.no-ip.com/nic/update",
		profiles:          []DDNSProfile{},
		rt:                map[string]*DDNSRuntime{},
		wake:              make(chan struct{}, 1),
	}
	d.load()
	return d
}

func defaultDNSLookup(ctx context.Context, host string) ([]net.IP, error) {
	r := &net.Resolver{}
	ips, err := r.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(ips))
	for _, a := range ips {
		if a.IP != nil {
			out = append(out, a.IP)
		}
	}
	return out, nil
}

func (d *DDNS) load() {
	b, err := os.ReadFile(d.path)
	if err != nil {
		return
	}
	var f ddnsFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("ddns: erro ao ler %s: %v", d.path, err)
		return
	}
	d.profiles = f.Profiles
	if d.profiles == nil {
		d.profiles = []DDNSProfile{}
	}
	for _, p := range d.profiles {
		st := "idle"
		if !p.Enabled {
			st = "disabled"
		}
		d.rt[p.ID] = &DDNSRuntime{Status: st, DNSIPv4: []string{}, DNSIPv6: []string{}}
	}
}

func (d *DDNS) saveLocked() error {
	b, err := json.MarshalIndent(ddnsFile{Profiles: d.profiles}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(d.path), ".ddns-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), d.path)
}

func (d *DDNS) getWAN() WGWanInfo {
	if d.wanDetect != nil {
		return d.wanDetect()
	}
	return classifyWAN("", "", "", 1500, "192.168.1.1")
}

func (d *DDNS) poke() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Start inicia o loop em segundo plano que monitora mudancas de IP WAN a cada 20s
// (leitura 100% local) e retoma automaticamente os perfis DDNS ativos no boot.
func (d *DDNS) Start(ctx context.Context) {
	// Aguarda brevemente o modem estabilizar no boot antes da primeira rodada.
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	case <-d.wake:
	}

	d.syncAll(ctx, false)

	tk := time.NewTicker(ddnsPollInterval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			d.syncAll(ctx, false)
		case <-d.wake:
			d.syncAll(ctx, false)
		}
	}
}

// DefaultWireGuardDomain retorna o dominio DDNS ativo marcado como padrao para o WireGuard.
func (d *DDNS) DefaultWireGuardDomain() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range d.profiles {
		if p.Enabled && p.UseForWireGuard && p.Domain != "" {
			return p.Domain
		}
	}
	for _, p := range d.profiles {
		if p.Enabled && p.Domain != "" {
			return p.Domain
		}
	}
	return ""
}

// WireGuardSummary devolve um resumo enxuto para a tela do WireGuard (sem duplicar controles).
func (d *DDNS) WireGuardSummary() M {
	d.mu.Lock()
	defer d.mu.Unlock()
	activeCount := 0
	var primary *DDNSProfile
	for i := range d.profiles {
		p := &d.profiles[i]
		if !p.Enabled {
			continue
		}
		activeCount++
		if p.UseForWireGuard {
			primary = p
		} else if primary == nil {
			primary = p
		}
	}
	if primary == nil {
		return M{
			"configured":      len(d.profiles) > 0,
			"active_profiles": 0,
			"domain":          "",
			"provider":        "",
			"status":          "off",
			"message":         "",
			"last_ok_at":      0,
			"last_ipv4":       "",
			"last_ipv6":       "",
		}
	}
	rt := d.runtimeLocked(primary.ID)
	return M{
		"configured":      true,
		"active_profiles": activeCount,
		"profile_id":      primary.ID,
		"domain":          primary.Domain,
		"provider":        primary.Provider,
		"ip_mode":         primary.IPMode,
		"status":          rt.Status,
		"message":         rt.Message,
		"last_ok_at":      rt.LastOKAt,
		"last_ipv4":       rt.LastIPv4,
		"last_ipv6":       rt.LastIPv6,
		"dns_matches":     rt.DNSMatches,
	}
}

// BootSummary informa ao Perfil Pos-Boot que o DDNS retoma automaticamente.
func (d *DDNS) BootSummary() (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var domains []string
	for _, p := range d.profiles {
		if p.Enabled && p.Domain != "" {
			domains = append(domains, p.Domain)
		}
	}
	if len(domains) == 0 {
		return false, ""
	}
	if len(domains) == 1 {
		return true, domains[0] + " (automático)"
	}
	return true, fmt.Sprintf("%s (+%d perfil(is))", domains[0], len(domains)-1)
}

func (d *DDNS) runtimeLocked(id string) *DDNSRuntime {
	rt, ok := d.rt[id]
	if !ok {
		rt = &DDNSRuntime{Status: "idle", DNSIPv4: []string{}, DNSIPv6: []string{}}
		d.rt[id] = rt
	}
	return rt
}

// computeDesiredIPs decide exatamente qual IPv4 e IPv6 publicar segundo a politica do perfil e CGNAT.
func computeDesiredIPs(ipMode string, wan WGWanInfo) (ipv4, ipv6 string, clearV4, clearV6 bool, reason string) {
	pubV4 := ""
	if wan.Type == "public_ipv4" && wan.IPv4 != "" {
		pubV4 = wan.IPv4
	}
	pubV6 := ""
	if wan.IPv6Direct && wan.IPv6 != "" {
		pubV6 = wan.IPv6
	}

	switch ipMode {
	case "ipv6":
		if pubV6 == "" {
			return "", "", true, false, "Aguardando IPv6 global na WAN"
		}
		return "", pubV6, true, false, ""
	case "ipv4":
		if wan.IPv4 == "" {
			return "", "", false, true, "Aguardando IPv4 na WAN"
		}
		if pubV4 == "" {
			// Usuario forcou somente IPv4 mesmo em CGNAT: publica o IP da interface ou aviso claro
			return wan.IPv4, "", false, true, ""
		}
		return pubV4, "", false, true, ""
	case "dual":
		v4 := wan.IPv4
		if pubV4 != "" {
			v4 = pubV4
		}
		if v4 == "" && pubV6 == "" {
			return "", "", false, false, "Sem conectividade WAN (IPv4/IPv6 indisponíveis)"
		}
		return v4, pubV6, v4 == "", pubV6 == "", ""
	default: // "auto" (ciente de CGNAT)
		if pubV4 == "" && pubV6 == "" {
			if wan.Type == "cgnat" {
				return "", "", true, false, "WAN em CGNAT sem IPv6 global disponível"
			}
			return "", "", false, false, "Aguardando conectividade WAN"
		}
		// Em CGNAT + IPv6: pubV4 fica vazio e clearV4=true para limpar registro A antigo.
		return pubV4, pubV6, pubV4 == "", pubV6 == "", ""
	}
}

func (d *DDNS) syncAll(ctx context.Context, force bool) {
	wan := d.getWAN()
	d.mu.Lock()
	d.lastWAN = wan
	profiles := append([]DDNSProfile{}, d.profiles...)
	d.mu.Unlock()

	now := time.Now()
	changed := false
	for _, p := range profiles {
		if !p.Enabled {
			continue
		}
		d.mu.Lock()
		rt := *d.runtimeLocked(p.ID)
		d.mu.Unlock()

		v4, v6, _, _, waitReason := computeDesiredIPs(p.IPMode, wan)
		if waitReason != "" {
			d.mu.Lock()
			cur := d.runtimeLocked(p.ID)
			cur.Status = "waiting_wan"
			cur.Message = waitReason
			d.mu.Unlock()
			continue
		}

		need := force || rt.LastOKAt == 0 || rt.LastIPv4 != v4 || rt.LastIPv6 != v6
		if !need && rt.LastOKAt > 0 && time.Since(time.Unix(int64(rt.LastOKAt), 0)) >= ddnsRefreshInterval {
			need = true
		}
		if !need && rt.Status == "error" && rt.NextRetryAt > 0 && float64(now.Unix()) >= rt.NextRetryAt {
			need = true
		}
		if !need {
			continue
		}
		if err := d.updateOne(ctx, p, wan, false); err != nil {
			log.Printf("ddns [%s/%s]: %v", p.Provider, p.Domain, err)
		} else {
			changed = true
		}
	}
	if changed && d.onChange != nil {
		d.onChange()
	}
}

func (d *DDNS) updateOne(ctx context.Context, p DDNSProfile, wan WGWanInfo, verifyDNS bool) error {
	v4, v6, clearV4, clearV6, waitReason := computeDesiredIPs(p.IPMode, wan)
	if waitReason != "" {
		d.mu.Lock()
		rt := d.runtimeLocked(p.ID)
		rt.Status = "waiting_wan"
		rt.Message = waitReason
		rt.LastUpdateAt = unixNow(time.Now())
		d.mu.Unlock()
		return errors.New(waitReason)
	}

	t0 := time.Now()
	msg, err := d.pushProvider(ctx, p, v4, v6, clearV4, clearV6)
	lat := time.Since(t0).Milliseconds()
	now := time.Now()

	d.mu.Lock()
	rt := d.runtimeLocked(p.ID)
	rt.LastUpdateAt = unixNow(now)
	rt.LatencyMs = lat
	if err != nil {
		rt.Status = "error"
		rt.Message = err.Error()
		rt.FailCount++
		backoff := min(15*time.Minute, time.Duration(30<<min(rt.FailCount-1, 5))*time.Second)
		rt.NextRetryAt = unixNow(now.Add(backoff))
		d.mu.Unlock()
		return err
	}
	rt.Status = "ok"
	rt.Message = msg
	rt.LastOKAt = unixNow(now)
	rt.LastIPv4 = v4
	rt.LastIPv6 = v6
	rt.FailCount = 0
	rt.NextRetryAt = 0
	d.mu.Unlock()

	if verifyDNS && p.Domain != "" {
		_, _, ok, _ := d.checkDNS(ctx, p.ID, p.Domain, v4, v6)
		if !ok {
			t := time.NewTimer(1500 * time.Millisecond)
			select {
			case <-ctx.Done():
				t.Stop()
			case <-t.C:
				_, _, _, _ = d.checkDNS(ctx, p.ID, p.Domain, v4, v6)
			}
		}
	}
	return nil
}

func (d *DDNS) checkDNS(ctx context.Context, profileID, domain, wantV4, wantV6 string) (v4s, v6s []string, matches bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ips, err := d.lookupIP(cctx, domain)
	v4s, v6s = []string{}, []string{}
	if err == nil {
		for _, ip := range ips {
			if ip4 := ip.To4(); ip4 != nil {
				v4s = append(v4s, ip4.String())
			} else if ip != nil {
				v6s = append(v6s, ip.String())
			}
		}
	}
	ok4 := wantV4 == "" || slices.Contains(v4s, wantV4)
	ok6 := wantV6 == "" || slices.Contains(v6s, wantV6)
	// Se CGNAT limpou v4 e pediu so v6, verificar tambem se nenhum IPv4 obsoleto restou quando wantV4=="" && wantV6!=""
	matches = err == nil && (wantV4 != "" || wantV6 != "") && ok4 && ok6

	d.mu.Lock()
	rt := d.runtimeLocked(profileID)
	rt.DNSIPv4 = v4s
	rt.DNSIPv6 = v6s
	rt.DNSCheckedAt = unixNow(time.Now())
	rt.DNSMatches = matches
	d.mu.Unlock()
	return v4s, v6s, matches, err
}

// --- Adaptadores de Provedores DDNS ---

func (d *DDNS) pushProvider(ctx context.Context, p DDNSProfile, ipv4, ipv6 string, clearV4, clearV6 bool) (string, error) {
	switch p.Provider {
	case "duckdns":
		return d.pushDuckDNS(ctx, p, ipv4, ipv6, clearV4, clearV6)
	case "desec":
		return d.pushDeSEC(ctx, p, ipv4, ipv6, clearV4, clearV6)
	case "dynu":
		return d.pushDynu(ctx, p, ipv4, ipv6, clearV4, clearV6)
	case "cloudflare":
		return d.pushCloudflare(ctx, p, ipv4, ipv6, clearV4, clearV6)
	case "freedns":
		return d.pushFreeDNS(ctx, p, ipv4, ipv6)
	case "noip":
		return d.pushNoIP(ctx, p, ipv4, ipv6)
	case "dyndns2":
		return d.pushDynDNS2(ctx, p, ipv4, ipv6)
	case "custom":
		return d.pushCustom(ctx, p, ipv4, ipv6)
	default:
		return "", fmt.Errorf("provedor DDNS não suportado: %s", p.Provider)
	}
}

func (d *DDNS) doTextGET(ctx context.Context, rawURL, user, pass, bearer string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("User-Agent", ddnsUserAgent)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	} else if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, strings.TrimSpace(string(body)), nil
}

func duckSubdomain(domain string) string {
	s := strings.ToLower(strings.TrimSpace(domain))
	s = strings.TrimSuffix(s, ".duckdns.org")
	return s
}

func (d *DDNS) pushDuckDNS(ctx context.Context, p DDNSProfile, ipv4, ipv6 string, clearV4, clearV6 bool) (string, error) {
	sub := duckSubdomain(p.Domain)
	if sub == "" || p.Token == "" {
		return "", errors.New("subdomínio e token DuckDNS obrigatórios")
	}
	// Se estamos em modo somente IPv6/CGNAT (clearV4 && ipv4 == ""), limpa registros anteriores
	// antes de publicar somente ipv6 (evita manter A antigo ou auto-detectar CGNAT).
	if clearV4 && ipv4 == "" && ipv6 != "" {
		qClear := url.Values{}
		qClear.Set("domains", sub)
		qClear.Set("token", p.Token)
		qClear.Set("clear", "true")
		_, _, _ = d.doTextGET(ctx, d.duckBaseURL+"?"+qClear.Encode(), "", "", "")
	}
	q := url.Values{}
	q.Set("domains", sub)
	q.Set("token", p.Token)
	q.Set("verbose", "true")
	if ipv4 != "" {
		q.Set("ip", ipv4)
	}
	if ipv6 != "" {
		q.Set("ipv6", ipv6)
	}
	code, body, err := d.doTextGET(ctx, d.duckBaseURL+"?"+q.Encode(), "", "", "")
	if err != nil {
		return "", fmt.Errorf("erro de rede DuckDNS: %w", err)
	}
	if code >= 400 || !strings.HasPrefix(body, "OK") {
		return "", fmt.Errorf("DuckDNS recusou a atualização (HTTP %d: %s) — verifique subdomínio e token", code, firstLine(body))
	}
	if strings.Contains(body, "NOCHANGE") {
		return "DuckDNS OK (sem alteração)", nil
	}
	return "DuckDNS atualizado", nil
}

func (d *DDNS) pushDeSEC(ctx context.Context, p DDNSProfile, ipv4, ipv6 string, clearV4, clearV6 bool) (string, error) {
	q := url.Values{}
	q.Set("hostname", p.Domain)
	if ipv4 != "" {
		q.Set("myipv4", ipv4)
	} else if clearV4 {
		q.Set("myipv4", "empty")
	} else {
		q.Set("myipv4", "preserve")
	}
	if ipv6 != "" {
		q.Set("myipv6", ipv6)
	} else if clearV6 {
		q.Set("myipv6", "empty")
	} else {
		q.Set("myipv6", "preserve")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.desecBaseURL+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", ddnsUserAgent)
	req.Header.Set("Authorization", "Token "+p.Token)
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("erro de rede deSEC: %w", err)
	}
	defer resp.Body.Close()
	bodyRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	body := strings.TrimSpace(string(bodyRaw))
	if resp.StatusCode >= 400 || (!strings.HasPrefix(body, "good") && !strings.HasPrefix(body, "nochg")) {
		return "", fmt.Errorf("deSEC recusou (HTTP %d: %s)", resp.StatusCode, firstLine(body))
	}
	return "deSEC atualizado (" + firstLine(body) + ")", nil
}

func (d *DDNS) pushDynu(ctx context.Context, p DDNSProfile, ipv4, ipv6 string, clearV4, clearV6 bool) (string, error) {
	q := url.Values{}
	q.Set("hostname", p.Domain)
	if ipv4 != "" {
		q.Set("myip", ipv4)
	} else if clearV4 {
		q.Set("myip", "no")
	}
	if ipv6 != "" {
		q.Set("myipv6", ipv6)
	} else if clearV6 {
		q.Set("myipv6", "no")
	}
	code, body, err := d.doTextGET(ctx, d.dynuBaseURL+"?"+q.Encode(), p.Username, p.Password, "")
	if err != nil {
		return "", fmt.Errorf("erro de rede Dynu: %w", err)
	}
	if code >= 400 || (!strings.HasPrefix(body, "good") && !strings.HasPrefix(body, "nochg")) {
		return "", fmt.Errorf("Dynu recusou (HTTP %d: %s)", code, firstLine(body))
	}
	return "Dynu atualizado (" + firstLine(body) + ")", nil
}

func (d *DDNS) pushNoIP(ctx context.Context, p DDNSProfile, ipv4, ipv6 string) (string, error) {
	ips := []string{}
	if ipv4 != "" {
		ips = append(ips, ipv4)
	}
	if ipv6 != "" {
		ips = append(ips, ipv6)
	}
	q := url.Values{}
	q.Set("hostname", p.Domain)
	if len(ips) > 0 {
		q.Set("myip", strings.Join(ips, ","))
	}
	code, body, err := d.doTextGET(ctx, d.noipBaseURL+"?"+q.Encode(), p.Username, p.Password, "")
	if err != nil {
		return "", fmt.Errorf("erro de rede No-IP: %w", err)
	}
	if code >= 400 || (!strings.HasPrefix(body, "good") && !strings.HasPrefix(body, "nochg")) {
		return "", fmt.Errorf("No-IP recusou (HTTP %d: %s)", code, firstLine(body))
	}
	return "No-IP atualizado (" + firstLine(body) + ")", nil
}

func (d *DDNS) pushDynDNS2(ctx context.Context, p DDNSProfile, ipv4, ipv6 string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(p.ServerURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("URL do servidor DynDNS2 inválida")
	}
	q := u.Query()
	q.Set("hostname", p.Domain)
	if ipv4 != "" {
		q.Set("myip", ipv4)
		if ipv6 != "" {
			q.Set("myipv6", ipv6)
		}
	} else if ipv6 != "" {
		q.Set("myip", ipv6)
	}
	u.RawQuery = q.Encode()
	code, body, err := d.doTextGET(ctx, u.String(), p.Username, p.Password, "")
	if err != nil {
		return "", fmt.Errorf("erro de rede DynDNS2: %w", err)
	}
	low := strings.ToLower(body)
	if code >= 400 || strings.Contains(low, "badauth") || strings.Contains(low, "nohost") || strings.Contains(low, "abuse") || strings.Contains(low, "911") {
		return "", fmt.Errorf("servidor DynDNS2 recusou (HTTP %d: %s)", code, firstLine(body))
	}
	return "DynDNS2 atualizado (" + or(firstLine(body), fmt.Sprintf("HTTP %d", code)) + ")", nil
}

func (d *DDNS) pushFreeDNS(ctx context.Context, p DDNSProfile, ipv4, ipv6 string) (string, error) {
	tok := strings.TrimSpace(p.Token)
	if tok == "" {
		return "", errors.New("token ou URL do FreeDNS obrigatório")
	}
	base := tok
	if !strings.HasPrefix(tok, "http://") && !strings.HasPrefix(tok, "https://") {
		base = strings.TrimRight(d.freednsBaseURL, "/") + "/" + url.PathEscape(tok) + "/"
	}
	addr := ipv4
	if addr == "" {
		addr = ipv6
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", errors.New("URL FreeDNS inválida")
	}
	if addr != "" {
		q := u.Query()
		q.Set("address", addr)
		u.RawQuery = q.Encode()
	}
	code, body, err := d.doTextGET(ctx, u.String(), "", "", "")
	if err != nil {
		return "", fmt.Errorf("erro de rede FreeDNS: %w", err)
	}
	low := strings.ToLower(body)
	if code >= 400 || strings.HasPrefix(low, "error") {
		return "", fmt.Errorf("FreeDNS recusou (HTTP %d: %s)", code, firstLine(body))
	}
	return "FreeDNS atualizado (" + or(firstLine(body), "OK") + ")", nil
}

func (d *DDNS) pushCustom(ctx context.Context, p DDNSProfile, ipv4, ipv6 string) (string, error) {
	raw := strings.TrimSpace(p.CustomURL)
	if raw == "" {
		return "", errors.New("URL customizada obrigatória")
	}
	r := strings.NewReplacer(
		"{ipv4}", url.QueryEscape(ipv4),
		"{ipv6}", url.QueryEscape(ipv6),
		"{domain}", url.QueryEscape(p.Domain),
	)
	target := r.Replace(raw)
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("URL customizada inválida (use http:// ou https://)")
	}
	code, body, err := d.doTextGET(ctx, target, p.Username, p.Password, p.Token)
	if err != nil {
		return "", fmt.Errorf("erro na URL customizada: %w", err)
	}
	if code >= 400 {
		return "", fmt.Errorf("URL customizada retornou HTTP %d: %s", code, firstLine(body))
	}
	return fmt.Sprintf("Webhook OK (HTTP %d)", code), nil
}

// --- Cloudflare API v4 ---

type cfEnvelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result json.RawMessage `json:"result"`
}

func (d *DDNS) cfRequest(ctx context.Context, method, path, token string, payload any) (json.RawMessage, error) {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(d.cloudflareBaseURL, "/")+path, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ddnsUserAgent)
	req.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var env cfEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("Cloudflare HTTP %d: resposta inválida", resp.StatusCode)
	}
	if !env.Success || resp.StatusCode >= 400 {
		if len(env.Errors) > 0 {
			return nil, fmt.Errorf("Cloudflare: %s (código %d)", env.Errors[0].Message, env.Errors[0].Code)
		}
		return nil, fmt.Errorf("Cloudflare retornou HTTP %d", resp.StatusCode)
	}
	return env.Result, nil
}

func (d *DDNS) cfResolveZoneID(ctx context.Context, domain, token string) (string, error) {
	labels := strings.Split(strings.ToLower(strings.TrimSpace(domain)), ".")
	for i := 0; i <= len(labels)-2; i++ {
		cand := strings.Join(labels[i:], ".")
		res, err := d.cfRequest(ctx, http.MethodGet, "/zones?status=active&name="+url.QueryEscape(cand), token, nil)
		if err != nil {
			return "", err
		}
		var zones []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(res, &zones) == nil && len(zones) > 0 {
			return zones[0].ID, nil
		}
	}
	return "", fmt.Errorf("zona Cloudflare não encontrada para %s (verifique permissões Zone:Read ou informe Zone ID)", domain)
}

func (d *DDNS) cfSyncRecord(ctx context.Context, zoneID, token, domain, rtype, content string, deleteIfEmpty bool) (string, error) {
	q := fmt.Sprintf("/zones/%s/dns_records?type=%s&name=%s", url.PathEscape(zoneID), rtype, url.QueryEscape(domain))
	res, err := d.cfRequest(ctx, http.MethodGet, q, token, nil)
	if err != nil {
		return "", err
	}
	var recs []struct {
		ID      string `json:"id"`
		Content string `json:"content"`
		Proxied bool   `json:"proxied"`
	}
	_ = json.Unmarshal(res, &recs)

	if content == "" {
		if deleteIfEmpty && len(recs) > 0 {
			for _, r := range recs {
				_, err := d.cfRequest(ctx, http.MethodDelete, fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(r.ID)), token, nil)
				if err != nil {
					return "", err
				}
			}
			return rtype + " removido", nil
		}
		return "", nil
	}
	payload := M{
		"type":    rtype,
		"name":    domain,
		"content": content,
		"ttl":     120,
		"proxied": false,
	}
	if len(recs) == 0 {
		if _, err := d.cfRequest(ctx, http.MethodPost, fmt.Sprintf("/zones/%s/dns_records", url.PathEscape(zoneID)), token, payload); err != nil {
			return "", err
		}
		return rtype + " criado", nil
	}
	if recs[0].Content == content && !recs[0].Proxied {
		return rtype + " ok", nil
	}
	if _, err := d.cfRequest(ctx, http.MethodPut, fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recs[0].ID)), token, payload); err != nil {
		return "", err
	}
	return rtype + " atualizado", nil
}

func (d *DDNS) pushCloudflare(ctx context.Context, p DDNSProfile, ipv4, ipv6 string, clearV4, clearV6 bool) (string, error) {
	zoneID := strings.TrimSpace(p.ZoneID)
	if zoneID == "" {
		var err error
		zoneID, err = d.cfResolveZoneID(ctx, p.Domain, p.Token)
		if err != nil {
			return "", err
		}
	}
	var parts []string
	if s4, err := d.cfSyncRecord(ctx, zoneID, p.Token, p.Domain, "A", ipv4, clearV4); err != nil {
		return "", err
	} else if s4 != "" {
		parts = append(parts, s4)
	}
	if s6, err := d.cfSyncRecord(ctx, zoneID, p.Token, p.Domain, "AAAA", ipv6, clearV6); err != nil {
		return "", err
	} else if s6 != "" {
		parts = append(parts, s6)
	}
	if len(parts) == 0 {
		return "Cloudflare sem alterações", nil
	}
	return "Cloudflare: " + strings.Join(parts, ", "), nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return s
}

// --- API Publica (CRUD + Teste) ---

type ddnsProfileReq struct {
	Name            *string `json:"name"`
	Provider        *string `json:"provider"`
	Enabled         *bool   `json:"enabled"`
	UseForWireGuard *bool   `json:"use_for_wireguard"`
	Domain          *string `json:"domain"`
	IPMode          *string `json:"ip_mode"`
	Token           *string `json:"token"`
	Username        *string `json:"username"`
	Password        *string `json:"password"`
	ZoneID          *string `json:"zone_id"`
	ServerURL       *string `json:"server_url"`
	CustomURL       *string `json:"custom_url"`
	Test            bool    `json:"test"`
}

func normalizeDDNSDomain(provider, domain string) (string, error) {
	dom := strings.ToLower(strings.TrimSpace(domain))
	dom = strings.TrimPrefix(dom, "https://")
	dom = strings.TrimPrefix(dom, "http://")
	dom = strings.TrimRight(dom, "/")
	if provider == "duckdns" && dom != "" && !strings.Contains(dom, ".") {
		dom += ".duckdns.org"
	}
	if provider == "desec" && dom != "" && !strings.Contains(dom, ".") {
		dom += ".dedyn.io"
	}
	if provider == "custom" && dom == "" {
		return "", nil
	}
	if dom == "" {
		return "", bad("Domínio DDNS obrigatório.")
	}
	if !reDDNSDomain.MatchString(dom) || len(dom) > 253 {
		return "", bad("Domínio DDNS inválido (ex.: meu-nx.duckdns.org).")
	}
	return dom, nil
}

func normalizeIPMode(mode string) (string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		return "auto", nil
	}
	switch mode {
	case "auto", "ipv6", "ipv4", "dual":
		return mode, nil
	default:
		return "", bad("Modo de IP inválido (use auto, ipv6, ipv4 ou dual).")
	}
}

func validateDDNSProfile(p DDNSProfile) error {
	if !isValidDDNSProvider(p.Provider) {
		return bad("Provedor DDNS inválido.")
	}
	switch p.Provider {
	case "duckdns", "desec", "cloudflare", "freedns":
		if strings.TrimSpace(p.Token) == "" {
			return bad("Token obrigatório para %s.", p.Provider)
		}
	case "dynu", "noip":
		if strings.TrimSpace(p.Username) == "" || strings.TrimSpace(p.Password) == "" {
			return bad("Usuário e senha obrigatórios para %s.", p.Provider)
		}
	case "dyndns2":
		if strings.TrimSpace(p.ServerURL) == "" {
			return bad("URL do servidor DynDNS2 obrigatória.")
		}
		if strings.TrimSpace(p.Username) == "" || strings.TrimSpace(p.Password) == "" {
			return bad("Usuário e senha obrigatórios para DynDNS2.")
		}
	case "custom":
		if strings.TrimSpace(p.CustomURL) == "" {
			return bad("URL customizada obrigatória.")
		}
	}
	return nil
}

func newDDNSID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "ddns-" + hex.EncodeToString(b[:])
}

func (d *DDNS) maskProfileLocked(p DDNSProfile) M {
	rt := d.runtimeLocked(p.ID)
	return M{
		"id":                p.ID,
		"name":              p.Name,
		"provider":          p.Provider,
		"enabled":           p.Enabled,
		"use_for_wireguard": p.UseForWireGuard,
		"domain":            p.Domain,
		"ip_mode":           p.IPMode,
		"has_token":         p.Token != "",
		"username":          p.Username,
		"has_password":      p.Password != "",
		"zone_id":           p.ZoneID,
		"server_url":        p.ServerURL,
		"custom_url":        p.CustomURL,
		"created_at":        p.CreatedAt,
		"runtime":           *rt,
	}
}

func (d *DDNS) Status() M {
	wan := d.getWAN()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastWAN = wan
	out := make([]M, 0, len(d.profiles))
	activeCount := 0
	defaultDomain := ""
	for _, p := range d.profiles {
		if p.Enabled {
			activeCount++
			if p.UseForWireGuard && p.Domain != "" {
				defaultDomain = p.Domain
			} else if defaultDomain == "" && p.Domain != "" {
				defaultDomain = p.Domain
			}
		}
		out = append(out, d.maskProfileLocked(p))
	}
	return M{
		"wan":                    wan,
		"profiles":               out,
		"active_count":           activeCount,
		"default_wireguard_host": defaultDomain,
		"providers":              ddnsProvidersCatalog,
	}
}

func (d *DDNS) CreateProfile(ctx context.Context, q ddnsProfileReq) (M, error) {
	if q.Provider == nil {
		return nil, bad("Campo 'provider' obrigatório.")
	}
	prov := strings.ToLower(strings.TrimSpace(*q.Provider))
	if !isValidDDNSProvider(prov) {
		return nil, bad("Provedor DDNS desconhecido: %s", prov)
	}
	rawDom := ""
	if q.Domain != nil {
		rawDom = *q.Domain
	}
	dom, err := normalizeDDNSDomain(prov, rawDom)
	if err != nil {
		return nil, err
	}
	ipMode := "auto"
	if q.IPMode != nil {
		if ipMode, err = normalizeIPMode(*q.IPMode); err != nil {
			return nil, err
		}
	}
	enabled := true
	if q.Enabled != nil {
		enabled = *q.Enabled
	}
	p := DDNSProfile{
		ID:        newDDNSID(),
		Provider:  prov,
		Enabled:   enabled,
		Domain:    dom,
		IPMode:    ipMode,
		CreatedAt: unixNow(time.Now()),
	}
	if q.Name != nil && strings.TrimSpace(*q.Name) != "" {
		p.Name = strings.TrimSpace(*q.Name)
	} else {
		p.Name = or(dom, prov)
	}
	if q.Token != nil {
		p.Token = strings.TrimSpace(*q.Token)
	}
	if q.Username != nil {
		p.Username = strings.TrimSpace(*q.Username)
	}
	if q.Password != nil {
		p.Password = strings.TrimSpace(*q.Password)
	}
	if q.ZoneID != nil {
		p.ZoneID = strings.TrimSpace(*q.ZoneID)
	}
	if q.ServerURL != nil {
		p.ServerURL = strings.TrimSpace(*q.ServerURL)
	}
	if q.CustomURL != nil {
		p.CustomURL = strings.TrimSpace(*q.CustomURL)
	}
	if err := validateDDNSProfile(p); err != nil {
		return nil, err
	}

	d.mu.Lock()
	// Primeiro perfil com dominio vira padrao do WireGuard automaticamente (ou se solicitado).
	useWG := (len(d.profiles) == 0 && p.Domain != "")
	if q.UseForWireGuard != nil {
		useWG = *q.UseForWireGuard && p.Domain != ""
	}
	if useWG {
		for i := range d.profiles {
			d.profiles[i].UseForWireGuard = false
		}
		p.UseForWireGuard = true
	}
	d.profiles = append(d.profiles, p)
	stStr := "idle"
	if !p.Enabled {
		stStr = "disabled"
	}
	d.rt[p.ID] = &DDNSRuntime{Status: stStr, DNSIPv4: []string{}, DNSIPv6: []string{}}
	if err := d.saveLocked(); err != nil {
		d.mu.Unlock()
		return nil, err
	}
	d.mu.Unlock()

	var testErr string
	if q.Test && p.Enabled {
		wan := d.getWAN()
		if err := d.updateOne(ctx, p, wan, true); err != nil {
			testErr = err.Error()
		}
	} else if p.Enabled {
		d.poke()
	}
	if d.onChange != nil {
		d.onChange()
	}
	res := d.Status()
	res["profile_id"] = p.ID
	if testErr != "" {
		res["test_error"] = testErr
	}
	return res, nil
}

func (d *DDNS) UpdateProfile(ctx context.Context, id string, q ddnsProfileReq) (M, error) {
	d.mu.Lock()
	idx := slices.IndexFunc(d.profiles, func(p DDNSProfile) bool { return p.ID == id })
	if idx < 0 {
		d.mu.Unlock()
		return nil, notFound("Perfil DDNS não encontrado.")
	}
	p := d.profiles[idx]
	if q.Provider != nil {
		prov := strings.ToLower(strings.TrimSpace(*q.Provider))
		if !isValidDDNSProvider(prov) {
			d.mu.Unlock()
			return nil, bad("Provedor DDNS desconhecido: %s", prov)
		}
		p.Provider = prov
	}
	if q.Domain != nil {
		dom, err := normalizeDDNSDomain(p.Provider, *q.Domain)
		if err != nil {
			d.mu.Unlock()
			return nil, err
		}
		p.Domain = dom
	}
	if q.Name != nil && strings.TrimSpace(*q.Name) != "" {
		p.Name = strings.TrimSpace(*q.Name)
	}
	if q.IPMode != nil {
		m, err := normalizeIPMode(*q.IPMode)
		if err != nil {
			d.mu.Unlock()
			return nil, err
		}
		p.IPMode = m
	}
	if q.Enabled != nil {
		p.Enabled = *q.Enabled
	}
	if q.Token != nil && strings.TrimSpace(*q.Token) != "" {
		p.Token = strings.TrimSpace(*q.Token)
	}
	if q.Username != nil {
		p.Username = strings.TrimSpace(*q.Username)
	}
	if q.Password != nil && strings.TrimSpace(*q.Password) != "" {
		p.Password = strings.TrimSpace(*q.Password)
	}
	if q.ZoneID != nil {
		p.ZoneID = strings.TrimSpace(*q.ZoneID)
	}
	if q.ServerURL != nil {
		p.ServerURL = strings.TrimSpace(*q.ServerURL)
	}
	if q.CustomURL != nil {
		p.CustomURL = strings.TrimSpace(*q.CustomURL)
	}
	if err := validateDDNSProfile(p); err != nil {
		d.mu.Unlock()
		return nil, err
	}
	if q.UseForWireGuard != nil {
		if *q.UseForWireGuard && p.Domain != "" {
			for i := range d.profiles {
				d.profiles[i].UseForWireGuard = false
			}
			p.UseForWireGuard = true
		} else {
			p.UseForWireGuard = false
		}
	}
	d.profiles[idx] = p
	rt := d.runtimeLocked(p.ID)
	if !p.Enabled {
		rt.Status = "disabled"
		rt.Message = "Desativado"
	}
	if err := d.saveLocked(); err != nil {
		d.mu.Unlock()
		return nil, err
	}
	d.mu.Unlock()

	var testErr string
	if q.Test && p.Enabled {
		wan := d.getWAN()
		if err := d.updateOne(ctx, p, wan, true); err != nil {
			testErr = err.Error()
		}
	} else if p.Enabled {
		d.poke()
	}
	if d.onChange != nil {
		d.onChange()
	}
	res := d.Status()
	res["profile_id"] = p.ID
	if testErr != "" {
		res["test_error"] = testErr
	}
	return res, nil
}

func (d *DDNS) DisableAll() error {
	d.mu.Lock()
	for i := range d.profiles {
		d.profiles[i].Enabled = false
		rt := d.runtimeLocked(d.profiles[i].ID)
		rt.Status = "disabled"
		rt.Message = "Desativado"
	}
	err := d.saveLocked()
	d.mu.Unlock()
	if err == nil && d.onChange != nil {
		d.onChange()
	}
	return err
}

func (d *DDNS) DeleteProfile(id string) (M, error) {
	d.mu.Lock()
	idx := slices.IndexFunc(d.profiles, func(p DDNSProfile) bool { return p.ID == id })
	if idx < 0 {
		d.mu.Unlock()
		return nil, notFound("Perfil DDNS não encontrado.")
	}
	wasDefault := d.profiles[idx].UseForWireGuard
	d.profiles = slices.Delete(d.profiles, idx, idx+1)
	delete(d.rt, id)
	if wasDefault {
		for i := range d.profiles {
			if d.profiles[i].Enabled && d.profiles[i].Domain != "" {
				d.profiles[i].UseForWireGuard = true
				break
			}
		}
	}
	if err := d.saveLocked(); err != nil {
		d.mu.Unlock()
		return nil, err
	}
	d.mu.Unlock()
	if d.onChange != nil {
		d.onChange()
	}
	return d.Status(), nil
}

func (d *DDNS) SetDefaultWireGuard(id string) (M, error) {
	d.mu.Lock()
	idx := slices.IndexFunc(d.profiles, func(p DDNSProfile) bool { return p.ID == id })
	if idx < 0 {
		d.mu.Unlock()
		return nil, notFound("Perfil DDNS não encontrado.")
	}
	if d.profiles[idx].Domain == "" {
		d.mu.Unlock()
		return nil, bad("Este perfil não possui domínio configurado para usar no WireGuard.")
	}
	for i := range d.profiles {
		d.profiles[i].UseForWireGuard = (i == idx)
	}
	if err := d.saveLocked(); err != nil {
		d.mu.Unlock()
		return nil, err
	}
	d.mu.Unlock()
	if d.onChange != nil {
		d.onChange()
	}
	return d.Status(), nil
}

func (d *DDNS) ForceUpdate(ctx context.Context, id string) (M, error) {
	d.mu.Lock()
	idx := slices.IndexFunc(d.profiles, func(p DDNSProfile) bool { return p.ID == id })
	if idx < 0 {
		d.mu.Unlock()
		return nil, notFound("Perfil DDNS não encontrado.")
	}
	p := d.profiles[idx]
	d.mu.Unlock()

	wan := d.getWAN()
	err := d.updateOne(ctx, p, wan, true)
	res := d.Status()
	res["profile_id"] = p.ID
	if err != nil {
		res["ok"] = false
		res["error"] = err.Error()
	} else {
		res["ok"] = true
	}
	return res, nil
}

func (d *DDNS) TestDNS(ctx context.Context, id string) (M, error) {
	d.mu.Lock()
	idx := slices.IndexFunc(d.profiles, func(p DDNSProfile) bool { return p.ID == id })
	if idx < 0 {
		d.mu.Unlock()
		return nil, notFound("Perfil DDNS não encontrado.")
	}
	p := d.profiles[idx]
	d.mu.Unlock()
	if p.Domain == "" {
		return nil, bad("Este perfil não possui domínio para consulta DNS.")
	}
	wan := d.getWAN()
	v4, v6, _, _, _ := computeDesiredIPs(p.IPMode, wan)
	got4, got6, matches, err := d.checkDNS(ctx, p.ID, p.Domain, v4, v6)
	res := d.Status()
	res["profile_id"] = p.ID
	res["dns_ipv4"] = got4
	res["dns_ipv6"] = got6
	res["expected_ipv4"] = v4
	res["expected_ipv6"] = v6
	res["dns_matches"] = matches
	if err != nil {
		res["dns_error"] = err.Error()
	}
	return res, nil
}
