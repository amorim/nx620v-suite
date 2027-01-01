package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	warpDefaultBaseURL = "https://api.cloudflareclient.com/v0a2158"
	warpDefaultHost    = "engage.cloudflareclient.com:2408"
	warpDefaultV4      = "162.159.192.1:2408"
	warpDefaultV6      = "[2606:4700:d0::a29f:c001]:2408"
)

type wgWarpEnrollReq struct {
	Name         string `json:"name"`
	LicenseKey   string `json:"license_key"`
	MTU          int    `json:"mtu"`
	EndpointMode string `json:"endpoint_mode"` // "auto", "ipv4", "ipv6", "host"
	IPv4Only     bool   `json:"ipv4_only"`
	Connect      bool   `json:"connect"`
	BootReapply  *bool  `json:"boot_reapply"`
}

type warpRegResponse struct {
	ID      string `json:"id"`
	Token   string `json:"token"`
	Account struct {
		ID          string `json:"id"`
		AccountType string `json:"account_type"`
		License     string `json:"license"`
		WarpPlus    bool   `json:"warp_plus"`
	} `json:"account"`
	Config struct {
		Interface struct {
			Addresses struct {
				V4 string `json:"v4"`
				V6 string `json:"v6"`
			} `json:"addresses"`
		} `json:"interface"`
		Peers []struct {
			PublicKey string `json:"public_key"`
			Endpoint  struct {
				V4   string `json:"v4"`
				V6   string `json:"v6"`
				Host string `json:"host"`
			} `json:"endpoint"`
		} `json:"peers"`
	} `json:"config"`
}

// warpBaseURL permite sobrescrever a URL base em testes unitarios.
var warpBaseURL = warpDefaultBaseURL

