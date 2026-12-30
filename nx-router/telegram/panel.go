package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type M = map[string]any

// Panel chama as rotas do painel dentro do proprio processo, sem rede e sem PIN.
type Panel struct{ h http.Handler }

// rejected: o painel recusou o pedido antes de mudar qualquer coisa.
type rejected struct{ msg string }

func (r rejected) Error() string { return r.msg }

type memWriter struct {
	head http.Header
	code int
	body bytes.Buffer
}

func (w *memWriter) Header() http.Header { return w.head }
func (w *memWriter) WriteHeader(c int) {
	if w.code == 0 {
		w.code = c
	}
}
func (w *memWriter) Write(b []byte) (int, error) { w.WriteHeader(200); return w.body.Write(b) }

func (p *Panel) call(method, path string, in any) (o M, err error) {
	var body io.Reader = http.NoBody
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1"+path, body)
	if err != nil {
		return nil, err
	}
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Content-Type", "application/json")
	w := &memWriter{head: http.Header{}}
	defer func() {
		if r := recover(); r != nil { // no servidor HTTP, quem segura isto e o net/http
			log.Printf("telegram: erro interno em %s: %v", path, r)
			o, err = nil, errors.New("erro interno do painel")
		}
	}()
	p.h.ServeHTTP(w, req)
	_ = json.Unmarshal(w.body.Bytes(), &o)
	detail := str(o["detail"])
	switch {
	case w.code == 400 || w.code == 422:
		return nil, rejected{or(detail, "HTTP 400")}
	case w.code != 200 && w.code != 0:
		return nil, errors.New(or(detail, fmt.Sprintf("HTTP %d", w.code)))
	}
	return o, nil
}

func (p *Panel) Telemetry() (M, error) { return p.call("GET", "/api/telemetry?fresh=true", nil) }

type SMS struct {
	Index   int    `json:"index"`
	From    string `json:"from"`
	Content string `json:"content"`
	Time    string `json:"receivedTime"`
	Unread  bool   `json:"unread"`
}

func (s SMS) key() string { return s.From + "|" + s.Time + "|" + s.Content }

var reControl = regexp.MustCompile(`[\x00-\x1f]`)

var errInbox = errors.New("SMS")

// Inbox le a primeira pagina da caixa de entrada; o firmware escreve o pedido e depois "response: {...}".
func (p *Panel) Inbox() ([]SMS, error) {
	o, err := p.call("GET", "/api/sms/list", nil)
	if err != nil {
		return nil, err
	}
	_, raw, ok := strings.Cut(str(o["raw"]), "response:")
	if !ok {
		return nil, errInbox
	}
	var r struct {
		List []SMS `json:"messageList"`
	}
	if err := json.NewDecoder(strings.NewReader(reControl.ReplaceAllString(raw, " "))).Decode(&r); err != nil {
		return nil, errInbox
	}
	return r.List, nil
}

// --- leitura tolerante de JSON ---

func at(v any, path ...string) any {
	for _, k := range path {
		m, ok := v.(M)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", x), ".0")
	}
	return fmt.Sprint(v)
}

func num(v any) (float64, bool) { f, ok := v.(float64); return f, ok }

func list(v any) []any { l, _ := v.([]any); return l }

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
