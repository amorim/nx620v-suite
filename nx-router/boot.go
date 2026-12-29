package main

import (
	"log"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// O kernel sorteia um identificador novo a cada boot: detecta reinicios sem gravar o uptime na flash.
func kernelBootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

// checkBoot roda uma vez, ao iniciar o painel.
func (s *Server) checkBoot() {
	id := s.bootID()
	if id == "" {
		return
	}
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		if f := strings.Fields(string(raw)); len(f) > 0 {
			up, _ := strconv.ParseFloat(f[0], 64)
			s.bootEp = int(time.Now().Unix()) - int(up)
		}
	}
	last := s.store.S("boot_id")
	if last == id {
		return
	}
	kv := map[string]string{"boot_id": id}
	if last == "" { // primeira execucao: nada a reaplicar
		kv["boot_dismissed"] = id
	} else {
		s.fan.afterReboot()
	}
	if err := s.store.Set(kv); err != nil {
		log.Print("registro do boot: ", err)
	}
}

func (s *Server) savedItems() []M {
	g, items := s.store.S, []M{}
	add := func(key, label, detail string) {
		items = append(items, M{"key": key, "label": label, "detail": detail})
	}
	if g("wifi_160_enforce") == "1" {
		add("wifi_160", "Wi-Fi 5 GHz 160 MHz", "Canal "+g("wifi_160_channel"))
	}
	for _, x := range [][2]string{{"rai0", "5"}, {"ra0", "2.4"}} {
		if v := g("boot_wifi_txp_" + x[0]); isDigits(v) && inRange(atoi(v), 1, 99) {
			add("wifi_txp_"+x[0], "Wi-Fi "+x[1]+" GHz Live TxP", v+"%")
		}
	}
	switch or(g("boot_fan_mode"), g("fan_mode")) {
	case "manual":
		add("fan", "Cooler / Ventoinha", "Manual ("+gearNames[max(0, min(3, atoi(g("fan_manual_gear"))))]+")")
	case "curve":
		add("fan", "Cooler / Ventoinha", "Curva ("+g("fan_temp_low")+"/"+g("fan_temp_mid")+"/"+g("fan_temp_turbo")+" °C)")
	}
	if v := g("boot_cpu_governor"); v != "" && v != "schedutil" {
		add("cpu_governor", "CPU Governor", v)
	}
	for _, x := range [][4]string{
		{"boot_hwnat_enabled", "hwnat", "HWNAT", "Desativado"}, {"boot_eth_led", "eth_led", "LEDs Ethernet", "Desligados"},
		{"boot_master_led", "master_led", "LED Principal", "Desligado"},
	} {
		if g(x[0]) == "0" {
			add(x[1], x[2], x[3])
		}
	}
	if g("privacy_locked") == "1" {
		add("privacy", "Privacidade / Telemetria", "Daemons externos pausados")
	}
	if g("boot_mimo_4g") == "2x2" {
		add("mimo_4g", "4G LTE MIMO", "2x2")
	}
	if n := len(s.savedBlocks()); n > 0 {
		add("rf_perf", "Capacidades Avançadas 5G/4G", strconv.Itoa(n)+" bloco(s) AT+ESBP · CFUN 4→1")
	}
	return items
}

func (s *Server) savedBlocks() map[string]bool {
	o := map[string]bool{}
	for _, id := range strings.Split(s.store.S("boot_rf_perf_blocks"), ",") {
		if slices.ContainsFunc(rfBlocks, func(b rfBlock) bool { return b.id == id }) {
			o[id] = true
		}
	}
	return o
}

func (s *Server) rebootPrompt() M {
	id, items := s.store.S("boot_id"), s.savedItems()
	return M{"pending": id != "" && id != s.store.S("boot_dismissed") && len(items) > 0, "reboot_detected": false,
		"boot_epoch": s.bootEp, "uptime_sec": nil, "items": items}
}

func (s *Server) dismissBoot() error {
	return s.store.Set(map[string]string{"boot_dismissed": s.store.S("boot_id")})
}

