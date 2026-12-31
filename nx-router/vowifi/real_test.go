package vowifi

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealPrograms confere que os programas de verdade aceitam a configuracao que o painel escreve.
// NX_VOWIFI_BIN e a pasta com os tres programas compilados para este computador. O chip e simulado, e a
// operadora 001-01 (de teste) nao existe: a linha tem de falhar sem derrubar nada.
func TestRealPrograms(t *testing.T) {
	dir := os.Getenv("NX_VOWIFI_BIN")
	if dir == "" {
		t.Skip("NX_VOWIFI_BIN nao definida")
	}
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	s, _, _ := newTest(t, false)
	s.t.sim = time.Hour
	s.d.LAN = func() (string, error) { return "127.0.0.1", nil }
	s.command = func(name string, args ...string) *exec.Cmd {
		p, _ := filepath.Glob(filepath.Join(dir, filepath.Base(name)+"*"))
		return exec.Command(p[0], args...)
	}
	serve(t, s, pack(t, nil))
	if e := install(t, s); e != "" {
		t.Fatal(e)
	}
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	seen := map[any]bool{}
	for range 100 {
		l := line(t, s)
		seen[l["state"]] = true
		if l["code"] == "component_stopped" || l["code"] == "component_not_ready" {
			t.Fatal(out.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	s.Close()
	if !strings.Contains(out.String(), "extension ready") || !seen["failed"] || seen["registered"] {
		t.Fatal(seen, out.String())
	}
	for _, secret := range []string{"001010123456789", "490154203237518", "8901112345678901234", s.cfg.Password} {
		if strings.Contains(out.String(), secret) {
			t.Fatal("o registro expoe dados da linha")
		}
	}
	t.Log(seen, out.String())
}

// O programa de VoLTE so roda no roteador. Aqui ele tem de aceitar a configuracao antes de dizer isso.
func TestRealVolteConfig(t *testing.T) {
	p, _ := filepath.Glob(filepath.Join(os.Getenv("NX_VOWIFI_BIN"), volteBin+"*"))
	if os.Getenv("NX_VOWIFI_BIN") == "" || len(p) == 0 {
		t.Skip("NX_VOWIFI_BIN nao definida")
	}
	conf := filepath.Join(t.TempDir(), "c.json")
	b, _ := json.Marshal(M{"listen": engineAddr, "token": newToken()})
	if err := os.WriteFile(conf, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _ := exec.Command(p[0], conf).CombinedOutput(); !strings.Contains(string(out), "runs on the router only") {
		t.Fatal(string(out))
	}
}
