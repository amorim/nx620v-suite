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


# Tabela 3GPP TS 36.101 cobrindo todas as bandas suportadas pelo RG500L-EU e bandas comuns globais/Brasil
LTE_BANDS: List[LteBandInfo] = [
    LteBandInfo(1, "B1 (2100 MHz)", "FDD", 2110.0, 0, 599),
    LteBandInfo(2, "B2 (1900 MHz)", "FDD", 1930.0, 600, 1199),
    LteBandInfo(3, "B3 (1800 MHz)", "FDD", 1805.0, 1200, 1949),
    LteBandInfo(4, "B4 (1700/2100 AWS)", "FDD", 2110.0, 1950, 2399),
    LteBandInfo(5, "B5 (850 MHz)", "FDD", 869.0, 2400, 2649),
    LteBandInfo(7, "B7 (2600 MHz)", "FDD", 2620.0, 2750, 3449),
    LteBandInfo(8, "B8 (900 MHz)", "FDD", 925.0, 3450, 3799),
    LteBandInfo(12, "B12 (700 MHz a/b/c)", "FDD", 729.0, 5010, 5179),
    LteBandInfo(13, "B13 (700 MHz c)", "FDD", 746.0, 5180, 5279),
    LteBandInfo(14, "B14 (700 MHz PS)", "FDD", 758.0, 5280, 5379),
    LteBandInfo(17, "B17 (700 MHz b/c)", "FDD", 734.0, 5730, 5849),
    LteBandInfo(18, "B18 (850 MHz Lower)", "FDD", 860.0, 5850, 5999),
    LteBandInfo(19, "B19 (850 MHz Upper)", "FDD", 875.0, 6000, 6149),
    LteBandInfo(20, "B20 (800 MHz DD)", "FDD", 791.0, 6150, 6449),
    LteBandInfo(25, "B25 (1900+ MHz)", "FDD", 1930.0, 8040, 8689),
    LteBandInfo(26, "B26 (850+ MHz)", "FDD", 859.0, 8690, 9039),
    LteBandInfo(28, "B28 (700 MHz APT)", "FDD", 758.0, 9210, 9659),
    LteBandInfo(30, "B30 (2300 MHz WCS)", "FDD", 2350.0, 9770, 9869),
    LteBandInfo(32, "B32 (1500 MHz SDL)", "SDL", 1452.0, 9920, 10359),
    LteBandInfo(34, "B34 (2000 MHz TDD)", "TDD", 2010.0, 36200, 36349),
    LteBandInfo(38, "B38 (2600 MHz TDD)", "TDD", 2570.0, 37750, 38249),
    LteBandInfo(39, "B39 (1900 MHz TDD)", "TDD", 1880.0, 38250, 38649),
    LteBandInfo(40, "B40 (2300 MHz TDD)", "TDD", 2300.0, 38650, 39649),
    LteBandInfo(41, "B41 (2500 MHz TDD)", "TDD", 2496.0, 39650, 41589),
    LteBandInfo(42, "B42 (3500 MHz TDD)", "TDD", 3400.0, 41590, 43589),
    LteBandInfo(43, "B43 (3700 MHz TDD)", "TDD", 3600.0, 43590, 45589),
    LteBandInfo(46, "B46 (5200 MHz LAA)", "TDD", 5150.0, 46790, 54539),
    LteBandInfo(48, "B48 (3600 MHz CBRS)", "TDD", 3550.0, 55240, 56739),
    LteBandInfo(66, "B66 (AWS-3)", "FDD", 2110.0, 66436, 67335),
    LteBandInfo(71, "B71 (600 MHz DD)", "FDD", 617.0, 68586, 68935),
]

# Bandas 5G NR (faixas DL em MHz, 3GPP TS 38.104)
NR_BANDS: List[Tuple[int, str, float, float]] = [
    (1, "n1 (2100 MHz)", 2110.0, 2170.0),
    (2, "n2 (1900 MHz)", 1930.0, 1990.0),
    (3, "n3 (1800 MHz)", 1805.0, 1880.0),
    (5, "n5 (850 MHz)", 869.0, 894.0),
    (7, "n7 (2600 MHz)", 2620.0, 2690.0),
    (8, "n8 (900 MHz)", 925.0, 960.0),
    (12, "n12 (700 MHz)", 729.0, 746.0),
    (13, "n13 (700 MHz)", 746.0, 756.0),
    (14, "n14 (700 MHz PS)", 758.0, 768.0),
    (18, "n18 (850 MHz)", 860.0, 875.0),
    (20, "n20 (800 MHz)", 791.0, 821.0),
    (25, "n25 (1900+ MHz)", 1930.0, 1995.0),
    (26, "n26 (850+ MHz)", 859.0, 894.0),
    (28, "n28 (700 MHz)", 758.0, 803.0),
    (30, "n30 (2300 MHz)", 2350.0, 2360.0),
    (38, "n38 (2600 MHz TDD)", 2570.0, 2620.0),
    (40, "n40 (2300 MHz TDD)", 2300.0, 2400.0),
    (41, "n41 (2500 MHz TDD)", 2496.0, 2690.0),
    (48, "n48 (3600 MHz CBRS)", 3550.0, 3700.0),
    (66, "n66 (AWS-3)", 2110.0, 2200.0),
    (71, "n71 (600 MHz)", 617.0, 652.0),
    (77, "n77 (3300-4200 MHz)", 3300.0, 4200.0),
    (78, "n78 (3300-3800 MHz)", 3300.0, 3800.0),
    (79, "n79 (4500 MHz)", 4400.0, 5000.0),
    (257, "n257 (28 GHz mmWave)", 26500.0, 29500.0),
    (258, "n258 (26 GHz mmWave)", 24250.0, 27500.0),
    (260, "n260 (39 GHz mmWave)", 37000.0, 40000.0),
    (261, "n261 (28 GHz mmWave)", 27500.0, 28350.0),
]

