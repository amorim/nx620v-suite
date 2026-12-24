"""
Serviço Wi-Fi 6 de Engenharia para os rádios MediaTek do TP-Link NX620v:
  - ra0  : 2.4 GHz (802.11b/g/n/ax, até 40 MHz)
  - rai0 : 5 GHz   (802.11a/n/ac/ax, até 80 MHz)

Combina:
  1. Controles persistentes via TR-181 (DEV2_WIFI_RADIO / DEV2_WIFI_SSID / DEV2_WIFI_ASSOC_DEV)
  2. Controles finos em tempo real via `iwpriv <iface> set <Param>=<Valor>`
  3. Telemetria RF (`iwpriv <iface> stat`: temperatura do chip, Channel Utilization %, TX/RX PER %)
  4. Scanner de espectro (`iwpriv <iface> get_site_survey`) e tabela de clientes conectados
"""

from __future__ import annotations

import re
import time
from typing import Any, Dict, List, Optional

from .db import AppDatabase
from .ssh_session import PersistentSSHBridge
from .tplink_api import TPLinkGDPRClient

ALLOWED_IFACES = ("ra0", "rai0")
VALID_160_CHANNELS = (36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128)


def parse_iwpriv_stat(raw: str) -> Dict[str, Any]:
    out: Dict[str, Any] = {
        "temp_c": None,
        "tx_success": 0,
        "tx_fail": 0,
        "tx_per_pct": 0.0,
        "rx_success": 0,
        "rx_crc": 0,
        "rx_per_pct": 0.0,
        "channel_util_pct": None,
        "phy_resets": 0,
        "raw": raw.strip(),
    }
    for ln in raw.splitlines():
        if "CurrentTemperature" in ln:
            m = re.search(r"=\s*(-?\d+)", ln)
            if m:
                out["temp_c"] = int(m.group(1))
        elif "Tx success" in ln:
            m = re.search(r"=\s*(\d+)", ln)
            if m:
                out["tx_success"] = int(m.group(1))
        elif "Tx fail count" in ln:
            m = re.search(r"=\s*(\d+).*?PER=([0-9.]+)%", ln)
            if m:
                out["tx_fail"] = int(m.group(1))
                out["tx_per_pct"] = float(m.group(2))
        elif "Rx success" in ln:
            m = re.search(r"=\s*(\d+)", ln)
            if m:
                out["rx_success"] = int(m.group(1))
        elif "Rx with CRC" in ln:
            m = re.search(r"=\s*(\d+).*?PER=([0-9.]+)%", ln)
            if m:
                out["rx_crc"] = int(m.group(1))
                out["rx_per_pct"] = float(m.group(2))
        elif "Channel Utilization" in ln:
            m = re.search(r"=\s*(\d+)", ln)
            if m:
                out["channel_util_pct"] = int(m.group(1))
        elif "Phy_Reset_Cnt" in ln:
            m = re.search(r"=\s*(\d+)", ln)
            if m:
                out["phy_resets"] = int(m.group(1))
    return out


def parse_site_survey(raw: str) -> List[Dict[str, Any]]:
    nets: List[Dict[str, Any]] = []
    for ln in raw.splitlines():
        # Formato: "0   1   Exemplo_2G   00:11:22:33:44:55   WPAPSKWPA2PSK/AES   0   11b/g/n   NONE ..."
        m = re.match(
            r"^\s*(\d+)\s+(\d+)\s+(.{1,33}?)\s+([0-9a-fA-F:]{17})\s+(\S+)\s+(-?\d+)\s+(\S+)\s+(\S+)",
            ln,
        )
        if m:
            nets.append(
                {
                    "idx": int(m.group(1)),
                    "channel": int(m.group(2)),
                    "ssid": m.group(3).strip(),
                    "bssid": m.group(4).lower(),
                    "security": m.group(5),
                    "signal": int(m.group(6)),
                    "mode": m.group(7),
                    "ext_ch": m.group(8),
                }
            )
    return nets


