# Combos LTE CA, EN-DC (5G NSA) e 5G NR SA — NX620v (RG500L-EU / MT6890)

Levantamento completo das combinações de agregação de portadoras (**LTE CA**, **EN-DC** e **5G NR SA**) suportadas pelo modem do TP-Link NX620v, extraídas diretamente das tabelas compiladas na sub-imagem `md1drdi` da partição de firmware do baseband (`/dev/mtd17` `md1img_a`, idêntica a `/dev/mtd30` `md1img_b`).

> Diferente da captura OTA de `UECapabilityInformation` — que só inclui combinações solicitadas pela operadora no `UECapabilityEnquiry` —, a leitura da `md1drdi` expõe o catálogo completo validado pelo front-end RF do hardware.
>
> - **Guia de extração + script reprodutível:** [como-extrair-combos.md](como-extrair-combos.md) e [extract_mtk_drdi_combos.py](extract_mtk_drdi_combos.py)
> - **Exports prontos para `handymenny/uecapabilityparser`:** [nx620v-rg500l-eu-mtk-lte-ca.txt](uecapabilityparser/nx620v-rg500l-eu-mtk-lte-ca.txt) (`-t M`), [nx620v-rg500l-eu-mtk-nr-trace.txt](uecapabilityparser/nx620v-rg500l-eu-mtk-nr-trace.txt) (`-t MNR`) e [nx620v-rg500l-eu-uecapabilityparser.json](uecapabilityparser/nx620v-rg500l-eu-uecapabilityparser.json) (`Capabilities` JSON)

## 1. Perfil do Hardware, Firmware e SBP

| Propriedade | Valor |
|---|---|
| **Equipamento / Módulo** | TP-Link NX620v — Quectel `RG500L-EU` (MediaTek MT6890 / T750 + RFIC MT6190) |
| **Firmware do Modem** | `RG500LEUACR04A01M1G_OCPU_BAF_20.200.20.200` (`MOLY.NR15.R3.MD700.MP.V53.5.P124`, 2024/05/28) |
| **DRDI RF Set ativo** | **Set 0** (`/sys/bus/iio/devices/iio:device0/in_voltage18_DRDI_raw = 8` ≈ 0 V; `AT+ERFIDX? = 255,255,255,255`; Set 0 ≡ Set 1) |
| **Política SBP ativa** | `SBP_ID = 0` (Open Market), `sub_id = 416`, `SBP_LTE_CA = 1`, `SBP_NR_CA = 1`, `SBP_NR_CA_MAX_CC_NUM = 2`, `SBP_NR_CA_MAX_UL_CC_NUM = 2`, `SBP_CONFIG_CA_COMB_BY_SBPID = 0`, `SBP_CONFIG_ENDC_COMB_BY_SBPID = 0` |
| **Bandas LTE suportadas (13)** | `B1, B3, B5, B7, B8, B20, B28, B32 (SDL), B38, B40, B41, B42, B43` (verificado via `AT+EPBSEH?`) |
| **LTE 4×4 MIMO (8 bandas)** | `B1, B3, B7, B38, B40, B41, B42, B43` (`B5, B8, B20, B28, B32` em 2×2 MIMO) |
| **LTE UL CA (2CC UL)** | Intra-banda: `B3C, B7C, B38C, B40C, B41C, B42C` · Inter-banda: `B1A+B20A, B3A+B8A, B3A+B20A, B7A+B20A` |
| **Bandas 5G NR suportadas (12)** | `n1, n3, n5, n7, n8, n20, n28, n38, n40, n41, n77, n78` |
| **5G NR 4×4 MIMO (8 bandas)** | `n1, n3, n7, n38, n40, n41, n77, n78` (`n5, n8, n20, n28` em 2×2 MIMO) |
| **SRS 4 antenas / NR UL MIMO** | Switching SRS 4 antenas em `n38, n40, n41, n77, n78`; UL 2×2 MIMO / 2T4R em `n41, n77, n78` |
| **Agregação máxima** | **LTE CA:** 5CC DL (16 camadas) / 2CC UL · **EN-DC:** 6CC DL (24 camadas: até 5 LTE + 1 NR ou 3 LTE + 2 NR) · **NR SA:** 2CC DL (8 camadas) / 1CC UL |

### Resumo Quantitativo (DRDI Set 0 ativo)

| Modo | Combos DL únicos | Permutações DL+UL | Máx. CCs DL | Máx. Camadas DL |
|---|---:|---:|---:|---:|
| **5G NR SA** | 43 (12 single + 31 2CC CA) | 67 | 2CC | 8 |
| **EN-DC (5G NSA)** | 224 (190 1CC-NR + 34 2CC-NR) | 412 | 6CC | 24 |
| **LTE CA** | 187 explícitos (29 5CC, 69 4CC, 69 3CC, 20 2CC) | 515 | 5CC | 16 |

## 2. Notas de Extração (MediaTek Gen97 vs. Qualcomm/Shannon)

- **Qualcomm** emite pacotes DIAG `0xB0CD` (LTE CA) e `0xB826` (EN-DC/NR CA) no attach; **Samsung Shannon** armazena arquivos `uecapconfig` em `/vendor/firmware/uecapconfig/`.
- **MediaTek Gen97 (MT6890)** não usa `uecapconfig` nem pacotes `0xB0CD`/`0xB826`: as tabelas de combinações RF validadas por hardware ficam compiladas na sub-imagem `md1drdi` dentro de `md1img` (offset `0x01d57ed0`, ~2,87 MB), organizadas em 3 conjuntos DRDI (`Set 0`, `Set 1`, `Set 2`).
- No NX620v, o pino de detecção AUXADC (`/sys/bus/iio/devices/iio:device0/in_voltage18_DRDI_raw = 8`, aterrado em GND) seleciona o **DRDI Set 0**, e `SBP_ID = 0` mantém `SBP_CONFIG_CA_COMB_BY_SBPID = 0` e `SBP_CONFIG_ENDC_COMB_BY_SBPID = 0` (sem whitelist restritiva por operadora).

## 3. Combos 5G NR SA (Set 0 — 43 DL únicos / 67 DL+UL)

### 3.1 2CC NR SA Carrier Aggregation (31 DL únicos / 55 DL+UL)

