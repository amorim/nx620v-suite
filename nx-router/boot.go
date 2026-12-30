package main

import (
	"context"
	"log"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	bootAutoApplyDelay = 4 * time.Second
	bootAutoRetryDelay = 12 * time.Second
)

// O kernel sorteia um identificador novo a cada boot: detecta reinicios sem gravar o uptime na flash.
func kernelBootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

// checkBoot roda uma vez, ao iniciar o painel. Retorna true quando detecta reinicio real do kernel.
func (s *Server) checkBoot() bool {
	id := s.bootID()
	if id == "" {
		return false
	}
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		if f := strings.Fields(string(raw)); len(f) > 0 {
			up, _ := strconv.ParseFloat(f[0], 64)
			s.bootEp = int(time.Now().Unix()) - int(up)
		}
	}
	last := s.store.S("boot_id")
	if last == id {
		return false
	}
	kv := map[string]string{"boot_id": id}
	rebooted := false
	if last == "" { // primeira execucao: nada a reaplicar
		kv["boot_dismissed"] = id
		kv["boot_wifi_160_skipped"] = ""
	} else {
		rebooted = true
		s.fan.afterReboot()
		if s.bootReapplyMode() == "off" {
			kv["boot_dismissed"] = id
			kv["boot_wifi_160_skipped"] = id
		} else {
			kv["boot_wifi_160_skipped"] = ""
		}
	}
	if err := s.store.Set(kv); err != nil {
		log.Print("registro do boot: ", err)
	}
	return rebooted
}

func (s *Server) bootReapplyMode() string {
	switch s.store.S("boot_reapply_mode") {
	case "auto", "prompt", "off":
		return s.store.S("boot_reapply_mode")
	}
	if s.store.S("acs_auto_reapply") == "0" {
		return "prompt"
	}
	return "auto"
}

func (s *Server) bootWifi160Skipped() bool {
	id := s.store.S("boot_id")
	return id != "" && s.store.S("boot_wifi_160_skipped") == id
}

func (s *Server) setBootReapplyMode(mode string) (M, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "auto" && mode != "prompt" && mode != "off" {
		return nil, bad("Modo pós-boot inválido (use auto, prompt ou off).")
	}
	kv := map[string]string{
		"boot_reapply_mode": mode,
		"acs_auto_reapply":  bit(mode == "auto"),
	}
	if mode == "off" {
		if id := s.store.S("boot_id"); id != "" && id != s.store.S("boot_dismissed") {
			kv["boot_dismissed"] = id
			kv["boot_wifi_160_skipped"] = id
		}
	}
	if err := s.store.Set(kv); err != nil {
		return nil, err
	}
	return M{"ok": true, "mode": mode, "reboot_prompt": s.rebootPrompt(), "acs": s.acsStatus()}, nil
}

