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

// Textos que todo pacote traz, com o tamanho maximo. Fora eles e os programas, nada e aceito.
var texts = map[string]int64{
	"SOURCE.txt": 1 << 20, "NOTICE.txt": 1 << 20, "LICENSE-AGPL-3.0.txt": 1 << 20, "LICENSE-GPL-3.0.txt": 1 << 20, "THIRD_PARTY_LICENSES.txt": 4 << 20,
}

func badPart(lang, part string) error {
	if part == PartPhone || part == PartWifi {
		return nil
	}
	return UserError(tr(lang, "Pacote desconhecido.", "Unknown package."))
}

// wanted diz o que baixar. Os pacotes andam na mesma versao: atualizar um leva junto o outro, se estiver instalado.
func (s *Service) wanted(part string) (out []*pkg) {
	if s.wifiReady() || part == PartWifi { // o basico por ultimo: a pasta dele pode ter o VoWiFi de antes da divisao
		if part == PartWifi || s.version("wifi") != s.ver {
			out = append(out, s.pkgs[1])
		}
	}
	if part == PartPhone || s.installed() != s.ver {
		out = append(out, s.pkgs[0])
	}
	return out
}

// Install baixa e instala um pacote em segundo plano. So com o aceite do usuario.
func (s *Service) Install(ctx context.Context, lang, part string, accept bool) (M, error) {
	if err := badPart(lang, part); err != nil {
		return nil, err
	}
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
		err := s.install(base, s.wanted(part))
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

func (s *Service) install(ctx context.Context, l []*pkg) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	for _, p := range l {
		tmp, fresh := filepath.Join(s.dir, "package.tmp"), filepath.Join(s.dir, p.dir+".new")
		defer os.Remove(tmp)
		defer os.RemoveAll(fresh)
		if err := s.download(ctx, p, tmp); err != nil {
			return err
		}
		if err := os.RemoveAll(fresh); err != nil {
			return err
		}
		if err := extract(tmp, fresh, p); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(fresh, "VERSION"), []byte(s.ver+"\n"), 0o600); err != nil {
			return err
		}
	}
	if len(l) > 1 || l[0].part == PartPhone || s.WifiMode() { // instalar a reserva nao derruba a linha por VoLTE
		s.stopAndWait() // os programas atuais so param depois que todos os novos estao conferidos
	}
	for _, p := range l {
		if err := swap(filepath.Join(s.dir, p.dir)); err != nil {
			return err
		}
	}
	return nil
}

// swap poe dir.new no lugar de dir.
func swap(dir string) error {
	old := dir + ".old"
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if err := os.Rename(dir, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(dir+".new", dir); err != nil {
		return errors.Join(err, os.Rename(old, dir))
	}
	return os.RemoveAll(old)
}

func (s *Service) download(ctx context.Context, p *pkg, path string) error {
	r, err := http.NewRequestWithContext(ctx, "GET", p.url, nil)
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
	s.got, s.total = 0, w.ContentLength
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
	if hex.EncodeToString(sum.Sum(nil)) != p.sum {
		return errors.New("o SHA-256 do pacote baixado nao confere; nada foi instalado")
	}
	return nil
}

func extract(path, dir string, p *pkg) error {
	f, err := os.Open(path)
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
		limit, program := p.programs[h.Name]
		if !program {
			limit = texts[h.Name]
		}
		if limit == 0 || h.Typeflag != tar.TypeReg || h.Size > limit || seen[h.Name] {
			return fmt.Errorf("arquivo inesperado no pacote: %q", h.Name)
		}
		seen[h.Name] = true
		perm := os.FileMode(0o600)
		if program {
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
	for _, l := range []map[string]int64{p.programs, texts} {
		for name := range l {
			if !seen[name] {
				return fmt.Errorf("faltou %q no pacote", name)
			}
		}
	}
	return nil
}

// Remove apaga so o VoWiFi, sem mexer na linha por VoLTE, ou desliga a linha e apaga tudo. Os SMS recebidos ficam, a
// menos que o usuario peca para apagar.
func (s *Service) Remove(ctx context.Context, lang, part string, purge bool) (M, error) {
	if err := badPart(lang, part); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.installing {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "Espere a instalação terminar.", "Wait for the installation to finish."))
	}
	c := s.cfg
	gone := []string{"wifi", filepath.Join("bin", engineBin), filepath.Join("bin", bridgeBin)}
	if part == PartWifi && c.mode() == viaWifi {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "Escolha o VoLTE antes de remover o VoWiFi.", "Choose VoLTE before removing VoWiFi."))
	}
	var err error
	if part == PartPhone {
		gone = []string{"wifi", "bin"}
		c.Enabled, c.Accepted, c.Mode = false, "", ""
		err = s.save(c)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if part == PartPhone {
		s.stopAndWait()
	}
	for _, n := range gone {
		if err := os.RemoveAll(filepath.Join(s.dir, n)); err != nil {
			return nil, err
		}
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
	for _, p := range s.pkgs {
		for _, n := range []string{"SOURCE.txt", "NOTICE.txt", "LICENSE-AGPL-3.0.txt", "LICENSE-GPL-3.0.txt", "THIRD_PARTY_LICENSES.txt"} {
			if b, err := os.ReadFile(filepath.Join(s.dir, p.dir, n)); err == nil {
				out += string(b) + "\n"
			}
		}
	}
	return out
}