| Combo NR SA (DL) | UL NR suportado | MIMO DL máx. | Camadas | UL MIMO |
|---|---|---|---:|:---:|
| `n1A-n3A` | n1A, n3A | `4x4-4x4` | 8 | Não |
| `n1A-n40A` | n1A, n40A | `4x4-4x4` | 8 | Não |
| `n1A-n41A` | n1A, n41A | `4x4-4x4` | 8 | Sim |
| `n1A-n77A` | n1A, n77A | `4x4-4x4` | 8 | Sim |
| `n1A-n78A` | n1A, n78A | `4x4-4x4` | 8 | Sim |
| `n1B` | n1A | `4x4-4x4` | 8 | Não |
| `n38A-n78A` | n38A, n78A | `4x4-4x4` | 8 | Sim |
| `n3A-n38A` | n3A, n38A | `4x4-4x4` | 8 | Não |
| `n3A-n41A` | n3A, n41A | `4x4-4x4` | 8 | Sim |
| `n3A-n77A` | n3A, n77A | `4x4-4x4` | 8 | Sim |
| `n3A-n78A` | n3A, n78A | `4x4-4x4` | 8 | Sim |
| `n40A-n78A` | n40A, n78A | `4x4-4x4` | 8 | Sim |
| `n41A-n78A` | n41A, n78A | `4x4-4x4` | 8 | Sim |
| `n41C` | n41A | `4x4-4x4` | 8 | Sim |
| `n77A-n77A` | n77A | `4x4-4x4` | 8 | Sim |
| `n77C` | n77A | `4x4-4x4` | 8 | Sim |
| `n78A-n78A` | n78A | `4x4-4x4` | 8 | Sim |
| `n78C` | n78A | `4x4-4x4` | 8 | Sim |
| `n7A-n78A` | n7A, n78A | `4x4-4x4` | 8 | Sim |
| `n7A-n7A` | n7A | `4x4-4x4` | 8 | Não |
| `n1A-n28A` | n1A, n28A | `4x4-2x2` | 6 | Não |
| `n1A-n8A` | n1A, n8A | `4x4-2x2` | 6 | Não |
| `n20A-n78A` | n20A, n78A | `2x2-4x4` | 6 | Sim |
| `n28A-n40A` | n28A, n40A | `2x2-4x4` | 6 | Não |
| `n28A-n78A` | n28A, n78A | `2x2-4x4` | 6 | Sim |
| `n3A-n28A` | n3A, n28A | `4x4-2x2` | 6 | Não |
| `n5A-n78A` | n5A, n78A | `2x2-4x4` | 6 | Sim |
| `n7A-n8A` | n7A, n8A | `4x4-2x2` | 6 | Não |
| `n8A-n40A` | n8A, n40A | `2x2-4x4` | 6 | Não |
| `n8A-n78A` | n8A, n78A | `2x2-4x4` | 6 | Sim |
| `n20A-n28A` | n20A, n28A | `2x2-2x2` | 4 | Não |

### 3.2 Portadora Única 5G NR SA (12 bandas)

| Banda NR | MIMO DL | UL MIMO |
|---|---|:---:|
| `n1A` | `4x4` | Não |
| `n38A` | `4x4` | Não |
| `n3A` | `4x4` | Não |
| `n40A` | `4x4` | Não |
| `n41A` | `4x4` | Sim |
| `n77A` | `4x4` | Sim |
| `n78A` | `4x4` | Sim |
| `n7A` | `4x4` | Não |
| `n20A` | `2x2` | Não |
| `n28A` | `2x2` | Não |
| `n5A` | `2x2` | Não |
| `n8A` | `2x2` | Não |

## 4. Combos EN-DC / 5G NSA (Set 0 — 224 DL únicos / 412 DL+UL)

### 4.1 EN-DC com 2CC NR (34 DL únicos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | UL NR | Melhor MIMO (LTE / NR) |
|---|---:|---|---|---|
| `DC_3A_n1A-n40A` | 1+2 | B3A | n1A, n40A | `4x4` / `4x4-4x4` |
| `DC_3A-7A_n1A-n78A` | 2+2 | B3A | n78A | `4x4-4x4` / `4x4-4x4` |
| `DC_3A_n1A-n78A` | 1+2 | B3A | n78A | `4x4` / `4x4-4x4` |
| `DC_7A_n1A-n78A` | 1+2 | B7A | n78A | `4x4` / `4x4-4x4` |
| `DC_1A-3A_n28A-n78A` | 2+2 | B1A | n78A | `4x4-4x4` / `2x2-4x4` |
| `DC_1A_n28A-n78A` | 1+2 | B1A | n78A | `4x4` / `2x2-4x4` |
| `DC_20A_n28A-n78A` | 1+2 | B20A | n78A | `2x2` / `2x2-4x4` |
| `DC_3A_n28A-n78A` | 1+2 | B3A | n78A | `4x4` / `2x2-4x4` |
| `DC_7A_n28A-n78A` | 1+2 | B7A | n78A | `4x4` / `2x2-4x4` |
| `DC_20A_n3A-n78A` | 1+2 | B20A | n78A | `2x2` / `4x4-4x4` |
| `DC_28A_n3A-n78A` | 1+2 | B28A | n78A | `2x2` / `4x4-4x4` |
| `DC_3A_n3A-n78A` | 1+2 | B3A | n78A | `4x4` / `4x4-4x4` |
| `DC_1A-20A_n40A-n78A` | 2+2 | B20A | n78A | `4x4-2x2` / `4x4-4x4` |
| `DC_1A-3A_n40A-n78A` | 2+2 | B1A, B3A | n78A | `4x4-4x4` / `4x4-4x4` |
| `DC_1A_n40A-n78A` | 1+2 | B1A | n78A | `4x4` / `4x4-4x4` |
| `DC_20A_n40A-n78A` | 1+2 | B20A | n78A | `2x2` / `4x4-4x4` |
| `DC_3A_n40A-n78A` | 1+2 | B3A | n78A | `4x4` / `4x4-4x4` |
| `DC_28A_n41A-n77A` | 1+2 | B28A | n77A | `2x2` / `4x4-4x4` |
| `DC_1A-3A-20A_n41A-n78A` | 3+2 | B1A, B3A, B20A | n78A | `4x4-4x4-2x2` / `4x4-4x4` |
| `DC_1A-3A-8A_n41A-n78A` | 3+2 | B1A, B3A, B8A | n78A | `4x4-4x4-2x2` / `4x4-4x4` |
| `DC_1A-20A_n41A-n78A` | 2+2 | B1A, B20A | n78A | `4x4-2x2` / `4x4-4x4` |
| `DC_1A-3A_n41A-n78A` | 2+2 | B1A, B3A | n78A | `4x4-4x4` / `4x4-4x4` |
| `DC_1A-8A_n41A-n78A` | 2+2 | B1A, B8A | n78A | `4x4-2x2` / `4x4-4x4` |
| `DC_3A-20A_n41A-n78A` | 2+2 | B3A, B20A | n78A | `4x4-2x2` / `4x4-4x4` |
| `DC_3A-8A_n41A-n78A` | 2+2 | B3A, B8A | n78A | `4x4-2x2` / `4x4-4x4` |
| `DC_1A_n41A-n78A` | 1+2 | B1A | n41A, n78A | `4x4` / `4x4-4x4` |
| `DC_20A_n41A-n78A` | 1+2 | B20A | n78A | `2x2` / `4x4-4x4` |
| `DC_3A_n41A-n78A` | 1+2 | B3A | n41A, n78A | `4x4` / `4x4-4x4` |
| `DC_8A_n41A-n78A` | 1+2 | B8A | n78A | `2x2` / `4x4-4x4` |
| `DC_1A_n8A-n40A` | 1+2 | B1A | n8A, n40A | `4x4` / `2x2-4x4` |
| `DC_3A_n8A-n40A` | 1+2 | B3A | n8A, n40A | `4x4` / `2x2-4x4` |
| `DC_1A_n8A-n78A` | 1+2 | B1A | n78A | `4x4` / `2x2-4x4` |
| `DC_3A_n8A-n78A` | 1+2 | B3A | n78A | `4x4` / `2x2-4x4` |
| `DC_7A_n8A-n78A` | 1+2 | B7A | n78A | `4x4` / `2x2-4x4` |

