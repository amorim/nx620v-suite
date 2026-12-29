package main

import (
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Pass e uma passagem de satelite. Vai para a flash so quando termina.
type Pass struct {
	ID       int      `json:"id"`
	Started  float64  `json:"started_at"`
	Ended    *float64 `json:"ended_at"`
	Earfcn   int      `json:"earfcn"`
	PLMN     string   `json:"plmn"`
	PCIs     []int    `json:"pcis"`
	Cells    []string `json:"cell_ids"`
	BestRSRP any      `json:"best_rsrp"`
	BestSINR any      `json:"best_sinr"`
	GotIP    int      `json:"got_ip"`
	IPv4     string   `json:"ipv4"`
	AttachMs *int     `json:"attach_ms"`
	Notes    string   `json:"notes"`
}

const maxPasses = 100

type slCfg struct {
	Earfcn   int    `json:"earfcn"`
	PLMN     string `json:"plmn"`
	APN      string `json:"apn"`
	IPv4Only bool   `json:"ipv4_only"`
	Force    bool   `json:"force_plmn"`
	FastPDN  bool   `json:"fast_pdn"`
	PauseDog bool   `json:"pause_mobiledog"`
	Keep     bool   `json:"keepalive"`
}

func (c slCfg) ipType() int {
	if c.IPv4Only {
		return 1
	}
	return 3
}

// Starlink prende o modem no EARFCN do satelite (D2D) e acelera a sessao de dados quando ele passa.
type Starlink struct {
	m   *Modem
	api DataModel
	st  *Store

	mu                      sync.Mutex
	active, detected, hasIP bool
	started                 any
	prevRat, prevCemode     int
	pass                    *Pass
	lastPDN, lastKeep       float64
	actions                 []M
	cfg                     slCfg
}

func (s *Starlink) load() slCfg {
	on := func(k string) bool { return s.st.S("starlink_"+k) == "1" }
	c := slCfg{atoi(s.st.S("starlink_earfcn")), s.st.S("starlink_plmn"), s.st.S("starlink_apn"), on("ipv4_only"), on("force_plmn"), on("fast_pdn"), on("pause_mobiledog"), on("keepalive")}
	if c.Earfcn == 0 {
		c.Earfcn = 3425
	}
	return c
}

func NewStarlink(m *Modem, api DataModel, st *Store) *Starlink {
	s := &Starlink{m: m, api: api, st: st, prevCemode: 2, actions: []M{}}
	s.cfg = s.load()
	if s.active = st.S("starlink_active") == "1"; s.active {
		s.started = unixNow(m.now())
	}
	return s
}

func (s *Starlink) now() float64 { return unixNow(s.m.now()) }

func (s *Starlink) note(f string, a ...any) {
	s.actions = append(s.actions, M{"ts": s.now(), "msg": fmt.Sprintf(f, a...)})
	s.actions = s.actions[max(0, len(s.actions)-60):]
}

func (s *Starlink) Active() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.active }

func (s *Starlink) status() M {
	o := M{
		"active": s.active, "satellite_detected": s.detected, "satellite_has_ip": s.hasIP, "started_at": s.started, "config": s.cfg,
		"current_pass_id": nil, "current_pcis": []int{}, "best_rsrp": nil, "best_sinr": nil,
		"actions_log": slices.Clone(s.actions[max(0, len(s.actions)-25):]),
	}
	if p := s.pass; p != nil {
		o["current_pass_id"], o["current_pcis"], o["best_rsrp"], o["best_sinr"] = p.ID, slices.Clone(p.PCIs), p.BestRSRP, p.BestSINR
	}
	return o
}

func (s *Starlink) Status() M { s.mu.Lock(); defer s.mu.Unlock(); return s.status() }

// Passes devolve as passagens, da mais nova para a mais antiga.
func (s *Starlink) Passes() []Pass {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := slices.Clone(s.st.Get().Passes)
	if s.pass != nil {
		p := *s.pass
		p.PCIs, p.Cells = slices.Clone(p.PCIs), slices.Clone(p.Cells)
		o = append(o, p)
	}
	slices.Reverse(o)
	if o == nil {
		o = []Pass{}
	}
	return o
}

