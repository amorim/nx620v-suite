package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	wgIfaceName  = "wg0"
	wgFwMark     = 51820
	wgRouteTable = 51820
	wgDefaultMTU = 1360
)

// wgEngine abstrai o plano de dados WireGuard (wireguard-go embarcado no Linux via /dev/net/tun,
// ou mock/stub em ambientes de teste fora do Linux).
type wgEngine interface {
	Name() string
	Available() (bool, string)
	Start(iface string, mtu int, uapiConfig string) error
	Reconfigure(uapiConfig string) error
	Stop() error
	Stats() (map[string]wgPeerRuntime, error)
}

type wgPeerRuntime struct {
	PublicKeyHex     string `json:"-"`
	Endpoint         string `json:"endpoint"`
	RxBytes          int64  `json:"rx_bytes"`
	TxBytes          int64  `json:"tx_bytes"`
	LastHandshakeSec int64  `json:"last_handshake_sec"`
}

type WGPeerConfig struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Enabled          bool    `json:"enabled"`
	AccessMode       string  `json:"access_mode"` // "split" ou "full"
	AllowPanelAccess *bool   `json:"allow_panel_access,omitempty"`
	AddressV4        string  `json:"address_v4"`
	AddressV6        string  `json:"address_v6,omitempty"`
	PublicKey        string  `json:"public_key"`
	PrivateKey       string  `json:"private_key,omitempty"`
	PresharedKey     string  `json:"preshared_key,omitempty"`
	PrivKeyWiped     bool    `json:"privkey_wiped"`
	ExportedEndpoint string  `json:"exported_endpoint,omitempty"`
	CreatedAt        float64 `json:"created_at"`
}

func peerPanelPermission(p WGPeerConfig, srv WGServerConfig) bool {
	if p.AllowPanelAccess != nil {
		return *p.AllowPanelAccess
	}
	return srv.AllowPanelAccess
}

type WGServerConfig struct {
	Enabled          bool           `json:"enabled"`
	ListenPort       int            `json:"listen_port"`
	AddressV4        string         `json:"address_v4"`
	AddressV6        string         `json:"address_v6"`
	DNS              string         `json:"dns"`
	MTU              int            `json:"mtu"` // 0 = automatico
	Endpoint         string         `json:"endpoint"`
	AllowPanelAccess bool           `json:"allow_panel_access"`
	PrivateKey       string         `json:"private_key"`
	PublicKey        string         `json:"public_key"`
	Peers            []WGPeerConfig `json:"peers"`
}

type WGClientConfig struct {
	ID                  string  `json:"id,omitempty"`
	Enabled             bool    `json:"enabled"`
	Name                string  `json:"name"`
	PrivateKey          string  `json:"private_key"`
	PublicKey           string  `json:"public_key"`
	AddressV4           string  `json:"address_v4"`
	AddressV6           string  `json:"address_v6"`
	DNS                 string  `json:"dns"`
	MTU                 int     `json:"mtu"` // 0 = automatico
	PeerPublicKey       string  `json:"peer_public_key"`
	PresharedKey        string  `json:"preshared_key,omitempty"`
	Endpoint            string  `json:"endpoint"`
	AllowedIPs          string  `json:"allowed_ips"`
	PersistentKeepalive int     `json:"persistent_keepalive"`
	RouteLAN            bool    `json:"route_lan"`
	BlockIPv6Leak         *bool   `json:"block_ipv6_leak,omitempty"`
	ForceTunnelDNS        *bool   `json:"force_tunnel_dns,omitempty"`
	KillSwitch            bool    `json:"kill_switch,omitempty"`
	RequireTunnelInternet bool    `json:"require_tunnel_internet,omitempty"`
	CreatedAt             float64 `json:"created_at,omitempty"`
}

func clientEffectiveRequireTunnelInternet(c WGClientConfig) bool {
	return c.RequireTunnelInternet && !c.KillSwitch && clientHasFullV4(c)
}

// cidrsOverlap informa se dois CIDRs IPv4 se sobrepoem (para evitar conflito wg0 vs LAN br0).
func cidrsOverlap(a, b string) bool {
	_, na, errA := net.ParseCIDR(strings.TrimSpace(a))
	_, nb, errB := net.ParseCIDR(strings.TrimSpace(b))
	if errA != nil || errB != nil || na.IP.To4() == nil || nb.IP.To4() == nil {
		return false
	}
	return na.Contains(nb.IP) || nb.Contains(na.IP)
}

func checkLanConflictV4(cidr, lanCIDR string) error {
	lanCIDR = strings.TrimSpace(lanCIDR)
	cidr = strings.TrimSpace(cidr)
	if lanCIDR == "" || cidr == "" || cidr == "0.0.0.0/0" {
		return nil
	}
	if cidrsOverlap(cidr, lanCIDR) {
		return bad("Conflito de sub-rede: %s sobrepõe a LAN atual do roteador (%s). Use outra faixa IPv4 (ex.: 10.66.66.1/24) para não perder acesso ao painel.", cidr, lanCIDR)
	}
	return nil
}

func clientHasFullV4(c WGClientConfig) bool {
	for _, part := range strings.Split(c.AllowedIPs, ",") {
		if strings.TrimSpace(part) == "0.0.0.0/0" {
			return true
		}
	}
	return false
}

func clientHasTunnelV6(c WGClientConfig) bool {
	if strings.TrimSpace(c.AddressV6) == "" {
		return false
	}
	for _, part := range strings.Split(c.AllowedIPs, ",") {
		p := strings.TrimSpace(part)
		if p == "::/0" || strings.Contains(p, ":") {
			return true
		}
	}
	return false
}

func firstIPv4FromList(csv string) string {
	for _, part := range strings.Split(csv, ",") {
		p := strings.TrimSpace(part)
		if ip := net.ParseIP(p); ip != nil && ip.To4() != nil {
			return ip.To4().String()
		}
	}
	return ""
}

func clientIsIPv4Only(c WGClientConfig) bool {
	return c.AddressV4 != "" && !clientHasTunnelV6(c)
}

func clientEffectiveBlockIPv6Leak(c WGClientConfig) bool {
	if c.BlockIPv6Leak != nil {
		return *c.BlockIPv6Leak
	}
	return clientHasFullV4(c) && !clientHasTunnelV6(c)
}

func clientEffectiveForceTunnelDNS(c WGClientConfig) bool {
	if c.ForceTunnelDNS != nil {
		return *c.ForceTunnelDNS
	}
	return clientHasFullV4(c) && firstIPv4FromList(c.DNS) != ""
}

type WGConfig struct {
	Mode           string           `json:"mode"` // "off", "server", "client"
	BootReapply    bool             `json:"boot_reapply"`
	Server         WGServerConfig   `json:"server"`
	Client         WGClientConfig   `json:"client"`
	ClientProfiles []WGClientConfig `json:"client_profiles,omitempty"`
	ActiveClientID string           `json:"active_client_id,omitempty"`
}

type WGWanInfo struct {
	Type         string `json:"type"` // "public_ipv4", "cgnat", "offline"
	IPv4         string `json:"ipv4"`
	IPv6         string `json:"ipv6"`
	IPv6Direct   bool   `json:"ipv6_direct"`
	Iface        string `json:"iface"`
	MTU          int    `json:"mtu"`
	SuggestedMTU int    `json:"suggested_mtu"`
	LanCIDR      string `json:"lan_cidr"`
	LanIP        string `json:"lan_ip"`
}

type WireGuard struct {
	sh   Runner
	st   *Store
	path string
	eng  wgEngine

	mu           sync.Mutex
	cfg          WGConfig
	active       bool
	activeMode   string
	activeMTU    int
	activeIface  string
	lastErr      string
	startedAt    float64
	panelHook    func(wgIP string, allow bool)
	fwPort       int
	ddnsDomain   func() string
	ddnsSummary  func() M

	// Health-check de internet no tunel Cliente (opcional por perfil, mutuamente exclusivo com Kill-Switch)
	tunnelHealth        string // "disabled", "probing", "ok", "fallback"
	tunnelRoutingActive bool
	tunnelHealthFails   int
	tunnelLastOkAt      float64
	healthStop          chan struct{}
	probeFn             func(localIPv4, dnsCSV string) bool
	healthInterval      time.Duration
	healthInitialDelay  time.Duration
}

func (w *WireGuard) SetDDNSHooks(domainFn func() string, summaryFn func() M) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ddnsDomain = domainFn
	w.ddnsSummary = summaryFn
}

func (w *WireGuard) currentDDNSDomain() string {
	w.mu.Lock()
	fn := w.ddnsDomain
	w.mu.Unlock()
	if fn != nil {
		return strings.TrimSpace(fn())
	}
	return ""
}

func (w *WireGuard) currentDDNSSummary() M {
	w.mu.Lock()
	fn := w.ddnsSummary
	w.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return M{"configured": false, "active_profiles": 0, "domain": "", "status": "off"}
}

func defaultWGConfig() WGConfig {
	return WGConfig{
		Mode: "off",
		Server: WGServerConfig{
			ListenPort:       51820,
			AddressV4:        "10.66.66.1/24",
			AddressV6:        "fd42:62:62::1/64",
			DNS:              "1.1.1.1, 8.8.8.8",
			MTU:              0,
			AllowPanelAccess: false,
			Peers:            []WGPeerConfig{},
		},
		Client: WGClientConfig{
			AllowedIPs:          "0.0.0.0/0, ::/0",
			PersistentKeepalive: 25,
			RouteLAN:            true,
		},
		ClientProfiles: []WGClientConfig{},
	}
}

func NewWireGuard(sh Runner, st *Store, dir string) *WireGuard {
	w := &WireGuard{
		sh:          sh,
		st:          st,
		path:        filepath.Join(dir, "wireguard.json"),
		eng:         newWGEngine(),
		cfg:         defaultWGConfig(),
		activeIface: wgIfaceName,
	}
	w.load()
	return w
}

func (w *WireGuard) SetPanelHook(port int, hook func(wgIP string, allow bool)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fwPort = port
	w.panelHook = hook
}

func (w *WireGuard) load() {
	b, err := os.ReadFile(w.path)
	if err != nil {
		return
	}
	c := defaultWGConfig()
	if json.Unmarshal(b, &c) != nil {
		return
	}
	if c.Server.Peers == nil {
		c.Server.Peers = []WGPeerConfig{}
	}
	if c.Server.ListenPort < 1 || c.Server.ListenPort > 65535 {
		c.Server.ListenPort = 51820
	}
	if c.Server.AddressV4 == "" {
		c.Server.AddressV4 = "10.66.66.1/24"
	}
	if c.ClientProfiles == nil {
		c.ClientProfiles = []WGClientConfig{}
	}
	// Migracao transparente do perfil unico legado para a lista ClientProfiles.
	if len(c.ClientProfiles) == 0 && c.Client.PrivateKey != "" && c.Client.PeerPublicKey != "" {
		migrated := c.Client
		if migrated.ID == "" {
			migrated.ID = "c-legacy"
		}
		if migrated.Name == "" {
			migrated.Name = or(migrated.Endpoint, "Perfil 1")
		}
		if migrated.CreatedAt == 0 {
			migrated.CreatedAt = unixNow(time.Now())
		}
		c.ClientProfiles = []WGClientConfig{migrated}
		c.ActiveClientID = migrated.ID
		c.Client = migrated
	} else if len(c.ClientProfiles) > 0 {
		for i := range c.ClientProfiles {
			if c.ClientProfiles[i].ID == "" {
				c.ClientProfiles[i].ID = "c-" + randHex() + randHex()
			}
		}
		if c.ActiveClientID != "" {
			if idx := slices.IndexFunc(c.ClientProfiles, func(p WGClientConfig) bool { return p.ID == c.ActiveClientID }); idx >= 0 {
				c.Client = c.ClientProfiles[idx]
				c.Client.Enabled = (c.Mode == "client")
			}
		}
	}
	w.cfg = c
}

func (w *WireGuard) saveLocked() error {
	b, err := json.MarshalIndent(w.cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(w.path), 0o700); err != nil {
		return err
	}
	tmp := w.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, w.path)
}

// --- Criptografia X25519 + PSK nativa em Go ---

func wgGenerateKeyPair() (privB64, pubB64 string, err error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(priv.Bytes()),
		base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()), nil
}

func wgPublicKeyFromPrivate(privB64 string) (string, error) {
	raw, err := decodeWGKey(privB64)
	if err != nil {
		return "", err
	}
	priv, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()), nil
}

func wgGeneratePSK() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b[:]), nil
}

func decodeWGKey(b64 string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != 32 {
		return nil, bad("Chave WireGuard inválida (esperado 32 bytes em base64).")
	}
	return raw, nil
}

