# Servidor `nx-acs` Self-Hosted (Arquitetura Isolada em 2 Instâncias · PQC Zero-Trust)

Este guia descreve como implantar sua própria infraestrutura **`nx-acs`** para despertar automaticamente o **`nx-router`** embarcado no TP-Link NX620v após qualquer reboot — atravessando **CGNAT 4G/5G**, sem expor portas na WAN do roteador e com **criptografia pós-quântica (FIPS 203 / FIPS 204 / RFC 9180)**.

> Todos os endereços públicos neste guia usam faixas de documentação RFC 5737 (`203.0.113.10`). Substitua pelos IPs ou hostnames reais da sua infraestrutura.

---

## 1. Arquitetura Recomendada (2 Instâncias Isoladas)

A separação em **duas instâncias independentes** (dois servidores, duas VMs ou dois containers isolados ligados por túnel privado WireGuard) reduz drasticamente o raio de impacto em caso de exposição na borda pública:

```text
NX620v (CGNAT 4G/5G)
   │  IPSec NAT-T efêmero (UDP 500/4500 · 256-bit PSK · AES-256 · ~8–15 s no boot)
   ▼
[Instância 1: nx-edge — DMZ Pública Stateless]
   • Única instância exposta à internet (somente UDP 500/4500)
   • ZERO banco de dados, ZERO senhas, ZERO cliente SSH, ZERO chave privada HPKE
   • Proxy TCP estritamente escopado (/edge/dial → somente <lan_ip>:22 ou :80 dentro do xfrm<id>)
   │
   │  Túnel Privado WireGuard (10.14.0.10 ↔ 10.14.0.1)
   │  + mTLS 1.3 Pós-Quântico (X25519MLKEM768 / SecP384r1MLKEM1024)
   │  + Assinatura ML-DSA-65 (FIPS 204) + Anti-Replay (±20 s)
   ▼
[Instância 2: nx-core — Cofre PQC & Motor Trigger-Only (2 réplicas ativo-ativo)]
   • ZERO portas públicas e egresso de internet bloqueado (air-gapped)
   • ZERO imports de os/exec (executa apenas comando fixo imutável /data/nx-router/nx-router start)
   • Cofre SQLite WAL com DEK AES-256-GCM + AAD por dispositivo e KEK de 256 bits fora da instância
   • Auditoria imutável encadeada com SHA3-256
```

### Requisitos Mínimos
- **Instância `nx-edge` (DMZ):** Linux (Debian 12 / Ubuntu 24.04), `x86_64` ou `arm64`, 512 MB RAM, IPv4 público (estático ou DDNS) com `UDP 500` e `UDP 4500` liberados, `strongSwan` (`strongswan-swanctl` + `charon-systemd`), `wireguard-tools` e `iptables`.
- **Instância `nx-core` (Cofre):** Linux (`x86_64` ou `arm64`), 512 MB RAM, sem IP público obrigatório (acessível apenas via WireGuard privado `10.14.0.1`).
- **Compilação (na sua máquina de build):** Go **1.25+** com suporte nativo a PQC na stdlib (`crypto/mlkem`, `crypto/hpke`, `crypto/mldsa` — testado com Go 1.27).

---

## 2. Compilar os Binários Estáticos (`CGO_ENABLED=0`)

Na raiz do repositório:

```sh
cd nx-acs
go vet ./...
go test -count=1 ./...

# Exemplo para nx-edge (amd64) e nx-core/nx-admin (arm64) — ajuste GOARCH conforme cada host
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/nx-edge ./cmd/nx-edge
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/nx-core ./cmd/nx-core
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/nx-admin ./cmd/nx-admin
```
> Também disponibilizamos binários estáticos pré-compilados com `SHA256SUMS.txt` em uma trilha separada de Releases (`nx-acs-v*`) para não misturar binários de servidor com a release dos usuários finais.

---

## 3. Gerar a PKI Pós-Quântica e a KEK Externa

Execute **uma única vez** em ambiente confiável informando os IPs privados do túnel WireGuard entre `nx-core` (`10.14.0.1`) e `nx-edge` (`10.14.0.10`):

```sh
./dist/nx-core init-pki \
  --out ./pki-out \
  --core-ips 10.14.0.1 \
  --edge-ips 10.14.0.10
```

