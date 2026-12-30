package main

import (
	"bufio"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorded responde com o que foi gravado do Python; sem resposta gravada, devolve "ok".
type recorded struct {
	mu    sync.Mutex
	sim   simRouter
	sh    map[string]string
	dm    map[string]M
	esbp  map[string]string
	calls []string
}

func newRecorded(t *testing.T) *recorded {
	f, err := os.Open("testdata/parity.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, _ := gzip.NewReader(f)
	var cases []parityCase
	if err := json.NewDecoder(z).Decode(&cases); err != nil {
		t.Fatal(err)
	}
	r := &recorded{sh: map[string]string{}, dm: map[string]M{}, esbp: map[string]string{}}
	for _, c := range cases {
		for _, s := range c.Log {
			if s.Err != nil || c.Svc == "esim" {
				continue
			}
			if s.Dm != "" {
				var v M
				_ = json.Unmarshal(s.Out, &v)
				k := s.Dm + ":" + s.Op + ":" + text(s.Data["stack"])
				if _, ok := r.dm[k]; !ok {
					r.dm[k] = v
				}
			} else if _, ok := r.sh[s.Sh]; !ok {
				var v string
				_ = json.Unmarshal(s.Out, &v)
				r.sh[s.Sh] = v
			}
		}
	}
	old := randHex
	randHex = func() string { return "abcdef" }
	t.Cleanup(func() { randHex = old })
	return r
}

func (r *recorded) Run(script string, d time.Duration) (string, error) {
	if strings.Contains(script, "__B_UP__") {
		return r.sim.Run(script, d)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, script)
	if strings.Contains(script, "schedutil") && strings.Contains(script, "scaling_governor") {
		return "GOV=schedutil\nFREQ=2000000\n", nil
	}
	if strings.Contains(script, "disabling_hwnat") && strings.Contains(script, "echo 0") {
		return "disabling_hwnat=0\n", nil
	}
	if strings.Contains(script, "AT+ESBP=5,") || strings.Contains(script, "AT+ESBP=6,") {
		reSet := regexp.MustCompile(`AT\+ESBP=[56],"([^"]+)",(-?\d+)`)
		for _, m := range reSet.FindAllStringSubmatch(script, -1) {
			r.esbp[m[1]] = m[2]
		}
	}
	if (strings.Contains(script, "AT+ESBP=7,") || strings.Contains(script, "AT+ESBP=8,")) && len(r.esbp) > 0 {
		reGet := regexp.MustCompile(`AT\+ESBP=[78],"([^"]+)"`)
		ms := reGet.FindAllStringSubmatch(script, -1)
		if len(ms) > 0 {
			var o strings.Builder
			for i, m := range ms {
				v := r.esbp[m[1]]
				if v == "" {
					v = "0"
				}
				fmt.Fprintf(&o, "__ATB_%d__\n+ESBP: %s\nOK\n__ATE_%d__\n", i, v, i)
			}
			return o.String(), nil
		}
	}
	if v, ok := r.sh[script]; ok {
		return v, nil
	}
	if strings.Contains(script, "__ATB_") {
		var o strings.Builder
		for i := range strings.Count(script, `echo "__ATB_`) {
			fmt.Fprintf(&o, "__ATB_%d__\nOK\n__ATE_%d__\n", i, i)
		}
		return o.String(), nil
	}
	return "ok\n", nil
}

func (r *recorded) DM(oid, op string, f Fields) (M, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, fmt.Sprint("dm ", oid, ":", op, " ", f.M()))
	if v, ok := r.dm[oid+":"+op+":"+text(f.M()["stack"])]; ok {
		return clone(v), nil
	}
	return M{"success": true, "errorcode": float64(0), "data": M{}}, nil
}

func (r *recorded) Session(f func(dmFunc)) { f(r.DM) }

func (r *recorded) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.calls
	r.calls = nil
	return c
}

func newFull(t *testing.T) (*Server, *recorded, *httptest.Server) {
	r := newRecorded(t)
	s, _, h := newTest(t)
	n, err := NewServer(s.store, NewModem(r), r)
	if err != nil {
		t.Fatal(err)
	}
	n.modem.sleep = func(time.Duration) {}
	n.bootID = func() string { return "" }
	n.wg.eng = &fakeWGEngine{}
	h.Config.Handler = n.Handler()
	return n, r, h
}