func wgKeyToHex(b64 string) (string, error) {
	raw, err := decodeWGKey(b64)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func (w *WireGuard) ensureServerKeysLocked() error {
	if w.cfg.Server.PrivateKey != "" {
		if pub, err := wgPublicKeyFromPrivate(w.cfg.Server.PrivateKey); err == nil {
			w.cfg.Server.PublicKey = pub
			return nil
		}
	}
	priv, pub, err := wgGenerateKeyPair()
	if err != nil {
		return err
	}
	w.cfg.Server.PrivateKey = priv
	w.cfg.Server.PublicKey = pub
	return nil
}

// --- Classificacao de WAN / CGNAT / MTU ---

var (
	reWGMTU  = regexp.MustCompile(`MTU:(\d+)|mtu (\d+)`)
	reWGHost = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,253}$`)
)

func isCGNATIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return true
	}
	return v4.IsPrivate() || v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsUnspecified()
}

func isGlobalUnicastIPv6(ip net.IP) bool {
	if ip == nil || ip.To4() != nil {
		return false
	}
	// 2000::/3 (global unicast roteavel na internet)
	return (ip[0] & 0xe0) == 0x20
}

func classifyWAN(ipv4Str, ipv6Str, iface string, wanMTU int, lanIPStr string) WGWanInfo {
	info := WGWanInfo{
		Type:    "offline",
		IPv4:    strings.TrimSpace(ipv4Str),
		IPv6:    strings.TrimSpace(ipv6Str),
		Iface:   strings.TrimSpace(iface),
		MTU:     wanMTU,
		LanIP:   or(strings.TrimSpace(lanIPStr), "192.168.1.1"),
		LanCIDR: "192.168.1.0/24",
	}
	if lip := net.ParseIP(info.LanIP); lip != nil && lip.To4() != nil {
		v4 := lip.To4()
		info.LanCIDR = fmt.Sprintf("%d.%d.%d.0/24", v4[0], v4[1], v4[2])
	}
	if info.MTU < 1280 || info.MTU > 9000 {
		info.MTU = 1500
	}
	// Overhead WireGuard sobre IPv6 UDP = 80 bytes; sobre IPv4 = 60 bytes. Usar 80 bytes garante seguranca dual-stack.
	sug := min(info.MTU-80, 1420)
	if sug < 1280 {
		sug = 1280
	}
	info.SuggestedMTU = sug

	if ip4 := net.ParseIP(info.IPv4); ip4 != nil && ip4.To4() != nil {
		if isCGNATIPv4(ip4) {
			info.Type = "cgnat"
		} else {
			info.Type = "public_ipv4"
		}
	}
	if ip6 := net.ParseIP(info.IPv6); ip6 != nil && isGlobalUnicastIPv6(ip6) {
		info.IPv6Direct = true
		if info.Type == "offline" {
			info.Type = "cgnat" // sem IPv4 publico, mas com IPv6 direto
		}
	}
	return info
}

func (w *WireGuard) detectWAN() WGWanInfo {
	// Em Linux real (localShell), le diretamente /proc/net/route + net.Interfaces()
	// sem fork de /bin/sh nem disputa pelo mutex global do shell.
	if _, isLocal := w.sh.(*localShell); isLocal {
		if info, ok := detectWANLinux(); ok {
			return info
		}
	}
	if w.sh == nil {
		return classifyWAN("", "", "", 1500, "192.168.1.1")
	}
	out, err := w.sh.Run(`export PATH=/sbin:/usr/sbin:/bin:/usr/bin
WAN=$(ip route 2>/dev/null | awk '/^default/{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}')
if [ -z "$WAN" ] || [ "$WAN" = "wg0" ] || [ "$WAN" = "clat0" ]; then
  for f in /sys/class/net/ccmni*; do
    [ -d "$f" ] || continue
    n="${f##*/}"
    if ip -4 addr show dev "$n" 2>/dev/null | grep -q "inet "; then WAN="$n"; break; fi
  done
fi
V4=""; V6=""; MTU="1500"
if [ -n "$WAN" ]; then
  V4=$(ip -4 addr show dev "$WAN" 2>/dev/null | awk '/inet /{print $2; exit}' | cut -d/ -f1)
  V6=$(ip -6 addr show dev "$WAN" scope global 2>/dev/null | awk '/inet6 /{print $2; exit}' | cut -d/ -f1)
  MTU=$(cat "/sys/class/net/$WAN/mtu" 2>/dev/null || echo 1500)
fi
LAN=$(ip -4 addr show dev br0 2>/dev/null | awk '/inet /{print $2; exit}' | cut -d/ -f1)
echo "WAN=$WAN"
echo "V4=$V4"
echo "V6=$V6"
echo "MTU=$MTU"
echo "LAN=$LAN"`, 5*time.Second)
	if err != nil {
		return classifyWAN("", "", "", 1500, "192.168.1.1")
	}
	kv := keyValues(out)
	return classifyWAN(kv["V4"], kv["V6"], kv["WAN"], atoi(kv["MTU"]), kv["LAN"])
}

func (w *WireGuard) effectiveMTU(configured int, wan WGWanInfo) int {
	if configured >= 1280 && configured <= 1500 {
		return configured
	}
	if wan.SuggestedMTU >= 1280 && wan.SuggestedMTU <= 1420 {
		return wan.SuggestedMTU
	}
	return wgDefaultMTU
}

// --- Parser & Gerador de .conf ---

func validateWGEndpoint(ep string) (string, error) {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		return "", bad("Endpoint WireGuard obrigatório (ex.: vpn.exemplo.com:51820).")
	}
	if strings.ContainsAny(ep, " \t\r\n;|&$`'\"<>") {
		return "", bad("Endpoint contém caracteres inválidos.")
	}
	host, portStr, err := net.SplitHostPort(ep)
	if err != nil || host == "" {
		return "", bad("Endpoint inválido (use host:porta ou [ipv6]:porta).")
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 1 || p > 65535 {
		return "", bad("Porta inválida no Endpoint WireGuard.")
	}
	if !reWGHost.MatchString(host) {
		return "", bad("Host inválido no Endpoint WireGuard.")
	}
	return net.JoinHostPort(host, strconv.Itoa(p)), nil
}

func validateCIDRList(raw string) ([]string, error) {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if _, _, err := net.ParseCIDR(p); err != nil {
			// Aceita IP nu adicionando /32 ou /128
			ip := net.ParseIP(p)
			if ip == nil {
				return nil, bad("CIDR/IP inválido: %s", p)
			}
			if ip.To4() != nil {
				p += "/32"
			} else {
				p += "/128"
			}
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, bad("Informe ao menos uma sub-rede válida em AllowedIPs.")
	}
	return out, nil
}

func parseWGClientConf(raw string) (WGClientConfig, error) {
	var cfg WGClientConfig
	cfg.PersistentKeepalive = 25
	cfg.RouteLAN = true
	section := ""
	for _, ln := range lines(raw) {
		if idx := strings.IndexAny(ln, "#;"); idx >= 0 {
			ln = ln[:idx]
		}
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
			section = strings.ToLower(strings.TrimSpace(ln[1 : len(ln)-1]))
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch section {
		case "interface":
			switch k {
			case "privatekey":
				cfg.PrivateKey = v
			case "address":
				for _, a := range strings.Split(v, ",") {
					a = strings.TrimSpace(a)
					ip, ipNet, err := net.ParseCIDR(a)
					if err != nil {
						if bare := net.ParseIP(a); bare != nil {
							if bare.To4() != nil {
								cfg.AddressV4 = bare.String() + "/32"
							} else {
								cfg.AddressV6 = bare.String() + "/128"
							}
						}
						continue
					}
					ones, _ := ipNet.Mask.Size()
					if ip.To4() != nil {
						cfg.AddressV4 = fmt.Sprintf("%s/%d", ip.To4().String(), ones)
					} else {
						cfg.AddressV6 = fmt.Sprintf("%s/%d", ip.String(), ones)
					}
				}
			case "dns":
				cfg.DNS = v
			case "mtu":
				if n, err := strconv.Atoi(v); err == nil && n >= 1280 && n <= 1500 {
					cfg.MTU = n
				}
			}
		case "peer":
			switch k {
			case "publickey":
				cfg.PeerPublicKey = v
			case "presharedkey":
				cfg.PresharedKey = v
			case "endpoint":
				cfg.Endpoint = v
			case "allowedips":
				cfg.AllowedIPs = v
			case "persistentkeepalive":
				if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 65535 {
					cfg.PersistentKeepalive = n
				}
			}
		}
	}
	pub, err := wgPublicKeyFromPrivate(cfg.PrivateKey)
	if err != nil {
		return cfg, bad("PrivateKey da seção [Interface] inválida ou ausente.")
	}
	cfg.PublicKey = pub
	if _, err := decodeWGKey(cfg.PeerPublicKey); err != nil {
		return cfg, bad("PublicKey da seção [Peer] inválida ou ausente.")
	}
	if cfg.PresharedKey != "" {
		if _, err := decodeWGKey(cfg.PresharedKey); err != nil {
			return cfg, bad("PresharedKey inválida (esperado 32 bytes base64).")
		}
	}
	if cfg.AddressV4 == "" && cfg.AddressV6 == "" {
		return cfg, bad("Address na seção [Interface] obrigatório (ex.: 10.66.66.2/32).")
	}
	ep, err := validateWGEndpoint(cfg.Endpoint)
	if err != nil {
		return cfg, err
	}
	cfg.Endpoint = ep
	if cfg.AllowedIPs == "" {
		cfg.AllowedIPs = "0.0.0.0/0, ::/0"
	}
	cidrs, err := validateCIDRList(cfg.AllowedIPs)
	if err != nil {
		return cfg, err
	}
	cfg.AllowedIPs = strings.Join(cidrs, ", ")
	return cfg, nil
}

func formatEndpointHostPort(host string, port int) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	// Se ja trouxe porta explicita, preserva.
	if h, p, err := net.SplitHostPort(host); err == nil && h != "" && p != "" {
		return net.JoinHostPort(h, p)
	}
	host = strings.Trim(host, "[]")
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func effectiveServerEndpoint(srv WGServerConfig, wan WGWanInfo, ddnsDomain string) (endpoint string, source string) {
	if epHost := strings.TrimSpace(srv.Endpoint); epHost != "" {
		return formatEndpointHostPort(epHost, srv.ListenPort), "manual"
	}
	if ddns := strings.TrimSpace(ddnsDomain); ddns != "" {
		return formatEndpointHostPort(ddns, srv.ListenPort), "ddns"
	}
	switch {
	case wan.Type == "public_ipv4" && wan.IPv4 != "":
		return formatEndpointHostPort(wan.IPv4, srv.ListenPort), "wan_ipv4"
	case wan.IPv6Direct && wan.IPv6 != "":
		return formatEndpointHostPort(wan.IPv6, srv.ListenPort), "wan_ipv6"
	default:
		return formatEndpointHostPort("SEU_DDNS_OU_IP_PUBLICO", srv.ListenPort), "placeholder"
	}
}

func buildWGPeerConf(srv WGServerConfig, peer WGPeerConfig, wan WGWanInfo, ddnsDomain ...string) (string, error) {
	if peer.PrivKeyWiped || peer.PrivateKey == "" {
		return "", bad("A chave privada deste peer foi apagada do NX620v. Crie um novo peer para gerar outro arquivo .conf.")
	}
	ddns := ""
	if len(ddnsDomain) > 0 {
		ddns = ddnsDomain[0]
	}
	endpoint, _ := effectiveServerEndpoint(srv, wan, ddns)

	addrs := []string{}
	if peer.AddressV4 != "" {
		addrs = append(addrs, peer.AddressV4)
	}
	if peer.AddressV6 != "" {
		addrs = append(addrs, peer.AddressV6)
	}

	allowed := []string{}
	if peer.AccessMode == "full" {
		allowed = append(allowed, "0.0.0.0/0")
		if peer.AddressV6 != "" {
			allowed = append(allowed, "::/0")
		}
	} else {
		// Split tunnel: sub-rede VPN + LAN do NX620v
		if _, net4, err := net.ParseCIDR(srv.AddressV4); err == nil {
			allowed = append(allowed, net4.String())
		}
		if wan.LanCIDR != "" {
			allowed = append(allowed, wan.LanCIDR)
		}
		if srv.AddressV6 != "" {
			if _, net6, err := net.ParseCIDR(srv.AddressV6); err == nil {
				allowed = append(allowed, net6.String())
			}
		}
	}
	mtu := srv.MTU
	if mtu < 1280 || mtu > 1500 {
		mtu = wan.SuggestedMTU
	}

	var sb strings.Builder
	sb.WriteString("[Interface]\n")
	sb.WriteString("PrivateKey = " + peer.PrivateKey + "\n")
	sb.WriteString("Address = " + strings.Join(addrs, ", ") + "\n")
	if peer.AccessMode == "full" && strings.TrimSpace(srv.DNS) != "" {
		sb.WriteString("DNS = " + strings.TrimSpace(srv.DNS) + "\n")
	}
	if mtu >= 1280 {
		fmt.Fprintf(&sb, "MTU = %d\n", mtu)
	}
	sb.WriteString("\n[Peer]\n")
	sb.WriteString("PublicKey = " + srv.PublicKey + "\n")
	if peer.PresharedKey != "" {
		sb.WriteString("PresharedKey = " + peer.PresharedKey + "\n")
	}
	sb.WriteString("Endpoint = " + endpoint + "\n")
	sb.WriteString("AllowedIPs = " + strings.Join(allowed, ", ") + "\n")
	sb.WriteString("PersistentKeepalive = 25\n")
	return sb.String(), nil
}

