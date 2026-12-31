package main

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Runner executa um script no shell do roteador.
type Runner interface {
	Run(script string, timeout time.Duration) (string, error)
}

// Scope define o que coletar: cada aba visivel pede so o que mostra.
type Scope struct {
	AT, CA, Bands, Overview, Mimo, Wifi, Thermals, Throttling, SysNet bool
}

type cpuSample struct{ total, idle int }
type netSample struct {
	ts     float64
	rx, tx int
}

type Modem struct {
	sh    Runner
	now   func() time.Time
	sleep func(time.Duration)

	mu                                                          sync.Mutex
	lastAT, lastBands, lastOverview, lastMimo, lastWifi, lastTh float64
	atUpdated                                                   float64
	ratActive, ratPref, e5gOpt, reg4g, reg5g                    any
	ceregRaw, c5gRaw                                            string
	lock, bands                                                 M
	cells                                                       []M
	ca                                                          M
	measRaw                                                     string
	extra, thermals, device                                     M
	wifi2, wifi5                                                M
	radios, ethPorts                                            []M
	throttling                                                  M
	prevCPU                                                     *cpuSample
	prevNet                                                     *netSample
	fanGear                                                     int
}

func emptyWifi() M {
	return M{"temp_c": nil, "util_pct": nil, "util_raw": nil, "tx_per": nil, "rx_per": nil}
}

func NewModem(r Runner) *Modem {
	return &Modem{
		sh: r, now: time.Now, sleep: time.Sleep,
		lock: M{"enabled": false, "raw": ""}, bands: M{}, cells: []M{}, ca: parseCA("", ""),
		extra: M{}, thermals: M{}, device: M{}, wifi2: emptyWifi(), wifi5: emptyWifi(),
		radios: []M{}, ethPorts: []M{},
		throttling: M{
			"state": "unknown", "active": false, "active_count": 0, "total_devices": 0, "active_labels": []string{},
			"trm_warnings": []string{}, "cpu_hw_max_mhz": nil, "cpu_scaling_max_mhz": nil, "cpu_capped": false, "devices": []M{},
		},
	}
}

func (s Scope) script(needDevice bool) string {
	names := []string{"UP", "FAN", "FANRPM"}
	if s.SysNet {
		names = append(names, "WANIF", "IP", "MDOG", "SYS", "PORTS", "ETHPHY", "ETHBR", "ETH1")
	}
	if s.Thermals {
		names = append(names, "THERM")
	}
	if s.Throttling {
		names = append(names, "THROT")
	}
	if s.Wifi {
		names = append(names, "WPORTS", "WSTAT0", "WSTAT1", "WDAT0", "WDAT1", "IWCFG0", "IWCFG1")
	}
	if needDevice {
		names = append(names, "DEVINFO")
	}
	if s.AT {
		names = append(names, "ERAT", "E5GOPT", "LCK", "CEREG", "C5G", "ECELL")
		if s.CA {
			names = append(names, "EDMFCA", "EDMFMEAS")
		}
	}
	if s.Bands {
		names = append(names, "EPBSEH")
	}
	if s.Overview {
		names = append(names, "LAMBR", "NAMBR", "LTPUT", "NTPUT")
	}
	if s.Mimo {
		names = append(names, "LRSRP", "NRSRP", "ERRC", "MIMO4", "MIMO5", "EFD")
	}
	parts := make([]string, 0, len(names)+2)
	for _, n := range names {
		parts = append(parts, scriptParts[n])
	}
	if s.AT || s.Bands || s.Overview || s.Mimo {
		parts = append(parts, mpClntCleanup)
	}
	return strings.Join(append(parts, scriptParts["END"]), "\n")
}

var reMarker = regexp.MustCompile(`__B_([A-Z0-9]+)__`)

func splitSections(raw string) map[string]string {
	out := map[string]string{}
	loc := reMarker.FindAllStringSubmatchIndex(raw, -1)
	for i, l := range loc {
		end := len(raw)
		if i+1 < len(loc) {
			end = loc[i+1][0]
		}
		if name := raw[l[2]:l[3]]; out[name] == "" {
			out[name] = strings.TrimSpace(raw[l[1]:end])
		}
	}
	return out
}

func cleanAT(s string) string {
	out := []string{}
	for _, ln := range lines(s) {
		ln = strings.TrimSpace(ln)
		if ln != "" && ln != "stop log print." && ln != "AT response:" {
			out = append(out, ln)
		}
	}
	return strings.Join(out, "\n")
}

