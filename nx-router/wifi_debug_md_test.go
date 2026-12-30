package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtractMtWifiABIAndSanitize(t *testing.T) {
	// Reuse our real AArch64 ET_REL kernel module to test ELF64 .modinfo, this_module, relocations, and __versions CRC parsing.
	koPath := filepath.Join("assets", "bin", "nx_precal_bridge.ko")
	abi := extractMtWifiABI(koPath)
	if abi.Error != "" {
		t.Fatalf("extractMtWifiABI failed: %s", abi.Error)
	}
	if !strings.HasPrefix(abi.Vermagic, "4.19.205") {
		t.Fatalf("unexpected vermagic: %q", abi.Vermagic)
	}
	if abi.ThisModuleSize != 896 || abi.NameOff != 24 || abi.InitOff != 368 || abi.ExitOff != 792 {
		t.Fatalf("unexpected this_module layout: size=%d name=%d init=%d exit=%d", abi.ThisModuleSize, abi.NameOff, abi.InitOff, abi.ExitOff)
	}
	if !abi.HasModversions || len(abi.Versions) != len(e0NeededKernelSyms) || len(abi.MissingVersions) != 0 {
		t.Fatalf("expected all %d kernel CRCs, got %d (missing=%v)", len(e0NeededKernelSyms), len(abi.Versions), abi.MissingVersions)
	}
	if abi.Versions["module_layout"] != "0x37269833" {
		t.Fatalf("unexpected module_layout CRC: %s", abi.Versions["module_layout"])
	}

	raw := "SSID1=MyHome5G\nWPAPSK1=SuperSecretPass123\nClient AA:BB:CC:11:22:33 -> 192.168.1.5 / 203.0.113.42\n"
	clean := sanitizeDebugText(raw)
	for _, secret := range []string{"MyHome5G", "SuperSecretPass123", "AA:BB:CC:11:22:33", "203.0.113.42"} {
		if strings.Contains(clean, secret) {
			t.Fatalf("sanitizeDebugText leaked %q in: %s", secret, clean)
		}
	}
	if !strings.Contains(clean, "192.168.1.5") || !strings.Contains(clean, "<MAC_1>") {
		t.Fatalf("expected LAN IP preserved and MAC anonymized, got: %s", clean)
	}
}