// --- UAPI Builder (wireguard-go) ---

func (w *WireGuard) buildServerUAPILocked() (string, error) {
	if err := w.ensureServerKeysLocked(); err != nil {
		return "", err
	}
	privHex, err := wgKeyToHex(w.cfg.Server.PrivateKey)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "private_key=%s\n", privHex)
	fmt.Fprintf(&sb, "listen_port=%d\n", w.cfg.Server.ListenPort)
	sb.WriteString("replace_peers=true\n")
	for _, p := range w.cfg.Server.Peers {
		if !p.Enabled {
			continue
		}
		pubHex, err := wgKeyToHex(p.PublicKey)
		if err != nil {
			continue
		}
		fmt.Fprintf(&sb, "public_key=%s\n", pubHex)
		if p.PresharedKey != "" {
			if pskHex, err := wgKeyToHex(p.PresharedKey); err == nil {
				fmt.Fprintf(&sb, "preshared_key=%s\n", pskHex)
			}
		}
		if p.AddressV4 != "" {
			fmt.Fprintf(&sb, "allowed_ip=%s\n", p.AddressV4)
		}
		if p.AddressV6 != "" {
			fmt.Fprintf(&sb, "allowed_ip=%s\n", p.AddressV6)
		}
	}
	return sb.String(), nil
}

func resolveEndpointIP(ep string) string {
	host, port, err := net.SplitHostPort(ep)
	if err != nil {
		return ep
	}
	if net.ParseIP(host) != nil {
		return net.JoinHostPort(host, port)
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return ep
	}
	// Prefer IPv4 quando disponivel para evitar blackhole em redes sem IPv6
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			return net.JoinHostPort(v4.String(), port)
		}
	}
	return net.JoinHostPort(ips[0].String(), port)
}

func (w *WireGuard) buildClientUAPILocked() (string, error) {
	c := w.cfg.Client
	privHex, err := wgKeyToHex(c.PrivateKey)
	if err != nil {
		return "", err
	}
	pubHex, err := wgKeyToHex(c.PeerPublicKey)
	if err != nil {
		return "", err
	}
	cidrs, err := validateCIDRList(c.AllowedIPs)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "private_key=%s\n", privHex)
	fmt.Fprintf(&sb, "fwmark=%d\n", wgFwMark)
	sb.WriteString("replace_peers=true\n")
	fmt.Fprintf(&sb, "public_key=%s\n", pubHex)
	if c.PresharedKey != "" {
		if pskHex, err := wgKeyToHex(c.PresharedKey); err == nil {
			fmt.Fprintf(&sb, "preshared_key=%s\n", pskHex)
		}
	}
	fmt.Fprintf(&sb, "endpoint=%s\n", resolveEndpointIP(c.Endpoint))
	if c.PersistentKeepalive > 0 {
		fmt.Fprintf(&sb, "persistent_keepalive_interval=%d\n", c.PersistentKeepalive)
	}
	for _, cidr := range cidrs {
		fmt.Fprintf(&sb, "allowed_ip=%s\n", cidr)
	}
	return sb.String(), nil
}

// --- Rede, Rotas e Firewall (NX_WG_*) ---

func (w *WireGuard) cleanupNetRules() {
	if w.sh == nil {
		return
	}
	cmd := fmt.Sprintf(`export PATH=/sbin:/usr/sbin:/bin:/usr/bin
while ip rule del not fwmark %d table %d 2>/dev/null; do :; done
while ip -6 rule del not fwmark %d table %d 2>/dev/null; do :; done
while ip rule del lookup main pref 100 2>/dev/null; do :; done
while ip rule del table %d pref 190 2>/dev/null; do :; done
ip route flush table %d 2>/dev/null || true
ip -6 route flush table %d 2>/dev/null || true
if command -v iptables >/dev/null 2>&1; then
  while iptables -D INPUT -j NX_WG_IN 2>/dev/null; do :; done
  while iptables -D FORWARD -j NX_WG_FWD 2>/dev/null; do :; done
  while iptables -D FORWARD -j NX_WG_KS 2>/dev/null; do :; done
  while iptables -t nat -D POSTROUTING -j NX_WG_NAT 2>/dev/null; do :; done
  while iptables -t nat -D PREROUTING -j NX_WG_DNS 2>/dev/null; do :; done
  while iptables -t mangle -D FORWARD -j NX_WG_MANGLE 2>/dev/null; do :; done
  while iptables -t raw -D PREROUTING -j NX_WG_RAW 2>/dev/null; do :; done
  while iptables -t raw -D OUTPUT -j NX_WG_RAW 2>/dev/null; do :; done
  iptables -F NX_WG_IN 2>/dev/null || true; iptables -X NX_WG_IN 2>/dev/null || true
  iptables -F NX_WG_FWD 2>/dev/null || true; iptables -X NX_WG_FWD 2>/dev/null || true
  iptables -F NX_WG_KS 2>/dev/null || true; iptables -X NX_WG_KS 2>/dev/null || true
  iptables -t nat -F NX_WG_NAT 2>/dev/null || true; iptables -t nat -X NX_WG_NAT 2>/dev/null || true
  iptables -t nat -F NX_WG_DNS 2>/dev/null || true; iptables -t nat -X NX_WG_DNS 2>/dev/null || true
  iptables -t mangle -F NX_WG_MANGLE 2>/dev/null || true; iptables -t mangle -X NX_WG_MANGLE 2>/dev/null || true
  iptables -t raw -F NX_WG_RAW 2>/dev/null || true; iptables -t raw -X NX_WG_RAW 2>/dev/null || true
fi
if command -v ip6tables >/dev/null 2>&1; then
  while ip6tables -D INPUT -j NX_WG_IN6 2>/dev/null; do :; done
  while ip6tables -D INPUT -j NX_WG_V6DNS 2>/dev/null; do :; done
  while ip6tables -D FORWARD -j NX_WG_FWD6 2>/dev/null; do :; done
  while ip6tables -D FORWARD -j NX_WG_V6LEAK 2>/dev/null; do :; done
  while ip6tables -t mangle -D FORWARD -j NX_WG_MANGLE6 2>/dev/null; do :; done
  ip6tables -F NX_WG_IN6 2>/dev/null || true; ip6tables -X NX_WG_IN6 2>/dev/null || true
  ip6tables -F NX_WG_V6DNS 2>/dev/null || true; ip6tables -X NX_WG_V6DNS 2>/dev/null || true
  ip6tables -F NX_WG_FWD6 2>/dev/null || true; ip6tables -X NX_WG_FWD6 2>/dev/null || true
  ip6tables -F NX_WG_V6LEAK 2>/dev/null || true; ip6tables -X NX_WG_V6LEAK 2>/dev/null || true
  ip6tables -t mangle -F NX_WG_MANGLE6 2>/dev/null || true; ip6tables -t mangle -X NX_WG_MANGLE6 2>/dev/null || true
fi`, wgFwMark, wgRouteTable, wgFwMark, wgRouteTable, wgRouteTable, wgRouteTable, wgRouteTable)
	_, _ = w.sh.Run(cmd, 8*time.Second)
}

func (w *WireGuard) applyServerNetLocked(mtu int, wan WGWanInfo) error {
	if w.sh == nil {
		return nil
	}
	srv := w.cfg.Server
	subnet4 := ""
	if _, n4, err := net.ParseCIDR(srv.AddressV4); err == nil {
		subnet4 = n4.String()
	}
	addr6Cmd := ""
	if srv.AddressV6 != "" {
		addr6Cmd = fmt.Sprintf("ip -6 addr replace %s dev %s 2>/dev/null || true\n", shArg(srv.AddressV6), wgIfaceName)
	}
	natCmd := ""
	if subnet4 != "" {
		natCmd = fmt.Sprintf("iptables -t nat -A NX_WG_NAT -s %s ! -o %s -j MASQUERADE\n", shArg(subnet4), wgIfaceName)
	}
	cmd := fmt.Sprintf(`export PATH=/sbin:/usr/sbin:/bin:/usr/bin
echo 1 > /proc/sys/net/ipv4/ip_forward 2>/dev/null || true
[ "$(cat /proc/sys/net/ipv6/conf/all/forwarding 2>/dev/null)" = "1" ] || echo 1 > /proc/sys/net/ipv6/conf/all/forwarding 2>/dev/null || true
echo 8388608 > /proc/sys/net/core/rmem_max 2>/dev/null || true
echo 8388608 > /proc/sys/net/core/wmem_max 2>/dev/null || true
echo 1048576 > /proc/sys/net/core/rmem_default 2>/dev/null || true
echo 1048576 > /proc/sys/net/core/wmem_default 2>/dev/null || true
echo 65536 > /proc/sys/net/core/optmem_max 2>/dev/null || true
echo 4000 > /proc/sys/net/core/netdev_max_backlog 2>/dev/null || true
echo 600 > /proc/sys/net/core/netdev_budget 2>/dev/null || true
echo 4096 > /proc/sys/net/core/rps_sock_flow_entries 2>/dev/null || true
ip link set dev %s mtu %d txqueuelen 1000 up
echo e > /sys/class/net/%s/queues/rx-0/rps_cpus 2>/dev/null || true
echo 1024 > /sys/class/net/%s/queues/rx-0/rps_flow_cnt 2>/dev/null || true
for q in /sys/class/net/ccmni[0-3]/queues/rx-0; do [ -d "$q" ] && echo e > "$q/rps_cpus" 2>/dev/null && echo 1024 > "$q/rps_flow_cnt" 2>/dev/null || true; done
ip -4 addr replace %s dev %s
%sif command -v iptables >/dev/null 2>&1; then
  iptables -t raw -N NX_WG_RAW 2>/dev/null || iptables -t raw -F NX_WG_RAW 2>/dev/null || true
  iptables -t raw -A NX_WG_RAW -p udp --dport %d -j CT --notrack 2>/dev/null || true
  iptables -t raw -A NX_WG_RAW -p udp --sport %d -j CT --notrack 2>/dev/null || true
  iptables -t raw -C PREROUTING -j NX_WG_RAW 2>/dev/null || iptables -t raw -I PREROUTING 1 -j NX_WG_RAW 2>/dev/null || true
  iptables -t raw -C OUTPUT -j NX_WG_RAW 2>/dev/null || iptables -t raw -I OUTPUT 1 -j NX_WG_RAW 2>/dev/null || true
  iptables -N NX_WG_IN 2>/dev/null || iptables -F NX_WG_IN
  iptables -A NX_WG_IN -p udp --dport %d -j ACCEPT
  iptables -A NX_WG_IN -i %s -p icmp -j ACCEPT
  iptables -A NX_WG_IN -i %s -p udp --dport 53 -j ACCEPT
  iptables -A NX_WG_IN -i %s -p tcp --dport 53 -j ACCEPT
  iptables -C INPUT -j NX_WG_IN 2>/dev/null || iptables -I INPUT 2 -j NX_WG_IN
  iptables -N NX_WG_FWD 2>/dev/null || iptables -F NX_WG_FWD
  iptables -A NX_WG_FWD -i %s -j ACCEPT
  iptables -A NX_WG_FWD -o %s -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
  iptables -A NX_WG_FWD -i br0 -o %s -j ACCEPT
  iptables -C FORWARD -j NX_WG_FWD 2>/dev/null || iptables -I FORWARD 1 -j NX_WG_FWD
  iptables -t nat -N NX_WG_NAT 2>/dev/null || iptables -t nat -F NX_WG_NAT
  %siptables -t nat -C POSTROUTING -j NX_WG_NAT 2>/dev/null || iptables -t nat -I POSTROUTING 1 -j NX_WG_NAT
  iptables -t mangle -N NX_WG_MANGLE 2>/dev/null || iptables -t mangle -F NX_WG_MANGLE
  iptables -t mangle -A NX_WG_MANGLE -o %s -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
  iptables -t mangle -A NX_WG_MANGLE -i %s -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
  iptables -t mangle -C FORWARD -j NX_WG_MANGLE 2>/dev/null || iptables -t mangle -I FORWARD 1 -j NX_WG_MANGLE
fi
if command -v ip6tables >/dev/null 2>&1; then
  ip6tables -N NX_WG_IN6 2>/dev/null || ip6tables -F NX_WG_IN6
  ip6tables -A NX_WG_IN6 -p udp --dport %d -j ACCEPT
  ip6tables -A NX_WG_IN6 -i %s -p ipv6-icmp -j ACCEPT
  ip6tables -C INPUT -j NX_WG_IN6 2>/dev/null || ip6tables -I INPUT 2 -j NX_WG_IN6
  ip6tables -N NX_WG_FWD6 2>/dev/null || ip6tables -F NX_WG_FWD6
  ip6tables -A NX_WG_FWD6 -i %s -j ACCEPT
  ip6tables -A NX_WG_FWD6 -o %s -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
  ip6tables -C FORWARD -j NX_WG_FWD6 2>/dev/null || ip6tables -I FORWARD 1 -j NX_WG_FWD6
  ip6tables -t mangle -N NX_WG_MANGLE6 2>/dev/null || ip6tables -t mangle -F NX_WG_MANGLE6
  ip6tables -t mangle -A NX_WG_MANGLE6 -o %s -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
  ip6tables -t mangle -A NX_WG_MANGLE6 -i %s -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
  ip6tables -t mangle -C FORWARD -j NX_WG_MANGLE6 2>/dev/null || ip6tables -t mangle -I FORWARD 1 -j NX_WG_MANGLE6
fi`,
		wgIfaceName, mtu, wgIfaceName, wgIfaceName, shArg(srv.AddressV4), wgIfaceName, addr6Cmd,
		srv.ListenPort, srv.ListenPort,
		srv.ListenPort, wgIfaceName, wgIfaceName, wgIfaceName, wgIfaceName, wgIfaceName, wgIfaceName, natCmd, wgIfaceName, wgIfaceName,
		srv.ListenPort, wgIfaceName, wgIfaceName, wgIfaceName, wgIfaceName, wgIfaceName)
	if out, err := w.sh.Run(cmd, 10*time.Second); err != nil {
		return fmt.Errorf("falha ao configurar rede/firewall wg0 servidor: %w (%s)", err, strings.TrimSpace(out))
	}
	return nil
}