func (s *Starlink) Activate(c slCfg) (M, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !inRange(c.Earfcn, 0, 262143) {
		return nil, bad("EARFCN fora da faixa válida (0-262143): %d", c.Earfcn)
	}
	if c.PLMN = strings.TrimSpace(c.PLMN); !rePLMN.MatchString(c.PLMN) {
		return nil, bad("PLMN inválido: '%s' (esperado 5 ou 6 dígitos, ex.: 72435).", c.PLMN)
	}
	apn, err := cleanAPN(c.APN)
	if err != nil {
		return nil, err
	}
	c.APN, s.cfg = apn, c
	if err := s.st.Set(map[string]string{
		"starlink_earfcn": strconv.Itoa(c.Earfcn), "starlink_plmn": c.PLMN, "starlink_apn": apn, "starlink_ipv4_only": bit(c.IPv4Only),
		"starlink_force_plmn": bit(c.Force), "starlink_fast_pdn": bit(c.FastPDN), "starlink_pause_mobiledog": bit(c.PauseDog), "starlink_keepalive": bit(c.Keep),
	}); err != nil {
		return nil, err
	}
	if raw, err := s.m.at("AT+CEMODE?"); err == nil {
		if v := num(reCemode, raw); v != nil {
			s.prevCemode = v.(int)
		}
	}
	steps := []M{}
	step := func(n string, r any) { steps = append(steps, M{"step": n, "res": r}) }
	if c.PauseDog {
		r, err := s.m.mobiledog("pause")
		if err != nil {
			return nil, err
		}
		step("pause_mobiledog", r)
		s.note("mobiledog pausado (SIGSTOP) — sem reboots durante busca de satélite")
	}
	if _, err := s.m.voice("ims_off", ""); err != nil {
		return nil, err
	}
	if _, err := s.m.run("/usr/sbin/mobile_cli set_roam_switch 1 2>&1 || true", 20); err != nil {
		return nil, err
	}
	step("ims_off_roaming_on", "OK")
	if c.IPv4Only {
		r, err := s.m.setApnIA(apn, 1, 1)
		if err != nil {
			return nil, err
		}
		step("apn_ia_ipv4", strings.TrimSpace(r))
		s.note("IA APN configurado IPv4-only: %s", apn)
	}
	label := "bandas atuais"
	if b, _ := earfcnInfo(c.Earfcn); b != nil {
		r, err := s.m.lockBands(bandsReq{LTE: []int{b.band}})
		if err != nil {
			return nil, err
		}
		step(fmt.Sprintf("lock_band_b%d", b.band), r["resp"])
		label = fmt.Sprintf("B%d", b.band)
	} else {
		step("lock_band_skipped", fmt.Sprintf("EARFCN %d fora da tabela LTE; banda não travada", c.Earfcn))
	}
	rat := "4g"
	r, err := s.m.lockEarfcn(earfcnReq{Earfcn: &c.Earfcn, Rat: 7, Mode: 3, RatMode: &rat})
	if err != nil {
		return nil, err
	}
	step("lock_earfcn_no_pci", r)
	s.note("Lock aplicado: 4G Only + %s + EARFCN %d SEM PCI (mode=3)", label, c.Earfcn)
	plmn := "AT+COPS=0"
	if c.Force {
		plmn = fmt.Sprintf(`AT+COPS=1,2,"%s",7`, c.PLMN)
	}
	o, err := s.m.atBatch([]string{"AT+CEMODE=0", plmn, "AT+CFUN=4", "AT+CFUN=1", "AT+EMMCHLCK?"}, map[int]float64{2: 1.5}, batchTime)
	if err != nil {
		return nil, err
	}
	steps = append(steps, M{"step": "plmn_and_cfun_cycle", "cmd": plmn, "res": o})
	s.note("Turbo Attach armado (%s) — aguardando passagem de satélite no EARFCN %d...", plmn, c.Earfcn)
	s.active, s.detected, s.hasIP, s.started = true, false, false, s.now()
	return M{"active": true, "config": s.cfg, "steps": steps}, s.st.Set(map[string]string{"starlink_active": "1"})
}

