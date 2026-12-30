package telegram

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

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for range 400 {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("nao aconteceu: ", what)
}

func TestSetupPairsOnlyWithCode(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	w.start()
	if _, err := s.Setup("en", "abc"); err == nil || !strings.Contains(err.Error(), "BotFather token") {
		t.Fatal(err)
	}
	o, err := s.Setup("en", " "+token+"\n")
	if err != nil || o["configured"] != false {
		t.Fatal(o, err)
	}
	p := o["pairing"].(M)
	if p["link"] != "https://t.me/teste_bot?start="+p["code"].(string) {
		t.Fatal(p)
	}
	w.sayAs(7, "private", 7, "/start ERRADO", time.Now())
	w.sayAs(7, "group", 7, "/start "+p["code"].(string), time.Now())
	time.Sleep(60 * time.Millisecond)
	if s.Status("en")["configured"] != false {
		t.Fatal("vinculou sem o codigo")
	}
	w.say("/start " + p["code"].(string))
	w.wait("only you control this bot. See /help")
	st := s.Status("en")
	if st["configured"] != true || st["running"] != true || st["pairing"] != nil || st["lang"] != Lang("en") {
		t.Fatal(st)
	}
	if b, _ := json.Marshal(st); strings.Contains(string(b), token[10:]) {
		t.Fatal("o estado mostra o token")
	}
	w.say("/status")
	w.wait("Signal: good")
	// Trocar de dono com o token salvo; desistir devolve o bot ao dono atual.
	if o, err = s.Setup("en", ""); err != nil || o["running"] != false {
		t.Fatal(o, err)
	}
	if o = s.Cancel("en"); o["running"] != true || o["pairing"] != nil {
		t.Fatal(o)
	}
	w.say("/temp")
	w.wait("Hottest point: 60")
	if o, err = s.Unlink("en"); err != nil || o["configured"] != false || o["running"] != false {
		t.Fatal(o, err)
	}
	if b, _ := os.ReadFile(s.st.path()); strings.Contains(string(b), token[10:]) {
		t.Fatal("o token ficou no arquivo")
	}
}

func TestEnglish(t *testing.T) {
	w := newWorld(t)
	w.lang = "en"
	w.boot()
	pt := []string{"ção", "ções", "ã", "ê", "Não", "Modo", "Banda", "Sinal", "Ventoinha", "Avisos", "Desligar", "ativo", "roteador", "painel", "Escolha"}
	for _, c := range [][2]string{{"/help", "/reboot: Restart the network"}, {"/ajuda", "NX620v commands"}, {"/status", "Uptime: 25 h 0 min"}, {"/signal", "Band: N78"}, {"/temp", "Fan: 3000 rpm"},
		{"/usage", "Downloaded: 2.50 GB"}, {"/esim", ", active"}, {"/mode", "Now: Automatic (5G, 4G and 3G)"}, {"/5g", "5G SA and NSA"}, {"/bands", "/bands 4g all"}, {"/bands 4g 99", "does not accept band 99"},
		{"/undo", "no network change"}, {"/fan", "Fan: unknown mode"}, {"/led", "LED is off"}, {"/sms", "Show the SMS text here?"}, {"/reboot", "What should I restart?"}, {"/alerts", "above 90 °C: on"}, {"/xyz", "See /help"}} {
		w.say(c[0])
		w.wait(c[1])
	}
	w.say("/mode")
	w.wait("Choose another")
	w.tap("4G only")
	w.wait("Switch to: 4G only?")
	w.tap("Confirm")
	w.wait("The internet is back with: 4G only.\n\nIPv4: 100.70.1.3 (shared by the carrier, CGNAT)")
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range w.all {
		for _, p := range pt {
			if strings.Contains(s, p) {
				t.Errorf("portugues (%q) em: %q", p, s)
			}
		}
	}
	for _, k := range w.rows {
		for _, r := range k {
			for _, b := range r {
				for _, p := range pt {
					if strings.Contains(b.Text, p) {
						t.Errorf("portugues no botao %q", b.Text)
					}
				}
			}
		}
	}
}

func TestStaleOrderIsReported(t *testing.T) {
	w := newWorld(t).boot()
	w.sayAs(owner, "private", owner, "/reiniciar", time.Now().Add(-time.Hour))
	w.sayAs(7, "private", 7, "/status", time.Now().Add(-time.Hour))
	w.wait("Ignorei o que você pediu")
	time.Sleep(50 * time.Millisecond)
	if w.has("O que reiniciar") > 0 || w.has("Ignorei") != 1 {
		t.Fatalf("%q", w.all)
	}
}

