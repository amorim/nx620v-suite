# Primeiros passos

Este tutorial vai do repositório recém-clonado até a interface web mostrando telemetria ao vivo do modem, controle da ventoinha funcionando e um shell root aberto na aba Engenharia.

## Pré-requisitos

- Roteador TP-Link NX620v acessível na rede local (normalmente `192.168.1.1`).
- Senha da conta de administrador (`/superadmin`, usada também no SSH Dropbear).
- Python 3.12+ (recomendado usar `uv` para criar o ambiente virtual).
- Cliente `ssh` disponível no `PATH` (no Windows 10/11 o OpenSSH já vem instalado; no Linux/macOS também).

## 1. Preparar o arquivo `.env`

Na raiz do projeto, crie o `.env` a partir do modelo:

```powershell
Copy-Item .env.example .env
```

Edite o `.env` com os dados do seu equipamento:

```env
NX620V_HOST=192.168.1.1
NX620V_ADMIN_PASS=sua_senha_admin
NX620V_PORT=8620
NX620V_BIND=127.0.0.1
NX620V_UI_PIN=
NX620V_SSH_STRICT_HOST_KEY=0
```

Por padrão o servidor escuta apenas em `127.0.0.1` (máquina local). Se você pretende acessar o painel a partir de outros aparelhos na LAN, defina `NX620V_BIND=0.0.0.0` **e** configure um `NX620V_UI_PIN` forte para proteger a API e o terminal root. `NX620V_SSH_STRICT_HOST_KEY` vem em `0` porque o Dropbear do NX620v gera uma chave RSA efêmera em RAM a cada reboot/reinício do SSH (use `1` apenas se desejar pinagem TOFU estrita).

## 2. Instalar dependências e iniciar o servidor

```powershell
uv venv .venv --python 3.12
uv pip install --python .\.venv\Scripts\python.exe -r web\requirements.txt
.\.venv\Scripts\python.exe web\run.py
```

No Windows, você também pode iniciar com um duplo clique em `iniciar-suite.bat`. Quando aparecer `Uvicorn running on http://127.0.0.1:8620`, abra `http://127.0.0.1:8620`.

Na primeira conexão, o backend faz login em `/superadmin` via TR-181 e habilita automaticamente o SSH Dropbear local com `sessionLifeTime=7200` (2 horas). Você não precisa ativar nada manualmente na página original da TP-Link.

## 3. Conferir telemetria na Visão Geral

Em poucos segundos o indicador de WebSocket no topo muda para **Ao vivo** e os quatro cards principais passam a exibir:

1. **Celular 5G / 4G**: banda, ARFCN, PCI, RSRP, SINR e RSRQ.
2. **Starlink D2D**: estado do modo caçador no EARFCN 3425.
3. **Wi-Fi 2.4G (`ra0`)** e **Wi-Fi 5G (`rai0`)**: canal, largura de banda, potência, temperatura do chip e ocupação do canal.

Abaixo deles, o bloco de sistema mostra CPU (uso, MHz, governor e conexões NAT), RAM, temperaturas de SoC/PAs/Wi-Fi e o controle rápido do cooler.

## 4. Testar a CLI (opcional)

A CLI em `cli/` roda sem instalar pacotes externos. Com a variável `NX620V_ADMIN_PASS` exportada (ou passando `--admin-pass`):

```powershell
python cli/nx620v_suite.py status
python cli/nx620v_suite.py cells
```

## 5. Abrir o terminal root no navegador

1. No canto superior direito do painel web, marque a caixa **Eng** para destravar a aba de Engenharia.
2. Clique no último ícone da barra lateral (**Engenharia**).
3. No card **Terminal Root SSH**, clique em **Conectar**.
4. Aguarde o prompt `#` e teste um comando simples:

```sh
id
cat /proc/uptime
```

Você está em um shell `BusyBox ash` real com `UID 0`. A partir daqui, siga os guias práticos em [`docs/how-to/`](../index.md) para locks de frequência, 160 MHz ou curva de ventoinha.
