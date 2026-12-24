"""
Serviço completo de controle e telemetria do modem Quectel RG500L-EU (MediaTek T750)
e do sistema Linux BBA 3.0 no TP-Link NX620v.
Usa `mobile_cli send_at_cmd` (evitando `mipc_wan_cli --at_cmd` que derruba 5G SA),
`ubus`, sysfs/procfs, `hwnat` e API TR-181.
"""

from __future__ import annotations

import logging
import re
import shlex
import threading
import time
from typing import Any, Dict, List, Optional, Sequence

from .rf_calc import (
    DEFAULT_EPBSEH_GSM,
    DEFAULT_EPBSEH_LTE,
    DEFAULT_EPBSEH_NR,
    DEFAULT_EPBSEH_UMTS,
    decode_epbseh_response,
    earfcn_to_info,
    encode_epbseh_words,
    format_plmn,
    nrarfcn_to_bands,
    parse_cell_id_to_enb,
    plmn_to_operator,
)
from .ssh_session import PersistentSSHBridge
from .tplink_api import TPLinkGDPRClient

logger = logging.getLogger(__name__)

RAT_CODES: Dict[str, int] = {
    "2g": 0,
    "3g": 1,
    "4g": 3,
    "4g3g": 5,
    "5g": 15,
    "5g4g": 19,
    "4g5g": 19,
    "auto": 22,
}

# Códigos 3GPP AcT / RAT ativo reportados em +ECELL e no 1º campo de +ERAT
ACTIVE_RAT_NAMES: Dict[int, str] = {
    0: "2G (GSM)",
    1: "2G (GSM Compact)",
    2: "3G (WCDMA)",
    3: "2G (EDGE)",
    4: "3G (HSDPA)",
    5: "3G (HSUPA)",
    6: "3G (HSPA+)",
    7: "4G (LTE)",
    8: "5G (NR)",
    9: "4G (LTE-M)",
    10: "5G (NR-5GC)",
    11: "5G (NR)",
    12: "5G (NG-RAN)",
    13: "5G NSA (EN-DC)",
    14: "4G (LTE-A)",
    255: "Sem serviço",
}

# Códigos de preferência de RAT usados no 3º campo de +ERAT? e em AT+ERAT=<c>
ERAT_PREF_NAMES: Dict[int, str] = {
    0: "2G Only (GSM)",
    1: "3G Only (WCDMA)",
    2: "3G+2G",
    3: "4G Only (LTE)",
    4: "4G+2G",
    5: "4G+3G",
    6: "4G+3G+2G",
    15: "5G Only (NR)",
    16: "5G+2G",
    17: "5G+3G",
    18: "5G+3G+2G",
    19: "5G+4G (NR+LTE)",
    20: "5G+4G+2G",
    21: "5G+4G+3G (Auto 21)",
    22: "5G+4G+3G (Auto)",
    255: "Sem serviço",
}

# Compatibilidade retroativa
RAT_NAMES: Dict[int, str] = {**ERAT_PREF_NAMES, **ACTIVE_RAT_NAMES}

E5GOPT_CODES: Dict[str, int] = {"off": 1, "sa": 3, "nsa": 5, "both": 7}
E5GOPT_NAMES: Dict[int, str] = {1: "Off (1)", 3: "SA Only (3)", 5: "NSA Only (5)", 7: "SA + NSA (7)"}

_SENTINEL_INTS = {255, 32767, -32768, 65535, -32767}


def _parse_int(tok: str) -> Optional[int]:
    s = (tok or "").strip()
    if s.lstrip("-").isdigit():
        return int(s)
    return None


def _is_valid_raw_metric(val: Optional[int]) -> bool:
    return val is not None and val not in _SENTINEL_INTS


def _parse_float_metric(raw: Any) -> Optional[float]:
    s = str(raw if raw is not None else "").strip()
    if not s or not s.lstrip("-").replace(".", "", 1).isdigit():
        return None
    v = float(s)
    if v in (255.0, 32767.0, -32768.0):
        return None
    return v


def parse_ecell(raw: str) -> List[Dict[str, Any]]:
    m = re.search(r"\+ECELL:\s*(.+)", raw)
    if not m:
        return []
    tokens = [t.strip() for t in m.group(1).split(",")]
    if not tokens or not tokens[0].isdigit():
        return []
    count = int(tokens[0])
    if count <= 0:
        return []
    fields = tokens[1:]
    # Valida que o payload possui blocos compatíveis com o stride de 15 colunas do T750
    max_chunks = len(fields) // 15
    if max_chunks <= 0:
        return []
    n_cells = min(count, max_chunks)
    out: List[Dict[str, Any]] = []
    first_rat: Optional[int] = None

    for i in range(n_cells):
        ch = fields[i * 15 : (i + 1) * 15]
        if len(ch) < 15:
            break
        rat = _parse_int(ch[0])
        if rat is None:
            rat = -1
        if i == 0:
            first_rat = rat
        cid = ch[1].strip('"')
        tac = ch[2].strip('"')
        mcc = ch[3].strip('"')
        mnc = ch[4].strip('"')
        pci = _parse_int(ch[5])
        if pci is not None and (pci < 0 or pci > 1007):
            pci = None
        arfcn = _parse_int(ch[14])
        if arfcn is not None and arfcn < 0:
            arfcn = None

        cid_valid = cid not in ("", "00FFFFFFF", "FFFFFFF", "FFFFFFFFF", "0")
        tac_valid = tac not in ("", "FFFF", "FFFFFF", "FFFFFFF", "0")
        # Evita promover vizinhas NR intra-freq que carregam CID como servidoras:
        # i == 0 é sempre servidora; i > 0 só é servidora se for outra tecnologia ativa (ex.: SCG em EN-DC) com CID e TAC válidos.
        is_serving = (i == 0) or (
            first_rat is not None and rat != first_rat and cid_valid and tac_valid
        )

        rsrp: Optional[float] = None
        rsrq: Optional[float] = None
        sinr: Optional[float] = None
        band = "-"
        freq_mhz: Optional[float] = None

        # Decide se o layout de RF da célula é LTE ou NR (cobre RAT 7, RAT 11, RAT 8/10/12 e RAT 13 EN-DC)
        is_endc_nr = rat == 13 and arfcn is not None and arfcn >= 100000 and earfcn_to_info(arfcn) is None
        is_lte_layout = rat in (7, 9, 14) or (rat == 13 and not is_endc_nr)
        is_nr_layout = rat in (8, 10, 11, 12) or is_endc_nr

        if is_lte_layout:
            v8 = _parse_int(ch[8])
            v6 = _parse_int(ch[6])
            v9 = _parse_int(ch[9])
            v11 = _parse_int(ch[11])
            # Portadoras CA secundárias inativas reportam (0, 0, 0): 0 dBm não é RSRP válido em LTE!
            all_zero = (v8 in (0, None)) and (v9 in (0, None)) and (v11 in (0, None))
            if not all_zero:
                if _is_valid_raw_metric(v8) and v8 != 0:
                    cand_rsrp = round(v8 / 4.0, 1)
                    if -145.0 <= cand_rsrp < 0.0:
                        rsrp = cand_rsrp
                elif _is_valid_raw_metric(v6) and v6 != 0:
                    cand_rsrp = float(-140 + v6)
                    if -145.0 <= cand_rsrp < 0.0:
                        rsrp = cand_rsrp
                if _is_valid_raw_metric(v9) and not (v9 == 0 and rsrp is None):
                    cand_rsrq = round(v9 / 4.0, 1)
                    if -40.0 <= cand_rsrq <= 0.0:
                        rsrq = cand_rsrq
                # SINR == 0.0 dB é leitura real de borda de célula quando RSRP é válido!
                if _is_valid_raw_metric(v11) and (v11 != 0 or rsrp is not None):
                    cand_sinr = float(v11)
                    if -30.0 <= cand_sinr <= 60.0:
                        sinr = cand_sinr
            if arfcn is not None:
                info = earfcn_to_info(arfcn)
                if info:
                    band = f"B{info[0].band}"
                    freq_mhz = info[1]
        elif is_nr_layout:
            v6 = _parse_int(ch[6])
            v7 = _parse_int(ch[7])
            v11 = _parse_int(ch[11])
            # Em NR, raw == 0 significa ausência de medição (não -156 dBm / -43 dB / -23 dB)
            if _is_valid_raw_metric(v6) and v6 > 0:
                cand_rsrp = float(-156 + v6)
                if -156.0 <= cand_rsrp <= -25.0:
                    rsrp = cand_rsrp
            if _is_valid_raw_metric(v7) and v7 > 0:
                cand_rsrq = round(-43.0 + v7 * 0.5, 1)
                if -43.0 <= cand_rsrq <= 20.0:
                    rsrq = cand_rsrq
            if _is_valid_raw_metric(v11) and (v11 > 0 or rsrp is not None):
                cand_sinr = round(-23.0 + v11 * 0.5, 1)
                if -23.0 <= cand_sinr <= 45.0:
                    sinr = cand_sinr
            if arfcn is not None:
                freq_mhz, bands = nrarfcn_to_bands(arfcn)
                band = "/".join(b.split()[0] for b in bands) if bands else "NR"
        elif rat in (0, 1, 2, 3, 4, 5, 6):
            # 2G GSM / 3G WCDMA: extrai RSCP/RSSI apenas quando estiver em faixa física negativa plausível
            v6 = _parse_int(ch[6])
            v8 = _parse_int(ch[8])
            if _is_valid_raw_metric(v8) and v8 < 0:
                cand = round(v8 / 4.0, 1)
                if -130.0 <= cand <= -25.0:
                    rsrp = cand
            elif _is_valid_raw_metric(v6) and v6 > 0:
                cand = float(-116 + v6 if rat in (2, 4, 5, 6) else -111 + v6)
                if -125.0 <= cand <= -25.0:
                    rsrp = cand
            band = "3G" if rat in (2, 4, 5, 6) else "2G"

        enb_id, sector_id = parse_cell_id_to_enb(cid, rat)
        plmn = format_plmn(mcc, mnc)
        out.append(
            {
                "is_serving": is_serving,
                "rat": rat,
                "rat_name": ACTIVE_RAT_NAMES.get(rat, f"RAT({rat})"),
                "cell_id": "" if not cid_valid else cid,
                "enb_id": enb_id,
                "sector_id": sector_id,
                "tac": "" if not tac_valid else tac,
                "mcc": mcc if mcc.isdigit() else "",
                "mnc": mnc if mnc.isdigit() else "",
                "plmn": plmn,
                "operator": plmn_to_operator(mcc, mnc),
                "pci": pci,
                "arfcn": arfcn,
                "band": band,
                "freq_mhz": freq_mhz,
                "rsrp": rsrp,
                "rsrq": rsrq,
                "sinr": sinr,
            }
        )
    return out


