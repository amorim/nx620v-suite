package vowifi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// fault leva um codigo curto para a pagina. Nunca inclua dados do chip.
type fault string

func (f fault) Error() string { return string(f) }

var errRestart = errors.New("reinicio pedido")

// supervise mantem os tres programas de pe. Cada sessao autentica na operadora, entao as falhas esperam cada vez mais.
func (s *Service) supervise(ctx context.Context) {
	wait, quick := s.t.retry, 0
	for ctx.Err() == nil {
		select { // um pedido antigo nao reinicia a sessao nova
		case <-s.kick:
		default:
		}
		began := time.Now()
		id, err := s.readSIM()
		if err == nil {
			if a, known := s.identify(ctx, id); !a.Allow {
				s.blocked(ctx, id, known)
				wait, quick = s.t.retry, 0
				continue
			}
			s.set("starting", "")
			s.mu.Lock()
			volte := s.cfg.mode() == viaVolte
			s.mu.Unlock()
			switch {
			case volte && !s.volteReady():
				err = fault("volte_missing")
			case volte:
				if err = s.volteBegin(); err == nil {
					err = s.session(ctx, id, true)
				}
				s.volteEnd()
			case !s.wifiReady():
				err = fault("wifi_missing")
			default:
				s.volteEnd() // sobra de uma sessao por VoLTE interrompida: os dois nunca ficam registrados juntos
				if err = s.waitServer(ctx, id.epdg()); err == nil {
					err = s.session(ctx, id, false)
				}
			}
		} else {
			s.forgetSIM()
			err = fault("sim_unreadable") // o chip reinicia por alguns segundos em uma troca
		}
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errRestart) {
			s.j.restarted()
			s.set("starting", "")
			quick = 0
			continue
		}
		if time.Since(began) > 10*time.Minute {
			wait = s.t.retry
		}
		code := "component_stopped"
		var f fault
		if errors.As(err, &f) {
			code = string(f)
		}
		pause := wait
		if code == "sim_unreadable" || code == "no_lan" || code == "no_internet" { // nada foi enviado a operadora: pode tentar logo
			if pause = s.t.quick; quick >= 24 {
				pause = s.t.sim
			}
			quick++
		} else {
			quick, wait = 0, min(wait*3, s.t.retryMax)
			s.j.restarted()
		}
		log.Printf("vowifi: %s; nova tentativa em %s", code, pause)
		s.set("failed", code)
		s.j.setNext(pause)
		s.j.add("program", "error", explain("pt", "failed", code)+" ("+pause.String()+")", explain("en", "failed", code)+" ("+pause.String()+")", "")
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
			wait = s.t.retry
		case <-time.After(pause):
		}
	}
}

// forgetSIM tira da pagina o perfil que nao esta mais no aparelho.
func (s *Service) forgetSIM() { s.mu.Lock(); s.sim = active{}; s.mu.Unlock() }

type identity struct{ iccid, imsi, imei, mcc, mnc, smsc string }

var (
	reEF   = regexp.MustCompile(`\+CRSM:\s*144\s*,\s*0\s*,\s*"?([0-9A-Fa-f]+)`)
	re15   = regexp.MustCompile(`(?:^|\D)(\d{15})(?:\D|$)`)
	reCard = regexp.MustCompile(`^\d{18,20}$`)
)

