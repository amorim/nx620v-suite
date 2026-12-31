package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type auxadcMeta struct {
	id    string
	label string
	group string
	unit  string // "V" ou "mV"
	kind  string // "voltage_adc" ou "adc_sensor"
	order int
}

// auxadcChannelCatalog mapeia canais fisicos reais do AUXADC do PMIC MT6330/MT635x.
// Todos os canais aqui sao leituras analogicas reais (ADC de 15 bits), nunca setpoints/VIDs.
var auxadcChannelCatalog = map[string]auxadcMeta{
	"BATADC":     {id: "vsys", label: "Entrada PMIC (VSYS)", group: "input", unit: "V", kind: "voltage_adc", order: 1},
	"VCDT":       {id: "vcdt", label: "Entrada Carregador (VCDT)", group: "input", unit: "V", kind: "voltage_adc", order: 2},
	"ISENSE":     {id: "isense", label: "Corrente Sense (ISENSE)", group: "input", unit: "mV", kind: "voltage_adc", order: 3},
	"TSX_TEMP":   {id: "tsx_crystal", label: "Cristal RF TSX (26 MHz)", group: "crystal", unit: "mV", kind: "adc_sensor", order: 10},
	"DCXO_TEMP":  {id: "dcxo_osc", label: "Oscilador Mestre DCXO", group: "crystal", unit: "mV", kind: "adc_sensor", order: 11},
	"CHIP_TEMP":  {id: "pmic_die_adc", label: "PMIC Die (Diodo ADC)", group: "pmic_adc", unit: "mV", kind: "adc_sensor", order: 20},
	"VCORE_TEMP": {id: "pmic_vcore_adc", label: "Buck Vcore (Diodo ADC)", group: "pmic_adc", unit: "mV", kind: "adc_sensor", order: 21},
	"VPROC_TEMP": {id: "pmic_vproc_adc", label: "Buck Vproc (Diodo ADC)", group: "pmic_adc", unit: "mV", kind: "adc_sensor", order: 22},
	"VGPU_TEMP":  {id: "pmic_vgpu_adc", label: "Buck Vgpu (Diodo ADC)", group: "pmic_adc", unit: "mV", kind: "adc_sensor", order: 23},
}

func readTrimFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// extractIIOChannelKey extrai o nome logico de um arquivo "in_voltage<N>_<KEY>_input" ou "in_voltage<N>_input".
func extractIIOChannelKey(filename string) (prefix, key string, ok bool) {
	if !strings.HasPrefix(filename, "in_voltage") || !strings.HasSuffix(filename, "_input") {
		return "", "", false
	}
	prefix = strings.TrimSuffix(filename, "_input")
	rest := strings.TrimPrefix(prefix, "in_voltage")
	parts := strings.SplitN(rest, "_", 2)
	if len(parts) == 2 && parts[1] != "" {
		return prefix, parts[1], true
	}
	return prefix, "CH" + parts[0], true
}

