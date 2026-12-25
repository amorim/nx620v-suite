#!/usr/bin/env python3
"""Extrai combos LTE CA, EN-DC (5G NSA) e 5G NR SA da sub-imagem md1drdi do NX620v (RG500L-EU / MT6890).

Uso:
    python extract_mtk_drdi_combos.py md1img.bin [--out-dir ./out] [--set 0|2]

Saídas geradas em --out-dir:
    - nx620v-rg500l-eu-combos.json            (JSON estruturado com Set 0/1 e Set 2)
    - nx620v-rg500l-eu-combos-set{N}.csv      (CSV agrupado por combo DL)
    - uecapabilityparser/nx620v-rg500l-eu-mtk-lte-ca.txt      (importável com -t M)
    - uecapabilityparser/nx620v-rg500l-eu-mtk-nr-trace.txt    (importável com -t MNR)
    - uecapabilityparser/nx620v-rg500l-eu-uecapabilityparser.json (Capabilities JSON)
"""

from __future__ import annotations

import argparse
import csv
import json
import os
import struct
import time
import uuid
from typing import Dict, List, Tuple

DRDI_MAGIC = b"md1drdi\x00"

BW_LTE = {0: "A", 1: "B", 2: "C", 3: "D", 4: "E", 5: "F", 6: ""}
DL_CC_LTE = {0: 1, 1: 2, 2: 2, 3: 3, 4: 4, 5: 5}
UL_CC_LTE = {0: 1, 1: 2, 2: 2, 6: 0}

BW_NR_DL = {0: "A", 1: "B", 2: "C", 3: "D", 4: "E"}
BW_NR_UL = {0: "A", 1: "B", 2: "C", 17: ""}
DL_CC_NR = {0: 1, 1: 2, 2: 2, 3: 3, 4: 4}
UL_CC_NR = {0: 1, 1: 2, 2: 2, 17: 0}

NR_BW_MAP = {
    1: (15, 20, False),
    3: (15, 40, False),
    5: (15, 20, False),
    7: (15, 40, False),
    8: (15, 20, False),
    20: (15, 20, False),
    28: (15, 20, False),
    38: (30, 40, False),
    40: (30, 100, True),
    41: (30, 100, True),
    77: (30, 100, True),
    78: (30, 100, True),
}

# Regiões da md1drdi para MOLY.NR15.R3.MD700.MP.V53.5.P124 (RG500L-EU)
DRDI_SETS = {
    0: {
        "lte_range": (0x228000, 0x247800),
        "nr_range": (0x27CC90, 0x285500),
        "nr_base_va": 0x6B614A40,
        "nr_extra_off": 0x28F0C0,
    },
    1: {
        "lte_range": (0x247800, 0x263800),
        "nr_range": (0x28FEF0, 0x298760),
        "nr_base_va": 0x6B614A40 - 0x13260,
        "nr_extra_off": 0x2A2320,
    },
    2: {
        "lte_range": (0x263800, 0x27C000),
        "nr_range": (0x2A3150, 0x2B1000),
        "nr_base_va": 0x6B614A40 - 2 * 0x13260,
        "nr_extra_off": 0x2BAE18,
    },
}


def locate_md1drdi(raw: bytes) -> bytes:
    """Localiza o cabeçalho mkimage MediaTek (0x58881688) de md1drdi dentro de md1img."""
    pos = 0
    while True:
        idx = raw.find(DRDI_MAGIC, pos)
        if idx == -1:
            raise ValueError("Sub-imagem 'md1drdi' não encontrada no arquivo fornecido.")
        hdr = idx - 8
        if hdr >= 0 and raw[hdr : hdr + 4] == b"\x88\x16\x88\x58":
            size = struct.unpack_from("<I", raw, hdr + 4)[0]
            data_off = hdr + 0x200
            return raw[data_off : data_off + size]
        pos = idx + 1


def slice_mimo(bands, flat_mimo, cc_map):
    out = []
    pos = 0
    for _, _, dl in bands:
        n = cc_map[dl]
        out.append(list(flat_mimo[pos : pos + n]))
        pos += n
    return out