var reCemode = regexp.MustCompile(`\+CEMODE:\s*(\d+)`)

func (s *Starlink) deactivate() error {
	s.finish()
	s.active, s.detected, s.hasIP = false, false, false
	return s.st.Set(map[string]string{"starlink_active": "0"})
}

func (s *Starlink) Deactivate() error { s.mu.Lock(); defer s.mu.Unlock(); return s.deactivate() }

func (s *Starlink) Restore(rat string) (M, error) {
	rat = strings.ToLower(strings.TrimSpace(or(rat, "5g")))
	if _, err := ratCode(rat); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.deactivate(); err != nil {
		return nil, err
	}
	ce := s.prevCemode
	if !inRange(ce, 0, 3) {
		ce = 2
	}
	try := func(_ string, err error) {
		if err != nil {
			s.note("[Restauração] %v", err)
		}
	}
	try(s.m.at(fmt.Sprintf("AT+CEMODE=%d", ce)))
	try(s.m.voice("ims_on", ""))
	try(s.m.setApnIA(s.cfg.APN, 3, 3))
	for _, a := range []string{"resume", "start"} {
		if _, err := s.m.mobiledog(a); err != nil {
			return nil, err
		}
	}
	r, err := s.m.unlockAll(s.api, rat, true, true)
	if err != nil {
		return nil, err
	}
	s.note("Rede normal restaurada (RAT=%s, CEMODE=%d, mobiledog ativo, bandas de fábrica).", rat, ce)
	return M{"active": false, "restored_rat": rat, "res": r}, nil
}

func (s *Starlink) finish() {
	p := s.pass
	if p == nil {
		return
	}
	end := s.now()
	p.Ended, s.pass = &end, nil
	if err := s.st.Update(func(c *Config) {
		c.Passes = append(c.Passes, *p)
		c.Passes = c.Passes[max(0, len(c.Passes)-maxPasses):]
	}); err != nil {
		log.Print("passagem Starlink: ", err)
	}
	s.note("Passagem Starlink #%d encerrada (PCIs vistos: %s, IP=%s).", p.ID, strings.ReplaceAll(fmt.Sprint(p.PCIs), " ", ", "), or(p.IPv4, "não"))
}

// OnUbus reage a mudanca de dados do modem sem esperar a proxima leitura.
func (s *Starlink) OnUbus(topic, raw string) {
	if topic != "ril.unsol.nw.data" {
		return
	}
	var p map[string]any
	if json.Unmarshal([]byte(raw), &p) == nil {
		if in, ok := p[topic].(map[string]any); ok {
			p = in
		}
		for _, k := range []string{"state", "status", "active"} {
			if v, ok := p[k]; ok {
				if v == false || v == float64(0) || v == "0" || v == "disconnected" || v == "inactive" || v == "down" {
					return
				}
				break
			}
		}
	} else if l := strings.ToLower(raw); strings.Contains(l, "disconnect") && !strings.Contains(l, "reconnect") {
		return
	}
	s.mu.Lock()
	ok, c := s.active && s.cfg.FastPDN && s.now()-s.lastPDN > 3, s.cfg
	if ok {
		s.lastPDN = s.now()
	}
	s.mu.Unlock()
	if !ok {
		return
	}
	go func() {
		out, err := s.m.triggerPDN(c.APN, c.ipType())
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.note("[Turbo PDN erro] %v", err)
		} else {
			s.note("[Turbo PDN ubus] Disparado em %s: %s", topic, cut80(out))
		}
	}()
}

func better(a, b any) any {
	x, okA := toFloat(a)
	y, okB := toFloat(b)
	if !okA || (okB && y > x) {
		return b
	}
	return a
}