### 4.2 EN-DC com 1CC NR (190 DL únicos, agrupados por banda NR)

#### Banda NR `n78A` (77 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A-3A-7C-28A_n78A` | 5+1 | B1A, B3A, B7A, B7C, B28A | `4x4-4x4-4x4-4x4-2x2` / `4x4` |
| `DC_1A-3C-7A-28A_n78A` | 5+1 | B1A, B3A, B7A, B28A | `4x4-4x4-4x4-4x4-2x2` / `4x4` |
| `DC_1A-3C-7C_n78A` | 5+1 | B1A, B3A, B3C, B7A, B7C | `4x4-4x4-4x4-4x4-4x4` / `4x4` |
| `DC_1A-3A-7A-20A_n78A` | 4+1 | B1A, B3A, B7A, B20A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_1A-3A-7A-28A_n78A` | 4+1 | B1A, B3A, B7A, B28A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_1A-3A-7A-7A_n78A` | 4+1 | B1A, B3A, B7A | `2x2-4x4-4x4-4x4` / `4x4` |
| `DC_1A-3A-7A-8A_n78A` | 4+1 | B3A, B7A, B8A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_1A-3A-7C_n78A` | 4+1 | B1A, B3A, B7A, B7C | `4x4-4x4-4x4-4x4` / `4x4` |
| `DC_1A-3C-28A_n78A` | 4+1 | B1A, B3A, B3C, B28A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_1A-3C-7A_n78A` | 4+1 | B1A, B3A, B3C, B7A | `4x4-4x4-4x4-4x4` / `4x4` |
| `DC_1A-3C-8A_n78A` | 4+1 | B1A, B3A, B8A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_1A-7A-20A-32A_n78A` | 4+1 | B1A, B7A, B20A | `4x4-4x4-2x2-2x2` / `4x4` |
| `DC_1A-7C-28A_n78A` | 4+1 | B1A, B7A, B28A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_3A-7A-20A-32A_n78A` | 4+1 | B3A, B7A, B20A | `4x4-4x4-2x2-2x2` / `4x4` |
| `DC_3A-7C-28A_n78A` | 4+1 | B3A, B7A, B28A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_3C-7A-20A_n78A` | 4+1 | B3A, B3C, B7A, B20A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_3C-7A-28A_n78A` | 4+1 | B3A, B3C, B7A, B28A | `4x4-4x4-4x4-2x2` / `4x4` |
| `DC_3C-7C_n78A` | 4+1 | B3A, B7A, B7C | `4x4-4x4-4x4-4x4` / `4x4` |
| `DC_1A-20A-32A_n78A` | 3+1 | B1A, B20A | `4x4-2x2-2x2` / `4x4` |
| `DC_1A-3A-20A_n78A` | 3+1 | B1A, B3A, B20A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-3A-28A_n78A` | 3+1 | B1A, B3A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-3A-7A_n78A` | 3+1 | B1A, B3A, B7A | `4x4-4x4-4x4` / `4x4` |
| `DC_1A-3A-8A_n78A` | 3+1 | B1A, B3A, B8A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-3C_n78A` | 3+1 | B1A, B3A | `4x4-4x4-4x4` / `4x4` |
| `DC_1A-5A-7A_n78A` | 3+1 | B1A, B5A, B7A | `4x4-2x2-4x4` / `4x4` |
| `DC_1A-7A-20A_n78A` | 3+1 | B1A, B7A, B20A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-7A-28A_n78A` | 3+1 | B1A, B7A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-7A-32A_n78A` | 3+1 | B1A, B7A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-7A-8A_n78A` | 3+1 | B1A, B7A, B8A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-7C_n78A` | 3+1 | B1A, B7A | `4x4-4x4-4x4` / `4x4` |
| `DC_3A-20A-32A_n78A` | 3+1 | B3A, B20A | `4x4-2x2-2x2` / `4x4` |
| `DC_3A-5A-7A_n78A` | 3+1 | B3A, B5A, B7A | `4x4-2x2-4x4` / `4x4` |
| `DC_3A-7A-20A_n78A` | 3+1 | B3A, B7A, B20A | `4x4-4x4-2x2` / `4x4` |
| `DC_3A-7A-28A_n78A` | 3+1 | B3A, B7A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_3A-7A-32A_n78A` | 3+1 | B3A, B7A | `4x4-4x4-2x2` / `4x4` |
| `DC_3A-7A-8A_n78A` | 3+1 | B3A, B7A, B8A | `4x4-4x4-2x2` / `4x4` |
| `DC_3A-7C_n78A` | 3+1 | B3A, B7A, B7C | `4x4-4x4-4x4` / `4x4` |
| `DC_3C-20A_n78A` | 3+1 | B3A, B20A | `4x4-4x4-2x2` / `4x4` |
| `DC_3C-28A_n78A` | 3+1 | B3A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_3C-7A_n78A` | 3+1 | B3A, B7A | `4x4-4x4-4x4` / `4x4` |
| `DC_3C-8A_n78A` | 3+1 | B3A, B8A | `4x4-4x4-2x2` / `4x4` |
| `DC_7A-20A-32A_n78A` | 3+1 | B7A, B20A | `4x4-2x2-2x2` / `4x4` |
| `DC_7C-28A_n78A` | 3+1 | B7A, B7C, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-20A_n78A` | 2+1 | B1A, B20A | `4x4-2x2` / `4x4` |
| `DC_1A-28A_n78A` | 2+1 | B1A, B28A | `4x4-2x2` / `4x4` |
| `DC_1A-32A_n78A` | 2+1 | B1A | `4x4-2x2` / `4x4` |
| `DC_1A-3A_n78A` | 2+1 | B1A, B3A | `4x4-4x4` / `4x4` |
| `DC_1A-5A_n78A` | 2+1 | B1A, B5A | `4x4-2x2` / `4x4` |
| `DC_1A-7A_n78A` | 2+1 | B1A, B7A | `4x4-4x4` / `4x4` |
| `DC_1A-8A_n78A` | 2+1 | B1A, B8A | `4x4-2x2` / `4x4` |
| `DC_20A-32A_n78A` | 2+1 | B20A | `2x2-2x2` / `4x4` |
| `DC_20A-38A_n78A` | 2+1 | B20A, B38A | `2x2-4x4` / `4x4` |
| `DC_3A-20A_n78A` | 2+1 | B3A, B20A | `4x4-2x2` / `4x4` |
| `DC_3A-28A_n78A` | 2+1 | B3A, B28A | `4x4-2x2` / `4x4` |
| `DC_3A-32A_n78A` | 2+1 | B3A | `4x4-2x2` / `4x4` |
| `DC_3A-38A_n78A` | 2+1 | B3A, B38A | `4x4-4x4` / `4x4` |
| `DC_3A-3A_n78A` | 2+1 | B3A | `4x4-4x4` / `4x4` |
| `DC_3A-5A_n78A` | 2+1 | B3A, B5A | `4x4-2x2` / `4x4` |
| `DC_3A-7A_n78A` | 2+1 | B3A, B7A | `4x4-4x4` / `4x4` |
| `DC_3A-8A_n78A` | 2+1 | B3A, B8A | `4x4-2x2` / `4x4` |
| `DC_3C_n78A` | 2+1 | B3A | `4x4-4x4` / `4x4` |
| `DC_5A-7A_n78A` | 2+1 | B5A, B7A | `2x2-4x4` / `4x4` |
| `DC_7A-20A_n78A` | 2+1 | B7A, B20A | `4x4-2x2` / `4x4` |
| `DC_7A-28A_n78A` | 2+1 | B7A, B28A | `4x4-2x2` / `4x4` |
| `DC_7A-32A_n78A` | 2+1 | B7A | `4x4-2x2` / `4x4` |
| `DC_7A-8A_n78A` | 2+1 | B7A, B8A | `4x4-2x2` / `4x4` |
| `DC_7C_n78A` | 2+1 | B7A, B7C | `4x4-4x4` / `4x4` |
| `DC_1A_n78A` | 1+1 | B1A | `4x4` / `4x4` |
| `DC_20A_n78A` | 1+1 | B20A | `2x2` / `4x4` |
| `DC_28A_n78A` | 1+1 | B28A | `2x2` / `4x4` |
| `DC_38A_n78A` | 1+1 | B38A | `4x4` / `4x4` |
| `DC_3A_n78A` | 1+1 | B3A | `4x4` / `4x4` |
| `DC_40A_n78A` | 1+1 | B40A | `4x4` / `4x4` |
| `DC_41A_n78A` | 1+1 | B41A | `4x4` / `4x4` |
| `DC_5A_n78A` | 1+1 | B5A | `2x2` / `4x4` |
| `DC_7A_n78A` | 1+1 | B7A | `4x4` / `4x4` |
| `DC_8A_n78A` | 1+1 | B8A | `2x2` / `4x4` |

