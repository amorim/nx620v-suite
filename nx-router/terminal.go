package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const prompt = "\x1b[1;32mroot@NX620v\x1b[0m:\x1b[1;36m/\x1b[0m# "

const termInit = "__TERM_INIT__"

// tokens separa sequencias ANSI de caracteres comuns.
func tokens(s string) (out []string) {
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		if r[i] == 0x1b && i+1 < len(r) {
			if r[i+1] == '[' {
				j := i + 2
				for j < len(r) && (r[j] < 0x40 || r[j] > 0x7e) {
					j++
				}
				if j < len(r) {
					out = append(out, string(r[i:j+1]))
					i = j
					continue
				}
			} else if r[i+1] == 'O' && i+2 < len(r) {
				out = append(out, string(r[i:i+3]))
				i += 2
				continue
			}
		}
		out = append(out, string(r[i]))
	}
	return
}

// lineEditor faz eco, edicao e historico: o shell roda sem PTY e nao faz isso sozinho.
type lineEditor struct {
	line string
	hist []string
	pos  int
	echo func(string)
	send func(string)
}

func (e *lineEditor) replace(s string) {
	e.line = s
	e.echo("\r\x1b[2K" + prompt + s)
}

func (e *lineEditor) input(data string) {
	for _, t := range tokens(data) {
		switch t {
		case "\x1b[A", "\x1bOA":
			if e.pos > 0 && len(e.hist) > 0 {
				e.pos--
				e.replace(e.hist[e.pos])
			}
		case "\x1b[B", "\x1bOB":
			if e.pos < len(e.hist)-1 {
				e.pos++
				e.replace(e.hist[e.pos])
			} else {
				e.pos = len(e.hist)
				e.replace("")
			}
		case "\r", "\n":
			cmd := e.line
			e.line = ""
			e.echo("\r\n")
			if strings.TrimSpace(cmd) == "" {
				e.echo(prompt)
				break
			}
			if n := len(e.hist); n == 0 || e.hist[n-1] != cmd {
				e.hist = append(e.hist, cmd)
				e.hist = e.hist[max(0, len(e.hist)-500):]
			}
			e.pos = len(e.hist)
			e.send(cmd + "\n")
		case "\x03":
			e.line = ""
			e.echo("^C\r\n")
			e.send("\x03")
		case "\x04":
			if e.line == "" {
				e.send("exit\n")
			}
		case "\x15":
			e.replace("")
		case "\x17":
			s := strings.TrimRight(e.line, " \t")
			e.replace(s[:strings.LastIndex(s, " ")+1])
		case "\x0c":
			e.echo("\x1b[2J\x1b[H" + prompt + e.line)
		case "\x7f", "\b":
			if e.line != "" {
				_, n := utf8.DecodeLastRuneInString(e.line)
				e.line = e.line[:len(e.line)-n]
				e.echo("\b \b")
			}
		default:
			if r, _ := utf8.DecodeRuneInString(t); len(t) > 0 && t[0] != 0x1b && r >= 32 && (r < 0x7f || r > 0x9f) {
				e.line += t
				e.echo(t)
			}
		}
	}
}

