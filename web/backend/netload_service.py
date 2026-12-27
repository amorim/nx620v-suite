"""
NetLoad em RAM no TP-Link NX620v (`/var/tmp/nx_netload/`).

Arquitetura atômica multi-cliente (PC Web + App Android sem conflito):
  - Binário ARM64 `nx_netload` implantado em `/var/tmp/nx_netload_bin` (tmpfs/RAM, 0 B em flash).
  - Lock exclusivo via `mkdir /var/tmp/nx_netload/lockdir` com verificação de PID vivo.
  - Estado publicado atomicamente em `/var/tmp/nx_netload/state.json` a cada 500 ms com
    histórico dos últimos 60 segundos para hidratação imediata ao reabrir a aba ou alternar de dispositivo.
  - Controle ao vivo (pausar/retomar, taxa Mbps, threads, +10 min, parar) via `/var/tmp/nx_netload/cmd`.
"""

from __future__ import annotations

import hashlib
import ipaddress
import json
import logging
import math
import re
import shlex
import threading
import time
import urllib.parse
from pathlib import Path
from typing import Any, Dict, List, Optional

logger = logging.getLogger("nx620v.netload")

NETLOAD_BIN_PATH = Path(__file__).resolve().parent / "bin" / "nx_netload"
REMOTE_NETLOAD_BIN = "/var/tmp/nx_netload_bin"
REMOTE_STATE_FILE = "/var/tmp/nx_netload/state.json"
REMOTE_LOCK_PID = "/var/tmp/nx_netload/lockdir/pid"

_IFACE_RE = re.compile(r"^[A-Za-z0-9._-]{1,15}$")
_DEPLOY_LOCK = threading.Lock()


def validate_custom_url(raw_url: str) -> tuple[str, str]:
    """Valida URL customizada HTTP/HTTPS contra CRLF/control chars/SSRF básico."""
    url = (raw_url or "").strip()
    if not url:
        raise ValueError("URL personalizada vazia.")
    if len(url) >= 512:
        raise ValueError("URL personalizada excede o limite de 511 caracteres.")
    if any(ord(c) <= 0x20 or ord(c) == 0x7F for c in url):
        raise ValueError("URL personalizada contém espaços ou caracteres de controle inválidos.")
    parsed = urllib.parse.urlsplit(url)
    if parsed.scheme not in ("http", "https"):
        raise ValueError("URL personalizada deve começar com http:// ou https://")
    if parsed.username or parsed.password or "@" in (parsed.netloc or ""):
        raise ValueError("URL personalizada não pode conter credenciais (user:pass@).")
    host = (parsed.hostname or "").strip().lower()
    if not host:
        raise ValueError("URL personalizada sem host válido.")
    if host in ("localhost",) or host.endswith(".localhost") or host.endswith(".local"):
        raise ValueError("URL personalizada não pode apontar para localhost/rede local.")
    try:
        ip_obj = ipaddress.ip_address(host)
        if ip_obj.is_private or ip_obj.is_loopback or ip_obj.is_link_local or ip_obj.is_unspecified or ip_obj.is_multicast or ip_obj.is_reserved:
            raise ValueError("URL personalizada não pode apontar para IP privado, loopback ou reservado.")
    except ValueError as exc:
        if "não pode apontar" in str(exc):
            raise
    if parsed.port is not None and not (1 <= parsed.port <= 65535):
        raise ValueError("Porta inválida na URL personalizada.")
    label = host[:48]
    return url, label


def _srv(city: str, country: str, iso: str, code: str, ip: str, region: str) -> Dict[str, str]:
    c = code.lower()
    return {
        "code": c,
        "city": city,
        "country": country,
        "iso": iso,
        "ip": ip,
        "region": region,
        "label": f"{city} ({iso})",
        "url": f"https://{c}.download.datapacket.com/10000mb.bin",
    }


