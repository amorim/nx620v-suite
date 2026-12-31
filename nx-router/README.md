# nx-router

> [!CAUTION]
> **EXPERIMENTAL, NÃO OFICIAL E SEM GARANTIA. USE POR SUA CONTA E RISCO.**
> Os autores não assumem nenhuma responsabilidade por danos ao aparelho, perda de garantia, perda de perfis de eSIM, falta de internet ou qualquer outro prejuízo.
> O programa roda como root no roteador. Se você não sabe desfazer uma configuração errada, não instale.

Painel do NX620v em um binário único, para rodar **dentro do roteador**, sem PC e sem SSH.
A página é a mesma do projeto (`web/static`), embutida no programa.

**Estado:** paridade 100% validada ao vivo no NX620v (firmware 1.3.0, `aarch64`), em binário único estático (`~14,6 MB`), com HTTP + HTTPS na porta `:8620`, PIN opcional (PBKDF2-SHA256), LED Phone (`PHN`), sincronização WebSocket e todos os módulos portados (incluindo Speedtest WAN/LAN, NetLoad em RAM, calibração E0 de 160 MHz e Mapa Anatel em SQLite sob demanda). Consumo típico de ~20–42 MB de RAM (`GOMEMLIMIT=96 MiB`).

| Módulos no binário embarcado (`nx-router`) |
|---|
| Visão geral, console AT, eSIM (ler, ativar, renomear, apagar, avisos, baixar perfil), rádio, predefinições, SIM, SMS, Wi-Fi e 160 MHz (calibração E0), ventoinha, hardware, privacidade (ciente de CWMP/`nx-acs`), logs, terminal, Starlink, gravação, aviso após reiniciar, Speedtest WAN (Ookla CLI) + LAN (HTTP navegador e `nx_speedd`), NetLoad em RAM e Mapa Anatel (streaming XZ + SQLite sob demanda) |

## Instalar ou atualizar (zero Python)