#### Banda NR `n7A` (17 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A-3A-28A_n7A` | 3+1 | B1A, B3A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-7A-28A_n7A` | 3+1 | B1A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_3A-7A-28A_n7A` | 3+1 | B3A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-20A_n7A` | 2+1 | B1A, B20A | `4x4-2x2` / `4x4` |
| `DC_1A-28A_n7A` | 2+1 | B1A, B28A | `4x4-2x2` / `4x4` |
| `DC_1A-3A_n7A` | 2+1 | B1A, B3A | `4x4-4x4` / `4x4` |
| `DC_1A-7A_n7A` | 2+1 | B1A | `4x4-4x4` / `4x4` |
| `DC_3A-20A_n7A` | 2+1 | B3A, B20A | `4x4-2x2` / `4x4` |
| `DC_3A-28A_n7A` | 2+1 | B3A, B28A | `4x4-2x2` / `4x4` |
| `DC_3A-3A_n7A` | 2+1 | B3A | `4x4-4x4` / `4x4` |
| `DC_3A-7A_n7A` | 2+1 | B3A | `4x4-4x4` / `4x4` |
| `DC_7A-28A_n7A` | 2+1 | B28A | `4x4-2x2` / `4x4` |
| `DC_1A_n7A` | 1+1 | B1A | `4x4` / `4x4` |
| `DC_20A_n7A` | 1+1 | B20A | `2x2` / `4x4` |
| `DC_28A_n7A` | 1+1 | B28A | `2x2` / `4x4` |
| `DC_3A_n7A` | 1+1 | B3A | `4x4` / `4x4` |
| `DC_8A_n7A` | 1+1 | B8A | `2x2` / `4x4` |

#### Banda NR `n1A` (16 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_3A-7A-8A_n1A` | 3+1 | B8A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-20A_n1A` | 2+1 | B20A | `4x4-2x2` / `4x4` |
| `DC_1A-7A_n1A` | 2+1 | B7A | `4x4-4x4` / `4x4` |
| `DC_3A-20A_n1A` | 2+1 | B3A, B20A | `4x4-2x2` / `4x4` |
| `DC_3A-28A_n1A` | 2+1 | B3A, B28A | `4x4-2x2` / `4x4` |
| `DC_3A-40A_n1A` | 2+1 | B3A, B40A | `4x4-4x4` / `4x4` |
| `DC_3A-7A_n1A` | 2+1 | B3A, B7A | `4x4-4x4` / `4x4` |
| `DC_3A-8A_n1A` | 2+1 | B3A, B8A | `4x4-2x2` / `4x4` |
| `DC_7A-20A_n1A` | 2+1 | B7A, B20A | `4x4-2x2` / `4x4` |
| `DC_7A-8A_n1A` | 2+1 | B7A, B8A | `4x4-2x2` / `4x4` |
| `DC_20A_n1A` | 1+1 | B20A | `2x2` / `4x4` |
| `DC_28A_n1A` | 1+1 | B28A | `2x2` / `4x4` |
| `DC_3A_n1A` | 1+1 | B3A | `4x4` / `4x4` |
| `DC_40A_n1A` | 1+1 | B40A | `4x4` / `4x4` |
| `DC_7A_n1A` | 1+1 | B7A | `4x4` / `4x4` |
| `DC_8A_n1A` | 1+1 | B8A | `2x2` / `4x4` |

