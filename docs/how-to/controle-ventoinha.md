# Como controlar a ventoinha (cooler) do NX620v

O NX620v tem uma ventoinha interna controlável por hardware, mas o daemon de fábrica (`/bin/thermal_engine`) costuma mantê-la desligada mesmo com SoC e PAs 4G/5G acima de 70 °C.

## Como o controle funciona no firmware

No sistema de arquivos do roteador existe o utilitário `/lib/fan_speed`, que aciona 3 pinos virtuais em `/proc/tp_led` (`FAN0`, `FAN1`, `FAN2`) em lógica invertida:

| Marcha | Nome | Aproximado | Comando | Estado em `/proc/tp_led` |
|---|---|---|---|---|
| `0` | OFF | 0% | `/lib/fan_speed set 0` | `FAN0=1` |
| `1` | LOW | ~35% | `/lib/fan_speed set 1` | `FAN0=0, FAN1=1, FAN2=0` |
| `2` | MID | ~70% | `/lib/fan_speed set 2` | `FAN0=0, FAN1=0, FAN2=1` |
| `3` | TURBO | 100% | `/lib/fan_speed set 3` | `FAN0=0, FAN1=0, FAN2=0` |

Para impedir que o `/bin/thermal_engine` sobrescreva sua escolha alguns segundos depois, é preciso pausá-lo com `SIGSTOP` enquanto o controle manual ou a curva personalizada estiverem ativos:

```sh
killall -STOP thermal_engine
/lib/fan_speed set 3
```

Para devolver o controle ao firmware original:

```sh
killall -CONT thermal_engine
```

## Pela interface web

- **Atalho rápido (Visão Geral)**: logo abaixo dos 4 blocos de sistema, use os botões `0 / 1 / 2 / 3` para marcha fixa, `Curva` para controle automático customizado ou `Auto` para retomar o `thermal_engine`.
- **Curva térmica com histerese (aba Hardware & Cooler)**: configure os limiares `LOW`, `MID`, `TURBO` e a `Histerese` (padrão: `55 °C / 65 °C / 72 °C`, histerese `3 °C`). O backend acompanha o pico entre SoC (`soc_max`), modems (`md_4g`, `md_5g`), amplificadores (`ltepa_ntc`, `nrpa_ntc`) e chips Wi-Fi (`wifi_2g`, `wifi_5g`).

## Resultado medido em bancada

Com o equipamento ocioso em bancada e o cooler acionado na marcha `3` (TURBO), a queda média nos sensores foi de ~14 °C em poucos minutos:

- `soc_max`: ~74 °C -> ~60 °C
- `md_4g` / `md_5g`: ~71–72 °C -> ~57–58 °C
- `ltepa_ntc` / `nrpa_ntc`: ~65–66 °C -> ~52 °C

Nota: o módulo `fan_speed.ko` de leitura de RPM (`/proc/fan-speed/*/speed`) pode não estar ativo no build de fábrica. Quando o nó não existe, o painel omite RPM e exibe a marcha, o percentual estimado e o sensor mais quente.
