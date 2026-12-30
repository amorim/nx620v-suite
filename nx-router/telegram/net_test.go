package telegram

import (
	"strings"
	"testing"
	"time"
)

// Depois da troca, a consulta em espera fica presa na conexao antiga; o bot nao pode esperar ela vencer.
func TestStuckPollIsReplaced(t *testing.T) {
	w := newWorld(t).boot()
	w.say("/modo")
	w.wait("Escolha outro")
	w.tap("Só 4G")
	w.wait("Mudar para")
	w.mu.Lock()
	w.stuck = true
	w.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	w.svc.bot.setFault(errInbox) // falha vista durante a troca
	go w.bot.change(t.Context(), Change{Kind: "rat", Value: "3", Label: "Só 4G"})
	w.wait("A internet voltou com: Só 4G.\n\nIPv4: 100.70.1.3")
	if s := w.svc.Status("pt"); s["online"] != true || s["error"] != "" {
		t.Fatal(s)
	}
	w.say("/status")
	w.wait("Sinal: bom")
	if w.has("depois de cerca de") > 0 {
		t.Fatalf("%q", w.all)
	}
}

func TestCycleShowsIPs(t *testing.T) {
	w := newWorld(t).boot()
	w.say("/reiniciar")
	w.wait("O que reiniciar")
	w.tap("Só a conexão")
	w.wait("Reiniciar a conexão celular?")
	w.tap("Confirmar")
	w.wait("a internet voltou.\n\nIPv4: 100.70.1.21")
}

func TestIPs(t *testing.T) {
	for in, want := range map[string]string{"200.1.2.3": "200.1.2.3 (public)", "10.1.2.3/29": "10.1.2.3 (shared", "100.127.0.1": "(shared", "--": "no address", "": "no address"} {
		if got := Lang("en").ips(M{"ipv4": in, "ipv6": "fe80::1"}); !strings.Contains(got, want) || !strings.HasSuffix(got, "IPv6: no address") {
			t.Fatal(in, got)
		}
	}
}
