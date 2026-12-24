"""Cálculos de RF (LTE/NR), bitmasks AT+EPBSEH e geometria geodésica (distância/azimute)."""

from __future__ import annotations

import math
from dataclasses import dataclass
from typing import Dict, Iterable, List, Optional, Tuple


@dataclass(frozen=True)
class LteBandInfo:
    band: int
    name: str
    duplex: str
    dl_low_mhz: float
    dl_earfcn_low: int
    dl_earfcn_high: int


LTE_BANDS: List[LteBandInfo] = [
    LteBandInfo(1, "B1 (2100 MHz)", "FDD", 2110.0, 0, 599),
    LteBandInfo(2, "B2 (1900 MHz)", "FDD", 1930.0, 600, 1199),
    LteBandInfo(3, "B3 (1800 MHz)", "FDD", 1805.0, 1200, 1949),
    LteBandInfo(4, "B4 (1700/2100 AWS)", "FDD", 2110.0, 1950, 2399),
    LteBandInfo(5, "B5 (850 MHz)", "FDD", 869.0, 2400, 2649),
    LteBandInfo(7, "B7 (2600 MHz)", "FDD", 2620.0, 2750, 3449),
    LteBandInfo(8, "B8 (900 MHz)", "FDD", 925.0, 3450, 3799),
    LteBandInfo(20, "B20 (800 MHz DD)", "FDD", 791.0, 6150, 6449),
    LteBandInfo(28, "B28 (700 MHz APT)", "FDD", 758.0, 9210, 9659),
    LteBandInfo(32, "B32 (1500 MHz SDL)", "SDL", 1452.0, 9920, 10359),
    LteBandInfo(38, "B38 (2600 MHz TDD)", "TDD", 2570.0, 37750, 38249),
    LteBandInfo(40, "B40 (2300 MHz TDD)", "TDD", 2300.0, 38650, 39649),
    LteBandInfo(41, "B41 (2500 MHz TDD)", "TDD", 2496.0, 39650, 41589),
    LteBandInfo(42, "B42 (3500 MHz TDD)", "TDD", 3400.0, 41590, 43589),
    LteBandInfo(43, "B43 (3700 MHz TDD)", "TDD", 3600.0, 43590, 45589),
    LteBandInfo(66, "B66 (AWS-3)", "FDD", 2110.0, 66436, 67335),
]

NR_BANDS: List[Tuple[int, str, float, float]] = [
    (1, "n1 (2100 MHz)", 2110.0, 2170.0),
    (3, "n3 (1800 MHz)", 1805.0, 1880.0),
    (5, "n5 (850 MHz)", 869.0, 894.0),
    (7, "n7 (2600 MHz)", 2620.0, 2690.0),
    (8, "n8 (900 MHz)", 925.0, 960.0),
    (20, "n20 (800 MHz)", 791.0, 821.0),
    (28, "n28 (700 MHz)", 758.0, 803.0),
    (38, "n38 (2600 MHz TDD)", 2570.0, 2620.0),
    (40, "n40 (2300 MHz TDD)", 2300.0, 2400.0),
    (41, "n41 (2500 MHz TDD)", 2496.0, 2690.0),
    (77, "n77 (3300-4200 MHz)", 3300.0, 4200.0),
    (78, "n78 (3300-3800 MHz)", 3300.0, 3800.0),
]

PLMN_OPERATORS_BR: Dict[str, str] = {
    "72402": "TIM",
    "72403": "TIM",
    "72404": "TIM",
    "72405": "Claro",
    "72406": "Vivo",
    "72410": "Vivo",
    "72411": "Vivo",
    "72415": "Sercomtel",
    "72416": "Oi",
    "72417": "Surf",
    "72423": "Vivo",
    "72431": "Oi",
    "72432": "Algar",
    "72433": "Algar",
    "72434": "Algar",
    "72435": "Vivo Starlink (D2D)",
    "72439": "Nextel / Claro",
    "72454": "Brisanet",
    "72499": "Unifique / Regional",
}

DEFAULT_EPBSEH_GSM = "0000009a"
DEFAULT_EPBSEH_UMTS = "00000091"
DEFAULT_EPBSEH_LTE = "880800D5000007A0"
DEFAULT_EPBSEH_NR = "080800D5000001A000003000"

SUPPORTED_UMTS_BANDS = [1, 5, 8]
SUPPORTED_LTE_BANDS = [1, 3, 5, 7, 8, 20, 28, 32, 38, 40, 41, 42, 43]
SUPPORTED_NR_BANDS = [1, 3, 5, 7, 8, 20, 28, 38, 40, 41, 77, 78]


def earfcn_to_info(earfcn: int) -> Optional[Tuple[LteBandInfo, float]]:
    for b in LTE_BANDS:
        if b.dl_earfcn_low <= earfcn <= b.dl_earfcn_high:
            freq = round(b.dl_low_mhz + 0.1 * (earfcn - b.dl_earfcn_low), 2)
            return b, freq
    return None


