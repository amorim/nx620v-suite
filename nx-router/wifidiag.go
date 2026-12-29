package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Relatorio de Wi-Fi para analise, sempre sem senhas. O teste de carga por speedtest fica no painel do PC.

type diagReq struct {
	Secs      int    `json:"load_secs"`
	Survey    *bool  `json:"include_survey"`
	HideSSID  bool   `json:"redact_ssid"`
	HideMAC   bool   `json:"redact_mac"`
	URL       string `json:"load_url"`
	Note      string `json:"client_note"`
	Speedtest bool   `json:"use_lan_speedtest"`
}

var (
	reSecret  = regexp.MustCompile(`(?i)(psk|pass|key\d*str|secret|pin|token|radius|pmk|wep|defaultkey)`)
	reSSIDKey = regexp.MustCompile(`(?i)^SSID\d*$`)
	reMAC     = regexp.MustCompile(`\b([0-9a-fA-F]{2}:[0-9a-fA-F]{2}:[0-9a-fA-F]{2}):[0-9a-fA-F]{2}:[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\b`)
	reSta     = regexp.MustCompile(`([0-9a-fA-F]{2}(?::[0-9a-fA-F]{2}){5})\s+\S+\s+(\d+)\s+(\d+)\s+\d+\s+\d+\s+\d+\s+\d+\s+(-?\d+/-?\d+(?:/-?\d+)*)\s+(\S+)\s+(\d+M/\d+M)\s*(\S+)\s+(\S+)\s+\S+\s+\d+\s+(\d+/\d+)`)
	reAmsdu   = regexp.MustCompile(`AMSDU pack count of (\d+) MSDU in TXD:\s*(0x[0-9a-fA-F]+)\s*\((\d+)%\)`)
	reMpduPer = regexp.MustCompile(`AMPDU MPDU PER\s*=\s*([0-9.]+)%`)
	reRates   = regexp.MustCompile(`Rate[1-4]\([^)]+\):[^\r\n]+`)
	reHwReg   = regexp.MustCompile(`mac:\[0x([0-9a-fA-F]+)\]:([0-9a-fA-F]{8})`)
	reAff     = regexp.MustCompile(`IRQ10_AFF=(\S+)`)
	reQdisc   = regexp.MustCompile(`QDISC=(.+)`)
	reCpuN    = regexp.MustCompile(`^(cpu\d+)\s+(.*)$`)
	reCurF    = regexp.MustCompile(`(?m)^CUR=(\d+)`)
	reGovD    = regexp.MustCompile(`(?m)^GOV=(\S+)`)
	reRD      = regexp.MustCompile(`(?:RDMode\[0\]=|RDMode:\s*)(\d+)`)
	reUp      = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
)

func maskMAC(s string) string { return reMAC.ReplaceAllString(s, "$1:**:**:**") }

