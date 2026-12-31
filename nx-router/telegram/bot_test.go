package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const owner = int64(42)
const token = "123456789:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// world simula o Telegram, o painel e a internet, que cai conforme o ajuste.
type world struct {
	t      *testing.T
	mu     sync.Mutex
	queue  []Update
	next   int64
	sent   []string // ainda nao conferidas
	all    []string
	rows   [][][]Button
	calls  []string
	rat    float64
	iccid  string
	lte    []any
	nr     []any
	uptime float64
	peak   float64
	sms    string
	dead   func(w *world) bool // internet fora neste estado?
	fail   int                 // codigo HTTP que o painel devolve aos ajustes
	apply  bool                // com fail: o ajuste entrou mesmo assim
	menus  []string
	stuck  bool // a proxima consulta nunca responde
	boom   bool // o painel quebra ao aplicar
	lang   Lang
	svc    *Service
	led    bool
	ahead  time.Duration // quanto o Telegram esta adiante do relogio local
	late   time.Duration
	bot    *Bot
	cancel context.CancelFunc
	tg     *httptest.Server
	dir    string
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, rat: 21, iccid: "8955000000000000001", lte: []any{"B1", "B3", "B7", "B28"}, nr: []any{"N1", "N78"}, uptime: 90000, peak: 60,
		sms: `{"messages":[],"sources":{"modem":"ok","vowifi":"off"}}`, dead: func(*world) bool { return false }, dir: t.TempDir(), lang: "pt", late: time.Minute}
	w.tg = httptest.NewServer(http.HandlerFunc(w.telegram))
	t.Cleanup(func() { w.halt(); w.tg.Close() })
	return w
}

func (w *world) service() *Service {
	s := New(w.dir, http.HandlerFunc(w.nx), func() {})
	s.api, s.old = w.tg.URL, filepath.Join(w.dir, "nx-bot")
	s.t = timing{revert: 400 * time.Millisecond, settle: 10 * time.Millisecond, probe: 20 * time.Millisecond,
		sms: 30 * time.Millisecond, telemetry: 30 * time.Millisecond, ticket: time.Minute, late: w.late}
	s.zone = func() *time.Location { return time.FixedZone("", -3*3600) }
	w.svc = s
	return s
}

func (w *world) start() *world {
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	w.svc.Start(ctx)
	w.bot = w.svc.bot
	return w
}

func (w *world) boot() *world {
	if err := w.service().st.Update(func(c *Config) { c.Token, c.Owner, c.Username, c.Lang = token, owner, "teste_bot", w.lang }); err != nil {
		w.t.Fatal(err)
	}
	return w.start()
}

func (w *world) halt() {
	if w.cancel != nil {
		w.cancel()
		w.svc.mu.Lock()
		w.svc.stopLocked()
		w.svc.mu.Unlock()
		w.cancel = nil
	}
}

