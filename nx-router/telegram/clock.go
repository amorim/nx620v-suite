package telegram

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// O NX620v guarda o fuso em /etc/TZ no formato POSIX, que o Go nao le. No POSIX o sinal
// e invertido: "GMT+03:00" quer dizer 3 horas atras de UTC.
var posixTZ = regexp.MustCompile(`^(?:[A-Za-z]{3,}|<[A-Za-z0-9+-]+>)([+-]?)(\d{1,2})(?::(\d{2}))?$`)

func parseZone(s string) *time.Location {
	m := posixTZ.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil { // vazio, ou com horario de verao: melhor nao arriscar uma hora errada
		return nil
	}
	h, _ := strconv.Atoi(m[2])
	mi, _ := strconv.Atoi(m[3])
	if h > 14 || mi > 59 {
		return nil
	}
	off := h*3600 + mi*60
	if m[1] != "-" {
		off = -off
	}
	return time.FixedZone("local", off)
}

// RouterZone devolve nil quando o fuso nao e conhecido.
func RouterZone() *time.Location {
	b, err := os.ReadFile("/etc/TZ")
	if err != nil {
		return nil
	}
	return parseZone(string(b))
}

// when e o prefixo de um aviso atrasado. Sem fuso, diz ha quanto tempo foi.
func (l Lang) when(now time.Time, ago time.Duration, z *time.Location) string {
	if z == nil {
		return l.T("(há "+l.human(ago)+") ", "("+l.human(ago)+" ago) ")
	}
	now = now.In(z)
	at := now.Add(-ago)
	if at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		return at.Format(l.T("(02/01 às 15:04) ", "(Jan 2 at 15:04) "))
	}
	return at.Format(l.T("(às 15:04) ", "(at 15:04) "))
}
