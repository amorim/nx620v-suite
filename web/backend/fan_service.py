"""
Controle da ventoinha (Cooler) do TP-Link NX620v:
- 4 marchas reais via /proc/tp_led (FAN0/FAN1/FAN2):
    Gear 0 = OFF   (FAN0=1)
    Gear 1 = LOW   (FAN0=0, FAN1=1, FAN2=0)
    Gear 2 = MID   (FAN0=0, FAN1=0, FAN2=1)
    Gear 3 = TURBO (FAN0=0, FAN1=0, FAN2=0)
- Tacômetro de RPM real via /lib/modules/fan_speed.ko + /proc/fan-speed/*/speed
- Modos:
    * 'manual' : pausa /bin/thermal_engine e fixa a marcha escolhida (0..3)
    * 'curve'  : pausa /bin/thermal_engine e aplica curva térmica customizada com histerese
    * 'factory': retoma /bin/thermal_engine (controle de fábrica)
"""

from __future__ import annotations

import re
import threading
import time
from typing import Any, Dict, Optional

from .db import AppDatabase
from .ssh_session import PersistentSSHBridge

GEAR_META = {
    0: {"name": "OFF", "pct": 0},
    1: {"name": "LOW", "pct": 35},
    2: {"name": "MID", "pct": 70},
    3: {"name": "TURBO", "pct": 100},
}