func (w *world) telegram(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	if w.dead(w) {
		w.mu.Unlock()
		panic(http.ErrAbortHandler)
	}
	defer w.mu.Unlock()
	var in M
	_ = json.NewDecoder(r.Body).Decode(&in)
	var out any = true
	rw.Header().Set("Date", time.Now().Add(w.ahead).UTC().Format(http.TimeFormat))
	switch filepath.Base(r.URL.Path) {
	case "getMe":
		out = M{"id": 1, "username": "teste_bot"}
	case "getUpdates":
		if w.stuck {
			w.stuck = false
			w.mu.Unlock()
			<-r.Context().Done()
			w.mu.Lock()
			return
		}
		off, _ := num(in["offset"])
		l := []Update{}
		for _, u := range w.queue {
			if u.ID >= int64(off) {
				l = append(l, u)
			}
		}
		w.queue = l
		out = l
		if len(l) == 0 {
			w.mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			w.mu.Lock()
		}
	case "setMyCommands":
		b, _ := json.Marshal(in)
		w.menus = append(w.menus, string(b))
	case "sendMessage":
		w.sent, w.all = append(w.sent, str(in["text"])), append(w.all, str(in["text"]))
		var m struct {
			R struct {
				K [][]Button `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		b, _ := json.Marshal(in)
		_ = json.Unmarshal(b, &m)
		w.rows = append(w.rows, m.R.K)
	}
	_ = json.NewEncoder(rw).Encode(M{"ok": true, "result": out})
}

func (w *world) nx(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var in M
	_ = json.NewDecoder(r.Body).Decode(&in)
	reply := func(c int, v any) { rw.WriteHeader(c); _ = json.NewEncoder(rw).Encode(v) }
	if r.Method == "POST" {
		b, _ := json.Marshal(in)
		w.calls = append(w.calls, r.URL.RequestURI()+" "+string(b))
	}
	change := func(f func()) {
		if w.fail == 0 || w.apply {
			f()
		}
		if w.boom {
			w.boom = false
			panic("simulado")
		}
		if w.fail != 0 {
			reply(w.fail, M{"detail": "falha simulada"})
			return
		}
		reply(200, M{"ok": true})
	}
	switch r.URL.Path {
	case "/api/telemetry":
		ip := "100.70.1." + str(w.rat) // muda com a rede
		reply(200, M{"ipv4": ip, "ipv6": "2804:db8::1", "tech_badge": "5G SA", "rat_pref": w.rat, "rat_pref_name": "modo " + str(w.rat), "e5g_opt": 7,
			"bands": M{"lte": w.lte, "nr": w.nr}, "serving": M{"operator": "Vivo", "rsrp": -88.5, "band": "N78"},
			"fan": M{"peak_temp": w.peak, "rpm": 3000}, "system": M{"uptime_sec": w.uptime, "rx_bytes": 2.5e9, "tx_bytes": 3e8}})
	case "/api/bootstrap":
		reply(200, M{"settings": M{"status_led_phone": map[bool]string{true: "1", false: "0"}[w.led]}, "supported_bands": M{"lte": []int{1, 3, 7, 28}, "nr": []int{1, 78}}})
	case "/api/esim/info":
		p := []M{}
		for i, n := range []string{"Vivo", "Algar"} {
			id := fmt.Sprintf("895500000000000000%d", i+1)
			p = append(p, M{"iccid": id, "name": n, "nickname": "", "active": id == w.iccid})
		}
		reply(200, M{"profiles": p})
	case "/api/sms/inbox":
		var box M
		_ = json.Unmarshal([]byte(w.sms), &box)
		reply(200, box)
	case "/api/esim/enable":
		change(func() { w.iccid = str(in["iccid"]) })
	case "/api/radio/rat":
		change(func() { w.rat = map[string]float64{"4g": 3, "5g": 15, "5g4g": 19, "5g4g3g": 21}[str(in["mode"])] })
	case "/api/eng/at":
		change(func() { fmt.Sscanf(str(in["cmd"]), "AT+ERAT=%g", &w.rat) })
	case "/api/radio/lock-bands":
		change(func() {
			if l := list(in["lte"]); l != nil {
				w.lte = l
			}
			if l := list(in["nr"]); l != nil {
				w.nr = l
			}
		})
	case "/api/settings":
		change(func() { w.led = in["status_led_phone"] == true })
	default:
		change(func() {})
	}
}

func (w *world) say(text string) { w.sayAs(owner, "private", owner, text, time.Now()) }

func (w *world) sayAs(from int64, kind string, chat int64, text string, when time.Time) {
	m := &Message{ID: 1, Date: when.Unix(), From: &User{ID: from, Name: "Teste"}, Text: text}
	m.Chat.ID, m.Chat.Type = chat, kind
	w.mu.Lock()
	defer w.mu.Unlock()
	w.next++
	w.queue = append(w.queue, Update{ID: w.next, Message: m})
}

// tap aperta o botao mais recente com esse texto e devolve o codigo dele.
func (w *world) tap(label string) string {
	w.t.Helper()
	w.mu.Lock()
	data := ""
	for _, k := range w.rows {
		for _, r := range k {
			for _, b := range r {
				if strings.HasPrefix(b.Text, label) {
					data = b.Data
				}
			}
		}
	}
	w.mu.Unlock()
	if data == "" {
		w.t.Fatalf("botao %q nao apareceu; mensagens: %q", label, w.sent)
	}
	w.press(owner, data)
	return data
}

func (w *world) press(from int64, data string) {
	m := &Message{ID: 9}
	m.Chat.ID, m.Chat.Type = from, "private"
	raw, _ := json.Marshal(M{"id": "q", "from": User{ID: from}, "message": m, "data": data})
	w.mu.Lock()
	defer w.mu.Unlock()
	w.next++
	u := Update{ID: w.next}
	_ = json.Unmarshal([]byte(`{"callback_query":`+string(raw)+`}`), &u)
	w.queue = append(w.queue, u)
}

func (w *world) wait(text string) {
	w.t.Helper()
	for range 400 {
		w.mu.Lock()
		for i, s := range w.sent {
			if strings.Contains(s, text) {
				w.sent, w.rows = w.sent[i:], w.rows[i:]
				w.sent[0] = strings.Replace(s, text, "<visto>", 1)
				w.mu.Unlock()
				return
			}
		}
		w.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatalf("faltou %q; mensagens: %q", text, w.sent)
}

func (w *world) has(s string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range append(append([]string{}, w.calls...), w.all...) {
		if strings.Contains(c, s) {
			n++
		}
	}
	return
}

func (w *world) noPending() {
	w.t.Helper()
	for range 100 {
		if _, err := os.Stat(filepath.Join(w.dir, "telegram-pending.json")); err != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatal("telegram-pending.json ficou para tras")
}

func TestReadings(t *testing.T) {
	w := newWorld(t).boot()
	for cmd, want := range map[string]string{"/status": "Vivo, 5G SA", "/sinal@teste_bot": "bom (-88.5 dBm)", "/temp": "60 °C", "/ip": "IPv4: 100.70.1.21 (compartilhado pela operadora, CGNAT)\nIPv6: 2804:db8::1", "/consumo": "2,50 GB", "/ajuda": "/desfazer", "/xyz": "Não conheço"} {
		w.say(cmd)
		w.wait(want)
	}
}

func TestOnlyOwner(t *testing.T) {
	w := newWorld(t).boot()
	w.sayAs(7, "private", 7, "/status", time.Now())
	w.sayAs(owner, "group", -100, "/status", time.Now())
	w.press(7, "v:status")
	w.say("/ajuda")
	w.wait("Comandos do NX620v")
	if w.has("Vivo") > 0 || len(w.sent) != 1 {
		t.Fatalf("respondeu a quem nao devia: %q", w.sent)
	}
}

func TestChangeKept(t *testing.T) {
	w := newWorld(t).boot()
	w.say("/esim")
	w.wait("Perfis de eSIM")
	w.tap("Algar")
	w.wait("Mudar para: Algar")
	if w.has("/api/esim/enable") != 0 {
		t.Fatal("trocou sem confirmar")
	}
	data := w.tap("Confirmar")
	w.wait("A internet voltou com: Algar")
	w.noPending()
	w.press(owner, data) // o mesmo toque de novo nao repete
	w.say("/ajuda")
	w.wait("Comandos do")
	if n := w.has("/api/esim/enable"); n != 1 {
		t.Fatalf("trocas: %d", n)
	}
	w.say("/desfazer")
	w.wait("Mudar para: Vivo")
	w.tap("Confirmar")
	w.wait("A internet voltou com: Vivo")
}

func TestChangeReverted(t *testing.T) {
	for name, c := range map[string]struct {
		cmd, pick string
		dead      func(*world) bool
		ok        func(*world) bool
	}{
		"esim":   {"/esim", "Algar", func(w *world) bool { return w.iccid != "8955000000000000001" }, func(w *world) bool { return w.iccid == "8955000000000000001" }},
		"modo":   {"/modo", "Só 5G", func(w *world) bool { return w.rat == 15 }, func(w *world) bool { return w.rat == 21 }},
		"bandas": {"/bandas 4g 28", "", func(w *world) bool { return len(w.lte) == 1 }, func(w *world) bool { return len(w.lte) == 4 && len(w.nr) == 2 }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.dead = c.dead
			w.boot()
			w.say(c.cmd)
			if c.pick != "" {
				w.wait("")
				time.Sleep(50 * time.Millisecond)
				w.tap(c.pick)
			}
			w.wait("Mudar para:")
			w.tap("Confirmar")
			w.wait("A internet não voltou")
			w.mu.Lock()
			if !c.ok(w) {
				t.Error("nao voltou ao ajuste anterior")
			}
			w.mu.Unlock()
			w.noPending()
		})
	}
}

func TestRevertUnusualMode(t *testing.T) { // modo com 2G, sem nome na API do painel
	w := newWorld(t)
	w.rat = 20
	w.dead = func(w *world) bool { return w.rat == 3 }
	w.boot()
	w.say("/modo")
	w.wait("Agora: ")
	w.tap("Só 4G")
	w.wait("Mudar para")
	w.tap("Confirmar")
	w.wait("A internet não voltou")
	if w.has("AT+ERAT=20") == 0 || w.has("/api/radio/cycle") == 0 {
		t.Fatalf("%q", w.calls)
	}
}

func TestRejectedAndFailed(t *testing.T) {
	w := newWorld(t)
	w.fail = 400
	w.boot()
	w.say("/bandas 5g 78")
	w.wait("Mudar para")
	w.tap("Confirmar")
	w.wait("Nada foi alterado: falha simulada")
	w.noPending()
	// 502: o painel falhou, mas o ajuste pode ter entrado e derrubado a rede
	w.mu.Lock()
	w.fail, w.apply = 502, true
	w.dead = func(w *world) bool {
		if len(w.nr) == 1 {
			w.fail = 0
			return true
		}
		return false
	}
	w.mu.Unlock()
	w.say("/bandas 5g 78")
	w.wait("Mudar para")
	w.tap("Confirmar")
	w.wait("A internet não voltou")
}

func TestResumeAfterCrash(t *testing.T) {
	w := newWorld(t)
	w.rat = 15
	w.dead = func(w *world) bool { return w.rat == 15 }
	if err := writeJSON(filepath.Join(w.dir, "telegram-pending.json"), Pending{New: Change{Kind: "rat", Value: "15", Label: "Só 5G"}, Old: Change{Kind: "rat", Value: "21", Label: "Automático"}}); err != nil {
		t.Fatal(err)
	}
	w.boot()
	w.wait("Voltei para: Automático")
	w.noPending()
}

func TestStopDuringChangeKeepsPending(t *testing.T) {
	w := newWorld(t)
	w.dead = func(w *world) bool { return w.rat == 15 }
	w.boot()
	w.bot.t.revert = time.Hour
	w.say("/modo")
	w.wait("Agora: ")
	w.tap("Só 5G")
	w.wait("Mudar para")
	w.tap("Confirmar")
	for range 200 {
		if w.has("/api/radio/rat") > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.halt()
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(w.dir, "telegram-pending.json")); err != nil {
		t.Fatal("perdeu o retorno pendente")
	}
	w.boot()
	w.wait("Voltei para")
}

func TestBandInput(t *testing.T) {
	w := newWorld(t).boot()
	for in, want := range map[string]string{"/bandas 4g 3,99": "não aceita a banda 99", "/bandas 4g": "Para escolher", "/bandas 6g 1": "Para escolher",
		"/bandas 4g ,": "Para escolher", "/bandas 4g todas": "bandas 4G 1, 3, 7, 28", "/bandas 5G n78": "bandas 5G 78"} {
		w.say(in)
		w.wait(want)
	}
}

func TestAlerts(t *testing.T) {
	w := newWorld(t)
	w.uptime = 120
	w.sms = `{"messages":[{"ids":["m:1"],"via":["modem"],"peer":"100","text":"antigo","time":"t1"}],"sources":{"modem":"ok","vowifi":"ok"}}`
	w.boot()
	w.wait("O roteador ligou há 2 min")
	time.Sleep(100 * time.Millisecond)
	if w.has("Chegou") > 0 {
		t.Fatal("avisou de SMS antigo")
	}
	w.mu.Lock()
	w.peak = 95
	w.sms = `{"messages":[{"ids":["v:2"],"via":["vowifi"],"peer":"100","text":"codigo secreto","time":"t2"},{"ids":["m:1"],"via":["modem"],"peer":"100","text":"antigo","time":"t1"}],"sources":{"modem":"ok","vowifi":"ok"}}`
	w.mu.Unlock()
	w.wait("Temperatura alta: 95")
	for range 100 {
		if w.has("Chegou um SMS") > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if w.has("Chegou um SMS") != 1 || w.has("secreto") > 0 {
		t.Fatalf("%q", w.sent)
	}
	w.say("/sms")
	w.wait("Mostrar o texto dos SMS aqui?")
	if w.has("secreto") > 0 {
		t.Fatal("mostrou o SMS sem confirmar")
	}
	w.tap("Confirmar")
	w.wait("codigo secreto")
}

func TestFullSMS(t *testing.T) {
	w := newWorld(t)
	inbox := func(l ...string) {
		all := []string{}
		for _, id := range l {
			all = append(all, `{"ids":["m:`+id+`"],"via":["modem"],"peer":"100","text":"texto `+id+`","time":"t`+id+`"}`)
		}
		w.mu.Lock()
		w.sms = `{"messages":[` + strings.Join(all, ",") + `],"sources":{"modem":"ok","vowifi":"off"}}`
		w.mu.Unlock()
	}
	inbox("1")
	w.boot()
	time.Sleep(150 * time.Millisecond) // a primeira leitura so marca o que ja estava na caixa
	inbox("2", "1")
	w.wait("Chegou um SMS")
	w.say("/avisos")
	w.wait("só o aviso, sem o texto")
	w.tap("SMS: completo")
	w.wait("códigos de banco")
	if w.bot.st.Get().SMSPush {
		t.Fatal("ligou antes de confirmar")
	}
	w.tap("Confirmar")
	w.wait("Chegada de SMS: mensagem completa")
	inbox("4", "3", "2", "1")
	w.wait("De 100, t4:\ntexto 4")
	if w.has("De 100, t3:\ntexto 3") != 1 || w.has("texto 1") > 0 || w.has("texto 2") > 0 {
		t.Fatalf("%q", w.sent)
	}
	w.say("/avisos")
	w.wait("mensagem completa")
	w.tap("SMS: só aviso")
	w.wait("Chegada de SMS: só o aviso")
	inbox("5", "4", "3", "2", "1")
	time.Sleep(200 * time.Millisecond)
	if w.has("texto 5") > 0 || w.has("Chegou um SMS") != 2 {
		t.Fatalf("%q", w.sent)
	}
}

// Quem desliga a opcao com um SMS ainda na fila nao recebe o texto dele.
func TestQueuedSMSRespectsSwitch(t *testing.T) {
	for _, on := range []bool{true, false} {
		w := newWorld(t).boot()
		if err := w.bot.st.Update(func(c *Config) { c.SMSPush = on }); err != nil {
			t.Fatal(err)
		}
		if err := w.bot.deliver(context.Background(), notice{text: "segredo", at: time.Now(), sms: true}); err != nil {
			t.Fatal(err)
		}
		if (w.has("segredo") == 1) != on || (w.has("Chegou um SMS") == 1) == on {
			t.Fatalf("%v %q", on, w.sent)
		}
	}
}

func TestLEDAndReboot(t *testing.T) {
	w := newWorld(t).boot()
	w.say("/led")
	w.wait("está apagado")
	w.tap("Acender")
	w.wait("LED aceso")
	w.say("/led")
	w.wait("está aceso")
	w.tap("Apagar")
	w.wait("LED apagado")
	w.say("/reiniciar")
	w.wait("O que reiniciar")
	w.tap("O roteador inteiro")
	w.wait("ATENÇÃO")
	if w.has("power") != 0 {
		t.Fatal("reiniciou sem confirmar")
	}
	w.tap("Cancelar")
	w.wait("Cancelado")
	if w.has("power") != 0 {
		t.Fatal("reiniciou depois de cancelar")
	}
}

func TestTokenNeverInErrors(t *testing.T) {
	_, err := newTelegram("http://127.0.0.1:1", token).Me(context.Background())
	if err == nil || strings.Contains(err.Error(), "AAAA") {
		t.Fatal(err)
	}
}

func TestFreshSMS(t *testing.T) {
	m := func(ids ...string) SMS { return SMS{IDs: ids} }
	seen := map[string]map[string]bool{}
	for i, c := range []struct {
		l      []SMS
		failed []string
		want   int
	}{
		{[]SMS{m("m:1")}, nil, 0},                                // primeira leitura
		{[]SMS{m("v:1"), m("m:1")}, nil, 1},                      // chegou pelo VoWiFi
		{[]SMS{m("m:2", "v:1"), m("m:1")}, nil, 0},               // a mesma, depois pelo modem
		{[]SMS{m("v:1")}, []string{"modem"}, 0},                  // o modem falhou
		{[]SMS{m("m:2", "v:1"), m("m:1")}, nil, 0},               // e voltou
		{[]SMS{m("m:2"), m("m:1")}, []string{"vowifi"}, 0},       // o VoWiFi falhou
		{[]SMS{m("m:3"), m("m:2", "v:1"), m("m:1")}, nil, 1},     // novo pelo modem
		{[]SMS{m("v:2"), m("v:3"), m("m:3")}, []string{"modem"}, 2}, // dois novos com o modem fora
	} {
		if n := len(freshSMS(seen, c.l, c.failed)); n != c.want {
			t.Fatal(i, n)
		}
	}
	if freshSMS(map[string]map[string]bool{}, []SMS{m("v:9")}, []string{"modem"}) != nil {
		t.Fatal("avisou de SMS antigo na primeira leitura")
	}
}
