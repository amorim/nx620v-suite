"""
Suítes avançadas de Sistema, Hardware, Rede, Switch RTL8367S, CPUFreq, HWNAT/WARP,
Antena LTE/5G, PDN/IMS/Roaming, Diagnóstico local e Launchers CLI (mipc_wan_cli,
mobile_cli, ubus) para o TP-Link NX620v.
"""

from __future__ import annotations

import json
import re
import shlex
import time
from typing import Any, Dict, List, Optional

from .db import AppDatabase
from .ssh_session import PersistentSSHBridge
from .tplink_api import TPLinkGDPRClient

ALLOWED_GOVERNORS = {"conservative", "ondemand", "userspace", "powersave", "performance", "schedutil"}
ALLOWED_SUITES = (
    "mipc_wan_cli",
    "mobile_cli",
    "ubus",
    "iwpriv",
    "hwnat",
    "ethtool",
    "tc",
    "iptables",
    "thermal_intf",
    "nvram_test",
    "shell",
)
TELEMETRY_DAEMONS = ("cwmp", "obuspa", "cloud-brd", "cloud_client", "cloud_https", "qoeStatisticsHandler")
WATCHED_DAEMONS = (
    "ql_ril_service",
    "atcid",
    "mobile",
    "mobiledog",
    "thermal_engine",
    "thermal_core",
    "dnsmasq",
    "dhcpd",
    "dropbear",
    "telnetd",
    "cwmp",
    "obuspa",
    "cloud-brd",
    "cloud_client",
    "cloud_https",
    "qoeStatisticsHandler",
    "upnpd",
    "ipsecVpn",
    "meshMonitor",
)


def _safe_token(s: str, max_len: int = 128) -> str:
    return re.sub(r"[^A-Za-z0-9_.:@/+,\-\s=\"'{}[\]]", "", s or "")[:max_len].strip()