NETLOAD_REGIONS: List[Dict[str, Any]] = [
    {
        "slug": "latin-america",
        "name": "América Latina",
        "servers": [
            _srv("São Paulo", "Brazil", "BR", "sao", "138.199.4.1", "latin-america"),
            _srv("Buenos Aires", "Argentina", "AR", "eze", "169.150.214.140", "latin-america"),
            _srv("Santiago", "Chile", "CL", "scl", "79.127.209.1", "latin-america"),
            _srv("Bogotá", "Colombia", "CO", "bog", "169.150.228.129", "latin-america"),
            _srv("Lima", "Peru", "PE", "lim", "79.127.252.129", "latin-america"),
            _srv("Querétaro", "Mexico", "MX", "qro", "121.127.43.65", "latin-america"),
        ],
    },
    {
        "slug": "north-america",
        "name": "América do Norte",
        "servers": [
            _srv("Miami", "United States", "US", "mia", "195.181.162.195", "north-america"),
            _srv("Ashburn", "United States", "US", "ash", "37.19.206.20", "north-america"),
            _srv("Atlanta", "United States", "US", "atl", "185.152.66.67", "north-america"),
            _srv("Boston", "United States", "US", "bos", "109.61.86.65", "north-america"),
            _srv("Chicago", "United States", "US", "chi", "185.93.1.65", "north-america"),
            _srv("Dallas", "United States", "US", "dal", "89.187.164.1", "north-america"),
            _srv("Denver", "United States", "US", "den", "84.17.63.68", "north-america"),
            _srv("Houston", "United States", "US", "hou", "37.19.216.1", "north-america"),
            _srv("Los Angeles", "United States", "US", "lax", "185.152.67.2", "north-america"),
            _srv("McAllen", "United States", "US", "mca", "79.127.222.33", "north-america"),
            _srv("Montréal", "Canada", "CA", "mtl", "79.127.177.1", "north-america"),
            _srv("New York", "United States", "US", "nyc", "185.59.223.8", "north-america"),
            _srv("San Jose", "United States", "US", "sjc", "156.146.53.53", "north-america"),
            _srv("Seattle", "United States", "US", "sea", "84.17.41.11", "north-america"),
            _srv("Toronto", "Canada", "CA", "tor", "138.199.57.129", "north-america"),
            _srv("Vancouver", "Canada", "CA", "van", "79.127.233.65", "north-america"),
        ],
    },
    {
        "slug": "europe",
        "name": "Europa",
        "servers": [
            _srv("Frankfurt", "Germany", "DE", "fra", "185.102.219.93", "europe"),
            _srv("Amsterdam", "Netherlands", "NL", "ams", "185.102.218.1", "europe"),
            _srv("London", "United Kingdom", "GB", "lon", "185.59.221.51", "europe"),
            _srv("Lisbon", "Portugal", "PT", "lis", "109.61.94.65", "europe"),
            _srv("Madrid", "Spain", "ES", "mad", "185.93.3.50", "europe"),
            _srv("Paris", "France", "FR", "par", "185.93.2.193", "europe"),
            _srv("Milan", "Italy", "IT", "mil", "84.17.59.129", "europe"),
            _srv("Zürich", "Switzerland", "CH", "zur", "89.187.165.1", "europe"),
            _srv("Athens", "Greece", "GR", "ath", "169.150.252.2", "europe"),
            _srv("Berlin", "Germany", "DE", "ber", "79.127.123.1", "europe"),
            _srv("Bordeaux", "France", "FR", "bor", "152.233.38.1", "europe"),
            _srv("Bratislava", "Slovakia", "SK", "bra", "156.146.40.65", "europe"),
            _srv("Brussels", "Belgium", "BE", "bru", "207.211.214.65", "europe"),
            _srv("Bucharest", "Romania", "RO", "buc", "185.102.217.170", "europe"),
            _srv("Budapest", "Hungary", "HU", "bud", "79.127.133.1", "europe"),
            _srv("Copenhagen", "Denmark", "DK", "cph", "121.127.45.65", "europe"),
            _srv("Dublin", "Ireland", "IE", "dub", "87.249.137.8", "europe"),
            _srv("Kyiv", "Ukraine", "UA", "kyi", "37.19.218.65", "europe"),
            _srv("Manchester", "United Kingdom", "GB", "man", "152.233.2.1", "europe"),
            _srv("Marseille", "France", "FR", "mrs", "138.199.14.66", "europe"),
            _srv("Oslo", "Norway", "NO", "osl", "95.173.205.1", "europe"),
            _srv("Palermo", "Italy", "IT", "plm", "79.127.246.1", "europe"),
            _srv("Prague", "Czechia", "CZ", "prg", "185.152.65.113", "europe"),
            _srv("Sofia", "Bulgaria", "BG", "sof", "138.199.203.1", "europe"),
            _srv("Stockholm", "Sweden", "SE", "sto", "185.76.9.135", "europe"),
            _srv("Vienna", "Austria", "AT", "vie", "185.180.12.40", "europe"),
            _srv("Warsaw", "Poland", "PL", "war", "185.246.208.67", "europe"),
            _srv("Zagreb", "Croatia", "HR", "zag", "169.150.242.129", "europe"),
        ],
    },
    {
        "slug": "asia-pacific",
        "name": "Ásia-Pacífico",
        "servers": [
            _srv("Tokyo", "Japan", "JP", "tyo", "89.187.160.1", "asia-pacific"),
            _srv("Singapore", "Singapore", "SG", "sgp", "89.187.162.1", "asia-pacific"),
            _srv("Sydney", "Australia", "AU", "syd", "143.244.63.144", "asia-pacific"),
            _srv("Hong Kong", "Hong Kong", "HK", "hkg", "84.17.57.129", "asia-pacific"),
            _srv("Seoul", "South Korea", "KR", "seo", "89.222.116.1", "asia-pacific"),
            _srv("Melbourne", "Australia", "AU", "mel", "79.127.130.1", "asia-pacific"),
            _srv("Kuala Lumpur", "Malaysia", "MY", "kul", "89.222.110.1", "asia-pacific"),
            _srv("Auckland", "New Zealand", "NZ", "akl", "79.127.173.1", "asia-pacific"),
        ],
    },
    {
        "slug": "middle-east-and-africa",
        "name": "Oriente Médio e África",
        "servers": [
            _srv("Johannesburg", "South Africa", "ZA", "jnb", "169.150.238.161", "middle-east-and-africa"),
            _srv("Istanbul", "Turkey", "TR", "ist", "156.146.52.1", "middle-east-and-africa"),
            _srv("Fujairah", "United Arab Emirates", "AE", "fjr", "89.222.117.129", "middle-east-and-africa"),
            _srv("Lagos", "Nigeria", "NG", "los", "185.111.108.65", "middle-east-and-africa"),
            _srv("Tel Aviv", "Israel", "IL", "tlv", "169.150.202.193", "middle-east-and-africa"),
        ],
    },
]

