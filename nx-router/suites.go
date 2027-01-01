package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Suites cobre hardware, switch, CPU, NAT, PDN, registros, energia e privacidade.
type Suites struct {
	m   *Modem
	api DataModel
	st  *Store

	restartUbus func()
	diagHub     *DiagHub
	mu          sync.Mutex // protege os tres campos abaixo
	reapplied   int
	lastAt      any
	lastActions []string
	raAutoFixed bool
}

func NewSuites(m *Modem, api DataModel, st *Store) *Suites {
	return &Suites{m: m, api: api, st: st, lastActions: []string{}}
}

var telemetryDaemons = strings.Fields("cwmp obuspa cloud-brd cloud_client cloud_https qoeStatisticsHandler")
var watchedDaemons = strings.Fields("ql_ril_service atcid mobile mobiledog thermal_engine thermal_core dnsmasq dhcpd dropbear telnetd " +
	"cwmp obuspa cloud-brd cloud_client cloud_https qoeStatisticsHandler upnpd ipsecVpn meshMonitor")

// daemonLines acha processos pelo nome exato do executavel.
func daemonLines(ps, name string) (out [][2]string) {
	for _, ln := range lines(ps) {
		p := strings.Fields(ln)
		if len(p) < 5 || !isDigits(p[0]) {
			continue
		}
		exe := strings.Trim(p[4], "[]")
		if exe[strings.LastIndex(exe, "/")+1:] == name {
			out = append(out, [2]string{p[0], p[3]})
		}
	}
	return
}

func daemonState(ps, name string, count bool) M {
	d := M{"name": name, "running": false, "paused": false, "pid": "", "state": "OFF"}
	l := daemonLines(ps, name)
	if len(l) > 0 {
		d["running"], d["paused"], d["pid"], d["state"] = true, strings.HasPrefix(strings.ToUpper(l[0][1]), "T"), l[0][0], l[0][1]
	}
	if count {
		d["count"] = len(l)
	}
	return d
}

var (
	reMainAnt = regexp.MustCompile(`MAIN ANT GPIO\(\d+\)=(\d)`)
	reDivAnt  = regexp.MustCompile(`DIV ANT GPIO\(\d+\)=(\d)`)
	reLedSw   = regexp.MustCompile(`led_switch=(\d)`)
	reHwLed   = regexp.MustCompile(`hw_led=(\d)`)
	reMirror  = regexp.MustCompile(`port_mirror\s*=\s*(\d)`)
	reNoHnat  = regexp.MustCompile(`disabling_hwnat=(\d)`)
	reDigits  = regexp.MustCompile(`(\d+)`)
)

func digitsOr(s string) any {
	if isDigits(s) {
		return atoi(s)
	}
	return nil
}

func mhz(khz string) any {
	if isDigits(khz) && atoi(khz) > 0 {
		return int(math.RoundToEven(float64(atoi(khz)) / 1000))
	}
	return nil
}

// ethtoolPort completa a porta 2.5G quando /proc nao informa o link.
func ethtoolPort(p M, raw string) {
	up, sp, dup := false, 0, any(nil)
	for _, ln := range lines(raw) {
		low := strings.ToLower(ln)
		switch {
		case strings.Contains(ln, "Link detected:"):
			up = strings.Contains(low, "yes")
		case strings.Contains(ln, "Speed:"):
			sp = atoi(find(reDigits, ln))
		case strings.Contains(ln, "Duplex:") && !strings.Contains(low, "unknown"):
			_, d, _ := strings.Cut(ln, ":")
			dup = strings.TrimSpace(d)
		}
	}
	if !up {
		return
	}
	p["up"], p["duplex"] = true, dup
	if sp > 0 {
		p["speed_mbps"], p["speed"], p["speed_short"] = sp, fmt.Sprintf("%dMb/s", sp), fmt.Sprintf("%dM", sp)
		if sp >= 2500 {
			p["speed_short"] = "2.5G"
		} else if sp >= 1000 {
			p["speed_short"] = "1G"
		}
	}
}

func (s *Suites) ensureRALifetime() (int, bool, error) {
	var lifetime int
	var fixed bool
	var outErr error
	s.api.Session(func(dm dmFunc) {
		r, err := dm("DEV2_RA_INTFSET", "go", Fields{{"stack", stack1}})
		if err != nil {
			outErr = err
			return
		}
		m := dataMap(r)
		raw := strings.TrimSpace(str(m["advDefaultLifetime"]))
		if raw == "" {
			raw = strings.TrimSpace(str(m["AdvDefaultLifetime"]))
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return
		}
		lifetime = n
		if n > 0 && n <= 30 {
			if _, serr := dm("DEV2_RA_INTFSET", "set", Fields{{"stack", stack1}, {"advDefaultLifetime", "180"}}); serr == nil {
				lifetime = 180
				fixed = true
				s.mu.Lock()
				s.raAutoFixed = true
				s.mu.Unlock()
				log.Printf("ipv6-ra: advDefaultLifetime ajustado automaticamente de %ds para 180s (DEV2_RA_INTFSET)", n)
			}
		}
	})
	return lifetime, fixed, outErr
}