// readPowerTelemetry le EXCLUSIVAMENTE valores medidos por hardware no AUXADC do PMIC MT6330/MT635x
// (tensao real VSYS, termistores dos cristais TSX/DCXO e diodos termicos do PMIC em mV/raw).
// Reguladores (/sys/class/regulator) sao propositalmente excluidos por reportarem setpoint/VID, nao medicao ADC.
func readPowerTelemetry(sysRoot string) M {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	type chanEntry struct {
		order int
		m     M
	}
	entries := []chanEntry{}
	var vsysMV any
	var vsysV any
	var vsysRaw any
	source := "mt6330-auxadc"

	if devs, err := os.ReadDir(filepath.Join(sysRoot, "bus", "iio", "devices")); err == nil {
		for _, d := range devs {
			if !strings.HasPrefix(d.Name(), "iio:device") && !strings.HasPrefix(d.Name(), "iio_device") {
				continue
			}
			dir := filepath.Join(sysRoot, "bus", "iio", "devices", d.Name())
			name := readTrimFile(filepath.Join(dir, "name"))
			low := strings.ToLower(name)
			if !strings.Contains(low, "mt635") && !strings.Contains(low, "mt633") {
				continue
			}
			if name != "" {
				source = name
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			dynOrder := 40
			for _, f := range files {
				prefix, key, ok := extractIIOChannelKey(f.Name())
				if !ok {
					continue
				}
				mvRaw := readTrimFile(filepath.Join(dir, f.Name()))
				mv, err := strconv.ParseFloat(mvRaw, 64)
				if err != nil {
					continue
				}
				rawCountStr := readTrimFile(filepath.Join(dir, prefix+"_raw"))
				rawCount, rawErr := strconv.Atoi(rawCountStr)
				rawOK := rawErr == nil

				// Descarta pinos nao roteados / aterrados na PCB (ex.: TYPEL=1 mV, DRDI=1 mV).
				if key == "TYPEL" || key == "DRDI" {
					if mv <= 5 {
						continue
					}
				} else if mv <= 5 && (!rawOK || rawCount <= 30) {
					continue
				}
				if key == "BATADC" && (mv < 1000 || mv > 20000) {
					continue
				}

				meta, known := auxadcChannelCatalog[key]
				if !known {
					meta = auxadcMeta{
						id:    strings.ToLower(key),
						label: key,
						group: "auxadc",
						unit:  "mV",
						kind:  "adc_sensor",
						order: dynOrder,
					}
					dynOrder++
				}

				item := M{
					"id":      meta.id,
					"channel": key,
					"name":    meta.label,
					"label":   meta.label,
					"group":   meta.group,
					"kind":    meta.kind,
					"unit":    meta.unit,
					"mv":      roundN(mv, 1),
					"v":       roundN(mv/1000.0, 3),
					"state":   "measured",
				}
				if rawOK {
					item["raw"] = rawCount
				}
				if key == "BATADC" {
					vsysMV = roundN(mv, 1)
					vsysV = roundN(mv/1000.0, 3)
					if rawOK {
						vsysRaw = rawCount
					}
				}
				entries = append(entries, chanEntry{order: meta.order, m: item})
			}
			break
		}
	}

	if len(entries) == 0 {
		return M{}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].order != entries[j].order {
			return entries[i].order < entries[j].order
		}
		return str(entries[i].m["id"]) < str(entries[j].m["id"])
	})
	channels := make([]M, 0, len(entries))
	for _, e := range entries {
		channels = append(channels, e.m)
	}

	out := M{
		"available":     true,
		"source":        source,
		"measured_only": true,
		"channels":      channels,
		"rails":         channels, // compatibilidade com clientes anteriores
	}
	if vsysMV != nil {
		out["vsys_mv"] = vsysMV
		out["vsys_v"] = vsysV
		if vsysRaw != nil {
			out["vsys_raw"] = vsysRaw
		}
	}
	return out
}

type thermalZoneMeta struct {
	label string
	group string
	order int
}

var thermalZoneCatalog = map[string]thermalZoneMeta{
	"soc_max":      {label: "SoC Max", group: "soc", order: 1},
	"cpu_little0":  {label: "CPU Core 0", group: "soc", order: 2},
	"cpu_little1":  {label: "CPU Core 1", group: "soc", order: 3},
	"cpu_little2":  {label: "CPU Core 2", group: "soc", order: 4},
	"cpu_little3":  {label: "CPU Core 3", group: "soc", order: 5},
	"gpu0":         {label: "GPU 0", group: "soc", order: 6},
	"gpu1":         {label: "GPU 1", group: "soc", order: 7},
	"dramc":        {label: "DRAM Ctrl", group: "soc", order: 8},
	"soc_dram_ntc": {label: "SoC/DRAM NTC", group: "soc", order: 9},
	"mmsys":        {label: "MMSYS", group: "soc", order: 10},
	"md_5g":        {label: "Modem 5G", group: "modem", order: 20},
	"md_4g":        {label: "Modem 4G", group: "modem", order: 21},
	"md_3g":        {label: "Modem 3G", group: "modem", order: 22},
	"nrpa_ntc":     {label: "PA 5G NR (NTC)", group: "modem", order: 23},
	"ltepa_ntc":    {label: "PA 4G LTE (NTC)", group: "modem", order: 24},
	"rf_ntc":       {label: "RF Front-End (NTC)", group: "modem", order: 25},
	"md_rf":        {label: "Modem RFIC", group: "modem", order: 26},
	"pmic":         {label: "PMIC Die", group: "pmic", order: 30},
	"pmic_vcore":   {label: "PMIC Vcore", group: "pmic", order: 31},
	"pmic_vproc":   {label: "PMIC Vproc", group: "pmic", order: 32},
	"pmic_vgpu":    {label: "PMIC Vgpu", group: "pmic", order: 33},
	"wifi_5g":      {label: "Wi-Fi 5 GHz (MT7915)", group: "wifi", order: 40},
	"wifi_2g":      {label: "Wi-Fi 2.4 GHz (MT7915)", group: "wifi", order: 41},
}