// Process avalia cada leitura: detecta o satelite, registra a passagem e mantem a sessao de dados.
func (s *Starlink) Process(t M) M {
	s.mu.Lock()
	defer s.mu.Unlock()
	cells, _ := t["cells"].([]M)
	var sat []M
	for _, c := range cells {
		r := c["rat"]
		if !boolean(c["is_serving"]) || !(r == nil || in(integer(r), 7, 13)) {
			continue
		}
		// Fora do modo Starlink so vale o PLMN: o mesmo EARFCN e usado por celulas terrestres.
		if (s.cfg.PLMN != "" && c["plmn"] == s.cfg.PLMN) || (s.active && c["arfcn"] == s.cfg.Earfcn) {
			sat = append(sat, c)
		}
	}
	lock, _ := t["lock"].(M)
	onLock := s.active && boolean(lock["enabled"]) && lock["earfcn"] == s.cfg.Earfcn
	reg := in(integer(t["reg_4g"]), 1, 5)
	ip := str(t["ipv4"])
	s.detected = len(sat) > 0 || (onLock && reg)
	s.hasIP = s.detected && ip != ""
	if !s.detected {
		s.finish()
		return s.status()
	}
	p, _ := t["serving"].(M)
	if len(sat) > 0 {
		p = sat[0]
	}
	pci, cid, now := p["pci"], str(p["cell_id"]), s.now()
	if s.pass == nil {
		plmn := str(p["plmn"])
		if plmn == "" && onLock {
			plmn = s.cfg.PLMN
		}
		id := 1
		if l := s.st.Get().Passes; len(l) > 0 {
			id = l[len(l)-1].ID + 1
		}
		s.pass = &Pass{ID: id, Started: now, Earfcn: s.cfg.Earfcn, PLMN: plmn, PCIs: []int{}, Cells: []string{}, BestRSRP: p["rsrp"], BestSINR: p["sinr"]}
		if pci != nil {
			s.pass.PCIs = append(s.pass.PCIs, integer(pci))
		}
		s.note("SATÉLITE DETECTADO! Passagem #%d | EARFCN %d | PLMN %s | PCI %s | RSRP %s dBm", id, s.cfg.Earfcn, plmn, or(text(pci), "None"), or(text(p["rsrp"]), "None"))
	} else if pci != nil && !slices.Contains(s.pass.PCIs, integer(pci)) {
		s.pass.PCIs = append(s.pass.PCIs, integer(pci))
		s.note("Handover de satélite detectado -> novo PCI %v (Passagem #%d)", pci, s.pass.ID)
	}
	c := s.pass
	if cid != "" && !slices.Contains(c.Cells, cid) {
		c.Cells = append(c.Cells, cid)
	}
	c.BestRSRP, c.BestSINR = better(c.BestRSRP, p["rsrp"]), better(c.BestSINR, p["sinr"])
	if ip != "" {
		if c.GotIP, c.IPv4 = 1, ip; c.AttachMs == nil {
			ms := int((now - c.Started) * 1000)
			c.AttachMs = &ms
		}
	}
	if s.active && s.cfg.FastPDN && reg && ip == "" && now-s.lastPDN > 4 {
		s.lastPDN = now
		if out, err := s.m.triggerPDN(s.cfg.APN, s.cfg.ipType()); err == nil {
			s.note("[Turbo PDN poll] Registrado sem IP -> forçando PDN: %s", cut80(out))
		}
	}
	if s.active && s.cfg.Keep && ip != "" && now-s.lastKeep > 8 {
		s.lastKeep = now
		ifc := str(t["wan_iface"])
		if !reIface.MatchString(ifc) {
			ifc = "ccmni2"
		}
		_, _ = s.m.sh.Run("ping -c 1 -W 2 -I "+shArg(ifc)+" 1.1.1.1 >/dev/null 2>&1 || true", 3500*time.Millisecond)
	}
	return s.status()
}
