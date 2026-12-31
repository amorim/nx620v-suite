package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Controles de radio, SIM, SMS, voz e hardware do modem. Os comandos sao os mesmos do backend original.

type rfFlag struct {
	name       string
	on, factor int
	get, set   int // modo do AT+ESBP: 7/5 para flags sim/nao, 8/6 para inteiros
}
type rfBlock struct {
	id, label, desc string
	flags           []rfFlag
}

func inRange(v, lo, hi int) bool { return v >= lo && v <= hi }

func encodeWords(bands []int, words int) (string, error) {
	w := make([]uint32, words)
	for _, b := range bands {
		if b < 1 || b > words*32 {
			return "", bad("Banda %d fora do limite (1..%d).", b, words*32)
		}
		w[(b-1)/32] |= 1 << ((b - 1) % 32)
	}
	o := ""
	for _, x := range w {
		o += fmt.Sprintf("%08X", x)
	}
	return o, nil
}

func ratCode(mode string) (int, error) {
	c, ok := ratCodes[strings.ToLower(mode)]
	if !ok {
		return 0, bad("Modo RAT inválido: %s.", mode)
	}
	return c, nil
}

// cycle acrescenta o reinicio do radio (CFUN 4 -> 1).
func cycle(cmds []string, sl map[int]float64, wait float64) []string {
	sl[len(cmds)] = wait
	return append(cmds, "AT+CFUN=4", "AT+CFUN=1")
}

const batchTime = 25 * time.Second

func at0(o []string, i int) string {
	if i >= 0 && i < len(o) {
		return o[i]
	}
	return ""
}

type earfcnReq struct {
	Earfcn  *int    `json:"earfcn"`
	PCI     *int    `json:"pci"`
	Rat     int     `json:"rat"`
	Mode    int     `json:"mode"`
	RatMode *string `json:"rat_mode"`
	Cycle   bool    `json:"cycle"`
}

func (m *Modem) lockEarfcn(q earfcnReq) (M, error) {
	switch {
	case q.Earfcn == nil:
		return nil, bad("Informe o EARFCN.")
	case !in(q.Rat, 0, 2, 7):
		return nil, bad("RAT inválido para AT+EMMCHLCK: %d (use 0=2G, 2=3G ou 7=4G).", q.Rat)
	case !in(q.Mode, 0, 3):
		return nil, bad("Modo inválido para AT+EMMCHLCK: %d (use 0 ou 3).", q.Mode)
	case !inRange(*q.Earfcn, 0, 262143):
		return nil, bad("EARFCN/ARFCN fora de faixa: %d.", *q.Earfcn)
	case q.PCI != nil && !inRange(*q.PCI, 0, 1007):
		return nil, bad("PCI/PSC inválido: %d.", *q.PCI)
	}
	cmds, sl := []string{}, map[int]float64{}
	if q.RatMode != nil && *q.RatMode != "" {
		c, err := ratCode(*q.RatMode)
		if err != nil {
			return nil, err
		}
		cmds, sl[0] = append(cmds, fmt.Sprintf("AT+ERAT=%d", c)), 0.4
	}
	pci := ""
	if q.PCI != nil {
		pci = strconv.Itoa(*q.PCI)
	}
	cmd, idx := fmt.Sprintf("AT+EMMCHLCK=1,%d,0,%d,%s,%d", q.Rat, *q.Earfcn, pci, q.Mode), len(cmds)
	cmds = append(cmds, cmd)
	if q.Cycle {
		cmds = cycle(cmds, sl, 1.5)
	}
	o, err := m.atBatch(append(cmds, "AT+EMMCHLCK?"), sl, batchTime)
	m.refresh(true, false, false)
	if err != nil {
		return nil, err
	}
	return M{"cmd": cmd, "resp": at0(o, idx), "verify": at0(o, len(o)-1)}, nil
}

type bandsReq struct {
	LTE   []int `json:"lte"`
	NR    []int `json:"nr"`
	UMTS  []int `json:"umts"`
	Cycle bool  `json:"cycle"`
}

func (m *Modem) lockBands(q bandsReq) (M, error) {
	for _, b := range []struct {
		l []int
		n string
	}{{q.LTE, "LTE"}, {q.NR, "NR"}, {q.UMTS, "3G UMTS"}} {
		if b.l != nil && len(b.l) == 0 {
			return nil, bad("Lista de bandas %s vazia — abortando para não desabilitar todas as bandas na NVRAM.", b.n)
		}
	}
	raw, err := m.at("AT+EPBSEH?")
	if err != nil {
		return nil, err
	}
	cur := decodeEpbseh(raw)
	if len(cur) == 0 && (q.LTE == nil || q.NR == nil || q.UMTS == nil) {
		return nil, fmt.Errorf("Falha ao ler bandas atuais via AT+EPBSEH?; abortando para não sobrescrever NVRAM.")
	}
	pick := func(l []int, words int, key string) string {
		if l == nil || err != nil {
			return str(cur[key])
		}
		var s string
		s, err = encodeWords(l, words)
		return s
	}
	set := fmt.Sprintf(`AT+EPBSEH="%s","%s","%s","%s"`, or(str(cur["gsm_hex"]), defGSM),
		pick(q.UMTS, 1, "umts_hex"), pick(q.LTE, 2, "lte_hex"), pick(q.NR, 3, "nr_hex"))
	if err != nil {
		return nil, err
	}
	cmds, sl := []string{set}, map[int]float64{}
	if q.Cycle {
		cmds = cycle(cmds, sl, 1.5)
	}
	o, err := m.atBatch(append(cmds, "AT+EPBSEH?"), sl, batchTime)
	m.refresh(true, true, false)
	if err != nil {
		return nil, err
	}
	now := decodeEpbseh(o[len(o)-1])
	if len(now) > 0 {
		m.mu.Lock()
		m.bands, m.lastBands = now, unixNow(m.now())
		m.mu.Unlock()
	}
	return M{"cmd": set, "resp": o[0], "bands": now}, nil
}