func (s *Suites) overview() (M, error) {
	wan, mesh, dhcp, errs := M{}, M{}, []M{}, M{}
	var raLifetime *int
	s.api.Session(func(dm dmFunc) {
		if r, err := dm("DEV2_LTE_WAN_CFG", "go", Fields{{"stack", stack1}}); err != nil {
			errs["wan_cfg"] = err.Error()
		} else {
			wan = dataMap(r)
		}
		if r, err := dm("DEV2_DHCPV4_SRV_POOL_CLIENT", "gl", Fields{{"stack", stack0}}); err != nil {
			errs["dhcp_clients"] = err.Error()
		} else {
			dhcp = dataList(r)
		}
		if r, err := dm("DEV2_X_TP_EASYMESH", "go", Fields{{"stack", stack0}}); err != nil {
			errs["easymesh"] = err.Error()
		} else {
			mesh = dataMap(r)
		}
		if s.diagHub != nil {
			if r, err := dm("DEV2_RA_INTFSET", "go", Fields{{"stack", stack1}}); err == nil {
				m := dataMap(r)
				raw := strings.TrimSpace(str(m["advDefaultLifetime"]))
				if raw == "" {
					raw = strings.TrimSpace(str(m["AdvDefaultLifetime"]))
				}
				if n, err := strconv.Atoi(raw); err == nil {
					if n > 0 && n <= 30 {
						if _, serr := dm("DEV2_RA_INTFSET", "set", Fields{{"stack", stack1}, {"advDefaultLifetime", "180"}}); serr == nil {
							n = 180
							s.mu.Lock()
							s.raAutoFixed = true
							s.mu.Unlock()
							log.Printf("ipv6-ra: advDefaultLifetime ajustado automaticamente para 180s (DEV2_RA_INTFSET)")
						}
					}
					v := n
					raLifetime = &v
				}
			}
		}
	})
	raw, err := s.m.run(svcScripts["overview"], 15)
	if err != nil {
		return nil, err
	}
	sec := sections(raw, "S")
	cpu, conn := keyValues(sec("CPU")), keyValues(sec("CONN"))
	avail := []int{}
	for _, f := range strings.Fields(cpu["AFREQ"]) {
		if isDigits(f) {
			avail = append(avail, int(math.RoundToEven(float64(atoi(f))/1000)))
		}
	}
	count, top := digitsOr(conn["COUNT"]), digitsOr(conn["MAX"])
	var pct any
	if count != nil && top != nil && top != 0 {
		pct = roundN(float64(count.(int))/float64(top.(int))*100, 1)
	}
	kv := map[string]bool{}
	for _, ln := range lines(sec("ETH1")) {
		k, _, _ := strings.Cut(ln, ":")
		kv[strings.ToLower(strings.TrimSpace(k))] = true
	}
	ports := stabilizeEthPorts(parseEthPorts(sec("ETHPHY"), sec("ETHBR"), sec("ETH1")), nil, sysfsPortCarrier)
	e1 := ports[len(ports)-1]
	if !kv["link"] {
		ethtoolPort(e1, sec("ETH"))
	}
	link := func(p M) M {
		if p == nil || !boolean(p["up"]) {
			return M{"speed": nil, "duplex": nil, "link": false}
		}
		return M{"speed": p["speed"], "duplex": p["duplex"], "link": true}
	}
	var best M
	for _, p := range ports[:len(ports)-1] {
		if boolean(p["up"]) && (best == nil || integer(p["speed_mbps"]) > integer(best["speed_mbps"])) {
			best = p
		}
	}
	hnat := sec("HNAT")
	var hnatOn any
	if v := find(reNoHnat, hnat); v != "" {
		hnatOn = v == "0"
	}
	storage, seen := []M{}, map[string]bool{}
	for i, ln := range lines(sec("DF")) {
		p := strings.Fields(ln)
		if i == 0 || len(p) < 6 || !isDigits(p[1]) || !isDigits(p[2]) || !isDigits(p[3]) || seen[p[5]] {
			continue
		}
		seen[p[5]] = true
		mb := func(x string) float64 { return roundN(float64(atoi(x))/1024, 1) }
		storage = append(storage, M{"fs": p[0], "mount": p[5], "total_mb": mb(p[1]), "used_mb": mb(p[2]), "avail_mb": mb(p[3]), "use_pct": p[4]})
	}
	arp := []M{}
	for i, ln := range lines(sec("ARP")) {
		if p := strings.Fields(ln); i > 0 && len(p) >= 6 {
			arp = append(arp, M{"ip": p[0], "flags": p[2], "mac": p[3], "dev": p[5]})
		}
	}
	lanClients, lanCounts := s.buildUnifiedLanClients(arp, dhcp)
	s.mu.Lock()
	raFixed := s.raAutoFixed
	s.mu.Unlock()
	daemons := []M{}
	for _, d := range watchedDaemons {
		daemons = append(daemons, daemonState(sec("PS"), d, true))
	}
	w := M{}
	for _, k := range strings.Fields("dataSwitchStatus roamingEnabled imsSwitch NATEnabled bridgeModeSwitch antennaType networkPreferredModeSelected") {
		w[k] = wan[k]
	}
	govs := strings.Fields(cpu["AGOV"])
	if govs == nil {
		govs = []string{}
	}
	return M{
		"cpufreq":    M{"cur_mhz": mhz(cpu["CUR"]), "governor": cpu["GOV"], "available_governors": govs, "available_mhz": avail},
		"conntrack":  M{"count": count, "max": top, "pct": pct},
		"antenna":    M{"main_gpio": num(reMainAnt, sec("ANT")), "div_gpio": num(reDivAnt, sec("ANT")), "tr181_type": wan["antennaType"], "raw": sec("ANT")},
		"master_led": num(reLedSw, sec("ANT")), "wan_cfg": w, "easymesh": mesh,
		"ethernet": M{"eth0": link(best), "eth1": link(e1)}, "ethernet_ports": ports,
		"switch_rtl8367s": M{"hw_led": num(reHwLed, sec("SW")), "port_mirror": num(reMirror, sec("SW"))},
		"hwnat":           M{"enabled": hnatOn, "raw": hnat}, "power": readPowerTelemetry("/sys"), "hw_sensors": readHwSensors("/sys", nil, nil), "storage": storage, "mtd_slots": sec("MTD"),
		"arp": arp, "dhcp_clients": dhcp, "lan_clients": lanClients, "lan_client_counts": lanCounts,
		"ipv6_ra": M{"lifetime_sec": raLifetime, "auto_fixed": raFixed},
		"routes":  sec("ROUTE"), "daemons": daemons, "errors": errs,
	}, nil
}

