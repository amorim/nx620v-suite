# Changelog

Registro de todas as alterações relevantes do projeto **nx620v-suite**, organizado por commit (mais recente primeiro).

---

## Próximo commit — Gestão de eSIM (eUICC)

### Adicionado
- **Aba eSIM**: leitura do EID, da memória livre e dos perfis; troca de perfil; exclusão de perfil desativado, com confirmação pelos 4 últimos dígitos do ICCID (`web/backend/esim_service.py`, `EsimPage.tsx`).
- **Apelido do perfil**: editar ou remover pela lista de perfis, gravado no chip.
- **Ponte com o lpac 2.2.1** (`web/backend/lpac_bridge.py`): roda no computador do painel, baixado sob demanda para `web/data/lpac/` com SHA-256 fixo. A versão 2.3.0 falha em modo `stdio`.
- **Download de perfil** por código de ativação ou imagem de QR, com prévia e confirmação antes de instalar.
- **Avisos à operadora (SM-DP+)**: lista e envia os pendentes. O resultado de uma instalação é enviado automaticamente; os de troca e exclusão, pelo botão.

---

## Próximo commit — Compatibilidade SSH com chave efêmera do Dropbear (NX620v BBA 3.0)

### Corrigido
- **Erro `Host key verification failed` após reboot ou reinício do Dropbear**: o Dropbear do TP-Link NX620v gera uma chave RSA efêmera em RAM a cada boot ou renovação do `DEV2_SSH_CFG`. Alterado o padrão de `NX620V_SSH_STRICT_HOST_KEY` para `0` (opt-in `=1` para pinagem TOFU estrita) em `web/backend/config.py`, `cli/modem_at.py`, `.env.example`, `README.md` e `docs/tutorials/primeiros-passos.md`.
- **Limpeza automática de `known_hosts` no modo estrito**: adicionado `clear_known_host()` em `web/backend/ssh_session.py`, acionado ao forçar restart do Dropbear ou agendar `router_reboot` (`web/backend/system_suites.py`), além de mensagens de diagnóstico claras quando `NX620V_SSH_STRICT_HOST_KEY=1` detectar troca de chave.

---

## `facfc30` — 2026-12-24 — Auditoria completa de bugs e hardening (Backend, CLI, Frontend React/TS e Docs)

### Corrigido — Segurança & Rede
- **Bind padrão local (`127.0.0.1`)**: `web/run.py` e `web/backend/config.py` passam a escutar em `127.0.0.1` por padrão (`NX620V_BIND`), emitindo alerta se `0.0.0.0` for usado sem `NX620V_UI_PIN`.
- **Verificação SSH TOFU (`known_hosts`)**: `PersistentSSHBridge`, `UbusListenerThread`, `terminal_service.py` e `cli/modem_at.py` agora usam `StrictHostKeyChecking=accept-new` / política TOFU com arquivo `known_hosts` persistente (controlável via `NX620V_SSH_STRICT_HOST_KEY=1`).
- **Injeção de argumentos em `capture_pcap` e diagnósticos**: validação estrita do filtro BPF + `shlex.quote` + limite `-c max_packets` em `ssh_session.py`; validação `_DIAG_TARGET_RE` + separador `--` em `system_suites.py`; parsing seguro com `shlex.split` nas suítes CLI.
- **XSS em popups Leaflet**: todos os campos de ERBs e setores Anatel em `AnatelPage.tsx` escapados com `escHtml()`.
- **Autenticação PIN centralizada e timing-safe (`hmac.compare_digest`)**: consistência entre `check_pin`, `/api/auth/check`, `/ws/telemetry`, `/ws/terminal` e proteção adicionada a `/api/rf/calc`.
- **Criptografia TP-Link GDPR (`tplink_api.py` web e CLI)**: chaves/IV AES gerados com `secrets`, suporte a múltiplos headers `Set-Cookie`, validação rigorosa de PKCS#7, serialização correta de `bool` (`"1"`/`"0"`) e bloqueio de retry automático em escritas `so` após falha de rede.