func classifyThermalZone(name string) thermalZoneMeta {
	if m, ok := thermalZoneCatalog[name]; ok {
		return m
	}
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "pmic"):
		return thermalZoneMeta{label: name, group: "pmic", order: 39}
	case strings.Contains(low, "wifi") || strings.Contains(low, "wlan"):
		return thermalZoneMeta{label: name, group: "wifi", order: 49}
	case strings.Contains(low, "md_") || strings.Contains(low, "pa_") || strings.Contains(low, "rf"):
		return thermalZoneMeta{label: name, group: "modem", order: 29}
	default:
		return thermalZoneMeta{label: name, group: "soc", order: 19}
	}
}

// readThermalDetails le todas as zonas termicas ativas + trip points reais diretamente do sysfs do kernel,
// sem nenhum limiar hardcoded.
func readThermalDetails(sysRoot string, wifi2, wifi5 M) []M {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	type tzItem struct {
		order int
		m     M
	}
	items := []tzItem{}
	seen := map[string]bool{}

	if zones, err := os.ReadDir(filepath.Join(sysRoot, "class", "thermal")); err == nil {
		for _, z := range zones {
			if !strings.HasPrefix(z.Name(), "thermal_zone") {
				continue
			}
			dir := filepath.Join(sysRoot, "class", "thermal", z.Name())
			zType := readTrimFile(filepath.Join(dir, "type"))
			if zType == "" {
				zType = z.Name()
			}
			tempRaw := readTrimFile(filepath.Join(dir, "temp"))
			tempMilli, err := strconv.Atoi(tempRaw)
			if err != nil {
				continue
			}
			tempC := roundN(float64(tempMilli)/1000.0, 1)
			if tempC < -50 || tempC > 200 {
				continue
			}

			// Le trip points reais configurados no kernel (/sys/class/thermal/thermal_zone*/trip_point_*_temp)
			var passiveTrip, criticalTrip *float64
			if files, err := os.ReadDir(dir); err == nil {
				for _, f := range files {
					fn := f.Name()
					if !strings.HasPrefix(fn, "trip_point_") || !strings.HasSuffix(fn, "_temp") {
						continue
					}
					tv, err := strconv.Atoi(readTrimFile(filepath.Join(dir, fn)))
					if err != nil || tv <= 0 || tv > 200000 {
						continue
					}
					tc := roundN(float64(tv)/1000.0, 1)
					tpType := strings.ToLower(readTrimFile(filepath.Join(dir, strings.TrimSuffix(fn, "_temp")+"_type")))
					switch tpType {
					case "passive", "hot":
						if passiveTrip == nil || tc < *passiveTrip {
							v := tc
							passiveTrip = &v
						}
					case "critical":
						if criticalTrip == nil || tc < *criticalTrip {
							v := tc
							criticalTrip = &v
						}
					}
				}
			}

			id := zType
			if seen[id] {
				id = zType + "_" + z.Name()
			}
			seen[id] = true
			meta := classifyThermalZone(zType)
			row := M{
				"id":     id,
				"zone":   z.Name(),
				"label":  meta.label,
				"group":  meta.group,
				"temp_c": tempC,
			}
			var refTrip *float64
			if passiveTrip != nil {
				row["passive_trip_c"] = *passiveTrip
				refTrip = passiveTrip
			}
			if criticalTrip != nil {
				row["critical_trip_c"] = *criticalTrip
				if refTrip == nil || *criticalTrip < *refTrip {
					refTrip = criticalTrip
				}
			}
			if refTrip != nil {
				row["headroom_c"] = roundN(*refTrip-tempC, 1)
			}
			items = append(items, tzItem{order: meta.order, m: row})
		}
	}

	// Sensores termicos on-die dos radios Wi-Fi MT7915 (medidos via driver, sem trip hardcoded)
	for _, pair := range []struct {
		id string
		w  M
	}{{"wifi_5g", wifi5}, {"wifi_2g", wifi2}} {
		if pair.w == nil {
			continue
		}
		if tc, ok := toFloat(pair.w["temp_c"]); ok && tc > -50 && tc < 200 {
			meta := classifyThermalZone(pair.id)
			items = append(items, tzItem{
				order: meta.order,
				m: M{
					"id":     pair.id,
					"zone":   "mt7915",
					"label":  meta.label,
					"group":  meta.group,
					"temp_c": roundN(tc, 1),
				},
			})
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].order != items[j].order {
			return items[i].order < items[j].order
		}
		return str(items[i].m["id"]) < str(items[j].m["id"])
	})
	out := make([]M, 0, len(items))
	for _, it := range items {
		out = append(out, it.m)
	}
	return out
}

