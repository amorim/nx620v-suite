Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Telefone (VoLTE/VoWiFi), Wi-Fi 6 160 MHz (E0), WireGuard VPN nativo, DDNS dinâmico, bot do Telegram, cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D, telemetria de hardware e Boot Automático.

## Novidades da v2.1.1

- **Telefone — Componente `0.2.2` com VoLTE automático em mais operadoras (PR #9):** atualiza os pacotes para `nx620v-phone` **0.2.2**, corrigindo automaticamente os ajustes de IMS do modem MediaTek que bloqueavam o registro VoLTE em operadoras como TIM (`724-02`/`724-03`) e gerenciando `UA_net_ipsec` na troca de chip (validado em TIM 4G/5G NSA com áudio G.722 RTP e Vivo `724-10`/`724-11` inclusive 5G SA com EPS Fallback automático e Fast Return).
- **Ligações internacionais opcionais na aba Telefone:** nova opção nos ajustes do ramal SIP, **desligada por padrão** com aviso de custo; aceita discagem com `+` e código do país mantendo emergência, 0800, 0900, satélite e serviços especiais bloqueados *(exige o componente 0.2.2)*.
- **Menos interrupções de rádio:** em operadoras que nunca aceitam a linha, a alternativa de IPsec é testada no máximo uma vez por chip em redes desconhecidas, evitando reinícios repetidos do rádio.

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.1.1-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, os apps deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