def parse_lte_set(md1drdi: bytes, st: int, en: int):
    bases: Dict[int, int] = {}
    for o in range(st, en - 32, 4):
        f0, f1, c1, p1, c2, p2, c3, p3 = struct.unpack_from("<HHIIIIII", md1drdi, o)
        if (
            f0 == 1
            and 1 <= f1 <= 32
            and 1 <= c1 <= 6
            and 1 <= c2 <= 6
            and 1 <= c3 <= 6
            and 0x6B870000 <= p3 < p2 < p1 <= 0x6B892000
            and (p1 - p3) < 0x100
        ):
            b = p3 - (o + 0x1C)
            bases[b] = bases.get(b, 0) + 1
    base_va = max(bases, key=bases.get)

    by_bands: Dict[Tuple, Tuple[int, ...]] = {}
    o = st
    while o < en - 32:
        f0, f1, c1, p1, c2, p2, c3, p3 = struct.unpack_from("<HHIIIIII", md1drdi, o)
        if f0 == 1 and 1 <= c1 <= 6 and 1 <= c2 <= 6 and 1 <= c3 <= 6 and p3 == (o + 0x1C) + base_va:
            off1 = p1 - base_va
            off2 = p2 - base_va
            bands = tuple(tuple(md1drdi[off1 + i * 3 : off1 + (i + 1) * 3]) for i in range(c1))
            mimo = tuple(4 if m == 3 else 2 for m in md1drdi[off2 : off2 + c2])
            prev = by_bands.get(bands)
            if prev is None or sum(mimo) > sum(prev):
                by_bands[bands] = mimo
            o += 0x1C
        else:
            o += 4

    return sorted(by_bands.items(), key=lambda kv: (-sum(DL_CC_LTE[d] for _, _, d in kv[0]), kv[0]))


def parse_nr_set(md1drdi: bytes, st: int, en: int, base_va: int, extra_off: int):
    combos = []
    o = st
    while o < en - 16:
        _, w1, p1, p2 = struct.unpack_from("<4I", md1drdi, o)
        t1 = p1 - base_va
        t2 = p2 - base_va
        if w1 == 2 and (p1 == 0 or (o < t1 < o + 0x100)) and (o < t2 < o + 0x100):
            c2, pb2, cp2, pp2 = struct.unpack_from("<4I", md1drdi, t2)
            tb2 = pb2 - base_va
            tp2 = pp2 - base_va
            nr_b = tuple(tuple(md1drdi[tb2 + i * 3 : tb2 + (i + 1) * 3]) for i in range(c2))
            nr_p = tuple(tuple(md1drdi[tp2 + i * 2 : tp2 + (i + 1) * 2]) for i in range(cp2))
            if p1 == 0:
                combos.append(("SA", (), (), nr_b, nr_p))
            else:
                c1, pb1, cm1, pm1 = struct.unpack_from("<4I", md1drdi, t1)
                tb1 = pb1 - base_va
                tm1 = pm1 - base_va
                lte_b = tuple(tuple(md1drdi[tb1 + i * 3 : tb1 + (i + 1) * 3]) for i in range(c1))
                lte_m = tuple(tuple(md1drdi[tm1 + i * 2 : tm1 + (i + 1) * 2]) for i in range(cm1))
                combos.append(("ENDC", lte_b, lte_m, nr_b, nr_p))
            o += 16
        else:
            o += 4

    extra_map = {}
    eo = extra_off
    while eo < len(md1drdi) - 8:
        cid, b0, b1, b2, b3 = struct.unpack_from("<IBBBB", md1drdi, eo)
        if cid >= len(combos) or (cid == 0 and b0 == 0):
            break
        extra_map[cid] = (b0, b1, b2, b3)
        eo += 8

    endc_best = {}
    sa_best = {}
    for idx, (kind, lte_b, lte_m, nr_b, nr_p) in enumerate(combos):
        cid = len(combos) - 1 - idx
        ul_mimo = cid in extra_map
        nr_mimo = tuple(4 if p[1] == 1 else 2 for p in nr_p)
        if kind == "ENDC":
            lte_mimo = tuple(4 if m[1] == 1 else 2 for m in lte_m)
            key = (lte_b, nr_b)
            prev = endc_best.get(key)
            score = sum(lte_mimo) + sum(nr_mimo)
            if prev is None or score > prev[0]:
                endc_best[key] = (score, lte_mimo, nr_mimo, ul_mimo or (prev[3] if prev else False))
            elif ul_mimo:
                endc_best[key] = (prev[0], prev[1], prev[2], True)
        else:
            key = nr_b
            prev = sa_best.get(key)
            score = sum(nr_mimo)
            if prev is None or score > prev[0]:
                sa_best[key] = (score, nr_mimo, ul_mimo or (prev[2] if prev else False))
            elif ul_mimo:
                sa_best[key] = (prev[0], prev[1], True)

    endc_list = [
        (k[0], v[1], k[1], v[2], v[3])
        for k, v in sorted(
            endc_best.items(),
            key=lambda kv: (
                -sum(DL_CC_LTE[d] for _, _, d in kv[0][0]) - sum(DL_CC_NR[d] for _, _, d in kv[0][1]),
                kv[0][1],
                kv[0][0],
            ),
        )
    ]
    sa_list = [
        (k, v[1], v[2])
        for k, v in sorted(sa_best.items(), key=lambda kv: (-sum(DL_CC_NR[d] for _, _, d in kv[0]), kv[0]))
    ]
    return endc_list, sa_list


