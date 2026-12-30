//go:build linux

package main

import (
	"fmt"
	"log"
	"os"
	"sync"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

type linuxWGEngine struct {
	mu  sync.Mutex
	dev *device.Device
}

func newWGEngine() wgEngine { return &linuxWGEngine{} }

func (e *linuxWGEngine) Name() string { return "wireguard-go" }

func (e *linuxWGEngine) Available() (bool, string) {
	fi, err := os.Stat("/dev/net/tun")
	if err != nil {
		return false, "/dev/net/tun ausente no kernel"
	}
	if fi.Mode()&os.ModeCharDevice == 0 {
		return false, "/dev/net/tun não é dispositivo de caractere"
	}
	return true, "wireguard-go (ARM64 NEON + /dev/net/tun)"
}

func (e *linuxWGEngine) Start(iface string, mtu int, uapiConfig string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dev != nil {
		e.dev.Close()
		e.dev = nil
	}
	tunDev, err := tun.CreateTUN(iface, mtu)
	if err != nil {
		return fmt.Errorf("falha ao criar interface TUN %s: %w", iface, err)
	}
	logger := &device.Logger{
		Verbosef: func(string, ...any) {},
		Errorf:   func(format string, args ...any) { log.Printf("wg0: "+format, args...) },
	}
	dev := device.NewDevice(tunDev, conn.NewDefaultBind(), logger)
	if err := dev.IpcSet(uapiConfig); err != nil {
		dev.Close()
		return fmt.Errorf("falha ao aplicar configuração WireGuard: %w", err)
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return fmt.Errorf("falha ao subir interface WireGuard: %w", err)
	}
	e.dev = dev
	return nil
}

func (e *linuxWGEngine) Reconfigure(uapiConfig string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dev == nil {
		return nil
	}
	return e.dev.IpcSet(uapiConfig)
}

func (e *linuxWGEngine) Stop() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dev != nil {
		e.dev.Close()
		e.dev = nil
	}
	return nil
}

func (e *linuxWGEngine) Stats() (map[string]wgPeerRuntime, error) {
	e.mu.Lock()
	dev := e.dev
	e.mu.Unlock()
	if dev == nil {
		return map[string]wgPeerRuntime{}, nil
	}
	raw, err := dev.IpcGet()
	if err != nil {
		return nil, err
	}
	return parseUAPIStats(raw), nil
}
