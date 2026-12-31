> [!NOTE]
> **Arquitetura 100% Embarcada no NX620v:** o servidor **[`nx-router`](nx-router/README.md)** roda **exclusivamente dentro do NX620v** (`/data/nx-router/`, binário único Go ARM64 baseado e creditado no porte GPL-3.0 de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite)). O executável desktop fornecido nas **[Releases](https://github.com/londresarthur/nx620v-suite/releases/latest)** (`NX620v-Suite-Windows/macOS/Linux`) e o **app Android** só deixam de ser necessários após a 1ª execução **se você configurar o Boot Automático** ([`nx-acs`](nx-acs/README.md) ou convite) — nesse caso o modem desperta sozinho em todo boot e todo o uso diário (inclusive atualizações) ocorre direto no navegador responsivo em `http://192.168.1.1:8620` *(IP padrão de fábrica — use o IP LAN do seu roteador se tiver alterado)*. Sem Boot Automático (modo 100% offline), eles continuam necessários para acordar o painel sempre que o NX620v reiniciar. Detalhes em [`docs/explanation/arquitetura-nx-router-e-acs.md`](docs/explanation/arquitetura-nx-router-e-acs.md).

# nx620v-suite

Suíte embarcada em Go, aplicativo Android cliente leve e CLI para controle de rádio, telemetria, Wi-Fi 6 (160 MHz E0), refrigeração, Speedtest, NetLoad, Mapa Anatel e acesso root no roteador **TP-Link NX620v** (plataforma MediaTek MT6890/T750 + módulo Quectel RG500L-EU + dois rádios MediaTek MT7915).

O firmware original (BBA 3.0) esconde ou limita boa parte do que o hardware entrega: o cell lock 4G pela interface web exige PCI obrigatório, o Wi-Fi 5 GHz fica travado em 80 MHz apesar do MT7915 suportar 160 MHz, a ventoinha interna só dispara em temperaturas altas e o baseband não expõe telemetria fina de cadeias RX, CA, AMBR ou eventos `ubus`. Este projeto roda o servidor completo em um **binário Go único (`nx-router`) direto na partição `/data` do NX620v**, acompanhado pelo executável multiplataforma nas **[Releases](https://github.com/londresarthur/nx620v-suite/releases/latest)** (`NX620v-Suite-Windows/macOS/Linux`, que faz a instalação inicial e o gatilho offline em um único arquivo), pelo servidor PQC opcional **`nx-acs`** (boot autônomo sob CGNAT), pelo **app Android opcional** (`android/`) e pela **CLI sem dependências externas** (`cli/`).

## O que funciona hoje

- **Lock 4G por EARFCN sem PCI**: trava a portadora direto no baseband via `AT+EMMCHLCK=1,7,0,<EARFCN>,,3`, contornando a validação da Web UI (`DEV2_LTE_4G_CELL_LOCK`). Também suporta lock 3G por UARFCN, 5G SA via TR-181 e máscaras de banda `AT+EPBSEH`.
- **Starlink Direct-to-Cell (EARFCN 3425 / PLMN 72435)**: fluxo pensado para passagens curtas de satélite — pausa o `mobiledog`, ajusta o Initial Attach APN para IPv4-only, monitora `ubus` (`ril.unsol.nw.data`) para acionar `modem_pdn start` imediatamente no registro e registra cada passagem em SQLite.
- **Wi-Fi 6 (dois MT7915 dedicados)**: leitura via `DEV2_WIFI_RADIO` e gravação persistente via `DEV2_ADT_WIFI_COMMON` (SSID, senha, segurança, canal, largura, potência, país), ajustes ao vivo via `iwpriv set` (OFDMA, beamforming, TWT, BSS color, país), scanner de espectro (`get_site_survey`), **ativação de 160 MHz em 5 GHz 100% em RAM com DFS legal (padrão Canal 36 / `cen50`)** usando o novo **destravamento `E0`** (1 único ciclo de CAC DFS legal ~65 s + ~6,7 s de injeção de LUT DPD Identidade e Flatness Unitária sintéticas via módulo `.ko` em RAM com guarda composta de 6 palavras DLM + build N9 + SHA-256 do `mt_wifi.ko`, **zero escrita na flash**, fallback automático para primer `T4`, entregando **`~1,35–1,47 Gbps`** em LAN com `0,11–0,57% PER` em `2S-MCS10/11`), **watchdog pós-reboot** (`Guard 160M`), **Speedtest LAN integrado (`PC ↔ NX620v`)** em RAM (`nx_speedd` v3.2 ARM64 `sendfile`/GSO + cliente TCP 8 fluxos) e **exportação de diagnóstico Wi-Fi v2 em 1 clique** (`.json` sanitizado com timeline de MCS, CPU por núcleo, registradores HW e RSSI dos dois lados).
- **Controle da ventoinha (cooler)**: controle manual nas 4 marchas reais (`/lib/fan_speed` / `/proc/tp_led`), curva térmica automática com histerese baseada no pico dos 24 sensores (SoC, modems 4G/5G, PAs, Wi-Fi 2.4/5G), override térmico de emergência (≥ 92 °C) e retorno automático ao `thermal_engine` de fábrica no shutdown.
- **Privacidade e bloqueio de atualizações automáticas**: desativa em um clique TR-069/CWMP (`DEV2_MANAGEMENT_SERVER`), checagem e upgrade forçado (`FW_CHECK`, `FW_AUTO_UPGRADE`, `FW_FORCE_UPGRADE`), `DEV2_BULKDATA` e pausa (`SIGSTOP`) os daemons `cwmp`, `obuspa`, `cloud-brd`, `cloud_client`, `cloud_https` e `qoeStatisticsHandler` — salvando snapshot local para reverter tudo com um botão ao lado.
- **Acesso root e menu completo de engenharia**: terminal root embutido (`xterm.js` conectado direto ao shell local BusyBox `ash` no próprio `nx-router`), governor de CPU (`500–2000 MHz`), switch Realtek RTL8367S, HWNAT offload, chaveamento de antena interna/externa (`/proc/tp_lte_ant_switch`), sessões PDN/RRC, captura `.pcap` (`tcpdump`), e **autocompletar exaustivo** cobrindo todos os 300+ comandos `AT+CLAC` + `ql_ril_service` + `atcid`, todos os 44 comandos `mipc_wan_cli`, todos os 74 comandos `mobile_cli`, `ubus`, `iwpriv`, `hwnat`, `ethtool`, `tc`, `iptables`, `nvram_test` e `shell` SoC/root (incluindo comandos destrutivos/NVRAM marcados com `[PERIGO]`).
- **Mapa Anatel Licenciamento**: sincronização local em SQLite das ERBs oficiais por UF ou Brasil inteiro (usando o dataset publicado pelo projeto `amorim/efira`), filtros por operadora/tecnologia/banda/Massive MIMO e estimativa da estação servidora.
- **Speedtest integrado (aba dedicada com 2 blocos + histórico SQLite)**:
  - **WAN — Modem Quectel (Ookla Speedtest CLI `aarch64` em `/data/nx620v/`)**: instala sob demanda (SHA-256 verificado + aceite explícito EULA/GDPR + `cacert.pem`, fora do Git) e roda direto dentro do NX620v preso à interface celular ativa (`ccmni*`), eliminando gargalos de Wi-Fi/PC, com streaming ao vivo, autocomplete de servidores próximos + catálogo CSV completo, link oficial `speedtest.net/result/...` e snapshot RF correlacionado.
  - **LAN — Wi-Fi (`nx_speedd` em RAM `PC ↔ NX620v`)**: rajada TCP multi-fluxo com curva ao vivo, seletor `5 GHz (rai0)` / `2.4 GHz (ra0)`, TX/RX PER, B/MPDU e MCS/RSSI.
  - **Boost automático**: trava CPU em **2,0 GHz (`performance`)** e ventoinha em **TURBO (100%)** durante qualquer teste WAN ou LAN, restaurando o estado anterior ao finalizar ou cancelar, com histórico persistente e exportação CSV/JSON.
- **Gestão de eSIM (eUICC removível)**: leitura de EID, memória livre e lista de perfis, troca de perfil ativo, edição de apelido, exclusão de perfis desativados, download de perfis (código de ativação ou QR) e envio de avisos à operadora rodando **nativamente em Go (`euicc-go`)** dentro do `nx-router` via `AT+CCHO`/`AT+CGLA` — sem `lpac` externo (requer cartão eUICC removível na bandeja do SIM; detalhes em [`docs/explanation/gestao-esim-euicc.md`](docs/explanation/gestao-esim-euicc.md)).
- **Bot do Telegram (aba dedicada, português e inglês)**: consulta sinal, temperatura, consumo e SMS, avisa sobre quedas, reinícios e calor, e troca eSIM, modo ou bandas com confirmação e retorno automático se a internet não voltar. Atende só o dono, usa apenas conexões de saída (funciona sob CGNAT) e exige PIN no painel para vincular. Vem desligado (detalhes em [`docs/how-to/bot-telegram.md`](docs/how-to/bot-telegram.md)).
- **Telefone (aba dedicada, experimental)**: registra a linha do chip na operadora, por VoLTE (recomendado) ou VoWiFi (reserva opcional), e a entrega como ramal SIP para um aplicativo no celular. Usa programas à parte ([nx620v-phone](https://github.com/diogosilvan/nx620v-phone), AGPL-3.0), baixados só se você pedir. Testado em poucas redes do Brasil. Não serve para emergências.

> **Aviso importante sobre Wi-Fi 160 MHz e posicionamento físico do modem (em desenvolvimento):**
> O modo **160 MHz (2×2)** no NX620v já atinge `~1,35–1,47 Gbps` (`< 1% PER` em `2S-MCS10/11`) no **Canal 36 (`cen50`)**, mas **essa frente ainda precisa ser trabalhada e refinada**:
> - **Distância mínima:** evite deixar o notebook/cliente colado ao roteador (`< 80 cm`, RSSI do cliente `> -25 dBm`), pois a saturação do receptor derruba `1024-QAM (MCS10/11)`.
> - **Orientação física:** em 160 MHz 2×2 (dois sintetizadores de 80 MHz sobre 2 pares de antenas), a orientação física do modem e o ângulo da tampa/antena do cliente alteram diretamente o condicionamento do canal MIMO e podem fazer o PER de `MCS10/11` variar de `< 0,5%` a `> 80%` no mesmo RSSI. Se notar instabilidade, gire o roteador ou afaste para `~1–2 m`, ou mantenha `80 MHz (4×4)`.
> - **O que já foi revalidado e o que ainda falta trabalhar:** revalidação fora da saturação em posição desfavorável (`P07`) já confirmou **5/5 boots determinísticos** alterando apenas `e2p[0x197]=0x00` (`eTSSI` OFF) em RAM, preservando `0x52` e `DisableCalFree=0` de fábrica (trims individuais de eFuse de cada unidade) e mantendo `TxBurst=0` (metade do PER em `2S-M10` e melhor coexistência co-canal). Ainda faltam testes com outros chipsets de clientes além de Intel AX210/AX1650i e investigação do comportamento pós-CAC no bloco alto (`CH 100 / cen114`). Veja detalhes comprovados em [`docs/how-to/wifi-160mhz-mt7915.md`](docs/how-to/wifi-160mhz-mt7915.md).

## Hardware de referência

- **Roteador**: TP-Link NX620v v1.0 (firmware de fábrica série `1.3.0`)
- **SoC / Linux**: MediaTek MT6890 (T750), ARMv8 4-core até 2.0 GHz, kernel `4.19.205 aarch64`, 642 MB RAM
- **Modem**: Quectel RG500L-EU (baseband MTK T750)
- **Wi-Fi**: 2× MediaTek MT7915 dedicados em PCIe (`ra0` 2.4 GHz + `rai0` 5 GHz, `DBDC_MODE=0`)
- **Ethernet**: Switch Realtek RTL8367S + PHY 2.5G RTL8221

## Estrutura do repositório

```text
nx620v-suite/
├── nx-router/          # Servidor único Go ARM64 embarcado no NX620v (/data/nx-router/)
├── nx-wake/            # Código-fonte do executável desktop das Releases (NX620v-Suite-Windows/macOS/Linux)
├── nx-acs/             # Servidor opcional trigger-only PQC Zero-Trust (nx-edge DMZ + nx-core cofre + nx-admin)
├── android/            # App Android nativo Jetpack Compose + M3 (opcional: thin-client HTTPS/WS + bootstrap LAN)
├── web/                # Frontend React/TypeScript/MUI M3 (bundle estático em web/static/ embutido no nx-router)
├── pages/              # Portal estático zero-backend no GitHub Pages (links clicáveis de convite #t=...)
├── cli/                # Suíte CLI Python opcional (stdlib pura, sem dependências externas)
├── tools/              # Ferramentas C/kernel (nx_netload, nx_speedd, nx_precal_kmod, wifi_bench)
├── docs/               # Documentação organizada em Diátaxis
├── iniciar-suite.bat   # Atalho Windows para executar o NX620v-Suite e abrir http://192.168.1.1:8620
├── CHANGELOG.md        # Histórico detalhado de alterações por versão
├── .env.example        # Modelo opcional para uso com cli/ ou executável desktop (credenciais nunca vão pro Git)
└── LICENSE             # GNU GPL-3.0
```

## Instalação rápida

### 1. Instalar, acordar e atualizar o painel no NX620v (zero Python)

- **Instalação inicial — PC (Windows / macOS / Linux) ou Android (apenas 1ª execução):**
  - **Pelo PC:** baixe nas Releases o executável do seu sistema (**`NX620v-Suite-Windows-x64.exe`** / `arm64.exe`, **`NX620v-Suite-macOS-arm64`** / `x64` ou **`NX620v-Suite-Linux-x64`** / `arm64`) — ou no Windows dê duplo clique em `iniciar-suite.bat`. Na **1ª execução**, ele baixa a última release ARM64 com verificação **SHA-256**, instala atomicamente em `/data/nx-router/`, aplica *seed* automático de `admin_pass` e abre `http://192.168.1.1:8620` (`--https` opcional; `--file ./nx-router-linux-arm64` para instalação offline).
  - **Pelo celular Android (opcional):** instale o APK `nx620v-suite-v2.0.0-release.apk` e toque em **Acordar pela LAN** para fazer a mesma instalação inicial sem precisar de PC.
- **Uso diário — direto no navegador:**
  - Após instalado no roteador, basta abrir **`http://192.168.1.1:8620`** *(onde `192.168.1.1` é o IP padrão de fábrica — use o IP LAN do seu NX620v se você o tiver alterado)* em qualquer navegador (Android, iPhone/iOS, Windows, macOS ou Linux — pode inclusive fixar na Tela Inicial do celular). O layout adapta-se automaticamente ao celular com barra inferior Material 3, menu lateral e todos os recursos completos.
  - **Com Boot Automático configurado:** o executável desktop e o app Android tornam-se **totalmente desnecessários após a 1ª execução** (o modem desperta sozinho em todo boot e o próprio `nx-router` gerencia suas atualizações futuras pela Web).
  - **Sem Boot Automático (modo 100% offline):** o executável desktop ou o app Android continua necessário para re-acordar o painel sempre que o NX620v reiniciar.
- **Atualizações standalone pelo próprio NX620v:**
  - O `nx-router` verifica novas releases periodicamente em segundo plano e notifica no painel Web (**Configurações → Atualizações do painel**) e no app Android (**Aplicativo → Painel no Roteador**), com **atualização em 1 clique**, opção **Aplicar atualizações automaticamente** (`OFF` por padrão) e **Reverter versão anterior** (`rollback` atômico para `nx-router.old`).
- **Avançado — Boot 100% autônomo sob CGNAT (`nx-acs`):**
  - Quem quiser que o modem desperte sozinho após quedas de energia mesmo atrás de CGNAT pode **clicar em um link universal de convite** (`https://londresarthur.github.io/nx620v-suite/enroll/#t=...`, clicável no WhatsApp/Telegram com escolha entre App Android ou Painel Web, mantendo o ticket 100% local no fragmento `#t=`) emitido por um servidor de confiança — a senha Superadmin é cifrada localmente com HPKE pós-quântico no próprio roteador, com *Kill Switch* e **auto-reparo automático de mudança de IP LAN** — **ou** subir seu próprio servidor (`nx-edge` + `nx-core` + `nx-admin`) usando a trilha de releases separada `nx-acs-v*` e o guia [`docs/how-to/servidor-nx-acs-self-hosted.md`](docs/how-to/servidor-nx-acs-self-hosted.md).
- **Compilar do código-fonte (desenvolvimento):**
  ```powershell
  cd web/frontend; npm install; npm run build
  cd ../../nx-router; go run ./tools/pack
  $env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="arm64"
  go build -trimpath -ldflags="-s -w" -o dist/nx-router-linux-arm64 .
  ```

### 2. Usar a CLI opcional no terminal

A CLI em `cli/` usa apenas a biblioteca padrão do Python 3.10+ (opcionalmente lendo `NX620V_HOST` e `NX620V_ADMIN_PASS` de um arquivo `.env` copiado de `.env.example`, que está no `.gitignore`):

```powershell
python cli/nx620v_suite.py status
python cli/nx620v_suite.py lock-earfcn 3425
python cli/nx620v_suite.py unlock --rat 5g
python cli/nx620v_suite.py wifi-160 --channel 36
python cli/nx620v_suite.py wifi-160 --status
python cli/nx620v_suite.py wifi-speedtest --secs 5
python cli/nx620v_suite.py wan-speedtest --install --accept-license
python cli/nx620v_suite.py wan-speedtest --accept-license
python cli/nx620v_suite.py wifi-diag --lan-speedtest
```

## Documentação

A documentação completa fica em [`docs/`](docs/index.md), dividida no modelo **Diátaxis**:

- **Tutoriais**: [Primeiros passos](docs/tutorials/primeiros-passos.md)
- **Guias práticos (How-to)**:
  - [Travar EARFCN 4G sem PCI](docs/how-to/earfcn-lock-sem-pci.md)
  - [Configurar Starlink D2D com Turbo Attach](docs/how-to/starlink-d2d-turbo-attach.md)
  - [Ativar 160 MHz no Wi-Fi 5 GHz (MT7915)](docs/how-to/wifi-160mhz-mt7915.md)
  - [Controlar a ventoinha e criar curva térmica](docs/how-to/controle-ventoinha.md)
  - [Desativar telemetria externa e atualizações automáticas](docs/how-to/desativar-telemetria-e-updates.md)
  - [Acesso root via SSH e terminal web](docs/how-to/acesso-root-ssh-terminal.md)
  - [Controlar o roteador pelo Telegram / Telegram bot](docs/how-to/bot-telegram.md)
  - [Telefone: VoLTE e VoWiFi / Phone: VoLTE and VoWiFi](docs/how-to/vowifi.md)
  - [Implantar o servidor `nx-acs` self-hosted (boot automático sob CGNAT)](docs/how-to/servidor-nx-acs-self-hosted.md)
- **Referência**:
  - [Catálogo de suítes e comandos embarcados](docs/reference/suites-e-comandos.md)
  - [Endpoints HTTP e WebSocket do `nx-router`](docs/reference/api-http-endpoints.md)
  - [Mapa de hardware, `/proc`, `/sys`, sensores e MTD](docs/reference/hardware-proc-sysfs.md)
- **Explicação técnica**:
  - [Arquitetura embarcada (`nx-router` Go + `nx-acs` PQC + Android Thin-Client)](docs/explanation/arquitetura-nx-router-e-acs.md)
  - [Arquitetura do NX620v e descobertas de engenharia reversa](docs/explanation/arquitetura-e-engenharia-reversa.md)
  - [Protocolo TR-181 (`/cgi_gdpr?9`) e caminho até o baseband](docs/explanation/protocolo-tr181-e-baseband.md)
  - [Gestão de eSIM (eUICC) no NX620v](docs/explanation/gestao-esim-euicc.md)
- **Histórico**: [CHANGELOG.md](CHANGELOG.md)

## Aviso legal e isenção de responsabilidade

Este projeto é distribuído para fins de estudo, pesquisa técnica e uso em bancada sob responsabilidade integral de quem o executa. Por expor comandos de baixo nível — incluindo escrita em NVRAM (`AT+EMMCHLCK`, `AT+EPBSEH`, `AT+ESBP`, `AT+ECFGSET`, `nvram_test`), acesso root direto (`devmem`, controle manual de ventoinha/CPU), bypass de 160 MHz em faixas DFS e modos de diagnóstico RF (`AT+ERFTX`, `ATE`) — o uso incorreto pode causar **dano físico permanente ao hardware (como queima do PA sem carga de 50 Ohm ou sobreaquecimento), *brick* irreversível, perda de garantia, interferência prejudicial em terceiros ou infrações regulatórias** perante a Anatel ou autoridades equivalentes.

O software é fornecido **"no estado em que se encontra" (AS IS)**, sem garantias de qualquer natureza. O autor não se responsabiliza por danos ao equipamento, efeitos de exposição a radiofrequência, interferências, multas, fiscalizações ou quaisquer consequências diretas ou indiretas decorrentes do uso desta ferramenta. Não há vínculo com TP-Link, MediaTek, Quectel, Realtek, Anatel, SpaceX/Starlink ou operadoras.

Leia o termo completo em **[DISCLAIMER.md](DISCLAIMER.md)** antes de utilizar o projeto.

> **Lembrete técnico crítico**: nunca leia `/proc/rtl8367s/reset` pelo terminal root — um simples `cat` nesse nó reinicia o switch Ethernet e pode derrubar ou reiniciar o roteador.

## Licença

Distribuído sob licença **GNU GPL-3.0**. Veja [LICENSE](LICENSE).