// readCpuResidency le a distribuicao real de tempo por frequencia contabilizada pelo kernel (time_in_state).
func readCpuResidency(sysRoot string) M {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	base := filepath.Join(sysRoot, "devices", "system", "cpu", "cpufreq", "policy0")
	raw := readTrimFile(filepath.Join(base, "stats", "time_in_state"))
	if raw == "" {
		return M{}
	}
	type freqRow struct {
		mhz   int
		ticks int64
	}
	rows := []freqRow{}
	var total int64
	for _, ln := range strings.Split(raw, "\n") {
		fs := strings.Fields(ln)
		if len(fs) < 2 {
			continue
		}
		khz, err1 := strconv.Atoi(fs[0])
		ticks, err2 := strconv.ParseInt(fs[1], 10, 64)
		if err1 != nil || err2 != nil || khz <= 0 || ticks < 0 {
			continue
		}
		rows = append(rows, freqRow{mhz: int(math.Round(float64(khz) / 1000.0)), ticks: ticks})
		total += ticks
	}
	if len(rows) == 0 || total <= 0 {
		return M{}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].mhz < rows[j].mhz })
	states := make([]M, 0, len(rows))
	for _, r := range rows {
		states = append(states, M{
			"mhz":   r.mhz,
			"ticks": r.ticks,
			"pct":   roundN(100.0*float64(r.ticks)/float64(total), 1),
		})
	}
	out := M{
		"available":   true,
		"total_ticks": total,
		"states":      states,
	}
	if cur, err := strconv.Atoi(readTrimFile(filepath.Join(base, "scaling_cur_freq"))); err == nil && cur > 0 {
		out["cur_mhz"] = int(math.Round(float64(cur) / 1000.0))
	}
	if trans, err := strconv.ParseInt(readTrimFile(filepath.Join(base, "stats", "total_trans")), 10, 64); err == nil && trans >= 0 {
		out["total_trans"] = trans
	}
	return out
}

func parseGTs(s string) float64 {
	fs := strings.Fields(s)
	if len(fs) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fs[0], 64)
	return v
}

func pciDeviceLabel(vendor, device, class string) (string, bool) {
	v := strings.ToLower(vendor)
	d := strings.ToLower(device)
	isBridge := strings.HasPrefix(strings.ToLower(class), "0x0604")
	if v == "0x14c3" {
		switch d {
		case "0x7915":
			return "MediaTek MT7915 Wi-Fi 6", false
		case "0x7916":
			return "MediaTek MT7916 Wi-Fi 6E", false
		case "0x4d75":
			return "MediaTek T750 PCIe Root", true
		}
	}
	if isBridge {
		return fmt.Sprintf("PCIe Root (%s:%s)", v, d), true
	}
	return fmt.Sprintf("PCIe Device (%s:%s)", v, d), false
}