def _map_tr181_network_type(wc: Dict[str, Any]) -> tuple[int, str, bool]:
    nt = str(wc.get("networkType", "")).strip().upper()
    has_ss = str(wc.get("SSRSRP") or "0").strip() not in ("0", "", "-", "None")
    if nt in ("7", "8", "NR", "5G", "5G_SA", "NR5G") or has_ss:
        if nt in ("7", "NSA", "EN-DC", "ENDC"):
            return 13, "5G NSA (EN-DC)", True
        return 11, "5G (NR)", True
    if nt in ("1", "2", "GSM", "2G", "GPRS", "EDGE"):
        return 0, "2G (GSM)", False
    if nt in ("3", "4", "WCDMA", "UMTS", "3G", "HSPA", "HSPA+"):
        return 2, "3G (WCDMA)", False
    return 7, "4G (LTE)", False


def _build_cell_from_tr181(wc: Dict[str, Any]) -> Dict[str, Any]:
    rat_code, rat_name, is_nr = _map_tr181_network_type(wc)
    rsrp_raw = wc.get("SSRSRP") if is_nr else wc.get("RSRP")
    rsrq_raw = wc.get("SSRSRQ") if is_nr else wc.get("RSRQ")
    sinr_raw = wc.get("SSSINR") if is_nr else wc.get("SNR")
    rsrp_v = _parse_float_metric(rsrp_raw)
    if rsrp_v is not None and rsrp_v >= 0.0:
        rsrp_v = None
    rsrq_v = _parse_float_metric(rsrq_raw)
    if rsrq_v == 0.0 and rsrp_v is None:
        rsrq_v = None
    sinr_v = _parse_float_metric(sinr_raw)
    if sinr_v == 0.0 and rsrp_v is None:
        sinr_v = None

    arfcn_v = _parse_int(str(wc.get("ARFCN", "")))
    pci_v = _parse_int(str(wc.get("PCI", "")))
    if pci_v is not None and pci_v < 0:
        pci_v = None
    m_plmn = re.search(r"PLMN:(\d{5,6})", str(wc.get("ENCGI", "")))
    plmn_s = m_plmn.group(1) if m_plmn else ""
    mcc_s, mnc_s = (plmn_s[:3], plmn_s[3:]) if len(plmn_s) >= 5 else ("", "")
    band_raw = str(wc.get("band") or "").strip()
    band_s = f"n{band_raw}" if is_nr and band_raw else (f"B{band_raw}" if band_raw else "-")

    cid_s = str(wc.get("cid") or "").strip()
    enb_id: Optional[int] = None
    sector_id: Optional[int] = None
    node_b = str(wc.get("nodeBId") or "").strip()
    if node_b.isdigit():
        enb_id = int(node_b)
    if cid_s:
        e2, s2 = parse_cell_id_to_enb(cid_s, rat_code)
        if enb_id is None:
            enb_id = e2
        sector_id = s2

    return {
        "is_serving": True,
        "rat": rat_code,
        "rat_name": rat_name,
        "cell_id": cid_s,
        "enb_id": enb_id,
        "sector_id": sector_id,
        "tac": str(wc.get("TAC") or ""),
        "mcc": mcc_s,
        "mnc": mnc_s,
        "plmn": plmn_s,
        "operator": plmn_to_operator(mcc_s, mnc_s),
        "pci": pci_v,
        "arfcn": arfcn_v,
        "band": band_s,
        "freq_mhz": _parse_float_metric(wc.get("downFreq")),
        "rsrp": rsrp_v,
        "rsrq": rsrq_v,
        "sinr": sinr_v,
        "signal_source": "tr181",
    }