func set5gLock(dm dmFunc, on bool, arfcn, pci, band *int, scs int) (M, error) {
	f := Fields{{"stack", stack1}, {"nrCelllockEnable", bit(on)}}
	if on {
		switch {
		case arfcn == nil || pci == nil || band == nil:
			return nil, bad("5G Cell Lock exige NR-ARFCN, PCI e Banda (ex.: 78).")
		case !inRange(*pci, 0, 1007):
			return nil, bad("PCI 5G deve estar entre 0 e 1007.")
		case !in(scs, 15, 30, 60, 120, 240):
			return nil, bad("SCS 5G inválido (use 15, 30, 60, 120 ou 240 kHz).")
		}
		f = append(f, Field{"NRARFCN", strconv.Itoa(*arfcn)}, Field{"pci", strconv.Itoa(*pci)}, Field{"band", strconv.Itoa(*band)}, Field{"scs", strconv.Itoa(scs)})
	}
	return dm("DEV2_LTE_5G_CELL_LOCK", "so", f)
}

func (m *Modem) unlockAll(api DataModel, rat string, bands, cyc bool) (M, error) {
	cmds := []string{"AT+EMMCHLCK=0", "AT+EPRATL=0", "AT+COPS=0", "AT+E5GOPT=7"}
	if bands {
		cmds = append(cmds, fmt.Sprintf(`AT+EPBSEH="%s","%s","%s","%s"`, defGSM, defUMTS, defLTE, defNR))
	}
	if rat != "" {
		c, err := ratCode(rat)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, fmt.Sprintf("AT+ERAT=%d", c))
	}
	sl := map[int]float64{}
	if cyc {
		cmds = cycle(cmds, sl, 1.5)
	}
	o, err := m.atBatch(cmds, sl, batchTime)
	if err != nil {
		return nil, err
	}
	web := M{}
	api.Session(func(dm dmFunc) {
		r, err := dm("DEV2_LTE_4G_CELL_LOCK", "so", Fields{{"stack", stack1}, {"lteCelllockEnable", "0"}})
		if err == nil {
			web["4g"] = r
			r, err = set5gLock(dm, false, nil, nil, nil, 30)
		}
		if err != nil {
			web["error"] = err.Error()
		} else {
			web["5g"] = r
		}
	})
	m.refresh(true, true, false)
	return M{"at_outputs": o, "web": web}, nil
}

var webModes = map[string]string{
	"3g": "3G Only", "4g": "4G Only", "5g": "5G Only", "auto": "5G Preferred", "5g4g3g": "5G Preferred", "3g4g5g": "5G Preferred",
}

func (m *Modem) setRat(api DataModel, mode string, persist, cyc bool) (M, error) {
	key := strings.ToLower(strings.TrimSpace(mode))
	c, err := ratCode(key)
	if err != nil {
		return nil, err
	}
	cmds, sl := []string{fmt.Sprintf("AT+ERAT=%d", c)}, map[int]float64{}
	if cyc {
		cmds = cycle(cmds, sl, 1.5)
	}
	o, err := m.atBatch(cmds, sl, batchTime)
	m.refresh(true, false, false)
	if err != nil {
		return nil, err
	}
	var web any
	if w, ok := webModes[key]; ok && persist {
		r, err := api.DM("DEV2_LTE_WAN_CFG", "so", Fields{{"stack", stack1}, {"networkPreferredModeSelected", w}})
		if err != nil {
			return nil, err
		}
		web = r
	}
	return M{"at": o, "resp": o[0], "rat_code": c, "rat_pref_name": eratPrefNames[c], "web": web}, nil
}

func isErr(s string) bool { return strings.Contains(strings.ToUpper(s), "ERROR") }

func saOn(v any) any {
	if v == nil {
		return nil
	}
	return in(integer(v), 3, 7)
}

func (m *Modem) keep5g(v any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v != nil {
		m.e5gOpt = v
	}
	m.lastAT = 0
}

func (m *Modem) set5gOpt(opt string, cyc bool) (M, error) {
	c, ok := map[string]int{"off": 1, "sa": 3, "nsa": 5, "both": 7}[strings.ToLower(strings.TrimSpace(opt))]
	if !ok {
		return nil, bad("Opção 5G inválida: %s. Use: off, sa, nsa ou both.", opt)
	}
	cmds, sl := []string{fmt.Sprintf("AT+E5GOPT=%d", c)}, map[int]float64{}
	if cyc {
		cmds = cycle(cmds, sl, 1.5)
	}
	o, err := m.atBatch(append(cmds, "AT+E5GOPT?"), sl, batchTime)
	if err != nil {
		return nil, err
	}
	last := o[len(o)-1]
	v := num(reE5g, last)
	m.keep5g(v)
	return M{"ok": !isErr(o[0]) && v == c, "e5g_opt": v, "e5g_sa_enabled": saOn(v), "resp": o[0], "verify": last}, nil
}

