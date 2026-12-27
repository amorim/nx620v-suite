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

import json
import re
import shlex
import threading
import time
from typing import Any, Dict, List, Optional

from .db import AppDatabase
from .modem_service import ModemService, RAT_CODES
from .rf_calc import earfcn_to_info

_PLMN_RE = re.compile(r"^\d{5,6}$")
_IFACE_RE = re.compile(r"^[A-Za-z0-9_.-]{1,32}$")


class StarlinkHunterService:
    def __init__(self, modem: ModemService, db: AppDatabase):
        self.modem = modem
        self.db = db
        self._lock = threading.RLock()
        s = self.db.get_settings()
        self.active: bool = s.get("starlink_active", "0") == "1"
        self.satellite_detected: bool = False
        self.satellite_has_ip: bool = False
        self.started_at: Optional[float] = time.time() if self.active else None
        self.previous_state: Dict[str, Any] = {}
        self.current_pass_id: Optional[int] = None
        self.current_pass_started: Optional[float] = None
        self.current_pcis: List[int] = []
        self.current_cell_ids: List[str] = []
        self.best_rsrp: Optional[float] = None
        self.best_sinr: Optional[float] = None
        self.current_got_ip: bool = False
        self.current_ipv4: str = ""
        self.current_attach_ms: Optional[int] = None
        self.last_fast_pdn_ts: float = 0.0
        self.last_keepalive_ts: float = 0.0
        self.last_actions_log: List[Dict[str, Any]] = []
        self.config: Dict[str, Any] = self._load_cfg()

    def _load_cfg(self) -> Dict[str, Any]:
        s = self.db.get_settings()
        raw_earfcn = s.get("starlink_earfcn", "3425") or "3425"
        try:
            earfcn_val = int(raw_earfcn)
        except ValueError:
            earfcn_val = 3425
        return {
            "earfcn": earfcn_val,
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
            cfg = self._load_cfg()
            if overrides:
                cfg.update(overrides)

            # Valida parâmetros antes de persistir ou tocar no modem
            try:
                earfcn = int(cfg["earfcn"])
            except (TypeError, ValueError) as exc:
                raise ValueError(f"EARFCN inválido: {cfg.get('earfcn')}") from exc
            if not (0 <= earfcn <= 262143):
                raise ValueError(f"EARFCN fora da faixa válida (0-262143): {earfcn}")

            plmn = str(cfg.get("plmn") or "").strip()
            if not _PLMN_RE.fullmatch(plmn):
                raise ValueError(f"PLMN inválido: '{plmn}' (esperado 5 ou 6 dígitos, ex.: 72435).")

            apn = re.sub(r"[^a-zA-Z0-9._-]", "", str(cfg.get("apn") or "")).strip()
            if not apn:
                raise ValueError("APN inválida ou vazia.")

            cfg["earfcn"] = earfcn
            cfg["plmn"] = plmn
            cfg["apn"] = apn
            self.config = cfg

            if overrides:
                self.db.set_settings(
                    {
                        "starlink_earfcn": cfg["earfcn"],
                        "starlink_plmn": cfg["plmn"],
                        "starlink_apn": cfg["apn"],
                        "starlink_ipv4_only": "1" if cfg["ipv4_only"] else "0",
                        "starlink_force_plmn": "1" if cfg["force_plmn"] else "0",
                        "starlink_fast_pdn": "1" if cfg["fast_pdn"] else "0",
                        "starlink_pause_mobiledog": "1" if cfg["pause_mobiledog"] else "0",
                        "starlink_keepalive": "1" if cfg["keepalive"] else "0",
                    }
                )

            # Salva estado anterior (incl. CEMODE) para restauração 1-clique
            prev_cemode = 2
            try:
                cm_raw = self.modem.ssh.at("AT+CEMODE?", retry=True)
                m_cm = re.search(r"\+CEMODE:\s*(\d+)", cm_raw)
                if m_cm:
                    prev_cemode = int(m_cm.group(1))
            except Exception:
                pass
            try:
                cur = self.modem.collect_telemetry(include_web=False, include_extra_rf=False, include_at=True)
                self.previous_state = {
                    "rat_pref": cur.get("rat_pref"),
                    "bands": cur.get("bands"),
                    "cemode": prev_cemode,
                }
            except Exception:
                self.previous_state = {"rat_pref": 15, "cemode": prev_cemode}

            steps: List[Dict[str, Any]] = []

            # 1. Pausa mobiledog para não reiniciar sem sinal
            if cfg["pause_mobiledog"]:
                r_md = self.modem.control_mobiledog("pause")
                steps.append({"step": "pause_mobiledog", "res": r_md})
                self._log("mobiledog pausado (SIGSTOP) — sem reboots durante busca de satélite")

            # 2. Garante IMS Off + Roaming=1
            self.modem.voice_action("ims_off")
            self.modem.ssh.run_shell("/usr/sbin/mobile_cli set_roam_switch 1 2>&1 || true")
            steps.append({"step": "ims_off_roaming_on", "res": "OK"})

            # 3. Opcional: Initial Attach APN em IPv4-only para IP nascer dentro do LTE Attach
            if cfg["ipv4_only"]:
                r_ia = self.modem.set_apn_ia(apn, pdp_type=1, roaming_type=1)
                steps.append({"step": "apn_ia_ipv4", "res": r_ia.strip()})
                self._log(f"IA APN configurado IPv4-only: {apn}")

            # 4. Deriva banda LTE a partir do EARFCN (evita travar B7 em EARFCN de outra banda)
            band_info = earfcn_to_info(earfcn)
            target_band = band_info[0].band if band_info else (7 if earfcn == 3425 else None)
            if target_band is not None:
                r_b = self.modem.lock_bands(lte=[target_band], cycle=False)
                steps.append({"step": f"lock_band_b{target_band}", "res": r_b.get("resp")})
                band_lbl = f"B{target_band}"
            else:
                steps.append({"step": "lock_band_skipped", "res": f"EARFCN {earfcn} fora da tabela LTE; banda não travada"})
                band_lbl = "bandas atuais"

            r_l = self.modem.lock_earfcn(earfcn=earfcn, pci=None, rat=7, mode=3, rat_mode="4g", cycle=False)
            steps.append({"step": "lock_earfcn_no_pci", "res": r_l})
            self._log(f"Lock aplicado: 4G Only + {band_lbl} + EARFCN {earfcn} SEM PCI (mode=3)")

            # 5. PLMN manual ou automático + CEMODE=0 + ciclo de rádio CFUN 4->1
            plmn_cmd = f'AT+COPS=1,2,"{plmn}",7' if cfg["force_plmn"] else "AT+COPS=0"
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
            self.db.set_settings({"starlink_active": "1"})
            return {"active": True, "config": dict(self.config), "steps": steps}

    def restore_normal(self, target_rat: str = "5g") -> Dict[str, Any]:
        rat_key = (target_rat or "5g").strip().lower()
        if rat_key not in RAT_CODES:
            raise ValueError(f"RAT de restauração inválido: {target_rat}. Opções: {', '.join(sorted(RAT_CODES))}.")
        with self._lock:
            self._finish_pass_if_open()
            self.active = False
            self.satellite_detected = False
            self.satellite_has_ip = False
            self.db.set_settings({"starlink_active": "0"})

            # Restaura CEMODE anterior (padrão 2 = CS/PS mode 2)
            prev_cemode = self.previous_state.get("cemode", 2)
            if prev_cemode not in (0, 1, 2, 3):
                prev_cemode = 2
            try:
                self.modem.ssh.at(f"AT+CEMODE={prev_cemode}")
            except Exception:
                pass

            # Restaura IMS/VoLTE
            try:
                self.modem.voice_action("ims_on")
            except Exception:
                pass

            # Restaura IA APN para IPv4v6 (padrão operadora)
            try:
                self.modem.set_apn_ia(self.config.get("apn", "zap.vivo.com.br"), pdp_type=3, roaming_type=3)
            except Exception:
                pass

            # Reativa mobiledog
            self.modem.control_mobiledog("resume")
            self.modem.control_mobiledog("start")

            # Destrava tudo, restaura bandas e RAT
            res = self.modem.unlock_all(target_rat=rat_key, restore_bands=True, cycle=True)
            self._log(
                f"Rede normal restaurada (RAT={rat_key}, CEMODE={prev_cemode}, mobiledog ativo, bandas de fábrica)."
            )
            return {"active": False, "restored_rat": rat_key, "res": res}

    def deactivate_for_revert(self) -> None:
        """Desativa o modo Starlink de forma thread-safe durante Revert All."""
        with self._lock:
            self._finish_pass_if_open()
            self.active = False
            self.satellite_detected = False
            self.satellite_has_ip = False
            self.db.set_settings({"starlink_active": "0"})

    def _finish_pass_if_open(self) -> None:
        if self.current_pass_id is not None:
            self.db.update_starlink_pass(
                self.current_pass_id,
                pcis=self.current_pcis,
                cell_ids=self.current_cell_ids,
                best_rsrp=self.best_rsrp,
                best_sinr=self.best_sinr,
                got_ip=self.current_got_ip,
                ipv4=self.current_ipv4,
                attach_ms=self.current_attach_ms,
                ended=True,
            )
            self._log(
                f"Passagem Starlink #{self.current_pass_id} encerrada "
                f"(PCIs vistos: {self.current_pcis}, IP={self.current_ipv4 or 'não'})."
            )
            self.current_pass_id = None
            self.current_pass_started = None
            self.current_pcis = []
            self.current_cell_ids = []
            self.best_rsrp = None
            self.best_sinr = None
            self.current_got_ip = False
            self.current_ipv4 = ""
            self.current_attach_ms = None

    def _run_fast_pdn_async(self, topic: str, apn: str, ip_type: int) -> None:
        try:
            out = self.modem.fast_trigger_pdn(apn, ip_type=ip_type)
            with self._lock:
                self._log(f"[Turbo PDN ubus] Disparado em {topic}: {out.strip()[:90]}")
        except Exception as exc:
            with self._lock:
                self._log(f"[Turbo PDN erro] {exc}")

    def on_ubus_event(self, topic: str, raw_line: str) -> None:
        """Chamado em tempo real pelo UbusListenerThread: reage em milissegundos sem bloquear a thread ubus."""
        if topic != "ril.unsol.nw.data":
            return
        # Ignora eventos explícitos de desconexão/queda para evitar loops em desattach
        lower_raw = (raw_line or "").lower()
        try:
            brace_idx = raw_line.find("{")
            if brace_idx >= 0:
                payload = json.loads(raw_line[brace_idx:])
                if isinstance(payload, dict):
                    st = payload.get("state", payload.get("status", payload.get("active")))
                    if st in (0, False, "0", "disconnected", "inactive", "down"):
                        return
        except Exception:
            if "disconnect" in lower_raw and "reconnect" not in lower_raw:
                return

        with self._lock:
            if not self.active or not self.config.get("fast_pdn", True):
                return
            now = time.time()
            if now - self.last_fast_pdn_ts <= 3.0:
                return
            self.last_fast_pdn_ts = now
            apn = self.config.get("apn", "zap.vivo.com.br")
            ip_type = 1 if self.config.get("ipv4_only", True) else 3

        threading.Thread(
            target=self._run_fast_pdn_async,
            args=(topic, apn, ip_type),
            daemon=True,
            name="starlink-fast-pdn",
        ).start()

    def process_telemetry(self, telemetry: Dict[str, Any]) -> Dict[str, Any]:
        """Analisa cada amostra de telemetria para detectar conexão Starlink D2D e logar passagens."""
        with self._lock:
            target_earfcn = int(self.config["earfcn"])
            target_plmn = str(self.config["plmn"])
            serving = telemetry.get("serving")
            cells = telemetry.get("cells") or []
            reg_4g = telemetry.get("reg_4g")
            ipv4 = telemetry.get("ipv4") or ""

            # Quando o modo Starlink D2D está desligado, evita falsos positivos em vizinhas terrestres B7 (EARFCN 3425):
            # fora do modo ativo, só sinaliza se a célula SERVIDORA tiver explicitamente o PLMN Starlink (ex.: 72435).
            if not self.active:
                sat_cells = [
                    c
                    for c in cells
                    if c.get("is_serving")
                    and (c.get("rat") in (7, 13, None))
                    and bool(target_plmn)
                    and (c.get("plmn") == target_plmn)
                ]
            else:
                sat_cells = [
                    c
                    for c in cells
                    if c.get("is_serving")
                    and (c.get("rat") in (7, 13, None))
                    and ((c.get("arfcn") == target_earfcn) or (bool(target_plmn) and c.get("plmn") == target_plmn))
                ]
            sat_cells.sort(key=lambda c: 0 if c.get("is_serving") else 1)

            lock_info = telemetry.get("lock") or {}
            lock_is_target = self.active and bool(lock_info.get("enabled")) and lock_info.get("earfcn") == target_earfcn
            registered = reg_4g in (1, 5)

            detected = bool(sat_cells) or (lock_is_target and registered)
            self.satellite_detected = detected
            self.satellite_has_ip = detected and bool(ipv4)

            if detected:
                primary = sat_cells[0] if sat_cells else (serving or {})
                pci = primary.get("pci")
                cid = primary.get("cell_id") or ""
                rsrp = primary.get("rsrp")
                sinr = primary.get("sinr")
                plmn = primary.get("plmn") or (target_plmn if lock_is_target else "")

                if self.current_pass_id is None:
                    self.current_pass_started = time.time()
                    self.current_pcis = [pci] if pci is not None else []
                    self.current_cell_ids = [cid] if cid else []
                    self.best_rsrp = rsrp
                    self.best_sinr = sinr
                    self.current_got_ip = bool(ipv4)
                    self.current_ipv4 = ipv4
                    self.current_attach_ms = 0 if ipv4 else None
                    self.current_pass_id = self.db.create_starlink_pass(target_earfcn, plmn, pci, cid, rsrp, sinr)
                    if ipv4:
                        self.db.update_starlink_pass(
                            self.current_pass_id,
                            pcis=self.current_pcis,
                            cell_ids=self.current_cell_ids,
                            best_rsrp=self.best_rsrp,
                            best_sinr=self.best_sinr,
                            got_ip=True,
                            ipv4=ipv4,
                            attach_ms=0,
                            ended=False,
                        )
                    self._log(
                        f"SATÉLITE DETECTADO! Passagem #{self.current_pass_id} | EARFCN {target_earfcn} "
                        f"| PLMN {plmn} | PCI {pci} | RSRP {rsrp} dBm"
                    )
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

                    if ipv4:
                        self.current_got_ip = True
                        self.current_ipv4 = ipv4
                        # Calcula attach_ms uma única vez no primeiro momento em que o IP aparece
                        if self.current_attach_ms is None and self.current_pass_started:
                            self.current_attach_ms = int((time.time() - self.current_pass_started) * 1000)

                    self.db.update_starlink_pass(
                        self.current_pass_id,
                        pcis=self.current_pcis,
                        cell_ids=self.current_cell_ids,
                        best_rsrp=self.best_rsrp,
                        best_sinr=self.best_sinr,
                        got_ip=self.current_got_ip,
                        ipv4=self.current_ipv4,
                        attach_ms=self.current_attach_ms,
                        ended=False,
                    )

                # Turbo PDN se registrou mas ainda sem IP
                if self.active and self.config.get("fast_pdn") and registered and not ipv4:
                    now = time.time()
                    if now - self.last_fast_pdn_ts > 4.0:
                        self.last_fast_pdn_ts = now
                        ip_type = 1 if self.config.get("ipv4_only", True) else 3
                        try:
                            out = self.modem.fast_trigger_pdn(self.config.get("apn", "zap.vivo.com.br"), ip_type=ip_type)
                            self._log(f"[Turbo PDN poll] Registrado sem IP -> forçando PDN: {out.strip()[:80]}")
                        except Exception:
                            pass

                # Keepalive leve para manter RRC CONNECTED enquanto o satélite está visível
                if self.active and self.config.get("keepalive") and ipv4:
                    now = time.time()
                    if now - self.last_keepalive_ts > 8.0:
                        self.last_keepalive_ts = now
                        wan_iface = str(telemetry.get("wan_iface") or "ccmni2").strip()
                        if not _IFACE_RE.fullmatch(wan_iface):
                            wan_iface = "ccmni2"
                        try:
                            self.modem.ssh.run_shell(
                                f"ping -c 1 -W 2 -I {shlex.quote(wan_iface)} 1.1.1.1 >/dev/null 2>&1 || true",
                                timeout=3.5,
                            )
                        except Exception:
                            pass
            else:
                if self.current_pass_id is not None:
                    self._finish_pass_if_open()

            return self.get_status()

    def get_status(self) -> Dict[str, Any]:
        with self._lock:
            return {
                "active": self.active,
                "satellite_detected": self.satellite_detected,
                "satellite_has_ip": self.satellite_has_ip,
                "started_at": self.started_at,
                "config": dict(self.config),
                "current_pass_id": self.current_pass_id,
                "current_pcis": list(self.current_pcis),
                "best_rsrp": self.best_rsrp,
                "best_sinr": self.best_sinr,
                "actions_log": list(self.last_actions_log[-25:]),
            }
