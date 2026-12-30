package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Field e um campo de pedido TR-181. A ordem e preservada, como no painel original.
type Field struct {
	K string
	V any
}
type Fields []Field

func (f Fields) M() M {
	o := M{}
	for _, x := range f {
		o[x.K] = x.V
	}
	return o
}

func (f *Fields) Set(k string, v any) {
	for i := range *f {
		if (*f)[i].K == k {
			(*f)[i].V = v
			return
		}
	}
	*f = append(*f, Field{k, v})
}

const (
	stack0 = "0,0,0,0,0,0"
	stack1 = "1,0,0,0,0,0"
	stack2 = "2,0,0,0,0,0"
)

var randHex = func() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var reShellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shArg so usa aspas quando precisa, como o shlex.quote do Python.
func shArg(s string) string {
	if reShellSafe.MatchString(s) {
		return s
	}
	return shQuote(s)
}

func pyString(o *strings.Builder, s string) {
	o.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			o.WriteByte('\\')
			o.WriteRune(r)
		case r == '\n':
			o.WriteString(`\n`)
		case r == '\r':
			o.WriteString(`\r`)
		case r == '\t':
			o.WriteString(`\t`)
		case r < 0x20 || (r >= 0x7f && r <= 0xffff):
			if r == 0x7f {
				o.WriteRune(r)
				break
			}
			fmt.Fprintf(o, `\u%04x`, r)
		case r > 0xffff:
			a, b := utf16.EncodeRune(r)
			fmt.Fprintf(o, `\u%04x\u%04x`, a, b)
		default:
			o.WriteRune(r)
		}
	}
	o.WriteByte('"')
}

// pyJSON gera o mesmo texto que json.dumps(separators=(",", ":")): so ASCII e ordem preservada.
func pyJSON(o *strings.Builder, v any) {
	switch x := v.(type) {
	case string:
		pyString(o, x)
	case Fields:
		o.WriteByte('{')
		for i, f := range x {
			if i > 0 {
				o.WriteByte(',')
			}
			pyString(o, f.K)
			o.WriteByte(':')
			pyJSON(o, f.V)
		}
		o.WriteByte('}')
	default:
		b, _ := json.Marshal(v)
		o.Write(b)
	}
}

var reSection = regexp.MustCompile(`^__[A-Z]_[A-Z0-9]+(?:_[A-Z0-9]+)*__`)

// sections separa a saida pelos marcadores __P_NOME__.
func sections(raw, prefix string) func(string) string {
	return func(name string) string {
		mark := "__" + prefix + "_" + name + "__"
		i := strings.Index(raw, mark)
		if i < 0 {
			return ""
		}
		rest := raw[i+len(mark):]
		head := "__" + prefix + "_"
		for at := 0; ; {
			j := strings.Index(rest[at:], head)
			if j < 0 {
				return strings.TrimSpace(rest)
			}
			if at += j; reSection.MatchString(rest[at:]) {
				return strings.TrimSpace(rest[:at])
			}
			at += len(head)
		}
	}
}

func find(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// num devolve o inteiro capturado, ou null.
func num(re *regexp.Regexp, s string) any {
	if v := find(re, s); v != "" {
		return atoi(v)
	}
	return nil
}

func keyValues(raw string) map[string]string {
	kv := map[string]string{}
	for _, ln := range lines(raw) {
		if k, v, ok := strings.Cut(ln, "="); ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return kv
}

func firstOf(s string) string { a, _, _ := strings.Cut(s, ";"); return strings.TrimSpace(a) }

func bit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func errText(err error) any {
	if err == nil {
		return nil
	}
	return err.Error()
}

func bad(format string, a ...any) error { return badRequest(fmt.Sprintf(format, a...)) }

func isBad(err error) bool { var b badRequest; return errors.As(err, &b) }

func secsDur(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

func unixNow(t time.Time) float64 { return float64(t.UnixMicro()) / 1e6 }

// atBatch envia varios comandos AT num so script e devolve uma resposta por comando.
func (m *Modem) atBatch(cmds []string, sleeps map[int]float64, timeout time.Duration) ([]string, error) {
	var p []string
	for i, raw := range cmds {
		c, err := validateAT(raw)
		if err != nil {
			return nil, err
		}
		p = append(p, fmt.Sprintf(`echo "__ATB_%d__"; /usr/sbin/mobile_cli send_at_cmd %s; echo "__ATE_%d__"`, i, shQuote(c), i))
		if s, ok := sleeps[i]; ok && s > 0 {
			// O BusyBox do NX620v nao aceita segundos fracionarios em sleep (ex.: "sleep 1.5" falha e dorme 0 ms).
			secs := max(1, int(math.Ceil(s)))
			p = append(p, "sleep "+strconv.Itoa(secs))
		}
	}
	raw, err := m.sh.Run(strings.Join(append(p, mpClntCleanup), "\n"), timeout)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(cmds))
	for i := range cmds {
		if _, a, ok := strings.Cut(raw, fmt.Sprintf("__ATB_%d__", i)); ok {
			if b, _, ok := strings.Cut(a, fmt.Sprintf("__ATE_%d__", i)); ok {
				out[i] = cleanAT(b)
			}
		}
	}
	return out, nil
}

func (m *Modem) at(cmd string) (string, error) { return m.atWait(cmd, 12*time.Second) }

func (m *Modem) atWait(cmd string, timeout time.Duration) (string, error) {
	o, err := m.atBatch([]string{cmd}, nil, timeout)
	if err != nil {
		return "", err
	}
	return o[0], nil
}

// refresh faz a proxima telemetria reler o que acabou de mudar.
func (m *Modem) refresh(at, bands, wifi bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if at {
		m.lastAT = 0
	}
	if bands {
		m.lastBands = 0
	}
	if wifi {
		m.lastWifi = 0
	}
}
