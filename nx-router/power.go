package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type powerRailMeta struct {
	name  string
	label string
	group string
	order int
}

// powerRailCatalog seleciona apenas os trilhos PMIC reais e relevantes do NX620v (MediaTek T750 + MT635x),
// ignorando reguladores dummy/display sem uso no roteador.
var powerRailCatalog = map[string]powerRailMeta{
	"5_VBUCK1":   {name: "5_VBUCK1", label: "CPU (Vproc)", group: "cpu", order: 10},
	"vsram_proc": {name: "vsram_proc", label: "SRAM CPU", group: "cpu", order: 11},
	"vcore":      {name: "vcore", label: "SoC (Vcore)", group: "cpu", order: 12},
	"vsram_core": {name: "vsram_core", label: "SRAM Core", group: "cpu", order: 13},
	"vmd11":      {name: "vmd11", label: "Modem 5G/4G", group: "modem", order: 20},
	"vsram_md":   {name: "vsram_md", label: "SRAM Modem", group: "modem", order: 21},
	"vrfdig":     {name: "vrfdig", label: "RF Digital", group: "modem", order: 22},
	"vmd12":      {name: "vmd12", label: "Modem Rail 2", group: "modem", order: 23},
	"vrf18":      {name: "vrf18", label: "RF 1.8V", group: "modem", order: 24},
	"vrf13":      {name: "vrf13", label: "RF 1.3V", group: "modem", order: 25},
	"vrf09":      {name: "vrf09", label: "RF 0.9V", group: "modem", order: 26},
	"5_VBUCK3":   {name: "5_VBUCK3", label: "System Buck", group: "memory", order: 30},
	"vmddr":      {name: "vmddr", label: "DRAM VDD", group: "memory", order: 31},
	"vmddq":      {name: "vmddq", label: "DRAM VDDQ", group: "memory", order: 32},
	"vs1":        {name: "vs1", label: "PMIC VS1", group: "pmic", order: 40},
	"vs2":        {name: "vs2", label: "PMIC VS2", group: "pmic", order: 41},
	"vs3":        {name: "vs3", label: "PMIC VS3", group: "pmic", order: 42},
	"vusb":       {name: "vusb", label: "USB", group: "pmic", order: 43},
	"vsim1":      {name: "vsim1", label: "SIM 1", group: "sim", order: 50},
	"vsim2":      {name: "vsim2", label: "SIM 2", group: "sim", order: 51},
}

func readTrimFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// readPowerTelemetry le tensoes reais do PMIC MT635x (AUXADC + reguladores DVFS) diretamente via sysfs,
// sem spawn de shell. Devolve mapa vazio quando o host nao expoe sensores compativeis.
func readPowerTelemetry(sysRoot string) M {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	type railEntry struct {
		order int
		m     M
	}
	entries := []railEntry{}
	var vsysMV any

	// 1. Entrada principal do PMIC via AUXADC (mt635x-auxadc in_voltage0_BATADC_input, em mV)
	if devs, err := os.ReadDir(filepath.Join(sysRoot, "bus", "iio", "devices")); err == nil {
		for _, d := range devs {
			if !strings.HasPrefix(d.Name(), "iio:device") && !strings.HasPrefix(d.Name(), "iio_device") {
				continue
			}
			dir := filepath.Join(sysRoot, "bus", "iio", "devices", d.Name())
			name := readTrimFile(filepath.Join(dir, "name"))
			if !strings.Contains(strings.ToLower(name), "mt635") {
				continue
			}
			raw := readTrimFile(filepath.Join(dir, "in_voltage0_BATADC_input"))
			if mv, err := strconv.ParseFloat(raw, 64); err == nil && mv >= 1000 && mv <= 20000 {
				vsysMV = roundN(mv, 1)
				entries = append(entries, railEntry{
					order: 1,
					m: M{
						"id":    "vsys",
						"name":  "PMIC Entrada (VSYS)",
						"group": "pmic",
						"mv":    roundN(mv, 1),
						"v":     roundN(mv/1000.0, 3),
						"state": "enabled",
					},
				})
				break
			}
		}
	}

	// 2. Reguladores PMIC em /sys/class/regulator/regulator.*
	if regs, err := os.ReadDir(filepath.Join(sysRoot, "class", "regulator")); err == nil {
		seen := map[string]bool{}
		for _, d := range regs {
			if !strings.HasPrefix(d.Name(), "regulator.") {
				continue
			}
			dir := filepath.Join(sysRoot, "class", "regulator", d.Name())
			rName := readTrimFile(filepath.Join(dir, "name"))
			meta, ok := powerRailCatalog[rName]
			if !ok || seen[rName] {
				continue
			}
			uvRaw := readTrimFile(filepath.Join(dir, "microvolts"))
			uv, err := strconv.ParseFloat(uvRaw, 64)
			if err != nil || uv <= 0 {
				continue
			}
			st := readTrimFile(filepath.Join(dir, "state"))
			if st == "" {
				st = "unknown"
			}
			// Oculta trilhos RF secundarios quando desligados para manter a grade limpa.
			if st == "disabled" && (rName == "vrf18" || rName == "vrf13" || rName == "vrf09") {
				continue
			}
			seen[rName] = true
			mv := roundN(uv/1000.0, 2)
			entries = append(entries, railEntry{
				order: meta.order,
				m: M{
					"id":    meta.name,
					"name":  meta.label,
					"group": meta.group,
					"mv":    mv,
					"v":     roundN(mv/1000.0, 3),
					"state": st,
				},
			})
		}
	}

	if len(entries) == 0 {
		return M{}
	}
	// Ordenacao estavel por grupo/prioridade (insercao simples para slice pequeno)
	for i := 1; i < len(entries); i++ {
		cur := entries[i]
		j := i - 1
		for j >= 0 && entries[j].order > cur.order {
			entries[j+1] = entries[j]
			j--
		}
		entries[j+1] = cur
	}
	rails := make([]M, 0, len(entries))
	for _, e := range entries {
		rails = append(rails, e.m)
	}
	out := M{
		"available": true,
		"source":    "mt635x-sysfs",
		"rails":     rails,
	}
	if vsysMV != nil {
		out["vsys_mv"] = vsysMV
	}
	return out
}