O comando gera três diretórios estritamente separados:
- `pki-out/host/master.key` (`0400`): **KEK mestra de 256 bits** — monte somente leitura em `/run/nx-core-kek/master.key` na instância `nx-core` (preferencialmente originada do host externo, fora do disco de dados da aplicação).
- `pki-out/core/`: copie para `/etc/nx-core/pki/` na instância `nx-core` (`chown -R nxcore:nxcore`, chaves `0600`).
- `pki-out/edge/`: copie para `/etc/nx-edge/pki/` na instância `nx-edge` (`root:root`, chaves `0600`).

> **Importante:** apague `./pki-out` da máquina local após distribuir os arquivos e guarde um backup cifrado offline de `master.key`.

---

## 4. Interligar `nx-edge` ↔ `nx-core` via WireGuard Privado

Configure uma interface WireGuard dedicada entre as duas instâncias (exemplo: `10.14.0.1/24` no `nx-core`, `10.14.0.10/32` no `nx-edge`, `PersistentKeepalive = 25` no lado que inicia o túnel).

Valide antes de prosseguir:
```sh
# A partir de nx-edge
ping -c 3 10.14.0.1
```

---

## 5. Configurar a Instância `nx-core` (Cofre Isolado · 2 Réplicas)

1. Crie o usuário sem privilégios e diretórios:
   ```sh
   sudo useradd --system --no-create-home --shell /usr/sbin/nologin nxcore
   sudo install -d -o nxcore -g nxcore -m 0700 /var/lib/nx-core /etc/nx-core/pki
   sudo install -m 0755 nx-core /usr/local/bin/nx-core
   ```

2. Crie `/etc/nx-core/env` (`0600`, dono `nxcore`):
   ```env
   NX_CORE_DB=/var/lib/nx-core/nx-core.db
   NX_CORE_KEK_FILE=/run/nx-core-kek/master.key
   NX_CORE_PKI_DIR=/etc/nx-core/pki
   NX_CORE_EDGE_URL=https://10.14.0.10:7545
   NX_CORE_PUBLIC_GW=203.0.113.10
   NX_CORE_SERVER_ID=nx-acs.local
   # Opcional: sufixo FQDN privado para os dispositivos (padrão: nxacs.local).
   # Útil para personalizar a regra DPI no firewall stealth do nx-edge.
   NX_CORE_PEER_DOMAIN=nxacs.local
   NX_CORE_EPHEMERAL_SA=1
   ```

3. Crie o template `systemd` `/etc/systemd/system/nx-core@.service` (duas réplicas ativo-ativo nas portas `7548` e `7549`, com sandboxing restrito):
   ```ini
   [Unit]
   Description=nx-core isolated PQC vault & trigger-only replica %i
   After=network-online.target
   Wants=network-online.target

   [Service]
   Type=simple
   User=nxcore
   Group=nxcore
   EnvironmentFile=/etc/nx-core/env
   ExecStart=/bin/sh -c 'PORT=$((7547 + %i)); ADMIN=$((7557 + %i)); exec /usr/local/bin/nx-core serve --mtls-addr 10.14.0.1:${PORT} --admin-addr 127.0.0.1:${ADMIN},10.14.0.1:${ADMIN}'
   Restart=always
   RestartSec=2
   NoNewPrivileges=yes
   PrivateTmp=yes
   ProtectSystem=strict
   ProtectHome=yes
   ReadWritePaths=/var/lib/nx-core
   ReadOnlyPaths=/etc/nx-core /run/nx-core-kek
   CapabilityBoundingSet=
   AmbientCapabilities=
   MemoryDenyWriteExecute=yes
   RestrictAddressFamilies=AF_INET AF_UNIX
   SystemCallFilter=@system-service
   SystemCallErrorNumber=EPERM

   [Install]
   WantedBy=multi-user.target
   ```

   Ative ambas as réplicas:
   ```sh
   sudo systemctl daemon-reload
   sudo systemctl enable --now nx-core@1 nx-core@2
   ```

4. Bloqueie o egresso de internet no `nx-core` (*air-gap*): permita apenas entrada/saída pela interface WireGuard para `10.14.0.10` (`7545/tcp`) e acesso administrativo pela sua VPN.

