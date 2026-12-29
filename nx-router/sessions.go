package main

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Sessions grava a telemetria em arquivos na RAM (/tmp), para poupar a flash: reiniciar o roteador apaga tudo.
type Sessions struct {
	dir string

	mu     sync.Mutex
	list   []*Session
	rec    *Session
	file   *os.File
	lastRF any
}

type Session struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Started float64  `json:"started_at"`
	Ended   *float64 `json:"ended_at"`
	Notes   string   `json:"notes"`
	Count   int      `json:"sample_count"`
	size    int
}

const maxSessionBytes, maxSessions = 8 << 20, 10

func NewSessions(dir string) (*Sessions, error) {
	_ = os.RemoveAll(dir) // sobras de uma execucao anterior: o indice so existe na memoria
	return &Sessions{dir: dir}, os.MkdirAll(dir, 0o700)
}

func (s *Sessions) path(id int) string { return filepath.Join(s.dir, fmt.Sprintf("%d.jsonl", id)) }

func (s *Sessions) Recording() any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rec == nil {
		return nil
	}
	return s.rec.ID
}

func (s *Sessions) List(limit, off int) []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := []Session{}
	for i := len(s.list) - 1 - off; i >= 0 && len(o) < limit; i-- {
		o = append(o, *s.list[i])
	}
	return o
}

func (s *Sessions) stop() {
	if s.rec != nil {
		t := unixNow(time.Now())
		s.rec.Ended, s.rec = &t, nil
		s.file.Close()
	}
}

func (s *Sessions) Stop() { s.mu.Lock(); defer s.mu.Unlock(); s.stop() }

func (s *Sessions) Start(name string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stop()
	if len(s.list) >= maxSessions {
		return 0, bad("Já há %d gravações na memória do roteador. Exporte e apague alguma antes de começar outra.", maxSessions)
	}
	id := 1
	if n := len(s.list); n > 0 {
		id = s.list[n-1].ID + 1
	}
	f, err := os.OpenFile(s.path(id), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	s.rec, s.file, s.lastRF = &Session{ID: id, Name: or(name, "Sessão RF"), Started: unixNow(time.Now())}, f, nil
	s.list = append(s.list, s.rec)
	return id, nil
}

func (s *Sessions) Delete(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rec != nil && s.rec.ID == id {
		s.stop()
	}
	i := slices.IndexFunc(s.list, func(x *Session) bool { return x.ID == id })
	if i < 0 {
		return false
	}
	s.list = slices.Delete(s.list, i, i+1)
	_ = os.Remove(s.path(id))
	return true
}

func (s *Sessions) Add(t M) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rec == nil {
		return nil
	}
	fresh := t["at_updated_at"] == nil || t["at_updated_at"] != s.lastRF
	s.lastRF = t["at_updated_at"]
	b := append(toJSON(sample(t, fresh)), '\n')
	if s.rec.size+len(b) > maxSessionBytes {
		s.rec.Notes = "Limite de 8 MB atingido"
		s.stop()
		return nil
	}
	if _, err := s.file.Write(b); err != nil {
		s.stop()
		return err
	}
	s.rec.size += len(b)
	s.rec.Count++
	return nil
}

func sample(t M, fresh bool) M {
	sv, _ := t["serving"].(M)
	ca, _ := t["ca"].(M)
	th, _ := t["thermals"].(M)
	sy, _ := t["system"].(M)
	rf := func(k string) any {
		if !fresh {
			return nil
		}
		if v := ca["rf_"+k]; v != nil {
			return v
		}
		return sv[k]
	}
	kbps := func(k string) any {
		if v, ok := toFloat(sy[k]); ok {
			return roundN(v*1000, 1)
		}
		return nil
	}
	var pa any
	for _, k := range []string{"nrpa_ntc", "ltepa_ntc", "md_5g", "md_4g"} {
		pa = better(pa, th[k])
	}
	band := ca["combo"]
	if band == nil || band == "" {
		band = sv["band"]
	}
	return M{
		"ts": t["ts"], "rat": t["tech_badge"], "band": band, "arfcn": sv["arfcn"], "pci": sv["pci"], "plmn": sv["plmn"], "cell_id": sv["cell_id"],
		"rsrp": rf("rsrp"), "rsrq": rf("rsrq"), "sinr": rf("sinr"), "dl_kbps": kbps("dl_mbps"), "ul_kbps": kbps("ul_mbps"),
		"temp_soc": th["soc_max"], "temp_pa": pa,
		"raw": M{"lock": t["lock"], "ipv4": t["ipv4"], "reg_4g": t["reg_4g"], "ca": ca["combo"], "ca_bw_mhz": ca["total_dl_bw_mhz"], "rf_fresh": fresh},
	}
}

var sampleCols = []string{"ts", "rat", "band", "arfcn", "pci", "plmn", "cell_id", "rsrp", "rsrq", "sinr", "dl_kbps", "ul_kbps", "temp_soc", "temp_pa"}

func (s *Sessions) Open(id int) (*os.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.list, func(x *Session) bool { return x.ID == id }) {
		return nil, os.ErrNotExist
	}
	return os.Open(s.path(id))
}

func writeCSV(w io.Writer, r io.Reader) error {
	c := csv.NewWriter(w)
	c.UseCRLF = true
	_ = c.Write(sampleCols)
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		var m M
		d := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		d.UseNumber()
		if d.Decode(&m) != nil {
			continue // ultima linha ainda sendo gravada
		}
		row := make([]string, len(sampleCols))
		for i, k := range sampleCols {
			if v := m[k]; v != nil {
				row[i] = fmt.Sprint(v)
			}
		}
		_ = c.Write(row)
	}
	c.Flush()
	return c.Error()
}
