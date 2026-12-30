package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Change e um ajuste de rede que o bot sabe aplicar e desfazer.
type Change struct {
	Kind  string `json:"kind"` // esim, rat, 5g ou bands
	Value string `json:"value,omitempty"`
	LTE   []int  `json:"lte,omitempty"`
	NR    []int  `json:"nr,omitempty"`
	Label string `json:"label"`
}

// Pending fica em disco durante a mudanca: se o bot ou o roteador cair no meio, o retorno ainda acontece.
type Pending struct {
	New   Change `json:"new"`
	Old   Change `json:"old"`
	Phase string `json:"phase"` // testando ou voltando
}

var ratKeys = map[int]string{0: "2g", 1: "3g", 3: "4g", 5: "4g3g", 15: "5g", 17: "5g3g", 19: "5g4g", 21: "5g4g3g"}

func (l Lang) rat(n int) string {
	return map[int]string{3: l.T("Só 4G", "4G only"), 15: l.T("Só 5G", "5G only"), 19: "5G + 4G", 21: l.T("Automático (5G, 4G e 3G)", "Automatic (5G, 4G and 3G)")}[n]
}

func (l Lang) opt(n int) string {
	return map[int]string{1: l.T("5G desligado", "5G off"), 3: l.T("5G só SA", "5G SA only"), 5: l.T("5G só NSA", "5G NSA only"), 7: l.T("5G SA e NSA", "5G SA and NSA")}[n]
}

var optKeys = map[int]string{1: "off", 3: "sa", 5: "nsa", 7: "both"}

