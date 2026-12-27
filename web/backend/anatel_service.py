"""
Integração com a base Anatel Licenciamento (Brasil) compatível com `amorim/efira`.
- Baixa e decodifica o cache binário diário oficial (`anatel-sites.bin.xz`, formato ANATEL1 v2)
  em Python puro (`lzma` + `struct`), filtrando opcionalmente por UF(s) ou importando o Brasil inteiro.
- Estima a ERB servidora mais provável a partir da coordenada fixa da antena do usuário +
  operadora, tecnologia, banda, azimute dos setores e distância.
"""

from __future__ import annotations

import hashlib
import io
import json
import lzma
import math
import re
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
    "AC", "AL", "AM", "AP", "BA", "CE", "DF", "ES", "GO", "MA", "MG", "MS", "MT",
    "PA", "PB", "PE", "PI", "PR", "RJ", "RN", "RO", "RR", "RS", "SC", "SE", "SP", "TO",
]

MAX_DOWNLOAD_BYTES = 50 * 1024 * 1024
MAX_DECOMPRESSED_BYTES = 200 * 1024 * 1024
MAX_SITE_COUNT = 500_000
_SAFE_FILENAME_RE = re.compile(r"^[A-Za-z0-9._-]{1,128}$")
_RE_TIM = re.compile(r"\bTIM\b")
_RE_OI = re.compile(r"\b(?:OI|TNL)\b")


class _BinReader:
    def __init__(self, buf: memoryview):
        self.buf = buf
        self.length = len(buf)
        self.pos = 0

    def _require(self, n: int) -> None:
        if n < 0 or self.pos + n > self.length:
            raise RuntimeError("Arquivo binário ANATEL1 truncado ou corrompido.")

    def read_bytes(self, n: int) -> bytes:
        self._require(n)
        out = bytes(self.buf[self.pos : self.pos + n])
        self.pos += n
        return out

    def u8(self) -> int:
        self._require(1)
        v = self.buf[self.pos]
        self.pos += 1
        return v

    def u16(self) -> int:
        self._require(2)
        v = struct.unpack_from("<H", self.buf, self.pos)[0]
        self.pos += 2
        return v

    def i32(self) -> int:
        self._require(4)
        v = struct.unpack_from("<i", self.buf, self.pos)[0]
        self.pos += 4
        return v

    def i64(self) -> int:
        self._require(8)
        v = struct.unpack_from("<q", self.buf, self.pos)[0]
        self.pos += 8
        return v

    def uvarint(self) -> int:
        shift = 0
        res = 0
        while True:
            self._require(1)
            b = self.buf[self.pos]
            self.pos += 1
            res |= (b & 0x7F) << shift
            if not (b & 0x80):
                return res
            shift += 7
            if shift > 63:
                raise RuntimeError("uvarint malformado no arquivo ANATEL1.")

    def svarint(self) -> int:
        u = self.uvarint()
        return (u >> 1) ^ -(u & 1)

    def string(self) -> str:
        n = self.uvarint()
        if n == 0:
            return ""
        self._require(n)
        s = bytes(self.buf[self.pos : self.pos + n]).decode("utf-8", errors="replace")
        self.pos += n
        return s

    def string_table(self) -> List[str]:
        count = self.uvarint()
        if count > self.length - self.pos:
            raise RuntimeError("Tabela de strings inválida no arquivo ANATEL1.")
        return [self.string() for _ in range(count)]


def _tbl_get(tbl: List[str], idx: int, label: str) -> str:
    if 0 <= idx < len(tbl):
        return tbl[idx]
    raise RuntimeError(f"Índice fora dos limites na tabela '{label}': {idx} >= {len(tbl)}")


