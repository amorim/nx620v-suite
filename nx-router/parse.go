package main

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func fields(s string) []string {
	p := strings.Split(s, ",")
	for i := range p {
		p[i] = strings.TrimSpace(p[i])
	}
	return p
}

var reEcell = regexp.MustCompile(`(?m)^\+ECELL:\s*(.+)`)

// parseEcell interpreta AT+ECELL: 15 colunas por celula no T750.
func parseEcell(raw string) []M {
	out := []M{}
	m := reEcell.FindStringSubmatch(strings.ReplaceAll(raw, "\r", ""))
	if m == nil {
		return out
	}
	tok := fields(m[1])
	if !isDigits(tok[0]) {
		return out
	}
	count, _ := strconv.Atoi(tok[0])
	f := tok[1:]
	n := min(count, len(f)/15)
	firstRat := 0
	for i := 0; i < n; i++ {
		ch := f[i*15 : (i+1)*15]
		num := func(k int) (int, bool) { return pInt(ch[k]) }
		rat, ok := num(0)
		if !ok {
			rat = -1
		}
		if i == 0 {
			firstRat = rat
		}
		cid, tac := strings.Trim(ch[1], `"`), strings.Trim(ch[2], `"`)
		mcc, mnc := strings.Trim(ch[3], `"`), strings.Trim(ch[4], `"`)
		pci, pciOK := num(5)
		pciOK = pciOK && pci >= 0 && pci <= 1007
		arfcn, arOK := num(14)
		arOK = arOK && arfcn >= 0

		cidOK, tacOK := true, true
		switch strings.ToUpper(cid) {
		case "", "00FFFFFFF", "FFFFFFF", "FFFFFFFF", "FFFFFFFFF", "0", "0000000", "00000000":
			cidOK = false
		}
		switch strings.ToUpper(tac) {
		case "", "FFFF", "FFFFFF", "FFFFFFF", "0":
			tacOK = false
		}
		// Vizinhas NR podem trazer CID; so outra tecnologia com CID e TAC validos tambem e servidora.
		serving := i == 0 || (rat != firstRat && cidOK && tacOK)

		var rsrp, rsrq, sinr, freq any
		band := "-"
		isLTEch := false
		if arOK {
			b, _ := earfcnInfo(arfcn)
			isLTEch = b != nil
		}
		endcNR := rat == 13 && arOK && arfcn >= 100000 && !isLTEch
		switch {
		case in(rat, 7, 9, 14) || (rat == 13 && !endcNR):
			v8, o8 := num(8)
			v6, o6 := num(6)
			v9, o9 := num(9)
			v11, _ := num(11)
			// Em LTE no AT+ECELL (MediaTek T750), a coluna 11 e o indice CSQ/RSSI
			// (equivalente ao AT+CSQ), nao SINR. O SINR LTE real da celula servidora
			// vem de AT+EDMFAPP=6,10 (mesclado em mergeCarriers); vizinhas LTE nao
			// reportam SINR no AT+ECELL.
			if !(v8 == 0 && v9 == 0 && v11 == 0) {
				if validRaw(v8, o8) && v8 != 0 {
					if c := roundN(float64(v8)/4, 1); c >= -145 && c < 0 {
						rsrp = c
					}
				} else if validRaw(v6, o6) && v6 > 0 && v6 <= 97 {
					rsrp = float64(-140 + v6)
				}
				if validRaw(v9, o9) && !(v9 == 0 && rsrp == nil) {
					if c := roundN(float64(v9)/4, 1); between(c, -40, 0) {
						rsrq = c
					}
				}
			}
			if arOK {
				if b, fr := earfcnInfo(arfcn); b != nil {
					band, freq = fmt.Sprintf("B%d", b.band), fr
				}
			}
		case in(rat, 8, 10, 11, 12) || endcNR:
			// Em NR, 0 significa ausencia de medicao.
			if v, o := num(6); validRaw(v, o) && v > 0 {
				if c := float64(-156 + v); between(c, -156, -25) {
					rsrp = c
				}
			}
			if v, o := num(7); validRaw(v, o) && v > 0 {
				if c := roundN(-43+float64(v)*0.5, 1); between(c, -43, 20) {
					rsrq = c
				}
			}
			if v, o := num(11); validRaw(v, o) && v > 0 && v <= 127 {
				if c := roundN(-23+float64(v)*0.5, 1); between(c, -23, 45) {
					sinr = c
				}
			}
			if arOK {
				fr, names, ok := nrarfcnBands(arfcn)
				if ok {
					freq = fr
				}
				band = "NR"
				if len(names) > 0 {
					for k := range names {
						names[k] = strings.Fields(names[k])[0]
					}
					band = strings.Join(names, "/")
				}
			}
		case rat >= 0 && rat <= 6:
			is3g := in(rat, 2, 4, 5, 6)
			v6, o6 := num(6)
			v8, o8 := num(8)
			if validRaw(v8, o8) && v8 < 0 {
				if c := roundN(float64(v8)/4, 1); between(c, -130, -25) {
					rsrp = c
				}
			} else if validRaw(v6, o6) && v6 > 0 {
				base := -111
				if is3g {
					base = -121
				}
				if c := float64(base + v6); between(c, -125, -25) {
					rsrp = c
				}
			}
			band = "2G"
			if is3g {
				if v, o := num(9); validRaw(v, o) && v < 0 {
					if c := roundN(float64(v)/4, 1); between(c, -32, 0) {
						rsrq = c
					}
				}
				if v, o := num(7); rsrq == nil && validRaw(v, o) && v >= 0 && v <= 49 {
					rsrq = roundN(-24.5+float64(v)*0.5, 1)
				}
				band = "3G"
				if arOK {
					if b, _, fr, ok := uarfcnInfo(arfcn); ok {
						band, freq = fmt.Sprintf("W%d", b), fr
					}
				}
			}
		}
		enb, sector := cellIDToEnb(cid, rat)
		name, ok := activeRatNames[rat]
		if !ok {
			name = fmt.Sprintf("RAT(%d)", rat)
		}
		c := M{
			"is_serving": serving, "rat": rat, "rat_name": name, "cell_id": "", "enb_id": enb,
			"sector_id": sector, "tac": "", "tac_dec": nil, "mcc": "", "mnc": "", "plmn": formatPlmn(mcc, mnc),
			"operator": plmnOperator(mcc, mnc), "pci": optInt(pci, pciOK), "arfcn": optInt(arfcn, arOK),
			"band": band, "freq_mhz": freq, "rsrp": rsrp, "rsrq": rsrq, "sinr": sinr,
		}
		if cidOK {
			c["cell_id"] = cid
		}
		if tacOK {
			c["tac"] = tac
			if tv, err := strconv.ParseInt(tac, 16, 64); err == nil && tv >= 0 {
				c["tac_dec"] = int(tv)
			}
		}
		if isDigits(mcc) {
			c["mcc"] = mcc
		}
		if isDigits(mnc) {
			c["mnc"] = mnc
		}
		out = append(out, c)
	}
	return out
}

