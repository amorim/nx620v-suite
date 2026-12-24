"""
Integração com a base Anatel Licenciamento (Brasil) compatível com `amorim/efira`.
- Baixa e decodifica o cache binário diário oficial (`anatel-sites.bin.xz`, formato ANATEL1 v2)
  em Python puro (`lzma` + `struct`), filtrando opcionalmente por UF(s) ou importando o Brasil inteiro.
- Estima a ERB servidora mais provável a partir da coordenada fixa da antena do usuário +
  operadora, tecnologia, banda, azimute dos setores e distância.
"""

from __future__ import annotations

import io
import json
import lzma
import struct
import threading
import time
from typing import Any, Dict, List, Optional

import httpx

from .db import AppDatabase
from .rf_calc import angular_diff_deg, bearing_deg, haversine_km

RELEASE_BASE = "https://github.com/amorim/efira/releases/download/anatel-data/"
MANIFEST_URL = RELEASE_BASE + "anatel-manifest.json"
TECH_BY_ORD = ["NR", "LTE", "WCDMA", "GSM", "CDMA"]
BR_UFS = [
    "AC","AL","AM","AP","BA","CE","DF","ES","GO","MA","MG","MS","MT",
    "PA","PB","PE","PI","PR","RJ","RN","RO","RR","RS","SC","SE","SP","TO",
]


class _BinReader:
    def __init__(self, buf: memoryview):
        self.buf = buf
        self.pos = 0

    def read_bytes(self, n: int) -> bytes:
        out = bytes(self.buf[self.pos : self.pos + n])
        self.pos += n
        return out

    def u8(self) -> int:
        v = self.buf[self.pos]
        self.pos += 1
        return v

    def u16(self) -> int:
        v = struct.unpack_from("<H", self.buf, self.pos)[0]
        self.pos += 2
        return v

    def i32(self) -> int:
        v = struct.unpack_from("<i", self.buf, self.pos)[0]
        self.pos += 4
        return v

    def i64(self) -> int:
        v = struct.unpack_from("<q", self.buf, self.pos)[0]
        self.pos += 8
        return v

    def uvarint(self) -> int:
        shift = 0
        res = 0
        while True:
            b = self.buf[self.pos]
            self.pos += 1
            res |= (b & 0x7F) << shift
            if not (b & 0x80):
                return res
            shift += 7

    def svarint(self) -> int:
        u = self.uvarint()
        return (u >> 1) ^ -(u & 1)

    def string(self) -> str:
        n = self.uvarint()
        if n == 0:
            return ""
        s = bytes(self.buf[self.pos : self.pos + n]).decode("utf-8", errors="replace")
        self.pos += n
        return s

    def string_table(self) -> List[str]:
        count = self.uvarint()
        return [self.string() for _ in range(count)]


def _normalize_operator_key(name: str) -> str:
    u = (name or "").upper()
    if "TELEFONICA" in u or "VIVO" in u:
        return "VIVO"
    if "CLARO" in u or "NEXTEL" in u:
        return "CLARO"
    if "TIM" in u:
        return "TIM"
    if "BRISANET" in u:
        return "BRISANET"
    if "ALGAR" in u or "CTBC" in u:
        return "ALGAR"
    if "UNIFIQUE" in u:
        return "UNIFIQUE"
    if "OI" in u or "TNL" in u:
        return "OI"
    return u


