Suíte 100% embarcada em Go no TP-Link NX620v — executável desktop Windows/macOS/Linux corrigido (digitação de senha com `*`, pausa ao abrir por duplo clique, recuperação automática de HTTP 415 e config salvo somente após autenticar), relatório Wi-Fi 160 MHz / ABI E0 (.md) e Boot Automático pós-quântico.

## Novidades da v2.0.8 — Correções no Executável Desktop (`NX620v-Suite` Windows / macOS / Linux)

- **Digitação de senha `/superadmin` visível com `*`:** substituída a leitura silenciosa sem eco por entrada mascarada com `*` (suporte completo a Backspace, Ctrl+C e colagem no console do Windows, macOS e Linux), evitando a falsa impressão de campo travado ao digitar a senha.
- **Fim do fechamento instantâneo no Windows (duplo clique):** ao abrir `NX620v-Suite-Windows-x64.exe` / `arm64.exe` diretamente pelo Explorer, o console agora detecta janela própria (`GetConsoleProcessList`) e aguarda `Enter` em caso de erro para que a mensagem possa ser lida (sem impactar execuções via terminal ou script).
- **Configuração salva somente após sucesso + retry interativo:** o `config.json` só é oferecido para gravação depois de a autenticação e inicialização funcionarem. Se houver uma senha salva inválida de tentativas anteriores, ela é descartada automaticamente e o usuário pode redigitar na mesma janela (até 3 tentativas).
- **Recuperação automática de conflito de sessão web (HTTP `415`):** se a página oficial do roteador (`http://192.168.1.1`) estiver aberta no navegador durante a ativação do SSH local via GDPR, o launcher tenta logout automático da sessão anterior antes de reportar conflito.

## Novidades da v2.0.7 — Relatório Técnico Wi-Fi 160 MHz / E0-T4 (`.md`) & Speedtest LAN Nativo

- **Relatório técnico completo (`.md`) ao clicar no badge E0/T4/80 MHz (Web Desktop, Mobile iOS/Android e App Android):**
  - Novo endpoint `GET /api/wifi/debug-report.md` no `nx-router`, 100% sanitizado (redige automaticamente MACs, SSIDs, senhas/PSKs e IPs públicos).
  - **Triagem automática de gargalos > 1 Gbps:** identifica largura negociada por cada cliente (`160M` vs `80M`), streams (`2S` vs `1S`), RSSI/desequilíbrio de antenas, TX PER%, ocupação do canal, DFS `RDMode`, temperatura, `HWNAT`, otimizações MAC, `tx_dropped` e motivo exato caso o E0 caia em fallback `T4` (`e0_fallback_reason`).
  - **Extrator ELF64 nativo de `mt_wifi.ko` em Go:** extrai diretamente do roteador `vermagic`, layout de `struct module`, `ref_sha256`/`ref_md5`, `n9_build_date` e os 16 CRCs de `__versions` em um bloco JSON pronto no `.md`, facilitando o suporte futuro a outros firmwares sem precisar de SSH ou Python.
  - **Multiplataforma:** baixa direto no navegador (Desktop/Mobile) e, no App Android, salva em **Downloads** e abre o **Share Sheet nativo** (Telegram/WhatsApp/GitHub).
- **Daemon nativo `nx_speedd` corrigido no `nx-router` (`POST /api/speedtest/lan/daemon`):** corrigida a passagem de argumentos posicionais (`<porta> <ip_br0> 180`) com *bind* restrito à LAN `br0` (+50–60 Mbps sobre HTTP Go, > 1,14 Gbps em Wi-Fi 6 160 MHz).
- **Boot Automático (`160 MHz` + `Live TxP`):** reaplica automaticamente a potência 5 GHz customizada após a conclusão do `apply160` (evitando reset para 100% no bounce de `rai0`).
- **Correções no App Android (aba Wi-Fi):** corrigido rótulo `E1/T4` → `E0/T4`, mapeamento de `cen_ch`, `e0_primed`, `e0_primed_blocks`, `e0_fallback_reason` e `e2p_52/190/197`.

## Novidades da v2.0.6 — Módulo E0 (Wi-Fi 160 MHz) Restaurado no Git e nas Releases

