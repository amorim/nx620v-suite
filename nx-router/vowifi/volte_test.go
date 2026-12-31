package vowifi

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func via(m string) Options { return Options{Mode: &m} }

// programs conta quais programas o painel abriu.
func programs(t *testing.T, s *Service) []string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(s.run, "pids"))
	return strings.Fields(string(b))
}

func TestVolteMode(t *testing.T) {
	s, chip, _ := newTest(t, false)
	serve(t, s, pack(t, nil))
	if e := install(t, s); e != "" {
		t.Fatal(e)
	}
	ims := func() bool { v, _ := chip.getIMS(); return v }
	marked := func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.cfg.IMSVolte }
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "VoWiFi", func() bool { return line(t, s)["state"] == "registered" && len(programs(t, s)) == 3 })
	if _, err := s.Configure(t.Context(), "pt", via("volte")); err != nil {
		t.Fatal(err)
	}
	wait(t, "VoLTE", func() bool { return line(t, s)["state"] == "registered" && len(programs(t, s)) == 2 && marked() })
	if s.Status(t.Context(), "pt")["mode"] != "volte" {
		t.Error("o modo nao aparece")
	}
	_ = chip.setIMS(true) // o programa ligou o VoLTE; aqui ele morre sem desligar
	if _, err := s.Configure(t.Context(), "pt", via("vowifi")); err != nil {
		t.Fatal(err)
	}
	wait(t, "VoWiFi de volta", func() bool { return line(t, s)["state"] == "registered" && len(programs(t, s)) == 3 })
	if ims() || marked() {
		t.Error("voltou ao VoWiFi com o VoLTE do modem ligado")
	}
	for _, m := range []string{"", "gsm"} {
		if _, err := s.Configure(t.Context(), "pt", via(m)); err == nil {
			t.Error("aceitou o modo", m)
		}
	}
}

// Quem ja usa o VoLTE do modem, por exemplo com telefone analogico, nao pode perde-lo.
func TestVolteKeepsUserIMS(t *testing.T) {
	s, chip, _ := newTest(t, false)
	chip.ims = true
	serve(t, s, pack(t, nil))
	if e := install(t, s); e != "" {
		t.Fatal(e)
	}
	yes, volte := true, viaVolte
	if _, err := s.Configure(t.Context(), "pt", Options{Enabled: &yes, IMSOff: &yes}); err != nil {
		t.Fatal(err)
	}
	wait(t, "o VoWiFi desliga o VoLTE do modem", func() bool { v, _ := chip.getIMS(); return !v })
	if _, err := s.Configure(t.Context(), "pt", Options{Mode: &volte}); err != nil {
		t.Fatal(err)
	}
	wait(t, "VoLTE", func() bool { return line(t, s)["state"] == "registered" && len(programs(t, s)) == 2 })
	time.Sleep(200 * time.Millisecond) // a opcao do VoWiFi nao pode agir aqui
	if v, _ := chip.getIMS(); !v {
		t.Fatal("desligou o VoLTE que a linha esta usando")
	}
	_ = chip.setIMS(false) // o programa desligou por engano ao sair
	s.Close()
	if v, _ := chip.getIMS(); !v || s.cfg.IMSVolte || s.cfg.IMSSaved {
		t.Fatal("o VoLTE do usuario nao voltou")
	}
}

// O painel morreu com a linha por VoLTE ligada: ao abrir de novo, o IMS volta ao que era.
func TestVolteLeftovers(t *testing.T) {
	s, chip, _ := newTest(t, false)
	s.mu.Lock()
	s.cfg.IMSVolte = true
	s.mu.Unlock()
	_ = chip.setIMS(true)
	wait(t, "IMS desligado", func() bool { s.mu.Lock(); defer s.mu.Unlock(); v, _ := chip.getIMS(); return !v && !s.cfg.IMSVolte })
}

func TestVolteMissing(t *testing.T) {
	s, _, _ := newTest(t, false)
	serve(t, s, pack(t, nil))
	if e := install(t, s); e != "" {
		t.Fatal(e)
	}
	if err := os.Remove(s.bin(volteBin)); err != nil {
		t.Fatal(err)
	}
	var u UserError
	if _, err := s.Configure(t.Context(), "pt", via("volte")); !errors.As(err, &u) || s.Status(t.Context(), "pt")["volte_ready"] != false {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.cfg.Mode = viaVolte // configurado antes, e o componente voltou a uma versao sem VoLTE
	s.mu.Unlock()
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "aviso", func() bool { return line(t, s)["code"] == "volte_missing" })
	if m := s.Status(t.Context(), "en"); !strings.Contains(m["line"].(M)["message"].(string), "VoLTE") || !slices.Contains([]any{"failed"}, m["line"].(M)["state"]) {
		t.Fatal(m["line"])
	}
}
