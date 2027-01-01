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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type M = map[string]any

// Pacotes que esta versao do painel aceita, sempre da mesma versao: o basico, com VoLTE e o ramal, e o VoWiFi, opcional.
// Trocar a versao e os dois SHA-256 juntos.
const (
	pkgVersion = "0.2.2"
	pkgTag     = "v" + pkgVersion
	phoneSHA   = "a1742f492027a576c3d2e5df9d608dd4bf3c6bc009c554c04178521f7999f892"
	wifiSHA    = "8750f23f4ace8e93f8129199a2476b94e7b344504582a61ab3199a55a8b4c473"
	SourceURL  = "https://github.com/diogosilvan/nx620v-phone"
)

const (
	PartPhone = "phone"
	PartWifi  = "vowifi"
)

// pkg e um dos downloads. Cada um fica na propria pasta e e trocado por inteiro.
type pkg struct {
	part, dir, url, sum string
	programs            map[string]int64 // tamanho maximo de cada um
}

func packages() []*pkg {
	url := func(name string) string {
		return SourceURL + "/releases/download/" + pkgTag + "/nx620v-" + name + "-" + pkgVersion + "-arm64.tar.gz"
	}
	return []*pkg{
		{PartPhone, "bin", url(PartPhone), phoneSHA, map[string]int64{phoneBin: 24 << 20, volteBin: 24 << 20}},
		{PartWifi, "wifi", url(PartWifi), wifiSHA, map[string]int64{engineBin: 48 << 20, bridgeBin: 24 << 20}},
	}
}

const (
	engineAddr  = "127.0.0.1:39001"
	brokerAddr  = "127.0.0.1:39002"
	defaultPort = 5062 // o firmware tem um modulo que mexe no trafego da 5060
	engineBin   = "mdd-vowifi"
	bridgeBin   = "mdd-aka-at"
	phoneBin    = "mdd-sip"
	volteBin    = "mdd-volte" // no lugar do motor e da ponte, usa as chamadas do proprio modem
)

// Por onde a linha sai. Nunca os dois juntos: a operadora dividiria as chamadas entre eles.
const (
	viaWifi  = "vowifi"
	viaVolte = "volte"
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
	Enabled  bool                `json:"enabled"`
	User     string              `json:"user"`
	Password string              `json:"password"`
	AreaCode string              `json:"area_code"`
	Port     int                 `json:"port,omitempty"`             // 0: a porta padrao
	MaxCall  int                 `json:"max_call_minutes,omitempty"` // 0: 120 minutos
	Mode     string              `json:"mode,omitempty"`             // vazio: VoLTE
	IMSVolte bool                `json:"ims_volte,omitempty"`        // a linha por VoLTE ligou o IMS e o painel precisa desligar
	IMSOff   bool                `json:"ims_off,omitempty"`          // desligar o VoLTE do modem enquanto a linha estiver registrada
	IMSSaved bool                `json:"ims_saved,omitempty"`        // o painel desligou o VoLTE e precisa devolver
	Intl     bool                `json:"international,omitempty"`    // aceitar ligacoes para outros paises
	Profiles map[string]approval `json:"profiles,omitempty"`
	Accepted string              `json:"accepted"` // versao do pacote cujos termos o usuario aceitou
}

func (c Config) port() int {
	if c.Port == 0 {
		return defaultPort
	}
	return c.Port
}

func (c Config) mode() string {
	if c.Mode == viaWifi {
		return viaWifi
	}
	return viaVolte
}

func (c Config) maxCall() int {
	if c.MaxCall == 0 {
		return 120
	}
	return c.MaxCall
}

// Deps e o que o componente usa do painel.
type Deps struct {
	AT      func(cmd string) (string, error)
	LAN     func() (string, error)
	IMS     func() (bool, error) // o VoLTE do modem esta ligado?
	SetIMS  func(on bool) error
	Changed func()
}

type timing struct{ ready, poll, sim, noSIM, sms, report, quick, net, retry, retryMax, stopPhone, stop, stopVolte, ims, imsGrace time.Duration }

var normal = timing{ready: 10 * time.Second, poll: 2 * time.Second, sim: 30 * time.Second, noSIM: time.Minute, sms: 90 * time.Second, report: 8 * time.Second, quick: 5 * time.Second, net: time.Minute, ims: 5 * time.Second, imsGrace: 10 * time.Minute, retry: time.Minute, retryMax: 30 * time.Minute, stopPhone: 5 * time.Second, stop: 2 * time.Second, stopVolte: 15 * time.Second}