func (w *WireGuard) applyClientNetLocked(mtu int, wan WGWanInfo) error {
	if w.sh == nil {
		return nil
	}
	c := w.cfg.Client
	cidrs, err := validateCIDRList(c.AllowedIPs)
	if err != nil {
		return err
	}
	var sb strings.Builder
	sb.WriteString("export PATH=/sbin:/usr/sbin:/bin:/usr/bin\n")
	sb.WriteString("echo 1 > /proc/sys/net/ipv4/ip_forward 2>/dev/null || true\n")
	sb.WriteString("echo 8388608 > /proc/sys/net/core/rmem_max 2>/dev/null || true\n")
	sb.WriteString("echo 8388608 > /proc/sys/net/core/wmem_max 2>/dev/null || true\n")
	sb.WriteString("echo 1048576 > /proc/sys/net/core/rmem_default 2>/dev/null || true\n")
	sb.WriteString("echo 1048576 > /proc/sys/net/core/wmem_default 2>/dev/null || true\n")
	sb.WriteString("echo 65536 > /proc/sys/net/core/optmem_max 2>/dev/null || true\n")
	sb.WriteString("echo 4000 > /proc/sys/net/core/netdev_max_backlog 2>/dev/null || true\n")
	sb.WriteString("echo 600 > /proc/sys/net/core/netdev_budget 2>/dev/null || true\n")
	sb.WriteString("echo 4096 > /proc/sys/net/core/rps_sock_flow_entries 2>/dev/null || true\n")
	fmt.Fprintf(&sb, "ip link set dev %s mtu %d txqueuelen 1000 up\n", wgIfaceName, mtu)
	fmt.Fprintf(&sb, "echo e > /sys/class/net/%s/queues/rx-0/rps_cpus 2>/dev/null || true\n", wgIfaceName)
	fmt.Fprintf(&sb, "echo 1024 > /sys/class/net/%s/queues/rx-0/rps_flow_cnt 2>/dev/null || true\n", wgIfaceName)
	sb.WriteString("for q in /sys/class/net/ccmni[0-3]/queues/rx-0; do [ -d \"$q\" ] && echo e > \"$q/rps_cpus\" 2>/dev/null && echo 1024 > \"$q/rps_flow_cnt\" 2>/dev/null || true; done\n")
	if c.AddressV4 != "" {
		fmt.Fprintf(&sb, "ip -4 addr replace %s dev %s\n", shArg(c.AddressV4), wgIfaceName)
	}
	if c.AddressV6 != "" {
		fmt.Fprintf(&sb, "ip -6 addr replace %s dev %s 2>/dev/null || true\n", shArg(c.AddressV6), wgIfaceName)
	}

	hasFullV4 := false
	hasFullV6 := false
	for _, cidr := range cidrs {
		switch cidr {
		case "0.0.0.0/0":
			hasFullV4 = true
		case "::/0":
			hasFullV6 = true
		default:
			if strings.Contains(cidr, ":") {
				fmt.Fprintf(&sb, "ip -6 route replace %s dev %s 2>/dev/null || true\n", shArg(cidr), wgIfaceName)
			} else {
				fmt.Fprintf(&sb, "ip -4 route replace %s dev %s 2>/dev/null || true\n", shArg(cidr), wgIfaceName)
			}
		}
	}
	if hasFullV4 {
		// Policy routing: mantem LAN (main pref 100), sonda de origem wg0 (pref 190) e pacotes UDP do proprio WireGuard (fwmark) fora do tunel.
		fmt.Fprintf(&sb, "ip route replace default dev %s table %d\n", wgIfaceName, wgRouteTable)
		if wan.LanCIDR != "" {
			fmt.Fprintf(&sb, "ip rule add to %s lookup main pref 100 2>/dev/null || true\n", shArg(wan.LanCIDR))
		}
		if ip4, _, err := net.ParseCIDR(c.AddressV4); err == nil && ip4.To4() != nil {
			fmt.Fprintf(&sb, "ip rule add from %s/32 table %d pref 190 2>/dev/null || true\n", shArg(ip4.To4().String()), wgRouteTable)
		}
		if !clientEffectiveRequireTunnelInternet(c) {
			fmt.Fprintf(&sb, "ip rule add not fwmark %d table %d pref 200 2>/dev/null || true\n", wgFwMark, wgRouteTable)
		}
	}
	if hasFullV6 && c.AddressV6 != "" {
		fmt.Fprintf(&sb, "ip -6 route replace default dev %s table %d 2>/dev/null || true\n", wgIfaceName, wgRouteTable)
		if !clientEffectiveRequireTunnelInternet(c) {
			fmt.Fprintf(&sb, "ip -6 rule add not fwmark %d table %d pref 200 2>/dev/null || true\n", wgFwMark, wgRouteTable)
		}
	}

	fmt.Fprintf(&sb, `if command -v iptables >/dev/null 2>&1; then
  iptables -N NX_WG_FWD 2>/dev/null || iptables -F NX_WG_FWD
  iptables -A NX_WG_FWD -i br0 -o %s -j ACCEPT
  iptables -A NX_WG_FWD -i %s -o br0 -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
  iptables -C FORWARD -j NX_WG_FWD 2>/dev/null || iptables -I FORWARD 1 -j NX_WG_FWD
  iptables -t nat -N NX_WG_NAT 2>/dev/null || iptables -t nat -F NX_WG_NAT
  iptables -t nat -A NX_WG_NAT -o %s -j MASQUERADE
  iptables -t nat -C POSTROUTING -j NX_WG_NAT 2>/dev/null || iptables -t nat -I POSTROUTING 1 -j NX_WG_NAT
  iptables -t mangle -N NX_WG_MANGLE 2>/dev/null || iptables -t mangle -F NX_WG_MANGLE
  iptables -t mangle -A NX_WG_MANGLE -o %s -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
  iptables -t mangle -A NX_WG_MANGLE -i %s -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
  iptables -t mangle -C FORWARD -j NX_WG_MANGLE 2>/dev/null || iptables -t mangle -I FORWARD 1 -j NX_WG_MANGLE
fi
`, wgIfaceName, wgIfaceName, wgIfaceName, wgIfaceName, wgIfaceName)

	// Quando health-check esta ativo, DNS/V6LEAK/pref 200 so entram quando o tunel confirmar internet.
	if !clientEffectiveRequireTunnelInternet(c) {
		appendClientRoutingExtras(&sb, c, hasFullV4, hasFullV6)
	}

	if out, err := w.sh.Run(sb.String(), 10*time.Second); err != nil {
		return fmt.Errorf("falha ao configurar rede/firewall wg0 cliente: %w (%s)", err, strings.TrimSpace(out))
	}
	return nil
}

func appendClientRoutingExtras(sb *strings.Builder, c WGClientConfig, hasFullV4, hasFullV6 bool) {
	// Anti-DNS Leak: redireciona consultas DNS da LAN (porta 53) para o DNS IPv4 definido no .conf via wg0.
	if hasFullV4 && clientEffectiveForceTunnelDNS(c) {
		if dns4 := firstIPv4FromList(c.DNS); dns4 != "" {
			fmt.Fprintf(sb, `if command -v iptables >/dev/null 2>&1; then
  iptables -t nat -N NX_WG_DNS 2>/dev/null || iptables -t nat -F NX_WG_DNS
  iptables -t nat -A NX_WG_DNS -i br0 -p udp --dport 53 -j DNAT --to-destination %s:53
  iptables -t nat -A NX_WG_DNS -i br0 -p tcp --dport 53 -j DNAT --to-destination %s:53
  iptables -t nat -C PREROUTING -j NX_WG_DNS 2>/dev/null || iptables -t nat -I PREROUTING 1 -j NX_WG_DNS
fi
`, dns4, dns4)
		}
	}

	// Kill-Switch IPv4 opcional: bloqueia qualquer trafego IPv4 da LAN tentando sair fora de wg0 (mantendo acesso LAN ao painel).
	if hasFullV4 && c.KillSwitch {
		fmt.Fprintf(sb, `if command -v iptables >/dev/null 2>&1; then
  iptables -N NX_WG_KS 2>/dev/null || iptables -F NX_WG_KS
  iptables -A NX_WG_KS -i br0 -o %s -j ACCEPT
  iptables -A NX_WG_KS -i br0 -o br0 -j ACCEPT
  iptables -A NX_WG_KS -i br0 ! -o %s -j REJECT --reject-with icmp-admin-prohibited 2>/dev/null || iptables -A NX_WG_KS -i br0 ! -o %s -j DROP
  iptables -C FORWARD -j NX_WG_KS 2>/dev/null || iptables -I FORWARD 2 -j NX_WG_KS
fi
`, wgIfaceName, wgIfaceName, wgIfaceName)
	}

	// Anti-IPv6 Leak: quando o perfil Cliente e IPv4-only, rejeita encaminhamento IPv6 da LAN para a WAN
	// (Happy Eyeballs cai instantaneamente para IPv4 no tunel) sem mexer no modem/APN e sem bloquear o endpoint UDP do proprio wg0.
	hasTunnelV6 := hasFullV6 && c.AddressV6 != ""
	if hasFullV4 && !hasTunnelV6 && clientEffectiveBlockIPv6Leak(c) {
		fmt.Fprintf(sb, `if command -v ip6tables >/dev/null 2>&1; then
  insmod /lib/modules/kmdir/kernel/net/ipv6/netfilter/ip6t_REJECT.ko 2>/dev/null || true
  ip6tables -N NX_WG_V6LEAK 2>/dev/null || ip6tables -F NX_WG_V6LEAK
  ip6tables -A NX_WG_V6LEAK -i br0 -o br0 -j ACCEPT
  ip6tables -A NX_WG_V6LEAK -i br0 -d fe80::/10 -j ACCEPT
  ip6tables -A NX_WG_V6LEAK -i br0 -d ff00::/8 -j ACCEPT
  ip6tables -A NX_WG_V6LEAK -i br0 ! -o %s -j REJECT --reject-with icmp6-adm-prohibited 2>/dev/null || ip6tables -A NX_WG_V6LEAK -i br0 ! -o %s -j DROP
  ip6tables -C FORWARD -j NX_WG_V6LEAK 2>/dev/null || ip6tables -I FORWARD 1 -j NX_WG_V6LEAK
  ip6tables -N NX_WG_V6DNS 2>/dev/null || ip6tables -F NX_WG_V6DNS
  ip6tables -A NX_WG_V6DNS -i br0 -p udp --dport 53 -j REJECT --reject-with icmp6-adm-prohibited 2>/dev/null || ip6tables -A NX_WG_V6DNS -i br0 -p udp --dport 53 -j DROP
  ip6tables -A NX_WG_V6DNS -i br0 -p tcp --dport 53 -j REJECT --reject-with icmp6-adm-prohibited 2>/dev/null || ip6tables -A NX_WG_V6DNS -i br0 -p tcp --dport 53 -j DROP
  ip6tables -C INPUT -j NX_WG_V6DNS 2>/dev/null || ip6tables -I INPUT 2 -j NX_WG_V6DNS
fi
`, wgIfaceName, wgIfaceName)
	}
}

