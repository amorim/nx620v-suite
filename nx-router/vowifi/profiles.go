package vowifi

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"net"
	"slices"
	"strings"
	"time"
)

// approval e a decisao do usuario sobre um perfil. A chave no mapa e o ICCID.
type approval struct {
	Allow   bool   `json:"allow"`
	Name    string `json:"name"`
	Network string `json:"network"`
}

// profileID identifica o perfil na API sem expor o ICCID.
func profileID(iccid string) string {
	h := sha256.Sum256([]byte("nx-vowifi:" + iccid))
	return hex.EncodeToString(h[:8])
}

func tail(iccid string) string { return iccid[max(0, len(iccid)-4):] }

// active e o perfil lido no chip na ultima conferencia.
type active struct {
	iccid, name, network string
	server               string // yes, no ou unknown: o servidor de VoWiFi da operadora existe?
}

// Learn guarda os nomes que a aba eSIM leu do chip, para esta pagina usar os mesmos.
func (s *Service) Learn(names map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.names = names
	c, changed := s.cfg, false
	c.Profiles = maps.Clone(c.Profiles)
	for k, a := range c.Profiles {
		if n := s.nameLocked(k); n != "" && n != a.Name {
			a.Name, changed = n, true
			c.Profiles[k] = a
		}
	}
	if changed {
		_ = s.save(c)
	}
	if n := s.nameLocked(s.sim.iccid); n != "" {
		s.sim.name = n
	}
}

func (s *Service) nameLocked(iccid string) string {
	for k, n := range s.names {
		if related(k, iccid) {
			return n
		}
	}
	return ""
}

// related: o modem e o eUICC as vezes divergem no digito verificador.
func related(a, b string) bool {
	return len(a) >= 18 && len(b) >= 18 && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

// spn le do chip o nome da operadora (EF_SPN), quando ele e texto simples.
func (s *Service) spn() string {
	raw, err := s.d.AT("AT+CRSM=176,28486,0,0,17")
	if err != nil {
		return ""
	}
	b, err := hex.DecodeString(first(reEF, raw))
	if err != nil || len(b) < 2 {
		return ""
	}
	var out strings.Builder
	for _, c := range b[1:] {
		if c == 0xFF {
			break
		}
		if c < 0x20 || c > 0x7E {
			return ""
		}
		out.WriteByte(c)
	}
	return strings.TrimSpace(out.String())
}

// identify registra o perfil em uso e diz se o usuario ja o autorizou.
func (s *Service) identify(ctx context.Context, id identity) (approval, bool) {
	s.mu.Lock()
	same := s.sim.iccid == id.iccid
	s.mu.Unlock()
	name := ""
	if !same {
		name = s.spn()
	}
	s.mu.Lock()
	a, known := s.cfg.Profiles[id.iccid]
	if !same {
		s.sim = active{iccid: id.iccid, network: id.mcc + "-" + id.mnc, name: cmp.Or(s.nameLocked(id.iccid), a.Name, name), server: "unknown"}
	}
	check := !(known && a.Allow) && s.sim.server == "unknown"
	s.mu.Unlock()
	if check { // so uma consulta de nome: nao usa o chip nem fala com a operadora
		found, err := s.lookup(ctx, id.epdg())
		if found || err == nil {
			s.mu.Lock()
			s.sim.server = map[bool]string{true: "yes", false: "no"}[found]
			s.mu.Unlock()
		}
	}
	return a, known
}

// hostExists devolve erro quando nao deu para saber, por exemplo sem internet.
func hostExists(ctx context.Context, host string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupHost(ctx, host)
	var d *net.DNSError
	if errors.As(err, &d) && d.IsNotFound {
		return false, nil
	}
	return len(ips) > 0, err
}

// waitServer espera a internet voltar, depois de uma troca de perfil, antes de gastar uma tentativa na operadora.
func (s *Service) waitServer(ctx context.Context, host string) error {
	end := time.Now().Add(s.t.net)
	for {
		found, err := s.lookup(ctx, host)
		if found {
			return nil
		}
		if time.Now().After(end) {
			if err == nil {
				return fault("no_server")
			}
			return fault("no_internet")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.kick:
			return errRestart
		case <-time.After(s.t.poll):
		}
	}
}

// blocked mantem a linha parada ate o usuario decidir ou o chip mudar.
func (s *Service) blocked(ctx context.Context, id identity, known bool) {
	if known {
		s.set("blocked", "profile_denied")
	} else {
		s.set("blocked", "profile_new")
	}
	s.j.setNext(0)
	t := time.NewTicker(s.t.sim)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
			return
		case <-t.C:
			if now, err := s.iccid(); err == nil && now != id.iccid {
				return
			}
		}
	}
}