func okJSON(t *testing.T, h *httptest.Server, method, path, body string) map[string]any {
	t.Helper()
	code, b := call(t, h, method, path, testPIN, body)
	var m map[string]any
	if err := json.Unmarshal([]byte(b), &m); err != nil || code != 200 {
		t.Fatalf("%s %s: %d %.300s", method, path, code, b)
	}
	return m
}

// TestTodasAsRotas confere que todas as rotas criticas da API estao registradas explicitamente no mux
// (sem cair no fallback generico 501 "/api/").
func TestTodasAsRotas(t *testing.T) {
	s, _, _ := newTest(t)
	mux := s.mux()
	required := [][2]string{
		// Core, auth, TLS & telemetry
		{"GET", "/api/auth/check"}, {"GET", "/api/tls/info"}, {"GET", "/api/tls/cert.pem"},
		{"GET", "/api/bootstrap"}, {"POST", "/api/settings"}, {"GET", "/api/telemetry"},
		{"GET", "/api/rf/calc"}, {"GET", "/api/app/update-check"},
		{"GET", "/api/boot-profile/status"}, {"POST", "/api/boot-profile/apply"}, {"POST", "/api/boot-profile/dismiss"},
		// Radio & presets
		{"POST", "/api/radio/lock-earfcn"}, {"POST", "/api/radio/lock-5g"}, {"POST", "/api/radio/lock-bands"},
		{"POST", "/api/radio/unlock"}, {"POST", "/api/radio/rat"}, {"POST", "/api/radio/5g-opt"},
		{"POST", "/api/radio/5g-sa"}, {"POST", "/api/radio/epratl"}, {"POST", "/api/radio/mimo"},
		{"GET", "/api/radio/rf-perf"}, {"POST", "/api/radio/rf-perf"}, {"POST", "/api/radio/fast-dormancy"},
		{"POST", "/api/radio/plmn"}, {"POST", "/api/radio/cycle"}, {"POST", "/api/radio/scan-bands"},
		{"GET", "/api/radio/scan-operators"}, {"GET", "/api/radio/apn-ia"}, {"POST", "/api/radio/apn-ia"},
		{"GET", "/api/presets"}, {"POST", "/api/presets"}, {"DELETE", "/api/presets/1"}, {"POST", "/api/presets/1/apply"},
		// SIM, SMS, USSD, eSIM
		{"GET", "/api/sim/info"}, {"GET", "/api/sim/ef"}, {"GET", "/api/sms/list"}, {"POST", "/api/sms/send"},
		{"POST", "/api/ussd/send"}, {"POST", "/api/voice"}, {"GET", "/api/gnss/test"},
		{"GET", "/api/esim/info"}, {"POST", "/api/esim/enable"}, {"POST", "/api/esim/delete"},
		{"POST", "/api/esim/nickname"}, {"GET", "/api/esim/lpac"}, {"GET", "/api/esim/notifications"},
		{"GET", "/api/esim/job"}, {"POST", "/api/esim/notifications/send"}, {"POST", "/api/esim/download"},
		{"POST", "/api/esim/download/decision"},
		// Wi-Fi 6 & 160 MHz E0
		{"GET", "/api/wifi/state"}, {"POST", "/api/wifi/radio"}, {"POST", "/api/wifi/ssid"},
		{"POST", "/api/wifi/iwpriv"}, {"POST", "/api/wifi/txpower-live"}, {"POST", "/api/wifi/survey"},
		{"POST", "/api/wifi/force-160"}, {"POST", "/api/wifi/revert-160-ram"}, {"POST", "/api/wifi/guard-160"},
		{"POST", "/api/wifi/diagnostic"},
		// Hardware, Fan, Privacy & System
		{"GET", "/api/fan/status"}, {"POST", "/api/fan/config"}, {"POST", "/api/fan/boot-reapply"},
		{"GET", "/api/hw/leds"}, {"POST", "/api/hw/leds"}, {"POST", "/api/hw/mobiledog"},
		{"GET", "/api/hw/hwnat"}, {"GET", "/api/hw/interfaces"}, {"GET", "/api/hw/wifi"},
		{"POST", "/api/hw/ssh-renew"}, {"GET", "/api/hw/pcap"},
		{"GET", "/api/suites/overview"}, {"POST", "/api/suites/cpu-governor"}, {"POST", "/api/suites/hwnat"},
		{"POST", "/api/suites/switch"}, {"POST", "/api/suites/wan-cfg"}, {"GET", "/api/suites/pdn"},
		{"POST", "/api/suites/pdn"}, {"POST", "/api/suites/cemode"}, {"POST", "/api/suites/cli"},
		{"POST", "/api/suites/diag"}, {"GET", "/api/suites/logs"}, {"POST", "/api/suites/power"},
		{"GET", "/api/suites/diag-stream"}, {"POST", "/api/suites/diag-stream"}, {"GET", "/api/suites/privacy"},
		{"POST", "/api/suites/privacy/disable"}, {"POST", "/api/suites/privacy/revert"},
		{"GET", "/api/suites/boot-reapply"}, {"POST", "/api/suites/boot-reapply"}, {"POST", "/api/suites/boot-reapply/run"},
		{"GET", "/api/suites/boot-all"}, {"POST", "/api/suites/boot-all"}, {"POST", "/api/suites/revert-all"},
		// Speedtest WAN/LAN, NetLoad & Anatel
		{"GET", "/api/speedtest/status"}, {"POST", "/api/speedtest/eula"}, {"POST", "/api/speedtest/install"},
		{"DELETE", "/api/speedtest/install"}, {"GET", "/api/speedtest/servers"}, {"POST", "/api/speedtest/servers/sync"},
		{"POST", "/api/speedtest/wan/start"}, {"POST", "/api/speedtest/lan/daemon"}, {"GET", "/api/speedtest/lan/ping"},
		{"GET", "/api/speedtest/lan/dl"}, {"POST", "/api/speedtest/lan/ul"}, {"POST", "/api/speedtest/lan/record"},
		{"POST", "/api/speedtest/lan/start"}, {"POST", "/api/speedtest/cancel"}, {"GET", "/api/speedtest/stream"},
		{"GET", "/api/speedtest/history"}, {"PATCH", "/api/speedtest/history/1"}, {"DELETE", "/api/speedtest/history/1"},
		{"DELETE", "/api/speedtest/history"}, {"GET", "/api/speedtest/history/export"},
		{"GET", "/api/speedtest/netload/servers"}, {"GET", "/api/speedtest/netload/status"},
		{"POST", "/api/speedtest/netload/start"}, {"POST", "/api/speedtest/netload/control"},
		{"POST", "/api/speedtest/netload/stop"}, {"POST", "/api/speedtest/netload/reset"},
		{"GET", "/api/anatel/status"}, {"POST", "/api/anatel/sync"}, {"GET", "/api/anatel/sites"}, {"GET", "/api/anatel/estimate"},
		// Starlink, Sessions & Engineering
		{"POST", "/api/starlink/activate"}, {"POST", "/api/starlink/restore"}, {"GET", "/api/starlink/status"},
		{"POST", "/api/starlink/trigger-pdn"}, {"GET", "/api/sessions"}, {"POST", "/api/sessions/start"},
		{"POST", "/api/sessions/stop"}, {"DELETE", "/api/sessions/1"}, {"GET", "/api/sessions/1/export"},
		{"GET", "/api/eng/ubus"}, {"POST", "/api/eng/tr181"}, {"POST", "/api/eng/at"}, {"POST", "/api/eng/esbp"},
	}
	for _, rt := range required {
		r := httptest.NewRequest(rt[0], rt[1], nil)
		_, pat := mux.Handler(r)
		if !strings.Contains(pat, "/api/") || strings.HasSuffix(pat, "/api/") {
			t.Errorf("rota ausente: %s %s (caiu em %q)", rt[0], rt[1], pat)
		}
	}
	t.Logf("%d rotas verificadas no mux Go", len(required))
}

