Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, 464XLAT/CLAT nativo, Beamforming 5G NR, Telefone (VoLTE/VoWiFi), Wi-Fi 6 160 MHz (E0), WireGuard VPN (Servidor, Cliente multi-perfil e Cloudflare WARP), DDNS dinâmico, bot do Telegram, cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D, telemetria de hardware e Boot Automático.

## Novidades da v2.2.0

- **464XLAT / CLAT nativo em Go (`clat0`, RFC 7915 + RFC 7050):** tradutor stateless IPv4-sobre-IPv6 com `IFF_MULTI_QUEUE` e `IFF_VNET_HDR` para máxima velocidade em chips IPv6-only (como Vivo 5G SA), preservando o tráfego IPv6 nativo, com rota de retaguarda IPv6 resistente a expiração de RA e sincronização automática de relógio UTC quando o NTP do firmware falha.
- **Beamforming 5G NR + Potência real PUSCH & PUCCH (Camada 1):** grade de precodificação PMI 2D (Type I Single-Panel até 32 portas) com feixes SSB ao vivo, indicação clara em 4G LTE, retenção da última leitura em 5G NSA, decodificação real de **PUSCH TX**, **PUCCH TX** e **Path Loss** (`0x9011` / `0x900E` / `0x9037`), e **multiplexador TCP transparente (`DiagHub`)** na porta `:10001` que permite múltiplos clientes externos junto com o painel (0% de decodificação interna com a tela fechada).
- **WireGuard — Cloudflare WARP direto, acesso admin completo e fix de cópia:** pareamento em 1 clique com a API da Cloudflare (WARP gratuito ou chave WARP+, MTU `1280`/`1360`/`1420`, endpoint IPv6 nativo automático), acesso administrativo completo a **todas as portas do roteador** (`:8620`, interface original `:80`, SSH, etc.) para peers autorizados via `NX_WG_ADMIN`, e correção do botão *Copiar .conf* em navegadores mobile/HTTP.
- **SMS confiável em 5G SA + Ookla Speedtest IPv6-only:** envio VoWiFi/IMS primeiro, parser de ACK do `mobile_cli send_sms` corrigido e fallback temporário 5G SA → 4G LTE como último recurso (restaurando 5G SA imediatamente); Ookla Speedtest agora funciona também em conexões WAN somente IPv6.
- **Clientes LAN unificados, IPv6 RA Lifetime automático e melhorias de interface:** lista unificada de clientes **Cabeados (`eth1`/`eth0.x`) e Wi-Fi (`2.4G`/`5G`)** via DHCP + ARP + bridge FDB; ajuste automático de `DEV2_RA_INTFSET` (`≤ 30 s → 180 s`) exibindo o valor real lido; tag persistente de **UL CA** (inativa apagada → verde sólida com bandas quando ativa); cadeia de atualização no Android (`Suite → Telefone → App`); e correção de detecção de erro `WSAECONNREFUSED` no `nx-wake` em Windows PT-BR.

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.2.0-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, os apps deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
