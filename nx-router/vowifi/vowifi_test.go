package vowifi

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// O proprio teste faz o papel dos tres programas.
func TestMain(m *testing.M) {
	switch os.Getenv("NX_FAKE") {
	case "":
		os.Exit(m.Run())
	case bridgeBin:
		fake(brokerAddr, "")
	case engineBin:
		b, _ := os.ReadFile(os.Args[2])
		var c struct{ IPC struct{ Token string } }
		_ = json.Unmarshal(b, &c)
		fake(engineAddr, c.IPC.Token)
	case volteBin:
		b, _ := os.ReadFile(os.Args[1])
		var c struct{ Listen, Token string }
		_ = json.Unmarshal(b, &c)
		if c.Listen != engineAddr || strings.Contains(string(b), "0101") {
			os.Exit(4)
		}
		fake(engineAddr, c.Token)
	case phoneBin:
		if os.Getenv("NX_CRASH") != "" {
			os.Exit(1)
		}
		time.Sleep(time.Minute)
	}
}

func fake(addr, token string) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		os.Exit(3)
	}
	_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/v1/messages/send" {
			var q struct{ Body string }
			_ = json.NewDecoder(r.Body).Decode(&q)
			switch q.Body { // o texto escolhe o defeito
			case "fora":
				w.WriteHeader(412)
				io.WriteString(w, `{"kind":"not_ready","code":"messaging_transport_unavailable"}`)
			case "falha":
				w.WriteHeader(500)
				io.WriteString(w, `{"kind":"failed","code":"message_send_failed"}`)
			case "trava":
				time.Sleep(5 * time.Second)
			default:
				io.WriteString(w, `{"operation_id":"x","accepted":true,"code":"sent","message_id":"y","status":{}}`)
			}
			return
		}
		io.WriteString(w, `{"runtime":{"condition":"running","health":{"ims_expires_at":"2030-01-01T00:00:00Z"}},"tunnel":{"condition":"ready"},"ims":{"condition":"ready","available":true},"voice":{"available":true},"messaging":{"available":true},"active_call":{"call_id":"x"}}`)
	}))
}

type sim struct {
	mu    sync.Mutex
	iccid string // com os digitos trocados, como o chip guarda
	asked int
	ims   bool
	sets  []bool
}

func (c *sim) at(cmd string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case strings.Contains(cmd, "12258"):
		c.asked++
		return `+CRSM: 144,0,"` + c.iccid + `"` + "\nOK", nil
	case strings.Contains(cmd, "28589"):
		return `+CRSM: 144,0,"00000002"` + "\nOK", nil
	case strings.Contains(cmd, "28486"):
		return `+CRSM: 144,0,"0156697669E1FFFFFFFFFFFFFFFFFFFFFF"` + "\nOK", nil
	case cmd == "AT+CSCA?":
		return `+CSCA: "551199990000",145` + "\nOK", nil
	case cmd == "AT+CIMI":
		return "001010123456789\nOK", nil
	}
	return "+CGSN: \"490154203237518\"\nOK", nil
}

func (c *sim) swap(iccid string) { c.mu.Lock(); c.iccid = iccid; c.mu.Unlock() }

func (c *sim) getIMS() (bool, error) { c.mu.Lock(); defer c.mu.Unlock(); return c.ims, nil }

func (c *sim) setIMS(on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ims, c.sets = on, append(c.sets, on)
	return nil
}

func (c *sim) count() int { c.mu.Lock(); defer c.mu.Unlock(); return c.asked }

func newTest(t *testing.T, crash bool) (*Service, *sim, context.CancelFunc) {
	t.Helper()
	chip := &sim{iccid: "981011325476981032F4"}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nx-router"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := New(filepath.Join(root, "nx-router"), Deps{AT: chip.at, LAN: func() (string, error) { return "192.168.0.1", nil }, IMS: chip.getIMS, SetIMS: chip.setIMS, Changed: func() {}})
	s.lookup = func(context.Context, string) (bool, error) { return true, nil }
	s.cfg.Profiles = map[string]approval{"8901112345678901234": {Allow: true}, "8901112345678901245": {Allow: true}}
	s.run = filepath.Join(root, "run")
	s.t = timing{sms: 500 * time.Millisecond, report: 300 * time.Millisecond, noSIM: 400 * time.Millisecond, poll: 20 * time.Millisecond, quick: 100 * time.Millisecond, net: 300 * time.Millisecond, ims: 30 * time.Millisecond, imsGrace: 400 * time.Millisecond, ready: 5 * time.Second, sim: 50 * time.Millisecond, retry: 100 * time.Millisecond, retryMax: time.Second, stopPhone: time.Second, stop: time.Second, stopVolte: time.Second}
	s.command = func(name string, args ...string) *exec.Cmd {
		c := exec.Command(os.Args[0], args...)
		c.Env = append(os.Environ(), "NX_FAKE="+filepath.Base(name))
		if crash {
			c.Env = append(c.Env, "NX_CRASH=1")
		}
		return c
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); s.Close() })
	return s, chip, cancel
}