#### Banda NR `n28A` (15 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A-3A-7A-20A_n28A` | 4+1 | B1A, B3A, B7A, B20A | `4x4-4x4-4x4-2x2` / `2x2` |
| `DC_1A-3A-20A_n28A` | 3+1 | B1A, B3A, B20A | `4x4-4x4-2x2` / `2x2` |
| `DC_1A-3A-7A_n28A` | 3+1 | B1A, B3A, B7A | `4x4-4x4-4x4` / `2x2` |
| `DC_1A-7A-20A_n28A` | 3+1 | B1A, B7A, B20A | `4x4-4x4-2x2` / `2x2` |
| `DC_3A-7A-20A_n28A` | 3+1 | B3A, B7A, B20A | `4x4-4x4-2x2` / `2x2` |
| `DC_1A-20A_n28A` | 2+1 | B1A, B20A | `4x4-2x2` / `2x2` |
| `DC_1A-3A_n28A` | 2+1 | B1A, B3A | `4x4-4x4` / `2x2` |
| `DC_1A-7A_n28A` | 2+1 | B1A, B7A | `4x4-4x4` / `2x2` |
| `DC_3A-20A_n28A` | 2+1 | B3A, B20A | `4x4-2x2` / `2x2` |
| `DC_3A-7A_n28A` | 2+1 | B3A, B7A | `4x4-4x4` / `2x2` |
| `DC_7A-20A_n28A` | 2+1 | B7A, B20A | `4x4-2x2` / `2x2` |
| `DC_1A_n28A` | 1+1 | B1A | `4x4` / `2x2` |
| `DC_20A_n28A` | 1+1 | B20A | `2x2` / `2x2` |
| `DC_3A_n28A` | 1+1 | B3A | `4x4` / `2x2` |
| `DC_7A_n28A` | 1+1 | B7A | `4x4` / `2x2` |

#### Banda NR `n77A` (15 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A-3A-28A_n77A` | 3+1 | B1A, B3A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-3A-8A_n77A` | 3+1 | B1A, B3A, B8A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-28A_n77A` | 2+1 | B1A, B28A | `4x4-2x2` / `4x4` |
| `DC_1A-3A_n77A` | 2+1 | B1A, B3A | `4x4-4x4` / `4x4` |
| `DC_1A-8A_n77A` | 2+1 | B1A, B8A | `4x4-2x2` / `4x4` |
| `DC_3A-28A_n77A` | 2+1 | B3A, B28A | `4x4-2x2` / `4x4` |
| `DC_3A-8A_n77A` | 2+1 | B3A, B8A | `4x4-2x2` / `4x4` |
| `DC_41C_n77A` | 2+1 | B41A | `4x4-4x4` / `4x4` |
| `DC_1A_n77A` | 1+1 | B1A | `4x4` / `4x4` |
| `DC_20A_n77A` | 1+1 | B20A | `2x2` / `4x4` |
| `DC_28A_n77A` | 1+1 | B28A | `2x2` / `4x4` |
| `DC_3A_n77A` | 1+1 | B3A | `4x4` / `4x4` |
| `DC_40A_n77A` | 1+1 | B40A | `4x4` / `4x4` |
| `DC_41A_n77A` | 1+1 | B41A | `4x4` / `4x4` |
| `DC_8A_n77A` | 1+1 | B8A | `2x2` / `4x4` |

#### Banda NR `n3A` (13 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A-7A-28A_n3A` | 3+1 | B1A, B7A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-20A_n3A` | 2+1 | B1A, B20A | `4x4-2x2` / `4x4` |
| `DC_1A-28A_n3A` | 2+1 | B1A, B28A | `4x4-2x2` / `4x4` |
| `DC_1A-7A_n3A` | 2+1 | B1A, B7A | `4x4-4x4` / `4x4` |
| `DC_1A-8A_n3A` | 2+1 | B1A, B8A | `4x4-2x2` / `4x4` |
| `DC_7A-20A_n3A` | 2+1 | B7A, B20A | `4x4-2x2` / `4x4` |
| `DC_7A-28A_n3A` | 2+1 | B7A, B28A | `4x4-2x2` / `4x4` |
| `DC_7A-8A_n3A` | 2+1 | B7A, B8A | `4x4-2x2` / `4x4` |
| `DC_1A_n3A` | 1+1 | B1A | `4x4` / `4x4` |
| `DC_20A_n3A` | 1+1 | B20A | `2x2` / `4x4` |
| `DC_28A_n3A` | 1+1 | B28A | `2x2` / `4x4` |
| `DC_7A_n3A` | 1+1 | B7A | `4x4` / `4x4` |
| `DC_8A_n3A` | 1+1 | B8A | `2x2` / `4x4` |

#### Banda NR `n40A` (12 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A-3A-28A_n40A` | 3+1 | B1A, B3A, B28A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-20A_n40A` | 2+1 | B1A, B20A | `4x4-2x2` / `4x4` |
| `DC_1A-28A_n40A` | 2+1 | B1A, B28A | `4x4-2x2` / `4x4` |
| `DC_1A-3A_n40A` | 2+1 | B1A, B3A | `4x4-4x4` / `4x4` |
| `DC_3A-20A_n40A` | 2+1 | B3A | `4x4-2x2` / `4x4` |
| `DC_3A-28A_n40A` | 2+1 | B3A, B28A | `4x4-2x2` / `4x4` |
| `DC_3A-8A_n40A` | 2+1 | B8A | `4x4-2x2` / `4x4` |
| `DC_1A_n40A` | 1+1 | B1A | `4x4` / `4x4` |
| `DC_20A_n40A` | 1+1 | B20A | `2x2` / `4x4` |
| `DC_28A_n40A` | 1+1 | B28A | `2x2` / `4x4` |
| `DC_3A_n40A` | 1+1 | B3A | `4x4` / `4x4` |
| `DC_8A_n40A` | 1+1 | B8A | `2x2` / `4x4` |

#### Banda NR `n41A` (9 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A-3A-20A_n41A` | 3+1 | B1A, B3A, B20A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-20A_n41A` | 2+1 | B1A, B20A | `4x4-2x2` / `4x4` |
| `DC_1A-3A_n41A` | 2+1 | B1A, B3A | `4x4-4x4` / `4x4` |
| `DC_3A-20A_n41A` | 2+1 | B3A, B20A | `4x4-2x2` / `4x4` |
| `DC_3A-8A_n41A` | 2+1 | B3A, B8A | `4x4-2x2` / `4x4` |
| `DC_1A_n41A` | 1+1 | B1A | `4x4` / `4x4` |
| `DC_20A_n41A` | 1+1 | B20A | `2x2` / `4x4` |
| `DC_3A_n41A` | 1+1 | B3A | `4x4` / `4x4` |
| `DC_8A_n41A` | 1+1 | B8A | `2x2` / `4x4` |

#### Banda NR `n38A` (8 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A-3A-20A_n38A` | 3+1 | B1A, B3A, B20A | `4x4-4x4-2x2` / `4x4` |
| `DC_1A-20A_n38A` | 2+1 | B1A, B20A | `4x4-2x2` / `4x4` |
| `DC_1A-3A_n38A` | 2+1 | B1A, B3A | `4x4-4x4` / `4x4` |
| `DC_3A-20A_n38A` | 2+1 | B3A, B20A | `4x4-2x2` / `4x4` |
| `DC_1A_n38A` | 1+1 | B1A | `4x4` / `4x4` |
| `DC_20A_n38A` | 1+1 | B20A | `2x2` / `4x4` |
| `DC_3A_n38A` | 1+1 | B3A | `4x4` / `4x4` |
| `DC_8A_n38A` | 1+1 | B8A | `2x2` / `4x4` |