func first(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

func (s *Service) iccid() (string, error) {
	raw, err := s.d.AT("AT+CRSM=176,12258,0,0,10")
	if err != nil {
		return "", err
	}
	h := strings.ToUpper(first(reEF, raw))
	var b strings.Builder
	for i := 0; i+1 < len(h); i += 2 {
		b.WriteByte(h[i+1])
		b.WriteByte(h[i])
	}
	id := strings.TrimRight(b.String(), "F")
	if !reCard.MatchString(id) {
		return "", fault("sim_unreadable")
	}
	return id, nil
}

func luhn(d string) bool {
	sum := 0
	for i := range d {
		n := int(d[len(d)-1-i] - '0')
		if i%2 == 1 {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum += n
	}
	return sum%10 == 0
}

// readSIM le o perfil ativo e o IMEI do proprio aparelho. O IMEI nunca e configuravel.
func (s *Service) readSIM() (identity, error) {
	var id identity
	var err error
	if id.iccid, err = s.iccid(); err != nil {
		return id, err
	}
	imsi, err := s.d.AT("AT+CIMI")
	if err != nil {
		return id, err
	}
	imei, err := s.d.AT("AT+CGSN")
	if err != nil {
		return id, err
	}
	id.imsi, id.imei = first(re15, imsi), first(re15, imei)
	if id.imsi == "" || id.imei == "" || id.imsi == id.imei || !luhn(id.imei) {
		return id, fault("sim_unreadable")
	}
	id.mcc = id.imsi[:3]
	n := 2
	if ad, err := s.d.AT("AT+CRSM=176,28589,0,0,4"); err == nil { // EF_AD: o quarto byte diz se o MNC tem 2 ou 3 digitos
		if h := first(reEF, ad); len(h) >= 8 && h[6:8] == "03" {
			n = 3
		}
	}
	id.mnc = id.imsi[3 : 3+n]
	id.smsc = s.smsc() // so melhora o envio de SMS; sem ela a linha funciona igual
	return id, nil
}

func (id identity) epdg() string {
	return fmt.Sprintf("epdg.epc.mnc%s.mcc%s.pub.3gppnetwork.org", strings.Repeat("0", 3-len(id.mnc))+id.mnc, id.mcc)
}

type child struct {
	cmd  *exec.Cmd
	name string
	gone chan struct{}
}

func (s *Service) spawn(ended chan<- string, name string, args ...string) (*child, error) {
	c := &child{cmd: s.command(s.bin(name), args...), name: name, gone: make(chan struct{})}
	out := &logWriter{name: name, j: &s.j}
	c.cmd.Dir, c.cmd.Stdout, c.cmd.Stderr = s.run, out, out
	c.cmd.Env = append(c.cmd.Environ(), "GOMEMLIMIT=64MiB")
	ownGroup(c.cmd)
	if err := c.cmd.Start(); err != nil {
		return nil, err
	}
	s.remember(c.cmd.Process.Pid)
	go func() {
		_ = c.cmd.Wait()
		close(c.gone)
		ended <- name
	}()
	return c, nil
}

func (c *child) end(limit time.Duration) {
	if c == nil {
		return
	}
	terminate(c.cmd.Process)
	select {
	case <-c.gone:
	case <-time.After(limit):
		_ = c.cmd.Process.Kill()
		<-c.gone
	}
}

func (s *Service) session(ctx context.Context, id identity, volte bool) (err error) {
	ip, err := s.d.LAN()
	if err != nil {
		return fault("no_lan")
	}
	if err := s.prepare(); err != nil {
		return err
	}
	defer os.RemoveAll(s.run)
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	token, broker, core := newToken(), newToken(), newToken()
	conf, phone := filepath.Join(s.run, "engine.json"), filepath.Join(s.run, "sip.json")
	// Estes arquivos identificam a linha: ficam na RAM, so para o root, e somem ao desligar.
	files := map[string]M{
		conf: {"line_id": "nx620v", "provider_id": "native", "device_id": "nx620v",
			"ipc":     M{"listen": engineAddr, "token": token, "state_path": filepath.Join(s.run, "operations.db"), "shutdown_timeout_ms": 8000},
			"core":    M{"registration_url": "http://" + brokerAddr + "/v1/media/providers", "registration_token": core},
			"agent":   M{"broker_url": "http://" + brokerAddr + "/v1/agent/aka", "broker_token": broker, "card_id": id.iccid},
			"sim":     M{"imsi": id.imsi, "mcc": id.mcc, "mnc": id.mnc, "imei": id.imei, "smsc": id.smsc},
			"network": M{"epdg_address": id.epdg()},
			"ims":     M{"access_network_info": "IEEE-802.11", "aka_app_preference": "usim"}},
		phone: {"listen": net.JoinHostPort(ip, strconv.Itoa(cfg.port())), "user": cfg.User, "password": cfg.Password, "engine": "http://" + engineAddr,
			"token": token, "area_code": cfg.AreaCode, "register": true, "max_call_minutes": cfg.MaxCall},
	}
	if cfg.Intl && s.intlReady() {
		files[phone]["international"] = true
	}
	if volte { // o modem ja tem o chip: nada dele precisa ser escrito
		files[conf] = M{"listen": engineAddr, "token": token}
	}
	for path, v := range files {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return err
		}
	}
	ended := make(chan string, 3)
	var bridge, engine, sip *child
	stopPhone, stop := s.t.stopPhone, s.t.stop
	if volte { // desligar a voz e o IMS do modem leva alguns segundos
		stopPhone, stop = s.t.stopVolte, s.t.stopVolte
	}
	defer func() { // o ramal da baixa na linha; o motor e a ponte precisam estar vivos ate la
		sip.end(stopPhone)
		engine.end(stop)
		bridge.end(s.t.stop)
	}()
	if volte {
		engine, err = s.spawn(ended, volteBin, conf)
	} else {
		if bridge, err = s.spawn(ended, bridgeBin, "-config", conf, "-sms", filepath.Join(s.dir, "sms.jsonl")); err != nil {
			return err
		}
		if err := s.ready(ctx, brokerAddr, ended); err != nil {
			return err
		}
		engine, err = s.spawn(ended, engineBin, "-config", conf)
	}
	if err != nil {
		return err
	}
	if err := s.ready(ctx, engineAddr, ended); err != nil {
		return err
	}
	if sip, err = s.spawn(ended, phoneBin, phone); err != nil {
		return err
	}
	s.mu.Lock()
	s.smsDoubt = false
	s.token, s.since, s.network, s.pids = token, time.Now(), id.mcc+"-"+id.mnc, []int{engine.cmd.Process.Pid, sip.cmd.Process.Pid}
	if bridge != nil {
		s.pids = append(s.pids, bridge.cmd.Process.Pid)
	}
	s.mu.Unlock()
	s.j.setNext(0)
	s.set("running", "")
	check := time.NewTicker(s.t.sim)
	defer check.Stop()
	var missing time.Time // desde quando o chip nao responde
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case name := <-ended:
			log.Print("vowifi: parou: ", name)
			return fault("component_stopped")
		case <-s.kick:
			return errRestart
		case <-check.C:
			now, err := s.iccid()
			switch f := fault(""); {
			case err == nil:
				missing = time.Time{}
			case !errors.As(err, &f): // o modem estava ocupado: nao diz nada sobre o chip
			case missing.IsZero():
				missing = time.Now()
			case time.Since(missing) >= s.t.noSIM:
				log.Print("vowifi: o chip nao responde")
				s.forgetSIM()
				s.j.add("sim", "warn", "O chip parou de responder. A linha deu baixa e volta quando ele voltar.", "The SIM stopped answering. The line signed off and returns when the SIM does.", "")
				return f
			}
			if err == nil && now != id.iccid {
				log.Print("vowifi: o perfil do chip mudou")
				s.j.add("sim", "info", "O perfil do chip mudou. A linha recomeça com o novo.", "The SIM profile changed. The line restarts with the new one.", "")
				return errRestart
			}
			if addr, err := s.d.LAN(); err == nil && addr != ip {
				log.Print("vowifi: o endereco do roteador mudou")
				s.j.add("line", "info", "O endereço do roteador mudou. Atualize o servidor no telefone.", "The router's address changed. Update the server on the phone.", "")
				return errRestart
			}
		}
	}
}

func (s *Service) ready(ctx context.Context, addr string, ended <-chan string) error {
	limit := time.After(s.t.ready)
	for {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			c.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ended:
			return fault("component_stopped")
		case <-limit:
			return fault("component_not_ready")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func newToken() string { return newPassword() + newPassword() }

// prepare cria a pasta em RAM e encerra os programas que sobraram, se o painel morreu sem parar.
func (s *Service) prepare() error {
	b, _ := os.ReadFile(filepath.Join(s.run, "pids"))
	for _, f := range strings.Fields(string(b)) {
		if pid, err := strconv.Atoi(f); err == nil && ours(pid, filepath.Join(s.dir, "bin")) {
			if p, err := os.FindProcess(pid); err == nil {
				log.Print("vowifi: encerrando um programa que sobrou")
				_ = p.Kill()
			}
		}
	}
	if err := os.RemoveAll(s.run); err != nil {
		return err
	}
	return os.Mkdir(s.run, 0o700)
}

func (s *Service) remember(pid int) {
	f, err := os.OpenFile(filepath.Join(s.run, "pids"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, pid)
}
