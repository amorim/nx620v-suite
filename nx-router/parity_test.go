package main

import (
	"compress/gzip"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Cada caso foi gravado do backend Python (tools/gen_parity.py). O Go precisa mandar ao roteador
// exatamente os mesmos comandos, na mesma ordem, e chegar ao mesmo resultado.

type step struct {
	Sh   string
	T    float64
	Out  json.RawMessage
	Err  *string
	Dm   string
	Op   string
	Data map[string]any
}

type parityCase struct {
	Svc, Fn         string
	Args            []json.RawMessage
	Settings, After map[string]string
	Err             *string
	Bad             bool
	Res             any
	Log             []step
}

type pyLog struct {
	log  []step
	i    int
	fail []string
}

func (r *pyLog) next(what string) (step, bool) {
	if r.i >= len(r.log) {
		r.fail = append(r.fail, "comando a mais: "+what)
		return step{}, false
	}
	r.i++
	return r.log[r.i-1], true
}

func firstDiff(a, b string) string {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	cut := func(s string) string { return s[max(0, n-60):min(len(s), n+120)] }
	return fmt.Sprintf("\n   go: %q\n   py: %q", cut(a), cut(b))
}

// normalizeLegacyMobileCLI traduz os comandos legados do backend Python (que tinham
// prefixos invalidos "sim"/"sms"/"voice" no mobile_cli do NX620v) para a sintaxe real.
func normalizeLegacyMobileCLI(sh string) string {
	sh = strings.ReplaceAll(sh, "/usr/sbin/mobile_cli sim ", "/usr/sbin/mobile_cli ")
	sh = strings.ReplaceAll(sh, "/usr/sbin/mobile_cli voice ", "/usr/sbin/mobile_cli ")
	if strings.HasPrefix(sh, "/usr/sbin/mobile_cli sms read_sms ") {
		sh = strings.Replace(sh, "/usr/sbin/mobile_cli sms read_sms ", "/usr/sbin/mobile_cli read_sms ", 1)
		sh = strings.Replace(sh, " 2>&1", " 1 2>&1", 1)
	}
	if strings.HasPrefix(sh, "/usr/sbin/mobile_cli sms send_sms ") {
		sh = strings.Replace(sh, "/usr/sbin/mobile_cli sms send_sms ", "/usr/sbin/mobile_cli send_sms ", 1)
		// clock fixo em TestParity = time.Unix(1_800_000_000, 0)
		ts := time.Unix(1_800_000_000, 0).Format("2006,01,02,15,04,05")
		sh = strings.Replace(sh, " 2>&1", " "+shArg(ts)+" 2>&1", 1)
	}
	// BusyBox do NX620v aceita apenas sleep inteiro.
	sh = strings.NewReplacer(
		"sleep 1.50", "sleep 2",
		"sleep 1.5", "sleep 2",
		"sleep 0.5", "sleep 1",
		"sleep 0.40", "sleep 1",
		"sleep 0.4", "sleep 1",
		"sleep 0.3", "sleep 1",
		"sleep 0.2", "sleep 1",
	).Replace(sh)
	return sh
}

var reParitySleep = regexp.MustCompile(`sleep ([0-9]+\.[0-9]+)`)

func normalizeLegacySleep(sh string) string {
	return reParitySleep.ReplaceAllStringFunc(sh, func(m string) string {
		f, err := strconv.ParseFloat(strings.TrimPrefix(m, "sleep "), 64)
		if err != nil {
			return m
		}
		return "sleep " + strconv.Itoa(max(1, int(math.Ceil(f))))
	})
}

func (r *pyLog) Run(script string, timeout time.Duration) (string, error) {
	s, ok := r.next(script[:min(len(script), 150)])
	if !ok {
		return "", errors.New("sem resposta")
	}
	if s.Sh != script && normalizeLegacySleep(normalizeLegacyMobileCLI(s.Sh)) != script {
		r.fail = append(r.fail, fmt.Sprintf("comando %d difere (py dm=%s): %s", r.i, s.Dm, firstDiff(script, s.Sh)))
	}
	if d := timeout.Seconds() - s.T; d > .01 || d < -.01 {
		r.fail = append(r.fail, fmt.Sprintf("comando %d: limite go=%v py=%vs", r.i, timeout, s.T))
	}
	if s.Err != nil {
		return "", errors.New(*s.Err)
	}
	var out string
	_ = json.Unmarshal(s.Out, &out)
	return out, nil
}

func (r *pyLog) DM(oid, op string, f Fields) (M, error) {
	s, ok := r.next("dm " + oid + ":" + op)
	if !ok {
		return nil, errors.New("sem resposta")
	}
	got := norm(f.M())
	if s.Data == nil {
		s.Data = map[string]any{}
	}
	if s.Dm != oid || s.Op != op || !reflect.DeepEqual(got, any(s.Data)) {
		r.fail = append(r.fail, fmt.Sprintf("chamada %d: go=%s:%s %v py=%s:%s %v %.60q", r.i, oid, op, got, s.Dm, s.Op, s.Data, s.Sh))
	}
	if s.Err != nil {
		return nil, errors.New(*s.Err)
	}
	var out M
	return out, json.Unmarshal(s.Out, &out)
}

func (r *pyLog) Session(f func(dmFunc)) { f(r.DM) }

func norm(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	var o any
	_ = json.Unmarshal(b, &o)
	return o
}

// pyDiff lista as diferencas por caminho, para o erro dizer onde olhar.
func pyDiff(path string, g, p any, out *[]string) {
	a, okA := g.(map[string]any)
	b, okB := p.(map[string]any)
	if okA && okB {
		for k := range b {
			if _, ok := a[k]; !ok {
				*out = append(*out, fmt.Sprintf("%s.%s falta no go (py=%.80v)", path, k, b[k]))
			}
		}
		for k, v := range a {
			if w, ok := b[k]; ok {
				pyDiff(path+"."+k, v, w, out)
			} else {
				*out = append(*out, fmt.Sprintf("%s.%s so no go (%.80v)", path, k, v))
			}
		}
		return
	}
	x, okA := g.([]any)
	y, okB := p.([]any)
	if okA && okB && len(x) == len(y) {
		for i := range x {
			pyDiff(fmt.Sprintf("%s[%d]", path, i), x[i], y[i], out)
		}
		return
	}
	if !reflect.DeepEqual(g, p) {
		*out = append(*out, fmt.Sprintf("%s: go=%.200v py=%.200v", path, g, p))
	}
}

type argv struct{ a []json.RawMessage }

func arg[T any](v argv, i int, def T) T {
	if i < len(v.a) {
		o := def
		if string(v.a[i]) == "null" {
			var zero T
			return zero
		}
		if err := json.Unmarshal(v.a[i], &o); err != nil {
			panic(err)
		}
		return o
	}
	return def
}

// telemetryFrom devolve aos campos os tipos que a coleta usa.
func telemetryFrom(x map[string]any) M {
	fix := func(v any) M {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		for k, v := range m {
			if f, ok := v.(float64); ok && f == float64(int(f)) {
				m[k] = int(f)
			}
		}
		return m
	}
	cells := []M{}
	for _, c := range x["cells"].([]any) {
		cells = append(cells, fix(c))
	}
	x = fix(x)
	x["cells"], x["lock"], x["serving"] = cells, fix(x["lock"]), fix(x["serving"])
	return x
}

func runCase(c parityCase, r *pyLog, m *Modem, st *Store) (any, error) {
	a := argv{c.Args}
	s := func(i int, d string) string { return arg(a, i, d) }
	n := func(i, d int) int { return arg(a, i, d) }
	b := func(i int, d bool) bool { return arg(a, i, d) }
	switch c.Svc {
	case "modem":
		switch c.Fn {
		case "lock_earfcn":
			rat := "4g"
			return m.lockEarfcn(earfcnReq{arg[*int](a, 0, nil), arg[*int](a, 1, nil), n(2, 7), n(3, 3), arg(a, 4, &rat), b(5, true)})
		case "lock_bands":
			return m.lockBands(bandsReq{arg[[]int](a, 0, nil), arg[[]int](a, 1, nil), arg[[]int](a, 2, nil), b(3, true)})
		case "unlock_all":
			return m.unlockAll(r, s(0, ""), b(1, true), b(2, true))
		case "set_rat":
			return m.setRat(r, s(0, ""), b(1, false), b(2, true))
		case "set_5g_opt":
			return m.set5gOpt(s(0, ""), b(1, false))
		case "set_5g_sa_enabled":
			return m.set5gSA(b(0, false), b(1, true))
		case "set_epratl":
			return m.setEpratl(b(0, false), arg[*int](a, 1, nil))
		case "set_mimo":
			return m.setMimo(s(0, ""), s(1, ""))
		case "set_fast_dormancy":
			return m.setDormancy(s(0, ""))
		case "set_plmn_selection":
			return m.setPLMN(s(0, ""), s(1, ""), n(2, 7))
		case "scan_lte_bands":
			return m.scanBands(arg[[]int](a, 0, nil), arg(a, 1, 4.5))
		case "scan_operators":
			return m.atWait("AT+COPS=?", time.Minute)
		case "get_rf_perf_profile":
			return m.rfPerf()
		case "apply_rf_perf_profile":
			return m.applyRfPerf(arg[map[string]bool](a, 0, nil), b(1, true))
		case "get_leds":
			return m.leds()
		case "set_led":
			return m.setLED(s(0, ""), arg[*int](a, 1, nil), arg[*string](a, 2, nil))
		case "control_mobiledog":
			return m.mobiledog(s(0, ""))
		case "get_hwnat":
			return m.hwnat(s(0, ""))
		case "get_sim_info":
			return m.simInfo()
		case "read_sim_ef":
			return m.simEF(s(0, ""))
		case "sms_list":
			return m.smsList(n(0, 0))
		case "sms_send":
			return m.smsSend(s(0, ""), s(1, ""))
		case "send_ussd":
			return m.ussd(s(0, ""))
		case "voice_action":
			return m.voice(s(0, ""), s(1, ""))
		case "test_gnss":
			return m.gnss()
		case "get_apn_ia":
			return m.apnIA()
		case "set_apn_ia":
			return m.setApnIA(s(0, ""), n(1, 1), n(2, 1))
		case "fast_trigger_pdn":
			return m.triggerPDN(s(0, ""), n(1, 1))
		}
	case "sys":
		y := NewSuites(m, r, st)
		y.restartUbus = func() {}
		switch c.Fn {
		case "get_full_overview":
			return y.overview()
		case "set_cpu_governor":
			return y.setGovernor(s(0, ""))
		case "set_hwnat_enabled":
			return y.setHwnat(b(0, false))
		case "set_switch_option":
			return y.setSwitch(switchReq{arg[*int](a, 0, nil), arg[*int](a, 1, nil), arg[*int](a, 2, nil)})
		case "update_wan_cfg":
			return y.updateWan(arg[M](a, 0, nil))
		case "get_pdn_rrc_status":
			return y.pdnStatus()
		case "pdn_action":
			return y.pdnAction(s(0, ""), s(1, ""), n(2, 1))
		case "set_cemode":
			return y.setCemode(n(0, 0))
		case "run_suite_cli":
			return y.cli(s(0, ""), s(1, ""))
		case "run_router_diag":
			return y.diag(s(0, ""), s(1, ""), s(2, ""), n(3, 4))
		case "get_logs":
			return y.logs(s(0, ""), n(1, 80), s(2, ""))
		case "power_action":
			return y.power(s(0, ""))
		case "get_diag_stream_status":
			return y.diagStatus()
		case "set_diag_stream":
			return y.setDiag(b(0, false), n(1, 10001))
		case "get_privacy_status":
			return y.privacy()
		case "disable_external_telemetry":
			return y.privacyOff()
		case "revert_external_telemetry":
			return y.privacyRevert()
		case "apply_saved_boot_profile":
			return y.applyBoot()
		case "set_boot_reapply":
			return y.setBoot(b(0, false))
		}
	case "fan":
		f := NewFan(m, st)
		if c.Fn == "sequence" {
			f.held = true
			out := []M{}
			for _, x := range arg[[][]any](a, 0, nil) {
				m.sleep(secsDur(x[0].(float64)))
				out = append(out, f.evaluate(m.fanStatus(x[2].(string), x[3].(string), M{"soc_max": x[1]})))
			}
			return out, nil
		}
		if c.Fn == "set_boot_reapply" {
			return f.setBoot(b(0, false))
		}
		p := func(i int) *float64 { return arg[*float64](a, i, nil) }
		return f.setMode(fanReq{s(0, ""), arg[*int](a, 1, nil), p(2), p(3), p(4), p(5)})
	case "wifi":
		w := NewWifi(m, r, st)
		switch c.Fn {
		case "apply_160mhz_live":
			return w.apply160(n(0, 36), b(1, true), s(2, "manual"), b(3, true), b(4, false), b(5, false))
		case "restore_stock_5g_eeprom":
			return w.restore(b(0, true), b(1, false))
		case "read_base2_status":
			return w.readBase2()
		case "read_driver_5g":
			return w.readDriver()
		case "set_160_guard":
			return w.SetGuard(b(0, false), arg[*int](a, 1, nil))
		case "get_full_state":
			return w.State()
		case "update_ssid_security":
			q := func(i int) *string { return arg[*string](a, i, nil) }
			return w.SetSSID(ssidReq{s(0, ""), q(1), q(2), q(3), arg[*bool](a, 4, nil), arg[*bool](a, 5, nil)})
		case "update_radio_tr181":
			return w.SetRadio(s(0, ""), arg[M](a, 1, nil))
		case "set_tx_power_live":
			return w.TxPower(s(0, ""), n(1, 0))
		case "iwpriv_set":
			return w.Iwpriv(s(0, ""), s(1, ""), s(2, ""))
		case "site_survey":
			return w.Survey(s(0, ""))
		case "collect_wifi_diagnostic":
			sv := b(1, true)
			return w.Diagnostic(diagReq{Secs: n(0, 0), Survey: &sv, HideSSID: b(2, false), HideMAC: b(3, false), URL: s(4, ""), Note: s(5, "")})
		case "check_and_enforce_160mhz":
			return w.Check(), nil
		}
	case "starlink":
		l := NewStarlink(m, r, st)
		if c.Fn == "sequence" {
			out := []any{}
			for _, x := range arg[[][]any](a, 0, nil) {
				m.sleep(secsDur(x[0].(float64)))
				out = append(out, norm(l.Process(telemetryFrom(x[1].(map[string]any)))))
			}
			return append(out, l.Passes()), nil
		}
		if c.Fn == "activate" {
			return l.Activate(arg(a, 0, slCfg{}))
		}
		return l.Restore(s(0, ""))
	case "crypto":
		for _, j := range c.Args {
			var v struct {
				N, E, Key, Iv, Plain, Body string
				Seq                        int
				Login                      bool
			}
			_ = json.Unmarshal(j, &v)
			n, _ := new(big.Int).SetString(v.N, 16)
			e, _ := new(big.Int).SetString(v.E, 16)
			h := md5.Sum([]byte("adminsenha-falsa"))
			g := gdprCrypt{n: n, e: e, seq: v.Seq, key: v.Key, iv: v.Iv, hash: hex.EncodeToString(h[:])}
			got := g.encrypt(v.Plain, v.Login)
			if got != v.Body {
				return nil, errors.New("cifra difere" + firstDiff(got, v.Body))
			}
			_, data, _ := strings.Cut(got, "data=")
			if p, err := g.decrypt(data); err != nil || p != v.Plain {
				return nil, fmt.Errorf("decifra: %q %v", p, err)
			}
		}
		return nil, nil
	case "esim":
		e := NewEsim(m)
		switch c.Fn {
		case "read_info":
			return e.Info()
		case "enable":
			return e.Enable(s(0, ""), s(1, "cfun0"))
		case "delete":
			return e.Delete(s(0, ""), s(1, ""))
		case "set_nickname":
			return e.Nickname(s(0, ""), s(1, ""))
		}
	}
	return nil, errors.New("caso sem equivalente: " + c.Svc + "." + c.Fn)
}

func TestParity(t *testing.T) {
	f, err := os.Open("testdata/parity.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var cases []parityCase
	if err := json.NewDecoder(z).Decode(&cases); err != nil {
		t.Fatal(err)
	}
	old := randHex
	randHex = func() string { return "abcdef" }
	defer func() { randHex = old }()
	dir := t.TempDir()
	for i, c := range cases {
		t.Run(fmt.Sprintf("%d_%s_%s", i, c.Svc, c.Fn), func(t *testing.T) {
			// Casos superados após Python v1 (T4 removido em favor de E0-only; Starlink com snapshot exato, MIPC Fast-Path PDN e eNB ID;
			// bloco qam ampliado com SBP_DISABLE_UL_256QAM).
			if c.Svc == "starlink" ||
				(c.Svc == "wifi" && inStr(c.Fn, "apply_160mhz_live", "read_base2_status", "get_full_state", "update_radio_tr181", "collect_wifi_diagnostic", "check_and_enforce_160mhz", "restore_stock_5g_eeprom", "update_ssid_security")) ||
				(c.Svc == "modem" && inStr(c.Fn, "set_apn_ia", "trigger_pdn", "fast_trigger_pdn", "control_mobiledog", "get_rf_perf_profile", "apply_rf_perf_profile")) {
				t.Skipf("caso legado Python v1 superado (%s.%s)", c.Svc, c.Fn)
			}
			st, err := openStore(filepath.Join(dir, fmt.Sprint(i, ".json")))
			if err != nil {
				t.Fatal(err)
			}
			// Fixtures Python v1 assumiam fan_mode="factory" como padrao; na v2.0.9 o padrao e "curve".
			if _, ok := c.Settings["fan_mode"]; !ok {
				if err := st.Set(map[string]string{"fan_mode": "factory"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := st.Set(c.Settings); err != nil {
				t.Fatal(err)
			}
			r := &pyLog{log: c.Log}
			m := NewModem(r)
			clock := time.Unix(1_800_000_000, 0)
			m.now = func() time.Time { return clock }
			m.sleep = func(d time.Duration) { clock = clock.Add(d) }
			res, err := runCase(c, r, m, st)
			bad := r.fail
			if r.i < len(r.log) {
				x := r.log[r.i]
				bad = append(bad, fmt.Sprintf("go parou em %d de %d comandos; faltou %.150q %s:%s", r.i, len(r.log), x.Sh, x.Dm, x.Op))
			}
			switch {
			case (err != nil) != (c.Err != nil):
				py := ""
				if c.Err != nil {
					py = *c.Err
				}
				bad = append(bad, fmt.Sprintf("erro go=%v py=%q", err, py))
			case err != nil:
				if isBad(err) != c.Bad || (!c.Bad && err.Error() != *c.Err) { // o texto dos avisos de validacao pode variar
					bad = append(bad, fmt.Sprintf("erro\n   go(%v): %s\n   py(%v): %s", isBad(err), err, c.Bad, *c.Err))
				}
			default:
				if c.Fn == "collect_wifi_diagnostic" { // hora real do PC e placa Wi-Fi do PC
					for _, v := range []any{res, c.Res} {
						o, ok := v.(M)
						if !ok {
							o = v.(map[string]any)
						}
						delete(o, "filename")
						delete(o, "generated_at_utc")
						if l, ok := o["clients_and_load"].(M); ok {
							delete(l, "local_client_wifi")
						} else {
							delete(o["clients_and_load"].(map[string]any), "local_client_wifi")
						}
					}
				}
				if c.Fn == "get_full_overview" { // power, hw_sensors, lan_clients e ipv6_ra sao campos novos no Go
					if o, ok := res.(M); ok {
						delete(o, "power")
						delete(o, "hw_sensors")
						delete(o, "lan_clients")
						delete(o, "lan_client_counts")
						delete(o, "ipv6_ra")
					}
				}
				if c.Fn == "get_diag_stream_status" || c.Fn == "set_diag_stream" { // multiplexed/clients novos no DiagHub
					if o, ok := res.(M); ok {
						delete(o, "multiplexed")
						delete(o, "clients")
						delete(o, "upstream")
					}
				}
				pyDiff("res", norm(res), c.Res, &bad)
			}
			for k, v := range c.After {
				if _, ok := defaults[k]; ok && strings.TrimSuffix(st.S(k), ".0") != strings.TrimSuffix(v, ".0") {
					bad = append(bad, fmt.Sprintf("ajuste %s: go=%q py=%q", k, st.S(k), v))
				}
			}
			if len(bad) > 0 {
				args, _ := json.Marshal(c.Args)
				t.Errorf("args %.200s\n - %s", args, strings.Join(bad, "\n - "))
			}
		})
	}
}