- **Módulo kernel E0 (`nx_precal_bridge.ko` + `nx_precal_abi.json`) incluído de forma obrigatória:** nas versões `v2.0.0`–`v2.0.5`, o empacotador buscava os artefatos E0 apenas em `data/precal/` (ignorado pelo `.gitignore`), fazendo as releases compiladas no GitHub Actions caírem sempre no fallback `T4`. Agora o ABI genérico (`4.19.205`) e o módulo E0 compilado sem símbolos de debug (`-g0`, recompilado da fonte `nx_precal_bridge.c` no GitHub Actions) são embutidos obrigatoriamente em `nx-router-linux-arm64`, com verificação ELF/CRC e teste unitário automatizado no CI.
- **Auditoria de integridade e sanitização do repositório:** removida referência residual de MAC em teste de bancada (`tools/wifi_bench/test_suite.py`), removidos caminhos locais DWARF do builder de módulos (`build_kmod.py`), sincronizado `web/static/` no git com o frontend mais recente e alinhada a versão `2.0.6` entre `nx-router`, `nx-wake` e o app Android.

## Novidades da v2.0.5 — Fluxo de Enroll Resiliente em 2 Fases & Pre-flight Local

- **Validação local (pre-flight) antes de tocar no servidor:** ao ativar um convite de Boot Automático, o `nx-router` agora testa localmente a senha `/superadmin` e a leitura de `DEV2_IPSEC_CFG` e `DEV2_MANAGEMENT_SERVER` antes de salvar a senha ou contatar o servidor de convite — evitando queimar convites de uso único por senha incorreta.
- **Logout automático da web stock do NX620v no enroll:** se a sessão `/superadmin` estiver ocupada (HTTP `415` ou navegador aberto na página oficial), o fluxo de enroll limpa a sessão anterior via GDPR (`/cgi/logout` + `/cgi/getBusy`), conclui a configuração e encerra a sessão com logout limpo ao finalizar.
- **Cadastro em 2 fases (`pending` → `confirmed`) + rollback automático:** em conjunto com o `nx-acs` `v2.0.1-pqc`, o convite só é consumido após a confirmação de que o IPSec/TR-069 foi aplicado com sucesso no roteador (`POST /v1/enroll/confirm`, com fallback em `sa-up`/`inform`). Se a aplicação local falhar, o `nx-router` exibe o `errorcode` real do firmware e cancela a reserva automaticamente no servidor, mantendo o convite reutilizável.

## Novidades da v2.0.4 — Reaplicação Automática no Boot & Portal de Convite

- **Reaplicação automática das configurações pessoais no boot (com Boot Automático ativo):** ao reiniciar ou voltar de queda de energia, o `nx-router` agora reaplica automaticamente Wi-Fi 160 MHz, Cooler, CPU Governor, HWNAT, LEDs, Privacidade, MIMO e capacidades 5G/4G salvas — sem exigir abrir a página web para confirmar.
  - **Ativado por padrão** inclusive para quem já possuía Boot Automático configurado.
  - Pode ser desativado logo após ativar o convite ou a qualquer momento em **Configurações → Boot Automático** (Web) e **Aplicativo → Boot Automático** (Android).
- **Portal de convite no GitHub Pages (`enroll/`):** adicionado aviso em destaque lembrando que o dispositivo precisa estar conectado ao Wi-Fi ou cabo do NX620v para concluir a ativação.

## Novidades da v2.0.3 — App Android 1:1 com a Web & Tema Claro/Escuro

- **Botão de Tema Claro/Escuro no topo do menu lateral do app Android:** alternância instantânea entre tema claro e escuro com a mesma paleta Material 3, superfícies tonais e cartões delineados da interface Web.
- **Paridade completa na Visão Geral e Menu Lateral:** chips rápidos de status no menu (Trava, Térmico, Boot X/Y), gravação de sessões RF, cartões de Wi-Fi 2.4/5 GHz com sparkline, grade visual Portas & WAN com RX/TX e histograma de tráfego, controles rápidos de Cooler em 1 toque (`OFF/LOW/MID/TURBO/Curva/Auto`), gráfico alternável **RF ↔ Térmico**, linha do tempo de **Rank Index & Modulação** e estimativa de torres.
- **Nova aba nativa Mapa Anatel no Android:** sincronização da base no roteador por UF/Brasil, coordenadas da antena, filtros avançados (operadora, 5G/4G/3G, banda, Massive MIMO), radar azimutal com setores e abertura direta no Maps.
- **Tradução e acabamento unificados em Português (PT-BR)** em todas as telas do app Android.

