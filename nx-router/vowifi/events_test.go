package vowifi

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestJournal(t *testing.T) {
	var j journal
	w := &logWriter{name: phoneBin, j: &j}
	for _, l := range []string{
		"2026/12/31 05:32:37 extension ready at 192.168.0.1:5062", "line: registration failed (swu_open_failed); next attempt in 1m0s", "line: running",
		"wrong password from 192.168.0.9", "wrong password from 192.168.0.9", "phone registered: 192.168.0.9", "incoming call: ringing 0 phone(s)",
		"incoming call: not answered (declined=true)", "outgoing call: not completed (busy)", "algo novo",
		"call_media codec=AMR rtp_sent=100 rtp_received=99 lost=2 rejected=0 comfort=0 dropped=0",
		`call incoming: codec=G722 seconds=20 ended_by="remote party" rtp_received=990 rtp_sent=1000`,
		`call outgoing: codec=PCMA seconds=5 ended_by="phone" rtp_received=1 rtp_sent=2`,
		"call_media codec=AMR-WB rtp_sent=100 rtp_received=99 lost=0 rejected=0 comfort=0 dropped=0",
	} {
		if _, err := w.Write([]byte(l + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := json.Marshal(j.view("en"))
	var v struct {
		Events []struct {
			Text, Raw, Level, Kind string
			Count                  int
		}
		Calls  []callRecord
		Phones []struct{ IP string }
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Calls) != 2 || v.Calls[0].Incoming || *v.Calls[0].Lost != 0 || v.Calls[0].Carrier != "AMR-WB" || !v.Calls[1].Incoming || *v.Calls[1].Lost != 2 || v.Calls[1].Seconds != 20 {
		t.Fatal(string(b))
	}
	if len(v.Phones) != 1 || v.Phones[0].IP != "192.168.0.9" || !j.next.IsZero() {
		t.Fatal(string(b))
	}
	all := ""
	for _, e := range v.Events {
		all += e.Level + "|" + e.Text + "\n"
		if e.Text == "" && e.Level != "debug" {
			t.Fatal("evento sem texto: ", e.Raw)
		}
		if strings.HasPrefix(e.Text, "Wrong password") && e.Count != 2 {
			t.Fatal("repeticao nao agrupada")
		}
	}
	for _, want := range []string{"ok|Line registered", "warn|Incoming call, but no phone", "not completed (busy)", "ended by: other party", "error|The carrier did not register"} {
		if !strings.Contains(all, want) {
			t.Fatal(want, "\n", all)
		}
	}
	for range 3 * maxEvents {
		j.add("line", "info", "a", "a", "")
	}
	if len(j.list) > maxEvents {
		t.Fatal("o registro cresce sem limite")
	}
	if j.clear(); len(j.view("pt")["events"].([]M)) != 0 || len(j.phones) != 1 {
		t.Fatal("limpeza")
	}
}

func TestSettings(t *testing.T) {
	s, _, _ := newTest(t, false)
	setup(t, s)
	str, num := func(v string) *string { return &v }, func(v int) *int { return &v }
	before := s.cfg
	for name, q := range map[string]Options{"usuario": {User: str("a b")}, "senha curta": {Password: str("curta")}, "senha com aspas": {Password: str(`abcdefghijkl"m`)},
		"porta 5060": {Port: num(5060)}, "porta baixa": {Port: num(80)}, "porta zero": {Port: num(0)}, "duracao": {MaxCall: num(0)}} {
		if _, err := s.Configure(t.Context(), "pt", q); err == nil || !reflect.DeepEqual(s.cfg, before) {
			t.Fatal("aceitou ", name)
		}
	}
	if _, err := s.RestartLine(t.Context(), "pt"); err == nil {
		t.Fatal("reiniciou desligada")
	}
	yes := true
	if _, err := s.Configure(t.Context(), "pt", Options{Enabled: &yes, User: str("sala"), Password: str("Senha-propria-123"), Port: num(5070), MaxCall: num(30)}); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", func() bool { return line(t, s)["state"] == "registered" })
	b, _ := os.ReadFile(filepath.Join(s.run, "sip.json"))
	var c struct {
		Listen, User, Password string
		Max                    int `json:"max_call_minutes"`
	}
	if json.Unmarshal(b, &c) != nil || c.Listen != net.JoinHostPort("192.168.0.1", "5070") || c.User != "sala" || c.Password != "Senha-propria-123" || c.Max != 30 {
		t.Fatal("configuracao do ramal errada")
	}
	st := s.Status(t.Context(), "pt")
	if st["info"].(M)["network"] != "001-01" || st["port"] != 5070 || st["max_call_minutes"] != 30 {
		t.Fatal(st)
	}
	if _, err := s.RestartLine(t.Context(), "pt"); err == nil { // a simulacao esta sempre em chamada
		t.Fatal("reinicio derrubou uma chamada")
	}
}

// O ramal 0.2.1 recusa campos desconhecidos: a opcao internacional so pode chegar a quem a entende.
func TestInternational(t *testing.T) {
	for have, want := range map[string]bool{"0.2.1": false, "0.2.2": true, "0.2.10": true, "0.3.0": true, "1.0.0": true, "0.1.9": false, "": false, "x": false} {
		if atLeast(have, "0.2.2") != want {
			t.Errorf("%q: esperava %v", have, want)
		}
	}
	s, _, _ := newTest(t, false)
	s.ver = "0.2.2"
	setup(t, s)
	yes, no := true, false
	sent := func() any {
		b, _ := os.ReadFile(filepath.Join(s.run, "sip.json"))
		c := M{}
		if json.Unmarshal(b, &c) != nil {
			return "ilegivel"
		}
		return c["international"]
	}
	registered := func() bool { return line(t, s)["state"] == "registered" }
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", registered)
	if sent() != nil || s.Status(t.Context(), "pt")["international"] != false {
		t.Fatal("deveria vir desligada")
	}
	if _, err := s.Configure(t.Context(), "pt", Options{Intl: &yes}); err != nil {
		t.Fatal(err)
	}
	wait(t, "opcao no ramal", func() bool { return sent() == true && registered() })

	// Com um ramal antigo, a linha continua subindo, sem o campo, e a opcao nao pode ser ligada.
	if err := os.WriteFile(filepath.Join(s.dir, "bin", "VERSION"), []byte("0.2.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Restart()
	wait(t, "ramal antigo sem o campo", func() bool { return sent() == nil && registered() })
	if _, err := s.Configure(t.Context(), "pt", Options{Intl: &no}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Configure(t.Context(), "pt", Options{Intl: &yes}); err == nil {
		t.Fatal("ligou em um ramal que nao entende a opcao")
	}
}