// set5gSA liga ou desliga o 5G Standalone. Sem 4G no modo atual, inclui a ancora LTE que o NSA exige.
func (m *Modem) set5gSA(on, cyc bool) (M, error) {
	want := 5
	if on {
		want = 7
	}
	raw, err := m.at("AT+ERAT?")
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	pref := integer(m.ratPref)
	m.mu.Unlock()
	if g := reErat.FindStringSubmatch(raw); g != nil && g[3] != "" {
		pref = atoi(g[3])
	}
	cmds, sl := []string{fmt.Sprintf("AT+E5GOPT=%d", want)}, map[int]float64{}
	var rat any
	if !on && in(pref, 15, 16) {
		rat = 19
	} else if !on && in(pref, 17, 18) {
		rat = 21
	}
	var name any
	if rat != nil {
		cmds, name = append(cmds, fmt.Sprintf("AT+ERAT=%d", rat)), eratPrefNames[rat.(int)]
	}
	if cyc {
		cmds = cycle(cmds, sl, 1.5)
	}
	o, err := m.atBatch(append(cmds, "AT+E5GOPT?", "AT+ERAT?"), sl, batchTime)
	if err != nil {
		return nil, err
	}
	v := num(reE5g, o[len(o)-2])
	m.keep5g(v)
	if g := reErat.FindStringSubmatch(o[len(o)-1]); g != nil {
		m.mu.Lock()
		m.ratActive = atoi(g[1])
		if g[3] != "" {
			m.ratPref = atoi(g[3])
		}
		m.mu.Unlock()
	}
	label := "--"
	if v != nil {
		label = nameOf(e5goptNames, v, "%d")
	}
	return M{
		"ok": !isErr(o[0]) && v == want, "e5g_sa_enabled": saOn(v), "e5g_opt": v, "e5g_opt_name": label,
		"switched_rat_to": rat, "switched_rat_name": name, "switched_rat_to_5g4g": rat == 19, "at_outputs": o,
	}, nil
}

func (m *Modem) setEpratl(on bool, rat *int) (string, error) {
	if !on || rat == nil {
		return m.at("AT+EPRATL=0")
	}
	if !in(*rat, 0, 1, 2, 3, 5, 7, 11, 15, 17, 19, 21, 22) {
		return "", bad("RAT inválido para AT+EPRATL: %d", *rat)
	}
	return m.at(fmt.Sprintf("AT+EPRATL=1,%d", *rat))
}

// setAndRead envia um ajuste, le o valor de volta e atualiza o que a aba MIMO mostra.
func (m *Modem) setAndRead(set, get, key string) (string, string, error) {
	o, err := m.atBatch([]string{set, get}, nil, batchTime)
	if err != nil {
		return "", "", err
	}
	m.mu.Lock()
	m.extra = clone(m.extra)
	m.extra[key], m.lastMimo = o[1], unixNow(m.now())
	m.mu.Unlock()
	return o[0], o[1], nil
}

func (m *Modem) setMimo(tech, mode string) (M, error) {
	t, md := strings.ToLower(strings.TrimSpace(tech)), strings.ToLower(strings.TrimSpace(mode))
	if t != "4g" && t != "5g" {
		return nil, bad("Tecnologia MIMO inválida: %s (use '4g' ou '5g').", tech)
	}
	if md != "4x4" && md != "2x2" {
		return nil, bad("Modo MIMO inválido: %s (use '4x4' ou '2x2').", mode)
	}
	cmd, get, key := `AT+EGMC=1,"rx_mimo_set",1,1,1,1,1,1`, `AT+EGMC=0,"rx_mimo_set"`, "lte_mimo"
	if t == "5g" {
		cmd, get, key = `AT+ESBP=6,"SBP_NR_SA_RX_DOWNGRADE",0`, `AT+ESBP=8,"SBP_NR_SA_RX_DOWNGRADE"`, "nr_mimo_downgrade"
	}
	if md == "2x2" {
		cmd = map[string]string{"4g": `AT+EGMC=1,"rx_mimo_set",1,0,0,1,1,1`, "5g": `AT+ESBP=6,"SBP_NR_SA_RX_DOWNGRADE",3`}[t]
	}
	a, b, err := m.setAndRead(cmd, get, key)
	return M{"cmd": cmd, "resp": a, "verify": b}, err
}

var reEFD = regexp.MustCompile(`^\d+(?:,\d+){0,2}$`)

func (m *Modem) setDormancy(p string) (M, error) {
	p = strings.TrimSpace(p)
	if !reEFD.MatchString(p) {
		return nil, bad("Parâmetro AT+EFD inválido: '%s' (ex.: '2,1' ou '0,0').", p)
	}
	a, b, err := m.setAndRead("AT+EFD="+p, "AT+EFD?", "fast_dormancy")
	return M{"resp": a, "verify": b}, err
}

var rePLMN = regexp.MustCompile(`^\d{5,6}$`)

func (m *Modem) setPLMN(mode, plmn string, rat int) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "auto":
		return m.at("AT+COPS=0")
	case "manual":
	default:
		return "", bad("Modo PLMN inválido: %s (use 'auto' ou 'manual').", mode)
	}
	plmn = strings.TrimSpace(plmn)
	if !rePLMN.MatchString(plmn) {
		return "", bad("PLMN inválido: '%s' (esperado 5 ou 6 dígitos, ex.: 72435).", plmn)
	}
	if !in(rat, 0, 2, 7, 11, 12, 13) {
		return "", bad("RAT inválido para AT+COPS: %d.", rat)
	}
	return m.at(fmt.Sprintf(`AT+COPS=1,2,"%s",%d`, plmn, rat))
}

var reLockOn = regexp.MustCompile(`\+EMMCHLCK:\s*(1,[^\r\n]+)`)