func pack(t *testing.T, p *pkg, change func(map[string]string)) []byte {
	t.Helper()
	files := map[string]string{}
	for _, l := range []map[string]int64{p.programs, texts} {
		for n := range l {
			files[n] = "conteudo de " + n + " " + p.part
		}
	}
	if change != nil {
		change(files)
	}
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for n, v := range files {
		_ = w.WriteHeader(&tar.Header{Name: n, Size: int64(len(v)), Mode: 0o644, Typeflag: tar.TypeReg})
		_, _ = io.WriteString(w, v)
	}
	w.Close()
	gz.Close()
	return b.Bytes()
}

func serve(t *testing.T, p *pkg, b []byte) {
	t.Helper()
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(b) }))
	t.Cleanup(h.Close)
	sum := sha256.Sum256(b)
	p.url, p.sum = h.URL, hex.EncodeToString(sum[:])
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 400 {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("nao aconteceu: ", what)
}

// setup instala os dois pacotes e deixa a linha no VoWiFi.
func setup(t *testing.T, s *Service) {
	t.Helper()
	for _, p := range s.pkgs {
		serve(t, p, pack(t, p, nil))
	}
	if e := install(t, s, PartWifi); e != "" {
		t.Fatal(e)
	}
	if _, err := s.Configure(t.Context(), "pt", via(viaWifi)); err != nil {
		t.Fatal(err)
	}
}

func install(t *testing.T, s *Service, part string) string {
	t.Helper()
	if _, err := s.Install(t.Context(), "pt", part, true); err != nil {
		t.Fatal(err)
	}
	wait(t, "fim da instalacao", func() bool { return s.Status(t.Context(), "pt")["installing"] == false })
	return s.Status(t.Context(), "pt")["install_error"].(string)
}

func line(t *testing.T, s *Service) M { return s.Status(t.Context(), "pt")["line"].(M) }

func on(v bool) Options { return Options{Enabled: &v} }

func TestInstallRefusesBadPackages(t *testing.T) {
	s, _, _ := newTest(t, false)
	base := s.pkgs[0]
	if _, err := s.Install(t.Context(), "pt", PartPhone, false); err == nil {
		t.Fatal("instalou sem aceite")
	}
	if _, err := s.Configure(t.Context(), "pt", on(true)); err == nil {
		t.Fatal("ligou sem instalar")
	}
	good := pack(t, base, nil)
	serve(t, base, good)
	base.sum = strings.Repeat("0", 64)
	if e := install(t, s, PartPhone); !strings.Contains(e, "SHA-256") || s.installed() != "" {
		t.Fatal(e)
	}
	for name, change := range map[string]func(map[string]string){
		"fora da pasta":   func(f map[string]string) { f["../x"] = "x" },
		"arquivo extra":   func(f map[string]string) { f["extra"] = "x" },
		"do outro pacote": func(f map[string]string) { f[engineBin] = "x" },
		"falta licenca":   func(f map[string]string) { delete(f, "SOURCE.txt") },
	} {
		serve(t, base, pack(t, base, change))
		if e := install(t, s, PartPhone); e == "" || s.installed() != "" {
			t.Fatal(name, e)
		}
	}
	serve(t, base, good)
	if e := install(t, s, PartPhone); e != "" || s.installed() != s.ver {
		t.Fatal(e)
	}
	serve(t, base, good[:len(good)/2]) // download cortado: o que estava instalado continua
	base.sum = hex.EncodeToString(make([]byte, 32))
	if e := install(t, s, PartPhone); e == "" || s.installed() != s.ver {
		t.Fatal(e)
	}
	left, _ := os.ReadDir(s.dir)
	if len(left) != 1 || !strings.Contains(s.License(), "SOURCE.txt") {
		t.Fatal("sobrou arquivo temporario", left)
	}
}

