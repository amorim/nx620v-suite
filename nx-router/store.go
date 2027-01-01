package main

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

const minPIN = 4

type Config struct {
	PIN          string            `json:"pin,omitempty"`      // legado em texto plano (migrado para pin_hash ao salvar)
	PINHash      string            `json:"pin_hash,omitempty"` // PBKDF2-HMAC-SHA256 salgado; vazio = sem PIN
	PINSetupDone bool              `json:"pin_setup_done,omitempty"`
	Listen       string            `json:"listen"` // vazio: IPv4 da br0
	Port         int               `json:"port"`
	Poll         float64           `json:"poll_interval_sec"`
	Lat          string            `json:"antenna_lat"`
	Lon          string            `json:"antenna_lon"`
	Pass         string            `json:"admin_pass"` // senha do roteador, para a API da TP-Link
	State        map[string]string `json:"state"`      // ajustes salvos das funcoes
	Presets      []Preset          `json:"presets"`    // nil: ainda nao semeado
	Passes       []Pass            `json:"starlink_passes"`
}

func (c Config) HasPIN() bool {
	return c.PINHash != "" || c.PIN != ""
}

// Valores iniciais; so o que difere deles e gravado.
var defaults = map[string]string{
	"starlink_earfcn": "3425", "starlink_plmn": "72435", "starlink_apn": "zap.vivo.com.br", "starlink_ipv4_only": "1",
	"starlink_force_plmn": "0", "starlink_fast_pdn": "1", "starlink_pause_mobiledog": "1", "starlink_keepalive": "1", "starlink_active": "0",
	"fan_mode": "curve", "fan_manual_gear": "3", "fan_temp_low": "55", "fan_temp_mid": "65", "fan_temp_turbo": "72", "fan_hysteresis": "3",
	"fan_boot_reapply": "0", "wifi_160_enforce": "0", "wifi_160_channel": "36", "privacy_locked": "0", "boot_reapply_enabled": "0",
	"status_led_phone": "1", "tls_force_https": "0", "auto_update": "0", "update_repo": defaultUpdateRepo, "clat_mode": "auto",
}

// Store guarda as configuracoes em um JSON. So grava quando algo muda, para poupar a flash.
type Store struct {
	mu   sync.RWMutex
	path string
	c    Config
}

func openStore(path string) (*Store, error) {
	s := &Store{path: path, c: Config{Port: 8620, Poll: 2}}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(b, &s.c); err != nil {
			return nil, errors.New("configuração inválida em " + path + ": " + err.Error())
		}
	}
	if s.c.Port < 1 || s.c.Port > 65535 {
		return nil, errors.New("porta inválida em " + path)
	}
	s.c.Poll = max(2, min(15, s.c.Poll))
	if s.c.Presets == nil {
		s.c.Presets = starterPresets()
	}
	return s, nil
}

// Get devolve uma copia; listas e mapas nao devem ser alterados por quem le.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.c
}

// S le um ajuste salvo ou o valor inicial.
func (s *Store) S(key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.c.State[key]; ok {
		return v
	}
	return defaults[key]
}

func (s *Store) Set(kv map[string]string) error {
	return s.Update(func(c *Config) {
		for k, v := range kv {
			if v == defaults[k] {
				delete(c.State, k)
			} else {
				c.State[k] = v
			}
		}
	})
}

func (s *Store) Update(f func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.c
	if n.State = maps.Clone(s.c.State); n.State == nil {
		n.State = map[string]string{}
	}
	n.Presets = append([]Preset{}, s.c.Presets...)
	n.Passes = append([]Pass{}, s.c.Passes...)
	f(&n)
	if len(n.State) == 0 && len(s.c.State) == 0 {
		n.State = s.c.State
	}
	if len(n.Passes) == 0 && len(s.c.Passes) == 0 {
		n.Passes = s.c.Passes
	}
	if reflect.DeepEqual(n, s.c) {
		return nil
	}
	b, err := json.MarshalIndent(n, "", "  ")
	if err != nil {
		return err
	}
	// Grava ao lado e troca: uma queda de energia nao corrompe o arquivo.
	t, err := os.CreateTemp(filepath.Dir(s.path), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	_, err = t.Write(b) // CreateTemp ja usa permissao 0600
	if err == nil {
		err = t.Sync()
	}
	if e := t.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(t.Name(), s.path)
	}
	if err == nil {
		s.c = n
	}
	return err
}

func checkPIN(p string) (string, error) {
	p = strings.TrimSpace(p)
	if len(p) < minPIN {
		return "", badRequest("O PIN precisa ter pelo menos " + strconv.Itoa(minPIN) + " caracteres.")
	}
	return p, nil
}
