# Changelog

Registro de todas as alterações relevantes do projeto **nx620v-suite**, organizado por commit (mais recente primeiro).

---

## `2bb82c1` — 2026-12-24
**`fix(modem): substituir mipc_wan_cli --at_cmd por mobile_cli send_at_cmd e corrigir reconexao pos-reboot`**

### Corrigido
- **Estabilidade do 5G SA (`ccmni2_Close` / `ccmni3_Close`)**: substituído `mipc_wan_cli --at_cmd` por `/usr/sbin/mobile_cli send_at_cmd` em toda a suíte web e CLI (`web/backend/modem_service.py`, `web/backend/ssh_session.py`, `web/backend/system_suites.py`, `cli/modem_at.py`, `cli/nx620v_suite.py`). Invocações repetidas de `mipc_wan_cli --at_cmd` abriam e fechavam `/dev/ttyCMIPC6`, interferindo no `mtk_netagent` e derrubando a sessão de dados 5G.
- **Remoção de `killall ubus`**: o `UbusListenerThread` (`web/backend/ssh_session.py`) passou a usar `exec ubus listen` e aguardar a conexão SSH principal estar ativa, evitando encerrar chamadas `ubus call modem_pdn` em andamento do firmware.
- **Reconexão automática pós-reboot (Wi-Fi e Ethernet)**: `TPLinkGDPRClient` (`web/backend/tplink_api.py`) passou a enviar `Connection: close`, limpar `cookie`/`token` e refazer login automaticamente ao receber `RemoteDisconnected`, `URLError` ou `OSError` após reinício do roteador; `ensure_ssh_enabled()` agora só altera `DEV2_SSH_CFG` se `localEnabled != 1`.
- **Leitura não-destrutiva do `dmesg`**: removido `dmesg -c` em `web/backend/wifi_service.py` (substituído por `dmesg | tail -n 65`), preservando os logs do kernel para diagnóstico.
- **Detecção dinâmica de interfaces `ccmni0..ccmni5`**: leitura de IPv4/IPv6 e tráfego WAN em `web/backend/modem_service.py` deixou de ficar presa a `ccmni2` (suportando 5G SA em `ccmni3`) e ganhou fallback passivo de célula servidora via TR-181.

### Alterado
- **Poller passivo por padrão (`web/backend/app.py`, `web/backend/modem_service.py`)**: sem aba da UI aberta, o servidor faz apenas leitura passiva (`/proc`, `/sys`, TR-181) com zero comandos AT; com UI aberta, AT leve a cada 15s (ou 2s em Modo Starlink) e RF extra a cada 60s (ou sob demanda com `fresh=true`).

---

## `aeaa3c9` — 2026-12-24
**`feat(ui): toggle mestre aplicar no boot e reversao completa de mods`**

### Adicionado
- **Toggle mestre "Aplicar no Boot" na barra superior (`Boot: ON (3/3)` / `Boot: X/3` / `Boot: OFF (0/3)`)**: ativa ou desativa simultaneamente os três controles pós-boot via `GET/POST /api/suites/boot-all`:
  - Sistema/Hardware (`boot_reapply_enabled`: CPU Governor, HWNAT, LEDs ETH, pausa de telemetria)
  - Wi-Fi 5 GHz 160 MHz (`wifi_160_enforce` / Guard 160M)
  - Cooler pós-boot (`fan_boot_reapply`, com checkbox individual no card da ventoinha e endpoint `POST /api/fan/boot-reapply`)
- **Reversão completa dos mods (`POST /api/suites/revert-all`)**: botões `Reverter Mods` (barra superior) e `Reverter Todos os Mods` (aba Hardware), com modal de confirmação, que desfazem locks RF/bandas/PLMN/EPRATL, restauram `5G Preferred`, MIMO 4×4, `CEMODE=2`, `mobiledog`, Wi-Fi 5G em 80 MHz (preservando SSID e senha), cooler no `thermal_engine` de fábrica, CPU `schedutil`, HWNAT ON, switch ETH e telemetria/daemons originais.
- Documentação dos novos endpoints adicionada em `docs/reference/api-http-endpoints.md`.

---

## `8cbded7` — 2026-12-24
**`fix(wifi): usar DEV2_ADT_WIFI_COMMON para ligar/desligar radios 2.4G e 5G`**