// buildUnifiedLanClients cruza DHCP + ARP (br0) + tabela FDB do bridge (brctl showmacs br0)
// para listar clientes cabeados (eth0/eth1) e Wi-Fi (2.4G/5G) com hostname, IP, MAC e interface real.
func (s *Suites) buildUnifiedLanClients(arp, dhcp []M) ([]M, M) {
	macPort := map[string]string{}
	if runtime.GOOS == "linux" {
		portToIface := map[int]string{}
		if entries, err := os.ReadDir("/sys/class/net/br0/brif"); err == nil {
			for _, ent := range entries {
				b, err := os.ReadFile(filepath.Join("/sys/class/net/br0/brif", ent.Name(), "port_no"))
				if err != nil {
					continue
				}
				if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 0, 32); err == nil {
					portToIface[int(n)] = ent.Name()
				}
			}
		}
		if len(portToIface) > 0 {
			if out, err := exec.Command("brctl", "showmacs", "br0").Output(); err == nil {
				for _, ln := range lines(string(out)) {
					f := strings.Fields(ln)
					if len(f) >= 3 && strings.ToLower(f[2]) == "no" {
						if pno, err := strconv.Atoi(f[0]); err == nil {
							if ifc := portToIface[pno]; ifc != "" {
								macPort[strings.ToLower(f[1])] = ifc
							}
						}
					}
				}
			}
		}
	}

	classifyIface := func(ifc string) (medium, label string) {
		low := strings.ToLower(ifc)
		switch {
		case strings.HasPrefix(low, "eth1"):
			return "wired", "Cabo (2.5G)"
		case strings.HasPrefix(low, "eth"):
			return "wired", "Cabo (" + ifc + ")"
		case strings.HasPrefix(low, "rai"):
			return "wifi_5", "Wi-Fi 5 GHz"
		case strings.HasPrefix(low, "ra"):
			return "wifi_24", "Wi-Fi 2.4 GHz"
		case ifc != "":
			return "lan", ifc
		default:
			return "lan", "LAN"
		}
	}

	type entry struct {
		ip, mac, host, ifc, medium, label, source string
		active                                    bool
	}
	byKey := map[string]*entry{}
	order := []string{}
	addOrGet := func(mac, ip string) *entry {
		k := strings.ToLower(strings.TrimSpace(mac))
		if k == "" || k == "00:00:00:00:00:00" {
			k = strings.TrimSpace(ip)
		}
		if e, ok := byKey[k]; ok {
			if e.ip == "" && ip != "" {
				e.ip = ip
			}
			if e.mac == "" && mac != "" {
				e.mac = strings.ToLower(mac)
			}
			return e
		}
		e := &entry{ip: ip, mac: strings.ToLower(mac)}
		byKey[k] = e
		order = append(order, k)
		return e
	}

	for _, cl := range dhcp {
		ip := or(str(cl["IPAddress"]), str(cl["ipAddress"]))
		mac := strings.ToLower(or(str(cl["chaddr"]), str(cl["MACAddress"])))
		if ip == "" && mac == "" {
			continue
		}
		e := addOrGet(mac, ip)
		e.host = or(str(cl["X_TP_HostName"]), or(str(cl["hostName"]), str(cl["HostName"])))
		e.source = "dhcp"
		if ifc := macPort[e.mac]; ifc != "" {
			e.ifc = ifc
		}
	}
	for _, a := range arp {
		dev := str(a["dev"])
		if dev != "br0" && !strings.HasPrefix(dev, "eth") {
			continue
		}
		mac := strings.ToLower(str(a["mac"]))
		ip := str(a["ip"])
		flags := str(a["flags"])
		if mac == "" || mac == "00:00:00:00:00:00" || flags == "0x0" {
			continue
		}
		e := addOrGet(mac, ip)
		e.active = true
		if e.source == "dhcp" {
			e.source = "dhcp+arp"
		} else if e.source == "" {
			e.source = "arp"
		}
		if ifc := macPort[mac]; ifc != "" {
			e.ifc = ifc
		}
	}

	sort.Slice(order, func(i, j int) bool {
		a, b := byKey[order[i]], byKey[order[j]]
		if a.active != b.active {
			return a.active
		}
		return a.ip < b.ip
	})

	out := make([]M, 0, len(order))
	wired, wifi := 0, 0
	for _, k := range order {
		e := byKey[k]
		med, lbl := classifyIface(e.ifc)
		e.medium, e.label = med, lbl
		if med == "wired" {
			wired++
		} else if med == "wifi_24" || med == "wifi_5" {
			wifi++
		}
		out = append(out, M{
			"ip":           or(e.ip, "-"),
			"mac":          or(e.mac, "-"),
			"hostname":     e.host,
			"interface":    e.ifc,
			"medium":       e.medium,
			"medium_label": e.label,
			"active":       e.active,
			"source":       e.source,
		})
	}
	return out, M{"total": len(out), "wired": wired, "wifi": wifi}
}

var (
	reGov  = regexp.MustCompile(`(?m)^GOV=(.+)$`)
	reFreq = regexp.MustCompile(`(?m)^FREQ=(\d+)$`)
)

func validGovernor(g string) bool {
	switch g {
	case "conservative", "ondemand", "userspace", "powersave", "performance", "schedutil":
		return true
	}
	return false
}

func (s *Suites) setGovernor(gov string) (M, error) {
	g := strings.ToLower(strings.TrimSpace(gov))
	if !validGovernor(g) {
		return nil, bad("Governor inválido: %s", gov)
	}
	out, err := s.m.run("for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo "+g+` > $g 2>&1; done; echo "GOV=$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null)"; echo "FREQ=$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null)"`, 8)
	if err != nil {
		return nil, err
	}
	now := strings.TrimSpace(find(reGov, out))
	if now != g {
		return nil, fmt.Errorf("Governor '%s' não foi aplicado (atual: '%s').", g, or(now, "desconhecido"))
	}
	return M{"ok": true, "governor": now, "cur_mhz": mhz(find(reFreq, out)), "raw": out}, s.st.Set(map[string]string{"boot_cpu_governor": g})
}

