package telegram

import (
	"context"
	"fmt"
	"strings"
	"log"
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

// freshSMS conta as mensagens novas e atualiza seen. A mesma mensagem pelos dois caminhos conta uma vez.
func freshSMS(seen map[string]map[string]bool, l []SMS, failed []string) int {
	now, fresh := map[string]map[string]bool{"modem": {}, "vowifi": {}}, 0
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
			fresh++
		}
	}
	for via, ids := range now {
		seen[via] = ids
	}
	return fresh
}

func (b *Bot) watchSMS(ctx context.Context) {
	// Um conjunto por caminho: se um lado falhar e voltar, as mensagens antigas dele nao viram aviso.
	seen := map[string]map[string]bool{}
	for {
		if b.st.Get().SMSAlert && !b.busy.Load() {
			l, failed, err := b.panel.Inbox()
			if err == nil {
				fresh := freshSMS(seen, l, failed)
				if fresh == 1 {
					b.tell("Chegou um SMS. Para ler, use /sms.", "New SMS. Use /sms to read it.")
				} else if fresh > 1 {
					b.say(func(l Lang) string {
						return fmt.Sprintf(l.T("Chegaram %d SMS. Para ler, use /sms.", "%d new SMS. Use /sms to read them."), fresh)
					})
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
