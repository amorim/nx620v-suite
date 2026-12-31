package vowifi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const maxSent = 200

var (
	// ErrSMSUnavailable: nada saiu; quem chamou pode usar o modem.
	ErrSMSUnavailable = errors.New("vowifi: envio de SMS indisponivel")
	// ErrSMSUnknown: a operadora pode ter recebido. Reenviar pode duplicar e cobrar duas vezes.
	ErrSMSUnknown = errors.New("vowifi: envio de SMS sem confirmacao")

	reMobile = regexp.MustCompile(`^\+55[1-9][1-9]9\d{8}$`)
	reCSCA   = regexp.MustCompile(`\+CSCA:\s*"(\+?)(\d{8,15})"(?:\s*,\s*(\d+))?`)
)

// SMSStored diz se ha algo do VoWiFi para mostrar na caixa de SMS.
func (s *Service) SMSStored() bool {
	for _, n := range []string{"sms.jsonl", "sent.jsonl"} {
		if _, err := os.Stat(filepath.Join(s.dir, n)); err == nil {
			return true
		}
	}
	return s.wifiReady()
}

// SMS devolve as mensagens recebidas ou enviadas, da mais nova para a mais antiga.
func (s *Service) SMS(sent bool, limit int) ([]M, error) {
	name := "sms.jsonl"
	if sent {
		name = "sent.jsonl"
	}
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	out := []M{}
	reports := map[string]M{}
	if sent {
		reports = s.reports()
	}
	lines := strings.Split(string(b), "\n")
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		var m M
		if json.Unmarshal([]byte(lines[i]), &m) == nil {
			out = append(out, M{"id": m["id"], "at": m["at"], "from": m["from"], "text": m["text"], "unconfirmed": m["unconfirmed"] == true, "delivery": reports[fmt.Sprint("m-", m["id"])]["state"]})
		}
	}
	return out, nil
}

// reports le o que a operadora disse depois sobre cada SMS enviado: delivered ou failed. Uma falha em qualquer
// parte de uma mensagem longa vale para ela toda.
func (s *Service) reports() map[string]M {
	out := map[string]M{}
	b, err := os.ReadFile(filepath.Join(s.dir, "delivery.jsonl"))
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		var m M
		if json.Unmarshal([]byte(l), &m) != nil || m["state"] != "delivered" && m["state"] != "failed" {
			continue
		}
		if id := fmt.Sprint(m["message"]); out[id]["state"] != "failed" {
			out[id] = m
		}
	}
	return out
}

// lastSMSFailed: a operadora recusou o ultimo SMS; o automatico nao insiste nesse caminho.
func (s *Service) lastSMSFailed() bool {
	l, err := s.SMS(true, 1)
	return err == nil && len(l) == 1 && l[0]["delivery"] == "failed"
}

// waitReport espera um pouco pelo resultado, que costuma chegar em 2 segundos.
func (s *Service) waitReport(ctx context.Context, id string) string {
	for end := time.Now().Add(s.t.report); time.Now().Before(end); {
		if v, _ := s.reports()["m-"+id]["state"].(string); v != "" {
			return v
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(s.t.report / 20):
		}
	}
	return ""
}

// SMSNumber aceita so celulares brasileiros; numeros curtos e do exterior ficam com o modem.
func (s *Service) SMSNumber(raw string) (string, bool) {
	s.mu.Lock()
	area := s.cfg.AreaCode
	s.mu.Unlock()
	n := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "").Replace(raw)
	if !strings.HasPrefix(n, "+") {
		var trunk bool
		n, trunk = strings.CutPrefix(n, "0")
		switch {
		case trunk && len(n) != 11: // 0900 e parecidos nao podem virar um celular
			return raw, false
		case len(n) == 9 && area != "":
			n = "+55" + area + n
		case len(n) == 11:
			n = "+55" + n
		default:
			n = "+" + n
		}
	}
	return n, reMobile.MatchString(n)
}

