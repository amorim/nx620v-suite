package vowifi

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func exists(s *Service, parts ...string) bool {
	return isFile(filepath.Join(append([]string{s.dir}, parts...)...))
}

func TestVolteFirstVowifiOptional(t *testing.T) {
	s, _, _ := newTest(t, false)
	for _, p := range s.pkgs {
		serve(t, p, pack(t, p, nil))
	}
	if e := install(t, s, PartPhone); e != "" {
		t.Fatal(e)
	}
	st := s.Status(t.Context(), "pt")
	if st["mode"] != viaVolte || st["volte_ready"] != true || st["wifi_ready"] != false || st["outdated"] != false || s.SMSStored() {
		t.Fatal(st)
	}
	var u UserError
	if _, err := s.Configure(t.Context(), "pt", via(viaWifi)); !errors.As(err, &u) {
		t.Fatal("aceitou o VoWiFi sem os programas", err)
	}
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "VoLTE", func() bool { return line(t, s)["state"] == "registered" && len(programs(t, s)) == 2 })
	s.mu.Lock()
	since := s.since
	s.mu.Unlock()
	if e := install(t, s, PartWifi); e != "" {
		t.Fatal(e)
	}
	s.mu.Lock()
	same := since.Equal(s.since) && s.phase == "running"
	s.mu.Unlock()
	if !same || !s.wifiReady() || s.WifiMode() {
		t.Fatal("instalar a reserva mexeu na linha por VoLTE")
	}
	if _, err := s.Configure(t.Context(), "pt", via(viaWifi)); err != nil {
		t.Fatal(err)
	}
	wait(t, "VoWiFi", func() bool { return line(t, s)["state"] == "registered" && len(programs(t, s)) == 3 })
	if _, err := s.Remove(t.Context(), "pt", PartWifi, false); !errors.As(err, &u) || !s.wifiReady() {
		t.Fatal("removeu o VoWiFi em uso", err)
	}
	if _, err := s.Configure(t.Context(), "pt", via(viaVolte)); err != nil {
		t.Fatal(err)
	}
	wait(t, "VoLTE de volta", func() bool { return line(t, s)["state"] == "registered" && len(programs(t, s)) == 2 })
	if _, err := s.Remove(t.Context(), "pt", PartWifi, false); err != nil || s.wifiReady() || line(t, s)["state"] != "registered" {
		t.Fatal(err)
	}
	if _, err := s.Install(t.Context(), "pt", "outro", true); !errors.As(err, &u) {
		t.Fatal(err)
	}
}

// Antes da divisao, os quatro programas ficavam juntos. Eles continuam servindo, e a atualizacao leva os dois pacotes.
func TestOldSinglePackage(t *testing.T) {
	s, _, _ := newTest(t, false)
	if err := os.MkdirAll(filepath.Join(s.dir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{phoneBin, volteBin, engineBin, bridgeBin, "VERSION"} {
		if err := os.WriteFile(filepath.Join(s.dir, "bin", n), []byte("0.1.0"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if st := s.Status(t.Context(), "pt"); st["wifi_ready"] != true || st["volte_ready"] != true || st["outdated"] != true {
		t.Fatal(st)
	}
	serve(t, s.pkgs[0], pack(t, s.pkgs[0], nil))
	s.pkgs[1].url, s.pkgs[1].sum = s.pkgs[0].url, "errado"
	if e := install(t, s, PartPhone); e == "" || !exists(s, "bin", engineBin) || s.installed() != "0.1.0" {
		t.Fatal("um download ruim mexeu no que estava instalado", e)
	}
	serve(t, s.pkgs[1], pack(t, s.pkgs[1], nil))
	if e := install(t, s, PartPhone); e != "" {
		t.Fatal(e)
	}
	if exists(s, "bin", engineBin) || !exists(s, "wifi", engineBin) || !exists(s, "bin", volteBin) || s.outdated() {
		t.Fatal("a atualizacao nao separou os pacotes")
	}
	left, _ := os.ReadDir(s.dir)
	if len(left) != 2 {
		t.Fatal("sobrou algo", left)
	}
}