NETLOAD_SERVER_BY_CODE: Dict[str, Dict[str, str]] = {
    s["code"]: s
    for reg in NETLOAD_REGIONS
    for s in reg["servers"]
}


def find_server(code: Optional[str]) -> Dict[str, str]:
    key = str(code or "sao").strip().lower()
    return NETLOAD_SERVER_BY_CODE.get(key) or NETLOAD_SERVER_BY_CODE["sao"]


def empty_state() -> Dict[str, Any]:
    default_srv = find_server("sao")
    return {
        "running": False,
        "paused": False,
        "status": "idle",
        "run_id": "",
        "pid": 0,
        "server_code": default_srv["code"],
        "server_label": default_srv["label"],
        "server_ip": default_srv["ip"],
        "url": default_srv["url"],
        "iface": "",
        "threads": 8,
        "active_threads": 0,
        "rate_limit_mbps": 0.0,
        "duration_sec": 300,
        "elapsed_sec": 0.0,
        "remaining_sec": 0.0,
        "target_bytes": 0,
        "total_bytes": 0,
        "current_mbps": 0.0,
        "avg_mbps": 0.0,
        "peak_mbps": 0.0,
        "ping_ms": None,
        "jitter_ms": None,
        "ping_sent": 0,
        "ping_ok": 0,
        "packet_loss_pct": 0.0,
        "errors": 0,
        "reconnects": 0,
        "started_at": 0,
        "updated_at": 0,
        "error_msg": "",
        "history": [],
    }


