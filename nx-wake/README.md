# `nx-wake` — Instalador e Gatilho Offline Universal para PC (Windows / macOS / Linux)

Binário nativo minimalista (~6,8–7,6 MB, zero Python, zero `ssh` externo, zero servidor rodando no PC) que faz tudo em 1 clique na LAN: **na 1ª execução instala automaticamente o `nx-router` no TP-Link NX620v (com verificação SHA-256 + ELF ARM64); nas execuções seguintes apenas acorda o `nx-router` embarcado e abre `http://192.168.1.1:8620` no navegador padrão** (use `--https` se preferir abrir em HTTPS).

## Como funciona
1. **Descoberta automática do gateway:** identifica automaticamente o IP do NX620v na LAN (padrão `192.168.1.1`) sondando `:8620/healthz` e `/cgi/getGDPRParm` nas sub-redes privadas locais.
2. **Caminho rápido (< 100 ms):** se `https://192.168.1.1:8620/healthz` já responder `nx-router ok`, abre o navegador imediatamente sem sequer pedir senha.
3. **Boot frio (quando o NX620v reiniciou):**
   - Habilita o Dropbear local via API GDPR (`HTTP/1.1 Keep-Alive`, com logout imediato para não travar a interface da TP-Link);
   - Executa `/data/nx-router/nx-router start` + watchdog local em RAM (`/tmp/nx-router-wd.sh`) via SSH nativo Go;
   - Aguarda `/healthz` responder `nx-router ok` e abre o painel no navegador.
4. **1ª instalação automática (zero Python):** se `/data/nx-router/nx-router` ainda não existir no roteador (ou ao usar `--install` / `--file`), baixa automaticamente a última release `nx-router-linux-arm64` no GitHub Releases com verificação **SHA-256** (`asset.digest` ou `SHA256SUMS.txt`) e cabeçalho **ELF AArch64**, verifica espaço livre em `/data` (`>= 35 MB`), envia o binário via OpenSSL base64 + conferência SHA-256 no roteador, executa `nx-router.new install` (troca atômica com backup `.old`) e inicia o watchdog RAM.
5. **Configuração segura:** no 1º uso interativo, pergunta o IP (com o gateway detectado como padrão) e a senha `/superadmin` (sem eco) e oferece salvar em `config.json` (`0600`) no diretório de configuração do usuário — nos cliques seguintes abre direto sem perguntar novamente. Também aceita `.env` ou variáveis `NX620V_HOST` / `NX620V_ADMIN_PASS`.

## Opções úteis
```sh
nx-wake                                # auto-instala (se ausente), acorda o NX620v e abre o navegador
nx-wake --no-browser                   # apenas instala/acorda o nx-router sem abrir navegador
nx-wake --install                      # força instalação/atualização online a partir do GitHub Releases
nx-wake --file ./nx-router-linux-arm64 # instala/atualiza offline usando um binário local (SHA-256 conferido no roteador)
nx-wake --watch                        # modo sentinela na LAN: vigia /healthz e re-acorda após reboot
nx-wake --reset-config                 # redefine IP e senha salvos
```

## Compilar todas as plataformas (Windows / macOS / Linux)
```sh
cd nx-wake
go test -v ./...

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/windows-amd64/nx-wake.exe .
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/windows-arm64/nx-wake.exe .
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/macos-arm64/nx-wake .
CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/macos-amd64/nx-wake .
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/linux-amd64/nx-wake .
CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/linux-arm64/nx-wake .
```
