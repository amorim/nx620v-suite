//go:build !linux

package main

import (
	"context"
	"net"
)

func detectWANLinux() (WGWanInfo, bool) {
	return WGWanInfo{}, false
}

func listenBound(ctx context.Context, network, addr, _ string) (net.Listener, error) {
	var lc net.ListenConfig
	return lc.Listen(ctx, network, addr)
}
