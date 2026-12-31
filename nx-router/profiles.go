package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

const profileExportSchema = "nx620v-profile/v1"

// profileInclude controla quais grupos sao capturados no snapshot de perfil.
type profileInclude struct {
	Radio    bool `json:"radio"`
	Hardware bool `json:"hardware"`
	Wifi     bool `json:"wifi"`
}

// captureProfileReq representa a requisicao de captura do estado atual do roteador.
type captureProfileReq struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Include     *profileInclude `json:"include"`
}

// importProfileReq aceita tanto o envelope nx620v-profile/v1 quanto um objeto Preset direto.
type importProfileReq struct {
	Schema      string `json:"schema"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Config      M      `json:"config"`
}

func parseBandStrings(v any) []int {
	out := []int{}
	switch arr := v.(type) {
	case []string:
		for _, s := range arr {
			s = strings.TrimLeft(strings.TrimSpace(strings.ToUpper(s)), "BNW")
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				out = append(out, n)
			}
		}
	case []any:
		for _, item := range arr {
			switch x := item.(type) {
			case string:
				s := strings.TrimLeft(strings.TrimSpace(strings.ToUpper(x)), "BNW")
				if n, err := strconv.Atoi(s); err == nil && n > 0 {
					out = append(out, n)
				}
			case float64:
				if int(x) > 0 {
					out = append(out, int(x))
				}
			case int:
				if x > 0 {
					out = append(out, x)
				}
			}
		}
	case []int:
		for _, n := range arr {
			if n > 0 {
				out = append(out, n)
			}
		}
	}
	return out
}

func ratPrefCodeToKey(code int) string {
	switch code {
	case 0:
		return "2g"
	case 1, 2:
		return "3g"
	case 3, 4:
		return "4g"
	case 5, 6:
		return "4g3g"
	case 15, 16:
		return "5g"
	case 17, 18:
		return "5g3g"
	case 19, 20:
		return "5g4g"
	default:
		return "auto"
	}
}

// captureCurrentProfile monta um snapshot limpo (sem senhas, chaves privadas ou tokens)
// do estado operacional atual de Radio, Hardware e Wi-Fi.
func (s *Server) captureCurrentProfile(q captureProfileReq) (Preset, error) {
	name := strings.TrimSpace(q.Name)
	if name == "" {
		return Preset{}, bad("Nome do perfil não pode ser vazio.")
	}
	if r := []rune(name); len(r) > 64 {
		name = string(r[:64])
	}
	desc := strings.TrimSpace(q.Description)
	if r := []rune(desc); len(r) > 160 {
		desc = string(r[:160])
	}

	inc := profileInclude{Radio: true, Hardware: true, Wifi: true}
	if q.Include != nil {
		inc = *q.Include
	}
	if !inc.Radio && !inc.Hardware && !inc.Wifi {
		return Preset{}, bad("Selecione ao menos um grupo (Rádio, Hardware ou Wi-Fi) para salvar no perfil.")
	}

	cfg := M{"type": "profile", "schema": profileExportSchema}
	summaryParts := []string{}

	if inc.Radio {
		radio := M{}
		if tel, err := s.modem.Collect(Scope{AT: true, Bands: true}); err == nil {
			if rp, ok := tel["rat_pref"].(int); ok {
				radio["rat"] = ratPrefCodeToKey(rp)
			}
			if sa, ok := tel["e5g_sa_enabled"].(bool); ok {
				radio["sa_enabled"] = sa
			}
			if b, ok := tel["bands"].(M); ok {
				if lte := parseBandStrings(b["lte"]); len(lte) > 0 {
					radio["lte"] = lte
				}
				if nr := parseBandStrings(b["nr"]); len(nr) > 0 {
					radio["nr"] = nr
				}
				if umts := parseBandStrings(b["umts"]); len(umts) > 0 {
					radio["umts"] = umts
				}
			}
			if lk, ok := tel["lock"].(M); ok && boolean(lk["enabled"]) {
				earfcn := integer(lk["earfcn"])
				lkMap := M{
					"enabled": true,
					"rat":     integer(lk["rat"]),
					"earfcn":  earfcn,
					"mode":    3,
				}
				if lk["pci"] != nil {
					lkMap["pci"] = integer(lk["pci"])
				}
				radio["earfcn_lock"] = lkMap
			}
		}
		if perf, err := s.modem.rfPerf(); err == nil {
			if blks, ok := perf["blocks"].(M); ok {
				rfMap := M{}
				for _, b := range rfBlocks {
					if blk, ok := blks[b.id].(M); ok {
						rfMap[b.id] = boolean(blk["active"])
					}
				}
				if len(rfMap) > 0 {
					radio["rf_perf"] = rfMap
				}
			}
		}
		if len(radio) > 0 {
			cfg["radio"] = radio
			summaryParts = append(summaryParts, "Rádio")
		}
	}

	if inc.Hardware {
		hw := M{}
		if fst := s.fan.Status(); len(fst) > 0 {
			if mode := str(fst["mode"]); mode != "" {
				hw["fan_mode"] = mode
			}
			if fc, ok := fst["config"].(M); ok {
				hw["fan_gear"] = integer(fc["manual_gear"])
				hw["fan_curve"] = M{
					"low":        fc["temp_low"],
					"mid":        fc["temp_mid"],
					"turbo":      fc["temp_turbo"],
					"hysteresis": fc["hysteresis"],
				}
			}
		}
		if ov, err := s.sys.overview(); err == nil {
			if cf, ok := ov["cpufreq"].(M); ok {
				if gov := str(cf["governor"]); validGovernor(gov) {
					hw["cpu_governor"] = gov
				}
			}
			if hn, ok := ov["hwnat"].(M); ok {
				if en, ok := hn["enabled"].(bool); ok {
					hw["hwnat_enabled"] = en
				}
			}
			if sw, ok := ov["switch_rtl8367s"].(M); ok && sw["hw_led"] != nil {
				hw["eth_led"] = integer(sw["hw_led"]) != 0
			}
			if ov["master_led"] != nil {
				hw["master_led"] = integer(ov["master_led"]) != 0
			}
		}
		if len(hw) > 0 {
			cfg["hardware"] = hw
			summaryParts = append(summaryParts, "Hardware")
		}
	}

	if inc.Wifi {
		wf := M{}
		g := s.wifi.Guard()
		en160 := boolean(g["enabled"])
		if drv, ok := g["driver_5g"].(M); ok && boolean(drv["is_160mhz"]) {
			en160 = true
		}
		wf["wifi_160_enabled"] = en160
		if ch := integer(g["channel"]); slices.Contains(valid160, ch) {
			wf["wifi_160_channel"] = ch
		} else {
			wf["wifi_160_channel"] = 36
		}
		if p2 := atoi(s.store.S("boot_wifi_txp_ra0")); p2 >= 1 && p2 <= 100 {
			wf["txp_2g"] = p2
		}
		if p5 := atoi(s.store.S("boot_wifi_txp_rai0")); p5 >= 1 && p5 <= 100 {
			wf["txp_5g"] = p5
		}
		cfg["wifi"] = wf
		summaryParts = append(summaryParts, "Wi-Fi")
	}

	if desc == "" && len(summaryParts) > 0 {
		desc = "Perfil: " + strings.Join(summaryParts, " + ")
	}
	return Preset{
		ID:      1,
		Name:    name,
		Desc:    desc,
		Config:  cfg,
		Created: unixNow(time.Now()),
	}, nil
}

// sanitizeImportedProfile valida o esquema e remove qualquer campo desconhecido ou sensivel
// antes de persistir um perfil importado via JSON.
func sanitizeImportedProfile(q importProfileReq) (Preset, error) {
	name := strings.TrimSpace(q.Name)
	if name == "" {
		return Preset{}, bad("O perfil importado precisa ter um campo 'name'.")
	}
	if r := []rune(name); len(r) > 64 {
		name = string(r[:64])
	}
	desc := strings.TrimSpace(q.Description)
	if r := []rune(desc); len(r) > 160 {
		desc = string(r[:160])
	}
	if len(q.Config) == 0 {
		return Preset{}, bad("O perfil importado precisa conter o objeto 'config'.")
	}
	typ := strings.TrimSpace(str(q.Config["type"]))
	switch typ {
	case "earfcn", "bands", "unlock":
		// Mantem compatibilidade com presets legados de radio, removendo chaves extras inesperadas.
		clean := M{"type": typ}
		for _, k := range []string{"earfcn", "pci", "rat", "rat_code", "rat_mode", "mode", "lte_bands", "lte", "nr", "umts"} {
			if v, ok := q.Config[k]; ok {
				clean[k] = v
			}
		}
		return Preset{ID: 1, Name: name, Desc: desc, Config: clean, Created: unixNow(time.Now())}, nil

	case "profile", "":
		clean := M{"type": "profile", "schema": profileExportSchema}
		hasSection := false

		if rawR, ok := q.Config["radio"].(map[string]any); ok {
			radio := M{}
			if rat := strings.ToLower(strings.TrimSpace(str(rawR["rat"]))); rat != "" {
				if _, err := ratCode(rat); err != nil {
					return Preset{}, err
				}
				radio["rat"] = rat
			}
			if sa, ok := rawR["sa_enabled"].(bool); ok {
				radio["sa_enabled"] = sa
			}
			if lte := parseBandStrings(rawR["lte"]); len(lte) > 0 {
				radio["lte"] = lte
			}
			if nr := parseBandStrings(rawR["nr"]); len(nr) > 0 {
				radio["nr"] = nr
			}
			if umts := parseBandStrings(rawR["umts"]); len(umts) > 0 {
				radio["umts"] = umts
			}
			if lk, ok := rawR["earfcn_lock"].(map[string]any); ok && boolean(lk["enabled"]) {
				earfcn := integer(lk["earfcn"])
				if !inRange(earfcn, 0, 262143) {
					return Preset{}, bad("EARFCN inválido no perfil importado.")
				}
				lkClean := M{"enabled": true, "rat": 7, "earfcn": earfcn, "mode": 3}
				if r := integer(lk["rat"]); in(r, 0, 2, 7) {
					lkClean["rat"] = r
				}
				if md := integer(lk["mode"]); in(md, 0, 3) {
					lkClean["mode"] = md
				}
				if lk["pci"] != nil {
					pci := integer(lk["pci"])
					if !inRange(pci, 0, 1007) {
						return Preset{}, bad("PCI inválido no perfil importado.")
					}
					lkClean["pci"] = pci
				}
				radio["earfcn_lock"] = lkClean
			}
			if rfp, ok := rawR["rf_perf"].(map[string]any); ok {
				rfClean := M{}
				for _, b := range rfBlocks {
					if v, exists := rfp[b.id]; exists {
						if bv, ok := v.(bool); ok {
							rfClean[b.id] = bv
						}
					}
				}
				if len(rfClean) > 0 {
					radio["rf_perf"] = rfClean
				}
			}
			if len(radio) > 0 {
				clean["radio"] = radio
				hasSection = true
			}
		}

		if rawH, ok := q.Config["hardware"].(map[string]any); ok {
			hw := M{}
			if fm := strings.ToLower(strings.TrimSpace(str(rawH["fan_mode"]))); slices.Contains([]string{"curve", "manual", "factory"}, fm) {
				hw["fan_mode"] = fm
			}
			if rawH["fan_gear"] != nil {
				g := integer(rawH["fan_gear"])
				if inRange(g, 0, 3) {
					hw["fan_gear"] = g
				}
			}
			if fc, ok := rawH["fan_curve"].(map[string]any); ok {
				lo, ok1 := toFloat(fc["low"])
				md, ok2 := toFloat(fc["mid"])
				hi, ok3 := toFloat(fc["turbo"])
				hy, ok4 := toFloat(fc["hysteresis"])
				if ok1 && ok2 && ok3 && ok4 && lo >= 20 && hi <= 105 && lo < md && md < hi && hy >= 0.5 && hy <= 15 {
					hw["fan_curve"] = M{"low": lo, "mid": md, "turbo": hi, "hysteresis": hy}
				}
			}
			if gov := strings.ToLower(strings.TrimSpace(str(rawH["cpu_governor"]))); validGovernor(gov) {
				hw["cpu_governor"] = gov
			}
			if v, ok := rawH["hwnat_enabled"].(bool); ok {
				hw["hwnat_enabled"] = v
			}
			if v, ok := rawH["eth_led"].(bool); ok {
				hw["eth_led"] = v
			}
			if v, ok := rawH["master_led"].(bool); ok {
				hw["master_led"] = v
			}
			if len(hw) > 0 {
				clean["hardware"] = hw
				hasSection = true
			}
		}

		if rawW, ok := q.Config["wifi"].(map[string]any); ok {
			wf := M{}
			if v, ok := rawW["wifi_160_enabled"].(bool); ok {
				wf["wifi_160_enabled"] = v
			}
			if rawW["wifi_160_channel"] != nil {
				ch := integer(rawW["wifi_160_channel"])
				if slices.Contains(valid160, ch) {
					wf["wifi_160_channel"] = ch
				}
			}
			if rawW["txp_2g"] != nil {
				p := integer(rawW["txp_2g"])
				if inRange(p, 1, 100) {
					wf["txp_2g"] = p
				}
			}
			if rawW["txp_5g"] != nil {
				p := integer(rawW["txp_5g"])
				if inRange(p, 1, 100) {
					wf["txp_5g"] = p
				}
			}
			if len(wf) > 0 {
				clean["wifi"] = wf
				hasSection = true
			}
		}

		if !hasSection {
			return Preset{}, bad("Perfil sem nenhuma seção válida (radio, hardware ou wifi).")
		}
		return Preset{ID: 1, Name: name, Desc: desc, Config: clean, Created: unixNow(time.Now())}, nil

	default:
		return Preset{}, bad("Tipo de perfil desconhecido: %s", typ)
	}
}

func exportProfileEnvelope(p Preset) M {
	return M{
		"schema":      profileExportSchema,
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"name":        p.Name,
		"description": p.Desc,
		"config":      p.Config,
	}
}

func profileSafeFilename(name string, id int) string {
	raw := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-_")
	if slug == "" {
		slug = fmt.Sprintf("perfil-%d", id)
	}
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-_")
	}
	return "nx620v-profile-" + slug + ".json"
}

// presetCyclesRadio diz se aplicar o preset derruba a internet por instantes.
func presetCyclesRadio(cfg M) bool {
	_, radio := cfg["radio"].(map[string]any)
	return radio || str(cfg["type"]) != "profile"
}

// applyConfigProfile aplica um Preset do tipo "profile" (Radio + Hardware + Wi-Fi),
// delegando presets legados ("earfcn", "bands", "unlock") para Modem.applyPreset.
func (s *Server) applyConfigProfile(cfg M) (M, error) {
	if str(cfg["type"]) != "profile" {
		return s.modem.applyPreset(s.api, cfg)
	}
	applied := []string{}
	warnings := []string{}

	if rawR, ok := cfg["radio"].(map[string]any); ok {
		if rfp, ok := rawR["rf_perf"].(map[string]any); ok && len(rfp) > 0 {
			want := map[string]bool{}
			for k, v := range rfp {
				if bv, ok := v.(bool); ok {
					want[k] = bv
				}
			}
			if len(want) > 0 {
				if _, err := s.modem.applyRfPerf(want, false); err != nil {
					warnings = append(warnings, "rf_perf: "+err.Error())
				} else {
					applied = append(applied, "rf_perf")
				}
			}
		}
		if sa, ok := rawR["sa_enabled"].(bool); ok {
			if _, err := s.modem.set5gSA(sa, false); err != nil {
				warnings = append(warnings, "5g_sa: "+err.Error())
			} else {
				applied = append(applied, "5g_sa")
			}
		}
		lte := parseBandStrings(rawR["lte"])
		nr := parseBandStrings(rawR["nr"])
		umts := parseBandStrings(rawR["umts"])
		if len(lte) > 0 || len(nr) > 0 || len(umts) > 0 {
			q := bandsReq{Cycle: false}
			if len(lte) > 0 {
				q.LTE = lte
			}
			if len(nr) > 0 {
				q.NR = nr
			}
			if len(umts) > 0 {
				q.UMTS = umts
			}
			if _, err := s.modem.lockBands(q); err != nil {
				warnings = append(warnings, "bands: "+err.Error())
			} else {
				applied = append(applied, "bands")
			}
		}
		if rat := strings.TrimSpace(str(rawR["rat"])); rat != "" {
			if _, err := s.modem.setRat(s.api, rat, false, false); err != nil {
				warnings = append(warnings, "rat: "+err.Error())
			} else {
				applied = append(applied, "rat")
			}
		}
		if lk, ok := rawR["earfcn_lock"].(map[string]any); ok && boolean(lk["enabled"]) {
			e := integer(lk["earfcn"])
			q := earfcnReq{Earfcn: &e, Rat: integer(lk["rat"]), Mode: integer(lk["mode"]), Cycle: true}
			if q.Rat == 0 && lk["rat"] == nil {
				q.Rat = 7
			}
			if q.Mode == 0 && lk["mode"] == nil {
				q.Mode = 3
			}
			if lk["pci"] != nil {
				p := integer(lk["pci"])
				q.PCI = &p
			}
			if _, err := s.modem.lockEarfcn(q); err != nil {
				warnings = append(warnings, "earfcn_lock: "+err.Error())
			} else {
				applied = append(applied, "earfcn_lock")
			}
		} else {
			// Cicla RF uma unica vez para renegociar bandas/RAT/ESBP.
			_, _ = s.modem.atBatch([]string{"AT+EMMCHLCK=0", "AT+CFUN=4", "AT+CFUN=1"}, map[int]float64{1: 1.5}, batchTime)
			s.modem.refresh(true, true, false)
		}
	}

	if rawH, ok := cfg["hardware"].(map[string]any); ok {
		if fm := str(rawH["fan_mode"]); fm != "" {
			fq := fanReq{Mode: fm}
			if rawH["fan_gear"] != nil {
				g := integer(rawH["fan_gear"])
				fq.Gear = &g
			}
			if fc, ok := rawH["fan_curve"].(map[string]any); ok {
				if v, ok := toFloat(fc["low"]); ok && !math.IsNaN(v) {
					fq.Low = &v
				}
				if v, ok := toFloat(fc["mid"]); ok && !math.IsNaN(v) {
					fq.Mid = &v
				}
				if v, ok := toFloat(fc["turbo"]); ok && !math.IsNaN(v) {
					fq.Hi = &v
				}
				if v, ok := toFloat(fc["hysteresis"]); ok && !math.IsNaN(v) {
					fq.Hys = &v
				}
			}
			if _, err := s.fan.setMode(fq); err != nil {
				warnings = append(warnings, "fan: "+err.Error())
			} else {
				applied = append(applied, "fan")
			}
		}
		if gov := str(rawH["cpu_governor"]); validGovernor(gov) {
			if _, err := s.sys.setGovernor(gov); err != nil {
				warnings = append(warnings, "cpu_governor: "+err.Error())
			} else {
				applied = append(applied, "cpu_governor")
			}
		}
		if hn, ok := rawH["hwnat_enabled"].(bool); ok {
			if _, err := s.sys.setHwnat(hn); err != nil {
				warnings = append(warnings, "hwnat: "+err.Error())
			} else {
				applied = append(applied, "hwnat")
			}
		}
		if el, ok := rawH["eth_led"].(bool); ok {
			v := 0
			if el {
				v = 1
			}
			if _, err := s.sys.setSwitch(switchReq{HwLed: &v}); err != nil {
				warnings = append(warnings, "eth_led: "+err.Error())
			} else {
				applied = append(applied, "eth_led")
			}
		}
		if ml, ok := rawH["master_led"].(bool); ok {
			act := "led_off"
			if ml {
				act = "led_on"
			}
			if _, err := s.sys.power(act); err != nil {
				warnings = append(warnings, "master_led: "+err.Error())
			} else {
				applied = append(applied, "master_led")
			}
		}
	}

	if rawW, ok := cfg["wifi"].(map[string]any); ok {
		if p2 := integer(rawW["txp_2g"]); inRange(p2, 1, 100) {
			if _, err := s.wifi.TxPower("ra0", p2); err != nil {
				warnings = append(warnings, "txp_2g: "+err.Error())
			} else {
				applied = append(applied, "txp_2g")
			}
		}
		if p5 := integer(rawW["txp_5g"]); inRange(p5, 1, 100) {
			if _, err := s.wifi.TxPower("rai0", p5); err != nil {
				warnings = append(warnings, "txp_5g: "+err.Error())
			} else {
				applied = append(applied, "txp_5g")
			}
		}
		if en160, ok := rawW["wifi_160_enabled"].(bool); ok {
			if en160 {
				ch := integer(rawW["wifi_160_channel"])
				if !slices.Contains(valid160, ch) {
					ch = 36
				}
				if _, err := s.wifi.Apply160(ch, true, "profile", true, false); err != nil {
					warnings = append(warnings, "wifi_160: "+err.Error())
				} else {
					applied = append(applied, "wifi_160")
				}
			} else {
				if _, err := s.wifi.Restore(); err != nil {
					warnings = append(warnings, "wifi_80: "+err.Error())
				} else {
					applied = append(applied, "wifi_80")
				}
			}
		}
	}

	return M{
		"ok":       len(warnings) == 0,
		"applied":  applied,
		"warnings": warnings,
	}, nil
}
