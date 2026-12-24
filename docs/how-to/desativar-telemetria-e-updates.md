# Como desativar telemetria externa e atualizações automáticas

De fábrica, o firmware original do NX620v sobe com vários agentes externos de gerenciamento remoto, nuvem e verificação/forçamento de firmware habilitados:

- **TR-069 (`DEV2_MANAGEMENT_SERVER`)**: `EnableCWMP=1` e `PeriodicInformEnable=1` apontando por padrão para `https://tauc-cwmp-server.tplinkcloud.com`.
- **Atualizações automáticas / forçadas**: `FW_CHECK` (`Enable=1`), `FW_AUTO_UPGRADE` e `FW_FORCE_UPGRADE` (`Enable=1`).
- **Coleta BulkData**: `DEV2_BULKDATA`.
- **Daemons em execução**: `cwmp` (TR-069), `obuspa` (TR-369 USP/MQTT), `cloud-brd`, `cloud_client`, `cloud_https` (TP-Link Cloud) e `qoeStatisticsHandler`.

Se você quer evitar que um update remoto sobrescreva comportamentos de bancada (ou simplesmente cortar tráfego para servidores da TP-Link/operadora), o `nx620v-suite` oferece desativação em um clique com reversão completa.

## Pela interface web

1. Abra a aba **Hardware & Cooler**.
2. No card **Privacidade, Telemetria Externa & Auto-Upgrade**, clique em **Desativar Telemetria & Auto-Upgrade**.

O backend faz três coisas nessa ordem:

1. Lê o estado atual dos objetos TR-181 e guarda um snapshot em `privacy_backup_json` no SQLite local (apenas na primeira vez, preservando os valores originais de fábrica).
2. Grava `0` de forma persistente via TR-181 em `DEV2_MANAGEMENT_SERVER` (`enableCWMP`, `periodicInformEnable`, `upgradesManaged`), `FW_CHECK`, `FW_AUTO_UPGRADE`, `FW_FORCE_UPGRADE` e `DEV2_BULKDATA`.
3. Envia `killall -STOP` para os 6 daemons (`cwmp`, `obuspa`, `cloud-brd`, `cloud_client`, `cloud_https`, `qoeStatisticsHandler`). Usar `SIGSTOP` em vez de `SIGKILL` congela os processos sem disparar o supervisor de respawn do firmware.

Os badges do card atualizam na hora mostrando `OFF` nos campos TR-181 e `PAUSED` nos daemons.

## Como reverter

No mesmo card, clique em **Reverter para Padrão**. O serviço:

1. Restaura exatamente os valores salvos no snapshot `privacy_backup_json` (ou os padrões originais se não houver snapshot).
2. Envia `killall -CONT` para retomar todos os daemons pausados.

## Via API HTTP

```powershell
# Consultar estado atual
Invoke-RestMethod http://127.0.0.1:8620/api/suites/privacy

# Desativar tudo
Invoke-RestMethod -Method Post http://127.0.0.1:8620/api/suites/privacy/disable

# Reverter
Invoke-RestMethod -Method Post http://127.0.0.1:8620/api/suites/privacy/revert
```
