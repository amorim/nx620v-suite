# Arquitetura do NX620v e descobertas de engenharia reversa

Esta página resume o que foi encontrado analisando o equipamento em bancada e o pacote GPL do firmware `BRBSN`, explicando **por que** os bloqueios originais existem e como o `nx620v-suite` conversa direto com as camadas de baixo nível.

## 1. Visão geral do hardware

Apesar de ser vendido como um roteador 5G AX3000 de consumo, internamente o NX620v tem uma arquitetura bem robusta:

- **SoC principal**: MediaTek MT6890 (plataforma T750), 4 núcleos ARMv8 até 2.0 GHz, integrando o baseband celular via módulo Quectel RG500L-EU (arquitetura OCPU).
- **Wi-Fi**: **dois chips MediaTek MT7915 independentes no barramento PCIe** (`14c3:7915` × 2), configurados com `DBDC_MODE=0` em `/var/Wireless/RT2860AP/l1profile.dat`. Cada banda tem seu próprio silício 4×4 e acelerador WARP (`warp0` e `warp1`).
- **Switch / PHY**: Realtek RTL8367S (switch Gigabit) + PHY 2.5G RTL8221.
- **Térmica**: ventoinha física ligada a 3 linhas de controle (`FAN0/1/2` em `/proc/tp_led`), gerenciada em espaço de usuário por `/bin/thermal_engine`.

## 2. Por que o firmware bloqueia EARFCN sem PCI

Na API web TR-181 (`/cgi_gdpr?9`), o objeto `DEV2_LTE_4G_CELL_LOCK` valida os parâmetros em C no daemon `cos`/`httpd`. Se `pci` vier vazio ou negativo (`-1`), a validação aborta com `errorcode: 9007` antes de repassar qualquer coisa para o modem.

Desmontando o `ql_ril_service` (aarch64), porém, o handler `hlos_nw_set_cell_arfcn_lock` traduz a requisição exatamente para o comando MediaTek:

```text
AT+EMMCHLCK=1,<rat>,0,<arfcn>,<pci>,<mode>
```

Quando o 5º argumento é deixado vazio (`AT+EMMCHLCK=1,7,0,<earfcn>,,3`), o baseband T750 aceita o comando normalmente e trava toda a portadora sem restringir PCI — contanto que o 4G esteja habilitado no `AT+ERAT`.

## 3. Por que o firmware esconde 160 MHz no 5 GHz

Olhando o `config.bba` do target `NX620v/BRBSN`, a opção de build aparece explicitamente desativada:

```text
# INCLUDE_WIFI_160MHZ is not set
```

Por causa dessa flag, a camada TR-181 (`DEV2_WIFI_RADIO`) restringe `supportedOperatingChannelBandwidths` a `Auto,20MHz,40MHz,80MHz`.

Já o driver de kernel (`mt_wifi.ko`, compilado a partir do SDK MediaTek) não removeu o suporte: em `mt7915.c` (`chip_cap_mcs_nss_init`), o chip declara `max_nss = 4` e `bw160_max_nss = 2`. Além disso, `wlan_config_get_he_bw()` em `config_he.c` mapeia `VHT_BW_160` automaticamente para `HE_BW_160`, e `mt7915-sku.dat` já traz todas as colunas de potência `BW160` e `RU996X2`. Assim, enviar `HtBw=1` + `VhtBw=2` + canal válido (`36` ou `100`) via `iwpriv rai0 set` ativa 160 MHz real no silício.

## 4. Por que a ventoinha quase nunca liga sozinha

O binário `/bin/thermal_engine` mantém um perfil acústico conservador, só subindo a marcha da ventoinha em limiares bem altos. Como o controle efetivo passa pelo script `/lib/fan_speed` escrevendo em `/proc/tp_led`, pausar temporariamente o `thermal_engine` (`SIGSTOP`) libera controle limpo das 4 marchas sem precisar matar o processo nem alterar a partição somente leitura.

## 5. Gargalo em passagens curtas de satélite (Starlink D2D)

Em redes terrestres, levar 8 a 15 segundos entre registrar na célula e receber IP dual-stack IPv4v6 passa despercebido. Em um satélite LEO visível por 1 a 3 minutos (e com variação rápida de Doppler/RSRP), esse atraso desperdiça metade da passagem.

Juntar quatro ajustes — manter o `mobiledog` pausado, configurar o Initial Attach APN como IPv4-only (`pdp_type=1`) para o IP nascer no próprio LTE Attach, escutar o barramento `ubus` (`ril.unsol.nw.data`) e disparar `ubus call modem_pdn start` em milissegundos — reduz drasticamente o tempo até o tráfego útil começar a passar.