func (w *WireGuard) setClientTunnelRouting(c WGClientConfig, enable bool) error {
	if w.sh == nil {
		return nil
	}
	hasFullV4 := clientHasFullV4(c)
	hasFullV6 := clientHasTunnelV6(c) && strings.Contains(c.AllowedIPs, "::/0")
	var sb strings.Builder
	sb.WriteString("export PATH=/sbin:/usr/sbin:/bin:/usr/bin\n")
	if enable {
		if hasFullV4 {
			fmt.Fprintf(&sb, "ip rule del not fwmark %d table %d 2>/dev/null || true\n", wgFwMark, wgRouteTable)
			fmt.Fprintf(&sb, "ip rule add not fwmark %d table %d pref 200 2>/dev/null || true\n", wgFwMark, wgRouteTable)
		}
		if hasFullV6 {
			fmt.Fprintf(&sb, "ip -6 rule del not fwmark %d table %d 2>/dev/null || true\n", wgFwMark, wgRouteTable)
			fmt.Fprintf(&sb, "ip -6 rule add not fwmark %d table %d pref 200 2>/dev/null || true\n", wgFwMark, wgRouteTable)
		}
		appendClientRoutingExtras(&sb, c, hasFullV4, hasFullV6)
	} else {
		fmt.Fprintf(&sb, `while ip rule del not fwmark %d table %d 2>/dev/null; do :; done
while ip -6 rule del not fwmark %d table %d 2>/dev/null; do :; done
if command -v iptables >/dev/null 2>&1; then
  while iptables -t nat -D PREROUTING -j NX_WG_DNS 2>/dev/null; do :; done
  iptables -t nat -F NX_WG_DNS 2>/dev/null || true
fi
if command -v ip6tables >/dev/null 2>&1; then
  while ip6tables -D INPUT -j NX_WG_V6DNS 2>/dev/null; do :; done
  while ip6tables -D FORWARD -j NX_WG_V6LEAK 2>/dev/null; do :; done
  ip6tables -F NX_WG_V6DNS 2>/dev/null || true
  ip6tables -F NX_WG_V6LEAK 2>/dev/null || true
fi
`, wgFwMark, wgRouteTable, wgFwMark, wgRouteTable)
	}
	_, err := w.sh.Run(sb.String(), 6*time.Second)
	return err
}

func defaultTunnelProbe(localIPv4, dnsCSV string) bool {
	ip := net.ParseIP(strings.TrimSpace(localIPv4))
	if ip == nil || ip.To4() == nil {
		return false
	}
	targets := []string{}
	if d := firstIPv4FromList(dnsCSV); d != "" {
		targets = append(targets, net.JoinHostPort(d, "53"))
	}
	targets = append(targets, "1.1.1.1:443", "8.8.8.8:53")
	dialer := &net.Dialer{
		Timeout:   2500 * time.Millisecond,
		LocalAddr: &net.TCPAddr{IP: ip.To4()},
	}
	for _, tgt := range targets {
		conn, err := dialer.Dial("tcp4", tgt)
		if err == nil {
			_ = conn.Close()
			return true
		}
	}
	return false
}

func (w *WireGuard) stopHealthMonitorLocked() {
	if w.healthStop != nil {
		close(w.healthStop)
		w.healthStop = nil
	}
	w.tunnelHealth = "disabled"
	w.tunnelRoutingActive = false
	w.tunnelHealthFails = 0
}

func (w *WireGuard) startHealthMonitorLocked(c WGClientConfig) {
	w.stopHealthMonitorLocked()
	if !clientEffectiveRequireTunnelInternet(c) {
		w.tunnelHealth = "disabled"
		w.tunnelRoutingActive = true
		return
	}
	localIP := ""
	if ip, _, err := net.ParseCIDR(c.AddressV4); err == nil && ip.To4() != nil {
		localIP = ip.To4().String()
	}
	stop := make(chan struct{})
	w.healthStop = stop
	w.tunnelHealth = "probing"
	w.tunnelRoutingActive = false
	w.tunnelHealthFails = 0
	interval := w.healthInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	initialDelay := w.healthInitialDelay
	if initialDelay <= 0 {
		initialDelay = 1500 * time.Millisecond
	}
	probe := w.probeFn
	if probe == nil {
		probe = defaultTunnelProbe
	}
	profileID := c.ID

	go func() {
		timer := time.NewTimer(initialDelay)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-timer.C:
			}
			ok := probe(localIP, c.DNS)
			w.mu.Lock()
			if w.healthStop != stop || !w.active || w.activeMode != "client" || w.cfg.ActiveClientID != profileID {
				w.mu.Unlock()
				return
			}
			if ok {
				wasActive := w.tunnelRoutingActive
				w.tunnelHealthFails = 0
				w.tunnelLastOkAt = unixNow(time.Now())
				w.tunnelHealth = "ok"
				w.tunnelRoutingActive = true
				cfgCopy := w.cfg.Client
				w.mu.Unlock()
				if !wasActive {
					if err := w.setClientTunnelRouting(cfgCopy, true); err != nil {
						log.Printf("wireguard health-check: erro ao ativar rota do tunel: %v", err)
					} else {
						log.Printf("wireguard health-check: internet detectada no tunel — roteamento LAN ativado")
					}
				}
			} else {
				w.tunnelHealthFails++
				fails := w.tunnelHealthFails
				wasActive := w.tunnelRoutingActive
				cfgCopy := w.cfg.Client
				if wasActive && fails >= 3 {
					w.tunnelRoutingActive = false
					w.tunnelHealth = "fallback"
					w.mu.Unlock()
					if err := w.setClientTunnelRouting(cfgCopy, false); err != nil {
						log.Printf("wireguard health-check: erro ao fazer fallback para WAN: %v", err)
					} else {
						log.Printf("wireguard health-check: 3 falhas seguidas no tunel — fallback automatico para WAN")
					}
				} else {
					if !wasActive && w.tunnelHealth != "fallback" {
						w.tunnelHealth = "probing"
					}
					w.mu.Unlock()
				}
			}
			timer.Reset(interval)
		}
	}()
}

func (w *WireGuard) syncPanelAccessLocked() {
	serverAllows := w.active && w.activeMode == "server" && w.cfg.Server.AllowPanelAccess
	var allowedV4, allowedV6 []string
	if serverAllows {
		for _, p := range w.cfg.Server.Peers {
			if !p.Enabled || !peerPanelPermission(p, w.cfg.Server) {
				continue
			}
			if p.AddressV4 != "" {
				allowedV4 = append(allowedV4, p.AddressV4)
			}
			if p.AddressV6 != "" {
				allowedV6 = append(allowedV6, p.AddressV6)
			}
		}
	}
	allow := serverAllows && (len(allowedV4) > 0 || len(allowedV6) > 0)
	wgIP := ""
	lanIP := ""
	if allow {
		if ip, _, err := net.ParseCIDR(w.cfg.Server.AddressV4); err == nil && ip.To4() != nil {
			wgIP = ip.To4().String()
		}
		lanIP = detectLanIPv4()
	}
	if w.fwPort > 0 && isLinuxHost() {
		syncWireGuardPanelRule(w.sh, w.fwPort, allow, wgIP, lanIP, allowedV4, allowedV6)
	}
	if w.panelHook != nil {
		w.panelHook(wgIP, allow)
	}
}

// --- Ciclo de Vida (Start / Stop / Reapply) ---

func (w *WireGuard) stopLocked() {
	w.stopHealthMonitorLocked()
	if w.active {
		_ = w.eng.Stop()
	}
	w.active = false
	w.activeMode = ""
	w.activeMTU = 0
	w.startedAt = 0
	w.cleanupNetRules()
	w.syncPanelAccessLocked()
}

func (w *WireGuard) tuneKernelNetLocked() {
	if w.sh == nil {
		return
	}
	// Aplica buffers de socket ANTES de w.eng.Start() para que os sockets UDP
	// abertos pelo wireguard-go ja herdem rmem/wmem/optmem ampliados (7 MiB alvo).
	_, _ = w.sh.Run(`echo 8388608 > /proc/sys/net/core/rmem_max 2>/dev/null || true
echo 8388608 > /proc/sys/net/core/wmem_max 2>/dev/null || true
echo 1048576 > /proc/sys/net/core/rmem_default 2>/dev/null || true
echo 1048576 > /proc/sys/net/core/wmem_default 2>/dev/null || true
echo 65536 > /proc/sys/net/core/optmem_max 2>/dev/null || true
echo 4000 > /proc/sys/net/core/netdev_max_backlog 2>/dev/null || true
echo 600 > /proc/sys/net/core/netdev_budget 2>/dev/null || true
echo 4096 > /proc/sys/net/core/rps_sock_flow_entries 2>/dev/null || true`, 5*time.Second)
}

func (w *WireGuard) startServerLocked() error {
	ok, reason := w.eng.Available()
	if !ok {
		return fmt.Errorf("motor WireGuard indisponível: %s", reason)
	}
	uapi, err := w.buildServerUAPILocked()
	if err != nil {
		return err
	}
	wan := w.detectWAN()
	mtu := w.effectiveMTU(w.cfg.Server.MTU, wan)
	w.stopLocked()
	w.tuneKernelNetLocked()
	if err := w.eng.Start(wgIfaceName, mtu, uapi); err != nil {
		w.lastErr = err.Error()
		return err
	}
	if err := w.applyServerNetLocked(mtu, wan); err != nil {
		_ = w.eng.Stop()
		w.cleanupNetRules()
		w.lastErr = err.Error()
		return err
	}
	w.active = true
	w.activeMode = "server"
	w.activeMTU = mtu
	w.startedAt = unixNow(time.Now())
	w.lastErr = ""
	w.syncPanelAccessLocked()
	log.Printf("wireguard: servidor ativo em %s (UDP :%d, MTU %d, peers=%d)", wgIfaceName, w.cfg.Server.ListenPort, mtu, len(w.cfg.Server.Peers))
	return nil
}

func (w *WireGuard) startClientLocked() error {
	ok, reason := w.eng.Available()
	if !ok {
		return fmt.Errorf("motor WireGuard indisponível: %s", reason)
	}
	if w.cfg.Client.PrivateKey == "" || w.cfg.Client.PeerPublicKey == "" || w.cfg.Client.Endpoint == "" {
		return bad("Configure/importe um perfil WireGuard cliente válido antes de conectar.")
	}
	uapi, err := w.buildClientUAPILocked()
	if err != nil {
		return err
	}
	wan := w.detectWAN()
	if err := checkLanConflictV4(w.cfg.Client.AddressV4, wan.LanCIDR); err != nil {
		return err
	}
	mtu := w.effectiveMTU(w.cfg.Client.MTU, wan)
	w.stopLocked()
	w.tuneKernelNetLocked()
	if err := w.eng.Start(wgIfaceName, mtu, uapi); err != nil {
		w.lastErr = err.Error()
		return err
	}
	if err := w.applyClientNetLocked(mtu, wan); err != nil {
		_ = w.eng.Stop()
		w.cleanupNetRules()
		w.lastErr = err.Error()
		return err
	}
	w.active = true
	w.activeMode = "client"
	w.activeMTU = mtu
	w.startedAt = unixNow(time.Now())
	w.lastErr = ""
	w.syncPanelAccessLocked()
	w.startHealthMonitorLocked(w.cfg.Client)
	log.Printf("wireguard: cliente ativo em %s (endpoint=%s, MTU %d, health_check=%v)", wgIfaceName, w.cfg.Client.Endpoint, mtu, clientEffectiveRequireTunnelInternet(w.cfg.Client))
	return nil
}

func (w *WireGuard) ApplyBoot() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.cfg.BootReapply {
		return nil
	}
	return w.restoreActiveLocked()
}

