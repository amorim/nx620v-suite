package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeARM64ELF() []byte {
	b := make([]byte, 256)
	copy(b[:4], "\x7fELF")
	b[4] = 2    // 64-bit
	b[5] = 1    // little-endian
	b[18] = 0xb7 // AArch64
	b[19] = 0x00
	copy(b[64:], "nx-router-test-payload")
	return b
}

func TestUpdaterCheckVerifyApplyAndGuards(t *testing.T) {
	elfBytes := fakeARM64ELF()
	sum := sha256.Sum256(elfBytes)
	goodSHA := hex.EncodeToString(sum[:])

	tamperMode := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/londresarthur/nx620v-suite/releases":
			rels := []ghRelease{
				{
					TagName:     "nx-router-v9.9.9",
					HTMLURL:     "https://github.com/londresarthur/nx620v-suite/releases/tag/nx-router-v9.9.9",
					Body:        "Nova versao de teste",
					PublishedAt: "2027-01-01T00:00:00Z",
					Assets: []ghAsset{
						{
							Name:               updateAssetName,
							BrowserDownloadURL: srv.URL + "/download/nx-router-linux-arm64",
							Digest:             "sha256:" + goodSHA,
							Size:               int64(len(elfBytes)),
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(rels)
		case "/download/nx-router-linux-arm64":
			if tamperMode {
				bad := append([]byte(nil), elfBytes...)
				bad[100] ^= 0xFF
				_, _ = w.Write(bad)
				return
			}
			_, _ = w.Write(elfBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	busyReason := ""
	spawnedCmd := ""
	u := NewUpdater(st, dir, nil, func() string { return busyReason }, nil)
	u.apiBase = srv.URL
	u.spawnSwap = func(cmd string) error {
		spawnedCmd = cmd
		return nil
	}

	// Default auto_update must be OFF
	if u.Status().AutoUpdate {
		t.Fatalf("expected auto_update=false by default")
	}

	// 1. Check finds newer v9.9.9 with valid SHA-256
	got, err := u.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !got.UpdateAvailable || got.LatestVersion != "9.9.9" || got.ExpectedSHA256 != goodSHA {
		t.Fatalf("unexpected check status: %+v", got)
	}

	// 2. Toggle auto_update persists cleanly
	got, err = u.SetAutoUpdate(true)
	if err != nil || !got.AutoUpdate {
		t.Fatalf("SetAutoUpdate(true): %+v err=%v", got, err)
	}
	if st.S("auto_update") != "1" {
		t.Fatalf("auto_update not persisted in store")
	}

	// 3. Busy guard blocks Apply while eSIM/Speedtest/160MHz is active
	busyReason = "operação de eSIM em andamento"
	if _, err := u.Apply(context.Background()); err == nil {
		t.Fatalf("expected Apply to be blocked when busy")
	}
	busyReason = ""

	// 4. Tampered binary is rejected on SHA-256 mismatch
	tamperMode = true
	if _, err := u.Apply(context.Background()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 rejection on tampered binary, got: %v", err)
	}
	tamperMode = false

	// 5. Clean binary downloads, validates ELF + SHA-256, writes nx-router.new, and dispatches swap
	got, err = u.Apply(context.Background())
	if err != nil {
		t.Fatalf("Apply clean: %v", err)
	}
	if !got.Applying || !strings.Contains(spawnedCmd, "install") {
		t.Fatalf("expected install swap dispatch, got status=%+v cmd=%q", got, spawnedCmd)
	}
	written, err := os.ReadFile(filepath.Join(dir, "nx-router.new"))
	if err != nil || !bytes.Equal(written, elfBytes) {
		t.Fatalf("nx-router.new mismatch: err=%v len=%d", err, len(written))
	}
}

func TestVersionComparison(t *testing.T) {
	a, _, ok1 := parseVersionTuple("nx-router-v2.0.1")
	b, _, ok2 := parseVersionTuple("2.0.0")
	c, _, ok3 := parseVersionTuple("nx-router-v2.0.0-1")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("parseVersionTuple failed")
	}
	if !versionNewer(a, b) || !versionNewer(c, b) || versionNewer(b, a) {
		t.Fatalf("unexpected version ordering: a=%v b=%v c=%v", a, b, c)
	}
}
