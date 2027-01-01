//go:build linux

package main

import (
	"bufio"
	"context"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// detectWANLinux coleta interface WAN, IPv4, IPv6 global, MTU e IP LAN da br0
// em Go puro (/proc/net/route + net.Interfaces + sysfs), sem fork de /bin/sh
// nem disputa pelo mutex global localShell.mu.
func detectWANLinux() (WGWanInfo, bool) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return WGWanInfo{}, false
	}
	byName := make(map[string]net.Interface, len(ifaces))
	for _, ifc := range ifaces {
		byName[ifc.Name] = ifc
	}

	firstIPv4 := func(name string) string {
		ifc, ok := byName[name]
		if !ok {
			return ""
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			return ""
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP != nil {
				if v4 := ipn.IP.To4(); v4 != nil {
					return v4.String()
				}
			}
		}
		return ""
	}
	firstGlobalIPv6 := func(name string) string {
		ifc, ok := byName[name]
		if !ok {
			return ""
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			return ""
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP != nil && isGlobalUnicastIPv6(ipn.IP) {
				return ipn.IP.String()
			}
		}
		return ""
	}

	wan := ""
	if f, err := os.Open("/proc/net/route"); err == nil {
		sc := bufio.NewScanner(f)
		_ = sc.Scan() // cabecalho
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) >= 4 && fields[1] == "00000000" {
				cand := fields[0]
				if cand != "" && cand != wgIfaceName && cand != clatIfaceName {
					wan = cand
					break
				}
			}
		}
		_ = f.Close()
	}
	if wan == "" || wan == wgIfaceName || wan == clatIfaceName {
		for _, ifc := range ifaces {
			if strings.HasPrefix(ifc.Name, "ccmni") && (ifc.Flags&net.FlagUp) != 0 {
				if firstIPv4(ifc.Name) != "" || firstGlobalIPv6(ifc.Name) != "" {
					wan = ifc.Name
					break
				}
			}
		}
	}

	v4, v6, mtu := "", "", 1500
	if wan != "" {
		v4 = firstIPv4(wan)
		v6 = firstGlobalIPv6(wan)
		if ifc, ok := byName[wan]; ok && ifc.MTU >= 1280 {
			mtu = ifc.MTU
		} else if b, err := os.ReadFile("/sys/class/net/" + wan + "/mtu"); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n >= 1280 {
				mtu = n
			}
		}
	}
	lan := firstIPv4("br0")
	return classifyWAN(v4, v6, wan, mtu, lan), true
}

// listenBound binds a TCP listener and attaches SO_BINDTODEVICE (e.g. "br0" or "lo")
// so the Linux kernel physically rejects packets arriving on WAN, cellular, or IPSec interfaces
// even under Linux's weak host model.
func listenBound(ctx context.Context, network, addr, iface string) (net.Listener, error) {
	if iface != "" {
		lc := net.ListenConfig{
			Control: func(_, _ string, c syscall.RawConn) error {
				var sockErr error
				if err := c.Control(func(fd uintptr) {
					sockErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface)
				}); err != nil {
					return err
				}
				return sockErr
			},
		}
		l, err := lc.Listen(ctx, network, addr)
		if err == nil {
			return l, nil
		}
		log.Printf("aviso SO_BINDTODEVICE(%s) em %s: %v (continuando com bind padrao)", iface, addr, err)
	}
	var lc net.ListenConfig
	return lc.Listen(ctx, network, addr)
}