var (
	reErat  = regexp.MustCompile(`\+ERAT:\s*(\d+)(?:,\s*(\d+))?(?:,\s*(\d+))?`)
	reE5g   = regexp.MustCompile(`\+E5GOPT:\s*(\d+)`)
	reCereg = regexp.MustCompile(`(?m)^\+CEREG:\s*(?:\d+,\s*)?(\d+)`)
	reC5g   = regexp.MustCompile(`(?m)^\+C5GREG:\s*(?:\d+,\s*)?(\d+)`)
	reLock  = regexp.MustCompile(`\+EMMCHLCK:\s*1,\s*(\d+),\s*(\d+),\s*(\d+),\s*(\d*)(?:,\s*(\d+))?`)
	reV4    = regexp.MustCompile(`inet addr:([0-9.]+)`)
	reV6    = regexp.MustCompile(`inet6 addr:\s*([0-9a-fA-F:]+)/`)
	reCcmni = regexp.MustCompile(`ccmni\d+:`)
	reEqNeg = regexp.MustCompile(`=\s*(-?\d+)`)
	reEqPos = regexp.MustCompile(`=\s*(\d+)`)
	rePer   = regexp.MustCompile(`PER=([0-9.]+)%`)
	reBBA   = regexp.MustCompile(`BBA Platform version:\s*(\S+)`)
	reModel = regexp.MustCompile(`(?i)(?:Product|Model|DeviceModel|Hardware)\s*[:=]\s*([^\r\n]+)`)
	reSoft  = regexp.MustCompile(`(?i)(?:SoftwareVersion|Firmware|SoftVer)\s*[:=]\s*([^\r\n]+)`)
	reFan   = regexp.MustCompile(`^(FAN[012])\s+\d+\s+\d+\s+\d+\s+\d+\s+(\d+)`)
	reNum   = regexp.MustCompile(`\b(\d+)\b`)
)

func atoi(s string) int { v, _ := strconv.Atoi(s); return v }

func (m *Modem) Collect(s Scope) (M, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := float64(m.now().UnixMicro()) / 1e6
	raw, err := m.sh.Run(s.script(len(m.device) == 0), 25*time.Second)
	if err != nil {
		return nil, err
	}
	secs := splitSections(raw)
	at := func(n string) string { return cleanAT(secs[n]) }

	if s.AT {
		m.readAT(s, ts, at)
	}
	if s.Bands {
		m.lastBands = ts
		if b := decodeEpbseh(at("EPBSEH")); len(b) > 0 {
			m.bands = b
		}
	}
	if s.Overview {
		m.lastOverview = ts
		m.extra["lte_ambr"], m.extra["nr_ambr"] = at("LAMBR"), at("NAMBR")
		m.extra["lte_throughput"], m.extra["nr_throughput"] = at("LTPUT"), at("NTPUT")
	}
	if s.Mimo {
		m.lastMimo = ts
		for k, n := range map[string]string{
			"lte_rsrp_chains": "LRSRP", "nr_ssb_rsrp_chains": "NRSRP", "errc_nr_meas": "ERRC",
			"lte_mimo": "MIMO4", "nr_mimo_downgrade": "MIMO5", "fast_dormancy": "EFD",
		} {
			m.extra[k] = at(n)
		}
	}

	var uptime any
	if f := strings.Fields(secs["UP"]); len(f) > 0 {
		if v, err := strconv.ParseFloat(f[0], 64); err == nil {
			uptime = int(v)
		}
	}
	th := m.readThermals(s, secs["THERM"])
	sys, ports := m.readSystem(s, ts, secs)
	sys["uptime_sec"] = uptime
	w2, w5, radios := m.readWifi(s, ts, secs, ports, th)
	if s.Thermals || s.Wifi {
		m.thermals = clone(th)
	}
	if len(m.device) == 0 {
		m.device = parseDevice(secs["DEVINFO"])
	}
	if s.Throttling {
		m.lastTh = ts
		m.throttling = parseThrottling(secs["THROT"], secs["TRIPS"], th)
	}

	ca := clone(m.ca)
	ca["carriers"] = cloneList(m.ca["carriers"].([]M))
	cells := mergeCarriers(cloneList(m.cells), ca)
	var serving M
	for _, c := range cells {
		if boolean(c["is_serving"]) && !boolean(c["is_scc"]) {
			serving = c
			break
		}
	}
	if serving == nil && len(cells) > 0 {
		serving = cells[0]
	}
	var servingOut any
	if serving != nil {
		if boolean(ca["active"]) {
			serving["ca_combo"], serving["ca_count"] = ca["combo"], ca["carrier_count"]
			serving["is_ulca"], serving["ul_combo"], serving["ul_carrier_count"] = ca["is_ulca"], ca["ul_combo"], ca["ul_carrier_count"]
			serving["total_dl_bw_mhz"], serving["total_ul_bw_mhz"] = ca["total_dl_bw_mhz"], ca["total_ul_bw_mhz"]
			serving["active_ul_bw_mhz"] = ca["active_ul_bw_mhz"]
		}
		servingOut = serving
	}

	extra := clone(m.extra)
	extra["ca_band_info"] = ca["summary"]
	dev := clone(m.device)
	if uptime != nil {
		dev["upTime"] = uptime
	}
	web := M{"wifi_radios": radios}
	if len(dev) > 0 {
		web["device"] = dev
	}
	wanIf, ipv4, ipv6 := parseIPs(secs["WANIF"], secs["IP"])
	mdState, mdPid := parseMobiledog(secs["MDOG"])
	var atUpd, saOn any
	if m.atUpdated > 0 {
		atUpd = m.atUpdated
	}
	if m.e5gOpt != nil {
		saOn = in(integer(m.e5gOpt), 3, 7)
	}
	return M{
		"ts": ts, "connected_ssh": true, "at_updated_at": atUpd,
		"at_stale":   m.atUpdated > 0 && ts-m.atUpdated > 45,
		"tech_badge": m.techBadge(ca, serving),
		"rat_active": m.ratActive, "rat_active_name": nameOf(activeRatNames, m.ratActive, "RAT(%d)"),
		"rat_pref": m.ratPref, "rat_pref_name": nameOf(eratPrefNames, m.ratPref, "%d"),
		"e5g_opt": m.e5gOpt, "e5g_opt_name": nameOf(e5goptNames, m.e5gOpt, "%d"), "e5g_sa_enabled": saOn,
		"reg_4g": m.reg4g, "reg_5g": m.reg5g, "cereg_raw": m.ceregRaw, "c5greg_raw": m.c5gRaw,
		"csq_raw": "", "cops_raw": "", "lock": m.lock, "bands": m.bands, "ca": ca, "serving": servingOut, "cells": cells,
		"wan_iface": wanIf, "ipv4": ipv4, "ipv6": ipv6,
		"mobiledog_running": mdState == "running", "mobiledog_state": mdState, "mobiledog_pid": mdPid,
		"thermals": th, "power": readPowerTelemetry("/sys"), "hw_sensors": readHwSensors("/sys", w2, w5), "throttling": m.throttling, "system": sys,
		"wifi_live": M{"ra0": w2, "rai0": w5}, "wifi_radios": radios,
		"extra_rf": extra, "web": web, "fan": m.fanStatus(secs["FAN"], secs["FANRPM"], th),
	}, nil
}

