# Acesso root via SSH e terminal web (BusyBox ash)

O login SSH do NX620v com o usuário `admin` entrega privilégio total de `root` (`UID 0 / GID 0`):

```text
admin:...:0:0:root:/:/bin/sh
```

O shell embarcado é o **BusyBox `ash` (`/bin/sh`)**, não GNU `bash`.

## 1. Usando o terminal root embutido na dashboard

1. Marque **Eng** no canto superior direito da interface web.
2. Abra a aba **Engenharia**.
3. No card **Terminal Root SSH**, clique em **Conectar**.

O terminal usa `xterm.js` no navegador conectado ao WebSocket `/ws/terminal`, que abre um shell root (`open_session()` + `invoke_shell()` sem `get_pty()`) via Paramiko no backend — evitando o wrapper de login/rate-limit que o Dropbear da TP-Link aciona quando recebe `pty-req`. O serviço entrega cores ANSI, edição de linha, histórico nas setas, `Ctrl+C`, `Ctrl+L`, prompt `root@NX620v:/#` e comandos contínuos (`dmesg`, `ubus listen`, `ping`).

Se o Dropbear estiver desligado (por exemplo, logo após um reboot do roteador), o backend tenta reabilitá-lo automaticamente via `/superadmin` antes de abrir a sessão SSH interativa.

## 2. Conectando pelo seu próprio terminal (OpenSSH)

Primeiro garanta que o Dropbear está ativo (pelo botão **Renovar SSH** na aba Hardware, ou pela CLI):

```powershell
python cli/nx620v_suite.py enable-ssh --lifetime 7200
```

Depois conecte interativamente:

```powershell
ssh -4 admin@192.168.1.1
```

### Peculiaridades do Dropbear no NX620v

- **Canal `exec` desabilitado**: rodar `ssh admin@192.168.1.1 "ls"` falha com `exec request failed on channel 0`. Para automação via OpenSSH, passe comandos pela entrada padrão com `-T`:
  ```powershell
  "export PATH=/sbin:/usr/sbin:/bin:/usr/bin; uptime" | ssh -4 -T admin@192.168.1.1
  ```
- **Tempo de vida da sessão (`sessionLifeTime`)**: por padrão o firmware sobe o Dropbear com `sessionLifeTime=0` e encerra o daemon depois de inatividade. Ajustar `sessionLifeTime=7200` em `DEV2_SSH_CFG` mantém o serviço ativo por 2 horas.
- **`PATH` reduzido**: sessões não-interativas muitas vezes não incluem `/sbin` nem `/usr/sbin`. Exporte `PATH=/sbin:/usr/sbin:/bin:/usr/bin` para achar `iwpriv`, `ethtool`, `mobile_cli`, `tcpdump` e `route`.
- **Não sobrevive a reboot**: ao reiniciar o roteador, o Dropbear volta desligado até ser reativado via `/superadmin`.

## 3. Onde você pode gravar arquivos (SquashFS vs UBIFS)

| Ponto de montagem | Sistema de arquivos | Modo | Persiste no reboot? | Uso recomendado |
|---|---|---|---|---|
| `/` (`/etc`, `/bin`, `/lib`) | `squashfs` | `ro` (somente leitura) | Sim (imagem fixa) | Não editável direto; use `mount --bind` para testes em runtime |
| `/data` (`/dev/ubi5_5`) | `ubifs` | `rw` (~245 MB) | **Sim** | Scripts, binários ARM64 estáticos, logs |
| `/var` e `/tmp` | `ramfs` | `rw` | Não | Arquivos temporários, capturas `.pcap` |