// scanBands muda bandas e trava por alguns segundos e sempre tenta restaurar o estado anterior.
func (m *Modem) scanBands(bands []int, dwell float64) (out map[string][]M, err error) {
	set := map[int]bool{}
	list := []int{}
	for _, b := range bands {
		if inRange(b, 1, 64) && !set[b] {
			set[b] = true
			list = append(list, b)
		}
	}
	sort.Ints(list)
	if len(list) == 0 {
		return nil, bad("Informe ao menos uma banda LTE válida (1..64) para varrer.")
	}
	dwell = max(1, min(15, dwell))
	raw, err := m.at("AT+EPBSEH?")
	if err != nil {
		return nil, err
	}
	cur := decodeEpbseh(raw)
	if str(cur["lte_hex"]) == "" {
		return nil, fmt.Errorf("Falha ao ler bandas atuais via AT+EPBSEH?; abortando varredura para proteger NVRAM.")
	}
	lock, err := m.at("AT+EMMCHLCK?")
	if err != nil {
		return nil, err
	}
	rat, err := m.at("AT+ERAT?")
	if err != nil {
		return nil, err
	}
	epb := func(lte string) string {
		return fmt.Sprintf(`AT+EPBSEH="%s","%s","%s","%s"`, cur["gsm_hex"], cur["umts_hex"], lte, cur["nr_hex"])
	}
	defer func() {
		back := []string{epb(str(cur["lte_hex"]))}
		if l := strings.TrimSpace(find(reLockOn, lock)); l != "" {
			back = append(back, "AT+EMMCHLCK="+l) // antes do ERAT: em 5G Only a trava seria recusada
		}
		pref := "21"
		if g := reErat.FindStringSubmatch(rat); g != nil && g[3] != "" {
			pref = g[3]
		}
		sl := map[int]float64{}
		back = cycle(append(back, "AT+ERAT="+pref), sl, 1)
		if _, e := m.atBatch(back, sl, batchTime); e != nil && err == nil {
			err = fmt.Errorf("A varredura terminou, mas não consegui restaurar as bandas: %w", e)
		}
		m.refresh(true, true, false)
	}()
	if _, err = m.atBatch([]string{"AT+EMMCHLCK=0", "AT+ERAT=3"}, nil, batchTime); err != nil {
		return nil, err
	}
	out = map[string][]M{}
	for _, b := range list {
		w, _ := encodeWords([]int{b}, 2)
		o, err := m.atBatch([]string{epb(w), "AT+CFUN=4", "AT+CFUN=1", "AT+ECELL"}, map[int]float64{1: 0.8, 2: dwell}, secsDur(dwell+15))
		if err != nil {
			return nil, err
		}
		out[strconv.Itoa(b)] = parseEcell(o[3])
	}
	return out, nil
}

// --- Capacidades avancadas (AT+ESBP) ---

var reESBP = regexp.MustCompile(`\+ESBP:\s*(-?\d+)`)

func rfBlockIDs() string {
	l := []string{}
	for _, b := range rfBlocks {
		l = append(l, b.id)
	}
	return strings.Join(l, ", ")
}

func (m *Modem) rfPerf() (M, error) {
	var cmds, names []string
	for _, b := range append(append([]rfBlock{}, rfBlocks...), rfBlock{flags: []rfFlag{rfGuard}}) {
		for _, f := range b.flags {
			names = append(names, f.name)
			cmds = append(cmds, fmt.Sprintf(`AT+ESBP=%d,"%s"`, f.get, f.name))
		}
	}
	o, err := m.atBatch(cmds, nil, batchTime)
	if err != nil {
		return nil, err
	}
	val := map[string]any{}
	for i, n := range names {
		val[n] = num(reESBP, o[i])
	}
	blocks, on := M{}, 0
	for _, b := range rfBlocks {
		all, fl := true, M{}
		for _, f := range b.flags {
			all = all && val[f.name] == f.on
			fl[f.name] = M{"current": val[f.name], "nvram_value": val[f.name], "target": f.on, "default": f.factor}
		}
		if all {
			on++
		}
		blocks[b.id] = M{"label": b.label, "description": b.desc, "active": all, "nvram_active": all, "flags": fl}
	}
	state := "partial"
	if on == len(rfBlocks) {
		state = "max"
	} else if on == 0 {
		state = "default"
	}
	return M{"ok": true, "state": state, "active_blocks": on, "total_blocks": len(rfBlocks), "pusch_lbrm_disabled": val[rfGuard.name],
		"runtime_read_supported": false, "blocks": blocks}, nil
}

func (m *Modem) applyRfPerf(want map[string]bool, renegotiate bool) (M, error) {
	var cmds []string
	known := 0
	for _, b := range rfBlocks {
		on, ok := want[b.id]
		if !ok {
			continue
		}
		known++
		for _, f := range b.flags {
			v := f.factor
			if on {
				v = f.on
			}
			cmds = append(cmds, fmt.Sprintf(`AT+ESBP=%d,"%s",%d`, f.set, f.name, v))
		}
	}
	if known != len(want) {
		return nil, bad("Bloco RF inválido (use %s).", rfBlockIDs())
	}
	if len(cmds) == 0 {
		return nil, bad("Nenhum bloco RF válido informado (use %s).", rfBlockIDs())
	}
	cmds = append(cmds, fmt.Sprintf(`AT+ESBP=%d,"%s",%d`, rfGuard.set, rfGuard.name, rfGuard.on)) // mantem o PUSCH LBRM
	sl := map[int]float64{}
	if renegotiate {
		cmds = cycle(cmds, sl, 3)
	}
	o, err := m.atBatch(cmds, sl, batchTime)
	if err != nil {
		return nil, err
	}
	errs := []string{}
	for i, r := range o {
		r = strings.TrimSpace(r)
		if r == "" || (isErr(r) && !strings.Contains(strings.ToUpper(r), "OK")) {
			errs = append(errs, cmds[i]+" -> "+or(r, "sem resposta"))
		}
	}
	if renegotiate {
		m.sleep(2 * time.Second)
	}
	p, err := m.rfPerf()
	if err != nil {
		return nil, err
	}
	if respBlocks, ok := p["blocks"].(M); ok {
		for _, b := range rfBlocks {
			wantOn, requested := want[b.id]
			if !requested {
				continue
			}
			blk, _ := respBlocks[b.id].(M)
			flags, _ := blk["flags"].(M)
			for _, f := range b.flags {
				fv, _ := flags[f.name].(M)
				expected := fv["default"]
				if wantOn {
					expected = fv["target"]
				}
				actual := fv["nvram_value"]
				if actual == nil {
					actual = fv["current"]
				}
				if actual != expected {
					errs = append(errs, fmt.Sprintf("readback %s: esperado %v, lido %v", f.name, expected, actual))
				}
			}
		}
	}
	p["ok"], p["renegotiated"], p["errors"] = len(errs) == 0, renegotiate, errs
	return p, nil
}

