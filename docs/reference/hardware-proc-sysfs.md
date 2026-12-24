# Mapa de hardware, `/proc`, `/sys`, sensores e partições

Inventário dos nós do kernel Linux `4.19.205 aarch64` verificados no NX620v.

## Nós `/proc` úteis (e o nó perigoso)

| Caminho | Leitura / Escrita | Função |
|---|---|---|
| `/proc/tp_led` | R/W (via `/lib/fan_speed`) | Estados de LEDs e pinos `FAN0/FAN1/FAN2` da ventoinha. |
| `/proc/tp_led_switch` | R | Chave master dos LEDs (`led_switch=0\|1`). |
| `/proc/tp_lte_ant_switch` | R | Estado físico das antenas LTE/5G (`MAIN ANT GPIO(207)`, `DIV ANT GPIO(208)`). Alterado via `DEV2_LTE_WAN_CFG.antennaType`. |
| `/proc/hnat/disabling_hwnat` | R/W | `0` = HWNAT ativo, `1` = desativado. |
| `/proc/warp_ctrl/warp0/stat`, `warp1/stat` | R/W | Estado dos aceleradores Wi-Fi WARP para os 2 MT7915. |
| `/proc/rtl8367s/hw_led` | R/W | Liga/desliga LEDs das portas Ethernet do switch (`0\|1`). |
| `/proc/rtl8367s/port_mirror` | R/W | Habilita/desabilita Port Mirroring no switch (`0\|1`). |
| `/proc/rtl8367s/phy_status`, `mib_cnt`, `ucast_tbl` | R | Status das portas UTP0..UTP4 e contadores MIB do switch. |
| `/proc/rtl8367s/reset` | **EVITAR** | **Não leia nem grave este nó**: um simples `cat` dispara reset do switch Ethernet e derruba/reinicia o equipamento. |
| `/proc/sys/net/netfilter/nf_conntrack_count` | R | Sessões NAT ativas (máximo padrão: `24576` em `nf_conntrack_max`). |
| `/proc/mtketh/eth1_state`, `sgmii`, `esw_cnt` | R | Estado de link/velocidade/SGMII da interface Ethernet MTK. |

## CPU Frequency Scaling (`/sys/devices/system/cpu/cpu0/cpufreq/`)

- **Frequências disponíveis (MHz)**: `500, 600, 684, 768, 820, 937, 1060, 1134, 1275, 1387, 1500, 1666, 1750, 1833, 1916, 2000`.
- **Governors disponíveis**: `conservative`, `ondemand`, `userspace`, `powersave`, `performance`, `schedutil` (padrão).
- Troca ao vivo em todos os núcleos:
  ```sh
  for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo performance > "$g"; done
  ```

## Sensores térmicos (22 zonas kernel + 2 chips Wi-Fi)

| Origem | Sensores |
|---|---|
| `/sys/class/thermal/thermal_zone0` | `soc_max` (máxima do SoC) |
| `thermal_zone1..4` | `cpu_little0..3` (4 núcleos ARMv8) |
| `thermal_zone5..6` | `gpu0`, `gpu1` |
| `thermal_zone7..8, 12` | `dramc`, `mmsys`, `soc_dram_ntc` |
| `thermal_zone9..11` | `md_5g`, `md_4g`, `md_3g` (baseband) |
| `thermal_zone13..15, 20` | `nrpa_ntc`, `ltepa_ntc`, `rf_ntc`, `md_rf` (PAs 5G/4G e RF) |
| `thermal_zone16..19` | `pmic`, `pmic_vcore`, `pmic_vproc`, `pmic_vgpu` |
| `thermal_zone21` | `conn_gps` |
| `iwpriv ra0/rai0 stat` | `CurrentTemperature` (`wifi_2g` e `wifi_5g`, em °C) |

## 10 LEDs programáveis (`/sys/class/leds/*`)

`led9501:red:sim`, `led9502:red:cellular-stat`, `led9504:red:cellular-data`, `led9505:red:cellular-rat`, `led9506:red:cellular-ims`, `led9507:blue:cellular-call`, `led9515:green:cellular-radio`, `led9516:green:cellular-quality`, `led9517:red:system`, `lcd-backlight`.

Triggers aceitos pelo kernel: `none`, `cc_mode`, `pwm_mode`, `breath_mode`, `timer`, `heartbeat`, `mmc0`, `mmc1`, `rc-feedback`.

## Interfaces de rede e partições MTD

- **Celular**: `ccmni0..ccmni20` (WAN de dados tipicamente em `ccmni2` em 4G ou `ccmni3` em 5G SA; detectada dinamicamente via `/proc/net/route`)
- **Wi-Fi 6**: `ra0..ra6` / `apcli0` (2.4 GHz), `rai0..rai6` / `apclii0` (5 GHz)
- **LAN / Switch / QoS**: `br0` (`192.168.1.1`), `eth0` (`eth0.2..eth0.6`), `eth1`, `rndis0`, `ifb0`, `ifb1`
- **Layout MTD**: esquema dual-slot A/B completo (`boot_a/b`, `rootfs_a/b`, `md1img_a/b`, `md1dsp_a/b`, `mcf1_a/b`, `mcf2_a/b`, `lk_a/b`, `tee_a/b`), partições de calibração/NVRAM (`nvcfg`, `nvdata`, `nvram`, `misc_rw`) e `user_data` (~245 MB UBIFS montados em `/data`).
