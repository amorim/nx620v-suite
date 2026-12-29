package main

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"nx-acs/pkg/pqc"
)

const adminVersion = "2.0.0-pqc"

//go:embed ui.html
var uiFS embed.FS

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func readSecretEnvOrFile(valKey, fileKey string) string {
	if v := strings.TrimSpace(os.Getenv(valKey)); v != "" {
		return v
	}
	if p := strings.TrimSpace(os.Getenv(fileKey)); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			return strings.TrimSpace(string(raw))
		}
	}
	return ""
}

func hashAdminPassword(pass string) (string, error) {
	pass = strings.TrimSpace(pass)
	if len(pass) < 6 {
		return "", errors.New("password must be at least 6 characters")
	}
	salt := pqc.RandomBytes(16)
	dk, err := pbkdf2.Key(sha256.New, pass, salt, 210000, 32)
	if err != nil {
		return "", err
	}
	return "pbkdf2$210000$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(dk), nil
}

func verifyAdminPassword(pass, stored string) bool {
	parts := strings.Split(strings.TrimSpace(stored), "$")
	if len(parts) != 4 || parts[0] != "pbkdf2" {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 10000 || iters > 2000000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := hex.DecodeString(parts[3])
	if err != nil || len(want) != 32 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, strings.TrimSpace(pass), salt, iters, 32)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

type loginLimiter struct {
	mu      sync.Mutex
	buckets map[string]*loginBucket
}

type loginBucket struct {
	fails int
	reset time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{buckets: map[string]*loginBucket{}}
}

func (l *loginLimiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.buckets[ip]
	if b == nil || now.After(b.reset) {
		return true
	}
	return b.fails < 6
}

func (l *loginLimiter) RecordFail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.buckets) > 1024 {
		clear(l.buckets)
	}
	b := l.buckets[ip]
	if b == nil || now.After(b.reset) {
		l.buckets[ip] = &loginBucket{fails: 1, reset: now.Add(5 * time.Minute)}
		return
	}
	b.fails++
}

func (l *loginLimiter) Clear(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.buckets, ip)
}

type AdminApp struct {
	coreURLs   []string
	coreToken  string
	passHash   string
	httpCli    *http.Client
	loginRL    *loginLimiter
	uiHTML     []byte
	sessMu     sync.Mutex
	sessions   map[string]time.Time
}

func NewAdminApp(coreURLs []string, coreToken, passHash string) (*AdminApp, error) {
	clean := make([]string, 0, len(coreURLs))
	for _, u := range coreURLs {
		if u = strings.TrimRight(strings.TrimSpace(u), "/"); u != "" {
			clean = append(clean, u)
		}
	}
	if len(clean) == 0 {
		return nil, errors.New("at least one nx-core admin URL is required")
	}
	if strings.TrimSpace(passHash) == "" {
		return nil, errors.New("admin password hash is required (use 'nx-admin hash-password')")
	}
	htmlBytes, err := uiFS.ReadFile("ui.html")
	if err != nil {
		return nil, err
	}
	return &AdminApp{
		coreURLs:  clean,
		coreToken: strings.TrimSpace(coreToken),
		passHash:  strings.TrimSpace(passHash),
		httpCli:   &http.Client{Timeout: 45 * time.Second},
		loginRL:   newLoginLimiter(),
		uiHTML:    htmlBytes,
		sessions:  map[string]time.Time{},
	}, nil
}

func (a *AdminApp) createSession() string {
	tok := pqc.RandomToken(32)
	a.sessMu.Lock()
	now := time.Now()
	for k, exp := range a.sessions {
		if now.After(exp) {
			delete(a.sessions, k)
		}
	}
	a.sessions[tok] = now.Add(12 * time.Hour)
	a.sessMu.Unlock()
	return tok
}

func (a *AdminApp) validSession(r *http.Request) bool {
	c, err := r.Cookie("nx_admin_sess")
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return false
	}
	a.sessMu.Lock()
	defer a.sessMu.Unlock()
	exp, ok := a.sessions[c.Value]
	if !ok || time.Now().After(exp) {
		delete(a.sessions, c.Value)
		return false
	}
	return true
}

func (a *AdminApp) deleteSession(r *http.Request) {
	if c, err := r.Cookie("nx_admin_sess"); err == nil && c.Value != "" {
		a.sessMu.Lock()
		delete(a.sessions, c.Value)
		a.sessMu.Unlock()
	}
}

func (a *AdminApp) proxyCore(w http.ResponseWriter, r *http.Request, method, corePath string) {
	var body []byte
	if method != http.MethodGet {
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, 16<<10+1))
		if err != nil || len(body) > 16<<10 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid body"})
			return
		}
	}
	var lastErr error
	for _, base := range a.coreURLs {
		req, err := http.NewRequestWithContext(r.Context(), method, base+corePath, bytes.NewReader(body))
		if err != nil {
			lastErr = err
			continue
		}
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		if a.coreToken != "" {
			req.Header.Set("Authorization", "Bearer "+a.coreToken)
		}
		resp, err := a.httpCli.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode >= 500 && len(a.coreURLs) > 1 {
			lastErr = fmt.Errorf("core %s HTTP %d", base, resp.StatusCode)
			continue
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(raw)
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{"error": fmt.Sprintf("nx-core unavailable: %v", lastErr)})
}

