Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Wi-Fi 6 160 MHz (E0), cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D e Boot Automático pós-quântico.

## Novidades da v2.0.9

- **Wi-Fi 160 MHz 100% E0 (patch T4 removido):** o fallback T4 foi removido do `nx-router`, painel Web e app Android. Unidades que ainda estavam em T4 são detectadas e revertidas/migradas automaticamente ao iniciar, garantindo 100% de alinhamento ao módulo kernel E0 (`nx_precal_bridge.ko`).
- **Atualização compulsória da suíte no roteador antes do app Android:** ao atualizar o aplicativo Android, a suíte embarcada (`nx-router`) é atualizada e validada primeiro no NX620v antes de prosseguir com a instalação do APK (além de exigir sincronização imediata caso o app já esteja em versão mais nova que o roteador).
- **Starlink Direct-to-Cell (D2D) revisado e validado em hardware real (T750):**
  - **Subida de PDN via MIPC Fast-Path (`~1,5–2,0 s` vs `17–20 s` stock):** ativa o contexto diretamente via `/usr/bin/mtk_act_data_call` + rota default + `MASQUERADE` + `/var/tmp/resolv.conf` (com fallback automático IPv4 → IPv4v6), alinha `mipc_wan_cli --apn_ia_set` + `AT+CGDCONT=0` (CID real do Initial Attach no T750) e corrige `ubus` (`ql-netd.unsol`/`ql-netagent.unsol`/`ril.unsol.nw.data`), removendo o conflito de `ubus call modem_pdn start`.
  - **Restauração rápida e exata do estado anterior:** salva o snapshot completo pré-Starlink (`ERAT`, `E5GOPT`, bandas `EPBSEH`, trava `EMMCHLCK`, `COPS`, `CEMODE`, `CGDCONT=0`, IMS, roaming e `DEV2_LTE_WAN_CFG`) em disco, limpa eventual interface `/8` residual do fast-path e restaura exatamente a configuração original em lote AT atômico antes de retomar o `mobiledog` — sem voltar forçado para `5G Only` nem travar em conflito TR-181.
  - **Identificação de satélites por eNB ID (`11XXX`):** captura e exibe o `eNB ID` de cada satélite durante a passagem e no histórico (Web e Android), registrando handovers por satélite além de PCI.
- **Ventoinha em modo Curva por padrão:** o controle térmico padrão passa a ser **Curva** (`55 / 65 / 72 °C`, histerese `3 °C`), mantendo-se ativo mesmo após reinícios até que o usuário escolha outro modo (`Manual` ou `Fábrica`).
- **Correção de `sleep` fracionário no BusyBox:** todos os comandos shell e `atBatch` agora usam segundos inteiros (`sleep 1`/`sleep 2`), corrigindo o erro `sleep: invalid number` que fazia `AT+CFUN=1` disparar `0 ms` após `AT+CFUN=4`.

## Principais destaques da V2

- **100% embarcada no NX620v (`nx-router` em Go):** roda direto em `/data/nx-router/` sem precisar de PC ou Python ligado, com interface Web Material 3 responsiva (`http://192.168.1.1:8620`).
- **Instalação ~40× mais rápida (ZIP + SCP nativo):** envia e valida o binário por SHA-256 em ~3 segundos tanto pelo PC quanto pelo app Android.
- **Boot Automático pós-quântico (`nx-acs`) + reaplicação no boot:** o roteador desperta sozinho sob CGNAT, reaplica suas configurações salvas automaticamente e usa enroll resiliente em 2 fases com validação local.
- **Blindagem LAN em 4 camadas:** `bind` estrito em `br0`/`lo`, `SO_BINDTODEVICE`, firewall `iptables`/`ip6tables` no kernel e proteção contra DNS Rebinding na porta `8620`.
- **App Android nativo 1:1 com a Web:** tema Claro/Escuro, Visão Geral completa, confirmação de certificado TLS (TOFU) e compartilhamento nativo de relatórios.
- **Mapa Anatel, eSIM nativo (`euicc-go`), Speedtest WAN/LAN e NetLoad em RAM.**

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe o executável `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.0.9-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, o executável desktop e o app deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
