package main

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// A senha do ramal permite ligacoes pagas: nada do VoWiFi responde sem o PIN.
func TestVowifiRoutes(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(st, NewModem(&simRouter{}), &fakeDM{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	do := func(method, path, body, pin string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-UI-Pin", pin)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, x := range [][3]string{{"POST", "config", `{"enabled":true}`}, {"POST", "config", `{"new_password":true}`}, {"POST", "install", `{"accept":true}`}, {"GET", "account", ""}, {"GET", "log", ""}, {"POST", "restart", ""}, {"POST", "profile", `{"id":"x","allow":true}`}, {"POST", "config", `{"enabled":false,"port":5070}`}, {"GET", "sms", ""}} {
		if c, b := do(x[0], "/api/vowifi/"+x[1]+"?lang=en", x[2], ""); c != 400 || !strings.Contains(b, "Set a PIN") {
			t.Fatal(x, c, b)
		}
	}
	if err := st.Update(func(c *Config) { c.PIN = "123456" }); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][2]string{{"GET", "/api/vowifi/status"}, {"GET", "/api/vowifi/account"}, {"GET", "/api/vowifi/sms"}, {"GET", "/api/vowifi/license"}, {"GET", "/api/vowifi/log"}, {"DELETE", "/api/vowifi/log"}, {"POST", "/api/vowifi/restart"}, {"POST", "/api/vowifi/profile"},
		{"POST", "/api/vowifi/install"}, {"POST", "/api/vowifi/config"}, {"DELETE", "/api/vowifi"}} {
		if c, b := do(x[0], x[1], "{}", ""); c != 401 {
			t.Fatal(x, c, b)
		}
	}
	if c, b := do("POST", "/api/vowifi/install?lang=en", `{"accept":false}`, "123456"); c != 400 || !strings.Contains(b, "accept the notices") {
		t.Fatal(c, b)
	}
	if c, b := do("POST", "/api/vowifi/config?lang=en", `{"enabled":true}`, "123456"); c != 400 || !strings.Contains(b, "Install the component") {
		t.Fatal(c, b)
	}
	if c, b := do("GET", "/api/vowifi/status", "", "123456"); c != 200 || !strings.Contains(b, `"installed":""`) || strings.Contains(b, "password") {
		t.Fatal(c, b)
	}
}