func (s *Suites) setHwnat(on bool) (M, error) {
	v := bit(!on)
	out, err := s.m.run("echo "+v+" > /proc/hnat/disabling_hwnat 2>&1; cat /proc/hnat/disabling_hwnat 2>&1", 8)
	if err != nil {
		return nil, err
	}
	if g := find(reNoHnat, out); g != "" && g != v {
		return nil, fmt.Errorf("Falha ao alterar HWNAT (saída: %s).", strings.TrimSpace(out))
	}
	return M{"ok": true, "enabled": on, "raw": out}, s.st.Set(map[string]string{"boot_hwnat_enabled": bit(on)})
}

type switchReq struct {
	HwLed  *int `json:"hw_led"`
	Mirror *int `json:"port_mirror"`
	Master *int `json:"master_led"`
}

func (s *Suites) setSwitch(q switchReq) (M, error) {
	var c []string
	save := map[string]string{}
	add := func(v *int, path string) string {
		if v == nil {
			return ""
		}
		b := bit(*v != 0)
		c = append(c, "echo "+b+" > "+path+" 2>&1")
		return b
	}
	hw := add(q.HwLed, "/proc/rtl8367s/hw_led")
	add(q.Mirror, "/proc/rtl8367s/port_mirror")
	ml := add(q.Master, "/proc/tp_led_switch")
	if ml == "0" {
		c = append(c, `for f in /sys/class/leds/*/brightness; do [ -w "$f" ] && echo 0 > "$f" 2>/dev/null || true; done`)
	}
	if len(c) == 0 {
		return nil, bad("Nenhuma opção informada")
	}
	out, err := s.m.run(strings.Join(append(c, "cat /proc/rtl8367s/hw_led /proc/rtl8367s/port_mirror /proc/tp_led_switch 2>&1"), "; "), 8)
	if err != nil {
		return nil, err
	}
	for _, x := range []struct {
		want, name, key string
		re              *regexp.Regexp
	}{{hw, "hw_led", "boot_eth_led", reHwLed}, {ml, "tp_led_switch", "boot_master_led", reLedSw}} {
		if x.want == "" {
			continue
		}
		if g := find(x.re, out); g != "" && g != x.want {
			return nil, fmt.Errorf("Falha ao gravar %s=%s (saída: %s).", x.name, x.want, strings.TrimSpace(out))
		}
		save[x.key] = x.want
	}
	return M{"ok": true, "raw": out}, s.st.Set(save)
}

func (s *Suites) updateWan(up M) (M, error) {
	f := Fields{{"stack", stack1}}
	known := strings.Fields("antennaType dataSwitchStatus roamingEnabled imsSwitch NATEnabled bridgeModeSwitch")
	n := 0
	for _, k := range known {
		v, ok := up[k]
		if !ok {
			continue
		}
		n++
		if v == nil {
			continue
		}
		t := strings.TrimSpace(text(v))
		if b, isB := v.(bool); isB {
			t = bit(b)
		}
		if t != "0" && t != "1" {
			return nil, bad("Valor inválido para %s: '%s' (use '0' ou '1').", k, t)
		}
		f = append(f, Field{k, t})
	}
	if n != len(up) {
		return nil, bad("Campo WAN não permitido")
	}
	if len(f) == 1 {
		return nil, bad("Nenhum campo WAN válido informado")
	}
	return s.api.DM("DEV2_LTE_WAN_CFG", "so", f)
}

var reCSCON = regexp.MustCompile(`\+CSCON:\s*(?:\d+,)?(\d+)`)

func (s *Suites) pdnStatus() (M, error) {
	apn := or(reNotAPN.ReplaceAllString(s.st.S("starlink_apn"), ""), "zap.vivo.com.br")
	raw, err := s.m.run(strings.Replace(svcScripts["pdn"], "@APN@", shArg(`{"apn":"`+apn+`"}`), 1), 15)
	if err != nil {
		return nil, err
	}
	sec := sections(raw, "P")
	rrc := map[string]string{"": "UNKNOWN", "1": "CONNECTED"}
	state, ok := rrc[find(reCSCON, sec("CSCON"))]
	if !ok {
		state = "IDLE"
	}
	return M{
		"rrc_state": state, "cscon": cleanAT(sec("CSCON")), "cemode": cleanAT(sec("CEMODE")), "cgdcont": cleanAT(sec("CGDCONT")),
		"cgact": cleanAT(sec("CGACT")), "cgpaddr": cleanAT(sec("CGPADDR")), "ims": sec("IMS"), "data_call": sec("DATA"), "ubus_pdn": sec("UBUS"),
	}, nil
}

func (s *Suites) pdnAction(action, apn string, ipType int) (M, error) {
	if !inRange(ipType, 1, 3) {
		return nil, bad("ip_type deve ser 1 (IPv4), 2 (IPv6) ou 3 (IPv4v6).")
	}
	var cmd string
	switch action {
	case "start":
		c, err := pdnStart(apn, ipType)
		if err != nil {
			return nil, err
		}
		cmd = c
	case "stop", "status":
		a, err := cleanAPN(apn)
		if err != nil {
			return nil, err
		}
		cmd = "/bin/ubus call modem_pdn " + action + " " + shArg(`{"apn": "`+a+`"}`) + " 2>&1"
	case "data_act":
		cmd = "mipc_wan_cli --data_call_act 2>&1"
	case "data_deact":
		cmd = "mipc_wan_cli --data_call_deact 2>&1"
	default:
		return nil, bad("Ação PDN inválida: %s", action)
	}
	out, err := s.m.run(cmd, 12)
	return M{"cmd": cmd, "output": out}, err
}

