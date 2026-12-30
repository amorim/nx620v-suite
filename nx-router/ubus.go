package main

import (
	"bufio"
	"log"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Ubus escuta os eventos do modem. So roda com o Starlink ligado ou a aba Engenharia aberta.
type Ubus struct {
	on func(topic, raw string)

	mu      sync.Mutex
	stopc   chan struct{}
	idle    time.Time
	running bool
	events  []M
}

var ubusTopics = strings.Fields("ril.unsol.nw.signal ril.unsol.nw.ltethroughput ril.unsol.nw.nrthroughput ril.unsol.nw.data ril.unsol.nw.voice ril.unsol.nw.nitz ril.unsol.sms.pdu ril.unsol.sms.ussd ql-netd.unsol ql-netagent.unsol")

const ubusBin = "/bin/ubus"

func (u *Ubus) Need(need bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case need:
		u.idle = time.Time{}
		if u.stopc == nil {
			u.stopc = make(chan struct{})
			go u.loop(u.stopc)
		}
	case u.stopc == nil:
	case u.idle.IsZero():
		u.idle = time.Now()
	case time.Since(u.idle) >= 15*time.Second:
		u.stop()
	}
}

func (u *Ubus) stop() {
	if u.stopc != nil {
		close(u.stopc)
		u.stopc, u.idle = nil, time.Time{}
	}
}

func (u *Ubus) Stop() { u.mu.Lock(); defer u.mu.Unlock(); u.stop() }

// Restart encerra so a escuta deste painel; o proximo Need a religa.
func (u *Ubus) Restart() { u.Stop() }

func (u *Ubus) State() (bool, []M) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.running, append([]M{}, u.events...)
}

func (u *Ubus) setRunning(v bool) { u.mu.Lock(); u.running = v; u.mu.Unlock() }

func (u *Ubus) loop(stop chan struct{}) {
	wait := 2 * time.Second
	for {
		cmd := exec.Command(ubusBin, append([]string{"listen"}, ubusTopics...)...)
		if out, err := cmd.StdoutPipe(); err == nil {
			if err = cmd.Start(); err != nil {
				log.Print("ubus: ", err)
			} else {
				u.setRunning(true)
				t0, end := time.Now(), make(chan struct{})
				go func() {
					select {
					case <-stop:
						_ = cmd.Process.Kill()
					case <-end:
					}
				}()
				sc := bufio.NewScanner(out)
				sc.Buffer(make([]byte, 4096), 64<<10)
				readEvents(sc, u.event)
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				close(end)
				u.setRunning(false)
				if time.Since(t0) > 30*time.Second {
					wait = 2 * time.Second
				}
			}
		}
		select {
		case <-stop:
			return
		case <-time.After(wait):
			wait = min(20*time.Second, wait*8/5)
		}
	}
}

func (u *Ubus) event(topic, raw string) {
	u.mu.Lock()
	u.events = append(u.events, M{"ts": unixNow(time.Now()), "topic": topic, "raw": raw})
	u.events = append([]M{}, u.events[max(0, len(u.events)-100):]...)
	u.mu.Unlock()
	if u.on != nil {
		u.on(topic, raw)
	}
}

var reTopic = regexp.MustCompile(`(?s)^\{\s*"([^"]+)"\s*:\s*(.*)\}$`)

// readEvents junta o JSON de uma ou varias linhas e entrega um evento por vez.
func readEvents(sc *bufio.Scanner, on func(topic, raw string)) {
	buf, depth := "", 0
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if ln == "" || (buf == "" && !strings.HasPrefix(ln, "{")) {
			continue
		}
		buf = strings.TrimSpace(buf + " " + ln)
		depth += strings.Count(ln, "{") - strings.Count(ln, "}")
		if depth <= 0 {
			on(or(find(reTopic, buf), "ubus"), buf)
		} else if len(buf) <= 32768 {
			continue
		}
		buf, depth = "", 0
	}
}
