package vowifi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const chipA, chipB = "981011325476981032F4", "981011325476981042F5"

func started(t *testing.T) (*Service, *sim) {
	t.Helper()
	s, chip, _ := newTest(t, false)
	serve(t, s, pack(t, nil))
	if e := install(t, s); e != "" {
		t.Fatal(e)
	}
	s.mu.Lock()
	s.cfg.Profiles = nil
	s.mu.Unlock()
	return s, chip
}

func state(t *testing.T, s *Service) string { return line(t, s)["state"].(string) }

func current(t *testing.T, s *Service) M {
	m, _ := s.Status(t.Context(), "pt")["profile"].(M)
	return m
}

func TestProfileApproval(t *testing.T) {
	s, chip := started(t)
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "perfil novo parado", func() bool { return state(t, s) == "blocked" })
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(s.run, "engine.json")); err == nil {
		t.Fatal("o motor ligou sem autorizacao")
	}
	p := current(t, s)
	if p["state"] != "new" || p["tail"] != "1234" || p["server"] != "yes" || p["network"] != "001-01" || line(t, s)["code"] != "profile_new" {
		t.Fatal(p)
	}
	all, _ := json.Marshal(s.Status(t.Context(), "pt"))
	if strings.Contains(string(all), "8901112345678901234") {
		t.Fatal("o estado expoe o ICCID")
	}
	yes, no := true, false
	if _, err := s.Approve(t.Context(), "pt", "0000", &yes); err == nil {
		t.Fatal("autorizou um perfil desconhecido")
	}
	id := p["id"].(string)
	if _, err := s.Approve(t.Context(), "pt", id, &yes); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", func() bool { return state(t, s) == "registered" })

	// cartao trocado a mao: o perfil novo fica parado, e o antigo sai da lista de em uso
	chip.swap(chipB)
	wait(t, "perfil B parado", func() bool { p := current(t, s); return state(t, s) == "blocked" && p["tail"] == "1245" })
	if _, err := os.Stat(s.run); err == nil {
		t.Fatal("os programas do perfil antigo continuam")
	}
	if _, err := s.Approve(t.Context(), "pt", current(t, s)["id"].(string), &no); err != nil {
		t.Fatal(err)
	}
	wait(t, "perfil B recusado", func() bool { return line(t, s)["code"] == "profile_denied" })

	// de volta ao autorizado: registra sozinho, inclusive depois de o painel reiniciar
	chip.swap(chipA)
	wait(t, "volta sem perguntar", func() bool { return state(t, s) == "registered" })
	if n := New(filepath.Dir(s.cfgPath), s.d); !n.cfg.Profiles["8901112345678901234"].Allow || len(n.cfg.Profiles) != 2 {
		t.Fatal("a autorizacao nao foi guardada")
	}
	s.Learn(map[string]string{"890111234567890123": "Meu chip"})
	if current(t, s)["name"] != "Meu chip" {
		t.Fatal(current(t, s))
	}
	if _, err := s.Approve(t.Context(), "pt", id, nil); err != nil {
		t.Fatal(err)
	}
	wait(t, "esquecido volta a perguntar", func() bool { return line(t, s)["code"] == "profile_new" })
}

func TestHoldSignsOffBeforeTheSwitch(t *testing.T) {
	s, chip := started(t)
	s.cfg.Profiles = map[string]approval{"8901112345678901234": {Allow: true}, "8901112345678901245": {Allow: true}}
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", func() bool { return state(t, s) == "registered" })
	s.Hold("8901112345678901234")() // o mesmo perfil nao derruba nada antes da hora
	wait(t, "linha registrada", func() bool { return state(t, s) == "registered" })
	back := s.HoldNetwork()
	if state(t, s) != "off" {
		t.Fatal("a linha continuou ligada na mudanca de rede")
	}
	nested := s.HoldNetwork()
	back()
	if state(t, s) != "off" {
		t.Fatal("voltou com outra mudanca em andamento")
	}
	nested()
	wait(t, "linha de volta depois da rede", func() bool { return state(t, s) == "registered" })

	back = s.Hold("8901112345678901245")
	if _, err := os.Stat(s.run); err == nil || state(t, s) != "off" {
		t.Fatal("a linha nao saiu antes da troca")
	}
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil || state(t, s) != "off" {
		t.Fatal("ligou no meio da troca")
	}
	chip.swap(chipB)
	back()
	wait(t, "linha nova", func() bool { return state(t, s) == "registered" && current(t, s)["tail"] == "1245" })
}

