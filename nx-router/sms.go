package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"nx-router/telegram"
	"nx-router/vowifi"
)

// A caixa de SMS junta o modem e o VoWiFi so na hora de mostrar. Cada mensagem continua guardada onde chegou,
// e a falha de um lado nao esconde o outro.

const smsClock = "2006-01-02 15:04:05"

type smsItem struct {
	IDs         []string `json:"ids"`
	Via         []string `json:"via"`
	Peer        string   `json:"peer"`
	Text        string   `json:"text"`
	Time        string   `json:"time"` // hora do roteador
	Unconfirmed bool     `json:"unconfirmed,omitempty"`
	Delivery    string   `json:"delivery,omitempty"` // delivered ou failed, dito pela operadora
	at          time.Time
}

var reSMSControl = regexp.MustCompile(`[\x00-\x1f]`)

func smsID(via string, parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return via + ":" + hex.EncodeToString(h[:8])
}

// parseModemSMS: o firmware escreve o pedido e depois "response: {...}", com quebras de linha soltas nos textos.
func parseModemSMS(raw string) ([]smsItem, error) {
	_, body, ok := strings.Cut(raw, "response:")
	var r struct {
		Result *int `json:"result"`
		List   []M  `json:"messageList"`
	}
	if !ok || json.NewDecoder(strings.NewReader(reSMSControl.ReplaceAllString(body, " "))).Decode(&r) != nil || r.List == nil {
		return nil, errors.New("O modem não devolveu a caixa de SMS")
	}
	out := []smsItem{}
	for _, m := range r.List {
		it := smsItem{Via: []string{"modem"}, Text: str(m["content"])}
		for _, k := range []string{"from", "to", "number"} {
			it.Peer = or(it.Peer, str(m[k]))
		}
		for _, k := range []string{"receivedTime", "sendTime", "sentTime", "time"} {
			it.Time = or(it.Time, str(m[k]))
		}
		it.at, _ = time.Parse(smsClock, it.Time)
		it.IDs = []string{smsID("m", it.Peer, it.Time, it.Text)}
		out = append(out, it)
	}
	return out, nil
}

var reSMSDigits = regexp.MustCompile(`^\+?\d{8,}$`)

