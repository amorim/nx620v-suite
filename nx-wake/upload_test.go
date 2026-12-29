package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestCompressZipSingleRoundTrip(t *testing.T) {
	raw := bytes.Repeat([]byte("nx620v-router-payload-0123456789"), 2048)
	zipped, err := compressZipSingle("nx-router.new", raw)
	if err != nil {
		t.Fatalf("compressZipSingle error: %v", err)
	}
	if len(zipped) >= len(raw) {
		t.Fatalf("expected compressed output smaller than raw (%d >= %d)", len(zipped), len(raw))
	}
	if zipped[6] != 0 || zipped[7] != 0 {
		t.Fatalf("expected PKZIP flags=0x0000 for BusyBox unzip compatibility, got 0x%02x%02x", zipped[7], zipped[6])
	}
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		t.Fatalf("zip.NewReader error: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "nx-router.new" {
		t.Fatalf("unexpected zip entries: %+v", zr.File)
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatalf("open zip entry: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read zip entry: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("roundtrip mismatch: got %d bytes, want %d", len(got), len(raw))
	}
}

func TestReadScpAck(t *testing.T) {
	if err := readScpAck(bufio.NewReader(bytes.NewReader([]byte{0}))); err != nil {
		t.Fatalf("expected nil on 0x00 ack, got %v", err)
	}
	err := readScpAck(bufio.NewReader(strings.NewReader("\x01permission denied\n")))
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("expected scp error message, got %v", err)
	}
}
