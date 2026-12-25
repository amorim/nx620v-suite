# Como Extrair Combos LTE CA, EN-DC e 5G NR SA do NX620v (`md1drdi`)

Guia rápido para reproduzir a extração completa de combinações de agregação do modem MediaTek MT6890 / Quectel RG500L-EU em ~1 minuto usando acesso root via SSH, sem depender da captura OTA de `UECapabilityInformation` (que só reporta combos solicitados pela operadora no `UECapabilityEnquiry`).

> **Atenção de segurança de hardware**
> - **NUNCA** leia ou escreva em `/proc/rtl8367s/reset` (derruba/reinicia o switch imediatamente).
> - **NÃO** envie `AT+EGMC=0,"ue_cap_query"` nem `AT+EGMC=0,"drdi_combine_idx"` via `mobile_cli` (esses comandos de teste RF travam a fila AT do daemon `mobile`).

---

## 1. Confirmar slot ativo, DRDI Set e políticas SBP

Conecte via SSH no NX620v (`192.168.1.1` ou IP da LAN) e rode:

```sh
# 1. Slot de boot ativo (bootslot=a -> mtd17 / md1img_a; bootslot=b -> mtd30 / md1img_b)
cat /proc/cmdline | tr ' ' '\n' | grep bootslot
cat /proc/mtd | grep md1img

# 2. Pino AUXADC de seleção de DRDI (~8 raw ≈ 0 V -> DRDI Set 0)
cat /sys/bus/iio/devices/iio:device0/in_voltage18_DRDI_raw

# 3. Bandas habilitadas e limites SBP (comandos AT seguros, somente leitura)
/usr/sbin/mobile_cli send_at_cmd 'AT+QGMR'
/usr/sbin/mobile_cli send_at_cmd 'AT+CGMR'
/usr/sbin/mobile_cli send_at_cmd 'AT+EPBSEH?'
/usr/sbin/mobile_cli send_at_cmd 'AT+ESBP=7,"SBP_LTE_CA"'
/usr/sbin/mobile_cli send_at_cmd 'AT+ESBP=7,"SBP_NR_CA"'
/usr/sbin/mobile_cli send_at_cmd 'AT+ESBP=8,"SBP_NR_CA_MAX_CC_NUM"'
/usr/sbin/mobile_cli send_at_cmd 'AT+ESBP=8,"SBP_NR_CA_MAX_UL_CC_NUM"'
/usr/sbin/mobile_cli send_at_cmd 'AT+ESBP=7,"SBP_CONFIG_CA_COMB_BY_SBPID"'
/usr/sbin/mobile_cli send_at_cmd 'AT+ESBP=7,"SBP_CONFIG_ENDC_COMB_BY_SBPID"'
```

- Se `SBP_CONFIG_CA_COMB_BY_SBPID = 0` e `SBP_CONFIG_ENDC_COMB_BY_SBPID = 0`, não há whitelist restritiva por operadora sobre as tabelas de hardware.

---

## 2. Fazer dump da partição `md1img` (~34 MB em ~4 segundos)

A partição `md1img` contém as sub-imagens `md1rom` (~30,8 MB) e `md1drdi` (~2,87 MB) nos primeiros ~34 MB (`520 × 65536 = 34.078.720` bytes). Usar `bs=65536` evita lentidão de leitura NAND.

**Opção A — Via SSH pipe direto para o PC (mais simples):**

```bash
ssh admin@192.168.1.1 "dd if=/dev/mtd17 bs=65536 count=520 2>/dev/null" > md1img.bin
```

**Opção B — Via BusyBox `tftp` (~9 MB/s em LAN, caso o SSH esteja lento):**

No roteador:
```sh
dd if=/dev/mtd17 of=/tmp/md1img.bin bs=65536 count=520
tftp -p -b 8192 -l /tmp/md1img.bin <IP_DO_PC> 6969
rm -f /tmp/md1img.bin
```

*(Para `bootslot=b`, substitua `/dev/mtd17` por `/dev/mtd30`. Em firmware stock eles costumam ser idênticos.)*

---

## 3. Extrair os combos e gerar arquivos para `uecapabilityparser`

Execute o script incluso neste diretório (Python 3 padrão, sem dependências externas):

