// Package telegram e o bot de Telegram do painel: consultas, avisos e ajustes com retorno automatico.
package telegram

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Lang e o idioma do bot: "pt" ou "en".
type Lang string

func ParseLang(s string) Lang {
	if len(s) >= 2 && (s[:2] == "en" || s[:2] == "EN") {
		return "en"
	}
	return "pt"
}

func (l Lang) T(pt, en string) string {
	if l == "en" {
		return en
	}
	return pt
}

// Config fica em telegram.json, separado do resto do painel e com permissao 0600: guarda o token do bot.
type Config struct {
	Enabled   bool    `json:"enabled"`
	Lang      Lang    `json:"lang"`
	Token     string  `json:"token"`
	Username  string  `json:"username"` // do bot
	Owner     int64   `json:"owner"`    // unico usuario do Telegram atendido
	OwnerName string  `json:"owner_name"`
	Alerts    bool    `json:"alerts"`
	TempMax   float64 `json:"temp_max"`
	SMSAlert  bool    `json:"sms_alert"` // avisa que chegou, sem o texto
	SMSText   bool    `json:"sms_text"`  // permite mostrar o texto no Telegram
	SMSPush   bool    `json:"sms_push"`  // o aviso de chegada traz a mensagem inteira
}

func (c Config) configured() bool { return c.Token != "" && c.Owner != 0 }

func defaultConfig() Config {
	return Config{Enabled: true, Lang: "pt", Alerts: true, TempMax: 90, SMSAlert: true}
}

type Store struct {
	mu  sync.Mutex
	dir string
	c   Config
}

func openStore(dir string) (*Store, error) {
	s := &Store{dir: dir, c: defaultConfig()}
	b, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &s.c)
	}
	if err != nil {
		s.c = defaultConfig()
	}
	return s, err
}

func (s *Store) path() string { return filepath.Join(s.dir, "telegram.json") }

func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c
}

// Update so grava se algo mudou, para poupar a flash.
func (s *Store) Update(f func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.c
	f(&n)
	if n == s.c {
		return nil
	}
	if err := writeJSON(s.path(), n); err != nil {
		return err
	}
	s.c = n
	return nil
}

// writeJSON grava ao lado e troca: uma queda de energia nao corrompe o arquivo.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	t, err := os.CreateTemp(filepath.Dir(path), ".tg-*") // ja nasce com 0600
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	_, err = t.Write(b)
	if err == nil {
		err = t.Sync()
	}
	if e := t.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(t.Name(), path)
}