func nameOf(t map[int]string, v any, fallback string) string {
	i, ok := v.(int)
	if !ok {
		return "?"
	}
	if n, ok := t[i]; ok {
		return n
	}
	return fmt.Sprintf(fallback, i)
}

func (m *Modem) readAT(s Scope, ts float64, at func(string) string) {
	m.lastAT = ts
	got := false
	if g := reErat.FindStringSubmatch(at("ERAT")); g != nil {
		got = true
		m.ratActive = atoi(g[1])
		if g[3] != "" {
			m.ratPref = atoi(g[3])
		}
	}
	if g := reE5g.FindStringSubmatch(at("E5GOPT")); g != nil {
		got = true
		m.e5gOpt = atoi(g[1])
	}
	if r := at("CEREG"); r != "" {
		m.ceregRaw = r
		if g := reCereg.FindStringSubmatch(r); g != nil {
			got = true
			m.reg4g = atoi(g[1])
		}
	}
	if r := at("C5G"); r != "" {
		m.c5gRaw = r
		if g := reC5g.FindStringSubmatch(r); g != nil {
			got = true
			m.reg5g = atoi(g[1])
		}
	}
	if r := at("LCK"); strings.Contains(r, "+EMMCHLCK:") {
		got = true
		if g := reLock.FindStringSubmatch(r); g != nil {
			mode := 3
			if g[5] != "" {
				mode = atoi(g[5])
			}
			m.lock = M{
				"enabled": true, "rat": atoi(g[1]), "gsm1900": atoi(g[2]), "earfcn": atoi(g[3]),
				"pci": optInt(atoi(g[4]), g[4] != ""), "mode": mode, "raw": g[0],
			}
		} else {
			for _, ln := range lines(r) {
				if strings.Contains(ln, "+EMMCHLCK:") {
					m.lock = M{"enabled": false, "raw": ln}
					break
				}
			}
		}
	}
	if r := at("ECELL"); strings.Contains(r, "+ECELL:") {
		got = true
		m.cells = parseEcell(r)
	}
	rat := -1
	if m.ratActive != nil {
		rat = integer(m.ratActive)
	}
	if s.CA {
		rc, rm := at("EDMFCA"), at("EDMFMEAS")
		switch {
		case strings.Contains(rc, "+EDMFAPP:"):
			got = true
			if strings.Contains(rm, "+EDMFAPP:") {
				m.measRaw = rm
			} else if (rm == "" || strings.Contains(rm, "OK")) && !boolean(parseCA(rc, "")["active"]) {
				m.measRaw = ""
			}
			m.ca = parseCA(rc, m.measRaw)
		case strings.Contains(rc, "OK") && !strings.Contains(strings.ToUpper(rc), "ERROR"),
			in(rat, 0, 1, 2, 3, 4, 5, 6, 255):
			m.measRaw = ""
			m.ca = parseCA("", "")
		}
	} else if in(rat, 0, 1, 3, 255) && boolean(m.ca["active"]) {
		m.ca = parseCA("", "")
	}
	if got {
		m.atUpdated = ts
	}
}

