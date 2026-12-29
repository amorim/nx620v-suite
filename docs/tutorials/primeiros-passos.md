# Primeiros passos

Este tutorial vai do repositório (ou binários prontos nas Releases) até a interface web rodando diretamente no **NX620v** (`http://192.168.1.1:8620`, com HTTPS dual ativo na mesma porta) com telemetria ao vivo, controle da ventoinha e terminal root na aba Engenharia.

A partir da **v2.0**, o servidor roda **exclusivamente dentro do NX620v** (`/data/nx-router/nx-router`). A interface web em `http://192.168.1.1:8620` *(onde `192.168.1.1` é o IP padrão de fábrica — use o IP LAN do seu roteador se você o tiver alterado)* já é **totalmente responsiva para celular (Android e iPhone/iOS) e PC**, com barra inferior Material 3 no mobile.

> **Importante:** o executável desktop (**Windows / macOS / Linux**) e o **app Android** só se tornam desnecessários após a 1ª execução **se você configurar o Boot Automático** — nesse caso o NX620v desperta sozinho em todo boot e todo o uso diário (inclusive atualizações) ocorre direto no navegador. Sem Boot Automático (modo 100% offline), eles continuam necessários para re-acordar o painel sempre que o roteador reiniciar.

Você escolhe como prefere instalar e acessar:
1. **Navegador (Android, iPhone/iOS, PC — sem instalar app):** após a instalação inicial, basta abrir `http://192.168.1.1:8620` conectado à rede do NX620v (pode inclusive fixar na Tela Inicial do celular).
2. **Executável Desktop das [Releases](https://github.com/londresarthur/nx620v-suite/releases/latest):** binário único (`NX620v-Suite-Windows-x64.exe` / `arm64.exe`, `NX620v-Suite-macOS-*` ou `NX620v-Suite-Linux-*`) que faz a 1ª instalação automática — e é o mesmo arquivo usado como gatilho offline após reboot, caso não use Boot Automático.
3. **App Android Thin-Client (opcional — `android/`):** interface nativa Jetpack Compose + Material 3 sobre `https://192.168.1.1:8620` (com *TOFU cert pinning* e instalação inicial / gatilho offline em 1 toque pela LAN sem precisar de PC).
4. **Boot Automático sob CGNAT (opcional — `nx-acs`):** desperta o modem sozinho após qualquer reboot, dispensando completamente os apps de PC/Android depois da 1ª instalação; veja [`docs/how-to/servidor-nx-acs-self-hosted.md`](../how-to/servidor-nx-acs-self-hosted.md).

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

- **100% pelo navegador:** após a instalação inicial, basta abrir `http://192.168.1.1:8620` no celular ou PC — **não é necessário abrir nenhum app no PC ou Android** enquanto o `nx-router` estiver ativo (e, com o Boot Automático configurado, eles se tornam totalmente desnecessários após a 1ª execução).
- **Re-acordar no modo offline (sem Boot Automático):** caso o NX620v reinicie, basta abrir novamente o **mesmo executável das Releases** (`NX620v-Suite-Windows-x64.exe` / `macOS` / `Linux`) ou tocar em **Acordar pela LAN** no app Android (~4,7 s). Também é possível rodar com `--watch` para vigiar e re-acordar automaticamente na LAN.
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