func (s *Suites) setCemode(mode int) (M, error) {
	if !inRange(mode, 0, 3) {
		return nil, bad("CEMODE deve ser 0, 1, 2 ou 3")
	}
	o, err := s.m.at(fmt.Sprintf("AT+CEMODE=%d", mode))
	return M{"output": o}, err
}

// splitArgs separa argumentos com as regras de aspas do shell.
func splitArgs(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	has, q := false, rune(0)
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		c := r[i]
		switch {
		case q == 0 && (c == ' ' || c == '\t'):
			if has {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		case q == 0 && (c == '\'' || c == '"'):
			q, has = c, true
		case q != 0 && c == q:
			q = 0
		case c == '\\' && q != '\'':
			if i++; i >= len(r) {
				return nil, bad("Erro de sintaxe nos argumentos (escape sem caractere).")
			}
			if q == '"' && r[i] != '"' && r[i] != '\\' {
				cur.WriteRune('\\')
			}
			cur.WriteRune(r[i])
			has = true
		default:
			cur.WriteRune(c)
			has = true
		}
	}
	if q != 0 {
		return nil, bad("Erro de sintaxe nos argumentos (aspas desbalanceadas).")
	}
	if has {
		out = append(out, cur.String())
	}
	return out, nil
}

func (s *Suites) cli(suite, args string) (M, error) {
	const path = "export PATH=/sbin:/usr/sbin:/bin:/usr/bin; "
	args = strings.TrimSpace(args)
	cmd, shown := "", args
	switch suite {
	case "shell":
		if args == "" {
			return nil, bad("Comando shell vazio")
		}
		cmd = args
	case "mipc_wan_cli", "mobile_cli", "ubus", "iwpriv", "hwnat", "ethtool", "tc", "iptables", "thermal_intf", "nvram_test":
		if strings.ContainsAny(args, ";&|`$><\r\n\x00") {
			return nil, bad("Argumentos de suíte dedicada não permitem metacaracteres de shell (;, |, &, $, `, <, >). Use a suíte 'shell' explicitamente se precisar de pipes/redirecionamentos.")
		}
		a, err := splitArgs(args)
		if err != nil {
			return nil, err
		}
		for i := range a {
			a[i] = shArg(a[i])
			if a[i] == "" {
				a[i] = "''"
			}
		}
		bin := suite
		if suite == "mobile_cli" {
			bin = "/usr/sbin/mobile_cli"
		}
		cmd, shown = strings.TrimSpace(bin+" "+strings.Join(a, " ")), strings.TrimSpace(suite+" "+args)
	default:
		return nil, bad("Suite não permitida: %s", suite)
	}
	out, err := s.m.run(path+cmd+" 2>&1", 25)
	return M{"suite": suite, "cmd": shown, "output": or(out, "(sem saída)")}, err
}

// --- Privacidade ---

var privacyOIDs = []string{"DEV2_MANAGEMENT_SERVER", "FW_CHECK", "FW_AUTO_UPGRADE", "FW_FORCE_UPGRADE", "DEV2_BULKDATA"}
var privacyFields = map[string][]string{"DEV2_MANAGEMENT_SERVER": {"enableCWMP", "periodicInformEnable", "upgradesManaged"}}

func fieldsOf(oid string) []string {
	if f := privacyFields[oid]; f != nil {
		return f
	}
	return []string{"enable"}
}

func (s *Suites) readPrivacy() (map[string]M, M) {
	snap, errs := map[string]M{}, M{}
	s.api.Session(func(dm dmFunc) {
		for _, oid := range privacyOIDs {
			r, err := dm(oid, "go", Fields{{"stack", stack0}})
			_, isMap := r["data"].(map[string]any)
			switch {
			case err != nil:
				errs[oid] = err.Error()
			case truthy(r["success"]) && isMap:
				snap[oid] = dataMap(r)
			default:
				errs[oid] = "errorcode=" + or(text(r["errorcode"]), "None")
			}
		}
	})
	return snap, errs
}

func isNxAcsURL(raw string) bool {
	u := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(u, "http://10.210.") || strings.HasPrefix(u, "https://10.210.")
}

func (s *Suites) privacy() (M, error) {
	tr, errs := s.readPrivacy()
	ps, err := s.m.run("ps 2>/dev/null", 8)
	if err != nil {
		return nil, err
	}
	d := []M{}
	for _, n := range telemetryDaemons {
		d = append(d, daemonState(ps, n, false))
	}
	ms := tr["DEV2_MANAGEMENT_SERVER"]
	out := M{
		"locked": s.st.S("privacy_locked") == "1", "has_backup": s.st.S("privacy_backup_json") != "",
		"tr181": M{
			"enableCWMP": ms["enableCWMP"], "periodicInformEnable": ms["periodicInformEnable"], "upgradesManaged": ms["upgradesManaged"], "cwmpURL": ms["URL"],
			"fwCheckEnable": tr["FW_CHECK"]["enable"], "fwAutoUpgradeEnable": tr["FW_AUTO_UPGRADE"]["enable"],
			"fwForceUpgradeEnable": tr["FW_FORCE_UPGRADE"]["enable"], "bulkDataEnable": tr["DEV2_BULKDATA"]["enable"],
		},
		"tr181_errors": errs, "daemons": d,
	}
	if isNxAcsURL(str(ms["URL"])) {
		out["acs_detected"] = true
	}
	return out, nil
}

func (s *Suites) signalDaemons(sig string) error {
	c := []string{}
	for _, d := range telemetryDaemons {
		c = append(c, "killall -"+sig+" "+d+" 2>/dev/null || true")
	}
	_, err := s.m.run(strings.Join(c, "; "), 8)
	return err
}

