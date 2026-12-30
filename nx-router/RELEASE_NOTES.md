Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Wi-Fi 6 160 MHz (E0), WireGuard VPN nativo, cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D e Boot Automático pós-quântico.

## Hotfix v2.0.12 — Acesso ao Painel via WireGuard & Permissão por Peer

- **Correção do bloqueio de acesso ao painel (`:8620`) pela VPN WireGuard:** na `v2.0.11`, a regra de firewall `NX_ROUTER_GUARD` devolvia pacotes de `wg0` (`-j RETURN`) para a chain `INPUT` do firmware da TP-Link — cuja política padrão é `DROP` fora de `br0`/`lo` — derrubando os pacotes TCP destinados à porta `8620`. Além disso, o listener LAN (`192.168.1.1:8620`) fica preso a `br0`, impedindo conexões vindas da VPN para o IP padrão do roteador.
  - Agora `NX_ROUTER_GUARD` / `NX_ROUTER_GUARD6` aplicam **`-j ACCEPT` explícito** na interface `wg0`, e uma regra reversível **`NX_WG_PANEL_NAT`** (`PREROUTING` `DNAT` `192.168.1.1:8620` → `10.66.66.1:8620`) permite acessar o painel tanto por `10.66.66.1:8620` quanto por `192.168.1.1:8620` (inclusive no app Android sem alterar configuração nem certificado TLS).
  - Liberados também `ICMP` (`ping`) e `DNS` (`:53`) de entrada em `wg0` (`NX_WG_IN` / `NX_WG_IN6`), e restaurada automaticamente a interface `wg0` ativa após atualizações/reinícios do processo `nx-router`.
- **Controle individual de acesso ao painel por peer WireGuard (Web, Android e Firewall):**
  - Cada peer agora possui permissão própria (`allow_panel_access`) configurável na criação e alternável em 1 clique no card do peer (Web e Android).
  - O firewall do kernel aplica regras por IP de origem do peer (`-i wg0 -s <IP_do_peer> -j ACCEPT` e `DNAT` restrito apenas aos peers autorizados), bloqueando silenciosamente na porta `8620` qualquer outro peer conectado à VPN.

## Principais destaques da V2

- **100% embarcada no NX620v (`nx-router` em Go):** roda direto em `/data/nx-router/` sem precisar de PC ou Python ligado, com interface Web Material 3 responsiva (`http://192.168.1.1:8620`).
- **WireGuard VPN nativo (`wireguard-go` ARM64 NEON):** modo Servidor (com detecção de CGNAT + IPv6 direto, QR Code local e exportação direta em 1 toque) e modo Cliente, com isolamento de firewall por peer.
- **Persistência pós-boot unificada (`Automático` / `Perguntar` / `Desligado`) + Boot Automático pós-quântico (`nx-acs`).**
- **Blindagem LAN em 4 camadas:** `bind` estrito em `br0`/`lo`, `SO_BINDTODEVICE`, firewall `iptables`/`ip6tables` no kernel e proteção contra DNS Rebinding na porta `8620`.
- **App Android nativo 1:1 com a Web:** tema Claro/Escuro, Visão Geral completa, WireGuard, confirmação de certificado TLS (TOFU) e compartilhamento nativo de relatórios.

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe o executável `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.0.12-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, o executável desktop e o app deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
