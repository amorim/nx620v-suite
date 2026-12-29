package main

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

type lteBand struct {
	band               int
	name, duplex       string
	low                float64
	earfcnLo, earfcnHi int
}
type umtsBand struct {
	band   int
	name   string
	offset float64
	lo, hi int
	step   float64
}
type nrBand struct {
	band   int
	name   string
	lo, hi float64
}

// roundN arredonda como o round() do Python (valor binario exato, empate para o par).
func roundN(v float64, n int) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', n, 64), 64)
	return r
}

func earfcnInfo(ch int) (*lteBand, float64) {
	if ch < 0 {
		return nil, 0
	}
	for i := range lteBands {
		b := &lteBands[i]
		if ch >= b.earfcnLo && ch <= b.earfcnHi {
			return b, roundN(b.low+0.1*float64(ch-b.earfcnLo), 2)
		}
	}
	return nil, 0
}

func uarfcnInfo(ch int) (band int, name string, freq float64, ok bool) {
	if ch <= 0 {
		return
	}
	for _, b := range umtsBands {
		if ch >= b.lo && ch <= b.hi {
			return b.band, b.name, roundN(b.offset+float64(ch)*b.step, 2), true
		}
	}
	if ch >= 1007 && ch <= 1087 {
		return 5, "W5 (850 MHz)", roundN(670.1+float64(ch)*0.2, 2), true
	}
	return
}

func nrarfcnBands(ch int) (freq float64, names []string, ok bool) {
	names = []string{}
	switch {
	case ch >= 0 && ch <= 599999:
		freq = roundN(0.005*float64(ch), 3)
	case ch >= 600000 && ch <= 2016666:
		freq = roundN(3000.0+0.015*float64(ch-600000), 3)
	case ch >= 2016667 && ch <= 3279165:
		freq = roundN(24250.08+0.06*float64(ch-2016667), 3)
	default:
		return
	}
	for _, b := range nrBands {
		if b.lo <= freq && freq <= b.hi {
			names = append(names, b.name)
		}
	}
	return freq, names, true
}

func decodeEpbsehWords(s, prefix string) []string {
	out := []string{}
	s = strings.Trim(strings.TrimSpace(s), `"`)
	if s == "" || len(s)%8 != 0 {
		return out
	}
	for w := 0; w < len(s)/8; w++ {
		v, err := strconv.ParseUint(s[w*8:w*8+8], 16, 32)
		if err != nil {
			return []string{}
		}
		for bit := 0; bit < 32; bit++ {
			if v&(1<<bit) != 0 {
				out = append(out, prefix+strconv.Itoa(w*32+bit+1))
			}
		}
	}
	return out
}

func decodeEpbseh(raw string) M {
	for _, ln := range lines(raw) {
		s := strings.TrimSpace(ln)
		if !strings.HasPrefix(s, "+EPBSEH:") {
			continue
		}
		p := strings.Split(s[len("+EPBSEH:"):], ",")
		for i := range p {
			p[i] = strings.Trim(strings.TrimSpace(p[i]), `"`)
		}
		if len(p) < 4 {
			return M{}
		}
		return M{
			"gsm_hex": p[0], "umts_hex": p[1], "lte_hex": p[2], "nr_hex": p[3],
			"umts": decodeEpbsehWords(p[1], "W"),
			"lte":  decodeEpbsehWords(p[2], "B"),
			"nr":   decodeEpbsehWords(p[3], "N"),
		}
	}
	return M{}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func formatPlmn(mcc, mnc string) string {
	mcc, mnc = strings.TrimSpace(mcc), strings.TrimSpace(mnc)
	if !isDigits(mcc) || !isDigits(mnc) {
		return ""
	}
	if len(mnc) < 2 {
		mnc = "0" + mnc
	}
	return mcc + mnc
}

func plmnOperator(mcc, mnc string) string {
	code := formatPlmn(mcc, mnc)
	if n, ok := plmnOperators[code]; ok {
		return n
	}
	if code == "" {
		return "-"
	}
	return code
}

func in(v int, set ...int) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

// cellIDToEnb devolve eNB/gNB e setor; nil quando o ID nao e valido.
func cellIDToEnb(id string, rat int) (enb, sector any) {
	s := strings.Trim(strings.TrimSpace(id), `"`)
	if strings.Trim(strings.ToUpper(s), "F0") == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(s, 16, 64)
	if err != nil || v <= 0 {
		return nil, nil
	}
	switch {
	case in(rat, 7, 9, 14):
		return int(v >> 8), int(v & 0xFF)
	case rat == 13:
		if v > 0xFFFFFFF {
			return int(v >> 12), int(v & 0xFFF)
		}
		return int(v >> 8), int(v & 0xFF)
	case in(rat, 8, 10, 11, 12):
		return int(v >> 12), int(v & 0xFFF)
	case in(rat, 2, 4, 5, 6) && v > 0xFFFF:
		return int(v >> 16), int(v & 0xFFFF)
	}
	return int(v), nil
}

var reInt = regexp.MustCompile(`^-?[0-9]+$`)

// pInt e o _parse_int do Python: ok=false equivale a None.
func pInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if !reInt.MatchString(s) {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	return v, err == nil
}

func validRaw(v int, ok bool) bool {
	return ok && !in(v, 255, 32767, -32768, 65535, -32767)
}

func between(v, lo, hi float64) bool { return v >= lo && v <= hi }

// bwMHz devolve int quando inteiro e uma casa decimal caso contrario, como no Python.
func bwMHz(khz int) any {
	if khz <= 0 {
		return nil
	}
	return intOrRound1(float64(khz) / 1000)
}

func intOrRound1(v float64) any {
	if v == math.Trunc(v) {
		return int(v)
	}
	return roundN(v, 1)
}
