// Package vowifi instala e controla o componente de chamadas por Wi-Fi (VoWiFi).
//
// O componente e outro projeto, com licenca AGPL-3.0. Por isso ele nao faz parte deste binario: o painel
// baixa o pacote so quando o usuario pede, confere o SHA-256 e conversa com os programas por HTTP local.
package vowifi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type M = map[string]any

// Pacote que esta versao do painel aceita. Trocar os tres juntos.
const (
	pkgVersion = "0.1.0"
	pkgURL     = "https://github.com/diogosilvan/mdd-sim-gateway/releases/download/nx620v-vowifi-v" + pkgVersion + "/nx620v-vowifi-" + pkgVersion + "-arm64.tar.gz"
	pkgSHA256  = "60d7d4a8cc2bddb9bb36120277181d63917822afdda720a2578f99deb9ae7b54"
	SourceURL  = "https://github.com/diogosilvan/mdd-sim-gateway"
)

const (
	engineAddr = "127.0.0.1:39001"
	brokerAddr = "127.0.0.1:39002"
	sipPort    = 5062 // o firmware tem um modulo que mexe no trafego da 5060
	engineBin  = "mdd-vowifi"
	bridgeBin  = "mdd-aka-at"
	phoneBin   = "mdd-sip"
)

// UserError e um erro que o usuario pode resolver, ja no idioma dele.
type UserError string

func (e UserError) Error() string { return string(e) }

func tr(lang, pt, en string) string {
	if lang == "en" {
		return en
	}
	return pt
}

// Config fica em vowifi.json, legivel so pelo root: a senha do ramal permite fazer ligacoes pagas.
type Config struct {
	Enabled  bool   `json:"enabled"`
	User     string `json:"user"`
	Password string `json:"password"`
	AreaCode string `json:"area_code"`
	Accepted string `json:"accepted"` // versao do pacote cujos termos o usuario aceitou
}

// Deps e o que o componente usa do painel.
type Deps struct {
	AT      func(cmd string) (string, error)
	LAN     func() (string, error)
	Changed func()
}

type timing struct{ ready, poll, sim, retry, retryMax, stopPhone, stop time.Duration }

var normal = timing{ready: 10 * time.Second, poll: 2 * time.Second, sim: 5 * time.Minute, retry: time.Minute, retryMax: 30 * time.Minute, stopPhone: 5 * time.Second, stop: 2 * time.Second}

type Service struct {
	mu                sync.Mutex
	d                 Deps
	cfgPath, dir, run string // configuracao, componente e arquivos temporarios (RAM)
	url, sum, ver     string
	t                 timing
	command           func(name string, args ...string) *exec.Cmd
	cfg               Config
	ctx               context.Context
	stop              context.CancelFunc
	done, kick        chan struct{}
	phase, fault      string // fase do ciclo de vida e codigo da ultima falha
	token             string
	installing        bool
	got, total        int64
	installErr        string
	api               *http.Client
}

// New le a configuracao; nada roda ate Start. dir e a pasta do painel.
func New(dir string, d Deps) *Service {
	s := &Service{d: d, cfgPath: filepath.Join(dir, "vowifi.json"), dir: filepath.Join(filepath.Dir(dir), "nx-vowifi"), run: filepath.Join(os.TempDir(), "nx-vowifi"),
		url: pkgURL, sum: pkgSHA256, ver: pkgVersion, t: normal, command: exec.Command, kick: make(chan struct{}, 1), phase: "off",
		cfg: Config{User: "casa"}, api: &http.Client{Timeout: 3 * time.Second}}
	b, err := os.ReadFile(s.cfgPath)
	if err == nil {
		err = json.Unmarshal(b, &s.cfg)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Print("vowifi: configuracao ilegivel: ", err)
	}
	return s
}

// save grava por troca de arquivo, para uma queda de energia nunca deixar a configuracao pela metade.
func (s *Service) save(c Config) error {
	b, _ := json.Marshal(c)
	if err := writeFile(s.cfgPath, b, 0o600); err != nil {
		return err
	}
	s.cfg = c
	return nil
}