def export_uecapabilityparser(lte_combos, endc_combos, sa_combos, out_dir: str, set_idx: int):
    ucp_dir = os.path.join(out_dir, "uecapabilityparser")
    os.makedirs(ucp_dir, exist_ok=True)

    # 1. MEDIATEK CA_COMB_INFO (-t M)
    mtk_lte_lines: List[str] = []
    chunk_size = 100
    for c_idx in range(0, len(lte_combos), chunk_size):
        chunk = lte_combos[c_idx : c_idx + chunk_size]
        mtk_lte_lines.extend([
            f"2, {1000 + c_idx}, 61917901, 00:00:00:000 2024/05/28, MOD_ERRC_RCM, MOD_DHL, ERRC_RCM_SAP, MSG_ID_ERRC_RCM_UE_CA_COMB_INFO",
            "\tLocal_Parameter --> Len = 7968, Addr = 0x00000000",
            "\t\terrc_rcm_ue_ca_comb_info_struct = (struct)",
            f"\t\t\tca_total_num = 0x{len(chunk):08x}",
            "\t\t\tca_table = (struct)",
            f"\t\t\t\tband_comb = Array[{len(chunk)}]",
        ])
        for i, (bands, flat_mimo) in enumerate(chunk):
            per_band_mimo = slice_mimo(bands, flat_mimo, DL_CC_LTE)
            mtk_lte_lines.extend([
                f"\t\t\t\t\tband_comb[{i}] = (struct)",
                f"\t\t\t\t\t\tband_param_num = 0x{len(bands):02x}",
                "\t\t\t\t\t\tband_param = Array[5]",
            ])
            for j in range(5):
                mtk_lte_lines.append(f"\t\t\t\t\t\t\tband_param[{j}] = (struct)")
                if j < len(bands):
                    bd, ul, dl = bands[j]
                    mtk_lte_lines.append(f"\t\t\t\t\t\t\t\tband = 0x{bd:04x}")
                    mtk_lte_lines.append(f"\t\t\t\t\t\t\t\tca_bw_clas_ul = 0x{ul:02x}")
                    mtk_lte_lines.append(f"\t\t\t\t\t\t\t\tca_bw_clas_dl = 0x{dl:02x}")
                else:
                    mtk_lte_lines.append("\t\t\t\t\t\t\t\tband = 0x0000")
                    mtk_lte_lines.append("\t\t\t\t\t\t\t\tca_bw_clas_ul = 0x06")
                    mtk_lte_lines.append("\t\t\t\t\t\t\t\tca_bw_clas_dl = 0x06")
            mtk_lte_lines.append("\t\t\t\t\t\tband_mimo = Array[5]")
            for j in range(5):
                mtk_lte_lines.append(f"\t\t\t\t\t\t\tband_mimo[{j}] = (struct)")
                if j < len(bands):
                    enum_s = (
                        "ERRC_CAPA_CA_MIMO_CAPA_FOUR_LAYERS (enum 1)"
                        if max(per_band_mimo[j]) == 4
                        else "ERRC_CAPA_CA_MIMO_CAPA_TWO_LAYERS (enum 0)"
                    )
                    mtk_lte_lines.append(f"\t\t\t\t\t\t\t\tmimo_cap_dl_r10 = {enum_s}")
                else:
                    mtk_lte_lines.append("\t\t\t\t\t\t\t\tmimo_cap_dl_r10 = ERRC_CAPA_CA_MIMO_CAPA_NONE (enum 3)")
        mtk_lte_lines.append(f"\t\t\t\tbandwidth_comb_set = Array[{len(chunk)}]")
        for i in range(len(chunk)):
            mtk_lte_lines.append(f"\t\t\t\t\tbandwidth_comb_set[{i}] = 0x80000000")

    with open(os.path.join(ucp_dir, "nx620v-rg500l-eu-mtk-lte-ca.txt"), "w", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(mtk_lte_lines) + "\n")

    # 2. MEDIATEK NR Trace Log (-t MNR)
    nr_dl_fspcc_id, nr_ul_fspcc_id = {}, {}
    eutra_dl_fs_id, eutra_ul_fs_id = {}, {}
    nr_dl_fs_id, nr_ul_fs_id = {}, {}
    fsc_id_map = {}

    def get_nr_dl_fspcc(band, mimo):
        key = (*NR_BW_MAP[band], mimo)
        return nr_dl_fspcc_id.setdefault(key, len(nr_dl_fspcc_id) + 1)

    def get_nr_ul_fspcc(band, ul_layers):
        key = (*NR_BW_MAP[band], ul_layers)
        return nr_ul_fspcc_id.setdefault(key, len(nr_ul_fspcc_id) + 1)

    def get_fs(mapping, tup):
        return 0 if not tup else mapping.setdefault(tup, len(mapping) + 1)

    def get_fsc(du_pairs):
        key = tuple(du_pairs)
        return fsc_id_map.setdefault(key, len(fsc_id_map) + 1)

    seq = 0
    nr_lines: List[str] = []

    def hdr(msg: str) -> str:
        nonlocal seq
        seq += 1
        return f"{seq}, {seq}, {seq}, 00:00:00:000 2024/05/28, 00:00:00:000000 2024/05/28, MOD_NRRC_MAIN, MOD_NRRC_MAIN_BASELINE_TRACE_INFO_H, {msg}"

    ca_idx = 0
    for nr_b, flat_nr_mimo, has_ul_mimo in sa_combos:
        per_nr_mimo = slice_mimo(nr_b, flat_nr_mimo, DL_CC_NR)
        dl_parts, ul_parts, du_pairs = [], [], []
        for (bd, ul, dl), mlist in zip(nr_b, per_nr_mimo):
            dl_parts.append(f"N{bd}{BW_NR_DL[dl]}")
            if ul != 17:
                ul_parts.append(f"N{bd}{BW_NR_UL[ul]}")
                ul_l = 2 if (has_ul_mimo and bd in {41, 77, 78}) else 1
                ul_fs = get_fs(nr_ul_fs_id, tuple([get_nr_ul_fspcc(bd, ul_l)] * (2 if ul in (1, 2) else 1)))
            else:
                ul_parts.append("0")
                ul_fs = 0
            dl_fs = get_fs(nr_dl_fs_id, tuple(get_nr_dl_fspcc(bd, m) for m in mlist))
            du_pairs.append(f"[N{dl_fs}/N{ul_fs}]")
        fsc = get_fsc(du_pairs)
        nr_lines.append(hdr(f"[CAP]CA idx [{ca_idx}] NL1 bc, num[{len(dl_parts)}] DL: {'_'.join(dl_parts)}__0_ UL: {'_'.join(ul_parts)}__0_ FSC[{fsc}], BC info[NRRC_UE_CAP_BC_RPT_INFO_PASS]"))
        ca_idx += 1

    for lte_b, flat_lte_mimo, nr_b, flat_nr_mimo, has_ul_mimo in endc_combos:
        per_lte_mimo = slice_mimo(lte_b, flat_lte_mimo, DL_CC_LTE)
        per_nr_mimo = slice_mimo(nr_b, flat_nr_mimo, DL_CC_NR)
        dl_parts, ul_parts, du_pairs = [], [], []
        for (bd, ul, dl), mlist in zip(lte_b, per_lte_mimo):
            dl_parts.append(f"B{bd}{BW_LTE[dl]}")
            if ul != 6:
                ul_parts.append(f"B{bd}{BW_LTE[ul]}")
                ul_fs = get_fs(eutra_ul_fs_id, tuple([1] * UL_CC_LTE[ul]))
            else:
                ul_parts.append("0")
                ul_fs = 0
            dl_fs = get_fs(eutra_dl_fs_id, tuple(1 if m == 4 else 2 for m in mlist))
            du_pairs.append(f"[E{dl_fs}/E{ul_fs}]")
        for (bd, ul, dl), mlist in zip(nr_b, per_nr_mimo):
            dl_parts.append(f"N{bd}{BW_NR_DL[dl]}")
            if ul != 17:
                ul_parts.append(f"N{bd}{BW_NR_UL[ul]}")
                ul_l = 2 if (has_ul_mimo and bd in {41, 77, 78}) else 1
                ul_fs = get_fs(nr_ul_fs_id, tuple([get_nr_ul_fspcc(bd, ul_l)] * (2 if ul in (1, 2) else 1)))
            else:
                ul_parts.append("0")
                ul_fs = 0
            dl_fs = get_fs(nr_dl_fs_id, tuple(get_nr_dl_fspcc(bd, m) for m in mlist))
            du_pairs.append(f"[N{dl_fs}/N{ul_fs}]")
        fsc = get_fsc(du_pairs)
        nr_lines.append(hdr(f"[CAP]CA idx [{ca_idx}] NL1 bc, num[{len(dl_parts)}] DL: {'_'.join(dl_parts)}__0_ UL: {'_'.join(ul_parts)}__0_ FSC[{fsc}], BC info[NRRC_UE_CAP_BC_RPT_INFO_PASS]"))
        ca_idx += 1

    for du_pairs, fid in sorted(fsc_id_map.items(), key=lambda x: x[1]):
        padded = list(du_pairs) + ["[_0/_0]"] * max(0, 12 - len(du_pairs))
        nr_lines.append(hdr(f"[CAP] FSC[{fid}], D/U{''.join(padded)}"))
    for fspccs, fid in sorted(nr_dl_fs_id.items(), key=lambda x: x[1]):
        p = list(fspccs) + [0] * (8 - len(fspccs))
        nr_lines.append(hdr(f"[CAP] NR DL FS[{fid}], FSDLpCC ID" + "".join(f"[{x}]" for x in p)))
    for fspccs, fid in sorted(nr_ul_fs_id.items(), key=lambda x: x[1]):
        p = list(fspccs) + [0] * (4 - len(fspccs))
        nr_lines.append(hdr(f"[CAP] NR UL FS[{fid}], FSULpCC ID" + "".join(f"[{x}]" for x in p)))
    for (scs, bw, bw90, mimo), fid in sorted(nr_dl_fspcc_id.items(), key=lambda x: x[1]):
        m_str = "NL1_CAP_DL_FOUR_LAYER" if mimo == 4 else "NL1_CAP_DL_TWO_LAYER"
        b90_s = "NL1_CAP_SUPPORT" if bw90 else "NL1_CAP_NOT_SUPPORT"
        nr_lines.append(hdr(f"[CAP] NR DL FSpCC[{fid}], scs[NL1_CAP_SCS_{scs}KHZ], bw[NL1_CAP_BW{bw}], bw90m[{b90_s}], mimo[{m_str}], modulation[NL1_CAP_256QAM]"))
    for (scs, bw, bw90, ul_l), fid in sorted(nr_ul_fspcc_id.items(), key=lambda x: x[1]):
        m_str = "NL1_CAP_UL_TWO_LAYER" if ul_l == 2 else "NL1_CAP_UL_ONE_LAYER"
        b90_s = "NL1_CAP_SUPPORT" if bw90 else "NL1_CAP_NOT_SUPPORT"
        nr_lines.append(hdr(f"[CAP] NR UL FSpCC[{fid}], scs[NL1_CAP_SCS_{scs}KHZ], bw[NL1_CAP_BW{bw}], bw90m[{b90_s}], cb_mimo[{m_str}], modulation[NL1_CAP_256QAM]"))
    for fspccs, fid in sorted(eutra_dl_fs_id.items(), key=lambda x: x[1]):
        p = list(fspccs) + [0] * (5 - len(fspccs))
        nr_lines.append(hdr(f"[CAP] EUTRA DL FS[{fid}], FSDLpCC ID" + "".join(f"[{x}]" for x in p)))
    for fspccs, fid in sorted(eutra_ul_fs_id.items(), key=lambda x: x[1]):
        p = list(fspccs) + [0] * (5 - len(fspccs))
        nr_lines.append(hdr(f"[CAP] EUTRA UL FS[{fid}], FSULpCC ID" + "".join(f"[{x}]" for x in p)))
    nr_lines.append(hdr("[CAP] EUTRA DL FSpCC[1], fourLayerTM3_TM4[NL1_CAP_SUPPORT], mimo[NL1_EUTRA_CAP_DL_FOUR_LAYER], CSI_Proc[255]"))
    nr_lines.append(hdr("[CAP] EUTRA DL FSpCC[2], fourLayerTM3_TM4[NL1_CAP_NOT_SUPPORT], mimo[NL1_EUTRA_CAP_DL_TWO_LAYER], CSI_Proc[255]"))
    nr_lines.append(hdr("[CAP] EUTRA UL FSpCC[1], mimo[NL1_EUTRA_CAP_UL_ONE_LAYER], 256qam[NL1_CAP_SUPPORT]"))

    with open(os.path.join(ucp_dir, "nx620v-rg500l-eu-mtk-nr-trace.txt"), "w", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(nr_lines) + "\n")

    # 3. Native uecapabilityparser Capabilities JSON
    def mimo_obj(mlist):
        return {"type": "single", "value": mlist[0]} if len(set(mlist)) == 1 else {"type": "mixed", "value": mlist}

    lte_json = []
    for bands, flat_mimo in lte_combos:
        comps = []
        for (bd, ul, dl), ml in zip(bands, slice_mimo(bands, flat_mimo, DL_CC_LTE)):
            c = {"band": bd, "bwClassDl": BW_LTE[dl], "mimoDl": mimo_obj(ml)}
            if ul != 6:
                c["bwClassUl"] = BW_LTE[ul]
                c["mimoUl"] = {"type": "single", "value": 1}
            comps.append(c)
        comps.sort(key=lambda c: (-c["band"], c["bwClassDl"]))
        lte_json.append({"components": comps, "bcs": {"type": "single", "value": 0}})

    endc_json = []
    for lte_b, flat_lm, nr_b, flat_nm, has_ul_mimo in endc_combos:
        lcomps, ncomps = [], []
        for (bd, ul, dl), ml in zip(lte_b, slice_mimo(lte_b, flat_lm, DL_CC_LTE)):
            c = {"band": bd, "bwClassDl": BW_LTE[dl], "mimoDl": mimo_obj(ml)}
            if ul != 6:
                c["bwClassUl"] = BW_LTE[ul]
                c["mimoUl"] = {"type": "single", "value": 1}
            lcomps.append(c)
        for (bd, ul, dl), ml in zip(nr_b, slice_mimo(nr_b, flat_nm, DL_CC_NR)):
            scs, bw, bw90 = NR_BW_MAP[bd]
            c = {
                "band": bd, "bwClassDl": BW_NR_DL[dl], "mimoDl": mimo_obj(ml),
                "modulationDl": {"type": "single", "value": "qam256"},
                "maxScs": scs, "maxBwDl": {"type": "single", "value": bw},
            }
            if bw90:
                c["bw90mhzSupported"] = True
            if ul != 17:
                ul_l = 2 if (has_ul_mimo and bd in {41, 77, 78}) else 1
                c["bwClassUl"] = BW_NR_UL[ul]
                c["mimoUl"] = {"type": "single", "value": ul_l}
                c["modulationUl"] = {"type": "single", "value": "qam256"}
                c["maxBwUl"] = {"type": "single", "value": bw}
            ncomps.append(c)
        lcomps.sort(key=lambda c: (-c["band"], c["bwClassDl"]))
        ncomps.sort(key=lambda c: (-c["band"], c["bwClassDl"]))
        endc_json.append({"componentsLte": lcomps, "componentsNr": ncomps})

    sa_json = []
    for nr_b, flat_nm, has_ul_mimo in sa_combos:
        ncomps = []
        for (bd, ul, dl), ml in zip(nr_b, slice_mimo(nr_b, flat_nm, DL_CC_NR)):
            scs, bw, bw90 = NR_BW_MAP[bd]
            c = {
                "band": bd, "bwClassDl": BW_NR_DL[dl], "mimoDl": mimo_obj(ml),
                "modulationDl": {"type": "single", "value": "qam256"},
                "maxScs": scs, "maxBwDl": {"type": "single", "value": bw},
            }
            if bw90:
                c["bw90mhzSupported"] = True
            if ul != 17:
                ul_l = 2 if (has_ul_mimo and bd in {41, 77, 78}) else 1
                c["bwClassUl"] = BW_NR_UL[ul]
                c["mimoUl"] = {"type": "single", "value": ul_l}
                c["modulationUl"] = {"type": "single", "value": "qam256"}
                c["maxBwUl"] = {"type": "single", "value": bw}
            ncomps.append(c)
        ncomps.sort(key=lambda c: (-c["band"], c["bwClassDl"]))
        sa_json.append({"components": ncomps})

    lte_4x4 = {1, 3, 7, 38, 40, 41, 42, 43}
    nr_4x4 = {1, 3, 7, 38, 40, 41, 77, 78}
    ucp_cap = {
        "lteca": lte_json,
        "lteBands": [
            {
                "band": b,
                "mimoDl": {"type": "single", "value": 4 if b in lte_4x4 else 2},
                **({} if b == 32 else {"mimoUl": {"type": "single", "value": 1}}),
            }
            for b in [1, 3, 5, 7, 8, 20, 28, 32, 38, 40, 41, 42, 43]
        ],
        "nrBands": [
            {
                "band": b,
                "mimoDl": {"type": "single", "value": 4 if b in nr_4x4 else 2},
                "mimoUl": {"type": "single", "value": 2 if b in {41, 77, 78} else 1},
            }
            for b in [1, 3, 5, 7, 8, 20, 28, 38, 40, 41, 77, 78]
        ],
        "endc": endc_json,
        "nrca": sa_json,
        "logType": "MNR",
        "metadata": {
            "description": f"TP-Link NX620v (Quectel RG500L-EU / MT6890) extracted from md1drdi Set {set_idx}",
            "firmware": "RG500LEUACR04A01M1G_OCPU_BAF_20.200.20.200 / MOLY.NR15.R3.MD700.MP.V53.5.P124",
            "drdiSet": str(set_idx),
        },
        "id": str(uuid.uuid4()),
        "parserVersion": "0.5.0",
        "timestamp": int(time.time() * 1000),
    }
    with open(os.path.join(ucp_dir, "nx620v-rg500l-eu-uecapabilityparser.json"), "w", encoding="utf-8", newline="\n") as f:
        json.dump(ucp_cap, f, indent=2)


