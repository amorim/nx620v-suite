//go:build linux

package main

import (
	"context"
	"log"
	"net"
	"syscall"
)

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
