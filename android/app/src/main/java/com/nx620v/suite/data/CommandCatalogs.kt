package com.nx620v.suite.data

import java.text.Normalizer

data class CommandCatalogEntry(
    val cmd: String,
    val category: String,
    val description: String,
    val hint: String = "",
    val isDanger: Boolean = false,
)

object CommandCatalogs {

    private val DIACRITICS = Regex("\\p{InCombiningDiacriticalMarks}+")

    fun normalize(input: String): String {
        val nfd = Normalizer.normalize(input, Normalizer.Form.NFD)
        return DIACRITICS.replace(nfd, "").lowercase().trim()
    }

    fun filter(
        catalog: List<CommandCatalogEntry>,
        query: String,
        limit: Int = 24,
    ): List<CommandCatalogEntry> {
        val q = normalize(query)
        if (q.isEmpty()) return catalog.take(limit)
        val tokens = q.split(Regex("\\s+")).filter { it.isNotEmpty() }
        val scored = ArrayList<Pair<Int, CommandCatalogEntry>>()
        for (entry in catalog) {
            val cmdNorm = normalize(entry.cmd)
            val catNorm = normalize(entry.category)
            val descNorm = normalize(entry.description)
            val hintNorm = normalize(entry.hint)
            val combined = "$cmdNorm $catNorm $descNorm $hintNorm"
            if (tokens.all { it in combined }) {
                val score = when {
                    cmdNorm == q -> 0
                    cmdNorm.startsWith(q) -> 1
                    q in cmdNorm -> 2
                    q in catNorm || q in hintNorm -> 3
                    else -> 4
                }
                scored.add(score to entry)
            }
        }
        return scored.sortedWith(compareBy<Pair<Int, CommandCatalogEntry>> { it.first }.thenBy { it.second.cmd })
            .take(limit)
            .map { it.second }
    }

    fun isDangerous(command: String, catalog: List<CommandCatalogEntry>): Boolean {
        val trimmed = command.trim()
        if (trimmed.isEmpty()) return false
        val low = trimmed.lowercase()
        val match = catalog.firstOrNull { it.cmd.equals(trimmed, ignoreCase = true) }
        if (match != null && match.isDanger) return true
        return listOf(
            "at+cfun=0", "at+cfun=4", "at+cfun=1,1", "at+efun=0", "at+erftx",
            "at+eboot", "at+epoc", "at+esadm", "at+emetacfg", "at+ecfgset",
            "at+esmlck", "at+esimpower=0", "at+qbootmode", "at+qfotaupg",
            "at%poweroff", "at%reboot", "at%restart", "at&f", "at+ecal",
            "ate=atestart", "devmem", "nvram_test", "sysrq-trigger", "poweroff", "reboot",
        ).any { it in low }
    }