class SystemSuitesService:
    def __init__(self, ssh: PersistentSSHBridge, api: TPLinkGDPRClient, db: Optional[AppDatabase] = None):
        self.ssh = ssh
        self.api = api
        self.db = db
        self._last_uptime: Optional[int] = None
        self._last_reapply_ts: float = 0.0
        self.reapply_count: int = 0
        self.last_reapply_actions: List[str] = []

    def get_full_overview(self) -> Dict[str, Any]:
        # 1) TR-181: WAN LTE config (antena, roaming, dados, IMS, NAT, bridge) + DHCP clients + EasyMesh
        wan_cfg = {}
        dhcp_clients: List[Dict[str, Any]] = []
        easymesh = {}
        try:
            wan_cfg = self.api.dm("DEV2_LTE_WAN_CFG", "go", {"stack": "1,0,0,0,0,0"}).get("data", {})
        except Exception:
            pass
        try:
            dhcp_clients = self.api.dm("DEV2_DHCPV4_SRV_POOL_CLIENT", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        except Exception:
            pass
        try:
            easymesh = self.api.dm("DEV2_X_TP_EASYMESH", "go", {"stack": "0,0,0,0,0,0"}).get("data", {})
        except Exception:
            pass

        # 2) Coleta única otimizada via SSH (somente leituras 100% seguras — NUNCA ler /proc/rtl8367s/reset!)
        shell = (
            'echo "__S_CPU__"; '
            'cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null; '
            'cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null; '
            'cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_available_governors 2>/dev/null; '
            'cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_available_frequencies 2>/dev/null; '
            'echo "__S_CONN__"; '
            'cat /proc/sys/net/netfilter/nf_conntrack_count /proc/sys/net/netfilter/nf_conntrack_max 2>/dev/null; '
            'echo "__S_ANT__"; '
            'cat /proc/tp_lte_ant_switch 2>/dev/null; '
            'cat /proc/tp_led_switch 2>/dev/null; '
            'echo "__S_ETH__"; '
            'export PATH=/sbin:/usr/sbin:/bin:/usr/bin; '
            'for i in eth0 eth1; do echo "IF=$i"; ethtool $i 2>/dev/null | grep -iE "Speed:|Duplex:|Link detected:"; done; '
            'echo "__S_SW__"; '
            'cat /proc/rtl8367s/hw_led /proc/rtl8367s/port_mirror 2>/dev/null; '
            'echo "__S_HNAT__"; '
            'cat /proc/hnat/disabling_hwnat 2>/dev/null; '
            'cat /proc/warp_ctrl/warp0/stat 2>/dev/null | grep -iE "Idx|WIFI|log_evel"; '
            'cat /proc/warp_ctrl/warp1/stat 2>/dev/null | grep -iE "Idx|WIFI|log_evel"; '
            'echo "__S_DF__"; df / /data /tmp 2>/dev/null; '
            'echo "__S_ARP__"; cat /proc/net/arp 2>/dev/null; '
            'echo "__S_ROUTE__"; /sbin/route -n 2>/dev/null | head -n 20; '
            'echo "__S_PS__"; ps 2>/dev/null; '
            'echo "__S_MTD__"; grep -E "rootfs|md1img|user_data|nvram|nvdata|boot_" /proc/mtd 2>/dev/null; '
            'echo "__S_END__"'
        )
        raw = self.ssh.run_shell(shell, timeout=15.0)

        def sec(k: str) -> str:
            m = re.search(rf"__S_{k}__\s*(.*?)(?=__S_[A-Z0-9]+__|$)", raw, re.S)
            return m.group(1).strip() if m else ""

        # Parse CPUFreq
        cpu_lines = [x.strip() for x in sec("CPU").splitlines() if x.strip()]
        cur_khz = int(cpu_lines[0]) if len(cpu_lines) > 0 and cpu_lines[0].isdigit() else None
        gov = cpu_lines[1] if len(cpu_lines) > 1 else ""
        avail_govs = cpu_lines[2].split() if len(cpu_lines) > 2 else []
        avail_mhz = [round(int(f) / 1000) for f in (cpu_lines[3].split() if len(cpu_lines) > 3 else []) if f.isdigit()]

        # Parse Conntrack
        conn_lines = [int(x) for x in re.findall(r"\d+", sec("CONN"))]
        ct_count = conn_lines[0] if len(conn_lines) > 0 else None
        ct_max = conn_lines[1] if len(conn_lines) > 1 else None

        # Parse Antena & Master LED
        ant_raw = sec("ANT")
        main_gpio = re.search(r"MAIN ANT GPIO\(\d+\)=(\d)", ant_raw)
        div_gpio = re.search(r"DIV ANT GPIO\(\d+\)=(\d)", ant_raw)
        led_sw = re.search(r"led_switch=(\d)", ant_raw)

        # Parse Ethernet ethtool
        eth_info: Dict[str, Dict[str, Any]] = {}
        cur_if = None
        for ln in sec("ETH").splitlines():
            if ln.startswith("IF="):
                cur_if = ln.split("=", 1)[1].strip()
                eth_info[cur_if] = {"speed": None, "duplex": None, "link": False}
            elif cur_if:
                if "Speed:" in ln:
                    eth_info[cur_if]["speed"] = ln.split(":", 1)[1].strip()
                elif "Duplex:" in ln:
                    eth_info[cur_if]["duplex"] = ln.split(":", 1)[1].strip()
                elif "Link detected:" in ln:
                    eth_info[cur_if]["link"] = "yes" in ln.lower()

        # Parse Switch RTL8367S
        sw_raw = sec("SW")
        hw_led_m = re.search(r"hw_led=(\d)", sw_raw)
        mirror_m = re.search(r"port_mirror\s*=\s*(\d)", sw_raw)

        # Parse HWNAT
        hnat_raw = sec("HNAT")
        dis_m = re.search(r"disabling_hwnat=(\d)", hnat_raw)
        hwnat_enabled = (dis_m.group(1) == "0") if dis_m else None

        # Parse Storage df
        storage: List[Dict[str, Any]] = []
        for ln in sec("DF").splitlines()[1:]:
            parts = ln.split()
            if len(parts) >= 6 and parts[1].isdigit():
                tot_mb = round(int(parts[1]) / 1024.0, 1)
                used_mb = round(int(parts[2]) / 1024.0, 1)
                avail_mb = round(int(parts[3]) / 1024.0, 1)
                storage.append(
                    {
                        "fs": parts[0],
                        "mount": parts[5],
                        "total_mb": tot_mb,
                        "used_mb": used_mb,
                        "avail_mb": avail_mb,
                        "use_pct": parts[4],
                    }
                )

        # Parse ARP
        arp_list: List[Dict[str, str]] = []
        for ln in sec("ARP").splitlines()[1:]:
            parts = ln.split()
            if len(parts) >= 6:
                arp_list.append({"ip": parts[0], "flags": parts[2], "mac": parts[3], "dev": parts[5]})

        # Parse Daemons
        ps_text = sec("PS")
        daemons: List[Dict[str, Any]] = []
        for dname in WATCHED_DAEMONS:
            matches = [ln for ln in ps_text.splitlines() if re.search(rf"\b{re.escape(dname)}\b", ln)]
            if matches:
                parts = matches[0].split()
                daemons.append(
                    {
                        "name": dname,
                        "running": True,
                        "pid": parts[0] if parts else "",
                        "state": parts[3] if len(parts) > 3 else "S",
                        "count": len(matches),
                    }
                )
            else:
                daemons.append({"name": dname, "running": False, "pid": "", "state": "OFF", "count": 0})

        return {
            "cpufreq": {
                "cur_mhz": round(cur_khz / 1000) if cur_khz else None,
                "governor": gov,
                "available_governors": avail_govs,
                "available_mhz": avail_mhz,
            },
            "conntrack": {
                "count": ct_count,
                "max": ct_max,
                "pct": round((ct_count / ct_max) * 100.0, 1) if ct_count is not None and ct_max else None,
            },
            "antenna": {
                "main_gpio": int(main_gpio.group(1)) if main_gpio else None,
                "div_gpio": int(div_gpio.group(1)) if div_gpio else None,
                "tr181_type": wan_cfg.get("antennaType"),
                "raw": ant_raw,
            },
            "master_led": int(led_sw.group(1)) if led_sw else None,
            "wan_cfg": {
                "dataSwitchStatus": wan_cfg.get("dataSwitchStatus"),
                "roamingEnabled": wan_cfg.get("roamingEnabled"),
                "imsSwitch": wan_cfg.get("imsSwitch"),
                "NATEnabled": wan_cfg.get("NATEnabled"),
                "bridgeModeSwitch": wan_cfg.get("bridgeModeSwitch"),
                "antennaType": wan_cfg.get("antennaType"),
                "networkPreferredModeSelected": wan_cfg.get("networkPreferredModeSelected"),
            },
            "easymesh": easymesh,
            "ethernet": eth_info,
            "switch_rtl8367s": {
                "hw_led": int(hw_led_m.group(1)) if hw_led_m else None,
                "port_mirror": int(mirror_m.group(1)) if mirror_m else None,
            },
            "hwnat": {"enabled": hwnat_enabled, "raw": hnat_raw},
            "storage": storage,
            "mtd_slots": sec("MTD"),
            "arp": arp_list,
            "dhcp_clients": dhcp_clients,
            "routes": sec("ROUTE"),
            "daemons": daemons,
        }

    def set_cpu_governor(self, governor: str) -> Dict[str, Any]:
        gov = governor.strip().lower()
        if gov not in ALLOWED_GOVERNORS:
            raise ValueError(f"Governor inválido: {governor}")
        cmd = (
            f"for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo {gov} > $g 2>&1; done; "
            "cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor; "
            "cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq"
        )
        out = self.ssh.run_shell(cmd, timeout=8.0)
        if self.db:
            self.db.set_settings({"boot_cpu_governor": gov})
        lines = [x.strip() for x in out.splitlines() if x.strip()]
        return {
            "governor": lines[0] if lines else gov,
            "cur_mhz": round(int(lines[1]) / 1000) if len(lines) > 1 and lines[1].isdigit() else None,
            "raw": out,
        }

    def set_hwnat_enabled(self, enabled: bool) -> Dict[str, Any]:
        val = "0" if enabled else "1"
        out = self.ssh.run_shell(f"echo {val} > /proc/hnat/disabling_hwnat 2>&1; cat /proc/hnat/disabling_hwnat", timeout=8.0)
        if self.db:
            self.db.set_settings({"boot_hwnat_enabled": "1" if enabled else "0"})
        return {"enabled": enabled, "raw": out}

    def set_switch_option(self, hw_led: Optional[int] = None, port_mirror: Optional[int] = None) -> Dict[str, Any]:
        cmds: List[str] = []
        if hw_led is not None:
            v = 1 if int(hw_led) else 0
            cmds.append(f"echo {v} > /proc/rtl8367s/hw_led 2>&1")
            if self.db:
                self.db.set_settings({"boot_eth_led": str(v)})
        if port_mirror is not None:
            v = 1 if int(port_mirror) else 0
            cmds.append(f"echo {v} > /proc/rtl8367s/port_mirror 2>&1")
        if not cmds:
            raise ValueError("Nenhuma opção informada")
        cmds.append("cat /proc/rtl8367s/hw_led /proc/rtl8367s/port_mirror 2>&1")
        out = self.ssh.run_shell("; ".join(cmds), timeout=8.0)
        return {"raw": out}

    def update_wan_cfg(self, updates: Dict[str, Any]) -> Dict[str, Any]:
        allowed = {"antennaType", "dataSwitchStatus", "roamingEnabled", "imsSwitch", "NATEnabled", "bridgeModeSwitch"}
        payload: Dict[str, Any] = {"stack": "1,0,0,0,0,0"}
        for k, v in updates.items():
            if k in allowed and v is not None:
                payload[k] = str(v)
        if len(payload) == 1:
            raise ValueError("Nenhum campo WAN válido informado")
        return self.api.dm("DEV2_LTE_WAN_CFG", "so", payload)

    def get_pdn_rrc_status(self) -> Dict[str, Any]:
        shell = (
            'echo "__P_CSCON__"; /usr/sbin/mobile_cli send_at_cmd "AT+CSCON?" 2>&1; '
            'echo "__P_CEMODE__"; /usr/sbin/mobile_cli send_at_cmd "AT+CEMODE?" 2>&1; '
            'echo "__P_CGDCONT__"; /usr/sbin/mobile_cli send_at_cmd "AT+CGDCONT?" 2>&1; '
            'echo "__P_CGACT__"; /usr/sbin/mobile_cli send_at_cmd "AT+CGACT?" 2>&1; '
            'echo "__P_CGPADDR__"; /usr/sbin/mobile_cli send_at_cmd "AT+CGPADDR" 2>&1; '
            'echo "__P_IMS__"; /usr/sbin/mobile_cli get_ims_switch 2>&1; '
            'echo "__P_DATA__"; /usr/sbin/mobile_cli get_rt_param 2>&1; '
            'echo "__P_UBUS__"; /bin/ubus call modem_pdn status \'{"apn":"zap.vivo.com.br"}\' 2>&1; '
            'echo "__P_END__"'
        )
        raw = self.ssh.run_shell(shell, timeout=15.0)

        def sec(k: str) -> str:
            m = re.search(rf"__P_{k}__\s*(.*?)(?=__P_[A-Z0-9]+__|$)", raw, re.S)
            return m.group(1).strip() if m else ""

        cscon = sec("CSCON")
        rrc_state = "UNKNOWN"
        m_rrc = re.search(r"\+CSCON:\s*\d+,(\d+)", cscon)
        if m_rrc:
            rrc_state = "CONNECTED" if m_rrc.group(1) == "1" else "IDLE"
        return {
            "rrc_state": rrc_state,
            "cscon": self.ssh.clean_at(cscon),
            "cemode": self.ssh.clean_at(sec("CEMODE")),
            "cgdcont": self.ssh.clean_at(sec("CGDCONT")),
            "cgact": self.ssh.clean_at(sec("CGACT")),
            "cgpaddr": self.ssh.clean_at(sec("CGPADDR")),
            "ims": sec("IMS"),
            "data_call": sec("DATA"),
            "ubus_pdn": sec("UBUS"),
        }

    def pdn_action(self, action: str, apn: str = "zap.vivo.com.br", ip_type: int = 1) -> Dict[str, Any]:
        safe_apn = re.sub(r"[^A-Za-z0-9._-]", "", apn or "zap.vivo.com.br")
        ipt = 1 if ip_type not in (1, 2, 3) else int(ip_type)
        if action == "start":
            cmd = f'/bin/ubus call modem_pdn start \'{{"apn":"{safe_apn}","pincode":"","user":"","password":"","auth_type":0,"ip_type":{ipt}}}\' 2>&1'
        elif action == "stop":
            cmd = f'/bin/ubus call modem_pdn stop \'{{"apn":"{safe_apn}"}}\' 2>&1'
        elif action == "status":
            cmd = f'/bin/ubus call modem_pdn status \'{{"apn":"{safe_apn}"}}\' 2>&1'
        elif action == "data_act":
            cmd = "mipc_wan_cli --data_call_act 2>&1"
        elif action == "data_deact":
            cmd = "mipc_wan_cli --data_call_deact 2>&1"
        else:
            raise ValueError(f"Ação PDN inválida: {action}")
        return {"cmd": cmd, "output": self.ssh.run_shell(cmd, timeout=12.0)}

    def set_cemode(self, mode: int) -> Dict[str, Any]:
        if mode not in (0, 1, 2, 3):
            raise ValueError("CEMODE deve ser 0, 1, 2 ou 3")
        return {"output": self.ssh.at(f"AT+CEMODE={mode}")}

    def run_suite_cli(self, suite: str, args: str) -> Dict[str, Any]:
        if suite not in ALLOWED_SUITES:
            raise ValueError(f"Suite não permitida: {suite}")
        bin_map = {
            "mipc_wan_cli": "mipc_wan_cli",
            "mobile_cli": "/usr/sbin/mobile_cli",
            "ubus": "ubus",
            "iwpriv": "iwpriv",
            "hwnat": "hwnat",
            "ethtool": "ethtool",
            "tc": "tc",
            "iptables": "iptables",
            "thermal_intf": "thermal_intf",
            "nvram_test": "nvram_test",
            "shell": "",
        }
        clean_args = (args or "").strip()
        if suite == "shell":
            if not clean_args:
                raise ValueError("Comando shell vazio")
            cmd = f"export PATH=/sbin:/usr/sbin:/bin:/usr/bin; {clean_args}"
            out = self.ssh.run_shell(f"{cmd} 2>&1", timeout=25.0)
            return {"suite": suite, "cmd": clean_args, "output": out or "(sem saída)"}
        binary = bin_map[suite]
        cmd = f"export PATH=/sbin:/usr/sbin:/bin:/usr/bin; {binary} {clean_args}".strip()
        out = self.ssh.run_shell(f"{cmd} 2>&1", timeout=25.0)
        return {"suite": suite, "cmd": f"{suite} {clean_args}".strip(), "output": out or "(sem saída)"}

    # --- Privacidade: Desativar/Reverter Telemetria Externa (TP-Link Cloud/CWMP/TR-369) & Auto-Upgrade ---

    def _read_privacy_tr181(self) -> Dict[str, Dict[str, Any]]:
        oids = ("DEV2_MANAGEMENT_SERVER", "FW_CHECK", "FW_AUTO_UPGRADE", "FW_FORCE_UPGRADE", "DEV2_BULKDATA")
        snap: Dict[str, Dict[str, Any]] = {}
        for oid in oids:
            try:
                r = self.api.dm(oid, "go", {"stack": "0,0,0,0,0,0"})
                if r.get("success") and isinstance(r.get("data"), dict):
                    snap[oid] = r["data"]
            except Exception:
                pass
        return snap

    def get_privacy_status(self) -> Dict[str, Any]:
        tr = self._read_privacy_tr181()
        ps_raw = self.ssh.run_shell("ps 2>/dev/null", timeout=8.0)
        daemons = []
        for d in TELEMETRY_DAEMONS:
            matches = [ln for ln in ps_raw.splitlines() if re.search(rf"\b{re.escape(d)}\b", ln)]
            if matches:
                parts = matches[0].split()
                st = parts[3] if len(parts) > 3 else "S"
                daemons.append({"name": d, "running": True, "paused": st == "T", "pid": parts[0], "state": st})
            else:
                daemons.append({"name": d, "running": False, "paused": False, "pid": "", "state": "OFF"})

        ms = tr.get("DEV2_MANAGEMENT_SERVER", {})
        fc = tr.get("FW_CHECK", {})
        fa = tr.get("FW_AUTO_UPGRADE", {})
        ff = tr.get("FW_FORCE_UPGRADE", {})
        bd = tr.get("DEV2_BULKDATA", {})
        s = self.db.get_settings() if self.db else {}
        return {
            "locked": s.get("privacy_locked") == "1",
            "has_backup": bool(s.get("privacy_backup_json")),
            "tr181": {
                "enableCWMP": ms.get("enableCWMP"),
                "periodicInformEnable": ms.get("periodicInformEnable"),
                "upgradesManaged": ms.get("upgradesManaged"),
                "cwmpURL": ms.get("URL"),
                "fwCheckEnable": fc.get("enable"),
                "fwAutoUpgradeEnable": fa.get("enable"),
                "fwForceUpgradeEnable": ff.get("enable"),
                "bulkDataEnable": bd.get("enable"),
            },
            "daemons": daemons,
        }

    def disable_external_telemetry(self) -> Dict[str, Any]:
        current = self._read_privacy_tr181()
        if self.db:
            s = self.db.get_settings()
            if not s.get("privacy_backup_json"):
                backup = {
                    "DEV2_MANAGEMENT_SERVER": {
                        k: current.get("DEV2_MANAGEMENT_SERVER", {}).get(k)
                        for k in ("enableCWMP", "periodicInformEnable", "upgradesManaged")
                        if k in current.get("DEV2_MANAGEMENT_SERVER", {})
                    },
                    "FW_CHECK": {"enable": current.get("FW_CHECK", {}).get("enable", "1")},
                    "FW_AUTO_UPGRADE": {"enable": current.get("FW_AUTO_UPGRADE", {}).get("enable", "0")},
                    "FW_FORCE_UPGRADE": {"enable": current.get("FW_FORCE_UPGRADE", {}).get("enable", "1")},
                    "DEV2_BULKDATA": {"enable": current.get("DEV2_BULKDATA", {}).get("enable", "0")},
                }
                self.db.set_settings({"privacy_backup_json": json.dumps(backup, ensure_ascii=False)})

        results: Dict[str, Any] = {}
        writes = [
            ("DEV2_MANAGEMENT_SERVER", {"stack": "0,0,0,0,0,0", "enableCWMP": "0", "periodicInformEnable": "0", "upgradesManaged": "0"}),
            ("FW_CHECK", {"stack": "0,0,0,0,0,0", "enable": "0"}),
            ("FW_AUTO_UPGRADE", {"stack": "0,0,0,0,0,0", "enable": "0"}),
            ("FW_FORCE_UPGRADE", {"stack": "0,0,0,0,0,0", "enable": "0"}),
            ("DEV2_BULKDATA", {"stack": "0,0,0,0,0,0", "enable": "0"}),
        ]
        for oid, payload in writes:
            try:
                r = self.api.dm(oid, "so", payload)
                results[oid] = {"success": r.get("success"), "errorcode": r.get("errorcode")}
            except Exception as exc:
                results[oid] = {"success": False, "error": str(exc)}

        # Pausa (SIGSTOP) todos os daemons de telemetria/cloud/TR-069/TR-369 sem acionar respawn do init
        stop_cmd = "; ".join(f"killall -STOP {d} 2>/dev/null || true" for d in TELEMETRY_DAEMONS)
        self.ssh.run_shell(stop_cmd, timeout=8.0)

        if self.db:
            self.db.set_settings({"privacy_locked": "1"})
        return {"ok": True, "action": "disabled", "tr181_results": results, "status": self.get_privacy_status()}

    def revert_external_telemetry(self) -> Dict[str, Any]:
        s = self.db.get_settings() if self.db else {}
        backup: Dict[str, Dict[str, Any]] = {}
        if s.get("privacy_backup_json"):
            try:
                backup = json.loads(s["privacy_backup_json"])
            except Exception:
                backup = {}

        if not backup:
            backup = {
                "DEV2_MANAGEMENT_SERVER": {"enableCWMP": "1", "periodicInformEnable": "1", "upgradesManaged": "0"},
                "FW_CHECK": {"enable": "1"},
                "FW_AUTO_UPGRADE": {"enable": "0"},
                "FW_FORCE_UPGRADE": {"enable": "1"},
                "DEV2_BULKDATA": {"enable": "0"},
            }

        results: Dict[str, Any] = {}
        for oid, fields in backup.items():
            if not fields:
                continue
            payload = {"stack": "0,0,0,0,0,0", **{k: str(v) for k, v in fields.items() if v is not None}}
            try:
                r = self.api.dm(oid, "so", payload)
                results[oid] = {"success": r.get("success"), "errorcode": r.get("errorcode")}
            except Exception as exc:
                results[oid] = {"success": False, "error": str(exc)}

        cont_cmd = "; ".join(f"killall -CONT {d} 2>/dev/null || true" for d in TELEMETRY_DAEMONS)
        self.ssh.run_shell(cont_cmd, timeout=8.0)

        if self.db:
            self.db.set_settings({"privacy_locked": "0"})
        return {"ok": True, "action": "reverted", "tr181_results": results, "status": self.get_privacy_status()}

    # --- Auto-Reaplicação Pós-Reboot (CPU Governor, HWNAT, LEDs ETH, Pausa de Telemetria) ---

    def get_boot_reapply_status(self) -> Dict[str, Any]:
        s = self.db.get_settings() if self.db else {}
        return {
            "enabled": s.get("boot_reapply_enabled") == "1",
            "saved": {
                "cpu_governor": s.get("boot_cpu_governor") or "",
                "hwnat_enabled": s.get("boot_hwnat_enabled") or "",
                "eth_led": s.get("boot_eth_led") or "",
                "privacy_locked": s.get("privacy_locked") == "1",
            },
            "reapply_count": self.reapply_count,
            "last_reapply_at": self._last_reapply_ts or None,
            "last_actions": list(self.last_reapply_actions),
        }

    def set_boot_reapply(self, enabled: bool) -> Dict[str, Any]:
        if self.db:
            self.db.set_settings({"boot_reapply_enabled": "1" if enabled else "0"})
        return self.get_boot_reapply_status()

    def apply_saved_boot_profile(self) -> Dict[str, Any]:
        s = self.db.get_settings() if self.db else {}
        actions: List[str] = []
        gov = (s.get("boot_cpu_governor") or "").strip().lower()
        if gov in ALLOWED_GOVERNORS:
            try:
                self.set_cpu_governor(gov)
                actions.append(f"cpu_gov={gov}")
            except Exception:
                pass
        hwnat_s = s.get("boot_hwnat_enabled") or ""
        if hwnat_s in ("0", "1"):
            try:
                self.set_hwnat_enabled(hwnat_s == "1")
                actions.append(f"hwnat={hwnat_s}")
            except Exception:
                pass
        eth_led_s = s.get("boot_eth_led") or ""
        if eth_led_s in ("0", "1"):
            try:
                self.set_switch_option(hw_led=int(eth_led_s))
                actions.append(f"eth_led={eth_led_s}")
            except Exception:
                pass
        if s.get("privacy_locked") == "1":
            try:
                stop_cmd = "; ".join(f"killall -STOP {d} 2>/dev/null || true" for d in TELEMETRY_DAEMONS)
                self.ssh.run_shell(stop_cmd, timeout=8.0)
                actions.append("telemetry_daemons=PAUSED")
            except Exception:
                pass
        self._last_reapply_ts = time.time()
        self.reapply_count += 1
        self.last_reapply_actions = actions
        return self.get_boot_reapply_status()

    def check_and_reapply_on_boot(self, router_uptime: Optional[int] = None) -> Dict[str, Any]:
        s = self.db.get_settings() if self.db else {}
        rebooted = False
        if router_uptime is not None:
            if self._last_uptime is not None and router_uptime < self._last_uptime:
                rebooted = True
            self._last_uptime = router_uptime

        if s.get("boot_reapply_enabled") == "1" and rebooted:
            if time.time() - self._last_reapply_ts > 30.0:
                self.apply_saved_boot_profile()
        return self.get_boot_reapply_status()

    def run_router_diag(self, tool: str, target: str, iface: str = "", count: int = 4) -> Dict[str, Any]:
        safe_target = re.sub(r"[^A-Za-z0-9._:-]", "", target or "").strip()
        if not safe_target:
            raise ValueError("Destino inválido")
        safe_if = re.sub(r"[^A-Za-z0-9._-]", "", iface or "").strip()
        cnt = max(1, min(10, int(count)))
        if tool == "ping":
            if_opt = f"-I {shlex.quote(safe_if)} " if safe_if else ""
            cmd = f"ping -c {cnt} -W 2 {if_opt}{shlex.quote(safe_target)} 2>&1"
        elif tool == "traceroute":
            if_opt = f"-i {shlex.quote(safe_if)} " if safe_if else ""
            cmd = f"traceroute -m 15 -w 2 -n {if_opt}{shlex.quote(safe_target)} 2>&1"
        elif tool == "nslookup":
            cmd = f"nslookup {shlex.quote(safe_target)} 2>&1"
        else:
            raise ValueError(f"Ferramenta de diagnóstico inválida: {tool}")
        out = self.ssh.run_shell(cmd, timeout=25.0)
        return {"tool": tool, "target": safe_target, "cmd": cmd, "output": out}

    def get_logs(self, source: str = "dmesg", lines: int = 80, filt: str = "") -> Dict[str, Any]:
        n = max(10, min(300, int(lines)))
        safe_filt = re.sub(r"[^A-Za-z0-9_.\-:+ ]", "", filt or "").strip()
        if source == "dmesg":
            base = "dmesg"
        elif source == "logread":
            base = "logread"
        elif source == "ubus_log":
            base = f'/bin/ubus call log read \'{{"lines":{n},"stream":false,"oneshot":true}}\''
        else:
            raise ValueError(f"Fonte de log inválida: {source}")
        if safe_filt and source != "ubus_log":
            cmd = f"{base} 2>&1 | grep -iE {shlex.quote(safe_filt)} | tail -n {n}"
        else:
            cmd = f"{base} 2>&1 | tail -n {n}"
        return {"source": source, "output": self.ssh.run_shell(cmd, timeout=12.0)}

    def power_action(self, action: str) -> Dict[str, Any]:
        if action == "rf_cycle":
            return {"output": self.ssh.at_batch(["AT+CFUN=4", "AT+CFUN=1"], {0: 1.5})}
        if action == "airplane_on":
            return {"output": self.ssh.at("AT+CFUN=4")}
        if action == "airplane_off":
            return {"output": self.ssh.at("AT+CFUN=1")}
        if action == "modem_reboot":
            return {"output": self.ssh.at("AT+CFUN=1,1")}
        if action == "clean_ubus":
            out = self.ssh.run_shell("killall ubus 2>/dev/null; echo CLEANED", timeout=8.0)
            return {"output": out}
        if action == "router_reboot":
            out = self.ssh.run_shell("reboot &", timeout=5.0)
            return {"output": out or "Reboot enviado!"}
        raise ValueError(f"Ação de energia inválida: {action}")