# Valores de fábrica observados em AT+EPBSEH=? no NX620v (Quectel RG500L-EU)
DEFAULT_EPBSEH_GSM = "0000009a"
DEFAULT_EPBSEH_UMTS = "00000091"
DEFAULT_EPBSEH_LTE = "880800D5000007A0"
DEFAULT_EPBSEH_NR = "080800D5000001A000003000"

SUPPORTED_UMTS_BANDS = [1, 5, 8]
SUPPORTED_LTE_BANDS = [1, 3, 5, 7, 8, 20, 28, 32, 38, 40, 41, 42, 43]
SUPPORTED_NR_BANDS = [1, 3, 5, 7, 8, 20, 28, 38, 40, 41, 77, 78]


def format_plmn(mcc: str, mnc: str) -> str:
    """Formata MCC+MNC preservando MNCs de 3 dígitos (ex.: 310410) e completando 1 dígito com zero à esquerda."""
    c = (mcc or "").strip()
    n = (mnc or "").strip()
    if not c or not c.isdigit() or not n or not n.isdigit():
        return ""
    if len(n) == 1:
        n = n.zfill(2)
    return f"{c}{n}"


# Bandas 3G UMTS / WCDMA (3GPP TS 25.101)
UMTS_BANDS: List[Tuple[int, str, float, int, int]] = [
    (1, "W1 (2100 MHz)", 2112.4, 10562, 10838),
    (2, "W2 (1900 MHz)", 1932.4, 9662, 9938),
    (4, "W4 (1700/2100 AWS)", 2112.4, 1537, 1738),
    (5, "W5 (850 MHz)", 871.4, 4357, 4458),
    (8, "W8 (900 MHz)", 927.4, 2937, 3088),
]


def uarfcn_to_info(uarfcn: int) -> Optional[Tuple[int, str, float]]:
    """Converte UARFCN 3G DL em (band_num, band_name, freq_mhz)."""
    if 1007 <= uarfcn <= 1087:
        return 5, "W5 (850 MHz)", round(670.0 + 0.2 * uarfcn, 1)
    for band, name, low_mhz, ch_lo, ch_hi in UMTS_BANDS:
        if ch_lo <= uarfcn <= ch_hi:
            freq = round(low_mhz + 0.2 * (uarfcn - ch_lo), 1)
            return band, name, freq
    return None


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
    max_band = {"W": 32, "B": 64, "N": 96}.get(prefix.upper(), 96)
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
        bnum = int(t)
        if not (1 <= bnum <= max_band):
            raise ValueError(f"Banda {bnum} fora do intervalo suportado (1..{max_band}).")
        out.add(bnum)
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
    try:
        for word_idx in range(len(s) // 8):
            val = int(s[word_idx * 8 : (word_idx + 1) * 8], 16)
            for bit in range(32):
                if val & (1 << bit):
                    bands.append(f"{prefix}{word_idx * 32 + bit + 1}")
    except ValueError:
        return []
    return bands


def decode_epbseh_response(raw: str) -> dict:
    """Faz parse de '+EPBSEH: \"gsm\",\"umts\",\"lte\",\"nr\"'."""
    target_line = ""
    for ln in raw.replace("\r", "").splitlines():
        s = ln.strip()
        if s.startswith("+EPBSEH:"):
            target_line = s
            break
    if not target_line:
        return {}
    parts = [p.strip().strip('"') for p in target_line.split("+EPBSEH:", 1)[-1].split(",")]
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
    """Retorna resumo legível de um número de canal (UARFCN 3G, EARFCN 4G e/ou NR-ARFCN 5G)."""
    lines = [f"Canal: {value}"]
    umts = uarfcn_to_info(value)
    if umts:
        lines.append(f"  3G UMTS: {umts[1]} -> DL {umts[2]:.1f} MHz")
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
