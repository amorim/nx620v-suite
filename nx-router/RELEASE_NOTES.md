> [!CAUTION]
> # ⚠️ USE POR SUA CONTA E RISCO
>
> **Este programa é EXPERIMENTAL, NÃO OFICIAL e vem SEM NENHUMA GARANTIA.**
>
> **Os autores não assumem NENHUMA responsabilidade** pelo uso, incluindo: aparelho danificado ou inutilizado, perda de garantia, bloqueio de linha, perda de perfis ou códigos de eSIM, falta de internet, perda de dados e descumprimento de regras da operadora ou da Anatel.
>
> **Ele roda como root no seu roteador** e altera modem, Wi-Fi, ventoinha e eSIM. Se você não sabe desfazer uma configuração errada, **não instale**.
>
> Sem vínculo com a TP-Link, a Quectel, a MediaTek ou as operadoras. Valem também as seções 15 e 16 da GNU GPL 3.0 (arquivo `LICENSE`).

## Novidades da v2.0.0 — Suíte 100% Embarcada no NX620v

A **v2.0.0** substitui completamente o antigo backend Python no PC por um **binário único em Go (`nx-router`)** rodando diretamente dentro da partição `/data` do TP-Link NX620v, com **100% de paridade de recursos**, aplicativo **Android Thin-Client** nativo e instalador/gatilho universal sem dependências para Windows, macOS e Linux.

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

## Como instalar e abrir (sem Python, 1 clique)

### Computador (Windows / macOS / Linux)
Baixe o executável correspondente à sua plataforma nos **Assets** abaixo:
- `NX620v-Suite-Windows-x64.exe` / `NX620v-Suite-Windows-arm64.exe`
- `NX620v-Suite-macOS-arm64` / `NX620v-Suite-macOS-x64`
- `NX620v-Suite-Linux-x64` / `NX620v-Suite-Linux-arm64`

Na **primeira execução** (conectado à rede do NX620v), o launcher baixa e verifica o `nx-router-linux-arm64` por SHA-256, instala em `/data/nx-router/`, inicia o painel + watchdog em RAM e abre `http://192.168.1.1:8620`. Nas execuções seguintes, apenas desperta o roteador em poucos segundos.

### Celular Android
Baixe e instale `nx620v-suite-v2.0.0-release.apk`. O app nativo (Jetpack Compose + Material 3) detecta o NX620v na LAN, faz *certificate pinning* HTTPS (TOFU SHA-256), instala/desperta o `nx-router` pela LAN em 1 toque e suporta links de convite (`nx620v://enroll`).

*(Operadores que desejarem hospedar o servidor opcional de boot automático sob CGNAT encontram os binários e guia separados na release `nx-acs-v*`.)*

**Não exponha a porta `8620` à internet.**

## Créditos e Licença

GNU GPL 3.0. Base do porte Go embarcado derivada e creditada a [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite). Componentes de terceiros estão listados em `THIRD_PARTY_LICENSES.txt`. Todos os binários desta release são compilados pelo GitHub Actions diretamente a partir do código desta tag e acompanhados de `SHA256SUMS.txt`.