type optVals []struct {
	v  int
	ok bool
}

func parseVals(s string) optVals {
	p := strings.Split(s, ",")
	o := make(optVals, len(p))
	for i, t := range p {
		o[i].v, o[i].ok = pInt(t)
	}
	return o
}

// rng devolve o valor da coluna i quando existe e esta em [lo, hi].
func (o optVals) rng(i, lo, hi int) any {
	if i < len(o) && o[i].ok && o[i].v >= lo && o[i].v <= hi {
		return o[i].v
	}
	return nil
}

func (o optVals) at(i int) (int, bool) {
	if i < len(o) {
		return o[i].v, o[i].ok
	}
	return 0, false
}

var (
	reMeas  = regexp.MustCompile(`^\+EDMFAPP:\s*6,10,\s*"([^"]+)"\s*,(.*)$`)
	reCA    = regexp.MustCompile(`^\+EDMFAPP:\s*6,4,\s*"([^"]+)"\s*,(.*)$`)
	reCA3G  = regexp.MustCompile(`^\+EDMFAPP:\s*6,4,\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)$`)
	reSccNo = regexp.MustCompile(`SCC\s*(\d+)`)
)

// parseMeas interpreta AT+EDMFAPP=6,10 (sinal por portadora).
func parseMeas(raw string) map[string]M {
	out := map[string]M{}
	for _, ln := range lines(raw) {
		m := reMeas.FindStringSubmatch(strings.TrimSpace(ln))
		if m == nil {
			continue
		}
		label := strings.TrimSpace(m[1])
		v := parseVals(m[2])
		e := M{}
		if strings.HasPrefix(strings.ToUpper(label), "NR") {
			if x := v.rng(3, 1, 126); x != nil {
				if c := float64(-156 + x.(int)); between(c, -156, -25) {
					e["rsrp"] = c
				}
			}
			if x := v.rng(4, 1, 126); x != nil {
				e["rsrq"] = roundN(-43+float64(x.(int))*0.5, 1)
				if e["rsrq"].(float64) > 20 {
					delete(e, "rsrq")
				}
			}
			if x := v.rng(10, 1, 127); x != nil {
				e["sinr"] = roundN(-23+float64(x.(int))*0.5, 1)
			}
		} else {
			rssi, rssiOK := v.at(5)
			rp, rpOK := v.at(2)
			rq, rqOK := v.at(3)
			// SCC desativada: rssi -140 com indices sentinela.
			dead := rssiOK && rssi == -140 && (!rpOK || in(rp, 0, 1)) && (!rqOK || in(rq, -1, 0))
			if !dead {
				if rssiOK && rssi >= -139 && rssi <= -20 {
					e["rssi"] = float64(rssi)
				}
				if rpOK && rp >= 1 && rp < 120 {
					if c := float64(-140 + rp); c > -140 && c <= -25 {
						e["rsrp"] = c
					}
				}
				if e["rsrp"] != nil {
					if x := v.rng(3, 0, 40); x != nil {
						e["rsrq"] = roundN(-20+float64(x.(int))*0.5, 1)
					}
					if x := v.rng(4, 0, 127); x != nil {
						if c := roundN(-20+float64(x.(int))*0.5, 1); c <= 45 {
							e["sinr"] = c
						}
					}
				}
			}
		}
		out[label] = e
	}
	return out
}