    val AT_CATALOG: List<CommandCatalogEntry> = listOf(
        // --- Locks, Bandas, RAT e 5G ---
        CommandCatalogEntry("AT+EMMCHLCK?", "Lock RF", "Consulta lock atual de EARFCN/UARFCN/PCI (T750)", "Query"),
        CommandCatalogEntry("AT+EMMCHLCK=1,7,0,3425,,3", "Lock RF [NVRAM]", "Trava EARFCN 3425 (B7 D2D) sem PCI em modo idle+conectado", "Starlink"),
        CommandCatalogEntry("AT+EMMCHLCK=1,7,0,1850,,3", "Lock RF [NVRAM]", "Trava EARFCN 1850 (B3) sem PCI", "LTE B3"),
        CommandCatalogEntry("AT+EMMCHLCK=1,2,0,10713,,3", "Lock RF [NVRAM]", "Trava UARFCN 3G WCDMA sem PSC (rat=2)", "3G"),
        CommandCatalogEntry("AT+EMMCHLCK=0", "Lock RF [NVRAM]", "Remove completamente o lock EARFCN/PCI e limpa a NVRAM", "Unlock"),
        CommandCatalogEntry("AT+EGCELLLOCK?", "Lock 5G", "Consulta lock de célula 5G SA (NR-ARFCN + PCI)", "Query"),
        CommandCatalogEntry("AT+EGCELLLOCK=0", "Lock 5G", "Remove lock de célula 5G SA", "Unlock"),
        CommandCatalogEntry("""AT+QNWLOCK="common/4g",1,3425,100""", "Lock RF", "Multi-cell whitelist lock 4G via atcid [EXEMPLO]", "atcid"),
        CommandCatalogEntry("""AT+QNWLOCK="common/5g",1,632000,100,30,78""", "Lock 5G", "Multi-cell whitelist lock 5G via atcid [EXEMPLO]", "atcid"),
        CommandCatalogEntry("AT+EPBSEH?", "Bandas", "Lê máscaras hexadecimais de bandas 2G/3G/4G/5G", "Query"),
        CommandCatalogEntry("""AT+EPBSEH="00000000","00000000","0000000000000040","000000000000000000000000"""", "Bandas [NVRAM]", "Isola exclusivamente a banda LTE B7 (bitmask 0x40)", "Só B7"),
        CommandCatalogEntry("AT+EPBSE?", "Bandas", "Leitura legada de bandas habilitadas", "Query"),
        CommandCatalogEntry("AT+ERAT?", "RAT", "Lê RAT atual e preferido (3=4G, 15=5G, 19=5G+4G, 21=Auto)", "Query"),
        CommandCatalogEntry("AT+ERAT=3", "RAT", "Força 4G LTE Only", "4G Only"),
        CommandCatalogEntry("AT+ERAT=15", "RAT", "Força 5G NR SA Only", "5G Only"),
        CommandCatalogEntry("AT+ERAT=19", "RAT", "Habilita 4G LTE + 5G NR (SA/NSA)", "4G+5G"),
        CommandCatalogEntry("AT+ERAT=21", "RAT", "Modo automático completo (5G + 4G + 3G)", "Auto"),
        CommandCatalogEntry("AT+E5GOPT?", "5G", "Consulta opção 5G (1=Off, 3=SA, 5=NSA, 7=SA+NSA)", "Query"),
        CommandCatalogEntry("AT+E5GOPT=7", "5G", "Habilita 5G SA e NSA simultaneamente", "SA+NSA"),
        CommandCatalogEntry("AT+E5GOPT=5", "5G", "Força 5G NSA Only (EN-DC)", "NSA"),
        CommandCatalogEntry("AT+E5GOPT=3", "5G", "Força 5G SA Only", "SA"),
        CommandCatalogEntry("AT+EPRATL?", "RAT", "Consulta Preferred RAT Lock", "Query"),
        CommandCatalogEntry("AT+EPRATL=0", "RAT", "Desativa Preferred RAT Lock", "Off"),
        CommandCatalogEntry("AT+EDMFAPP=6,4", "RF", "Portadoras ativas (PCC/SCC), BW, Rank Index, Modulação, MCS, CQI e TX power", "CA/Mod"),
        CommandCatalogEntry("AT+EDMFAPP=6,10", "RF", "Medições de sinal (RSRP/RSRQ/SINR) por portadora LTE/NR ativa", "CA Meas"),
        CommandCatalogEntry("AT+QKENDC?", "5G NSA", "Consulta status EN-DC (5G NSA)", "atcid"),

        // --- Telemetria RF, MIMO, CA e AMBR ---
        CommandCatalogEntry("AT+ECELL", "RF", "Célula servidora e vizinhas com RSRP, RSRQ, SINR, PCI, ARFCN e PLMN", "Células"),
        CommandCatalogEntry("AT+EFCELL", "RF", "Dump estendido de informações de célula", "Full"),
        CommandCatalogEntry("AT+ENBR", "RF", "Lista de células vizinhas medidas pelo baseband", "Vizinhas"),
        CommandCatalogEntry("""AT+QNWCFG="lte_rsrp"""", "Antena", "RSRP LTE por cadeia RX0..RX3", "4xRX"),
        CommandCatalogEntry("""AT+QNWCFG="lte_sinr"""", "Antena", "SINR LTE por cadeia RX0..RX3", "4xRX"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_ssb_rsrp"""", "Antena", "SSB RSRP 5G NR por cadeia RX0..RX3", "4xRX"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_ssb_sinr"""", "Antena", "SSB SINR 5G NR por cadeia RX0..RX3", "4xRX"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_trs_rsrp"""", "Antena", "TRS RSRP 5G NR", "TRS"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_trs_sinr"""", "Antena", "TRS SINR 5G NR", "TRS"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_point_a_arfcn"""", "RF", "NR-ARFCN do Point A da portadora 5G", "5G"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_ulbw"""", "RF", "Largura de banda de uplink 5G", "5G UL"),
        CommandCatalogEntry("""AT+QNWCFG="lte_ambr"""", "Dados", "Velocidade máxima contratada (APN-AMBR DL/UL) em 4G", "AMBR"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_ambr"""", "Dados", "Velocidade máxima contratada (Session-AMBR DL/UL) em 5G", "AMBR"),
        CommandCatalogEntry("""AT+QNWCFG="lte_throughput_info"""", "Dados", "Throughput instantâneo de camada L1/MAC 4G", "L1/MAC"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_throughput_info"""", "Dados", "Throughput instantâneo de camada L1/MAC 5G", "L1/MAC"),
        CommandCatalogEntry("""AT+QNWCFG="errc_nr_meas"""", "RF", "Medições 5G reportadas durante sessão 4G (NSA)", "EN-DC"),
        CommandCatalogEntry("""AT+QNWCFG="lte_tx_pwr"""", "RF", "Potência de transmissão TX LTE (dBm)", "TX dBm"),
        CommandCatalogEntry("""AT+QNWCFG="nr5g_tx_pwr"""", "RF", "Potência de transmissão TX 5G NR (dBm)", "TX dBm"),
        CommandCatalogEntry("""AT+EGMC=0,"rx_mimo_set"""", "MIMO", "Lê configuração 4x4 vs 2x2 RX MIMO LTE", "MIMO 4G"),
        CommandCatalogEntry("""AT+EGMC=1,"rx_mimo_set",1,1,1,1,1,1""", "MIMO", "Força 4x4 RX MIMO em 4G LTE", "4x4"),
        CommandCatalogEntry("""AT+EGMC=1,"rx_mimo_set",1,0,0,1,1,1""", "MIMO", "Força 2x2 RX MIMO em 4G LTE", "2x2"),
        CommandCatalogEntry("""AT+EGMC=0,"nr_lpwr"""", "5G L1", "Lê flags de economia L1 5G (DVFS/ARX/LORX)", "LPWR"),
        CommandCatalogEntry("AT+CSCON?", "RF", "Estado RRC (0=IDLE, 1=CONNECTED)", "RRC"),
        CommandCatalogEntry("AT+CSQ", "RF", "RSSI e BER básicos", "RSSI"),
        CommandCatalogEntry("AT+ECSQ", "RF", "Qualidade de sinal estendida MediaTek", "Ext"),
        CommandCatalogEntry("AT+TXPWRSTUS", "RF", "Status de potência TX do baseband", "TX"),
        CommandCatalogEntry("AT+ELCE?", "RF", "Link Capacity Estimation (capacidade estimada)", "LCE"),
        CommandCatalogEntry("AT+EXLCE?", "RF", "Link Capacity Estimation estendida", "Ext LCE"),

        // --- Flags AT+ESBP Auditadas (5G/4G Max Performance) ---
        CommandCatalogEntry("""AT+ESBP=8,"SBP_NR_SA_RX_DOWNGRADE"""", "SBP 5G", "Lê flag SBP de downgrade MIMO 5G SA (0=4x4, 3=2x2)", "Get"),
        CommandCatalogEntry("""AT+ESBP=6,"SBP_NR_SA_RX_DOWNGRADE",0""", "SBP 5G [NVRAM]", "Restaura 4x4 MIMO pleno em 5G SA na NVRAM", "4x4"),
        CommandCatalogEntry("""AT+ESBP=7,"SBP_UE_CAP_SRS_TXPORTSWITCH"""", "SBP 5G", "Consulta SRS TX Port Switching (beamforming TDD 5G)", "SRS"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_UE_CAP_SRS_TXPORTSWITCH",1""", "SBP 5G [NVRAM]", "Habilita SRS TX Port Switching (t1r4/t2r4) na NVRAM", "SRS On"),
        CommandCatalogEntry("""AT+ESBP=7,"SBP_NR_REPORT_FALLBACK_CA"""", "SBP 5G", "Consulta reporte de combos CA fallback 5G NR", "NR CA"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_NR_REPORT_FALLBACK_CA",1""", "SBP 5G [NVRAM]", "Habilita reporte de combos CA fallback 5G NR", "NR CA On"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_NR_CA_FALLBACK_BAND_WIDTH_CLASS",1""", "SBP 5G [NVRAM]", "Habilita fallback de Bandwidth Class em 5G NR CA", "BW CA"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_NR_CA_WHITE_LIST_FALLBACK",1""", "SBP 5G [NVRAM]", "Habilita fallback da whitelist de combos 5G NR CA", "WL CA"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_LTE_REPORT_FALLBACK_CA",1""", "SBP 4G [NVRAM]", "Habilita reporte de combos CA fallback 4G LTE", "LTE CA"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_UTILIZE_MRDC_CAP_SIZE",1""", "SBP 5G [NVRAM]", "Otimiza tamanho da capacidade MR-DC/EN-DC no UE Capability", "MR-DC"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_SET_SIMULTANEOUSRXTXINTERBANDENDC_AS_SUPPORT",1""", "SBP 5G [NVRAM]", "Anuncia suporte simultâneo RX/TX inter-banda em EN-DC", "EN-DC"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_INTER_BAND_CONTIGUOUS_MRDC_SUPPORT",1""", "SBP 5G [NVRAM]", "Habilita suporte a MR-DC inter-banda contíguo", "MR-DC"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_CHECK_DL256QAM_PLMN_TABLE",0""", "SBP RF [NVRAM]", "Remove restrição por PLMN para DL 256-QAM", "256QAM"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_DISABLE_UL64QAM_WHEN_CA_DISABLED",0""", "SBP RF [NVRAM]", "Mantém UL 64-QAM habilitado mesmo sem CA ativo", "UL QAM"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_5G_SA_ROHC_TCP_PROFILE_SUPPORT",1""", "SBP 5G [NVRAM]", "Habilita compressão de cabeçalho TCP ROHC em 5G SA", "ROHC"),
        CommandCatalogEntry("""AT+ESBP=5,"SBP_5G_SA_UPLINK_ONLY_ROHC_TCP_PROFILE_SUPPORT",1""", "SBP 5G [NVRAM]", "Habilita ROHC TCP Uplink-Only em 5G SA", "ROHC UL"),
        CommandCatalogEntry("""AT+ESBP=7,"SBP_NR_CAP_DISABLE_PUSCH_LBRM"""", "SBP 5G", "Verifica PUSCH LBRM (manter sempre 0 para não degradar UL)", "LBRM"),

        // --- Registro, PLMN, PDN, APN, IMS e Energia ---
        CommandCatalogEntry("AT+CEREG?", "Rede", "Estado de registro EPS/4G", "4G Reg"),
        CommandCatalogEntry("AT+C5GREG?", "Rede", "Estado de registro 5GS/5G", "5G Reg"),
        CommandCatalogEntry("AT+CREG?", "Rede", "Estado de registro CS", "CS Reg"),
        CommandCatalogEntry("AT+CGREG?", "Rede", "Estado de registro GPRS/PS", "PS Reg"),
        CommandCatalogEntry("AT+COPS?", "Rede", "Operadora atual, modo de seleção e RAT", "PLMN"),
        CommandCatalogEntry("AT+COPS=?", "Rede", "Varredura completa de operadoras visíveis (20-40s)", "Scan"),
        CommandCatalogEntry("""AT+COPS=1,2,"72435",7""", "Rede", "Força PLMN manual 72435 em LTE", "Starlink"),
        CommandCatalogEntry("AT+COPS=0", "Rede", "Seleção automática de operadora", "Auto"),
        CommandCatalogEntry("AT+CGDCONT?", "PDN", "Lista perfis PDP/APN configurados", "APN"),
        CommandCatalogEntry("AT+CGACT?", "PDN", "Estado de ativação de cada contexto PDP", "PDN"),
        CommandCatalogEntry("AT+CGPADDR", "PDN", "Endereços IPv4/IPv6 atribuídos às sessões PDN", "IP"),
        CommandCatalogEntry("AT+EPDN?", "PDN", "Status detalhado de PDNs no MediaTek", "MTK PDN"),
        CommandCatalogEntry("AT+EIAAPN?", "PDN", "Initial Attach APN do LTE Attach", "IA APN"),
        CommandCatalogEntry("AT+EDRBSTATE?", "PDN", "Estado dos Data Radio Bearers", "DRB"),
        CommandCatalogEntry("AT+CEMODE?", "IMS/PS", "Modo EPS (0=PS-only, 1=CS/PS voice, 2=CS/PS data)", "EPS"),
        CommandCatalogEntry("AT+EIMSCFG?", "IMS/PS", "Configuração IMS/VoLTE/VoWiFi/ViLTE", "IMS"),
        CommandCatalogEntry("AT+EFD?", "Energia", "Fast Dormancy MTK (AT+EFD=2,0 off; AT+EFD=2,1 on)", "FD"),
        CommandCatalogEntry("AT+EFD=2,0", "Energia", "Desativa Fast Dormancy (reduz drops de RRC)", "FD Off"),
        CommandCatalogEntry("AT+EFD=2,1", "Energia", "Ativa Fast Dormancy (padrão de fábrica)", "FD On"),
        CommandCatalogEntry("AT+C5GNSSAI?", "5G", "Network Slicing (NSSAI) configurado em 5G", "Slice"),

        // --- Hardware, Modem, SIM e Diagnóstico ---
        CommandCatalogEntry("ATI", "Modem", "Identificação do módulo Quectel/MediaTek", "Info"),
        CommandCatalogEntry("AT+CGMR", "Modem", "Revisão do firmware do baseband", "FW"),
        CommandCatalogEntry("AT+EMDVER", "Modem", "Versão completa do firmware MediaTek", "FW"),
        CommandCatalogEntry("AT+CGSN", "Modem", "Lê IMEI do módulo", "IMEI"),
        CommandCatalogEntry("AT+ETHERMAL", "Hardware", "Telemetria térmica interna do baseband", "Temp"),
        CommandCatalogEntry("AT+QTEMP", "Hardware", "Sensores térmicos Quectel via atcid", "atcid"),
        CommandCatalogEntry("AT+QADC=0", "Hardware", "Leitura de conversor ADC da placa", "ADC"),
        CommandCatalogEntry("AT+QGGNSSCN?", "GNSS", "Sonda subsistema GNSS/GPS via atcid", "GNSS"),
        CommandCatalogEntry("AT+QGDCNT?", "Dados", "Contador acumulado de bytes no módulo", "Bytes"),
        CommandCatalogEntry("AT+QETH?", "Rede", "Configuração SGMII/Ethernet no módulo", "SGMII"),
        CommandCatalogEntry("AT+QPCIE?", "Hardware", "Diagnóstico do barramento PCIe", "PCIe"),
        CommandCatalogEntry("AT+ICCID", "SIM", "Lê ICCID do cartão SIM", "SIM"),
        CommandCatalogEntry("AT+ECIMI", "SIM", "Lê IMSI do cartão SIM", "IMSI"),
        CommandCatalogEntry("AT+ESIMINFO", "SIM", "Informações estendidas do USIM", "SIM"),
        CommandCatalogEntry("AT+CRSM=176,28539,0,0,12", "SIM", "Lê EF_FPLMN (6F7B) — operadoras proibidas", "FPLMN"),
        CommandCatalogEntry("AT+PSBEARER", "RF", "Mostra bearer PS ativo (HSPA+, LTE, NR)", "Bearer"),
        CommandCatalogEntry("AT+EREGINFO", "Rede", "Detalhes do último registro/rejeição na rede", "Reg"),
        CommandCatalogEntry("AT+ESRVSTATE", "Rede", "Estado detalhado de serviço", "Srv"),
        CommandCatalogEntry("AT+CLAC", "Modem", "Lista todos os comandos AT suportados pelo baseband", "300+"),

        // --- Comandos Perigosos / Destrutivos (exigem confirmação) ---
        CommandCatalogEntry("AT+CFUN=4", "PERIGO [RF]", "Coloca modem em modo avião (derruba WAN imediatamente)", "Avião", isDanger = true),
        CommandCatalogEntry("AT+CFUN=0", "PERIGO [RF]", "Desliga pilha RF + SIM (funcionalidade mínima)", "Min", isDanger = true),
        CommandCatalogEntry("AT+CFUN=1,1", "PERIGO [MODEM]", "Reinicia completamente o baseband do modem", "Reboot", isDanger = true),
        CommandCatalogEntry("AT+EFUN=0", "PERIGO [RF]", "Desliga rádio MediaTek diretamente", "MTK Off", isDanger = true),
        CommandCatalogEntry("AT+EBOOT", "PERIGO [MODEM]", "Reinicia/entra em estado de boot do baseband", "Boot", isDanger = true),
        CommandCatalogEntry("AT+EPOC", "PERIGO [MODEM]", "Desliga o baseband (exige reboot do roteador)", "PowerOff", isDanger = true),
        CommandCatalogEntry("AT+ESIMPOWER=0", "PERIGO [SIM]", "Corta alimentação elétrica do cartão SIM", "SIM Off", isDanger = true),
        CommandCatalogEntry("AT&F", "PERIGO [AT]", "Restaura perfil AT atual para padrões de fábrica", "Reset", isDanger = true),
    )

    val SSH_CATALOG: List<CommandCatalogEntry> = listOf(
        // --- Wi-Fi 6 MT7915 (iwpriv) ---
        CommandCatalogEntry("iwpriv rai0 stat", "Wi-Fi 5G", "Temperatura MT7915 5G, Channel Utilization %, TX/RX PER"),
        CommandCatalogEntry("iwpriv ra0 stat", "Wi-Fi 2.4G", "Temperatura MT7915 2.4G, Channel Utilization %, TX/RX PER"),
        CommandCatalogEntry("iwpriv rai0 show devinfo; dmesg | tail -n 60", "Wi-Fi 5G", "Canal, cen_ch, ht_bw, vht_bw e largura real (160C/80)"),
        CommandCatalogEntry("iwpriv rai0 set PercentageCtrl=1; iwpriv rai0 set PowerDropCtrl=50; iwpriv rai0 set TxPower=50", "Wi-Fi TxP", "Aplica atenuação real de potência 5 GHz (50% = -3 dB no N9)"),
        CommandCatalogEntry("iwpriv rai0 set PercentageCtrl=1; iwpriv rai0 set PowerDropCtrl=100; iwpriv rai0 set TxPower=100", "Wi-Fi TxP", "Restaura potência máxima 5 GHz (100% = 0 dB drop)"),
        CommandCatalogEntry("iwpriv rai0 set TxPowerInfo=0; dmesg | tail -n 40", "Wi-Fi TxP", "Lê telemetria real de Power Drop (dBm) e TPC do rádio 5 GHz"),
        CommandCatalogEntry("iwpriv rai0 get_mac_table", "Wi-Fi STA", "Tabela de clientes associados em 5 GHz (MAC, RSSI, MCS, BW)"),
        CommandCatalogEntry("iwpriv ra0 get_mac_table", "Wi-Fi STA", "Tabela de clientes associados em 2.4 GHz"),
        CommandCatalogEntry("iwpriv rai0 set VhtBw=2", "Wi-Fi 160M", "Força 160 MHz contíguos no MT7915 5 GHz"),
        CommandCatalogEntry("iwpriv rai0 set VhtBw=1", "Wi-Fi 80M", "Retorna 5 GHz para 80 MHz (4x4 MIMO)"),
        CommandCatalogEntry("iwpriv rai0 set DfsNOPClean=1", "Wi-Fi DFS", "Limpa canais bloqueados por detecção de radar (NOP)"),
        CommandCatalogEntry("iwpriv rai0 set MuOfdma=1", "Wi-Fi 6", "Liga/desliga MU-OFDMA (1/0)"),
        CommandCatalogEntry("iwpriv rai0 set twtsupport=1", "Wi-Fi 6", "Liga/desliga Target Wake Time (1/0)"),
        CommandCatalogEntry("iwpriv rai0 set ETxBfEnCond=1", "Wi-Fi BF", "Habilita Explicit Tx Beamforming"),
        CommandCatalogEntry("iwpriv rai0 set CountryCode=BR", "Wi-Fi Reg", "Define domínio regulatório 5 GHz (Anatel BR)"),

        // --- mobile_cli & ubus ---
        CommandCatalogEntry("/usr/sbin/mobile_cli get_all_stat", "mobile_cli", "Todos os status consolidados do daemon mobile"),
        CommandCatalogEntry("/usr/sbin/mobile_cli get_cell", "mobile_cli", "Informações de célula e localização"),
        CommandCatalogEntry("/usr/sbin/mobile_cli get_modem_rf_band_info", "mobile_cli", "Bandas RF suportadas/ativas no baseband"),
        CommandCatalogEntry("/usr/sbin/mobile_cli get_net_type", "mobile_cli", "Tipo de rede ativa (LTE/5G SA/NSA)"),
        CommandCatalogEntry("/usr/sbin/mobile_cli sim get_sim_stat", "mobile_cli", "Status do cartão SIM e PIN"),
        CommandCatalogEntry("/usr/sbin/mobile_cli send_at_cmd 'AT+EDMFAPP=6,4'", "mobile_cli", "Portadoras CA, MIMO Rank, MCS, CQI e TX power"),
        CommandCatalogEntry("ubus -v list", "ubus", "Lista todos os objetos e métodos RPC no ubus"),
        CommandCatalogEntry("""ubus call modem_pdn status '{"apn":"zap.vivo.com.br"}'""", "ubus PDN", "Consulta status PDN da APN"),
        CommandCatalogEntry("""ubus call log read '{"lines":80,"stream":false,"oneshot":true}'""", "ubus Log", "Lê últimas 80 linhas do logd"),

        // --- SoC, Térmica, Cooler, Switch, HWNAT e Rede ---
        CommandCatalogEntry("cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor", "SoC CPU", "Frequência atual (kHz) e governor dos núcleos MT6890"),
        CommandCatalogEntry("for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo performance > \"\$g\"; done", "SoC CPU", "Trava os 4 núcleos ARMv8 em 2.0 GHz (governor performance)"),
        CommandCatalogEntry("for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo schedutil > \"\$g\"; done", "SoC CPU", "Restaura governor padrão schedutil"),
        CommandCatalogEntry("for z in /sys/class/thermal/thermal_zone*; do echo \"\$(basename \$z) \$(cat \$z/type) \$(cat \$z/temp)\"; done", "Térmica", "Lê todas as 22 zonas térmicas do SoC/baseband/PAs/PMIC"),
        CommandCatalogEntry("for c in /sys/class/thermal/cooling_device*; do echo \"\$(basename \$c) \$(cat \$c/type) \$(cat \$c/cur_state)/\$(cat \$c/max_state)\"; done", "Throttling", "Lê estado atual de todos os cooling_devices"),
        CommandCatalogEntry("killall -STOP thermal_engine; /lib/fan_speed set 3", "Cooler", "Pausa thermal_engine e trava ventoinha em TURBO (100%)"),
        CommandCatalogEntry("/lib/fan_speed set 0; killall -CONT thermal_engine", "Cooler", "Devolve controle da ventoinha ao thermal_engine"),
        CommandCatalogEntry("cat /proc/tp_lte_ant_switch; cat /proc/tp_led_switch", "Hardware", "Lê GPIOs de antena LTE/5G (207/208) e chave LED master"),
        CommandCatalogEntry("cat /proc/rtl8367s/phy_status; cat /proc/rtl8367s/mib_cnt_partial", "Switch", "Status físico e contadores MIB das portas RTL8367S"),
        CommandCatalogEntry("cat /proc/mtketh/eth1_state; cat /proc/mtketh/esw_cnt", "Ethernet", "Link/velocidade e contadores da interface Ethernet 2.5G"),
        CommandCatalogEntry("cat /proc/warp_ctrl/warp0/stat; cat /proc/warp_ctrl/warp1/stat", "WARP", "Status dos aceleradores Wi-Fi WARP0 e WARP1"),
        CommandCatalogEntry("hwnat -g", "HWNAT", "Lista entradas Hardware NAT Binded (aceleradas em PPE)"),
        CommandCatalogEntry("cat /proc/hnat/disabling_hwnat; cat /proc/sys/net/netfilter/nf_conntrack_count", "HWNAT", "Estado do offload HWNAT e conexões NAT ativas"),
        CommandCatalogEntry("cat /proc/mtd; df -P / /data /tmp", "Storage", "Layout Dual-Slot MTD A/B e espaço livre em /data"),
        CommandCatalogEntry("cat /proc/bus/pci/devices", "PCIe", "Dispositivos PCIe ativos (2x MT7915 14c3:7915)"),
        CommandCatalogEntry("cat /proc/interrupts | head -n 45", "Kernel", "Distribuição de interrupções IRQ entre os 4 núcleos CPU"),
        CommandCatalogEntry("iptables -L -n -v; iptables -t nat -L -n -v", "Firewall", "Lista regras de firewall e NAT ativas"),
        CommandCatalogEntry("tc -s qdisc show", "QoS", "Filas de tráfego e estatísticas tc/QoS"),
        CommandCatalogEntry("ethtool eth0; ethtool eth1", "Ethernet", "Velocidade, duplex e autonegociação de eth0/eth1"),
        CommandCatalogEntry("uname -a; uptime; free -m", "Sistema", "Kernel, uptime e uso de memória RAM"),
        CommandCatalogEntry("ps w", "Sistema", "Lista processos e daemons em execução"),

        // --- Comandos Perigosos ---
        CommandCatalogEntry("reboot", "PERIGO [REBOOT]", "Reinicia o roteador NX620v imediatamente", isDanger = true),
        CommandCatalogEntry("poweroff", "PERIGO [POWER]", "Desliga o roteador (exige religar na tomada!)", isDanger = true),
        CommandCatalogEntry("iwpriv rai0 set ATE=ATESTART", "PERIGO [ATE/RF]", "Entra em modo ATE de fábrica MT7915 (derruba AP!)", isDanger = true),
    )

    val TR181_CATALOG: List<CommandCatalogEntry> = listOf(
        CommandCatalogEntry("DEV2_DEV_INFO", "Sistema", "Modelo, firmware, hardware, uptime"),
        CommandCatalogEntry("DEV2_ADT_WIFI_COMMON", "Wi-Fi", "OID unificado de escrita Wi-Fi (SSID, senha, canal, BW, TxPower)"),
        CommandCatalogEntry("DEV2_WIFI_RADIO", "Wi-Fi", "Rádios 2.4G (ra0) e 5G (rai0): canal, BW, TxPower, país, DFS, ATF"),
        CommandCatalogEntry("DEV2_WIFI_SSID", "Wi-Fi", "SSIDs configurados (principal, convidado, backhaul)"),
        CommandCatalogEntry("DEV2_WIFI_AP", "Wi-Fi", "Configurações de Access Point (isolamento, WPS, max STA)"),
        CommandCatalogEntry("DEV2_WIFI_AP_SECURITY", "Wi-Fi", "Segurança WPA2/WPA3 e criptografia"),
        CommandCatalogEntry("DEV2_WIFI_ASSOC_DEV", "Wi-Fi", "Clientes Wi-Fi associados (MAC, RSSI, PHY rate)"),
        CommandCatalogEntry("DEV2_WIFI_BANDSTEERING", "Wi-Fi", "Smart Connect / Band Steering"),
        CommandCatalogEntry("DEV2_LTE_WAN_CFG", "Celular", "Antena (Interna/Externa), Dados, Roaming, IMS, NAT, Bridge, modo rede"),
        CommandCatalogEntry("DEV2_LTE_SERVING_CELL_INFO", "Celular", "Célula servidora reportada à Web UI"),
        CommandCatalogEntry("DEV2_LTE_LINK_CFG", "Celular", "Estado do link LTE/5G"),
        CommandCatalogEntry("DEV2_LTE_PROF_STAT", "Celular", "Perfil APN ativo e estatísticas ISP"),
        CommandCatalogEntry("DEV2_LTE_4G_CELL_LOCK", "Celular", "Cell Lock 4G da Web UI (exige PCI)"),
        CommandCatalogEntry("DEV2_LTE_5G_CELL_LOCK", "Celular", "Cell Lock 5G SA da Web UI"),
        CommandCatalogEntry("DEV2_LTE_BAND_LOCK", "Celular", "Seleção de bandas na Web UI"),
        CommandCatalogEntry("DEV2_LTE_PLMNLOCK", "Celular", "Configuração de PLMN Lock"),
        CommandCatalogEntry("DEV2_XTP_LTE_INTF_CFG", "Tráfego", "Contadores diários/totais de dados e velocidade"),
        CommandCatalogEntry("MOBILEDOG_CFG", "Watchdog", "Configuração do watchdog mobiledog"),
        CommandCatalogEntry("MOBILEDOG_STATUS", "Watchdog", "Status atual do mobiledog"),
        CommandCatalogEntry("DEV2_MANAGEMENT_SERVER", "Telemetria", "TR-069 CWMP (enableCWMP, URL, upgradesManaged)"),
        CommandCatalogEntry("FW_CHECK", "Auto-Update", "Checagem automática de firmware na nuvem TP-Link"),
        CommandCatalogEntry("FW_AUTO_UPGRADE", "Auto-Update", "Atualização automática agendada de firmware"),
        CommandCatalogEntry("FW_FORCE_UPGRADE", "Auto-Update", "Atualização forçada remota pela TP-Link"),
        CommandCatalogEntry("CLOUD_SERVICE", "Cloud", "Serviço TP-Link Cloud"),
        CommandCatalogEntry("DEV2_BULKDATA", "Telemetria", "Coleta e envio BulkData JSON/HTTP/MQTT"),
        CommandCatalogEntry("DEV2_MQTT_CLIENT", "TR-369", "Clientes MQTT do agente TR-369 (obuspa)"),
        CommandCatalogEntry("DEV2_SSH_CFG", "Acesso", "Dropbear SSH (enable, sessionLifeTime)"),
        CommandCatalogEntry("DEV2_TELNET_CFG", "Acesso", "Servidor Telnet local"),
        CommandCatalogEntry("DEV2_ETH_INTF", "Rede", "Interfaces Ethernet (eth0/eth1)"),
        CommandCatalogEntry("DEV2_IP_INTF", "Rede", "Interfaces IP (LAN/WAN)"),
        CommandCatalogEntry("DEV2_DHCPV4_SRV_POOL_CLIENT", "Rede", "Leases DHCP ativos na LAN"),
        CommandCatalogEntry("DEV2_NAT_PORTMAPPING", "Rede", "Regras de Port Forwarding"),
        CommandCatalogEntry("DEV2_DMZ_HOST_CFG", "Rede", "Configuração de DMZ"),
        CommandCatalogEntry("DEV2_PORT_MIRROR", "Debug", "Port Mirroring no switch"),
        CommandCatalogEntry("DEV2_WIREGUARD_SERVER", "VPN", "Servidor WireGuard embarcado"),
        CommandCatalogEntry("DEV2_OPENVPN", "VPN", "Servidor OpenVPN"),
        CommandCatalogEntry("DEV2_X_TP_EASYMESH", "Mesh", "TP-Link EasyMesh"),
        CommandCatalogEntry("DEV2_LED_SCHEDULE_CFG", "Hardware", "Agenda noturna de LEDs"),
        CommandCatalogEntry("DEV2_REBOOT_SCHEDULE_CFG", "Sistema", "Agenda automática de reboot"),
    )

    val LOG_FILTER_PRESETS: List<Pair<String, String>> = listOf(
        "Wi-Fi 6" to "mt7915|mt_wifi|MtCmdChannelSwitch|Power Drop",
        "DFS" to "dfs|cac|radar",
        "Modem" to "ccmni|ril|mipc|modem",
        "Térmica" to "thermal|fan|temp",
        "Ethernet" to "rtl8367|rtl822|eth|link",
        "Erros" to "hnat|warp|oom|error|warn",
    )
}
