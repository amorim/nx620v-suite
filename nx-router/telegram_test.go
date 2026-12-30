package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// O bot usa as rotas sem PIN por dentro do processo; pela rede, tudo continua exigindo o PIN.
func TestTelegramRoutes(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(st, NewModem(&simRouter{}), &fakeDM{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	do := func(h http.Handler, method, path, body, pin string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-UI-Pin", pin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	h, setup := srv.Handler(), "/api/telegram/setup?lang=en"
	if c, b := do(h, "POST", setup, `{"token":"x"}`, ""); c != 400 || !strings.Contains(b, "Set a PIN") {
		t.Fatal(c, b)
	}
	if err := st.Update(func(c *Config) { c.PIN = "123456" }); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][2]string{{"GET", "/api/telegram/status"}, {"POST", setup}, {"POST", "/api/telegram/cancel"}, {"POST", "/api/telegram/config"},
		{"POST", "/api/telegram/test"}, {"POST", "/api/telegram/import"}, {"DELETE", "/api/telegram"}, {"GET", "/api/bootstrap"}} {
		if c, b := do(h, x[0], x[1], "{}", ""); c != 401 {
			t.Fatal(x, c, b)
		}
	}
	if c, b := do(h, "POST", setup, `{"token":"x"}`, "123456"); c != 400 || !strings.Contains(b, "BotFather token") {
		t.Fatal(c, b)
	}
	if c, b := do(h, "GET", "/api/telegram/status", "", "123456"); c != 200 || !strings.Contains(b, `"configured":false`) || strings.Contains(b, "token") {
		t.Fatal(c, b)
	}
	if c, b := do(srv.internal(), "GET", "/api/bootstrap", "", ""); c != 200 || !strings.Contains(b, "supported_bands") {
		t.Fatal(c, b)
	}
}