func TestLeiturasPelaPagina(t *testing.T) {
	_, _, h := newFull(t)
	for path, key := range map[string]string{
		"/api/wifi/state": "primary_networks", "/api/suites/overview": "cpufreq", "/api/suites/privacy": "", "/api/suites/pdn": "", "/api/hw/leds": "leds",
		"/api/hw/wifi": "radios", "/api/hw/interfaces": "raw", "/api/hw/hwnat": "raw", "/api/radio/rf-perf": "", "/api/radio/apn-ia": "raw", "/api/radio/scan-operators": "raw",
		"/api/sim/info": "cpin", "/api/sim/ef": "raw", "/api/sms/list": "raw", "/api/gnss/test": "raw", "/api/fan/status": "gear", "/api/suites/boot-reapply": "",
		"/api/suites/boot-all": "boot_all", "/api/suites/diag-stream": "", "/api/suites/logs": "", "/api/starlink/status": "passes", "/api/sessions": "sessions",
		"/api/presets": "presets", "/api/esim/job": "job", "/api/esim/lpac": "installed", "/api/boot-profile/status": "pending", "/api/eng/ubus": "events",
	} {
		if m := okJSON(t, h, "GET", path, ""); key != "" {
			if _, ok := m[key]; !ok {
				t.Errorf("%s sem %q: %.200v", path, key, m)
			}
		}
	}
	if _, b := call(t, h, "GET", "/api/wifi/state", testPIN, ""); strings.Contains(b, "primaryPSK") {
		t.Error("a senha do Wi-Fi vazou para a pagina")
	}
}

