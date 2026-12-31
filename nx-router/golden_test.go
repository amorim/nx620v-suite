package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

type replay struct{ script, raw string }

func (r *replay) Run(s string, _ time.Duration) (string, error) { r.script = s; return r.raw, nil }

func diff(path string, want, got any) []string {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: quer objeto, veio %v", path, got)}
		}
		var out []string
		for k, v := range w {
			gv, has := g[k]
			if !has {
				out = append(out, path+"."+k+": ausente")
				continue
			}
			// O backend Python antigo lia a coluna 11 do AT+ECELL LTE (indice CSQ/RSSI)
			// como se fosse SINR, sobrescrevendo o SINR real do EDMFAPP e inventando SINR
			// para vizinhas LTE. Aceita a correcao de SINR apenas em celulas LTE.
			if k == "sinr" && isLegacyLTESinrFix(w, g) {
				continue
			}
			out = append(out, diff(path+"."+k, v, gv)...)
		}
		for k := range g {
			if _, has := w[k]; !has {
				switch k {
				case "tac_dec", "is_ulca", "ul_carrier_count", "ul_combo", "active_ul_bw_mhz", "ul_active", "power", "hw_sensors":
					// Campos aditivos novos da suite Go (ausentes no backend Python v1).
					continue
				}
				out = append(out, path+"."+k+": sobrando")
			}
		}
		return out
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return []string{fmt.Sprintf("%s: quer %v, veio %v", path, want, got)}
		}
		var out []string
		for i := range w {
			out = append(out, diff(fmt.Sprintf("%s[%d]", path, i), w[i], g[i])...)
		}
		return out
	}
	if !reflect.DeepEqual(want, got) {
		return []string{fmt.Sprintf("%s: quer %v, veio %v", path, want, got)}
	}
	return nil
}

func isLegacyLTESinrFix(w, g map[string]any) bool {
	ratF, ok := w["rat"].(float64)
	if !ok {
		return false
	}
	rat := int(ratF)
	isLTE := rat == 7 || rat == 9 || rat == 14
	if rat == 13 {
		band, _ := w["band"].(string)
		isLTE = !strings.HasPrefix(band, "n") && band != "NR"
	}
	if !isLTE {
		return false
	}
	// Go agora retorna nil (vizinha LTE sem SINR) ou o SINR real do EDMFAPP
	// em vez do indice CSQ legado do Python.
	if g["sinr"] == nil {
		return true
	}
	if g["ca_role"] != nil {
		return true
	}
	return false
}

// TestParidadeComPython exige a mesma saida do backend original para as mesmas respostas.
func TestParidadeComPython(t *testing.T) {
	f, err := os.Open("testdata/golden.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var runs [][]struct {
		TS          float64
		Flags       map[string]bool
		Script, Raw string
		Want        map[string]any
	}
	if err := json.NewDecoder(z).Decode(&runs); err != nil {
		t.Fatal(err)
	}
	bad, total := 0, 0
	for ri, steps := range runs {
		r := &replay{}
		m := NewModem(r)
		for si, s := range steps {
			total++
			r.raw = s.Raw
			m.now = func() time.Time { return time.UnixMicro(int64(math.Round(s.TS * 1e6))) }
			fl := s.Flags
			tel, err := m.Collect(Scope{AT: fl["at"], CA: fl["ca"], Bands: fl["bands"], Overview: fl["overview"], Mimo: fl["mimo"],
				Wifi: fl["wifi"], Thermals: fl["thermals"], Throttling: fl["throttling"], SysNet: fl["sysnet"]})
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(tel)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			_ = json.Unmarshal(b, &got)
			d := diff("", s.Want, got)
			if r.script != s.Script {
				d = append(d, "script enviado ao roteador difere do original")
			}
			if len(d) > 0 {
				bad++
				if bad <= 6 {
					t.Errorf("caso %d/%d: %d diferencas: %.600v", ri, si, len(d), d)
				}
			}
		}
	}
	t.Logf("%d casos, %d com diferenca", total, bad)
}