// Hold da baixa na linha antes de uma troca de perfil. Chame a funcao devolvida quando a troca terminar.
func (s *Service) Hold(iccid string) func() {
	s.mu.Lock()
	same := s.stop == nil || related(s.sim.iccid, iccid)
	s.mu.Unlock()
	if same {
		return s.Restart
	}
	return s.pause("Troca de eSIM: dando baixa na linha antes.", "eSIM switch: signing the line off first.")
}

// HoldNetwork da baixa antes de uma mudanca que derruba a internet. Sem linha ligada, nao faz nada.
func (s *Service) HoldNetwork() func() {
	return s.pause("Mudança de rede: dando baixa na linha antes.", "Network change: signing the line off first.")
}

func (s *Service) pause(pt, en string) func() {
	s.mu.Lock()
	if s.stop == nil && s.held == 0 {
		s.mu.Unlock()
		return func() {}
	}
	s.held++
	s.mu.Unlock()
	s.j.add("line", "info", pt, en, "")
	s.stopAndWait()
	return func() {
		s.mu.Lock()
		s.held--
		s.startLocked()
		s.mu.Unlock()
		s.d.Changed()
	}
}

// Approve guarda a decisao sobre o perfil em uso ou sobre um que ja esta na lista. allow nulo esquece o perfil.
func (s *Service) Approve(ctx context.Context, lang, id string, allow *bool) (M, error) {
	s.mu.Lock()
	c := s.cfg
	c.Profiles = maps.Clone(c.Profiles)
	if c.Profiles == nil {
		c.Profiles = map[string]approval{}
	}
	iccid := ""
	for k := range c.Profiles {
		if profileID(k) == id {
			iccid = k
		}
	}
	a := c.Profiles[iccid]
	if s.sim.iccid != "" && profileID(s.sim.iccid) == id {
		iccid = s.sim.iccid
		a.Name, a.Network = s.sim.name, s.sim.network
	}
	if iccid == "" {
		s.mu.Unlock()
		return nil, UserError(tr(lang, "Esse perfil não está mais em uso. Atualize a página.", "That profile is no longer in use. Refresh the page."))
	}
	if allow == nil {
		delete(c.Profiles, iccid)
	} else {
		a.Allow = *allow
		c.Profiles[iccid] = a
	}
	inUse := iccid == s.sim.iccid && s.stop != nil
	err := s.save(c)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	t := "…" + tail(iccid)
	switch {
	case allow == nil:
		s.j.add("sim", "info", "Perfil "+t+" esquecido.", "Profile "+t+" forgotten.", "")
	case *allow:
		s.j.add("sim", "ok", "Perfil "+t+" autorizado.", "Profile "+t+" allowed.", "")
	default:
		s.j.add("sim", "info", "Perfil "+t+" recusado.", "Profile "+t+" refused.", "")
	}
	if inUse {
		s.Restart()
	}
	return s.Status(ctx, lang), nil
}

func (s *Service) profilesLocked() (cur any, list []M) {
	view := func(iccid, name, network string) M {
		a, known := s.cfg.Profiles[iccid]
		state := "new"
		if known {
			state = map[bool]string{true: "allowed", false: "denied"}[a.Allow]
		}
		return M{"id": profileID(iccid), "tail": tail(iccid), "name": name, "network": network, "state": state, "active": iccid == s.sim.iccid}
	}
	if s.sim.iccid != "" && s.stop != nil {
		m := view(s.sim.iccid, s.sim.name, s.sim.network)
		m["server"] = s.sim.server
		cur = m
	}
	list = []M{}
	for _, k := range slices.Sorted(maps.Keys(s.cfg.Profiles)) {
		list = append(list, view(k, s.cfg.Profiles[k].Name, s.cfg.Profiles[k].Network))
	}
	return
}
