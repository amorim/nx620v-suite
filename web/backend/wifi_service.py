"""
Serviço Wi-Fi 6 de Engenharia para os rádios MediaTek do TP-Link NX620v:
  - ra0  : 2.4 GHz (802.11b/g/n/ax, até 40 MHz)
  - rai0 : 5 GHz   (802.11a/n/ac/ax, até 80 MHz / 160 MHz live)

Combina:
  1. Controles persistentes via TR-181 (DEV2_ADT_WIFI_COMMON / DEV2_WIFI_RADIO / DEV2_WIFI_SSID / DEV2_WIFI_ASSOC_DEV)
  2. Controles finos em tempo real via `iwpriv <iface> set <Param>=<Valor>`
  3. Telemetria RF (`iwpriv <iface> stat`: temperatura do chip, Channel Utilization %, TX/RX PER %)
  4. Scanner de espectro (`iwpriv <iface> get_site_survey`) e tabela de clientes conectados
"""

from __future__ import annotations

import logging
import re
import shlex
import threading
import time
import uuid
from typing import Any, Dict, List, Optional

from .db import AppDatabase
from .ssh_session import PersistentSSHBridge
from .tplink_api import TPLinkGDPRClient, _sync_radios_from_adt

logger = logging.getLogger(__name__)

ALLOWED_IFACES = ("ra0", "rai0")
VALID_160_CHANNELS = (36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128)