// writePrivacy grava os valores indicados; devolve o resultado de cada um.
func (s *Suites) writePrivacy(val map[string]map[string]string) (res M, all, any bool) {
	res, all = M{}, true
	s.api.Session(func(dm dmFunc) {
		for _, oid := range privacyOIDs {
			f := Fields{{"stack", stack0}}
			for _, k := range fieldsOf(oid) {
				if v, ok := val[oid][k]; ok {
					f = append(f, Field{k, v})
				}
			}
			if len(f) == 1 {
				continue
			}
			r, err := dm(oid, "so", f)
			if err != nil {
				res[oid], all = M{"success": false, "error": err.Error()}, false
				continue
			}
			ok := dmOK(r)
			res[oid] = M{"success": ok, "errorcode": r["errorcode"]}
			all, any = all && ok, any || ok
		}
	})
	return
}

func (s *Suites) privacyOff() (M, error) {
	cur, errs := s.readPrivacy()
	// So guarda a copia quando leu tudo: uma copia parcial restauraria valores inventados.
	if len(errs) == 0 && len(cur) == len(privacyOIDs) && s.st.S("privacy_backup_json") == "" {
		b := map[string]map[string]string{}
		for _, oid := range privacyOIDs {
			b[oid] = map[string]string{}
			for _, k := range fieldsOf(oid) {
				if v := cur[oid][k]; v != nil {
					b[oid][k] = text(v)
				}
			}
		}
		if err := s.st.Set(map[string]string{"privacy_backup_json": string(toJSON(b))}); err != nil {
			return nil, err
		}
	}
	acsPreserved := isNxAcsURL(str(cur["DEV2_MANAGEMENT_SERVER"]["URL"]))
	off := map[string]map[string]string{}
	for _, oid := range privacyOIDs {
		off[oid] = map[string]string{}
		for _, k := range fieldsOf(oid) {
			off[oid][k] = "0"
		}
	}
	if acsPreserved {
		// Preserva enableCWMP=1 para o gatilho autonomo de boot do nx-acs (periodicInformEnable e upgradesManaged continuam 0).
		off["DEV2_MANAGEMENT_SERVER"]["enableCWMP"] = "1"
	}
	res, all, some := s.writePrivacy(off)
	if err := s.signalDaemons("STOP"); err != nil {
		return nil, err
	}
	if some {
		if err := s.st.Set(map[string]string{"privacy_locked": "1"}); err != nil {
			return nil, err
		}
	}
	st, err := s.privacy()
	resOut := M{"ok": all, "action": "disabled", "backup_read_errors": errs, "tr181_results": res, "status": st}
	if acsPreserved {
		resOut["acs_preserved"] = true
	}
	return resOut, err
}

func (s *Suites) privacyRevert() (M, error) {
	back := map[string]map[string]string{}
	if raw := s.st.S("privacy_backup_json"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &back)
	}
	if len(back) == 0 {
		back = map[string]map[string]string{
			"DEV2_MANAGEMENT_SERVER": {"enableCWMP": "1", "periodicInformEnable": "1", "upgradesManaged": "0"},
			"FW_CHECK":               {"enable": "1"}, "FW_AUTO_UPGRADE": {"enable": "0"}, "FW_FORCE_UPGRADE": {"enable": "1"}, "DEV2_BULKDATA": {"enable": "0"},
		}
	}
	res, all, _ := s.writePrivacy(back)
	if err := s.signalDaemons("CONT"); err != nil {
		return nil, err
	}
	if all {
		if err := s.st.Set(map[string]string{"privacy_locked": "0"}); err != nil {
			return nil, err
		}
	}
	st, err := s.privacy()
	return M{"ok": all, "action": "reverted", "tr181_results": res, "status": st}, err
}

// --- Reaplicacao apos reinicio ---

func (s *Suites) bootStatus() M {
	s.mu.Lock()
	defer s.mu.Unlock()
	return M{
		"enabled": s.st.S("boot_reapply_enabled") == "1",
		"saved": M{
			"cpu_governor": s.st.S("boot_cpu_governor"), "hwnat_enabled": s.st.S("boot_hwnat_enabled"), "eth_led": s.st.S("boot_eth_led"),
			"master_led": s.st.S("boot_master_led"), "privacy_locked": s.st.S("privacy_locked") == "1",
		},
		"reapply_count": s.reapplied, "last_reapply_at": s.lastAt, "last_reapplied_at": s.lastAt, "last_actions": s.lastActions,
	}
}

func (s *Suites) setBoot(on bool) (M, error) {
	err := s.st.Set(map[string]string{"boot_reapply_enabled": bit(on)})
	return s.bootStatus(), err
}

func (s *Suites) applyBoot() (M, error) {
	acts, errs := []string{}, []string{}
	try := func(ok bool, label, name string, f func() error) {
		if !ok {
			return
		}
		if err := f(); err != nil {
			errs = append(errs, name+": "+err.Error())
		} else {
			acts = append(acts, label)
		}
	}
	valid := func(v string) bool { return v == "0" || v == "1" }
	gov, nat := strings.ToLower(strings.TrimSpace(s.st.S("boot_cpu_governor"))), s.st.S("boot_hwnat_enabled")
	eth, master := s.st.S("boot_eth_led"), s.st.S("boot_master_led")
	try(validGovernor(gov), "cpu_gov="+gov, "cpu_gov", func() error { _, e := s.setGovernor(gov); return e })
	try(valid(nat), "hwnat="+nat, "hwnat", func() error { _, e := s.setHwnat(nat == "1"); return e })
	try(valid(eth), "eth_led="+eth, "eth_led", func() error { v := atoi(eth); _, e := s.setSwitch(switchReq{HwLed: &v}); return e })
	try(valid(master), "master_led="+master, "master_led", func() error { v := atoi(master); _, e := s.setSwitch(switchReq{Master: &v}); return e })
	try(s.st.S("privacy_locked") == "1", "telemetry_daemons=PAUSED", "privacy", func() error { return s.signalDaemons("STOP") })
	if len(acts) > 0 {
		s.mu.Lock()
		s.lastAt, s.lastActions = unixNow(s.m.now()), acts
		s.reapplied++
		s.mu.Unlock()
	}
	o := s.bootStatus()
	o["errors"], o["ok"] = errs, len(errs) == 0
	return o, nil
}