func (a *AdminApp) Handler() http.Handler {
	mux := http.NewServeMux()

	requireAuth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !a.validSession(r) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "login required"})
				return
			}
			// CSRF mitigation for state-changing requests
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				if r.Header.Get("X-NX-Admin") != "1" {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "missing X-NX-Admin header"})
					return
				}
			}
			h(w, r)
		}
	}

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "nx-admin ok\n")
	})

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'")
		_, _ = w.Write(a.uiHTML)
	})

	mux.HandleFunc("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"authenticated": a.validSession(r), "version": adminVersion})
	})

	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !a.loginRL.Allow(ip) {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "muitas tentativas; aguarde 5 minutos"})
			return
		}
		var q struct {
			Password string `json:"password"`
		}
		if err := pqc.DecodeStrictJSON(r.Body, 1<<10, &q); err != nil {
			writeJSON(w, 400, map[string]any{"error": "requisição inválida"})
			return
		}
		if !verifyAdminPassword(q.Password, a.passHash) {
			a.loginRL.RecordFail(ip)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "senha incorreta"})
			return
		}
		a.loginRL.Clear(ip)
		tok := a.createSession()
		http.SetCookie(w, &http.Cookie{
			Name:     "nx_admin_sess",
			Value:    tok,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			MaxAge:   12 * 3600,
		})
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		a.deleteSession(r)
		http.SetCookie(w, &http.Cookie{
			Name:     "nx_admin_sess",
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
			MaxAge:   -1,
		})
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	// Scoped proxy routes to nx-core Admin API
	mux.HandleFunc("GET /api/overview", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodGet, "/api/overview")
	}))
	mux.HandleFunc("GET /api/devices", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodGet, "/api/devices")
	}))
	mux.HandleFunc("POST /api/devices", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/devices")
	}))
	mux.HandleFunc("GET /api/devices/{uid}/bundle", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodGet, "/api/devices/"+r.PathValue("uid")+"/bundle")
	}))
	mux.HandleFunc("POST /api/devices/{uid}/pause", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/devices/"+r.PathValue("uid")+"/pause")
	}))
	mux.HandleFunc("POST /api/devices/{uid}/rename", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/devices/"+r.PathValue("uid")+"/rename")
	}))
	mux.HandleFunc("POST /api/devices/{uid}/reset-circuit", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/devices/"+r.PathValue("uid")+"/reset-circuit")
	}))
	mux.HandleFunc("POST /api/devices/{uid}/trigger", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/devices/"+r.PathValue("uid")+"/trigger")
	}))
	mux.HandleFunc("POST /api/devices/{uid}/revoke", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/devices/"+r.PathValue("uid")+"/revoke")
	}))
	mux.HandleFunc("GET /api/invites", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodGet, "/api/invites")
	}))
	mux.HandleFunc("POST /api/invites", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/invites")
	}))
	mux.HandleFunc("POST /api/invites/{id}/revoke", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/invites/"+r.PathValue("id")+"/revoke")
	}))
	mux.HandleFunc("POST /api/invites/{id}/delete", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/invites/"+r.PathValue("id")+"/delete")
	}))
	mux.HandleFunc("POST /api/invites/purge", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodPost, "/api/invites/purge")
	}))
	mux.HandleFunc("GET /api/audit", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.RawQuery
		path := "/api/audit"
		if q != "" {
			path += "?" + q
		}
		a.proxyCore(w, r, http.MethodGet, path)
	}))
	mux.HandleFunc("GET /api/audit/verify", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		a.proxyCore(w, r, http.MethodGet, "/api/audit/verify")
	}))

	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Println(adminVersion)
			return
		case "hash-password":
			raw, err := io.ReadAll(os.Stdin)
			if err != nil {
				log.Fatal(err)
			}
			h, err := hashAdminPassword(string(raw))
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println(h)
			return
		}
	}

	fs := flag.NewFlagSet("nx-admin", flag.ExitOnError)
	listenAddr := fs.String("listen", envOr("NX_ADMIN_LISTEN", "10.14.0.1:7560"), "WireGuard-only listen address")
	coreURLs := fs.String("core-urls", envOr("NX_ADMIN_CORE_URLS", "http://127.0.0.1:7558,http://127.0.0.1:7559"), "Comma-separated nx-core admin API URLs")
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		_ = fs.Parse(os.Args[2:])
	} else {
		_ = fs.Parse(os.Args[1:])
	}

	coreToken := readSecretEnvOrFile("NX_ADMIN_CORE_TOKEN", "NX_ADMIN_CORE_TOKEN_FILE")
	passHash := readSecretEnvOrFile("NX_ADMIN_PASSWORD_HASH", "NX_ADMIN_PASSWORD_HASH_FILE")
	app, err := NewAdminApp(strings.Split(*coreURLs, ","), coreToken, passHash)
	if err != nil {
		log.Fatal(err)
	}

	srv := &http.Server{
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ln, err := net.Listen("tcp4", *listenAddr)
	if err != nil {
		log.Fatalf("listen %s: %v", *listenAddr, err)
	}
	log.Printf("nx-admin %s listening WireGuard-only Web UI on %s", adminVersion, ln.Addr())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case <-ctx.Done():
		log.Println("shutting down nx-admin...")
		_ = srv.Close()
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}
}