### Corrigido — Modem, Rádio, Cooler, Wi-Fi, Starlink, Anatel & SQLite
- **Parser `AT+ECELL` e RATs (`modem_service.py`, `cli/modem_at.py`)**: separação de `ACTIVE_RAT_NAMES` (incluindo `13: 5G NSA (EN-DC)`) e `ERAT_PREF_NAMES` (`21: 5G+4G+2G`), filtragem de sentinelas CA inativas `(0,0,0)` e `RSRP >= 0`, preservação de `SINR == 0.0`, `is_serving` estrito para vizinhas NR e fallback TR-181 sem mascarar células vizinhas.
- **Comandos `mobile_cli`, `AT+CRSM` e `AT+EFD`**: corrigidos os 9 subcomandos `sim`/`sms`/`voice` sem prefixo de módulo; substituído `AT+CRLA` por `AT+CRSM`; `set_apn_ia` com fallback seguro via `mobile_cli send_at_cmd`; `fast_trigger_pdn` sem `mipc_wan_cli`; default de Fast Dormancy corrigido para sintaxe 2 parâmetros (`2,1`).
- **Segurança térmica do cooler (`fan_service.py`, `app.py`)**: override de emergência em `>= 92 °C`, devolução automática do controle ao `thermal_engine` no shutdown do servidor, validação de curva térmica e reset de tacômetro após reboot.
- **Wi-Fi 6 (`wifi_service.py`, `WifiPage.tsx`)**: marcação não-destrutiva no `dmesg` (`/dev/kmsg`), mascaramento de `primaryPSK` na API (`has_password`), validação UTF-8 de SSID/senha, detecção de 5 GHz por banda e preservação de `channel` no Guard 160M.
- **Starlink D2D (`starlink_service.py`)**: banda LTE derivada do EARFCN alvo (sem forçar B7), restauração de `AT+CEMODE`, preservação de `got_ip`/`ipv4`/`attach_ms` (calculado uma única vez) ao encerrar passagem, persistência de `starlink_active` no SQLite e disparo de Fast PDN em thread separada sem bloquear `UbusListenerThread`.
- **Anatel (`anatel_service.py`, `db.py`)**: validação de UF antes da thread/wipe, limites de tamanho e bounds-checking no parser binário `ANATEL1`, regex `\bOI\b`/`\bTIM\b`, busca multi-banda (`n77/n78`), proteção contra `OverflowError` em buscas numéricas > 64-bit e ordenação SQL por proximidade em `estimate_serving_tower`.
- **SQLite & API (`db.py`, `app.py`)**: fechamento explícito de conexões (`@contextmanager`), `PRAGMA foreign_keys=ON`, `delete_preset`/`delete_session` com retorno `404`, `dl_kbps`/`ul_kbps` gravados e exportados no CSV, `clean_ubus` sem `killall ubus` e handlers globais de exceção (`400`/`502`/`504`/`500` JSON).

### Corrigido — Frontend React/TypeScript (MUI M3) & Build
- **Restaurado `web/frontend/src/data/catalogs.ts` e corrigido `.gitignore`**: padrão `data/` ancorado para `/data/` (antes ocultava `web/frontend/src/data/` e quebrava `npm run build`); corrigidos PLMNs `72439` (Nextel/Claro), `72454` (Brisanet) e `72499` (Unifique); adicionados avisos `[RISCO 5G]` em `mipc_wan_cli --at_cmd`.
- **Ciclo de vida WebSocket e closures React (`AppContext.tsx`, `AppShell.tsx`, `AnatelPage.tsx`, `HardwarePage.tsx`)**: eliminado reconexão em cascata ao trocar idioma PT/EN, vazamento de timers ao desmontar, tratamento de fechamento `4401`, backoff exponencial, correção de Quick Jump para Engenharia, debounce/`AbortController` e ref de filtros no `moveend` do Leaflet, e inputs da curva do cooler não são mais sobrescritos a cada 2s.
- **Correções de UI/UX**: botão DTMF adicionado em `CommsPage`, opções `75%`/CH `0`/RTS em `WifiPage`, opções `2g`/`4g3g` e `120`/`240` SCS em `RadioPage`, validação estrita de `isApiSuccess`/`isModemError`, confirmação em ações destrutivas (`runSuite`, `airplane_on`, `MIPC Act/Deact`, AT expandido) e documentação sincronizada.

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
