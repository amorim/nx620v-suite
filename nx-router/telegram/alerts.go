package telegram

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
)

// watch faz as leituras periodicas dos avisos. Com os avisos desligados, nao consulta o modem.
func (b *Bot) watch(ctx context.Context) {
	first, hot, told := true, 0, false
	for {
		c := b.st.Get()
		if c.Alerts && !b.busy.Load() {
			t, err := b.panel.Telemetry()
			if err == nil {
				if d, ok := uptime(t); first && ok && d < 15*time.Minute {
					b.say(func(l Lang) string {
						return fmt.Sprintf(l.T("O roteador ligou há %s. Painel e bot no ar.", "The router started %s ago. Panel and bot are up."), l.human(d))
					})
				}
				first = false
				peak, ok := num(at(t, "fan", "peak_temp"))
				switch {
				case ok && peak >= c.TempMax:
					if hot++; hot >= 2 && !told {
						told = true
						b.say(func(l Lang) string {
							return fmt.Sprintf(l.T("Temperatura alta: %.0f °C. Veja /ventoinha.", "High temperature: %.0f °C. See /fan."), peak)
						})
					}
				case ok && peak < c.TempMax-8:
					if told {
						b.say(func(l Lang) string {
							return fmt.Sprintf(l.T("A temperatura baixou para %.0f °C.", "Temperature dropped to %.0f °C."), peak)
						})
					}
					hot, told = 0, false
				default:
					hot = 0
				}
			} else {
				log.Print("telegram: leitura: ", err)
			}
		}
		if !pause(ctx, b.t.telemetry) {
			return
		}
	}
}

// freshSMS devolve as mensagens novas e atualiza seen. A mesma mensagem pelos dois caminhos conta uma vez.
func freshSMS(seen map[string]map[string]bool, l []SMS, failed []string) (fresh []SMS) {
	now := map[string]map[string]bool{"modem": {}, "vowifi": {}}
	for _, via := range failed {
		delete(now, via)
	}
	for _, m := range l {
		known := false
		for _, id := range m.IDs {
			via := "modem"
			if strings.HasPrefix(id, "v:") {
				via = "vowifi"
			}
			if now[via] != nil {
				now[via][id] = true
			}
			known = known || seen[via] == nil || seen[via][id]
		}
		if !known {
			fresh = append(fresh, m)
		}
	}
	for via, ids := range now {
		seen[via] = ids
	}
	return fresh
}

// maxPush evita uma enxurrada no Telegram: acima disso, vai so a contagem.
const maxPush = 10

func (l Lang) arrived(n int) string {
	if n == 1 {
		return l.T("Chegou um SMS. Para ler, use /sms.", "New SMS. Use /sms to read it.")
	}
	return fmt.Sprintf(l.T("Chegaram %d SMS. Para ler, use /sms.", "%d new SMS. Use /sms to read them."), n)
}

func (l Lang) sms(m SMS) string {
	via := ""
	if len(m.Via) == 1 && m.Via[0] == "vowifi" {
		via = " (VoWiFi)"
	}
	return l.T("De ", "From ") + m.From + ", " + m.Time + via + ":\n" + m.Text
}

func (b *Bot) watchSMS(ctx context.Context) {
	// Um conjunto por caminho: se um lado falhar e voltar, as mensagens antigas dele nao viram aviso.
	seen := map[string]map[string]bool{}
	for {
		if b.st.Get().SMSAlert && !b.busy.Load() {
			l, failed, err := b.panel.Inbox()
			if err == nil {
				fresh := freshSMS(seen, l, failed)
				if b.st.Get().SMSPush && len(fresh) <= maxPush {
					for _, m := range slices.Backward(fresh) { // a caixa vem da mais nova para a mais antiga
						b.push(m)
					}
				} else if len(fresh) > 0 {
					b.say(func(l Lang) string { return l.arrived(len(fresh)) })
				}
			}
		} else if !b.st.Get().SMSAlert {
			clear(seen)
		}
		if !pause(ctx, b.t.sms) {
			return
		}
	}
}