func parseIPs(route, raw string) (wan, v4, v6 string) {
	type addr struct{ name, v4, v6 string }
	var ifs []*addr
	find := func(n string) *addr {
		for _, a := range ifs {
			if a.name == n {
				return a
			}
		}
		return nil
	}
	var cur *addr
	for _, ln := range lines(raw) {
		if n, ok := strings.CutPrefix(ln, "IF="); ok {
			n = strings.TrimSpace(n)
			if cur = find(n); cur == nil {
				cur = &addr{name: n}
				ifs = append(ifs, cur)
			}
			continue
		}
		if cur == nil {
			continue
		}
		if g := reV4.FindStringSubmatch(ln); g != nil && cur.v4 == "" {
			cur.v4 = g[1]
		}
		if g := reV6.FindStringSubmatch(ln); g != nil {
			link := func(s string) bool { return strings.HasPrefix(strings.ToLower(s), "fe80") }
			if cur.v6 == "" || (link(cur.v6) && !link(g[1])) {
				cur.v6 = g[1]
			}
		}
	}
	if r := lines(route); len(r) > 0 {
		route = strings.TrimSpace(r[0])
	}
	if find(route) != nil || strings.HasPrefix(route, "ccmni") {
		wan = route
	} else {
		for _, a := range ifs {
			if a.v4 != "" {
				wan = a.name
				break
			}
		}
		if wan == "" && len(ifs) > 0 {
			wan = ifs[0].name
		}
	}
	if a := find(wan); a != nil {
		v4, v6 = a.v4, a.v6
	}
	for _, a := range ifs {
		if v4 == "" {
			v4 = a.v4
		}
		if v6 == "" {
			v6 = a.v6
		}
	}
	return
}

func parseMobiledog(raw string) (state, pid string) {
	state = "stopped"
	if l := lines(raw); len(l) > 0 {
		p, st, _ := strings.Cut(l[0], ":")
		if p = strings.TrimSpace(p); isDigits(p) {
			pid, state = p, "running"
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(st)), "T") {
				state = "paused"
			}
		}
	}
	return
}

func (m *Modem) readThermals(s Scope, raw string) M {
	if !s.Thermals {
		return clone(m.thermals)
	}
	th := M{}
	for _, ln := range lines(raw) {
		p := strings.Split(ln, ":")
		if len(p) < 3 {
			continue
		}
		zone, key := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
		if key == "" {
			key = zone
		}
		v, ok := pInt(p[2])
		if !ok {
			continue
		}
		if _, dup := th[key]; dup {
			key += "_" + zone
		}
		if c := roundN(float64(v)/1000, 1); c < -50 {
			th[key] = nil
		} else {
			th[key] = c
		}
	}
	if !s.Wifi {
		for _, k := range []string{"wifi_2g", "wifi_5g"} {
			if v, ok := m.thermals[k]; ok {
				th[k] = v
			}
		}
	}
	return th
}