func TestAlteracoesPelaPagina(t *testing.T) {
	s, r, h := newFull(t)
	has := func(what ...string) {
		t.Helper()
		all := strings.Join(r.take(), "\n")
		for _, w := range what {
			if !strings.Contains(all, w) {
				t.Errorf("nao mandou %q: %.600s", w, all)
			}
		}
	}
	okJSON(t, h, "POST", "/api/radio/lock-5g", `{"enable":true,"nrarfcn":640000,"pci":321,"band":78}`)
	has("AT+EMMCHLCK=0", "640000")
	okJSON(t, h, "POST", "/api/radio/mimo", `{"tech":"4g","mode":"2x2"}`)
	if s.store.S("boot_mimo_4g") != "2x2" {
		t.Error("MIMO nao ficou salvo para depois do reinicio")
	}
	r.take()
	if code, b := call(t, h, "POST", "/api/radio/lock-5g", testPIN, `{"enable":true,"nrarfcn":640000}`); code != 400 || len(r.take()) != 0 {
		t.Error("trava 5G incompleta mexeu no modem: ", code, b)
	}
	m := okJSON(t, h, "POST", "/api/presets", `{"name":"Meu","description":"d","config":{"type":"unlock","target_rat":"4g"}}`)
	id := m["id"]
	if m = okJSON(t, h, "POST", "/api/presets", `{"name":"MEU","config":{"type":"unlock","target_rat":"4g"}}`); m["id"] != id {
		t.Error("nome repetido criou outra predefinicao")
	}
	r.take()
	okJSON(t, h, "POST", fmt.Sprintf("/api/presets/%v/apply", id), "")
	has("AT+ERAT=")
	okJSON(t, h, "DELETE", fmt.Sprintf("/api/presets/%v", id), "")
	okJSON(t, h, "POST", "/api/suites/boot-all", `{"enabled":true}`)
	if m = okJSON(t, h, "GET", "/api/suites/boot-all", ""); m["boot_all"].(map[string]any)["all_enabled"] != true {
		t.Error("boot-all: ", m["boot_all"])
	}
	okJSON(t, h, "POST", "/api/fan/config", `{"mode":"manual","manual_gear":2}`)
	has("/lib/fan_speed set 2")
	m = okJSON(t, h, "POST", "/api/suites/revert-all", "")
	if m["ok"] != true || len(m["steps"].(map[string]any)) != 6 {
		t.Errorf("reverter tudo: %v", m["steps"])
	}
	has("killall -CONT thermal_engine", "AT+EGCELLLOCK=0", "5G Preferred", "HtBw=1", "schedutil", "FW_CHECK:so")
	if m["boot_all"].(map[string]any)["any_enabled"] != false || s.store.S("boot_mimo_4g") != "" || s.fan.On() {
		t.Error("reverter tudo deixou ajustes ligados")
	}
	if code, _ := call(t, h, "POST", "/api/settings", testPIN, `{"admin_pass":"segredo-1"}`); code != 200 || s.store.Get().Pass != "segredo-1" {
		t.Error("senha de administrador nao salvou")
	}
	_, b := call(t, h, "GET", "/api/bootstrap", testPIN, "")
	if strings.Contains(b, "segredo-1") {
		t.Error("a senha de administrador vazou no bootstrap")
	}
	call(t, h, "POST", "/api/settings", testPIN, `{"admin_pass":"••••"}`)
	if s.store.Get().Pass != "segredo-1" {
		t.Error("a mascara substituiu a senha")
	}
}

