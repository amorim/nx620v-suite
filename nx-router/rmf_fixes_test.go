package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseEcellTacDecimal(t *testing.T) {
	// 1 celula LTE com TAC hexadecimal C58F (50575 decimal)
	raw := `+ECELL: 1,7,"01A2B3C4","C58F","724","10",123,45,10,-360,-40,20,0,0,0,1850`
	cells := parseEcell(raw)
	if len(cells) != 1 {
		t.Fatalf("expected 1 cell, got %d", len(cells))
	}
	if got := str(cells[0]["tac"]); got != "C58F" {
		t.Fatalf("expected tac C58F, got %q", got)
	}
	if got := integer(cells[0]["tac_dec"]); got != 50575 {
		t.Fatalf("expected tac_dec 50575, got %v", cells[0]["tac_dec"])
	}
}

func TestParseCAUlcaActive(t *testing.T) {
	rawCA := "+EDMFAPP: 6,4,\"LTE PCC\",3,100,1850,5,5,2,1,2,3,0,0,10,15,12,0,0,12,0,50\n" +
		"+EDMFAPP: 6,4,\"LTE SCC1\",2,2,28,101,9460,3,3\n" +
		"+EDMFAPP: 6,4,\"LTE SCC2\",2,0,7,102,3100,5,0\n"
	ca := parseCA(rawCA, "")
	if !boolean(ca["is_ulca"]) {
		t.Fatalf("expected is_ulca=true, got %+v", ca)
	}
	if got := integer(ca["ul_carrier_count"]); got != 2 {
		t.Fatalf("expected ul_carrier_count=2, got %d", got)
	}
	if got := str(ca["ul_combo"]); got != "B3+B28" {
		t.Fatalf("expected ul_combo B3+B28, got %q", got)
	}
	if got, _ := toFloat(ca["active_ul_bw_mhz"]); got != 30 {
		t.Fatalf("expected active_ul_bw_mhz=30, got %v", ca["active_ul_bw_mhz"])
	}
}