class AnatelService:
    def __init__(self, db: AppDatabase):
        self.db = db
        self._lock = threading.Lock()
        self.sync_state: Dict[str, Any] = {
            "running": False,
            "phase": "idle",
            "progress": 0.0,
            "error": "",
            "imported": 0,
        }

    def start_sync_async(self, ufs: Optional[List[str]] = None) -> Dict[str, Any]:
        with self._lock:
            if self.sync_state["running"]:
                return self.sync_state
            self.sync_state = {"running": True, "phase": "Consultando manifesto Anatel...", "progress": 0.05, "error": "", "imported": 0}
        t = threading.Thread(target=self._run_sync, args=(ufs,), daemon=True)
        t.start()
        return self.sync_state

    def _run_sync(self, ufs: Optional[List[str]]) -> None:
        uf_set = {u.upper() for u in ufs if u.upper() in BR_UFS} if ufs else None
        try:
            with httpx.Client(timeout=120.0, follow_redirects=True) as client:
                r = client.get(MANIFEST_URL)
                r.raise_for_status()
                manifest = r.json()
                filename = manifest.get("file", "anatel-sites.bin.xz")
                total_size = int(manifest.get("size", 0) or 0)

                self.sync_state.update({"phase": f"Baixando {filename} ({total_size/1024/1024:.1f} MB)...", "progress": 0.12})
                buf = io.BytesIO()
                with client.stream("GET", RELEASE_BASE + filename) as resp:
                    resp.raise_for_status()
                    downloaded = 0
                    for chunk in resp.iter_bytes(65536):
                        buf.write(chunk)
                        downloaded += len(chunk)
                        if total_size > 0:
                            self.sync_state["progress"] = round(0.12 + 0.45 * min(1.0, downloaded / total_size), 3)

            self.sync_state.update({"phase": "Descomprimindo LZMA2 (anatel-sites.bin.xz)...", "progress": 0.60})
            raw = lzma.decompress(buf.getvalue())

            self.sync_state.update({"phase": "Decodificando ERBs e setores Anatel...", "progress": 0.72})
            r = _BinReader(memoryview(raw))
            magic = r.read_bytes(8)
            if magic != b"ANATEL1\x00":
                raise RuntimeError("Magic ANATEL1 inválido no arquivo baixado.")
            version = r.u16()
            gen_at = r.i64()
            site_count = r.i32()

            ufs_tbl = r.string_table()
            entities_tbl = r.string_table()
            cities_tbl = r.string_table()
            bands_tbl = r.string_table()
            rrus_tbl = r.string_table()
            ants_tbl = r.string_table()
            dates_tbl = r.string_table()
            nrmodes_tbl = r.string_table()

            eq_rows: List[tuple] = []
            eq_map: Dict[str, Dict[str, Any]] = {}
            if version >= 2:
                eq_count = r.uvarint()
                for _ in range(eq_count):
                    aid = r.string()
                    vendor = r.string()
                    mimo = r.string() or None
                    massive = r.u8() != 0
                    ncnt = r.uvarint()
                    names = [r.string() for _ in range(ncnt)]
                    eq_rows.append((aid, vendor, mimo or "", 1 if massive else 0, json.dumps(names)))
                    eq_map[aid] = {"vendor": vendor, "mimo": mimo, "massive": massive, "names": names}

            sites_rows: List[tuple] = []
            prev_sid = 0
            for idx in range(site_count):
                sid = prev_sid + r.uvarint()
                prev_sid = sid
                uf = ufs_tbl[r.uvarint()]
                entity = entities_tbl[r.uvarint()]
                city = cities_tbl[r.uvarint()]
                address = r.string()
                lat = r.i32() / 1_000_000.0
                lon = r.i32() / 1_000_000.0
                tech_mask = r.u8()
                tech_count = r.u8()

                keep = (uf_set is None) or (uf in uf_set)
                techs_list = []
                all_bands = set()
                all_vendors = set()
                has_massive = False

                for _ in range(tech_count):
                    t_ord = r.u8()
                    t_code = TECH_BY_ORD[t_ord] if t_ord < len(TECH_BY_ORD) else "LTE"
                    b_cnt = r.u8()
                    b_infos = []
                    for _ in range(b_cnt):
                        b_name = bands_tbl[r.uvarint()]
                        bf = r.u8()
                        pw = r.uvarint() / 10.0 if (bf & 1) else None
                        rru = rrus_tbl[r.uvarint()] if (bf & 2) else None
                        ant = ants_tbl[r.uvarint()] if (bf & 4) else None
                        ldate = dates_tbl[r.uvarint()] if (bf & 8) else None
                        nrmode = (nrmodes_tbl[r.uvarint()] or None) if (bf & 16) else None
                        c_cnt = r.u8()
                        carriers = []
                        for _ in range(c_cnt):
                            ctx = r.uvarint() / 1000.0
                            bw = r.uvarint() / 1000.0
                            lo = r.uvarint() / 1000.0
                            hi = r.uvarint() / 1000.0
                            cf = r.u8()
                            rx = r.uvarint() / 1000.0 if (cf & 1) else None
                            nm_i = (cf >> 1) & 0x7F
                            c_nm = nrmodes_tbl[nm_i] if nm_i < len(nrmodes_tbl) and nrmodes_tbl[nm_i] else None
                            if keep:
                                carriers.append({"center_mhz": ctx, "bw_mhz": bw, "low_mhz": lo, "high_mhz": hi, "rx_mhz": rx, "nr_mode": c_nm})
                        if keep:
                            all_bands.add(b_name.upper())
                            for code in (rru, ant):
                                if code and code in eq_map:
                                    if eq_map[code]["vendor"]:
                                        all_vendors.add(eq_map[code]["vendor"])
                                    if eq_map[code]["massive"]:
                                        has_massive = True
                            b_infos.append(
                                {
                                    "band": b_name,
                                    "power_w": pw,
                                    "rru": rru,
                                    "rru_info": eq_map.get(rru) if rru else None,
                                    "antenna": ant,
                                    "date": ldate,
                                    "nr_mode": nrmode,
                                    "carriers": carriers,
                                }
                            )
                    s_cnt = r.u8()
                    sectors = []
                    for _ in range(s_cnt):
                        az = r.u16()
                        sf = r.u8()
                        bwd = r.uvarint() / 10.0 if (sf & 1) else None
                        hm = r.uvarint() / 10.0 if (sf & 2) else None
                        tilt = r.svarint() / 10.0 if (sf & 4) else None
                        gain = r.uvarint() / 10.0 if (sf & 8) else None
                        spw = r.uvarint() / 10.0 if (sf & 16) else None
                        srru = rrus_tbl[r.uvarint()] if (sf & 32) else None
                        sant = ants_tbl[r.uvarint()] if (sf & 64) else None
                        sb_cnt = r.u8()
                        sbands = [bands_tbl[r.uvarint()] for _ in range(sb_cnt)]
                        if keep:
                            sectors.append(
                                {
                                    "azimuth": az,
                                    "beamwidth": bwd or 65.0,
                                    "height_m": hm,
                                    "tilt": tilt,
                                    "gain_dbi": gain,
                                    "power_w": spw,
                                    "rru": srru,
                                    "antenna": sant,
                                    "bands": sbands,
                                }
                            )
                    if keep:
                        techs_list.append({"tech": t_code, "bands": b_infos, "sectors": sectors})

                if keep:
                    sites_rows.append(
                        (
                            sid,
                            uf,
                            entity,
                            city,
                            address,
                            round(lat, 6),
                            round(lon, 6),
                            tech_mask,
                            1 if has_massive else 0,
                            " ".join(sorted(all_bands)),
                            ",".join(sorted(all_vendors)),
                            json.dumps(techs_list, separators=(",", ":")),
                        )
                    )

            self.sync_state.update({"phase": f"Gravando {len(sites_rows)} ERBs no SQLite...", "progress": 0.88})
            imported = self.db.replace_anatel_data(
                equipments=eq_rows,
                sites=sites_rows,
                meta={
                    "generated_at": str(gen_at),
                    "synced_at": str(int(time.time())),
                    "source": RELEASE_BASE + filename,
                    "ufs_synced": ",".join(sorted(uf_set)) if uf_set else "ALL",
                },
                ufs_filter=sorted(uf_set) if uf_set else None,
            )
            self.sync_state = {
                "running": False,
                "phase": f"Concluído! {imported} ERBs importadas.",
                "progress": 1.0,
                "error": "",
                "imported": imported,
            }
        except Exception as exc:
            self.sync_state = {
                "running": False,
                "phase": "Erro na sincronização",
                "progress": 0.0,
                "error": str(exc),
                "imported": 0,
            }

    def estimate_serving_tower(
        self,
        user_lat: float,
        user_lon: float,
        operator: str,
        tech: str,
        band: str,
        radius_km: float = 15.0,
    ) -> List[Dict[str, Any]]:
        """
        Estima as ERBs Anatel mais prováveis que estão atendendo a antena fixa do usuário,
        pontuando por operadora, tecnologia, banda licenciada, distância e alinhamento do azimute do setor.
        """
        dlat = radius_km / 111.0
        dlon = radius_km / (111.0 * max(0.2, abs(math.cos(math.radians(user_lat)))))
        op_key = _normalize_operator_key(operator)
        band_clean = (band or "").upper().replace("N", "").replace("B", "").split("/")[0]
        tech_norm = "NR" if ("5G" in tech.upper() or "NR" in tech.upper()) else ("LTE" if ("4G" in tech.upper() or "LTE" in tech.upper()) else "")

        candidates = self.db.query_anatel_sites(
            south=user_lat - dlat,
            north=user_lat + dlat,
            west=user_lon - dlon,
            east=user_lon + dlon,
            limit=600,
        )

        scored: List[Dict[str, Any]] = []
        for s in candidates:
            if op_key and op_key not in _normalize_operator_key(s["entity"]):
                continue
            dist = haversine_km(user_lat, user_lon, s["lat"], s["lon"])
            if dist > radius_km:
                continue
            # Azimute DA TORRE PARA O USUÁRIO (é para onde o setor da torre precisa apontar!)
            tower_to_user = bearing_deg(s["lat"], s["lon"], user_lat, user_lon)
            user_to_tower = bearing_deg(user_lat, user_lon, s["lat"], s["lon"])

            score = max(0.0, 60.0 - dist * 4.0)
            matched_tech = False
            matched_band = False
            best_sector = None
            best_az_diff = 180.0

            for t in s["techs"]:
                if tech_norm and t["tech"] == tech_norm:
                    matched_tech = True
                for b in t.get("bands", []):
                    bnum = b["band"].upper().replace("N", "").replace("B", "")
                    if band_clean and bnum == band_clean and (not tech_norm or t["tech"] == tech_norm):
                        matched_band = True
                for sec in t.get("sectors", []):
                    diff = angular_diff_deg(sec["azimuth"], tower_to_user)
                    if diff < best_az_diff:
                        best_az_diff = diff
                        best_sector = sec

            if matched_tech:
                score += 20.0
            if matched_band:
                score += 35.0
            if best_sector is not None:
                half_bw = (best_sector.get("beamwidth") or 65.0) / 2.0
                if best_az_diff <= half_bw:
                    score += 25.0 * (1.0 - best_az_diff / max(1.0, half_bw * 1.5))
                elif best_az_diff <= 90.0:
                    score += 8.0

            scored.append(
                {
                    "station_id": s["station_id"],
                    "entity": s["entity"],
                    "city": s["city"],
                    "uf": s["uf"],
                    "address": s["address"],
                    "lat": s["lat"],
                    "lon": s["lon"],
                    "distance_km": round(dist, 2),
                    "bearing_from_user": round(user_to_tower, 1),
                    "tower_to_user_az": round(tower_to_user, 1),
                    "best_sector_az": best_sector["azimuth"] if best_sector else None,
                    "az_diff_deg": round(best_az_diff, 1) if best_sector else None,
                    "matched_band": matched_band,
                    "has_massive_mimo": bool(s["has_massive_mimo"]),
                    "bands_text": s["bands_text"],
                    "score": round(score, 1),
                }
            )

        scored.sort(key=lambda x: x["score"], reverse=True)
        return scored[:15]


import math  # noqa: E402
