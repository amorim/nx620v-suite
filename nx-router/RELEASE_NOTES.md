Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Wi-Fi 6 160 MHz (E0), WireGuard VPN nativo, DDNS dinâmico, bot do Telegram, cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D e Boot Automático.

## Novidades da v2.0.14

- **Bot do Telegram integrado ao painel (PR #6):** receba alertas e consulte/controle o NX620v direto pelo Telegram, com interface em português e inglês na nova aba **Telegram**.
- **Múltiplos perfis Cliente WireGuard (Web e Android):** salve até 32 arquivos `.conf` nomeados (`VPN 1`, `VPN 2`, etc.) e alterne entre VPNs em 1 clique sem perder as configurações anteriores.
- **Anti-IPv6 Leak automático em VPNs só IPv4:** bloqueia o encaminhamento IPv6 da LAN via `ip6tables REJECT` enquanto um perfil Cliente somente IPv4 estiver ativo (evitando vazamento pelo IPv6 da operadora sem mexer no modem/APN).
- **Anti-DNS Leak & Kill-Switch IPv4 por perfil:** redirecionamento automático da porta 53 da LAN para o DNS do `.conf` dentro do túnel e opção de Kill-Switch IPv4 (preservando o acesso local ao painel).
- **Correção no CI para PRs de forks (PR #7):** builds automáticos agora validam corretamente contribuições externas.

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.0.14-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, os apps deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
