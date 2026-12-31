package vowifi

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSMSNumber(t *testing.T) {
	s := &Service{cfg: Config{AreaCode: "11"}}
	for in, want := range map[string]string{"(11) 99999-0000": "+5511999990000", "011999990000": "+5511999990000", "999990000": "+5511999990000",
		"+55 11 99999-0000": "+5511999990000", "5511999990000": "+5511999990000",
		"8000": "", "190": "", "+12025550100": "", "1133330000": "", "": "", "0900123456": ""} {
		n, ok := s.SMSNumber(in)
		if ok != (want != "") || ok && n != want {
			t.Fatal(in, n, ok)
		}
	}
}

func TestSendSMS(t *testing.T) {
	s, _ := started(t)
	s.cfg.Profiles = map[string]approval{"8901112345678901234": {Allow: true}}
	const to = "+5511999990000"
	if _, err := s.SendSMS(t.Context(), to, "oi"); !errors.Is(err, ErrSMSUnavailable) {
		t.Fatal("linha desligada: ", err)
	}
	if _, err := s.Configure(t.Context(), "pt", on(true)); err != nil {
		t.Fatal(err)
	}
	wait(t, "linha registrada", func() bool { return state(t, s) == "registered" })
	if b, _ := os.ReadFile(filepath.Join(s.run, "engine.json")); !strings.Contains(string(b), `"smsc":"+551199990000"`) {
		t.Fatal("o motor nao recebeu a central de SMS")
	}
	for _, c := range []struct {
		text    string
		want    error
		trusted bool
	}{{"oi", nil, true}, {"fora", ErrSMSUnavailable, true}, {"falha", ErrSMSUnknown, false}, {"oi", nil, true}, {"trava", ErrSMSUnknown, false}} {
		if st, err := s.SendSMS(t.Context(), to, c.text); !errors.Is(err, c.want) || err == nil && st != "sent" {
			t.Fatal(c.text, err)
		}
		if ready, trusted := s.SMSReady(t.Context()); !ready || trusted != c.trusted {
			t.Fatal(c.text, ready, trusted)
		}
	}
	l, err := s.SMS(true, 10) // "fora" nao saiu, entao nao aparece
	if err != nil || len(l) != 4 || l[0]["unconfirmed"] != true || l[1]["unconfirmed"] != false {
		t.Fatal(l, err)
	}
	if in, _ := s.SMS(false, 10); len(in) != 0 {
		t.Fatal("enviado apareceu como recebido")
	}

	s.t.report = 3 * time.Second // folga para o PC ocupado; o aviso chega em milissegundos
	// A operadora aceita e so depois diz se entregou.
	for i, want := range []string{"failed", "delivered"} {
		go func() {
			for t.Context().Err() == nil {
				if l, _ := s.SMS(true, 10); len(l) == 5+i {
					line := fmt.Sprintf(`{"id":"e%d","message":"m-%s","state":"%s","cause":68}`+"\n", i, l[0]["id"], want)
					f, _ := os.OpenFile(filepath.Join(s.dir, "delivery.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
					_, _ = f.WriteString(line)
					_ = f.Close()
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
		if st, err := s.SendSMS(t.Context(), to, "oi"); err != nil || st != want {
			t.Fatal(st, err)
		}
		if l, _ := s.SMS(true, 10); l[0]["delivery"] != want {
			t.Fatal(l[0])
		}
		if _, trusted := s.SMSReady(t.Context()); trusted != (want == "delivered") {
			t.Fatal("o automatico insistiria num caminho que falhou", want)
		}
	}
}