func (m *Modem) readSystem(s Scope, ts float64, secs map[string]string) (M, M) {
	var cpu, mhz, ctN, ctMax any
	gov := ""
	mem := map[string]int{}
	rx, tx := 0, 0
	raw := ""
	if s.SysNet {
		raw = secs["SYS"]
	}
	for _, ln := range lines(raw) {
		key, val, _ := strings.Cut(ln, ":")
		val = strings.TrimSpace(val)
		f := strings.Fields(val)
		switch {
		case strings.HasPrefix(ln, "cpu "):
			var n []int
			for _, t := range strings.Fields(ln)[1:] {
				if isDigits(t) && len(n) < 8 {
					n = append(n, atoi(t))
				}
			}
			if len(n) < 4 {
				continue
			}
			cur := cpuSample{idle: n[3]}
			if len(n) > 4 {
				cur.idle += n[4]
			}
			for _, v := range n {
				cur.total += v
			}
			if m.prevCPU != nil {
				if dt := cur.total - m.prevCPU.total; dt > 0 {
					busy := 100 * float64(dt-(cur.idle-m.prevCPU.idle)) / float64(dt)
					cpu = roundN(math.Max(0, math.Min(100, busy)), 1)
				}
			}
			m.prevCPU = &cur
		case key == "CPU_KHZ" && isDigits(val):
			mhz = int(math.RoundToEven(float64(atoi(val)) / 1000))
		case key == "CPU_GOV":
			gov = val
		case key == "CT_CNT" && isDigits(val):
			ctN = atoi(val)
		case key == "CT_MAX" && isDigits(val):
			ctMax = atoi(val)
		case (key == "MemTotal" || key == "MemAvailable" || key == "MemFree" || key == "Buffers" || key == "Cached"):
			if len(f) > 0 && isDigits(f[0]) {
				mem[key] = atoi(f[0])
			}
		case reCcmni.MatchString(ln):
			if len(f) >= 9 && isDigits(f[0]) && isDigits(f[8]) {
				rx += atoi(f[0])
				tx += atoi(f[8])
			}
		}
	}
	avail := mem["MemAvailable"]
	if avail == 0 {
		avail = mem["MemFree"] + mem["Buffers"] + mem["Cached"]
	}
	used := max(0, mem["MemTotal"]-avail)
	var memPct any
	if mem["MemTotal"] > 0 {
		memPct = roundN(100*float64(used)/float64(mem["MemTotal"]), 1)
	}
	dl, ul := 0.0, 0.0
	if s.SysNet {
		switch p := m.prevNet; {
		case rx == 0 && tx == 0:
			m.prevNet = nil
		case p == nil || rx < p.rx || tx < p.tx: // primeira leitura ou contador zerado
			m.prevNet = &netSample{ts, rx, tx}
		case ts-p.ts > 0.2:
			dt := ts - p.ts
			dl = roundN(float64(rx-p.rx)*8/(dt*1e6), 2)
			ul = roundN(float64(tx-p.tx)*8/(dt*1e6), 2)
			m.prevNet = &netSample{ts, rx, tx}
		}
	}

	ports := M{}
	if s.SysNet {
		for _, ln := range lines(secs["PORTS"]) {
			if n, p, ok := parsePort(ln); ok {
				ports[n] = p
			}
		}
		m.ethPorts = stabilizeEthPorts(parseEthPorts(secs["ETHPHY"], secs["ETHBR"], secs["ETH1"]), m.ethPorts, sysfsPortCarrier)
	}
	lan, lanUp := false, false
	for _, p := range m.ethPorts {
		up := boolean(p["up"])
		switch p["id"] {
		case "lan1", "lan2":
			lan, lanUp = true, lanUp || up
		case "eth1":
			ports["eth1"] = portState(up)
		}
	}
	if lan {
		ports["eth0"] = portState(lanUp)
	}
	return M{
		"cpu_pct": cpu, "cpu_mhz": mhz, "cpu_gov": gov, "conntrack_count": ctN, "conntrack_max": ctMax,
		"mem_pct": memPct, "mem_used_mb": roundN(float64(used)/1024, 1),
		"mem_total_mb": roundN(float64(mem["MemTotal"])/1024, 1),
		"dl_mbps":      dl, "ul_mbps": ul, "rx_bytes": rx, "tx_bytes": tx, "ports": ports, "eth_ports": m.ethPorts,
	}, ports
}

func portState(up bool) M {
	if up {
		return M{"state": "up", "up": true}
	}
	return M{"state": "down", "up": false}
}

func parsePort(ln string) (string, M, bool) {
	p := strings.Split(ln, ":")
	if len(p) < 3 {
		return "", nil, false
	}
	flags := ""
	if len(p) > 3 {
		flags = p[3]
	}
	return strings.TrimSpace(p[0]), M{"state": strings.TrimSpace(p[1]), "up": netPortUp(p[1], p[2], flags)}, true
}

func parseWifiStat(raw string) M {
	d := emptyWifi()
	for _, ln := range lines(raw) {
		switch {
		case strings.Contains(ln, "CurrentTemperature"):
			if g := reEqNeg.FindStringSubmatch(ln); g != nil {
				d["temp_c"] = atoi(g[1])
			}
		case strings.Contains(ln, "Channel Utilization"):
			if g := reEqPos.FindStringSubmatch(ln); g != nil {
				u := atoi(g[1])
				d["util_raw"] = u
				d["util_pct"] = int(math.RoundToEven(float64(min(255, u)) * 100 / 255))
			}
		case strings.Contains(ln, "Tx fail"), strings.Contains(ln, "Rx with CRC"):
			if g := rePer.FindStringSubmatch(ln); g != nil {
				if v, err := strconv.ParseFloat(g[1], 64); err == nil {
					k := "rx_per"
					if strings.Contains(ln, "Tx fail") {
						k = "tx_per"
					}
					d[k] = v
				}
			}
		}
	}
	return d
}