#### Banda NR `n20A` (3 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A_n20A` | 1+1 | B1A | `4x4` / `2x2` |
| `DC_3A_n20A` | 1+1 | B3A | `4x4` / `2x2` |
| `DC_7A_n20A` | 1+1 | B7A | `4x4` / `2x2` |

#### Banda NR `n8A` (3 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A_n8A` | 1+1 | B1A | `4x4` / `2x2` |
| `DC_3A_n8A` | 1+1 | B3A | `4x4` / `2x2` |
| `DC_7A_n8A` | 1+1 | B7A | `4x4` / `2x2` |

#### Banda NR `n5A` (2 combos)

| Combo EN-DC (DL) | CCs | Âncora UL LTE | Melhor MIMO (LTE / NR) |
|---|---:|---|---|
| `DC_1A_n5A` | 1+1 | B1A | `4x4` / `2x2` |
| `DC_3A_n5A` | 1+1 | B3A | `4x4` / `2x2` |

## 5. Combos LTE Carrier Aggregation (Set 0 — 187 DL explícitos / 515 DL+UL)

> **Regra de fallback 3GPP TS 36.331:** a tabela `md1drdi` armazena as combinações **maximais** (mais combos de menor ordem que introduzem bandas ou pares de UL CA específicos como `B1A+B20A`, `B3C`, `B43C`, `20A-28A`, `8A-32A`). Todos os subconjuntos 2CC/3CC/4CC derivados de combos maiores (ex.: `1A-3A`, `3A-7A`, `1A-7A`, `3A-20A`, `3A-28A`, `7A-20A`, `7C`, `40C`, `41C`, `42C`) são suportados implicitamente como fallback.

### 5.1 5CC LTE CA (29 DL únicos)

| Combo LTE CA (DL) | Configurações UL suportadas | Melhor MIMO DL | Camadas |
|---|---|---|---:|
| `1A-3A-28A-40C` | B40C, B1A, B3A, B28A, B40A | `2x2-4x4-2x2-4x4-4x4` | 16 |
| `1A-3A-28A-42C` | B1A, B3A, B28A, B42A | `2x2-4x4-2x2-4x4-4x4` | 16 |
| `1A-3A-3A-38A-38A` | B1A, B3A, B38A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `1A-3A-42D` | B1A, B3A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `1A-3A-7C-20A` | B7C, B1A, B3A, B7A, B20A | `2x2-4x4-4x4-4x4-2x2` | 16 |
| `1A-3A-7C-28A` | B7C, B1A, B3A, B7A, B28A | `2x2-4x4-4x4-4x4-2x2` | 16 |
| `1A-3C-7A-20A` | B3C, B1A, B3A, B7A, B20A | `2x2-4x4-4x4-4x4-2x2` | 16 |
| `1A-3C-7A-28A` | B3C, B1A, B3A, B7A, B28A | `2x2-4x4-4x4-4x4-2x2` | 16 |
| `1A-3C-7C` | B3C, B7C, B1A, B3A, B7A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `1A-41C-42C` | B42C, B1A, B41A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `1A-42E` | B1A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `28A-41C-42C` | B42C, B28A, B41A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `28A-42C-42C` | B42C, B28A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `3A-28A-40D` | B40C, B3A, B28A, B40A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `3A-28A-41A-42C` | B42C, B3A, B28A, B41A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `3A-28A-41C-42A` | B3A, B28A, B41A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `3A-40E` | B40C, B3A, B40A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `3A-41C-42C` | B41C, B42C, B3A, B41A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `3A-42C-42C` | B42C, B3A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `3A-42E` | B3A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `3C-7A-20A-32A` | B3C, B3A, B7A, B20A | `4x4-4x4-4x4-2x2-2x2` | 16 |
| `3C-7C-28A` | B3C, B7C, B3A, B7A, B28A | `2x2-4x4-4x4-4x4-2x2` | 16 |
| `3C-7D` | B7C, B3A, B7A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `41A-42C-42C` | B42C, B41A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `41C-41D` | B41C, B41A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `41C-42A-42C` | B41A, B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `41C-42C-42A` | B42A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `41D-41C` | B41C, B41A | `2x2-2x2-4x4-4x4-4x4` | 16 |
| `41F` | B41C, B41A | `2x2-2x2-4x4-4x4-4x4` | 16 |

### 5.2 4CC LTE CA (69 DL únicos)