def parse_devinfo_5g(raw: str) -> Dict[str, Any]:
    out: Dict[str, Any] = {
        "bw": None,
        "bw_raw": None,
        "channel": None,
        "cen_ch": None,
        "vht_bw": None,
        "is_160mhz": False,
    }
    in_5g = False
    for ln in raw.splitlines():
        if "5GHz band" in ln or "wdev(0)" in ln:
            in_5g = True
            continue
        if in_5g and "wdev(1)" in ln:
            break
        if not in_5g:
            continue
        m_ch = re.search(r"\b(?:ch|channel)\s*:\s*(\d+)", ln)
        if m_ch and out["channel"] is None:
            out["channel"] = int(m_ch.group(1))
        m_cen = re.search(r"\bcen_ch1?\s*:\s*(\d+)", ln)
        if m_cen and out["cen_ch"] is None:
            out["cen_ch"] = int(m_cen.group(1))
        m_vht = re.search(r"\bvht_bw\s*:\s*\((\d+)", ln)
        if m_vht:
            out["vht_bw"] = int(m_vht.group(1))
        m_bw = re.search(r"\bbw\s*:\s*([0-9/A-Za-z+]+)", ln)
        if m_bw:
            bw_raw = m_bw.group(1).strip()
            out["bw_raw"] = bw_raw
            if "160" in bw_raw:
                out["bw"] = "160MHz"
                out["is_160mhz"] = True
            elif "80" in bw_raw:
                out["bw"] = "80MHz"
            elif "40" in bw_raw:
                out["bw"] = "40MHz"
            elif "20" in bw_raw:
                out["bw"] = "20MHz"
    return out