// Um erro interno no meio da mudanca nao derruba o painel nem cancela o retorno.
func TestPanicStillReverts(t *testing.T) {
	w := newWorld(t)
	w.dead = func(w *world) bool { return w.rat == 3 }
	w.boot()
	w.say("/modo")
	w.wait("Escolha outro")
	w.tap("Só 4G")
	w.wait("Mudar para")
	w.mu.Lock()
	w.boom = true
	w.mu.Unlock()
	w.tap("Confirmar")
	w.wait("Voltei para: Automático")
	w.noPending()
	if w.bot.busy.Load() {
		t.Fatal("estado errado")
	}
	w.say("/status")
	w.wait("Sinal: bom")
}

func TestKeepRestarts(t *testing.T) {
	b, n := &Bot{t: timing{probe: time.Millisecond}}, 0
	b.keep(context.Background(), "teste", 3, func(context.Context) {
		if n++; n < 3 {
			panic("simulado")
		}
	})
	if n != 3 {
		t.Fatal(n)
	}
}

func TestConfigure(t *testing.T) {
	w := newWorld(t).boot()
	bad, off, on, en := 200.0, false, true, "en"
	if _, err := w.svc.Configure("en", Options{TempMax: &bad}); !errors.As(err, new(UserError)) {
		t.Fatal(err)
	}
	o, err := w.svc.Configure("pt", Options{Lang: &en, Alerts: &off})
	if err != nil || o["lang"] != Lang("en") || o["alerts"] != false || o["sms_alert"] != true {
		t.Fatal(o, err)
	}
	waitFor(t, "comandos em ingles", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return strings.Contains(strings.Join(w.menus, ""), "Router summary")
	})
	w.say("/temp")
	w.wait("Hottest point")
	if o, err = w.svc.Configure("en", Options{Enabled: &off}); err != nil || o["running"] != false {
		t.Fatal(o, err)
	}
	w.say("/status")
	time.Sleep(60 * time.Millisecond)
	if w.has("Uptime") > 0 {
		t.Fatal("respondeu desligado")
	}
	if o, err = w.svc.Configure("en", Options{Enabled: &on}); err != nil || o["running"] != true {
		t.Fatal(o, err)
	}
	w.wait("Uptime")
	if err := w.svc.Test(context.Background(), "en"); err != nil {
		t.Fatal(err)
	}
	w.wait("Panel test")
}

func TestImportOldBot(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	if err := os.Mkdir(s.old, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.old, "config.json")
	if err := os.WriteFile(file, []byte(`{"token":"`+token+`","pin":"123456","panel":"http://127.0.0.1:8620","owner":42,"alerts":false,"temp_max":80,"sms_alert":true,"sms_text":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ran := []string{}
	fail := errors.New("falhou")
	s.oldRun = func(a string) error {
		ran = append(ran, a)
		if a == "stop" {
			return fail
		}
		return nil
	}
	w.start()
	if s.Status("pt")["importable"] != true {
		t.Fatal("nao viu o nx-bot")
	}
	if _, err := s.Import("en"); err == nil || s.st.Get().configured() {
		t.Fatal("importou com o antigo ligado")
	}
	fail = nil
	o, err := s.Import("en")
	if err != nil || o["running"] != true || o["importable"] != false || strings.Join(ran, " ") != "status stop status stop" {
		t.Fatal(o, err, ran)
	}
	w.wait("I now run inside the panel")
	c := s.st.Get()
	if c.Owner != 42 || c.Alerts || c.TempMax != 80 || !c.SMSText || c.Lang != "en" {
		t.Fatal(c.Owner, c.Alerts, c.TempMax, c.SMSText, c.Lang)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("o nx-bot antigo ainda poderia ligar")
	}
	waitFor(t, "nome do bot", func() bool { return s.st.Get().Username == "teste_bot" })
	w.say("/temp")
	w.wait("Hottest")
	if n := s.Status("en")["owner_name"]; n != "Teste" {
		t.Fatal(n)
	}
}

func TestExplain(t *testing.T) {
	for code, want := range map[int]string{401: "rejected the token", 409: "Another program", 0: "No connection"} {
		var err error = &tgError{Code: code, Text: "x"}
		if code == 0 {
			err = context.DeadlineExceeded
		}
		if got := explain("en", err); !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
}