class ModemService:
    def __init__(self, ssh: PersistentSSHBridge, api: TPLinkGDPRClient):
        self.ssh = ssh
        self.api = api
        self._lock = threading.RLock()
        self._last_web_ts = 0.0
        self._last_at_ts = 0.0
        self._last_extra_ts = 0.0
        self._at_updated_at = 0.0
        self._cached_web: Dict[str, Any] = {}
        self._cached_at: Dict[str, Any] = {
            "rat_active": None,
            "rat_pref": None,
            "e5g_opt": None,
            "reg_4g": None,
            "reg_5g": None,
            "cereg_raw": "",
            "c5greg_raw": "",
            "csq_raw": "",
            "cops_raw": "",
            "lock": {"enabled": False, "raw": ""},
            "bands": {},
            "cells": [],
        }
        self._cached_extra_rf: Dict[str, Any] = {}
        self._prev_cpu: Optional[tuple[int, int]] = None
        self._prev_net: Optional[tuple[float, int, int]] = None

    # --- Telemetria unificada segura (passiva /proc+/sys + AT espaçado de baixa contenção) ---

    def collect_telemetry(
        self,
        include_web: bool = False,
        include_extra_rf: bool = False,
        include_at: bool = True,
    ) -> Dict[str, Any]:
        with self._lock:
            ts = time.time()
            # Leitura passiva 100% Linux/sysfs (ZERO acesso ao barramento MIPC/atcid do modem!)
            shell_parts = [
                'echo "__B_WANIF__"; awk \'$2=="00000000" {print $1; exit}\' /proc/net/route 2>/dev/null || true',
                'echo "__B_IP__"; for c in /sys/class/net/ccmni*; do [ -d "$c" ] || continue; n=$(basename "$c"); out=$(/sbin/ifconfig "$n" 2>/dev/null | grep -E "inet |inet6 "); [ -n "$out" ] && echo "IF=$n" && echo "$out"; done',
                'echo "__B_MDOG__"; p=$(pidof mobiledog 2>/dev/null | awk \'{print $1}\'); if [ -n "$p" ]; then st=$(awk \'{print $3}\' /proc/$p/stat 2>/dev/null || echo "?"); echo "$p:$st"; fi',
                'echo "__B_THERM__"; for z in /sys/class/thermal/thermal_zone*; do [ -d "$z" ] && echo "$(basename $z):$(cat $z/type 2>/dev/null):$(cat $z/temp 2>/dev/null)"; done',
                'echo "__B_SYS__"; head -n 1 /proc/stat; grep -E "^(MemTotal|MemFree|MemAvailable|Buffers|Cached):" /proc/meminfo; grep -E "ccmni[0-9]+:" /proc/net/dev 2>/dev/null || true; echo "CPU_KHZ:$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null)"; echo "CPU_GOV:$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null)"; echo "CT_CNT:$(cat /proc/sys/net/netfilter/nf_conntrack_count 2>/dev/null)"; echo "CT_MAX:$(cat /proc/sys/net/netfilter/nf_conntrack_max 2>/dev/null)"',
                'echo "__B_PORTS__"; for p in eth0 eth1 ra0 rai0 ccmni2 ccmni3; do echo "$p:$(cat /sys/class/net/$p/operstate 2>/dev/null):$(cat /sys/class/net/$p/carrier 2>/dev/null)"; done',
                'echo "__B_FAN__"; grep "^FAN" /proc/tp_led 2>/dev/null || true',
                'echo "__B_FANRPM__"; cat /proc/fan-speed/*/speed 2>/dev/null || true',
                'echo "__B_THROT__"; for c in /sys/class/thermal/cooling_device*; do [ -d "$c" ] && echo "$(basename $c):$(cat $c/type 2>/dev/null):$(cat $c/cur_state 2>/dev/null):$(cat $c/max_state 2>/dev/null)"; done; echo "CPU_MAX_HW:$(cat /sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq 2>/dev/null)"; echo "CPU_MAX_CUR:$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq 2>/dev/null)"',
                'echo "__B_WSTAT0__"; /usr/sbin/iwpriv ra0 stat 2>/dev/null | grep -E "CurrentTemperature|Channel Utilization|PER=" || true',
                'echo "__B_WSTAT1__"; /usr/sbin/iwpriv rai0 stat 2>/dev/null | grep -E "CurrentTemperature|Channel Utilization|PER=" || true',
            ]
            # Consultas AT leves via mobile_cli send_at_cmd (NUNCA usar mipc_wan_cli --at_cmd!)
            if include_at:
                shell_parts.extend(
                    [
                        'echo "__B_ERAT__"; /usr/sbin/mobile_cli send_at_cmd "AT+ERAT?"',
                        'echo "__B_LCK__"; /usr/sbin/mobile_cli send_at_cmd "AT+EMMCHLCK?"',
                        'echo "__B_CEREG__"; /usr/sbin/mobile_cli send_at_cmd "AT+CEREG?"',
                        'echo "__B_C5G__"; /usr/sbin/mobile_cli send_at_cmd "AT+C5GREG?"',
                        'echo "__B_ECELL__"; /usr/sbin/mobile_cli send_at_cmd "AT+ECELL"',
                        'echo "__B_EPBSEH__"; /usr/sbin/mobile_cli send_at_cmd "AT+EPBSEH?"',
                    ]
                )
            if include_extra_rf:
                shell_parts.extend(
                    [
                        'echo "__B_5GOPT__"; /usr/sbin/mobile_cli send_at_cmd "AT+E5GOPT?"',
                        'echo "__B_CSQ__"; /usr/sbin/mobile_cli send_at_cmd "AT+CSQ"',
                        'echo "__B_COPS__"; /usr/sbin/mobile_cli send_at_cmd "AT+COPS?"',
                        'echo "__B_LRSRP__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="lte_rsrp"\'',
                        'echo "__B_LSINR__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="lte_sinr"\'',
                        'echo "__B_NRSRP__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="nr5g_ssb_rsrp"\'',
                        'echo "__B_NSINR__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="nr5g_ssb_sinr"\'',
                        'echo "__B_LAMBR__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="lte_ambr"\'',
                        'echo "__B_NAMBR__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="nr5g_ambr"\'',
                        'echo "__B_LTPUT__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="lte_throughput_info"\'',
                        'echo "__B_NTPUT__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="nr5g_throughput_info"\'',
                        'echo "__B_ERRC__"; /usr/sbin/mobile_cli send_at_cmd \'AT+QNWCFG="errc_nr_meas"\'',
                        'echo "__B_CA__"; /usr/sbin/mobile_cli get_modem_ca_band_info 2>/dev/null || true',
                        'echo "__B_MIMO4__"; /usr/sbin/mobile_cli send_at_cmd \'AT+EGMC=0,"rx_mimo_set"\'',
                        'echo "__B_MIMO5__"; /usr/sbin/mobile_cli send_at_cmd \'AT+ESBP=8,"SBP_NR_SA_RX_DOWNGRADE"\'',
                        'echo "__B_EFD__"; /usr/sbin/mobile_cli send_at_cmd "AT+EFD?"',
                        'echo "__B_EPRATL__"; /usr/sbin/mobile_cli send_at_cmd "AT+EPRATL?"',
                        'echo "__B_CSCON__"; /usr/sbin/mobile_cli send_at_cmd "AT+CSCON?"',
                    ]
                )
            shell_parts.append('echo "__B_END__"')
            # Telemetria é 100% somente leitura: retry=True é seguro
            raw = self.ssh.run_shell("\n".join(shell_parts), timeout=25.0, retry=True)

            def sec(name: str, clean_at: bool = True) -> str:
                m = re.search(rf"__B_{name}__\s*(.*?)(?=__B_[A-Z0-9_]+__|$)", raw, re.S)
                val = m.group(1) if m else ""
                return self.ssh.clean_at(val) if clean_at else val.strip()

            wan_route_if = sec("WANIF", clean_at=False).splitlines()[0].strip() if sec("WANIF", clean_at=False) else ""
            ip_raw = sec("IP", clean_at=False)
            mdog_raw = sec("MDOG", clean_at=False)
            therm_raw = sec("THERM", clean_at=False)

            if include_at:
                self._last_at_ts = ts
                at_got_any = False
                erat_raw = sec("ERAT")
                m_rat = re.search(r"\+ERAT:\s*(\d+)(?:,\s*(\d+))?(?:,\s*(\d+))?", erat_raw)
                if m_rat:
                    at_got_any = True
                    self._cached_at["rat_active"] = int(m_rat.group(1))
                    if m_rat.group(3) is not None:
                        self._cached_at["rat_pref"] = int(m_rat.group(3))

                cereg_raw = sec("CEREG")
                c5g_raw = sec("C5G")
                lck_raw = sec("LCK")
                ecell_raw = sec("ECELL")
                epbseh_raw = sec("EPBSEH")

                if cereg_raw:
                    self._cached_at["cereg_raw"] = cereg_raw
                if c5g_raw:
                    self._cached_at["c5greg_raw"] = c5g_raw
                m_r4 = re.search(r"\+CEREG:\s*(?:\d+,)?(\d+)", cereg_raw)
                if m_r4:
                    at_got_any = True
                    self._cached_at["reg_4g"] = int(m_r4.group(1))
                m_r5 = re.search(r"\+C5GREG:\s*(?:\d+,)?(\d+)", c5g_raw)
                if m_r5:
                    at_got_any = True
                    self._cached_at["reg_5g"] = int(m_r5.group(1))

                if lck_raw:
                    at_got_any = True
                    lock_state: Dict[str, Any] = {"enabled": False, "raw": lck_raw.splitlines()[0]}
                    m_lck = re.search(r"\+EMMCHLCK:\s*1,(\d+),(\d+),(\d+),(\d*)(?:,(\d+))?", lck_raw)
                    if m_lck:
                        lock_state = {
                            "enabled": True,
                            "rat": int(m_lck.group(1)),
                            "gsm1900": int(m_lck.group(2)),
                            "earfcn": int(m_lck.group(3)),
                            "pci": int(m_lck.group(4)) if m_lck.group(4).isdigit() else None,
                            "mode": int(m_lck.group(5)) if (m_lck.group(5) or "").isdigit() else 3,
                            "raw": m_lck.group(0),
                        }
                    self._cached_at["lock"] = lock_state
                parsed_cells = parse_ecell(ecell_raw)
                if parsed_cells or "+ECELL:" in ecell_raw:
                    at_got_any = True
                    self._cached_at["cells"] = parsed_cells
                parsed_bands = decode_epbseh_response(epbseh_raw)
                if parsed_bands:
                    at_got_any = True
                    self._cached_at["bands"] = parsed_bands
                if at_got_any:
                    self._at_updated_at = ts

            if include_extra_rf:
                self._last_extra_ts = ts
                e5g_raw = sec("5GOPT")
                m_5g = re.search(r"\+E5GOPT:\s*(\d+)", e5g_raw)
                if m_5g:
                    self._cached_at["e5g_opt"] = int(m_5g.group(1))
                self._cached_at["csq_raw"] = sec("CSQ")
                self._cached_at["cops_raw"] = sec("COPS")
                self._cached_extra_rf = {
                    "lte_rsrp_chains": sec("LRSRP"),
                    "lte_sinr_chains": sec("LSINR"),
                    "nr_ssb_rsrp_chains": sec("NRSRP"),
                    "nr_ssb_sinr_chains": sec("NSINR"),
                    "lte_ambr": sec("LAMBR"),
                    "nr_ambr": sec("NAMBR"),
                    "lte_throughput": sec("LTPUT"),
                    "nr_throughput": sec("NTPUT"),
                    "errc_nr_meas": sec("ERRC"),
                    "ca_band_info": sec("CA", clean_at=False),
                    "lte_mimo": sec("MIMO4"),
                    "nr_mimo_downgrade": sec("MIMO5"),
                    "fast_dormancy": sec("EFD"),
                    "epratl": sec("EPRATL"),
                    "rrc_state": sec("CSCON"),
                }

            rat_active = self._cached_at["rat_active"]
            rat_pref = self._cached_at["rat_pref"]
            e5g_opt = self._cached_at["e5g_opt"]
            reg_4g = self._cached_at["reg_4g"]
            reg_5g = self._cached_at["reg_5g"]
            cereg_raw = self._cached_at["cereg_raw"]
            c5g_raw = self._cached_at["c5greg_raw"]
            csq_raw = self._cached_at["csq_raw"]
            cops_raw = self._cached_at["cops_raw"]
            lock_state = dict(self._cached_at["lock"])
            bands = dict(self._cached_at["bands"])
            cells = [dict(c) for c in self._cached_at["cells"]]

            # Parse IPv4/IPv6 priorizando a interface da rota padrão (ccmni*) para evitar pegar IP de interface IMS
            if_ips: Dict[str, Dict[str, str]] = {}
            cur_if = ""
            for ln in ip_raw.splitlines():
                if ln.startswith("IF="):
                    cur_if = ln.split("=", 1)[1].strip()
                    if_ips.setdefault(cur_if, {"ipv4": "", "ipv6": ""})
                elif cur_if:
                    m_v4 = re.search(r"inet addr:([0-9.]+)", ln)
                    if m_v4 and not if_ips[cur_if]["ipv4"]:
                        if_ips[cur_if]["ipv4"] = m_v4.group(1)
                    m_v6 = re.search(r"inet6 addr:\s*([0-9a-fA-F:]+)/", ln)
                    if m_v6:
                        addr6 = m_v6.group(1)
                        if not if_ips[cur_if]["ipv6"] or (
                            if_ips[cur_if]["ipv6"].lower().startswith("fe80") and not addr6.lower().startswith("fe80")
                        ):
                            if_ips[cur_if]["ipv6"] = addr6

            wan_iface = ""
            if wan_route_if and wan_route_if in if_ips:
                wan_iface = wan_route_if
            elif wan_route_if.startswith("ccmni"):
                wan_iface = wan_route_if
            else:
                wan_iface = next((k for k, v in if_ips.items() if v["ipv4"]), "")
                if not wan_iface:
                    wan_iface = next(iter(if_ips.keys()), "ccmni2")

            ipv4 = (if_ips.get(wan_iface) or {}).get("ipv4", "")
            ipv6 = (if_ips.get(wan_iface) or {}).get("ipv6", "")
            if not ipv4:
                ipv4 = next((v["ipv4"] for v in if_ips.values() if v["ipv4"]), "")
            if not ipv6:
                ipv6 = next((v["ipv6"] for v in if_ips.values() if v["ipv6"]), "")

            # Parse mobiledog state (distingue running, paused [SIGSTOP] e stopped)
            mdog_pid = ""
            mdog_state = "stopped"
            if mdog_raw:
                p_parts = mdog_raw.splitlines()[0].split(":", 1)
                if p_parts[0].strip().isdigit():
                    mdog_pid = p_parts[0].strip()
                    st_ch = (p_parts[1].strip() if len(p_parts) > 1 else "").upper()
                    mdog_state = "paused" if st_ch.startswith("T") else "running"

            # Parse sensores térmicos sem colisão de nomes duplicados
            thermals: Dict[str, Optional[float]] = {}
            for ln in therm_raw.splitlines():
                parts = ln.split(":")
                if len(parts) >= 3:
                    zname = parts[0].strip()
                    ztype = parts[1].strip() or zname
                    tval = parts[2].strip()
                    if tval.lstrip("-").isdigit():
                        c_val = round(int(tval) / 1000.0, 1)
                        key = ztype if ztype not in thermals else f"{ztype}_{zname}"
                        thermals[key] = None if c_val < -50 else c_val

            # Parse CPU %, RAM % e Mbps WAN somando todas interfaces ccmni*
            sys_raw = sec("SYS", clean_at=False)
            cpu_pct: Optional[float] = None
            cpu_mhz: Optional[int] = None
            cpu_gov: str = ""
            ct_count: Optional[int] = None
            ct_max: Optional[int] = None
            mem_total_kb = mem_avail_kb = mem_free_kb = mem_buf_kb = mem_cache_kb = 0
            rx_bytes = tx_bytes = 0
            for ln in sys_raw.splitlines():
                if ln.startswith("cpu "):
                    nums = [int(x) for x in ln.split()[1:] if x.isdigit()]
                    # Linux /proc/stat inclui guest/guest_nice dentro de user/nice; somar apenas os 8 primeiros campos evita double-count
                    base_nums = nums[:8]
                    if len(base_nums) >= 4:
                        total = sum(base_nums)
                        idle = base_nums[3] + (base_nums[4] if len(base_nums) > 4 else 0)
                        if self._prev_cpu is not None:
                            dt = total - self._prev_cpu[0]
                            di = idle - self._prev_cpu[1]
                            if dt > 0:
                                cpu_pct = round(max(0.0, min(100.0, 100.0 * (dt - di) / dt)), 1)
                        self._prev_cpu = (total, idle)
                elif ln.startswith("CPU_KHZ:"):
                    v = ln.split(":", 1)[1].strip()
                    if v.isdigit():
                        cpu_mhz = round(int(v) / 1000)
                elif ln.startswith("CPU_GOV:"):
                    cpu_gov = ln.split(":", 1)[1].strip()
                elif ln.startswith("CT_CNT:"):
                    v = ln.split(":", 1)[1].strip()
                    if v.isdigit():
                        ct_count = int(v)
                elif ln.startswith("CT_MAX:"):
                    v = ln.split(":", 1)[1].strip()
                    if v.isdigit():
                        ct_max = int(v)
                elif ln.startswith("MemTotal:"):
                    toks = ln.split()
                    if len(toks) >= 2 and toks[1].isdigit():
                        mem_total_kb = int(toks[1])
                elif ln.startswith("MemAvailable:"):
                    toks = ln.split()
                    if len(toks) >= 2 and toks[1].isdigit():
                        mem_avail_kb = int(toks[1])
                elif ln.startswith("MemFree:"):
                    toks = ln.split()
                    if len(toks) >= 2 and toks[1].isdigit():
                        mem_free_kb = int(toks[1])
                elif ln.startswith("Buffers:"):
                    toks = ln.split()
                    if len(toks) >= 2 and toks[1].isdigit():
                        mem_buf_kb = int(toks[1])
                elif ln.startswith("Cached:"):
                    toks = ln.split()
                    if len(toks) >= 2 and toks[1].isdigit():
                        mem_cache_kb = int(toks[1])
                elif re.search(r"ccmni\d+:", ln):
                    after = ln.split(":", 1)[1].split()
                    if len(after) >= 9 and after[0].isdigit() and after[8].isdigit():
                        rx_bytes += int(after[0])
                        tx_bytes += int(after[8])

            avail = mem_avail_kb if mem_avail_kb > 0 else (mem_free_kb + mem_buf_kb + mem_cache_kb)
            mem_used_kb = max(0, mem_total_kb - avail)
            mem_pct = round(100.0 * mem_used_kb / mem_total_kb, 1) if mem_total_kb > 0 else None

            dl_mbps = ul_mbps = 0.0
            if self._prev_net is not None and (rx_bytes or tx_bytes):
                dt = ts - self._prev_net[0]
                if rx_bytes < self._prev_net[1] or tx_bytes < self._prev_net[2]:
                    # Contador zerou após queda/reconexão da interface: reinicia baseline sem pico espúrio
                    self._prev_net = (ts, rx_bytes, tx_bytes)
                elif dt > 0.2:
                    drx = max(0, rx_bytes - self._prev_net[1])
                    dtx = max(0, tx_bytes - self._prev_net[2])
                    dl_mbps = round((drx * 8.0) / (dt * 1_000_000.0), 2)
                    ul_mbps = round((dtx * 8.0) / (dt * 1_000_000.0), 2)
            if rx_bytes or tx_bytes:
                self._prev_net = (ts, rx_bytes, tx_bytes)
            else:
                self._prev_net = None

            # Parse portas físicas
            ports_raw = sec("PORTS", clean_at=False)
            ports: Dict[str, Dict[str, Any]] = {}
            for ln in ports_raw.splitlines():
                p = ln.split(":")
                if len(p) >= 3:
                    ports[p[0].strip()] = {"state": p[1].strip(), "up": p[2].strip() == "1" or p[1].strip() == "up"}

            # Parse resumo Wi-Fi
            def _wquick(raw_w: str) -> Dict[str, Any]:
                d: Dict[str, Any] = {"temp_c": None, "util_pct": None, "tx_per": None, "rx_per": None}
                for ln in raw_w.splitlines():
                    if "CurrentTemperature" in ln:
                        m = re.search(r"=\s*(-?\d+)", ln)
                        if m:
                            d["temp_c"] = int(m.group(1))
                    elif "Channel Utilization" in ln:
                        m = re.search(r"=\s*(\d+)", ln)
                        if m:
                            d["util_pct"] = int(m.group(1))
                    elif "Tx fail" in ln:
                        m = re.search(r"PER=([0-9.]+)%", ln)
                        if m:
                            d["tx_per"] = float(m.group(1))
                    elif "Rx with CRC" in ln:
                        m = re.search(r"PER=([0-9.]+)%", ln)
                        if m:
                            d["rx_per"] = float(m.group(1))
                return d

            w2 = _wquick(sec("WSTAT0", clean_at=False))
            w5 = _wquick(sec("WSTAT1", clean_at=False))
            if w2["temp_c"] is not None:
                thermals["wifi_2g"] = float(w2["temp_c"])
            if w5["temp_c"] is not None:
                thermals["wifi_5g"] = float(w5["temp_c"])

            fan_tpled_raw = sec("FAN", clean_at=False)
            fan_rpm_raw = sec("FANRPM", clean_at=False)

            # Parse indicadores nativos de thermal throttling
            cdev_meta = {
                "thermal-cpufreq-0": ("CPU Freq", "soc_max >= 95°C"),
                "thermal-devfreq-0": ("DRAM / Bus", "soc_max >= 95°C"),
                "tx-pwr-pa1": ("TX Power PA 4G", "ltepa_ntc >= 97°C"),
                "tx-pwr-pa2": ("TX Power PA 5G", "nrpa_ntc >= 97°C"),
                "mutt-pa1": ("Modem MUTT 5G", "md_5g >= 110°C"),
                "mutt-pa2": ("Modem MUTT 4G", "md_4g >= 117°C"),
                "mutt-pa1-no-ims": ("PA1 Corte Dados", "emergencia"),
                "mutt-pa2-no-ims": ("PA2 Corte Dados", "emergencia"),
                "scg-off-pa2": ("5G SCG Off", "EN-DC termico"),
            }
            throt_raw = sec("THROT", clean_at=False)
            cdevs: List[Dict[str, Any]] = []
            cpu_hw_max_khz: Optional[int] = None
            cpu_cur_max_khz: Optional[int] = None
            for ln in throt_raw.splitlines():
                ln = ln.strip()
                if ln.startswith("CPU_MAX_HW:"):
                    v = ln.split(":", 1)[1].strip()
                    if v.isdigit():
                        cpu_hw_max_khz = int(v)
                elif ln.startswith("CPU_MAX_CUR:"):
                    v = ln.split(":", 1)[1].strip()
                    if v.isdigit():
                        cpu_cur_max_khz = int(v)
                elif ln.startswith("cooling_device"):
                    parts = ln.split(":")
                    if len(parts) >= 4:
                        cid, ctype = parts[0].strip(), parts[1].strip()
                        cur_tok = parts[2].strip()
                        max_tok = parts[3].strip()
                        cur_s: Optional[int] = int(cur_tok) if cur_tok.isdigit() else None
                        max_s: Optional[int] = int(max_tok) if max_tok.isdigit() else None
                        lbl, trip = cdev_meta.get(ctype, (ctype, ""))
                        pct = (
                            round(100.0 * cur_s / max_s, 1)
                            if (cur_s is not None and max_s is not None and max_s > 0)
                            else None
                        )
                        cdevs.append(
                            {
                                "id": cid,
                                "type": ctype,
                                "label": lbl,
                                "trip": trip,
                                "cur_state": cur_s,
                                "max_state": max_s,
                                "pct": pct,
                                "active": bool(cur_s is not None and cur_s > 0),
                            }
                        )
            cpu_hw_max_mhz = round(cpu_hw_max_khz / 1000) if cpu_hw_max_khz else None
            cpu_scaling_max_mhz = round(cpu_cur_max_khz / 1000) if cpu_cur_max_khz else None
            cpu_capped = bool(cpu_hw_max_khz and cpu_cur_max_khz and cpu_cur_max_khz < cpu_hw_max_khz)
            active_devs = [f"{d['label']} ({d['cur_state']}/{d['max_state']})" for d in cdevs if d["active"]]
            if cpu_capped and not any(d["type"] == "thermal-cpufreq-0" and d["active"] for d in cdevs):
                active_devs.append(f"CPU Cap ({cpu_scaling_max_mhz}/{cpu_hw_max_mhz} MHz)")

            trm_warnings: List[str] = []
            for sensor_key, label_txt, limit_c in (
                ("soc_dram_ntc", "soc_dram", 75.0),
                ("ltepa_ntc", "ltepa", 77.0),
                ("nrpa_ntc", "nrpa", 77.0),
                ("soc_max", "soc_max", 85.0),
            ):
                s_val = thermals.get(sensor_key)
                if s_val is not None and s_val >= limit_c:
                    trm_warnings.append(f"{label_txt} {s_val}°C >= {int(limit_c)}°C")

            if not cdevs and not active_devs and not trm_warnings:
                throt_state = "unknown"
            elif active_devs:
                throt_state = "throttling"
            elif trm_warnings:
                throt_state = "warning"
            else:
                throt_state = "normal"

            throttling = {
                "state": throt_state,
                "active": bool(active_devs),
                "active_count": sum(1 for d in cdevs if d["active"]),
                "total_devices": len(cdevs),
                "active_labels": active_devs,
                "trm_warnings": trm_warnings,
                "cpu_hw_max_mhz": cpu_hw_max_mhz,
                "cpu_scaling_max_mhz": cpu_scaling_max_mhz,
                "cpu_capped": cpu_capped,
                "devices": cdevs,
            }

            extra_rf = dict(self._cached_extra_rf)

            # Snapshot da API web (preserva último snapshot válido em caso de blip HTTP)
            if include_web or (ts - self._last_web_ts > 8.0):
                try:
                    snap = self.api.get_snapshot()
                    snap["error"] = None
                    self._cached_web = snap
                    self._last_web_ts = ts
                except Exception as exc:
                    if self._cached_web:
                        self._cached_web = {**self._cached_web, "error": str(exc)}
                    else:
                        self._cached_web = {"error": str(exc)}

            # Fallback passivo de IPv4/IPv6 e célula servidora via TR-181
            web_link = self._cached_web.get("link") or {}
            if not ipv4 and web_link.get("ipv4"):
                ipv4 = str(web_link.get("ipv4"))
            if not ipv6 and web_link.get("ipv6"):
                ipv6 = str(web_link.get("ipv6"))

            web_cells = self._cached_web.get("serving_cells")
            if not cells and isinstance(web_cells, list):
                for wc in web_cells:
                    cells.append(_build_cell_from_tr181(wc))
                if cells and rat_active is None:
                    rat_active = cells[0]["rat"]

            serving = next((c for c in cells if c["is_serving"]), cells[0] if cells else None)

            # Se AT+ECELL trouxe uma servidora sem métricas de sinal (ex.: RAT 13 transitório),
            # tenta completar RSRP/RSRQ/SINR/banda a partir do snapshot TR-181 (sem mascarar vizinha!)
            if (
                serving is not None
                and serving.get("rsrp") is None
                and serving.get("rsrq") is None
                and serving.get("sinr") is None
                and isinstance(web_cells, list)
                and web_cells
            ):
                tr_cells = [_build_cell_from_tr181(wc) for wc in web_cells]
                matched = next(
                    (
                        tc
                        for tc in tr_cells
                        if (serving.get("pci") is not None and tc.get("pci") == serving.get("pci"))
                        or (serving.get("arfcn") is not None and tc.get("arfcn") == serving.get("arfcn"))
                    ),
                    tr_cells[0],
                )
                if matched.get("rsrp") is not None or matched.get("sinr") is not None:
                    serving["rsrp"] = matched.get("rsrp")
                    serving["rsrq"] = matched.get("rsrq")
                    serving["sinr"] = matched.get("sinr")
                    if serving.get("band") in ("-", "", None) and matched.get("band") not in ("-", "", None):
                        serving["band"] = matched["band"]
                    if serving.get("freq_mhz") is None and matched.get("freq_mhz") is not None:
                        serving["freq_mhz"] = matched["freq_mhz"]
                    serving["signal_source"] = "tr181_fallback"

            at_stale = bool(self._at_updated_at > 0 and (ts - self._at_updated_at) > 45.0)

            return {
                "ts": ts,
                "connected_ssh": self.ssh.connected,
                "at_updated_at": self._at_updated_at or None,
                "at_stale": at_stale,
                "rat_active": rat_active,
                "rat_active_name": ACTIVE_RAT_NAMES.get(rat_active, f"RAT({rat_active})") if rat_active is not None else "?",
                "rat_pref": rat_pref,
                "rat_pref_name": ERAT_PREF_NAMES.get(rat_pref, str(rat_pref)) if rat_pref is not None else "?",
                "e5g_opt": e5g_opt,
                "e5g_opt_name": E5GOPT_NAMES.get(e5g_opt, str(e5g_opt)) if e5g_opt is not None else "?",
                "reg_4g": reg_4g,
                "reg_5g": reg_5g,
                "cereg_raw": cereg_raw,
                "c5greg_raw": c5g_raw,
                "csq_raw": csq_raw,
                "cops_raw": cops_raw,
                "lock": lock_state,
                "bands": bands,
                "serving": serving,
                "cells": cells,
                "wan_iface": wan_iface,
                "ipv4": ipv4,
                "ipv6": ipv6,
                "mobiledog_running": mdog_state == "running",
                "mobiledog_state": mdog_state,
                "mobiledog_pid": mdog_pid,
                "thermals": thermals,
                "throttling": throttling,
                "system": {
                    "cpu_pct": cpu_pct,
                    "cpu_mhz": cpu_mhz,
                    "cpu_gov": cpu_gov,
                    "conntrack_count": ct_count,
                    "conntrack_max": ct_max,
                    "mem_pct": mem_pct,
                    "mem_used_mb": round(mem_used_kb / 1024.0, 1),
                    "mem_total_mb": round(mem_total_kb / 1024.0, 1),
                    "dl_mbps": dl_mbps,
                    "ul_mbps": ul_mbps,
                    "rx_bytes": rx_bytes,
                    "tx_bytes": tx_bytes,
                    "ports": ports,
                },
                "wifi_live": {"ra0": w2, "rai0": w5},
                "_fan_tpled_raw": fan_tpled_raw,
                "_fan_rpm_raw": fan_rpm_raw,
                "extra_rf": extra_rf,
                "web": dict(self._cached_web),
            }

    # --- Controles de Rádio e Locks ---

    def lock_earfcn(
        self,
        earfcn: int,
        pci: Optional[int] = None,
        rat: int = 7,
        mode: int = 3,
        rat_mode: Optional[str] = "4g",
        cycle: bool = True,
    ) -> Dict[str, Any]:
        if int(rat) not in (0, 2, 7):
            raise ValueError(f"RAT inválido para AT+EMMCHLCK: {rat} (use 0=2G, 2=3G ou 7=4G).")
        if int(mode) not in (0, 3):
            raise ValueError(f"Modo inválido para AT+EMMCHLCK: {mode} (use 0 ou 3).")
        if int(earfcn) < 0 or int(earfcn) > 262143:
            raise ValueError(f"EARFCN/ARFCN fora de faixa: {earfcn}.")
        if pci is not None and not (0 <= int(pci) <= 1007):
            raise ValueError(f"PCI/PSC inválido: {pci}.")
        if rat_mode is not None and rat_mode != "":
            if rat_mode.lower() not in RAT_CODES:
                raise ValueError(f"rat_mode inválido: {rat_mode}. Opções: {', '.join(sorted(RAT_CODES))}.")

        cmd = (
            f"AT+EMMCHLCK=1,{int(rat)},0,{int(earfcn)},,{int(mode)}"
            if pci is None
            else f"AT+EMMCHLCK=1,{int(rat)},0,{int(earfcn)},{int(pci)},{int(mode)}"
        )
        cmds: List[str] = []
        sleeps: Dict[int, float] = {}
        if rat_mode:
            cmds.append(f"AT+ERAT={RAT_CODES[rat_mode.lower()]}")
            sleeps[len(cmds) - 1] = 0.4
        cmd_idx = len(cmds)
        cmds.append(cmd)
        if cycle:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[len(cmds) - 2] = 1.5
        cmds.append("AT+EMMCHLCK?")
        outs = self.ssh.at_batch(cmds, sleep_after=sleeps)
        return {"cmd": cmd, "resp": outs[cmd_idx] if cmd_idx < len(outs) else "", "verify": outs[-1] if outs else ""}

    def lock_bands(
        self,
        lte: Optional[List[int]] = None,
        nr: Optional[List[int]] = None,
        umts: Optional[List[int]] = None,
        cycle: bool = True,
    ) -> Dict[str, Any]:
        cur = decode_epbseh_response(self.ssh.at("AT+EPBSEH?", retry=True))
        if not cur and (lte is None or nr is None or umts is None):
            raise RuntimeError("Falha ao ler bandas atuais via AT+EPBSEH?; abortando para não sobrescrever NVRAM.")
        g_hex = cur.get("gsm_hex") or DEFAULT_EPBSEH_GSM
        u_hex = encode_epbseh_words(umts, 1) if umts is not None else cur["umts_hex"]
        l_hex = encode_epbseh_words(lte, 2) if lte is not None else cur["lte_hex"]
        n_hex = encode_epbseh_words(nr, 3) if nr is not None else cur["nr_hex"]
        set_cmd = f'AT+EPBSEH="{g_hex}","{u_hex}","{l_hex}","{n_hex}"'
        cmds = [set_cmd]
        sleeps: Dict[int, float] = {}
        if cycle:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[1] = 1.5
        cmds.append("AT+EPBSEH?")
        outs = self.ssh.at_batch(cmds, sleep_after=sleeps)
        return {"cmd": set_cmd, "resp": outs[0], "bands": decode_epbseh_response(outs[-1])}

    def unlock_all(self, target_rat: Optional[str] = None, restore_bands: bool = True, cycle: bool = True) -> Dict[str, Any]:
        if target_rat and target_rat.lower() not in RAT_CODES:
            raise ValueError(f"RAT alvo inválido: {target_rat}")
        cmds = ["AT+EMMCHLCK=0", "AT+EPRATL=0", "AT+COPS=0"]
        if restore_bands:
            cmds.append(
                f'AT+EPBSEH="{DEFAULT_EPBSEH_GSM}","{DEFAULT_EPBSEH_UMTS}","{DEFAULT_EPBSEH_LTE}","{DEFAULT_EPBSEH_NR}"'
            )
        if target_rat:
            cmds.append(f"AT+ERAT={RAT_CODES[target_rat.lower()]}")
        sleeps: Dict[int, float] = {}
        if cycle:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[len(cmds) - 2] = 1.5
        outs = self.ssh.at_batch(cmds, sleep_after=sleeps)
        web_res: Dict[str, Any] = {}
        try:
            web_res["4g"] = self.api.set_4g_cell_lock(False)
            web_res["5g"] = self.api.set_5g_cell_lock(False)
        except Exception as exc:
            web_res["error"] = str(exc)
        return {"at_outputs": outs, "web": web_res}

    def set_rat(self, mode: str, persist_web: bool = False, cycle: bool = True) -> Dict[str, Any]:
        key = (mode or "").strip().lower()
        if key not in RAT_CODES:
            raise ValueError(f"Modo RAT inválido: {mode}. Opções: {', '.join(sorted(RAT_CODES))}.")
        code = RAT_CODES[key]
        cmds = [f"AT+ERAT={code}"]
        sleeps: Dict[int, float] = {}
        if cycle:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[1] = 1.5
        outs = self.ssh.at_batch(cmds, sleep_after=sleeps)
        web_out = None
        if persist_web:
            m = {
                "3g": "3G Only",
                "4g": "4G Only",
                "5g": "5G Only",
                "4g5g": "5G Preferred",
                "5g4g": "5G Preferred",
                "auto": "5G Preferred",
            }
            if key in m:
                web_out = self.api.set_network_mode(m[key])
        return {"at": outs, "web": web_out}

    def set_5g_opt(self, opt: str) -> str:
        key = (opt or "").strip().lower()
        if key not in E5GOPT_CODES:
            raise ValueError(f"Opção 5G inválida: {opt}. Use: off, sa, nsa ou both.")
        return self.ssh.at(f"AT+E5GOPT={E5GOPT_CODES[key]}")

    def set_epratl(self, enable: bool, rat: Optional[int] = None) -> str:
        if enable and rat is not None:
            if int(rat) not in (0, 1, 2, 3, 5, 7, 11, 15, 19, 22):
                raise ValueError(f"RAT inválido para AT+EPRATL: {rat}")
            return self.ssh.at(f"AT+EPRATL=1,{int(rat)}")
        return self.ssh.at("AT+EPRATL=0")

    def set_mimo(self, tech: str, mode: str) -> Dict[str, str]:
        t_clean = (tech or "").strip().lower()
        m_clean = (mode or "").strip().lower()
        if t_clean not in ("4g", "5g"):
            raise ValueError(f"Tecnologia MIMO inválida: {tech} (use '4g' ou '5g').")
        if m_clean not in ("4x4", "2x2"):
            raise ValueError(f"Modo MIMO inválido: {mode} (use '4x4' ou '2x2').")
        if t_clean == "4g":
            cmd = 'AT+EGMC=1,"rx_mimo_set",1,1,1,1,1,1' if m_clean == "4x4" else 'AT+EGMC=1,"rx_mimo_set",1,0,0,1,1,1'
            r = self.ssh.at_batch([cmd, 'AT+EGMC=0,"rx_mimo_set"'])
            return {"cmd": cmd, "resp": r[0], "verify": r[1]}
        val = 0 if m_clean == "4x4" else 3
        cmd = f'AT+ESBP=6,"SBP_NR_SA_RX_DOWNGRADE",{val}'
        r = self.ssh.at_batch([cmd, 'AT+ESBP=8,"SBP_NR_SA_RX_DOWNGRADE"'])
        return {"cmd": cmd, "resp": r[0], "verify": r[1]}

    def set_fast_dormancy(self, param: str) -> Dict[str, str]:
        clean = (param or "").strip()
        if not re.fullmatch(r"\d+(?:,\d+){0,2}", clean):
            raise ValueError(f"Parâmetro AT+EFD inválido: '{param}' (ex.: '2,1' ou '0,0').")
        r = self.ssh.at_batch([f"AT+EFD={clean}", "AT+EFD?"])
        return {"resp": r[0], "verify": r[1]}

    def set_esbp(self, action: str, name: str, value: Optional[str] = None) -> str:
        act = (action or "").strip().lower()
        if act not in ("get", "set"):
            raise ValueError("Ação ESBP inválida (use 'get' ou 'set').")
        safe_name = re.sub(r"[^A-Za-z0-9_]", "", name or "")
        if not safe_name:
            raise ValueError("Nome de flag SBP inválido.")
        if act == "get":
            return self.ssh.at(f'AT+ESBP=8,"{safe_name}"', retry=True)
        val_str = "" if value is None else str(value).strip()
        if not re.fullmatch(r"-?\d+", val_str):
            raise ValueError(f"Valor ESBP inválido (esperado inteiro): '{value}'.")
        return self.ssh.at(f'AT+ESBP=6,"{safe_name}",{val_str}')

    def set_plmn_selection(self, mode: str, plmn: str = "", rat: int = 7) -> str:
        m_clean = (mode or "").strip().lower()
        if m_clean == "auto":
            return self.ssh.at("AT+COPS=0")
        if m_clean != "manual":
            raise ValueError(f"Modo PLMN inválido: {mode} (use 'auto' ou 'manual').")
        safe_plmn = (plmn or "").strip()
        if not re.fullmatch(r"\d{5,6}", safe_plmn):
            raise ValueError(f"PLMN inválido: '{plmn}' (esperado 5 ou 6 dígitos, ex.: 72435).")
        if int(rat) not in (0, 2, 7, 11, 12, 13):
            raise ValueError(f"RAT inválido para AT+COPS: {rat}.")
        return self.ssh.at(f'AT+COPS=1,2,"{safe_plmn}",{int(rat)}')

    def scan_lte_bands(self, bands: Sequence[int], dwell: float = 4.5) -> Dict[int, List[Dict[str, Any]]]:
        clean_bands = [int(b) for b in bands if 1 <= int(b) <= 64]
        if not clean_bands:
            raise ValueError("Informe ao menos uma banda LTE válida (1..64) para varrer.")
        orig_epbseh = decode_epbseh_response(self.ssh.at("AT+EPBSEH?", retry=True))
        orig_lock = self.ssh.at("AT+EMMCHLCK?", retry=True)
        orig_rat = self.ssh.at("AT+ERAT?", retry=True)
        results: Dict[int, List[Dict[str, Any]]] = {}
        try:
            self.ssh.at_batch(["AT+EMMCHLCK=0", "AT+ERAT=3"])
            g = orig_epbseh.get("gsm_hex") or DEFAULT_EPBSEH_GSM
            u = orig_epbseh.get("umts_hex") or DEFAULT_EPBSEH_UMTS
            n = orig_epbseh.get("nr_hex") or DEFAULT_EPBSEH_NR
            for b in clean_bands:
                lh = encode_epbseh_words([b], 2)
                outs = self.ssh.at_batch(
                    [f'AT+EPBSEH="{g}","{u}","{lh}","{n}"', "AT+CFUN=4", "AT+CFUN=1", "AT+ECELL"],
                    sleep_after={1: 0.8, 2: dwell},
                    timeout=dwell + 15.0,
                )
                results[b] = parse_ecell(outs[3])
        finally:
            try:
                g = orig_epbseh.get("gsm_hex") or DEFAULT_EPBSEH_GSM
                u = orig_epbseh.get("umts_hex") or DEFAULT_EPBSEH_UMTS
                l_hex = orig_epbseh.get("lte_hex") or DEFAULT_EPBSEH_LTE
                n = orig_epbseh.get("nr_hex") or DEFAULT_EPBSEH_NR
                restore = [f'AT+EPBSEH="{g}","{u}","{l_hex}","{n}"']
                m_rat = re.search(r"\+ERAT:\s*\d+,\d+,(\d+)", orig_rat)
                if m_rat:
                    restore.append(f"AT+ERAT={m_rat.group(1)}")
                else:
                    restore.append("AT+ERAT=22")
                m_lck = re.search(r"\+EMMCHLCK:\s*(1,[^\r\n]+)", orig_lock)
                if m_lck:
                    restore.append(f"AT+EMMCHLCK={m_lck.group(1).strip()}")
                restore.extend(["AT+CFUN=4", "AT+CFUN=1"])
                self.ssh.at_batch(restore, sleep_after={len(restore) - 2: 1.0})
            except Exception as exc:
                logger.error("Falha ao restaurar configuração de bandas após scan_lte_bands: %s", exc)
        return results

    def scan_operators(self) -> str:
        return self.ssh.at("AT+COPS=?", timeout=60.0)

    # --- Hardware: LEDs, mobiledog, hwnat, Wi-Fi, GNSS, SIM, SMS, USSD, Voz ---

    def get_leds(self) -> List[Dict[str, Any]]:
        raw = self.ssh.run_shell(
            'for l in /sys/class/leds/*; do [ -d "$l" ] && printf "%s\\t%s\\t%s\\t%s\\n" "$(basename $l)" "$(cat $l/brightness 2>/dev/null)" "$(cat $l/max_brightness 2>/dev/null)" "$(cat $l/trigger 2>/dev/null | tr "\\n" " ")"; done',
            retry=True,
        )
        out = []
        for ln in raw.splitlines():
            parts = ln.split("\t")
            if len(parts) >= 4:
                trig_raw = parts[3].strip()
                m_cur = re.search(r"\[([^\]]+)\]", trig_raw)
                out.append(
                    {
                        "name": parts[0].strip(),
                        "brightness": int(parts[1]) if parts[1].strip().isdigit() else 0,
                        "max_brightness": int(parts[2]) if parts[2].strip().isdigit() else 255,
                        "trigger": m_cur.group(1) if m_cur else "none",
                        "triggers": [t.strip("[]") for t in trig_raw.split() if t.strip()],
                    }
                )
        return out

    def set_led(self, name: str, brightness: Optional[int] = None, trigger: Optional[str] = None) -> Dict[str, Any]:
        if not re.fullmatch(r"[a-zA-Z0-9:_-]+", name or ""):
            raise ValueError("Nome de LED inválido")
        if trigger is None and brightness is None:
            raise ValueError("Informe brightness e/ou trigger.")
        cmds = []
        if trigger is not None:
            if not re.fullmatch(r"[a-zA-Z0-9_-]+", trigger):
                raise ValueError("Trigger inválido")
            cmds.append(f"echo {trigger} > /sys/class/leds/{name}/trigger")
        if brightness is not None:
            b = max(0, min(255, int(brightness)))
            cmds.append(
                f'maxb=$(cat /sys/class/leds/{name}/max_brightness 2>/dev/null || echo 255); '
                f'val={b}; [ "$val" -gt "$maxb" ] 2>/dev/null && val="$maxb"; '
                f'echo "$val" > /sys/class/leds/{name}/brightness'
            )
        shell_cmd = "(" + " && ".join(cmds) + ") 2>&1 && echo __LED_OK__ || echo __LED_ERR__"
        out = self.ssh.run_shell(shell_cmd, timeout=8.0)
        ok = "__LED_OK__" in out
        clean_out = out.replace("__LED_OK__", "").replace("__LED_ERR__", "").strip()
        return {"ok": ok, "output": clean_out or ("OK" if ok else "Falha ao gravar LED")}

    def control_mobiledog(self, action: str) -> Dict[str, Any]:
        act = (action or "").strip().lower()
        if act == "pause":
            out = self.ssh.run_shell("killall -STOP mobiledog 2>&1 || true; pidof mobiledog || true")
            return {"action": "pause", "output": out.strip()}
        if act == "resume":
            out = self.ssh.run_shell("killall -CONT mobiledog 2>&1 || true; pidof mobiledog || true")
            return {"action": "resume", "output": out.strip()}
        if act == "stop":
            # Retoma antes de enviar SIGTERM para que processo em SIGSTOP realmente encerre
            out = self.ssh.run_shell("killall -CONT mobiledog 2>/dev/null || true; killall mobiledog 2>&1 || true; sleep 0.2; pidof mobiledog || true")
            return {"action": "stop", "output": out.strip()}
        if act == "start":
            # Se já existe mas está pausado (SIGSTOP), retoma; senão inicia novo processo
            out = self.ssh.run_shell(
                "if pidof mobiledog >/dev/null; then killall -CONT mobiledog 2>/dev/null || true; "
                "else /usr/sbin/mobiledog >/dev/null 2>&1 & fi; sleep 0.3; pidof mobiledog || true"
            )
            return {"action": "start", "output": out.strip()}
        if act == "status":
            return {"action": "status", "pid": self.ssh.run_shell("pidof mobiledog || true", retry=True).strip()}
        raise ValueError(f"Ação mobiledog inválida: {action}")

    def get_hwnat(self, view: str = "binded") -> str:
        flags = {"binded": "-g", "unbinded": "-f", "invalid": "-e"}
        if view not in flags:
            raise ValueError(f"Visão HWNAT inválida: {view} (use binded, unbinded ou invalid).")
        flag = flags[view]
        return self.ssh.run_shell(
            f'export PATH=/sbin:/usr/sbin:/bin:/usr/bin; H=$(command -v hwnat || echo /usr/bin/hwnat); "$H" {flag} 2>&1 | head -n 120',
            retry=True,
        )

    def get_network_interfaces(self) -> str:
        return self.ssh.run_shell("/sbin/ifconfig -a 2>&1", retry=True)

    def get_sim_info(self) -> Dict[str, Any]:
        outs = self.ssh.at_batch(["AT+CPIN?", "AT+ICCID", "AT+CIMI", "AT+CGSN", "AT+ESIMS?", "AT+ESIMINFO"], retry=True)
        mc = self.ssh.run_shell(
            "/usr/sbin/mobile_cli sim get_sim_stat 2>&1; "
            "/usr/sbin/mobile_cli sim get_imsi 2>&1; "
            "/usr/sbin/mobile_cli sim get_pin_times 2>&1",
            retry=True,
        )
        return {
            "cpin": outs[0],
            "iccid": outs[1],
            "imsi": outs[2],
            "imei": outs[3],
            "esims": outs[4],
            "esiminfo": outs[5],
            "mobile_cli": mc.strip(),
        }

    def read_sim_ef(self, file_id_hex: str, length: int = 0) -> str:
        clean_hex = (file_id_hex or "").strip().upper().removeprefix("0X")
        if not re.fullmatch(r"[0-9A-F]{4}", clean_hex):
            raise ValueError(f"EF ID inválido: '{file_id_hex}' (esperado 4 dígitos hex, ex.: 6F7B).")
        fid = int(clean_hex, 16)
        safe_len = max(0, min(255, int(length)))
        # AT+CRSM (Restricted SIM Access) não exige abertura prévia de canal lógico como AT+CRLA
        return self.ssh.at(f"AT+CRSM=176,{fid},0,0,{safe_len}", retry=True)

    def sms_list(self, box: int = 0) -> str:
        box_i = int(box)
        if box_i not in (0, 1, 2):
            raise ValueError("Caixa SMS inválida (use 0=inbox, 1=outbox, 2=draft).")
        return self.ssh.run_shell(f"/usr/sbin/mobile_cli sms read_sms {box_i} 2>&1", retry=True)

    def sms_send(self, number: str, text: str) -> str:
        safe_num = re.sub(r"[^0-9+*#]", "", number or "")
        if not safe_num:
            raise ValueError("Número de destino SMS inválido ou vazio.")
        clean_txt = (text or "").replace("\r", " ").replace("\n", " ").strip()
        if not clean_txt:
            raise ValueError("Texto do SMS não pode ser vazio.")
        return self.ssh.run_shell(
            f"/usr/sbin/mobile_cli sms send_sms {shlex.quote(safe_num)} {shlex.quote(clean_txt)} 2>&1"
        )

    def send_ussd(self, code: str) -> str:
        safe = re.sub(r"[^0-9*#]", "", code or "")
        if not safe:
            raise ValueError("Código USSD inválido ou vazio.")
        return self.ssh.at(f'AT+CUSD=1,"{safe}",15', timeout=20.0)

    def voice_action(self, action: str, param: str = "") -> str:
        act = (action or "").strip().lower()
        if act == "status":
            return self.ssh.run_shell(
                "mipc_wan_cli --ims_get_config 2>&1; mipc_wan_cli --ims_get_status 2>&1; mipc_wan_cli --get_call_status 2>&1",
                retry=True,
            )
        if act == "ims_on":
            return self.ssh.run_shell("/usr/sbin/mobile_cli set_ims_switch 1 2>&1")
        if act == "ims_off":
            return self.ssh.run_shell("/usr/sbin/mobile_cli set_ims_switch 0 2>&1")
        if act == "dial":
            num = re.sub(r"[^0-9+*#]", "", param or "")
            if not num:
                raise ValueError("Número para discagem inválido ou vazio.")
            return self.ssh.run_shell(f"/usr/sbin/mobile_cli voice voice_call {shlex.quote(num)} 2>&1")
        if act == "hangup":
            return self.ssh.run_shell("/usr/sbin/mobile_cli voice end_call 2>&1; mipc_wan_cli --hangup_all 2>&1")
        if act == "dtmf":
            d = re.sub(r"[^0-9A-D*#]", "", (param or "")[:1].upper())
            if not d:
                raise ValueError("Tom DTMF inválido (use 0-9, A-D, * ou #).")
            return self.ssh.run_shell(
                f"/usr/sbin/mobile_cli voice start_dtmf {shlex.quote(d)} 2>&1; sleep 0.2; "
                "/usr/sbin/mobile_cli voice stop_dtmf 2>&1"
            )
        raise ValueError(f"Ação de voz desconhecida: {action}")

    def test_gnss(self) -> str:
        return self.ssh.run_shell(
            'cat /sys/class/thermal/thermal_zone21/type /sys/class/thermal/thermal_zone21/temp 2>/dev/null; '
            '/usr/sbin/mobile_cli send_at_cmd "AT+QGGNSSCN?" 2>&1',
            retry=True,
        )

    def send_at_via_atcid(self, at_cmd: str) -> str:
        """Envia comando AT via mobile_cli send_at_cmd (transporte seguro que não derruba 5G SA)."""
        clean = self.ssh._validate_at_cmd(at_cmd)
        return self.ssh.run_shell(f"/usr/sbin/mobile_cli send_at_cmd {shlex.quote(clean)} 2>&1")

    def get_apn_ia(self) -> str:
        return self.ssh.run_shell(
            "mipc_wan_cli --apn_ia_get 2>&1; mipc_wan_cli --apn_profile_get 2>&1; mipc_wan_cli --data_call_get 2>&1",
            retry=True,
        )

    def set_apn_ia(self, apn: str, pdp_type: int = 1, roaming_type: int = 1) -> str:
        safe_apn = re.sub(r"[^a-zA-Z0-9._-]", "", apn or "").strip()
        if not safe_apn:
            raise ValueError("APN inválida ou vazia.")
        pdp_i = int(pdp_type)
        roam_i = int(roaming_type)
        if pdp_i not in (1, 2, 3) or roam_i not in (1, 2, 3):
            raise ValueError("pdp_type e roaming_type devem ser 1 (IPv4), 2 (IPv6) ou 3 (IPv4v6).")
        pdp_str = {1: "IP", 2: "IPV6", 3: "IPV4V6"}[pdp_i]
        # Fallback usa mobile_cli send_at_cmd em vez de mipc_wan_cli --at_cmd (seguro para 5G SA)
        at_fb = f'AT+CGDCONT=1,"{pdp_str}","{safe_apn}"'
        return self.ssh.run_shell(
            f"mipc_wan_cli --apn_ia_set {shlex.quote(safe_apn)} {pdp_i} {roam_i} 2>&1 || "
            f"/usr/sbin/mobile_cli send_at_cmd {shlex.quote(at_fb)} 2>&1"
        )

    def fast_trigger_pdn(self, apn: str = "zap.vivo.com.br", ip_type: int = 1) -> str:
        safe_apn = re.sub(r"[^a-zA-Z0-9._-]", "", apn or "").strip()
        if not safe_apn:
            raise ValueError("APN inválida ou vazia.")
        ipt = int(ip_type)
        if ipt not in (1, 2, 3):
            raise ValueError("ip_type deve ser 1 (IPv4), 2 (IPv6) ou 3 (IPv4v6).")
        payload = f'{{"apn":"{safe_apn}","pincode":"","user":"","password":"","auth_type":0,"ip_type":{ipt}}}'
        return self.ssh.run_shell(f"/bin/ubus call modem_pdn start {shlex.quote(payload)} 2>&1")