---

## 6. Configurar a Instância `nx-edge` (DMZ Pública Stateless)

1. Instale `strongSwan` (`charon-systemd` + `swanctl`), `iptables-persistent` e o binário `nx-edge`:
   ```sh
   sudo apt-get update && sudo apt-get install -y strongswan-swanctl charon-systemd iptables-persistent
   sudo install -m 0755 nx-edge /usr/local/bin/nx-edge
   ```

2. Configure o `strongSwan` em `/etc/strongswan.d/nx-edge-dos.conf` (**no diretório raiz `/etc/strongswan.d/`**, e não dentro de `charon/`):
   ```conf
   charon {
     i_dont_care_about_security_and_use_aggressive_mode_psk = yes
     dos_protection = yes
     cookie_threshold = 10
     block_threshold = 5
     init_limit_half_open = 50
     half_open_timeout = 10
     max_ikev1_exchanges = 32
     retransmit_tries = 3
     install_routes = no
   }
   ```
   > O NX620v usa `racoon` com IKEv1 Aggressive Mode + FQDN para perfurar CGNAT. Cada dispositivo possui uma PSK aleatória de **256 bits** (128 bits pós-quânticos) e a SA é encerrada imediatamente após o boot.

3. Crie o hook `/usr/local/bin/nx-edge-updown` (`chmod 0755`):
   ```sh
   #!/bin/sh
   set -eu
   [ "${PLUTO_VERB:-}" = "up-client" ] || exit 0
   TOKEN=$(cat /run/nx-edge/hook.token 2>/dev/null || true)
   [ -n "$TOKEN" ] || exit 0
   curl -sS --max-time 3 -X POST \
     -H "X-Hook-Token: ${TOKEN}" \
     -H "Content-Type: application/json" \
     -d "{\"peer_id\":\"${PLUTO_PEER_ID:-}\",\"remote_ip\":\"${PLUTO_PEER:-}\"}" \
     http://127.0.0.1:7546/internal/sa-up >/dev/null 2>&1 &
   ```

4. Crie `/etc/nx-edge/env` (`0600`) e o serviço `/etc/systemd/system/nx-edge.service`:
   ```env
   NX_EDGE_PKI_DIR=/etc/nx-edge/pki
   NX_EDGE_CORE_URLS=https://10.14.0.1:7548,https://10.14.0.1:7549
   NX_EDGE_CTRL_ADDR=10.14.0.10:7545
   NX_EDGE_HOOK_ADDR=127.0.0.1:7546
   NX_EDGE_CWMP_ADDR=0.0.0.0:7547
   NX_EDGE_ENROLL_ADDR=0.0.0.0:8443
   NX_EDGE_ENROLL_GATED=1
   NX_EDGE_ENROLL_IPTABLES=1
   NX_EDGE_SWANCTL_CONF=/etc/swanctl/conf.d/nx-edge-devices.conf
   NX_EDGE_UPDOWN_SCRIPT=/usr/local/bin/nx-edge-updown
   NX_EDGE_HOOK_TOKEN_FILE=/run/nx-edge/hook.token
   ```
   > Com `NX_EDGE_ENROLL_GATED=1` e `NX_EDGE_ENROLL_IPTABLES=1`, a porta TCP `8443` **permanece 100% fechada (0 bytes / Black-Hole)** quando não há convites ativos, abrindo automaticamente apenas durante a janela de validade de um convite emitido no `nx-admin` e fechando assim que o convite for usado, revogado ou expirar. O Kill Switch (`/v1/revoke`) também funciona sobre o túnel IPSec (`:7547`, `xfrm+`), sem depender de porta TCP pública.

   Reinicie o `strongSwan` e inicie o `nx-edge`:
   ```sh
   sudo systemctl enable --now strongswan nx-edge
   ```

---

## 7. Firewall no `nx-edge` (Base + Modo *Black-Hole Stealth* Opcional)