func samePeer(a, b string) bool {
	if reSMSDigits.MatchString(a) && reSMSDigits.MatchString(b) { // com ou sem +55 e DDD
		return a[len(a)-8:] == b[len(b)-8:]
	}
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

func sameText(a, b string) bool {
	f := func(s string) string { return strings.Join(strings.Fields(reSMSControl.ReplaceAllString(s, " ")), " ") }
	return f(a) == f(b)
}

// mergeSMS une a mesma mensagem recebida pelos dois caminhos. Duas iguais do mesmo caminho continuam separadas.
func mergeSMS(modem, wifi []smsItem) []smsItem {
	out := slices.Clone(modem)
	for _, w := range wifi {
		i := slices.IndexFunc(out, func(m smsItem) bool {
			return len(m.Via) == 1 && m.Via[0] == "modem" && !m.at.IsZero() && !w.at.IsZero() &&
				m.at.Sub(w.at).Abs() <= 5*time.Minute && samePeer(m.Peer, w.Peer) && sameText(m.Text, w.Text)
		})
		if i < 0 {
			out = append(out, w)
			continue
		}
		w.IDs, w.Via = append(slices.Clone(out[i].IDs), w.IDs...), []string{"modem", "vowifi"}
		out[i] = w // o texto do VoWiFi guarda as quebras de linha
	}
	slices.SortStableFunc(out, func(a, b smsItem) int { return b.at.Compare(a.at) })
	return out
}

// smsBox le a caixa de entrada (0) ou a de saida (1). sources diz como foi cada lado: ok, off ou error.
func (s *Server) smsBox(box int, wifiAllowed bool) (M, error) {
	src := M{"modem": "ok", "vowifi": "off"}
	raw, err := s.modem.smsList(box)
	var modem, wifi []smsItem
	if err == nil {
		modem, err = parseModemSMS(raw)
	}
	if err != nil {
		src["modem"] = "error"
	}
	if s.vw.SMSStored() && wifiAllowed {
		src["vowifi"] = "ok"
		l, e := s.vw.SMS(box == 1, 200)
		if e != nil {
			src["vowifi"] = "error"
		}
		zone := telegram.RouterZone()
		for _, m := range l {
			it := smsItem{IDs: []string{"v:" + str(m["id"])}, Via: []string{"vowifi"}, Peer: str(m["from"]), Text: str(m["text"]), Unconfirmed: m["unconfirmed"] == true, Delivery: str(m["delivery"])}
			if t, e := time.Parse(time.RFC3339Nano, str(m["at"])); e == nil {
				if zone != nil {
					t = t.In(zone)
				}
				it.Time = t.Format(smsClock)
				it.at, _ = time.Parse(smsClock, it.Time)
			}
			wifi = append(wifi, it)
		}
	}
	if err != nil && src["vowifi"] != "ok" { // nenhum lado respondeu
		return nil, err
	}
	return M{"box": box, "messages": mergeSMS(modem, wifi), "sources": src}, nil
}

var reSMSResult = regexp.MustCompile(`"result"\s*:\s*(-?\d+)`)

// sendSMS envia por um caminho so. O automatico so passa para o modem quando e certo que nada saiu pelo VoWiFi.
func (s *Server) sendSMS(ctx context.Context, via, number, text, lang string, wifiAllowed bool) (M, error) {
	t := telegram.ParseLang(lang).T
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsRune(text, 0) || len(text) > 1500 {
		return nil, badRequest(t("Escreva uma mensagem de até 1500 caracteres.", "Write a message of up to 1500 characters."))
	}
	note := ""
	if via != "modem" && s.vw.WifiMode() {
		to, ok := s.vw.SMSNumber(number)
		ready, trusted := s.vw.SMSReady(ctx)
		switch {
		case via == "vowifi" && !wifiAllowed:
			return nil, badRequest(t("Defina um PIN em Config. antes de usar o VoWiFi.", "Set a PIN in Settings before using VoWiFi."))
		case via == "vowifi" && !ok:
			return nil, badRequest(t("Pelo VoWiFi, use o número de um celular do Brasil, com DDD.", "Over VoWiFi, use a Brazilian mobile number with its area code."))
		case via == "vowifi" && !ready:
			return nil, badRequest(t("A linha de VoWiFi não está pronta para SMS. Nada foi enviado.", "The VoWiFi line is not ready for SMS. Nothing was sent."))
		case wifiAllowed && ok && ready && (trusted || via == "vowifi"):
			state, err := s.vw.SendSMS(ctx, to, text)
			if err == nil {
				return M{"via": "vowifi", "state": state}, nil
			}
			if !errors.Is(err, vowifi.ErrSMSUnavailable) {
				return M{"via": "vowifi", "state": "unknown"}, nil
			}
			if via == "vowifi" {
				return nil, badRequest(t("O VoWiFi não aceitou o SMS. Nada foi enviado.", "VoWiFi did not take the SMS. Nothing was sent."))
			}
			note = "unavailable"
		case !ready:
			note = "unavailable"
		case ok && !trusted:
			note = "doubt"
		}
	} else if via == "vowifi" {
		return nil, badRequest(t("Para enviar pelo VoWiFi, escolha esse caminho na aba Telefone.", "To send over VoWiFi, choose that path in the Phone tab."))
	}
	raw, err := s.modem.smsSend(number, text)
	if err != nil {
		return nil, err
	}
	state := "unknown"
	if _, body, ok := strings.Cut(raw, "response:"); ok {
		if r := reSMSResult.FindStringSubmatch(body); r != nil {
			state = map[bool]string{true: "sent", false: "failed"}[r[1] == "0"]
		}
	}
	if state == "sent" {
		state = s.modem.smsResult(ctx)
	}
	return M{"via": "modem", "state": state, "note": note, "raw": raw}, nil
}

var reSMSCause = regexp.MustCompile(`"cause"\s*:\s*(\d+)`)

// smsResult pergunta ao modem se o SMS que ele aceitou saiu mesmo. O firmware nao documenta os codigos: 0 e sucesso, e
// um codigo com causa e falha. O resto fica como nao confirmado.
func (m *Modem) smsResult(ctx context.Context) string {
	for i := 0; i < 5; i++ {
		select {
		case <-ctx.Done():
			return "unknown"
		case <-time.After(smsPause):
		}
		raw, err := m.run("/usr/sbin/mobile_cli get_result 2>&1", 10)
		_, body, ok := strings.Cut(raw, "response:")
		r := reSMSResult.FindStringSubmatch(body)
		if err != nil || !ok || r == nil {
			continue
		}
		if r[1] == "0" {
			return "sent"
		}
		if c := reSMSCause.FindStringSubmatch(body); c != nil && c[1] != "0" {
			return "failed"
		}
	}
	return "unknown"
}

var smsPause = 2 * time.Second