class WifiEngineeringService:
    def __init__(self, ssh: PersistentSSHBridge, api: TPLinkGDPRClient, db: Optional[AppDatabase] = None):
        self.ssh = ssh
        self.api = api
        self.db = db
        self._last_check_ts: float = 0.0
        self._last_enforce_ts: float = 0.0
        self._last_uptime: Optional[int] = None
        self.last_driver_5g: Dict[str, Any] = {}
        self.reapplied_count: int = 0
        self.last_reapplied_at: Optional[float] = None
        self.last_reapply_reason: str = ""

    def get_guard_status(self) -> Dict[str, Any]:
        s = self.db.get_settings() if self.db else {}
        return {
            "enabled": s.get("wifi_160_enforce") == "1",
            "channel": int(s.get("wifi_160_channel") or 36),
            "driver_5g": self.last_driver_5g,
            "reapplied_count": self.reapplied_count,
            "last_reapplied_at": self.last_reapplied_at,
            "last_reapply_reason": self.last_reapply_reason,
            "cooldown_remaining": max(0, int(95 - (time.time() - self._last_enforce_ts))) if self._last_enforce_ts else 0,
        }

    def set_160_guard(self, enabled: bool, channel: Optional[int] = None) -> Dict[str, Any]:
        if self.db:
            upd = {"wifi_160_enforce": "1" if enabled else "0"}
            if channel is not None:
                ch = int(channel) if int(channel) in VALID_160_CHANNELS else 36
                upd["wifi_160_channel"] = str(ch)
            self.db.set_settings(upd)
        return self.get_guard_status()

    def read_driver_5g(self) -> Dict[str, Any]:
        raw = self.ssh.run_shell(
            "dmesg -c >/dev/null 2>&1; /usr/sbin/iwpriv rai0 show devinfo >/dev/null 2>&1; dmesg | head -n 45",
            timeout=10.0,
        )
        info = parse_devinfo_5g(raw)
        self.last_driver_5g = info
        return info

    def apply_160mhz_live(self, channel: int = 36, enable_guard: bool = True, reason: str = "manual") -> Dict[str, Any]:
        ch = int(channel) if int(channel) in VALID_160_CHANNELS else 36
        if enable_guard:
            self.set_160_guard(True, ch)
        out = self.ssh.run_shell(
            f"/usr/sbin/iwpriv rai0 set HtBw=1; /usr/sbin/iwpriv rai0 set VhtBw=2; /usr/sbin/iwpriv rai0 set Channel={ch}",
            timeout=12.0,
        )
        self._last_enforce_ts = time.time()
        self._last_check_ts = self._last_enforce_ts
        self.last_driver_5g = {
            "bw": "160MHz",
            "bw_raw": "20/40/80/160C",
            "channel": ch,
            "cen_ch": 114 if ch >= 100 else 50,
            "vht_bw": 2,
            "is_160mhz": True,
        }
        if reason != "manual":
            self.reapplied_count += 1
            self.last_reapplied_at = self._last_enforce_ts
            self.last_reapply_reason = reason
        return {
            "ok": True,
            "channel": ch,
            "cen_ch": 114 if ch >= 100 else 50,
            "guard": self.get_guard_status(),
            "output": out.strip() or "OK",
        }

    def check_and_enforce_160mhz(self, router_uptime: Optional[int] = None) -> Dict[str, Any]:
        """Verifica periodicamente (ou apos reboot) se rai0 caiu para 80 MHz e reenforca 160 MHz."""
        now = time.time()
        s = self.db.get_settings() if self.db else {}
        enabled = s.get("wifi_160_enforce") == "1"
        target_ch = int(s.get("wifi_160_channel") or 36)

        reboot_detected = False
        if router_uptime is not None:
            if self._last_uptime is not None and router_uptime < self._last_uptime:
                reboot_detected = True
            self._last_uptime = router_uptime

        if not enabled:
            return self.get_guard_status()

        # Cooldown de 95s apos aplicar 160 MHz para nunca interromper o CAC DFS de 65s
        if self._last_enforce_ts and (now - self._last_enforce_ts) < 95.0 and not reboot_detected:
            return self.get_guard_status()

        # Checa o driver a cada ~25s (ou imediatamente se detectar reboot)
        if not reboot_detected and (now - self._last_check_ts) < 25.0:
            return self.get_guard_status()

        self._last_check_ts = now
        try:
            d5 = self.read_driver_5g()
            if d5.get("bw_raw") and not d5.get("is_160mhz"):
                reason = "reboot_detected" if reboot_detected else f"bw_drift:{d5.get('bw_raw')}"
                self.apply_160mhz_live(channel=target_ch, enable_guard=True, reason=reason)
        except Exception:
            pass
        return self.get_guard_status()

    def get_full_state(self) -> Dict[str, Any]:
        radios = self.api.dm("DEV2_WIFI_RADIO", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        ssids = self.api.dm("DEV2_WIFI_SSID", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        aps = self.api.dm("DEV2_WIFI_AP", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        secs = self.api.dm("DEV2_WIFI_SECURITY", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        clients = self.api.dm("DEV2_WIFI_ASSOC_DEV", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])

        shell = (
            'echo "__W_RA0__"; /usr/sbin/iwpriv ra0 stat 2>&1; '
            'echo "__W_RAI0__"; /usr/sbin/iwpriv rai0 stat 2>&1; '
            'echo "__W_MAC0__"; /usr/sbin/iwpriv ra0 get_mac_table 2>&1; '
            'echo "__W_MAC1__"; /usr/sbin/iwpriv rai0 get_mac_table 2>&1; '
            'echo "__W_DEV5__"; dmesg -c >/dev/null 2>&1; /usr/sbin/iwpriv rai0 show devinfo >/dev/null 2>&1; dmesg | head -n 45; '
            'echo "__W_END__"'
        )
        raw = self.ssh.run_shell(shell, timeout=15.0)

        def sec(k: str) -> str:
            m = re.search(rf"__W_{k}__\s*(.*?)(?=__W_[A-Z0-9]+__|$)", raw, re.S)
            return m.group(1).strip() if m else ""

        stats = {
            "ra0": parse_iwpriv_stat(sec("RA0")),
            "rai0": parse_iwpriv_stat(sec("RAI0")),
        }
        driver_5g = parse_devinfo_5g(sec("DEV5"))
        self.last_driver_5g = driver_5g
        # Monta resumo principal das redes 2.4 GHz (ra0) e 5 GHz (rai0)
        ap_by_stack = {a.get("stack"): a for a in aps}
        sec_by_stack = {s.get("stack"): s for s in secs}
        primary_networks: Dict[str, Dict[str, Any]] = {}
        for s in ssids:
            nm = s.get("name")
            if nm in ("ra0", "rai0"):
                st = s.get("stack")
                ap = ap_by_stack.get(st, {})
                sec_obj = sec_by_stack.get(st, {})
                primary_networks[nm] = {
                    "iface": nm,
                    "stack": st,
                    "ssid": s.get("SSID", ""),
                    "enable": s.get("enable", "1"),
                    "hidden": ap.get("SSIDAdvertisementEnabled") == "0",
                    "isolation": ap.get("isolationEnable") == "1",
                    "mode_enabled": sec_obj.get("modeEnabled", "WPA2-WPA3-Personal"),
                    "encryption": sec_obj.get("encryptionMode", "AES"),
                    "has_password": bool(sec_obj.get("keyPassphrase") or sec_obj.get("preSharedKey")),
                    "password": sec_obj.get("keyPassphrase") or sec_obj.get("preSharedKey") or "",
                }

        return {
            "radios": radios,
            "ssids": [s for s in ssids if s.get("enable") == "1" or s.get("SSID")],
            "primary_networks": primary_networks,
            "clients": clients,
            "stats": stats,
            "driver_5g": driver_5g,
            "guard_160": self.get_guard_status(),
            "mac_tables": {"ra0": sec("MAC0"), "rai0": sec("MAC1")},
        }

    def update_ssid_security(
        self,
        iface: str,
        ssid: Optional[str] = None,
        password: Optional[str] = None,
        mode_enabled: Optional[str] = None,
        hidden: Optional[bool] = None,
        isolation: Optional[bool] = None,
    ) -> Dict[str, Any]:
        if iface not in ALLOWED_IFACES:
            raise ValueError(f"Interface Wi-Fi inválida: {iface}")
        allowed_modes = {
            "None",
            "WPA2-Personal",
            "WPA-WPA2-Personal",
            "WPA2-WPA3-Personal",
            "WPA3-Personal",
        }
        if mode_enabled is not None and mode_enabled not in allowed_modes:
            raise ValueError(f"Modo de segurança inválido: {mode_enabled}")
        if ssid is not None:
            ssid = ssid.strip()
            if not (1 <= len(ssid) <= 32):
                raise ValueError("SSID deve ter entre 1 e 32 caracteres.")
        if password is not None and password != "" and (mode_enabled != "None"):
            if not (8 <= len(password) <= 63):
                raise ValueError("Senha Wi-Fi deve ter entre 8 e 63 caracteres.")

        ssids = self.api.dm("DEV2_WIFI_SSID", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        target = next((s for s in ssids if s.get("name") == iface), None)
        stack = target.get("stack") if target else ("1,0,0,0,0,0" if iface == "ra0" else "3,0,0,0,0,0")

        results: Dict[str, Any] = {"iface": iface, "stack": stack}
        if ssid is not None:
            results["ssid"] = self.api.dm(
                "DEV2_WIFI_SSID",
                "so",
                {"stack": stack, "SSID": ssid, "SSIDModified": "1"},
            )
        if hidden is not None or isolation is not None:
            ap_payload: Dict[str, Any] = {"stack": stack}
            if hidden is not None:
                ap_payload["SSIDAdvertisementEnabled"] = "0" if hidden else "1"
            if isolation is not None:
                ap_payload["isolationEnable"] = "1" if isolation else "0"
            results["ap"] = self.api.dm("DEV2_WIFI_AP", "so", ap_payload)

        if mode_enabled is not None or (password is not None and password != ""):
            sec_payload: Dict[str, Any] = {"stack": stack}
            if mode_enabled is not None:
                sec_payload["modeEnabled"] = mode_enabled
                if mode_enabled != "None":
                    sec_payload["encryptionMode"] = "AES"
                    sec_payload["X_TP_WPAWPA2EncryptionMode"] = "AES"
            if password is not None and password != "" and mode_enabled != "None":
                sec_payload["keyPassphrase"] = password
                sec_payload["preSharedKey"] = password
            results["security"] = self.api.dm("DEV2_WIFI_SECURITY", "so", sec_payload)

        # Se 160 MHz estiver ativo em rai0, garante reaplicacao apos o TR-181 recarregar o VAP
        if iface == "rai0" and self.db and self.db.get_settings().get("wifi_160_enforce") == "1":
            ch = int(self.db.get_settings().get("wifi_160_channel") or 36)
            time.sleep(1.5)
            self.apply_160mhz_live(channel=ch, enable_guard=True, reason="ssid_update")
            results["reapplied_160mhz"] = True

        ok_flags = [v.get("success", True) for k, v in results.items() if isinstance(v, dict) and "success" in v]
        results["success"] = all(ok_flags) if ok_flags else True
        return results

    def update_radio_tr181(self, stack: str, updates: Dict[str, Any]) -> Dict[str, Any]:
        import time

        allowed = {
            "enable",
            "channel",
            "autoChannelEnable",
            "operatingChannelBandwidth",
            "transmitPower",
            "regulatoryDomain",
            "operatingStandards",
            "guardInterval",
            "beaconPeriod",
            "DTIMPeriod",
            "RTSThreshold",
            "fragmentationThreshold",
            "preambleType",
            "IEEE80211hEnabled",
            "ATFEnable",
        }
        want_160 = str(updates.get("operatingChannelBandwidth", "")).upper() == "160MHZ"
        payload: Dict[str, Any] = {"stack": stack}
        for k, v in updates.items():
            if k in allowed and v is not None:
                payload[k] = str(v)

        if want_160:
            # Firmware TR-181 rejeita 160MHz (INCLUDE_WIFI_160MHZ desligado no build de fábrica);
            # gravamos 80MHz + DFS 11h no TR-181 e aplicamos o bypass 160 MHz direto no driver MT7915.
            payload["operatingChannelBandwidth"] = "80MHz"
            payload["IEEE80211hEnabled"] = "1"
            try:
                ch_req = int(payload.get("channel") or 36)
            except Exception:
                ch_req = 36
            if ch_req not in (36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128):
                ch_req = 36
            payload["channel"] = str(ch_req)
            res = self.api.dm("DEV2_WIFI_RADIO", "so", payload)
            time.sleep(1.5)
            self.apply_160mhz_live(channel=ch_req, enable_guard=True, reason="manual")
            res["bypass_160mhz"] = True
            res["channel_160"] = ch_req
            res["cen_ch_160"] = 114 if ch_req >= 100 else 50
            res["guard_160"] = self.get_guard_status()
            return res

        # Se o usuario escolheu explicitamente outra largura em 5 GHz (stack 2,...), desativa o auto-reenforco 160 MHz
        if stack.startswith("2,") and "operatingChannelBandwidth" in payload:
            self.set_160_guard(False)
        return self.api.dm("DEV2_WIFI_RADIO", "so", payload)

    def iwpriv_set(self, iface: str, param: str, value: str) -> Dict[str, Any]:
        if iface not in ALLOWED_IFACES:
            raise ValueError(f"Interface Wi-Fi inválida: {iface}")
        safe_param = re.sub(r"[^A-Za-z0-9_]", "", param)
        safe_val = re.sub(r"[^A-Za-z0-9_:.,-]", "", str(value))
        if not safe_param:
            raise ValueError("Parâmetro iwpriv inválido")
        cmd = f"/usr/sbin/iwpriv {iface} set {safe_param}={safe_val}"
        out = self.ssh.run_shell(f"{cmd} 2>&1", timeout=10.0)
        return {"cmd": cmd, "output": out.strip() or "OK"}

    def site_survey(self, iface: str) -> Dict[str, Any]:
        if iface not in ALLOWED_IFACES:
            raise ValueError(f"Interface Wi-Fi inválida: {iface}")
        raw = self.ssh.run_shell(
            f"/usr/sbin/iwpriv {iface} set SiteSurvey=1 2>&1; sleep 2; /usr/sbin/iwpriv {iface} get_site_survey 2>&1",
            timeout=15.0,
        )
        nets = parse_site_survey(raw)
        # Conta ocupação por canal para gráfico de espectro
        ch_counts: Dict[int, int] = {}
        for n in nets:
            ch_counts[n["channel"]] = ch_counts.get(n["channel"], 0) + 1
        return {"iface": iface, "count": len(nets), "networks": nets, "channel_counts": ch_counts, "raw": raw}