### 7.1. Firewall Base (obrigatório)
- Política padrão `INPUT DROP` e `FORWARD DROP`.
- Aceite `lo`, `RELATED,ESTABLISHED`, `wg-core` (`10.14.0.1` → `7545,8443/tcp`), `xfrm+` (`7547/tcp`) e `UDP 500/4500` com `hashlimit` por IP de origem e teto global na saída (`OUTPUT`).
- **Recomendação:** feche a porta `22/tcp` na interface pública (`ens4`/`eth0`) e faça SSH administrativo exclusivamente pelo túnel WireGuard (`10.14.0.1` → `10.14.0.10:22`).

### 7.2. Hardening Opcional: *Black-Hole Stealth* (0 bytes para scanners e probes inválidos)
Se quiser que a borda pública responda **0 bytes** a pings, scans TCP, `ike-scan` Main Mode/IKEv2, probes diretos na UDP 4500 e até pacotes Aggressive Mode forjados com UID desconhecido, configure um sufixo privado em `NX_CORE_PEER_DOMAIN` (ex.: `meu-dominio-privado.local`) e aplique no kernel do `nx-edge` (substitua `ens4` pela sua interface pública e `.nxacs.local` pelo seu `.NX_CORE_PEER_DOMAIN`):

```sh
# Sysctl: ignorar ping e ativar SYN cookies
cat <<'EOF' | sudo tee /etc/sysctl.d/99-nx-edge-stealth.conf >/dev/null
net.ipv4.icmp_echo_ignore_all = 1
net.ipv4.icmp_echo_ignore_broadcasts = 1
net.ipv4.icmp_ignore_bogus_error_responses = 1
net.ipv4.tcp_syncookies = 1
EOF
sudo sysctl -p /etc/sysctl.d/99-nx-edge-stealth.conf

# Regras iptables IPv4 (kernel DPI + recent gate + supressão de erros IKEv1 na saída)
sudo iptables-restore <<'EOF'
*filter
:INPUT DROP [0:0]
:FORWARD DROP [0:0]
:OUTPUT ACCEPT [0:0]
-A INPUT -i lo -j ACCEPT
-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
-A INPUT -i wg-core -s 10.14.0.1/32 -p tcp --dport 22 -j ACCEPT
-A INPUT -i wg-core -s 10.14.0.1/32 -p tcp -m multiport --dports 7545,8443 -j ACCEPT
-A INPUT -i xfrm+ -p tcp --dport 7547 -j ACCEPT

# UDP 500: rate-limit por IP + DPI knock (IKEv1 Aggressive Msg 1 + sufixo FQDN + tamanho válido)
-A INPUT -i ens4 -p udp --dport 500 -m hashlimit --hashlimit-above 10/sec --hashlimit-burst 20 --hashlimit-mode srcip --hashlimit-name edge_ike500 -j DROP
-A INPUT -i ens4 -p udp --dport 500 -m length --length 328:1228 -m u32 --u32 "0>>22&0x3C@16=0&&0>>22&0x3C@20=0&&0>>22&0x3C@24&0x00FFFF01=0x00100400" -m string --algo bm --string ".nxacs.local" -m recent --name nx_ike --set -j ACCEPT
-A INPUT -i ens4 -p udp --dport 500 -m recent --name nx_ike --update --seconds 120 -j ACCEPT

# UDP 4500: somente IPs que passaram pelo knock UDP 500 nos últimos 120s
-A INPUT -i ens4 -p udp --dport 4500 -m hashlimit --hashlimit-above 30/sec --hashlimit-burst 60 --hashlimit-mode srcip --hashlimit-name edge_ike4500 -j DROP
-A INPUT -i ens4 -p udp --dport 4500 -m recent --name nx_ike --update --seconds 120 -j ACCEPT

# OUTPUT stealth: sem ICMP, sem TCP RST não solicitado, sem erros IKEv1 não criptografados (N(AUTH_FAILED), etc.)
-A OUTPUT -o ens4 -p icmp -j DROP
-A OUTPUT -o ens4 -p tcp --tcp-flags RST RST -m conntrack --ctstate INVALID,NEW -j DROP
-A OUTPUT -o ens4 -p udp --sport 500 -m u32 --u32 "0>>22&0x3C@24&0x00FFFF01=0x00100500" -j DROP
-A OUTPUT -o ens4 -p udp --sport 4500 -m u32 --u32 "0>>22&0x3C@8=0&&0>>22&0x3C@28&0x00FFFF01=0x00100500" -j DROP
-A OUTPUT -o ens4 -p udp -m multiport --sports 500,4500 -m limit --limit 20/sec --limit-burst 40 -j ACCEPT
-A OUTPUT -o ens4 -p udp -m multiport --sports 500,4500 -j DROP
COMMIT
EOF
sudo netfilter-persistent save
```

