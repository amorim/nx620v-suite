//go:build !linux

package main

import "sync"

type stubWGEngine struct {
	mu      sync.Mutex
	running bool
	uapi    string
}

func newWGEngine() wgEngine { return &stubWGEngine{} }

func (e *stubWGEngine) Name() string { return "wireguard-stub" }

func (e *stubWGEngine) Available() (bool, string) { return true, "stub (host não-Linux)" }

func (e *stubWGEngine) Start(iface string, mtu int, uapiConfig string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.running = true
	e.uapi = uapiConfig
	return nil
}

func (e *stubWGEngine) Reconfigure(uapiConfig string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.uapi = uapiConfig
	return nil
}

func (e *stubWGEngine) Stop() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.running = false
	e.uapi = ""
	return nil
}

func (e *stubWGEngine) Stats() (map[string]wgPeerRuntime, error) {
	return map[string]wgPeerRuntime{}, nil
}
