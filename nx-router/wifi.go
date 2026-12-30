package main

import (
	"fmt"
	"log"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Wifi cobre os radios ra0 (2.4 GHz) e rai0 (5 GHz), inclusive 160 MHz so em RAM (modulo E0, com DFS).
type Wifi struct {
	m       *Modem
	api     DataModel
	st      *Store
	pending func() bool // aviso pos-reinicio em aberto: a guarda espera a escolha do usuario

	mu                sync.Mutex
	lastCheck, lastOn float64
	driver, base2     M
	count             int
	at                any
	reason            string
	e0FallbackReason  string
}

const (
	dat5G    = "/var/Wireless/RT2860AP/mt7915.dbdc.b1.dat"
	miscRO   = "/var/run/misc/misc_ro"
	lock160  = "/tmp/nx620v_160.lockdir"
	oid5Adt  = "DEV2_ADT_WIFI_COMMON"
	set160   = "/usr/sbin/iwpriv rai0 set HtBw=1 2>&1; /usr/sbin/iwpriv rai0 set VhtBw=2 2>&1; /usr/sbin/iwpriv rai0 set Channel=%d 2>&1"
	md5DatSh = "md5sum " + dat5G + " 2>/dev/null | awk '{print $1}'"
)

var valid160 = []int{36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128}

func NewWifi(m *Modem, api DataModel, st *Store) *Wifi {
	return &Wifi{m: m, api: api, st: st, driver: M{}, base2: M{}, pending: func() bool { return false }}
}

func (w *Wifi) now() float64 { return unixNow(w.m.now()) }

func center(ch int) (cen, cen80, ext int) {
	base, cen := 36, 50
	if ch >= 100 {
		base, cen = 100, 114
	}
	cen80 = base + 6
	if ch >= base+16 {
		cen80 = base + 22
	}
	ext = 1
	if (ch-base)/4%2 == 1 {
		ext = 3
	}
	return cen, cen80, ext
}

func fill(name string, kv ...any) string {
	r := []string{}
	for i := 0; i < len(kv); i += 2 {
		r = append(r, "@"+kv[i].(string)+"@", fmt.Sprint(kv[i+1]))
	}
	return strings.NewReplacer(r...).Replace(svcScripts[name])
}

// --- Leitores ---

var (
	reE2P    = regexp.MustCompile(`\[(0x[0-9a-fA-F]+)\]\s*:\s*(0x[0-9a-fA-F]+)`)
	reState  = regexp.MustCompile(`(?m)^STATE=([A-Z0-9_]+)`)
	reDetail = regexp.MustCompile(`(?m)^DETAIL=(.+)$`)
	reDCF    = regexp.MustCompile(`DCF=(\d)`)
	reWdevN  = regexp.MustCompile(`\bwdev\([1-9]\)`)
	reDevCh  = regexp.MustCompile(`\b(?:ch|channel)\s*:\s*(\d+)`)
	reDevCen = regexp.MustCompile(`\bcen_ch1?\s*:\s*(\d+)`)
	reDevVht = regexp.MustCompile(`\bvht_bw\s*:\s*\((\d+)`)
	reDevBw  = regexp.MustCompile(`\bbw\s*:\s*([0-9/A-Za-z+]+)`)
	reSurvey = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(.*?)\s+([0-9a-fA-F]{2}(?::[0-9a-fA-F]{2}){5})\s+(\S+)\s+(-?\d+)\s+(\S+)\s+(\S+)`)
	reCntPer = regexp.MustCompile(`=\s*(\d+).*?PER=([0-9.]+)%`)
	reIwBad  = regexp.MustCompile(`(?i)Invalid|not found|No such device|failed`)
	reIwErr  = regexp.MustCompile(`(?i)Invalid|not found|No such device|Error|failed`)
	reNotHex = regexp.MustCompile(`[^0-9a-fA-F]`)
	reDrop   = regexp.MustCompile(`Power Drop:\s*(-?\d+)\s*\[?d[bB]m\]?`)
	rePctOn  = regexp.MustCompile(`(?i)Percentage:\s*(Enable|Disable)`)
	reParam  = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	reValue  = regexp.MustCompile(`^[A-Za-z0-9_:.,/=+ -]{1,128}$`)
	reHexPSK = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

func parseBase2(raw string) M {
	has := func(s string) bool { return strings.Contains(raw, s) }
	blocks := func(prefix string) []int {
		b := []int{}
		for _, c := range []int{50, 114} {
			if has(fmt.Sprintf("%s_%d=1", prefix, c)) {
				b = append(b, c)
			}
		}
		return b
	}
	reg := map[string]string{}
	for _, g := range reE2P.FindAllStringSubmatch(raw, -1) {
		if k := strings.ToLower(g[1]); reg[k] == "" {
			reg[k] = "0x" + strings.ToUpper(g[2][2:])
		}
	}
	mounted, primed, blk, e0 := has("TMPFS=1"), has("PRIMED=1"), blocks("PRIMED"), blocks("E0")
	applying := has("LOCKED=1")
	detail := strings.TrimSpace(find(reDetail, raw))
	hasLegacyT4Flags := primed || len(blk) > 0
	legacyT4 := (hasLegacyT4Flags || strings.Contains(detail, "mode=T4")) && len(e0) == 0
	mode := "NONE"
	if len(e0) > 0 {
		mode = "E0"
	}
	return M{
		"active":   mounted && len(e0) > 0 && strings.HasSuffix(reg["0x0197"], "00") && !applying,
		"applying": applying, "state": strings.TrimSpace(find(reState, raw)), "detail": detail,
		"calibration_mode": mode, "tmpfs_mounted": mounted, "e0_primed": len(e0) > 0, "e0_primed_blocks": e0,
		"legacy_t4": legacyT4, "legacy_t4_flags": hasLegacyT4Flags,
		"e2p_52": reg["0x0052"], "e2p_190": reg["0x0190"], "e2p_197": reg["0x0197"], "disable_calfree": find(reDCF, raw) == "1",
	}
}

func emptyDriver() M {
	return M{"bw": nil, "bw_raw": nil, "channel": nil, "cen_ch": nil, "vht_bw": nil, "is_160mhz": false}
}

// parseDevinfo le a largura real no ultimo bloco wdev(0).
func parseDevinfo(raw string) M {
	l, start, d := lines(raw), -1, emptyDriver()
	for i, ln := range l {
		if strings.Contains(ln, "wdev(0)") || (strings.Contains(ln, "5GHz band") && !strings.Contains(ln, "wdev(")) {
			start = i
		}
	}
	if start < 0 {
		return d
	}
	for _, ln := range l[start+1:] {
		if reWdevN.MatchString(ln) {
			break
		}
		if d["channel"] == nil {
			d["channel"] = num(reDevCh, ln)
		}
		if d["cen_ch"] == nil {
			d["cen_ch"] = num(reDevCen, ln)
		}
		if v := num(reDevVht, ln); v != nil {
			d["vht_bw"] = v
		}
		if bw := find(reDevBw, ln); bw != "" {
			d["bw_raw"] = bw
			for _, x := range []string{"160", "80", "40", "20"} {
				if strings.Contains(bw, x) {
					d["bw"] = x + "MHz"
					if x == "160" {
						d["is_160mhz"] = true
					}
					break
				}
			}
		}
	}
	return d
}

func parseIwStat(raw string) M {
	o := M{"raw": strings.TrimSpace(raw)}
	for _, k := range strings.Fields("temp_c tx_success tx_fail tx_per_pct rx_success rx_crc rx_per_pct channel_util_pct channel_util_raw phy_resets") {
		o[k] = nil
	}
	set := func(k string, v any) {
		if v != nil {
			o[k] = v
		}
	}
	for _, ln := range lines(raw) {
		per := func(a, b string) {
			if g := reCntPer.FindStringSubmatch(ln); g != nil {
				if f, err := strconv.ParseFloat(g[2], 64); err == nil {
					o[a], o[b] = atoi(g[1]), f
				}
			}
		}
		switch has := func(s string) bool { return strings.Contains(ln, s) }; {
		case has("CurrentTemperature"):
			set("temp_c", num(reEqNeg, ln))
		case has("Tx success"):
			set("tx_success", num(reEqPos, ln))
		case has("Tx fail count"):
			per("tx_fail", "tx_per_pct")
		case has("Rx success"):
			set("rx_success", num(reEqPos, ln))
		case has("Rx with CRC"):
			per("rx_crc", "rx_per_pct")
		case has("Channel Utilization"):
			if v := num(reEqPos, ln); v != nil { // escala QBSS: 0..255
				o["channel_util_raw"] = v
				o["channel_util_pct"] = int(math.RoundToEven(float64(min(255, v.(int))) * 100 / 255))
			}
		case has("Phy_Reset_Cnt"):
			set("phy_resets", num(reEqPos, ln))
		}
	}
	return o
}

func parseSurvey(raw string) []M {
	out := []M{}
	for _, ln := range lines(raw) {
		if g := reSurvey.FindStringSubmatch(ln); g != nil {
			out = append(out, M{"idx": atoi(g[1]), "channel": atoi(g[2]), "ssid": strings.TrimSpace(g[3]), "bssid": strings.ToLower(g[4]),
				"security": g[5], "signal": atoi(g[6]), "mode": g[7], "ext_ch": g[8]})
		}
	}
	return out
}

func syncRadios(radios, adt []M) {
	for _, r := range radios {
		var a M
		for _, x := range adt {
			if x["band"] != nil && x["band"] == r["operatingFrequencyBand"] {
				a = x
			}
		}
		if a == nil {
			for _, x := range adt {
				if x["stack"] != nil && x["stack"] == r["stack"] {
					a = x
				}
			}
		}
		if a == nil {
			continue
		}
		en := strings.TrimSpace(text(a["primaryEnable"]))
		if en == "" {
			en = strings.TrimSpace(text(r["enable"]))
		}
		setRadioUp(r, en == "1")
		for _, k := range [][2]string{
			{"transmitPower", "transmitPower"}, {"channel", "channel"}, {"autoChannelEnable", "autoChannel"}, {"operatingChannelBandwidth", "bandwidth"},
			{"beaconPeriod", "beaconInterval"}, {"DTIMPeriod", "DTIMPeriod"}, {"RTSThreshold", "RTSThreshold"}, {"ATFEnable", "primaryATFEnable"},
		} {
			if v, ok := a[k[1]]; ok {
				r[k[0]] = v
			} else {
				r[k[0]] = r[k[0]]
			}
		}
	}
}

func stackOf(iface string) string {
	if iface == "rai0" {
		return stack2
	}
	return stack1
}

// radioFromFiles descreve o radio pelos arquivos do driver, quando a API da TP-Link nao responde.
func radioFromFiles(iface, dat, iwcfg string, up bool) M {
	kv := keyValues(dat)
	f := func(k string) string { return firstOf(kv[k]) }
	ch := f("Channel")
	if c := find(reChan, iwcfg); c != "" && c != "0" {
		ch = c
	}
	five := iface == "rai0"
	bw := map[string]string{"1": "40MHz", "0": "20MHz"}[f("HT_BW")]
	freq, std := "2.4GHz", "b,g,n,ax"
	if five {
		freq, std = "5GHz", "a,n,ac,ax"
		if v := map[string]string{"2": "160MHz", "1": "80MHz"}[f("VHT_BW")]; v != "" {
			bw = v
		}
	}
	auto := f("AutoChannelSelect")
	r := M{
		"stack": stackOf(iface), "name": iface, "operatingFrequencyBand": freq, "kernel_up": up, "autoChannelEnable": bit(auto != "0" && kv["AutoChannelSelect"] != ""),
		"channel": or(ch, "--"), "operatingChannelBandwidth": or(bw, "--"), "currentOperatingChannelBandwidth": or(bw, "--"),
		"transmitPower": f("TxPower"), "operatingStandards": std, "regulatoryDomain": kv["CountryCode"], "beaconPeriod": f("BeaconPeriod"),
		"DTIMPeriod": f("DtimPeriod"), "RTSThreshold": f("RTSThreshold"), "IEEE80211hEnabled": bit(f("IEEE80211H") == "1"),
		"ATFEnable": f("AirtimeFairness"), "source": "ssh_fallback",
	}
	setRadioUp(r, up)
	return r
}

// --- Guarda de 160 MHz ---

func (w *Wifi) guardOn() bool { return w.st.S("wifi_160_enforce") == "1" }

func (w *Wifi) guardChannel() int {
	if c := atoi(w.st.S("wifi_160_channel")); slices.Contains(valid160, c) {
		return c
	}
	return 36
}

func (w *Wifi) guard() M {
	cool := 0
	if w.lastOn > 0 {
		cool = max(0, int(210-(w.now()-w.lastOn)))
	}
	return M{
		"enabled": w.guardOn(), "channel": w.guardChannel(), "driver_5g": clone(w.driver), "base2": clone(w.base2),
		"reapplied_count": w.count, "last_reapplied_at": w.at, "last_reapply_reason": w.reason, "cooldown_remaining": cool,
	}
}

func (w *Wifi) Guard() M {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.guard()
}

func (w *Wifi) setGuard(on bool, ch *int) error {
	kv := map[string]string{"wifi_160_enforce": bit(on)}
	if on {
		kv["boot_wifi_160_skipped"] = ""
	}
	if ch != nil {
		if !slices.Contains(valid160, *ch) {
			return bad("Canal 160 MHz inválido: %d. Use um canal entre 36–64 ou 100–128.", *ch)
		}
		kv["wifi_160_channel"] = strconv.Itoa(*ch)
	}
	return w.st.Set(kv)
}

func (w *Wifi) SetGuard(on bool, ch *int) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.setGuard(on, ch); err != nil {
		return nil, err
	}
	return w.guard(), nil
}

func (w *Wifi) readBase2() (M, error) {
	raw, err := w.m.run(svcScripts["base2"], 10)
	if err != nil {
		return nil, err
	}
	w.base2 = parseBase2(raw)
	if w.e0FallbackReason != "" && str(w.base2["calibration_mode"]) != "E0" {
		w.base2["e0_fallback_reason"] = w.e0FallbackReason
	}
	return w.base2, nil
}

func afterMark(raw, mark string) string {
	if i := strings.LastIndex(raw, mark); i >= 0 {
		return raw[i+len(mark):]
	}
	return raw
}

func (w *Wifi) readDriver() (M, error) {
	h := randHex()
	raw, err := w.m.run(fill("driver5g", "MARK", h), 10)
	if err != nil {
		return nil, err
	}
	w.driver = parseDevinfo(afterMark(raw, "NXDEV_"+h))
	return w.driver, nil
}

// launch grava um script no roteador e o dispara solto: ele sobrevive a queda do Wi-Fi.
func (w *Wifi) launch(script, path, logf, tag, ok string) (string, error) {
	eof := tag + "_" + randHex()
	out, err := w.m.run("cat << '"+eof+"' > "+path+"\n"+script+"\n"+eof+"\nchmod +x "+path+"\n(/bin/sh "+path+" </dev/null >"+logf+" 2>&1 &)\nsleep 1\necho "+ok, 15)
	return strings.TrimSpace(out), err
}

func (w *Wifi) datMD5() (string, error) {
	raw, err := w.m.run(md5DatSh, 8)
	return reNotHex.ReplaceAllString(raw, ""), err
}

func (w *Wifi) quick160(ch int) (string, error) {
	out, err := w.m.run(fmt.Sprintf(set160, ch), 12)
	if out = strings.TrimSpace(out); err == nil && reIwBad.MatchString(out) {
		err = fmt.Errorf("iwpriv rejeitou configuração 160 MHz: %s", out)
	}
	return out, err
}

func (w *Wifi) apply160(ch int, guard bool, reason string, calibrate, force, wait bool) (M, error) {
	if !slices.Contains(valid160, ch) {
		return nil, bad("Canal %d não suporta bloco contíguo de 160 MHz (válidos: 36..64 ou 100..128).", ch)
	}
	cen, cen80, ext := center(ch)
	out, sent, primed := "", false, false
	var cur M
	var err error
	if calibrate {
		if cur, err = w.readBase2(); err != nil {
			return nil, err
		}
		e0Blk, _ := cur["e0_primed_blocks"].([]int)
		done := slices.Contains(e0Blk, cen)
		if force || wait || !boolean(cur["active"]) || !done {
			primed = force || !done
			md5 := ""
			if wait {
				if md5, err = w.datMD5(); err != nil {
					return nil, err
				}
			}
			e0Params := w.prepareE0Artifacts()
			if e0Params == "" {
				return nil, bad("Calibração 160 MHz E0 indisponível neste firmware: %s", or(w.e0FallbackReason, "guarda E0 não aprovada"))
			}
			s := fill("apply160", "CH", ch, "CEN80", cen80, "CEN", cen, "EXT", ext, "FORCE", bit(force), "WAIT", bit(wait), "MD5", md5)
			s = strings.Replace(s, "E0_READY=0\nE0_PARAMS=\"\"", "E0_READY=1\nE0_PARAMS=\""+e0Params+"\"", 1)
			if out, err = w.launch(s, "/tmp/nx620v_apply_160.sh", "/tmp/nx620v_160.log", "NX160_EOF", "DISPATCH_160_OK"); err != nil {
				return nil, err
			}
			if !strings.Contains(out, "DISPATCH_160_OK") {
				return nil, fmt.Errorf("Falha ao disparar script de calibração 160 MHz E0 no roteador: %s", out)
			}
			out = "DISPATCHED_E0"
			sent = true
			state := "APPLYING_E0"
			if wait {
				state = "WAITING_TR181"
			}
			w.base2 = clone(cur)
			w.base2["applying"], w.base2["calibration_mode"], w.base2["state"] = true, "E0", state
		}
	}
	if !sent {
		if out, err = w.quick160(ch); err != nil {
			return nil, err
		}
	}
	if guard {
		if err := w.setGuard(true, &ch); err != nil {
			return nil, err
		}
	}
	w.lastOn = w.now()
	w.lastCheck = w.lastOn
	if sent { // o script ainda esta rodando (CAC de ~65 s): nao inventa estado concluido
		w.driver = clone(w.driver)
		w.driver["target_channel"], w.driver["target_cen_ch"] = ch, cen
	} else if _, err := w.readDriver(); err != nil {
		return nil, err
	}
	if reason != "manual" {
		w.count++
		w.at, w.reason = w.lastOn, reason
	}
	return M{
		"ok": true, "dispatched": sent, "channel": ch, "cen_ch": cen, "driver_5g": clone(w.driver), "base2": clone(w.base2),
		"ran_e0_unlock": primed, "guard": w.guard(), "output": or(out, "OK"),
	}, nil
}

func (w *Wifi) Apply160(ch int, guard bool, reason string, calibrate, force bool) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.apply160(ch, guard, reason, calibrate, force, false)
}

func (w *Wifi) restore(reload, wait bool) (M, error) {
	cur, err := w.readBase2()
	mounted := err == nil && boolean(cur["tmpfs_mounted"])
	need := err != nil || mounted || boolean(cur["disable_calfree"]) || strings.HasSuffix(str(cur["e2p_197"]), "00") || boolean(cur["applying"])
	if !reload {
		out, err := w.m.run(svcScripts["eepromCleanup"], 12)
		if err != nil {
			return nil, err
		}
		st, err := w.readBase2()
		if err != nil {
			return nil, err
		}
		return M{"ok": !boolean(st["tmpfs_mounted"]), "was_mounted": mounted, "reloaded": false, "base2": st, "output": strings.TrimSpace(out)}, nil
	}
	if !need {
		return M{"ok": true, "was_mounted": false, "reloaded": false, "base2": clone(w.base2), "output": "OK"}, nil
	}
	md5 := ""
	if wait {
		md5, _ = w.datMD5()
	}
	out, err := w.launch(fill("revert160", "WAIT", bit(wait), "MD5", md5), "/tmp/nx620v_revert_160.sh", "/tmp/nx620v_revert_160.log", "NXREV_EOF", "DISPATCH_REVERT_OK")
	if err != nil {
		return nil, err
	}
	w.base2 = M{"active": false, "applying": false, "state": "REVERTING", "detail": "", "calibration_mode": "NONE", "tmpfs_mounted": false, "e0_primed": false,
		"e2p_52": "", "e2p_190": "", "e2p_197": "", "disable_calfree": false}
	return M{"ok": strings.Contains(out, "DISPATCH_REVERT_OK"), "was_mounted": mounted, "reloaded": true, "dispatched": true,
		"base2": clone(w.base2), "output": out}, nil
}

func (w *Wifi) Restore() (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.restore(true, false)
}

// MigrateFromT4 detecta qualquer estado legado T4 ao iniciar o servico:
// remove flags T4 obsoletas e migra para E0 (se 160 MHz estiver ativo e E0 aprovado)
// ou reverte integralmente para 80 MHz de fabrica.
func (w *Wifi) MigrateFromT4() {
	w.mu.Lock()
	defer w.mu.Unlock()
	cur, err := w.readBase2()
	if err != nil || boolean(cur["applying"]) {
		return
	}
	// Remove flags T4 antigas mesmo quando E0 ja esta ativo (residuo de versoes <= 2.0.8)
	if boolean(cur["legacy_t4_flags"]) {
		_, _ = w.m.run("rm -f /tmp/nx620v_160_t4_primed /tmp/nx620v_160_t4_primed_cen50 /tmp/nx620v_160_t4_primed_cen114", 6)
	}
	if !boolean(cur["legacy_t4"]) {
		return
	}
	log.Print("wifi: patch T4 legado detectado — alinhando unidade para E0 / 80 MHz limpo")
	if w.guardOn() && !w.pending() {
		if _, err := w.apply160(w.guardChannel(), true, "migrate_t4_to_e0", true, true, false); err == nil {
			log.Printf("wifi: unidade migrada de T4 para E0 no canal %d", w.guardChannel())
			return
		} else {
			log.Printf("wifi: E0 indisponivel na migracao T4 (%v) — revertendo para 80 MHz de fabrica", err)
			_ = w.setGuard(false, nil)
		}
	}
	if _, err := w.restore(true, false); err != nil {
		log.Printf("wifi: falha ao reverter T4 legado: %v", err)
	}
}

// Check religa os 160 MHz se o radio cair para 80 MHz dentro do mesmo boot.
func (w *Wifi) Check() M {
	if !w.guardOn() || w.pending() {
		return w.Guard()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	if (w.lastOn > 0 && now-w.lastOn < 210) || now-w.lastCheck < 120 {
		return w.guard()
	}
	w.lastCheck = now
	if err := w.enforce(w.guardChannel()); err != nil {
		log.Print("guarda 160 MHz: ", err)
	}
	return w.guard()
}

func (w *Wifi) enforce(ch int) error {
	if boolean(w.base2["active"]) && boolean(w.driver["is_160mhz"]) && w.driver["channel"] == ch {
		cen, _, _ := center(ch) // ja confirmado: checagem passiva, sem iwpriv
		raw, err := w.m.run(fmt.Sprintf(`mount | grep -q "tmpfs on %s" && echo "T=1" || echo "T=0"; `+
			`[ -f /tmp/nx620v_160_e0_primed_cen%d ] && echo "P=1" || echo "P=0"; `+
			`grep -q "^HT_MpduDensity=0" %s 2>/dev/null && echo "M=1" || echo "M=0"; `+
			`grep -q "^VHT_BW=2" %s 2>/dev/null && echo "B=1" || echo "B=0"; `+
			`if [ -d %s ] && kill -0 "$(cat %s/pid 2>/dev/null)" 2>/dev/null; then echo "L=1"; else echo "L=0"; fi`,
			miscRO, cen, dat5G, dat5G, lock160, lock160), 8)
		if err != nil {
			return err
		}
		has := func(s string) bool { return strings.Contains(raw, s) }
		if has("L=1") || (has("T=1") && has("P=1") && has("M=1") && has("B=1")) {
			return nil
		}
	}
	b, err := w.readBase2()
	if err != nil || boolean(b["applying"]) {
		return err
	}
	if boolean(b["legacy_t4"]) {
		_, _ = w.m.run("rm -f /tmp/nx620v_160_t4_primed /tmp/nx620v_160_t4_primed_cen50 /tmp/nx620v_160_t4_primed_cen114", 6)
		if _, err := w.apply160(ch, true, "migrate_t4_to_e0", true, true, false); err != nil {
			_ = w.setGuard(false, nil)
			_, _ = w.restore(true, false)
			return err
		}
		return nil
	}
	d, err := w.readDriver()
	if err != nil {
		return err
	}
	reason := ""
	if d["bw_raw"] != nil && !boolean(d["is_160mhz"]) {
		reason = "bw_drift:" + str(d["bw_raw"])
	} else if !boolean(b["active"]) {
		reason = "calibration_missing"
	}
	if reason != "" {
		_, err = w.apply160(ch, true, reason, true, false, false)
	}
	return err
}

// --- Estado, nome e radio ---

func authMode(raw string) string {
	a := strings.ToUpper(firstOf(raw))
	h := func(s string) bool { return strings.Contains(a, s) }
	switch {
	case a == "OPEN":
		return "None"
	case h("WPA3") && h("WPA2"):
		return "WPA2-WPA3-Personal"
	case h("WPA3"):
		return "WPA3-Personal"
	case h("WPA2") && h("WPA1"):
		return "WPA-WPA2-Personal"
	case h("WPA2"):
		return "WPA2-Personal"
	}
	return ""
}

func (w *Wifi) State() (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	errs, got := M{}, map[string][]M{}
	w.api.Session(func(dm dmFunc) {
		for _, q := range [][2]string{{"radios", "DEV2_WIFI_RADIO"}, {"adt", oid5Adt}, {"ssids", "DEV2_WIFI_SSID"}, {"clients", "DEV2_WIFI_ASSOC_DEV"}} {
			got[q[0]] = []M{}
			if r, err := dm(q[1], "gl", Fields{{"stack", stack0}}); err != nil {
				errs[q[0]] = err.Error()
			} else {
				got[q[0]] = dataList(r)
			}
		}
	})
	h := randHex()
	raw, err := w.m.run(fill("wifiState", "MARK", h), 15)
	if err != nil {
		return nil, err
	}
	sec := sections(raw, "W")
	ports := M{}
	for _, ln := range lines(sec("PORTS")) {
		if p := strings.Split(ln, ":"); len(p) >= 3 {
			fl := ""
			if len(p) > 3 {
				fl = strings.TrimSpace(p[3])
			}
			ports[strings.TrimSpace(p[0])] = M{"state": strings.TrimSpace(p[1]), "carrier": strings.TrimSpace(p[2]), "flags": fl, "up": netPortUp(p[1], p[2], fl)}
		}
	}
	up := func(n string) (on, known bool) {
		p, ok := ports[n].(M)
		return ok && boolean(p["up"]), ok
	}
	w.base2 = parseBase2(sec("BASE2"))
	busy := func(n string) bool { return n == "rai0" && boolean(w.base2["applying"]) }
	w.driver = emptyDriver()
	if on, known := up("rai0"); on || !known {
		w.driver = parseDevinfo(afterMark(sec("DEV5"), "NXDEV_"+h))
	}
	dat := map[string]string{"ra0": sec("DAT0"), "rai0": sec("DAT1")}
	radios, adt, ssids := got["radios"], got["adt"], got["ssids"]
	if len(radios) > 0 {
		syncRadios(radios, adt)
		for _, r := range radios {
			n := str(r["name"])
			for _, s := range ssids {
				if len(adt) == 0 && n != "" && s["name"] == n {
					setRadioUp(r, strings.TrimSpace(text(s["enable"])) == "1" && strings.ToLower(strings.TrimSpace(text(s["status"]))) != "down")
				}
			}
			if on, known := up(n); known {
				if r["kernel_up"] = on; !on && !busy(n) {
					setRadioUp(r, false)
				}
			}
		}
	} else {
		for n, iw := range map[string]string{"ra0": sec("IWCFG0"), "rai0": sec("IWCFG1")} {
			on, _ := up(n)
			radios = append(radios, radioFromFiles(n, dat[n], iw, on))
		}
		slices.SortFunc(radios, func(a, b M) int { return strings.Compare(str(a["name"]), str(b["name"])) })
	}
	nets := M{}
	for n, band := range map[string]string{"ra0": "2.4GHz", "rai0": "5GHz"} {
		on, known := up(n)
		var a M
		for _, x := range adt {
			if x["band"] == band {
				a = x
			}
		}
		get := func(k, def string) any {
			if v, ok := a[k]; ok {
				return v
			}
			return def
		}
		net := M{"iface": n, "password": ""}
		if a != nil { // a senha nunca vai para a pagina
			net["stack"], net["ssid"] = a["stack"], get("primarySSID", "")
			net["enable"] = bit(strings.TrimSpace(text(a["primaryEnable"])) == "1" && (on || !known || busy(n)))
			net["hidden"], net["isolation"] = a["primarySSIDAdvertise"] == "0", a["primaryIsolationEnable"] == "1"
			net["mode_enabled"], net["encryption"] = get("primaryModeEnabled", "WPA2-WPA3-Personal"), get("primaryWPAWPA2EncryptionMode", "AES")
			net["has_password"] = truthy(a["primaryPSK"])
		} else {
			kv := keyValues(dat[n])
			net["stack"], net["ssid"], net["enable"] = stackOf(n), kv["SSID1"], bit(on)
			net["hidden"], net["isolation"] = firstOf(kv["HideSSID"]) == "1", firstOf(kv["NoForwarding"]) == "1"
			net["mode_enabled"], net["encryption"], net["has_password"] = authMode(kv["AuthMode"]), firstOf(kv["EncrypType"]), kv["HAS_PSK1"] == "1"
		}
		nets[n] = net
	}
	shown := []M{}
	ssidBand := map[string]string{}
	for _, s := range ssids {
		idx := strings.TrimSpace(text(s["__index"]))
		if idx == "" {
			if p, _, ok := strings.Cut(str(s["stack"]), ","); ok {
				idx = strings.TrimSpace(p)
			}
		}
		if idx != "" {
			nm := strings.ToLower(str(s["name"]))
			ll := str(s["lowerLayers"])
			if strings.HasPrefix(nm, "rai") || strings.Contains(ll, "Radio.2") {
				ssidBand[idx] = "5 GHz"
			} else if strings.HasPrefix(nm, "ra") || strings.Contains(ll, "Radio.1") {
				ssidBand[idx] = "2.4 GHz"
			}
		}
		if s["enable"] == "1" || truthy(s["SSID"]) {
			shown = append(shown, s)
		}
	}
	arpIP := map[string]string{}
	if rawArp, err := os.ReadFile("/proc/net/arp"); err == nil {
		for _, ln := range lines(string(rawArp)) {
			f := strings.Fields(ln)
			if len(f) >= 4 && strings.Contains(f[3], ":") && f[3] != "00:00:00:00:00:00" {
				arpIP[strings.ToLower(f[3])] = f[0]
			}
		}
	}
	clients := got["clients"]
	for _, c := range clients {
		mac := strings.ToLower(strings.TrimSpace(str(c["MACAddress"])))
		if str(c["IPAddress"]) == "" && mac != "" {
			if ip := arpIP[mac]; ip != "" {
				c["IPAddress"] = ip
			}
		}
		if str(c["X_TP_Band"]) == "" {
			if p, _, ok := strings.Cut(str(c["stack"]), ","); ok {
				if band := ssidBand[strings.TrimSpace(p)]; band != "" {
					c["X_TP_Band"] = band
				}
			}
		}
	}
	return M{
		"radios": radios, "ssids": shown, "primary_networks": nets, "clients": clients,
		"stats": M{"ra0": parseIwStat(sec("RA0")), "rai0": parseIwStat(sec("RAI0"))}, "driver_5g": w.driver, "base2": w.base2, "guard_160": w.guard(),
		"mac_tables": M{"ra0": sec("MAC0"), "rai0": sec("MAC1")}, "kernel_ports": ports, "tr181_ok": len(errs) == 0, "errors": errs,
	}, nil
}

func checkIface(i string) error {
	if i != "ra0" && i != "rai0" {
		return bad("Interface Wi-Fi inválida: %s", i)
	}
	return nil
}

func (w *Wifi) cancel160() { _, _ = w.m.run("touch /tmp/nx620v_160.cancel", 6) }

type ssidReq struct {
	Iface  string  `json:"iface"`
	SSID   *string `json:"ssid"`
	Pass   *string `json:"password"`
	Mode   *string `json:"mode_enabled"`
	Hidden *bool   `json:"hidden"`
	Isol   *bool   `json:"isolation"`
}

func (w *Wifi) SetSSID(q ssidReq) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := checkIface(q.Iface); err != nil {
		return nil, err
	}
	open := q.Mode != nil && *q.Mode == "None"
	if q.Mode != nil && !slices.Contains([]string{"None", "WPA2-Personal", "WPA-WPA2-Personal", "WPA2-WPA3-Personal", "WPA3-Personal"}, *q.Mode) {
		return nil, bad("Modo de segurança inválido: %s", *q.Mode)
	}
	f := Fields{{"stack", stackOf(q.Iface)}}
	add := func(k string, v string) { f = append(f, Field{k, v}) }
	if q.SSID != nil {
		s := strings.TrimSpace(*q.SSID)
		if len(s) < 1 || len(s) > 32 {
			return nil, bad("SSID deve ter entre 1 e 32 bytes (UTF-8).")
		}
		add("primarySSID", s)
	}
	pass := q.Pass != nil && *q.Pass != "" && !open
	if pass {
		if n := len(*q.Pass); !reHexPSK.MatchString(*q.Pass) && (n < 8 || n > 63) {
			return nil, bad("Senha Wi-Fi deve ter entre 8 e 63 bytes UTF-8 (ou 64 dígitos hex PSK).")
		}
	} else if q.Mode != nil && !open {
		if r, err := w.api.DM(oid5Adt, "go", Fields{{"stack", stackOf(q.Iface)}}); err == nil && !truthy(dataMap(r)["primaryPSK"]) {
			return nil, bad("Informe uma senha Wi-Fi (8–63 bytes) ao ativar criptografia WPA2/WPA3.")
		}
	}
	if q.Hidden != nil {
		add("primarySSIDAdvertise", bit(!*q.Hidden))
	}
	if q.Isol != nil {
		add("primaryIsolationEnable", bit(*q.Isol))
	}
	if q.Mode != nil {
		if add("primaryModeEnabled", *q.Mode); !open {
			add("primaryWPAWPA2EncryptionMode", "AES")
		}
	}
	if pass {
		add("primaryPSK", *q.Pass)
	}
	// Com a guarda ligada, o script de 160 MHz e agendado antes: a mudanca derruba o radio.
	sched := false
	if q.Iface == "rai0" && w.guardOn() {
		_, err := w.apply160(w.guardChannel(), true, "ssid_update", true, false, true)
		if sched = err == nil; err != nil {
			log.Print("160 MHz antes de mudar o SSID: ", err)
		}
	}
	r, err := w.api.DM(oid5Adt, "so", f)
	if err != nil {
		return nil, err
	}
	if sched {
		if r["reapplied_160mhz"] = dmOK(r); !dmOK(r) {
			w.cancel160()
		}
	}
	return r, nil
}

var stdMap = map[string]string{
	"b,g,n,ax": "bgnax", "b,g,n": "bgn", "g,n": "gn", "b,g": "bg", "a,n,ac,ax": "anacax", "a,n,ac": "anac", "a,n": "an", "n,ac": "nac",
}

func (w *Wifi) SetRadio(stack string, up M) (M, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if stack != stack1 && stack != stack2 {
		return nil, bad("Rádio inválido.")
	}
	val := func(k string) (string, bool) {
		v, ok := up[k]
		if b, isB := v.(bool); isB {
			return bit(b), true
		}
		return text(v), ok && v != nil
	}
	bw, _ := val("operatingChannelBandwidth")
	_, bwKey := up["operatingChannelBandwidth"]
	want := strings.EqualFold(bw, "160MHZ")
	five := stack == stack2
	if r, err := w.api.DM(oid5Adt, "go", Fields{{"stack", stack}}); err == nil {
		if b := dataMap(r)["band"]; truthy(b) {
			five = b == "5GHz"
		}
	}
	f := Fields{{"stack", stack}}
	known := 0
	for _, k := range [][2]string{
		{"enable", "primaryEnable"}, {"autoChannelEnable", "autoChannel"}, {"channel", "channel"}, {"operatingChannelBandwidth", "bandwidth"},
		{"transmitPower", "transmitPower"}, {"operatingStandards", "standard"}, {"regulatoryDomain", "regulatoryDomain"}, {"beaconPeriod", "beaconInterval"},
		{"DTIMPeriod", "DTIMPeriod"}, {"RTSThreshold", "RTSThreshold"}, {"ATFEnable", "primaryATFEnable"},
	} {
		v, ok := val(k[0])
		if !ok {
			continue
		}
		known++
		if k[0] == "operatingChannelBandwidth" && want {
			v = "80MHz"
		} else if k[0] == "operatingStandards" {
			v = or(stdMap[v], v)
		}
		f.Set(k[1], v)
	}
	dfs, hasDFS := val("IEEE80211hEnabled")
	if known == 0 && !hasDFS {
		return nil, bad("Nenhum ajuste de rádio válido informado.")
	}
	if v, ok := val("enable"); ok && v == "0" { // o band steering impediria o desligamento
		_, _ = w.api.DM("DEV2_WIFI_BANDSTEERING", "so", Fields{{"stack", stack0}, {"enable", "0"}})
		r, err := w.api.DM(oid5Adt, "so", Fields{{"stack", stack}, {"primaryEnable", "0"}})
		if err == nil && five && dmOK(r) {
			err = w.setGuard(false, nil)
			w.driver = emptyDriver()
			if _, e := w.restore(false, false); e != nil {
				log.Print("restauração da EEPROM: ", e)
			}
			r["guard_160"] = w.guard()
		}
		return r, err
	}
	if want && five {
		return w.radio160(stack, &f)
	}
	reverted := false
	if five && bwKey {
		if err := w.setGuard(false, nil); err != nil {
			return nil, err
		}
		if r, err := w.restore(true, true); err != nil {
			log.Print("restauração da EEPROM: ", err)
		} else {
			reverted = boolean(r["was_mounted"])
		}
	}
	r, err := w.api.DM(oid5Adt, "so", f)
	if err != nil {
		return nil, err
	}
	if five && bwKey {
		r["restored_stock_eeprom"], r["guard_160"] = reverted, w.guard()
	}
	if dmOK(r) && five && hasDFS {
		if _, err := w.api.DM("DEV2_WIFI_RADIO", "so", Fields{{"stack", stack}, {"IEEE80211hEnabled", dfs}}); err != nil {
			r["dfs_warning"] = err.Error()
		}
	}
	return r, nil
}

// radio160: o firmware so aceita 80 MHz na configuracao; o script, ja disparado, sobe para 160 depois dela.
func (w *Wifi) radio160(stack string, f *Fields) (M, error) {
	ch, err := strconv.Atoi(strings.TrimSpace(text(f.M()["channel"])))
	if err != nil || ch == 0 {
		ch = 36
	}
	if !slices.Contains(valid160, ch) {
		return nil, bad("Canal %d não suporta 160 MHz contíguo. Escolha um canal entre 36–64 ou 100–128.", ch)
	}
	cen, _, _ := center(ch)
	f.Set("channel", strconv.Itoa(ch))
	f.Set("autoChannel", "0")
	b, err := w.apply160(ch, true, "manual", true, false, true)
	if err != nil {
		return nil, err
	}
	r, err := w.api.DM(oid5Adt, "so", *f)
	if err != nil { // o Wi-Fi pode cair no meio da resposta; o script ja esta rodando
		r = M{"success": true, "errorcode": 0, "tr181_note": fmt.Sprintf("TR-181 enviado (conexão reiniciada pelo rádio: %v)", err)}
	} else if !dmOK(r) {
		w.cancel160()
		return r, w.setGuard(false, nil)
	} else if _, err := w.api.DM("DEV2_WIFI_RADIO", "so", Fields{{"stack", stack}, {"IEEE80211hEnabled", "1"}}); err != nil {
		r["dfs_warning"] = err.Error()
	}
	r["bypass_160mhz"], r["dispatched"], r["channel_160"], r["cen_ch_160"] = true, true, ch, cen
	r["base2"], r["ran_e0_unlock"], r["guard_160"] = b["base2"], b["ran_e0_unlock"], w.guard()
	return r, nil
}

func (w *Wifi) TxPower(iface string, pct int) (M, error) {
	if err := checkIface(iface); err != nil {
		return nil, err
	}
	pct = max(1, min(100, pct))
	raw, err := w.m.run("cat /sys/class/net/"+iface+"/operstate /sys/class/net/"+iface+"/flags 2>/dev/null || true", 6)
	if err != nil {
		return nil, err
	}
	st := append(strings.Fields(raw), "", "")
	if !netPortUp(st[0], "1", st[1]) {
		return nil, bad("Interface %s está desligada (DOWN). Ligue o rádio antes de ajustar o Live TxP.", iface)
	}
	mark := fmt.Sprintf("NX_TXP_%d", w.m.now().UnixMilli())
	iw := "/usr/sbin/iwpriv " + iface + " set "
	raw, err = w.m.run(fmt.Sprintf(`%[1]sPercentageCtrl=1 2>&1; %[1]sPowerDropCtrl=%[2]d 2>&1; %[1]sTxPower=%[2]d 2>&1; echo "%[3]s" > /dev/kmsg 2>/dev/null || true; %[1]sTxPowerInfo=0 2>&1; sleep 1; dmesg | tail -n 180 | awk "/%[3]s/{f=1;next} f"`,
		iw, pct, mark), 12)
	if err != nil {
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	no := reIwErr.MatchString(raw)
	if !no {
		v := ""
		if pct < 100 {
			v = strconv.Itoa(pct)
		}
		if err := w.st.Set(map[string]string{"boot_wifi_txp_" + iface: v}); err != nil {
			return nil, err
		}
	}
	drop := num(reDrop, raw)
	var on any
	if v := find(rePctOn, raw); v != "" {
		on = strings.EqualFold(v, "enable")
	}
	out := fmt.Sprintf("%s Live TxP → %d%%", iface, pct)
	if drop != nil {
		out += fmt.Sprintf(" (Power Drop: %d dB)", drop)
	}
	if no {
		out = raw
	}
	return M{"ok": !no, "iface": iface, "percent": pct, "power_drop_dbm": drop, "percentage_enabled": on,
		"cmd": fmt.Sprintf("%sPercentageCtrl=1; PowerDropCtrl=%d; TxPower=%d", iw, pct, pct), "output": out}, nil
}

func (w *Wifi) Iwpriv(iface, param, value string) (M, error) {
	if err := checkIface(iface); err != nil {
		return nil, err
	}
	p, v := strings.TrimSpace(param), strings.TrimSpace(value)
	if strings.EqualFold(p, "txpower") {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, bad("Valor TxPower inválido: '%s' (esperado 1-100).", value)
		}
		return w.TxPower(iface, n)
	}
	if !reParam.MatchString(p) {
		return nil, bad("Parâmetro iwpriv inválido: '%s'", param)
	}
	if !reValue.MatchString(v) {
		return nil, bad("Valor iwpriv vazio ou com caracteres inválidos: '%s'", value)
	}
	cmd := "/usr/sbin/iwpriv " + iface + " set "
	out, err := w.m.run(cmd+shArg(p+"="+v)+" 2>&1", 10)
	out = strings.TrimSpace(out)
	return M{"ok": !reIwErr.MatchString(out), "cmd": cmd + p + "=" + v, "output": or(out, "OK")}, err
}

func (w *Wifi) Survey(iface string) (M, error) {
	if err := checkIface(iface); err != nil {
		return nil, err
	}
	dwell := 2
	if iface == "rai0" {
		dwell = 3
	}
	raw, err := w.m.run(fmt.Sprintf("/usr/sbin/iwpriv %[1]s set SiteSurvey=1 2>&1; sleep %[2]d; /usr/sbin/iwpriv %[1]s get_site_survey 2>&1", iface, dwell), 18)
	if err != nil {
		return nil, err
	}
	nets, cnt := parseSurvey(raw), map[string]int{}
	for _, n := range nets {
		cnt[fmt.Sprint(n["channel"])]++
	}
	return M{"iface": iface, "count": len(nets), "networks": nets, "channel_counts": cnt, "raw": raw}, nil
}

func maskSSID(s string) string {
	if s = strings.TrimSpace(s); utf8.RuneCountInString(s) <= 2 {
		return "***"
	}
	r := []rune(s)
	return fmt.Sprintf("%s***(%d)", string(r[:2]), len(r))
}