| Combo LTE CA (DL) | Configurações UL suportadas | Melhor MIMO DL | Camadas |
|---|---|---|---:|
| `1A-1A-3A-3A` | B1A, B3A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-1A-3A-7A` | B1A, B3A, B7A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-3A-38A-38A` | B1A, B3A, B38A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-3A-38C` | B1A, B3A, B38A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-3A-3A-38A` | B1A, B3A, B38A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-3A-3A-7A` | B1A, B3A, B7A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-3A-40C` | B40C, B1A, B3A, B40A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-3A-41C` | B1A, B3A, B41A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-3A-42C` | B1A, B3A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-41A-42C` | B42C, B1A, B41A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-41C-42A` | B1A, B41A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-42D` | B1A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-3A-38A-38A` | B3A, B38A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-40D` | B40C, B3A, B40A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-41A-42C` | B42C, B3A, B41A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-41C-42A` | B41C, B3A, B41A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-41D` | B41C, B3A, B41A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-42A-42C` | B3A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-42C-42A` | B42A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-42D` | B3A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `3A-7D` | B3A, B7A | `4x4-4x4-4x4-4x4` | 16 |
| `40E` | B40C, B40A | `4x4-4x4-4x4-4x4` | 16 |
| `41A-41D` | B41A | `4x4-4x4-4x4-4x4` | 16 |
| `41A-42A-42C` | B41A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `41A-42C-42A` | B42A | `4x4-4x4-4x4-4x4` | 16 |
| `41C-41C` | B41C, B41A | `4x4-4x4-4x4-4x4` | 16 |
| `41C-42A-42A` | B41A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `41C-42C` | B41C, B42C, B41A, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `41D-41A` | B41C, B41A | `4x4-4x4-4x4-4x4` | 16 |
| `41E` | B41C, B41A | `4x4-4x4-4x4-4x4` | 16 |
| `42E` | B42C, B42A | `4x4-4x4-4x4-4x4` | 16 |
| `1A-28A-40C` | B1A, B28A, B40A | `4x4-2x2-4x4-4x4` | 14 |
| `1A-28A-42C` | B1A, B28A, B42A | `4x4-2x2-4x4-4x4` | 14 |
| `1A-3A-28A-40A` | B1A, B3A, B28A, B40A | `4x4-4x4-2x2-4x4` | 14 |
| `1A-3A-28A-42A` | B1A, B3A, B28A, B42A | `4x4-4x4-2x2-4x4` | 14 |
| `1A-3A-3A-20A` | B1A, B3A, B20A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-3A-3A-8A` | B1A, B3A, B8A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-3A-5A-7A` | B1A, B3A, B5A, B7A | `4x4-4x4-2x2-4x4` | 14 |
| `1A-3A-7A-32A` | B1A, B3A, B7A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-3A-8A-38A` | B1A, B3A, B8A, B38A | `4x4-4x4-2x2-4x4` | 14 |
| `1A-3C-20A` | B3C, B1A, B3A, B20A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-3C-28A` | B3C, B1A, B3A, B28A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-3C-5A` | B1A, B3A, B5A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-3C-8A` | B3C, B1A, B3A, B8A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-5A-7A-7A` | B1A, B5A, B7A | `4x4-2x2-4x4-4x4` | 14 |
| `1A-7A-7A-28A` | B1A, B7A, B28A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-7C-20A` | B7C, B1A, B7A, B20A | `4x4-4x4-4x4-2x2` | 14 |
| `1A-7C-28A` | B7C, B1A, B7A, B28A | `4x4-4x4-4x4-2x2` | 14 |
| `28A-40D` | B28A, B40A | `2x2-4x4-4x4-4x4` | 14 |
| `28A-41A-42C` | B42C, B28A, B41A, B42A | `2x2-4x4-4x4-4x4` | 14 |
| `28A-41C-42A` | B28A, B41A, B42A | `2x2-4x4-4x4-4x4` | 14 |
| `28A-42A-42C` | B28A, B42A | `2x2-4x4-4x4-4x4` | 14 |
| `28A-42C-42A` | B42A | `2x2-4x4-4x4-4x4` | 14 |
| `3A-28A-40C` | B3A, B28A, B40A | `4x4-2x2-4x4-4x4` | 14 |
| `3A-28A-41A-42A` | B3A, B28A, B41A, B42A | `4x4-2x2-4x4-4x4` | 14 |
| `3A-28A-41C` | B3A, B28A, B41A | `4x4-2x2-4x4-4x4` | 14 |
| `3A-28A-42C` | B42C, B3A, B28A, B42A | `4x4-2x2-4x4-4x4` | 14 |
| `3A-3A-7A-20A` | B3A, B7A, B20A | `4x4-4x4-4x4-2x2` | 14 |
| `3A-3A-8A-38A` | B3A, B8A, B38A | `4x4-4x4-2x2-4x4` | 14 |
| `3A-5A-7A-7A` | B3A, B5A, B7A | `4x4-2x2-4x4-4x4` | 14 |
| `3A-7A-7A-28A` | B3A, B7A, B28A | `4x4-4x4-4x4-2x2` | 14 |
| `3A-7C-20A` | B7C, B3A, B7A, B20A | `4x4-4x4-4x4-2x2` | 14 |
| `3C-7A-28A` | B3C, B3A, B7A, B28A | `4x4-4x4-4x4-2x2` | 14 |
| `3C-7A-32A` | B3C, B3A, B7A | `4x4-4x4-4x4-2x2` | 14 |
| `3C-8A-38A` | B3C, B3A, B8A, B38A | `4x4-4x4-2x2-4x4` | 14 |
| `8A-41D` | B41C, B8A, B41A | `2x2-4x4-4x4-4x4` | 14 |
| `1A-7A-20A-32A` | B1A, B7A, B20A | `4x4-4x4-2x2-2x2` | 12 |
| `3A-7A-20A-32A` | B3A, B7A, B20A | `4x4-4x4-2x2-2x2` | 12 |
| `3C-20A-32A` | B3C, B3A, B20A | `4x4-4x4-2x2-2x2` | 12 |

### 5.3 3CC LTE CA (69 DL únicos)

| Combo LTE CA (DL) | Configurações UL suportadas | Melhor MIMO DL | Camadas |
|---|---|---|---:|
| `1A-1A-3A` | B1A, B3A | `4x4-4x4-4x4` | 12 |
| `1A-1A-7A` | B1A, B7A | `4x4-4x4-4x4` | 12 |
| `1A-38A-38A` | B1A, B38A | `4x4-4x4-4x4` | 12 |
| `1A-38C` | B1A, B38A | `4x4-4x4-4x4` | 12 |
| `1A-3A-38A` | B1A, B3A, B38A | `4x4-4x4-4x4` | 12 |
| `1A-3A-3A` | B1A, B3A | `4x4-4x4-4x4` | 12 |
| `1A-3A-40A` | B1A, B3A, B40A | `4x4-4x4-4x4` | 12 |
| `1A-3A-41A` | B1A, B3A, B41A | `4x4-4x4-4x4` | 12 |
| `1A-3A-42A` | B1A, B3A, B42A | `4x4-4x4-4x4` | 12 |
| `1A-3C` | B3C, B1A, B3A | `4x4-4x4-4x4` | 12 |
| `1A-40C` | B40C, B1A, B40A | `4x4-4x4-4x4` | 12 |
| `1A-41A-42A` | B1A, B41A, B42A | `4x4-4x4-4x4` | 12 |
| `1A-41C` | B1A, B41A | `4x4-4x4-4x4` | 12 |
| `1A-42C` | B42C, B1A, B42A | `4x4-4x4-4x4` | 12 |
| `3A-38A-38A` | B3A, B38A | `4x4-4x4-4x4` | 12 |
| `3A-38C` | B3A, B38A | `4x4-4x4-4x4` | 12 |
| `3A-3A-41A` | B3A, B41A | `4x4-4x4-4x4` | 12 |
| `3A-40A-40A` | B3A, B40A | `4x4-4x4-4x4` | 12 |
| `3A-40C` | B40C, B3A, B40A | `4x4-4x4-4x4` | 12 |
| `3A-41A-42A` | B3A, B41A, B42A | `4x4-4x4-4x4` | 12 |
| `3A-41C` | B41C, B3A, B41A | `4x4-4x4-4x4` | 12 |
| `3A-42A-42A` | B3A, B42A | `4x4-4x4-4x4` | 12 |
| `3A-42C` | B42C, B3A, B42A | `4x4-4x4-4x4` | 12 |
| `3C-38A` | B3C, B3A, B38A | `4x4-4x4-4x4` | 12 |
| `3C-40A` | B3A, B40A | `4x4-4x4-4x4` | 12 |
| `3C-7A` | B3C, B3A, B7A | `4x4-4x4-4x4` | 12 |
| `41A-41C` | B41A | `4x4-4x4-4x4` | 12 |
| `41A-42A-42A` | B41A, B42A | `4x4-4x4-4x4` | 12 |
| `41A-42C` | B42C, B41A, B42A | `4x4-4x4-4x4` | 12 |
| `41C-41A` | B41A | `4x4-4x4-4x4` | 12 |
| `41C-42A` | B41C, B41A, B42A | `4x4-4x4-4x4` | 12 |
| `41D` | B41C, B41A | `4x4-4x4-4x4` | 12 |
| `7D` | B7A | `4x4-4x4-4x4` | 12 |
| `1A-1A-28A` | B1A, B28A | `4x4-4x4-2x2` | 10 |
| `1A-20A-38A` | B1A, B20A, B38A | `4x4-2x2-4x4` | 10 |
| `1A-28A-40A` | B1A, B28A, B40A | `4x4-2x2-4x4` | 10 |
| `1A-28A-42A` | B1A, B28A, B42A | `4x4-2x2-4x4` | 10 |
| `1A-3A-20A` | B1A, B3A, B20A | `4x4-4x4-2x2` | 10 |
| `1A-3A-28A` | B1A, B3A, B28A | `4x4-4x4-2x2` | 10 |
| `1A-3A-32A` | B1A, B3A | `4x4-4x4-2x2` | 10 |
| `1A-7A-32A` | B1A, B7A | `4x4-4x4-2x2` | 10 |
| `1A-8A-38A` | B1A, B8A, B38A | `4x4-2x2-4x4` | 10 |
| `28A-40C` | B40C, B28A, B40A | `2x2-4x4-4x4` | 10 |
| `28A-41A-42A` | B28A, B41A, B42A | `2x2-4x4-4x4` | 10 |
| `28A-41C` | B28A, B41A | `2x2-4x4-4x4` | 10 |
| `28A-42A-42A` | B28A, B42A | `2x2-4x4-4x4` | 10 |
| `28A-42C` | B42C, B28A, B42A | `2x2-4x4-4x4` | 10 |
| `3A-28A-40A` | B3A, B28A, B40A | `4x4-2x2-4x4` | 10 |
| `3A-28A-41A` | B3A, B28A, B41A | `4x4-2x2-4x4` | 10 |
| `3A-28A-42A` | B3A, B28A, B42A | `4x4-2x2-4x4` | 10 |
| `3A-3A-20A` | B3A, B20A | `4x4-4x4-2x2` | 10 |
| `3A-3A-28A` | B3A, B28A | `4x4-4x4-2x2` | 10 |
| `3A-7A-28A` | B3A, B7A, B28A | `4x4-4x4-2x2` | 10 |
| `3A-7A-32A` | B3A, B7A | `4x4-4x4-2x2` | 10 |
| `3A-8A-38A` | B3A, B8A, B38A | `4x4-2x2-4x4` | 10 |
| `3C-20A` | B3A+B20A, B3C, B3A, B20A | `4x4-4x4-2x2` | 10 |
| `3C-28A` | B3C, B3A, B28A | `4x4-4x4-2x2` | 10 |
| `3C-32A` | B3C, B3A | `4x4-4x4-2x2` | 10 |
| `3C-5A` | B3A, B5A | `4x4-4x4-2x2` | 10 |
| `3C-8A` | B3A+B8A, B3C, B3A, B8A | `4x4-4x4-2x2` | 10 |
| `5A-7A-7A` | B5A, B7A | `2x2-4x4-4x4` | 10 |
| `7A-7A-20A` | B7A, B20A | `4x4-4x4-2x2` | 10 |
| `7A-7A-28A` | B7A, B28A | `4x4-4x4-2x2` | 10 |
| `7C-20A` | B7A+B20A, B7C, B7A, B20A | `4x4-4x4-2x2` | 10 |
| `8A-41C` | B41C, B8A, B41A | `2x2-4x4-4x4` | 10 |
| `1A-20A-32A` | B1A, B20A | `4x4-2x2-2x2` | 8 |
| `3A-20A-32A` | B3A, B20A | `4x4-2x2-2x2` | 8 |
| `3A-8A-32A` | B3A, B8A | `4x4-2x2-2x2` | 8 |
| `7A-20A-32A` | B7A, B20A | `4x4-2x2-2x2` | 8 |

### 5.4 2CC LTE CA (explícitos) (20 DL únicos)

| Combo LTE CA (DL) | Configurações UL suportadas | Melhor MIMO DL | Camadas |
|---|---|---|---:|
| `1A-1A` | B1A | `4x4-4x4` | 8 |
| `1A-38A` | B1A, B38A | `4x4-4x4` | 8 |
| `1A-40A` | B1A, B40A | `4x4-4x4` | 8 |
| `1A-42A` | B1A, B42A | `4x4-4x4` | 8 |
| `38C` | B38C, B38A | `4x4-4x4` | 8 |
| `3A-38A` | B3A, B38A | `4x4-4x4` | 8 |
| `3A-42A` | B3A, B42A | `4x4-4x4` | 8 |
| `3C` | B3C, B3A | `4x4-4x4` | 8 |
| `41A-42A` | B41A, B42A | `4x4-4x4` | 8 |
| `43C` | B43A | `4x4-4x4` | 8 |
| `1A-20A` | B1A+B20A, B1A, B20A | `4x4-2x2` | 6 |
| `1A-32A` | B1A | `4x4-2x2` | 6 |
| `20A-38A` | B20A, B38A | `2x2-4x4` | 6 |
| `28A-40A` | B28A, B40A | `2x2-4x4` | 6 |
| `28A-42A` | B28A, B42A | `2x2-4x4` | 6 |
| `3A-32A` | B3A | `4x4-2x2` | 6 |
| `7A-32A` | B7A | `4x4-2x2` | 6 |
| `8A-38A` | B8A, B38A | `2x2-4x4` | 6 |
| `20A-28A` | B20A, B28A | `2x2-2x2` | 4 |
| `8A-32A` | B8A | `2x2-2x2` | 4 |

## 6. Apêndice: Variante Alternativa de Hardware na `md1drdi` (DRDI Set 2)

A imagem `md1drdi` embarca 3 conjuntos DRDI (`Set 0`, `Set 1`, `Set 2`). `Set 0` e `Set 1` são idênticos, e o hardware do NX620v seleciona o **Set 0** via strap ADC. O `Set 2` corresponde a uma revisão/BOM alternativa de front-end RF do RG500L-EU (diferenças nas bandas `B7/B42/B43/n77/n78`) com:

- **LTE CA:** 190 DL únicos (461 DL+UL) — remove `B7C` UL CA; adiciona `1A-3A-3A-28A, 3A-20A-28A, 3A-8A-41A`.
- **EN-DC:** 332 DL únicos (625 DL+UL) — adiciona **51 `n78C`**, **22 `n77C`** e **1 `n41C`** (2CC NR intra-banda em EN-DC) além de pares adicionais `n1+n78`/`n28+n41` (113 DL únicos extras), removendo 5 combos 4-LTE+1-NR.
- **5G NR SA:** 47 DL únicos (77 DL+UL) — adiciona 4 pares 2CC SA extras: `n20A-n38A, n20A-n41A, n28A-n41A, n3A-n40A`.