def main():
    ap = argparse.ArgumentParser(description="Extrai combos LTE CA, EN-DC e 5G NR SA de md1img (MT6890 / RG500L-EU).")
    ap.add_argument("md1img", help="Caminho para dump da partição md1img (/dev/mtd17 ou /dev/mtd30)")
    ap.add_argument("--out-dir", default=".", help="Diretório de saída (padrão: diretório atual)")
    ap.add_argument("--set", type=int, choices=[0, 1, 2], default=0, help="DRDI RF Set (padrão: 0)")
    args = ap.parse_args()

    with open(args.md1img, "rb") as f:
        raw = f.read()

    md1drdi = locate_md1drdi(raw)
    cfg = DRDI_SETS[args.set]
    lte_combos = parse_lte_set(md1drdi, *cfg["lte_range"])
    endc_combos, sa_combos = parse_nr_set(md1drdi, *cfg["nr_range"], cfg["nr_base_va"], cfg["nr_extra_off"])

    export_uecapabilityparser(lte_combos, endc_combos, sa_combos, args.out_dir, args.set)
    print(f"DRDI Set {args.set}: LTE CA={len(lte_combos)}, EN-DC={len(endc_combos)}, NR SA={len(sa_combos)} exportados em {args.out_dir}/uecapabilityparser/")


if __name__ == "__main__":
    main()