func sanitizeDat(raw string, hide bool) map[string]string {
	o := map[string]string{}
	for _, ln := range lines(raw) {
		ln = strings.TrimSpace(ln)
		k, v, ok := strings.Cut(ln, "=")
		if !ok || strings.HasPrefix(ln, "#") {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if v != "" && reSecret.MatchString(k) {
			v = "***REDACTED***"
		} else if v != "" && hide && reSSIDKey.MatchString(k) {
			v = maskSSID(v)
		}
		o[k] = v
	}
	return o
}

func parseE2P(raw string) map[string]string {
	o := map[string]string{}
	for _, g := range reE2P.FindAllStringSubmatch(raw, -1) {
		o[strings.ToLower(g[1])] = strings.ToLower(g[2])
	}
	return o
}

func parseSta(raw string, hide bool) []M {
	out := []M{}
	for _, ln := range lines(raw) {
		g := reSta.FindStringSubmatch(ln)
		if g == nil {
			continue
		}
		mac := strings.ToLower(g[1])
		if hide {
			mac = maskMAC(mac)
		}
		pair := func(s string) (string, string) { a, b, _ := strings.Cut(s, "/"); return a, b }
		bt, br := pair(g[6])
		mt, mr := pair(g[7])
		gt, gr := pair(g[8])
		pt, pr := pair(g[9])
		out = append(out, M{"mac": mac, "aid": atoi(g[2]), "wcid": atoi(g[3]), "rssi_chains": g[4], "phy_mode": g[5], "tx_bw": bt, "rx_bw": br,
			"tx_mcs": mt, "rx_mcs": mr, "tx_gi": gt, "rx_gi": gr, "tx_phy_mbps": digitsOr(pt), "rx_phy_mbps": digitsOr(pr)})
	}
	return out
}

func hexInt(s string) any {
	if v, err := strconv.ParseInt(s, 0, 64); err == nil {
		return int(v)
	}
	return nil
}

func parseMib(raw string) M {
	raw, _, _ = strings.Cut(raw, "Band 1 MIB Status")
	o := M{}
	for _, f := range [][2]string{
		{"channel_idle_cnt", "ChannelIdleCnt"}, {"cca_nav_tx_time", "CCA_NAV_Tx_Time"}, {"rx_mdrdy_cnt", "Rx_MDRDY_CNT"}, {"prim_cca_time", "Prim CCA Time"},
		{"sec_cca_time", "Sec CCA Time"}, {"prim_ed_time", "Prim ED Time"}, {"tx_20m_cnt", "Tx 20MHz Cnt"}, {"tx_40m_cnt", "Tx 40MHz Cnt"},
		{"tx_80m_cnt", "Tx 80MHz Cnt"}, {"tx_160m_cnt", "Tx 160MHz Cnt"}, {"ampdu_cnt", "AMPDU Cnt"}, {"ampdu_mpdu_cnt", "AMPDU MPDU Cnt"},
		{"su_tx_ok_mpdu_cnt", "SU_TX_OK_MPDU_COUNT"},
	} {
		if v := find(regexp.MustCompile(f[1]+`\s*=\s*(0x[0-9a-fA-F]+)`), raw); v != "" {
			o[f[0]] = hexInt(v)
		}
	}
	if a, b := integer(o["ampdu_cnt"]), integer(o["ampdu_mpdu_cnt"]); a > 0 && b > 0 {
		o["mpdus_per_ampdu"] = roundN(float64(b)/float64(a), 1)
	}
	if f, err := strconv.ParseFloat(find(reMpduPer, raw), 64); err == nil {
		o["ampdu_mpdu_per_pct"] = f
	}
	return o
}

func parseWtbl(raw string) M {
	o := M{}
	for _, f := range [][2]string{
		{"dis_ba256", `DIS_BA256:(\d+)`}, {"tbf_ht", `TBF:(\d+)`}, {"tbf_vht", `TBF_VHT:(\d+)`}, {"tbf_he", `TBF_HE:(\d+)`}, {"ldpc_he", `LDPC_HE:(\d+)`},
		{"ba_win_size", `BA_WIN_SIZE:([0-9/]+)`}, {"fcap", `FCAP:([^\r\n]+)`}, {"user_rssi", `USER_RSSI:(-?\d+)`}, {"user_snr", `USER_SNR:(-?\d+)`},
		{"hw_amsdu_enable", `HW AMSDU Enable:(\d+)`}, {"hw_amsdu_len", `HW AMSDU Len:([^\r\n]+)`}, {"hw_amsdu_num", `HW AMSDU Num:([^\r\n]+)`},
	} {
		if g := regexp.MustCompile(f[1]).FindStringSubmatch(raw); g != nil {
			if v := strings.TrimSpace(g[1]); reInt.MatchString(v) {
				o[f[0]] = atoi(v)
			} else {
				o[f[0]] = v
			}
		}
	}
	if r := reRates.FindAllString(raw, 4); r != nil {
		for i := range r {
			r[i] = strings.TrimSpace(r[i])
		}
		o["rates_1_4"] = r
	}
	return o
}

type perfSnap struct {
	cpus map[string][]int
	irq  []int
	drop any
}

func ints(s string, limit int) []int {
	o := []int{}
	for _, f := range strings.Fields(s) {
		if isDigits(f) && len(o) < limit {
			o = append(o, atoi(f))
		}
	}
	return o
}

func (w *Wifi) perf() (perfSnap, error) {
	p := perfSnap{map[string][]int{}, []int{0, 0, 0, 0}, nil}
	raw, err := w.m.run("echo '__P_STAT__'; head -n 5 /proc/stat; echo '__P_IRQ__'; grep '0000:01:00.0' /proc/interrupts 2>/dev/null || true; echo '__P_DROP__'; cat /sys/class/net/rai0/statistics/tx_dropped /sys/class/net/rai0/statistics/tx_packets 2>/dev/null || true", 8)
	if err != nil {
		return p, err
	}
	sec := sections(raw, "P")
	for _, ln := range lines(sec("STAT")) {
		if g := reCpuN.FindStringSubmatch(strings.TrimSpace(ln)); g != nil {
			p.cpus[g[1]] = ints(g[2], 8)
		}
	}
	for _, ln := range lines(sec("IRQ")) {
		if f := strings.Fields(ln); strings.Contains(ln, "0000:01:00.0") && len(f) >= 5 {
			if v := ints(strings.Join(f[1:5], " "), 4); len(v) == 4 {
				p.irq = v
			}
		}
	}
	if d := ints(sec("DROP"), 2); len(d) > 0 {
		p.drop = d[0]
	}
	return p, nil
}

func perfDelta(a, b perfSnap) (cores M, irq []int, drop any) {
	cores, irq = M{}, make([]int, 4)
	for k, x := range a.cpus {
		y := b.cpus[k]
		if len(x) < 7 || len(y) < 7 {
			continue
		}
		d, tot := []int{}, 0
		for i := range min(len(x), len(y)) {
			d = append(d, y[i]-x[i])
			tot += y[i] - x[i]
		}
		if tot == 0 {
			tot = 1
		}
		pct := func(v int) float64 { return roundN(100*float64(v)/float64(tot), 1) }
		cores[k] = M{"busy_pct": pct(tot - d[3] - d[4]), "sys_pct": pct(d[2]), "sirq_pct": pct(d[6])}
	}
	for i := range irq {
		irq[i] = b.irq[i] - a.irq[i]
	}
	if a.drop != nil && b.drop != nil && integer(b.drop) >= integer(a.drop) {
		drop = integer(b.drop) - integer(a.drop)
	}
	return
}

func (w *Wifi) jiffies() []int {
	raw, err := w.m.run("head -n 1 /proc/stat 2>/dev/null", 5)
	if f := strings.Fields(raw); err == nil && len(f) > 1 && f[0] == "cpu" {
		return ints(strings.Join(f[1:min(8, len(f))], " "), 7)
	}
	return nil
}

func busyPct(a, b []int) any {
	n := min(len(a), len(b), 8)
	if n < 4 {
		return nil
	}
	dt := 0
	for i := range n {
		dt += b[i] - a[i]
	}
	di := b[3] - a[3]
	if n > 4 {
		di += b[4] - a[4]
	}
	if dt <= 0 {
		return nil
	}
	return roundN(max(0, min(100, 100*float64(dt-di)/float64(dt))), 1)
}

// kmsg roda um iwpriv que responde pelo dmesg e devolve so o que saiu depois da marca.
func (w *Wifi) kmsg(cmd string, tail int, wait float64) (string, error) {
	mark := "NXDIAG_" + randHex()
	raw, err := w.m.run(fmt.Sprintf(`echo "%s" > /dev/kmsg 2>/dev/null || true; /usr/sbin/iwpriv rai0 %s >/dev/null 2>&1; (usleep %d 2>/dev/null || sleep 1); dmesg | tail -n %d`,
		mark, cmd, int(wait*1e6), tail), 12)
	return strings.TrimSpace(afterMark(raw, mark)), err
}

func splitLines(s string) []string {
	if l := lines(s); l != nil {
		return l
	}
	return []string{}
}

func anyIn(s string, set ...string) bool {
	for _, x := range set {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

func (w *Wifi) Diagnostic(q diagReq) (M, error) {
	if q.Speedtest || strings.TrimSpace(q.URL) != "" {
		return nil, bad("O teste de carga do diagnóstico só existe no painel do PC. Desmarque-o e gere o relatório de novo.")
	}
	secs := max(0, min(15, q.Secs))
	ts, errs := w.m.now().UTC(), M{}
	raw, err := w.m.run(svcScripts["wifiDiag"], 22)
	if err != nil {
		return nil, err
	}
	sec := sections(raw, "D")
	keep := func(o *string, cmd string, tail int, wait float64) {
		if err == nil {
			*o, err = w.kmsg(cmd, tail, wait)
		}
	}
	var dev, rd, mec, mib string
	keep(&dev, "show devinfo", 450, .25)
	keep(&rd, "set ShowDfsRDMode=1", 120, .25)
	keep(&mec, "set mec_ctrl=0-2", 120, .25)
	if err != nil {
		return nil, err
	}
	driver, mecLines := parseDevinfo(dev), []string{}
	for _, ln := range lines(mec) {
		if anyIn(ln, "MEC Ctrl", "PHY Rate", "BA 64", "BA 256", "Num", "1.7K", "3.3K", "4.8K", "6.3K") {
			mecLines = append(mecLines, ln)
		}
	}
	survey := M{"skipped": true}
	if q.Survey == nil || *q.Survey {
		if sv, err := w.Survey("rai0"); err != nil {
			errs["site_survey"] = err.Error()
			survey = M{"error": err.Error()}
		} else {
			nets := sv["networks"].([]M)
			for _, n := range nets {
				if q.HideSSID && str(n["ssid"]) != "" {
					n["ssid"] = maskSSID(str(n["ssid"]))
				}
				if q.HideMAC {
					n["bssid"] = maskMAC(str(n["bssid"]))
				}
			}
			survey = M{"count": len(nets), "channel_counts": sv["channel_counts"], "networks": nets}
		}
	}
	keep(&mib, "show mibinfo", 220, .25)
	var p0, p1 perfSnap
	stat := func() (o M) {
		if err == nil {
			var s string
			s, err = w.m.run("/usr/sbin/iwpriv rai0 stat 2>&1", 8)
			o = parseIwStat(s)
		}
		return
	}
	if err == nil {
		p0, err = w.perf()
	}
	pre := stat()
	c0 := w.jiffies()
	samples := []string{}
	take := func() {
		var s string
		if keep(&s, "show stainfo", 160, .2); s != "" {
			samples = append(samples, s)
		}
	}
	if secs == 0 {
		take()
	}
	for end := w.m.now().Add(time.Duration(secs) * time.Second); err == nil && w.m.now().Before(end); {
		w.m.sleep(max(300*time.Millisecond, min(1500*time.Millisecond, end.Sub(w.m.now()))))
		take()
	}
	post := stat()
	c1 := w.jiffies()
	if err == nil {
		p1, err = w.perf()
	}
	var amsdu, ba string
	keep(&amsdu, "show amsduinfo", 120, .25)
	keep(&ba, "show bainfo", 160, .25)
	if err != nil {
		return nil, err
	}
	sta := []M{}
	if len(samples) > 0 {
		sta = parseSta(samples[len(samples)/2], q.HideMAC)
	}
	timeline, hist := []M{}, map[string]int{}
	for i, s := range samples {
		var best M
		for _, c := range parseSta(s, q.HideMAC) {
			if best == nil || integer(c["tx_phy_mbps"]) > integer(best["tx_phy_mbps"]) {
				best = c
			}
		}
		if best != nil {
			hist[fmt.Sprintf("%v:%v", best["tx_bw"], best["tx_mcs"])]++
			timeline = append(timeline, M{"sample": i + 1, "tx_bw": best["tx_bw"], "tx_mcs": best["tx_mcs"], "tx_phy_mbps": best["tx_phy_mbps"], "rssi_chains": best["rssi_chains"]})
		}
	}
	wcids, wtbl := []int{}, M{}
	for _, c := range sta {
		if id := integer(c["wcid"]); id > 0 && len(wcids) < 3 {
			wcids = append(wcids, id)
		}
	}
	if len(wcids) == 0 {
		wcids = []int{1}
	}
	for _, id := range wcids {
		if s, err := w.kmsg(fmt.Sprintf("show wtbl=%d", id), 220, .25); err != nil {
			errs[fmt.Sprintf("wtbl_%d", id)] = err.Error()
		} else {
			wtbl[strconv.Itoa(id)] = parseWtbl(s)
		}
	}
	msdu := M{}
	for _, g := range reAmsdu.FindAllStringSubmatch(amsdu, -1) {
		msdu["msdu_"+g[1]] = M{"count": hexInt(g[2]), "pct": atoi(g[3])}
	}
	diff := func(k string) int { return max(0, max(0, integer(post[k]))-max(0, integer(pre[k]))) }
	per := func(ok, no int) any {
		if ok+no == 0 {
			return nil
		}
		return roundN(100*float64(no)/float64(ok+no), 2)
	}
	tOK, tNo, rOK, rNo := diff("tx_success"), diff("tx_fail"), diff("rx_success"), diff("rx_crc")
	cores, irq, drop := perfDelta(p0, p1)
	mode := "instant_snapshot"
	if secs > 0 {
		mode = "passive_window"
	}
	load := M{
		"duration_secs": secs, "mode": mode, "delta_tx_ok": tOK, "delta_tx_fail": tNo, "delta_tx_per_pct": per(tOK, tNo),
		"delta_rx_ok": rOK, "delta_rx_crc": rNo, "delta_rx_per_pct": per(rOK, rNo), "cpu_busy_pct": busyPct(c0, c1), "cpu_per_core": cores,
		"irq10_delta": irq, "rai0_tx_dropped_delta": drop, "bytes_per_mpdu": nil, "mcs_samples_count": len(timeline), "mcs_histogram": hist,
		"mcs_timeline": timeline, "lan_speedtest": nil, "http_load": nil,
	}
	w.mu.Lock()
	base2, err := w.readBase2()
	guard := w.guard()
	w.mu.Unlock()
	if err != nil {
		return nil, err
	}
	hw := M{}
	for _, g := range reHwReg.FindAllStringSubmatch(sec("HWREGS"), -1) {
		hw["0x"+fmt.Sprintf("%08s", strings.ToLower(g[1]))] = "0x" + strings.ToLower(g[2])
	}
	if v := find(reAff, sec("HWREGS")); v != "" {
		hw["irq10_smp_affinity"] = v
	}
	if v := strings.TrimSpace(find(reQdisc, sec("HWREGS"))); v != "" {
		hw["rai0_qdisc"] = v
	}
	md5 := sec("MD5")
	blocks := func(p string) []int {
		b := []int{}
		for _, c := range []int{50, 114} {
			if strings.Contains(md5, fmt.Sprintf("%s_PRIMED_%d=1", p, c)) {
				b = append(b, c)
			}
		}
		return b
	}
	e0, t4 := blocks("E0"), strings.Contains(md5, "T4_PRIMED=1")
	cal := "NONE"
	if len(e0) > 0 {
		cal = "E0"
	} else if t4 {
		cal = "T4"
	}
	var up any
	if f := strings.Fields(sec("UP")); len(f) > 0 && reUp.MatchString(f[0]) {
		v, _ := strconv.ParseFloat(f[0], 64)
		up = int(v)
	}
	var gov any
	if g := find(reGovD, sec("CPU")); g != "" {
		gov = g
	}
	statOut := clone(post)
	delete(statOut, "raw")
	bainfo := []string{}
	for _, ln := range lines(ba) {
		if len(bainfo) < 150 && anyIn(ln, "Aid =", "BAWinSize", "Originator", "Recipient", "drop(") {
			if q.HideMAC {
				ln = maskMAC(ln)
			}
			bainfo = append(bainfo, ln)
		}
	}
	note := []rune(strings.TrimSpace(q.Note))
	hide := func(l []string) []string { // o dmesg tambem traz MACs
		if q.HideMAC {
			for i := range l {
				l[i] = maskMAC(l[i])
			}
		}
		return l
	}
	b := M{
		"schema_version": 2, "generated_at_utc": ts.Format("2006-01-02T15:04:05.000000-07:00"),
		"filename":    "nx620v_wifi_diag_" + ts.Format("20060102_150405") + ".json",
		"privacy":     M{"secrets_redacted": true, "ssid_redacted": q.HideSSID, "mac_redacted": q.HideMAC},
		"client_note": string(note[:min(500, len(note))]),
		"system_and_eeprom": M{
			"platform_ver": sec("VER"), "vendor_info": sec("VEND"), "uptime_sec": up, "cpu_mhz": mhz(find(reCurF, sec("CPU"))), "cpu_governor": gov,
			"hwnat_raw": sec("HNAT"), "misc_ro_mount": sec("MNT"), "eeprom_md5": md5, "calibration_mode": cal, "e0_primed": len(e0) > 0,
			"e0_primed_blocks": e0, "t4_primed": t4 || len(e0) > 0, "t4_primed_blocks": blocks("T4"), "script_status_160": sec("STAT160"),
			"script_log_160_tail": splitLines(sec("LOG160")), "e2p_key_regs": parseE2P(sec("E2P_KEY")), "hw_regs": hw,
			"e2p_rf_tables": parseE2P(sec("E2P_DELTA")), "dat_5g_sanitized": sanitizeDat(sec("DAT"), q.HideSSID),
		},
		"driver_and_kernel": M{
			"driver_5g": driver, "rd_mode": num(reRD, rd), "base2": base2, "guard_160": guard, "mec_amsdu_thresholds": mecLines,
			"dmesg_filtered": hide(splitLines(sec("DMESG"))), "dmesg_raw_tail": hide(splitLines(sec("DMESG_TAIL"))),
		},
		"spectrum_and_mib": M{"site_survey_5g": survey, "mib_band0": parseMib(mib)},
		"clients_and_load": M{"stat_post": statOut, "load_window": load, "local_client_wifi": M{"supported": false}, "sta_clients": sta,
			"amsdu_counters": msdu, "wtbl": wtbl, "bainfo_lines": bainfo},
		"errors": errs,
	}
	b["auto_hints"] = diagHints(b)
	return b, nil
}

func diagHints(b M) []string {
	h := []string{}
	add := func(f string, a ...any) { h = append(h, fmt.Sprintf(f, a...)) }
	se, dk, cl := b["system_and_eeprom"].(M), b["driver_and_kernel"].(M), b["clients_and_load"].(M)
	dat, e2p := se["dat_5g_sanitized"].(map[string]string), se["e2p_key_regs"].(map[string]string)
	d, lw, sta := dk["driver_5g"].(M), cl["load_window"].(M), cl["sta_clients"].([]M)
	on, cen := boolean(d["is_160mhz"]), integer(d["cen_ch"])
	txPer, _ := toFloat(lw["delta_tx_per_pct"])
	if !on {
		add("Rádio 5 GHz NÃO está em 160 MHz (BW atual: %s).", or(str(d["bw"]), "desconhecido"))
	} else if !boolean(se["t4_primed"]) {
		add("Destravamento E0/T4 não consta como executado neste boot — SRAM N9 pode estar descalibrada.")
	} else if in(cen, 50, 114) {
		done := append(append([]int{}, se["t4_primed_blocks"].([]int)...), se["e0_primed_blocks"].([]int)...)
		if len(done) > 0 && !in(cen, done...) {
			add("Bloco 160 MHz atual (cen=%d) ainda não foi calibrado via E0/T4 — reaplicar 160 MHz neste bloco estabiliza o enlace.", cen)
		}
	}
	if on && integer(d["channel"]) >= 100 && txPer > 5 {
		add("Canal DFS >= 100 (cen114) pode pular calibração de TX durante o CAC — recomenda-se usar o padrão CH 36 (cen50).")
	}
	for _, c := range sta {
		if r := strings.Split(str(c["rssi_chains"]), "/"); len(r) >= 2 {
			if x := atoi(r[0]) - atoi(r[1]); x >= 8 || x <= -8 {
				add("Desbalanceamento MIMO de %d dB nas cadeias primárias (%s/%s dBm) para o cliente — ajustar a orientação física do modem/cliente melhora significativamente o PER em 160 MHz.", max(x, -x), r[0], r[1])
				break
			}
		}
	}
	if c, ok := lw["cpu_per_core"].(M)["cpu3"].(M); ok {
		if v, _ := toFloat(c["sirq_pct"]); v >= 85 {
			add("CPU3 (IRQ Wi-Fi) perto da saturação (%s%% sirq) — teto local do host MT6890.", pyNum(v))
		}
	}
	if on {
		if v := e2p["0x0197"]; v != "" && !strings.HasSuffix(v, "00") {
			add("eTSSI ainda ativo (e2p 0x0197=%s) — pode causar oscilação de ganho/PER alto em 160 MHz.", v)
		}
		if dat["DisableCalFree"] == "1" {
			add("DisableCalFree=1 está ativo — recomenda-se DisableCalFree=0 (fábrica) para preservar os trims individuais de eFuse da unidade.")
		}
		if dat["HT_MpduDensity"] != "0" || dat["MuOfdmaDlEnable"] != "0" || dat["MuMimoDlEnable"] != "0" {
			add("Otimizações MAC 160 MHz (HT_MpduDensity=0, MuOfdmaDl/MuMimoDl=0) não estão todas aplicadas.")
		}
		if dat["TxBurst"] == "1" {
			add("TxBurst=1 está ativo — recomenda-se TxBurst=0 (menor PER em 2S-M10 e melhor coexistência com APs vizinhos).")
		}
	}
	if dk["rd_mode"] == 2 {
		add("Rádio está em RD_SILENCE_MODE (CAC DFS de 65s em andamento).")
	}
	if txPer > 5 {
		add("TX PER elevado sob carga (%s%%).", pyNum(txPer))
	}
	for _, c := range sta {
		if bw := str(c["tx_bw"]); on && bw != "" && bw != "160M" {
			add("Cliente %v negociando %s em vez de 160M.", c["mac"], bw)
		}
		if m := str(c["tx_mcs"]); strings.HasPrefix(m, "1S-") {
			add("Cliente %v em 1 stream (%s) — sinal fraco ou degradação RF.", c["mac"], m)
		}
	}
	nets, _ := b["spectrum_and_mib"].(M)["site_survey_5g"].(M)["networks"].([]M)
	n := 0
	for _, x := range nets {
		if s := x["signal"].(int); x["channel"] == d["channel"] && (s >= 25 || (s < 0 && s > -75)) {
			n++
		}
	}
	if n > 0 {
		add("Há %d rede(s) vizinha(s) forte(s) no canal primário CH %v — testar CH 48 ou CH 100 pode ganhar +100 Mbps.", n, d["channel"])
	}
	if len(h) == 0 {
		add("Configuração 160 MHz, calibração e telemetria dentro do esperado.")
	}
	return h
}
