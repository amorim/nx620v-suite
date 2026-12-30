package main

import (
	"fmt"
	"log"
	"net"
	"runtime"
	"strings"
	"time"
)

// installLANFirewall installs dedicated kernel firewall chains (NX_ROUTER_GUARD / NX_ROUTER_GUARD6)
// that silently DROP any TCP traffic to the panel port arriving from outside br0 or lo
// (WAN IPv4, WAN IPv6, cellular ccmni*, Ethernet WAN, or IPSec tunnels).
func installLANFirewall(sh Runner, port int) {
	if sh == nil || port <= 0 || port > 65535 {
		return
	}
	cmd := fmt.Sprintf(
		`if command -v iptables >/dev/null 2>&1; then `+
			`iptables -N NX_ROUTER_GUARD 2>/dev/null || iptables -F NX_ROUTER_GUARD; `+
			`iptables -A NX_ROUTER_GUARD -i br0 -j RETURN; `+
			`iptables -A NX_ROUTER_GUARD -i lo -j RETURN; `+
			`iptables -A NX_ROUTER_GUARD -j DROP; `+
			`iptables -C INPUT -p tcp --dport %d -j NX_ROUTER_GUARD 2>/dev/null || iptables -I INPUT 1 -p tcp --dport %d -j NX_ROUTER_GUARD; `+
			`fi; `+
			`if command -v ip6tables >/dev/null 2>&1; then `+
			`ip6tables -N NX_ROUTER_GUARD6 2>/dev/null || ip6tables -F NX_ROUTER_GUARD6; `+
			`ip6tables -A NX_ROUTER_GUARD6 -i lo -j RETURN; `+
			`ip6tables -A NX_ROUTER_GUARD6 -j DROP; `+
			`ip6tables -C INPUT -p tcp --dport %d -j NX_ROUTER_GUARD6 2>/dev/null || ip6tables -I INPUT 1 -p tcp --dport %d -j NX_ROUTER_GUARD6; `+
			`fi`,
		port, port, port, port,
	)
	if out, err := sh.Run(cmd, 6*time.Second); err != nil {
		log.Printf("aviso firewall LAN (porta %d): %v (%s)", port, err, strings.TrimSpace(out))
	} else {
		log.Printf("firewall LAN ativo: porta %d restrita exclusivamente a br0/lo (IPv4+IPv6 DROP fora da LAN)", port)
	}
}

// syncWireGuardPanelRule autoriza ou revoga explicitamente o acesso ao painel (:8620)
// a partir da interface wg0 dentro de NX_ROUTER_GUARD / NX_ROUTER_GUARD6.
func syncWireGuardPanelRule(sh Runner, port int, allowWG bool) {
	if sh == nil || port <= 0 || port > 65535 {
		return
	}
	wg4 := ""
	wg6 := ""
	if allowWG {
		wg4 = `iptables -A NX_ROUTER_GUARD -i wg0 -j RETURN; `
		wg6 = `ip6tables -A NX_ROUTER_GUARD6 -i wg0 -j RETURN; `
	}
	cmd := fmt.Sprintf(
		`if command -v iptables >/dev/null 2>&1; then `+
			`iptables -N NX_ROUTER_GUARD 2>/dev/null || iptables -F NX_ROUTER_GUARD; `+
			`iptables -A NX_ROUTER_GUARD -i br0 -j RETURN; `+
			`iptables -A NX_ROUTER_GUARD -i lo -j RETURN; `+
			`%s`+
			`iptables -A NX_ROUTER_GUARD -j DROP; `+
			`iptables -C INPUT -p tcp --dport %d -j NX_ROUTER_GUARD 2>/dev/null || iptables -I INPUT 1 -p tcp --dport %d -j NX_ROUTER_GUARD; `+
			`fi; `+
			`if command -v ip6tables >/dev/null 2>&1; then `+
			`ip6tables -N NX_ROUTER_GUARD6 2>/dev/null || ip6tables -F NX_ROUTER_GUARD6; `+
			`ip6tables -A NX_ROUTER_GUARD6 -i lo -j RETURN; `+
			`%s`+
			`ip6tables -A NX_ROUTER_GUARD6 -j DROP; `+
			`ip6tables -C INPUT -p tcp --dport %d -j NX_ROUTER_GUARD6 2>/dev/null || ip6tables -I INPUT 1 -p tcp --dport %d -j NX_ROUTER_GUARD6; `+
			`fi`,
		wg4, port, port, wg6, port, port,
	)
	if out, err := sh.Run(cmd, 6*time.Second); err != nil {
		log.Printf("aviso firewall WireGuard painel (allow=%v): %v (%s)", allowWG, err, strings.TrimSpace(out))
	}
}

func removeLANFirewall(sh Runner, port int) {
	if sh == nil || port <= 0 || port > 65535 {
		return
	}
	cmd := fmt.Sprintf(
		`if command -v iptables >/dev/null 2>&1; then `+
			`while iptables -D INPUT -p tcp --dport %d -j NX_ROUTER_GUARD 2>/dev/null; do :; done; `+
			`iptables -F NX_ROUTER_GUARD 2>/dev/null || true; `+
			`iptables -X NX_ROUTER_GUARD 2>/dev/null || true; `+
			`fi; `+
			`if command -v ip6tables >/dev/null 2>&1; then `+
			`while ip6tables -D INPUT -p tcp --dport %d -j NX_ROUTER_GUARD6 2>/dev/null; do :; done; `+
			`ip6tables -F NX_ROUTER_GUARD6 2>/dev/null || true; `+
			`ip6tables -X NX_ROUTER_GUARD6 2>/dev/null || true; `+
			`fi`,
		port, port,
	)
	_, _ = sh.Run(cmd, 5*time.Second)
}

func isLinuxHost() bool { return runtime.GOOS == "linux" }

// isAllowedLanClient restricts HTTP/WS access to local loopback and private LAN clients,
// explicitly rejecting public IPs and the remote IPSec management IP (acs_mgmt_ip).
func isAllowedLanClient(remoteAddr, blockedMgmtIP string) bool {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if blocked := strings.TrimSpace(blockedMgmtIP); blocked != "" {
		if bip := net.ParseIP(blocked); bip != nil && bip.Equal(ip) {
			return false
		}
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// allowedHostHeader prevents DNS Rebinding attacks from arbitrary external domains
// attempting to target 192.168.1.1:8620 from a victim's browser.
func allowedHostHeader(hostHeader string) bool {
	h := strings.TrimSpace(hostHeader)
	if h == "" {
		return true
	}
	if splitHost, _, err := net.SplitHostPort(h); err == nil {
		h = splitHost
	}
	h = strings.Trim(strings.ToLower(strings.TrimSuffix(h, ".")), "[]")
	if h == "" {
		return false
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return h == "localhost" || h == "tplinkmodem.net" || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan")
}