func TestLineLifecycle(t *testing.T) {
	s, chip, cancel := newTest(t, false)
	setup(t, s)
	if line(t, s)["state"] != "off" || s.stop != nil {
		t.Fatal("ligou sem o usuario pedir")
	}
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", func() bool { return line(t, s)["state"] == "registered" })
	l := line(t, s)
	if l["voice"] != true || l["sms"] != true || l["in_call"] != true || l["expires_at"] == nil || !s.Busy() {
		t.Fatal(l)
	}
	b, err := os.ReadFile(filepath.Join(s.run, "engine.json"))
	if err != nil || !strings.Contains(string(b), "8901112345678901234") || !strings.Contains(string(b), "epdg.epc.mnc001.mcc001.pub") || !strings.Contains(string(b), "490154203237518") {
		t.Fatal(err, "configuracao do motor errada")
	}
	all, _ := json.Marshal(s.Status(t.Context(), "pt"))
	for _, secret := range []string{s.cfg.Password, "001010123456789", "490154203237518", "8901112345678901234"} {
		if strings.Contains(string(all), secret) {
			t.Fatal("o estado expoe dados da linha")
		}
	}
	if a := s.Account(); a["password"] != s.cfg.Password || a["port"] != defaultPort || a["server"] != "192.168.0.1" || len(s.cfg.Password) < 12 {
		t.Fatal("conta errada")
	}

	// troca de perfil: a sessao recomeca com o chip novo
	chip.mu.Lock()
	chip.iccid = "981011325476981042F5"
	chip.mu.Unlock()
	wait(t, "sessao com o perfil novo", func() bool {
		b, _ := os.ReadFile(filepath.Join(s.run, "engine.json"))
		return strings.Contains(string(b), "8901112345678901245") && line(t, s)["state"] == "registered"
	})

	old := s.cfg.Password
	if _, err := s.Configure(t.Context(), "pt", Options{NewPassword: true}); err != nil || s.cfg.Password == old {
		t.Fatal(err)
	}
	wait(t, "ramal com a senha nova", func() bool {
		b, _ := os.ReadFile(filepath.Join(s.run, "sip.json"))
		return strings.Contains(string(b), s.cfg.Password)
	})
	x := "0"
	if _, err := s.Configure(t.Context(), "pt", Options{AreaCode: &x}); err == nil {
		t.Fatal("aceitou DDD invalido")
	}
	wait(t, "linha de novo no ar", func() bool { return line(t, s)["state"] == "registered" })

	// o painel sai: tudo para e os dados da linha somem da RAM
	cancel()
	s.Close()
	if _, err := os.Stat(s.run); !os.IsNotExist(err) {
		t.Fatal("sobraram dados da linha")
	}
	if c, err := net.DialTimeout("tcp", engineAddr, time.Second); err == nil {
		c.Close()
		t.Fatal("o motor continua rodando")
	}
	// ligado de novo na proxima partida do painel
	if n := New(filepath.Dir(s.cfgPath), s.d); !n.cfg.Enabled || n.cfg.Password != s.cfg.Password {
		t.Fatal("a configuracao nao foi guardada")
	}
}

func TestCrashWaitsLonger(t *testing.T) {
	s, chip, _ := newTest(t, true)
	setup(t, s)
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "falha", func() bool { return line(t, s)["state"] == "failed" })
	time.Sleep(3 * time.Second)
	if n := chip.count(); n < 2 || n > 12 {
		t.Fatal("tentativas demais ou de menos: ", n)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "sms.jsonl"), []byte(`{"id":"1","from":"a","text":"um"}`+"\n"+`{"id":"2","from":"b","text":"dois"}`+"\n{cortado"), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := s.SMS(false, 10); err != nil || len(m) != 2 || m[0]["text"] != "dois" {
		t.Fatal(m, err)
	}
	if _, err := s.Remove(t.Context(), "pt", PartPhone, false); err != nil || s.installed() != "" || s.stop != nil {
		t.Fatal(err)
	}
	if m, _ := s.SMS(false, 10); len(m) != 2 {
		t.Fatal("remover apagou os SMS")
	}
	if _, err := s.Remove(t.Context(), "pt", PartPhone, true); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.SMS(false, 10); len(m) != 0 {
		t.Fatal("os SMS continuam")
	}
}

func TestIdentity(t *testing.T) {
	if id := (identity{mcc: "724", mnc: "11"}); id.epdg() != "epdg.epc.mnc011.mcc724.pub.3gppnetwork.org" {
		t.Fatal(id.epdg())
	}
	if !luhn("490154203237518") || luhn("490154203237519") {
		t.Fatal("luhn")
	}
	s := New(t.TempDir(), Deps{AT: func(string) (string, error) { return "ERROR", nil }})
	if _, err := s.readSIM(); err != fault("sim_unreadable") {
		t.Fatal(err)
	}
}