type Service struct {
	mu                sync.Mutex
	d                 Deps
	cfgPath, dir, run string // configuracao, componente e arquivos temporarios (RAM)
	ver               string
	pkgs              []*pkg
	t                 timing
	command           func(name string, args ...string) *exec.Cmd
	cfg               Config
	ctx               context.Context
	stop              context.CancelFunc
	done, kick        chan struct{}
	phase, fault      string // fase do ciclo de vida e codigo da ultima falha
	token, network    string // network: MCC-MNC da operadora
	since             time.Time
	sim               active
	names             map[string]string // ICCID -> nome, vindo da aba eSIM
	held              int
	lookup            func(ctx context.Context, host string) (bool, error)
	imsMu             sync.Mutex // protege os dois campos abaixo e as mudancas no modem
	imsChecked        bool
	volte             bool // ha uma sessao por VoLTE usando o IMS
	imsKeep           bool // o usuario ja usava o IMS antes dela
	smsDoubt          bool // o ultimo SMS desta sessao ficou sem confirmacao
	sentMu            sync.Mutex
	lastReg           time.Time
	pids              []int
	j                 journal
	installing        bool
	got, total        int64
	installErr        string
	api               *http.Client
}

// New le a configuracao; nada roda ate Start. dir e a pasta do painel.
func New(dir string, d Deps) *Service {
	s := &Service{d: d, cfgPath: filepath.Join(dir, "vowifi.json"), dir: filepath.Join(filepath.Dir(dir), "nx-vowifi"), run: filepath.Join(os.TempDir(), "nx-vowifi"),
		pkgs: packages(), ver: pkgVersion, t: normal, command: exec.Command, lookup: hostExists, kick: make(chan struct{}, 1), phase: "off",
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

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// bin acha um programa. Antes da divisao em dois pacotes, os do VoWiFi ficavam junto com os outros.
func (s *Service) bin(name string) string {
	if name == engineBin || name == bridgeBin {
		if p := filepath.Join(s.dir, "wifi", name); isFile(p) {
			return p
		}
	}
	return filepath.Join(s.dir, "bin", name)
}

// volteReady: pacotes antigos nao trazem o programa de VoLTE.
func (s *Service) volteReady() bool { return isFile(s.bin(volteBin)) }

func (s *Service) wifiReady() bool { return isFile(s.bin(engineBin)) && isFile(s.bin(bridgeBin)) }

func (s *Service) version(dir string) string {
	b, _ := os.ReadFile(filepath.Join(s.dir, dir, "VERSION"))
	return strings.TrimSpace(string(b))
}

func (s *Service) installed() string { return s.version("bin") }

// intlReady: o ramal recusa campos que nao conhece, entao versoes antigas nao podem receber esta opcao.
func (s *Service) intlReady() bool { return atLeast(s.installed(), intlSince) }

const intlSince = "0.2.2"

// atLeast compara versoes X.Y.Z; o que nao for uma versao conta como antigo.
func atLeast(have, want string) bool {
	parse := func(v string) []int {
		n := make([]int, 3)
		if c, _ := fmt.Sscanf(v, "%d.%d.%d", &n[0], &n[1], &n[2]); c != 3 {
			return nil
		}
		return n
	}
	h := parse(have)
	return h != nil && slices.Compare(h, parse(want)) >= 0
}

// outdated: algum pacote instalado nao e o desta versao do painel. Os programas so funcionam juntos na mesma versao.
func (s *Service) outdated() bool {
	return s.installed() != "" && s.installed() != s.ver || s.wifiReady() && s.version(filepath.Base(filepath.Dir(s.bin(engineBin)))) != s.ver
}

// WifiMode diz se a linha usa o VoWiFi. No VoLTE, os SMS sao do modem.
func (s *Service) WifiMode() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.mode() == viaWifi && s.wifiReady()
}

// Start liga a linha, se estiver ativada, e a encerra quando ctx acabar.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ctx, s.lastReg = ctx, time.Now()
	go s.imsLoop(ctx)
	s.startLocked()
}

func (s *Service) startLocked() {
	if s.ctx == nil || s.ctx.Err() != nil || s.stop != nil || s.held > 0 || !s.cfg.Enabled || s.installing || s.installed() == "" {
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
		s.stop, s.done, s.phase, s.token, s.pids = nil, nil, "off", "", nil
	}
	s.mu.Unlock()
	s.j.setNext(0)
	s.j.add("line", "info", "Linha desligada.", "Line turned off.", "")
}

