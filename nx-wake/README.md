# Executável Desktop `NX620v-Suite` (`nx-wake/`) — Instalador & Gatilho Offline

Código-fonte do binário único publicado nas **[Releases](https://github.com/londresarthur/nx620v-suite/releases/latest)** (`NX620v-Suite-Windows-x64.exe`, `NX620v-Suite-Windows-arm64.exe`, `NX620v-Suite-macOS-arm64`, `NX620v-Suite-macOS-x64`, `NX620v-Suite-Linux-x64`, `NX620v-Suite-Linux-arm64`).

Binário nativo minimalista (~6,8–7,6 MB, zero Python, zero `ssh` externo, zero servidor rodando no PC) que faz tudo em 1 clique na LAN:
- **Na 1ª execução:** baixa e instala automaticamente o `nx-router` no TP-Link NX620v (com verificação SHA-256 + ELF ARM64) e abre `http://192.168.1.1:8620` no navegador.
- **Depois da instalação:** com o Boot Automático ativo, o executável torna-se **desnecessário** (todo o uso diário ocorre direto no navegador). No modo 100% offline (sem Boot Automático), basta abrir novamente **esse mesmo executável** caso o NX620v reinicie para acordar o painel em poucos segundos.

## Como funciona
1. **Descoberta automática do gateway:** identifica automaticamente o IP do NX620v na LAN (padrão `192.168.1.1`) sondando `:8620/healthz` e `/cgi/getGDPRParm` nas sub-redes privadas locais.
2. **Caminho rápido (< 100 ms):** se `http://192.168.1.1:8620/healthz` já responder `nx-router ok`, abre o navegador imediatamente sem sequer pedir senha.
3. **Boot frio (quando o NX620v reiniciou):**
   - Habilita o Dropbear local via API GDPR (`HTTP/1.1 Keep-Alive`, com logout imediato para não travar a interface da TP-Link);
   - Executa `/data/nx-router/nx-router start` + watchdog local em RAM (`/tmp/nx-router-wd.sh`) via SSH nativo Go;
   - Aguarda `/healthz` responder `nx-router ok` e abre o painel no navegador.
4. **1ª instalação automática (zero Python):** se `/data/nx-router/nx-router` ainda não existir no roteador (ou ao usar `--install` / `--file`), baixa automaticamente a última release `nx-router-linux-arm64` no GitHub Releases com verificação **SHA-256** (`asset.digest` ou `SHA256SUMS.txt`) e cabeçalho **ELF AArch64**, verifica espaço livre em `/data` (`>= 35 MB`), envia o binário via OpenSSL base64 + conferência SHA-256 no roteador, executa `nx-router.new install` (troca atômica com backup `.old`), aplica *seed* de `admin_pass` quando vazio e inicia o watchdog RAM.
5. **Configuração segura:** no 1º uso interativo, pergunta o IP (com o gateway detectado como padrão) e a senha Superadmin (sem eco) e oferece salvar em `config.json` (`0600`) no diretório de configuração do usuário. Também aceita `.env` ou variáveis `NX620V_HOST` / `NX620V_ADMIN_PASS`.

## Opções úteis
```sh
./NX620v-Suite-Linux-x64                                # auto-instala (se ausente), acorda o NX620v e abre o navegador
./NX620v-Suite-Linux-x64 --https                        # abre o painel em HTTPS em vez de HTTP na LAN
./NX620v-Suite-Linux-x64 --no-browser                   # apenas instala/acorda o nx-router sem abrir navegador
./NX620v-Suite-Linux-x64 --install                      # força instalação/atualização online a partir do GitHub Releases
./NX620v-Suite-Linux-x64 --file ./nx-router-linux-arm64 # instala/atualiza offline usando um binário local (SHA-256 conferido)
./NX620v-Suite-Linux-x64 --watch                        # modo sentinela na LAN: vigia /healthz e re-acorda após reboot
./NX620v-Suite-Linux-x64 --reset-config                 # redefine IP e senha salvos
```

## Compilar todas as plataformas (Windows / macOS / Linux)
```sh
cd nx-wake
go test -v ./...

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/NX620v-Suite-Windows-x64.exe .
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/NX620v-Suite-Windows-arm64.exe .
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/NX620v-Suite-macOS-arm64 .
CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/NX620v-Suite-macOS-x64 .
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/NX620v-Suite-Linux-x64 .
CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/NX620v-Suite-Linux-arm64 .
```
