Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Wi-Fi 6 160 MHz (E0), cooler, eSIM, Speedtest, Mapa Anatel e Boot Automático pós-quântico.

## Principais mudanças da V2

- **100% embarcada no NX620v (`nx-router` em Go):** roda direto em `/data/nx-router/` sem precisar de PC ou Python ligado, com interface Web Material 3 responsiva para celular e desktop (`http://192.168.1.1:8620`).
- **Executável desktop corrigido (Windows / macOS / Linux):** digitação de senha com `*`, janela não fecha mais em erro no Windows, `config.json` salvo apenas após autenticar e recuperação automática de sessão ocupada (`HTTP 415`).
- **Instalação ~40× mais rápida (ZIP + SCP nativo):** envia e valida o binário por SHA-256 em ~3 segundos tanto pelo PC quanto pelo app Android.
- **Wi-Fi 6 160 MHz com módulo kernel E0 + relatório `.md`:** módulo `nx_precal_bridge.ko` embutido nas releases (~1,35–1,47 Gbps em LAN) e diagnóstico sanitizado em 1 clique.
- **Boot Automático pós-quântico (`nx-acs`) + reaplicação no boot:** o roteador desperta sozinho sob CGNAT, reaplica suas configurações salvas automaticamente e usa enroll resiliente em 2 fases com validação local.
- **Blindagem LAN em 4 camadas:** `bind` estrito em `br0`/`lo`, `SO_BINDTODEVICE`, firewall `iptables`/`ip6tables` no kernel e proteção contra DNS Rebinding na porta `8620`.
- **App Android nativo 1:1 com a Web:** tema Claro/Escuro, Visão Geral completa, confirmação de certificado TLS (TOFU) e compartilhamento nativo de relatórios.
- **Mapa Anatel & controle completo de rádio 5G/4G:** base oficial de ERBs no roteador com radar azimutal, trava de EARFCN sem PCI, Starlink D2D e gestão nativa de eSIM (`euicc-go`).
- **Speedtest WAN + LAN nativo e NetLoad em RAM:** Ookla CLI direto no modem celular, daemon `nx_speedd` corrigido em `br0` (> 1,14 Gbps) e teste de carga sem escrita em flash.
- **Auto-atualização em 1 clique direto no roteador:** verificação obrigatória de SHA-256/ELF ARM64 e rollback atômico para a versão anterior.

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe o executável `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.0.8-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, o executável desktop e o app deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
