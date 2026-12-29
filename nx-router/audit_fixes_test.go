package main

import (
	"strings"
	"testing"
	"time"
)

func TestParseEcellLTEDoesNotUseCSQAsSINR(t *testing.T) {
	// Captura real do MediaTek T750 (NX620v) — 15 campos por celula:
	// [0]rat [1]cid [2]tac [3]mcc [4]mnc [5]pci [6]rsrp_idx [7]rsrq_idx [8]rsrp_q [9]rsrq_q [10]ta [11]csq/nr_sinr [12]0 [13]0 [14]arfcn
	// LTE servidora B3 (PCI 100, EARFCN 1350): col 11 = 18 (CSQ/RSSI, NAO SINR!)
	// LTE vizinha B3 (PCI 101, EARFCN 1350): col 11 = 15 (CSQ/RSSI, NAO SINR!)
	// 5G NR n78 (PCI 559, NR-ARFCN 646656): col 11 = 85 -> -23 + 85*0.5 = +19.5 dB (SINR real!)
	raw := `+ECELL: 3,7,"00123456","1234",724,03,100,51,11,-360,-58,18,18,0,0,1350,7,"FFFFFFFF","FFFF",724,03,101,32,8,-432,-72,,15,0,0,1350,11,"FFFFFFFF","FFFF",724,03,559,69,64,0,0,0,85,0,0,646656`
	cells := parseEcell(raw)
	if len(cells) != 3 {
		t.Fatalf("esperava 3 celulas, veio %d", len(cells))
	}
	if cells[0]["sinr"] != nil {
		t.Fatalf("LTE servidora no ECELL nao deve preencher SINR com CSQ, veio %v", cells[0]["sinr"])
	}
	if cells[0]["rsrp"] != -90.0 || cells[0]["rsrq"] != -14.5 {
		t.Fatalf("LTE servidora RSRP/RSRQ inesperados: rsrp=%v rsrq=%v", cells[0]["rsrp"], cells[0]["rsrq"])
	}
	if cells[1]["sinr"] != nil {
		t.Fatalf("LTE vizinha no ECELL nao deve ter SINR falso, veio %v", cells[1]["sinr"])
	}
	if cells[2]["sinr"] != 19.5 {
		t.Fatalf("5G NR deve continuar parseando SINR real (19.5), veio %v", cells[2]["sinr"])
	}

	// Ao mesclar com AT+EDMFAPP=6,10 (LTE PCC com SINR real = +6.5 dB),
	// a celula servidora LTE recebe o SINR real e a vizinha LTE permanece nil.
	ca := M{
		"carriers": []M{
			{"tech": "LTE", "role": "PCC", "is_pcc": true, "is_scc": false, "dl_state": 2, "rat": 7, "rat_name": "4G LTE", "pci": 100, "arfcn": 1350, "band": "B3", "freq_mhz": 1815.0, "rsrp": -89.0, "rsrq": -14.0, "sinr": 6.5},
		},
	}
	// Simula PCI 100 na celula servidora LTE para match direto no mergeCarriers
	cells[0]["pci"] = 100
	merged := mergeCarriers(cells, ca)
	if merged[0]["sinr"] != 6.5 {
		t.Fatalf("LTE servidora apos mergeCarriers deveria ter SINR real 6.5 dB do EDMFAPP, veio %v", merged[0]["sinr"])
	}
	if merged[1]["sinr"] != nil {
		t.Fatalf("LTE vizinha apos mergeCarriers deveria permanecer sinr=nil, veio %v", merged[1]["sinr"])
	}
}

type captureRunner struct {
	cmds []string
}

func (c *captureRunner) Run(script string, _ time.Duration) (string, error) {
	c.cmds = append(c.cmds, script)
	return "OK", nil
}

func TestMobileCLICommandsNoInvalidSubcommandPrefix(t *testing.T) {
	r := &captureRunner{}
	m := NewModem(r)
	m.now = func() time.Time { return time.Date(2026, 4, 29, 17, 0, 0, 0, time.UTC) }

	if _, err := m.simInfo(); err != nil {
		t.Fatalf("simInfo: %v", err)
	}
	if _, err := m.smsList(0); err != nil {
		t.Fatalf("smsList: %v", err)
	}
	if _, err := m.smsSend("+5511999990000", "teste"); err != nil {
		t.Fatalf("smsSend: %v", err)
	}
	for _, a := range [][2]string{{"dial", "*1052#"}, {"hangup", ""}, {"dtmf", "5"}} {
		if _, err := m.voice(a[0], a[1]); err != nil {
			t.Fatalf("voice(%s): %v", a[0], err)
		}
	}

	joined := strings.Join(r.cmds, "\n")
	for _, badPrefix := range []string{"mobile_cli sim ", "mobile_cli sms ", "mobile_cli voice "} {
		if strings.Contains(joined, badPrefix) {
			t.Fatalf("comando invalido encontrado: %q em:\n%s", badPrefix, joined)
		}
	}
	for _, want := range []string{
		"/usr/sbin/mobile_cli get_sim_stat 2>&1",
		"/usr/sbin/mobile_cli get_imsi 2>&1",
		"/usr/sbin/mobile_cli get_pin_times 2>&1",
		"/usr/sbin/mobile_cli read_sms 0 1 2>&1",
		"/usr/sbin/mobile_cli send_sms +5511999990000 teste 2026,04,29,17,00,00 2>&1",
		"/usr/sbin/mobile_cli voice_call '*1052#' 2>&1",
		"/usr/sbin/mobile_cli end_call 2>&1",
		"/usr/sbin/mobile_cli start_dtmf 5 2>&1",
		"/usr/sbin/mobile_cli stop_dtmf 2>&1",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("esperava comando %q, recebido:\n%s", want, joined)
		}
	}
}
