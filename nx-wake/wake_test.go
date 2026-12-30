package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConfigSaveLoadAndDotEnv(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nx-wake", "config.json")
	want := Config{Host: "192.168.1.1", Port: 8620, SSHPort: 22, User: "admin", Pass: "s3cr3t"}
	if err := saveConfigFile(cfgPath, want); err != nil {
		t.Fatalf("saveConfigFile: %v", err)
	}
	got, err := loadConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("loadConfigFile: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("# comment\nNX620V_HOST=192.168.2.1\nNX620V_ADMIN_PASS=\"p4ss\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := loadDotEnv(envPath)
	if m["NX620V_HOST"] != "192.168.2.1" || m["NX620V_ADMIN_PASS"] != "p4ss" {
		t.Fatalf("unexpected dotenv map: %+v", m)
	}
}

func TestGDPRCryptRoundtrip(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	g := gdprCrypt{
		n:    key.N,
		e:    big.NewInt(int64(key.E)),
		seq:  12345,
		key:  randDigits16(),
		iv:   randDigits16(),
		hash: "0123456789abcdef0123456789abcdef",
	}

	plain := `{"operation":"so","oid":"DEV2_SSH_CFG","data":{"localEnabled":"1"}}`
	enc := g.encrypt(plain, false)
	_, dataPart, ok := strings.Cut(enc, "data=")
	if !ok {
		t.Fatalf("missing data= in %q", enc)
	}
	dec, err := g.decrypt(strings.TrimSpace(dataPart))
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if dec != plain {
		t.Fatalf("decrypt mismatch: got %q want %q", dec, plain)
	}
}

func TestProbeHealthHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte("nx-router ok\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	host, portStr, _ := strings.Cut(addr, ":")
	port, _ := strconv.Atoi(portStr)
	if !probeHealth(host, port, time.Second) {
		t.Fatalf("expected probeHealth=true for %s:%d", host, port)
	}
}

func makeFakeELFARM64(payload string) []byte {
	buf := make([]byte, 64+len(payload))
	copy(buf[:4], "\x7fELF")
	buf[4] = 2 // 64-bit
	buf[5] = 1 // little-endian
	buf[18] = 0xb7
	buf[19] = 0x00 // EM_AARCH64
	copy(buf[64:], payload)
	return buf
}

func TestCheckELFARM64AndSumsLine(t *testing.T) {
	if err := checkELFARM64(makeFakeELFARM64("ok")); err != nil {
		t.Fatalf("valid ELF rejected: %v", err)
	}
	if err := checkELFARM64([]byte("not an elf binary")); err == nil {
		t.Fatal("invalid ELF accepted")
	}
	sumHex := strings.Repeat("ab", 32)
	body := sumHex + "  nx-router-linux-arm64\n" + strings.Repeat("cd", 32) + "  *nx-wake-windows-amd64.exe\n"
	if got := parseSumsLine(body, "nx-router-linux-arm64"); got != sumHex {
		t.Fatalf("parseSumsLine got %q want %q", got, sumHex)
	}
	if got := parseSumsLine(body, "nx-wake-windows-amd64.exe"); got != strings.Repeat("cd", 32) {
		t.Fatalf("parseSumsLine star prefix got %q", got)
	}
}

func TestFetchLatestRouterBinaryOKAndTampered(t *testing.T) {
	goodBin := makeFakeELFARM64("nx-router-v2.0.1-payload")
	goodSum := sha256.Sum256(goodBin)
	goodHex := hex.EncodeToString(goodSum[:])

	tamper := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/owner/repo/releases":
			rels := []releaseInfo{
				{
					TagName: "v1.9.0",
					Assets:  []releaseAsset{{Name: routerAssetName, BrowserDownloadURL: srv.URL + "/bin", Digest: "sha256:" + goodHex}},
				},
				{
					TagName: "v2.0.1",
					Assets: []releaseAsset{
						{Name: routerAssetName, BrowserDownloadURL: srv.URL + "/bin"},
						{Name: "SHA256SUMS.txt", BrowserDownloadURL: srv.URL + "/sums"},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(rels)
		case "/sums":
			_, _ = w.Write([]byte(goodHex + "  " + routerAssetName + "\n"))
		case "/bin":
			if tamper {
				bad := append([]byte(nil), goodBin...)
				bad[len(bad)-1] ^= 0xff
				_, _ = w.Write(bad)
				return
			}
			_, _ = w.Write(goodBin)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ver, data, gotSHA, err := fetchLatestRouterBinary(context.Background(), srv.URL, "owner/repo")
	if err != nil {
		t.Fatalf("fetchLatestRouterBinary valid failed: %v", err)
	}
	if ver != "2.0.1" || gotSHA != goodHex || len(data) != len(goodBin) {
		t.Fatalf("unexpected result: ver=%q sha=%q len=%d", ver, gotSHA, len(data))
	}

	tamper = true
	if _, _, _, err := fetchLatestRouterBinary(context.Background(), srv.URL, "owner/repo"); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 mismatch error on tampered binary, got: %v", err)
	}
}

func makeTestRSA512(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	p, err := rand.Prime(rand.Reader, 256)
	if err != nil {
		t.Fatal(err)
	}
	q, err := rand.Prime(rand.Reader, 256)
	if err != nil {
		t.Fatal(err)
	}
	n := new(big.Int).Mul(p, q)
	e := big.NewInt(65537)
	phi := new(big.Int).Mul(new(big.Int).Sub(p, big.NewInt(1)), new(big.Int).Sub(q, big.NewInt(1)))
	d := new(big.Int).ModInverse(e, phi)
	if d == nil {
		return makeTestRSA512(t)
	}
	return &rsa.PrivateKey{PublicKey: rsa.PublicKey{N: n, E: 65537}, D: d}
}

func TestWakeDropbearLANForceLogoutAndAuthErrors(t *testing.T) {
	key := makeTestRSA512(t)
	const wantPass = "superSecret123"
	sessionBlocked := true
	loggedOutAtEnd := false
	sshSets := 0

	var aesKey, aesIV string
	decryptBody := func(body string) string {
		_, dataPart, ok := strings.Cut(body, "data=")
		if !ok {
			return ""
		}
		g := gdprCrypt{key: aesKey, iv: aesIV}
		plain, err := g.decrypt(strings.TrimSpace(dataPart))
		if err != nil {
			return ""
		}
		return plain
	}
	encryptReply := func(plain string) string {
		g := gdprCrypt{n: key.N, e: big.NewInt(int64(key.E)), key: aesKey, iv: aesIV, hash: "0"}
		enc := g.encrypt(plain, false)
		_, dataPart, _ := strings.Cut(enc, "data=")
		return strings.TrimSpace(dataPart)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/superadmin":
			if r.Header.Get("Cookie") == "JSESSIONID=ok123" {
				_, _ = w.Write([]byte(`var token="tok999";`))
				return
			}
			if sessionBlocked {
				w.WriteHeader(415)
				_, _ = w.Write([]byte("user account has logged in,please log out first"))
				return
			}
			_, _ = w.Write([]byte("<html>login</html>"))
		case "/cgi/logout":
			sessionBlocked = false
			_, _ = w.Write([]byte("$.ret=0;"))
		case "/cgi/getBusy":
			_, _ = w.Write([]byte("var isLogined=0;\nvar isBusy=0;\n$.ret=0;"))
		case "/cgi/getGDPRParm":
			if sessionBlocked {
				w.WriteHeader(415)
				return
			}
			_, _ = w.Write([]byte(
				"var ee=\"" + fmt.Sprintf("%06x", key.E) + "\";\nvar nn=\"" + strings.ToUpper(key.N.Text(16)) + "\";\nvar seq=\"100\";\n",
			))
		case "/cgi_gdpr":
			raw, _ := io.ReadAll(r.Body)
			s := string(raw)
			if r.Header.Get("Cookie") == "" {
				// Decrypt RSA sign to recover AES key & iv (512-bit RSA -> 128 hex chars per 64-byte block)
				signHex, _, _ := strings.Cut(strings.TrimPrefix(s, "sign="), "\r\n")
				var sigPlain strings.Builder
				for i := 0; i+128 <= len(signHex); i += 128 {
					c, _ := new(big.Int).SetString(signHex[i:i+128], 16)
					m := new(big.Int).Exp(c, key.D, key.N).Bytes()
					sigPlain.Write(bytes.TrimRight(m, "\x00"))
				}
				for _, kv := range strings.Split(sigPlain.String(), "&") {
					k, v, _ := strings.Cut(kv, "=")
					if k == "key" {
						aesKey = v
					} else if k == "iv" {
						aesIV = v
					}
				}
				plain := decryptBody(s)
				if strings.Contains(plain, base64.StdEncoding.EncodeToString([]byte(wantPass))) {
					w.Header().Set("Set-Cookie", "JSESSIONID=ok123; Path=/")
					_, _ = w.Write([]byte(encryptReply(`{"success":true}`)))
					return
				}
				w.WriteHeader(200) // rejected login: no cookie
				_, _ = w.Write([]byte("$.ret=71233;"))
				return
			}
			plain := decryptBody(s)
			if strings.Contains(plain, `"oid":"/cgi/logout"`) {
				loggedOutAtEnd = true
				_, _ = w.Write([]byte(encryptReply(`{"success":true}`)))
				return
			}
			if strings.Contains(plain, `"oid":"DEV2_SSH_CFG"`) {
				sshSets++
				_, _ = w.Write([]byte(encryptReply(`{"success":true}`)))
				return
			}
			w.WriteHeader(400)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	hostPort := strings.TrimPrefix(srv.URL, "http://")
	if err := wakeDropbearLAN(context.Background(), hostPort, "admin", wantPass, 22); err != nil {
		t.Fatalf("wakeDropbearLAN failed despite force-logout recovery: %v", err)
	}
	if sshSets != 2 || !loggedOutAtEnd {
		t.Fatalf("expected 2 DEV2_SSH_CFG calls and clean logout, got sshSets=%d loggedOut=%v", sshSets, loggedOutAtEnd)
	}

	// Wrong password must return errAuthRejected
	if err := wakeDropbearLAN(context.Background(), hostPort, "admin", "wrongPass", 22); !errors.Is(err, errAuthRejected) {
		t.Fatalf("expected errAuthRejected on bad password, got: %v", err)
	}
}