// --- LEDs, mobiledog, HWNAT ---

var reTrig = regexp.MustCompile(`\[([^\]]+)\]`)

func (m *Modem) run(script string, secs int) (string, error) {
	return m.sh.Run(script, time.Duration(secs)*time.Second)
}

func readSysfsLEDs(sysRoot string) []M {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	base := filepath.Join(sysRoot, "class", "leds")
	entries, err := os.ReadDir(base)
	if err != nil {
		return []M{}
	}
	digits := func(s string, def int) int {
		if s = strings.TrimSpace(s); isDigits(s) {
			return atoi(s)
		}
		return def
	}
	out := make([]M, 0, len(entries))
	for _, e := range entries {
		dir := filepath.Join(base, e.Name())
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		trigRaw := readTrimFile(filepath.Join(dir, "trigger"))
		trig := []string{}
		for _, t := range strings.Fields(trigRaw) {
			trig = append(trig, strings.Trim(t, "[]"))
		}
		out = append(out, M{
			"name":           e.Name(),
			"brightness":     digits(readTrimFile(filepath.Join(dir, "brightness")), 0),
			"max_brightness": digits(readTrimFile(filepath.Join(dir, "max_brightness")), 255),
			"trigger":        or(find(reTrig, trigRaw), "none"),
			"triggers":       trig,
		})
	}
	sort.Slice(out, func(i, j int) bool { return str(out[i]["name"]) < str(out[j]["name"]) })
	return out
}

func (m *Modem) leds() ([]M, error) {
	if _, ok := m.sh.(*localShell); ok {
		return readSysfsLEDs("/sys"), nil
	}
	raw, err := m.run(`for l in /sys/class/leds/*; do [ -d "$l" ] && printf "%s\t%s\t%s\t%s\n" "$(basename $l)" "$(cat $l/brightness 2>/dev/null)" "$(cat $l/max_brightness 2>/dev/null)" "$(cat $l/trigger 2>/dev/null | tr "\n" " ")"; done`, 20)
	out := []M{}
	digits := func(s string, def int) int {
		if s = strings.TrimSpace(s); isDigits(s) {
			return atoi(s)
		}
		return def
	}
	for _, ln := range lines(raw) {
		p := strings.Split(ln, "\t")
		if len(p) < 4 {
			continue
		}
		trig := []string{}
		for _, t := range strings.Fields(p[3]) {
			trig = append(trig, strings.Trim(t, "[]"))
		}
		out = append(out, M{"name": strings.TrimSpace(p[0]), "brightness": digits(p[1], 0), "max_brightness": digits(p[2], 255),
			"trigger": or(find(reTrig, p[3]), "none"), "triggers": trig})
	}
	return out, err
}