func (s *Server) removeSavedItem(key string) (M, error) {
	var err error
	switch strings.TrimSpace(key) {
	case "wifi_160":
		_, err = s.wifi.SetGuard(false, nil)
	case "wifi_txp_rai0":
		err = s.store.Set(map[string]string{"boot_wifi_txp_rai0": ""})
	case "wifi_txp_ra0":
		err = s.store.Set(map[string]string{"boot_wifi_txp_ra0": ""})
	case "fan":
		err = s.store.Set(map[string]string{"boot_fan_mode": "none"})
	case "cpu_governor":
		err = s.store.Set(map[string]string{"boot_cpu_governor": ""})
	case "hwnat":
		err = s.store.Set(map[string]string{"boot_hwnat_enabled": ""})
	case "eth_led":
		err = s.store.Set(map[string]string{"boot_eth_led": ""})
	case "master_led":
		err = s.store.Set(map[string]string{"boot_master_led": ""})
	case "privacy":
		err = s.store.Set(map[string]string{"privacy_locked": "0"})
	case "mimo_4g":
		err = s.store.Set(map[string]string{"boot_mimo_4g": ""})
	case "rf_perf":
		err = s.store.Set(map[string]string{"boot_rf_perf_blocks": ""})
	case "wireguard":
		if s.wg != nil {
			_, err = s.wg.SetBootReapply(false)
		}
	case "ddns":
		if s.ddns != nil {
			err = s.ddns.DisableAll()
		}
	default:
		return nil, bad("Item pós-boot desconhecido: %s", key)
	}
	if err != nil {
		return nil, err
	}
	if len(s.savedItems()) == 0 {
		_ = s.dismissBoot()
	}
	return M{"ok": true, "removed": key, "reboot_prompt": s.rebootPrompt()}, nil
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
	fanBoot := g("boot_fan_mode")
	if fanBoot != "none" {
		switch or(fanBoot, g("fan_mode")) {
		case "manual":
			add("fan", "Cooler / Ventoinha", "Manual ("+gearNames[max(0, min(3, atoi(g("fan_manual_gear"))))]+")")
		case "curve":
			// Curva ja e o padrao: so lista no prompt de reinicio se houve configuracao explicita (boot_fan_mode).
			if fanBoot != "" {
				add("fan", "Cooler / Ventoinha", "Curva ("+g("fan_temp_low")+"/"+g("fan_temp_mid")+"/"+g("fan_temp_turbo")+" °C)")
			}
		}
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
	if s.wg != nil {
		if on, det := s.wg.BootSummary(); on {
			add("wireguard", "WireGuard VPN", det)
		}
	}
	if s.ddns != nil {
		if on, det := s.ddns.BootSummary(); on {
			add("ddns", "DDNS Dinâmico", det)
		}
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
	mode := s.bootReapplyMode()
	applying := s.bootAutoApplying.Load()
	id, items := s.store.S("boot_id"), s.savedItems()
	pending := id != "" && id != s.store.S("boot_dismissed") && len(items) > 0 && !applying && mode != "off"
	s.mu.Lock()
	lastRun := clone(s.bootLastRun)
	s.mu.Unlock()
	out := M{
		"pending":         pending,
		"reboot_detected": false,
		"boot_epoch":      s.bootEp,
		"uptime_sec":      nil,
		"mode":            mode,
		"applying":        applying,
		"items":           items,
		"last_run":        nil,
	}
	if len(lastRun) > 0 {
		out["last_run"] = lastRun
	}
	return out
}

// runAutoReapplyOnBoot reaplica automaticamente as configurações pessoais salvas
// após um reinício do kernel quando o modo pós-boot está em "auto" (padrão para todos),
// eliminando a necessidade de abrir a página web para confirmar.
func (s *Server) runAutoReapplyOnBoot(ctx context.Context) {
	id := s.store.S("boot_id")
	if id == "" || id == s.store.S("boot_dismissed") {
		return
	}
	mode := s.bootReapplyMode()
	if mode == "off" {
		_ = s.dismissBoot()
		return
	}
	if mode != "auto" {
		return
	}
	if len(s.savedItems()) == 0 {
		_ = s.dismissBoot()
		return
	}
	if !s.bootAutoApplying.CompareAndSwap(false, true) {
		return
	}
	defer s.bootAutoApplying.Store(false)

	sleepCtx := func(d time.Duration) bool {
		if d <= 0 {
			return ctx.Err() == nil
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}

	if !sleepCtx(bootAutoApplyDelay) {
		return
	}
	res, err := s.applySavedWithTrigger(nil, "auto")
	if err != nil {
		log.Printf("boot auto-reapply: erro interno: %v", err)
		return
	}
	if errsMap, _ := res["errors"].(M); len(errsMap) > 0 {
		firstApplied, _ := res["applied"].([]string)
		failed := make([]string, 0, len(errsMap))
		for k := range errsMap {
			failed = append(failed, k)
		}
		log.Printf("boot auto-reapply: falhas iniciais (%v), tentando novamente em %s", failed, bootAutoRetryDelay)
		if sleepCtx(bootAutoRetryDelay) {
			res2, err2 := s.applySavedWithTrigger(&failed, "auto")
			if err2 != nil {
				log.Printf("boot auto-reapply: erro na nova tentativa: %v", err2)
			} else {
				applied2, _ := res2["applied"].([]string)
				errs2, _ := res2["errors"].(M)
				merged := append(slices.Clone(firstApplied), applied2...)
				s.mu.Lock()
				s.bootLastRun = M{
					"ts":      unixNow(time.Now()),
					"trigger": "auto",
					"ok":      len(errs2) == 0,
					"applied": merged,
					"errors":  clone(errs2),
				}
				s.mu.Unlock()
				if len(errs2) > 0 {
					log.Printf("boot auto-reapply: itens ainda com erro após nova tentativa: %v", errs2)
				}
			}
		}
	} else {
		log.Printf("boot auto-reapply: configurações aplicadas automaticamente (%v)", res["applied"])
	}
	s.broadcastState("reboot")
	s.broadcastState("fan")
	s.broadcastState("wifi")
	s.broadcastState("hardware")
	s.broadcastState("wireguard")
}

func (s *Server) dismissBoot() error {
	id := s.store.S("boot_id")
	kv := map[string]string{"boot_dismissed": id}
	if s.wifi.guardOn() && id != "" {
		kv["boot_wifi_160_skipped"] = id
	}
	return s.store.Set(kv)
}

func (s *Server) applySaved(keys *[]string) (M, error) {
	return s.applySavedWithTrigger(keys, "manual")
}

func (s *Server) applySavedWithTrigger(keys *[]string, trigger string) (M, error) {
	done, errs := []string{}, M{}
	g := s.store.S
	zero := 0
	appliedWifi160 := false
	savedTxp5G := 0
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
			if err == nil {
				appliedWifi160 = true
			}
		case "wifi_txp_rai0", "wifi_txp_ra0":
			i := strings.TrimPrefix(k, "wifi_txp_")
			pct := atoi(g("boot_wifi_txp_" + i))
			if i == "rai0" {
				savedTxp5G = pct
			}
			r, err = s.wifi.TxPower(i, pct)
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
		case "wireguard":
			if s.wg != nil {
				err = s.wg.ApplyBoot()
			}
		case "ddns":
			if s.ddns != nil {
				s.ddns.poke()
			}
		}
		if err != nil {
			errs[k] = err.Error()
		} else if ok, has := r["ok"].(bool); has && !ok {
			errs[k] = "O roteador recusou: " + or(str(r["output"]), string(toJSON(r["errors"])))
		} else {
			done = append(done, k)
		}
	}
	// If 160 MHz calibration was dispatched asynchronously alongside a custom 5 GHz TxPower,
	// re-apply TxPower once /tmp/nx620v_160.lockdir finishes (since apply160 bounces rai0).
	if appliedWifi160 && inRange(savedTxp5G, 1, 99) {
		go func(pct int) {
			time.Sleep(4 * time.Second)
			deadline := time.Now().Add(180 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(lock160); err != nil {
					break
				}
				time.Sleep(3 * time.Second)
			}
			time.Sleep(2 * time.Second)
			_, _ = s.wifi.TxPower("rai0", pct)
		}(savedTxp5G)
	}
	s.mu.Lock()
	s.bootLastRun = M{
		"ts":      unixNow(time.Now()),
		"trigger": trigger,
		"ok":      len(errs) == 0,
		"applied": slices.Clone(done),
		"errors":  clone(errs),
	}
	s.mu.Unlock()
	if len(errs) == 0 { // com erro, o aviso continua para tentar de novo
		id := s.store.S("boot_id")
		kv := map[string]string{"boot_dismissed": id}
		if appliedWifi160 {
			kv["boot_wifi_160_skipped"] = ""
		} else if s.wifi.guardOn() && id != "" {
			kv["boot_wifi_160_skipped"] = id
		}
		if err := s.store.Set(kv); err != nil {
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
	o := M{
		"reboot_prompt": s.rebootPrompt(), "wifi_160_guard": s.wifi.Guard(), "boot_reapply": s.sys.bootStatus(), "boot_all": s.bootAll(),
		"starlink": s.sl.Status(), "recording_session_id": s.rec.Recording(),
	}
	if s.wg != nil {
		o["wireguard"] = s.wg.Summary()
	}
	if s.ddns != nil {
		o["ddns"] = s.ddns.WireGuardSummary()
	}
	return o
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
		if s.wg != nil {
			_, _ = s.wg.SetBootReapply(false)
			s.wg.Stop()
		}
		_ = s.store.Set(map[string]string{"boot_wifi_txp_rai0": "", "boot_wifi_txp_ra0": "", "boot_fan_mode": ""})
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
		}, map[int]float64{6: 2}, batchTime); err != nil {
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