def parse_iwpriv_stat(raw: str) -> Dict[str, Any]:
    out: Dict[str, Any] = {
        "temp_c": None,
        "tx_success": None,
        "tx_fail": None,
        "tx_per_pct": None,
        "rx_success": None,
        "rx_crc": None,
        "rx_per_pct": None,
        "channel_util_pct": None,
        "phy_resets": None,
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
    # Regex tolerante a SSID vazio/oculto e caracteres UTF-8: ancora no MAC BSSID de 17 chars
    pat = re.compile(
        r"^\s*(\d+)\s+(\d+)\s+(.*?)\s+([0-9a-fA-F]{2}(?::[0-9a-fA-F]{2}){5})\s+(\S+)\s+(-?\d+)\s+(\S+)\s+(\S+)"
    )
    for ln in raw.splitlines():
        m = pat.match(ln)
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
    """Extrai largura real (bw/vht_bw/channel/cen_ch) do último bloco wdev(0) de `iwpriv rai0 show devinfo`."""
    lines = raw.splitlines()
    start_idx = -1
    for idx, ln in enumerate(lines):
        if "wdev(0)" in ln or ("5GHz band" in ln and "wdev(" not in ln):
            start_idx = idx
    out: Dict[str, Any] = {
        "bw": None,
        "bw_raw": None,
        "channel": None,
        "cen_ch": None,
        "vht_bw": None,
        "is_160mhz": False,
    }
    if start_idx < 0:
        return out
    for ln in lines[start_idx + 1 :]:
        if re.search(r"\bwdev\([1-9]\)", ln):
            break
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
        self._lock = threading.RLock()
        self._last_check_ts: float = 0.0
        self._last_enforce_ts: float = 0.0
        self._last_uptime: Optional[int] = self._load_persisted_uptime()
        self.last_driver_5g: Dict[str, Any] = {}
        self.reapplied_count: int = 0
        self.last_reapplied_at: Optional[float] = None
        self.last_reapply_reason: str = ""

    def _load_persisted_uptime(self) -> Optional[int]:
        if not self.db:
            return None
        raw = self.db.get_settings().get("last_router_uptime", "")
        return int(raw) if raw.isdigit() else None

    def get_guard_status(self) -> Dict[str, Any]:
        with self._lock:
            s = self.db.get_settings() if self.db else {}
            return {
                "enabled": s.get("wifi_160_enforce") == "1",
                "channel": int(s.get("wifi_160_channel") or 36),
                "driver_5g": dict(self.last_driver_5g),
                "reapplied_count": self.reapplied_count,
                "last_reapplied_at": self.last_reapplied_at,
                "last_reapply_reason": self.last_reapply_reason,
                "cooldown_remaining": max(0, int(95 - (time.time() - self._last_enforce_ts)))
                if self._last_enforce_ts
                else 0,
            }

    def set_160_guard(self, enabled: bool, channel: Optional[int] = None) -> Dict[str, Any]:
        with self._lock:
            if self.db:
                upd = {"wifi_160_enforce": "1" if enabled else "0"}
                if channel is not None:
                    ch = int(channel)
                    if ch not in VALID_160_CHANNELS:
                        raise ValueError(f"Canal 160 MHz inválido: {ch}. Use um de: {VALID_160_CHANNELS}.")
                    upd["wifi_160_channel"] = str(ch)
                self.db.set_settings(upd)
            return self.get_guard_status()

    def read_driver_5g(self) -> Dict[str, Any]:
        with self._lock:
            # `iwpriv rai0 show devinfo` emite wdev(0)..wdev(7) (~200+ linhas): tail -n 500 garante wdev(0) completo!
            mark = f"NXDEV_{uuid.uuid4().hex[:6]}"
            raw = self.ssh.run_shell(
                f'echo "{mark}" > /dev/kmsg 2>/dev/null || true; '
                f'/usr/sbin/iwpriv rai0 show devinfo >/dev/null 2>&1; '
                f'dmesg | tail -n 500',
                timeout=10.0,
                retry=True,
            )
            if mark in raw:
                raw = raw.rsplit(mark, 1)[-1]
            info = parse_devinfo_5g(raw)
            self.last_driver_5g = info
            return info

    def apply_160mhz_live(self, channel: int = 36, enable_guard: bool = True, reason: str = "manual") -> Dict[str, Any]:
        with self._lock:
            ch = int(channel)
            if ch not in VALID_160_CHANNELS:
                raise ValueError(
                    f"Canal {ch} não suporta bloco contíguo de 160 MHz (válidos: 36..64 ou 100..128)."
                )
            out = self.ssh.run_shell(
                f"/usr/sbin/iwpriv rai0 set HtBw=1 2>&1; "
                f"/usr/sbin/iwpriv rai0 set VhtBw=2 2>&1; "
                f"/usr/sbin/iwpriv rai0 set Channel={ch} 2>&1",
                timeout=12.0,
            )
            out_clean = out.strip()
            if re.search(r"Invalid|not found|No such device|failed", out_clean, re.I):
                raise RuntimeError(f"iwpriv rejeitou configuração 160 MHz: {out_clean}")

            if enable_guard:
                self.set_160_guard(True, ch)
            self._last_enforce_ts = time.time()
            self._last_check_ts = self._last_enforce_ts

            # Tenta reler o driver real; se falhar durante troca de canal/CAC, usa estado esperado
            try:
                verified = self.read_driver_5g()
                if verified.get("bw_raw"):
                    self.last_driver_5g = verified
                else:
                    self.last_driver_5g = {
                        "bw": "160MHz",
                        "bw_raw": "20/40/80/160C",
                        "channel": ch,
                        "cen_ch": 114 if ch >= 100 else 50,
                        "vht_bw": 2,
                        "is_160mhz": True,
                    }
            except Exception:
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
                "driver_5g": dict(self.last_driver_5g),
                "guard": self.get_guard_status(),
                "output": out_clean or "OK",
            }

    def check_and_enforce_160mhz(self, router_uptime: Optional[int] = None) -> Dict[str, Any]:
        """Verifica periodicamente (ou após reboot) se rai0 caiu para 80 MHz e reenforça 160 MHz."""
        with self._lock:
            now = time.time()
            s = self.db.get_settings() if self.db else {}
            enabled = s.get("wifi_160_enforce") == "1"
            target_ch = int(s.get("wifi_160_channel") or 36)
            if target_ch not in VALID_160_CHANNELS:
                target_ch = 36

            reboot_detected = False
            if router_uptime is not None:
                if self._last_uptime is not None and router_uptime < self._last_uptime:
                    reboot_detected = True
                self._last_uptime = router_uptime

            if not enabled:
                return self.get_guard_status()

            # Cooldown de 95s após aplicar 160 MHz para nunca interromper o CAC DFS de 65s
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
            except Exception as exc:
                logger.debug("check_and_enforce_160mhz ignorou erro transitório: %s", exc)
            return self.get_guard_status()

    def get_full_state(self) -> Dict[str, Any]:
        with self._lock:
            errors: Dict[str, str] = {}
            radios: List[Dict[str, Any]] = []
            adt_list: List[Dict[str, Any]] = []
            ssids: List[Dict[str, Any]] = []
            clients: List[Dict[str, Any]] = []

            for key, oid, target in (
                ("radios", "DEV2_WIFI_RADIO", "radios"),
                ("adt", "DEV2_ADT_WIFI_COMMON", "adt"),
                ("ssids", "DEV2_WIFI_SSID", "ssids"),
                ("clients", "DEV2_WIFI_ASSOC_DEV", "clients"),
            ):
                try:
                    data = self.api.dm(oid, "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
                    if isinstance(data, list):
                        if target == "radios":
                            radios = data
                        elif target == "adt":
                            adt_list = data
                        elif target == "ssids":
                            ssids = data
                        else:
                            clients = data
                except Exception as exc:
                    errors[key] = str(exc)

            mark = f"NXDEV_{uuid.uuid4().hex[:6]}"
            shell = (
                'echo "__W_RA0__"; /usr/sbin/iwpriv ra0 stat 2>&1; '
                'echo "__W_RAI0__"; /usr/sbin/iwpriv rai0 stat 2>&1; '
                'echo "__W_MAC0__"; /usr/sbin/iwpriv ra0 get_mac_table 2>&1; '
                'echo "__W_MAC1__"; /usr/sbin/iwpriv rai0 get_mac_table 2>&1; '
                f'echo "__W_DEV5__"; echo "{mark}" > /dev/kmsg 2>/dev/null || true; '
                '/usr/sbin/iwpriv rai0 show devinfo >/dev/null 2>&1; dmesg | tail -n 500; '
                'echo "__W_END__"'
            )
            raw = self.ssh.run_shell(shell, timeout=15.0, retry=True)

            def sec(k: str) -> str:
                m = re.search(rf"__W_{k}__\s*(.*?)(?=__W_[A-Z0-9]+__|$)", raw, re.S)
                return m.group(1).strip() if m else ""

            stats = {
                "ra0": parse_iwpriv_stat(sec("RA0")),
                "rai0": parse_iwpriv_stat(sec("RAI0")),
            }
            dev5_raw = sec("DEV5")
            if mark in dev5_raw:
                dev5_raw = dev5_raw.rsplit(mark, 1)[-1]
            driver_5g = parse_devinfo_5g(dev5_raw)
            self.last_driver_5g = driver_5g

            # Sincroniza estado real de DEV2_ADT_WIFI_COMMON
            _sync_radios_from_adt(radios, adt_list)
            adt_by_band = {a.get("band"): a for a in adt_list}

            primary_networks: Dict[str, Dict[str, Any]] = {}
            for nm, band in (("ra0", "2.4GHz"), ("rai0", "5GHz")):
                a = adt_by_band.get(band)
                if a:
                    # Nunca expor primaryPSK em texto puro no JSON!
                    primary_networks[nm] = {
                        "iface": nm,
                        "stack": a.get("stack"),
                        "ssid": a.get("primarySSID", ""),
                        "enable": a.get("primaryEnable", "1"),
                        "hidden": a.get("primarySSIDAdvertise") == "0",
                        "isolation": a.get("primaryIsolationEnable") == "1",
                        "mode_enabled": a.get("primaryModeEnabled", "WPA2-WPA3-Personal"),
                        "encryption": a.get("primaryWPAWPA2EncryptionMode", "AES"),
                        "has_password": bool(a.get("primaryPSK")),
                        "password": "",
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
                "errors": errors,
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
        with self._lock:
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
                ssid_bytes = len(ssid.encode("utf-8"))
                if not (1 <= ssid_bytes <= 32):
                    raise ValueError("SSID deve ter entre 1 e 32 bytes (UTF-8).")

            adt_stack = "1,0,0,0,0,0" if iface == "ra0" else "2,0,0,0,0,0"
            if password is not None and password != "" and mode_enabled != "None":
                pw_bytes = len(password.encode("utf-8"))
                is_raw_hex_psk = len(password) == 64 and bool(re.fullmatch(r"[0-9a-fA-F]{64}", password))
                if not is_raw_hex_psk and not (8 <= pw_bytes <= 63):
                    raise ValueError("Senha Wi-Fi deve ter entre 8 e 63 bytes UTF-8 (ou 64 dígitos hex PSK).")
            elif mode_enabled is not None and mode_enabled != "None" and (password is None or password == ""):
                # Se estiver mudando de rede aberta ('None') para WPA sem senha prévia, exige senha
                try:
                    cur = self.api.dm("DEV2_ADT_WIFI_COMMON", "go", {"stack": adt_stack}).get("data", {})
                    if not cur.get("primaryPSK"):
                        raise ValueError("Informe uma senha Wi-Fi (8–63 bytes) ao ativar criptografia WPA2/WPA3.")
                except ValueError:
                    raise
                except Exception:
                    pass

            payload: Dict[str, Any] = {"stack": adt_stack}
            if ssid is not None:
                payload["primarySSID"] = ssid
            if hidden is not None:
                payload["primarySSIDAdvertise"] = "0" if hidden else "1"
            if isolation is not None:
                payload["primaryIsolationEnable"] = "1" if isolation else "0"
            if mode_enabled is not None:
                payload["primaryModeEnabled"] = mode_enabled
                if mode_enabled != "None":
                    payload["primaryWPAWPA2EncryptionMode"] = "AES"
            if password is not None and password != "" and mode_enabled != "None":
                payload["primaryPSK"] = password

            res = self.api.dm("DEV2_ADT_WIFI_COMMON", "so", payload)
            ok_tr181 = bool(res.get("success") or res.get("errorcode") == 0)
            if ok_tr181 and iface == "rai0" and self.db and self.db.get_settings().get("wifi_160_enforce") == "1":
                ch = int(self.db.get_settings().get("wifi_160_channel") or 36)
                time.sleep(1.5)
                try:
                    self.apply_160mhz_live(channel=ch, enable_guard=True, reason="ssid_update")
                    res["reapplied_160mhz"] = True
                except Exception as exc:
                    res["reapplied_160mhz"] = False
                    res["reapply_160_warning"] = str(exc)
            return res

    def update_radio_tr181(self, stack: str, updates: Dict[str, Any]) -> Dict[str, Any]:
        with self._lock:
            want_160 = str(updates.get("operatingChannelBandwidth", "")).upper() == "160MHZ"
            # Identifica 5 GHz via objeto real quando disponível (fallback para stack)
            is_5g = stack.startswith("2,")
            try:
                cur_adt = self.api.dm("DEV2_ADT_WIFI_COMMON", "go", {"stack": stack}).get("data", {})
                if cur_adt.get("band"):
                    is_5g = cur_adt.get("band") == "5GHz"
            except Exception:
                pass

            std_map = {
                "b,g,n,ax": "bgnax",
                "b,g,n": "bgn",
                "g,n": "gn",
                "b,g": "bg",
                "a,n,ac,ax": "anacax",
                "a,n,ac": "anac",
                "a,n": "an",
                "n,ac": "nac",
            }
            adt_payload: Dict[str, Any] = {"stack": stack}
            if "enable" in updates and updates["enable"] is not None:
                adt_payload["primaryEnable"] = str(updates["enable"])
            if "autoChannelEnable" in updates and updates["autoChannelEnable"] is not None:
                adt_payload["autoChannel"] = str(updates["autoChannelEnable"])
            if "channel" in updates and updates["channel"] is not None:
                adt_payload["channel"] = str(updates["channel"])
            if "operatingChannelBandwidth" in updates and updates["operatingChannelBandwidth"] is not None:
                adt_payload["bandwidth"] = "80MHz" if want_160 else str(updates["operatingChannelBandwidth"])
            if "transmitPower" in updates and updates["transmitPower"] is not None:
                adt_payload["transmitPower"] = str(updates["transmitPower"])
            if "operatingStandards" in updates and updates["operatingStandards"] is not None:
                sval = str(updates["operatingStandards"])
                adt_payload["standard"] = std_map.get(sval, sval)
            if "regulatoryDomain" in updates and updates["regulatoryDomain"] is not None:
                adt_payload["regulatoryDomain"] = str(updates["regulatoryDomain"])
            if "beaconPeriod" in updates and updates["beaconPeriod"] is not None:
                adt_payload["beaconInterval"] = str(updates["beaconPeriod"])
            if "DTIMPeriod" in updates and updates["DTIMPeriod"] is not None:
                adt_payload["DTIMPeriod"] = str(updates["DTIMPeriod"])
            if "RTSThreshold" in updates and updates["RTSThreshold"] is not None:
                adt_payload["RTSThreshold"] = str(updates["RTSThreshold"])
            if "ATFEnable" in updates and updates["ATFEnable"] is not None:
                adt_payload["primaryATFEnable"] = str(updates["ATFEnable"])

            # Se estiver desligando o rádio, garante que Band Steering não bloqueie o desligamento
            if str(adt_payload.get("primaryEnable")) == "0":
                try:
                    self.api.dm("DEV2_WIFI_BANDSTEERING", "so", {"stack": "0,0,0,0,0,0", "enable": "0"})
                except Exception:
                    pass
                res = self.api.dm("DEV2_ADT_WIFI_COMMON", "so", {"stack": stack, "primaryEnable": "0"})
                if is_5g and (res.get("success") or res.get("errorcode") == 0):
                    self.set_160_guard(False)
                    res["guard_160"] = self.get_guard_status()
                return res

            if want_160 and is_5g:
                try:
                    ch_req = int(adt_payload.get("channel") or 36)
                except Exception:
                    raise ValueError(f"Canal inválido para 160 MHz: {adt_payload.get('channel')}")
                if ch_req not in VALID_160_CHANNELS:
                    raise ValueError(
                        f"Canal {ch_req} não suporta 160 MHz contíguo. Escolha um canal entre 36–64 ou 100–128."
                    )
                adt_payload["channel"] = str(ch_req)
                adt_payload["autoChannel"] = "0"
                res = self.api.dm("DEV2_ADT_WIFI_COMMON", "so", adt_payload)
                ok_tr = bool(res.get("success") or res.get("errorcode") == 0)
                if not ok_tr:
                    return res
                if "IEEE80211hEnabled" in updates and updates["IEEE80211hEnabled"] is not None:
                    try:
                        self.api.dm(
                            "DEV2_WIFI_RADIO",
                            "so",
                            {"stack": stack, "IEEE80211hEnabled": str(updates["IEEE80211hEnabled"])},
                        )
                    except Exception as exc:
                        res["dfs_warning"] = str(exc)
                time.sleep(1.5)
                try:
                    self.apply_160mhz_live(channel=ch_req, enable_guard=True, reason="manual")
                    res["bypass_160mhz"] = True
                    res["channel_160"] = ch_req
                    res["cen_ch_160"] = 114 if ch_req >= 100 else 50
                except Exception as exc:
                    res["bypass_160mhz"] = False
                    res["bypass_160_warning"] = str(exc)
                res["guard_160"] = self.get_guard_status()
                return res

            res = self.api.dm("DEV2_ADT_WIFI_COMMON", "so", adt_payload)
            ok_tr = bool(res.get("success") or res.get("errorcode") == 0)
            if ok_tr and is_5g and "operatingChannelBandwidth" in updates:
                self.set_160_guard(False)
                res["guard_160"] = self.get_guard_status()
            if ok_tr and is_5g and "IEEE80211hEnabled" in updates and updates["IEEE80211hEnabled"] is not None:
                try:
                    self.api.dm(
                        "DEV2_WIFI_RADIO",
                        "so",
                        {"stack": stack, "IEEE80211hEnabled": str(updates["IEEE80211hEnabled"])},
                    )
                except Exception as exc:
                    res["dfs_warning"] = str(exc)
            return res

    def iwpriv_set(self, iface: str, param: str, value: str) -> Dict[str, Any]:
        if iface not in ALLOWED_IFACES:
            raise ValueError(f"Interface Wi-Fi inválida: {iface}")
        raw_p = (param or "").strip()
        if not re.fullmatch(r"[A-Za-z0-9_]{1,64}", raw_p):
            raise ValueError(f"Parâmetro iwpriv inválido: '{param}'")
        raw_v = str(value).strip()
        if not raw_v or any(c in raw_v for c in ("\r", "\n", "\x00")):
            raise ValueError("Valor iwpriv vazio ou com caracteres de controle.")
        if not re.fullmatch(r"[A-Za-z0-9_:.,/=+ -]{1,128}", raw_v):
            raise ValueError(f"Valor iwpriv contém caracteres inválidos: '{value}'")
        arg = shlex.quote(f"{raw_p}={raw_v}")
        cmd = f"/usr/sbin/iwpriv {iface} set {arg}"
        out = self.ssh.run_shell(f"{cmd} 2>&1", timeout=10.0)
        out_clean = out.strip()
        ok = not bool(re.search(r"Invalid|not found|No such device|Error|failed", out_clean, re.I))
        return {"ok": ok, "cmd": f"/usr/sbin/iwpriv {iface} set {raw_p}={raw_v}", "output": out_clean or "OK"}

    def site_survey(self, iface: str) -> Dict[str, Any]:
        if iface not in ALLOWED_IFACES:
            raise ValueError(f"Interface Wi-Fi inválida: {iface}")
        dwell = 3 if iface == "rai0" else 2
        raw = self.ssh.run_shell(
            f"/usr/sbin/iwpriv {iface} set SiteSurvey=1 2>&1; sleep {dwell}; /usr/sbin/iwpriv {iface} get_site_survey 2>&1",
            timeout=18.0,
            retry=True,
        )
        nets = parse_site_survey(raw)
        ch_counts: Dict[int, int] = {}
        for n in nets:
            ch_counts[n["channel"]] = ch_counts.get(n["channel"], 0) + 1
        return {"iface": iface, "count": len(nets), "networks": nets, "channel_counts": ch_counts, "raw": raw}