// Close espera a linha dar baixa antes de o painel sair.
func (s *Service) Close() { s.stopAndWait(); s.imsClose() }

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
	since, network, pids := s.since, s.network, s.pids
	o := M{"installed": s.installed(), "available": s.ver, "installing": s.installing, "got": s.got, "total": s.total, "install_error": s.installErr,
		"enabled": c.Enabled, "area_code": c.AreaCode, "user": c.User, "port": c.port(), "max_call_minutes": c.maxCall(), "mode": c.mode(), "volte_ready": s.volteReady(), "wifi_ready": s.wifiReady(), "outdated": s.outdated(), "ims_off": c.IMSOff, "international": c.Intl, "international_ready": s.intlReady(), "ims_changed": c.IMSSaved, "source_url": SourceURL + "/tree/" + pkgTag}
	o["profile"], o["profiles"] = s.profilesLocked()
	s.mu.Unlock()
	line := M{"state": "off", "code": fault, "voice": false, "sms": false, "in_call": false, "expires_at": nil}
	var info M
	if running {
		line["state"] = phase
		if phase == "running" {
			if e, err := s.engine(ctx, token); err == nil {
				line = e.line()
				info = M{"since": since.Unix(), "network": network, "tunnel": e.Tunnel.Condition, "memory_kb": memory(pids), "alive_at": e.alive()}
			}
		}
	}
	line["message"] = explain(lang, line["state"], line["code"])
	s.j.mu.Lock()
	o["restarts"], o["next_attempt"] = s.j.restarts, nil
	if time.Now().Before(s.j.next) {
		o["next_attempt"] = s.j.next.Unix()
	}
	s.j.mu.Unlock()
	o["line"], o["info"] = line, info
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
	return M{"server": ip, "port": s.cfg.port(), "transport": "UDP", "user": s.cfg.User, "password": s.cfg.Password, "codecs": []string{"G.722", "PCMA", "PCMU"}}
}

func newPassword() string { return rand.Text()[:20] }

type Options struct {
	Enabled     *bool   `json:"enabled"`
	AreaCode    *string `json:"area_code"`
	NewPassword bool    `json:"new_password"`
	User        *string `json:"user"`
	Password    *string `json:"password"`
	Port        *int    `json:"port"`
	MaxCall     *int    `json:"max_call_minutes"`
	IMSOff      *bool   `json:"ims_off"`
	Mode        *string `json:"mode"`
	Intl        *bool   `json:"international"`
}

var (
	reArea = regexp.MustCompile(`^([1-9][1-9])?$`)
	reUser = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	rePass = regexp.MustCompile(`^[!#-\[\]-~]{12,64}$`) // sem espaco, aspas nem barra invertida, que atrapalham alguns telefones
)

// apply poe em c o que veio do usuario.
func (q Options) apply(lang string, c *Config) error {
	if q.AreaCode != nil {
		c.AreaCode = strings.TrimSpace(*q.AreaCode)
	}
	if q.User != nil {
		c.User = strings.TrimSpace(*q.User)
	}
	if q.Password != nil {
		c.Password = *q.Password
	}
	if q.Port != nil {
		c.Port = *q.Port
	}
	if q.IMSOff != nil {
		c.IMSOff = *q.IMSOff
	}
	if q.MaxCall != nil {
		c.MaxCall = *q.MaxCall
	}
	if q.Mode != nil {
		c.Mode = *q.Mode
	}
	if q.Intl != nil {
		c.Intl = *q.Intl
	}
	switch {
	case q.Mode != nil && *q.Mode != viaWifi && *q.Mode != viaVolte:
		return UserError(tr(lang, "Escolha VoWiFi ou VoLTE.", "Choose VoWiFi or VoLTE."))
	case !reArea.MatchString(c.AreaCode):
		return UserError(tr(lang, "O DDD deve ter dois dígitos, sem zero.", "The area code must have two digits, without zeros."))
	case !reUser.MatchString(c.User):
		return UserError(tr(lang, "Usuário: até 32 letras sem acento, números, ponto, hífen ou sublinhado.", "User: up to 32 plain letters, digits, dots, hyphens or underscores."))
	case q.Password != nil && !rePass.MatchString(c.Password):
		return UserError(tr(lang, "A senha precisa de 12 a 64 caracteres, sem espaços, acentos, aspas ou barra invertida.", "The password needs 12 to 64 characters, without spaces, accents, quotes or backslashes."))
	case q.Port != nil && (c.Port < 1024 || c.Port > 65535):
		return UserError(tr(lang, "A porta deve ficar entre 1024 e 65535.", "The port must be between 1024 and 65535."))
	case c.port() == 5060:
		return UserError(tr(lang, "O firmware do roteador altera o tráfego da porta 5060. Use outra, como a 5062.", "The router firmware changes traffic on port 5060. Use another one, such as 5062."))
	case q.MaxCall != nil && (c.MaxCall < 1 || c.MaxCall > 600):
		return UserError(tr(lang, "A duração máxima deve ficar entre 1 e 600 minutos.", "The longest call must be between 1 and 600 minutes."))
	}
	return nil
}