func TestReadPowerTelemetrySysfs(t *testing.T) {
	root := t.TempDir()
	iio := filepath.Join(root, "bus", "iio", "devices", "iio_device0")
	if err := os.MkdirAll(iio, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(iio, "name"), []byte("mt635x-auxadc\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage0_BATADC_input"), []byte("3888\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage0_BATADC_raw"), []byte("23594\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage11_TSX_TEMP_input"), []byte("461\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage11_TSX_TEMP_raw"), []byte("8319\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage13_DCXO_TEMP_input"), []byte("1187\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage13_DCXO_TEMP_raw"), []byte("21613\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage5_CHIP_TEMP_input"), []byte("631\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage5_CHIP_TEMP_raw"), []byte("1438\n"), 0o644)
	// Pinos aterrados/nao conectados devem ser filtrados
	_ = os.WriteFile(filepath.Join(iio, "in_voltage17_TYPEL_input"), []byte("1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage17_TYPEL_raw"), []byte("22\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage18_DRDI_input"), []byte("1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage18_DRDI_raw"), []byte("22\n"), 0o644)

	// Reguladores (setpoint/VID) NAO devem aparecer na telemetria de valores lidos
	reg := filepath.Join(root, "class", "regulator", "regulator.5")
	_ = os.MkdirAll(reg, 0o755)
	_ = os.WriteFile(filepath.Join(reg, "name"), []byte("5_VBUCK1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(reg, "state"), []byte("enabled\n"), 0o644)
	_ = os.WriteFile(filepath.Join(reg, "microvolts"), []byte("856250\n"), 0o644)

	pwr := readPowerTelemetry(root)
	if !boolean(pwr["available"]) || !boolean(pwr["measured_only"]) {
		t.Fatalf("expected available+measured_only=true, got %+v", pwr)
	}
	if vsys, _ := toFloat(pwr["vsys_mv"]); vsys != 3888 {
		t.Fatalf("expected vsys_mv=3888, got %v", pwr["vsys_mv"])
	}
	if integer(pwr["vsys_raw"]) != 23594 {
		t.Fatalf("expected vsys_raw=23594, got %v", pwr["vsys_raw"])
	}
	chs, _ := pwr["channels"].([]M)
	if len(chs) != 4 {
		t.Fatalf("expected 4 measured ADC channels (vsys, tsx, dcxo, chip_temp), got %d: %+v", len(chs), chs)
	}
	if str(chs[0]["id"]) != "vsys" || str(chs[1]["id"]) != "tsx_crystal" || str(chs[2]["id"]) != "dcxo_osc" || str(chs[3]["id"]) != "pmic_die_adc" {
		t.Fatalf("unexpected channel order: %+v", chs)
	}
}

func TestReadHwSensorsAndHistory(t *testing.T) {
	root := t.TempDir()
	// IIO AUXADC
	iio := filepath.Join(root, "bus", "iio", "devices", "iio_device0")
	_ = os.MkdirAll(iio, 0o755)
	_ = os.WriteFile(filepath.Join(iio, "name"), []byte("mt635x-auxadc\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage0_BATADC_input"), []byte("3890\n"), 0o644)
	_ = os.WriteFile(filepath.Join(iio, "in_voltage11_TSX_TEMP_input"), []byte("460\n"), 0o644)

	// Thermal zone com trip points reais do kernel
	tz0 := filepath.Join(root, "class", "thermal", "thermal_zone0")
	_ = os.MkdirAll(tz0, 0o755)
	_ = os.WriteFile(filepath.Join(tz0, "type"), []byte("soc_max\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tz0, "temp"), []byte("57600\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tz0, "trip_point_0_type"), []byte("passive\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tz0, "trip_point_0_temp"), []byte("95000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tz0, "trip_point_1_type"), []byte("critical\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tz0, "trip_point_1_temp"), []byte("122000\n"), 0o644)

	// CPU residency (time_in_state)
	cpudir := filepath.Join(root, "devices", "system", "cpu", "cpufreq", "policy0", "stats")
	_ = os.MkdirAll(cpudir, 0o755)
	_ = os.WriteFile(filepath.Join(cpudir, "time_in_state"), []byte("500000 750\n2000000 250\n"), 0o644)
	_ = os.WriteFile(filepath.Join(cpudir, "total_trans"), []byte("42\n"), 0o644)
	_ = os.WriteFile(filepath.Join(filepath.Dir(cpudir), "scaling_cur_freq"), []byte("1387000\n"), 0o644)

	// PCIe endpoint MT7915
	pci := filepath.Join(root, "bus", "pci", "devices", "0000_01_00.0")
	_ = os.MkdirAll(pci, 0o755)
	_ = os.WriteFile(filepath.Join(pci, "vendor"), []byte("0x14c3\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pci, "device"), []byte("0x7915\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pci, "class"), []byte("0x00028000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pci, "current_link_speed"), []byte("5 GT/s\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pci, "current_link_width"), []byte("1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pci, "max_link_speed"), []byte("5 GT/s\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pci, "max_link_width"), []byte("1\n"), 0o644)

	hw := readHwSensors(root, M{"temp_c": 44.0}, M{"temp_c": 51.0})
	tzs, _ := hw["thermal_zones"].([]M)
	if len(tzs) != 3 {
		t.Fatalf("expected 3 thermal zones (soc_max + wifi_5g + wifi_2g), got %d", len(tzs))
	}
	if h, _ := toFloat(tzs[0]["headroom_c"]); h != 37.4 {
		t.Fatalf("expected soc_max headroom 37.4, got %v", tzs[0]["headroom_c"])
	}
	cpu, _ := hw["cpu_residency"].(M)
	states, _ := cpu["states"].([]M)
	if len(states) != 2 || states[0]["pct"] != 75.0 || states[1]["pct"] != 25.0 {
		t.Fatalf("unexpected cpu_residency: %+v", cpu)
	}
	pcie, _ := hw["pcie_links"].([]M)
	if len(pcie) != 1 || str(pcie[0]["label"]) != "MediaTek MT7915 Wi-Fi 6" || boolean(pcie[0]["degraded"]) {
		t.Fatalf("unexpected pcie_links: %+v", pcie)
	}

	// History & VSYS droop tracker
	hist := NewHwHistory(root, 10)
	hist.SampleSysfs(fPtr(51.0), iPtr(2400))
	_ = os.WriteFile(filepath.Join(iio, "in_voltage0_BATADC_input"), []byte("3872\n"), 0o644)
	hist.lastTS = 0
	hist.SampleSysfs(fPtr(52.0), iPtr(2500))
	pwr := hist.EnrichPower(readPowerTelemetry(root))
	if droop, _ := toFloat(pwr["vsys_droop_mv"]); droop != 18.0 {
		t.Fatalf("expected vsys_droop_mv=18.0, got %v", pwr["vsys_droop_mv"])
	}
	snap := hist.Snapshot()
	if integer(snap["count"]) != 2 {
		t.Fatalf("expected 2 history samples, got %v", snap["count"])
	}
	reset := hist.Reset()
	if integer(reset["count"]) != 1 {
		t.Fatalf("expected 1 fresh sample after reset, got %v", reset["count"])
	}
}

func TestWireGuardLanConflictAndHealthCheckFailover(t *testing.T) {
	if err := checkLanConflictV4("192.168.1.1/24", "192.168.1.0/24"); err == nil {
		t.Fatal("expected LAN subnet conflict error")
	}
	if err := checkLanConflictV4("10.66.66.1/24", "192.168.1.0/24"); err != nil {
		t.Fatalf("unexpected conflict error: %v", err)
	}

	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	sh := &wgMockShell{}
	w := NewWireGuard(sh, st, dir)
	w.eng = &fakeWGEngine{}
	w.healthInitialDelay = 15 * time.Millisecond
	w.healthInterval = 20 * time.Millisecond

	var probeOK atomic.Bool
	probeOK.Store(false)
	w.probeFn = func(localIPv4, dnsCSV string) bool {
		return probeOK.Load()
	}

	priv, _, _ := wgGenerateKeyPair()
	_, peerPub, _ := wgGenerateKeyPair()
	conf := "[Interface]\nPrivateKey = " + priv + "\nAddress = 10.77.77.2/32\nDNS = 1.1.1.1\n\n[Peer]\nPublicKey = " + peerPub + "\nEndpoint = 203.0.113.10:51820\nAllowedIPs = 0.0.0.0/0\n"
	reqTrue := true
	name := "HealthVPN"
	status, err := w.AddClientProfile(wgClientConfigReq{
		Conf:                  &conf,
		Name:                  &name,
		Connect:               &reqTrue,
		RequireTunnelInternet: &reqTrue,
	})
	if err != nil {
		t.Fatalf("AddClientProfile failed: %v", err)
	}
	defer w.Stop()

	cli := status["client"].(M)
	if str(cli["tunnel_health"]) != "probing" || boolean(cli["tunnel_routing_active"]) {
		t.Fatalf("expected initial probing with routing inactive, got health=%v active=%v", cli["tunnel_health"], cli["tunnel_routing_active"])
	}

	// Tunnel comes online -> routing activates
	probeOK.Store(true)
	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		c := w.Status()["client"].(M)
		if str(c["tunnel_health"]) == "ok" && boolean(c["tunnel_routing_active"]) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	c := w.Status()["client"].(M)
	if str(c["tunnel_health"]) != "ok" || !boolean(c["tunnel_routing_active"]) {
		t.Fatalf("expected tunnel_health=ok & routing active, got %v / %v", c["tunnel_health"], c["tunnel_routing_active"])
	}

	// Tunnel drops -> after 3 failures, fallback to WAN
	probeOK.Store(false)
	deadline = time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		c = w.Status()["client"].(M)
		if str(c["tunnel_health"]) == "fallback" && !boolean(c["tunnel_routing_active"]) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	c = w.Status()["client"].(M)
	if str(c["tunnel_health"]) != "fallback" || boolean(c["tunnel_routing_active"]) {
		t.Fatalf("expected fallback with routing inactive, got %v / %v", c["tunnel_health"], c["tunnel_routing_active"])
	}

	// Tunnel recovers -> routing re-activates automatically
	probeOK.Store(true)
	deadline = time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		c = w.Status()["client"].(M)
		if str(c["tunnel_health"]) == "ok" && boolean(c["tunnel_routing_active"]) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	c = w.Status()["client"].(M)
	if str(c["tunnel_health"]) != "ok" || !boolean(c["tunnel_routing_active"]) {
		t.Fatalf("expected auto-recovery to ok, got %v / %v", c["tunnel_health"], c["tunnel_routing_active"])
	}
}

func TestSanitizeImportedProfileStripsSecrets(t *testing.T) {
	p, err := sanitizeImportedProfile(importProfileReq{
		Schema:      profileExportSchema,
		Name:        "Perfil Campo",
		Description: "5G+4G otimizado",
		Config: M{
			"type": "profile",
			"radio": M{
				"rat":        "5g4g",
				"sa_enabled": true,
				"lte":        []any{"B1", "B3", "B28"},
				"nr":         []any{"N78"},
				"secret_key": "should-be-dropped",
			},
			"hardware": M{
				"fan_mode":      "curve",
				"cpu_governor":  "schedutil",
				"hwnat_enabled": true,
				"password":      "should-be-dropped",
			},
			"wifi": M{
				"wifi_160_enabled": false,
				"txp_5g":           75,
				"ssid_password":    "should-be-dropped",
			},
		},
	})
	if err != nil {
		t.Fatalf("sanitizeImportedProfile failed: %v", err)
	}
	env := exportProfileEnvelope(p)
	if str(env["schema"]) != profileExportSchema {
		t.Fatalf("unexpected schema: %v", env["schema"])
	}
	rawJSON := string(toJSON(env))
	if containsAny(rawJSON, "should-be-dropped", "secret_key", "ssid_password") {
		t.Fatalf("secrets were not stripped from imported profile: %s", rawJSON)
	}
}

func TestReadSysfsLEDs(t *testing.T) {
	root := t.TempDir()
	ledDir := filepath.Join(root, "class", "leds", "led_system_red")
	if err := os.MkdirAll(ledDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(ledDir, "brightness"), []byte("128\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ledDir, "max_brightness"), []byte("255\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ledDir, "trigger"), []byte("none [timer] heartbeat\n"), 0o644)

	leds := readSysfsLEDs(root)
	if len(leds) != 1 {
		t.Fatalf("expected 1 LED, got %d: %+v", len(leds), leds)
	}
	if str(leds[0]["name"]) != "led_system_red" || integer(leds[0]["brightness"]) != 128 || str(leds[0]["trigger"]) != "timer" {
		t.Fatalf("unexpected LED parsed: %+v", leds[0])
	}
}

type mockESBPRunner struct {
	vals map[string]int
	cmds []string
}

func (r *mockESBPRunner) Run(script string, _ time.Duration) (string, error) {
	reCmd := regexp.MustCompile(`__ATB_(\d+)__';?.*?send_at_cmd '([^']+)'|__ATB_(\d+)__"; /usr/sbin/mobile_cli send_at_cmd '([^']+)'`)
	var out strings.Builder
	for _, m := range reCmd.FindAllStringSubmatch(script, -1) {
		idx := m[1]
		cmd := m[2]
		if idx == "" {
			idx = m[3]
			cmd = m[4]
		}
		r.cmds = append(r.cmds, cmd)
		out.WriteString("__ATB_" + idx + "__\n")
		if sm := regexp.MustCompile(`AT\+ESBP=([5678]),"([^"]+)"(?:,(\d+))?`).FindStringSubmatch(cmd); sm != nil {
			op, name, valStr := sm[1], sm[2], sm[3]
			if op == "5" || op == "6" {
				v, _ := strconv.Atoi(valStr)
				r.vals[name] = v
				out.WriteString("OK\n")
			} else {
				out.WriteString(fmt.Sprintf("+ESBP: %d\nOK\n", r.vals[name]))
			}
		} else {
			out.WriteString("OK\n")
		}
		out.WriteString("__ATE_" + idx + "__\n")
	}
	return out.String(), nil
}

func TestRfPerfQamIncludesUl256Qam(t *testing.T) {
	runner := &mockESBPRunner{vals: map[string]int{
		"SBP_CHECK_DL256QAM_PLMN_TABLE":        1,
		"SBP_DISABLE_UL_256QAM":                1,
		"SBP_DISABLE_UL64QAM_WHEN_CA_DISABLED": 1,
	}}
	m := NewModem(runner)
	m.sleep = func(time.Duration) {}

	res, err := m.applyRfPerf(map[string]bool{"qam": true}, false)
	if err != nil {
		t.Fatalf("applyRfPerf(qam=true) error: %v", err)
	}
	if ok, _ := res["ok"].(bool); !ok {
		t.Fatalf("expected ok=true, got %+v", res)
	}
	if runner.vals["SBP_DISABLE_UL_256QAM"] != 0 {
		t.Fatalf("expected SBP_DISABLE_UL_256QAM=0, got %d", runner.vals["SBP_DISABLE_UL_256QAM"])
	}
	blocks := res["blocks"].(M)
	qam := blocks["qam"].(M)
	if active, _ := qam["active"].(bool); !active {
		t.Fatalf("expected qam block active=true, got %+v", qam)
	}
	flags := qam["flags"].(M)
	if _, exists := flags["SBP_DISABLE_UL_256QAM"]; !exists {
		t.Fatalf("expected SBP_DISABLE_UL_256QAM in qam flags: %+v", flags)
	}

	resOff, err := m.applyRfPerf(map[string]bool{"qam": false}, false)
	if err != nil {
		t.Fatalf("applyRfPerf(qam=false) error: %v", err)
	}
	if ok, _ := resOff["ok"].(bool); !ok {
		t.Fatalf("expected ok=true on revert, got %+v", resOff)
	}
	if runner.vals["SBP_DISABLE_UL_256QAM"] != 1 {
		t.Fatalf("expected SBP_DISABLE_UL_256QAM=1 on revert, got %d", runner.vals["SBP_DISABLE_UL_256QAM"])
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if len(sub) > 0 && len(s) >= len(sub) {
			for i := 0; i <= len(s)-len(sub); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
		}
	}
	return false
}