func (m *Modem) readWifi(s Scope, ts float64, secs map[string]string, ports, th M) (w2, w5 M, radios []M) {
	if s.Wifi {
		m.lastWifi = ts
		up := map[string]bool{}
		for k, v := range ports {
			up[k] = boolean(v.(M)["up"])
		}
		for _, ln := range lines(secs["WPORTS"]) {
			if n, p, ok := parsePort(ln); ok {
				up[n] = boolean(p["up"])
				if _, has := ports[n]; !has {
					ports[n] = p
				}
			}
		}
		m.wifi2, m.wifi5 = parseWifiStat(secs["WSTAT0"]), parseWifiStat(secs["WSTAT1"])
		for k, w := range map[string]M{"wifi_2g": m.wifi2, "wifi_5g": m.wifi5} {
			if t, ok := toFloat(w["temp_c"]); ok {
				th[k] = t
			} else {
				delete(th, k)
			}
		}
		m.radios = []M{
			parseWifiRadio("ra0", secs["WDAT0"], secs["IWCFG0"], up["ra0"]),
			parseWifiRadio("rai0", secs["WDAT1"], secs["IWCFG1"], up["rai0"]),
		}
		return m.wifi2, m.wifi5, m.radios
	}
	// Radio desligado some desta resposta, mas a ultima leitura fica guardada.
	w2, w5, radios = m.wifi2, m.wifi5, cloneList(m.radios)
	for _, r := range radios {
		p, ok := ports[str(r["name"])].(M)
		if !ok {
			continue
		}
		up := boolean(p["up"])
		setRadioUp(r, up)
		if !up {
			if r["name"] == "ra0" {
				w2 = emptyWifi()
				delete(th, "wifi_2g")
			} else {
				w5 = emptyWifi()
				delete(th, "wifi_5g")
			}
		}
	}
	return
}

func parseDevice(raw string) M {
	if raw == "" {
		return M{}
	}
	d := M{"X_TP_DeviceModel": "NX620v", "softwareVersion": ""}
	if g := reBBA.FindStringSubmatch(raw); g != nil {
		d["softwareVersion"] = "BBA " + g[1]
	}
	if g := reModel.FindStringSubmatch(raw); g != nil && strings.TrimSpace(g[1]) != "" {
		d["X_TP_DeviceModel"] = strings.TrimSpace(g[1])
	}
	if g := reSoft.FindStringSubmatch(raw); g != nil && strings.TrimSpace(g[1]) != "" {
		d["softwareVersion"] = strings.TrimSpace(g[1])
	}
	return d
}

var coolingMeta = map[string][2]string{
	"thermal-cpufreq-0": {"CPU Freq", "soc_max >= 95°C"},
	"thermal-devfreq-0": {"DRAM / Bus", "soc_max >= 95°C"},
	"tx-pwr-pa1":        {"TX Power PA 4G", "ltepa_ntc >= 97°C"},
	"tx-pwr-pa2":        {"TX Power PA 5G", "nrpa_ntc >= 97°C"},
	"mutt-pa1":          {"Modem MUTT 5G", "md_5g >= 110°C"},
	"mutt-pa2":          {"Modem MUTT 4G", "md_4g >= 117°C"},
	"mutt-pa1-no-ims":   {"PA1 Corte Dados", "emergencia"},
	"mutt-pa2-no-ims":   {"PA2 Corte Dados", "emergencia"},
	"scg-off-pa2":       {"5G SCG Off", "EN-DC termico"},
}

