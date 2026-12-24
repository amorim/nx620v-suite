"""
Modo Starlink Direct-to-Cell (D2D) — Caçador de Satélite + Turbo Attach.

Remedies para o problema de subida lenta de sessão de dados em passagens LEO:
  1. Isolamento total de RF: 4G Only + Banda B7 exclusiva + EARFCN 3425 sem PCI (mode 3)
  2. Pausa do mobiledog para evitar reboot durante janelas sem satélite
  3. IMS/VoLTE desligado + AT+CEMODE=0 (PS-only, sem CS fallback)
  4. Initial Attach APN em IPv4-only (pdp_type=1) para o Default Bearer nascer já com IP no Attach
  5. Opção de PLMN forçado (72435) vs Auto (AT+COPS)
  6. Fast PDN Dialer reativo a eventos `ubus` (`ril.unsol.nw.data`) e keepalive leve opcional
  7. Detecção automática de satélite conectado + registro completo de passagens no SQLite
"""

from __future__ import annotations

import threading
import time
from typing import Any, Dict, List, Optional

from .db import AppDatabase
from .modem_service import ModemService


class StarlinkHunterService:
    def __init__(self, modem: ModemService, db: AppDatabase):
        self.modem = modem
        self.db = db
        self._lock = threading.RLock()
        self.active: bool = False
        self.satellite_detected: bool = False
        self.satellite_has_ip: bool = False
        self.started_at: Optional[float] = None
        self.previous_state: Dict[str, Any] = {}
        self.current_pass_id: Optional[int] = None
        self.current_pass_started: Optional[float] = None
        self.current_pcis: List[int] = []
        self.current_cell_ids: List[str] = []
        self.best_rsrp: Optional[float] = None
        self.best_sinr: Optional[float] = None
        self.last_fast_pdn_ts: float = 0.0
        self.last_keepalive_ts: float = 0.0
        self.last_actions_log: List[Dict[str, Any]] = []
        self.config: Dict[str, Any] = self._load_cfg()

    def _load_cfg(self) -> Dict[str, Any]:
        s = self.db.get_settings()
        return {
            "earfcn": int(s.get("starlink_earfcn", "3425") or 3425),
            "plmn": s.get("starlink_plmn", "72435") or "72435",
            "apn": s.get("starlink_apn", "zap.vivo.com.br") or "zap.vivo.com.br",
            "ipv4_only": s.get("starlink_ipv4_only", "1") == "1",
            "force_plmn": s.get("starlink_force_plmn", "0") == "1",
            "fast_pdn": s.get("starlink_fast_pdn", "1") == "1",
            "pause_mobiledog": s.get("starlink_pause_mobiledog", "1") == "1",
            "keepalive": s.get("starlink_keepalive", "1") == "1",
        }

    def _log(self, msg: str) -> None:
        self.last_actions_log.append({"ts": time.time(), "msg": msg})
        if len(self.last_actions_log) > 60:
            self.last_actions_log = self.last_actions_log[-60:]

    def activate(self, overrides: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
        with self._lock:
            self.config = self._load_cfg()
            if overrides:
                self.config.update(overrides)
                self.db.set_settings(
                    {
                        "starlink_earfcn": self.config["earfcn"],
                        "starlink_plmn": self.config["plmn"],
                        "starlink_apn": self.config["apn"],
                        "starlink_ipv4_only": "1" if self.config["ipv4_only"] else "0",
                        "starlink_force_plmn": "1" if self.config["force_plmn"] else "0",
                        "starlink_fast_pdn": "1" if self.config["fast_pdn"] else "0",
                        "starlink_pause_mobiledog": "1" if self.config["pause_mobiledog"] else "0",
                        "starlink_keepalive": "1" if self.config["keepalive"] else "0",
                    }
                )

            # Salva estado anterior para restauração 1-clique
            try:
                cur = self.modem.collect_telemetry(include_web=False, include_extra_rf=False)
                self.previous_state = {
                    "rat_pref": cur.get("rat_pref"),
                    "bands": cur.get("bands"),
                }
            except Exception:
                self.previous_state = {"rat_pref": 15}

            steps: List[Dict[str, Any]] = []
            earfcn = int(self.config["earfcn"])

            # 1. Pausa mobiledog para não reiniciar sem sinal
            if self.config["pause_mobiledog"]:
                r_md = self.modem.control_mobiledog("pause")
                steps.append({"step": "pause_mobiledog", "res": r_md})
                self._log("mobiledog pausado (SIGSTOP) — sem reboots durante busca de satélite")

            # 2. Garante IMS Off + PS-only (AT+CEMODE=0) + Roaming=1 + 4G Only
            self.modem.voice_action("ims_off")
            self.modem.ssh.run_shell("/usr/sbin/mobile_cli set_roam_switch 1 2>&1 || true")
            steps.append({"step": "ims_off_roaming_on", "res": "OK"})

            # 3. Opcional: Initial Attach APN em IPv4-only para IP nascer dentro do LTE Attach
            if self.config["ipv4_only"]:
                r_ia = self.modem.set_apn_ia(self.config["apn"], pdp_type=1, roaming_type=1)
                steps.append({"step": "apn_ia_ipv4", "res": r_ia.strip()})
                self._log(f"IA APN configurado IPv4-only: {self.config['apn']}")

            # 4. Isola Banda B7 + 4G Only + EARFCN 3425 SEM PCI (mode=3 idle+conectado)
            r_b = self.modem.lock_bands(lte=[7], cycle=False)
            steps.append({"step": "lock_band_b7", "res": r_b.get("resp")})

            r_l = self.modem.lock_earfcn(earfcn=earfcn, pci=None, rat=7, mode=3, rat_mode="4g", cycle=False)
            steps.append({"step": "lock_earfcn_no_pci", "res": r_l})
            self._log(f"Lock aplicado: 4G Only + B7 + EARFCN {earfcn} SEM PCI (mode=3)")

            # 5. PLMN manual (72435) ou automático + CEMODE=0 + ciclo de rádio CFUN 4->1
            plmn_cmd = f'AT+COPS=1,2,"{self.config["plmn"]}",7' if self.config["force_plmn"] else "AT+COPS=0"
            outs = self.modem.ssh.at_batch(
                ["AT+CEMODE=0", plmn_cmd, "AT+CFUN=4", "AT+CFUN=1", "AT+EMMCHLCK?"],
                sleep_after={2: 1.5},
            )
            steps.append({"step": "plmn_and_cfun_cycle", "cmd": plmn_cmd, "res": outs})
            self._log(f"Turbo Attach armado ({plmn_cmd}) — aguardando passagem de satélite no EARFCN {earfcn}...")

            self.active = True
            self.started_at = time.time()
            self.satellite_detected = False
            self.satellite_has_ip = False
            return {"active": True, "config": self.config, "steps": steps}

    def restore_normal(self, target_rat: str = "5g") -> Dict[str, Any]:
        with self._lock:
            self._finish_pass_if_open()
            self.active = False
            self.satellite_detected = False
            self.satellite_has_ip = False

            # Restaura IA APN para IPv4v6 (padrão Vivo)
            try:
                self.modem.set_apn_ia(self.config.get("apn", "zap.vivo.com.br"), pdp_type=3, roaming_type=3)
            except Exception:
                pass

            # Reativa mobiledog
            self.modem.control_mobiledog("resume")
            self.modem.control_mobiledog("start")

            # Destrava tudo, restaura bandas e RAT
            res = self.modem.unlock_all(target_rat=target_rat, restore_bands=True, cycle=True)
            self._log(f"Rede normal restaurada (RAT={target_rat}, mobiledog ativo, bandas de fábrica).")
            return {"active": False, "restored_rat": target_rat, "res": res}

    def _finish_pass_if_open(self) -> None:
        if self.current_pass_id is not None:
            self.db.update_starlink_pass(
                self.current_pass_id,
                pcis=self.current_pcis,
                cell_ids=self.current_cell_ids,
                best_rsrp=self.best_rsrp,
                best_sinr=self.best_sinr,
                got_ip=self.satellite_has_ip,
                ipv4="",
                attach_ms=None,
                ended=True,
            )
            self._log(f"Passagem Starlink #{self.current_pass_id} encerrada (PCIs vistos: {self.current_pcis}).")
            self.current_pass_id = None
            self.current_pass_started = None
            self.current_pcis = []
            self.current_cell_ids = []
            self.best_rsrp = None
            self.best_sinr = None

    def on_ubus_event(self, topic: str, raw_line: str) -> None:
        """Chamado em tempo real pelo UbusListenerThread: reage em milissegundos ao registro LTE."""
        if not self.active or not self.config.get("fast_pdn", True):
            return
        if topic == "ril.unsol.nw.data":
            now = time.time()
            if now - self.last_fast_pdn_ts > 3.0:
                self.last_fast_pdn_ts = now
                try:
                    out = self.modem.fast_trigger_pdn(self.config.get("apn", "zap.vivo.com.br"))
                    self._log(f"[Turbo PDN ubus] Disparado imediatamente em {topic}: {out.strip()[:90]}")
                except Exception as exc:
                    self._log(f"[Turbo PDN erro] {exc}")

    def process_telemetry(self, telemetry: Dict[str, Any]) -> Dict[str, Any]:
        """Analisa cada amostra de telemetria para detectar conexão Starlink D2D e logar passagens."""
        with self._lock:
            target_earfcn = int(self.config["earfcn"])
            target_plmn = str(self.config["plmn"])
            serving = telemetry.get("serving")
            cells = telemetry.get("cells") or []
            reg_4g = telemetry.get("reg_4g")
            ipv4 = telemetry.get("ipv4") or ""

            # Detecta satélite se qualquer célula estiver no EARFCN alvo (3425) ou PLMN 72435 ou CEREG 1/5 estando travado em 3425
            sat_cells = [
                c for c in cells
                if (c.get("arfcn") == target_earfcn) or (c.get("plmn") == target_plmn)
            ]
            lock_is_3425 = telemetry.get("lock", {}).get("enabled") and telemetry.get("lock", {}).get("earfcn") == target_earfcn
            registered = reg_4g in (1, 5)

            detected = bool(sat_cells) or (lock_is_3425 and registered)
            self.satellite_detected = detected
            self.satellite_has_ip = detected and bool(ipv4)

            if detected:
                primary = sat_cells[0] if sat_cells else (serving or {})
                pci = primary.get("pci")
                cid = primary.get("cell_id") or ""
                rsrp = primary.get("rsrp")
                sinr = primary.get("sinr")
                plmn = primary.get("plmn") or (target_plmn if lock_is_3425 else "")

                if self.current_pass_id is None:
                    self.current_pass_started = time.time()
                    self.current_pcis = [pci] if pci is not None else []
                    self.current_cell_ids = [cid] if cid else []
                    self.best_rsrp = rsrp
                    self.best_sinr = sinr
                    self.current_pass_id = self.db.create_starlink_pass(target_earfcn, plmn, pci, cid, rsrp, sinr)
                    self._log(f"SATÉLITE DETECTADO! Passagem #{self.current_pass_id} | EARFCN {target_earfcn} | PLMN {plmn} | PCI {pci} | RSRP {rsrp} dBm")
                else:
                    if pci is not None and pci not in self.current_pcis:
                        self.current_pcis.append(pci)
                        self._log(f"Handover de satélite detectado -> novo PCI {pci} (Passagem #{self.current_pass_id})")
                    if cid and cid not in self.current_cell_ids:
                        self.current_cell_ids.append(cid)
                    if rsrp is not None and (self.best_rsrp is None or rsrp > self.best_rsrp):
                        self.best_rsrp = rsrp
                    if sinr is not None and (self.best_sinr is None or sinr > self.best_sinr):
                        self.best_sinr = sinr

                    attach_ms = None
                    if ipv4 and self.current_pass_started:
                        attach_ms = int((time.time() - self.current_pass_started) * 1000)

                    self.db.update_starlink_pass(
                        self.current_pass_id,
                        pcis=self.current_pcis,
                        cell_ids=self.current_cell_ids,
                        best_rsrp=self.best_rsrp,
                        best_sinr=self.best_sinr,
                        got_ip=bool(ipv4),
                        ipv4=ipv4,
                        attach_ms=attach_ms,
                        ended=False,
                    )

                # Turbo PDN se registrou mas ainda sem IP
                if self.active and self.config.get("fast_pdn") and registered and not ipv4:
                    now = time.time()
                    if now - self.last_fast_pdn_ts > 4.0:
                        self.last_fast_pdn_ts = now
                        try:
                            out = self.modem.fast_trigger_pdn(self.config.get("apn", "zap.vivo.com.br"))
                            self._log(f"[Turbo PDN poll] Registrado sem IP -> forçando PDN: {out.strip()[:80]}")
                        except Exception:
                            pass

                # Keepalive leve para manter RRC CONNECTED enquanto o satélite está visível
                if self.active and self.config.get("keepalive") and ipv4:
                    now = time.time()
                    if now - self.last_keepalive_ts > 8.0:
                        self.last_keepalive_ts = now
                        try:
                            self.modem.ssh.run_shell("ping -c 1 -W 2 -I ccmni2 1.1.1.1 >/dev/null 2>&1 &", timeout=4.0)
                        except Exception:
                            pass
            else:
                if self.current_pass_id is not None:
                    self._finish_pass_if_open()

            return self.get_status()

    def get_status(self) -> Dict[str, Any]:
        return {
            "active": self.active,
            "satellite_detected": self.satellite_detected,
            "satellite_has_ip": self.satellite_has_ip,
            "started_at": self.started_at,
            "config": self.config,
            "current_pass_id": self.current_pass_id,
            "current_pcis": self.current_pcis,
            "best_rsrp": self.best_rsrp,
            "best_sinr": self.best_sinr,
            "actions_log": self.last_actions_log[-25:],
        }