// EnrollWarp registra um dispositivo na API do Cloudflare WARP (grátis ou com chave WARP+),
// monta o arquivo .conf do WireGuard com MTU e endpoint otimizados e salva como perfil cliente.
func (w *WireGuard) EnrollWarp(ctx context.Context, q wgWarpEnrollReq) (M, error) {
	priv, pub, err := wgGenerateKeyPair()
	if err != nil {
		return nil, fmt.Errorf("falha ao gerar chaves WireGuard: %w", err)
	}
	mtu := q.MTU
	if mtu == 0 {
		mtu = 1280
	}
	if mtu < 1280 || mtu > 1500 {
		return nil, bad("MTU inválido para WARP (use entre 1280 e 1500, ex.: 1280 ou 1420).")
	}

	realNow := warpReferenceTime(ctx)
	tr := &http.Transport{
		DialContext: (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
	}
	if time.Now().Year() < 2024 {
		tr.TLSClientConfig = &tls.Config{
			Time: func() time.Time { return realNow },
		}
	}
	httpClient := &http.Client{
		Timeout:   18 * time.Second,
		Transport: tr,
	}

	tos := realNow.UTC().Format("2006-01-02T15:04:05.000Z")
	regBody, _ := json.Marshal(map[string]any{
		"key":           pub,
		"install_id":    "",
		"fcm_token":     "",
		"tos":           tos,
		"model":         "NX620v",
		"serial_number": "",
		"locale":        "pt_BR",
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(warpBaseURL, "/")+"/reg", bytes.NewReader(regBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("User-Agent", "okhttp/3.12.1")
	req.Header.Set("CF-Client-Version", "a-6.11-2223")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("falha ao conectar na API Cloudflare WARP: %w", err)
	}
	defer resp.Body.Close()
	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("API Cloudflare WARP retornou HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}

	var reg warpRegResponse
	if err := json.Unmarshal(rawResp, &reg); err != nil {
		return nil, fmt.Errorf("resposta inválida da API Cloudflare WARP: %w", err)
	}
	if len(reg.Config.Peers) == 0 || strings.TrimSpace(reg.Config.Peers[0].PublicKey) == "" {
		return nil, fmt.Errorf("API Cloudflare WARP não retornou peer WireGuard válido")
	}

	accountType := or(reg.Account.AccountType, "free")
	licenseApplied := false
	licenseWarn := ""
	if lic := strings.TrimSpace(q.LicenseKey); lic != "" && reg.ID != "" && reg.Token != "" {
		licBody, _ := json.Marshal(map[string]string{"license": lic})
		lreq, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(warpBaseURL, "/")+"/reg/"+reg.ID+"/account", bytes.NewReader(licBody))
		if err == nil {
			lreq.Header.Set("Content-Type", "application/json; charset=UTF-8")
			lreq.Header.Set("Authorization", "Bearer "+reg.Token)
			lreq.Header.Set("User-Agent", "okhttp/3.12.1")
			lreq.Header.Set("CF-Client-Version", "a-6.11-2223")
			if lresp, lerr := httpClient.Do(lreq); lerr == nil {
				lraw, _ := io.ReadAll(io.LimitReader(lresp.Body, 32<<10))
				_ = lresp.Body.Close()
				if lresp.StatusCode >= 200 && lresp.StatusCode < 300 {
					licenseApplied = true
					accountType = "unlimited"
				} else {
					licenseWarn = fmt.Sprintf("chave WARP+ recusada (HTTP %d): %s", lresp.StatusCode, strings.TrimSpace(string(lraw)))
				}
			} else {
				licenseWarn = "falha ao aplicar chave WARP+: " + lerr.Error()
			}
		}
	}

	peer := reg.Config.Peers[0]
	v4Addr := strings.TrimSpace(reg.Config.Interface.Addresses.V4)
	if v4Addr == "" {
		v4Addr = "172.16.0.2"
	}
	if !strings.Contains(v4Addr, "/") {
		v4Addr += "/32"
	}
	v6Addr := strings.TrimSpace(reg.Config.Interface.Addresses.V6)
	if v6Addr != "" && !strings.Contains(v6Addr, "/") {
		v6Addr += "/128"
	}

	wan := w.detectWAN()
	endpoint := chooseWarpEndpoint(q.EndpointMode, peer.Endpoint.Host, peer.Endpoint.V4, peer.Endpoint.V6, wan)

	addrLine := v4Addr
	allowedIPs := "0.0.0.0/0"
	dnsLine := "1.1.1.1, 1.0.0.1"
	if !q.IPv4Only && v6Addr != "" {
		addrLine = v4Addr + ", " + v6Addr
		allowedIPs = "0.0.0.0/0, ::/0"
		dnsLine = "1.1.1.1, 2606:4700:4700::1111"
	}

	conf := fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s
DNS = %s
MTU = %d

[Peer]
PublicKey = %s
AllowedIPs = %s
Endpoint = %s
PersistentKeepalive = 25
`, priv, addrLine, dnsLine, mtu, strings.TrimSpace(peer.PublicKey), allowedIPs, endpoint)

	name := strings.TrimSpace(q.Name)
	if name == "" {
		if licenseApplied {
			name = fmt.Sprintf("Cloudflare WARP+ (%d)", mtu)
		} else {
			name = fmt.Sprintf("Cloudflare WARP (%d)", mtu)
		}
	}

	connect := q.Connect
	st, err := w.AddClientProfile(wgClientConfigReq{
		Name:    &name,
		Conf:    &conf,
		Connect: &connect,
	})
	if err != nil {
		return nil, err
	}
	if q.BootReapply != nil {
		w.mu.Lock()
		w.cfg.BootReapply = *q.BootReapply
		_ = w.saveLocked()
		w.mu.Unlock()
		st["boot_reapply"] = *q.BootReapply
	}
	st["warp"] = M{
		"device_id":       reg.ID,
		"account_type":    accountType,
		"license_applied": licenseApplied,
		"license_warning": licenseWarn,
		"endpoint":        endpoint,
		"mtu":             mtu,
		"address_v4":      v4Addr,
		"address_v6":      v6Addr,
		"conf":            conf,
		"profile_name":    name,
	}
	return st, nil
}

// fetchNetworkUTCTime obtem a hora UTC real do cabecalho HTTP Date (IPv6 direto + hostnames).
// Nunca inventa ou fixa data artificial: devolve ok=false se nao houver resposta valida.
func fetchNetworkUTCTime(ctx context.Context) (time.Time, bool) {
	c := &http.Client{
		Timeout: 4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	urls := []string{
		"http://[2606:4700:4700::1111]/",
		"http://connectivitycheck.gstatic.com/generate_204",
		"http://1.1.1.1/",
		"http://cp.cloudflare.com/",
	}
	for _, u := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
		if err != nil {
			continue
		}
		resp, err := c.Do(req)
		if err != nil {
			continue
		}
		hdr := resp.Header.Get("Date")
		_ = resp.Body.Close()
		if t, err := http.ParseTime(hdr); err == nil && t.Year() >= 2025 {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// warpReferenceTime devolve o relogio UTC real mesmo quando o NX620v ainda nao sincronizou NTP (ex.: 2016).
// Assim a validacao X.509 da API HTTPS da Cloudflare continua 100% ativa sem InsecureSkipVerify.
func warpReferenceTime(ctx context.Context) time.Time {
	now := time.Now().UTC()
	if now.Year() >= 2025 {
		return now
	}
	if t, ok := fetchNetworkUTCTime(ctx); ok {
		return t
	}
	return now
}

func normalizeWarpEndpoint(ep, fallback string) string {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		return fallback
	}
	// Cloudflare as vezes devolve host sem porta ou com :0
	if strings.HasSuffix(ep, ":0") {
		ep = strings.TrimSuffix(ep, ":0") + ":2408"
	}
	if _, _, err := net.SplitHostPort(ep); err != nil {
		if strings.Contains(ep, ":") && !strings.HasPrefix(ep, "[") {
			return "[" + ep + "]:2408"
		}
		return ep + ":2408"
	}
	return ep
}

func chooseWarpEndpoint(mode, host, v4, v6 string, wan WGWanInfo) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	epHost := normalizeWarpEndpoint(host, warpDefaultHost)
	epV4 := normalizeWarpEndpoint(v4, warpDefaultV4)
	epV6 := normalizeWarpEndpoint(v6, warpDefaultV6)
	switch m {
	case "ipv4":
		return epV4
	case "ipv6":
		return epV6
	case "host":
		return epHost
	default: // auto
		// Em operadora IPv6-only (ex.: Vivo 5G SA), usa endpoint IPv6 nativo sem depender de CLAT
		if wan.IPv4 == "" && wan.IPv6 != "" {
			return epV6
		}
		return epHost
	}
}
