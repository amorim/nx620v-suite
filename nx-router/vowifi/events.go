package vowifi

import (
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxEvents = 400
	maxCalls  = 50
)

// event guarda o texto nos dois idiomas; raw e a linha original do programa. Nenhum traz telefone nem dado do chip.
type event struct {
	at     time.Time
	kind   string // line, call, phone, sms, sim, ims, program
	level  string // info, ok, warn, error, debug
	pt, en string
	raw    string
	n      int // vezes seguidas
}

type callRecord struct {
	At       int64  `json:"at"`
	Incoming bool   `json:"incoming"`
	Codec    string `json:"codec"`
	Carrier  string `json:"carrier_codec"`
	Seconds  int    `json:"seconds"`
	EndedBy  string `json:"ended_by"`
	Received int    `json:"received"`
	Sent     int    `json:"sent"`
	Lost     *int   `json:"lost"`
}

// journal fica so na RAM, para nao gastar a flash: recomeca quando o painel reinicia.
type journal struct {
	mu       sync.Mutex
	list     []event
	calls    []callRecord
	phones   map[string]int64 // ultimo registro de cada aparelho
	media    *mediaStats
	mediaAt  time.Time
	restarts int
	next     time.Time // proxima tentativa
}

type mediaStats struct {
	codec string
	lost  int
}

func (j *journal) add(kind, level, pt, en, raw string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	if n := len(j.list); n > 0 {
		if l := &j.list[n-1]; l.raw == raw && l.pt == pt && l.kind == kind {
			l.at, l.n = now, l.n+1
			return
		}
	}
	if len(j.list) >= maxEvents {
		j.list = slices.Delete(j.list, 0, maxEvents/8)
	}
	j.list = append(j.list, event{at: now, kind: kind, level: level, pt: pt, en: en, raw: raw, n: 1})
}

var (
	reStamp   = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d `)
	reRetry   = regexp.MustCompile(`^line: registration failed \(([^)]*)\); next attempt in (\S+)`)
	rePhone   = regexp.MustCompile(`^phone registered: (\S+)`)
	reWrong   = regexp.MustCompile(`^wrong password from (\S+)`)
	reRinging = regexp.MustCompile(`^incoming call: ringing (\d+) phone`)
	reUndone  = regexp.MustCompile(`^(outgoing|incoming) call: (?:not completed|not answered|provider media unavailable:?) ?\(?([^)]*)\)?`)
	reCall    = regexp.MustCompile(`^call (\w+): codec=(\S+) seconds=(\d+) ended_by="([^"]*)" rtp_received=(\d+) rtp_sent=(\d+)`)
	reMedia   = regexp.MustCompile(`^call_media codec=(\S+) rtp_sent=\d+ rtp_received=\d+ lost=(\d+)`)
	reTunnel  = regexp.MustCompile(`^tunnel_closed cause=(\S+)`)
	reSMSFail = regexp.MustCompile(`^could not store an SMS`)
)