```bash
python docs/combos/extract_mtk_drdi_combos.py md1img.bin --out-dir docs/combos --set 0
```

O script localiza automaticamente o cabeçalho MediaTek `0x58881688` + `"md1drdi\0"` e gera em `docs/combos/uecapabilityparser/`:

| Arquivo | Tipo no `uecapabilityparser` | Conteúdo |
|---|---|---|
| `nx620v-rg500l-eu-mtk-lte-ca.txt` | **`MEDIATEK CA_COMB_INFO`** (`-t M`) | 515 combos LTE CA (DL+UL) com MIMO por banda |
| `nx620v-rg500l-eu-mtk-nr-trace.txt` | **`MEDIATEK NR Trace Log`** (`-t MNR`) | 412 EN-DC + 67 5G NR SA com MIMO por CC, UL MIMO, BW e SCS |
| `nx620v-rg500l-eu-uecapabilityparser.json` | JSON nativo (`Capabilities.kt`) | Todos os combos (LTE CA + EN-DC + NR SA) + bandas em um único JSON |

### Importando no `uecapabilityparser` (instância pública ou local)

- **Web UI (ex.: instância pública do `uecapabilityparser`):** o formulário `/parser` aceita formatos de entrada (`LogType`), não o JSON de saída `Capabilities`. Envie os dois arquivos `.txt`:
  1. `nx620v-rg500l-eu-mtk-lte-ca.txt` selecionando **`MEDIATEK CA_COMB_INFO`** (`M`).
  2. `nx620v-rg500l-eu-mtk-nr-trace.txt` selecionando **`MEDIATEK NR Trace Log`** (`MNR`).
- **CLI local:**
  ```bash
  ./uecapabilityparser cli -t M   -i docs/combos/uecapabilityparser/nx620v-rg500l-eu-mtk-lte-ca.txt   -c nx620v-lte.csv
  ./uecapabilityparser cli -t MNR -i docs/combos/uecapabilityparser/nx620v-rg500l-eu-mtk-nr-trace.txt -c nx620v-nr.csv
  ```

---

## 4. Referência rápida da estrutura binária da `md1drdi`

Para quem quiser adaptar o script para outro firmware `MOLY.NR15` / MT6890:

- **Sub-imagem `md1drdi`:** cabeçalho de 512 bytes (`0x200`) iniciado por `88 16 88 58 <u32 size> "md1drdi\0"` (neste firmware, cabeçalho em `0x01d57cd0`, payload em `0x01d57ed0`, tamanho `2.868.960` bytes).
- **3 conjuntos DRDI (`Set 0`, `Set 1`, `Set 2`)** compilados para o mesmo endereço virtual em RAM:
  - **LTE CA (`0x228000..0x27c000`):** cabeçalho de 28 bytes `(u16 f0=1, u16 f1=tipo_cc, u32 n_bands, u32 ptr_bands, u32 n_mimo, u32 ptr_mimo, u32 n_extra, u32 ptr_extra)` com `ptr_extra == (offset + 0x1c) + base_va`. Cada banda tem 3 bytes `[band, ul_bw_class, dl_bw_class]` (`0=A..5=F, 6=NONE`) e cada CC de MIMO tem 1 byte (`2=2×2`, `3=4×4`).
  - **EN-DC e 5G NR SA (`0x27cc90..0x2b1000`):** cabeçalho `(u32 flags, u32 mode=2, u32 ptr_lte, u32 ptr_nr)`. Quando `ptr_lte == 0`, o registro é **5G NR SA**; quando `ptr_lte != 0`, é **EN-DC**. Cada banda NR tem 3 bytes `[band, ul_class, dl_class]` (`17/0x11 = NONE`), e cada CC NR/LTE tem 2 bytes de parâmetros com byte 1 = `0` (`2×2`) ou `1` (`4×4`).
  - **Tabela extra de NR UL MIMO / 2T4R (`0x28f0c0` no Set 0):** pares `(u32 cid, u8[4] flags)` indexados de trás para frente (`cid = total_combos - 1 - idx`).

Veja o catálogo completo extraído em [combos-lte-endc-nr-sa.md](combos-lte-endc-nr-sa.md).