class FanService:
    def __init__(self, ssh: PersistentSSHBridge, db: AppDatabase):
        self.ssh = ssh
        self.db = db
        self._lock = threading.RLock()
        self._tach_inited = False
        self.last_gear: int = 0
        self.last_rpm: Optional[int] = None
        self.last_peak_temp: Optional[float] = None
        self.last_peak_sensor: str = ""
        self._last_uptime: Optional[int] = None
        self.config = self._load_cfg()

    def _load_cfg(self) -> Dict[str, Any]:
        s = self.db.get_settings()
        return {
            "mode": s.get("fan_mode", "curve"),  # manual | curve | factory
            "manual_gear": int(s.get("fan_manual_gear", "3") or 3),
            "temp_low": float(s.get("fan_temp_low", "55") or 55),
            "temp_mid": float(s.get("fan_temp_mid", "65") or 65),
            "temp_turbo": float(s.get("fan_temp_turbo", "72") or 72),
            "hysteresis": float(s.get("fan_hysteresis", "3") or 3),
            "boot_reapply": s.get("fan_boot_reapply", "0") == "1",
        }

    def set_boot_reapply(self, enabled: bool) -> Dict[str, Any]:
        with self._lock:
            self.db.set_settings({"fan_boot_reapply": "1" if enabled else "0"})
            self.config["boot_reapply"] = bool(enabled)
            return self.get_status()

    def _save_cfg(self) -> None:
        self.db.set_settings(
            {
                "fan_mode": self.config["mode"],
                "fan_manual_gear": str(self.config["manual_gear"]),
                "fan_temp_low": str(self.config["temp_low"]),
                "fan_temp_mid": str(self.config["temp_mid"]),
                "fan_temp_turbo": str(self.config["temp_turbo"]),
                "fan_hysteresis": str(self.config["hysteresis"]),
            }
        )

    def ensure_tachometer(self) -> None:
        if self._tach_inited:
            return
        cmd = (
            "insmod /lib/modules/fan_speed.ko 2>/dev/null || true; "
            "echo pullsel 11 1 > /sys/devices/platform/10005000.pinctrl/mt_gpio 2>/dev/null || true; "
            "for f in /proc/fan-speed/*; do [ -e \"$f/switch\" ] && echo 1 > \"$f/switch\" 2>/dev/null; done"
        )
        try:
            self.ssh.run_shell(cmd, timeout=8.0)
            self._tach_inited = True
        except Exception:
            pass

    @staticmethod
    def parse_gear_from_tpled(raw: str) -> int:
        vals: Dict[str, int] = {}
        for ln in raw.splitlines():
            m = re.match(r"^(FAN[012])\s+\d+\s+\d+\s+\d+\s+\d+\s+(\d+)", ln.strip())
            if m:
                vals[m.group(1)] = int(m.group(2))
        if not vals:
            return 0
        if vals.get("FAN0", 1) == 1:
            return 0
        f1, f2 = vals.get("FAN1", 0), vals.get("FAN2", 0)
        if f1 == 1 and f2 == 0:
            return 1
        if f1 == 0 and f2 == 1:
            return 2
        return 3

    def _apply_gear_hw(self, gear: int, pause_thermal_engine: bool = True) -> None:
        gear = max(0, min(3, int(gear)))
        parts = []
        if pause_thermal_engine:
            parts.append("killall -STOP thermal_engine 2>/dev/null || true")
        parts.append(f"/lib/fan_speed set {gear}")
        self.ssh.run_shell("; ".join(parts), timeout=8.0)
        self.last_gear = gear

    def set_mode(
        self,
        mode: str,
        manual_gear: Optional[int] = None,
        temp_low: Optional[float] = None,
        temp_mid: Optional[float] = None,
        temp_turbo: Optional[float] = None,
        hysteresis: Optional[float] = None,
    ) -> Dict[str, Any]:
        with self._lock:
            self.config = self._load_cfg()
            if mode not in ("manual", "curve", "factory"):
                raise ValueError("Modo inválido (use manual, curve ou factory).")
            self.config["mode"] = mode
            if manual_gear is not None:
                self.config["manual_gear"] = max(0, min(3, int(manual_gear)))
            if temp_low is not None:
                self.config["temp_low"] = float(temp_low)
            if temp_mid is not None:
                self.config["temp_mid"] = float(temp_mid)
            if temp_turbo is not None:
                self.config["temp_turbo"] = float(temp_turbo)
            if hysteresis is not None:
                self.config["hysteresis"] = max(0.5, min(10.0, float(hysteresis)))
            self._save_cfg()

            self.ensure_tachometer()
            if mode == "factory":
                self.ssh.run_shell("killall -CONT thermal_engine 2>/dev/null || true", timeout=8.0)
            elif mode == "manual":
                self._apply_gear_hw(self.config["manual_gear"], pause_thermal_engine=True)
            elif mode == "curve":
                self.ssh.run_shell("killall -STOP thermal_engine 2>/dev/null || true", timeout=8.0)
                if self.last_peak_temp is not None:
                    target = self._compute_curve_gear(self.last_peak_temp, self.last_gear)
                    self._apply_gear_hw(target, pause_thermal_engine=True)
            return self.get_status()

    def _compute_curve_gear(self, temp: float, current_gear: int) -> int:
        lo = self.config["temp_low"]
        mid = self.config["temp_mid"]
        hi = self.config["temp_turbo"]
        h = self.config["hysteresis"]
        # Subida imediata ao cruzar threshold; descida com histerese
        if temp >= hi:
            return 3
        if temp >= mid:
            return 3 if (current_gear == 3 and temp >= hi - h) else 2
        if temp >= lo:
            if current_gear >= 2 and temp >= mid - h:
                return 2
            return 1
        if current_gear >= 1 and temp >= lo - h:
            return 1
        return 0

    def evaluate_telemetry(
        self,
        thermals: Dict[str, Optional[float]],
        tpled_raw: str = "",
        rpm_raw: str = "",
        router_uptime: Optional[int] = None,
    ) -> Dict[str, Any]:
        with self._lock:
            rebooted = False
            if router_uptime is not None:
                if self._last_uptime is not None and router_uptime < self._last_uptime:
                    rebooted = True
                self._last_uptime = router_uptime

            if rebooted and not self.config.get("boot_reapply", False) and self.config.get("mode") != "factory":
                self.config["mode"] = "factory"
                self._save_cfg()
                try:
                    self.ssh.run_shell("killall -CONT thermal_engine 2>/dev/null || true", timeout=8.0)
                except Exception:
                    pass

            self.ensure_tachometer()
            if tpled_raw:
                self.last_gear = self.parse_gear_from_tpled(tpled_raw)
            if rpm_raw:
                nums = re.findall(r"\b(\d+)\b", rpm_raw)
                if nums:
                    val = int(nums[-1])
                    self.last_rpm = val if val < 25000 else None

            # Calcula temperatura de pico entre SoC, PAs 4G/5G e Wi-Fi
            peak_t: Optional[float] = None
            peak_k = ""
            for k in ("soc_max", "nrpa_ntc", "ltepa_ntc", "md_5g", "md_4g", "wifi_2g", "wifi_5g"):
                v = thermals.get(k)
                if v is not None and (peak_t is None or v > peak_t):
                    peak_t = v
                    peak_k = k
            self.last_peak_temp = peak_t
            self.last_peak_sensor = peak_k

            if self.config["mode"] == "curve" and peak_t is not None:
                desired = self._compute_curve_gear(peak_t, self.last_gear)
                if desired != self.last_gear:
                    try:
                        self._apply_gear_hw(desired, pause_thermal_engine=True)
                    except Exception:
                        pass
            elif self.config["mode"] == "manual":
                desired = self.config["manual_gear"]
                if desired != self.last_gear:
                    try:
                        self._apply_gear_hw(desired, pause_thermal_engine=True)
                    except Exception:
                        pass

            return self.get_status()

    def get_status(self) -> Dict[str, Any]:
        meta = GEAR_META.get(self.last_gear, GEAR_META[0])
        return {
            "mode": self.config["mode"],
            "gear": self.last_gear,
            "gear_name": meta["name"],
            "pct": meta["pct"],
            "rpm": self.last_rpm,
            "peak_temp": self.last_peak_temp,
            "peak_sensor": self.last_peak_sensor,
            "boot_reapply": bool(self.config.get("boot_reapply", False)),
            "config": dict(self.config),
        }
