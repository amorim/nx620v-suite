# Arquitetura Embarcada: `nx-router` (Go) + Gatilho `nx-acs` (PQC Zero-Trust) + Android Thin-Client

> **Status:** Concluído (`v2.0.0`) — Fases 0 a 4 implementadas e validadas em bancada  
> **Licença:** GNU GPL-3.0 (incorporando e creditando o porte `nx-router` de [`diogosilvan/nx620v-suite`](https://github.com/diogosilvan/nx620v-suite))

---

## 1. Visão Geral

Esta arquitetura transforma o **TP-Link NX620v** em um equipamento autônomo onde a suíte completa reside **permanentemente na partição gravável `/data` (`user_data`, ~245 MB UBIFS)** — sem alterar o `rootfs` somente leitura de fábrica — e sobe automaticamente após cada boot por meio de um **gatilho externo minimalista *trigger-only* (`nx-acs`)**, atravessando CGNAT 4G/5G sem hardware extra nem portas expostas na WAN do roteador.

Quando o roteador liga sem internet (bancada offline, EARFCN lock sem célula ou Starlink D2D fora de passagem) ou para quem opta por não manter `nx-acs`, o mesmo binário já residente em `/data/nx-router/` pode ser acordado em segundos pela LAN pelo gatilho nativo **`nx-wake`** (Windows `amd64/arm64`, macOS `arm64/amd64`, Linux `amd64/amd64` — só acorda o modem e abre o navegador) ou em 1 toque pelo app Android.

```mermaid
flowchart LR
    subgraph Modem["TP-Link NX620v (MT6890 aarch64 · 642 MB RAM · /data 245 MB UBIFS)"]
        CWMP["cwmp + racoon\n(TR-069 + IPSec NAT-T nativos)"]
        NXR["/data/nx-router/nx-router\n(Go estático ARM64 + React embutido)"]
        TMP["/tmp (RAM tmpfs)\nlogs, watchdog, runtime"]
        BB["Baseband / MT7915 / Kernel\nmobile_cli, ubus, iwpriv, /proc"]
        CWMP -- "Gatilho fixo no boot" --> NXR
        NXR <--> BB
        NXR <--> TMP
    end

    subgraph Edge["Instância 1 · nx-edge (DMZ Stateless)"]
        SS["strongSwan IPSec NAT-T\n(UDP 500/4500 · xfrm&lt;id&gt;)"]
        EP["nx-edge Proxy Escopado\n(ZERO DB · ZERO segredos)"]
        SS --> EP
    end

    subgraph Core["Instância 2 · nx-core (Cofre PQC Isolado)"]
        C1["nx-core@1 (Go + SQLite WAL)"]
        C2["nx-core@2 (ativo-ativo)"]
        KEK["KEK 256-bit (montada RO externa)"]
        KEK -.-> C1
        KEK -.-> C2
    end

    subgraph LAN["Clientes na LAN (br0)"]
        Browser["Navegador Web\nhttps://192.168.1.1:8620"]
        Android["App Android Nativo\n(Compose Thin-Client +\nBootstrap LAN offline)"]
    end

    CWMP -- "IPSec NAT-T efêmero (~8–15 s)\natravessa CGNAT" --> SS
    EP <-- "WireGuard + mTLS 1.3 PQC\n(X25519MLKEM768) + ML-DSA-65" --> C1
    EP <-- "Failover ativo-ativo" --> C2
    Browser <-- "HTTPS + WebSocket/SSE\n(estado sincronizado)" --> NXR
    Android <-- "HTTPS (TOFU cert pinning) + WS/SSE" --> NXR
    Android -. "Fallback offline (GDPR + SSH)" .-> NXR
```

---

## 2. Decisões Arquiteturais Consolidadas

### 2.1. Backend Único em Go (`nx-router`)
- **Base:** Integração do porte [`nx-router`](https://github.com/diogosilvan/nx620v-suite/tree/nx-router) (Go `CGO_ENABLED=0`, binário único estático com frontend React embutido, `euicc-go` nativo, instalador com rollback e suíte de paridade), preservando créditos e licença GPL-3.0.
- **100% de paridade embarcada:** todos os módulos operam diretamente no roteador, incluindo os 4 portados integralmente nesta arquitetura:
  1. **Speedtest** (WAN Ookla CLI local com catálogo de ~15 mil servidores + LAN HTTP multi-stream e daemon embarcado `nx_speedd`)
  2. **NetLoad em RAM** (`nx_netload` descompactado em `/var/tmp`, 0 B em flash)
  3. **Calibração E0 Wi-Fi 160 MHz** (`nx_precal_bridge.ko` + guarda fail-safe composta de ABI/kallsyms/DLM com fallback automático para T4)
  4. **Mapa Anatel sob demanda** (streaming LZMA2/XZ → SQLite em `/data/nx-router/nx-data.db` apenas quando solicitado, com guarda de espaço mínimo e bundle de raízes CA embutido)
- **Servidor exclusivo no NX620v + instalador/gatilho universal `nx-wake` no PC (aposentadoria do Python `web/backend/`):** o servidor (`nx-router`, `14,63 MB` ARM64) roda **exclusivamente dentro do NX620v**. O binário único **`nx-wake`** (`~6,8–7,6 MB`, Windows `amd64/arm64`, macOS `arm64/amd64`, Linux `amd64/arm64`, zero Python e zero `ssh` externo) detecta o gateway do NX620v na LAN, instala automaticamente o `nx-router` com verificação SHA-256 na 1ª execução (ou via `--file` offline) e nas seguintes apenas acorda `/data/nx-router/nx-router` + watchdog RAM (`4,7 s` frio / `29 ms` quente) e abre `https://192.168.1.1:8620` no navegador (com modo `--watch` opcional).
- **Auto-atualização standalone no próprio `nx-router`:** checagem periódica (45 s após o boot + a cada 6 h + botão manual) no GitHub Releases com validação de SHA-256 (`asset.digest` ou `SHA256SUMS.txt`), validação ELF AArch64, guarda de espaço em `/data` (`>= 35 MB`), guarda de operações ativas (eSIM, Speedtest, NetLoad), troca atômica (`nx-router.new install`) com backup e botão de **Reverter versão anterior** (rollback), e toggle **Aplicar atualizações automaticamente** (`OFF` por padrão) acessível tanto na UI Web quanto no app Android.
- **Proteção de desgaste NAND (UBIFS em `/data`):**
  - Gravado em `/data/nx-router/`: binário `nx-router`, `config.json` (`0600`), `telegram.json` (`0600`, só se o bot for usado), certificados TLS em `/data/nx-router/tls/`, binário Ookla e banco Anatel sob demanda (escritas raras).
  - Mantido exclusivamente em `/tmp` (`tmpfs` em RAM): logs (`/tmp/nx-router.log`), telemetria contínua, watchdog `/tmp/nx-router-wd.sh`, NetLoad e arquivos temporários.
- **Watchdog local em RAM:** iniciado junto ao `nx-router` para recuperar crashes em runtime sem acionar a nuvem, devolvendo o controle da ventoinha ao firmware em paradas limpas.

### 2.2. Segurança na LAN, Reaplicação Pós-Reboot e Sincronização
- **Dual HTTP + HTTPS autoassinado na LAN (`:8620`):** listener vinculado exclusivamente a `br0` (`192.168.1.1:8620`) e `127.0.0.1:8620` (nunca exposto na WAN `ccmni*`), com certificado ECDSA P-256 persistido em `/data/nx-router/tls/`. O app Android realiza *certificate pinning* automático (TOFU SHA-256).
- **PIN opcional configurável:** hash PBKDF2-SHA256 com assistente de primeiro acesso (`pin_setup_pending`) e menu dedicado em Configurações, com *rate-limit* contra força bruta quando ativo.
- **Indicador visual no LED Phone (`PHN`, GPIO 5):** gravação direta em `/proc/tp_led` acendendo o LED enquanto o `nx-router` está ativo e apagando ao encerrar (configurável em Configurações).
- **Sincronização em tempo real Web ↔ Android:** eventos `state_sync` via WebSocket propagam imediatamente confirmações pós-reboot e ajustes de rádio/Wi-Fi/cooler/privacidade entre todos os clientes conectados.
- **Modo Privacidade ciente de `nx-acs`:** desliga TP-Link Cloud (`cloud-brd`, `cloud_client`, `cloud_https`), `obuspa`, `qoeStatisticsHandler`, `FW_CHECK`, `FW_AUTO_UPGRADE`, `FW_FORCE_UPGRADE` e `DEV2_BULKDATA`, preservando `cwmp` apenas quando configurado para o túnel privado `10.210.x.x`.
- **Bot do Telegram no mesmo processo (`nx-router/telegram`):** faz *long polling* de saída para `api.telegram.org`, sem porta aberta. Chama as rotas do painel em memória, com uma marca no contexto que nenhum pedido da rede alcança; por isso não guarda o PIN. Só atende o ID vinculado por um código de uso único.
- **Telefone em processos separados (`nx-router/vowifi`):** os programas são AGPL-3.0 e somam de 17 a 39 MB, então são baixados à parte, só com o aceite do usuário: o pacote básico (ramal e VoLTE) e, se quiser, o do VoWiFi. O painel liga só os do caminho escolhido, vigia e desliga; ao sair, espera a linha dar baixa na operadora e, no VoLTE, devolve o IMS do modem ao que era.
- **Trocas de rede com retorno automático:** antes de mudar eSIM, modo ou bandas, o bot grava o ajuste atual em `telegram-pending.json`. Se a internet não voltar em 4 minutos, ele o restaura, inclusive depois de uma queda do painel. O auto-atualizador espera a troca terminar.

### 2.3. Servidor `nx-acs` v2.0 (PQC Zero-Trust) — Arquitetura Recomendada de 2 Instâncias Isoladas
Veja o passo a passo de implantação em [`docs/how-to/servidor-nx-acs-self-hosted.md`](../how-to/servidor-nx-acs-self-hosted.md).

- **Instância 1 — `nx-edge` (DMZ pública stateless):** única ponta exposta a `UDP 500/4500` (`strongSwan` IPSec NAT-T + `xfrm<id>` + `iptables hashlimit` + `dos_protection=yes` + modo *black-hole stealth* opcional). **Zero banco de dados, zero senhas de roteador, zero chave privada de enrollment e zero cliente SSH.** Expõe proxy TCP estritamente escopado (`/edge/dial`, somente `<router_lan_ip>:22` ou `:80` dentro do `xfrm<id>` ativo).
- **Instância 2 — `nx-core` (Cofre PQC + Motor *trigger-only*, 2 réplicas `nx-core@1` e `nx-core@2`):** **zero portas públicas e egresso bloqueado (*air-gap*)**, falando exclusivamente com `nx-edge` via túnel privado WireGuard (`10.14.0.1` ↔ `10.14.0.10`). Sem `os/exec` no binário Go, usuário sem privilégios `nxcore` sob `systemd` sandboxing máximo e KEK de 256 bits montada somente leitura fora da instância (`/run/nx-core-kek/master.key`).
- **Criptografia Pós-Quântica (Go stdlib — FIPS 203 / FIPS 204 / RFC 9180):**
  - **Canal `nx-edge ↔ nx-core`:** **mTLS 1.3 PQC estrito (`X25519MLKEM768` / `SecP384r1MLKEM1024`)** + assinatura **`ML-DSA-65`** + *nonce* anti-replay (janela ±20 s).
  - **Auto-cadastro (Enrollment):** **HPKE híbrido pós-quântico (`ML-KEM-768 + X25519 + HKDF-SHA256 + AES-256-GCM`)** selado para a chave pública do `nx-core` + código de convite + **Kill Switch** de revogação pelo dono do roteador.
  - **Cofre KEK/DEK:** cada roteador possui DEK `AES-256-GCM` própria com `AAD` vinculado a `uid|fqdn|field` e zeroização explícita de memória (`clear()`).
  - **Túnel IPSec Efêmero (*Zero Standing Access*):** PSK aleatória de **256 bits** + **`AES-256-CBC`** (128 bits pós-quânticos sob Grover — padrão CNSA 2.0), sufixo FQDN configurável (`NX_CORE_PEER_DOMAIN`, padrão `nxacs.local`), `periodicInformEnable=0` (dispara apenas no boot), pausa de `cwmp` em RAM (`SIGSTOP`) após `nx-router start` e encerramento imediato da SA (`swanctl --terminate`).
  - **Auditoria imutável:** log encadeado com **`SHA3-256`** em SQLite WAL (`BEGIN IMMEDIATE` entre réplicas), verificável via `nx-core audit verify`.
- **Resiliência sob carga:** *worker pool* limitado (32 workers, fila 256, `429` backpressure), *circuit breaker* por dispositivo e failover ativo-ativo entre `nx-core@1` e `nx-core@2`.

### 2.4. App Android Nativo Thin-Client
- Mantém as 11 telas nativas em **Jetpack Compose + Material 3 (Dynamic Color)** consumindo diretamente a API HTTPS + WebSocket/SSE do `nx-router:8620`.
- Mantém apenas o micro-módulo `OfflineBootstrapHelper.kt` para:
  1. Descoberta do gateway + **TOFU SHA-256 Certificate Pinning**.
  2. **1ª instalação + Gatilho Offline pela LAN (1 toque):** acorda o Dropbear via GDPR e dispara `/data/nx-router/nx-router start` — se `/data/nx-router/nx-router` ainda não existir, baixa automaticamente a última release ARM64 verificada por SHA-256 e instala diretamente no roteador (sem precisar de PC).
  3. **Importador `.nxacs.json` (SAF):** provisiona `DEV2_IPSEC_CFG`, `DEV2_MANAGEMENT_SERVER`, `DEV2_SSH_CFG` e `DEV2_HTTP_CFG` direto pelo celular.
- Na aba **Aplicativo**, além do OTA do próprio app Android, exibe o cartão dedicado **Painel no Roteador (`nx-router`)** para verificar/aplicar atualizações standalone, alternar atualização automática (`OFF` por padrão) e executar rollback.

---

## 3. Resumo das Fases Concluídas

| Fase | Escopo | Resultado Validado |
|---|---|---|
| **Fase 0 — Descoberta em Bancada** | Validação de `/data` (`ubifs rw`, sem `noexec`, ~215 MB livres), LED `PHN` (`/proc/tp_led`) e mecanismo TR-069 + IPSec NAT-T (`xfrm<id>`) atravessando CGNAT. | **Concluída:** boot frio autônomo comprovado em IPv4 público e CGNAT RFC 6598 (`100.64.0.0/10`). |
| **Fase 1 — `nx-router` 100% Paridade** | Base Go ARM64 + dual HTTP/HTTPS + PIN PBKDF2 + LED `PHN` + WS `state_sync` + Privacidade ciente de ACS + porte de E0 160 MHz, NetLoad RAM, Speedtest WAN/LAN e Mapa Anatel sob demanda com raízes CA embutidas. | **Concluída:** binário único ARM64 (`15,06 MB`), `VmRSS = 41,7 MB`, `/data` com `191,5 MB` livres, 600 golden + 379 parity + testes HTTP/TLS/PIN/WS aprovados. |
| **Fase 2 — `nx-acs` v2.0 PQC (2 Instâncias)** | `nx-edge` (DMZ stateless + filtro *black-hole stealth* opcional) + `nx-core` (cofre PQC air-gapped em 2 réplicas) sobre WireGuard + mTLS 1.3 PQC + `ML-DSA-65` + HPKE + Kill Switch + *Zero Standing Access*. | **Concluída:** 120 boots simultâneos + testes adversariais + failover + 10/10 sondas externas com 0 bytes retornados + boot frio CGNAT com wake nuvem em `8,0 s` e `~87 KB`/boot. |
| **Fase 3 — Android Thin-Client Puro** | Refatoração de `android/` para thin-client puro sobre `nx-router:8620` (`NxRouterClient.kt`, `NxRouterJsonMapper.kt`, `NxRouterRemoteGateway.kt`, `OfflineBootstrapHelper.kt` com watchdog RAM) com remoção de ~5.259 linhas de 8 repositórios legados de SSH direto e assets duplicados. | **Concluída:** `:app:testDebugUnitTest`, `:app:assembleRelease` (R8) e `:app:assembleDebug` aprovados (`v2.0.0`). |
| **Fase 4 — Gatilho Offline Multiplataforma (`nx-wake`) & Aposentadoria do Python** | Módulo Go ultraleve `nx-wake` (6 plataformas: Windows `amd64/arm64`, macOS `arm64/amd64`, Linux `amd64/arm64`), remoção do antigo `web/backend/` Python (`-18.767` linhas), migração de `iniciar-suite.bat` para `nx-wake` e workflow de release publicando `nx-router-linux-arm64` + 6 binários `nx-wake`. | **Concluída:** `nx-wake` validado ao vivo no Windows (`4,7 s` wake frio / `29 ms` quente) e 6 binários compilados com `SHA256SUMS.txt`. |

---

## 4. Descobertas Técnicas e Métricas Validadas em Bancada

### 4.1. Hardware e Partição `/data` (TP-Link NX620v)
- **Plataforma:** `Linux NX620v 4.19.205 #0 SMP aarch64 GNU/Linux` (~642 MB RAM), `/` em `squashfs` somente leitura e `/data` em `/dev/ubi5_5` (`ubifs rw,relatime`, sem `noexec`, `251,6 MB` totais).
- **Pegada real pós-instalação completa (incluindo Ookla CLI + 15.423 servidores + base Anatel `UF=DF` com 2.254 ERBs e 840 equipamentos):**
  - **RAM (`VmRSS`):** **`41,7 MB`** (`GOMEMLIMIT=96 MiB`).
  - **Disco `/data`:** **22% em uso** (**`191,5 MB` livres**).
- **BusyBox de fábrica:** sem `wget`, `curl`, `nc`, `base64`, `python3`, `setsid` ou `nohup` nativos, validando a escolha por binário Go único estático com raízes CA embutidas (`golang.org/x/crypto/x509roots/fallback`).

### 4.2. Gatilho Autônomo CGNAT-Proof (TR-069 + IPSec NAT-T + GDPR)
- Nem `/bin/cwmp` nem `/usr/bin/obuspa` expõem `Device.SoftwareModules` (`errorcode 9804`).
- A combinação 100% padrão de **`DEV2_IPSEC_CFG`** (`racoon`, `IKEv1 Aggressive + NAT-T`, PSK 256 bits, `AES-256 / SHA-1 / MODP-2048` + PFS + DPD) + **`DEV2_MANAGEMENT_SERVER`** (`URL=http://10.210.X.Y:7547/tr069`, `X_TP_BoundIfName=LAN`, `periodicInformEnable=0`) + **`DEV2_SSH_CFG` / `DEV2_HTTP_CFG`** restritos estritamente a `10.210.X.Y/32` (`remoteAll=0`) perfura CGNAT IPv4 de forma determinística sem expor nenhuma porta na WAN pública.
- Cada dispositivo recebe uma interface `xfrm<id>` dedicada e IP exclusivo em `10.210.0.0/16`, eliminando colisão de sub-rede mesmo com todos os roteadores em `192.168.1.1`.

### 4.3. Desempenho e Consumo Medidos no Boot Frio (CGNAT → 2 Instâncias PQC)
- **Boot físico do roteador (hardware/baseband/NTP/CWMP):** `~78–80 s` após o kernel iniciar.
- **Wake completo pela nuvem (`CHILD_SA` estabelecida → `nx-router` ouvindo em `:8620`):** **`8,0 s`** (`3,0 s` no wake GDPR em conexão única HTTP/1.1 Keep-Alive sem download pré-login de 82 KB + `5,0 s` no SSH/start do `nx-router`, watchdog RAM e pausa de `cwmp`).
- **Tráfego dentro do túnel IPSec (`CHILD_SA in + out`):** **`30,7 KB`** por boot frio.
- **Consumo total de egresso na instância DMZ (incluindo túnel WireGuard até o `nx-core`):** **`~87 KB`** por boot (**> 11.500 boots/mês por GB**).
- **Zero Standing Access:** `swanctl --list-sas` retorna **0 SAs ativas** após o encerramento automático pós-boot; em caso de crash em runtime, o watchdog local `/tmp/nx-router-wd.sh` restaura o `nx-router` offline em **`~18 s`** sem acionar a nuvem.
- **Teste *Black-Hole Stealth* (10/10 sondas externas = 0 bytes retornados):** ICMP ping, TCP `22/80/443/7547`, UDP `500` aleatório, `ike-scan` Main Mode, UDP `4500` direto e Aggressive Mode forjado com UID inválido receberam **0 bytes de resposta** (supressão de `INFORMATIONAL_V1` não criptografado no kernel).
- **Validação automatizada (`nx-acs`):** `120` boots simultâneos sem corrida, escrita concorrente SQLite WAL entre 2 réplicas, testes adversariais (SSRF, replay `ML-DSA-65`, adulteração de AAD, circuit breaker), failover ativo-ativo, HPKE + Kill Switch ao vivo e cadeia `SHA3-256` íntegra (`nx-core audit verify`).
