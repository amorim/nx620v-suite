package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminPasswordHashAndLoginAndProxyAuth(t *testing.T) {
	hash, err := hashAdminPassword("super-secret-pass")
	if err != nil {
		t.Fatalf("hashAdminPassword: %v", err)
	}
	if !verifyAdminPassword("super-secret-pass", hash) {
		t.Fatal("valid password rejected")
	}
	if verifyAdminPassword("wrong-pass", hash) {
		t.Fatal("wrong password accepted")
	}

	const wantBearer = "core-admin-secret-token"
	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+wantBearer {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/overview":
			_, _ = w.Write([]byte(`{"version":"2.0.0-pqc","devices_active":2}`))
		case "/api/invites":
			if r.Method == http.MethodPost {
				_, _ = w.Write([]byte(`{"invite_code":"NXINV-TEST","ticket":"nxinv1.abc","enroll_link":"http://192.168.1.1:8620/enroll?t=nxinv1.abc","app_enroll_link":"nx620v://enroll?t=nxinv1.abc"}`))
				return
			}
			_, _ = w.Write([]byte(`{"invites":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockCore.Close()

	app, err := NewAdminApp([]string{mockCore.URL}, wantBearer, hash)
	if err != nil {
		t.Fatalf("NewAdminApp: %v", err)
	}
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	// Unauthenticated API call must return 401
	resp, err := http.Get(srv.URL + "/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 before login, got %d", resp.StatusCode)
	}

	// Wrong login returns 401
	resp, err = http.Post(srv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"bad"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on bad password, got %d", resp.StatusCode)
	}

	// Valid login issues HttpOnly session cookie
	resp, err = http.Post(srv.URL+"/api/auth/login", "application/json", strings.NewReader(`{"password":"super-secret-pass"}`))
	if err != nil {
		t.Fatal(err)
	}
	cookies := resp.Cookies()
	resp.Body.Close()
	if resp.StatusCode != 200 || len(cookies) == 0 {
		t.Fatalf("expected 200 + session cookie, got %d cookies=%d", resp.StatusCode, len(cookies))
	}

	// Authenticated GET /api/overview succeeds with core Bearer token forwarded
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/overview", nil)
	req.AddCookie(cookies[0])
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var ov map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&ov)
	resp.Body.Close()
	if resp.StatusCode != 200 || ov["devices_active"] != float64(2) {
		t.Fatalf("unexpected overview response: %d %+v", resp.StatusCode, ov)
	}

	// POST without CSRF header X-NX-Admin: 1 must be blocked (403)
	req2, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/invites", bytes.NewReader([]byte(`{"label":"test"}`)))
	req2.AddCookie(cookies[0])
	resp, err = http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without X-NX-Admin header, got %d", resp.StatusCode)
	}

	// POST with CSRF header succeeds
	req3, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/invites", bytes.NewReader([]byte(`{"label":"test"}`)))
	req3.AddCookie(cookies[0])
	req3.Header.Set("X-NX-Admin", "1")
	resp, err = http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	var invResp map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&invResp)
	resp.Body.Close()
	if resp.StatusCode != 200 || invResp["ticket"] != "nxinv1.abc" {
		t.Fatalf("unexpected invite create response: %d %+v", resp.StatusCode, invResp)
	}
}
