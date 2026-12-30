Suíte 100% embarcada em Go no TP-Link NX620v — controle completo de 5G/4G, Wi-Fi 6 160 MHz (E0), WireGuard VPN nativo, DDNS dinâmico dual-stack, cooler, eSIM, Speedtest, Mapa Anatel, Starlink D2D e Boot Automático pós-quântico.

## Novidades da v2.0.13 — DDNS Dinâmico Nativo & Otimizações de Hardware/Performance no WireGuard

### DNS Dinâmico (DDNS) Nativo & Integração WireGuard (`nx-router`, Web, Android)
- **Motor DDNS embarcado em Go (`ddns.go`) com 8 provedores:** **DuckDNS** (em destaque no assistente guiado), **deSEC (`dedyn.io`)**, **Dynu**, **Cloudflare DNS** (com autodescoberta de Zona e gestão independente de `A`/`AAAA`), **FreeDNS (`afraid.org`)**, **No-IP**, **DynDNS2 Genérico** e **URL Customizada (Webhook)** com `{ipv4}`, `{ipv6}` e `{domain}`.
- **Política IPv4/IPv6 ciente de CGNAT (`Auto` padrão + seletor manual):** publica `A + AAAA` em IPv4 público e limpa o registro `A` mantendo apenas `AAAA` (IPv6) quando detecta CGNAT — evitando que clientes WireGuard tentem um IPv4 inalcançável ao trocar de operadora/chip.
- **Monitor local de WAN a cada 20 s** (zero tráfego HTTP externo enquanto o IP não muda), **retomada automática no boot**, verificação DNS em tempo real (*Salvar e testar*) e credenciais mascaradas na API.
- **Integração completa com WireGuard:** o domínio DDNS padrão preenche automaticamente o `Endpoint` dos peers exportados (`.conf` e QR Code), sinaliza peers antigos para re-exportação e ativa um **watchdog de re-resolução DNS** no modo Cliente quando o handshake envelhece (> 180 s).
- **Nova tela dedicada `DDNS`** no menu lateral (Web e Android), com resumo clicável na tela do WireGuard.

### Auditoria de Performance & Aceleração de Hardware (`nx-router`, CI/Release)
- **Alvo ARMv8.2-A (`GOARM64=v8.2`) no Cortex-A55 do NX620v:** habilita instruções nativas ARMv8.1 LSE (`CAS`/`LDADD`/`SWP`) em vez de loops LL/SC, acelerando contenção atômica multi-core em **+28,3%**, pipeline UDP+AEAD em **+8,4%** e o motor `wireguard-go` em IPv6 em **+7,0%**.
- **Desbloqueio de todos os 4 núcleos (`cpu0–cpu3`) + `GOMAXPROCS=4` (`affinity_linux.go`):** elimina o pin herdado `0-2` do firmware que deixava o `cpu3` ocioso durante carga no WireGuard.
- **Bypass de `conntrack` no tráfego UDP externo do WireGuard (`iptables -t raw NX_WG_RAW -j CT --notrack`):** elimina o overhead de rastreamento de estado nos pacotes cifrados externos no modo Servidor (**+5,8%** adicionais no throughput do motor `wireguard-go`, teto estimado de **~934 Mbps** no SoC).
- **RFS + RPS expandido + buffers de socket:** `rmem_max`/`wmem_max = 8 MiB`, `rmem_default`/`wmem_default = 1 MiB`, `optmem_max = 65536`, `rps_sock_flow_entries = 4096`, `rps_cpus = e` (CPUs 1–3, preservando `cpu0` para IRQs de modem/ventoinha) e `rps_flow_cnt = 1024` em `wg0` e `ccmni*`.
- **Ajuste de GC e economia de CPU ociosa na suíte:** `SetGCPercent(100)` + `SetMemoryLimit(160 MiB)` (reduzindo thrashing de GC sob carga), `detectWAN()` reescrito em **Go puro sem fork de shell** (`/proc/net/route` + `net.Interfaces`), cache de memoização em `EstimateServingTower` (Anatel) e skip de serialização JSON/consultas SQLite quando não há clientes WebSocket conectados.

## Instalação rápida

- **PC (Windows / macOS / Linux):** baixe o executável `NX620v-Suite-*` abaixo e execute conectado à rede do NX620v.
- **Android:** baixe `nx620v-suite-v2.0.13-release.apk` e toque em **Acordar pela LAN**.
- **Uso diário:** acesse `http://192.168.1.1:8620` no navegador *(com Boot Automático ativo, o executável desktop e o app deixam de ser necessários após a 1ª instalação)*.

> **Aviso:** software experimental, uso por sua conta e risco (GNU GPL-3.0). Não exponha a porta `8620` à internet. Base derivada de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite).