## Novidades da v2.0.2 — Envio Ultrarrápido (ZIP + SCP) & Confirmação TLS no Android

- **Envio até ~40× mais rápido na 1ª instalação (PC e Android):** o instalador desktop (`nx-wake`) e o app Android agora comprimem o binário `nx-router` em memória (ZIP) e transferem em fluxo binário nativo via `scp -t` sobre a mesma sessão SSH, com barra/percentual em tempo real e validação obrigatória de `SHA-256` (de ~1–2 min para **~3 segundos** no NX620v, com fallback automático).
- **Pop-up de confirmação de certificado TLS no Android:** quando o certificado HTTPS do NX620v muda após reinstalação limpa ou reset do roteador, o app Android agora exibe um diálogo **Certificado TLS alterado** com os fingerprints SHA-256 (anterior e novo) permitindo confirmar **Limpar TLS e reconectar** em 1 toque — mantendo a proteção TOFU contra interceptação. Ao reinstalar do zero pelo próprio app, o pin anterior é atualizado automaticamente.

## Novidades da v2.0.1 — Blindagem LAN no NX620v & Web Mobile Material 3

- **Blindagem LAN em 4 camadas no NX620v (`nx-router`):**
  1. `bind()` estrito no IPv4 de `br0` + `127.0.0.1` (nunca `0.0.0.0` nem WAN IPv6).
  2. **`SO_BINDTODEVICE("br0")` / `SO_BINDTODEVICE("lo")`** no socket TCP, eliminando o modelo *weak host* do Linux.
  3. **Chains de firewall dedicadas no kernel (`iptables` `NX_ROUTER_GUARD` + `ip6tables` `NX_ROUTER_GUARD6`):** descartam silenciosamente (`DROP`, 0 bytes) qualquer pacote para a porta `:8620` vindo de fora de `br0`/`lo` (WAN IPv4/IPv6, `ccmni*`, Ethernet WAN ou túnel IPSec), com limpeza automática ao encerrar.
  4. **Guarda de origem LAN + proteção contra DNS Rebinding** na camada HTTP (bloqueia IPs públicos, o IP remoto de gerência IPSec e cabeçalhos `Host` externos).
- **Interface Web Mobile Material 3:** barra superior compacta de 1 linha, barra de navegação inferior fixa no celular (Android/iOS) e meta tags de Web App.
- **Descoberta do Boot Automático & Convite via Telegram (`@rfsystems`):** aviso opcional ao entrar sem Boot Automático ativo (com *Lembrar depois* / *Não mostrar novamente*) e botão permanente nas Configurações (Web) e aba Aplicativo (Android) para solicitar convite diretamente no Telegram com mensagem pré-preenchida ou acessar o guia self-hosted.

## Arquitetura da v2.0.x — Suíte 100% Embarcada no NX620v

A série **v2.0** substitui completamente o antigo backend Python no PC por um **binário único em Go (`nx-router`)** rodando diretamente dentro da partição `/data` do TP-Link NX620v, com **100% de paridade de recursos** e interface Web responsiva para celular (Android/iOS) e PC.

> [!IMPORTANT]
> **Apps opcionais com Boot Automático:** o executável desktop (**Windows / macOS / Linux**) e o **app Android** só se tornam desnecessários após a 1ª execução **se você configurar o Boot Automático** — nesse caso, o NX620v desperta sozinho em todo boot (mesmo sob CGNAT) e todo o uso diário e futuras atualizações acontecem direto no navegador em `http://192.168.1.1:8620` *(IP padrão de fábrica — use o IP LAN configurado no seu roteador se tiver alterado)*. Caso prefira ficar no **modo 100% offline** (sem Boot Automático), o executável desktop ou o app Android continua necessário para acordar o painel sempre que o roteador reiniciar.

### O que está incluído no binário embarcado (`nx-router`)
- **Monitoramento e controle completo de Rádio 5G/4G:** RSRP/RSRQ/SINR reais, agregação CA/EN-DC, trava de bandas/EARFCN/NR-ARFCN/PCI, Capacidades Avançadas 5G/4G (`AT+ESBP`), Starlink D2D, eSIM (`euicc-go` nativo) e SIM/SMS/Voz/USSD.
- **Paridade completa embarcada:**
  - **Speedtest WAN + LAN:** Ookla CLI local, teste LAN multi-stream no navegador e daemon `nx_speedd` + histórico SQLite.
  - **NetLoad em RAM (`nx_netload`):** 0 bytes escritos em flash, 63 servidores em 5 regiões e controle compartilhado Web ↔ Android.
  - **Wi-Fi 160 MHz + Calibração E0 (`nx_precal_bridge.ko`):** guarda fail-safe composta e controle fino de potência/canais.
  - **Mapa Anatel sob demanda:** banco SQLite extraído sob demanda em `/data/nx-router/nx-data.db` com verificação automática de espaço livre.