var (
	reLED     = regexp.MustCompile(`^[a-zA-Z0-9:_-]+$`)
	reTrigger = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

func (m *Modem) setLED(name string, bright *int, trig *string) (M, error) {
	if !reLED.MatchString(name) {
		return nil, bad("Nome de LED inválido")
	}
	if bright == nil && trig == nil {
		return nil, bad("Informe brightness e/ou trigger.")
	}
	var c []string
	if trig != nil {
		if !reTrigger.MatchString(*trig) {
			return nil, bad("Trigger inválido")
		}
		c = append(c, fmt.Sprintf("echo %s > /sys/class/leds/%s/trigger", *trig, name))
	}
	if bright != nil {
		c = append(c, fmt.Sprintf(`maxb=$(cat /sys/class/leds/%[1]s/max_brightness 2>/dev/null || echo 255); val=%[2]d; [ "$val" -gt "$maxb" ] 2>/dev/null && val="$maxb"; echo "$val" > /sys/class/leds/%[1]s/brightness`,
			name, max(0, min(255, *bright))))
	}
	out, err := m.run("("+strings.Join(c, " && ")+") 2>&1 && echo __LED_OK__ || echo __LED_ERR__", 8)
	if err != nil {
		return nil, err
	}
	ok := strings.Contains(out, "__LED_OK__")
	txt := strings.TrimSpace(strings.NewReplacer("__LED_OK__", "", "__LED_ERR__", "").Replace(out))
	if txt == "" {
		txt = map[bool]string{true: "OK", false: "Falha ao gravar LED"}[ok]
	}
	return M{"ok": ok, "output": txt}, nil
}

func (m *Modem) mobiledog(action string) (M, error) {
	act := strings.ToLower(strings.TrimSpace(action))
	sc, ok := map[string]string{
		"pause":  "killall -STOP mobiledog 2>&1 || true; pidof mobiledog || true",
		"resume": "killall -CONT mobiledog 2>&1 || true; pidof mobiledog || true",
		"stop":   "killall -CONT mobiledog 2>/dev/null || true; killall mobiledog 2>&1 || true; sleep 1; pidof mobiledog || true",
		"start":  "if pidof mobiledog >/dev/null; then killall -CONT mobiledog 2>/dev/null || true; else /usr/sbin/mobiledog </dev/null >/dev/null 2>&1 & fi; sleep 1; pidof mobiledog || true",
		"status": "pidof mobiledog || true",
	}[act]
	if !ok {
		return nil, bad("Ação mobiledog inválida: %s", action)
	}
	out, err := m.run(sc, 20)
	key := "output"
	if act == "status" {
		key = "pid"
	}
	return M{"action": act, key: strings.TrimSpace(out)}, err
}

func (m *Modem) hwnat(view string) (string, error) {
	f, ok := map[string]string{"binded": "-g", "unbinded": "-f", "invalid": "-e"}[view]
	if !ok {
		return "", bad("Visão HWNAT inválida: %s (use binded, unbinded ou invalid).", view)
	}
	return m.run(`export PATH=/sbin:/usr/sbin:/bin:/usr/bin; H=$(command -v hwnat || echo /usr/bin/hwnat); "$H" `+f+` 2>&1 | head -n 120`, 20)
}

// --- SIM, SMS, USSD, voz ---

func (m *Modem) simInfo() (M, error) {
	keys := []string{"cpin", "iccid", "imsi", "imei", "esims", "esiminfo"}
	o, err := m.atBatch([]string{"AT+CPIN?", "AT+ICCID", "AT+CIMI", "AT+CGSN", "AT+ESIMS?", "AT+ESIMINFO"}, nil, batchTime)
	if err != nil {
		return nil, err
	}
	r := M{}
	for i, k := range keys {
		r[k] = o[i]
	}
	mc, err := m.run("/usr/sbin/mobile_cli get_sim_stat 2>&1; /usr/sbin/mobile_cli get_imsi 2>&1; /usr/sbin/mobile_cli get_pin_times 2>&1", 20)
	r["mobile_cli"] = strings.TrimSpace(mc)
	return r, err
}

func (m *Modem) simEF(id string) (string, error) {
	h := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(id)), "0X")
	n, err := strconv.ParseUint(h, 16, 16)
	if err != nil || len(h) != 4 {
		return "", bad("EF ID inválido: '%s' (esperado 4 dígitos hex, ex.: 6F7B).", id)
	}
	return m.at(fmt.Sprintf("AT+CRSM=176,%d,0,0,0", n))
}

func (m *Modem) smsList(box int) (string, error) {
	if !inRange(box, 0, 2) {
		return "", bad("Caixa SMS inválida (use 0=inbox, 1=outbox, 2=draft).")
	}
	return m.run(fmt.Sprintf("/usr/sbin/mobile_cli read_sms %d 1 2>&1", box), 20)
}

var (
	reNotPhone = regexp.MustCompile(`[^0-9+*#]`)
	reNotUSSD  = regexp.MustCompile(`[^0-9*#]`)
	reNotAPN   = regexp.MustCompile(`[^a-zA-Z0-9._-]`)
	reDTMF     = regexp.MustCompile(`^[0-9A-D*#]$`)
)

func (m *Modem) smsSend(number, msg string) (string, error) {
	n := reNotPhone.ReplaceAllString(number, "")
	if n == "" {
		return "", bad("Número de destino SMS inválido ou vazio.")
	}
	msg = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(msg))
	if msg == "" || strings.ContainsRune(msg, 0) {
		return "", bad("Texto do SMS não pode ser vazio.")
	}
	now := m.now().Format("2006,01,02,15,04,05")
	return m.run(fmt.Sprintf("/usr/sbin/mobile_cli send_sms %s %s %s 2>&1", shArg(n), shArg(msg), shArg(now)), 20)
}

func (m *Modem) ussd(code string) (string, error) {
	c := reNotUSSD.ReplaceAllString(code, "")
	if c == "" {
		return "", bad("Código USSD inválido ou vazio.")
	}
	return m.atWait(`AT+CUSD=1,"`+c+`",15`, 20*time.Second)
}

var reIMSState = regexp.MustCompile(`(?i)Current:\s*(on|off|enabled?|disabled?|1|0)\b`)

// imsOn informa se o VoLTE do modem esta ligado.
var (
	reCIREG    = regexp.MustCompile(`\+CIREG:\s*\d+\s*,\s*(\d+)`)
	reIMSReply = regexp.MustCompile(`(?i)set ims switch to ([01]), result is (-?\d+)`)
)

func (m *Modem) imsRegistered() (bool, error) {
	o, err := m.run("/usr/sbin/mobile_cli send_at_cmd 'AT+CIREG?' 2>&1", 20)
	if err != nil {
		return false, err
	}
	v := reCIREG.FindStringSubmatch(o)
	if v == nil {
		return false, errors.New("estado do IMS desconhecido")
	}
	return v[1] == "1", nil
}

// imsOn: o firmware pode seguir dizendo "Off" depois de ligar o IMS sem reiniciar o modem; o registro na operadora desempata.
func (m *Modem) imsOn() (bool, error) {
	if on, err := m.imsRegistered(); err == nil && on {
		return true, nil
	}
	o, err := m.run("mipc_wan_cli --ims_get_config 2>&1", 20)
	if err != nil {
		return false, err
	}
	switch strings.ToLower(find(reIMSState, o)) {
	case "on", "enable", "enabled", "1":
		return true, nil
	case "off", "disable", "disabled", "0":
		return false, nil
	}
	return false, errors.New("estado do IMS desconhecido")
}