var carrierKeys = []string{
	"scs_khz", "rsrp", "rsrq", "sinr", "rssi", "cqi", "ri", "ul_ri", "dl_mod", "dl_mod_name",
	"ul_mod", "ul_mod_name", "dl_mcs", "ul_mcs", "dl_prb", "tx_pwr",
}

func modName(v any) any {
	if i, ok := v.(int); ok {
		if n, ok := modNames[i]; ok {
			return n
		}
	}
	return nil
}

func scsKHz(v optVals, band int) any {
	x, ok := v.at(21)
	if !ok {
		return nil
	}
	if x >= 0 && x <= 4 {
		x = 15 << x
	}
	if (band < 257 && in(x, 15, 30, 60)) || (band >= 257 && in(x, 60, 120, 240)) {
		return x
	}
	return nil
}

func parseCarriers(rawCA string, meas map[string]M) []M {
	out := []M{}
	for _, ln := range lines(rawCA) {
		ln = strings.TrimSpace(ln)
		m := reCA.FindStringSubmatch(ln)
		if m == nil {
			// 3G vem sem rotulo: banda, PSC, UARFCN.
			if g := reCA3G.FindStringSubmatch(ln); g != nil {
				b, _ := strconv.Atoi(g[1])
				psc, _ := strconv.Atoi(g[2])
				ch, _ := strconv.Atoi(g[3])
				if b >= 1 && b <= 32 && psc <= 511 && ch >= 400 {
					c := M{
						"label": "UMTS PCC", "role": "PCC", "tech": "UMTS", "rat": 2, "rat_name": "3G (WCDMA)",
						"is_pcc": true, "is_scc": false, "dl_state": 2, "ul_state": 2, "band_num": b,
						"band": fmt.Sprintf("W%d", b), "pci": psc, "arfcn": ch, "freq_mhz": nil,
						"dl_bw_khz": 5000, "ul_bw_khz": 5000, "dl_bw_mhz": 5, "ul_bw_mhz": 5,
					}
					for _, k := range carrierKeys {
						c[k] = nil
					}
					if _, _, f, ok := uarfcnInfo(ch); ok {
						c["freq_mhz"] = f
					}
					out = append(out, c)
				}
			}
			continue
		}
		label := strings.TrimSpace(m[1])
		up := strings.ToUpper(label)
		if !strings.HasPrefix(up, "LTE ") && !strings.HasPrefix(up, "NR ") {
			continue
		}
		v := parseVals(m[2])
		isNR, isPCC := strings.HasPrefix(up, "NR"), strings.Contains(up, "PCC")
		bwT := lteBwKHz
		if isNR {
			bwT = nrBwKHz
		}
		base := 0
		c := M{}
		for _, k := range carrierKeys {
			c[k] = nil
		}
		if isPCC {
			if len(v) < 5 {
				continue
			}
		} else {
			if len(v) < 7 {
				continue
			}
			base = 2
			if v[0].v == 0 && v[1].v == 0 { // zero ou ausente
				continue
			}
			c["dl_state"], c["ul_state"] = optInt(v[0].v, v[0].ok), optInt(v[1].v, v[1].ok)
		}
		band, bandOK := v.at(base)
		if !bandOK || band <= 0 || band >= 255 {
			continue
		}
		code := func(i int) (int, bool) {
			x, ok := v.at(i)
			khz, found := bwT[x]
			return khz, ok && found
		}
		dlK, dlOK := code(base + 3)
		ulK, ulOK := code(base + 4)
		if isPCC {
			c["dl_state"], c["ul_state"] = 2, 0
			if ulOK {
				c["ul_state"] = 2
			}
			if len(v) >= 13 {
				c["ri"], c["ul_ri"] = v.rng(5, 1, 4), v.rng(6, 1, 4)
				c["ul_mod"], c["dl_mod"] = v.rng(7, 0, 4), v.rng(8, 0, 4)
				c["ul_mcs"], c["dl_mcs"] = v.rng(11, 0, 31), v.rng(12, 0, 31)
				c["dl_mod_name"], c["ul_mod_name"] = modName(c["dl_mod"]), modName(c["ul_mod"])
			}
			c["tx_pwr"] = v.rng(13, -50, 35)
			c["cqi"] = v.rng(16, 0, 15)
			c["dl_prb"] = v.rng(18, 0, 512)
			if isNR {
				c["scs_khz"] = scsKHz(v, band)
			}
		}
		maxPCI := 503
		if isNR {
			maxPCI = 1007
		}
		arfcn, arOK := v.at(base + 2)
		arOK = arOK && arfcn >= 0
		c["label"], c["band_num"], c["is_pcc"], c["is_scc"] = label, band, isPCC, !isPCC
		c["pci"], c["arfcn"] = v.rng(base+1, 0, maxPCI), optInt(arfcn, arOK)
		c["freq_mhz"] = nil
		if isNR {
			c["tech"], c["rat"], c["rat_name"], c["band"] = "NR", 11, "5G (NR)", fmt.Sprintf("n%d", band)
			if f, _, ok := nrarfcnBands(arfcn); arOK && ok {
				c["freq_mhz"] = f
			}
		} else {
			c["tech"], c["rat"], c["rat_name"], c["band"] = "LTE", 7, "4G (LTE)", fmt.Sprintf("B%d", band)
			if b, f := earfcnInfo(arfcn); arOK && b != nil {
				c["freq_mhz"] = f
			}
		}
		c["role"] = "PCC"
		if !isPCC {
			c["role"] = "SCC"
			if g := reSccNo.FindStringSubmatch(up); g != nil {
				n, _ := strconv.Atoi(g[1])
				c["role"] = fmt.Sprintf("SCC %d", n)
			}
		}
		c["dl_bw_khz"], c["ul_bw_khz"] = optInt(dlK, dlOK), optInt(ulK, ulOK)
		c["dl_bw_mhz"], c["ul_bw_mhz"] = nil, nil
		if dlOK {
			c["dl_bw_mhz"] = bwMHz(dlK)
		}
		if ulOK {
			c["ul_bw_mhz"] = bwMHz(ulK)
		}
		for _, k := range []string{"rsrp", "rsrq", "sinr", "rssi"} {
			c[k] = meas[label][k]
		}
		out = append(out, c)
	}
	return out
}

