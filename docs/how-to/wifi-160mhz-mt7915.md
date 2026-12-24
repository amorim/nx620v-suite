# Como ativar 160 MHz no Wi-Fi 5 GHz (MT7915)

No firmware original do NX620v, a página web e o modelo TR-181 (`DEV2_WIFI_RADIO`) só oferecem `20MHz`, `40MHz` e `80MHz` em 5 GHz porque o build foi compilado com `# INCLUDE_WIFI_160MHZ is not set` em `config.bba`.

Apesar disso, o hardware tem um chip **MediaTek MT7915** dedicado exclusivamente para `rai0` (5 GHz) com `DBDC_MODE=0`, e o driver `mt_wifi.ko` compilado no kernel já vem com suporte completo a `VHT_BW_160`, `HE_BW_160` (Wi-Fi 6) e tabelas SKU `BW160` / `RU996X2`.

## O que muda na prática (80 MHz 4×4 vs 160 MHz 2×2)

O MT7915 possui 4 cadeias RF físicas:

- Em **80 MHz**, cada cadeia carrega 1 stream espacial -> **4×4 MIMO @ 80 MHz** (2402 Mbps agregados, mas **1201 Mbps** em clientes 2×2).
- Em **160 MHz**, o driver pareia 2 cadeias por stream -> **2×2 MIMO @ 160 MHz** (`bw160_max_nss = 2`), entregando **2402 Mbps** em praticamente qualquer celular ou notebook Wi-Fi 6 moderno (que quase sempre são 2×2).

Ou seja, para um cliente 2×2 compatível com 160 MHz, a taxa PHY dobra.

## Ativando pela interface web

1. Abra a aba **Wi-Fi 6 Engenharia**.
2. No card **Rádio 5 GHz (`rai0`)**, existem duas formas:
   - Selecionar **160 MHz (MT7915)** no campo **BW**, escolher um canal dentro de um bloco válido (`36` ou `100`) e clicar em **Salvar 5G**; ou
   - Clicar direto no botão **Ativar 160 MHz** no mesmo card.

O backend grava `80MHz` + `DFS 11h = On` no TR-181 (para evitar erro de validação) e aplica os comandos `iwpriv` no driver logo em seguida. Quando ativo, o cabeçalho do card exibe o badge `160 MHz LIVE (CH 36 · Centro 50)` lido diretamente do driver (`iwpriv rai0 show devinfo`).

## Ativando manualmente pelo terminal root

```sh
iwpriv rai0 set HtBw=1
iwpriv rai0 set VhtBw=2
iwpriv rai0 set Channel=36
```

Blocos contíguos válidos de 160 MHz em 5 GHz:

- **Bloco baixo**: canal primário `36` (cobre `36–64`, canal central `50`).
- **Bloco médio**: canal primário `100` (cobre `100–128`, canal central `114`).

Para confirmar no driver que entrou em 160 MHz:

```sh
dmesg -c >/dev/null
iwpriv rai0 show devinfo
dmesg | grep -E 'ch\t|cen_ch|vht_bw|bw\t' | head -n 12
```

A saída esperada inclui `vht_bw : (2,2)`, `cen_ch : 50` (ou `114`) e `bw : 20/40/80/160C`.

## Pontos de atenção

- **Espera de CAC DFS (65 segundos)**: os dois blocos de 160 MHz atravessam canais DFS (`52–64` ou `100–128`). Assim que o comando roda, o rádio entra em silêncio de radar (`RD_SILENCE_MODE`) por 65 segundos antes de subir o beacon. Isso é comportamento normal do 802.11h.
- **Aviso `T/RX stream (4) should not be larger than 2 when BW160 is set`**: o driver registra esse aviso no `dmesg` e faz o ajuste interno para 2×2 em 160 MHz automaticamente.
- **Persistência e Auto-Reenforço (`Guard 160M`)**: como o ajuste via `iwpriv` é de runtime, um reboot do roteador, uma troca de canal por detecção de radar ou uma gravação pela interface original da TP-Link faz o `rai0` voltar para `80 MHz`. Quando você ativa 160 MHz pelo dashboard, o `nx620v-suite` grava `wifi_160_enforce=1` e o canal alvo no SQLite local. O loop de telemetria monitora o `devinfo` do `rai0` (a cada ~25 s ou imediatamente ao detectar queda de `uptime` após reboot) e reaplica `HtBw=1`, `VhtBw=2`, `Channel=<ch>` sozinho caso detecte que o rádio caiu para 80 MHz — respeitando um cooldown de 95 s após cada aplicação para nunca interromper o CAC DFS de 65 s. Se você escolher explicitamente `80 MHz` (ou clicar em **Desativar Guard 160M**), o watchdog é desligado.
