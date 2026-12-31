package vowifi

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	_ "golang.org/x/crypto/x509roots/fallback" // o roteador nao tem a lista de autoridades
)

const maxPackage = 40 << 20

// Tudo o que o pacote pode trazer, com o tamanho maximo de cada arquivo. O resto e recusado.
var allowed = map[string]int64{
	engineBin: 48 << 20, bridgeBin: 24 << 20, phoneBin: 24 << 20, volteBin: 24 << 20,
	"SOURCE.txt": 1 << 20, "NOTICE.txt": 1 << 20, "LICENSE-AGPL-3.0.txt": 1 << 20, "LICENSE-GPL-3.0.txt": 1 << 20, "THIRD_PARTY_LICENSES.txt": 4 << 20,
}

// Install baixa e instala o pacote em segundo plano. So com o aceite do usuario.
func (s *Service) Install(ctx context.Context, lang string, accept bool) (M, error) {
	if !accept {
		return nil, UserError(tr(lang, "Leia e aceite os avisos antes de instalar.", "Read and accept the notices before installing."))
	}
	s.mu.Lock()
	if s.installing {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "A instalação já está em andamento.", "The installation is already running."))
	}
	base := s.ctx
	if base == nil || base.Err() != nil {
		s.mu.Unlock()
		return nil, errors.New("vowifi: parado")
	}
	s.installing, s.got, s.total, s.installErr = true, 0, 0, ""
	s.mu.Unlock()
	go func() {
		err := s.install(base)
		s.mu.Lock()
		if err == nil {
			c := s.cfg
			if c.Accepted = s.ver; c.Password == "" {
				c.Password = newPassword()
			}
			err = s.save(c)
		}
		s.installing = false
		if err != nil {
			log.Print("vowifi: instalacao: ", err)
			s.installErr = err.Error()
		}
		s.startLocked()
		s.mu.Unlock()
		s.d.Changed()
	}()
	return s.Status(ctx, lang), nil
}

type counter struct {
	s *Service
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	c.s.mu.Lock()
	c.s.got = c.n
	c.s.mu.Unlock()
	return len(p), nil
}

func (s *Service) install(ctx context.Context) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	pkg, fresh := filepath.Join(s.dir, "package.tmp"), filepath.Join(s.dir, "bin.new")
	defer os.Remove(pkg)
	defer os.RemoveAll(fresh)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if err := s.download(ctx, pkg); err != nil {
		return err
	}
	if err := os.RemoveAll(fresh); err != nil {
		return err
	}
	if err := extract(pkg, fresh); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(fresh, "VERSION"), []byte(s.ver+"\n"), 0o600); err != nil {
		return err
	}
	s.stopAndWait() // os programas atuais so param depois que os novos estao conferidos
	cur, old := filepath.Join(s.dir, "bin"), filepath.Join(s.dir, "bin.old")
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if err := os.Rename(cur, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(fresh, cur); err != nil {
		return errors.Join(err, os.Rename(old, cur))
	}
	return os.RemoveAll(old)
}

func (s *Service) download(ctx context.Context, path string) error {
	r, err := http.NewRequestWithContext(ctx, "GET", s.url, nil)
	if err != nil {
		return err
	}
	w, err := http.DefaultClient.Do(r)
	if err != nil {
		return fmt.Errorf("falha ao baixar: %w", err)
	}
	defer w.Body.Close()
	if w.StatusCode != 200 {
		return fmt.Errorf("falha ao baixar: HTTP %d", w.StatusCode)
	}
	if w.ContentLength > maxPackage {
		return errors.New("pacote grande demais")
	}
	s.mu.Lock()
	s.total = w.ContentLength
	s.mu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum, &counter{s: s}), io.LimitReader(w.Body, maxPackage+1))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return fmt.Errorf("falha ao baixar: %w", err)
	}
	if hex.EncodeToString(sum.Sum(nil)) != s.sum {
		return errors.New("o SHA-256 do pacote baixado nao confere; nada foi instalado")
	}
	return nil
}

func extract(pkg, dir string) error {
	f, err := os.Open(pkg)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	seen := map[string]bool{}
	for t := tar.NewReader(gz); ; {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		limit, ok := allowed[h.Name]
		if !ok || h.Typeflag != tar.TypeReg || h.Size > limit || seen[h.Name] {
			return fmt.Errorf("arquivo inesperado no pacote: %q", h.Name)
		}
		seen[h.Name] = true
		perm := os.FileMode(0o600)
		if h.Name == engineBin || h.Name == bridgeBin || h.Name == phoneBin || h.Name == volteBin {
			perm = 0o700
		}
		out, err := os.OpenFile(filepath.Join(dir, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, t)
		if err == nil {
			err = out.Sync()
		}
		if e := out.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
	}
	for name := range allowed {
		if !seen[name] {
			return fmt.Errorf("faltou %q no pacote", name)
		}
	}
	return nil
}

// Remove desliga a linha e apaga os programas. Os SMS recebidos ficam, a menos que o usuario peca para apagar.
func (s *Service) Remove(ctx context.Context, lang string, purge bool) (M, error) {
	s.mu.Lock()
	if s.installing {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "Espere a instalação terminar.", "Wait for the installation to finish."))
	}
	c := s.cfg
	c.Enabled, c.Accepted = false, ""
	err := s.save(c)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.stopAndWait()
	if err := os.RemoveAll(filepath.Join(s.dir, "bin")); err != nil {
		return nil, err
	}
	if purge {
		for _, n := range []string{"sms.jsonl", "sent.jsonl", "delivery.jsonl"} {
			if err := os.Remove(filepath.Join(s.dir, n)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	return s.Status(ctx, lang), nil
}

// License devolve os textos que acompanham os programas instalados.
func (s *Service) License() string {
	out := ""
	for _, n := range []string{"SOURCE.txt", "NOTICE.txt", "LICENSE-AGPL-3.0.txt", "LICENSE-GPL-3.0.txt", "THIRD_PARTY_LICENSES.txt"} {
		b, _ := os.ReadFile(filepath.Join(s.dir, "bin", n))
		out += string(b) + "\n"
	}
	return out
}