func writeFile(path string, b []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func (s *Service) bin(name string) string { return filepath.Join(s.dir, "bin", name) }

func (s *Service) installed() string {
	b, _ := os.ReadFile(filepath.Join(s.dir, "bin", "VERSION"))
	return strings.TrimSpace(string(b))
}

// Start liga a linha, se estiver ativada, e a encerra quando ctx acabar.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ctx = ctx
	s.startLocked()
}

func (s *Service) startLocked() {
	if s.ctx == nil || s.ctx.Err() != nil || s.stop != nil || !s.cfg.Enabled || s.installing || s.installed() == "" {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	s.stop, s.done, s.phase, s.fault = cancel, done, "starting", ""
	go func() { defer close(done); s.supervise(ctx) }()
}

// stopAndWait encerra os programas dando baixa na linha.
func (s *Service) stopAndWait() {
	s.mu.Lock()
	stop, done := s.stop, s.done
	s.mu.Unlock()
	if stop == nil {
		return
	}
	stop()
	<-done // a sessao tem prazo para cada programa
	s.mu.Lock()
	if s.done == done {
		s.stop, s.done, s.phase, s.token = nil, nil, "off", ""
	}
	s.mu.Unlock()
}

// Close espera a linha dar baixa antes de o painel sair.
func (s *Service) Close() { s.stopAndWait() }

// Restart refaz a sessao, por exemplo depois de trocar o eSIM.
func (s *Service) Restart() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Service) set(phase, fault string) {
	s.mu.Lock()
	same := s.phase == phase && s.fault == fault
	s.phase, s.fault = phase, fault
	s.mu.Unlock()
	if !same {
		s.d.Changed()
	}
}

// --- API do painel ---

// Status nunca traz a senha: ela sai so por Account.
func (s *Service) Status(ctx context.Context, lang string) M {
	s.mu.Lock()
	c, phase, fault, token, running := s.cfg, s.phase, s.fault, s.token, s.stop != nil
	o := M{"installed": s.installed(), "available": s.ver, "installing": s.installing, "got": s.got, "total": s.total, "install_error": s.installErr,
		"enabled": c.Enabled, "area_code": c.AreaCode, "source_url": SourceURL + "/tree/nx620v-vowifi-v" + s.ver}
	s.mu.Unlock()
	line := M{"state": "off", "code": fault, "voice": false, "sms": false, "in_call": false, "expires_at": nil}
	if running {
		line["state"] = phase
		if phase == "running" {
			if e, err := s.engine(ctx, token); err == nil {
				line = e.line()
			}
		}
	}
	line["message"] = explain(lang, line["state"], line["code"])
	o["line"] = line
	return o
}

// Busy informa se ha uma chamada: parar o painel agora a derrubaria.
func (s *Service) Busy() bool {
	s.mu.Lock()
	token, running := s.token, s.phase == "running"
	s.mu.Unlock()
	if !running {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	e, err := s.engine(ctx, token)
	return err == nil && (e.ActiveCall != nil || e.Pending != nil)
}

// Account devolve os dados para configurar o telefone.
func (s *Service) Account() M {
	s.mu.Lock()
	defer s.mu.Unlock()
	ip, _ := s.d.LAN()
	return M{"server": ip, "port": sipPort, "transport": "UDP", "user": s.cfg.User, "password": s.cfg.Password, "codecs": []string{"G.722", "PCMA", "PCMU"}}
}

func newPassword() string { return rand.Text()[:20] }

type Options struct {
	Enabled     *bool   `json:"enabled"`
	AreaCode    *string `json:"area_code"`
	NewPassword bool    `json:"new_password"`
}

var reArea = regexp.MustCompile(`^([1-9][1-9])?$`)

func (s *Service) Configure(ctx context.Context, lang string, q Options) (M, error) {
	s.mu.Lock()
	c := s.cfg
	if q.AreaCode != nil {
		c.AreaCode = strings.TrimSpace(*q.AreaCode)
	}
	if !reArea.MatchString(c.AreaCode) {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "O DDD deve ter dois dígitos, sem zero.", "The area code must have two digits, without zeros."))
	}
	if q.Enabled != nil {
		if c.Enabled = *q.Enabled; c.Enabled && s.installed() == "" {
			s.mu.Unlock()
			return nil, UserError(tr(lang, "Instale o componente antes.", "Install the component first."))
		}
	}
	if c.Password == "" || q.NewPassword {
		c.Password = newPassword()
	}
	changed := c.AreaCode != s.cfg.AreaCode || c.Password != s.cfg.Password
	if err := s.save(c); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	running := s.stop != nil
	s.mu.Unlock()
	switch {
	case !c.Enabled:
		s.stopAndWait()
	case running && changed:
		s.Restart()
	default:
		s.mu.Lock()
		s.startLocked()
		s.mu.Unlock()
	}
	return s.Status(ctx, lang), nil
}

