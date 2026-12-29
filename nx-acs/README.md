# `nx-acs` v2.0 (PQC Zero-Trust) — `nx-edge` (DMZ) + `nx-core` (Cofre Isolado)

Arquitetura de gatilho automático pós-reboot em **2 instâncias isoladas** (VMs, containers ou servidores distintos) com **criptografia pós-quântica (FIPS 203 / FIPS 204 / RFC 9180 — Go stdlib, `CGO_ENABLED=0`)**, túnel IPSec **efêmero** (*Zero Standing Access*) e suporte nativo a **CGNAT 4G/5G** sem colisão de sub-rede.

> Guia completo de implantação passo a passo (incluindo firewall *black-hole stealth* opcional): [`docs/how-to/servidor-nx-acs-self-hosted.md`](../docs/how-to/servidor-nx-acs-self-hosted.md).

## Arquitetura de Defesa em Profundidade

```text
NX620v (CGNAT) <-- IPSec NAT-T ~8s (256-bit PSK + AES-256) --> [Instância 1: nx-edge DMZ]
                                                                      |
                                          WireGuard Privado + mTLS 1.3 PQC (X25519MLKEM768)
                                          + Assinatura ML-DSA-65 (FIPS 204) + Anti-Replay
                                                                      |
                                                                      v
                                                         [Instância 2: nx-core (2 réplicas)]
                                                         • ZERO portas públicas
                                                         • Egresso bloqueado (air-gap)
                                                         • ZERO imports os/exec
                                                         • Cofre AES-256-GCM + AAD (KEK externa RO)
                                                         • Auditoria SHA3-256 encadeada
```

### Garantias de Segurança
1. **`nx-edge` (DMZ stateless):** única instância exposta a `UDP 500/4500` (com `iptables hashlimit` por IP + `strongSwan dos_protection=yes` + pré-filtragem stealth opcional no kernel). Não possui banco SQLite, senhas de roteador, chave privada de enrollment HPKE nem cliente SSH. Seu proxy `/edge/dial` só aceita discar `<router_lan_ip>:22` ou `:80` através da interface `xfrm<id>` ativa daquele dispositivo.
2. **`nx-core` (Cofre + Motor *trigger-only*):** 2 réplicas ativas (`nx-core@1` e `nx-core@2`) com failover automático, sem root (`User=nxcore`, `systemd` sandboxing máximo), sem `os/exec`, egresso de internet bloqueado, KEK de 256 bits montada somente leitura fora da instância (`/run/nx-core-kek/master.key`) e credenciais por roteador cifradas com DEK `AES-256-GCM` + `AAD`.
3. **Criptografia Pós-Quântica (PQC):**
   - `nx-edge ↔ nx-core`: **mTLS 1.3 PQC obrigatório** (`X25519MLKEM768` / `SecP384r1MLKEM1024`) + assinatura **`ML-DSA-65`** + nonce anti-replay.
   - Auto-cadastro (enrollment): **HPKE híbrido pós-quântico (`ML-KEM-768 + X25519 + HKDF-SHA256 + AES-256-GCM`)** selado para a chave pública do `nx-core` (nem o `nx-edge` consegue ler a senha em trânsito), protegido por código de convite e Kill Switch de revogação.
   - Túnel IPSec do roteador: **PSK aleatória de 256 bits** + **`AES-256-CBC`** (128 bits pós-quânticos sob Grover — CNSA 2.0), sufixo FQDN configurável (`NX_CORE_PEER_DOMAIN`, padrão `nxacs.local`) e encerramento imediato da SA pós-boot (`Zero Standing Access`).
4. **Watchdog local em RAM no NX620v:** iniciado junto com o `nx-router` para recuperar crashes em runtime sem depender da nuvem.

## Testes e Build

```sh
cd nx-acs
go vet ./...
go test -v -count=1 ./...

# Escolha GOARCH=amd64 ou GOARCH=arm64 conforme cada instância
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/nx-core ./cmd/nx-core
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/nx-admin ./cmd/nx-admin
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/nx-edge ./cmd/nx-edge
```

## Comandos Administrativos (`nx-core` via WireGuard)

```sh
# Inicializar PKI PQC + KEK externa
nx-core init-pki --out ./pki-out --core-ips 10.14.0.1 --edge-ips 10.14.0.10

# Criar dispositivo (sincroniza PeerSpec automaticamente com nx-edge via PQC mTLS)
printf '%s\n' "$ROUTER_PASS" | sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) \
  nx-core device add --name "Meu-NX620v" --lan-ip 192.168.1.1 --ssh-user admin --ssh-pass-stdin

# Gerar código de convite de uso único para auto-cadastro HPKE PQC
sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) nx-core invite create --label amigo --max-uses 1 --ttl-hours 24

# Exportar .nxacs.json assinado com ML-DSA-65
sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) nx-core device export-json --uid <UID> --out meu.nxacs.json

# Verificar integridade da cadeia de auditoria SHA3-256
sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) nx-core audit verify

# Revogar e apagar credenciais do cofre imediatamente
sudo -u nxcore env $(sudo grep -v '^#' /etc/nx-core/env | xargs) nx-core device revoke --uid <UID>
```
