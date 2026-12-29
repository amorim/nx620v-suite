package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