func (s *Service) Configure(ctx context.Context, lang string, q Options) (M, error) {
	s.mu.Lock()
	c := s.cfg
	if err := q.apply(lang, &c); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if q.Mode != nil && c.mode() == viaVolte && !s.volteReady() {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "O componente instalado não traz o VoLTE. Atualize-o antes.", "The installed component does not include VoLTE. Update it first."))
	}
	if q.Intl != nil && c.Intl && !s.intlReady() {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "O ramal instalado não faz ligações internacionais. Atualize o componente antes.", "The installed extension cannot call other countries. Update the component first."))
	}
	if q.Mode != nil && c.mode() == viaWifi && !s.wifiReady() {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "Instale o VoWiFi antes.", "Install VoWiFi first."))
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
	line := func(c Config) [3]any {
		return [3]any{c.User + "\n" + c.Password + "\n" + c.AreaCode + "\n" + c.mode() + "\n" + strconv.FormatBool(c.Intl), c.port(), c.maxCall()}
	}
	changed := line(c) != line(s.cfg) // o que so vale depois de reiniciar a linha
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
		s.j.add("line", "info", "Ajustes alterados. A linha recomeça.", "Settings changed. The line restarts.", "")
		s.Restart()
	default:
		s.mu.Lock()
		s.startLocked()
		s.mu.Unlock()
	}
	return s.Status(ctx, lang), nil
}

// Log devolve os eventos, as chamadas e os telefones vistos desde que o painel ligou.
func (s *Service) Log(lang string) M { return s.j.view(lang) }

func (s *Service) ClearLog() { s.j.clear() }

// RestartLine refaz o registro na operadora a pedido do usuario.
func (s *Service) RestartLine(ctx context.Context, lang string) (M, error) {
	s.mu.Lock()
	running := s.stop != nil
	s.mu.Unlock()
	if !running {
		return nil, UserError(tr(lang, "Ligue a linha antes.", "Turn the line on first."))
	}
	if s.Busy() {
		return nil, UserError(tr(lang, "Há uma chamada em andamento.", "There is an ongoing call."))
	}
	s.j.add("line", "info", "Reinício pedido no painel.", "Restart requested in the panel.", "")
	s.Restart()
	return s.Status(ctx, lang), nil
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
			Inbound *time.Time `json:"last_inbound_at"`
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

// alive e a ultima vez em que a operadora respondeu.
func (e engineStatus) alive() any {
	if h := e.Runtime.Health; h != nil && h.Inbound != nil {
		return h.Inbound.Unix()
	}
	return nil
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
		return tr(lang, "Não consegui ler o chip. Confira se ele está no lugar e se há um perfil ativo.", "Could not read the SIM. Check that it is in place and that a profile is active.")
	case "profile_new":
		return tr(lang, "Este perfil ainda não foi autorizado. A linha fica parada até você decidir.", "This profile has not been allowed yet. The line stays off until you decide.")
	case "profile_denied":
		return tr(lang, "Você não autorizou este perfil. A linha está parada.", "You did not allow this profile. The line is off.")
	case "no_internet":
		return tr(lang, "Sem internet no momento. O painel tenta de novo sozinho.", "No internet right now. The panel will try again by itself.")
	case "no_server":
		return tr(lang, "Não encontrei um servidor de VoWiFi para a operadora deste perfil.", "Could not find a VoWiFi server for this profile's carrier.")
	case "no_lan":
		return tr(lang, "Não encontrei o endereço do roteador na rede de casa.", "Could not find the router's address on the home network.")
	case "volte_not_registered":
		return tr(lang, "O modem não se registrou no VoLTE. Confira o sinal; a operadora também pode não aceitar este aparelho. O painel tenta de novo.",
			"The modem did not register for VoLTE. Check the signal; the carrier may also not accept this device. The panel tries again.")
	case "volte_switch_unavailable", "volte_switch_failed", "voice_path_unavailable":
		return tr(lang, "O firmware não ligou o VoLTE ou a voz do modem. O painel tenta de novo.", "The firmware did not turn on VoLTE or the modem's voice. The panel tries again.")
	case "volte_missing":
		return tr(lang, "O componente instalado não traz o VoLTE. Atualize-o.", "The installed component does not include VoLTE. Update it.")
	case "wifi_missing":
		return tr(lang, "O VoWiFi não está instalado. Instale-o ou escolha o VoLTE.", "VoWiFi is not installed. Install it or choose VoLTE.")
	case "component_stopped", "component_not_ready":
		return tr(lang, "Um programa do componente parou. O painel tenta de novo sozinho.", "A component program stopped. The panel will try again by itself.")
	}
	if state == "failed" {
		return tr(lang, "A operadora não aceitou a linha, ou não respondeu. O componente tenta de novo, com intervalos cada vez maiores.",
			"The carrier did not accept the line, or did not answer. The component tries again, waiting longer each time.")
	}
	return ""
}
