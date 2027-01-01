package main

import (
	"testing"
	"time"
)

type fakeSpeedtestShell struct {
	lastCmd string
	out     string
	err     error
}

func (f *fakeSpeedtestShell) Run(cmd string, timeout time.Duration) (string, error) {
	f.lastCmd = cmd
	return f.out, f.err
}

func TestDetectWANInterfaceIncludesIPv6Fallback(t *testing.T) {
	sh := &fakeSpeedtestShell{out: "ccmni2\n"}
	sp := &Speedtest{sh: sh}

	got := sp.detectWANInterface()
	if got != "ccmni2" {
		t.Fatalf("detectWANInterface() = %q, want %q", got, "ccmni2")
	}
	for _, want := range []string{"ip -4 addr", "ip -6 addr", "scope global", "ip -6 route"} {
		if !containsStr(sh.lastCmd, want) {
			t.Fatalf("detectWANInterface command missing %q: %s", want, sh.lastCmd)
		}
	}
}

func TestDetectWANInterfaceRejectsInvalidOutput(t *testing.T) {
	sh := &fakeSpeedtestShell{out: "not a valid iface!\n"}
	sp := &Speedtest{sh: sh}
	if got := sp.detectWANInterface(); got != "" {
		t.Fatalf("detectWANInterface() = %q, want empty", got)
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