def parse_router_status(raw: str) -> Dict[str, Any]:
    """Parse output of combined PID-liveness + state.json probe."""
    state = empty_state()
    if not raw:
        return state
    alive = False
    json_line = ""
    for line in raw.splitlines():
        s = line.strip()
        if s == "ALIVE=1":
            alive = True
        elif s == "ALIVE=0":
            alive = False
        elif s.startswith("{") and s.endswith("}"):
            json_line = s
    if not json_line:
        return state
    try:
        parsed = json.loads(json_line)
    except Exception:
        return state
    if not isinstance(parsed, dict):
        return state

    state.update(parsed)
    raw_status = str(parsed.get("status") or "idle").lower()
    if raw_status in ("running", "paused") and not alive:
        state["status"] = "stopped"
        state["running"] = False
        state["paused"] = False
        state["current_mbps"] = 0.0
        state["active_threads"] = 0
    else:
        state["status"] = raw_status
        state["running"] = alive and raw_status in ("running", "paused")
        state["paused"] = alive and raw_status == "paused"

    hist = parsed.get("history")
    if isinstance(hist, list):
        state["history"] = [
            float(x) for x in hist[-60:]
            if isinstance(x, (int, float)) and not isinstance(x, bool) and math.isfinite(float(x))
        ]
    else:
        state["history"] = []
    return state


def build_control_payload(
    *,
    pause: Optional[bool] = None,
    rate_mbps: Optional[float] = None,
    threads: Optional[int] = None,
    extend_sec: Optional[int] = None,
    stop: bool = False,
) -> str:
    lines: List[str] = []
    if stop:
        lines.append("stop=1")
    if pause is not None:
        lines.append(f"pause={1 if pause else 0}")
    if rate_mbps is not None:
        raw_rate = float(rate_mbps)
        if not math.isfinite(raw_rate):
            raise ValueError("rate_mbps inválido (não finito).")
        clamped_rate = max(0.0, min(10000.0, raw_rate))
        lines.append(f"rate_mbps={clamped_rate:.2f}")
    if threads is not None:
        clamped_thr = max(1, min(32, int(threads)))
        lines.append(f"threads={clamped_thr}")
    if extend_sec is not None and int(extend_sec) > 0:
        lines.append(f"extend_sec={min(86400, int(extend_sec))}")
    return "\n".join(lines) + ("\n" if lines else "")


_SAFE_PID_ALIVE_SH = (
    'is_nl_pid() { '
    '  _p="$1"; '
    '  case "$_p" in ""|*[!0-9]*) return 1;; esac; '
    '  [ "$_p" -gt 1 ] || return 1; '
    '  kill -0 "$_p" 2>/dev/null || return 1; '
    '  _exe=$(readlink "/proc/$_p/exe" 2>/dev/null || true); '
    '  case "${_exe##*/}" in nx_netload|nx_netload_*) return 0;; esac; '
    '  _a0=$(tr "\\0" "\\n" < "/proc/$_p/cmdline" 2>/dev/null | head -n 1 || true); '
    '  case "${_a0##*/}" in nx_netload|nx_netload_*) return 0;; esac; '
    '  return 1; '
    '}; '
)


