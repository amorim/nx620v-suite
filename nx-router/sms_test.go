package main

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type smsRouter struct {
	simRouter
	inbox, sent string
	result      string
	down        bool
	cmds        []string
}

func (r *smsRouter) Run(script string, d time.Duration) (string, error) {
	switch {
	case strings.Contains(script, "read_sms"):
		if r.down {
			return "", errors.New("sem modem")
		}
		return "read sms json: {\"module\":\"message\"}response: " + r.inbox, nil
	case strings.Contains(script, "get_result"):
		return "send sms json: {}response: " + r.result, nil
	case strings.Contains(script, "send_sms"):
		r.cmds = append(r.cmds, script)
		return "send sms json: {}response: " + r.sent, nil
	}
	return r.simRouter.Run(script, d)
}

// O modem precisa funcionar igual sem o componente, com ele parado e com o arquivo dele estragado.
func TestSMSBoxAndSend(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "nx-router")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := &smsRouter{inbox: `{"result":0,"totalNumber":1,"messageList":[{"index":1,"from":"29000","content":"do modem","receivedTime":"2026-01-02 10:00:00","unread":true}]}`, sent: `{"result":0}`, result: `{"result":0,"cause":0}`}
	smsPause = time.Millisecond
	srv, err := NewServer(st, NewModem(r), &fakeDM{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	do := func(method, path, body string) (int, M) {
		q := httptest.NewRequest(method, path, strings.NewReader(body))
		q.Header.Set("X-UI-Pin", "123456")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, q)
		o := M{}
		_ = json.Unmarshal(w.Body.Bytes(), &o)
		return w.Code, o
	}
	send := func(via string) (int, M) {
		return do("POST", "/api/sms/send", `{"number":"11999990000","text":"oi","via":"`+via+`"}`)
	}
	check := func(what, modem, wifi string, n int) {
		t.Helper()
		c, o := do("GET", "/api/sms/inbox", "")
		src, _ := o["sources"].(map[string]any)
		l, _ := o["messages"].([]any)
		if c != 200 || src["modem"] != modem || src["vowifi"] != wifi || len(l) != n {
			t.Fatal(what, c, o)
		}
	}
	check("sem o componente", "ok", "off", 1)
	if c, o := send("auto"); c != 200 || o["via"] != "modem" || o["state"] != "sent" || o["note"] != "" {
		t.Fatal(c, o)
	}
	if c, _ := send("vowifi"); c != 400 || len(r.cmds) != 1 {
		t.Fatal("pedir o VoWiFi sem ele nao pode sair pelo modem", c)
	}
	if c, _ := send("outro"); c != 400 {
		t.Fatal(c)
	}
	if c, o := do("POST", "/api/sms/send", `{"number":"11999990000","text":"oi"}`); c != 200 || !strings.Contains(str(o["raw"]), "response") || o["via"] != nil {
		t.Fatal("o envio antigo mudou", c, o)
	}
	if c, o := do("GET", "/api/sms/list", ""); c != 200 || !strings.Contains(str(o["raw"]), "do modem") {
		t.Fatal("a leitura antiga mudou", c, o)
	}

	wifi := filepath.Join(root, "nx-vowifi")
	if err := os.MkdirAll(wifi, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(wifi, "sms.jsonl")
	if err := os.WriteFile(file, []byte(`{"id":"a","at":"2026-01-02T10:00:20Z","from":"29000","text":"do\nmodem"}`+"\n"+`{"id":"b","at":"2026-01-02T11:00:00Z","from":"x","text":"do wifi"}`+"\n{cortado"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("sem PIN, o VoWiFi nao aparece", "ok", "off", 1)
	if err := st.Update(func(c *Config) { c.PIN = "123456" }); err != nil {
		t.Fatal(err)
	}
	check("os dois lados, sem repetir", "ok", "ok", 2)
	r.down = true
	check("modem fora", "error", "ok", 2)
	r.down = false
	if c, o := send("auto"); c != 200 || o["via"] != "modem" || o["note"] != "" {
		t.Fatal("no VoLTE, o modem e o caminho normal: ", c, o)
	}
	if err := os.Mkdir(filepath.Join(wifi, "wifi"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"mdd-vowifi", "mdd-aka-at"} {
		if err := os.WriteFile(filepath.Join(wifi, "wifi", p), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if c, o := do("POST", "/api/vowifi/config", `{"mode":"vowifi"}`); c != 200 || o["mode"] != "vowifi" {
		t.Fatal(c, o)
	}
	if c, o := send("auto"); c != 200 || o["via"] != "modem" || o["note"] != "unavailable" {
		t.Fatal("linha parada: ", c, o)
	}
	n := len(r.cmds)
	if c, _ := send("vowifi"); c != 400 || len(r.cmds) != n {
		t.Fatal("linha parada, via VoWiFi", c)
	}
	for v, want := range map[string]string{`{"result":2,"cause":2}`: "failed", `{"result":3}`: "unknown", `estranho`: "unknown"} {
		r.result = v
		if _, o := send("modem"); o["state"] != want {
			t.Fatal("o modem aceitou, mas o resultado foi outro: ", v, o)
		}
	}
	r.sent = `{"result":5}`
	if _, o := send("modem"); o["state"] != "failed" {
		t.Fatal(o)
	}
	r.sent = `estranho`
	if _, o := send("modem"); o["state"] != "unknown" {
		t.Fatal(o)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o700); err != nil { // arquivo ilegivel
		t.Fatal(err)
	}
	check("VoWiFi ilegivel", "ok", "error", 1)
	r.down = true
	if c, _ := do("GET", "/api/sms/inbox", ""); c == 200 {
		t.Fatal("os dois fora precisam dar erro")
	}
}

func TestMergeSMS(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse(smsClock, "2026-01-02 "+s); return v }
	it := func(via, peer, text, hour string) smsItem {
		return smsItem{IDs: []string{via + hour}, Via: []string{via}, Peer: peer, Text: text, at: at(hour)}
	}
	got := mergeSMS([]smsItem{it("modem", "11999990000", "oi", "10:00:00"), it("modem", "11999990000", "oi", "10:01:00"), it("modem", "Banco", "1", "09:00:00")},
		[]smsItem{it("vowifi", "+5511999990000", "oi", "10:00:30"), it("vowifi", "Banco", "2", "09:00:00"), it("vowifi", "banco", "1", "09:30:00")})
	n := 0
	for _, m := range got {
		if slices.Equal(m.Via, []string{"modem", "vowifi"}) {
			n++
		}
	}
	if len(got) != 5 || n != 1 {
		t.Fatal(len(got), n, got)
	}
}