func parseThrottling(raw, trips string, th M) M {
	devs, labels, warns := []M{}, []string{}, []string{}
	hw, cur, active := 0, 0, 0
	cpuActive := false
	for _, ln := range lines(raw) {
		p := strings.Split(strings.TrimSpace(ln), ":")
		for i := range p {
			p[i] = strings.TrimSpace(p[i])
		}
		switch {
		case p[0] == "CPU_MAX_HW" && len(p) == 2 && isDigits(p[1]):
			hw = atoi(p[1])
		case p[0] == "CPU_MAX_CUR" && len(p) == 2 && isDigits(p[1]):
			cur = atoi(p[1])
		case strings.HasPrefix(p[0], "cooling_device") && len(p) >= 4:
			meta, ok := coolingMeta[p[1]]
			if !ok {
				meta = [2]string{p[1], ""}
			}
			c, mx := atoi(p[2]), atoi(p[3])
			cOK, mOK := isDigits(p[2]), isDigits(p[3])
			var pct any
			if cOK && mOK && mx > 0 {
				pct = roundN(100*float64(c)/float64(mx), 1)
			}
			on := cOK && c > 0
			d := M{
				"id": p[0], "type": p[1], "label": meta[0], "trip": meta[1], "cur_state": optInt(c, cOK),
				"max_state": optInt(mx, mOK), "pct": pct, "active": on,
			}
			devs = append(devs, d)
			if on {
				active++
				cpuActive = cpuActive || p[1] == "thermal-cpufreq-0"
				mxs := "None"
				if mOK {
					mxs = strconv.Itoa(mx)
				}
				labels = append(labels, fmt.Sprintf("%s (%d/%s)", meta[0], c, mxs))
			}
		}
	}
	mhz := func(k int) any {
		if k == 0 {
			return nil
		}
		return int(math.RoundToEven(float64(k) / 1000))
	}
	capped := hw > 0 && cur > 0 && cur < hw
	if capped && !cpuActive {
		labels = append(labels, fmt.Sprintf("CPU Cap (%v/%v MHz)", mhz(cur), mhz(hw)))
	}
	byZone := map[string][]M{}
	for _, ln := range lines(trips) {
		p := strings.Split(ln, ":")
		if len(p) < 3 || strings.TrimSpace(p[0]) == "" {
			continue
		}
		v, ok := pInt(p[2])
		if c := roundN(float64(v)/1000, 1); ok && between(c, 30, 140) {
			z := strings.TrimSpace(p[0])
			byZone[z] = append(byZone[z], M{"type": strings.TrimSpace(p[1]), "temp_c": c})
		}
	}
	for _, w := range []struct {
		key, label string
		limit      float64
	}{{"soc_dram_ntc", "soc_dram", 75}, {"ltepa_ntc", "ltepa", 77}, {"nrpa_ntc", "nrpa", 77}, {"soc_max", "soc_max", 85}} {
		limit := math.Inf(1)
		for _, t := range byZone[w.key] {
			if ty := t["type"]; ty == "passive" || ty == "active" || ty == "hot" {
				limit = math.Min(limit, t["temp_c"].(float64)-10)
			}
		}
		limit = math.Max(65, math.Min(w.limit, limit))
		if v, ok := toFloat(th[w.key]); ok && v >= limit {
			warns = append(warns, fmt.Sprintf("%s %s°C >= %d°C", w.label, pyNum(v), int(math.RoundToEven(limit))))
		}
	}
	state := "normal"
	switch {
	case len(labels) > 0:
		state = "throttling"
	case len(warns) > 0:
		state = "warning"
	case len(devs) == 0:
		state = "unknown"
	}
	return M{
		"state": state, "active": len(labels) > 0, "active_count": active, "total_devices": len(devs),
		"active_labels": labels, "trm_warnings": warns, "cpu_hw_max_mhz": mhz(hw), "cpu_scaling_max_mhz": mhz(cur),
		"cpu_capped": capped, "trips": byZone, "devices": devs,
	}
}

var ecellFromCar = []string{
	"dl_bw_mhz", "ul_bw_mhz", "cqi", "ri", "ul_ri", "dl_mod", "dl_mod_name", "ul_mod", "ul_mod_name",
	"dl_mcs", "ul_mcs", "dl_prb", "tx_pwr", "scs_khz",
}

// mergeCarriers junta as portadoras de CA com as celulas do AT+ECELL.
func mergeCarriers(cells []M, ca M) []M {
	carriers := ca["carriers"].([]M)
	if len(carriers) == 0 {
		return cells
	}
	base := M{"operator": "", "plmn": "", "mcc": "", "mnc": ""}
	if len(cells) > 0 {
		base = cells[0]
		for _, c := range cells {
			if boolean(c["is_serving"]) {
				base = c
				break
			}
		}
	}
	endc := boolean(ca["is_endc"])
	extra := []M{}
	for _, car := range carriers {
		tech := car["tech"]
		var hit M
		if boolean(car["is_pcc"]) {
			for _, ec := range cells {
				rat := integer(ec["rat"])
				kind := "LTE"
				if in(rat, 8, 10, 11, 12) || (rat == 13 && integer(ec["arfcn"]) >= 100000) {
					kind = "NR"
				} else if in(rat, 2, 4, 5, 6) {
					kind = "UMTS"
				}
				sameCh := car["arfcn"] != nil && ec["arfcn"] == car["arfcn"]
				byPCI := car["pci"] != nil && ec["pci"] == car["pci"] && (car["arfcn"] == nil || sameCh)
				if kind == tech && (byPCI || (boolean(ec["is_serving"]) && sameCh)) {
					hit = ec
					if endc && tech == "NR" {
						ec["is_serving"] = true
					}
					break
				}
			}
		}
		nrEndc := endc && tech == "NR"
		if hit != nil {
			hit["ca_role"], hit["ca_state"], hit["is_scc"] = "PCC", car["dl_state"], false
			if nrEndc {
				hit["ca_role"] = "NR PCC"
			}
			for _, k := range ecellFromCar {
				hit[k] = car[k]
			}
			if b := str(hit["band"]); b == "-" || b == "" || b == "NR" || b == "3G" || strings.Contains(b, "/") {
				hit["band"] = car["band"]
			}
			for _, k := range []string{"freq_mhz", "rsrp", "rsrq", "sinr"} {
				if hit[k] == nil || (k == "sinr" && tech == "LTE" && car[k] != nil) {
					hit[k] = car[k]
				}
			}
			continue
		}
		role := str(car["role"])
		if nrEndc {
			role = "NR " + role
		}
		row := M{
			"is_serving": boolean(car["is_pcc"]) || integer(car["dl_state"]) == 2, "is_scc": car["is_scc"],
			"ca_role": role, "ca_state": car["dl_state"], "cell_id": "", "enb_id": nil, "sector_id": nil, "tac": "",
			"mcc": base["mcc"], "mnc": base["mnc"], "plmn": base["plmn"], "operator": base["operator"],
			"signal_source": "edmfapp",
		}
		for _, k := range []string{"rat", "rat_name", "pci", "arfcn", "band", "freq_mhz", "rsrp", "rsrq", "sinr"} {
			row[k] = car[k]
		}
		for _, k := range ecellFromCar {
			row[k] = car[k]
		}
		extra = append(extra, row)
	}
	i := 0
	for i < len(cells) && boolean(cells[i]["is_serving"]) {
		i++
	}
	out := append([]M{}, cells[:i]...)
	return append(append(out, extra...), cells[i:]...)
}

