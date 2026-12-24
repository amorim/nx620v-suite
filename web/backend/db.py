"""Camada SQLite para configurações, presets, sessões de telemetria, passagens Starlink e ERBs Anatel."""

from __future__ import annotations

import json
import sqlite3
import threading
import time
from pathlib import Path
from typing import Any, Dict, Iterable, List, Optional

from .config import DEFAULT_ADMIN_PASS, DEFAULT_HOST, DEFAULT_UI_PIN, DEFAULT_USER_PASS


class AppDatabase:
    def __init__(self, db_path: Path):
        self.db_path = db_path
        self.db_path.parent.mkdir(parents=True, exist_ok=True)
        self._lock = threading.RLock()
        self._init_schema()

    def _connect(self) -> sqlite3.Connection:
        con = sqlite3.connect(self.db_path, timeout=30.0, check_same_thread=False)
        con.row_factory = sqlite3.Row
        con.execute("PRAGMA journal_mode=WAL")
        con.execute("PRAGMA synchronous=NORMAL")
        return con

    def _init_schema(self) -> None:
        with self._lock, self._connect() as con:
            con.executescript(
                """
                CREATE TABLE IF NOT EXISTS settings (
                    key TEXT PRIMARY KEY,
                    value TEXT NOT NULL
                );

                CREATE TABLE IF NOT EXISTS presets (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    name TEXT NOT NULL UNIQUE,
                    description TEXT DEFAULT '',
                    config_json TEXT NOT NULL,
                    created_at REAL NOT NULL
                );

                CREATE TABLE IF NOT EXISTS sessions (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    name TEXT NOT NULL,
                    started_at REAL NOT NULL,
                    ended_at REAL,
                    notes TEXT DEFAULT ''
                );

                CREATE TABLE IF NOT EXISTS telemetry_samples (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    session_id INTEGER NOT NULL,
                    ts REAL NOT NULL,
                    rat TEXT,
                    band TEXT,
                    arfcn INTEGER,
                    pci INTEGER,
                    plmn TEXT,
                    cell_id TEXT,
                    rsrp REAL,
                    rsrq REAL,
                    sinr REAL,
                    dl_kbps REAL,
                    ul_kbps REAL,
                    temp_soc REAL,
                    temp_pa REAL,
                    raw_json TEXT,
                    FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
                );
                CREATE INDEX IF NOT EXISTS idx_samples_session ON telemetry_samples(session_id, ts);

                CREATE TABLE IF NOT EXISTS starlink_passes (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    started_at REAL NOT NULL,
                    ended_at REAL,
                    earfcn INTEGER NOT NULL,
                    plmn TEXT DEFAULT '',
                    pcis_json TEXT DEFAULT '[]',
                    cell_ids_json TEXT DEFAULT '[]',
                    best_rsrp REAL,
                    best_sinr REAL,
                    got_ip INTEGER DEFAULT 0,
                    ipv4 TEXT DEFAULT '',
                    attach_ms INTEGER,
                    notes TEXT DEFAULT ''
                );

                CREATE TABLE IF NOT EXISTS anatel_meta (
                    key TEXT PRIMARY KEY,
                    value TEXT NOT NULL
                );

                CREATE TABLE IF NOT EXISTS anatel_equipments (
                    anatel_id TEXT PRIMARY KEY,
                    vendor TEXT,
                    mimo TEXT,
                    massive_mimo INTEGER DEFAULT 0,
                    names_json TEXT DEFAULT '[]'
                );

                CREATE TABLE IF NOT EXISTS anatel_sites (
                    station_id INTEGER PRIMARY KEY,
                    uf TEXT NOT NULL,
                    entity TEXT NOT NULL,
                    city TEXT NOT NULL,
                    address TEXT DEFAULT '',
                    lat REAL NOT NULL,
                    lon REAL NOT NULL,
                    tech_mask INTEGER DEFAULT 0,
                    has_massive_mimo INTEGER DEFAULT 0,
                    bands_text TEXT DEFAULT '',
                    vendors_text TEXT DEFAULT '',
                    techs_json TEXT NOT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_anatel_uf ON anatel_sites(uf);
                CREATE INDEX IF NOT EXISTS idx_anatel_latlon ON anatel_sites(lat, lon);
                CREATE INDEX IF NOT EXISTS idx_anatel_entity ON anatel_sites(entity);
                """
            )
            defaults = {
                "router_host": DEFAULT_HOST,
                "admin_pass": DEFAULT_ADMIN_PASS,
                "user_pass": DEFAULT_USER_PASS,
                "antenna_lat": "",
                "antenna_lon": "",
                "poll_interval_sec": "2.0",
                "ui_pin": DEFAULT_UI_PIN,
                "starlink_earfcn": "3425",
                "starlink_plmn": "72435",
                "starlink_apn": "zap.vivo.com.br",
                "starlink_ipv4_only": "1",
                "starlink_force_plmn": "0",
                "starlink_fast_pdn": "1",
                "starlink_pause_mobiledog": "1",
                "starlink_keepalive": "1",
                "fan_mode": "manual",
                "fan_manual_gear": "3",
                "fan_temp_low": "55",
                "fan_temp_mid": "65",
                "fan_temp_turbo": "72",
                "fan_hysteresis": "3",
                "fan_boot_reapply": "0",
                "wifi_160_enforce": "0",
                "wifi_160_channel": "36",
                "privacy_locked": "0",
                "privacy_backup_json": "",
                "boot_reapply_enabled": "0",
                "boot_cpu_governor": "",
                "boot_hwnat_enabled": "",
                "boot_eth_led": "",
            }
            for k, v in defaults.items():
                con.execute("INSERT OR IGNORE INTO settings(key, value) VALUES (?, ?)", (k, v))

            # Presets iniciais genéricos (públicos)
            starter_presets = [
                (
                    "Starlink Vivo D2D (EARFCN 3425 sem PCI)",
                    "4G Only + Banda B7 + EARFCN 3425 sem travar PCI",
                    {"type": "earfcn", "earfcn": 3425, "pci": None, "rat": "4g", "mode": 3, "lte_bands": [7]},
                ),
                (
                    "LTE Bandas Principais (B1+B3+B7+B28)",
                    "4G Only travado nas principais bandas LTE FDD",
                    {"type": "bands", "lte": [1, 3, 7, 28], "nr": None, "rat": "4g"},
                ),
                (
                    "5G SA Livre (n78 + todas bandas)",
                    "Remove locks, restaura bandas de fábrica e volta para 5G Only",
                    {"type": "unlock", "rat": "5g"},
                ),
                (
                    "Auto 5G+4G (B1+B3+B7+B28 + n78)",
                    "Destrava célula e ativa principais bandas Brasil",
                    {"type": "bands", "lte": [1, 3, 7, 28], "nr": [78], "rat": "4g5g"},
                ),
            ]
            now = time.time()
            for name, desc, cfg in starter_presets:
                con.execute(
                    "INSERT OR IGNORE INTO presets(name, description, config_json, created_at) VALUES (?, ?, ?, ?)",
                    (name, desc, json.dumps(cfg), now),
                )

    # --- Settings ---
    def get_settings(self) -> Dict[str, str]:
        with self._lock, self._connect() as con:
            return {r["key"]: r["value"] for r in con.execute("SELECT key, value FROM settings")}

    def set_settings(self, updates: Dict[str, Any]) -> Dict[str, str]:
        with self._lock, self._connect() as con:
            for k, v in updates.items():
                con.execute("INSERT OR REPLACE INTO settings(key, value) VALUES (?, ?)", (k, str(v)))
        return self.get_settings()

    # --- Presets ---
    def list_presets(self) -> List[Dict[str, Any]]:
        with self._lock, self._connect() as con:
            rows = con.execute("SELECT * FROM presets ORDER BY id ASC").fetchall()
            return [
                {
                    "id": r["id"],
                    "name": r["name"],
                    "description": r["description"],
                    "config": json.loads(r["config_json"]),
                    "created_at": r["created_at"],
                }
                for r in rows
            ]

    def save_preset(self, name: str, description: str, config: Dict[str, Any]) -> int:
        with self._lock, self._connect() as con:
            cur = con.execute(
                "INSERT OR REPLACE INTO presets(name, description, config_json, created_at) VALUES (?, ?, ?, ?)",
                (name, description, json.dumps(config), time.time()),
            )
            return int(cur.lastrowid or 0)

    def delete_preset(self, preset_id: int) -> None:
        with self._lock, self._connect() as con:
            con.execute("DELETE FROM presets WHERE id = ?", (preset_id,))

    # --- Sessions & Telemetry ---
    def start_session(self, name: str, notes: str = "") -> int:
        with self._lock, self._connect() as con:
            cur = con.execute(
                "INSERT INTO sessions(name, started_at, notes) VALUES (?, ?, ?)",
                (name, time.time(), notes),
            )
            return int(cur.lastrowid or 0)

    def stop_session(self, session_id: int) -> None:
        with self._lock, self._connect() as con:
            con.execute("UPDATE sessions SET ended_at = ? WHERE id = ?", (time.time(), session_id))

    def list_sessions(self) -> List[Dict[str, Any]]:
        with self._lock, self._connect() as con:
            rows = con.execute(
                """
                SELECT s.*, (SELECT COUNT(*) FROM telemetry_samples t WHERE t.session_id = s.id) AS sample_count
                FROM sessions s ORDER BY s.started_at DESC LIMIT 100
                """
            ).fetchall()
            return [dict(r) for r in rows]

    def add_sample(self, session_id: int, sample: Dict[str, Any]) -> None:
        with self._lock, self._connect() as con:
            con.execute(
                """
                INSERT INTO telemetry_samples(
                    session_id, ts, rat, band, arfcn, pci, plmn, cell_id,
                    rsrp, rsrq, sinr, dl_kbps, ul_kbps, temp_soc, temp_pa, raw_json
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    session_id,
                    sample.get("ts", time.time()),
                    sample.get("rat"),
                    sample.get("band"),
                    sample.get("arfcn"),
                    sample.get("pci"),
                    sample.get("plmn"),
                    sample.get("cell_id"),
                    sample.get("rsrp"),
                    sample.get("rsrq"),
                    sample.get("sinr"),
                    sample.get("dl_kbps"),
                    sample.get("ul_kbps"),
                    sample.get("temp_soc"),
                    sample.get("temp_pa"),
                    json.dumps(sample.get("raw", {})),
                ),
            )

    def get_session_samples(self, session_id: int) -> List[Dict[str, Any]]:
        with self._lock, self._connect() as con:
            rows = con.execute(
                "SELECT * FROM telemetry_samples WHERE session_id = ? ORDER BY ts ASC", (session_id,)
            ).fetchall()
            return [dict(r) for r in rows]

    # --- Starlink Passes ---
    def create_starlink_pass(self, earfcn: int, plmn: str, pci: Optional[int], cell_id: str, rsrp: Optional[float], sinr: Optional[float]) -> int:
        with self._lock, self._connect() as con:
            cur = con.execute(
                """
                INSERT INTO starlink_passes(started_at, earfcn, plmn, pcis_json, cell_ids_json, best_rsrp, best_sinr)
                VALUES (?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    time.time(),
                    earfcn,
                    plmn,
                    json.dumps([pci] if pci is not None else []),
                    json.dumps([cell_id] if cell_id else []),
                    rsrp,
                    sinr,
                ),
            )
            return int(cur.lastrowid or 0)

    def update_starlink_pass(
        self,
        pass_id: int,
        pcis: List[int],
        cell_ids: List[str],
        best_rsrp: Optional[float],
        best_sinr: Optional[float],
        got_ip: bool,
        ipv4: str,
        attach_ms: Optional[int],
        ended: bool = False,
    ) -> None:
        with self._lock, self._connect() as con:
            con.execute(
                """
                UPDATE starlink_passes
                SET pcis_json=?, cell_ids_json=?, best_rsrp=?, best_sinr=?, got_ip=?, ipv4=?, attach_ms=?,
                    ended_at = CASE WHEN ? THEN ? ELSE ended_at END
                WHERE id = ?
                """,
                (
                    json.dumps(pcis),
                    json.dumps(cell_ids),
                    best_rsrp,
                    best_sinr,
                    1 if got_ip else 0,
                    ipv4,
                    attach_ms,
                    1 if ended else 0,
                    time.time(),
                    pass_id,
                ),
            )

    def list_starlink_passes(self, limit: int = 100) -> List[Dict[str, Any]]:
        with self._lock, self._connect() as con:
            rows = con.execute("SELECT * FROM starlink_passes ORDER BY started_at DESC LIMIT ?", (limit,)).fetchall()
            out = []
            for r in rows:
                d = dict(r)
                d["pcis"] = json.loads(d.pop("pcis_json") or "[]")
                d["cell_ids"] = json.loads(d.pop("cell_ids_json") or "[]")
                out.append(d)
            return out

    # --- Anatel ---
    def replace_anatel_data(
        self,
        equipments: Iterable[tuple],
        sites: Iterable[tuple],
        meta: Dict[str, str],
        ufs_filter: Optional[List[str]] = None,
    ) -> int:
        with self._lock, self._connect() as con:
            if equipments:
                con.executemany(
                    "INSERT OR REPLACE INTO anatel_equipments(anatel_id, vendor, mimo, massive_mimo, names_json) VALUES (?,?,?,?,?)",
                    equipments,
                )
            if ufs_filter:
                placeholders = ",".join("?" for _ in ufs_filter)
                con.execute(f"DELETE FROM anatel_sites WHERE uf IN ({placeholders})", ufs_filter)
            else:
                con.execute("DELETE FROM anatel_sites")
            count = 0
            batch: List[tuple] = []
            for row in sites:
                batch.append(row)
                if len(batch) >= 2000:
                    con.executemany(
                        """
                        INSERT OR REPLACE INTO anatel_sites(
                            station_id, uf, entity, city, address, lat, lon,
                            tech_mask, has_massive_mimo, bands_text, vendors_text, techs_json
                        ) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
                        """,
                        batch,
                    )
                    count += len(batch)
                    batch.clear()
            if batch:
                con.executemany(
                    """
                    INSERT OR REPLACE INTO anatel_sites(
                        station_id, uf, entity, city, address, lat, lon,
                        tech_mask, has_massive_mimo, bands_text, vendors_text, techs_json
                    ) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
                    """,
                    batch,
                )
                count += len(batch)
            for k, v in meta.items():
                con.execute("INSERT OR REPLACE INTO anatel_meta(key, value) VALUES (?, ?)", (k, str(v)))
            return count

    def get_anatel_status(self) -> Dict[str, Any]:
        with self._lock, self._connect() as con:
            meta = {r["key"]: r["value"] for r in con.execute("SELECT key, value FROM anatel_meta")}
            total = con.execute("SELECT COUNT(*) FROM anatel_sites").fetchone()[0]
            ufs = [
                {"uf": r["uf"], "count": r["c"]}
                for r in con.execute("SELECT uf, COUNT(*) AS c FROM anatel_sites GROUP BY uf ORDER BY uf")
            ]
            eq_count = con.execute("SELECT COUNT(*) FROM anatel_equipments").fetchone()[0]
            return {"meta": meta, "total_sites": total, "equipment_count": eq_count, "ufs": ufs}

    def query_anatel_sites(
        self,
        south: Optional[float] = None,
        north: Optional[float] = None,
        west: Optional[float] = None,
        east: Optional[float] = None,
        uf: Optional[str] = None,
        operator: Optional[str] = None,
        tech: Optional[str] = None,
        band: Optional[str] = None,
        massive_mimo: bool = False,
        search: Optional[str] = None,
        limit: int = 800,
    ) -> List[Dict[str, Any]]:
        clauses = ["1=1"]
        params: List[Any] = []
        if south is not None and north is not None and west is not None and east is not None:
            clauses.append("lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?")
            params.extend([south, north, west, east])
        if uf:
            clauses.append("uf = ?")
            params.append(uf.upper())
        if operator:
            clauses.append("UPPER(entity) LIKE ?")
            params.append(f"%{operator.upper()}%")
        if tech:
            bit_map = {"NR": 1, "5G": 1, "LTE": 2, "4G": 2, "WCDMA": 4, "3G": 4, "GSM": 8, "2G": 8}
            bit = bit_map.get(tech.upper())
            if bit:
                clauses.append("(tech_mask & ?) != 0")
                params.append(bit)
        if band:
            bclean = band.strip().upper().lstrip("BNW")
            clauses.append("(' ' || UPPER(bands_text) || ' ') LIKE ?")
            params.append(f"% {bclean} %")
        if massive_mimo:
            clauses.append("has_massive_mimo = 1")
        if search:
            s = search.strip()
            if s.isdigit():
                clauses.append("(station_id = ? OR city LIKE ? OR address LIKE ?)")
                params.extend([int(s), f"%{s}%", f"%{s}%"])
            else:
                clauses.append("(UPPER(city) LIKE ? OR UPPER(address) LIKE ? OR UPPER(entity) LIKE ?)")
                params.extend([f"%{s.upper()}%", f"%{s.upper()}%", f"%{s.upper()}%"])

        sql = f"SELECT * FROM anatel_sites WHERE {' AND '.join(clauses)} LIMIT ?"
        params.append(limit)
        with self._lock, self._connect() as con:
            rows = con.execute(sql, params).fetchall()
            out = []
            for r in rows:
                d = dict(r)
                d["techs"] = json.loads(d.pop("techs_json"))
                out.append(d)
            return out