func bandNums(v any) []int {
	out := []int{}
	for _, x := range list(v) {
		s := str(x)
		for s != "" && (s[0] < '0' || s[0] > '9') {
			s = s[1:]
		}
		if n, err := strconv.Atoi(s); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// current le o valor atual do mesmo tipo de ajuste. Sem saber voltar, o bot nao muda nada.
func (b *Bot) current(kind string) (Change, error) {
	c, l := Change{Kind: kind}, b.lang()
	unknown := errors.New(l.T("não consegui ler o ajuste atual, então não mudei nada: eu não saberia voltar",
		"I could not read the current setting, so I changed nothing: I would not know how to go back"))
	if kind == "esim" {
		o, err := b.panel.call("GET", "/api/esim/info", nil)
		if err != nil {
			return c, err
		}
		for _, p := range list(o["profiles"]) {
			if on, _ := at(p, "active").(bool); on {
				c.Value, c.Label = str(at(p, "iccid")), l.profile(p)
				return c, nil
			}
		}
		return c, errors.New(l.T("nenhum perfil está ativo no chip, então eu não teria para onde voltar", "no profile is active on the chip, so I would have nothing to go back to"))
	}
	t, err := b.panel.Telemetry()
	if err != nil {
		return c, err
	}
	switch kind {
	case "rat":
		n, ok := num(t["rat_pref"])
		if !ok {
			return c, unknown
		}
		c.Value, c.Label = strconv.Itoa(int(n)), or(l.rat(int(n)), or(str(t["rat_pref_name"]), l.T("modo ", "mode ")+str(n)))
	case "5g":
		n, ok := num(t["e5g_opt"])
		if !ok || optKeys[int(n)] == "" {
			return c, unknown
		}
		c.Value, c.Label = strconv.Itoa(int(n)), l.opt(int(n))
	case "bands":
		c.LTE, c.NR = bandNums(at(t, "bands", "lte")), bandNums(at(t, "bands", "nr"))
		if len(c.LTE) == 0 || len(c.NR) == 0 {
			return c, unknown
		}
		c.Label = l.T("bandas de antes", "previous bands")
	default:
		return c, unknown
	}
	return c, nil
}

func (b *Bot) apply(c Change) error {
	var err error
	switch c.Kind {
	case "esim":
		_, err = b.panel.call("POST", "/api/esim/enable", M{"iccid": c.Value, "reset": "cfun0"})
	case "rat":
		n, _ := strconv.Atoi(c.Value)
		if k := ratKeys[n]; k != "" {
			_, err = b.panel.call("POST", "/api/radio/rat", M{"mode": k, "persist_web": false, "cycle": true})
		} else { // combinacoes com 2G, que so o proprio modem usa
			if _, err = b.panel.call("POST", "/api/eng/at", M{"cmd": fmt.Sprintf("AT+ERAT=%d", n)}); err == nil {
				_, err = b.panel.call("POST", "/api/radio/cycle", nil)
			}
		}
	case "5g":
		n, _ := strconv.Atoi(c.Value)
		_, err = b.panel.call("POST", "/api/radio/5g-opt?cycle=true&opt="+optKeys[n], nil)
	case "bands":
		m := M{"cycle": true}
		if len(c.LTE) > 0 {
			m["lte"] = c.LTE
		}
		if len(c.NR) > 0 {
			m["nr"] = c.NR
		}
		_, err = b.panel.call("POST", "/api/radio/lock-bands", m)
	default:
		err = rejected{"?"}
	}
	return err
}

func (b *Bot) pendingPath() string { return filepath.Join(b.st.dir, "telegram-pending.json") }

// change aplica um ajuste e so o mantem se a internet voltar; senao, desfaz.
func (b *Bot) change(ctx context.Context, c Change) {
	if !b.busy.CompareAndSwap(false, true) {
		b.tell("Já há uma mudança em andamento. Espere ela terminar.", "A change is already in progress. Wait for it to finish.")
		return
	}
	defer b.busy.Store(false)
	l := b.lang()
	old, err := b.current(c.Kind)
	if err != nil {
		b.tell("Nada foi alterado: "+err.Error()+".", "Nothing was changed: "+err.Error()+".")
		return
	}
	if same(old, c) {
		b.tell("Nada a fazer: esse já é o ajuste atual.", "Nothing to do: that is already the current setting.")
		return
	}
	p := Pending{New: c, Old: old, Phase: "testando"}
	if err := writeJSON(b.pendingPath(), p); err != nil {
		b.tell("Nada foi alterado: não consegui guardar o ajuste atual para poder voltar.", "Nothing was changed: I could not save the current setting to go back to it.")
		return
	}
	// Direto, e nao pela fila: o aviso precisa sair antes de a rede cair.
	_ = b.tg.Send(ctx, b.st.Get().Owner, fmt.Sprintf(l.T("Aplicando: %s.\nA internet vai cair. Se ela não voltar em %s, eu volto para: %s.",
		"Applying: %s.\nThe internet will drop. If it is not back in %s, I will return to: %s."), c.Label, l.human(b.t.revert), old.Label), nil)
	err = b.apply(c)
	var rej rejected
	if errors.As(err, &rej) {
		_ = os.Remove(b.pendingPath())
		b.tell("Nada foi alterado: "+rej.Error(), "Nothing was changed: "+rej.Error())
		return
	}
	if err != nil {
		log.Print("telegram: mudanca: ", err) // pode ter sido aplicada: segue vigiando
	}
	b.supervise(ctx, p, err)
}

func (b *Bot) supervise(ctx context.Context, p Pending, failure error) {
	note, l := "", b.lang()
	if failure != nil {
		note = l.T("\nO painel relatou um problema: ", "\nThe panel reported a problem: ") + failure.Error() + l.T(". Confira com /status.", ". Check with /status.")
	}
	if b.online(ctx, b.t.revert) {
		_ = os.Remove(b.pendingPath())
		b.mu.Lock()
		b.undo = &p.Old
		b.mu.Unlock()
		ips := b.ipNote()
		b.tell(fmt.Sprintf("A internet voltou com: %s.%s%s\n\nPara desfazer, use /desfazer.", p.New.Label, note, ips),
			fmt.Sprintf("The internet is back with: %s.%s%s\n\nTo undo, use /undo.", p.New.Label, note, ips))
		return
	}
	if ctx.Err() != nil {
		return // encerrando: o arquivo pendente continua o trabalho na proxima partida
	}
	log.Printf("telegram: sem internet; voltando de %q para %q", p.New.Label, p.Old.Label)
	p.Phase = "voltando"
	_ = writeJSON(b.pendingPath(), p)
	for i := 0; ; i++ {
		err := b.apply(p.Old)
		if err != nil {
			log.Print("telegram: retorno: ", err)
		}
		if b.online(ctx, b.t.revert) {
			_ = os.Remove(b.pendingPath())
			msg := fmt.Sprintf(l.T("A internet não voltou com: %s.\nVoltei para: %s, e estou online de novo.",
				"The internet did not come back with: %s.\nI returned to: %s, and I am online again."), p.New.Label, p.Old.Label)
			if err != nil {
				msg += l.T("\nO painel relatou um problema ao voltar: ", "\nThe panel reported a problem while returning: ") + err.Error() + l.T(". Confira com /status.", ". Check with /status.")
			}
			msg += b.ipNote()
			b.tell(msg, msg)
			return
		}
		if ctx.Err() != nil {
			return
		}
		if i >= 2 {
			// O ajuste anterior ja foi repetido; insistir so reiniciaria o radio sem parar.
			_ = os.Remove(b.pendingPath())
			b.tell(fmt.Sprintf("Fiquei sem internet depois de tentar: %s. Repeti 3 vezes a volta para: %s. Confira com /status.", p.New.Label, p.Old.Label),
				fmt.Sprintf("I lost the internet after trying: %s. I repeated the return to %s 3 times. Check with /status.", p.New.Label, p.Old.Label))
			return
		}
	}
}

// resume termina uma mudanca interrompida por queda do bot ou do roteador.
func (b *Bot) resume(ctx context.Context) {
	raw, err := os.ReadFile(b.pendingPath())
	if err != nil {
		return
	}
	var p Pending
	if json.Unmarshal(raw, &p) != nil || p.Old.Kind == "" {
		_ = os.Remove(b.pendingPath())
		return
	}
	if !b.busy.CompareAndSwap(false, true) {
		return
	}
	defer b.busy.Store(false)
	log.Print("telegram: retomando mudanca interrompida")
	b.supervise(ctx, p, nil)
}

// online exige duas respostas seguidas do Telegram, em conexoes novas, dentro do prazo.
func (b *Bot) online(ctx context.Context, limit time.Duration) bool {
	end := time.Now().Add(limit)
	if !pause(ctx, b.t.settle) {
		return false
	}
	for good := 0; ; {
		b.tg.drop()
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		_, err := b.tg.Me(c)
		cancel()
		if err == nil {
			if good++; good >= 2 {
				b.back()
				return true
			}
		} else {
			good = 0
		}
		if time.Now().After(end) || !pause(ctx, b.t.probe) {
			return false
		}
	}
}

func same(a, b Change) bool {
	if a.Kind != "bands" {
		return a.Value == b.Value
	}
	eq := func(x, y []int) bool { // lista vazia: essa tecnologia nao muda
		if len(y) == 0 {
			return true
		}
		m := map[int]bool{}
		for _, n := range x {
			m[n] = true
		}
		for _, n := range y {
			if !m[n] {
				return false
			}
			delete(m, n)
		}
		return len(m) == 0
	}
	return eq(a.LTE, b.LTE) && eq(a.NR, b.NR)
}

func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