// program interpreta uma linha dos programas. O que nao for conhecido entra como detalhe tecnico.
func (j *journal) program(name, line string) {
	l := reStamp.ReplaceAllString(line, "")
	raw := name + ": " + l
	add := func(kind, level, pt, en string) { j.add(kind, level, pt, en, raw) }
	if m := reCall.FindStringSubmatch(l); m != nil {
		j.call(m)
		what, whatEn := "Chamada feita", "Outgoing call"
		if m[1] == "incoming" {
			what, whatEn = "Chamada recebida", "Incoming call"
		}
		add("call", "ok", fmt.Sprintf("%s: durou %s s, %s, encerrada por: %s.", what, m[3], m[2], endedBy(m[4], false)),
			fmt.Sprintf("%s: %s s, %s, ended by: %s.", whatEn, m[3], m[2], endedBy(m[4], true)))
		return
	}
	if m := reMedia.FindStringSubmatch(l); m != nil {
		n, _ := strconv.Atoi(m[2])
		j.setMedia(mediaStats{codec: m[1], lost: n})
	}
	if m := rePhone.FindStringSubmatch(l); m != nil {
		j.mu.Lock()
		if j.phones == nil || len(j.phones) > 32 {
			j.phones = map[string]int64{}
		}
		j.phones[m[1]] = time.Now().Unix()
		j.mu.Unlock()
		add("phone", "ok", "Telefone conectado ao ramal: "+m[1]+".", "Phone connected to the extension: "+m[1]+".")
		return
	}
	if m := reWrong.FindStringSubmatch(l); m != nil {
		add("phone", "warn", "Senha ou usuário errado, vindo de "+m[1]+".", "Wrong password or user, from "+m[1]+".")
		return
	}
	if m := reRetry.FindStringSubmatch(l); m != nil {
		if d, err := time.ParseDuration(m[2]); err == nil {
			j.setNext(d)
		}
		add("line", "error", "A operadora não registrou a linha ("+m[1]+"). Nova tentativa em "+m[2]+".", "The carrier did not register the line ("+m[1]+"). Next attempt in "+m[2]+".")
		return
	}
	if m := reTunnel.FindStringSubmatch(l); m != nil {
		add("line", "warn", "O túnel com a operadora fechou ("+m[1]+").", "The tunnel to the carrier closed ("+m[1]+").")
		return
	}
	if m := reRinging.FindStringSubmatch(l); m != nil {
		if m[1] == "0" {
			add("call", "warn", "Chamada recebida, mas nenhum telefone estava conectado.", "Incoming call, but no phone was connected.")
		} else {
			add("call", "info", "Chamada recebida: tocando em "+m[1]+" telefone(s).", "Incoming call: ringing "+m[1]+" phone(s).")
		}
		return
	}
	if m := reUndone.FindStringSubmatch(l); m != nil {
		if m[1] == "incoming" {
			add("call", "warn", "Chamada recebida não atendida ("+m[2]+").", "Incoming call not answered ("+m[2]+").")
		} else {
			add("call", "warn", "Chamada feita não completada ("+m[2]+").", "Outgoing call not completed ("+m[2]+").")
		}
		return
	}
	switch {
	case l == "line: running":
		j.setNext(0)
		add("line", "ok", "Linha registrada na operadora.", "Line registered with the carrier.")
	case l == "line: failed":
		add("line", "error", "A linha falhou.", "The line failed.")
	case l == "line: degraded":
		add("line", "warn", "A linha está instável.", "The line is unstable.")
	case strings.HasPrefix(l, "line: lost"):
		add("line", "warn", "A linha caiu. Registrando de novo.", "The line was lost. Registering again.")
	case strings.HasPrefix(l, "line stopped, failed=false"):
		add("line", "info", "A linha deu baixa na operadora.", "The line signed off from the carrier.")
	case strings.HasPrefix(l, "line stopped, failed=true"):
		add("line", "warn", "A baixa na operadora não foi confirmada.", "The carrier did not confirm the sign-off.")
	case l == "volte: registered=false":
		add("line", "warn", "O modem perdeu o registro no VoLTE.", "The modem lost its VoLTE registration.")
	case l == "volte: registered=true":
		add("line", "ok", "O modem voltou ao VoLTE.", "The modem is back on VoLTE.")
	case l == "incoming call: the caller gave up":
		add("call", "warn", "Quem ligou desistiu antes de alguém atender.", "The caller gave up before anyone answered.")
	case strings.HasPrefix(l, "call refused"):
		add("call", "warn", "Chamada recusada: número não permitido, ou faltou o DDD.", "Call refused: number not allowed, or missing area code.")
	case l == "challenge: answered by the SIM":
		add("sim", "ok", "O chip respondeu à autenticação da operadora.", "The SIM answered the carrier's authentication.")
	case strings.HasPrefix(l, "challenge"):
		add("sim", "warn", "O chip não completou a autenticação.", "The SIM did not complete the authentication.")
	case l == "SMS stored":
		add("sms", "ok", "SMS recebido e guardado.", "SMS received and stored.")
	case l == "SMS delivered":
		add("sms", "ok", "A operadora confirmou a entrega de um SMS.", "The carrier confirmed the delivery of an SMS.")
	case strings.HasPrefix(l, "SMS not delivered"):
		add("sms", "error", "A operadora não entregou um SMS enviado por VoWiFi.", "The carrier did not deliver an SMS sent over VoWiFi.")
	case reSMSFail.MatchString(l):
		add("sms", "error", "Não consegui guardar um SMS. O componente tenta de novo.", "Could not store an SMS. The component will try again.")
	case strings.HasPrefix(l, "extension ready"):
		add("phone", "info", "O ramal está pronto para receber o telefone.", "The extension is ready for a phone.")
	default:
		add("program", "debug", "", "")
	}
}