func (s *Server) wsTerminal(w http.ResponseWriter, r *http.Request) {
	auth := s.checkPin(r)
	ws, err := wsUpgrade(w, r)
	if err != nil {
		return
	}
	if auth != pinOK {
		ws.Close(4401, "PIN")
		return
	}
	defer ws.c.Close()
	msg := func(m M) { _ = ws.Text(toJSON(m)) }
	if s.terms.Add(1) > 4 {
		s.terms.Add(-1)
		msg(M{"type": "error", "message": "Já há 4 terminais abertos."})
		ws.Close(1013, "")
		return
	}
	defer s.terms.Add(-1)
	size := func(k string, def, lo, hi int) int {
		if v, err := strconv.Atoi(r.URL.Query().Get(k)); err == nil {
			return max(lo, min(hi, v))
		}
		return def
	}
	cmd := exec.CommandContext(context.Background(), s.shellBin) // ownGroup exige um processo com contexto
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/sbin:/usr/sbin:/bin:/usr/bin", "HOME=/tmp", "TERM=xterm-256color",
		"COLUMNS=" + strconv.Itoa(size("cols", 120, 20, 400)), "LINES=" + strconv.Itoa(size("rows", 30, 5, 150))}
	ownGroup(cmd)
	in, err := cmd.StdinPipe()
	out, wr := io.Pipe()
	cmd.Stdout, cmd.Stderr = wr, wr
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		msg(M{"type": "error", "message": err.Error()})
		ws.Close(1011, "")
		return
	}
	msg(M{"type": "ready", "host": "NX620v", "user": "admin"})
	var mu sync.Mutex
	var waiting atomic.Int32 // marcadores enviados e ainda nao vistos: ha comando rodando
	gone := make(chan struct{})
	go func() { _ = cmd.Wait(); wr.Close(); close(gone) }()
	kill := func() {
		in.Close()
		killGroup(cmd)
	}
	defer func() { kill(); out.Close(); <-gone }()

	// Sem PTY nao ha prompt: cada comando termina com um marcador, trocado aqui por ele.
	go func() {
		show := func(t string) {
			if t != "" {
				msg(M{"type": "output", "data": strings.ReplaceAll(strings.ReplaceAll(t, "\r\n", "\n"), "\n", "\r\n")})
			}
		}
		b, hold := make([]byte, 4096), ""
		for {
			n, err := out.Read(b)
			hold += string(b[:n])
			for {
				i := strings.Index(hold, termInit+"\n")
				if i < 0 {
					break
				}
				waiting.Store(max(0, waiting.Load()-1))
				t := hold[:i]
				if t != "" && !strings.HasSuffix(t, "\n") {
					t += "\n"
				}
				show(t + prompt)
				hold = hold[i+len(termInit)+1:]
			}
			// Guarda um possivel marcador ou caractere UTF-8 cortado no fim.
			k := len(hold)
			for j := min(len(termInit), len(hold)); j > 0; j-- {
				if strings.HasPrefix(termInit+"\n", hold[len(hold)-j:]) {
					k = len(hold) - j
					break
				}
			}
			if k == len(hold) {
				for j := 1; j <= min(3, len(hold)); j++ {
					if c := hold[len(hold)-j]; c >= 0xc0 {
						if !utf8.FullRuneInString(hold[len(hold)-j:]) {
							k = len(hold) - j
						}
						break
					} else if c < 0x80 {
						break
					}
				}
			}
			if err != nil {
				k = len(hold)
			}
			show(strings.ToValidUTF8(hold[:k], "\uFFFD"))
			if hold = hold[k:]; err != nil {
				msg(M{"type": "closed"})
				ws.c.Close()
				return
			}
		}
	}()
	send := func(t string) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = io.WriteString(in, t)
	}
	mark := func(t string) {
		waiting.Add(1)
		send(t + "echo " + termInit + "\n")
	}
	mark("trap : INT\n") // com isto o Ctrl+C encerra so o comando, nao o shell
	ed := &lineEditor{echo: func(t string) { msg(M{"type": "output", "data": t}) }}
	ed.send = func(t string) {
		if t != "\x03" {
			mark(t)
			return
		}
		if waiting.Load() == 0 {
			msg(M{"type": "output", "data": prompt})
			return
		}
		interrupt(cmd)
		time.AfterFunc(400*time.Millisecond, func() {
			if waiting.Load() > 0 { // o comando pode ter lido o marcador da entrada
				waiting.Store(0)
				mark("")
			}
		})
	}
	for {
		raw, err := ws.Read()
		if err != nil {
			return
		}
		q := struct{ Type, Data string }{}
		if json.Unmarshal([]byte(raw), &q) != nil {
			q.Type, q.Data = "input", raw
		}
		switch q.Type {
		case "ping":
			msg(M{"type": "pong"})
		case "input":
			ed.input(q.Data)
		}
	}
}