> Se sua VM tiver franquia limitada de tráfego mensal (ex.: micro-VPS de 1 GB/mês), você também pode adicionar um timer `systemd` que monitora `/sys/class/net/ens4/statistics/tx_bytes` e bloqueia `UDP 500/4500` na saída caso o acumulado mensal atinja o teto definido. Em operação normal, cada boot frio consome apenas **~87 KB** de egresso total (cerca de **11.500 boots/mês por GB**).

---

## 8. Cadastrar e Provisionar Roteadores NX620v

No `nx-core`, cadastre um roteador e gere o bundle assinado `.nxacs.json`:

```sh
# 1. Cadastrar dispositivo (sincroniza automaticamente o peer no nx-edge via mTLS PQC)
printf '%s\n' "$ROUTER_ADMIN_PASS" | sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) \
  /usr/local/bin/nx-core device add --name "Casa-Principal" --lan-ip 192.168.1.1 --ssh-user admin --ssh-pass-stdin

# 2. Exportar bundle .nxacs.json (assinado com ML-DSA-65)
sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) \
  /usr/local/bin/nx-core device export-json --uid <UID> --out casa.nxacs.json
```

Aplique o `.nxacs.json` no NX620v conectado à LAN (`192.168.1.1`) pelo **app Android** (*Conexão do Roteador → Importar `.nxacs.json`*), ou prefira o fluxo recomendado de **convite 1-clique HPKE** via `nx-admin` abaixo (sem precisar exportar arquivos manualmente).

### Operação Diária, Convites HPKE e Auditoria
```sh
# Gerar convite de auto-cadastro HPKE pós-quântico (uso único, 24h)
sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) \
  /usr/local/bin/nx-core invite create --label amigo --max-uses 1 --ttl-hours 24

# Verificar integridade da cadeia de auditoria SHA3-256
sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) \
  /usr/local/bin/nx-core audit verify

# Kill Switch: revogar roteador e apagar credenciais do cofre imediatamente
sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) \
  /usr/local/bin/nx-core device revoke --uid <UID>
```

---

## 9. Painel Web de Administração Isolado (`nx-admin` · Somente WireGuard)

Para administrar dispositivos, pausar/reativar acessos, verificar a cadeia `SHA3-256`, apagar convites antigos e gerar **links universais clicáveis de convite HPKE** (`https://<usuario>.github.io/nx620v-suite/enroll/#t=nxinv1....`, customizável via `NX_CORE_INVITE_BASE_URL` ou `local` para `http://192.168.1.1:8620/enroll?t=...`) pelo navegador sem nunca expor nada na internet pública, implante o binário separado **`nx-admin`** sob usuário próprio sem acesso ao SQLite nem à KEK:

1. Gere um token Bearer compartilhado (`nx-core` ↔ `nx-admin`) e o hash PBKDF2 da senha de login web:
   ```sh
   sudo useradd --system --no-create-home --shell /usr/sbin/nologin nxadmin
   sudo install -d -o nxadmin -g nxadmin -m 0700 /etc/nx-admin
   openssl rand -hex 32 | sudo tee /etc/nx-core/admin.token >/dev/null
   sudo cp /etc/nx-core/admin.token /etc/nx-admin/core.token
   sudo chown nxcore:nxcore /etc/nx-core/admin.token && sudo chmod 0400 /etc/nx-core/admin.token
   sudo chown nxadmin:nxadmin /etc/nx-admin/core.token && sudo chmod 0400 /etc/nx-admin/core.token

   printf '%s\n' "$MINHA_SENHA_ADMIN" | /usr/local/bin/nx-admin hash-password | sudo tee /etc/nx-admin/password.hash >/dev/null
   sudo chown nxadmin:nxadmin /etc/nx-admin/password.hash && sudo chmod 0400 /etc/nx-admin/password.hash
   ```
