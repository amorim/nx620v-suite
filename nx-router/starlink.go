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
	EnbIDs   []int    `json:"enb_ids"`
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

// starlinkSnapshot preserva o estado exato do modem antes de entrar no modo Starlink D2D,
// gravado no Store para sobreviver inclusive a reinicios do painel.
type starlinkSnapshot struct {
	RatPref     *int   `json:"rat_pref,omitempty"`
	E5gOpt      *int   `json:"e5g_opt,omitempty"`
	Cemode      *int   `json:"cemode,omitempty"`
	GsmHex      string `json:"gsm_hex,omitempty"`
	UmtsHex     string `json:"umts_hex,omitempty"`
	LteHex      string `json:"lte_hex,omitempty"`
	NrHex       string `json:"nr_hex,omitempty"`
	LockArgs    string `json:"lock_args,omitempty"` // ex.: "1,7,0,3425,123,3" se havia lock LTE previo
	CopsMode    *int   `json:"cops_mode,omitempty"`
	CopsOper    string `json:"cops_oper,omitempty"`
	CopsAct     *int   `json:"cops_act,omitempty"`
	ImsSwitch   string `json:"ims_switch,omitempty"`
	RoamSwitch  string `json:"roam_switch,omitempty"`
	ApnIA       string `json:"apn_ia,omitempty"`
	ApnPdpType  int    `json:"apn_pdp_type,omitempty"`
	ApnRoamType int    `json:"apn_roam_type,omitempty"`
	WanNetMode  string `json:"wan_net_mode,omitempty"`
	WanRoaming  string `json:"wan_roaming,omitempty"`
	WanDataSw   string `json:"wan_data_sw,omitempty"`
	Mobiledog   string `json:"mobiledog,omitempty"` // running, paused, stopped
}

// Starlink prende o modem no EARFCN do satelite (D2D) e acelera a sessao de dados quando ele passa.
type Starlink struct {
	m   *Modem
	api DataModel
	st  *Store

	mu                      sync.Mutex
	active, detected, hasIP bool
	started                 any
	prevCemode              int
	currentEnb              int
	fastPathIface           string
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
		"current_pass_id": nil, "current_enb_id": optInt(s.currentEnb, s.currentEnb > 0), "current_enb_ids": []int{}, "current_pcis": []int{},
		"best_rsrp": nil, "best_sinr": nil,
		"has_saved_state": s.st.S("starlink_prev_state") != "",
		"actions_log":     slices.Clone(s.actions[max(0, len(s.actions)-25):]),
	}
	if p := s.pass; p != nil {
		enbs := slices.Clone(p.EnbIDs)
		if enbs == nil {
			enbs = []int{}
		}
		pcis := slices.Clone(p.PCIs)
		if pcis == nil {
			pcis = []int{}
		}
		o["current_pass_id"], o["current_enb_ids"], o["current_pcis"], o["best_rsrp"], o["best_sinr"] = p.ID, enbs, pcis, p.BestRSRP, p.BestSINR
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
		p.EnbIDs, p.PCIs, p.Cells = slices.Clone(p.EnbIDs), slices.Clone(p.PCIs), slices.Clone(p.Cells)
		o = append(o, p)
	}
	for i := range o {
		if o[i].EnbIDs == nil {
			o[i].EnbIDs = []int{}
		}
		if o[i].PCIs == nil {
			o[i].PCIs = []int{}
		}
		if o[i].Cells == nil {
			o[i].Cells = []string{}
		}
	}
	slices.Reverse(o)
	if o == nil {
		o = []Pass{}
	}
	return o
}

var (
	reCemode     = regexp.MustCompile(`\+CEMODE:\s*(\d+)`)
	reCops       = regexp.MustCompile(`\+COPS:\s*(\d+)(?:,\s*(\d+),\s*"([^"]*)"(?:,\s*(\d+))?)?`)
	reCgd0       = regexp.MustCompile(`(?m)\+CGDCONT:\s*0,\s*"([^"]+)",\s*"([^"]*)"`)
	reCgd1       = regexp.MustCompile(`(?m)\+CGDCONT:\s*1,\s*"([^"]+)",\s*"([^"]*)"`)
	reFastPathIf = regexp.MustCompile(`FASTPATH_IF=(ccmni\d+)`)
	reBinVal     = regexp.MustCompile(`\b([01])\b`)
)

func pdpNameToCode(name string) int {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "IP", "IPV4":
		return 1
	case "IPV6":
		return 2
	default:
		return 3
	}
}

