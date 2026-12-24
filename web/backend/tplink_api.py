"""
Cliente thread-safe puro-Python para a API criptografada TP-Link GDPR (/cgi_gdpr?9)
do roteador NX620v (AES-128-CBC + RSA-512 sem padding + MD5).
"""

from __future__ import annotations

import base64
import hashlib
import http.client
import json
import random
import re
import threading
import time
import urllib.error
import urllib.request
from typing import Any, Dict, List, Optional

_SBOX = [
    0x63,0x7C,0x77,0x7B,0xF2,0x6B,0x6F,0xC5,0x30,0x01,0x67,0x2B,0xFE,0xD7,0xAB,0x76,
    0xCA,0x82,0xC9,0x7D,0xFA,0x59,0x47,0xF0,0xAD,0xD4,0xA2,0xAF,0x9C,0xA4,0x72,0xC0,
    0xB7,0xFD,0x93,0x26,0x36,0x3F,0xF7,0xCC,0x34,0xA5,0xE5,0xF1,0x71,0xD8,0x31,0x15,
    0x04,0xC7,0x23,0xC3,0x18,0x96,0x05,0x9A,0x07,0x12,0x80,0xE2,0xEB,0x27,0xB2,0x75,
    0x09,0x83,0x2C,0x1A,0x1B,0x6E,0x5A,0xA0,0x52,0x3B,0xD6,0xB3,0x29,0xE3,0x2F,0x84,
    0x53,0xD1,0x00,0xED,0x20,0xFC,0xB1,0x5B,0x6A,0xCB,0xBE,0x39,0x4A,0x4C,0x58,0xCF,
    0xD0,0xEF,0xAA,0xFB,0x43,0x4D,0x33,0x85,0x45,0xF9,0x02,0x7F,0x50,0x3C,0x9F,0xA8,
    0x51,0xA3,0x40,0x8F,0x92,0x9D,0x38,0xF5,0xBC,0xB6,0xDA,0x21,0x10,0xFF,0xF3,0xD2,
    0xCD,0x0C,0x13,0xEC,0x5F,0x97,0x44,0x17,0xC4,0xA7,0x7E,0x3D,0x64,0x5D,0x19,0x73,
    0x60,0x81,0x4F,0xDC,0x22,0x2A,0x90,0x88,0x46,0xEE,0xB8,0x14,0xDE,0x5E,0x0B,0xDB,
    0xE0,0x32,0x3A,0x0A,0x49,0x06,0x24,0x5C,0xC2,0xD3,0xAC,0x62,0x91,0x95,0xE4,0x79,
    0xE7,0xC8,0x37,0x6D,0x8D,0xD5,0x4E,0xA9,0x6C,0x56,0xF4,0xEA,0x65,0x7A,0xAE,0x08,
    0xBA,0x78,0x25,0x2E,0x1C,0xA6,0xB4,0xC6,0xE8,0xDD,0x74,0x1F,0x4B,0xBD,0x8B,0x8A,
    0x70,0x3E,0xB5,0x66,0x48,0x03,0xF6,0x0E,0x61,0x35,0x57,0xB9,0x86,0xC1,0x1D,0x9E,
    0xE1,0xF8,0x98,0x11,0x69,0xD9,0x8E,0x94,0x9B,0x1E,0x87,0xE9,0xCE,0x55,0x28,0xDF,
    0x8C,0xA1,0x89,0x0D,0xBF,0xE6,0x42,0x68,0x41,0x99,0x2D,0x0F,0xB0,0x54,0xBB,0x16,
]
_INV_SBOX = [0] * 256
for _i, _v in enumerate(_SBOX):
    _INV_SBOX[_v] = _i
_RCON = [0x00, 0x01, 0x02, 0x04, 0x08, 0x10, 0x20, 0x40, 0x80, 0x1B, 0x36]


def _xtime(a: int) -> int:
    return ((a << 1) ^ 0x1B) & 0xFF if (a & 0x80) else (a << 1)


def _gmul(a: int, b: int) -> int:
    p = 0
    for _ in range(8):
        if b & 1:
            p ^= a
        hi = a & 0x80
        a = (a << 1) & 0xFF
        if hi:
            a ^= 0x1B
        b >>= 1
    return p