### Corrigido
- **Ligar/desligar rádios 2.4 GHz (`ra0`) e 5 GHz (`rai0`)**: `web/backend/wifi_service.py` migrado de `DEV2_WIFI_RADIO` para o objeto agregador `DEV2_ADT_WIFI_COMMON` (`primaryEnable`, `channel`, `bandwidth`, `transmitPower`, `standard`, `beaconInterval`, `DTIMPeriod`, `RTSThreshold`, `primaryATFEnable`), alinhado ao comportamento real da página `wirelessBasic.htm` do firmware BBA 3.0.
- Ao desligar um rádio (`enable=0`), garante `DEV2_WIFI_BANDSTEERING.enable=0` e desativa o Guard 160M caso o 5 GHz seja desligado.
- `TPLinkGDPRClient.get_snapshot()` (`web/backend/tplink_api.py`) sincronizado com `DEV2_ADT_WIFI_COMMON` para refletir `OFF`/`Down` nos cards principais do NOC.

---

## `1f12131` — 2026-12-24
**`Add Wi-Fi SSID, password, and security controls to Web NOC`**

### Adicionado
- Controles na aba Wi-Fi da interface web para editar **SSID**, **senha (PSK)**, **modo de segurança** (`None`, `WPA2-Personal`, `WPA-WPA2-Personal`, `WPA2-WPA3-Personal`, `WPA3-Personal`), **ocultar SSID** e **isolamento de clientes (AP Isolation)** em 2.4 GHz e 5 GHz.
- Endpoint `POST /api/wifi/ssid` em `web/backend/app.py` e método `update_ssid_security()` em `web/backend/wifi_service.py`, preservando o bypass de 160 MHz quando o Guard 160M está ativo.
- Endpoint documentado em `docs/reference/api-http-endpoints.md`.

---

## `92afb57` — 2026-12-24
**`Remove firmware spec references and add post-reboot auto-reapply toggle`**

### Adicionado
- **Auto-reaplicação pós-reboot para ajustes voláteis** (`GET/POST /api/suites/boot-reapply` e `POST /api/suites/boot-reapply/run` em `web/backend/system_suites.py`, `web/backend/db.py` e UI na aba Hardware): detecta queda de `upTime` do roteador e reaplica automaticamente CPU Governor, HWNAT, LEDs do switch ETH e pausa (`SIGSTOP`) dos daemons de telemetria.

### Removido / Sanitizado
- Removidas referências diretas de identificador regional específico de firmware no código e na documentação, mantendo o comportamento idêntico.

---

## `517f009` — 2026-12-24
**`Initial release: nx620v-suite (Web NOC, Root Terminal, CLI, Diataxis docs, Disclaimer)`**

### Adicionado
- **CLI Python sem dependências externas (`cli/`)**: cliente `/cgi_gdpr?9` (AES-128-CBC + RSA-512), ponte SSH/AT, calculadora EARFCN/NR-ARFCN/EPBSEH e comandos de lock 4G sem PCI, 3G, 5G SA, bandas e telemetria.
- **Web NOC local offline (`web/`)**: FastAPI + WebSocket `/ws/telemetry` + `Chart.js`, `Leaflet` e `xterm.js` servidos localmente em `web/static/vendor/`.
- **Modo Starlink Direct-to-Cell (EARFCN 3425 / PLMN 72435)**: Turbo Attach (pausa `mobiledog`, IA APN IPv4-only, `AT+CEMODE=0`, trigger reativo `ubus` -> `modem_pdn start`) e histórico de passagens em SQLite.
- **Wi-Fi 6 Engenharia (2× MT7915)**: controles TR-181 + `iwpriv set` ao vivo, scanner de espectro (`get_site_survey`), ativação de **160 MHz em 5 GHz (`VhtBw=2`)** e **Guard 160M** com cooldown para CAC DFS.
- **Controle da Ventoinha (Cooler)**: 4 marchas reais (`/lib/fan_speed` / `/proc/tp_led`), leitura de tacômetro RPM (`/lib/modules/fan_speed.ko`), curva térmica customizada com histerese e modo fábrica (`thermal_engine`).
- **Privacidade e bloqueio de auto-updates**: desativação e reversão com backup no SQLite para `DEV2_MANAGEMENT_SERVER`, `FW_CHECK`, `FW_AUTO_UPGRADE`, `FW_FORCE_UPGRADE`, `DEV2_BULKDATA` e pausa (`SIGSTOP`) dos 6 daemons externos.
- **Terminal Root (`/ws/terminal`) e Catálogo Exaustivo de Engenharia (`web/static/catalogs.js`)**: console interativo via Paramiko (sem `pty-req`) e autocompletar para todos os comandos AT (`AT+CLAC` + `ql_ril_service` + `atcid`), `mipc_wan_cli`, `mobile_cli`, `ubus`, `iwpriv`, `hwnat`, `ethtool`, `tc`, `iptables`, `thermal_intf`, `nvram_test`, TR-181 e `shell`.
- **Mapa Anatel Licenciamento**: sincronização por UF em SQLite, filtros de ERBs e estimativa de torre servidora.
- **Documentação Diátaxis (`docs/`)**, `README.md`, `DISCLAIMER.md` e licença `GNU GPL-3.0`.
