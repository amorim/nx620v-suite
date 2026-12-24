"""
Serviço completo de controle e telemetria do modem Quectel RG500L-EU (MediaTek T750)
e do sistema Linux BBA 3.0 no TP-Link NX620v.
Cobre 100% dos controles mapeados no catálogo (AT, mipc_wan_cli, mobile_cli, sysfs, hwnat, API TR-181).
"""

from __future__ import annotations

import re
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
    nrarfcn_to_bands,
    parse_cell_id_to_enb,
    plmn_to_operator,
)
from .ssh_session import PersistentSSHBridge
from .tplink_api import TPLinkGDPRClient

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

RAT_NAMES: Dict[int, str] = {
    0: "2G (GSM)",
    1: "3G (WCDMA)",
    2: "3G (WCDMA)",
    3: "4G (LTE)",
    5: "4G+3G",
    7: "4G (LTE)",
    11: "5G (NR)",
    15: "5G Only (NR)",
    19: "5G+4G (NR+LTE)",
    22: "5G+4G+3G (Auto)",
    255: "Sem serviço",
}

E5GOPT_CODES: Dict[str, int] = {"off": 1, "sa": 3, "nsa": 5, "both": 7}
E5GOPT_NAMES: Dict[int, str] = {1: "Off (1)", 3: "SA Only (3)", 5: "NSA Only (5)", 7: "SA + NSA (7)"}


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
    out: List[Dict[str, Any]] = []
    for i in range(count):
        ch = fields[i * 15 : (i + 1) * 15]
        if len(ch) < 15:
            break
        rat = int(ch[0]) if ch[0].lstrip("-").isdigit() else -1
        cid = ch[1].strip('"')
        tac = ch[2].strip('"')
        mcc = ch[3]
        mnc = ch[4]
        pci = int(ch[5]) if ch[5].lstrip("-").isdigit() else None
        arfcn = int(ch[14]) if ch[14].lstrip("-").isdigit() else None
        is_serving = (i == 0) or (cid not in ("", "00FFFFFFF", "FFFFFFF"))
        rsrp = rsrq = sinr = None
        band = "-"
        freq_mhz = None

        if rat == 7:
            if ch[8].lstrip("-").isdigit() and int(ch[8]) != 255:
                rsrp = round(int(ch[8]) / 4.0, 1)
            elif ch[6].lstrip("-").isdigit() and int(ch[6]) != 255:
                rsrp = float(-140 + int(ch[6]))
            if ch[9].lstrip("-").isdigit() and int(ch[9]) != 255:
                rsrq = round(int(ch[9]) / 4.0, 1)
            if ch[11].lstrip("-").isdigit() and int(ch[11]) != 255:
                sinr = float(int(ch[11]))
            if arfcn is not None:
                info = earfcn_to_info(arfcn)
                if info:
                    band = f"B{info[0].band}"
                    freq_mhz = info[1]
        elif rat == 11:
            if ch[6].lstrip("-").isdigit() and int(ch[6]) != 255:
                rsrp = float(-156 + int(ch[6]))
            if ch[7].lstrip("-").isdigit() and int(ch[7]) != 255:
                rsrq = round(-43.0 + int(ch[7]) * 0.5, 1)
            if ch[11].lstrip("-").isdigit() and int(ch[11]) != 255:
                sinr = round(-23.0 + int(ch[11]) * 0.5, 1)
            if arfcn is not None:
                freq_mhz, bands = nrarfcn_to_bands(arfcn)
                band = "/".join(b.split()[0] for b in bands) if bands else "NR"

        enb_id, sector_id = parse_cell_id_to_enb(cid, rat)
        plmn = f"{mcc}{mnc.zfill(2)}" if mcc and mnc else ""
        out.append(
            {
                "is_serving": is_serving,
                "rat": rat,
                "rat_name": RAT_NAMES.get(rat, f"RAT({rat})"),
                "cell_id": "" if cid in ("00FFFFFFF", "FFFFFFF") else cid,
                "enb_id": enb_id,
                "sector_id": sector_id,
                "tac": "" if tac in ("FFFF", "FFFFFFF") else tac,
                "mcc": mcc,
                "mnc": mnc,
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


class ModemService:
    def __init__(self, ssh: PersistentSSHBridge, api: TPLinkGDPRClient):
        self.ssh = ssh
        self.api = api
        self._last_web_ts = 0.0
        self._last_at_ts = 0.0
        self._last_extra_ts = 0.0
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
        ts = time.time()
        # Leitura passiva 100% Linux/sysfs (ZERO acesso ao barramento MIPC/atcid do modem!)
        shell_parts = [
            'echo "__B_IP__"; for c in ccmni0 ccmni1 ccmni2 ccmni3 ccmni4 ccmni5; do out=$(/sbin/ifconfig $c 2>/dev/null | grep -E "inet |inet6 "); [ -n "$out" ] && echo "IF=$c" && echo "$out"; done',
            'echo "__B_MDOG__"; pidof mobiledog 2>/dev/null || true',
            'echo "__B_THERM__"; for z in /sys/class/thermal/thermal_zone*; do echo "$(basename $z):$(cat $z/type 2>/dev/null):$(cat $z/temp 2>/dev/null)"; done',
            'echo "__B_SYS__"; head -n 1 /proc/stat; grep -E "^(MemTotal|MemFree|MemAvailable|Buffers|Cached):" /proc/meminfo; grep -E "ccmni[0-5]:" /proc/net/dev 2>/dev/null || true; echo "CPU_KHZ:$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null)"; echo "CPU_GOV:$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null)"; echo "CT_CNT:$(cat /proc/sys/net/netfilter/nf_conntrack_count 2>/dev/null)"; echo "CT_MAX:$(cat /proc/sys/net/netfilter/nf_conntrack_max 2>/dev/null)"',
            'echo "__B_PORTS__"; for p in eth0 eth1 ra0 rai0 ccmni2 ccmni3; do echo "$p:$(cat /sys/class/net/$p/operstate 2>/dev/null):$(cat /sys/class/net/$p/carrier 2>/dev/null)"; done',
            'echo "__B_FAN__"; grep "^FAN" /proc/tp_led 2>/dev/null || true',
            'echo "__B_FANRPM__"; cat /proc/fan-speed/*/speed 2>/dev/null || true',
            'echo "__B_THROT__"; for c in /sys/class/thermal/cooling_device*; do [ -d "$c" ] && echo "$(basename $c):$(cat $c/type 2>/dev/null):$(cat $c/cur_state 2>/dev/null):$(cat $c/max_state 2>/dev/null)"; done; echo "CPU_MAX_HW:$(cat /sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq 2>/dev/null)"; echo "CPU_MAX_CUR:$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq 2>/dev/null)"',
            'echo "__B_WSTAT0__"; /usr/sbin/iwpriv ra0 stat 2>/dev/null | grep -E "CurrentTemperature|Channel Utilization|PER=" || true',
            'echo "__B_WSTAT1__"; /usr/sbin/iwpriv rai0 stat 2>/dev/null | grep -E "CurrentTemperature|Channel Utilization|PER=" || true',
        ]
        # Consultas AT leves via mobile_cli send_at_cmd (NUNCA usar mipc_wan_cli --at_cmd: abre/fecha ttyCMIPC6 e derruba ccmni2/5G!)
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
        raw = self.ssh.run_shell("\n".join(shell_parts), timeout=25.0)

        def sec(name: str, clean_at: bool = True) -> str:
            m = re.search(rf"__B_{name}__\s*(.*?)(?=__B_[A-Z0-9_]+__|$)", raw, re.S)
            val = m.group(1) if m else ""
            return self.ssh.clean_at(val) if clean_at else val.strip()

        ip_raw = sec("IP", clean_at=False)
        mdog_raw = sec("MDOG", clean_at=False)
        therm_raw = sec("THERM", clean_at=False)

        if include_at:
            self._last_at_ts = ts
            erat_raw = sec("ERAT")
            m_rat = re.search(r"\+ERAT:\s*(\d+),(\d+),(\d+)", erat_raw)
            if m_rat:
                self._cached_at["rat_active"] = int(m_rat.group(1))
                self._cached_at["rat_pref"] = int(m_rat.group(3))

            cereg_raw = sec("CEREG")
            c5g_raw = sec("C5G")
            lck_raw = sec("LCK")
            ecell_raw = sec("ECELL")
            epbseh_raw = sec("EPBSEH")

            self._cached_at["cereg_raw"] = cereg_raw
            self._cached_at["c5greg_raw"] = c5g_raw
            m_r4 = re.search(r"\+CEREG:\s*\d+,(\d+)", cereg_raw)
            if m_r4:
                self._cached_at["reg_4g"] = int(m_r4.group(1))
            m_r5 = re.search(r"\+C5GREG:\s*\d+,(\d+)", c5g_raw)
            if m_r5:
                self._cached_at["reg_5g"] = int(m_r5.group(1))

            lock_state: Dict[str, Any] = {"enabled": False, "raw": lck_raw.splitlines()[0] if lck_raw else ""}
            m_lck = re.search(r"\+EMMCHLCK:\s*1,(\d+),(\d+),(\d+),(\d*),(\d+)", lck_raw)
            if m_lck:
                lock_state = {
                    "enabled": True,
                    "rat": int(m_lck.group(1)),
                    "gsm1900": int(m_lck.group(2)),
                    "earfcn": int(m_lck.group(3)),
                    "pci": int(m_lck.group(4)) if m_lck.group(4).isdigit() else None,
                    "mode": int(m_lck.group(5)),
                    "raw": m_lck.group(0),
                }
            self._cached_at["lock"] = lock_state
            parsed_cells = parse_ecell(ecell_raw)
            if parsed_cells or ecell_raw:
                self._cached_at["cells"] = parsed_cells
            parsed_bands = decode_epbseh_response(epbseh_raw)
            if parsed_bands:
                self._cached_at["bands"] = parsed_bands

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
        lock_state = self._cached_at["lock"]
        bands = self._cached_at["bands"]
        cells = list(self._cached_at["cells"])

        # Parse IPv4/IPv6 de qualquer interface ccmni ativa (ccmni0..ccmni5)
        m_v4 = re.search(r"inet addr:([0-9.]+)", ip_raw)
        ipv4 = m_v4.group(1) if m_v4 else ""
        ipv6s = re.findall(r"inet6 addr:\s*([0-9a-fA-F:]+)/", ip_raw)
        ipv6 = next((x for x in ipv6s if not x.lower().startswith("fe80")), ipv6s[0] if ipv6s else "")

        # Parse sensores térmicos
        thermals: Dict[str, Optional[float]] = {}
        for ln in therm_raw.splitlines():
            parts = ln.split(":")
            if len(parts) >= 3:
                ztype = parts[1].strip() or parts[0].strip()
                tval = parts[2].strip()
                if tval.lstrip("-").isdigit():
                    c_val = round(int(tval) / 1000.0, 1)
                    thermals[ztype] = None if c_val < -50 else c_val

        # Parse CPU %, RAM % e Mbps WAN somando interfaces ccmni0..5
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
                if len(nums) >= 4:
                    total = sum(nums)
                    idle = nums[3] + (nums[4] if len(nums) > 4 else 0)
                    if self._prev_cpu is not None:
                        dt = total - self._prev_cpu[0]
                        di = idle - self._prev_cpu[1]
                        if dt > 0:
                            cpu_pct = round(100.0 * (dt - di) / dt, 1)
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
                mem_total_kb = int(ln.split()[1])
            elif ln.startswith("MemAvailable:"):
                mem_avail_kb = int(ln.split()[1])
            elif ln.startswith("MemFree:"):
                mem_free_kb = int(ln.split()[1])
            elif ln.startswith("Buffers:"):
                mem_buf_kb = int(ln.split()[1])
            elif ln.startswith("Cached:"):
                mem_cache_kb = int(ln.split()[1])
            elif re.search(r"ccmni[0-5]:", ln):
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
            if dt > 0.2:
                drx = max(0, rx_bytes - self._prev_net[1])
                dtx = max(0, tx_bytes - self._prev_net[2])
                dl_mbps = round((drx * 8.0) / (dt * 1_000_000.0), 2)
                ul_mbps = round((dtx * 8.0) / (dt * 1_000_000.0), 2)
        if rx_bytes or tx_bytes:
            self._prev_net = (ts, rx_bytes, tx_bytes)

        # Parse portas físicas
        ports_raw = sec("PORTS", clean_at=False)
        ports: Dict[str, Dict[str, Any]] = {}
        for ln in ports_raw.splitlines():
            p = ln.split(":")
            if len(p) >= 3:
                ports[p[0].strip()] = {"state": p[1].strip(), "up": p[2].strip() == "1" or p[1].strip() == "up"}

        # Parse resumo Wi-Fi (temperaturas, channel utilization, PER)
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

        # Parse indicadores nativos de thermal throttling (/sys/class/thermal/cooling_device* + cpufreq ceiling)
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
                    cur_s = int(parts[2].strip()) if parts[2].strip().isdigit() else 0
                    max_s = int(parts[3].strip()) if parts[3].strip().isdigit() else 0
                    lbl, trip = cdev_meta.get(ctype, (ctype, ""))
                    pct = round(100.0 * cur_s / max_s, 1) if max_s > 0 else 0.0
                    cdevs.append(
                        {
                            "id": cid,
                            "type": ctype,
                            "label": lbl,
                            "trip": trip,
                            "cur_state": cur_s,
                            "max_state": max_s,
                            "pct": pct,
                            "active": cur_s > 0,
                        }
                    )
        cpu_hw_max_mhz = round(cpu_hw_max_khz / 1000) if cpu_hw_max_khz else None
        cpu_scaling_max_mhz = round(cpu_cur_max_khz / 1000) if cpu_cur_max_khz else None
        cpu_capped = bool(cpu_hw_max_khz and cpu_cur_max_khz and cpu_cur_max_khz < cpu_hw_max_khz)
        active_devs = [f"{d['label']} ({d['cur_state']}/{d['max_state']})" for d in cdevs if d["active"]]
        if cpu_capped and not any(d["type"] == "thermal-cpufreq-0" and d["active"] for d in cdevs):
            active_devs.append(f"CPU Cap ({cpu_scaling_max_mhz}/{cpu_hw_max_mhz} MHz)")
        # Limiares TRM nativos de /etc/thermal.conf (soc_dram >= 75C, ltepa/nrpa >= 77C, soc_max >= 85C)
        trm_warnings: List[str] = []
        if (thermals.get("soc_dram_ntc") or 0) >= 75.0:
            trm_warnings.append(f"soc_dram {thermals['soc_dram_ntc']}°C >= 75°C")
        if (thermals.get("ltepa_ntc") or 0) >= 77.0:
            trm_warnings.append(f"ltepa {thermals['ltepa_ntc']}°C >= 77°C")
        if (thermals.get("nrpa_ntc") or 0) >= 77.0:
            trm_warnings.append(f"nrpa {thermals['nrpa_ntc']}°C >= 77°C")
        if (thermals.get("soc_max") or 0) >= 85.0:
            trm_warnings.append(f"soc_max {thermals['soc_max']}°C >= 85°C")

        throt_state = "throttling" if active_devs else ("warning" if trm_warnings else "normal")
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

        # Snapshot da API web (atualiza a cada ~8s ou quando solicitado)
        if include_web or (ts - self._last_web_ts > 8.0):
            try:
                self._cached_web = self.api.get_snapshot()
                self._last_web_ts = ts
            except Exception as exc:
                self._cached_web = {"error": str(exc)}

        # Fallback passivo de IPv4/IPv6 e célula servidora via TR-181 (evita depender de AT no 1º tick!)
        web_link = self._cached_web.get("link") or {}
        if not ipv4 and web_link.get("ipv4"):
            ipv4 = str(web_link.get("ipv4"))
        if not ipv6 and web_link.get("ipv6"):
            ipv6 = str(web_link.get("ipv6"))

        if not cells and isinstance(self._cached_web.get("serving_cells"), list):
            for wc in self._cached_web["serving_cells"]:
                nt = str(wc.get("networkType", ""))
                is_nr = nt in ("7", "8") or str(wc.get("SSRSRP") or "0") != "0"
                rsrp_raw = wc.get("SSRSRP") if is_nr else wc.get("RSRP")
                rsrq_raw = wc.get("SSRSRQ") if is_nr else wc.get("RSRQ")
                sinr_raw = wc.get("SSSINR") if is_nr else wc.get("SNR")
                arfcn_v = int(wc["ARFCN"]) if str(wc.get("ARFCN", "")).isdigit() else None
                pci_v = int(wc["PCI"]) if str(wc.get("PCI", "")).isdigit() else None
                m_plmn = re.search(r"PLMN:(\d{5,6})", str(wc.get("ENCGI", "")))
                plmn_s = m_plmn.group(1) if m_plmn else ""
                mcc_s, mnc_s = (plmn_s[:3], plmn_s[3:]) if len(plmn_s) >= 5 else ("", "")
                band_s = f"n{wc.get('band')}" if is_nr and wc.get("band") else (f"B{wc.get('band')}" if wc.get("band") else "?")
                cells.append(
                    {
                        "is_serving": True,
                        "rat": 11 if is_nr else 7,
                        "rat_name": "5G NR" if is_nr else "4G LTE",
                        "cell_id": str(wc.get("cid") or ""),
                        "enb_id": str(wc.get("nodeBId") or ""),
                        "sector_id": "",
                        "tac": str(wc.get("TAC") or ""),
                        "mcc": mcc_s,
                        "mnc": mnc_s,
                        "plmn": plmn_s,
                        "operator": plmn_to_operator(mcc_s, mnc_s),
                        "pci": pci_v,
                        "arfcn": arfcn_v,
                        "band": band_s,
                        "freq_mhz": float(wc["downFreq"]) if str(wc.get("downFreq", "")).replace(".", "", 1).isdigit() else None,
                        "rsrp": float(rsrp_raw) if str(rsrp_raw or "").lstrip("-").replace(".", "", 1).isdigit() else None,
                        "rsrq": float(rsrq_raw) if str(rsrq_raw or "").lstrip("-").replace(".", "", 1).isdigit() else None,
                        "sinr": float(sinr_raw) if str(sinr_raw or "").lstrip("-").replace(".", "", 1).isdigit() else None,
                    }
                )
            if cells and rat_active is None:
                rat_active = cells[0]["rat"]

        serving = next((c for c in cells if c["is_serving"]), cells[0] if cells else None)

        return {
            "ts": ts,
            "connected_ssh": self.ssh.connected,
            "rat_active": rat_active,
            "rat_active_name": RAT_NAMES.get(rat_active, str(rat_active)) if rat_active is not None else "?",
            "rat_pref": rat_pref,
            "rat_pref_name": RAT_NAMES.get(rat_pref, str(rat_pref)) if rat_pref is not None else "?",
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
            "ipv4": ipv4,
            "ipv6": ipv6,
            "mobiledog_running": bool(mdog_raw.strip()),
            "mobiledog_pid": mdog_raw.strip(),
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
            "web": self._cached_web,
        }

    # --- Controles de Rádio e Locks ---

    def lock_earfcn(self, earfcn: int, pci: Optional[int] = None, rat: int = 7, mode: int = 3, rat_mode: Optional[str] = "4g", cycle: bool = True) -> Dict[str, Any]:
        cmd = f"AT+EMMCHLCK=1,{rat},0,{earfcn},,{mode}" if pci is None else f"AT+EMMCHLCK=1,{rat},0,{earfcn},{pci},{mode}"
        cmds: List[str] = []
        sleeps: Dict[int, float] = {}
        if rat_mode and rat_mode.lower() in RAT_CODES:
            cmds.append(f"AT+ERAT={RAT_CODES[rat_mode.lower()]}")
            sleeps[len(cmds) - 1] = 0.4
        cmds.append(cmd)
        if cycle:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[len(cmds) - 2] = 1.5
        cmds.append("AT+EMMCHLCK?")
        outs = self.ssh.at_batch(cmds, sleep_after=sleeps)
        return {"cmd": cmd, "resp": outs[1] if rat_mode else outs[0], "verify": outs[-1]}

    def lock_bands(self, lte: Optional[List[int]] = None, nr: Optional[List[int]] = None, umts: Optional[List[int]] = None, cycle: bool = True) -> Dict[str, Any]:
        cur = decode_epbseh_response(self.ssh.at("AT+EPBSEH?"))
        g_hex = cur.get("gsm_hex") or DEFAULT_EPBSEH_GSM
        u_hex = encode_epbseh_words(umts, 1) if umts is not None else (cur.get("umts_hex") or DEFAULT_EPBSEH_UMTS)
        l_hex = encode_epbseh_words(lte, 2) if lte is not None else (cur.get("lte_hex") or DEFAULT_EPBSEH_LTE)
        n_hex = encode_epbseh_words(nr, 3) if nr is not None else (cur.get("nr_hex") or DEFAULT_EPBSEH_NR)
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
        cmds = ["AT+EMMCHLCK=0", "AT+EPRATL=0", "AT+COPS=0"]
        if restore_bands:
            cmds.append(f'AT+EPBSEH="{DEFAULT_EPBSEH_GSM}","{DEFAULT_EPBSEH_UMTS}","{DEFAULT_EPBSEH_LTE}","{DEFAULT_EPBSEH_NR}"')
        if target_rat and target_rat.lower() in RAT_CODES:
            cmds.append(f"AT+ERAT={RAT_CODES[target_rat.lower()]}")
        sleeps: Dict[int, float] = {}
        if cycle:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[len(cmds) - 2] = 1.5
        outs = self.ssh.at_batch(cmds, sleep_after=sleeps)
        web_res = {}
        try:
            web_res["4g"] = self.api.set_4g_cell_lock(False)
            web_res["5g"] = self.api.set_5g_cell_lock(False)
        except Exception as exc:
            web_res["error"] = str(exc)
        return {"at_outputs": outs, "web": web_res}

    def set_rat(self, mode: str, persist_web: bool = False, cycle: bool = True) -> Dict[str, Any]:
        code = RAT_CODES[mode.lower()]
        cmds = [f"AT+ERAT={code}"]
        sleeps: Dict[int, float] = {}
        if cycle:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[1] = 1.5
        outs = self.ssh.at_batch(cmds, sleep_after=sleeps)
        web_out = None
        if persist_web:
            m = {"3g": "3G Only", "4g": "4G Only", "5g": "5G Only", "4g5g": "5G Preferred", "5g4g": "5G Preferred", "auto": "5G Preferred"}
            if mode.lower() in m:
                web_out = self.api.set_network_mode(m[mode.lower()])
        return {"at": outs, "web": web_out}

    def set_5g_opt(self, opt: str) -> str:
        return self.ssh.at(f"AT+E5GOPT={E5GOPT_CODES[opt.lower()]}")

    def set_epratl(self, enable: bool, rat: Optional[int] = None) -> str:
        return self.ssh.at(f"AT+EPRATL=1,{rat}" if enable and rat is not None else "AT+EPRATL=0")

    def set_mimo(self, tech: str, mode: str) -> Dict[str, str]:
        if tech == "4g":
            cmd = 'AT+EGMC=1,"rx_mimo_set",1,1,1,1,1,1' if mode == "4x4" else 'AT+EGMC=1,"rx_mimo_set",1,0,0,1,1,1'
            r = self.ssh.at_batch([cmd, 'AT+EGMC=0,"rx_mimo_set"'])
            return {"cmd": cmd, "resp": r[0], "verify": r[1]}
        val = 0 if mode == "4x4" else 3
        cmd = f'AT+ESBP=6,"SBP_NR_SA_RX_DOWNGRADE",{val}'
        r = self.ssh.at_batch([cmd, 'AT+ESBP=8,"SBP_NR_SA_RX_DOWNGRADE"'])
        return {"cmd": cmd, "resp": r[0], "verify": r[1]}

    def set_fast_dormancy(self, param: str) -> Dict[str, str]:
        r = self.ssh.at_batch([f"AT+EFD={param}", "AT+EFD?"])
        return {"resp": r[0], "verify": r[1]}

    def set_esbp(self, action: str, name: str, value: Optional[str] = None) -> str:
        safe_name = re.sub(r"[^A-Za-z0-9_]", "", name)
        if action == "get":
            return self.ssh.at(f'AT+ESBP=8,"{safe_name}"')
        return self.ssh.at(f'AT+ESBP=6,"{safe_name}",{value}')

    def set_plmn_selection(self, mode: str, plmn: str = "", rat: int = 7) -> str:
        if mode == "auto":
            return self.ssh.at("AT+COPS=0")
        safe_plmn = re.sub(r"[^0-9]", "", plmn)
        return self.ssh.at(f'AT+COPS=1,2,"{safe_plmn}",{rat}')

    def scan_lte_bands(self, bands: Sequence[int], dwell: float = 4.5) -> Dict[int, List[Dict[str, Any]]]:
        orig_epbseh = decode_epbseh_response(self.ssh.at("AT+EPBSEH?"))
        orig_lock = self.ssh.at("AT+EMMCHLCK?")
        orig_rat = self.ssh.at("AT+ERAT?")
        results: Dict[int, List[Dict[str, Any]]] = {}
        try:
            self.ssh.at_batch(["AT+EMMCHLCK=0", "AT+ERAT=3"])
            g = orig_epbseh.get("gsm_hex") or DEFAULT_EPBSEH_GSM
            u = orig_epbseh.get("umts_hex") or DEFAULT_EPBSEH_UMTS
            n = orig_epbseh.get("nr_hex") or DEFAULT_EPBSEH_NR
            for b in bands:
                lh = encode_epbseh_words([b], 2)
                outs = self.ssh.at_batch(
                    [f'AT+EPBSEH="{g}","{u}","{lh}","{n}"', "AT+CFUN=4", "AT+CFUN=1", "AT+ECELL"],
                    sleep_after={1: 0.8, 2: dwell},
                    timeout=dwell + 15.0,
                )
                results[b] = parse_ecell(outs[3])
        finally:
            g = orig_epbseh.get("gsm_hex") or DEFAULT_EPBSEH_GSM
            u = orig_epbseh.get("umts_hex") or DEFAULT_EPBSEH_UMTS
            l_hex = orig_epbseh.get("lte_hex") or DEFAULT_EPBSEH_LTE
            n = orig_epbseh.get("nr_hex") or DEFAULT_EPBSEH_NR
            restore = [f'AT+EPBSEH="{g}","{u}","{l_hex}","{n}"']
            m_rat = re.search(r"\+ERAT:\s*\d+,\d+,(\d+)", orig_rat)
            if m_rat:
                restore.append(f"AT+ERAT={m_rat.group(1)}")
            m_lck = re.search(r"\+EMMCHLCK:\s*(1,[^\r\n]+)", orig_lock)
            if m_lck:
                restore.append(f"AT+EMMCHLCK={m_lck.group(1).strip()}")
            restore.extend(["AT+CFUN=4", "AT+CFUN=1"])
            self.ssh.at_batch(restore, sleep_after={len(restore) - 2: 1.0})
        return results

    def scan_operators(self) -> str:
        return self.ssh.at("AT+COPS=?", timeout=60.0)

    # --- Hardware: LEDs, mobiledog, hwnat, Wi-Fi, GNSS, SIM, SMS, USSD, Voz ---

    def get_leds(self) -> List[Dict[str, Any]]:
        raw = self.ssh.run_shell(
            'for l in /sys/class/leds/*; do echo "$(basename $l)|$(cat $l/brightness 2>/dev/null)|$(cat $l/max_brightness 2>/dev/null)|$(cat $l/trigger 2>/dev/null | tr "\\n" " ")"; done'
        )
        out = []
        for ln in raw.splitlines():
            parts = ln.split("|")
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
        if not re.fullmatch(r"[a-zA-Z0-9:_-]+", name):
            raise ValueError("Nome de LED inválido")
        cmds = []
        if trigger is not None:
            if not re.fullmatch(r"[a-zA-Z0-9_-]+", trigger):
                raise ValueError("Trigger inválido")
            cmds.append(f"echo {trigger} > /sys/class/leds/{name}/trigger")
        if brightness is not None:
            b = max(0, min(255, int(brightness)))
            cmds.append(f"echo {b} > /sys/class/leds/{name}/brightness")
        out = self.ssh.run_shell(" && ".join(cmds)) if cmds else ""
        return {"ok": True, "output": out}

    def control_mobiledog(self, action: str) -> Dict[str, Any]:
        if action == "pause":
            out = self.ssh.run_shell("killall -STOP mobiledog 2>&1 || true; pidof mobiledog || true")
            return {"action": "pause", "output": out.strip()}
        if action == "resume":
            out = self.ssh.run_shell("killall -CONT mobiledog 2>&1 || true; pidof mobiledog || true")
            return {"action": "resume", "output": out.strip()}
        if action == "stop":
            out = self.ssh.run_shell("killall mobiledog 2>&1 || true; pidof mobiledog || true")
            return {"action": "stop", "output": out.strip()}
        if action == "start":
            out = self.ssh.run_shell("(pidof mobiledog >/dev/null || /usr/sbin/mobiledog >/dev/null 2>&1 &); sleep 0.3; pidof mobiledog || true")
            return {"action": "start", "output": out.strip()}
        return {"action": "status", "pid": self.ssh.run_shell("pidof mobiledog || true").strip()}

    def get_hwnat(self, view: str = "binded") -> str:
        flag = {"binded": "-g", "unbinded": "-f", "invalid": "-e"}.get(view, "-g")
        return self.ssh.run_shell(f"/usr/bin/hwnat {flag} 2>&1 | head -n 120")

    def get_network_interfaces(self) -> str:
        return self.ssh.run_shell("/sbin/ifconfig -a 2>&1")

    def get_sim_info(self) -> Dict[str, Any]:
        outs = self.ssh.at_batch(["AT+CPIN?", "AT+ICCID", "AT+CIMI", "AT+CGSN", "AT+ESIMS?", "AT+ESIMINFO"])
        mc = self.ssh.run_shell("/usr/sbin/mobile_cli get_sim_stat 2>&1; /usr/sbin/mobile_cli get_imsi 2>&1; /usr/sbin/mobile_cli get_pin_times 2>&1")
        return {
            "cpin": outs[0],
            "iccid": outs[1],
            "imsi": outs[2],
            "imei": outs[3],
            "esims": outs[4],
            "esiminfo": outs[5],
            "mobile_cli": mc.strip(),
        }

    def read_sim_ef(self, file_id_hex: str) -> str:
        fid = int(file_id_hex, 16)
        return self.ssh.at(f"AT+CRLA=176,{fid},0,0,0")

    def sms_list(self, box: int = 0) -> str:
        return self.ssh.run_shell(f"/usr/sbin/mobile_cli read_sms {int(box)} 2>&1")

    def sms_send(self, number: str, text: str) -> str:
        safe_num = re.sub(r"[^0-9+*#]", "", number)
        safe_txt = text.replace("'", "'\"'\"'")
        return self.ssh.run_shell(f"/usr/sbin/mobile_cli send_sms '{safe_num}' '{safe_txt}' 2>&1")

    def send_ussd(self, code: str) -> str:
        safe = re.sub(r"[^0-9*#]", "", code)
        return self.ssh.at(f'AT+CUSD=1,"{safe}",15', timeout=20.0)

    def voice_action(self, action: str, param: str = "") -> str:
        if action == "status":
            return self.ssh.run_shell("mipc_wan_cli --ims_get_config 2>&1; mipc_wan_cli --ims_get_status 2>&1; mipc_wan_cli --get_call_status 2>&1")
        if action == "ims_on":
            return self.ssh.run_shell("/usr/sbin/mobile_cli set_ims_switch 1 2>&1")
        if action == "ims_off":
            return self.ssh.run_shell("/usr/sbin/mobile_cli set_ims_switch 0 2>&1")
        if action == "dial":
            num = re.sub(r"[^0-9+*#]", "", param)
            return self.ssh.run_shell(f"/usr/sbin/mobile_cli voice_call '{num}' 2>&1")
        if action == "hangup":
            return self.ssh.run_shell("/usr/sbin/mobile_cli end_call 2>&1; mipc_wan_cli --hangup_all 2>&1")
        if action == "dtmf":
            d = re.sub(r"[^0-9A-D*#]", "", param[:1])
            return self.ssh.run_shell(f"/usr/sbin/mobile_cli start_dtmf '{d}' 2>&1; sleep 0.2; /usr/sbin/mobile_cli stop_dtmf 2>&1")
        return "Ação de voz desconhecida"

    def test_gnss(self) -> str:
        return self.ssh.run_shell(
            'cat /sys/class/thermal/thermal_zone21/type /sys/class/thermal/thermal_zone21/temp 2>/dev/null; '
            '/usr/sbin/mobile_cli send_at_cmd "AT+QGGNSSCN?" 2>&1'
        )

    def send_at_via_atcid(self, at_cmd: str) -> str:
        """Envia comando AT via mipc_wan_cli ou mobile_cli send_at_cmd (útil para comandos Quectel como AT+QNWLOCK)."""
        q = "'" + at_cmd.replace("'", "'\"'\"'") + "'"
        return self.ssh.run_shell(f"/usr/sbin/mobile_cli send_at_cmd {q} 2>&1")

    def get_apn_ia(self) -> str:
        return self.ssh.run_shell("mipc_wan_cli --apn_ia_get 2>&1; mipc_wan_cli --apn_profile_get 2>&1; mipc_wan_cli --data_call_get 2>&1")

    def set_apn_ia(self, apn: str, pdp_type: int = 1, roaming_type: int = 1) -> str:
        safe_apn = re.sub(r"[^a-zA-Z0-9._-]", "", apn)
        return self.ssh.run_shell(
            f"mipc_wan_cli --apn_ia_set '{safe_apn}' {int(pdp_type)} {int(roaming_type)} 2>&1 || "
            f"mipc_wan_cli --at_cmd 'AT+CGDCONT=1,\"{'IP' if pdp_type == 1 else 'IPV4V6'}\",\"{safe_apn}\"' 2>&1"
        )

    def fast_trigger_pdn(self, apn: str = "zap.vivo.com.br") -> str:
        safe_apn = re.sub(r"[^a-zA-Z0-9._-]", "", apn)
        return self.ssh.run_shell(
            f"ubus call modem_pdn start '{{\"apn\":\"{safe_apn}\",\"pincode\":\"\",\"user\":\"\",\"password\":\"\",\"auth_type\":0,\"ip_type\":1}}' 2>&1 || "
            f"mipc_wan_cli --data_call_act 2>&1"
        )