def _normalize_operator_key(name: str) -> str:
    u = (name or "").upper()
    if "TELEFONICA" in u or "VIVO" in u:
        return "VIVO"
    if "CLARO" in u or "NEXTEL" in u:
        return "CLARO"
    if _RE_TIM.search(u):
        return "TIM"
    if "BRISANET" in u:
        return "BRISANET"
    if "ALGAR" in u or "CTBC" in u:
        return "ALGAR"
    if "UNIFIQUE" in u:
        return "UNIFIQUE"
    if "SERCOMTEL" in u:
        return "SERCOMTEL"
    if "SURF" in u:
        return "SURF"
    if _RE_OI.search(u):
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

    def get_sync_state(self) -> Dict[str, Any]:
        with self._lock:
            return dict(self.sync_state)

    def _set_sync_state(self, **kwargs: Any) -> None:
        with self._lock:
            self.sync_state.update(kwargs)

    def start_sync_async(self, ufs: Optional[List[str]] = None) -> Dict[str, Any]:
        clean_ufs: Optional[List[str]] = None
        if ufs is not None and len(ufs) > 0:
            clean_ufs = sorted({str(u).strip().upper() for u in ufs if str(u).strip().upper() in BR_UFS})
            if not clean_ufs:
                raise ValueError(f"Nenhuma UF válida informada: {ufs}")

        with self._lock:
            if self.sync_state["running"]:
                return dict(self.sync_state)
            self.sync_state = {
                "running": True,
                "phase": "Consultando manifesto Anatel...",
                "progress": 0.05,
                "error": "",
                "imported": 0,
            }
            snapshot = dict(self.sync_state)
        t = threading.Thread(target=self._run_sync, args=(clean_ufs,), daemon=True, name="anatel-sync")
        t.start()
        return snapshot

    def _run_sync(self, clean_ufs: Optional[List[str]]) -> None:
        uf_set = set(clean_ufs) if clean_ufs else None
        try:
            with httpx.Client(timeout=120.0, follow_redirects=True) as client:
                r = client.get(MANIFEST_URL)
                r.raise_for_status()
                manifest = r.json()
                filename = str(manifest.get("file") or "anatel-sites.bin.xz").strip()
                if not _SAFE_FILENAME_RE.fullmatch(filename) or ".." in filename:
                    raise RuntimeError(f"Nome de arquivo inválido no manifesto Anatel: {filename!r}")
                total_size = int(manifest.get("size", 0) or 0)
                if total_size > MAX_DOWNLOAD_BYTES:
                    raise RuntimeError(f"Arquivo do manifesto excede o limite de {MAX_DOWNLOAD_BYTES // (1024 * 1024)} MB.")
                expected_sha256 = str(manifest.get("sha256") or "").strip().lower()

                self._set_sync_state(
                    phase=f"Baixando {filename} ({total_size/1024/1024:.1f} MB)...",
                    progress=0.12,
                )
                buf = io.BytesIO()
                hasher = hashlib.sha256()
                with client.stream("GET", RELEASE_BASE + filename) as resp:
                    resp.raise_for_status()
                    downloaded = 0
                    for chunk in resp.iter_bytes(65536):
                        downloaded += len(chunk)
                        if downloaded > MAX_DOWNLOAD_BYTES:
                            raise RuntimeError("Download Anatel excedeu o limite máximo permitido.")
                        buf.write(chunk)
                        hasher.update(chunk)
                        if total_size > 0:
                            self._set_sync_state(
                                progress=round(0.12 + 0.45 * min(1.0, downloaded / total_size), 3)
                            )

                if expected_sha256 and hasher.hexdigest().lower() != expected_sha256:
                    raise RuntimeError("Falha na verificação SHA-256 do pacote Anatel baixado.")

            self._set_sync_state(phase="Descomprimindo LZMA2 (anatel-sites.bin.xz)...", progress=0.60)
            decompressor = lzma.LZMADecompressor()
            raw = decompressor.decompress(buf.getvalue(), max_length=MAX_DECOMPRESSED_BYTES + 1)
            if len(raw) > MAX_DECOMPRESSED_BYTES or not decompressor.eof:
                raise RuntimeError("Arquivo descomprimido ANATEL1 excedeu o limite máximo de segurança.")

            self._set_sync_state(phase="Decodificando ERBs e setores Anatel...", progress=0.72)
            br = _BinReader(memoryview(raw))
            magic = br.read_bytes(8)
            if magic != b"ANATEL1\x00":
                raise RuntimeError("Magic ANATEL1 inválido no arquivo baixado.")
            version = br.u16()
            if version not in (1, 2):
                raise RuntimeError(f"Versão ANATEL1 não suportada: {version}")
            gen_at = br.i64()
            site_count = br.i32()
            if not (0 <= site_count <= MAX_SITE_COUNT):
                raise RuntimeError(f"Contagem de ERBs inválida no arquivo ANATEL1: {site_count}")

            ufs_tbl = br.string_table()
            entities_tbl = br.string_table()
            cities_tbl = br.string_table()
            bands_tbl = br.string_table()
            rrus_tbl = br.string_table()
            ants_tbl = br.string_table()
            dates_tbl = br.string_table()
            nrmodes_tbl = br.string_table()

            eq_rows: List[tuple] = []
            eq_map: Dict[str, Dict[str, Any]] = {}
            if version >= 2:
                eq_count = br.uvarint()
                if eq_count > MAX_SITE_COUNT:
                    raise RuntimeError(f"Contagem de equipamentos inválida no arquivo ANATEL1: {eq_count}")
                for _ in range(eq_count):
                    aid = br.string()
                    vendor = br.string()
                    mimo = br.string() or None
                    massive = br.u8() != 0
                    ncnt = br.uvarint()
                    if ncnt > 256:
                        raise RuntimeError("Contagem de nomes de equipamento inválida.")
                    names = [br.string() for _ in range(ncnt)]
                    eq_rows.append((aid, vendor, mimo or "", 1 if massive else 0, json.dumps(names)))
                    eq_map[aid] = {"vendor": vendor, "mimo": mimo, "massive": massive, "names": names}

            sites_rows: List[tuple] = []
            prev_sid = 0
            for _ in range(site_count):
                sid = prev_sid + br.uvarint()
                prev_sid = sid
                uf = _tbl_get(ufs_tbl, br.uvarint(), "ufs")
                entity = _tbl_get(entities_tbl, br.uvarint(), "entities")
                city = _tbl_get(cities_tbl, br.uvarint(), "cities")
                address = br.string()
                lat = br.i32() / 1_000_000.0
                lon = br.i32() / 1_000_000.0
                tech_mask = br.u8()
                tech_count = br.u8()

                keep = (uf_set is None) or (uf in uf_set)
                techs_list = []
                all_bands = set()
                all_vendors = set()
                has_massive = False

                for _ in range(tech_count):
                    t_ord = br.u8()
                    t_code = TECH_BY_ORD[t_ord] if t_ord < len(TECH_BY_ORD) else "LTE"
                    b_cnt = br.u8()
                    b_infos = []
                    for _ in range(b_cnt):
                        b_name = _tbl_get(bands_tbl, br.uvarint(), "bands")
                        bf = br.u8()
                        pw = br.uvarint() / 10.0 if (bf & 1) else None
                        rru = _tbl_get(rrus_tbl, br.uvarint(), "rrus") if (bf & 2) else None
                        ant = _tbl_get(ants_tbl, br.uvarint(), "ants") if (bf & 4) else None
                        ldate = _tbl_get(dates_tbl, br.uvarint(), "dates") if (bf & 8) else None
                        nrmode = (_tbl_get(nrmodes_tbl, br.uvarint(), "nrmodes") or None) if (bf & 16) else None
                        c_cnt = br.u8()
                        carriers = []
                        for _ in range(c_cnt):
                            ctx = br.uvarint() / 1000.0
                            bw = br.uvarint() / 1000.0
                            lo = br.uvarint() / 1000.0
                            hi = br.uvarint() / 1000.0
                            cf = br.u8()
                            rx = br.uvarint() / 1000.0 if (cf & 1) else None
                            nm_i = (cf >> 1) & 0x7F
                            c_nm = nrmodes_tbl[nm_i] if nm_i < len(nrmodes_tbl) and nrmodes_tbl[nm_i] else None
                            if keep:
                                carriers.append(
                                    {
                                        "center_mhz": ctx,
                                        "bw_mhz": bw,
                                        "low_mhz": lo,
                                        "high_mhz": hi,
                                        "rx_mhz": rx,
                                        "nr_mode": c_nm,
                                    }
                                )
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
                    s_cnt = br.u8()
                    sectors = []
                    for _ in range(s_cnt):
                        az = br.u16()
                        sf = br.u8()
                        bwd = br.uvarint() / 10.0 if (sf & 1) else None
                        hm = br.uvarint() / 10.0 if (sf & 2) else None
                        tilt = br.svarint() / 10.0 if (sf & 4) else None
                        gain = br.uvarint() / 10.0 if (sf & 8) else None
                        spw = br.uvarint() / 10.0 if (sf & 16) else None
                        srru = _tbl_get(rrus_tbl, br.uvarint(), "rrus") if (sf & 32) else None
                        sant = _tbl_get(ants_tbl, br.uvarint(), "ants") if (sf & 64) else None
                        sb_cnt = br.u8()
                        sbands = [_tbl_get(bands_tbl, br.uvarint(), "bands") for _ in range(sb_cnt)]
                        if keep:
                            sectors.append(
                                {
                                    "azimuth": az,
                                    "beamwidth": bwd,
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

            self._set_sync_state(phase=f"Gravando {len(sites_rows)} ERBs no SQLite...", progress=0.88)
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
            self._set_sync_state(
                running=False,
                phase=f"Concluído! {imported} ERBs importadas.",
                progress=1.0,
                error="",
                imported=imported,
            )
        except Exception as exc:
            self._set_sync_state(
                running=False,
                phase="Erro na sincronização",
                progress=0.0,
                error=str(exc),
                imported=0,
            )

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
        if not (math.isfinite(user_lat) and -90.0 <= user_lat <= 90.0):
            raise ValueError(f"Latitude inválida: {user_lat} (deve estar entre -90 e 90).")
        if not (math.isfinite(user_lon) and -180.0 <= user_lon <= 180.0):
            raise ValueError(f"Longitude inválida: {user_lon} (deve estar entre -180 e 180).")
        if not (math.isfinite(radius_km) and 0.5 <= radius_km <= 200.0):
            raise ValueError(f"Raio inválido: {radius_km} km (use entre 0.5 e 200 km).")

        dlat = radius_km / 111.0
        dlon = radius_km / (111.0 * max(0.2, abs(math.cos(math.radians(user_lat)))))
        op_key = _normalize_operator_key(operator)
        band_nums = set(re.findall(r"\d+", band or ""))
        tu = (tech or "").upper()
        band_u = (band or "").upper()
        if ("EN-DC" in tu or "NSA" in tu) and band_u.startswith("B") and not band_u.startswith("N"):
            # Em EN-DC, se a banda passada for a âncora LTE (B3/B28), casa contra LTE; se for n78, contra NR
            tech_norm = "LTE"
        elif "5G" in tu or "NR" in tu:
            tech_norm = "NR"
        elif "4G" in tu or "LTE" in tu:
            tech_norm = "LTE"
        elif "3G" in tu or "WCDMA" in tu or "UMTS" in tu or "HSPA" in tu:
            tech_norm = "WCDMA"
        elif "2G" in tu or "GSM" in tu or "EDGE" in tu:
            tech_norm = "GSM"
        else:
            tech_norm = ""

        candidates = self.db.query_anatel_sites(
            south=user_lat - dlat,
            north=user_lat + dlat,
            west=user_lon - dlon,
            east=user_lon + dlon,
            limit=1500,
            ref_lat=user_lat,
            ref_lon=user_lon,
        )

        scored: List[Dict[str, Any]] = []
        for s in candidates:
            if op_key and op_key != _normalize_operator_key(s["entity"]):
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

            best_sector_any = None
            best_az_diff_any = 180.0
            for t in s["techs"]:
                tech_matches = (not tech_norm) or (t["tech"] == tech_norm)
                if tech_norm and t["tech"] == tech_norm:
                    matched_tech = True
                for b in t.get("bands", []):
                    site_bnums = set(re.findall(r"\d+", b.get("band") or ""))
                    if band_nums and (band_nums & site_bnums) and tech_matches:
                        matched_band = True
                for sec in t.get("sectors", []):
                    diff = angular_diff_deg(sec["azimuth"], tower_to_user)
                    if tech_matches and diff < best_az_diff:
                        best_az_diff = diff
                        best_sector = sec
                    if diff < best_az_diff_any:
                        best_az_diff_any = diff
                        best_sector_any = sec
            if best_sector is None and best_sector_any is not None:
                best_sector = best_sector_any
                best_az_diff = best_az_diff_any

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
