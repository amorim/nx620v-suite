# Como travar EARFCN 4G sem fixar PCI

A interface original do NX620v rejeita cell lock 4G se o campo PCI ficar vazio (`errorcode: 9007` em `DEV2_LTE_4G_CELL_LOCK`). Isso atrapalha quando você quer isolar uma portadora inteira (por exemplo, para medir setores diferentes na mesma frequência ou aguardar um satélite D2D cujo PCI muda a cada passagem).

O baseband MediaTek T750 aceita lock de EARFCN sem PCI direto via `AT+EMMCHLCK`.

## Pela interface web

1. Abra a aba **Rádio, Bandas & Locks**.
2. Em **Lock 4G EARFCN (sem PCI obrigatório)**, informe o EARFCN desejado (por exemplo `3425` para B7 Starlink ou `1850` para B3).
3. Deixe o campo **PCI** em branco.
4. Escolha o modo `3` (idle + conectado) e clique em **Travar EARFCN**.

O backend automaticamente coloca o modem em `4G Only` (`AT+ERAT=3`), grava o `AT+EMMCHLCK` e faz um ciclo de rádio (`AT+CFUN=4` -> `AT+CFUN=1`).

## Pela CLI

```powershell
python cli/nx620v_suite.py lock-earfcn 3425
```

Para travar também um PCI específico quando quiser:

```powershell
python cli/nx620v_suite.py lock-earfcn 1850 --pci 100
```

## Via comando AT direto (terminal root ou console AT)

```sh
/usr/sbin/mobile_cli send_at_cmd 'AT+ERAT=3'
/usr/sbin/mobile_cli send_at_cmd 'AT+EMMCHLCK=1,7,0,3425,,3'
/usr/sbin/mobile_cli send_at_cmd 'AT+CFUN=4'
sleep 1.5
/usr/sbin/mobile_cli send_at_cmd 'AT+CFUN=1'
```

Os campos de `AT+EMMCHLCK` são:

| Posição | Valor | Significado |
|---|---|---|
| 1 | `1` | Habilitar lock (`0` desabilita) |
| 2 | `7` | RAT (`7` = 4G LTE, `2` = 3G UMTS, `0` = 2G GSM) |
| 3 | `0` | Flag GSM 1900 (`0` para LTE/UMTS) |
| 4 | `3425` | EARFCN alvo |
| 5 | *(vazio)* | PCI omitido (`,,` deixa qualquer PCI daquela portadora conectar) |
| 6 | `3` | Modo (`0` = apenas idle, `3` = idle + conectado) |

## Armadilhas comuns

- **Modem em `5G Only` retorna `+CME ERROR: 100`**: o T750 recusa `AT+EMMCHLCK` com RAT LTE se o 4G não estiver habilitado no `AT+ERAT`. Garanta `AT+ERAT=3` (4G Only) ou `AT+ERAT=19` (4G+5G) antes.
- **O lock persiste na NVRAM após reboot**: reiniciar o roteador não remove `AT+EMMCHLCK`. Para limpar tudo e voltar à rede normal:

```powershell
python cli/nx620v_suite.py unlock --rat 5g
```

Ou via AT:

```sh
/usr/sbin/mobile_cli send_at_cmd 'AT+EMMCHLCK=0'
/usr/sbin/mobile_cli send_at_cmd 'AT+ERAT=22'
/usr/sbin/mobile_cli send_at_cmd 'AT+CFUN=4' && sleep 1.5 && /usr/sbin/mobile_cli send_at_cmd 'AT+CFUN=1'
```