// setIMS vale pela resposta do comando. Ao desligar, espera o modem sair do registro; ao ligar, sem sinal ele pode demorar.
func (m *Modem) setIMS(on bool) error {
	o, err := m.voice(map[bool]string{true: "ims_on", false: "ims_off"}[on], "")
	if err != nil {
		return err
	}
	if v := reIMSReply.FindStringSubmatch(o); v == nil || (v[1] == "1") != on || v[2] != "0" {
		return errors.New("o modem nao aceitou a mudanca do IMS")
	}
	for range 10 {
		if now, err := m.imsRegistered(); err == nil && now == on {
			return nil
		}
		m.sleep(time.Second)
	}
	if on {
		return nil
	}
	return errors.New("o modem ainda esta registrado no IMS")
}

func (m *Modem) voice(action, param string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "status":
		return m.run("mipc_wan_cli --ims_get_config 2>&1; mipc_wan_cli --ims_get_status 2>&1; mipc_wan_cli --get_call_status 2>&1", 20)
	case "ims_on":
		return m.run("/usr/sbin/mobile_cli set_ims_switch 1 2>&1", 20)
	case "ims_off":
		return m.run("/usr/sbin/mobile_cli set_ims_switch 0 2>&1", 20)
	case "dial":
		n := reNotPhone.ReplaceAllString(param, "")
		if n == "" {
			return "", bad("Número para discagem inválido ou vazio.")
		}
		return m.run("/usr/sbin/mobile_cli voice_call "+shArg(n)+" 2>&1", 20)
	case "hangup":
		return m.run("/usr/sbin/mobile_cli end_call 2>&1; mipc_wan_cli --hangup_all 2>&1", 20)
	case "dtmf":
		d := strings.ToUpper(param[:min(1, len(param))])
		if !reDTMF.MatchString(d) {
			return "", bad("Tom DTMF inválido (use 0-9, A-D, * ou #).")
		}
		return m.run("/usr/sbin/mobile_cli start_dtmf "+shArg(d)+" 2>&1; sleep 1; /usr/sbin/mobile_cli stop_dtmf 2>&1", 20)
	}
	return "", bad("Ação de voz desconhecida: %s", action)
}

func (m *Modem) gnss() (string, error) {
	return m.run(`cat /sys/class/thermal/thermal_zone21/type /sys/class/thermal/thermal_zone21/temp 2>/dev/null; /usr/sbin/mobile_cli send_at_cmd "AT+QGGNSSCN?" 2>&1`, 20)
}

// --- APN ---

func cleanAPN(apn string) (string, error) {
	a := reNotAPN.ReplaceAllString(apn, "")
	if a == "" {
		return "", bad("APN inválida ou vazia.")
	}
	return a, nil
}

func (m *Modem) apnIA() (string, error) {
	return m.run("mipc_wan_cli --apn_ia_get 2>&1; mipc_wan_cli --apn_profile_get 2>&1; mipc_wan_cli --data_call_get 2>&1", 20)
}

func (m *Modem) setApnIA(apn string, pdp, roam int) (string, error) {
	a, err := cleanAPN(apn)
	if err != nil {
		return "", err
	}
	if !inRange(pdp, 1, 3) || !inRange(roam, 1, 3) {
		return "", bad("pdp_type e roaming_type devem ser 1 (IPv4), 2 (IPv6) ou 3 (IPv4v6).")
	}
	fb := fmt.Sprintf(`AT+CGDCONT=0,"%s","%s"`, []string{"IP", "IPV6", "IPV4V6"}[pdp-1], a)
	return m.run(fmt.Sprintf("mipc_wan_cli --apn_ia_set %s %d %d 2>&1; /usr/sbin/mobile_cli send_at_cmd %s 2>&1", shArg(a), pdp, roam, shArg(fb)), 20)
}

func pdnStart(apn string, ipType int) (string, error) {
	a, err := cleanAPN(apn)
	if err != nil {
		return "", err
	}
	if !inRange(ipType, 1, 3) {
		return "", bad("ip_type deve ser 1 (IPv4), 2 (IPv6) ou 3 (IPv4v6).")
	}
	return "/bin/ubus call modem_pdn start " + shArg(fmt.Sprintf(`{"apn":"%s","pincode":"","user":"","password":"","auth_type":0,"ip_type":%d}`, a, ipType)) + " 2>&1", nil
}