class _AES128:
    def __init__(self, key: bytes):
        self.rk = self._expand_key(key)

    @staticmethod
    def _expand_key(key: bytes) -> List[List[int]]:
        w = [list(key[i : i + 4]) for i in range(0, 16, 4)]
        for i in range(4, 44):
            temp = w[i - 1][:]
            if i % 4 == 0:
                temp = [_SBOX[b] for b in (temp[1:] + temp[:1])]
                temp[0] ^= _RCON[i // 4]
            w.append([w[i - 4][j] ^ temp[j] for j in range(4)])
        return [w[i] + w[i + 1] + w[i + 2] + w[i + 3] for i in range(0, 44, 4)]

    @staticmethod
    def _ark(s: List[int], rk: List[int]) -> None:
        for i in range(16):
            s[i] ^= rk[i]

    def encrypt_block(self, block: bytes) -> bytes:
        s = list(block)
        self._ark(s, self.rk[0])
        for rnd in range(1, 10):
            s = [_SBOX[b] for b in s]
            s = [s[0], s[5], s[10], s[15], s[4], s[9], s[14], s[3], s[8], s[13], s[2], s[7], s[12], s[1], s[6], s[11]]
            for c in range(0, 16, 4):
                a0, a1, a2, a3 = s[c], s[c + 1], s[c + 2], s[c + 3]
                t = a0 ^ a1 ^ a2 ^ a3
                s[c] ^= t ^ _xtime(a0 ^ a1)
                s[c + 1] ^= t ^ _xtime(a1 ^ a2)
                s[c + 2] ^= t ^ _xtime(a2 ^ a3)
                s[c + 3] ^= t ^ _xtime(a3 ^ a0)
            self._ark(s, self.rk[rnd])
        s = [_SBOX[b] for b in s]
        s = [s[0], s[5], s[10], s[15], s[4], s[9], s[14], s[3], s[8], s[13], s[2], s[7], s[12], s[1], s[6], s[11]]
        self._ark(s, self.rk[10])
        return bytes(s)

    def decrypt_block(self, block: bytes) -> bytes:
        s = list(block)
        self._ark(s, self.rk[10])
        for rnd in range(9, 0, -1):
            s = [s[0], s[13], s[10], s[7], s[4], s[1], s[14], s[11], s[8], s[5], s[2], s[15], s[12], s[9], s[6], s[3]]
            s = [_INV_SBOX[b] for b in s]
            self._ark(s, self.rk[rnd])
            for c in range(0, 16, 4):
                a0, a1, a2, a3 = s[c], s[c + 1], s[c + 2], s[c + 3]
                s[c] = _gmul(a0, 14) ^ _gmul(a1, 11) ^ _gmul(a2, 13) ^ _gmul(a3, 9)
                s[c + 1] = _gmul(a0, 9) ^ _gmul(a1, 14) ^ _gmul(a2, 11) ^ _gmul(a3, 13)
                s[c + 2] = _gmul(a0, 13) ^ _gmul(a1, 9) ^ _gmul(a2, 14) ^ _gmul(a3, 11)
                s[c + 3] = _gmul(a0, 11) ^ _gmul(a1, 13) ^ _gmul(a2, 9) ^ _gmul(a3, 14)
        s = [s[0], s[13], s[10], s[7], s[4], s[1], s[14], s[11], s[8], s[5], s[2], s[15], s[12], s[9], s[6], s[3]]
        s = [_INV_SBOX[b] for b in s]
        self._ark(s, self.rk[0])
        return bytes(s)

    def encrypt_cbc_b64(self, plaintext: str, iv: bytes) -> str:
        raw = plaintext.encode("utf-8")
        pad = 16 - (len(raw) % 16)
        raw += bytes([pad] * pad)
        out = bytearray()
        prev = iv
        for i in range(0, len(raw), 16):
            ct = self.encrypt_block(bytes(a ^ b for a, b in zip(raw[i : i + 16], prev)))
            out.extend(ct)
            prev = ct
        return base64.b64encode(bytes(out)).decode("ascii")

    def decrypt_cbc_b64(self, b64_text: str, iv: bytes) -> str:
        ct = base64.b64decode(b64_text.strip())
        if len(ct) == 0 or len(ct) % 16 != 0:
            raise ValueError("Ciphertext AES inválido")
        out = bytearray()
        prev = iv
        for i in range(0, len(ct), 16):
            blk = ct[i : i + 16]
            out.extend(bytes(a ^ b for a, b in zip(self.decrypt_block(blk), prev)))
            prev = blk
        pad = out[-1]
        if 1 <= pad <= 16 and all(b == pad for b in out[-pad:]):
            out = out[:-pad]
        return out.decode("utf-8", errors="replace")


def _tplink_rsa_nopad_512(text: str, nn_hex: str, ee_hex: str) -> str:
    n = int(nn_hex, 16)
    e = int(ee_hex, 16)
    raw = text.encode("utf-8")
    out = []
    for i in range(0, len(raw), 64):
        chunk = raw[i : i + 64].ljust(64, b"\x00")
        c = pow(int.from_bytes(chunk, "big"), e, n)
        out.append(f"{c:0128x}")
    return "".join(out)


class TPLinkAPIError(RuntimeError):
    pass


class TPLinkGDPRClient:
    def __init__(self, host: str = "192.168.1.1", password: str = "", username: str = "admin", timeout: float = 8.0):
        self.host = host
        self.password = password
        self.username = username
        self.timeout = timeout
        self._lock = threading.RLock()
        self.cookie = ""
        self.token = ""
        self.nn = ""
        self.ee = ""
        self.seq = 0
        self.aes_key = ""
        self.aes_iv = ""
        self.pwd_hash = ""
        self._aes: Optional[_AES128] = None
        self._referer = f"http://{host}/"

    @property
    def base(self) -> str:
        return f"http://{self.host}"

    def configure(self, host: str, password: str, username: str = "admin") -> None:
        with self._lock:
            self.host = host
            self.password = password
            self.username = username
            self.cookie = ""
            self.token = ""

    def _http(self, path: str, method: str = "GET", body: Optional[str] = None) -> tuple[int, dict, str]:
        url = f"{self.base}{path}"
        headers = {"Referer": self._referer, "Connection": "close"}
        if self.cookie:
            headers["Cookie"] = self.cookie
        if self.token:
            headers["TokenID"] = self.token
        if body is not None:
            headers["Content-Type"] = "text/plain"
        req = urllib.request.Request(url, data=body.encode("utf-8") if body is not None else None, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                return resp.status, dict(resp.headers.items()), resp.read().decode("utf-8", errors="replace")
        except urllib.error.HTTPError as exc:
            return exc.code, dict(exc.headers.items()), exc.read().decode("utf-8", errors="replace")

    def _encrypt(self, plaintext: str, is_login: bool = False) -> str:
        assert self._aes is not None
        enc_data = self._aes.encrypt_cbc_b64(plaintext, self.aes_iv.encode("ascii"))
        seq_sum = self.seq + len(enc_data)
        sig_plain = (
            f"key={self.aes_key}&iv={self.aes_iv}&h={self.pwd_hash}&s={seq_sum}"
            if is_login
            else f"h={self.pwd_hash}&s={seq_sum}"
        )
        sign = _tplink_rsa_nopad_512(sig_plain, self.nn, self.ee)
        return f"sign={sign}\r\ndata={enc_data}\r\n"

    def _decrypt(self, raw: str) -> str:
        assert self._aes is not None
        raw = raw.strip()
        if not raw:
            return ""
        try:
            return self._aes.decrypt_cbc_b64(raw, self.aes_iv.encode("ascii"))
        except Exception:
            return raw

    def login(self) -> None:
        with self._lock:
            page = "/superadmin" if self.username == "admin" else "/"
            self._referer = f"{self.base}{page}"
            self.cookie = ""
            self.token = ""
            self._http(page, "GET")
            st, _, txt = self._http("/cgi/getGDPRParm", "POST", "")
            if st != 200:
                raise TPLinkAPIError(f"getGDPRParm HTTP {st}")
            m_nn = re.search(r'var\s+nn="([^"]+)"', txt)
            m_ee = re.search(r'var\s+ee="([^"]+)"', txt)
            m_seq = re.search(r'var\s+seq="([^"]+)"', txt)
            if not (m_nn and m_ee and m_seq):
                raise TPLinkAPIError("Parâmetros GDPR não encontrados")
            self.nn = m_nn.group(1)
            self.ee = m_ee.group(1)
            self.seq = int(m_seq.group(1))
            self.pwd_hash = hashlib.md5(f"{self.username}{self.password}".encode("utf-8")).hexdigest()
            ms = int(time.time() * 1000)
            self.aes_key = f"{ms}{int(random.random() * 1_000_000_000)}"[:16].ljust(16, "0")
            self.aes_iv = f"{ms}{int(random.random() * 1_000_000_000)}"[:16].ljust(16, "0")
            self._aes = _AES128(self.aes_key.encode("ascii"))

            payload = {
                "data": {
                    "UserName": base64.b64encode(self.username.encode("utf-8")).decode("ascii"),
                    "Passwd": base64.b64encode(self.password.encode("utf-8")).decode("ascii"),
                    "Action": "1",
                    "stack": "0,0,0,0,0,0",
                    "pstack": "0,0,0,0,0,0",
                },
                "operation": "cgi",
                "oid": "/cgi/login",
            }
            st, hdrs, raw = self._http("/cgi_gdpr?9", "POST", self._encrypt(json.dumps(payload, separators=(",", ":")), is_login=True))
            sc = hdrs.get("Set-Cookie") or hdrs.get("set-cookie") or ""
            if st != 200 or "JSESSIONID=" not in sc or "deleted" in sc:
                raise TPLinkAPIError(f"Login falhou ({self.username}): HTTP {st}")
            self.cookie = sc.split(";", 1)[0]
            _, _, home = self._http(page, "GET")
            m_tok = re.search(r'var\s+token\s*=\s*"([^"]+)"', home)
            if not m_tok:
                raise TPLinkAPIError("TokenID não encontrado pós-login")
            self.token = m_tok.group(1)
            self._referer = f"{self.base}/"

    def dm(self, oid: str, operation: str = "go", data: Optional[Dict[str, Any]] = None, _retry: bool = True) -> Dict[str, Any]:
        with self._lock:
            if not self.cookie or not self.token:
                self.login()
            pdata: Dict[str, Any] = {"stack": "1,0,0,0,0,0", "pstack": "0,0,0,0,0,0"}
            if data:
                for k, v in data.items():
                    pdata[k] = str(v) if isinstance(v, (int, float)) else v
            req = {"data": pdata, "operation": operation, "oid": oid}
            try:
                st, _, raw = self._http(
                    "/cgi_gdpr?9",
                    "POST",
                    self._encrypt(json.dumps(req, separators=(",", ":")) + "\r\n", is_login=False),
                )
            except (http.client.HTTPException, urllib.error.URLError, OSError, TimeoutError) as exc:
                self.cookie = ""
                self.token = ""
                if _retry:
                    time.sleep(0.3)
                    self.login()
                    return self.dm(oid, operation, data, _retry=False)
                raise TPLinkAPIError(f"Conexão perdida em {oid}: {exc}")
            if st in (401, 403, 406) and _retry:
                self.cookie = ""
                self.token = ""
                self.login()
                return self.dm(oid, operation, data, _retry=False)
            if st != 200:
                raise TPLinkAPIError(f"DM {oid} HTTP {st}")
            dec = self._decrypt(raw)
            try:
                return json.loads(dec)
            except json.JSONDecodeError:
                if _retry:
                    self.cookie = ""
                    self.token = ""
                    self.login()
                    return self.dm(oid, operation, data, _retry=False)
                raise TPLinkAPIError(f"Resposta inválida de {oid}: {dec[:200]}")

    def ensure_ssh_enabled(self, lifetime: int = 7200, force_restart: bool = False) -> Dict[str, Any]:
        if not force_restart:
            try:
                cur = self.dm("DEV2_SSH_CFG", "go", {"stack": "0,0,0,0,0,0"}).get("data", {})
                if cur.get("localEnabled") == "1":
                    return {"success": True, "already_enabled": True}
            except Exception:
                pass
        if force_restart:
            self.dm("DEV2_SSH_CFG", "so", {"stack": "0,0,0,0,0,0", "localEnabled": "0"})
            time.sleep(0.4)
        return self.dm("DEV2_SSH_CFG", "so", {"stack": "0,0,0,0,0,0", "localEnabled": "1", "sessionLifeTime": str(lifetime)})

    def get_snapshot(self) -> Dict[str, Any]:
        dev = self.dm("DEV2_DEV_INFO", "go", {"stack": "0,0,0,0,0,0"}).get("data", {})
        wan = self.dm("DEV2_LTE_WAN_CFG", "go", {"stack": "1,0,0,0,0,0"}).get("data", {})
        link = self.dm("DEV2_LTE_LINK_CFG", "go", {"stack": "1,0,0,0,0,0"}).get("data", {})
        l4 = self.dm("DEV2_LTE_4G_CELL_LOCK", "go", {"stack": "1,0,0,0,0,0"}).get("data", {})
        l5 = self.dm("DEV2_LTE_5G_CELL_LOCK", "go", {"stack": "1,0,0,0,0,0"}).get("data", {})
        band = self.dm("DEV2_LTE_BAND_SEARCH", "go", {"stack": "1,0,0,0,0,0"}).get("data", {})
        cells = self.dm("DEV2_LTE_SERVING_CELL_INFO", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        active_cells = [c for c in cells if c.get("cellConnectionStatus") == "1" or c.get("PCI")]
        xtp_cfg = self.dm("DEV2_XTP_LTE_INTF_CFG", "go", {"stack": "1,0,0,0,0,0"}).get("data", {})
        wifi_radios = self.dm("DEV2_WIFI_RADIO", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        wifi_adt = self.dm("DEV2_ADT_WIFI_COMMON", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        adt_by_band = {a.get("band"): a for a in wifi_adt}
        for rad in wifi_radios:
            a = adt_by_band.get(rad.get("operatingFrequencyBand"))
            if a:
                rad["enable"] = a.get("primaryEnable", rad.get("enable", "1"))
                rad["status"] = "Up" if rad["enable"] == "1" else "Down"
                rad["transmitPower"] = a.get("transmitPower", rad.get("transmitPower"))
                rad["channel"] = a.get("channel", rad.get("channel"))
                rad["operatingChannelBandwidth"] = a.get("bandwidth", rad.get("operatingChannelBandwidth"))
        wifi_clients = self.dm("DEV2_WIFI_ASSOC_DEV", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        return {
            "device": dev,
            "wan": wan,
            "link": link,
            "lock_4g": l4,
            "lock_5g": l5,
            "band_search": band,
            "serving_cells": active_cells,
            "traffic": xtp_cfg,
            "wifi_radios": wifi_radios,
            "wifi_clients": wifi_clients,
        }

    def set_5g_cell_lock(self, enable: bool, nrarfcn: Optional[int] = None, pci: Optional[int] = None, band: Optional[int] = None, scs: int = 30) -> Dict[str, Any]:
        data: Dict[str, Any] = {"stack": "1,0,0,0,0,0", "nrCelllockEnable": "1" if enable else "0"}
        if enable:
            data.update({"NRARFCN": str(nrarfcn), "pci": str(pci), "band": str(band), "scs": str(scs)})
        return self.dm("DEV2_LTE_5G_CELL_LOCK", "so", data)

    def set_4g_cell_lock(self, enable: bool, earfcn: Optional[int] = None, pci: Optional[int] = None) -> Dict[str, Any]:
        data: Dict[str, Any] = {"stack": "1,0,0,0,0,0", "lteCelllockEnable": "1" if enable else "0"}
        if enable:
            data.update({"EARFCN": str(earfcn), "pci": str(pci)})
        return self.dm("DEV2_LTE_4G_CELL_LOCK", "so", data)

    def set_network_mode(self, mode: str) -> Dict[str, Any]:
        return self.dm("DEV2_LTE_WAN_CFG", "so", {"stack": "1,0,0,0,0,0", "networkPreferredModeSelected": mode})

    def get_mobiledog(self) -> Dict[str, Any]:
        cfg = self.dm("MOBILEDOG_CFG", "go", {"stack": "0,0,0,0,0,0"})
        st = self.dm("MOBILEDOG_STATUS", "go", {"stack": "0,0,0,0,0,0"})
        return {"cfg": cfg.get("data", cfg), "status": st.get("data", st)}

    def get_wifi_summary(self) -> Dict[str, Any]:
        radios = self.dm("DEV2_WIFI_RADIO", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        ssids = self.dm("DEV2_WIFI_SSID", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        clients = self.dm("DEV2_WIFI_ASSOC_DEV", "gl", {"stack": "0,0,0,0,0,0"}).get("data", [])
        return {"radios": radios, "ssids": ssids, "clients": clients}