// readPcieLinks le o estado real negociado em hardware dos links PCIe (/sys/bus/pci/devices/*).
func readPcieLinks(sysRoot string) []M {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	devs, err := os.ReadDir(filepath.Join(sysRoot, "bus", "pci", "devices"))
	if err != nil {
		return []M{}
	}
	out := []M{}
	for _, d := range devs {
		dir := filepath.Join(sysRoot, "bus", "pci", "devices", d.Name())
		vendor := readTrimFile(filepath.Join(dir, "vendor"))
		device := readTrimFile(filepath.Join(dir, "device"))
		if vendor == "" || device == "" {
			continue
		}
		class := readTrimFile(filepath.Join(dir, "class"))
		curSpeed := readTrimFile(filepath.Join(dir, "current_link_speed"))
		curWidth := readTrimFile(filepath.Join(dir, "current_link_width"))
		maxSpeed := readTrimFile(filepath.Join(dir, "max_link_speed"))
		maxWidth := readTrimFile(filepath.Join(dir, "max_link_width"))
		if curSpeed == "" && curWidth == "" {
			continue
		}
		label, isBridge := pciDeviceLabel(vendor, device, class)
		cw, _ := strconv.Atoi(curWidth)
		mw, _ := strconv.Atoi(maxWidth)
		degraded := !isBridge && ((parseGTs(curSpeed) > 0 && parseGTs(maxSpeed) > 0 && parseGTs(curSpeed) < parseGTs(maxSpeed)) || (cw > 0 && mw > 0 && cw < mw))
		out = append(out, M{
			"slot":      d.Name(),
			"vendor":    vendor,
			"device":    device,
			"label":     label,
			"is_bridge": isBridge,
			"cur_speed": curSpeed,
			"cur_width": cw,
			"max_speed": maxSpeed,
			"max_width": mw,
			"degraded":  degraded,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		// Endpoints (radios Wi-Fi) primeiro, root ports depois
		bi, bj := boolean(out[i]["is_bridge"]), boolean(out[j]["is_bridge"])
		if bi != bj {
			return !bi
		}
		return str(out[i]["slot"]) < str(out[j]["slot"])
	})
	return out
}

// readHwSensors agrega todos os sensores de hardware 100% lidos (zero setpoints, zero hardcoded).
func readHwSensors(sysRoot string, wifi2, wifi5 M) M {
	tz := readThermalDetails(sysRoot, wifi2, wifi5)
	cpu := readCpuResidency(sysRoot)
	pcie := readPcieLinks(sysRoot)
	if len(tz) == 0 && len(cpu) == 0 && len(pcie) == 0 {
		return M{}
	}
	return M{
		"thermal_zones": tz,
		"cpu_residency": cpu,
		"pcie_links":    pcie,
	}
}

// --- Ring Buffer de Historico Hardware (RAM, zero forks) ---

type hwSample struct {
	TS     int64    `json:"ts"`
	VsysMV *float64 `json:"vsys_mv,omitempty"`
	TsxMV  *float64 `json:"tsx_mv,omitempty"`
	DcxoMV *float64 `json:"dcxo_mv,omitempty"`
	SocC   *float64 `json:"soc_c,omitempty"`
	Md5gC  *float64 `json:"md5g_c,omitempty"`
	NrpaC  *float64 `json:"nrpa_c,omitempty"`
	PmicC  *float64 `json:"pmic_c,omitempty"`
	Wifi5C *float64 `json:"wifi5_c,omitempty"`
	CpuMHz *int     `json:"cpu_mhz,omitempty"`
	FanRPM *int     `json:"fan_rpm,omitempty"`
}

type HwHistory struct {
	mu      sync.Mutex
	sysRoot string
	cap     int
	items   []hwSample
	vsysMin *float64
	vsysMax *float64
	vsysN   int
	lastTS  int64
}

func NewHwHistory(sysRoot string, capacity int) *HwHistory {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	if capacity <= 0 {
		capacity = 360 // 30 min a 5s
	}
	return &HwHistory{
		sysRoot: sysRoot,
		cap:     capacity,
		items:   make([]hwSample, 0, capacity),
	}
}

func fPtr(v float64) *float64 { return &v }
func iPtr(v int) *int         { return &v }

// SampleSysfs coleta uma amostra leve diretamente via sysfs (zero shell forks) e atualiza min/max/droop de VSYS.
func (h *HwHistory) SampleSysfs(wifi5C *float64, fanRPM *int) {
	now := time.Now().Unix()
	pwr := readPowerTelemetry(h.sysRoot)
	tzs := readThermalDetails(h.sysRoot, nil, nil)

	s := hwSample{TS: now, Wifi5C: wifi5C, FanRPM: fanRPM}
	if v, ok := toFloat(pwr["vsys_mv"]); ok {
		s.VsysMV = fPtr(roundN(v, 1))
	}
	if chs, ok := pwr["channels"].([]M); ok {
		for _, ch := range chs {
			switch str(ch["id"]) {
			case "tsx_crystal":
				if v, ok := toFloat(ch["mv"]); ok {
					s.TsxMV = fPtr(roundN(v, 1))
				}
			case "dcxo_osc":
				if v, ok := toFloat(ch["mv"]); ok {
					s.DcxoMV = fPtr(roundN(v, 1))
				}
			}
		}
	}
	for _, z := range tzs {
		tc, ok := toFloat(z["temp_c"])
		if !ok {
			continue
		}
		switch str(z["id"]) {
		case "soc_max":
			s.SocC = fPtr(tc)
		case "md_5g":
			s.Md5gC = fPtr(tc)
		case "nrpa_ntc":
			s.NrpaC = fPtr(tc)
		case "pmic":
			s.PmicC = fPtr(tc)
		}
	}
	if khz, err := strconv.Atoi(readTrimFile(filepath.Join(h.sysRoot, "devices", "system", "cpu", "cpufreq", "policy0", "scaling_cur_freq"))); err == nil && khz > 0 {
		s.CpuMHz = iPtr(int(math.Round(float64(khz) / 1000.0)))
	}

	// Nao grava amostra vazia em hosts sem sensores (ex.: dev Windows)
	if s.VsysMV == nil && s.SocC == nil && s.CpuMHz == nil {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if s.VsysMV != nil {
		v := *s.VsysMV
		if h.vsysMin == nil || v < *h.vsysMin {
			h.vsysMin = fPtr(v)
		}
		if h.vsysMax == nil || v > *h.vsysMax {
			h.vsysMax = fPtr(v)
		}
		h.vsysN++
	}
	if len(h.items) > 0 && now-h.lastTS < 4 {
		// Atualiza a ultima amostra se vier rapido demais
		h.items[len(h.items)-1] = s
		return
	}
	h.lastTS = now
	if len(h.items) >= h.cap {
		copy(h.items, h.items[1:])
		h.items[len(h.items)-1] = s
	} else {
		h.items = append(h.items, s)
	}
}

// EnrichPower injeta min/max/droop reais de VSYS acumulados desde o boot (ou ultimo reset).
func (h *HwHistory) EnrichPower(pwr M) M {
	if len(pwr) == 0 {
		return pwr
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if v, ok := toFloat(pwr["vsys_mv"]); ok {
		if h.vsysMin == nil || v < *h.vsysMin {
			h.vsysMin = fPtr(v)
		}
		if h.vsysMax == nil || v > *h.vsysMax {
			h.vsysMax = fPtr(v)
		}
		if h.vsysN == 0 {
			h.vsysN = 1
		}
	}
	if h.vsysMin != nil && h.vsysMax != nil {
		pwr["vsys_min_mv"] = roundN(*h.vsysMin, 1)
		pwr["vsys_max_mv"] = roundN(*h.vsysMax, 1)
		pwr["vsys_droop_mv"] = roundN(*h.vsysMax-*h.vsysMin, 1)
		pwr["vsys_samples"] = h.vsysN
	}
	return pwr
}

func (h *HwHistory) Snapshot() M {
	h.mu.Lock()
	defer h.mu.Unlock()
	cp := make([]hwSample, len(h.items))
	copy(cp, h.items)
	stats := M{"samples": h.vsysN}
	if h.vsysMin != nil && h.vsysMax != nil {
		stats["min_mv"] = roundN(*h.vsysMin, 1)
		stats["max_mv"] = roundN(*h.vsysMax, 1)
		stats["droop_mv"] = roundN(*h.vsysMax-*h.vsysMin, 1)
	}
	return M{
		"interval_s": 5,
		"capacity":   h.cap,
		"count":      len(cp),
		"vsys_stats": stats,
		"samples":    cp,
	}
}

func (h *HwHistory) Reset() M {
	h.mu.Lock()
	h.items = h.items[:0]
	h.vsysMin = nil
	h.vsysMax = nil
	h.vsysN = 0
	h.lastTS = 0
	h.mu.Unlock()
	h.SampleSysfs(nil, nil)
	return h.Snapshot()
}