func sumBw(cs []M, key string) any {
	t := 0.0
	for _, c := range cs {
		f, _ := toFloat(c[key])
		t += f
	}
	if t <= 0 {
		return nil
	}
	return intOrRound1(t)
}

// parseCA junta AT+EDMFAPP=6,4 (portadoras) e 6,10 (medicoes).
func parseCA(rawCA, rawMeas string) M {
	cs := parseCarriers(rawCA, parseMeas(rawMeas))
	names := map[string][]string{}
	ulNames := map[string][]string{}
	active := []M{}
	ulActive := []M{}
	var pcc, nrPCC, ltePCC M
	parts := []string{}
	for _, c := range cs {
		tech := c["tech"].(string)
		names[tech] = append(names[tech], c["band"].(string))
		if boolean(c["is_pcc"]) || integer(c["dl_state"]) == 2 {
			active = append(active, c)
		}
		isUlAct := integer(c["ul_state"]) == 2
		c["ul_active"] = isUlAct
		if isUlAct {
			ulActive = append(ulActive, c)
			ulNames[tech] = append(ulNames[tech], c["band"].(string))
		}
		if boolean(c["is_pcc"]) {
			if pcc == nil {
				pcc = c
			}
			if tech == "NR" && nrPCC == nil {
				nrPCC = c
			}
			if tech == "LTE" && ltePCC == nil {
				ltePCC = c
			}
		}
		p := c["band"].(string)
		if c["dl_bw_mhz"] != nil {
			p += "(" + pyNum(c["dl_bw_mhz"]) + "M)"
		}
		parts = append(parts, p)
	}
	lte, nr, umts := strings.Join(names["LTE"], "+"), strings.Join(names["NR"], "+"), strings.Join(names["UMTS"], "+")
	endc := lte != "" && nr != ""
	combo := lte + nr
	if endc {
		combo = lte + " + " + nr
	} else if combo == "" {
		combo = umts
	}
	ulLte, ulNr, ulUmts := strings.Join(ulNames["LTE"], "+"), strings.Join(ulNames["NR"], "+"), strings.Join(ulNames["UMTS"], "+")
	ulCombo := ulLte + ulNr
	if ulLte != "" && ulNr != "" {
		ulCombo = ulLte + " + " + ulNr
	} else if ulCombo == "" {
		ulCombo = ulUmts
	}
	if pcc == nil && len(cs) > 0 {
		pcc = cs[0]
	}
	ref := pcc // em EN-DC a referencia de RF e a portadora NR
	if nrPCC != nil {
		ref = nrPCC
	}
	if !endc {
		ltePCC = nil
	}
	total := sumBw(cs, "dl_bw_mhz")
	summary := strings.Join(parts, " + ")
	if summary != "" {
		if total != nil {
			summary += " = " + pyNum(total) + " MHz"
		}
		if len(cs) > 1 {
			summary += fmt.Sprintf(" (%dCC)", len(cs))
		}
	}
	o := M{
		"active": len(cs) > 0, "is_ca": len(cs) > 1, "carrier_count": len(cs), "active_carrier_count": len(active),
		"is_ulca": len(ulActive) > 1, "ul_carrier_count": len(ulActive), "ul_combo": ulCombo,
		"active_ul_bw_mhz": sumBw(ulActive, "ul_bw_mhz"),
		"lte_count": len(names["LTE"]), "nr_count": len(names["NR"]), "is_endc": endc, "combo": combo,
		"lte_combo": lte, "nr_combo": nr, "umts_combo": umts, "total_dl_bw_mhz": total,
		"active_dl_bw_mhz": sumBw(active, "dl_bw_mhz"), "total_ul_bw_mhz": sumBw(cs, "ul_bw_mhz"),
		"summary": summary, "carriers": cs, "source": "none", "rf_tech": ref["tech"],
	}
	if len(cs) > 0 {
		o["source"] = "edmfapp"
	}
	for _, k := range [][2]string{{"band", "band"}, {"pci", "pci"}, {"arfcn", "arfcn"}, {"bw_mhz", "dl_bw_mhz"}, {"rsrp", "rsrp"}, {"rsrq", "rsrq"}, {"sinr", "sinr"}} {
		o["rf_"+k[0]] = ref[k[1]]
		o["anchor_"+k[0]] = ltePCC[k[1]]
	}
	for _, k := range carrierKeys {
		if k != "rsrp" && k != "rsrq" && k != "sinr" && k != "rssi" {
			o[k] = ref[k]
		}
	}
	return o
}