A instalação inicial e o gatilho offline são feitos pelo **executável único das [Releases](https://github.com/londresarthur/nx620v-suite/releases/latest)** (`NX620v-Suite-Windows/macOS/Linux`) ou pelo **app Android** (toque em **Acordar pela LAN**):

```sh
# 1a execução (instala automaticamente com verificação SHA-256) e uso diário:
./NX620v-Suite-Linux-x64

# Ou instalação offline a partir de um binário local:
./NX620v-Suite-Linux-x64 --file ./nx-router-linux-arm64 --install
```

Depois de instalado em `/data/nx-router/`, o próprio `nx-router` verifica novas releases no GitHub e permite atualizar ou fazer rollback em 1 clique pelo painel Web (**Configurações → Atualizações do painel**) ou pelo app Android (**Aplicativo → Painel no Roteador**). PIN e configurações são preservados.

## Compilar (Go 1.27 ou mais novo)

Dentro de `nx-router`:

```sh
go run ./tools/pack
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/nx-router .
go test .
```

Dependências diretas em Go: [euicc-go](https://github.com/damonto/euicc-go) (eSIM SGP.22), `modernc.org/sqlite` (SQLite puro sem CGO para Anatel e histórico de Speedtest), `github.com/ulikunitz/xz` (decodificação streaming LZMA2 da base Anatel) e `golang.org/x/crypto/x509roots/fallback` (raízes CA embutidas para TLS no firmware sem `/etc/ssl/certs`).

## Usar no roteador

```sh
/data/nx-router/nx-router set-pin    # uma vez; mínimo de 6 caracteres
/data/nx-router/nx-router set-pass   # senha de administrador; também dá para usar Config. na página
/data/nx-router/nx-router start      # inicia em segundo plano no roteador
/data/nx-router/nx-router status
/data/nx-router/nx-router stop

# Ou no PC (Windows/macOS/Linux), basta abrir o mesmo executável das Releases (acorda o modem e abre o navegador):
./NX620v-Suite-Linux-x64
```

- `start` se solta da sessão SSH, espera o painel abrir e só então termina. Se já estiver rodando, não faz nada.
- O código de saída é 0 em caso de sucesso e 1 em caso de erro.
- A porta padrão é a 8620, aberta só na rede local (IPv4 da `br0`) e em `127.0.0.1`, atendendo **HTTP e HTTPS** na mesma porta com certificado ECDSA P-256 autoassinado persistido em `/data/nx-router/tls/`.
- `config.json` fica ao lado do programa (permissão `0600`) com PIN opcional salvo em hash PBKDF2-SHA256 (`pin_hash`) e senha de administrador da API TP-Link.
- A base SQLite `/data/nx-router/nx-data.db` (Anatel + histórico Speedtest) só é criada sob demanda no primeiro uso, preservando a NAND UBIFS.
- Logs (`/tmp/nx-router.log`, até 256 KB), gravações (até 10 de 8 MB) e binários auxiliares (`nx_netload`, `nx_speedd`) ficam exclusivamente em RAM (`/tmp` / `/var/tmp`).
- Sem página aberta, o painel não consulta o modem, exceto com gravação, Starlink, ventoinha ou guarda de 160 MHz ligados.
- A senha de administrador é usada na API da TP-Link: nome e rádio do Wi-Fi, trava 5G, WAN, privacidade e TR-181.
- As gravações ficam em `/tmp` (até 10, com 8 MB cada) e somem ao reiniciar o roteador. Exporte antes.
- Ao parar, ou se o painel cair, o controle da ventoinha volta ao firmware.
- Não use dois painéis no mesmo roteador ao mesmo tempo.

O PIN dá acesso ao console AT e ao shell root no roteador. Nunca exponha a porta `:8620` à internet (o servidor vincula-se exclusivamente a `br0` e `127.0.0.1`).

## Baixar perfil de eSIM

- Não usa o `lpac`. O protocolo é da `euicc-go`; o painel leva os comandos ao chip por `AT+CGLA`, em blocos de 100 bytes.
- O roteador precisa de internet por um perfil ativo. Se a operadora em uso só entrega IPv6, um servidor que só tem IPv4 fica inacessível.
- O certificado do servidor é conferido pelas autoridades de eSIM (GSMA). Se não for reconhecido, o painel segue e registra: no download, quem autentica o servidor é o chip; nos avisos, ninguém confere.
- O IMEI só é enviado se a opção for marcada. O código de ativação não vai para o registro.
- Se a resposta final se perder, nada é reenviado: a lista de perfis do chip decide o resultado.
- Não pare o painel nem desligue o roteador durante a instalação.

## Bot do Telegram

- O código fica em `telegram/`. `Service` liga, configura e vincula; `Bot` atende; `guard.go` cuida das trocas de rede com retorno.
- Todo texto passa por `Lang.T(pt, en)`. Um comando novo entra em `commands`, com o nome e a descrição nos dois idiomas.
- O token fica em `telegram.json`, com permissão `0600`, e nunca sai pela API nem pelo registro.
- Os testes simulam o Telegram, o modem e a queda da internet: `go test ./telegram`.
- Uso: [docs/how-to/bot-telegram.md](../docs/how-to/bot-telegram.md).

## Telefone (VoLTE e VoWiFi)

- Os programas são de outro repositório, [nx620v-phone](https://github.com/diogosilvan/nx620v-phone), com licença AGPL-3.0, e **não fazem parte deste binário**. `vowifi/` baixa cada pacote quando o usuário pede, confere o SHA-256 fixado em `service.go` e conversa com os programas por HTTP em `127.0.0.1`.
- Pacote básico, em `bin/`: `mdd-sip` (ramal na porta 5062/UDP do IP da LAN) e `mdd-volte` (chamadas do modem). Pacote opcional, em `wifi/`: `mdd-vowifi` (túnel, registro e voz) e `mdd-aka-at` (autenticação no chip por AT). Só um caminho roda por vez.
- No VoLTE, o painel liga o IMS do modem e anota isso em disco, para devolvê-lo ao que era mesmo depois de uma queda. O registro é conferido por `AT+CIREG?`, porque a chave do firmware responde "desligado" mesmo com o modem registrado.
- `line.go` lê ICCID, IMSI e IMEI na partida e gera a configuração em `/tmp/nx-vowifi` (RAM, `0600`), apagada ao desligar. O IMEI é sempre o do aparelho. Nada disso sai pela API nem pelo registro.
- Em `/data/nx-vowifi` ficam os programas e os SMS recebidos; a senha do ramal fica em `vowifi.json`, ao lado da configuração do painel, com permissão `0600`.
- Uma falha dos programas é tentada de novo após 1, 3, 9, 27 e, no máximo, 30 minutos, porque cada partida autentica na operadora.
- Para trocar a versão, crie uma tag `vX.Y.Z` no nx620v-phone, que compila e publica os dois pacotes, e atualize juntos `pkgVersion`, `phoneSHA` e `wifiSHA`.
- Testes: `go test ./vowifi`. Com `NX_VOWIFI_BIN` apontando para `mdd-aka-at`, `mdd-vowifi` e `mdd-sip` compilados para o computador, `TestRealPrograms` confere a configuração com eles, sem operadora.
- Uso: [docs/how-to/vowifi.md](../docs/how-to/vowifi.md).

## Regressão e testes

O pacote traz a suíte de regressão autônoma em Go (`testdata/golden.json.gz` com 600 respostas de telemetria, `testdata/parity.json.gz` com 379 sequências de comandos, além dos testes de TLS/PIN/WS, E0/NetLoad, Speedtest/Anatel e contrato de rotas em `TestTodasAsRotas`). Rode `go run ./tools/pack && go vet ./... && go test -count=1 ./...` antes de publicar.

## Ver a página sem roteador

```sh
NX_SIM_ADDR=127.0.0.1:8622 go test -run Demonstracao -timeout 0 .
```

Troque `NX_SIM_ADDR` por `NX_FULL_ADDR` para ver todas as abas com respostas gravadas,
ou por `NX_ESIM_ADDR` para baixar um perfil com chip e operadora simulados.
O PIN da simulação é `pin-de-teste`.

## Acompanhar o projeto original

O branch `main` é uma cópia do original; o porte fica no branch `nx-router`.

```sh
git fetch origin                  # origin = londresarthur/nx620v-suite
git switch main && git merge --ff-only origin/main && git push fork main
git switch nx-router && git merge main
```

Depois, em `nx-router`: rode os três geradores da seção de paridade, `go run ./tools/pack` e `go test .`.
Os testes apontam rotas que faltam e comandos que mudaram; funções novas na página precisam ser portadas à mão.
Se o original mudou de versão, atualize `version` em `server.go`.

As versões publicadas usam a tag `nx-router-vX.Y.Z-N`: `X.Y.Z` é a versão do original e `N`, a do porte.
Para publicar, ajuste `version` e `RELEASE_NOTES.md` e envie a tag; o GitHub testa, compila e cria a pre-release:

```sh
git tag nx-router-v1.2.3-1 && git push fork nx-router-v1.2.3-1
```

## Licença

O `nx-router` é um porte do backend do [nx620v-suite](https://github.com/londresarthur/nx620v-suite) e segue a mesma licença, **GNU GPL 3.0** ([LICENSE](LICENSE)).
Os componentes de terceiros e suas licenças estão em [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt).

Ao distribuir o binário, inclua os dois arquivos e ofereça o código-fonte da mesma versão, por exemplo com um link para o commit.
Se mudar a página ou as dependências, rode `python tools/gen_licenses.py` (precisa de `npm ci` em `web/frontend`).