func endedBy(who string, en bool) string {
	if t, ok := map[string][2]string{
		"phone": {"telefone", "phone"}, "remote party": {"outra ponta", "other party"}, "duration limit": {"limite de duração", "duration limit"},
		"shutdown": {"desligamento da linha", "line shutdown"}, "missing ACK": {"telefone sem resposta", "phone not answering"}, "no audio from the phone": {"falta de áudio do telefone", "no audio from the phone"},
	}[who]; ok {
		if en {
			return t[1]
		}
		return t[0]
	}
	return who
}

func (j *journal) call(m []string) {
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	j.mu.Lock()
	defer j.mu.Unlock()
	c := callRecord{At: time.Now().Unix() - int64(n(3)), Incoming: m[1] == "incoming", Codec: m[2], Seconds: n(3), EndedBy: m[4], Received: n(5), Sent: n(6)}
	if j.media != nil && time.Since(j.mediaAt) < 15*time.Second { // o motor pode informar antes do ramal
		c.Lost, c.Carrier, j.media = &j.media.lost, j.media.codec, nil
	}
	if len(j.calls) >= maxCalls {
		j.calls = j.calls[1:]
	}
	j.calls = append(j.calls, c)
}

func (j *journal) setMedia(s mediaStats) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if n := len(j.calls); n > 0 {
		if c := &j.calls[n-1]; c.Lost == nil && time.Now().Unix()-c.At-int64(c.Seconds) < 15 {
			c.Lost, c.Carrier = &s.lost, s.codec
			return
		}
	}
	j.media, j.mediaAt = &s, time.Now()
}

func (j *journal) setNext(d time.Duration) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.next = time.Now().Add(d); d == 0 {
		j.next = time.Time{}
	}
}

func (j *journal) restarted() { j.mu.Lock(); j.restarts++; j.mu.Unlock() }

// clear esvazia o registro e as chamadas; os telefones conectados continuam.
func (j *journal) clear() { j.mu.Lock(); j.list, j.calls = nil, nil; j.mu.Unlock() }

// view devolve tudo do mais novo para o mais antigo.
func (j *journal) view(lang string) M {
	j.mu.Lock()
	defer j.mu.Unlock()
	events := []M{}
	for _, e := range slices.Backward(j.list) {
		events = append(events, M{"at": e.at.Unix(), "kind": e.kind, "level": e.level, "text": tr(lang, e.pt, e.en), "raw": e.raw, "count": e.n})
	}
	calls := slices.Clone(j.calls)
	slices.Reverse(calls)
	if calls == nil {
		calls = []callRecord{}
	}
	phones := []M{}
	for ip, at := range j.phones {
		phones = append(phones, M{"ip": ip, "at": at})
	}
	slices.SortFunc(phones, func(a, b M) int { return int(b["at"].(int64) - a["at"].(int64)) })
	return M{"events": events, "calls": calls, "phones": phones}
}

// logWriter leva as linhas dos programas ao registro da pagina e ao do painel, ambos na RAM.
type logWriter struct {
	name string
	j    *journal
}

func (w *logWriter) Write(p []byte) (int, error) {
	for l := range strings.Lines(string(p)) {
		if l = strings.TrimSpace(l); l != "" {
			if len(l) > 300 {
				l = l[:300]
			}
			log.Printf("vowifi: %s: %s", w.name, reStamp.ReplaceAllString(l, ""))
			w.j.program(w.name, l)
		}
	}
	return len(p), nil
}
