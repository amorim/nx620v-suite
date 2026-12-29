package main

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestShellLocal(t *testing.T) {
	bin, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sem sh")
	}
	l := &localShell{bin: bin}
	if out, err := l.Run("echo a; echo erro >&2; false", 10*time.Second); err != nil || strings.TrimSpace(out) != "a" {
		t.Errorf("%q %v", out, err)
	}
	// Um comando que le a entrada nao pode consumir o resto do script; heredoc e argumentos seguem normais.
	if out, err := l.Run("cat\necho $#\ncat << 'FIM'\n$x }\nFIM\necho ultimo # nota", 10*time.Second); err != nil || strings.TrimSpace(strings.ReplaceAll(out, "\r", "")) != "0\n$x }\nultimo" {
		t.Errorf("%q %v", out, err)
	}
	t0 := time.Now()
	if _, err := l.Run("sleep 20", 500*time.Millisecond); err == nil || time.Since(t0) > 5*time.Second {
		t.Errorf("tempo limite nao respeitado: %v em %v", err, time.Since(t0))
	}
	if out, err := l.Run("head -c 6000000 /dev/zero", 20*time.Second); err != nil || len(out) != maxOutput {
		t.Errorf("saida sem limite: %d %v", len(out), err)
	}
}