func (s *Server) applySaved(keys *[]string) (M, error) {
	done, errs := []string{}, M{}
	g := s.store.S
	zero := 0
	for _, it := range s.savedItems() {
		k := str(it["key"])
		if keys != nil && !slices.Contains(*keys, k) {
			continue
		}
		var r M
		var err error
		switch k {
		case "wifi_160":
			r, err = s.wifi.Apply160(s.wifi.guardChannel(), true, "boot_prompt", true, false)
		case "wifi_txp_rai0", "wifi_txp_ra0":
			i := strings.TrimPrefix(k, "wifi_txp_")
			r, err = s.wifi.TxPower(i, atoi(g("boot_wifi_txp_"+i)))
		case "fan":
			_, err = s.fan.setMode(fanReq{Mode: or(g("boot_fan_mode"), g("fan_mode"))})
		case "cpu_governor":
			_, err = s.sys.setGovernor(g("boot_cpu_governor"))
		case "hwnat":
			_, err = s.sys.setHwnat(false)
		case "eth_led":
			_, err = s.sys.setSwitch(switchReq{HwLed: &zero})
		case "master_led":
			_, err = s.sys.setSwitch(switchReq{Master: &zero})
		case "privacy":
			_, err = s.sys.privacyOff()
		case "mimo_4g":
			_, err = s.modem.setMimo("4g", "2x2")
		case "rf_perf":
			r, err = s.modem.applyRfPerf(s.savedBlocks(), true)
		}
		if err != nil {
			errs[k] = err.Error()
		} else if ok, has := r["ok"].(bool); has && !ok {
			errs[k] = "O roteador recusou: " + or(str(r["output"]), string(toJSON(r["errors"])))
		} else {
			done = append(done, k)
		}
	}
	if len(errs) == 0 { // com erro, o aviso continua para tentar de novo
		if err := s.dismissBoot(); err != nil {
			return nil, err
		}
	}
	return M{"ok": len(errs) == 0, "applied": done, "errors": errs, "reboot_prompt": s.rebootPrompt()}, nil
}

func (s *Server) bootAll() M {
	it := M{"system": s.store.S("boot_reapply_enabled") == "1", "wifi_160": s.wifi.guardOn(), "fan": s.store.S("fan_boot_reapply") == "1"}
	n := 0
	for v := range maps.Values(it) {
		if v == true {
			n++
		}
	}
	return M{"all_enabled": n == 3, "any_enabled": n > 0, "active_count": n, "total": 3, "items": it}
}

func (s *Server) guards(extra M) M {
	o := M{"boot_all": s.bootAll(), "boot_reapply": s.sys.bootStatus(), "wifi_160_guard": s.wifi.Guard(), "fan": s.fan.Status()}
	maps.Copy(o, extra)
	return o
}

// states sao os estados que acompanham toda leitura enviada a pagina.
func (s *Server) states() M {
	return M{
		"reboot_prompt": s.rebootPrompt(), "wifi_160_guard": s.wifi.Guard(), "boot_reapply": s.sys.bootStatus(), "boot_all": s.bootAll(),
		"starlink": s.sl.Status(), "recording_session_id": s.rec.Recording(),
	}
}

