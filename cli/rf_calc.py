"""
Calculadora de RF (4G LTE EARFCN / 5G NR-ARFCN) e codificador de bitmasks
AT+EPBSEH para o modem Quectel RG500L-EU (MediaTek T750) no TP-Link NX620v.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Iterable, List, Optional, Tuple


@dataclass(frozen=True)
class LteBandInfo:
    band: int
    name: str
    duplex: str
    dl_low_mhz: float
    dl_earfcn_low: int
    dl_earfcn_high: int


# Tabela 3GPP TS 36.101 cobrindo todas as bandas suportadas pelo RG500L-EU e bandas comuns no Brasil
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

# Bandas 5G NR suportadas pelo RG500L-EU (faixas DL em MHz, 3GPP TS 38.104)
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

# Valores de fábrica observados em AT+EPBSEH=? no NX620v (Quectel RG500L-EU)
DEFAULT_EPBSEH_GSM = "0000009a"
DEFAULT_EPBSEH_UMTS = "00000091"
DEFAULT_EPBSEH_LTE = "880800D5000007A0"
DEFAULT_EPBSEH_NR = "080800D5000001A000003000"

SUPPORTED_UMTS_BANDS = [1, 5, 8]
SUPPORTED_LTE_BANDS = [1, 3, 5, 7, 8, 20, 28, 32, 38, 40, 41, 42, 43]
SUPPORTED_NR_BANDS = [1, 3, 5, 7, 8, 20, 28, 38, 40, 41, 77, 78]


def earfcn_to_info(earfcn: int) -> Optional[Tuple[LteBandInfo, float]]:
    """Converte um EARFCN 4G LTE em (LteBandInfo, freq_dl_mhz)."""
    for b in LTE_BANDS:
        if b.dl_earfcn_low <= earfcn <= b.dl_earfcn_high:
            freq = round(b.dl_low_mhz + 0.1 * (earfcn - b.dl_earfcn_low), 2)
            return b, freq
    return None


def nrarfcn_to_freq_mhz(nrarfcn: int) -> Optional[float]:
    """Converte NR-ARFCN 5G para frequência em MHz (3GPP TS 38.104)."""
    if 0 <= nrarfcn <= 599999:
        return round(0.005 * nrarfcn, 3)
    if 600000 <= nrarfcn <= 2016666:
        return round(3000.0 + 0.015 * (nrarfcn - 600000), 3)
    if 2016667 <= nrarfcn <= 3279165:
        return round(24250.08 + 0.06 * (nrarfcn - 2016667), 3)
    return None


def nrarfcn_to_bands(nrarfcn: int) -> Tuple[Optional[float], List[str]]:
    """Retorna (freq_mhz, lista_de_bandas_NR_compatíveis) para um NR-ARFCN."""
    freq = nrarfcn_to_freq_mhz(nrarfcn)
    if freq is None:
        return None, []
    matches = [name for _, name, lo, hi in NR_BANDS if lo <= freq <= hi]
    return freq, matches


def parse_band_list(spec: str, prefix: str = "") -> List[int]:
    """Aceita strings como 'B1,B3,B7', '1;3;7', 'n78', 'W1 W8' e retorna ints ordenados."""
    if not spec or not spec.strip():
        return []
    tokens = spec.replace(";", ",").replace(" ", ",").split(",")
    out = set()
    for tok in tokens:
        t = tok.strip().upper()
        if not t:
            continue
        if t[0] in ("B", "N", "W"):
            if prefix and t[0] != prefix.upper():
                raise ValueError(f"Banda '{tok}' incompatível com prefixo esperado '{prefix}'.")
            t = t[1:]
        if not t.isdigit():
            raise ValueError(f"Banda inválida: '{tok}'")
        out.add(int(t))
    return sorted(out)


def encode_epbseh_words(bands: Iterable[int], num_words: int) -> str:
    """
    Codifica números de banda (1-based) no formato de palavras 32-bit hex do AT+EPBSEH.
    Palavra 0 = bandas 1..32, Palavra 1 = bandas 33..64, Palavra 2 = bandas 65..96.
    """
    words = [0] * num_words
    for b in bands:
        if b < 1 or b > num_words * 32:
            raise ValueError(f"Banda {b} fora do limite (1..{num_words * 32}).")
        idx = (b - 1) // 32
        bit = (b - 1) % 32
        words[idx] |= 1 << bit
    return "".join(f"{w:08X}" for w in words)


def decode_epbseh_words(hex_str: str, prefix: str) -> List[str]:
    """Decodifica uma string hex do AT+EPBSEH em nomes de banda (ex.: ['B1', 'B3', 'B7'])."""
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
    """Faz parse de '+EPBSEH: \"gsm\",\"umts\",\"lte\",\"nr\"'."""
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


def format_arfcn_summary(value: int) -> str:
    """Retorna resumo legível de um número de canal (EARFCN 4G e/ou NR-ARFCN 5G)."""
    lines = [f"Canal: {value}"]
    lte = earfcn_to_info(value)
    if lte:
        band, freq = lte
        lines.append(f"  4G LTE : {band.name} [{band.duplex}] -> DL {freq:.2f} MHz (faixa {band.dl_earfcn_low}-{band.dl_earfcn_high})")
    else:
        lines.append("  4G LTE : fora das bandas LTE catalogadas")

    nr_freq, nr_bands = nrarfcn_to_bands(value)
    if nr_freq is not None and nr_bands:
        lines.append(f"  5G NR  : {nr_freq:.3f} MHz -> {', '.join(nr_bands)}")
    elif nr_freq is not None:
        lines.append(f"  5G NR  : {nr_freq:.3f} MHz (fora das bandas NR do RG500L-EU)")
    return "\n".join(lines)