// --- Diagnostico, registros e energia ---

var (
	reTarget = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,252}$`)
	reIface  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
)

func (s *Suites) diag(tool, target, iface string, count int) (M, error) {
	t, i := strings.TrimSpace(target), strings.TrimSpace(iface)
	if !reTarget.MatchString(t) {
		return nil, bad("Destino inválido: '%s'. Use IP ou hostname válido (sem espaços/metacaracteres).", target)
	}
	if i != "" && !reIface.MatchString(i) {
		return nil, bad("Interface inválida: '%s'.", iface)
	}
	opt := func(f string) string {
		if i == "" {
			return ""
		}
		return f + " " + shArg(i) + " "
	}
	var cmd string
	switch tool {
	case "ping":
		cmd = fmt.Sprintf("ping -c %d -W 2 %s-- %s 2>&1", max(1, min(10, count)), opt("-I"), shArg(t))
	case "traceroute":
		cmd = "traceroute -m 15 -w 2 -n " + opt("-i") + "-- " + shArg(t) + " 2>&1"
	case "nslookup":
		cmd = "nslookup " + shArg(t) + " 2>&1"
	default:
		return nil, bad("Ferramenta de diagnóstico inválida: %s", tool)
	}
	out, err := s.m.run(cmd, 25)
	return M{"tool": tool, "target": t, "cmd": cmd, "output": out}, err
}

func (s *Suites) logs(source string, n int, filt string) (M, error) {
	n, filt = max(10, min(300, n)), strings.TrimSpace(filt)
	var re *regexp.Regexp
	if filt != "" {
		var err error
		if len(filt) > 160 || strings.ContainsAny(filt, "\r\n\x00") {
			return nil, bad("Filtro regex inválido.")
		}
		if re, err = regexp.Compile("(?i)" + filt); err != nil {
			return nil, bad("Expressão regular inválida no filtro de logs: %v", err)
		}
	}
	tail := func(l []string) string { return strings.Join(l[max(0, len(l)-n):], "\n") }
	switch source {
	case "dmesg", "logread":
		cmd := source + " 2>&1 | "
		if filt != "" {
			cmd += "grep -iE -- " + shArg(filt) + " | "
		}
		out, err := s.m.run(fmt.Sprintf("%stail -n %d", cmd, n), 12)
		return M{"source": source, "output": out}, err
	case "ubus_log":
	default:
		return nil, bad("Fonte de log inválida: %s", source)
	}
	raw, err := s.m.run(fmt.Sprintf(`/bin/ubus call log read '{"lines":%d,"stream":false,"oneshot":true}' 2>&1`, n), 12)
	if err != nil {
		return nil, err
	}
	var p struct{ Log []any }
	rows := []string{}
	if json.Unmarshal([]byte(raw), &p) == nil {
		if p.Log == nil {
			return M{"source": source, "output": raw}, nil
		}
		for _, e := range p.Log {
			ln := text(e)
			if m, ok := e.(map[string]any); ok {
				ln = strings.TrimSpace(fmt.Sprintf("[%s] (%s) %s", text(m["time"]), text(m["priority"]), text(m["msg"])))
			}
			if re == nil || re.MatchString(ln) {
				rows = append(rows, ln)
			}
		}
		return M{"source": source, "output": tail(rows)}, nil
	}
	if re == nil {
		return M{"source": source, "output": raw}, nil
	}
	for _, ln := range lines(raw) {
		if re.MatchString(ln) {
			rows = append(rows, ln)
		}
	}
	return M{"source": source, "output": tail(rows)}, nil
}

func (s *Suites) power(action string) (M, error) {
	one := map[string]string{"airplane_on": "AT+CFUN=4", "airplane_off": "AT+CFUN=1", "modem_reboot": "AT+CFUN=1,1"}
	if c, ok := one[action]; ok {
		o, err := s.m.at(c)
		r := M{"ok": true, "output": o}
		if action == "modem_reboot" {
			r["dispatched"] = true
		}
		return r, err
	}
	switch action {
	case "rf_cycle":
		o, err := s.m.atBatch([]string{"AT+CFUN=4", "AT+CFUN=1"}, map[int]float64{0: 1.5}, batchTime)
		return M{"ok": true, "output": o}, err
	case "clean_ubus": // nunca killall ubus: derrubaria as chamadas de dados do firmware
		if s.restartUbus != nil {
			s.restartUbus()
		}
		return M{"ok": true, "output": "Escuta de eventos do painel reiniciada com segurança."}, nil
	case "router_reboot":
		o, err := s.m.run("(sleep 1; reboot) >/dev/null 2>&1 & echo REBOOT_SCHEDULED", 6)
		return M{"ok": true, "dispatched": true, "output": or(strings.TrimSpace(o), "Reboot agendado!")}, err
	}
	return nil, bad("Ação de energia inválida: %s", action)
}

// --- Diag stream da MediaTek ---

var (
	reIPv4   = regexp.MustCompile(`\b(\d{1,3}(?:\.\d{1,3}){3})\b`)
	reListen = regexp.MustCompile(`\b(\d{1,3}(?:\.\d{1,3}){3}):(\d+)\b`)
	reAny6   = regexp.MustCompile(`:::(\d+)\b`)
	reDiagCf = regexp.MustCompile(`(?s)__CFG_START__\s*(.*?)__CFG_END__`)
)

func (s *Suites) diagStatus() (M, error) {
	raw, err := s.m.run(svcScripts["diagStatus"], 8)
	if err != nil {
		return nil, err
	}
	sec := sections(raw, "D")
	lan := or(find(reIPv4, sec("IP")), "192.168.1.1")
	var pid, port any
	lc, ip := false, ""
	for _, ln := range lines(sec("PS")) {
		if p := strings.Fields(ln); len(p) > 0 && strings.Contains(ln, "emdlogger1") && isDigits(p[0]) {
			pid = atoi(p[0])
		}
		lc = lc || strings.Contains(ln, "log_controld")
	}
	for _, ln := range lines(sec("NET")) {
		if g := reListen.FindStringSubmatch(ln); g != nil {
			if ip, port = g[1], atoi(g[2]); ip == "0.0.0.0" {
				ip = lan
			}
			break
		}
		if g := find(reAny6, ln); g != "" {
			ip, port = lan, atoi(g)
			break
		}
	}
	run, end := port != nil || pid != nil, ""
	if run {
		ip = or(ip, lan)
	}
	if port != nil {
		end = fmt.Sprintf("%s:%d", ip, port)
	}
	if s.diagHub != nil {
		if listening, pubPort, extCnt, up := s.diagHub.ProxyInfo(); listening && pubPort > 0 {
			end := fmt.Sprintf("%s:%d", lan, pubPort)
			return M{
				"running":      true,
				"listening":    true,
				"ip":           lan,
				"port":         pubPort,
				"pid":          pid,
				"log_controld": lc,
				"endpoint":     end,
				"multiplexed":  true,
				"clients":      extCnt,
				"upstream":     up,
			}, nil
		}
	}
	return M{"running": run, "listening": port != nil, "ip": ip, "port": port, "pid": pid, "log_controld": lc, "endpoint": end, "multiplexed": false, "clients": 0}, nil
}

func setOpt(cfg, key, val string) string {
	re := regexp.MustCompile(`(?m)^(\s*option\s+` + key + `\s+).*$`)
	if re.MatchString(cfg) {
		return re.ReplaceAllString(cfg, "${1}'"+val+"'")
	}
	return strings.TrimRight(cfg, "\n") + "\n\toption " + key + " '" + val + "'\n"
}

func (s *Suites) reattachDiagHub() {
	if s.diagHub == nil {
		return
	}
	st, err := s.diagStatus()
	if err != nil || !boolean(st["listening"]) {
		return
	}
	if str(st["ip"]) == "127.0.0.1" {
		if p, ok := st["port"].(int); ok && p > 1024 {
			pub := p - 1
			if p == 65534 {
				pub = 65535
			}
			_ = s.diagHub.StartProxy(pub, fmt.Sprintf("127.0.0.1:%d", p))
		}
	}
}

func (s *Suites) setDiag(on bool, port int) (M, error) {
	if !inRange(port, 1024, 65535) {
		return nil, bad("Porta TCP inválida (use 1024–65535)")
	}
	if !on {
		if s.diagHub != nil {
			s.diagHub.StopProxy()
		}
		if _, err := s.m.run(svcScripts["diagOff"], 10); err != nil {
			return nil, err
		}
		return s.diagStatus()
	}
	if s.diagHub != nil {
		s.diagHub.StopProxy()
	}
	raw, err := s.m.run(svcScripts["lanIP"], 5)
	if err != nil {
		return nil, err
	}
	lan := or(find(reIPv4, raw), "192.168.1.1")
	if raw, err = s.m.run(svcScripts["diagPrepare"], 10); err != nil {
		return nil, err
	}
	cfg := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(find(reDiagCf, raw))
	// Quando DiagHub esta disponivel, emdlogger1 escuta em loopback (porta interna)
	// e o DiagHub multiplexa a porta publica (ex.: 10001) para multiplos clientes sem conflito.
	bindIP, bindPort := lan, port
	if s.diagHub != nil {
		bindIP = "127.0.0.1"
		bindPort = diagInternalPort(port)
	}
	for _, o := range [][2]string{{"md_start", "1"}, {"md_save_mode", "4"}, {"md_log_ip", bindIP}, {"md_log_port", fmt.Sprint(bindPort)}} {
		cfg = setOpt(cfg, o[0], o[1])
	}
	if !strings.HasSuffix(cfg, "\n") {
		cfg += "\n"
	}
	if _, err := s.m.run("cat <<'__DIAG_CFG__' > /tmp/config_uci/system\n"+cfg+"__DIAG_CFG__\n/usr/bin/emdlogger1 >/dev/null 2>&1 &\nsleep 2\n/usr/bin/log_controld >/dev/null 2>&1 &", 12); err != nil {
		return nil, err
	}
	if s.diagHub != nil {
		upAddr := fmt.Sprintf("127.0.0.1:%d", bindPort)
		if perr := s.diagHub.StartProxy(port, upAddr); perr != nil {
			log.Printf("diaghub: falha ao abrir proxy na porta %d: %v", port, perr)
		}
	}
	st, err := s.diagStatus()
	for i := 0; i < 8 && err == nil && !boolean(st["listening"]); i++ {
		s.m.sleep(500 * time.Millisecond)
		st, err = s.diagStatus()
	}
	return st, err
}

var reBPF = regexp.MustCompile(`^[a-zA-Z0-9 .:()/=<>!_-]{1,200}$`)

// pcap captura pacotes por alguns segundos e devolve o arquivo, sem segurar os outros comandos.
func pcapScript(iface string, secs int, bpf, file string) (string, error) {
	if bpf = strings.TrimSpace(bpf); bpf != "" && !reBPF.MatchString(bpf) {
		return "", bad("Filtro BPF contém caracteres inválidos.")
	}
	if !reIface.MatchString(iface) {
		return "", bad("Interface inválida")
	}
	if bpf != "" {
		bpf = " " + shArg(bpf)
	}
	return fmt.Sprintf("/usr/sbin/tcpdump -i %s -c 5000 -s 0 -w %s%s >/dev/null 2>&1 &\nTPID=$!\nsleep %d\nkill -INT $TPID 2>/dev/null; sleep 1; kill -9 $TPID 2>/dev/null\n",
		shArg(iface), file, bpf, max(1, min(60, secs))), nil
}