class NetloadService:
    """Controlador stateless da instância única de `nx_netload` em RAM no NX620v."""

    def __init__(self, ssh: Any):
        self.ssh = ssh
        self._cached_md5: Optional[str] = None

    def _local_md5(self) -> str:
        if self._cached_md5:
            return self._cached_md5
        data = NETLOAD_BIN_PATH.read_bytes()
        self._cached_md5 = hashlib.md5(data).hexdigest()
        return self._cached_md5

    def ensure_deployed(self) -> Dict[str, Any]:
        if not NETLOAD_BIN_PATH.exists():
            raise RuntimeError(f"Binário nx_netload não encontrado em {NETLOAD_BIN_PATH}")
        with _DEPLOY_LOCK:
            want_md5 = self._local_md5()
            check = self.ssh.run_shell(
                f"[ -x {REMOTE_NETLOAD_BIN} ] && md5sum {REMOTE_NETLOAD_BIN} 2>/dev/null | awk '{{print $1}}' || echo MISSING",
                timeout=6.0,
            ).strip()
            if check == want_md5:
                return {"deployed": True, "uploaded": False, "md5": want_md5}

            raw = NETLOAD_BIN_PATH.read_bytes()
            tmp_bin = f"{REMOTE_NETLOAD_BIN}.tmp.{int(time.time() * 1000)}"
            self.ssh.run_shell(f"rm -f {shlex.quote(tmp_bin)}", timeout=5.0)
            step = 180
            batch_lines: List[str] = []
            try:
                for i in range(0, len(raw), step):
                    hx = "".join(f"\\x{b:02x}" for b in raw[i : i + step])
                    batch_lines.append(f'echo -ne "{hx}" >> {shlex.quote(tmp_bin)}')
                    if len(batch_lines) >= 6:
                        self.ssh.run_shell("; ".join(batch_lines), timeout=15.0)
                        batch_lines.clear()
                if batch_lines:
                    self.ssh.run_shell("; ".join(batch_lines), timeout=15.0)
                res = self.ssh.run_shell(
                    f"chmod 755 {shlex.quote(tmp_bin)} && "
                    f"MD5=$(md5sum {shlex.quote(tmp_bin)} 2>/dev/null | awk '{{print $1}}') && "
                    f"if [ \"$MD5\" = {shlex.quote(want_md5)} ]; then ln -f {shlex.quote(tmp_bin)} {REMOTE_NETLOAD_BIN} && rm -f {shlex.quote(tmp_bin)}; else rm -f {shlex.quote(tmp_bin)}; fi && "
                    f"echo \"$MD5\"",
                    timeout=8.0,
                ).strip().lower()
            except Exception:
                try:
                    self.ssh.run_shell(f"rm -f {shlex.quote(tmp_bin)}", timeout=4.0)
                except Exception:
                    pass
                raise
            if res != want_md5:
                raise RuntimeError(f"Falha ao implantar nx_netload na RAM do NX620v (md5={res!r}, esperado={want_md5})")
            logger.info("nx_netload implantado atomicamente em %s (%d bytes, md5=%s)", REMOTE_NETLOAD_BIN, len(raw), want_md5)
            return {"deployed": True, "uploaded": True, "md5": want_md5}

    def get_status(self) -> Dict[str, Any]:
        cmd = (
            f"if [ -x {REMOTE_NETLOAD_BIN} ]; then {REMOTE_NETLOAD_BIN} --status; else "
            f"{_SAFE_PID_ALIVE_SH}"
            f"ALIVE=0; "
            f"if [ -f {REMOTE_LOCK_PID} ]; then "
            f"  P=$(cat {REMOTE_LOCK_PID} 2>/dev/null); "
            f"  if is_nl_pid \"$P\"; then ALIVE=1; fi; "
            f"fi; "
            f"echo \"ALIVE=$ALIVE\"; "
            f"[ -f {REMOTE_STATE_FILE} ] && cat {REMOTE_STATE_FILE} 2>/dev/null || true; fi"
        )
        raw = self.ssh.run_shell(cmd, timeout=5.0)
        return parse_router_status(raw)

    def start(
        self,
        *,
        server_code: str = "sao",
        custom_url: str = "",
        threads: int = 8,
        rate_mbps: float = 0.0,
        duration_sec: int = 300,
        target_mb: int = 0,
        iface: str = "",
    ) -> Dict[str, Any]:
        self.ensure_deployed()
        srv = find_server(server_code)
        raw_custom = (custom_url or "").strip()
        if raw_custom:
            url, label = validate_custom_url(raw_custom)
            code = "custom"
            ip = ""
        else:
            url = srv["url"]
            code = srv["code"]
            label = srv["label"]
            ip = srv["ip"]

        raw_rate = float(rate_mbps)
        if not math.isfinite(raw_rate):
            raise ValueError("rate_mbps inválido (não finito).")
        thr = max(1, min(32, int(threads)))
        rate = max(0.0, min(10000.0, raw_rate))
        dur = max(0, min(86400, int(duration_sec)))
        tmb = max(0, min(1048576, int(target_mb)))
        iface_clean = (iface or "").strip()
        if iface_clean and not _IFACE_RE.fullmatch(iface_clean):
            raise ValueError(f"Interface inválida: '{iface_clean}'.")

        args = [
            REMOTE_NETLOAD_BIN,
            "--daemon",
            "--url", url,
            "--code", code,
            "--label", label,
            "--threads", str(thr),
            "--rate", f"{rate:.2f}",
            "--duration", str(dur),
            "--target-mb", str(tmb),
        ]
        if ip:
            args.extend(["--ip", ip])
        if iface_clean:
            args.extend(["--iface", iface_clean])

        cmd_line = " ".join(shlex.quote(a) for a in args) + " 2>&1"
        out = self.ssh.run_shell(cmd_line, timeout=10.0).strip()

        already_running = False
        saw_ok_json = False
        for line in out.splitlines():
            line = line.strip()
            if line.startswith("{") and line.endswith("}"):
                try:
                    j = json.loads(line)
                    if not j.get("ok", True):
                        raise RuntimeError(f"nx_netload falhou: {j.get('error')}")
                    saw_ok_json = True
                    already_running = bool(j.get("already_running"))
                except json.JSONDecodeError:
                    pass
        if not saw_ok_json:
            raise RuntimeError(f"nx_netload não confirmou inicialização: {out or 'saída vazia'}")

        time.sleep(0.35)
        st = self.get_status()
        st["already_running"] = already_running
        return st

    def control(
        self,
        *,
        pause: Optional[bool] = None,
        rate_mbps: Optional[float] = None,
        threads: Optional[int] = None,
        extend_sec: Optional[int] = None,
        stop: bool = False,
    ) -> Dict[str, Any]:
        payload = build_control_payload(
            pause=pause,
            rate_mbps=rate_mbps,
            threads=threads,
            extend_sec=extend_sec,
            stop=stop,
        )
        if payload:
            spec = ";".join(line for line in payload.splitlines() if line.strip())
            ctl_out = self.ssh.run_shell(
                f"{REMOTE_NETLOAD_BIN} --ctl {shlex.quote(spec)} 2>&1",
                timeout=5.0,
            ).strip()
            if '"ok":false' in ctl_out.replace(" ", ""):
                raise RuntimeError(f"nx_netload --ctl falhou: {ctl_out}")

        if stop:
            for _ in range(12):
                time.sleep(0.25)
                st = self.get_status()
                if not st.get("running"):
                    return st
            # Fallback SIGTERM apenas após validar PID numérico > 1 e identidade nx_netload
            self.ssh.run_shell(
                f"{_SAFE_PID_ALIVE_SH}"
                f"if [ -f {REMOTE_LOCK_PID} ]; then "
                f"  P=$(cat {REMOTE_LOCK_PID} 2>/dev/null); "
                f"  if is_nl_pid \"$P\"; then kill -TERM \"$P\" 2>/dev/null || true; fi; "
                f"fi",
                timeout=4.0,
            )
            time.sleep(0.5)
            return self.get_status()

        time.sleep(0.25)
        return self.get_status()

    def reset_idle(self) -> Dict[str, Any]:
        cmd = (
            f"{_SAFE_PID_ALIVE_SH}"
            f"ALIVE=0; "
            f"if [ -f {REMOTE_LOCK_PID} ]; then "
            f"  P=$(cat {REMOTE_LOCK_PID} 2>/dev/null); "
            f"  if is_nl_pid \"$P\"; then ALIVE=1; fi; "
            f"fi; "
            f"if [ \"$ALIVE\" = \"0\" ]; then rm -f {REMOTE_STATE_FILE}; echo RESET_OK; else echo STILL_RUNNING; fi"
        )
        out = self.ssh.run_shell(cmd, timeout=5.0)
        if "STILL_RUNNING" in out:
            return self.get_status()
        return empty_state()