def nrarfcn_to_freq_mhz(nrarfcn: int) -> Optional[float]:
    if 0 <= nrarfcn <= 599999:
        return round(0.005 * nrarfcn, 3)
    if 600000 <= nrarfcn <= 2016666:
        return round(3000.0 + 0.015 * (nrarfcn - 600000), 3)
    if 2016667 <= nrarfcn <= 3279165:
        return round(24250.08 + 0.06 * (nrarfcn - 2016667), 3)
    return None


def nrarfcn_to_bands(nrarfcn: int) -> Tuple[Optional[float], List[str]]:
    freq = nrarfcn_to_freq_mhz(nrarfcn)
    if freq is None:
        return None, []
    matches = [name for _, name, lo, hi in NR_BANDS if lo <= freq <= hi]
    return freq, matches


def encode_epbseh_words(bands: Iterable[int], num_words: int) -> str:
    words = [0] * num_words
    for b in bands:
        if b < 1 or b > num_words * 32:
            raise ValueError(f"Banda {b} fora do limite (1..{num_words * 32}).")
        idx = (b - 1) // 32
        bit = (b - 1) % 32
        words[idx] |= 1 << bit
    return "".join(f"{w:08X}" for w in words)


def decode_epbseh_words(hex_str: str, prefix: str) -> List[str]:
    s = hex_str.strip().strip('"')
    if not s or len(s) % 8 != 0:
        return []
    bands: List[str] = []
    for word_idx in range(len(s) // 8):
        val = int(s[word_idx * 8 : (word_idx + 1) * 8], 16)
        for bit in range(32):
            if val & (1 << bit):
                bands.append(f"{prefix}{word_idx * 32 + bit + 1}")
    return bands


def decode_epbseh_response(raw: str) -> dict:
    target_line = ""
    for ln in raw.replace("\r", "").splitlines():
        if "+EPBSEH:" in ln:
            target_line = ln
            break
    if not target_line:
        return {}
    parts = [p.strip().strip('"') for p in target_line.split(":", 1)[-1].split(",")]
    if len(parts) < 4:
        return {}
    return {
        "gsm_hex": parts[0],
        "umts_hex": parts[1],
        "lte_hex": parts[2],
        "nr_hex": parts[3],
        "umts": decode_epbseh_words(parts[1], "W"),
        "lte": decode_epbseh_words(parts[2], "B"),
        "nr": decode_epbseh_words(parts[3], "N"),
    }


def plmn_to_operator(mcc: str, mnc: str) -> str:
    code = f"{mcc.strip()}{mnc.strip().zfill(2)}" if mcc and mnc else ""
    return PLMN_OPERATORS_BR.get(code, code or "-")


def haversine_km(lat1: float, lon1: float, lat2: float, lon2: float) -> float:
    r = 6371.0088
    p1, p2 = math.radians(lat1), math.radians(lat2)
    dp = math.radians(lat2 - lat1)
    dl = math.radians(lon2 - lon1)
    a = math.sin(dp / 2) ** 2 + math.cos(p1) * math.cos(p2) * math.sin(dl / 2) ** 2
    return 2 * r * math.asin(min(1.0, math.sqrt(a)))


def bearing_deg(lat1: float, lon1: float, lat2: float, lon2: float) -> float:
    p1, p2 = math.radians(lat1), math.radians(lat2)
    dl = math.radians(lon2 - lon1)
    y = math.sin(dl) * math.cos(p2)
    x = math.cos(p1) * math.sin(p2) - math.sin(p1) * math.cos(p2) * math.cos(dl)
    return (math.degrees(math.atan2(y, x)) + 360.0) % 360.0


def angular_diff_deg(a: float, b: float) -> float:
    d = abs((a - b + 180.0) % 360.0 - 180.0)
    return d


def parse_cell_id_to_enb(cell_id_hex: str, rat: int) -> Tuple[Optional[int], Optional[int]]:
    """Extrai (eNB/gNB ID, sector/cell index) de um Cell ID hexadecimal."""
    s = (cell_id_hex or "").strip().strip('"')
    if not s or set(s.upper()) <= {"F", "0"}:
        return None, None
    try:
        val = int(s, 16)
    except ValueError:
        if s.isdigit():
            val = int(s)
        else:
            return None, None
    if val <= 0:
        return None, None
    if rat == 7:  # LTE 28-bit ECI = 20-bit eNB + 8-bit sector
        return val >> 8, val & 0xFF
    if rat in (8, 11):  # NR 36-bit NCI (tipicamente 22..24 bits gNB, 12..14 bits sector; Vivo usa 24/12 ou 22/14)
        return val >> 12, val & 0xFFF
    return val, None