func pdpCodeToName(code int) string {
	switch code {
	case 1:
		return "IP"
	case 2:
		return "IPV6"
	default:
		return "IPV4V6"
	}
}

func (s *Starlink) capturePrevState() *starlinkSnapshot {
	snap := &starlinkSnapshot{}
	if out, err := s.m.atBatch([]string{
		"AT+ERAT?", "AT+E5GOPT?", "AT+EPBSEH?", "AT+EMMCHLCK?", "AT+COPS?", "AT+CEMODE?", "AT+CGDCONT?",
	}, nil, 15*time.Second); err == nil {
		if g := reErat.FindStringSubmatch(at0(out, 0)); g != nil {
			v := atoi(g[1])
			if g[3] != "" {
				v = atoi(g[3])
			}
			snap.RatPref = &v
		}
		if g := reE5g.FindStringSubmatch(at0(out, 1)); g != nil {
			v := atoi(g[1])
			snap.E5gOpt = &v
		}
		if b := decodeEpbseh(at0(out, 2)); len(b) > 0 {
			snap.GsmHex = str(b["gsm_hex"])
			snap.UmtsHex = str(b["umts_hex"])
			snap.LteHex = str(b["lte_hex"])
			snap.NrHex = str(b["nr_hex"])
		}
		if g := reLock.FindStringSubmatch(at0(out, 3)); g != nil {
			mode := "3"
			if g[5] != "" {
				mode = g[5]
			}
			snap.LockArgs = fmt.Sprintf("1,%s,%s,%s,%s,%s", g[1], g[2], g[3], g[4], mode)
		}
		if g := reCops.FindStringSubmatch(at0(out, 4)); g != nil {
			cm := atoi(g[1])
			snap.CopsMode = &cm
			if cm == 1 && g[3] != "" {
				snap.CopsOper = g[3]
				if g[4] != "" {
					act := atoi(g[4])
					snap.CopsAct = &act
				}
			}
		}
		if v := num(reCemode, at0(out, 5)); v != nil {
			ce := v.(int)
			snap.Cemode = &ce
			s.prevCemode = ce
		}
		if g := reCgd0.FindStringSubmatch(at0(out, 6)); g != nil {
			snap.ApnPdpType = pdpNameToCode(g[1])
			snap.ApnRoamType = snap.ApnPdpType
			snap.ApnIA = strings.TrimSpace(g[2])
		} else if g := reCgd1.FindStringSubmatch(at0(out, 6)); g != nil {
			snap.ApnPdpType = pdpNameToCode(g[1])
			snap.ApnRoamType = snap.ApnPdpType
			snap.ApnIA = strings.TrimSpace(g[2])
		}
	}
	if raw, err := s.m.run(
		`echo "__SL_IMS__"; /usr/sbin/mobile_cli get_ims_switch 2>&1 || true; `+
			`echo "__SL_ROAM__"; /usr/sbin/mobile_cli get_roam_switch 2>&1 || true; `+
			`echo "__SL_MDOG__"; ps 2>/dev/null | awk '$5 ~ /(^|\/)mobiledog$/ {print $1 ":" $4; exit}'; `+
			`echo "__SL_END__"`, 10); err == nil {
		sec := sections(raw, "SL")
		if v := find(reBinVal, sec("IMS")); v != "" {
			snap.ImsSwitch = v
		}
		if v := find(reBinVal, sec("ROAM")); v != "" {
			snap.RoamSwitch = v
		}
		snap.Mobiledog, _ = parseMobiledog(sec("MDOG"))
	}
	if s.api != nil {
		if r, err := s.api.DM("DEV2_LTE_WAN_CFG", "go", Fields{{"stack", stack1}}); err == nil && dmOK(r) {
			w := dataMap(r)
			snap.WanNetMode = strings.TrimSpace(text(w["networkPreferredModeSelected"]))
			snap.WanRoaming = strings.TrimSpace(text(w["roamingEnabled"]))
			snap.WanDataSw = strings.TrimSpace(text(w["dataSwitchStatus"]))
		}
	}
	return snap
}