// SMS le as mensagens que chegaram por VoWiFi, da mais nova para a mais antiga.
func (s *Service) SMS(limit int) ([]M, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, "sms.jsonl"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	out := []M{}
	lines := strings.Split(string(b), "\n")
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		var m M
		if json.Unmarshal([]byte(lines[i]), &m) == nil {
			out = append(out, M{"id": m["id"], "at": m["at"], "from": m["from"], "text": m["text"]})
		}
	}
	return out, nil
}

// --- Estado do motor ---

type layer struct {
	Condition string `json:"condition"`
	Available bool   `json:"available"`
	Code      string `json:"code"`
}

type engineStatus struct {
	Runtime struct {
		Condition string `json:"condition"`
		Code      string `json:"code"`
		Health    *struct {
			Expires *time.Time `json:"ims_expires_at"`
		} `json:"health"`
	} `json:"runtime"`
	Tunnel     layer `json:"tunnel"`
	IMS        layer `json:"ims"`
	Voice      layer `json:"voice"`
	Messaging  layer `json:"messaging"`
	ActiveCall *M    `json:"active_call"`
	Pending    *M    `json:"pending_incoming_call"`
}

func (s *Service) engine(ctx context.Context, token string) (engineStatus, error) {
	var e engineStatus
	r, err := http.NewRequestWithContext(ctx, "GET", "http://"+engineAddr+"/v1/status", nil)
	if err != nil {
		return e, err
	}
	r.Header.Set("Authorization", "Bearer "+token)
	w, err := s.api.Do(r)
	if err != nil {
		return e, err
	}
	defer w.Body.Close()
	if w.StatusCode != 200 {
		return e, fmt.Errorf("motor: HTTP %d", w.StatusCode)
	}
	return e, json.NewDecoder(http.MaxBytesReader(nil, w.Body, 1<<20)).Decode(&e)
}

func (e engineStatus) line() M {
	state, code := "registering", e.Runtime.Code
	switch e.Runtime.Condition {
	case "failed":
		state = "failed"
	case "running":
		switch {
		case e.IMS.Available:
			state, code = "registered", ""
		case e.Tunnel.Condition == "degraded":
			state, code = "recovering", e.Tunnel.Code
		default:
			state, code = "recovering", e.IMS.Code
		}
	}
	var until any
	if h := e.Runtime.Health; h != nil && h.Expires != nil {
		until = h.Expires.Unix()
	}
	return M{"state": state, "code": code, "voice": e.Voice.Available, "sms": e.Messaging.Available, "in_call": e.ActiveCall != nil, "expires_at": until}
}

func explain(lang string, state, code any) string {
	switch code {
	case "sim_unreadable":
		return tr(lang, "Não consegui ler o chip. Confira se há um perfil ativo.", "Could not read the SIM. Check that a profile is active.")
	case "no_lan":
		return tr(lang, "Não encontrei o endereço do roteador na rede de casa.", "Could not find the router's address on the home network.")
	case "component_stopped", "component_not_ready":
		return tr(lang, "Um programa do componente parou. O painel tenta de novo sozinho.", "A component program stopped. The panel will try again by itself.")
	}
	if state == "failed" {
		return tr(lang, "A operadora não aceitou a linha, ou não respondeu. O componente tenta de novo, com intervalos cada vez maiores.",
			"The carrier did not accept the line, or did not answer. The component tries again, waiting longer each time.")
	}
	return ""
}