var rePort = regexp.MustCompile(`port=(\d+)\s+dev=(\S+)\s+group=(-?\d+)`)

func parseEthPorts(phy, bridge, eth1 string) []M {
	type utp struct {
		idx int
		dev string
	}
	var utps []utp
	for _, ln := range lines(bridge) {
		if m := rePort.FindStringSubmatch(ln); m != nil && !strings.HasPrefix(m[3], "-") {
			i, _ := strconv.Atoi(m[1])
			utps = append(utps, utp{i, m[2]})
		}
	}
	if len(utps) == 0 {
		utps = []utp{{1, "eth0.3"}, {2, "eth0.4"}}
	}
	sort.SliceStable(utps, func(a, b int) bool { return utps[a].idx < utps[b].idx })
	rows := [][]string{}
	for _, ln := range lines(phy) {
		if f := strings.Fields(ln); len(f) > 0 {
			rows = append(rows, f)
		}
	}
	cell := func(r, i int) string {
		if r < len(rows) && i < len(rows[r]) {
			return rows[r][i]
		}
		return ""
	}
	out := []M{}
	for n, u := range utps {
		up := cell(0, u.idx) == "1"
		p := M{
			"id": fmt.Sprintf("lan%d", n+1), "label": fmt.Sprintf("LAN %d", n+1), "dev": u.dev, "utp": u.idx,
			"max_speed": "1G", "up": up, "speed": nil, "speed_short": nil, "speed_mbps": nil, "duplex": nil,
		}
		if up {
			if s := cell(1, u.idx); s != "" {
				p["speed_short"] = s
				for _, t := range []struct {
					raw, short string
					mbps       int
				}{{"1000M", "1G", 1000}, {"100M", "100M", 100}, {"10M", "10M", 10}, {"2500M", "2.5G", 2500}} {
					if strings.ToUpper(s) == t.raw {
						p["speed_short"], p["speed_mbps"], p["speed"] = t.short, t.mbps, fmt.Sprintf("%dMb/s", t.mbps)
					}
				}
			}
			switch strings.ToUpper(cell(2, u.idx)) {
			case "FD":
				p["duplex"] = "Full"
			case "HD":
				p["duplex"] = "Half"
			}
		}
		out = append(out, p)
	}
	kv := map[string]string{}
	for _, ln := range lines(eth1) {
		if k, v, ok := strings.Cut(ln, ":"); ok {
			kv[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	p := M{
		"id": "eth1", "label": "2.5G", "dev": "eth1", "utp": nil, "max_speed": "2.5G", "up": kv["link"] == "1",
		"speed": nil, "speed_short": nil, "speed_mbps": nil, "duplex": nil,
	}
	if kv["link"] == "1" {
		if s := kv["speed"]; isDigits(s) {
			if n, _ := strconv.Atoi(s); n > 0 {
				p["speed_mbps"], p["speed"], p["speed_short"] = n, fmt.Sprintf("%dMb/s", n), fmt.Sprintf("%dM", n)
				if n >= 2500 {
					p["speed_short"] = "2.5G"
				} else if n >= 1000 {
					p["speed_short"] = "1G"
				}
			}
		}
		switch kv["duplex"] {
		case "1":
			p["duplex"] = "Full"
		case "0":
			p["duplex"] = "Half"
		}
	}
	return append(out, p)
}

func sysfsPortCarrier(dev string) (up bool, ok bool) {
	if dev == "" || strings.Contains(dev, "/") {
		return false, false
	}
	b, err := os.ReadFile("/sys/class/net/" + dev + "/carrier")
	if err != nil {
		return false, false
	}
	switch strings.TrimSpace(string(b)) {
	case "1":
		return true, true
	case "0":
		return false, true
	default:
		return false, false
	}
}

// stabilizeEthPorts reconciles /proc/rtl8367s/phy_status against the kernel driver's
// mutex-locked /sys/class/net/<dev>/carrier state. On the NX620v, concurrent MDIO reads
// from /proc/rtl8367s/phy_status and the 1s rtl822x kworker cause transient false
// link-up/down spikes on LAN ports; sysfs carrier is immune to that race.
func stabilizeEthPorts(ports, prev []M, readCarrier func(string) (bool, bool)) []M {
	if readCarrier == nil {
		readCarrier = sysfsPortCarrier
	}
	prevByID := map[string]M{}
	for _, pr := range prev {
		if id := str(pr["id"]); id != "" {
			prevByID[id] = pr
		}
	}
	for _, p := range ports {
		id := str(p["id"])
		if !strings.HasPrefix(id, "lan") {
			continue
		}
		dev := str(p["dev"])
		carUp, ok := readCarrier(dev)
		if !ok {
			continue
		}
		if !carUp {
			p["up"] = false
			p["speed"], p["speed_short"], p["speed_mbps"], p["duplex"] = nil, nil, nil, nil
		} else if !boolean(p["up"]) {
			p["up"] = true
			if pr := prevByID[id]; pr != nil && boolean(pr["up"]) {
				p["speed"], p["speed_short"], p["speed_mbps"], p["duplex"] = pr["speed"], pr["speed_short"], pr["speed_mbps"], pr["duplex"]
			}
		}
	}
	return ports
}

func netPortUp(state, carrier, flags string) bool {
	state = strings.ToLower(strings.TrimSpace(state))
	if f, err := strconv.ParseInt(strings.TrimSpace(flags), 0, 64); err == nil && f&1 == 0 {
		return false
	}
	return state != "down" && (state == "up" || strings.TrimSpace(carrier) == "1")
}

var reChan = regexp.MustCompile(`Channel=(\d+)`)

func parseWifiRadio(iface, dat, iwcfg string, up bool) M {
	kv := map[string]string{}
	for _, ln := range lines(dat) {
		if k, v, ok := strings.Cut(ln, "="); ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	ch := kv["Channel"]
	if m := reChan.FindStringSubmatch(iwcfg); m != nil && m[1] != "0" {
		ch = m[1]
	} else if ch == "0" {
		ch = "Auto"
	}
	if ch == "" {
		ch = "--"
	}
	first := func(k string) string { s, _, _ := strings.Cut(kv[k], ";"); return strings.TrimSpace(s) }
	bw := "20MHz"
	if first("HT_BW") == "1" {
		bw = "40MHz"
	}
	freq := "2.4GHz"
	if iface == "rai0" {
		freq = "5GHz"
		switch first("VHT_BW") {
		case "2":
			bw = "160MHz"
		case "1":
			bw = "80MHz"
		}
	}
	r := M{
		"name": iface, "operatingFrequencyBand": freq, "channel": ch, "operatingChannelBandwidth": bw,
		"currentOperatingChannelBandwidth": bw, "transmitPower": kv["TxPower"], "ssid": kv["SSID1"], "source": "ssh",
	}
	setRadioUp(r, up)
	return r
}

func setRadioUp(r M, up bool) {
	r["enable"], r["status"] = "0", "Down"
	if up {
		r["enable"], r["status"] = "1", "Up"
	}
}
