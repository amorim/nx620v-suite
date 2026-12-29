# Primeiros passos

Este tutorial vai do repositório (ou binários prontos nas Releases) até a interface web rodando diretamente no **NX620v** (`http://192.168.1.1:8620`, com HTTPS dual ativo na mesma porta) com telemetria ao vivo, controle da ventoinha e terminal root na aba Engenharia.

A partir da **v2.0.0**, o servidor roda **exclusivamente dentro do NX620v** (`/data/nx-router/nx-router`). No PC e no celular, você usa clientes/gatilhos leves sem servidor Python local:
1. **Gatilho Offline no PC (`nx-wake`):** binário nativo para **Windows (`amd64/arm64`)**, **macOS (`arm64/amd64`)** e **Linux (`amd64/arm64`)** que acorda o `nx-router` no modem pela LAN (~4,7 s em boot frio / ~29 ms quando já ativo) e abre `http://192.168.1.1:8620` no navegador (`--https` opcional).
2. **App Android Thin-Client (`android/`):** interface nativa Jetpack Compose + Material 3 sobre `https://192.168.1.1:8620` (com *TOFU cert pinning* e gatilho offline em 1 toque pela LAN).
3. **Gatilho Automático na Nuvem (opcional — `nx-acs`):** para acordar o modem sozinho após qualquer reboot mesmo sob CGNAT 4G/5G, veja [`docs/how-to/servidor-nx-acs-self-hosted.md`](../how-to/servidor-nx-acs-self-hosted.md).

## 1. Instalar e abrir o painel na 1ª vez (Windows / macOS / Linux / Android — zero Python)

Você **não precisa** de Python nem de script separado para instalar o `nx-router` no roteador:

- **No PC (binário único universal):**
  - **Windows:** baixe `NX620v-Suite-Windows-x64.exe` (ou `arm64.exe`) nas Releases, ou dê duplo clique em **`iniciar-suite.bat`**.
  - **macOS / Linux:** baixe `NX620v-Suite-macOS-arm64` (Apple Silicon), `NX620v-Suite-macOS-x64` (Intel) ou `NX620v-Suite-Linux-x64` / `arm64` e execute.
  - No **1º uso**, o launcher detecta automaticamente o gateway do NX620v na LAN (`192.168.1.1`), pede a senha `/superadmin` (sem eco) e oferece salvar em `config.json` (`0600`).
  - Se `/data/nx-router/nx-router` ainda não existir no roteador, ele **baixa automaticamente a última release ARM64 verificada por SHA-256**, instala em `/data/nx-router/` (sem tocar no `rootfs` de fábrica) e abre `http://192.168.1.1:8620`. Para instalação offline a partir de arquivo local, passe `--file ./nx-router-linux-arm64`.
- **No celular (App Android — sem PC):**
  - Instale o APK `NX620v Suite`, informe a senha `/superadmin` em **Configurar** e toque em **Acordar pela LAN**. Se o `nx-router` não existir em `/data/nx-router/`, o próprio app baixa o binário verificado por SHA-256 e realiza a instalação inicial no roteador.

## 2. Uso diário e atualizações standalone do `nx-router`

- **Abertura diária:** basta executar `nx-wake` (ou abrir o app Android). Se o painel já estiver rodando no roteador, abre em **< 100 ms**; se o NX620v reiniciou, acorda em ~4,7 s.
- **Modo sentinela na LAN (opcional, sem nuvem):** `./nx-wake --watch` vigia `/healthz` e re-acorda o roteador automaticamente após qualquer reboot.
- **Atualizações standalone pelo próprio roteador:** o `nx-router` verifica novas releases no GitHub periodicamente e notifica no painel Web (**Configurações → Atualizações do painel**) e no app Android (**Aplicativo → Painel no Roteador**). Você pode atualizar em 1 clique (com verificação SHA-256, guarda de operações ativas e backup automático para rollback) ou ligar **Aplicar atualizações automaticamente** (desligado por padrão).

## 3. Conferir telemetria na Visão Geral

1. No primeiro acesso em `http://192.168.1.1:8620`, o assistente pergunta se você deseja definir um **PIN opcional** (PBKDF2-SHA256).
2. Em poucos segundos o indicador de WebSocket muda para **Ao vivo** exibindo **Celular 5G/4G + CA**, **Starlink D2D**, **Wi-Fi 2.4G/5G (160 MHz E0/T4)**, **Sistema e Cooler**.

## 4. Testar a CLI (opcional)

A CLI em `cli/` roda em Python puro (stdlib, sem pacotes externos):

```powershell
python cli/nx620v_suite.py status
python cli/nx620v_suite.py cells
```

## 5. Abrir o terminal root no navegador

1. No canto superior direito do painel web, marque **Eng** para destravar a aba de Engenharia.
2. Clique em **Engenharia** na barra lateral → **Terminal Root** → **Conectar**.
3. Teste um comando simples (`id`, `cat /proc/uptime`).

Consulte todos os guias práticos em [`docs/index.md`](../index.md).