// SMSReady: a linha esta registrada e aceita SMS agora. trusted e falso depois de um envio sem confirmacao
// nesta sessao; ai o modo automatico volta para o modem.
func (s *Service) SMSReady(ctx context.Context) (ready, trusted bool) {
	s.mu.Lock()
	token, running, doubt := s.token, s.stop != nil && s.phase == "running", s.smsDoubt
	s.mu.Unlock()
	if !running {
		return false, false
	}
	e, err := s.engine(ctx, token)
	return err == nil && e.Runtime.Condition == "running" && e.Messaging.Available, !doubt && !s.lastSMSFailed()
}

// SendSMS envia uma vez, sem repetir. to vem de SMSNumber. Devolve delivered, failed ou sent, que quer dizer aceito
// pela operadora e ainda sem o aviso de entrega.
func (s *Service) SendSMS(ctx context.Context, to, text string) (string, error) {
	if ready, _ := s.SMSReady(ctx); !ready {
		return "", ErrSMSUnavailable
	}
	s.mu.Lock()
	token := s.token
	s.mu.Unlock()
	id := newPassword()
	body, _ := json.Marshal(M{"operation_id": "sms-" + id, "message_id": "m-" + id, "recipient": to, "body": text})
	r, err := http.NewRequestWithContext(ctx, "POST", "http://"+engineAddr+"/v1/messages/send", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	err = s.postSMS(r)
	if errors.Is(err, ErrSMSUnavailable) {
		return "", err
	}
	unknown := err != nil
	s.mu.Lock()
	if s.token == token {
		s.smsDoubt = unknown
	}
	s.mu.Unlock()
	if e := s.keepSent(M{"id": id, "at": time.Now().UTC(), "from": to, "text": text, "unconfirmed": unknown}); e != nil {
		log.Print("vowifi: guardar o SMS enviado: ", e)
	}
	if unknown {
		s.j.add("sms", "warn", "SMS enviado sem confirmação da operadora.", "SMS sent without the carrier's confirmation.", "")
		return "", err
	}
	s.j.add("sms", "info", "SMS aceito pela operadora. Falta o aviso de entrega.", "SMS accepted by the carrier. Delivery not confirmed yet.", "")
	return cmp.Or(s.waitReport(ctx, id), "sent"), nil
}

func (s *Service) postSMS(r *http.Request) error {
	w, err := (&http.Client{Timeout: s.t.sms, Transport: s.api.Transport}).Do(r)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" { // o motor nem recebeu o pedido
			return ErrSMSUnavailable
		}
		return ErrSMSUnknown
	}
	defer w.Body.Close()
	var o struct {
		Accepted bool   `json:"accepted"`
		Kind     string `json:"kind"`
		Code     string `json:"code"`
	}
	err = json.NewDecoder(io.LimitReader(w.Body, 1<<20)).Decode(&o)
	switch {
	case w.StatusCode == 200 && err == nil && o.Accepted:
		return nil
	case w.StatusCode == 400, w.StatusCode == 401, w.StatusCode == 403, w.StatusCode == 412, // recusado antes de falar com a operadora
		w.StatusCode == 409 && o.Code == "operation_in_progress":
		log.Print("vowifi: SMS recusado pelo motor: ", o.Code)
		return ErrSMSUnavailable
	}
	log.Printf("vowifi: SMS sem confirmacao: HTTP %d %s", w.StatusCode, o.Code)
	return ErrSMSUnknown
}

func (s *Service) keepSent(m M) error {
	s.sentMu.Lock()
	defer s.sentMu.Unlock()
	path := filepath.Join(s.dir, "sent.jsonl")
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lines := slices.DeleteFunc(strings.Split(string(b), "\n"), func(l string) bool { return l == "" })
	line, _ := json.Marshal(m)
	lines = append(lines, string(line))
	lines = lines[max(0, len(lines)-maxSent):]
	return writeFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// smsc le a central de SMS da operadora, que o motor informa ao enviar.
func (s *Service) smsc() string {
	raw, err := s.d.AT("AT+CSCA?")
	if err != nil {
		return ""
	}
	m := reCSCA.FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	if m[1] == "+" || m[3] == "145" {
		return "+" + m[2]
	}
	return m[2]
}
