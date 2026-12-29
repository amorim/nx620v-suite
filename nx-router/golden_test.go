package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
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
			out = append(out, diff(path+"."+k, v, gv)...)
		}
		for k := range g {
			if _, has := w[k]; !has {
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
