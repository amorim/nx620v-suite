Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Telefone (VoLTE/VoWiFi), Wi-Fi 6 160 MHz (E0), WireGuard VPN nativo, DDNS dinâmico, bot do Telegram, cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D, telemetria de hardware e Boot Automático.

## Novidades da v2.1.0

- **Telefone (VoLTE / VoWiFi) via SIP (PR #8 — Web e Android):** use a linha do chip em qualquer aplicativo SIP na rede local, com modo VoLTE como caminho padrão e pacote VoWiFi opcional (`nx620v-phone` 0.2.1), autorização por perfil SIM/eSIM, caixa de SMS unificada (modem + VoWiFi) e controle nativo no app Android. *(Requer VoLTE/IMS ou VoWiFi habilitados pela operadora no chip.)*
- **Telemetria avançada de hardware (somente valores lidos):** leitura direta via sysfs/ADC de tensão `VSYS` com rastreamento de queda (*droop* mín./máx./Δ), cristais de clock, pontos de corte térmico do kernel, residência de frequência da CPU, enlace PCIe e leitura confiável dos LEDs (`/sys/class/leds`).
- **Melhorias de Rádio / RF & ESBP:** suporte a `SBP_DISABLE_UL_256QAM` no bloco QAM, catálogos ESBP corrigidos, ULCA, exibição de TAC em decimal e hexadecimal, perfis de configuração e health-check do WireGuard.
- **App Android completo:** novas telas nativas para **Telefone (VoLTE/VoWiFi)**, **Bot do Telegram** (incluindo opção de SMS completo nos alertas) e **SMS unificado**, além de tooltips contextuais (hover no desktop / toque longo no mobile) em Web e Android.

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.1.0-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, os apps deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