func TestWaitsForInternet(t *testing.T) {
	s, _ := started(t)
	s.cfg.Profiles = map[string]approval{"8901112345678901234": {Allow: true}}
	var err error = errors.New("sem rede")
	found := false
	s.lookup = func(context.Context, string) (bool, error) { s.mu.Lock(); defer s.mu.Unlock(); return found, err }
	if _, e := s.Configure(t.Context(), "pt", on(true)); e != nil {
		t.Fatal(e)
	}
	wait(t, "sem internet", func() bool { return line(t, s)["code"] == "no_internet" })
	s.mu.Lock()
	err = nil
	s.mu.Unlock()
	wait(t, "operadora sem servidor", func() bool { return line(t, s)["code"] == "no_server" })
	s.mu.Lock()
	found = true
	s.mu.Unlock()
	wait(t, "linha registrada", func() bool { return state(t, s) == "registered" })
}

func TestModemIMS(t *testing.T) {
	s, chip := started(t)
	s.cfg.Profiles = map[string]approval{"8901112345678901234": {Allow: true}}
	chip.ims = true
	ims := func() bool { v, _ := chip.getIMS(); return v }
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", func() bool { return state(t, s) == "registered" })
	time.Sleep(200 * time.Millisecond)
	if !ims() {
		t.Fatal("mexeu no IMS sem a opcao")
	}
	yes, no := true, false
	if _, err := s.Configure(t.Context(), "pt", Options{IMSOff: &yes}); err != nil {
		t.Fatal(err)
	}
	wait(t, "IMS desligado", func() bool { return !ims() && s.Status(t.Context(), "pt")["ims_changed"] == true })
	chip.swap(chipB) // perfil sem autorizacao: o telefone analogico volta a funcionar
	wait(t, "IMS de volta", ims)
	chip.swap(chipA)
	wait(t, "IMS desligado de novo", func() bool { return !ims() })
	if _, err := s.Configure(t.Context(), "pt", Options{IMSOff: &no}); err != nil {
		t.Fatal(err)
	}
	wait(t, "opcao desligada devolve", ims)
	if _, err := s.Configure(t.Context(), "pt", Options{IMSOff: &yes}); err != nil {
		t.Fatal(err)
	}
	wait(t, "IMS desligado", func() bool { return !ims() })
	s.Close() // o painel sai
	if !ims() || s.cfg.IMSSaved {
		t.Fatal("o painel saiu sem devolver o IMS")
	}
}

// Quem ja usa o modem com o VoLTE desligado continua assim.
func TestModemIMSAlreadyOff(t *testing.T) {
	s, chip := started(t)
	s.cfg.Profiles = map[string]approval{"8901112345678901234": {Allow: true}}
	yes := true
	if _, err := s.Configure(t.Context(), "pt", Options{Enabled: &yes, IMSOff: &yes}); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", func() bool { return state(t, s) == "registered" })
	time.Sleep(200 * time.Millisecond)
	s.Close()
	if len(chip.sets) != 0 {
		t.Fatal("mexeu em um IMS que ja estava desligado")
	}
}

// Chip retirado: a linha nao pode continuar registrada sem ele. Uma falha curta de leitura nao derruba nada.
func TestSIMRemoved(t *testing.T) {
	s, chip := started(t)
	s.cfg.Profiles = map[string]approval{"8901112345678901234": {Allow: true}}
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", func() bool { return state(t, s) == "registered" })
	restarts := s.Status(t.Context(), "pt")["restarts"]
	chip.swap("")
	time.Sleep(200 * time.Millisecond)
	chip.swap(chipA)
	time.Sleep(600 * time.Millisecond)
	if state(t, s) != "registered" || s.Status(t.Context(), "pt")["restarts"] != restarts {
		t.Fatal("uma falha curta derrubou a linha")
	}
	chip.swap("")
	wait(t, "baixa sem o chip", func() bool { return line(t, s)["code"] == "sim_unreadable" })
	if _, err := os.Stat(s.run); err == nil || current(t, s) != nil {
		t.Fatal("a linha continua sem o chip")
	}
	chip.swap(chipA)
	wait(t, "volta com o chip", func() bool { return state(t, s) == "registered" })
}
