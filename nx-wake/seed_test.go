package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestSeedRouterAdminPassIfEmpty(t *testing.T) {
	tests := []struct {
		name        string
		existing    string
		pinRequired bool
		wantPost    bool
	}{
		{name: "empty_seeds", existing: "", pinRequired: false, wantPost: true},
		{name: "already_set_skips", existing: "********", pinRequired: false, wantPost: false},
		{name: "pin_protected_skips", existing: "", pinRequired: true, wantPost: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			posted := ""
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/bootstrap":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"pin_required": tc.pinRequired,
						"settings":     map[string]string{"admin_pass": tc.existing},
					})
				case "/api/settings":
					var body map[string]string
					_ = json.NewDecoder(r.Body).Decode(&body)
					posted = body["admin_pass"]
					w.WriteHeader(200)
					_, _ = w.Write([]byte(`{"ok":true}`))
				default:
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()

			host, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
			port, _ := strconv.Atoi(portStr)
			seedRouterAdminPassIfEmpty(context.Background(), Config{Host: host, Port: port, Pass: "MyRouterPass!"})

			if tc.wantPost && posted != "MyRouterPass!" {
				t.Fatalf("esperava POST admin_pass='MyRouterPass!', veio %q", posted)
			}
			if !tc.wantPost && posted != "" {
				t.Fatalf("nao deveria fazer POST admin_pass, mas recebeu %q", posted)
			}
		})
	}
}
