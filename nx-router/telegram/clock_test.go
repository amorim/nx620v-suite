package telegram

import (
	"testing"
	"time"
)

func TestLateNotice(t *testing.T) {
	w := newWorld(t)
	w.ahead, w.late = 5*time.Hour, 200*time.Millisecond // relogio do roteador 5 h atrasado
	off := true
	w.dead = func(*world) bool { return off }
	w.boot()
	hour := func() string {
		return time.Now().Add(w.ahead).In(time.FixedZone("", -3*3600)).Format("(às 15:04) ")
	}
	a := hour()
	w.bot.tell("primeiro", "")
	w.bot.tell("segundo", "")
	time.Sleep(500 * time.Millisecond)
	if w.has("primeiro") > 0 {
		t.Fatal("enviou sem internet")
	}
	w.mu.Lock()
	off = false
	w.mu.Unlock()
	w.wait("segundo")
	w.bot.tell("na hora", "")
	w.wait("na hora")
	b := hour()
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.all) != 3 || w.all[2] != "na hora" {
		t.Fatalf("%q", w.all)
	}
	for i, s := range []string{"primeiro", "segundo"} { // a ordem e mantida; o minuto pode virar no meio
		if got := w.all[i]; got != a+s && got != b+s {
			t.Fatalf("%q, esperado %q", got, a+s)
		}
	}
}

func TestZoneAndWhen(t *testing.T) {
	for in, want := range map[string]int{"GMT+03:00": -3 * 3600, "GMT+03:00\n": -3 * 3600, "UTC0": 0, "<-03>3": -3 * 3600, "IST-5:30": 5*3600 + 1800} {
		z := parseZone(in)
		if z == nil {
			t.Fatalf("%q nao lido", in)
		}
		if _, off := time.Now().In(z).Zone(); off != want {
			t.Fatalf("%q: %d", in, off)
		}
	}
	for _, in := range []string{"", "GMT", "EST5EDT,M3.2.0,M11.1.0", "GMT+99:00", "lixo"} {
		if parseZone(in) != nil {
			t.Fatalf("%q aceito", in)
		}
	}
	now := time.Date(2026, 1, 1, 3, 30, 0, 0, time.UTC) // 00:30 no Brasil
	z := parseZone("GMT+03:00")
	for ago, want := range map[time.Duration]string{10 * time.Minute: "(às 00:20) ", time.Hour: "(31/12 às 23:30) "} {
		if got := Lang("pt").when(now, ago, z); got != want {
			t.Fatalf("%q != %q", got, want)
		}
	}
	if got := Lang("pt").when(now, 10*time.Minute, nil); got != "(há 10 min) " {
		t.Fatal(got)
	}
	if got := Lang("en").when(now, time.Hour, z) + Lang("en").when(now, 10*time.Minute, z) + Lang("en").when(now, 10*time.Minute, nil); got != "(Dec 31 at 23:30) (at 00:20) (10 min ago) " {
		t.Fatal(got)
	}
}
