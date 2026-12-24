"""
Controlador SSH + AT (via mipc_wan_cli --at_cmd) para o modem Quectel RG500L-EU
(MediaTek T750) dentro do TP-Link NX620v.

Zero dependências externas: usa o cliente OpenSSH do sistema (ssh -4 -T) com
SSH_ASKPASS temporário removido automaticamente ao término de cada execução.
"""

from __future__ import annotations

import os
import re
import shlex
import subprocess
import tempfile
import time
from dataclasses import dataclass
from typing import Dict, List, Optional, Sequence

from rf_calc import (
    DEFAULT_EPBSEH_GSM,
    DEFAULT_EPBSEH_LTE,
    DEFAULT_EPBSEH_NR,
    DEFAULT_EPBSEH_UMTS,
    decode_epbseh_response,
    earfcn_to_info,
    encode_epbseh_words,
    nrarfcn_to_bands,
)
from tplink_api import TPLinkGDPRClient


RAT_CODES: Dict[str, int] = {
    "2g": 0,
    "3g": 1,
    "4g": 3,
    "4g3g": 5,
    "5g": 15,
    "5g4g": 19,
    "4g5g": 19,
    "auto": 22,
}

RAT_NAMES: Dict[int, str] = {
    0: "2G (GSM)",
    1: "3G (WCDMA)",
    2: "3G (WCDMA)",
    3: "4G (LTE)",
    5: "4G+3G",
    7: "4G (LTE)",
    11: "5G (NR)",
    15: "5G Only (NR)",
    19: "5G+4G (NR+LTE)",
    22: "5G+4G+3G (Auto)",
    255: "Sem serviço / Buscando",
}

E5GOPT_CODES: Dict[str, int] = {
    "off": 1,
    "sa": 3,
    "nsa": 5,
    "both": 7,
}

E5GOPT_NAMES: Dict[int, str] = {
    1: "5G Desativado (1)",
    3: "5G SA Only (3)",
    5: "5G NSA Only (5)",
    7: "5G SA + NSA (7)",
}


@dataclass
class CellEntry:
    is_serving: bool
    rat: int
    rat_name: str
    cell_id: str
    tac: str
    mcc: str
    mnc: str
    pci: Optional[int]
    arfcn: Optional[int]
    band_label: str
    freq_mhz: Optional[float]
    rsrp_dbm: Optional[float]
    rsrq_db: Optional[float]
    sinr_db: Optional[float]


class ModemATError(RuntimeError):
    pass