2. Adicione `NX_CORE_ADMIN_TOKEN_FILE=/etc/nx-core/admin.token` em `/etc/nx-core/env` e crie `/etc/nx-admin/env`:
   ```env
   NX_ADMIN_LISTEN=10.14.0.1:7560
   NX_ADMIN_CORE_URLS=http://127.0.0.1:7558,http://127.0.0.1:7559
   NX_ADMIN_CORE_TOKEN_FILE=/etc/nx-admin/core.token
   NX_ADMIN_PASSWORD_HASH_FILE=/etc/nx-admin/password.hash
   ```
3. Instale `nx-acs/deploy/nx-admin.service`, libere `7560/tcp` no firewall **exclusivamente para o seu peer WireGuard pessoal** (ex.: `10.14.0.2/32`, bloqueando `10.14.0.10` / `nx-edge`) e acesse `http://10.14.0.1:7560` com o túnel WireGuard ativo.
4. Ao clicar em **Gerar Convite**, o `nx-admin` abre automaticamente a janela TLS 1.3 no `nx-edge` e exibe o link universal clicável (`https://<usuario>.github.io/nx620v-suite/enroll/#t=nxinv1....` — clicável no WhatsApp/Telegram com o ticket mantido 100% local no fragmento `#t=`), o link direto LAN (`/enroll?t=...`), o link direto do App Android (`nx620v://enroll?t=...`) e o token compacto com pinagem dupla (`cert_sha256` + `mldsa_sha256`). Quando o convidado abre conectado à LAN do NX620v dele, a suíte embarcada cifra a senha Superadmin localmente com HPKE pós-quântico, aplica IPSec/TR-069 e salva o *Kill Switch*. Assim que o convite é usado ou expira, a porta `8443` fecha automaticamente de volta para Black-Hole (0 bytes).
5. **Auto-reparo de mudança de IP LAN:** se o proprietário alterar o IP LAN do NX620v depois do cadastro, o `nx-router` detecta a mudança em `br0` e sincroniza automaticamente `nx-core`, `nx-edge` e `DEV2_IPSEC_CFG` via `POST /v1/update-lan-ip` pelo próprio túnel IPSec (`:7547`), mantendo a porta `8443` fechada.

---

## 10. Atualização sem Downtime (Rolling Update nas 2 Instâncias)

As migrações SQLite do `nx-core` são estritamente aditivas (`ALTER TABLE ... DEFAULT ...`), permitindo atualizar as réplicas ativo-ativo **uma por vez** sem derrubar o serviço nem perder eventos de boot:

1. **Instância `nx-core` — troca atômica do binário e restart alternado (`nx-core@1` → `nx-core@2`):**
   ```sh
   sudo install -m 0755 nx-core-linux-arm64 /usr/local/bin/nx-core.new
   sudo mv -f /usr/local/bin/nx-core.new /usr/local/bin/nx-core

   # Reinicia réplica 1 enquanto réplica 2 continua atendendo o nx-edge e nx-admin
   sudo systemctl restart nx-core@1
   curl -fsS http://127.0.0.1:7558/healthz

   # Somente após réplica 1 saudável, reinicia réplica 2
   sudo systemctl restart nx-core@2
   curl -fsS http://127.0.0.1:7559/healthz
   ```
2. **Painel `nx-admin` (na mesma instância `nx-core`):**
   ```sh
   sudo install -m 0755 nx-admin-linux-arm64 /usr/local/bin/nx-admin.new
   sudo mv -f /usr/local/bin/nx-admin.new /usr/local/bin/nx-admin
   sudo systemctl restart nx-admin
   ```
3. **Instância `nx-edge` (DMZ):** o `strongSwan` continua ativo com as SAs IPSec intactas durante o restart rápido (< 1 s) do binário `nx-edge`, que reconcilia peers e janela de convite automaticamente ao subir:
   ```sh
   sudo install -m 0755 nx-edge-linux-amd64 /usr/local/bin/nx-edge.new
   sudo mv -f /usr/local/bin/nx-edge.new /usr/local/bin/nx-edge
   sudo systemctl restart nx-edge
   curl -fsS http://127.0.0.1:7546/healthz
   ```
