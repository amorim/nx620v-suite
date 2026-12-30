Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Wi-Fi 6 160 MHz (E0), WireGuard VPN nativo, cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D e Boot Automático pós-quântico.

## Novidades da v2.0.11

- **WireGuard VPN nativo (Servidor + Cliente) no `nx-router`, Web e Android:**
  - Motor `wireguard-go` (ARM64 NEON + `/dev/net/tun`) embarcado diretamente no `nx-router` (sem dependência de módulos de kernel externos), com cadeias reversíveis `NX_WG_*` em `iptables`/`ip6tables`, cálculo automático de MTU (1360–1420) e MSS clamping.
  - **Modo Servidor:** detecção automática de WAN (`IPv4 público`, `CGNAT` e **`IPv6 direto`**), gerenciamento completo de peers (`Split Tunnel` / `Full Tunnel`), geração de **QR Code 100% local** na Web e no Android, exportação direta em 1 toque (**Abrir no WireGuard** salvando `.conf` com nome compatível ≤ 15 caracteres em `Downloads` e abrindo o app oficial no Android / Web Share `.conf` no iOS e mobile), opção de apagar chave privada após escanear, telemetria de handshake/RX/TX e opção segura de acesso ao painel via `wg0` (`SO_BINDTODEVICE=wg0`, mantendo a WAN fechada).
  - **Modo Cliente:** importação direta de `.conf` (inclusive via seletor nativo SAF no Android), policy routing via `fwmark` (sem derrubar LAN nem `nx-acs`) e roteamento opcional da LAN pelo túnel.
- **Persistência pós-boot unificada (para todos os usuários):**
  - Substituídos os controles fragmentados e legados (`Boot X/3` e switches individuais sem efeito) por um **painel único de Persistência pós-boot** acessível pela barra superior/gaveta lateral e pelas Configurações, funcionando com ou sem `nx-acs`.
  - **3 modos claros:** **Automático (padrão)** — reaplica silenciosamente todos os ajustes salvos logo após o reinício sem popup; **Perguntar** — exibe o diálogo de revisão ao abrir; **Desligado** — inicia limpo com padrões originais e suprime a guarda de 160 MHz naquele boot.
  - Lista transparente dos itens salvos (Cooler, CPU, HWNAT, LEDs, Privacidade, Wi-Fi 160 MHz, TxP Live, MIMO 4G, RF e WireGuard) com remoção individual, status da última execução e botão **Reaplicar agora**.
- **Auditoria completa de contratos Android ↔ `nx-router` (24 correções):**
  - Restauradas as **Cadeias Rx LTE e 5G NR SSB (`RX0..RX3`)**, estado `RRC`, `MIMO 4G/5G`, `CA` e telemetria `extra_rf` sob demanda via `client_state` no WebSocket + `/api/telemetry?fresh=true`.
  - Corrigidos mapeamentos e payloads em **Hardware** (`cpufreq`, `switch_rtl8367s`, portas Ethernet, LEDs, cooler em Curva sincronizado com o roteador, Privacidade e clientes LAN ARP/DHCP), **Rádio** (`lock-bands`, `5g-opt`, `lock-5g`, `scan-bands`, `rf-perf`), **eSIM**, **Engenharia** (`tr181`, `cli`, `logs`) e **Mapa Anatel**.
- **Auditoria de traduções (i18n):** corrigidas chaves ausentes (`common.close`, `common.retry`) com 100% de paridade PT/EN no frontend Web.

## Principais destaques da V2

- **100% embarcada no NX620v (`nx-router` em Go):** roda direto em `/data/nx-router/` sem precisar de PC ou Python ligado, com interface Web Material 3 responsiva (`http://192.168.1.1:8620`).
- **Instalação ~40× mais rápida (ZIP + SCP nativo):** envia e valida o binário por SHA-256 em ~3 segundos tanto pelo PC quanto pelo app Android.
- **Boot Automático pós-quântico (`nx-acs`) + Persistência pós-boot:** o roteador desperta sozinho sob CGNAT, reaplica suas configurações salvas automaticamente e usa enroll resiliente em 2 fases com validação local.
- **Blindagem LAN em 4 camadas:** `bind` estrito em `br0`/`lo`, `SO_BINDTODEVICE`, firewall `iptables`/`ip6tables` no kernel e proteção contra DNS Rebinding na porta `8620`.
- **App Android nativo 1:1 com a Web:** tema Claro/Escuro, Visão Geral completa, WireGuard com QR local, confirmação de certificado TLS (TOFU) e compartilhamento nativo de relatórios.
- **Mapa Anatel, eSIM nativo (`euicc-go`), Speedtest WAN/LAN e NetLoad em RAM.**

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe o executável `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.0.11-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, o executável desktop e o app deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
