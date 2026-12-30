package telegram

import (
	"fmt"
	"net/netip"
	"strings"
	"time"
)

func (l Lang) human(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s < 90:
		return fmt.Sprintf("%d s", s)
	case s < 5400:
		return fmt.Sprintf("%d min", (s+30)/60)
	case s < 172800:
		return fmt.Sprintf("%d h %d min", s/3600, s%3600/60)
	}
	return fmt.Sprintf(l.T("%d dias e %d h", "%d days %d h"), s/86400, s%86400/3600)
}

func (l Lang) none() string { return l.T("sem leitura", "no reading") }

func (l Lang) dash(v any, unit string) string {
	if s := str(v); s != "" {
		return s + unit
	}
	return l.none()
}

func (l Lang) bytes(v any) string {
	f, ok := num(v)
	if !ok {
		return l.none()
	}
	if f < 1e9 {
		return fmt.Sprintf("%.0f MB", f/1e6)
	}
	s := fmt.Sprintf("%.2f GB", f/1e9)
	return l.T(strings.Replace(s, ".", ",", 1), s)
}

func uptime(t M) (time.Duration, bool) {
	f, ok := num(at(t, "system", "uptime_sec"))
	return time.Duration(f) * time.Second, ok
}

func (l Lang) up(t M) string {
	if d, ok := uptime(t); ok {
		return l.human(d)
	}
	return l.none()
}

func (l Lang) operator(t M) string {
	return or(str(at(t, "serving", "operator")), l.T("Sem operadora", "No carrier"))
}

func (l Lang) quality(v any) string {
	f, ok := num(v)
	if !ok {
		return l.none()
	}
	q := l.T("fraco", "weak")
	switch {
	case f >= -85:
		q = l.T("ótimo", "excellent")
	case f >= -95:
		q = l.T("bom", "good")
	case f >= -105:
		q = l.T("regular", "fair")
	}
	return fmt.Sprintf("%s (%s dBm)", q, str(f))
}

func (l Lang) status(t M) string {
	s := fmt.Sprintf(l.T("%s, %s\nSinal: %s\nTemperatura: %s\nLigado há: %s", "%s, %s\nSignal: %s\nTemperature: %s\nUptime: %s"),
		l.operator(t), or(str(t["tech_badge"]), l.T("sem rede", "no network")),
		l.quality(at(t, "serving", "rsrp")), l.dash(at(t, "fan", "peak_temp"), " °C"), l.up(t))
	if c := str(at(t, "ca", "combo")); c != "" {
		s += l.T("\nBandas em uso: ", "\nBands in use: ") + c
	}
	return s + fmt.Sprintf(l.T("\nAgora: ↓ %s ↑ %s\nCPU: %s, memória: %s", "\nNow: ↓ %s ↑ %s\nCPU: %s, memory: %s"),
		l.dash(at(t, "system", "dl_mbps"), " Mbps"), l.dash(at(t, "system", "ul_mbps"), " Mbps"),
		l.dash(at(t, "system", "cpu_pct"), "%"), l.dash(at(t, "system", "mem_pct"), "%"))
}

func (l Lang) signal(t M) string {
	return fmt.Sprintf(l.T("%s, %s\nBanda: %s\nRSRP: %s\nRSRQ: %s\nSINR: %s\nPCI: %s, canal: %s", "%s, %s\nBand: %s\nRSRP: %s\nRSRQ: %s\nSINR: %s\nPCI: %s, channel: %s"),
		l.operator(t), or(str(at(t, "serving", "rat_name")), l.T("sem rede", "no network")),
		l.dash(at(t, "serving", "band"), ""), l.quality(at(t, "serving", "rsrp")), l.dash(at(t, "serving", "rsrq"), " dB"),
		l.dash(at(t, "serving", "sinr"), " dB"), l.dash(at(t, "serving", "pci"), ""), l.dash(at(t, "serving", "arfcn"), ""))
}

func (l Lang) temps(t M) string {
	return fmt.Sprintf(l.T("Ponto mais quente: %s\nProcessador: %s\nModem 5G: %s\nVentoinha: %s", "Hottest point: %s\nProcessor: %s\n5G modem: %s\nFan: %s"),
		l.dash(at(t, "fan", "peak_temp"), " °C"), l.dash(at(t, "thermals", "soc_max"), " °C"), l.dash(at(t, "thermals", "md_5g"), " °C"), l.dash(at(t, "fan", "rpm"), " rpm"))
}

func (l Lang) usage(t M) string {
	return fmt.Sprintf(l.T("Desde que o roteador ligou, há %s:\nBaixado: %s\nEnviado: %s\n\nA conta zera a cada reinício e pode diferir da operadora.",
		"Since the router started, %s ago:\nDownloaded: %s\nUploaded: %s\n\nThe count resets on every reboot and may differ from your carrier's."),
		l.up(t), l.bytes(at(t, "system", "rx_bytes")), l.bytes(at(t, "system", "tx_bytes")))
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// ips mostra os enderecos que a operadora entregou ao roteador.
func (l Lang) ips(t M) string {
	parse := func(k string) (netip.Addr, bool) {
		s, _, _ := strings.Cut(strings.TrimSpace(str(t[k])), "/")
		a, err := netip.ParseAddr(s)
		return a, err == nil && !a.IsLinkLocalUnicast()
	}
	v4 := l.T("sem endereço", "no address")
	v6 := v4
	if a, ok := parse("ipv4"); ok {
		v4 = a.String()
		if a.IsPrivate() || cgnat.Contains(a) {
			v4 += l.T(" (compartilhado pela operadora, CGNAT)", " (shared by the carrier, CGNAT)")
		} else {
			v4 += l.T(" (público)", " (public)")
		}
	}
	if a, ok := parse("ipv6"); ok {
		v6 = a.String()
	}
	return "IPv4: " + v4 + "\nIPv6: " + v6
}

// ipNote traz os IPs novos para o aviso de que a conexao voltou.
func (b *Bot) ipNote() string {
	t, err := b.panel.Telemetry()
	if err != nil {
		return ""
	}
	return "\n\n" + b.lang().ips(t)
}
