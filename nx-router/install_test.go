package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalarEVoltar(t *testing.T) {
	d := t.TempDir()
	p := func(n string) string { return filepath.Join(d, n) }
	put := func(n, s string) {
		if err := os.WriteFile(p(n), []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	is := func(n, want string) {
		t.Helper()
		if b, _ := os.ReadFile(p(n)); string(b) != want {
			t.Errorf("%s = %q, esperado %q", n, b, want)
		}
	}
	st, err := openStore(p("config.json"))
	if err != nil {
		t.Fatal(err)
	}
	broken := ""
	open := func(exe string) error {
		if b, _ := os.ReadFile(exe); string(b) == broken {
			return errors.New("quebrado")
		}
		return nil
	}
	put("nx-router.new", "v1")
	opened := false
	if err := install(p("nx-router.new"), st, func(string) error { opened = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !opened {
		t.Error("devia iniciar mesmo sem PIN (PIN opcional)")
	}
	is("nx-router", "v1")
	_ = st.Update(func(c *Config) { c.PIN = "123456" })
	if err := rollback(p("nx-router"), open); err == nil {
		t.Error("voltou sem versao anterior")
	}
	put("nx-router.new", "v2")
	if err := install(p("nx-router.new"), st, open); err != nil {
		t.Fatal(err)
	}
	is("nx-router", "v2")
	is("nx-router.old", "v1")
	put("nx-router.new", "v3")
	broken = "v3"
	if err := install(p("nx-router.new"), st, open); err == nil || !strings.Contains(err.Error(), "a anterior voltou") {
		t.Error(err)
	}
	is("nx-router", "v2")
	put("nx-router.old", "v1")
	broken = "v1"
	if err := rollback(p("nx-router"), open); err == nil {
		t.Error("aceitou versao que nao abre")
	}
	is("nx-router", "v2")
	broken = ""
	if err := rollback(p("nx-router"), open); err != nil {
		t.Error(err)
	}
	is("nx-router", "v1")
	is("nx-router.old", "v2")
	if err := install(p("nx-router"), st, open); err == nil {
		t.Error("instalou por cima de si mesmo")
	}
}