func TestAvisoDepoisDoReinicio(t *testing.T) {
	s, r, h := newFull(t)
	id := "boot-1"
	s.bootID = func() string { return id }
	s.checkBoot()
	okJSON(t, h, "POST", "/api/fan/config", `{"mode":"manual","manual_gear":1}`)
	okJSON(t, h, "POST", "/api/suites/cpu-governor", `{"governor":"performance"}`)
	okJSON(t, h, "POST", "/api/wifi/guard-160", `{"enabled":true,"channel":44}`)
	if m := okJSON(t, h, "GET", "/api/boot-profile/status", ""); m["pending"] != false {
		t.Error("aviso sem reinicio: ", m)
	}
	id = "boot-2"
	s.fan = NewFan(s.modem, s.store)
	s.checkBoot()
	m := okJSON(t, h, "GET", "/api/boot-profile/status", "")
	keys := []string{}
	for _, i := range m["items"].([]any) {
		keys = append(keys, i.(map[string]any)["key"].(string))
	}
	if m["pending"] != true || !slices.Equal(keys, []string{"wifi_160", "fan", "cpu_governor"}) {
		t.Fatal("aviso: ", m["pending"], keys)
	}
	if s.fan.On() {
		t.Error("a ventoinha devia voltar ao firmware ate a escolha do usuario")
	}
	r.take()
	s.wifi.Check()
	if c := r.take(); len(c) != 0 {
		t.Error("a guarda de 160 MHz agiu antes da escolha: ", c)
	}
	m = okJSON(t, h, "POST", "/api/boot-profile/apply", `{"keys":["fan"]}`)
	if m["ok"] != true || !s.fan.On() || m["reboot_prompt"].(map[string]any)["pending"] != false {
		t.Error("aplicar: ", m)
	}
	s.checkBoot()
	if s.rebootPrompt()["pending"] != false {
		t.Error("o aviso voltou sem novo reinicio")
	}
}

func TestGravacao(t *testing.T) {
	s, _, h := newFull(t)
	m := okJSON(t, h, "POST", "/api/sessions/start?name=Teste", "")
	id := m["session_id"]
	for range 3 {
		if _, err := s.collect(Scope{AT: true, SysNet: true}); err != nil {
			t.Fatal(err)
		}
	}
	okJSON(t, h, "POST", "/api/sessions/stop", "")
	if l := s.rec.List(10, 0); len(l) != 1 || l[0].Count != 3 || l[0].Ended == nil {
		t.Fatalf("%+v", l)
	}
	_, b := call(t, h, "GET", fmt.Sprintf("/api/sessions/%v/export?fmt=csv", id), testPIN, "")
	l := strings.Split(strings.TrimSpace(b), "\r\n")
	if len(l) != 4 || l[0] != strings.Join(sampleCols, ",") || !strings.Contains(l[1], ",5G SA,") {
		t.Errorf("csv: %q", b)
	}
	if _, b = call(t, h, "GET", fmt.Sprintf("/api/sessions/%v/export?fmt=jsonl", id), testPIN, ""); strings.Count(b, "\n") != 3 {
		t.Errorf("jsonl: %q", b)
	}
	okJSON(t, h, "DELETE", fmt.Sprintf("/api/sessions/%v", id), "")
	if code, _ := call(t, h, "GET", fmt.Sprintf("/api/sessions/%v/export", id), testPIN, ""); code != 404 {
		t.Error("gravacao apagada ainda existe: ", code)
	}
}

func TestEventosUbus(t *testing.T) {
	in := "lixo\n{ \"ril.unsol.nw.data\": {\"state\":1} }\n{ \"ril.unsol.nw.signal\": {\n\"a\": {\"b\": 1}\n} }\n"
	var got []string
	readEvents(bufio.NewScanner(strings.NewReader(in)), func(a, b string) { got = append(got, a+" "+b) })
	if len(got) != 2 || !strings.HasPrefix(got[0], "ril.unsol.nw.data ") || !strings.HasSuffix(got[1], `{"b": 1} } }`) {
		t.Errorf("%q", got)
	}
}