- **Segurança, UX e sincronização na LAN:**
  - **Dual HTTP + HTTPS na porta `:8620`** restrito à LAN (`br0` + `127.0.0.1`), com certificado ECDSA P-256 persistente e **PIN opcional** (PBKDF2-SHA256).
  - **Sincronização em tempo real Web ↔ Android** via WebSocket e indicador nativo no **LED Phone** enquanto a suíte está ativa.
  - **Auto-atualização standalone no próprio roteador** com verificação obrigatória de SHA-256, cabeçalho ELF ARM64, rollback atômico e toggle **Aplicar atualizações automaticamente** (desligado por padrão).
  - **Boot Automático opcional via convite zero-knowledge (HPKE pós-quântico)** ou servidor self-hosted (`nx-acs`), com **Kill Switch** e auto-reparo de mudança de IP LAN.

## Como instalar e usar (sem Python, 1 clique)

### 1. Instalação inicial (PC ou Android — escolha apenas um)
- **Computador (Windows / macOS / Linux):** baixe o executável da sua plataforma nos **Assets** abaixo (`NX620v-Suite-Windows-x64.exe` / `arm64.exe`, `NX620v-Suite-macOS-arm64` / `x64` ou `NX620v-Suite-Linux-x64` / `arm64`). Na primeira execução conectado à rede do NX620v, ele detecta o IP LAN do roteador (padrão `192.168.1.1`), baixa o `nx-router-linux-arm64` verificado por SHA-256, instala em `/data/nx-router/`, inicia o painel e abre `http://<IP-do-roteador>:8620` (`http://192.168.1.1:8620` no IP padrão).
- **Celular Android (opcional):** baixe `nx620v-suite-v2.0.8-release.apk` e toque em **Acordar pela LAN** para fazer a instalação inicial direto do celular, sem precisar de PC.

### 2. Uso diário — 100% pelo navegador
- Após a instalação inicial, **todo o uso acontece direto no navegador** em `http://192.168.1.1:8620` *(IP padrão de fábrica — ou `http://<IP-do-roteador>:8620`, caso você tenha alterado o IP LAN do NX620v)*, com layout Material 3 responsivo com barra inferior no celular Android/iPhone e painel completo no desktop — inclusive atualizações futuras do próprio `nx-router` em 1 clique.
- **Se você configurar o Boot Automático** (via convite ou `nx-acs` self-hosted), o executável desktop e o app Android tornam-se **totalmente desnecessários após a 1ª instalação**, pois o NX620v desperta sozinho a cada boot.
- **Sem Boot Automático (modo 100% offline):** enquanto o roteador estiver ligado, tudo continua rodando no navegador, mas o executável desktop ou o app Android continua necessário para re-acordar o painel sempre que o NX620v reiniciar.

*(Operadores que desejarem hospedar o servidor opcional de boot automático sob CGNAT encontram os binários e guia separados na release `nx-acs-v*`.)*

**Não exponha a porta `8620` à internet.**

## Aviso de responsabilidade, Créditos e Licença

> [!CAUTION]
> **USE POR SUA CONTA E RISCO.** Este programa é experimental, não oficial e fornecido **sem nenhuma garantia**. Ele roda como `root` no seu roteador e altera modem, Wi-Fi, ventoinha e eSIM. Os autores não assumem nenhuma responsabilidade por danos ao aparelho, perda de garantia, bloqueio de linha, perda de perfis eSIM ou descumprimento de regras da operadora/Anatel. Sem vínculo com TP-Link, Quectel, MediaTek ou operadoras (seções 15 e 16 da GNU GPL 3.0).

GNU GPL 3.0. Base do porte Go embarcado derivada e creditada a [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite). Componentes de terceiros estão listados em `THIRD_PARTY_LICENSES.txt`. Todos os binários desta release são compilados pelo GitHub Actions diretamente a partir do código desta tag e acompanhados de `SHA256SUMS.txt`.
