package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"first_name"`
}

type Message struct {
	ID   int64 `json:"message_id"`
	Date int64 `json:"date"`
	From *User `json:"from"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	Text string `json:"text"`
}

type Update struct {
	ID       int64    `json:"update_id"`
	Message  *Message `json:"message"`
	Callback *struct {
		ID      string   `json:"id"`
		From    *User    `json:"from"`
		Message *Message `json:"message"`
		Data    string   `json:"data"`
	} `json:"callback_query"`
}

type Telegram struct {
	base, token string
	poll, http  *http.Client
	mu          sync.Mutex
	skew        time.Duration // relogio do Telegram menos o do roteador, que pode estar errado apos ligar
}

func newTelegram(base, token string) *Telegram {
	mk := func(t time.Duration) *http.Client {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = nil
		return &http.Client{Timeout: t, Transport: tr}
	}
	return &Telegram{base: base, token: token, poll: mk(65 * time.Second), http: mk(15 * time.Second)}
}

type tgError struct {
	Code  int
	Text  string
	Retry int
}

func (e *tgError) Error() string { return "Telegram: " + e.Text }

func (t *Telegram) call(ctx context.Context, cli *http.Client, method string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", t.base+"/bot"+t.token+"/"+method, bytes.NewReader(b))
	if err != nil {
		return t.clean(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := cli.Do(req)
	if err != nil {
		return t.clean(err)
	}
	defer res.Body.Close()
	if d, err := http.ParseTime(res.Header.Get("Date")); err == nil {
		t.mu.Lock()
		t.skew = time.Until(d)
		t.mu.Unlock()
	}
	var r struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Code   int             `json:"error_code"`
		Desc   string          `json:"description"`
		Params struct {
			Retry int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&r); err != nil {
		return t.clean(err)
	}
	if !r.OK {
		return &tgError{r.Code, r.Desc, r.Params.Retry}
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

// clean tira o token das mensagens de erro: o endereco da API o contem.
func (t *Telegram) clean(err error) error {
	return errors.New(strings.ReplaceAll(err.Error(), t.token, "<token>"))
}

func (t *Telegram) now() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return time.Now().Add(t.skew)
}

func (t *Telegram) Me(ctx context.Context) (User, error) {
	var u User
	err := t.call(ctx, t.http, "getMe", map[string]any{}, &u)
	return u, err
}

func (t *Telegram) Updates(ctx context.Context, offset int64, wait int) ([]Update, error) {
	var u []Update
	err := t.call(ctx, t.poll, "getUpdates", map[string]any{
		"offset": offset, "timeout": wait, "allowed_updates": []string{"message", "callback_query"},
	}, &u)
	return u, err
}

func (t *Telegram) Send(ctx context.Context, chat int64, text string, rows [][]Button) error {
	if r := []rune(text); len(r) > 4000 {
		text = string(r[:4000]) + "…"
	}
	m := map[string]any{"chat_id": chat, "text": text, "link_preview_options": map[string]any{"is_disabled": true}}
	if len(rows) > 0 {
		m["reply_markup"] = map[string]any{"inline_keyboard": rows}
	}
	return t.call(ctx, t.http, "sendMessage", m, nil)
}

func (t *Telegram) Answer(ctx context.Context, id, text string) {
	_ = t.call(ctx, t.http, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

// Unbutton tira os botoes de uma mensagem ja respondida.
func (t *Telegram) Unbutton(ctx context.Context, chat, msg int64) {
	_ = t.call(ctx, t.http, "editMessageReplyMarkup", map[string]any{"chat_id": chat, "message_id": msg}, nil)
}

func (t *Telegram) drop() {
	t.http.CloseIdleConnections()
	t.poll.CloseIdleConnections()
}