func (s *Starlink) loadPrevState() *starlinkSnapshot {
	raw := strings.TrimSpace(s.st.S("starlink_prev_state"))
	if raw == "" {
		return nil
	}
	var snap starlinkSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return nil
	}
	return &snap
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

	steps := []M{}
	step := func(n string, r any) { steps = append(steps, M{"step": n, "res": r}) }

	// Captura e persiste o estado exato pre-Starlink apenas na transicao normal -> Starlink
	// (reaplicar D2D enquanto ja esta ativo nao sobrescreve a configuracao original do usuario).
	if !s.active && s.st.S("starlink_prev_state") == "" {
		snap := s.capturePrevState()
		if err := s.st.Set(map[string]string{"starlink_prev_state": string(toJSON(snap))}); err != nil {
			log.Print("starlink snapshot: ", err)
		} else {
			ratLbl := "atual"
			if snap.RatPref != nil {
				ratLbl = nameOf(eratPrefNames, *snap.RatPref, "ERAT=%d")
			}
			s.note("Estado pré-Starlink salvo (%s, E5GOPT=%v, CEMODE=%v).", ratLbl, snap.E5gOpt, snap.Cemode)
		}
	}

	if c.PauseDog {
		r, err := s.m.mobiledog("pause")
		if err != nil {
			return nil, err
		}
		step("pause_mobiledog", r)
		s.note("mobiledog pausado (SIGSTOP) — sem reboots durante busca de satélite")
	}

	// Desativa IMS, ativa roaming no modem e habilita roaming + dados na WAN TR-181 (PLMN 72435 registra como roaming!)
	if _, err := s.m.run("/usr/sbin/mobile_cli set_ims_switch 0 2>&1 || true; /usr/sbin/mobile_cli set_roam_switch 1 2>&1 || true", 15); err != nil {
		return nil, err
	}
	if s.api != nil {
		if _, err := s.api.DM("DEV2_LTE_WAN_CFG", "so", Fields{
			{"stack", stack1}, {"roamingEnabled", "1"}, {"dataSwitchStatus", "1"},
		}); err != nil {
			s.note("Aviso TR-181 roaming/dados (não fatal): %v", err)
		}
	}
	step("ims_off_roaming_on", "OK")

	// Sempre alinha IA APN (mipc_wan_cli) + AT+CGDCONT=0 com o modo IP escolhido (IPv4-only ou IPv4v6).
	pdp := c.ipType()
	rApn, err := s.m.setApnIA(apn, pdp, pdp)
	if err != nil {
		return nil, err
	}
	step("apn_ia_and_cgdcont", strings.TrimSpace(rApn))
	s.note("APN configurada (%s · %s)", apn, pdpCodeToName(pdp))

	// Monta lote AT unico para travar banda + 4G Only + EARFCN sem PCI + CEMODE=0 + PLMN + CGATT=1 + ciclo RF.
	cmds := []string{}
	label := "bandas atuais"
	if b, _ := earfcnInfo(c.Earfcn); b != nil {
		if rawB, err := s.m.at("AT+EPBSEH?"); err == nil {
			cur := decodeEpbseh(rawB)
			if lteHex, err := encodeWords([]int{b.band}, 2); err == nil {
				cmds = append(cmds, fmt.Sprintf(`AT+EPBSEH="%s","%s","%s","%s"`,
					or(str(cur["gsm_hex"]), defGSM), or(str(cur["umts_hex"]), defUMTS), lteHex, or(str(cur["nr_hex"]), defNR)))
				label = fmt.Sprintf("B%d", b.band)
			}
		}
	}
	plmnCmd := "AT+COPS=0"
	if c.Force {
		plmnCmd = fmt.Sprintf(`AT+COPS=1,2,"%s",7`, c.PLMN)
	}
	cmds = append(cmds,
		"AT+ERAT=3",
		fmt.Sprintf("AT+EMMCHLCK=1,7,0,%d,,3", c.Earfcn),
		"AT+CEMODE=0",
		plmnCmd,
		"AT+CGATT=1",
	)
	sl := map[int]float64{}
	cmds = cycle(cmds, sl, 2)
	cmds = append(cmds, "AT+EMMCHLCK?")
	o, err := s.m.atBatch(cmds, sl, batchTime)
	if err != nil {
		return nil, err
	}
	s.m.refresh(true, true, false)
	steps = append(steps, M{"step": "lock_and_cfun_cycle", "cmd": plmnCmd, "res": o})
	s.note("Lock aplicado: 4G Only + %s + EARFCN %d SEM PCI (mode=3)", label, c.Earfcn)
	s.note("Turbo Attach armado (%s) — aguardando passagem de satélite no EARFCN %d...", plmnCmd, c.Earfcn)
	s.active, s.detected, s.hasIP, s.currentEnb, s.started = true, false, false, 0, s.now()
	return M{"active": true, "config": s.cfg, "steps": steps}, s.st.Set(map[string]string{"starlink_active": "1"})
}