// RestoreActive restaura wg0 em reinicios do proprio processo nx-router (ex.: atualizacao)
// sem exigir reboot do kernel ou boot_reapply ativo.
func (w *WireGuard) RestoreActive() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.restoreActiveLocked()
}

func (w *WireGuard) restoreActiveLocked() error {
	switch w.cfg.Mode {
	case "server":
		if w.cfg.Server.Enabled {
			return w.startServerLocked()
		}
	case "client":
		if w.cfg.Client.Enabled {
			return w.startClientLocked()
		}
	}
	return nil
}

func (w *WireGuard) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopLocked()
}

func (w *WireGuard) BootEnabled() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg.BootReapply && w.cfg.Mode != "off"
}

func (w *WireGuard) BootSummary() (bool, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.cfg.BootReapply || w.cfg.Mode == "off" {
		return false, ""
	}
	if w.cfg.Mode == "server" {
		return true, fmt.Sprintf("Servidor UDP :%d (%d peer(s))", w.cfg.Server.ListenPort, len(w.cfg.Server.Peers))
	}
	return true, fmt.Sprintf("Cliente (%s)", or(w.cfg.Client.Endpoint, "configurado"))
}

// ContainsIP informa se um IP remoto pertence a sub-rede wg0 ativa (usado pelo Speedtest).
func (w *WireGuard) ContainsIP(ipStr string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.active {
		return false
	}
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	for _, cidr := range []string{w.cfg.Server.AddressV4, w.cfg.Server.AddressV6, w.cfg.Client.AddressV4, w.cfg.Client.AddressV6} {
		if cidr == "" {
			continue
		}
		if _, n, err := net.ParseCIDR(cidr); err == nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// --- API Publica (Handlers) ---

func (w *WireGuard) Summary() M {
	w.mu.Lock()
	defer w.mu.Unlock()
	return M{
		"active":             w.active,
		"mode":               w.cfg.Mode,
		"active_mode":        w.activeMode,
		"engine":             w.eng.Name(),
		"iface":              w.activeIface,
		"mtu":                w.activeMTU,
		"listen_port":        w.cfg.Server.ListenPort,
		"allow_panel_access": w.cfg.Server.AllowPanelAccess,
		"boot_reapply":       w.cfg.BootReapply,
		"peer_count":         len(w.cfg.Server.Peers),
		"error":              w.lastErr,
	}
}

func (w *WireGuard) Status() M {
	w.mu.Lock()
	cfg := w.cfg
	active := w.active
	activeMode := w.activeMode
	activeMTU := w.activeMTU
	startedAt := w.startedAt
	lastErr := w.lastErr
	tunnelHealth := or(w.tunnelHealth, "disabled")
	tunnelRoutingActive := w.tunnelRoutingActive
	tunnelHealthFails := w.tunnelHealthFails
	tunnelLastOkAt := w.tunnelLastOkAt
	engName := w.eng.Name()
	engOK, engReason := w.eng.Available()
	var rt map[string]wgPeerRuntime
	if active {
		rt, _ = w.eng.Stats()
	}
	w.mu.Unlock()

	wan := w.detectWAN()
	ddnsDom := w.currentDDNSDomain()
	ddnsSum := w.currentDDNSSummary()
	effEndpoint, effSource := effectiveServerEndpoint(cfg.Server, wan, ddnsDom)
	if rt == nil {
		rt = map[string]wgPeerRuntime{}
	}

	peersOut := make([]M, 0, len(cfg.Server.Peers))
	var totalRx, totalTx int64
	activePeers := 0
	outdatedPeers := 0
	nowSec := time.Now().Unix()
	for _, p := range cfg.Server.Peers {
		pubHex, _ := wgKeyToHex(p.PublicKey)
		st := rt[pubHex]
		totalRx += st.RxBytes
		totalTx += st.TxBytes
		online := st.LastHandshakeSec > 0 && (nowSec-st.LastHandshakeSec) <= 180
		if online {
			activePeers++
		}
		epOutdated := false
		if effSource == "ddns" || effSource == "manual" {
			if p.ExportedEndpoint == "" || p.ExportedEndpoint != effEndpoint {
				epOutdated = true
				outdatedPeers++
			}
		} else if p.ExportedEndpoint != "" && p.ExportedEndpoint != effEndpoint {
			epOutdated = true
			outdatedPeers++
		}
		peersOut = append(peersOut, M{
			"id":                 p.ID,
			"name":               p.Name,
			"enabled":            p.Enabled,
			"access_mode":        p.AccessMode,
			"allow_panel_access": peerPanelPermission(p, cfg.Server),
			"address_v4":         p.AddressV4,
			"address_v6":         p.AddressV6,
			"public_key":         p.PublicKey,
			"has_preshared_key":  p.PresharedKey != "",
			"privkey_wiped":      p.PrivKeyWiped || p.PrivateKey == "",
			"exported_endpoint":  p.ExportedEndpoint,
			"endpoint_outdated":  epOutdated,
			"created_at":         p.CreatedAt,
			"rx_bytes":           st.RxBytes,
			"tx_bytes":           st.TxBytes,
			"last_handshake_sec": st.LastHandshakeSec,
			"endpoint":           st.Endpoint,
			"online":             online,
		})
	}

	var cliRt wgPeerRuntime
	if cfg.Client.PeerPublicKey != "" {
		if pubHex, err := wgKeyToHex(cfg.Client.PeerPublicKey); err == nil {
			cliRt = rt[pubHex]
		}
	}
	cliOnline := active && activeMode == "client" && cliRt.LastHandshakeSec > 0 && (nowSec-cliRt.LastHandshakeSec) <= 180
	if activeMode == "client" {
		totalRx, totalTx = cliRt.RxBytes, cliRt.TxBytes
	}

	cliProfilesOut := make([]M, 0, len(cfg.ClientProfiles))
	for _, cp := range cfg.ClientProfiles {
		isActiveProf := active && activeMode == "client" && cfg.ActiveClientID == cp.ID
		var prt wgPeerRuntime
		if isActiveProf && cp.PeerPublicKey != "" {
			if pubHex, err := wgKeyToHex(cp.PeerPublicKey); err == nil {
				prt = rt[pubHex]
			}
		}
		pOnline := isActiveProf && prt.LastHandshakeSec > 0 && (nowSec-prt.LastHandshakeSec) <= 180
		cliProfilesOut = append(cliProfilesOut, M{
			"id":                   cp.ID,
			"name":                 or(cp.Name, cp.Endpoint),
			"active":               isActiveProf,
			"selected":             cfg.ActiveClientID == cp.ID,
			"online":               pOnline,
			"public_key":           cp.PublicKey,
			"address_v4":           cp.AddressV4,
			"address_v6":           cp.AddressV6,
			"dns":                  cp.DNS,
			"mtu":                  cp.MTU,
			"peer_public_key":      cp.PeerPublicKey,
			"has_preshared_key":    cp.PresharedKey != "",
			"endpoint":             cp.Endpoint,
			"allowed_ips":          cp.AllowedIPs,
			"persistent_keepalive": cp.PersistentKeepalive,
			"route_lan":            cp.RouteLAN,
			"ipv4_only":            clientIsIPv4Only(cp),
			"block_ipv6_leak":         clientEffectiveBlockIPv6Leak(cp),
			"force_tunnel_dns":        clientEffectiveForceTunnelDNS(cp),
			"kill_switch":             cp.KillSwitch,
			"require_tunnel_internet": clientEffectiveRequireTunnelInternet(cp),
			"rx_bytes":                prt.RxBytes,
			"tx_bytes":             prt.TxBytes,
			"last_handshake_sec":   prt.LastHandshakeSec,
			"created_at":           cp.CreatedAt,
		})
	}

	return M{
		"active":                  active,
		"mode":                    cfg.Mode,
		"active_mode":             activeMode,
		"engine":                  engName,
		"engine_available":        engOK,
		"engine_reason":           engReason,
		"iface":                   wgIfaceName,
		"mtu":                     activeMTU,
		"started_at":              startedAt,
		"boot_reapply":            cfg.BootReapply,
		"error":                   lastErr,
		"wan":                     wan,
		"ddns":                    ddnsSum,
		"effective_endpoint":      effEndpoint,
		"endpoint_source":         effSource,
		"peers_outdated_endpoint": outdatedPeers,
		"total_rx_bytes":          totalRx,
		"total_tx_bytes":          totalTx,
		"active_peers":            activePeers,
		"active_client_id":        cfg.ActiveClientID,
		"client_profiles":         cliProfilesOut,
		"server": M{
			"enabled":            cfg.Server.Enabled,
			"listen_port":        cfg.Server.ListenPort,
			"address_v4":         cfg.Server.AddressV4,
			"address_v6":         cfg.Server.AddressV6,
			"dns":                cfg.Server.DNS,
			"mtu":                cfg.Server.MTU,
			"endpoint":           cfg.Server.Endpoint,
			"allow_panel_access": cfg.Server.AllowPanelAccess,
			"public_key":         cfg.Server.PublicKey,
			"has_keypair":        cfg.Server.PrivateKey != "",
			"peers":              peersOut,
		},
		"client": M{
			"id":                   cfg.Client.ID,
			"configured":           cfg.Client.PrivateKey != "" && cfg.Client.PeerPublicKey != "",
			"enabled":              cfg.Client.Enabled,
			"name":                 cfg.Client.Name,
			"public_key":           cfg.Client.PublicKey,
			"address_v4":           cfg.Client.AddressV4,
			"address_v6":           cfg.Client.AddressV6,
			"dns":                  cfg.Client.DNS,
			"mtu":                  cfg.Client.MTU,
			"peer_public_key":      cfg.Client.PeerPublicKey,
			"has_preshared_key":    cfg.Client.PresharedKey != "",
			"endpoint":             cfg.Client.Endpoint,
			"allowed_ips":          cfg.Client.AllowedIPs,
			"persistent_keepalive": cfg.Client.PersistentKeepalive,
			"route_lan":            cfg.Client.RouteLAN,
			"ipv4_only":            clientIsIPv4Only(cfg.Client),
			"block_ipv6_leak":         clientEffectiveBlockIPv6Leak(cfg.Client),
			"force_tunnel_dns":        clientEffectiveForceTunnelDNS(cfg.Client),
			"kill_switch":             cfg.Client.KillSwitch,
			"require_tunnel_internet": clientEffectiveRequireTunnelInternet(cfg.Client),
			"tunnel_health":           tunnelHealth,
			"tunnel_routing_active":   active && activeMode == "client" && (tunnelRoutingActive || !clientEffectiveRequireTunnelInternet(cfg.Client)),
			"tunnel_health_failures":  tunnelHealthFails,
			"tunnel_last_ok_at":       tunnelLastOkAt,
			"v6_leak_blocked":         active && activeMode == "client" && (tunnelRoutingActive || !clientEffectiveRequireTunnelInternet(cfg.Client)) && clientHasFullV4(cfg.Client) && !clientHasTunnelV6(cfg.Client) && clientEffectiveBlockIPv6Leak(cfg.Client),
			"dns_forced":              active && activeMode == "client" && (tunnelRoutingActive || !clientEffectiveRequireTunnelInternet(cfg.Client)) && clientHasFullV4(cfg.Client) && clientEffectiveForceTunnelDNS(cfg.Client) && firstIPv4FromList(cfg.Client.DNS) != "",
			"rx_bytes":             cliRt.RxBytes,
			"tx_bytes":             cliRt.TxBytes,
			"last_handshake_sec":   cliRt.LastHandshakeSec,
			"online":               cliOnline,
		},
	}
}

type wgServerConfigReq struct {
	Enabled          *bool   `json:"enabled"`
	ListenPort       *int    `json:"listen_port"`
	AddressV4        *string `json:"address_v4"`
	AddressV6        *string `json:"address_v6"`
	DNS              *string `json:"dns"`
	MTU              *int    `json:"mtu"`
	Endpoint         *string `json:"endpoint"`
	AllowPanelAccess *bool   `json:"allow_panel_access"`
	RegenerateKeys   bool    `json:"regenerate_keys"`
}

func (w *WireGuard) UpdateServerConfig(q wgServerConfigReq) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.cfg.Server
	if q.ListenPort != nil {
		if *q.ListenPort < 1 || *q.ListenPort > 65535 {
			return nil, bad("Porta UDP inválida (1–65535).")
		}
		s.ListenPort = *q.ListenPort
	}
	if q.AddressV4 != nil {
		v := strings.TrimSpace(*q.AddressV4)
		ip, n, err := net.ParseCIDR(v)
		if err != nil || ip.To4() == nil {
			return nil, bad("Sub-rede IPv4 do servidor inválida (ex.: 10.66.66.1/24).")
		}
		ones, _ := n.Mask.Size()
		if ones < 16 || ones > 30 {
			return nil, bad("Máscara IPv4 do servidor deve ficar entre /16 e /30.")
		}
		candV4 := fmt.Sprintf("%s/%d", ip.To4().String(), ones)
		if err := checkLanConflictV4(candV4, w.detectWAN().LanCIDR); err != nil {
			return nil, err
		}
		s.AddressV4 = candV4
	}
	if q.AddressV6 != nil {
		v := strings.TrimSpace(*q.AddressV6)
		if v == "" {
			s.AddressV6 = ""
		} else {
			ip, n, err := net.ParseCIDR(v)
			if err != nil || ip.To4() != nil {
				return nil, bad("Sub-rede IPv6 do servidor inválida (ex.: fd42:62:62::1/64).")
			}
			ones, _ := n.Mask.Size()
			s.AddressV6 = fmt.Sprintf("%s/%d", ip.String(), ones)
		}
	}
	if q.DNS != nil {
		s.DNS = strings.TrimSpace(*q.DNS)
	}
	if q.MTU != nil {
		if *q.MTU != 0 && (*q.MTU < 1280 || *q.MTU > 1500) {
			return nil, bad("MTU deve ser 0 (automático) ou entre 1280 e 1500.")
		}
		s.MTU = *q.MTU
	}
	if q.Endpoint != nil {
		ep := strings.TrimSpace(*q.Endpoint)
		if ep != "" && strings.ContainsAny(ep, " \t\r\n;|&$`'\"<>") {
			return nil, bad("Endpoint contém caracteres inválidos.")
		}
		s.Endpoint = ep
	}
	if q.AllowPanelAccess != nil {
		s.AllowPanelAccess = *q.AllowPanelAccess
	}
	if q.RegenerateKeys {
		priv, pub, err := wgGenerateKeyPair()
		if err != nil {
			return nil, err
		}
		s.PrivateKey, s.PublicKey = priv, pub
	}
	if q.Enabled != nil {
		s.Enabled = *q.Enabled
	}
	w.cfg.Server = s
	if err := w.ensureServerKeysLocked(); err != nil {
		return nil, err
	}

	if w.cfg.Server.Enabled {
		w.cfg.Mode = "server"
		w.cfg.Client.Enabled = false
		if err := w.saveLocked(); err != nil {
			return nil, err
		}
		if err := w.startServerLocked(); err != nil {
			return nil, err
		}
	} else {
		if w.cfg.Mode == "server" {
			w.cfg.Mode = "off"
		}
		if w.active && w.activeMode == "server" {
			w.stopLocked()
		}
		if err := w.saveLocked(); err != nil {
			return nil, err
		}
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

func (w *WireGuard) nextPeerAddrsLocked() (string, string, error) {
	ip4, net4, err := net.ParseCIDR(w.cfg.Server.AddressV4)
	if err != nil || ip4.To4() == nil {
		return "", "", bad("Sub-rede IPv4 do servidor inválida.")
	}
	used4 := map[string]bool{ip4.To4().String(): true}
	for _, p := range w.cfg.Server.Peers {
		if pip, _, err := net.ParseCIDR(p.AddressV4); err == nil && pip.To4() != nil {
			used4[pip.To4().String()] = true
		}
	}
	base4 := net4.IP.To4()
	cand := make(net.IP, 4)
	copy(cand, base4)
	chosen4 := ""
	chosenIdx := 0
	for i := 2; i <= 254; i++ {
		cand[3] = byte(i)
		if !net4.Contains(cand) {
			break
		}
		if !used4[cand.String()] {
			chosen4 = cand.String() + "/32"
			chosenIdx = i
			break
		}
	}
	if chosen4 == "" {
		return "", "", bad("Não há IPs livres na sub-rede IPv4 do servidor.")
	}
	chosen6 := ""
	if w.cfg.Server.AddressV6 != "" {
		if _, net6, err := net.ParseCIDR(w.cfg.Server.AddressV6); err == nil {
			b6 := make(net.IP, 16)
			copy(b6, net6.IP.To16())
			b6[15] = byte(chosenIdx)
			chosen6 = b6.String() + "/128"
		}
	}
	return chosen4, chosen6, nil
}

type wgAddPeerReq struct {
	Name             string `json:"name"`
	AccessMode       string `json:"access_mode"` // "split" ou "full"
	UsePSK           bool   `json:"use_psk"`
	AllowPanelAccess *bool  `json:"allow_panel_access"`
}

func (w *WireGuard) AddPeer(q wgAddPeerReq) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.cfg.Server.Peers) >= 64 {
		return nil, bad("Limite de 64 peers atingido.")
	}
	if err := w.ensureServerKeysLocked(); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(q.Name)
	if name == "" {
		name = fmt.Sprintf("Peer %d", len(w.cfg.Server.Peers)+1)
	}
	if r := []rune(name); len(r) > 48 {
		name = string(r[:48])
	}
	mode := strings.ToLower(strings.TrimSpace(q.AccessMode))
	if mode != "full" {
		mode = "split"
	}
	priv, pub, err := wgGenerateKeyPair()
	if err != nil {
		return nil, err
	}
	psk := ""
	if q.UsePSK {
		if psk, err = wgGeneratePSK(); err != nil {
			return nil, err
		}
	}
	a4, a6, err := w.nextPeerAddrsLocked()
	if err != nil {
		return nil, err
	}
	allowPanel := w.cfg.Server.AllowPanelAccess
	if q.AllowPanelAccess != nil {
		allowPanel = *q.AllowPanelAccess
	}
	peer := WGPeerConfig{
		ID:               "p-" + randHex() + randHex(),
		Name:             name,
		Enabled:          true,
		AccessMode:       mode,
		AllowPanelAccess: &allowPanel,
		AddressV4:        a4,
		AddressV6:        a6,
		PublicKey:        pub,
		PrivateKey:       priv,
		PresharedKey:     psk,
		CreatedAt:        unixNow(time.Now()),
	}
	w.cfg.Server.Peers = append(w.cfg.Server.Peers, peer)
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	if w.active && w.activeMode == "server" {
		if uapi, err := w.buildServerUAPILocked(); err == nil {
			_ = w.eng.Reconfigure(uapi)
		}
		w.syncPanelAccessLocked()
	}
	srvCopy := w.cfg.Server
	w.mu.Unlock()
	wan := w.detectWAN()
	ddnsDom := w.currentDDNSDomain()
	effEP, _ := effectiveServerEndpoint(srvCopy, wan, ddnsDom)
	w.mu.Lock()
	if i := slices.IndexFunc(w.cfg.Server.Peers, func(x WGPeerConfig) bool { return x.ID == peer.ID }); i >= 0 {
		w.cfg.Server.Peers[i].ExportedEndpoint = effEP
		peer.ExportedEndpoint = effEP
		_ = w.saveLocked()
	}
	w.mu.Unlock()
	conf, _ := buildWGPeerConf(srvCopy, peer, wan, ddnsDom)
	st := w.Status()
	w.mu.Lock()
	return M{"ok": true, "peer_id": peer.ID, "conf": conf, "endpoint": effEP, "status": st}, nil
}

type wgUpdatePeerReq struct {
	Name             *string `json:"name"`
	AccessMode       *string `json:"access_mode"`
	Enabled          *bool   `json:"enabled"`
	AllowPanelAccess *bool   `json:"allow_panel_access"`
}

func (w *WireGuard) UpdatePeer(id string, q wgUpdatePeerReq) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	idx := slices.IndexFunc(w.cfg.Server.Peers, func(p WGPeerConfig) bool { return p.ID == id })
	if idx < 0 {
		return nil, notFound("Peer não encontrado.")
	}
	p := w.cfg.Server.Peers[idx]
	if q.Name != nil {
		n := strings.TrimSpace(*q.Name)
		if n != "" {
			if r := []rune(n); len(r) > 48 {
				n = string(r[:48])
			}
			p.Name = n
		}
	}
	if q.AccessMode != nil {
		m := strings.ToLower(strings.TrimSpace(*q.AccessMode))
		if m != "split" && m != "full" {
			return nil, bad("access_mode inválido (use 'split' ou 'full').")
		}
		p.AccessMode = m
	}
	if q.Enabled != nil {
		p.Enabled = *q.Enabled
	}
	if q.AllowPanelAccess != nil {
		v := *q.AllowPanelAccess
		p.AllowPanelAccess = &v
	}
	w.cfg.Server.Peers[idx] = p
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	if w.active && w.activeMode == "server" {
		if uapi, err := w.buildServerUAPILocked(); err == nil {
			_ = w.eng.Reconfigure(uapi)
		}
		w.syncPanelAccessLocked()
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

func (w *WireGuard) DeletePeer(id string) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	idx := slices.IndexFunc(w.cfg.Server.Peers, func(p WGPeerConfig) bool { return p.ID == id })
	if idx < 0 {
		return nil, notFound("Peer não encontrado.")
	}
	w.cfg.Server.Peers = slices.Delete(w.cfg.Server.Peers, idx, idx+1)
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	if w.active && w.activeMode == "server" {
		if uapi, err := w.buildServerUAPILocked(); err == nil {
			_ = w.eng.Reconfigure(uapi)
		}
		w.syncPanelAccessLocked()
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

func (w *WireGuard) ExportPeer(id string) (M, error) {
	w.mu.Lock()
	idx := slices.IndexFunc(w.cfg.Server.Peers, func(p WGPeerConfig) bool { return p.ID == id })
	if idx < 0 {
		w.mu.Unlock()
		return nil, notFound("Peer não encontrado.")
	}
	peer := w.cfg.Server.Peers[idx]
	srv := w.cfg.Server
	w.mu.Unlock()

	wan := w.detectWAN()
	ddnsDom := w.currentDDNSDomain()
	effEP, _ := effectiveServerEndpoint(srv, wan, ddnsDom)
	conf, err := buildWGPeerConf(srv, peer, wan, ddnsDom)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	if i := slices.IndexFunc(w.cfg.Server.Peers, func(x WGPeerConfig) bool { return x.ID == peer.ID }); i >= 0 {
		if w.cfg.Server.Peers[i].ExportedEndpoint != effEP {
			w.cfg.Server.Peers[i].ExportedEndpoint = effEP
			_ = w.saveLocked()
		}
	}
	w.mu.Unlock()
	fname := wgSafeFilename(peer.Name, peer.ID)
	return M{
		"peer_id":       peer.ID,
		"name":          peer.Name,
		"filename":      fname,
		"conf":          conf,
		"endpoint":      effEP,
		"privkey_wiped": peer.PrivKeyWiped,
		"access_mode":   peer.AccessMode,
	}, nil
}

// wgSafeFilename gera um nome .conf cujo prefixo respeita o limite IFNAMSIZ (<=15 chars, [A-Za-z0-9_=+.-])
// exigido pelos apps oficiais do WireGuard (Android, iOS, Linux, macOS, Windows).
func wgSafeFilename(name, fallbackID string) string {
	raw := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-_.")
	if slug == "" {
		slug = strings.TrimPrefix(fallbackID, "p-")
	}
	stem := "nx-" + slug
	if len(stem) > 15 {
		stem = strings.TrimRight(stem[:15], "-_.")
	}
	if stem == "" {
		stem = "nx-wg"
	}
	return stem + ".conf"
}

func (w *WireGuard) WipePeerPrivateKey(id string) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	idx := slices.IndexFunc(w.cfg.Server.Peers, func(p WGPeerConfig) bool { return p.ID == id })
	if idx < 0 {
		return nil, notFound("Peer não encontrado.")
	}
	w.cfg.Server.Peers[idx].PrivateKey = ""
	w.cfg.Server.Peers[idx].PrivKeyWiped = true
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

type wgClientConfigReq struct {
	Conf                  *string `json:"conf"`
	Name                  *string `json:"name"`
	Enabled               *bool   `json:"enabled"`
	Connect               *bool   `json:"connect"`
	MTU                   *int    `json:"mtu"`
	PersistentKeepalive   *int    `json:"persistent_keepalive"`
	RouteLAN              *bool   `json:"route_lan"`
	BlockIPv6Leak         *bool   `json:"block_ipv6_leak"`
	ForceTunnelDNS        *bool   `json:"force_tunnel_dns"`
	KillSwitch            *bool   `json:"kill_switch"`
	RequireTunnelInternet *bool   `json:"require_tunnel_internet"`
}

func applyClientFields(c *WGClientConfig, q wgClientConfigReq) error {
	if q.Conf != nil && strings.TrimSpace(*q.Conf) != "" {
		parsed, err := parseWGClientConf(*q.Conf)
		if err != nil {
			return err
		}
		parsed.ID = c.ID
		parsed.Name = c.Name
		parsed.Enabled = c.Enabled
		parsed.CreatedAt = c.CreatedAt
		parsed.BlockIPv6Leak = c.BlockIPv6Leak
		parsed.ForceTunnelDNS = c.ForceTunnelDNS
		parsed.KillSwitch = c.KillSwitch
		parsed.RequireTunnelInternet = c.RequireTunnelInternet
		*c = parsed
	}
	if q.Name != nil {
		name := strings.TrimSpace(*q.Name)
		if r := []rune(name); len(r) > 48 {
			name = string(r[:48])
		}
		c.Name = name
	}
	if q.MTU != nil {
		if *q.MTU != 0 && (*q.MTU < 1280 || *q.MTU > 1500) {
			return bad("MTU deve ser 0 (automático) ou entre 1280 e 1500.")
		}
		c.MTU = *q.MTU
	}
	if q.PersistentKeepalive != nil {
		if *q.PersistentKeepalive < 0 || *q.PersistentKeepalive > 65535 {
			return bad("PersistentKeepalive deve estar entre 0 e 65535.")
		}
		c.PersistentKeepalive = *q.PersistentKeepalive
	}
	if q.RouteLAN != nil {
		c.RouteLAN = *q.RouteLAN
	}
	if q.BlockIPv6Leak != nil {
		v := *q.BlockIPv6Leak
		c.BlockIPv6Leak = &v
	}
	if q.ForceTunnelDNS != nil {
		v := *q.ForceTunnelDNS
		c.ForceTunnelDNS = &v
	}
	if q.KillSwitch != nil {
		c.KillSwitch = *q.KillSwitch
		if c.KillSwitch {
			c.RequireTunnelInternet = false
		}
	}
	if q.RequireTunnelInternet != nil {
		c.RequireTunnelInternet = *q.RequireTunnelInternet
		if c.RequireTunnelInternet {
			c.KillSwitch = false
		}
	}
	return nil
}

func (w *WireGuard) AddClientProfile(q wgClientConfigReq) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.cfg.ClientProfiles) >= 32 {
		return nil, bad("Limite de 32 perfis cliente atingido.")
	}
	if q.Conf == nil || strings.TrimSpace(*q.Conf) == "" {
		return nil, bad("Cole ou carregue um arquivo .conf do WireGuard.")
	}
	c := WGClientConfig{
		ID:                  "c-" + randHex() + randHex(),
		AllowedIPs:          "0.0.0.0/0, ::/0",
		PersistentKeepalive: 25,
		RouteLAN:            true,
		CreatedAt:           unixNow(time.Now()),
	}
	if err := applyClientFields(&c, q); err != nil {
		return nil, err
	}
	if err := checkLanConflictV4(c.AddressV4, w.detectWAN().LanCIDR); err != nil {
		return nil, err
	}
	if c.Name == "" {
		c.Name = fmt.Sprintf("VPN %d", len(w.cfg.ClientProfiles)+1)
	}
	if c.BlockIPv6Leak == nil {
		v := clientHasFullV4(c) && !clientHasTunnelV6(c)
		c.BlockIPv6Leak = &v
	}
	if c.ForceTunnelDNS == nil {
		v := clientHasFullV4(c) && firstIPv4FromList(c.DNS) != ""
		c.ForceTunnelDNS = &v
	}
	w.cfg.ClientProfiles = append(w.cfg.ClientProfiles, c)
	shouldConnect := (q.Connect != nil && *q.Connect) || (q.Enabled != nil && *q.Enabled)
	if shouldConnect || w.cfg.ActiveClientID == "" {
		w.cfg.ActiveClientID = c.ID
		w.cfg.Client = c
	}
	if shouldConnect {
		w.cfg.Mode = "client"
		w.cfg.Server.Enabled = false
		w.cfg.Client.Enabled = true
		if err := w.saveLocked(); err != nil {
			return nil, err
		}
		if err := w.startClientLocked(); err != nil {
			return nil, err
		}
	} else {
		if err := w.saveLocked(); err != nil {
			return nil, err
		}
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	st["profile_id"] = c.ID
	return st, nil
}

func (w *WireGuard) UpdateClientProfile(id string, q wgClientConfigReq) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	idx := slices.IndexFunc(w.cfg.ClientProfiles, func(p WGClientConfig) bool { return p.ID == id })
	if idx < 0 {
		return nil, notFound("Perfil cliente não encontrado.")
	}
	c := w.cfg.ClientProfiles[idx]
	if err := applyClientFields(&c, q); err != nil {
		return nil, err
	}
	if c.Name == "" {
		c.Name = or(c.Endpoint, "VPN")
	}
	w.cfg.ClientProfiles[idx] = c
	isActive := w.active && w.activeMode == "client" && w.cfg.ActiveClientID == id
	if w.cfg.ActiveClientID == id {
		w.cfg.Client = c
		w.cfg.Client.Enabled = (w.cfg.Mode == "client")
	}
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	if isActive {
		if err := w.startClientLocked(); err != nil {
			return nil, err
		}
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

func (w *WireGuard) ConnectClientProfile(id string) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	idx := slices.IndexFunc(w.cfg.ClientProfiles, func(p WGClientConfig) bool { return p.ID == id })
	if idx < 0 {
		return nil, notFound("Perfil cliente não encontrado.")
	}
	w.cfg.ActiveClientID = id
	w.cfg.Client = w.cfg.ClientProfiles[idx]
	w.cfg.Client.Enabled = true
	w.cfg.Mode = "client"
	w.cfg.Server.Enabled = false
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	if err := w.startClientLocked(); err != nil {
		return nil, err
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

func (w *WireGuard) DisconnectClient() (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.active && w.activeMode == "client" {
		w.stopLocked()
	}
	if w.cfg.Mode == "client" {
		w.cfg.Mode = "off"
	}
	w.cfg.Client.Enabled = false
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

func (w *WireGuard) DeleteClientProfile(id string) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	idx := slices.IndexFunc(w.cfg.ClientProfiles, func(p WGClientConfig) bool { return p.ID == id })
	if idx < 0 {
		return nil, notFound("Perfil cliente não encontrado.")
	}
	wasActive := w.cfg.ActiveClientID == id
	w.cfg.ClientProfiles = slices.Delete(w.cfg.ClientProfiles, idx, idx+1)
	if wasActive {
		if w.active && w.activeMode == "client" {
			w.stopLocked()
		}
		if w.cfg.Mode == "client" {
			w.cfg.Mode = "off"
		}
		if len(w.cfg.ClientProfiles) > 0 {
			w.cfg.ActiveClientID = w.cfg.ClientProfiles[0].ID
			w.cfg.Client = w.cfg.ClientProfiles[0]
			w.cfg.Client.Enabled = false
		} else {
			w.cfg.ActiveClientID = ""
			w.cfg.Client = defaultWGConfig().Client
		}
	}
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

// UpdateClientConfig mantem compatibilidade retroativa com clientes legados de perfil unico.
func (w *WireGuard) UpdateClientConfig(q wgClientConfigReq) (M, error) {
	w.mu.Lock()
	activeID := w.cfg.ActiveClientID
	hasActive := activeID != "" && slices.IndexFunc(w.cfg.ClientProfiles, func(p WGClientConfig) bool { return p.ID == activeID }) >= 0
	w.mu.Unlock()

	if !hasActive && q.Conf != nil && strings.TrimSpace(*q.Conf) != "" {
		return w.AddClientProfile(q)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	c := w.cfg.Client
	if err := applyClientFields(&c, q); err != nil {
		return nil, err
	}
	if q.Enabled != nil {
		c.Enabled = *q.Enabled
	}
	if c.ID == "" && c.PrivateKey != "" {
		c.ID = "c-" + randHex() + randHex()
		c.CreatedAt = unixNow(time.Now())
	}
	w.cfg.Client = c
	if c.ID != "" {
		w.cfg.ActiveClientID = c.ID
		if idx := slices.IndexFunc(w.cfg.ClientProfiles, func(p WGClientConfig) bool { return p.ID == c.ID }); idx >= 0 {
			w.cfg.ClientProfiles[idx] = c
		} else if c.PrivateKey != "" && c.PeerPublicKey != "" {
			w.cfg.ClientProfiles = append(w.cfg.ClientProfiles, c)
		}
	}

	if w.cfg.Client.Enabled {
		w.cfg.Mode = "client"
		w.cfg.Server.Enabled = false
		if err := w.saveLocked(); err != nil {
			return nil, err
		}
		if err := w.startClientLocked(); err != nil {
			return nil, err
		}
	} else {
		if w.cfg.Mode == "client" {
			w.cfg.Mode = "off"
		}
		if w.active && w.activeMode == "client" {
			w.stopLocked()
		}
		if err := w.saveLocked(); err != nil {
			return nil, err
		}
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

func (w *WireGuard) DeleteClientConfig() (M, error) {
	w.mu.Lock()
	activeID := w.cfg.ActiveClientID
	w.mu.Unlock()
	if activeID != "" {
		return w.DeleteClientProfile(activeID)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.active && w.activeMode == "client" {
		w.stopLocked()
	}
	if w.cfg.Mode == "client" {
		w.cfg.Mode = "off"
	}
	w.cfg.Client = defaultWGConfig().Client
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

func (w *WireGuard) SetBootReapply(on bool) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg.BootReapply = on
	if err := w.saveLocked(); err != nil {
		return nil, err
	}
	w.mu.Unlock()
	st := w.Status()
	w.mu.Lock()
	return st, nil
}

// ParseUAPIStats extrai rx_bytes, tx_bytes, last_handshake_time_sec e endpoint de device.IpcGet().
func parseUAPIStats(raw string) map[string]wgPeerRuntime {
	out := map[string]wgPeerRuntime{}
	var cur *wgPeerRuntime
	flush := func() {
		if cur != nil && cur.PublicKeyHex != "" {
			out[cur.PublicKeyHex] = *cur
		}
	}
	for _, ln := range lines(raw) {
		k, v, ok := strings.Cut(strings.TrimSpace(ln), "=")
		if !ok {
			continue
		}
		switch k {
		case "public_key":
			flush()
			cur = &wgPeerRuntime{PublicKeyHex: strings.ToLower(strings.TrimSpace(v))}
		case "endpoint":
			if cur != nil {
				cur.Endpoint = strings.TrimSpace(v)
			}
		case "rx_bytes":
			if cur != nil {
				cur.RxBytes, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			}
		case "tx_bytes":
			if cur != nil {
				cur.TxBytes, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			}
		case "last_handshake_time_sec":
			if cur != nil {
				cur.LastHandshakeSec, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			}
		}
	}
	flush()
	return out
}

// StartDNSWatchdog re-resolve o hostname DNS do Endpoint quando wg0 esta ativo em modo Cliente
// e o handshake envelhece (> 180s) — contornando a troca de IP dinamico (DDNS) no servidor remoto.
func (w *WireGuard) StartDNSWatchdog(ctx context.Context) {
	tk := time.NewTicker(30 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			w.checkClientEndpointDNS(resolveEndpointIP)
		}
	}
}

func (w *WireGuard) checkClientEndpointDNS(resolver func(string) string) bool {
	w.mu.Lock()
	active := w.active && w.activeMode == "client"
	ep := strings.TrimSpace(w.cfg.Client.Endpoint)
	pub := w.cfg.Client.PeerPublicKey
	startedAt := w.startedAt
	eng := w.eng
	w.mu.Unlock()
	if !active || ep == "" || pub == "" || eng == nil {
		return false
	}
	host, _, err := net.SplitHostPort(ep)
	if err != nil || net.ParseIP(host) != nil {
		return false // ja e IP literal, nao ha DNS para re-resolver
	}
	pubHex, err := wgKeyToHex(pub)
	if err != nil {
		return false
	}
	stats, err := eng.Stats()
	if err != nil {
		return false
	}
	nowSec := time.Now().Unix()
	rt := stats[pubHex]
	stale := false
	if rt.LastHandshakeSec > 0 {
		stale = (nowSec - rt.LastHandshakeSec) > 180
	} else if startedAt > 0 && (float64(nowSec)-startedAt) > 60 {
		stale = true
	}
	if !stale {
		return false
	}
	resolved := resolver(ep)
	if resolved == "" || resolved == ep || resolved == rt.Endpoint {
		return false
	}
	uapi := fmt.Sprintf("public_key=%s\nendpoint=%s\n", pubHex, resolved)
	if err := eng.Reconfigure(uapi); err != nil {
		log.Printf("wireguard dns-watchdog: falha ao atualizar endpoint (%s -> %s): %v", ep, resolved, err)
		return false
	}
	log.Printf("wireguard dns-watchdog: endpoint %s re-resolvido para %s", ep, resolved)
	return true
}

var errWGUnsupported = errors.New("motor WireGuard requer Linux com /dev/net/tun")
