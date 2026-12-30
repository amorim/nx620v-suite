package main

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func inStr(v string, xs ...string) bool {
	return slices.Contains(xs, v)
}

func TestV209T4RemovedAndAutoRevert(t *testing.T) {
	// 1. O script apply160 nao pode conter mais nenhum rastro de run_t4_primer nem fallback T4.
	if strings.Contains(svcScripts["apply160"], "run_t4_primer") || strings.Contains(svcScripts["apply160"], "E0_FALLBACK_T4") {
		t.Fatal("apply160 ainda contem codigo T4")
	}

	// 2. parseBase2 nunca reporta T4 como modo ativo; sinaliza legacy_t4=true para migracao/reversao.
	legacyRaw := "TMPFS=1\nPRIMED=1\nPRIMED_50=1\nE0_50=0\nE0_114=0\nLOCKED=0\nDCF=0\nSTATE=DONE\nDETAIL=mode=T4 ch=36\n[0x0197]:0x0d00\n"
	b := parseBase2(legacyRaw)
	if str(b["calibration_mode"]) != "NONE" || boolean(b["active"]) || !boolean(b["legacy_t4"]) {
		t.Fatalf("parseBase2 legado T4 inesperado: %+v", b)
	}

	// 3. E0 ativo continua sendo reportado como active=true e calibration_mode=E0.
	e0Raw := "TMPFS=1\nPRIMED=0\nE0_50=1\nE0_114=0\nLOCKED=0\nDCF=0\nSTATE=DONE\nDETAIL=mode=E0 ch=36\n[0x0197]:0x0d00\n"
	bE0 := parseBase2(e0Raw)
	if str(bE0["calibration_mode"]) != "E0" || !boolean(bE0["active"]) || boolean(bE0["legacy_t4"]) {
		t.Fatalf("parseBase2 E0 inesperado: %+v", bE0)
	}

	// 4. MigrateFromT4 remove flags legadas e reverte T4 para 80 MHz limpo quando E0 nao esta disponivel.
	var cmds []string
	var mu sync.Mutex
	sh := &funcRunner{fn: func(script string, _ time.Duration) (string, error) {
		mu.Lock()
		cmds = append(cmds, script)
		mu.Unlock()
		if strings.Contains(script, "TMPFS=1") {
			return legacyRaw, nil
		}
		if strings.Contains(script, "DISPATCH_REVERT_OK") {
			return "DISPATCH_REVERT_OK\n", nil
		}
		return "ok\n", nil
	}}
	st, err := openStore(filepath.Join(t.TempDir(), "cfg.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Set(map[string]string{"wifi_160_enforce": "1", "wifi_160_channel": "36"})
	w := NewWifi(NewModem(sh), nil, st)
	w.MigrateFromT4()

	all := strings.Join(cmds, "\n---\n")
	if !strings.Contains(all, "rm -f /tmp/nx620v_160_t4_primed") {
		t.Fatalf("MigrateFromT4 nao removeu flags T4 legadas:\n%s", all)
	}
	if !strings.Contains(all, "DISPATCH_REVERT_OK") {
		t.Fatalf("MigrateFromT4 nao despachou revert160 quando E0 falhou:\n%s", all)
	}
	if w.guardOn() {
		t.Fatal("MigrateFromT4 deveria desativar wifi_160_enforce apos reverter T4 sem E0")
	}

	// 5. apply160 falha explicitamente (sem fallback T4) quando E0 nao passa na guarda.
	if _, err := w.Apply160(36, true, "manual", true, false); err == nil || !strings.Contains(err.Error(), "E0") {
		t.Fatalf("apply160 deveria falhar claramente sem E0, obteve: %v", err)
	}
}

type funcRunner struct {
	fn func(script string, d time.Duration) (string, error)
}

func (f *funcRunner) Run(script string, d time.Duration) (string, error) {
	return f.fn(script, d)
}

type slMockDM struct {
	wanCfg  M
	failSet bool
	calls   []string
}

func (d *slMockDM) DM(oid, op string, f Fields) (M, error) {
	d.calls = append(d.calls, oid+":"+op+":"+string(toJSON(f.M())))
	if oid == "DEV2_LTE_WAN_CFG" && op == "go" {
		return M{"success": true, "errorcode": 0, "data": clone(d.wanCfg)}, nil
	}
	if d.failSet && op == "so" {
		return nil, errors.New("HTTP 415 session busy")
	}
	return M{"success": true, "errorcode": 0, "data": M{}}, nil
}

func (d *slMockDM) Session(fn func(dmFunc)) { fn(d.DM) }

func TestV209StarlinkExactRestorePDNAndEnbID(t *testing.T) {
	var shLog []string
	sh := &funcRunner{fn: func(script string, _ time.Duration) (string, error) {
		shLog = append(shLog, script)
		if strings.Contains(script, "AT+ERAT?") && strings.Contains(script, "AT+CGDCONT?") {
			return strings.Join([]string{
				`__ATB_0__`, `+ERAT: 13, 19, 19`, `OK`, `__ATE_0__`,
				`__ATB_1__`, `+E5GOPT: 5`, `OK`, `__ATE_1__`,
				`__ATB_2__`, `+EPBSEH: "0000009a","00000091","0000004500000000","000000000000000000002000"`, `OK`, `__ATE_2__`,
				`__ATB_3__`, `+EMMCHLCK: 0`, `OK`, `__ATE_3__`,
				`__ATB_4__`, `+COPS: 0,0,"VIVO",7`, `OK`, `__ATE_4__`,
				`__ATB_5__`, `+CEMODE: 2`, `OK`, `__ATE_5__`,
				`__ATB_6__`, `+CGDCONT: 0,"IPV4V6","zap.vivo.com.br","0.0.0.0",0,0`, `OK`, `__ATE_6__`,
			}, "\n"), nil
		}
		if strings.Contains(script, "__SL_IMS__") {
			return "__SL_IMS__\n1\n__SL_ROAM__\n0\n__SL_MDOG__\n412:S\n__SL_END__\n", nil
		}
		if strings.Contains(script, "AT+EPBSEH?") {
			return `+EPBSEH: "0000009a","00000091","0000004500000000","000000000000000000002000"` + "\nOK\n", nil
		}
		if strings.Contains(script, "__ATB_") {
			var sb strings.Builder
			for i := range strings.Count(script, `echo "__ATB_`) {
				sb.WriteString("__ATB_" + string(rune('0'+i)) + "__\nOK\n__ATE_" + string(rune('0'+i)) + "__\n")
			}
			return sb.String(), nil
		}
		if strings.Contains(script, "mtk_act_data_call") {
			return "FASTPATH_IF=ccmni2 V4=100.64.10.2 DNS=198.51.100.1 PDP=1\n", nil
		}
		return "OK\n", nil
	}}

	st, err := openStore(filepath.Join(t.TempDir(), "sl.json"))
	if err != nil {
		t.Fatal(err)
	}
	dm := &slMockDM{wanCfg: M{
		"networkPreferredModeSelected": "5G/4G",
		"roamingEnabled":               "0",
		"dataSwitchStatus":             "1",
	}}
	m := NewModem(sh)
	m.sleep = func(time.Duration) {}
	sl := NewStarlink(m, dm, st)

	// 1. Activate salva snapshot exato + ativa roaming em TR-181 + configura APN/CGDCONT + CGATT=1
	if _, err := sl.Activate(slCfg{
		Earfcn: 3425, PLMN: "72435", APN: "zap.vivo.com.br",
		IPv4Only: true, Force: false, FastPDN: true, PauseDog: true, Keep: true,
	}); err != nil {
		t.Fatalf("Activate falhou: %v", err)
	}
	if st.S("starlink_prev_state") == "" {
		t.Fatal("snapshot pre-Starlink nao foi persistido no Store")
	}
	actAll := strings.Join(shLog, "\n")
	if !strings.Contains(actAll, `mipc_wan_cli --apn_ia_set zap.vivo.com.br 1 1 2>&1; /usr/sbin/mobile_cli send_at_cmd 'AT+CGDCONT=0,"IP","zap.vivo.com.br"'`) {
		t.Fatalf("setApnIA nao encadeou mipc_wan_cli e AT+CGDCONT=0 com ';':\n%s", actAll)
	}
	if !strings.Contains(actAll, "sleep 2") || strings.Contains(actAll, "sleep 1.5") {
		t.Fatalf("atBatch deveria usar sleep inteiro (BusyBox), obteve:\n%s", actAll)
	}
	if !strings.Contains(actAll, "AT+CGATT=1") {
		t.Fatalf("Activate nao enviou AT+CGATT=1:\n%s", actAll)
	}
	if !strings.Contains(strings.Join(dm.calls, "\n"), `"roamingEnabled":"1"`) {
		t.Fatalf("Activate nao habilitou roamingEnabled=1 em DEV2_LTE_WAN_CFG: %v", dm.calls)
	}

	// 2. Process rastreia satelites por eNB ID (11201 -> handover -> 11205) e dispara PDN multi-camada ao registrar sem IP
	shLog = nil
	st1 := sl.Process(M{
		"reg_4g": 5, "ipv4": "",
		"lock": M{"enabled": true, "earfcn": 3425},
		"cells": []M{{
			"is_serving": true, "rat": 7, "plmn": "72435", "arfcn": 3425,
			"pci": 101, "enb_id": 11201, "cell_id": "002BC101", "rsrp": -108.0, "sinr": 2.5,
		}},
	})
	if st1["current_enb_id"] != 11201 {
		t.Fatalf("current_enb_id esperado 11201, obtido %v", st1["current_enb_id"])
	}
	pdnJoined := strings.Join(shLog, "\n")
	if !strings.Contains(pdnJoined, "/usr/bin/mtk_act_data_call zap.vivo.com.br 1 1 1") ||
		!strings.Contains(pdnJoined, "ip route replace default dev") ||
		!strings.Contains(pdnJoined, "MASQUERADE") ||
		!strings.Contains(pdnJoined, "/var/tmp/resolv.conf") ||
		strings.Contains(pdnJoined, "modem_pdn start") {
		t.Fatalf("triggerPDN deveria usar MIPC Fast-Path sem modem_pdn start:\n%s", pdnJoined)
	}

	// Handover para segundo satelite eNB 11205 ja com IPv4 ativo
	st2 := sl.Process(M{
		"reg_4g": 5, "ipv4": "100.64.10.2", "wan_iface": "ccmni2",
		"lock": M{"enabled": true, "earfcn": 3425},
		"cells": []M{{
			"is_serving": true, "rat": 7, "plmn": "72435", "arfcn": 3425,
			"pci": 205, "enb_id": 11205, "cell_id": "002BC502", "rsrp": -102.0, "sinr": 5.0,
		}},
	})
	if st2["current_enb_id"] != 11205 || !slices.Equal(st2["current_enb_ids"].([]int), []int{11201, 11205}) {
		t.Fatalf("handover eNB IDs inesperado: id=%v list=%v", st2["current_enb_id"], st2["current_enb_ids"])
	}

	// 3. Restore com target_rat vazio restaura EXATAMENTE ERAT=19, E5GOPT=5, EPBSEH custom, IPV4V6, e nao falha com HTTP 415 no TR-181!
	shLog = nil
	dm.failSet = true
	res, err := sl.Restore("")
	if err != nil {
		t.Fatalf("Restore falhou mesmo com TR-181 415 best-effort: %v", err)
	}
	if res["restored_exact"] != true || res["rat_code"] != 19 {
		t.Fatalf("Restore nao restaurou estado exato (esperado rat_code=19): %+v", res)
	}
	if st.S("starlink_prev_state") != "" {
		t.Fatal("starlink_prev_state deveria ser limpo apos Restore")
	}
	if len(shLog) < 2 {
		t.Fatalf("esperado lote AT seguido de shell restore, obteve %d chamadas", len(shLog))
	}
	atBatchCmd := shLog[0]
	shellRestoreCmd := shLog[1]
	for _, want := range []string{
		"AT+EMMCHLCK=0",
		`AT+EPBSEH="0000009a","00000091","0000004500000000","000000000000000000002000"`,
		"AT+E5GOPT=5",
		"AT+CEMODE=2",
		"AT+ERAT=19",
		`AT+CGDCONT=0,"IPV4V6","zap.vivo.com.br"`,
		"AT+CFUN=4",
		"sleep 2",
		"AT+CFUN=1",
	} {
		if !strings.Contains(atBatchCmd, want) {
			t.Errorf("Restore lote AT faltou %q:\n%s", want, atBatchCmd)
		}
	}
	if strings.Contains(atBatchCmd, "AT+ERAT=15") {
		t.Errorf("Restore NAO deveria forcar AT+ERAT=15 (5G Only)!")
	}
	if !strings.Contains(shellRestoreCmd, "set_roam_switch 0") || !strings.Contains(shellRestoreCmd, "ip -4 addr flush dev ccmni2") || !strings.Contains(shellRestoreCmd, "killall -CONT mobiledog") {
		t.Errorf("Restore shell nao limpou fast-path ccmni2, roaming=0 e mobiledog por ultimo:\n%s", shellRestoreCmd)
	}
	// Verifica passagem encerrada com eNB IDs salvos
	passes := sl.Passes()
	if len(passes) != 1 || !slices.Equal(passes[0].EnbIDs, []int{11201, 11205}) {
		t.Fatalf("historico de passagens sem EnbIDs corretos: %+v", passes)
	}
}

func TestV209FanDefaultCurve(t *testing.T) {
	st, err := openStore(filepath.Join(t.TempDir(), "fan.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := NewFan(NewModem(&funcRunner{fn: func(string, time.Duration) (string, error) { return "OK\n", nil }}), st)
	if f.Status()["mode"] != "curve" {
		t.Fatalf("esperado modo padrao curve, obtido %v", f.Status()["mode"])
	}
	// Reboot sem alteracao mantem curve ativo
	f.afterReboot()
	if f.Status()["mode"] != "curve" {
		t.Fatalf("afterReboot nao deveria desativar modo padrao curve, obtido %v", f.Status()["mode"])
	}
	// Escolha explicita de factory persiste mesmo apos reabrir Store
	if _, err := f.setMode(fanReq{Mode: "factory"}); err != nil {
		t.Fatal(err)
	}
	f2 := NewFan(NewModem(&funcRunner{fn: func(string, time.Duration) (string, error) { return "OK\n", nil }}), st)
	if f2.Status()["mode"] != "factory" {
		t.Fatalf("escolha explicita factory nao persistiu: %v", f2.Status()["mode"])
	}
}