func (s *Starlink) deactivate() error {
	s.finish()
	s.active, s.detected, s.hasIP, s.currentEnb = false, false, false, 0
	return s.st.Set(map[string]string{"starlink_active": "0"})
}

func (s *Starlink) Deactivate() error { s.mu.Lock(); defer s.mu.Unlock(); return s.deactivate() }

func (s *Starlink) TriggerPDN(apnOverride string) (string, error) {
	s.mu.Lock()
	c := s.cfg
	s.mu.Unlock()
	apn := strings.TrimSpace(apnOverride)
	if apn == "" {
		apn = c.APN
	}
	out, err := s.m.triggerPDN(apn, c.ipType())
	s.mu.Lock()
	if err != nil {
		s.note("[PDN manual erro] %v", err)
	} else {
		if ifc := find(reFastPathIf, out); ifc != "" {
			s.fastPathIface = ifc
		}
		s.note("[PDN manual] %s (%s): %s", apn, pdpCodeToName(c.ipType()), cut80(out))
	}
	s.mu.Unlock()
	return out, err
}

func (s *Starlink) Restore(rat string) (M, error) {
	rat = strings.ToLower(strings.TrimSpace(rat))
	if rat == "saved" {
		rat = ""
	}
	overrideCode := -1
	if rat != "" {
		c, err := ratCode(rat)
		if err != nil {
			return nil, err
		}
		overrideCode = c
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.loadPrevState()
	hasSnap := snap != nil
	if snap == nil {
		snap = &starlinkSnapshot{}
	}

	if err := s.deactivate(); err != nil {
		return nil, err
	}

	// Calcula exatamente o estado alvo a restaurar (prioriza snapshot salvo; fallback seguro e Auto 5G/4G/3G, nunca 5G Only!).
	targetRat := 21 // 5G/4G/3G Auto
	if overrideCode >= 0 {
		targetRat = overrideCode
	} else if snap.RatPref != nil {
		targetRat = *snap.RatPref
	}
	targetE5g := 7 // SA + NSA
	if snap.E5gOpt != nil {
		targetE5g = *snap.E5gOpt
	}
	targetCe := s.prevCemode
	if snap.Cemode != nil && inRange(*snap.Cemode, 0, 3) {
		targetCe = *snap.Cemode
	}
	if !inRange(targetCe, 0, 3) {
		targetCe = 2
	}
	gsmHex := or(snap.GsmHex, defGSM)
	umtsHex := or(snap.UmtsHex, defUMTS)
	lteHex := or(snap.LteHex, defLTE)
	nrHex := or(snap.NrHex, defNR)

	copsCmd := "AT+COPS=0"
	if snap.CopsMode != nil && *snap.CopsMode == 1 && snap.CopsOper != "" {
		if snap.CopsAct != nil {
			copsCmd = fmt.Sprintf(`AT+COPS=1,2,"%s",%d`, snap.CopsOper, *snap.CopsAct)
		} else {
			copsCmd = fmt.Sprintf(`AT+COPS=1,2,"%s"`, snap.CopsOper)
		}
	}

	// 1. Lote AT atomico executado ENQUANTO mobiledog ainda esta pausado (evita conflitos e timeouts!).
	cmds := []string{
		"AT+EMMCHLCK=0",
		"AT+EPRATL=0",
		fmt.Sprintf(`AT+EPBSEH="%s","%s","%s","%s"`, gsmHex, umtsHex, lteHex, nrHex),
		fmt.Sprintf("AT+E5GOPT=%d", targetE5g),
		fmt.Sprintf("AT+CEMODE=%d", targetCe),
		fmt.Sprintf("AT+ERAT=%d", targetRat),
		copsCmd,
	}
	if snap.LockArgs != "" {
		cmds = append(cmds, "AT+EMMCHLCK="+snap.LockArgs)
	}
	restoreApn := or(snap.ApnIA, s.cfg.APN)
	restorePdp := snap.ApnPdpType
	if !inRange(restorePdp, 1, 3) {
		restorePdp = 3 // IPv4v6
	}
	restoreRoam := snap.ApnRoamType
	if !inRange(restoreRoam, 1, 3) {
		restoreRoam = restorePdp
	}
	if cleanA, err := cleanAPN(restoreApn); err == nil {
		restoreApn = cleanA
		cmds = append(cmds, fmt.Sprintf(`AT+CGDCONT=0,"%s","%s"`, pdpCodeToName(restorePdp), restoreApn))
	} else {
		restoreApn = ""
	}
	sl := map[int]float64{}
	cmds = cycle(cmds, sl, 2)

	atOut, err := s.m.atBatch(cmds, sl, batchTime)
	if err != nil {
		return nil, err
	}

	// 2. Limpa eventual interface fast-path residual (/8 do mtk_act_data_call), restaura IMS/roaming/APN IA e retoma mobiledog POR ULTIMO.
	warns := []string{}
	imsVal := or(snap.ImsSwitch, "1")
	var shParts []string
	if ifc := s.fastPathIface; reIface.MatchString(ifc) {
		shParts = append(shParts, fmt.Sprintf("ip -4 addr flush dev %s 2>/dev/null || true", shArg(ifc)))
	}
	s.fastPathIface = ""
	shParts = append(shParts, fmt.Sprintf("/usr/sbin/mobile_cli set_ims_switch %s 2>&1 || true", shArg(imsVal)))
	if snap.RoamSwitch == "0" || snap.RoamSwitch == "1" {
		shParts = append(shParts, fmt.Sprintf("/usr/sbin/mobile_cli set_roam_switch %s 2>&1 || true", shArg(snap.RoamSwitch)))
	}
	if restoreApn != "" {
		shParts = append(shParts, fmt.Sprintf("mipc_wan_cli --apn_ia_set %s %d %d 2>&1 || true", shArg(restoreApn), restorePdp, restoreRoam))
	}
	if snap.Mobiledog == "" || snap.Mobiledog == "running" {
		shParts = append(shParts, "if pidof mobiledog >/dev/null; then killall -CONT mobiledog 2>/dev/null || true; else /usr/sbin/mobiledog </dev/null >/dev/null 2>&1 & fi")
	} else if snap.Mobiledog == "paused" {
		shParts = append(shParts, "killall -CONT mobiledog 2>/dev/null || true")
	}
	if _, err := s.m.run(strings.Join(shParts, "; "), 15); err != nil {
		warns = append(warns, "shell: "+err.Error())
		s.note("[Restauração aviso] %v", err)
	}

	// 3. Best-effort TR-181 (nunca derruba a restauracao se a interface web stock estiver ocupada com HTTP 415).
	webRes := M{}
	if s.api != nil {
		s.api.Session(func(dm dmFunc) {
			if snap.LockArgs == "" {
				if r, err := dm("DEV2_LTE_4G_CELL_LOCK", "so", Fields{{"stack", stack1}, {"lteCelllockEnable", "0"}}); err != nil {
					warns = append(warns, "4g_lock: "+err.Error())
				} else {
					webRes["4g"] = r
				}
				if r, err := set5gLock(dm, false, nil, nil, nil, 30); err != nil {
					warns = append(warns, "5g_lock: "+err.Error())
				} else {
					webRes["5g"] = r
				}
			}
			wanF := Fields{{"stack", stack1}}
			if overrideCode >= 0 {
				if wMode, ok := webModes[rat]; ok {
					wanF = append(wanF, Field{"networkPreferredModeSelected", wMode})
				}
			} else if snap.WanNetMode != "" {
				wanF = append(wanF, Field{"networkPreferredModeSelected", snap.WanNetMode})
			}
			if snap.WanRoaming == "0" || snap.WanRoaming == "1" {
				wanF = append(wanF, Field{"roamingEnabled", snap.WanRoaming})
			}
			if snap.WanDataSw == "0" || snap.WanDataSw == "1" {
				wanF = append(wanF, Field{"dataSwitchStatus", snap.WanDataSw})
			}
			if len(wanF) > 1 {
				if r, err := dm("DEV2_LTE_WAN_CFG", "so", wanF); err != nil {
					warns = append(warns, "wan_cfg: "+err.Error())
				} else {
					webRes["wan_cfg"] = r
				}
			}
		})
	}

	_ = s.st.Set(map[string]string{"starlink_prev_state": ""})
	s.m.refresh(true, true, false)

	ratName := nameOf(eratPrefNames, targetRat, "ERAT=%d")
	if hasSnap && overrideCode < 0 {
		s.note("Configuração anterior restaurada (%s, E5GOPT=%d, CEMODE=%d, mobiledog retomado).", ratName, targetE5g, targetCe)
	} else {
		s.note("Rede normal restaurada (%s, E5GOPT=%d, CEMODE=%d, mobiledog retomado).", ratName, targetE5g, targetCe)
	}
	return M{
		"active":         false,
		"restored_exact": hasSnap && overrideCode < 0,
		"restored_rat":   ratName,
		"rat_code":       targetRat,
		"warnings":       warns,
		"res":            M{"at_outputs": atOut, "web": webRes},
	}, nil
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
	enbTxt := strings.ReplaceAll(fmt.Sprint(p.EnbIDs), " ", ", ")
	pciTxt := strings.ReplaceAll(fmt.Sprint(p.PCIs), " ", ", ")
	s.note("Passagem Starlink #%d encerrada (Satélites eNB: %s | PCIs: %s | IP=%s).", p.ID, enbTxt, pciTxt, or(p.IPv4, "não"))
}

// OnUbus reage a mudancas de dados/PDN do modem sem esperar a proxima leitura.
func (s *Starlink) OnUbus(topic, raw string) {
	if topic != "ril.unsol.nw.data" && topic != "ql-netd.unsol" && topic != "ql-netagent.unsol" {
		return
	}
	var p map[string]any
	if json.Unmarshal([]byte(raw), &p) == nil {
		if inMap, ok := p[topic].(map[string]any); ok {
			p = inMap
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
	ok, c := s.active && s.cfg.FastPDN && !s.hasIP && s.now()-s.lastPDN > 3, s.cfg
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
			if ifc := find(reFastPathIf, out); ifc != "" {
				s.fastPathIface = ifc
			}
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

// Process avalia cada leitura: detecta o satelite (identificado por eNB ID 11XXX), registra a passagem e mantem a sessao de dados.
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
		s.currentEnb = 0
		s.finish()
		return s.status()
	}
	p, _ := t["serving"].(M)
	if len(sat) > 0 {
		p = sat[0]
	}
	pci, cid, now := p["pci"], str(p["cell_id"]), s.now()
	enbID := 0
	if p != nil {
		if v := p["enb_id"]; v != nil {
			enbID = integer(v)
		}
		if enbID <= 0 && cid != "" {
			if e, _ := cellIDToEnb(cid, 7); e != nil {
				if iv := integer(e); iv > 0 {
					enbID = iv
				}
			}
		}
	}
	if enbID > 0 {
		s.currentEnb = enbID
	}

	if s.pass == nil {
		plmn := str(p["plmn"])
		if plmn == "" && onLock {
			plmn = s.cfg.PLMN
		}
		id := 1
		if l := s.st.Get().Passes; len(l) > 0 {
			id = l[len(l)-1].ID + 1
		}
		s.pass = &Pass{
			ID: id, Started: now, Earfcn: s.cfg.Earfcn, PLMN: plmn,
			EnbIDs: []int{}, PCIs: []int{}, Cells: []string{},
			BestRSRP: p["rsrp"], BestSINR: p["sinr"],
		}
		if enbID > 0 {
			s.pass.EnbIDs = append(s.pass.EnbIDs, enbID)
		}
		if pci != nil {
			s.pass.PCIs = append(s.pass.PCIs, integer(pci))
		}
		enbLbl := "--"
		if enbID > 0 {
			enbLbl = strconv.Itoa(enbID)
		}
		s.note("SATÉLITE DETECTADO! Passagem #%d | Satélite eNB %s | EARFCN %d | PLMN %s | PCI %s | RSRP %s dBm",
			id, enbLbl, s.cfg.Earfcn, plmn, or(text(pci), "None"), or(text(p["rsrp"]), "None"))
	} else {
		newEnb := enbID > 0 && !slices.Contains(s.pass.EnbIDs, enbID)
		newPCI := pci != nil && !slices.Contains(s.pass.PCIs, integer(pci))
		if newEnb {
			s.pass.EnbIDs = append(s.pass.EnbIDs, enbID)
		}
		if newPCI {
			s.pass.PCIs = append(s.pass.PCIs, integer(pci))
		}
		if newEnb {
			s.note("Handover de satélite -> eNB %d (PCI %s · Passagem #%d)", enbID, or(text(pci), "-"), s.pass.ID)
		} else if newPCI {
			if enbID > 0 {
				s.note("Novo feixe/PCI %v no satélite eNB %d (Passagem #%d)", pci, enbID, s.pass.ID)
			} else {
				s.note("Handover de satélite -> novo PCI %v (Passagem #%d)", pci, s.pass.ID)
			}
		}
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
			if ifc := find(reFastPathIf, out); ifc != "" {
				s.fastPathIface = ifc
			}
			s.note("[Turbo PDN poll] Registrado sem IP -> MIPC Fast-Path: %s", cut80(out))
		} else {
			s.note("[Turbo PDN poll erro] %v", err)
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