// triggerPDN ativa o contexto PDN diretamente via MIPC (mtk_act_data_call), sem passar por
// ubus modem_pdn start (que conflita com o daemon mobile/ql_netd no T750).
// Quando ipType=1 (IPv4) falha sem endereco, tenta automaticamente IPv4v6 (3).
func (m *Modem) triggerPDN(apn string, ipType int) (string, error) {
	a, err := cleanAPN(apn)
	if err != nil {
		return "", err
	}
	if !inRange(ipType, 1, 3) {
		return "", bad("ip_type deve ser 1 (IPv4), 2 (IPv6) ou 3 (IPv4v6).")
	}
	fallbackPdp := ""
	if ipType == 1 {
		fallbackPdp = fmt.Sprintf(`if [ -z "$IFID" ] || [ -z "$V4" ]; then
  ACT=$(/usr/bin/mtk_act_data_call %s 1 3 3 2>&1)
  IFID=$(echo "$ACT" | sed -n 's/.*interface_id: *\([0-9]*\).*/\1/p' | head -n 1)
  V4=$(echo "$ACT" | sed -n 's/.*v4 addr:\([0-9.]*\).*/\1/p' | head -n 1)
  DNS=$(echo "$ACT" | sed -n 's/.*dns v4 addr:\([0-9.]*\).*/\1/p' | head -n 1)
  PDP_USED=3
fi
`, shArg(a))
	}
	script := fmt.Sprintf(`export PATH=/sbin:/usr/sbin:/bin:/usr/bin
PDP_USED=%d
ACT=$(/usr/bin/mtk_act_data_call %s 1 %d %d 2>&1)
IFID=$(echo "$ACT" | sed -n 's/.*interface_id: *\([0-9]*\).*/\1/p' | head -n 1)
V4=$(echo "$ACT" | sed -n 's/.*v4 addr:\([0-9.]*\).*/\1/p' | head -n 1)
DNS=$(echo "$ACT" | sed -n 's/.*dns v4 addr:\([0-9.]*\).*/\1/p' | head -n 1)
%sif [ -n "$IFID" ] && [ -n "$V4" ]; then
  DEV="ccmni$IFID"
  ip link set "$DEV" up 2>/dev/null || true
  ip -4 addr show dev "$DEV" 2>/dev/null | grep -q "$V4" || ip addr replace "$V4/32" dev "$DEV" 2>/dev/null || true
  ip route replace default dev "$DEV" 2>/dev/null || true
  iptables -t nat -C POSTROUTING -o "$DEV" -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING -o "$DEV" -j MASQUERADE 2>/dev/null || true
  if [ -n "$DNS" ]; then
    echo "nameserver $DNS" > /var/tmp/resolv.conf
  fi
  echo "FASTPATH_IF=$DEV V4=$V4 DNS=$DNS PDP=$PDP_USED"
else
  echo "FASTPATH_FAIL OUT=$(echo "$ACT" | tr '\n' ' ')"
fi`, ipType, shArg(a), ipType, ipType, fallbackPdp)
	return m.run(script, 15)
}

// --- Predefinicoes ---

type Preset struct {
	ID      int     `json:"id"`
	Name    string  `json:"name"`
	Desc    string  `json:"description"`
	Config  M       `json:"config"`
	Created float64 `json:"created_at"`
}

func starterPresets() []Preset {
	return []Preset{
		{ID: 1, Name: "Starlink Vivo D2D (EARFCN 3425 sem PCI)", Desc: "4G Only + Banda B7 + EARFCN 3425 sem travar PCI",
			Config: M{"type": "earfcn", "earfcn": 3425, "pci": nil, "rat": "4g", "mode": 3, "lte_bands": []int{7}}},
		{ID: 2, Name: "LTE Bandas Principais (B1+B3+B7+B28)", Desc: "4G Only travado nas principais bandas LTE FDD",
			Config: M{"type": "bands", "lte": []int{1, 3, 7, 28}, "nr": nil, "rat": "4g"}},
		{ID: 3, Name: "5G SA Livre (n78 + todas bandas)", Desc: "Remove locks, restaura bandas de fábrica e volta para 5G Only",
			Config: M{"type": "unlock", "rat": "5g"}},
		{ID: 4, Name: "Auto 5G+4G (B1+B3+B7+B28 + n78)", Desc: "Destrava célula e ativa principais bandas Brasil",
			Config: M{"type": "bands", "lte": []int{1, 3, 7, 28}, "nr": []int{78}, "rat": "4g5g"}},
	}
}

func (m *Modem) applyPreset(api DataModel, cfg M) (M, error) {
	c := M{}
	if err := reJSON(cfg, &c); err != nil {
		return nil, err
	}
	n := func(k string, def int) (*int, error) {
		switch v := c[k].(type) {
		case nil:
			return &def, nil
		case float64:
			if i := int(v); float64(i) == v {
				return &i, nil
			}
		}
		return nil, bad("Predefinição com '%s' inválido.", k)
	}
	list := func(k string) (l []int, err error) {
		if c[k] != nil {
			if err = reJSON(c[k], &l); err != nil {
				err = bad("Predefinição com '%s' inválido.", k)
			}
		}
		return
	}
	switch c["type"] {
	case "earfcn":
		if c["earfcn"] == nil {
			return nil, bad("Preset de EARFCN sem campo 'earfcn' válido.")
		}
		q := earfcnReq{Cycle: true}
		var err error
		if q.Earfcn, err = n("earfcn", 0); err != nil {
			return nil, err
		}
		if c["pci"] != nil {
			if q.PCI, err = n("pci", 0); err != nil {
				return nil, err
			}
		}
		key := "rat_code"
		if _, isNum := c["rat"].(float64); isNum && c["rat_code"] == nil {
			key = "rat"
		}
		rat, err := n(key, 7)
		if err != nil {
			return nil, err
		}
		mode, err := n("mode", 3)
		if err != nil {
			return nil, err
		}
		rm := or(str(c["rat_mode"]), or(str(c["rat"]), "4g"))
		q.Rat, q.Mode, q.RatMode = *rat, *mode, &rm
		if bands, err := list("lte_bands"); err != nil {
			return nil, err
		} else if len(bands) > 0 {
			if _, err := m.lockBands(bandsReq{LTE: bands}); err != nil {
				return nil, err
			}
		}
		return m.lockEarfcn(q)
	case "bands":
		q := bandsReq{Cycle: true}
		var err error
		if q.LTE, err = list("lte"); err == nil {
			if q.NR, err = list("nr"); err == nil {
				q.UMTS, err = list("umts")
			}
		}
		if err != nil {
			return nil, err
		}
		if _, err := m.unlockAll(api, str(c["rat"]), false, false); err != nil {
			return nil, err
		}
		return m.lockBands(q)
	case "unlock":
		rat := "5g"
		if v, ok := c["rat"]; ok {
			rat = str(v)
		}
		return m.unlockAll(api, rat, true, true)
	}
	return nil, bad("Tipo de preset desconhecido: %v", c["type"])
}