func TestRenderWifiDebugMarkdownAndRoute(t *testing.T) {
	sec := map[string]string{
		"PLAT":    "NX620v 1.0",
		"VEND":    "TP-Link",
		"UNAME":   "Linux nx620v 4.19.205 aarch64",
		"CPU":     "CUR=1800000 GOV=performance CORES=4",
		"HNAT":    "0",
		"IRQ":     "IRQ10_AFF=f QDISC=qdisc fq_codel",
		"NETSTAT": "tx_bytes=999999\ntx_dropped=12\ntx_errors=0\nrx_dropped=0",
		"MNT":     "tmpfs on /var/run/misc/misc_ro type tmpfs (rw)",
		"FLAGS":   "E0_50=0\nE0_114=0",
		"DLM": "rai0 mac:[0x00245698]:00000302\nrai0 mac:[0x0024569c]:00000004\n" +
			"rai0 mac:[0x002456a0]:00000008\nrai0 mac:[0x002456a4]:00000504\n" +
			"rai0 mac:[0x002456a8]:00000010\nrai0 mac:[0x002456ac]:00000020\n",
		"E2P_KEY": "0x0197 : 0x0d00\n0x0052 : 0x0092\n0x0190 : 0x0064",
		"STAT_PRE": "CurrentTemperature = 54\nTx success = 900\nTx fail count = 120, PER=11.8%\nRx success = 500\nRx with CRC = 5, PER=1.0%\nPhy_Reset_Cnt = 2",
		"STAT":     "CurrentTemperature = 55\nTx success = 1000\nTx fail count = 150, PER=13.0%\nRx success = 550\nRx with CRC = 6, PER=1.1%\nChannel Utilization = 12\nPhy_Reset_Cnt = 3",
		"MIB":      "Tx 20MHz Cnt = 0x0010\nTx 40MHz Cnt = 0x0010\nTx 80MHz Cnt = 0x0080\nTx 160MHz Cnt = 0x0020\nAMPDU Cnt = 0x0010\nAMPDU MPDU Cnt = 0x0100\nAMPDU MPDU PER = 14.5%\nTBF_HE:1 LDPC_HE:1 BA_WIN_SIZE:256/256 USER_RSSI:-62 USER_SNR:24",
		"THERM":    "soc_max=64500\nnrpa_ntc=55000",
		"FAN":      "FAN1 0 0 0 0 1\nRPM=2600",
		"DEVINFO":  "wdev(0)\nchannel : 36\ncen_ch1 : 50\nvht_bw : (2)\nbw : 20/40/80/160C\n",
		"MACTBL":   "11:22:33:44:55:66  1  HE_SU  80M  1S  MCS7  -68/-54  432M",
		"DAT":      "SSID1=PrivateHome\nWPAPSK1=TopSecret\nChannel=36\nHT_MpduDensity=0\nMuOfdmaDlEnable=0\nMuMimoDlEnable=0\nTxBurst=0\nDisableCalFree=0\n",
		"DAT0":     "SSID1=PrivateHome24\nWPAPSK1=TopSecret24\nChannel=6\nHT_BW=1\n",
	}
	guard := &e0GuardReport{
		Ready:          false,
		FallbackReason: "Driver mt_wifi.ko: hash divergente — firmware diferente",
		Checks: []e0GateCheck{
			{Gate: "Driver mt_wifi.ko", OK: false, Detail: "hash divergente"},
		},
		LiveABI: &mtWifiLiveABI{
			Vermagic:       "4.19.205 SMP mod_unload modversions aarch64",
			ThisModuleSize: 896,
			RefSHA256:      "deadbeef",
			Versions:       map[string]string{"module_layout": "0x37269833"},
		},
	}

	e2p := &eepromAudit{
		Source:     "/tmp/nx620v_misc_ro_orig/0x01A40000",
		SizeBytes:  32768,
		AnonSHA256: "cafebabe",
		BlockNonZ:  []string{"0x0000..0x0FFF: 1200/4096 B úteis"},
		HeaderDump: "0000: 15 79 00 00 00 00 00 00",
	}
	md := renderWifiDebugMarkdown(time.Date(2026, 12, 30, 5, 0, 0, 0, time.UTC), sec, guard, e2p)
	for _, want := range []string{
		"# NX620v Suite — Relatório Técnico Wi-Fi 5 GHz / 160 MHz & ABI E0",
		"E0 indisponível neste firmware — motivo: Driver mt_wifi.ko: hash divergente",
		"negociou apenas `80M`",
		"está em `1S`",
		"desequilíbrio de antenas (`Δ=14 dB`",
		"TX PER alto (`13.0%`)",
		"Delta instantâneo (~2 s)",
		"Distribuição TX BW (MIB)",
		"MIB Band 0",
		"WTBL",
		"Auditoria de EEPROM de Fábrica 32 KB",
		"anon_sha256=cafebabe",
		"soc_max=64500",
		`"module_layout": "0x37269833"`,
		"Channel=36",
		"Channel=6",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("expected markdown to contain %q", want)
		}
	}
	for _, secret := range []string{"PrivateHome", "PrivateHome24", "TopSecret", "TopSecret24", "11:22:33:44:55:66"} {
		if strings.Contains(md, secret) {
			t.Errorf("markdown leaked secret %q", secret)
		}
	}

	// Verify HTTP route returns text/markdown attachment
	_, _, h := newTest(t)
	req := httptest.NewRequest("GET", "/api/wifi/debug-report.md", nil)
	req.Header.Set("X-UI-Pin", testPIN)
	rec := httptest.NewRecorder()
	h.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/wifi/debug-report.md status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment;") || !strings.Contains(cd, ".md") {
		t.Fatalf("unexpected Content-Disposition: %q", cd)
	}
	if !strings.Contains(rec.Body.String(), "# NX620v Suite") {
		t.Fatalf("unexpected body prefix: %q", rec.Body.String()[:min(80, rec.Body.Len())])
	}
}
