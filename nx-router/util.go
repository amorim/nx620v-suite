package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// M e um objeto JSON. nil equivale a null.
type M = map[string]any

func lines(s string) []string {
	s = strings.ReplaceAll(s, "\r", "")
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func clone(m M) M {
	o := make(M, len(m))
	for k, v := range m {
		o[k] = v
	}
	return o
}

func cloneList(l []M) []M {
	o := make([]M, len(l))
	for i, m := range l {
		o[i] = clone(m)
	}
	return o
}

func str(v any) string   { s, _ := v.(string); return s }
func boolean(v any) bool { b, _ := v.(bool); return b }

// integer devolve -1 para null: nenhum RAT, PCI ou ARFCN valido e negativo.
func integer(v any) int {
	if i, ok := v.(int); ok {
		return i
	}
	return -1
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// pyNum formata como o str() do Python: 5 -> "5", 75.0 -> "75.0".
func pyNum(v any) string {
	if f, ok := v.(float64); ok {
		s := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	return fmt.Sprint(v)
}

func optInt(v int, ok bool) any {
	if ok {
		return v
	}
	return nil
}

// reJSON converte entre tipos passando por JSON; tambem serve de copia profunda.
func reJSON(from, to any) error {
	b, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, to)
}