func TestTerminal(t *testing.T) {
	bin, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sem sh")
	}
	s, _, h := newTest(t)
	s.shellBin = bin
	old := wsPath
	wsPath = "/ws/terminal"
	defer func() { wsPath = old }()
	c, r := dialWS(t, h, testPIN)
	seen := ""
	until := func(want string) {
		t.Helper()
		t.Logf("espero %q; tenho %q", want, seen)
		for !strings.Contains(seen, want) {
			op, p := readFrame(t, r)
			if op == 8 {
				t.Fatalf("fechou esperando %q; saida %q", want, seen)
			}
			var m struct{ Type, Data string }
			_ = json.Unmarshal(p, &m)
			seen += "<" + m.Type + ">" + m.Data
		}
		_, seen, _ = strings.Cut(seen, want) // saida e prompt podem chegar no mesmo quadro
	}
	key := func(k string) { b, _ := json.Marshal(M{"type": "input", "data": k}); sendText(c, string(b)) }
	until("<ready>")
	until(prompt)
	key("echo um$((1+1)) ")
	key("xé\x7f\r")
	until("um2 x\r\n")
	until(prompt)
	key("\x1b[A\r") // historico
	until("um2 x\r\n")
	key("cd /; X=5\r")
	until(prompt)
	key("echo v$X\r")
	until("v5\r\n")
	sendText(c, `{"type":"ping"}`)
	until("<pong>")
	key("exit\r")
	until("<closed>")
}

// fakeRouterWeb imita a pagina de administracao: chave, login cifrado, sessao e chamadas.
type fakeRouterWeb struct {
	key, iv string
	pass    string
	logins  int
	logouts int
	drop    int
	last    string
}

func (f *fakeRouterWeb) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/superadmin":
		if r.Header.Get("Cookie") != "" {
			io.WriteString(w, `<script>var token="tok123";</script>`)
		}
	case "/cgi/getGDPRParm":
		io.WriteString(w, "var nn=\"00"+strings.Repeat("c9", 63)+"\";\nvar ee=\"010001\";\nvar seq=\"1000\";")
	case "/cgi_gdpr":
		b, _ := io.ReadAll(r.Body)
		_, data, _ := strings.Cut(string(b), "data=")
		g := gdprCrypt{key: f.key, iv: f.iv}
		p, err := g.decrypt(data)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		f.last = p
		switch {
		case strings.Contains(p, "/cgi/login"):
			f.logins++
			if strings.Contains(p, f.pass) {
				w.Header().Set("Set-Cookie", "JSESSIONID=abc; HttpOnly")
			}
			return
		case strings.Contains(p, "/cgi/logout"):
			f.logouts++
			return
		}
		if r.Header.Get("TokenID") != "tok123" || r.Header.Get("Cookie") != "JSESSIONID=abc" || f.drop > 0 {
			f.drop--
			w.WriteHeader(403)
			return
		}
		body := g.encryptBody(`{"success":true,"errorcode":0,"data":{"localEnabled":"1"}}`)
		io.WriteString(w, body)
	}
}

func (g *gdprCrypt) encryptBody(s string) string {
	x := gdprCrypt{n: big.NewInt(97), e: big.NewInt(3), key: g.key, iv: g.iv}
	_, d, _ := strings.Cut(x.encrypt(s, false), "data=")
	return strings.TrimSpace(d)
}

func TestLoginTPLink(t *testing.T) {
	f := &fakeRouterWeb{key: "1111222233334444", iv: "5555666677778888", pass: "c2VuaGEtZmFsc2E="} // "senha-falsa"
	h := httptest.NewServer(f)
	defer h.Close()
	oldK := newDigits
	i := 0
	newDigits = func() string { i++; return []string{f.key, f.iv}[(i-1)%2] }
	defer func() { newDigits = oldK }()
	pass := "senha-falsa"
	c := NewTPLink(func() (string, string) { return strings.TrimPrefix(h.URL, "http://"), pass })
	v, err := c.DM("DEV2_SSH_CFG", "go", nil)
	if err != nil || dataMap(v)["localEnabled"] != "1" {
		t.Fatal(v, err)
	}
	if !strings.Contains(f.last, "/cgi/logout") || f.logouts != 1 {
		t.Error("nao encerrou a sessao web")
	}
	f.drop = 1 // sessao expirada no meio: entra de novo uma vez
	if _, err = c.DM("DEV2_SSH_CFG", "go", nil); err != nil || f.logins != 3 {
		t.Error("nao refez o login: ", err, f.logins)
	}
	pass = "errada"
	n := f.logins
	for range 3 {
		if _, err = c.DM("X", "go", nil); err == nil || !strings.Contains(err.Error(), "senha") {
			t.Error("senha errada: ", err)
		}
	}
	if f.logins != n+1 {
		t.Errorf("insistiu %d vezes com a senha errada; isso pode bloquear a conta", f.logins-n)
	}
	pass = ""
	if _, err = c.DM("X", "go", nil); !isBad(err) {
		t.Error("sem senha: ", err)
	}
}

