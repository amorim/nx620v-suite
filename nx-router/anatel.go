package main

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	anatelReleaseBase  = "https://github.com/amorim/efira/releases/download/anatel-data/"
	anatelManifestURL  = anatelReleaseBase + "anatel-manifest.json"
	anatelMaxDownloadB = 50 * 1024 * 1024
)

var reAnatelSafeFile = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// Anatel provides zero-CPU streaming pass-through endpoints so browser clients
// can download, verify, decompress, decode, and cache Anatel sites locally
// (IndexedDB) without running XZ/SQLite work on the NX620v CPU or NAND flash.
type Anatel struct{}

func NewAnatel() *Anatel {
	return &Anatel{}
}

// ProxyManifest streams anatel-manifest.json straight from GitHub Releases without decoding or touching flash.
func (a *Anatel) ProxyManifest(w http.ResponseWriter) error {
	cli := &http.Client{Timeout: 30 * time.Second}
	resp, err := cli.Get(anatelManifestURL)
	if err != nil {
		return fmt.Errorf("falha ao consultar manifesto Anatel: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("manifesto Anatel retornou HTTP %d", resp.StatusCode)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, err = io.Copy(w, io.LimitReader(resp.Body, 1<<20))
	return err
}

// ProxyArchive streams the compressed anatel-sites.bin.xz straight to the client with zero CPU decompression and zero flash writes.
func (a *Anatel) ProxyArchive(w http.ResponseWriter, filename string) error {
	name := strings.TrimSpace(filename)
	if name == "" {
		name = "anatel-sites.bin.xz"
	}
	if !reAnatelSafeFile.MatchString(name) || strings.Contains(name, "..") {
		return bad("nome de arquivo inválido")
	}
	cli := &http.Client{Timeout: 180 * time.Second}
	resp, err := cli.Get(anatelReleaseBase + name)
	if err != nil {
		return fmt.Errorf("falha ao baixar %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download Anatel retornou HTTP %d", resp.StatusCode)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	if resp.ContentLength > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	_, err = io.Copy(w, io.LimitReader(resp.Body, anatelMaxDownloadB))
	return err
}