// revertAll devolve o roteador ao padrao do painel, preservando nome, senha e potencia do Wi-Fi.
func (s *Server) revertAll() M {
	steps := M{}
	step := func(name, detail string, f func() ([]string, error)) {
		warn, err := f()
		if err != nil {
			steps[name] = M{"ok": false, "error": err.Error()}
			return
		}
		o := M{"ok": len(warn) == 0, "detail": detail}
		if len(warn) > 0 {
			o["warnings"] = warn
		}
		steps[name] = o
	}
	wasSL := s.sl.Active()
	note := func(w *[]string, what string, r M, err error) {
		if err != nil {
			*w = append(*w, what+": "+err.Error())
		} else if ok, has := r["success"].(bool); has && !ok {
			*w = append(*w, what+": recusado pelo roteador (errorcode "+text(r["errorcode"])+")")
		}
	}
	step("boot_guards", "Todos os toggles pós-boot e Starlink desativados", func() ([]string, error) {
		err := s.sl.Deactivate()
		if err == nil {
			_, err = s.sys.setBoot(false)
		}
		if err == nil {
			_, err = s.wifi.SetGuard(false, nil)
		}
		if err == nil {
			_, err = s.fan.setBoot(false)
		}
		return nil, err
	})
	step("rf_modem", "Locks removidos, bandas/MIMO 4x4/5G Preferred/RF restaurados", func() (w []string, err error) {
		if _, err = s.modem.mobiledog("resume"); err != nil {
			return
		}
		if _, err = s.modem.unlockAll(s.api, "auto", true, false); err != nil {
			return
		}
		off := map[string]bool{}
		for _, b := range rfBlocks {
			off[b.id] = false
		}
		if r, err := s.modem.applyRfPerf(off, false); err != nil {
			w = append(w, "rf_perf_default: "+err.Error())
		} else if e, _ := r["errors"].([]string); len(e) > 0 {
			w = append(w, "rf_perf_default: "+strings.Join(e, "; "))
		}
		if _, err = s.modem.atBatch([]string{
			"AT+EGCELLLOCK=0", "AT+E5GOPT=7", `AT+EGMC=1,"rx_mimo_set",1,1,1,1,1,1`, `AT+ESBP=6,"SBP_NR_SA_RX_DOWNGRADE",0`,
			"AT+CEMODE=2", "AT+EFD=2,1", "AT+CFUN=4", "AT+CFUN=1",
		}, map[int]float64{6: 1.5}, batchTime); err != nil {
			return
		}
		s.modem.sleep(1500 * time.Millisecond)
		r, e := s.api.DM("DEV2_LTE_WAN_CFG", "so", Fields{{"stack", stack1}, {"networkPreferredModeSelected", "5G Preferred"},
			{"dataSwitchStatus", "1"}, {"roamingEnabled", "1"}, {"NATEnabled", "1"}, {"bridgeModeSwitch", "0"}, {"antennaType", "0"}})
		note(&w, "DEV2_LTE_WAN_CFG", r, e)
		if apn := s.store.S("starlink_apn"); wasSL && apn != "" {
			_, e := s.modem.setApnIA(apn, 3, 3)
			note(&w, "set_apn_ia", nil, e)
		}
		if len(w) == 0 {
			err = s.store.Set(map[string]string{"boot_mimo_4g": "", "boot_rf_perf_blocks": ""})
		}
		return
	})
	step("wifi", "2.4G/5G ligados, 5G em 80 MHz padrão e tmpfs EEPROM desmontado (SSID, senha e TxP preservados)", func() (w []string, err error) {
		for _, x := range [][2]string{{stack1, "Auto"}, {stack2, "80MHz"}} {
			r, e := s.api.DM(oid5Adt, "so", Fields{{"stack", x[0]}, {"primaryEnable", "1"}, {"bandwidth", x[1]}, {"autoChannel", "1"}})
			note(&w, "stack "+x[0], r, e)
		}
		_, e := s.wifi.Restore()
		note(&w, "restore_5g_eeprom", nil, e)
		_, err = s.modem.run("/usr/sbin/iwpriv rai0 set HtBw=1; /usr/sbin/iwpriv rai0 set VhtBw=1", 10)
		return
	})
	step("fan", "Cooler devolvido ao controle de fábrica (thermal_engine)", func() ([]string, error) {
		_, err := s.fan.setMode(fanReq{Mode: "factory"})
		return nil, err
	})
	step("hardware", "CPU schedutil, HWNAT ON, ETH LEDs ON, port_mirror OFF", func() ([]string, error) {
		on, off := 1, 0
		_, err := s.sys.setGovernor("schedutil")
		if err == nil {
			_, err = s.sys.setHwnat(true)
		}
		if err == nil {
			_, err = s.sys.setSwitch(switchReq{&on, &off, &on})
		}
		if err == nil {
			err = s.store.Set(map[string]string{"boot_cpu_governor": "", "boot_hwnat_enabled": "", "boot_eth_led": "", "boot_master_led": ""})
		}
		return nil, err
	})
	step("privacy", "Telemetria e daemons originais restaurados", func() (w []string, err error) {
		r, err := s.sys.privacyRevert()
		if err != nil {
			return nil, err
		}
		for k, v := range r["tr181_results"].(M) {
			if v := v.(M); !boolean(v["success"]) {
				w = append(w, k+": "+or(str(v["error"]), "recusado pelo roteador"))
			}
		}
		slices.Sort(w)
		_, err = s.sys.setDiag(false, 10001)
		return
	})
	ok := true
	for _, v := range steps {
		ok = ok && boolean(v.(M)["ok"])
	}
	return s.guards(M{"ok": ok, "steps": steps})
}