// noticeChip e um chip so com avisos: responde a listar, ler e remover.
type noticeChip struct {
	seqs []int
	pend []byte
}

func (c *noticeChip) Run(script string, _ time.Duration) (string, error) {
	ans := "OK"
	if strings.Contains(script, "AT+CCHO") {
		ans = "+CCHO: 1\nOK"
	} else if g := regexp.MustCompile(`AT\+CGLA=\d+,\d+,"([0-9A-Fa-f]+)"`).FindStringSubmatch(script); g != nil {
		a, _ := hex.DecodeString(g[1])
		if a[1] == 0xC0 {
			n := min(int(a[4]), len(c.pend))
			if a[4] == 0 {
				n = len(c.pend)
			}
			ans, c.pend = hex.EncodeToString(c.pend[:n]), c.pend[n:]
		} else {
			c.pend, ans = c.es10(a[5:]), ""
		}
		if len(c.pend) > 0 {
			ans += fmt.Sprintf("61%02x", min(255, len(c.pend)))
		} else {
			ans += "9000"
		}
		ans = fmt.Sprintf("+CGLA: %d,\"%s\"\nOK", len(ans), strings.ToUpper(ans))
	}
	return "__ATB_0__\n" + ans + "\n__ATE_0__\n", nil
}

func (c *noticeChip) es10(b []byte) []byte {
	meta := func(s int) []byte {
		return encTLV(0xBF2F, slices.Concat(encTLV(0x80, []byte{byte(s)}), encTLV(0x81, []byte{4, 0x10}), encTLV(0x0C, []byte("rsp.example.com")), encTLV(0x5A, []byte{0x98, 0x55, 0xF1})))
	}
	switch int(b[0])<<8 | int(b[1]) {
	case 0xBF28:
		l := []byte{}
		for _, s := range c.seqs {
			l = append(l, meta(s)...)
		}
		return encTLV(0xBF28, encTLV(0xA0, l))
	case 0xBF2B:
		return encTLV(0xBF2B, encTLV(0xA0, encTLV(0x30, meta(int(b[len(b)-1])))))
	case 0xBF30:
		c.seqs = slices.DeleteFunc(c.seqs, func(s int) bool { return s == int(b[len(b)-1]) })
		return encTLV(0xBF30, encTLV(0x80, []byte{0}))
	case 0xBF3E:
		return encTLV(0xBF3E, encTLV(0x5A, make([]byte, 16)))
	case 0xBF2D:
		return encTLV(0xBF2D, encTLV(0xA0, nil))
	}
	return encTLV(int(b[0])<<8|int(b[1]), nil)
}

func TestAvisosESIM(t *testing.T) {
	c := &noticeChip{seqs: []int{7, 5, 9}}
	e := NewEsim(NewModem(c))
	var sent []string
	e.post = func(url string, body []byte) (int, error) {
		sent = append(sent, url+" "+string(body))
		if len(sent) == 2 {
			return 500, nil // o segundo e recusado e precisa continuar no chip
		}
		return 204, nil
	}
	n, err := e.Notifications()
	if l := n["notifications"].([]M); err != nil || len(l) != 3 || l[0]["seq"] != 5 || l[0]["operation"] != "delete" || l[0]["address"] != "rsp.example.com" {
		t.Fatal(n, err)
	}
	if _, err := e.Send([]int{5, 7}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300 && e.jobState() == "running"; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !slices.Equal(c.seqs, []int{7, 9}) || len(sent) != 2 || !strings.HasPrefix(sent[0], "https://rsp.example.com/gsma/rsp2/es9plus/handleNotification {\"pendingNotification\":\"") {
		t.Errorf("no chip %v; enviados %q; %s", c.seqs, sent, toJSON(e.Job()))
	}
}

// TestDemonstracaoCompleta abre a pagina com as respostas gravadas; so roda com NX_FULL_ADDR.
func TestDemonstracaoCompleta(t *testing.T) {
	addr := os.Getenv("NX_FULL_ADDR")
	if addr == "" {
		t.Skip("defina NX_FULL_ADDR")
	}
	s, _, _ := newFull(t)
	if bin, err := exec.LookPath("sh"); err == nil {
		s.shellBin = bin
	}
	go s.Loop(nil)
	t.Log(http.ListenAndServe(addr, s.Handler()))
}