func (m *Modem) techBadge(ca, serving M) string {
	act, srv := -1, -1
	if m.ratActive != nil {
		act = integer(m.ratActive)
	}
	if serving != nil {
		srv = integer(serving["rat"])
	}
	has := func(set ...int) bool { return in(act, set...) || in(srv, set...) }
	switch {
	case boolean(ca["is_endc"]) || has(13):
		return "5G NSA (EN-DC)"
	case ca["nr_combo"] != "" || has(8, 10, 11, 12):
		return "5G SA"
	case ca["lte_combo"] != "" || has(7, 9, 14):
		if integer(ca["carrier_count"]) > 1 {
			return "4G+ CA"
		}
		return "4G LTE"
	case ca["umts_combo"] != "" || has(2, 4, 5, 6):
		switch act {
		case 6:
			return "3G HSPA+"
		case 4:
			return "3G HSDPA"
		case 5:
			return "3G HSUPA"
		}
		return "3G WCDMA"
	case has(0, 1, 3):
		if act == 3 {
			return "2G EDGE"
		}
		return "2G GSM"
	case m.ratActive == nil:
		return "--"
	}
	if n, ok := activeRatNames[act]; ok {
		return n
	}
	return "Sem serviço"
}

var peakSensors = []string{"soc_max", "nrpa_ntc", "ltepa_ntc", "md_5g", "md_4g", "md_rf", "rf_ntc", "soc_dram_ntc", "pmic", "wifi_2g", "wifi_5g"}
var gearNames = []string{"OFF", "LOW", "MID", "TURBO"}
var gearPct = []int{0, 35, 70, 100}

// fanStatus so le o estado; o controle da ventoinha continua com o firmware.
func (m *Modem) fanStatus(led, rpm string, th M) M {
	v := map[string]int{"FAN0": 1}
	seen := false
	for _, ln := range lines(led) {
		if g := reFan.FindStringSubmatch(strings.TrimSpace(ln)); g != nil {
			v[g[1]] = atoi(g[2])
			seen = true
		}
	}
	if seen {
		switch {
		case v["FAN0"] == 1:
			m.fanGear = 0
		case v["FAN1"] == 1 && v["FAN2"] == 0:
			m.fanGear = 1
		case v["FAN1"] == 0 && v["FAN2"] == 1:
			m.fanGear = 2
		default:
			m.fanGear = 3
		}
	}
	var speed, peak any
	if n := reNum.FindAllString(rpm, -1); len(n) > 0 {
		if x := atoi(n[len(n)-1]); x < 25000 {
			speed = x
		}
	}
	name, top := "", math.Inf(-1)
	for _, k := range peakSensors {
		if t, ok := toFloat(th[k]); ok && t > top {
			top, name, peak = t, k, t
		}
	}
	return M{
		"mode": "factory", "gear": m.fanGear, "gear_name": gearNames[m.fanGear], "pct": gearPct[m.fanGear],
		"rpm": speed, "peak_temp": peak, "peak_sensor": name, "boot_reapply": false,
		"emergency_override": false, "boost_active": false,
		"config": M{
			"mode": "factory", "manual_gear": 3, "temp_low": 55.0, "temp_mid": 65.0, "temp_turbo": 72.0,
			"hysteresis": 3.0, "boot_reapply": false,
		},
	}
}

// FanStatus devolve a ultima leitura conhecida, sem consultar o roteador.
func (m *Modem) FanStatus() M {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fanStatus("", "", m.thermals)
}
