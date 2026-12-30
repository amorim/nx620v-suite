Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Wi-Fi 6 160 MHz (E0), cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D e Boot Automático pós-quântico.

## Novidades da v2.0.10

- **Aba Wi-Fi (Rádios, SSIDs & Clientes Conectados) corrigida no Android e enriquecida no roteador:**
  - Corrigido o mapeamento de `/api/wifi/state` no app Android que exibia rádios ativos como `Radio Disabled (IFF_DOWN)` e omitia clientes conectados, SSID, canal, largura e estatísticas; corrigido também o envio de liga/desliga de rádio e edição de canal/largura via `/api/wifi/radio`.
  - `nx-router` agora resolve automaticamente o IP LAN (via `/proc/net/arp`) e a banda (`2.4 GHz` / `5 GHz`) de cada cliente associado em `DEV2_WIFI_ASSOC_DEV`, exibindo taxas formatadas em Mbps na Web e no Android.
- **Aviso de confirmação antes de ativar 160 MHz (Web e Android):** ao selecionar/aplicar 160 MHz, uma caixa de diálogo informa que o modo está em fase de testes e recomenda manter 80 MHz para uso diário estável.
- **Relatório técnico Wi-Fi (`.md`) muito mais completo para diagnóstico entre unidades:** inclui agora `mibinfo` (distribuição real de quadros `TX 20/40/80/160 MHz`, CCA primário/secundário e `AMPDU PER`), `amsduinfo`, `wtbl` (TxBF, LDPC, BA, SNR e taxas), `TxPowerInfo`, delta instantâneo de `PER%` (~2 s), zonas térmicas + cooler, status/config 2.4 GHz (`ra0`), MD5 das tabelas SKU, auditoria sanitizada da EEPROM de fábrica 32 KB (MACs zerados + densidade Pre-Cal + dump `0x0000..0x047F`) e `dmesg` ampliado para quedas/deauth/radar/band-steering.
- **Inclui todas as melhorias da v2.0.9:** Wi-Fi 160 MHz 100% E0 (sem T4, com reversão automática), atualização compulsória do `nx-router` antes do APK Android, Starlink D2D com MIPC Fast-Path PDN (`~1,5–2,0 s`), restauração exata do estado anterior, eNB ID por satélite (`11XXX`), ventoinha em modo Curva por padrão e correção de `sleep` inteiros no BusyBox.

## Principais destaques da V2

- **100% embarcada no NX620v (`nx-router` em Go):** roda direto em `/data/nx-router/` sem precisar de PC ou Python ligado, com interface Web Material 3 responsiva (`http://192.168.1.1:8620`).
- **Instalação ~40× mais rápida (ZIP + SCP nativo):** envia e valida o binário por SHA-256 em ~3 segundos tanto pelo PC quanto pelo app Android.
- **Boot Automático pós-quântico (`nx-acs`) + reaplicação no boot:** o roteador desperta sozinho sob CGNAT, reaplica suas configurações salvas automaticamente e usa enroll resiliente em 2 fases com validação local.
- **Blindagem LAN em 4 camadas:** `bind` estrito em `br0`/`lo`, `SO_BINDTODEVICE`, firewall `iptables`/`ip6tables` no kernel e proteção contra DNS Rebinding na porta `8620`.
- **App Android nativo 1:1 com a Web:** tema Claro/Escuro, Visão Geral completa, confirmação de certificado TLS (TOFU) e compartilhamento nativo de relatórios.
- **Mapa Anatel, eSIM nativo (`euicc-go`), Speedtest WAN/LAN e NetLoad em RAM.**

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe o executável `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.0.10-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, o executável desktop e o app deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