class RG500LModem:
    """Controlador AT via SSH -> mipc_wan_cli --at_cmd."""

    def __init__(
        self,
        host: str = "192.168.1.1",
        ssh_user: str = "admin",
        ssh_password: str = "",
        ssh_port: int = 22,
        api_client: Optional[TPLinkGDPRClient] = None,
        timeout: float = 20.0,
    ):
        self.host = host
        self.ssh_user = ssh_user
        self.ssh_password = ssh_password
        self.ssh_port = ssh_port
        self.api_client = api_client
        self.timeout = timeout

    def _run_ssh_script(self, script_lines: Sequence[str], retry_enable_ssh: bool = True) -> str:
        script = "\n".join(script_lines) + "\nexit\n"
        askpass_path = None
        try:
            if os.name == "nt":
                fd, askpass_path = tempfile.mkstemp(prefix="nx620v_ap_", suffix=".cmd")
                with os.fdopen(fd, "w", encoding="ascii") as f:
                    # Escapa caracteres especiais de batch
                    escaped = (
                        self.ssh_password.replace("^", "^^")
                        .replace("&", "^&")
                        .replace("|", "^|")
                        .replace("<", "^<")
                        .replace(">", "^>")
                        .replace("%", "%%")
                    )
                    f.write(f"@echo {escaped}\r\n")
            else:
                fd, askpass_path = tempfile.mkstemp(prefix="nx620v_ap_", suffix=".sh")
                with os.fdopen(fd, "w", encoding="utf-8") as f:
                    f.write("#!/bin/sh\nprintf '%s\\n' " + shlex.quote(self.ssh_password) + "\n")
                os.chmod(askpass_path, 0o700)

            env = os.environ.copy()
            env["SSH_ASKPASS"] = askpass_path
            env["SSH_ASKPASS_REQUIRE"] = "force"
            env["DISPLAY"] = "none"

            null_dev = "NUL" if os.name == "nt" else "/dev/null"
            cmd = [
                "ssh",
                "-4",
                "-T",
                "-p",
                str(self.ssh_port),
                "-o",
                "StrictHostKeyChecking=no",
                "-o",
                f"UserKnownHostsFile={null_dev}",
                "-o",
                "ConnectTimeout=6",
                "-o",
                "PubkeyAuthentication=no",
                f"{self.ssh_user}@{self.host}",
            ]
            proc = subprocess.run(
                cmd,
                input=script.encode("utf-8"),
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                env=env,
                timeout=self.timeout,
            )
            stdout = proc.stdout.decode("utf-8", errors="replace")
            stderr = proc.stderr.decode("utf-8", errors="replace")

            if (
                proc.returncode != 0
                and retry_enable_ssh
                and self.api_client is not None
                and ("refused" in stderr.lower() or "banner exchange" in stderr.lower() or "timed out" in stderr.lower())
            ):
                self.api_client.ensure_ssh_enabled(lifetime=7200, force_restart=True)
                time.sleep(0.8)
                return self._run_ssh_script(script_lines, retry_enable_ssh=False)

            if proc.returncode != 0 and not stdout.strip():
                raise ModemATError(f"Erro SSH (rc={proc.returncode}): {stderr.strip()}")
            return stdout
        finally:
            if askpass_path and os.path.exists(askpass_path):
                try:
                    os.remove(askpass_path)
                except OSError:
                    pass

    @staticmethod
    def _clean_at_output(chunk: str) -> str:
        lines = []
        for raw_line in chunk.replace("\r", "").splitlines():
            s = raw_line.strip()
            if not s or s == "stop log print." or s == "AT response:":
                continue
            lines.append(s)
        return "\n".join(lines)

    def at_batch(self, commands: Sequence[str], sleep_after: Optional[Dict[int, float]] = None) -> List[str]:
        """Executa vários comandos AT numa única sessão SSH e retorna a lista de respostas limpas."""
        script: List[str] = []
        for idx, cmd in enumerate(commands):
            script.append(f'echo "___AT_BEGIN_{idx}___"')
            quoted = "'" + cmd.replace("'", "'\"'\"'") + "'"
            script.append(f"/usr/sbin/mobile_cli send_at_cmd {quoted}")
            script.append(f'echo "___AT_END_{idx}___"')
            if sleep_after and idx in sleep_after:
                script.append(f"sleep {sleep_after[idx]}")

        raw = self._run_ssh_script(script)
        results: List[str] = []
        for idx in range(len(commands)):
            m = re.search(rf"___AT_BEGIN_{idx}___(.*?)___AT_END_{idx}___", raw, re.S)
            results.append(self._clean_at_output(m.group(1)) if m else "")
        return results

    def at(self, command: str) -> str:
        return self.at_batch([command])[0]

    # --- Parsers ---

    @staticmethod
    def parse_ecell(raw: str) -> List[CellEntry]:
        """Faz parse de '+ECELL: <n>,<15 campos por célula>...' do MediaTek T750."""
        m = re.search(r"\+ECELL:\s*(.+)", raw)
        if not m:
            return []
        tokens = [t.strip() for t in m.group(1).split(",")]
        if not tokens or not tokens[0].isdigit():
            return []
        count = int(tokens[0])
        if count == 0:
            return []
        fields = tokens[1:]
        entries: List[CellEntry] = []
        stride = 15
        for i in range(count):
            chunk = fields[i * stride : (i + 1) * stride]
            if len(chunk) < 15:
                break
            rat = int(chunk[0]) if chunk[0].lstrip("-").isdigit() else -1
            cid = chunk[1].strip('"')
            tac = chunk[2].strip('"')
            mcc = chunk[3]
            mnc = chunk[4]
            pci = int(chunk[5]) if chunk[5].lstrip("-").isdigit() else None
            arfcn = int(chunk[14]) if chunk[14].lstrip("-").isdigit() else None

            is_serving = (i == 0) or (cid not in ("", "00FFFFFFF", "FFFFFFF"))

            rsrp_dbm: Optional[float] = None
            rsrq_db: Optional[float] = None
            sinr_db: Optional[float] = None
            band_label = "-"
            freq_mhz: Optional[float] = None

            if rat == 7:  # 4G LTE
                if chunk[8].lstrip("-").isdigit() and int(chunk[8]) != 255:
                    rsrp_dbm = round(int(chunk[8]) / 4.0, 1)
                elif chunk[6].lstrip("-").isdigit() and int(chunk[6]) != 255:
                    rsrp_dbm = float(-140 + int(chunk[6]))
                if chunk[9].lstrip("-").isdigit() and int(chunk[9]) != 255:
                    rsrq_db = round(int(chunk[9]) / 4.0, 1)
                if chunk[11].lstrip("-").isdigit() and int(chunk[11]) != 255:
                    sinr_db = float(int(chunk[11]))
                if arfcn is not None:
                    info = earfcn_to_info(arfcn)
                    if info:
                        band_label = f"B{info[0].band}"
                        freq_mhz = info[1]
            elif rat == 11:  # 5G NR
                if chunk[6].lstrip("-").isdigit() and int(chunk[6]) != 255:
                    rsrp_dbm = float(-156 + int(chunk[6]))
                if chunk[7].lstrip("-").isdigit() and int(chunk[7]) != 255:
                    rsrq_db = round(-43.0 + int(chunk[7]) * 0.5, 1)
                if chunk[11].lstrip("-").isdigit() and int(chunk[11]) != 255:
                    sinr_db = round(-23.0 + int(chunk[11]) * 0.5, 1)
                if arfcn is not None:
                    freq_mhz, bands = nrarfcn_to_bands(arfcn)
                    band_label = "/".join(b.split()[0] for b in bands) if bands else "NR"

            entries.append(
                CellEntry(
                    is_serving=is_serving,
                    rat=rat,
                    rat_name=RAT_NAMES.get(rat, f"RAT({rat})"),
                    cell_id=cid,
                    tac=tac,
                    mcc=mcc,
                    mnc=mnc,
                    pci=pci,
                    arfcn=arfcn,
                    band_label=band_label,
                    freq_mhz=freq_mhz,
                    rsrp_dbm=rsrp_dbm,
                    rsrq_db=rsrq_db,
                    sinr_db=sinr_db,
                )
            )
        return entries

    # --- Consultas de estado ---

    def get_status(self) -> Dict[str, object]:
        cmds = [
            "ATI",
            "AT+ERAT?",
            "AT+EMMCHLCK?",
            "AT+EPBSEH?",
            "AT+E5GOPT?",
            "AT+CEREG?",
            "AT+CSQ",
            "AT+COPS?",
            "AT+ECELL",
            "AT+CGPADDR",
        ]
        res = self.at_batch(cmds)
        epbseh = decode_epbseh_response(res[3]) if "+EPBSEH:" in res[3] else {}
        cells = self.parse_ecell(res[8])

        rat_active = None
        rat_pref = None
        m_rat = re.search(r"\+ERAT:\s*(\d+),(\d+),(\d+)", res[1])
        if m_rat:
            rat_active = int(m_rat.group(1))
            rat_pref = int(m_rat.group(3))

        e5g_val = None
        m_5g = re.search(r"\+E5GOPT:\s*(\d+)", res[4])
        if m_5g:
            e5g_val = int(m_5g.group(1))

        return {
            "ati": res[0],
            "erat_raw": res[1],
            "rat_active": rat_active,
            "rat_active_name": RAT_NAMES.get(rat_active, str(rat_active)) if rat_active is not None else "?",
            "rat_pref": rat_pref,
            "rat_pref_name": RAT_NAMES.get(rat_pref, str(rat_pref)) if rat_pref is not None else "?",
            "emmchlck": res[2],
            "epbseh_raw": res[3],
            "bands": epbseh,
            "e5gopt": e5g_val,
            "e5gopt_name": E5GOPT_NAMES.get(e5g_val, str(e5g_val)) if e5g_val is not None else "?",
            "cereg": res[5],
            "csq": res[6],
            "cops": res[7],
            "ecell_raw": res[8],
            "cells": cells,
            "cgpaddr": res[9],
        }

    # --- Operações de Lock e Rádio ---

    def cycle_radio(self, wait: float = 1.5) -> List[str]:
        return self.at_batch(["AT+CFUN=4", "AT+CFUN=1"], sleep_after={0: wait})

    def set_rat(self, rat: str | int) -> str:
        code = RAT_CODES[rat.lower()] if isinstance(rat, str) else int(rat)
        return self.at(f"AT+ERAT={code}")

    def set_5g_option(self, opt: str | int) -> str:
        code = E5GOPT_CODES[opt.lower()] if isinstance(opt, str) else int(opt)
        return self.at(f"AT+E5GOPT={code}")

    def lock_earfcn(
        self,
        earfcn: int,
        pci: Optional[int] = None,
        rat: int = 7,
        mode: int = 3,
        rat_mode: Optional[str] = "4g",
        cycle_radio: bool = True,
    ) -> Dict[str, str]:
        """
        Trava canal via AT+EMMCHLCK.
        - rat=7 (4G LTE), rat=2 (3G WCDMA), rat=0 (2G GSM)
        - pci=None -> trava SOMENTE no EARFCN sem travar PCI (,,)
        - mode=3 -> idle + conectado (mode=0 -> só idle)
        """
        if pci is None:
            lock_cmd = f"AT+EMMCHLCK=1,{rat},0,{earfcn},,{mode}"
        else:
            lock_cmd = f"AT+EMMCHLCK=1,{rat},0,{earfcn},{pci},{mode}"

        cmds: List[str] = []
        sleeps: Dict[int, float] = {}
        if rat_mode:
            code = RAT_CODES[rat_mode.lower()]
            cmds.append(f"AT+ERAT={code}")
            sleeps[len(cmds) - 1] = 0.5
        cmds.append(lock_cmd)
        if cycle_radio:
            cmds.append("AT+CFUN=4")
            sleeps[len(cmds) - 1] = 1.5
            cmds.append("AT+CFUN=1")
            sleeps[len(cmds) - 1] = 1.0
        cmds.append("AT+EMMCHLCK?")

        outs = self.at_batch(cmds, sleep_after=sleeps)
        return {
            "lock_cmd": lock_cmd,
            "lock_resp": outs[1] if rat_mode else outs[0],
            "verify": outs[-1],
        }

    def unlock_cell(self, cycle_radio: bool = True) -> Dict[str, str]:
        cmds = ["AT+EMMCHLCK=0"]
        sleeps: Dict[int, float] = {}
        if cycle_radio:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[1] = 1.5
        cmds.append("AT+EMMCHLCK?")
        outs = self.at_batch(cmds, sleep_after=sleeps)
        return {"unlock_resp": outs[0], "verify": outs[-1]}

    def lock_bands(
        self,
        lte_bands: Optional[Sequence[int]] = None,
        nr_bands: Optional[Sequence[int]] = None,
        umts_bands: Optional[Sequence[int]] = None,
        gsm_hex: Optional[str] = None,
        cycle_radio: bool = True,
    ) -> Dict[str, object]:
        """Aplica bitmask de bandas via AT+EPBSEH preservando grupos não informados."""
        cur_raw = self.at("AT+EPBSEH?")
        cur = decode_epbseh_response(cur_raw)
        g_hex = gsm_hex or cur.get("gsm_hex") or DEFAULT_EPBSEH_GSM
        u_hex = encode_epbseh_words(umts_bands, 1) if umts_bands is not None else (cur.get("umts_hex") or DEFAULT_EPBSEH_UMTS)
        l_hex = encode_epbseh_words(lte_bands, 2) if lte_bands is not None else (cur.get("lte_hex") or DEFAULT_EPBSEH_LTE)
        n_hex = encode_epbseh_words(nr_bands, 3) if nr_bands is not None else (cur.get("nr_hex") or DEFAULT_EPBSEH_NR)

        set_cmd = f'AT+EPBSEH="{g_hex}","{u_hex}","{l_hex}","{n_hex}"'
        cmds = [set_cmd]
        sleeps: Dict[int, float] = {}
        if cycle_radio:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[1] = 1.5
        cmds.append("AT+EPBSEH?")
        outs = self.at_batch(cmds, sleep_after=sleeps)
        return {
            "cmd": set_cmd,
            "resp": outs[0],
            "verify_raw": outs[-1],
            "bands": decode_epbseh_response(outs[-1]),
        }

    def restore_all_bands(self, cycle_radio: bool = True) -> Dict[str, object]:
        cmd = (
            f'AT+EPBSEH="{DEFAULT_EPBSEH_GSM}","{DEFAULT_EPBSEH_UMTS}",'
            f'"{DEFAULT_EPBSEH_LTE}","{DEFAULT_EPBSEH_NR}"'
        )
        cmds = [cmd]
        sleeps: Dict[int, float] = {}
        if cycle_radio:
            cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            sleeps[1] = 1.5
        cmds.append("AT+EPBSEH?")
        outs = self.at_batch(cmds, sleep_after=sleeps)
        return {"resp": outs[0], "bands": decode_epbseh_response(outs[-1])}

    def scan_lte_bands(
        self,
        bands: Sequence[int],
        dwell: float = 5.0,
    ) -> Dict[int, List[CellEntry]]:
        """
        Varre uma lista de bandas 4G LTE isolando uma por vez via AT+EPBSEH,
        lê todas as células servidoras e vizinhas via AT+ECELL e restaura
        a configuração anterior de bandas ao final.
        """
        orig_epbseh = self.at("AT+EPBSEH?")
        orig_decoded = decode_epbseh_response(orig_epbseh)
        orig_lock = self.at("AT+EMMCHLCK?")
        results: Dict[int, List[CellEntry]] = {}
        try:
            self.at_batch(["AT+EMMCHLCK=0", "AT+ERAT=3"])
            for b in bands:
                l_hex = encode_epbseh_words([b], 2)
                g_hex = orig_decoded.get("gsm_hex") or DEFAULT_EPBSEH_GSM
                u_hex = orig_decoded.get("umts_hex") or DEFAULT_EPBSEH_UMTS
                n_hex = orig_decoded.get("nr_hex") or DEFAULT_EPBSEH_NR
                outs = self.at_batch(
                    [
                        f'AT+EPBSEH="{g_hex}","{u_hex}","{l_hex}","{n_hex}"',
                        "AT+CFUN=4",
                        "AT+CFUN=1",
                        "AT+ECELL",
                    ],
                    sleep_after={1: 1.0, 2: dwell},
                )
                results[b] = self.parse_ecell(outs[3])
        finally:
            # Restaura bandas originais
            g_hex = orig_decoded.get("gsm_hex") or DEFAULT_EPBSEH_GSM
            u_hex = orig_decoded.get("umts_hex") or DEFAULT_EPBSEH_UMTS
            l_hex = orig_decoded.get("lte_hex") or DEFAULT_EPBSEH_LTE
            n_hex = orig_decoded.get("nr_hex") or DEFAULT_EPBSEH_NR
            restore_cmds = [f'AT+EPBSEH="{g_hex}","{u_hex}","{l_hex}","{n_hex}"']
            m_lck = re.search(r"\+EMMCHLCK:\s*(1,[^\r\n]+)", orig_lock)
            if m_lck:
                restore_cmds.append(f"AT+EMMCHLCK={m_lck.group(1).strip()}")
            restore_cmds.extend(["AT+CFUN=4", "AT+CFUN=1"])
            self.at_batch(restore_cmds, sleep_after={len(restore_cmds) - 2: 1.0})
        return results
