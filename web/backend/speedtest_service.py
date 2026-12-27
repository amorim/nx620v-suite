"""
Speedtest integrado do TP-Link NX620v:
  1. WAN (Modem Quectel RG500L-EU / Ookla Speedtest CLI 1.2.0 aarch64 em `/data/nx620v/`):
     - Binário oficial estático aarch64 baixado sob demanda com verificação SHA-256 (fora do Git,
       respeitando GPL-3.0 da suíte e EULA/GDPR proprietária da Ookla) + bundle `cacert.pem`
       persistidos 1x na partição `/data` (UBIFS rw).
     - Execução direta no roteador pela interface celular ativa (`ccmni*`) em sessão SSH dedicada,
       streaming JSONL em tempo real (`--format=jsonl --progress=yes`), autocomplete de servidores
       próximos (`--servers`) + catálogo CSV completo, e correlação com telemetria RF/térmica.
  2. LAN (Wi-Fi / Ethernet via `nx_speedd` ARM64 em RAM `/var/tmp/nx_speedd`):
     - Fluxos TCP paralelos `PC <-> NX620v` com streaming de curva em tempo real, Ping TCP RTT,
       e métricas Wi-Fi correlacionadas (TX/RX PER, Bytes/MPDU, MCS/BW/PHY/RSSI, CPU%, temperatura).
  3. Desempenho máximo automático:
     - Trava CPU do NX620v em governor `performance` e ventoinha em `TURBO` (100%) durante
       qualquer teste WAN ou LAN, restaurando o governor e estado da ventoinha anteriores em `finally`.
"""

from __future__ import annotations

import base64
import concurrent.futures
from contextlib import contextmanager
import csv
import hashlib
import io
import json
import logging
import os
import queue
import re
import shlex
import socket
import statistics
import subprocess
import tarfile
import tempfile
import threading
import time
import unicodedata
import urllib.request
import uuid
from pathlib import Path
from typing import Any, Callable, Dict, Iterator, List, Optional, Tuple

try:
    from .ssh_session import MP_CLNT_CLEANUP_SH, PersistentSSHBridge, _create_askpass_file, _remove_askpass_file, _ssh_cmd
    from .modem_service import EDMFAPP_MOD_NAMES, parse_edmfapp_ca
except ImportError:
    MP_CLNT_CLEANUP_SH = ""
    EDMFAPP_MOD_NAMES = {0: "BPSK", 1: "QPSK", 2: "16QAM", 3: "64QAM", 4: "256QAM"}
    parse_edmfapp_ca = None  # type: ignore[assignment]
    # Modo standalone quando carregado via importlib por cli/nx620v_suite.py (stdlib pura)
    PersistentSSHBridge = Any  # type: ignore[misc,assignment]

    def _create_askpass_file(password: str) -> str:
        if os.name == "nt":
            fd, path = tempfile.mkstemp(prefix="nx620v_ap_", suffix=".cmd")
            with os.fdopen(fd, "w", encoding="utf-8", newline="\r\n") as f:
                esc = (
                    password.replace("^", "^^")
                    .replace("&", "^&")
                    .replace("|", "^|")
                    .replace("<", "^<")
                    .replace(">", "^>")
                    .replace("%", "%%")
                )
                f.write("@echo off\nchcp 65001 >nul\necho " + esc + "\n")
        else:
            fd, path = tempfile.mkstemp(prefix="nx620v_ap_", suffix=".sh")
            with os.fdopen(fd, "w", encoding="utf-8") as f:
                f.write("#!/bin/sh\nprintf '%s\\n' " + shlex.quote(password) + "\n")
            os.chmod(path, 0o700)
        return path

    def _remove_askpass_file(path: Optional[str]) -> None:
        if path and os.path.exists(path):
            try:
                os.remove(path)
            except OSError:
                pass

    def _ssh_cmd(host: str, user: str, port: int) -> List[str]:
        null_dev = "NUL" if os.name == "nt" else "/dev/null"
        return [
            "ssh",
            "-4",
            "-T",
            "-p",
            str(port),
            "-o",
            "StrictHostKeyChecking=no",
            "-o",
            f"UserKnownHostsFile={null_dev}",
            "-o",
            "ConnectTimeout=5",
            "-o",
            "ServerAliveInterval=5",
            "-o",
            "ServerAliveCountMax=2",
            "-o",
            "PubkeyAuthentication=no",
            f"{user}@{host}",
        ]

logger = logging.getLogger("nx620v.speedtest")

# --- Constantes LAN (nx_speedd) ---
SPEEDD_BIN_PATH = Path(__file__).resolve().parent / "bin" / "nx_speedd"
SPEEDD_SHA256 = "6d7fb53fe79cefc7bf17c5d4907d92bbb0c2f3f4f7e67564093105c53dc2b1c1"
REMOTE_SPEEDD_PATH = "/var/tmp/nx_speedd"
REMOTE_SPEEDD_LOG = "/var/tmp/nx_speedd.log"
DEFAULT_SPEEDD_PORT = 5201

# --- Constantes WAN (Ookla Speedtest CLI aarch64) ---
OOKLA_VERSION = "1.2.0"
OOKLA_TGZ_URL = f"https://install.speedtest.net/app/cli/ookla-speedtest-{OOKLA_VERSION}-linux-aarch64.tgz"
OOKLA_TGZ_SHA256 = "3953d231da3783e2bf8904b6dd72767c5c6e533e163d3742fd0437affa431bd3"
OOKLA_BIN_SHA256 = "d99fa13293f658b53eaa79fe81f4b210db39fdfc1e9698f33da3f234a6008df7"
OOKLA_BIN_MD5 = "8ca30d165d5119f0c9fc38f4de484e81"
OOKLA_MAX_TGZ_BYTES = 8 * 1024 * 1024

REMOTE_OOKLA_DIR = "/data/nx620v"
REMOTE_OOKLA_BIN = f"{REMOTE_OOKLA_DIR}/speedtest"
REMOTE_OOKLA_CA = f"{REMOTE_OOKLA_DIR}/cacert.pem"

LOCAL_OOKLA_BASE = Path(__file__).resolve().parents[1] / "data" / "ookla"
LOCAL_OOKLA_DIR = LOCAL_OOKLA_BASE / OOKLA_VERSION
LOCAL_SERVERS_CSV = LOCAL_OOKLA_BASE / "speedtest-servers.csv"

SERVERS_CSV_URL = (
    "https://gist.githubusercontent.com/stas-sl/eecfbf3ba2497d1171dcb28cc0fb73ee/raw/"
    "242ea6054340e0019fab135cd5e4d5ec6120c37a/speedtest-servers.csv"
)
CACERT_FALLBACK_URL = "https://curl.se/ca/cacert.pem"

_SPEEDTEST_LOCK = threading.Lock()
_UL_PAYLOAD = os.urandom(262144)


class SpeedtestError(RuntimeError):
    pass


# ==============================================================================
# Utilitários de normalização e boost de CPU (2,0 GHz) + Ventoinha (TURBO)
# ==============================================================================

def _norm_search(text: str) -> str:
    nfkd = unicodedata.normalize("NFKD", text or "")
    return "".join(ch for ch in nfkd if not unicodedata.combining(ch)).lower().strip()


def _read_cpu_governor(run_shell_fn: Callable[[str, float], str]) -> str:
    raw = run_shell_fn(
        "cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null || echo schedutil",
        6.0,
    ).strip()
    gov = raw.splitlines()[0].strip() if raw else "schedutil"
    if not re.fullmatch(r"[a-zA-Z0-9_-]{2,32}", gov):
        return "schedutil"
    return gov


def _set_cpu_governor(run_shell_fn: Callable[[str, float], str], gov: str) -> None:
    safe_gov = (gov or "schedutil").strip()
    if not re.fullmatch(r"[a-zA-Z0-9_-]{2,32}", safe_gov):
        return
    run_shell_fn(
        f'for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo {safe_gov} > "$g" 2>/dev/null || true; done',
        6.0,
    )


@contextmanager
def performance_boost_guard(
    run_shell_fn: Callable[[str, float], str],
    fan_svc: Any = None,
) -> Iterator[Dict[str, Any]]:
    """
    Trava a CPU do NX620v em `performance` (2,0 GHz) e a ventoinha em `TURBO` (100%),
    restaurando exatamente o governor e o modo/marcha anteriores da ventoinha em `finally`.
    """
    prev_gov = "schedutil"
    fan_info: Dict[str, Any] = {}
    fan_boosted = False
    cpu_boosted = False
    standalone_prev_te_running = False
    standalone_prev_gear: Optional[int] = None

    try:
        try:
            prev_gov = _read_cpu_governor(run_shell_fn)
            if prev_gov != "performance":
                _set_cpu_governor(run_shell_fn, "performance")
            cpu_boosted = True
        except Exception as exc:
            logger.warning("Não foi possível travar governor em performance: %s", exc)

        if fan_svc is not None:
            try:
                fan_info = fan_svc.acquire_turbo_boost()
                fan_boosted = True
            except Exception as exc:
                logger.warning("Não foi possível ativar boost TURBO da ventoinha via FanService: %s", exc)
        else:
            # Modo standalone (ex.: CLI sem FanService)
            try:
                st_raw = run_shell_fn(
                    'p=$(pidof thermal_engine 2>/dev/null | awk \'{print $1}\'); '
                    'te="0"; [ -n "$p" ] && st=$(awk \'{print $3}\' /proc/$p/stat 2>/dev/null) && [ "$st" != "T" ] && te="1"; '
                    'echo "TE=$te"; grep "^FAN" /proc/tp_led 2>/dev/null || true',
                    6.0,
                )
                standalone_prev_te_running = "TE=1" in st_raw
                # Decodifica marcha atual do /proc/tp_led
                vals: Dict[str, int] = {}
                for ln in st_raw.splitlines():
                    m = re.match(r"^(FAN[012])\s+\d+\s+\d+\s+\d+\s+\d+\s+(\d+)", ln.strip())
                    if m:
                        vals[m.group(1)] = int(m.group(2))
                if vals:
                    if vals.get("FAN0", 1) == 1:
                        standalone_prev_gear = 0
                    elif vals.get("FAN1", 0) == 1 and vals.get("FAN2", 0) == 0:
                        standalone_prev_gear = 1
                    elif vals.get("FAN1", 0) == 0 and vals.get("FAN2", 0) == 1:
                        standalone_prev_gear = 2
                    else:
                        standalone_prev_gear = 3
                run_shell_fn("killall -STOP thermal_engine 2>/dev/null || true; /lib/fan_speed set 3", 6.0)
                fan_boosted = True
                fan_info = {
                    "prev_mode": "factory" if standalone_prev_te_running else "manual",
                    "prev_gear": standalone_prev_gear,
                }
            except Exception as exc:
                logger.warning("Não foi possível ativar boost TURBO da ventoinha (standalone): %s", exc)

        yield {
            "prev_governor": prev_gov,
            "cpu_boosted": cpu_boosted,
            "fan_boosted": fan_boosted,
            "prev_fan_mode": fan_info.get("prev_mode"),
            "prev_fan_gear": fan_info.get("prev_gear"),
        }
    finally:
        if cpu_boosted and prev_gov:
            for _attempt in range(2):
                try:
                    _set_cpu_governor(run_shell_fn, prev_gov)
                    break
                except Exception as exc:
                    if _attempt == 0:
                        time.sleep(1.0)
                    else:
                        logger.warning("Falha ao restaurar governor CPU (%s): %s", prev_gov, exc)
        if fan_boosted:
            if fan_svc is not None:
                for _attempt in range(2):
                    try:
                        fan_svc.release_turbo_boost()
                        break
                    except Exception as exc:
                        if _attempt == 0:
                            time.sleep(1.0)
                        else:
                            logger.warning("Falha ao restaurar ventoinha via FanService: %s", exc)
            else:
                try:
                    if standalone_prev_te_running:
                        run_shell_fn("killall -CONT thermal_engine 2>/dev/null || true", 6.0)
                    elif standalone_prev_gear is not None:
                        run_shell_fn(f"/lib/fan_speed set {standalone_prev_gear}", 6.0)
                except Exception as exc:
                    logger.warning("Falha ao restaurar ventoinha (standalone): %s", exc)


# ==============================================================================
# Bloco LAN (PC <-> NX620v via nx_speedd em RAM)
# ==============================================================================

def verify_local_speedd() -> bytes:
    """Lê e valida a integridade SHA-256 do binário ARM64 `nx_speedd` empacotado na suíte."""
    if not SPEEDD_BIN_PATH.is_file():
        raise RuntimeError(f"Binário nx_speedd não encontrado em {SPEEDD_BIN_PATH}.")
    data = SPEEDD_BIN_PATH.read_bytes()
    digest = hashlib.sha256(data).hexdigest().lower()
    if digest != SPEEDD_SHA256:
        raise RuntimeError(
            f"SHA-256 inválido para nx_speedd (esperado {SPEEDD_SHA256[:12]}..., obtido {digest[:12]}...)."
        )
    return data


def deploy_speedd(run_shell_fn: Callable[[str, float], str]) -> Dict[str, Any]:
    """Envia `nx_speedd` para `/var/tmp/nx_speedd` (RAM) apenas se o MD5 remoto ainda não bater."""
    data = verify_local_speedd()
    local_md5 = hashlib.md5(data).hexdigest().lower()
    cur_md5 = run_shell_fn(
        f"md5sum {REMOTE_SPEEDD_PATH} 2>/dev/null | awk '{{print $1}}'", 8.0
    ).strip().lower()
    uploaded = False
    if cur_md5 != local_md5:
        run_shell_fn(f"killall nx_speedd 2>/dev/null || true; rm -f {REMOTE_SPEEDD_PATH}", 8.0)
        step = 1024
        batch_lines: List[str] = []
        for i in range(0, len(data), step):
            hx = "".join(f"\\x{b:02x}" for b in data[i : i + step])
            batch_lines.append(f'echo -ne "{hx}" >> {REMOTE_SPEEDD_PATH}')
            if len(batch_lines) >= 6:
                run_shell_fn("; ".join(batch_lines), 15.0)
                batch_lines.clear()
        if batch_lines:
            run_shell_fn("; ".join(batch_lines), 15.0)
        rem_md5 = run_shell_fn(
            f"md5sum {REMOTE_SPEEDD_PATH} 2>/dev/null | awk '{{print $1}}'", 8.0
        ).strip().lower()
        if rem_md5 != local_md5:
            raise RuntimeError(
                f"Falha na verificação MD5 após upload do nx_speedd (local={local_md5[:10]}, remoto={rem_md5[:10]})."
            )
        uploaded = True
    run_shell_fn(f"chmod +x {REMOTE_SPEEDD_PATH}", 6.0)
    return {"uploaded": uploaded, "bytes": len(data), "md5": local_md5}


def start_speedd(
    run_shell_fn: Callable[[str, float], str],
    bind_ip: str,
    port: int = DEFAULT_SPEEDD_PORT,
    idle_secs: int = 90,
) -> str:
    """Inicia `/var/tmp/nx_speedd` vinculado exclusivamente ao IP da LAN (`bind_ip`)."""
    safe_ip = (bind_ip or "").strip()
    try:
        socket.inet_aton(safe_ip)
    except OSError as exc:
        raise ValueError(f"IP LAN inválido para bind do nx_speedd: '{bind_ip}'") from exc
    p = max(1024, min(65535, int(port)))
    idle = max(30, min(600, int(idle_secs)))
    out = run_shell_fn(
        f"killall nx_speedd 2>/dev/null || true; (usleep 200000 2>/dev/null || sleep 1); "
        f"({REMOTE_SPEEDD_PATH} {p} {safe_ip} {idle} </dev/null >{REMOTE_SPEEDD_LOG} 2>&1 &); "
        f"(usleep 400000 2>/dev/null || sleep 1); cat {REMOTE_SPEEDD_LOG} 2>/dev/null || true",
        10.0,
    )
    return out.strip()


def stop_speedd(run_shell_fn: Callable[[str, float], str]) -> None:
    """Encerra qualquer instância do `nx_speedd` em execução no roteador."""
    try:
        run_shell_fn("killall nx_speedd 2>/dev/null || true", 6.0)
    except Exception:
        pass


def measure_lan_ping(host: str, port: int = DEFAULT_SPEEDD_PORT, count: int = 5) -> Dict[str, Any]:
    """Mede latência TCP/HTTP LAN contra `GET /ping` do `nx_speedd`."""
    samples: List[float] = []
    for _ in range(max(1, min(10, int(count)))):
        t0 = time.perf_counter()
        s = socket.create_connection((host, port), timeout=4.0)
        try:
            s.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
            s.settimeout(4.0)
            s.sendall(b"GET /ping HTTP/1.1\r\nHost: lan\r\nConnection: close\r\n\r\n")
            resp = s.recv(256)
            if b"pong" in resp:
                samples.append(round((time.perf_counter() - t0) * 1000.0, 2))
        finally:
            s.close()
    if not samples:
        raise RuntimeError(f"nx_speedd não respondeu em {host}:{port} (/ping).")
    jitter = round(statistics.pstdev(samples), 2) if len(samples) >= 2 else 0.0
    return {
        "min_ms": round(min(samples), 2),
        "median_ms": round(statistics.median(samples), 2),
        "max_ms": round(max(samples), 2),
        "jitter_ms": jitter,
        "samples_ms": samples,
    }


class _AtomicCounter:
    __slots__ = ("_lock", "_val")

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._val = 0

    def add(self, n: int) -> None:
        with self._lock:
            self._val += n

    def get(self) -> int:
        with self._lock:
            return self._val


def _dl_worker(
    host: str,
    port: int,
    secs: int,
    counter: Optional[_AtomicCounter] = None,
    cancel_event: Optional[threading.Event] = None,
    deadline: Optional[float] = None,
) -> Tuple[int, str, float]:
    total = 0
    s: Optional[socket.socket] = None
    end_t = time.perf_counter()
    try:
        s = socket.create_connection((host, port), timeout=5.0)
        s.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
        try:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 1024 * 1024)
        except OSError:
            pass
        # Timeout curto para respeitar o deadline exato no lado cliente sem depender do FIN do servidor
        s.settimeout(0.15)
        # Pede +1s ao nx_speedd para manter os 8 fluxos saturados até o corte exato em `deadline`
        req_secs = min(20, max(2, int(secs) + 1))
        s.sendall(f"DL {req_secs}\n".encode("ascii"))
        buf = bytearray(262144)
        mv = memoryview(buf)
        hard_deadline = deadline if deadline is not None else (time.perf_counter() + float(secs))
        while True:
            if cancel_event is not None and cancel_event.is_set():
                break
            now = time.perf_counter()
            if now >= hard_deadline:
                break
            rem = hard_deadline - now
            if rem < 0.15:
                try:
                    s.settimeout(max(0.02, rem))
                except OSError:
                    pass
            try:
                n = s.recv_into(mv)
            except socket.timeout:
                if time.perf_counter() >= hard_deadline:
                    break
                continue
            if n <= 0:
                break
            total += n
            if counter is not None:
                counter.add(n)
        end_t = time.perf_counter()
        return total, "", end_t
    except Exception as exc:
        end_t = time.perf_counter()
        return total, str(exc), end_t
    finally:
        if s is not None:
            try:
                s.close()
            except OSError:
                pass


def _ul_worker(
    host: str,
    port: int,
    secs: int,
    counter: Optional[_AtomicCounter] = None,
    cancel_event: Optional[threading.Event] = None,
    deadline: Optional[float] = None,
) -> Tuple[int, str, float]:
    sent = 0
    s: Optional[socket.socket] = None
    end_t = time.perf_counter()
    try:
        s = socket.create_connection((host, port), timeout=5.0)
        s.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
        try:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, 1024 * 1024)
        except OSError:
            pass
        s.settimeout(0.5)
        s.sendall(b"UL\n")
        hard_deadline = deadline if deadline is not None else (time.perf_counter() + float(secs))
        while time.perf_counter() < hard_deadline:
            if cancel_event is not None and cancel_event.is_set():
                break
            try:
                s.sendall(_UL_PAYLOAD)
            except socket.timeout:
                if time.perf_counter() >= hard_deadline:
                    break
                continue
            chunk_len = len(_UL_PAYLOAD)
            sent += chunk_len
            if counter is not None:
                counter.add(chunk_len)
        if cancel_event is not None and cancel_event.is_set():
            return sent, "cancelled", time.perf_counter()
        s.shutdown(socket.SHUT_WR)
        s.settimeout(0.8)
        try:
            resp = s.recv(128).decode("ascii", "ignore").strip()
        except socket.timeout:
            resp = ""
        end_t = time.perf_counter()
        m = re.search(r"OK\s+(\d+)", resp)
        return (int(m.group(1)) if m else sent), "", end_t
    except Exception as exc:
        end_t = time.perf_counter()
        return sent, str(exc), end_t
    finally:
        if s is not None:
            try:
                s.close()
            except OSError:
                pass


def run_tcp_burst(
    host: str,
    port: int,
    direction: str,
    secs: int = 5,
    streams: int = 4,
    on_midpoint: Optional[Callable[[], Any]] = None,
    on_sample: Optional[Callable[[], Any]] = None,
    sample_interval: float = 1.5,
    on_progress: Optional[Callable[[Dict[str, Any]], None]] = None,
    progress_interval: float = 0.25,
    cancel_event: Optional[threading.Event] = None,
) -> Dict[str, Any]:
    """Executa rajada TCP paralela (`dl` ou `ul`) com corte preciso em `secs` e streaming sem cauda morta."""
    d_secs = max(1, min(15, int(secs)))
    n_streams = max(1, min(8, int(streams)))
    worker = _dl_worker if direction == "dl" else _ul_worker
    counter = _AtomicCounter()

    t0 = time.perf_counter()
    burst_deadline = t0 + float(d_secs)
    mid_box: List[Any] = [None]
    mid_thread: Optional[threading.Thread] = None
    mid_started = False
    samples: List[Any] = []
    curve_points: List[Dict[str, Any]] = []

    def _run_midpoint_async() -> None:
        if on_midpoint is None:
            return
        try:
            mid_box[0] = on_midpoint()
        except Exception:
            mid_box[0] = None

    with concurrent.futures.ThreadPoolExecutor(max_workers=n_streams) as ex:
        futs = [ex.submit(worker, host, port, d_secs, counter, cancel_event, burst_deadline) for _ in range(n_streams)]

        if on_progress is not None:
            p_int = max(0.15, float(progress_interval))
            prev_t = t0
            prev_b = 0
            mid_at = t0 + max(0.5, d_secs / 2.0)
            while not all(f.done() for f in futs):
                if cancel_event is not None and cancel_event.is_set():
                    break
                rem_to_end = burst_deadline - time.perf_counter()
                if rem_to_end <= 0.0:
                    break
                time.sleep(min(p_int, rem_to_end))
                now = time.perf_counter()
                elapsed = max(0.01, min(now - t0, float(d_secs)))
                cur_b = counter.get()
                dt = max(0.01, now - prev_t)
                db = max(0, cur_b - prev_b)
                instant_mbps = round(db * 8.0 / (dt * 1_000_000.0), 1)
                avg_mbps = round(cur_b * 8.0 / (elapsed * 1_000_000.0), 1)
                prog = min(1.0, round(elapsed / float(d_secs), 3))
                pt = {
                    "elapsed_ms": int(elapsed * 1000),
                    "bytes": cur_b,
                    "mbps": avg_mbps,
                    "instant_mbps": instant_mbps,
                    "progress": prog,
                }
                curve_points.append(pt)
                try:
                    on_progress(pt)
                except Exception:
                    pass
                prev_t = now
                prev_b = cur_b
                if on_midpoint is not None and not mid_started and now >= mid_at:
                    mid_started = True
                    mid_thread = threading.Thread(target=_run_midpoint_async, daemon=True, name="lan-midpoint")
                    mid_thread.start()
        elif on_sample is not None:
            interval = max(0.6, float(sample_interval))
            sample_deadline = t0 + max(0.8, d_secs - 0.3)
            time.sleep(min(interval, max(0.5, d_secs / 3.0)))
            while time.perf_counter() < sample_deadline:
                if all(f.done() for f in futs):
                    break
                try:
                    s_val = on_sample()
                    if s_val is not None:
                        samples.append(s_val)
                except Exception:
                    pass
                rem = sample_deadline - time.perf_counter()
                if rem <= 0.2:
                    break
                time.sleep(min(interval, rem))
            if samples:
                mid_box[0] = samples[len(samples) // 2]
        elif on_midpoint is not None:
            time.sleep(max(0.5, d_secs / 2.0))
            _run_midpoint_async()

        results = [f.result() for f in futs]

    if mid_thread is not None:
        mid_thread.join(timeout=2.5)

    # Usa o instante real de término dos workers (evita incluir sono do loop ou FIN atrasado)
    worker_ends = [r[2] for r in results if len(r) >= 3 and r[2] > t0]
    raw_elapsed = (max(worker_ends) - t0) if worker_ends else (time.perf_counter() - t0)
    # Em DL o corte é exato em burst_deadline; em UL permite pequena drenagem de buffer TCP (até +0,35s)
    max_allowed = float(d_secs) + (0.15 if direction == "dl" else 0.35)
    elapsed = max(0.01, min(raw_elapsed, max_allowed))
    total_bytes = sum(r[0] for r in results)
    errs = [r[1] for r in results if r[1] and r[1] != "cancelled"]
    return {
        "direction": direction,
        "streams": n_streams,
        "duration_req_sec": d_secs,
        "elapsed_sec": round(elapsed, 2),
        "bytes": total_bytes,
        "mbps": round(total_bytes * 8.0 / (elapsed * 1_000_000.0), 1),
        "errors": errs[:4],
        "midpoint": mid_box[0],
        "samples": samples,
        "curve": curve_points,
    }


def _parse_stat_counters(raw: str) -> Dict[str, Any]:
    out: Dict[str, Any] = {}
    for ln in (raw or "").splitlines():
        if "CurrentTemperature" in ln:
            m = re.search(r"=\s*(-?\d+)", ln)
            if m:
                out["temp_c"] = int(m.group(1))
        elif "Tx success" in ln:
            m = re.search(r"=\s*(\d+)", ln)
            if m:
                out["tx_success"] = int(m.group(1))
        elif "Tx fail count" in ln:
            m = re.search(r"=\s*(\d+)(?:.*?PER=([0-9.]+)%)?", ln)
            if m:
                out["tx_fail"] = int(m.group(1))
                if m.group(2) is not None:
                    out["tx_per_pct"] = float(m.group(2))
        elif "Rx success" in ln:
            m = re.search(r"=\s*(\d+)", ln)
            if m:
                out["rx_success"] = int(m.group(1))
        elif "Rx with CRC" in ln:
            m = re.search(r"=\s*(\d+)(?:.*?PER=([0-9.]+)%)?", ln)
            if m:
                out["rx_crc"] = int(m.group(1))
                if m.group(2) is not None:
                    out["rx_per_pct"] = float(m.group(2))
    return out


def _parse_cpu_line(raw: str) -> List[int]:
    for ln in (raw or "").splitlines():
        parts = ln.split()
        if parts and parts[0] == "cpu":
            # Soma apenas os 8 primeiros campos (user..softirq), excluindo guest/guest_nice (já contidos em user/nice)
            return [int(x) for x in parts[1:9] if x.isdigit()]
    return []


def _calc_cpu_pct(pre: List[int], post: List[int]) -> Optional[float]:
    if len(pre) < 4 or len(post) < 4:
        return None
    n = min(len(pre), len(post), 8)
    dt = sum(post[:n]) - sum(pre[:n])
    di = (post[3] - pre[3]) + ((post[4] - pre[4]) if n > 4 else 0)
    return round(max(0.0, min(100.0, 100.0 * (dt - di) / dt)), 1) if dt > 0 else None


def _parse_stainfo_lines(raw: str) -> List[Dict[str, Any]]:
    clients: List[Dict[str, Any]] = []
    pat = re.compile(
        r"([0-9a-fA-F]{2}(?::[0-9a-fA-F]{2}){5})\s+\S+\s+(\d+)\s+(\d+)\s+\d+\s+\d+\s+\d+\s+\d+\s+"
        r"(-?\d+/-?\d+(?:/-?\d+)*)\s+(\S+)\s+(\d+M/\d+M)\s*(\S+)\s+(\S+)\s+\S+\s+\d+\s+(\d+/\d+)"
    )
    for ln in (raw or "").splitlines():
        m = pat.search(ln)
        if not m:
            continue
        bw_tx, bw_rx = m.group(6).split("/", 1)
        mcs = m.group(7).split("/", 1)
        rates = m.group(9).split("/", 1)
        clients.append({
            "mac": m.group(1).lower(),
            "rssi_chains": m.group(4),
            "phy_mode": m.group(5),
            "tx_bw": bw_tx,
            "rx_bw": bw_rx,
            "tx_mcs": mcs[0],
            "rx_mcs": mcs[1] if len(mcs) > 1 else "",
            "tx_phy_mbps": int(rates[0]) if rates[0].isdigit() else None,
            "rx_phy_mbps": int(rates[1]) if len(rates) > 1 and rates[1].isdigit() else None,
        })
    return clients


def _sample_stat_and_cpu(run_shell_fn: Callable[[str, float], str], iface: str) -> Tuple[Dict[str, Any], List[int]]:
    if iface in ("rai0", "ra0"):
        raw = run_shell_fn(
            f'_c=""; read -r _c < /proc/stat 2>/dev/null; echo "$_c"; echo __NXST__; /usr/sbin/iwpriv {iface} stat 2>&1',
            8.0,
        )
        parts = raw.split("__NXST__", 1)
        cpu = _parse_cpu_line(parts[0])
        st = _parse_stat_counters(parts[1] if len(parts) > 1 else "")
        return st, cpu
    raw = run_shell_fn('_c=""; read -r _c < /proc/stat 2>/dev/null; echo "$_c"', 6.0)
    return {}, _parse_cpu_line(raw)


def _sample_stainfo(run_shell_fn: Callable[[str, float], str], iface: str) -> str:
    if iface not in ("rai0", "ra0"):
        return ""
    mark = f"NXSPD_{uuid.uuid4().hex[:6]}"
    raw = run_shell_fn(
        f'echo "{mark}" > /dev/kmsg 2>/dev/null || true; '
        f"/usr/sbin/iwpriv {iface} show stainfo >/dev/null 2>&1; sleep 0.20; dmesg | tail -n 140",
        10.0,
    )
    return raw.rsplit(mark, 1)[-1].strip() if mark in raw else raw.strip()


def _resolve_local_ip_to_router(router_host: str, client_ip: str = "") -> str:
    ip = (client_ip or "").strip()
    if ip and ip not in ("127.0.0.1", "::1", "localhost"):
        return ip
    s: Optional[socket.socket] = None
    try:
        s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        s.connect((router_host, DEFAULT_SPEEDD_PORT))
        return s.getsockname()[0]
    except OSError:
        return ""
    finally:
        if s is not None:
            try:
                s.close()
            except OSError:
                pass


def detect_lan_client_interface(
    ssh_bridge: PersistentSSHBridge,
    client_ip: str = "",
) -> Dict[str, Any]:
    """
    Detecta automaticamente por qual interface do NX620v o cliente está conectado
    (`rai0` Wi-Fi 5 GHz, `ra0` Wi-Fi 2.4 GHz ou `eth0` Ethernet) cruzando ARP + FDB `br0`.
    """
    pc_ip = _resolve_local_ip_to_router(getattr(ssh_bridge, "host", "192.168.1.1"), client_ip)
    fallback = {
        "iface": "rai0",
        "kind": "wifi_5g",
        "label": "Wi-Fi 5 GHz (rai0)",
        "client_ip": pc_ip,
        "client_mac": "",
        "detected": False,
    }
    try:
        raw = ssh_bridge.run_shell(
            'export PATH=/sbin:/usr/sbin:/bin:/usr/bin; '
            'echo "__ARP__"; cat /proc/net/arp 2>/dev/null; '
            'echo "__MACS__"; brctl showmacs br0 2>/dev/null; '
            'echo "__BRSHOW__"; brctl show 2>/dev/null; '
            'echo "__IFUP__"; '
            'for i in rai0 ra0 eth0 eth1; do '
            '  [ -d "/sys/class/net/$i" ] || continue; '
            '  _f=""; _m=""; read -r _f < "/sys/class/net/$i/flags" 2>/dev/null; '
            '  read -r _m < "/sys/class/net/$i/address" 2>/dev/null; '
            '  echo "$i:$_f:$_m"; '
            'done',
            timeout=8.0,
            retry=True,
        )
    except Exception:
        return fallback

    def _sec(tag: str) -> str:
        m = re.search(rf"__{tag}__\s*\n(.*?)(?=\n__[A-Z]+__|\Z)", raw, re.S)
        return m.group(1) if m else ""

    pc_mac = ""
    for ln in _sec("ARP").splitlines():
        parts = ln.split()
        if len(parts) >= 4 and parts[0] == pc_ip and re.fullmatch(r"[0-9a-fA-F:]{17}", parts[3]):
            pc_mac = parts[3].lower()
            break

    # Ordem de portas do br0 em `brctl show` (1-based)
    br_ifaces: List[str] = []
    in_br0 = False
    for ln in _sec("BRSHOW").splitlines():
        if ln.startswith("br0"):
            in_br0 = True
            cols = ln.split()
            if len(cols) >= 4:
                br_ifaces.append(cols[3].strip())
        elif in_br0:
            if ln and not ln[0].isspace():
                break
            tok = ln.strip()
            if tok:
                br_ifaces.append(tok)

    # MACs locais por porta no FDB e porta do cliente
    client_port: Optional[int] = None
    port_local_mac: Dict[int, str] = {}
    for ln in _sec("MACS").splitlines():
        parts = ln.split()
        if len(parts) >= 3 and parts[0].isdigit():
            pno = int(parts[0])
            mac = parts[1].lower()
            is_local = parts[2].lower() == "yes"
            if is_local and pno not in port_local_mac:
                port_local_mac[pno] = mac
            elif not is_local and pc_mac and mac == pc_mac:
                client_port = pno

    if_macs: Dict[str, str] = {}
    if_up: Dict[str, bool] = {}
    for ln in _sec("IFUP").splitlines():
        parts = ln.strip().split(":", 2)
        if len(parts) == 3:
            name, fl_s, mac_s = parts
            if_macs[name] = mac_s.lower()
            try:
                if_up[name] = (int(fl_s, 0) & 1) != 0
            except ValueError:
                if_up[name] = False

    resolved_if = ""
    if client_port is not None:
        lmac = port_local_mac.get(client_port)
        if lmac:
            for nm in ("rai0", "ra0", "eth0", "eth1"):
                if if_macs.get(nm) == lmac and if_up.get(nm, True):
                    resolved_if = nm
                    break
        if not resolved_if and 1 <= client_port <= len(br_ifaces):
            resolved_if = br_ifaces[client_port - 1]

    if not resolved_if:
        if if_up.get("rai0"):
            resolved_if = "rai0"
        elif if_up.get("ra0"):
            resolved_if = "ra0"
        else:
            resolved_if = "eth0"

    if resolved_if.startswith("rai"):
        return {"iface": "rai0", "kind": "wifi_5g", "label": "Wi-Fi 5 GHz (rai0)", "client_ip": pc_ip, "client_mac": pc_mac, "detected": client_port is not None}
    if resolved_if.startswith("ra"):
        return {"iface": "ra0", "kind": "wifi_2g", "label": "Wi-Fi 2.4 GHz (ra0)", "client_ip": pc_ip, "client_mac": pc_mac, "detected": client_port is not None}
    eth_name = "eth1" if resolved_if.startswith("eth1") else "eth0"
    return {"iface": eth_name, "kind": "ethernet", "label": f"Ethernet ({eth_name})", "client_ip": pc_ip, "client_mac": pc_mac, "detected": client_port is not None}


def _read_thermal_snapshot_shell(run_shell_fn: Callable[[str, float], str]) -> Dict[str, Optional[float]]:
    raw = run_shell_fn(
        'for _z in /sys/class/thermal/thermal_zone*; do '
        '[ -d "$_z" ] || continue; _t=""; _v=""; '
        'read -r _t < "$_z/type" 2>/dev/null; read -r _v < "$_z/temp" 2>/dev/null; '
        'echo "${_z##*/}:$_t:$_v"; done',
        6.0,
    )
    return _parse_thermal_lines(raw)


def _parse_thermal_lines(raw: str) -> Dict[str, Optional[float]]:
    temps: Dict[str, float] = {}
    for ln in (raw or "").splitlines():
        if ":" not in ln:
            continue
        parts = ln.split(":")
        if len(parts) >= 3:
            zname, k, v = parts[0].strip(), parts[1].strip() or parts[0].strip(), parts[2].strip()
        else:
            zname, k, v = "", parts[0].strip(), parts[1].strip()
        if not k or not re.fullmatch(r"-?\d+", v):
            continue
        iv = int(v)
        # Sysfs thermal_zone*/temp é sempre em miligraus Celsius (m°C)
        c = round(iv / 1000.0, 1)
        if -20.0 <= c <= 140.0:
            key = k if k not in temps else (f"{k}_{zname}" if zname else k)
            temps[key] = c
    pa_vals = [temps[k] for k in ("nrpa_ntc", "ltepa_ntc", "md_5g", "md_4g") if k in temps]
    peak_vals = [v for v in temps.values()]
    return {
        "soc_temp": temps.get("soc_max"),
        "pa5_temp": temps.get("nrpa_ntc"),
        "pa4_temp": temps.get("ltepa_ntc"),
        "md5_temp": temps.get("md_5g"),
        "pa_temp": round(max(pa_vals), 1) if pa_vals else None,
        "peak_temp": round(max(peak_vals), 1) if peak_vals else None,
    }


def _summarize_rf_timeline(samples: List[Dict[str, Any]]) -> Dict[str, Any]:
    """Calcula distribuição % de Rank Index (1..4), modulações DL/UL e perfil térmico."""
    ri_counts = {1: 0, 2: 0, 3: 0, 4: 0}
    ri_vals: List[int] = []
    dl_mod_counts: Dict[str, int] = {"BPSK": 0, "QPSK": 0, "16QAM": 0, "64QAM": 0, "256QAM": 0}
    ul_mod_counts: Dict[str, int] = {"BPSK": 0, "QPSK": 0, "16QAM": 0, "64QAM": 0, "256QAM": 0}
    soc_list: List[float] = []
    pa_list: List[float] = []
    peak_list: List[float] = []

    for s in samples:
        ri = s.get("ri")
        if isinstance(ri, int) and 1 <= ri <= 4:
            ri_counts[ri] += 1
            ri_vals.append(ri)
        dm = s.get("dl_mod_name")
        if dm in dl_mod_counts:
            dl_mod_counts[dm] += 1
        um = s.get("ul_mod_name")
        if um in ul_mod_counts:
            ul_mod_counts[um] += 1
        if isinstance(s.get("soc_temp"), (int, float)):
            soc_list.append(float(s["soc_temp"]))
        if isinstance(s.get("pa_temp"), (int, float)):
            pa_list.append(float(s["pa_temp"]))
        if isinstance(s.get("peak_temp"), (int, float)):
            peak_list.append(float(s["peak_temp"]))

    ri_total = len(ri_vals)
    rank_dist = {
        "1": round(100.0 * ri_counts[1] / ri_total, 1) if ri_total else 0.0,
        "2": round(100.0 * ri_counts[2] / ri_total, 1) if ri_total else 0.0,
        "3": round(100.0 * ri_counts[3] / ri_total, 1) if ri_total else 0.0,
        "4": round(100.0 * ri_counts[4] / ri_total, 1) if ri_total else 0.0,
        "counts": {str(k): v for k, v in ri_counts.items()},
        "samples": ri_total,
        "avg_rank": round(sum(ri_vals) / ri_total, 2) if ri_total else None,
        "max_rank": max(ri_vals) if ri_vals else None,
    }

    dl_m_tot = sum(dl_mod_counts.values())
    ul_m_tot = sum(ul_mod_counts.values())
    dl_mod_dist = {
        **{k: (round(100.0 * v / dl_m_tot, 1) if dl_m_tot else 0.0) for k, v in dl_mod_counts.items()},
        "samples": dl_m_tot,
    }
    ul_mod_dist = {
        **{k: (round(100.0 * v / ul_m_tot, 1) if ul_m_tot else 0.0) for k, v in ul_mod_counts.items()},
        "samples": ul_m_tot,
    }

    thermal_profile = {
        "start_soc": soc_list[0] if soc_list else None,
        "peak_soc": max(soc_list) if soc_list else None,
        "end_soc": soc_list[-1] if soc_list else None,
        "start_pa": pa_list[0] if pa_list else None,
        "peak_pa": max(pa_list) if pa_list else None,
        "end_pa": pa_list[-1] if pa_list else None,
        "peak_overall": max(peak_list) if peak_list else None,
    }
    return {
        "rank_distribution": rank_dist,
        "dl_mod_distribution": dl_mod_dist,
        "ul_mod_distribution": ul_mod_dist,
        "thermal_profile": thermal_profile,
    }


def run_lan_speedtest(
    host: str,
    run_shell_fn: Callable[[str, float], str],
    duration_secs: int = 5,
    streams: int = 4,
    mode: str = "both",
    iface: str = "rai0",
    port: int = DEFAULT_SPEEDD_PORT,
    fan_svc: Any = None,
    use_boost: bool = True,
    on_event: Optional[Callable[[Dict[str, Any]], None]] = None,
    cancel_event: Optional[threading.Event] = None,
) -> Dict[str, Any]:
    """Executa Speedtest LAN completo (PC <-> NX620v) com métricas RF/CPU correlacionadas e streaming opcional."""
    clean_mode = (mode or "both").strip().lower()
    if clean_mode not in ("both", "dl", "ul"):
        raise ValueError("Modo inválido: use 'both', 'dl' ou 'ul'.")
    clean_iface = (iface or "rai0").strip()
    if clean_iface not in ("rai0", "ra0", "eth0", "eth1"):
        raise ValueError("Interface inválida: use 'rai0', 'ra0', 'eth0' ou 'eth1'.")
    iface = clean_iface
    is_wifi = iface in ("rai0", "ra0")
    secs = max(2, min(15, int(duration_secs or 5)))
    n_streams = max(1, min(8, int(streams or 4)))

    def emit(ev: Dict[str, Any]) -> None:
        if on_event is not None:
            try:
                on_event(ev)
            except Exception:
                pass

    with _SPEEDTEST_LOCK:
        boost_cm = performance_boost_guard(run_shell_fn, fan_svc=fan_svc) if use_boost else _noop_boost()
        with boost_cm as boost_meta:
            emit({"type": "phase", "phase": "preparing", "boost": boost_meta, "iface": iface})
            deploy_info = deploy_speedd(run_shell_fn)
            start_log = start_speedd(run_shell_fn, bind_ip=host, port=port, idle_secs=max(60, secs * 4 + 30))
            try:
                if cancel_event and cancel_event.is_set():
                    raise SpeedtestError("Teste cancelado pelo usuário.")

                emit({"type": "phase", "phase": "ping"})
                ping = measure_lan_ping(host, port=port, count=5)
                emit({
                    "type": "ping",
                    "latency_ms": ping["median_ms"],
                    "min_ms": ping["min_ms"],
                    "max_ms": ping["max_ms"],
                    "jitter_ms": ping.get("jitter_ms", 0.0),
                    "progress": 1.0,
                })

                dl_block: Optional[Dict[str, Any]] = None
                ul_block: Optional[Dict[str, Any]] = None
                sta_clients: List[Dict[str, Any]] = []
                therm_start = _read_thermal_snapshot_shell(run_shell_fn)
                lan_t0 = time.perf_counter()
                rf_timeline: List[Dict[str, Any]] = [
                    {"t_s": 0.0, "phase": "ping", "soc_temp": therm_start.get("soc_temp"), "peak_temp": therm_start.get("peak_temp")}
                ]

                if clean_mode in ("both", "dl"):
                    if cancel_event and cancel_event.is_set():
                        raise SpeedtestError("Teste cancelado pelo usuário.")
                    emit({"type": "phase", "phase": "download"})
                    st_pre, cpu_pre = _sample_stat_and_cpu(run_shell_fn, iface)
                    burst = run_tcp_burst(
                        host,
                        port,
                        "dl",
                        secs=secs,
                        streams=n_streams,
                        on_midpoint=lambda: _sample_stainfo(run_shell_fn, iface),
                        on_progress=(
                            (lambda pt: emit({"type": "download", **pt}))
                            if on_event is not None
                            else None
                        ),
                        cancel_event=cancel_event,
                    )
                    if cancel_event and cancel_event.is_set():
                        raise SpeedtestError("Teste cancelado pelo usuário.")
                    st_post, cpu_post = _sample_stat_and_cpu(run_shell_fn, iface)
                    th_dl = _read_thermal_snapshot_shell(run_shell_fn)
                    rf_timeline.append({
                        "t_s": round(time.perf_counter() - lan_t0, 1),
                        "phase": "download",
                        "soc_temp": th_dl.get("soc_temp"),
                        "wifi_temp": st_post.get("temp_c"),
                        "peak_temp": max([x for x in (th_dl.get("peak_temp"), st_post.get("temp_c")) if x is not None], default=None),
                    })
                    d_tx_ok = max(0, (st_post.get("tx_success") or 0) - (st_pre.get("tx_success") or 0))
                    d_tx_fail = max(0, (st_post.get("tx_fail") or 0) - (st_pre.get("tx_fail") or 0))
                    tx_per = round(100.0 * d_tx_fail / (d_tx_ok + d_tx_fail), 2) if (is_wifi and (d_tx_ok + d_tx_fail) > 0) else None
                    b_per_mpdu = round(burst["bytes"] / d_tx_ok, 1) if (is_wifi and burst["bytes"] > 0 and d_tx_ok > 0) else None
                    if isinstance(burst.get("midpoint"), str):
                        sta_clients = _parse_stainfo_lines(burst["midpoint"])
                    dl_block = {
                        "mbps": burst["mbps"],
                        "bytes": burst["bytes"],
                        "elapsed_sec": burst["elapsed_sec"],
                        "streams": burst["streams"],
                        "delta_tx_ok": d_tx_ok,
                        "delta_tx_fail": d_tx_fail,
                        "delta_tx_per_pct": tx_per,
                        "bytes_per_mpdu": b_per_mpdu,
                        "cpu_busy_pct": _calc_cpu_pct(cpu_pre, cpu_post),
                        "temp_c": st_post.get("temp_c"),
                        "errors": burst["errors"],
                        "curve": burst.get("curve", []),
                    }

                if clean_mode in ("both", "ul"):
                    if cancel_event and cancel_event.is_set():
                        raise SpeedtestError("Teste cancelado pelo usuário.")
                    emit({"type": "phase", "phase": "upload"})
                    st_pre, cpu_pre = _sample_stat_and_cpu(run_shell_fn, iface)
                    burst = run_tcp_burst(
                        host,
                        port,
                        "ul",
                        secs=secs,
                        streams=n_streams,
                        on_midpoint=(None if sta_clients else (lambda: _sample_stainfo(run_shell_fn, iface))),
                        on_progress=(
                            (lambda pt: emit({"type": "upload", **pt}))
                            if on_event is not None
                            else None
                        ),
                        cancel_event=cancel_event,
                    )
                    if cancel_event and cancel_event.is_set():
                        raise SpeedtestError("Teste cancelado pelo usuário.")
                    st_post, cpu_post = _sample_stat_and_cpu(run_shell_fn, iface)
                    th_ul = _read_thermal_snapshot_shell(run_shell_fn)
                    rf_timeline.append({
                        "t_s": round(time.perf_counter() - lan_t0, 1),
                        "phase": "upload",
                        "soc_temp": th_ul.get("soc_temp"),
                        "wifi_temp": st_post.get("temp_c"),
                        "peak_temp": max([x for x in (th_ul.get("peak_temp"), st_post.get("temp_c")) if x is not None], default=None),
                    })
                    d_rx_ok = max(0, (st_post.get("rx_success") or 0) - (st_pre.get("rx_success") or 0))
                    d_rx_crc = max(0, (st_post.get("rx_crc") or 0) - (st_pre.get("rx_crc") or 0))
                    rx_per = round(100.0 * d_rx_crc / (d_rx_ok + d_rx_crc), 2) if (is_wifi and (d_rx_ok + d_rx_crc) > 0) else None
                    if not sta_clients and isinstance(burst.get("midpoint"), str):
                        sta_clients = _parse_stainfo_lines(burst["midpoint"])
                    ul_block = {
                        "mbps": burst["mbps"],
                        "bytes": burst["bytes"],
                        "elapsed_sec": burst["elapsed_sec"],
                        "streams": burst["streams"],
                        "delta_rx_ok": d_rx_ok,
                        "delta_rx_crc": d_rx_crc,
                        "delta_rx_per_pct": rx_per,
                        "cpu_busy_pct": _calc_cpu_pct(cpu_pre, cpu_post),
                        "temp_c": st_post.get("temp_c"),
                        "errors": burst["errors"],
                        "curve": burst.get("curve", []),
                    }

                soc_vals = [x["soc_temp"] for x in rf_timeline if x.get("soc_temp") is not None]
                wifi_vals = [x["wifi_temp"] for x in rf_timeline if x.get("wifi_temp") is not None]
                peak_vals = [x["peak_temp"] for x in rf_timeline if x.get("peak_temp") is not None]
                thermal_profile = {
                    "start_soc": soc_vals[0] if soc_vals else None,
                    "peak_soc": max(soc_vals) if soc_vals else None,
                    "end_soc": soc_vals[-1] if soc_vals else None,
                    "peak_wifi": max(wifi_vals) if wifi_vals else None,
                    "peak_overall": max(peak_vals) if peak_vals else None,
                }
                return {
                    "host": host,
                    "port": port,
                    "iface": iface,
                    "is_wifi": is_wifi,
                    "mode": clean_mode,
                    "duration_secs": secs,
                    "streams": n_streams,
                    "boost": boost_meta,
                    "deploy": deploy_info,
                    "daemon_log": start_log,
                    "ping": ping,
                    "download": dl_block,
                    "upload": ul_block,
                    "sta_clients": sta_clients,
                    "rf_timeline": rf_timeline,
                    "thermal_profile": thermal_profile,
                }
            finally:
                stop_speedd(run_shell_fn)


@contextmanager
def _noop_boost() -> Iterator[Dict[str, Any]]:
    yield {"cpu_boosted": False, "fan_boosted": False}


# ==============================================================================
# Bloco WAN (Modem Quectel RG500L-EU / Ookla Speedtest CLI em /data/nx620v/)
# ==============================================================================

def _get_ca_bundle_bytes() -> bytes:
    """Obtém o bundle de certificados CA raiz (certifi local ou cache em web/data/ookla/cacert.pem)."""
    try:
        import certifi  # type: ignore

        p = Path(certifi.where())
        if p.is_file():
            return p.read_bytes()
    except Exception:
        pass
    cached_ca = LOCAL_OOKLA_BASE / "cacert.pem"
    if cached_ca.is_file() and cached_ca.stat().st_size > 50_000:
        return cached_ca.read_bytes()
    LOCAL_OOKLA_BASE.mkdir(parents=True, exist_ok=True)
    req = urllib.request.Request(CACERT_FALLBACK_URL, headers={"User-Agent": "nx620v-suite/3.0"})
    with urllib.request.urlopen(req, timeout=30) as resp:
        data = resp.read(2 * 1024 * 1024)
    if b"BEGIN CERTIFICATE" not in data:
        raise SpeedtestError("Bundle cacert.pem baixado não contém certificados PEM válidos.")
    cached_ca.write_bytes(data)
    return data


def download_ookla_local(force: bool = False) -> Tuple[bytes, bytes]:
    """Baixa o tarball oficial aarch64 da Ookla para cache local, validando SHA-256 do .tgz e do binário."""
    LOCAL_OOKLA_DIR.mkdir(parents=True, exist_ok=True)
    tgz_path = LOCAL_OOKLA_DIR / f"ookla-speedtest-{OOKLA_VERSION}-linux-aarch64.tgz"

    tgz_bytes: Optional[bytes] = None
    if not force and tgz_path.is_file():
        cand = tgz_path.read_bytes()
        if hashlib.sha256(cand).hexdigest().lower() == OOKLA_TGZ_SHA256:
            tgz_bytes = cand

    if tgz_bytes is None:
        req = urllib.request.Request(OOKLA_TGZ_URL, headers={"User-Agent": "nx620v-suite/3.0"})
        try:
            with urllib.request.urlopen(req, timeout=45) as resp:
                tgz_bytes = resp.read(OOKLA_MAX_TGZ_BYTES + 1)
        except OSError as exc:
            raise SpeedtestError(f"Não foi possível baixar o Ookla Speedtest CLI: {exc}") from exc
        if len(tgz_bytes) > OOKLA_MAX_TGZ_BYTES:
            raise SpeedtestError("Arquivo baixado da Ookla excede o tamanho máximo esperado.")
        got_sha = hashlib.sha256(tgz_bytes).hexdigest().lower()
        if got_sha != OOKLA_TGZ_SHA256:
            raise SpeedtestError(
                f"SHA-256 do pacote Ookla não confere (esperado {OOKLA_TGZ_SHA256[:12]}..., obtido {got_sha[:12]}...)."
            )
        tmp = tgz_path.with_suffix(".tgz.tmp")
        tmp.write_bytes(tgz_bytes)
        os.replace(tmp, tgz_path)

    with tarfile.open(fileobj=io.BytesIO(tgz_bytes), mode="r:gz") as tf:
        member = tf.extractfile("speedtest")
        if member is None:
            raise SpeedtestError("Arquivo 'speedtest' não encontrado dentro do tarball da Ookla.")
        bin_bytes = member.read()

    bin_sha = hashlib.sha256(bin_bytes).hexdigest().lower()
    if bin_sha != OOKLA_BIN_SHA256:
        raise SpeedtestError(
            f"SHA-256 do binário speedtest extraído não confere (esperado {OOKLA_BIN_SHA256[:12]}..., obtido {bin_sha[:12]}...)."
        )
    return tgz_bytes, bin_bytes


def _ssh_upload_b64(
    ssh_bridge: PersistentSSHBridge,
    data: bytes,
    remote_dir: str,
    remote_name: str,
) -> str:
    """Envia arquivo binário ao NX620v via stream SSH + `/usr/sbin/openssl base64 -d` e valida `md5sum`."""
    expected_md5 = hashlib.md5(data).hexdigest().lower()
    b64 = base64.encodebytes(data)
    remote_path = f"{remote_dir.rstrip('/')}/{remote_name}"
    host, user, password, port = ssh_bridge.get_credentials()
    askpass = _create_askpass_file(password)
    try:
        env = os.environ.copy()
        env["SSH_ASKPASS"] = askpass
        env["SSH_ASKPASS_REQUIRE"] = "force"
        env["DISPLAY"] = "none"
        header = (
            f"export PATH=/sbin:/usr/sbin:/bin:/usr/bin\n"
            f"mkdir -p '{remote_dir}'\n"
            f"rm -f '{remote_path}'\n"
            f"/usr/sbin/openssl base64 -d > '{remote_path}' << 'EOF_NX_OOKLA_B64'\n"
        ).encode("ascii")
        footer = f"\nEOF_NX_OOKLA_B64\nmd5sum '{remote_path}'\nexit\n".encode("ascii")
        proc = subprocess.run(
            _ssh_cmd(host, user, port),
            input=header + b64 + footer,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=env,
            timeout=90,
        )
        out = proc.stdout.decode("utf-8", errors="replace")
        if expected_md5 not in out.lower():
            err = proc.stderr.decode("utf-8", errors="replace").strip()
            raise SpeedtestError(
                f"Falha ao transferir {remote_path} (MD5 esperado {expected_md5[:10]} não confirmado). {err[:240]}"
            )
        return expected_md5
    finally:
        _remove_askpass_file(askpass)


def detect_wan_interface(run_shell_fn: Callable[[str, float], str]) -> str:
    """Detecta a interface WAN ativa do modem Quectel (ex.: ccmni2 em 4G ou ccmni3 em 5G SA)."""
    raw = run_shell_fn(
        "awk '$2==\"00000000\" {print $1; exit}' /proc/net/route 2>/dev/null || true",
        6.0,
    ).strip()
    iface = raw.splitlines()[0].strip() if raw else ""
    if iface and re.fullmatch(r"[a-zA-Z0-9_.-]{2,24}", iface):
        return iface
    # Fallback: primeira ccmni com IP ativo
    raw2 = run_shell_fn(
        'for c in /sys/class/net/ccmni*; do [ -d "$c" ] || continue; n="${c##*/}"; '
        'if /sbin/ifconfig "$n" 2>/dev/null | grep -qE "inet |inet6 .*Scope:Global"; then echo "$n"; break; fi; done',
        6.0,
    ).strip()
    iface2 = raw2.splitlines()[0].strip() if raw2 else ""
    return iface2 if re.fullmatch(r"[a-zA-Z0-9_.-]{2,24}", iface2) else ""


def get_ookla_status(
    ssh_bridge: PersistentSSHBridge,
    eula_accepted: bool = False,
) -> Dict[str, Any]:
    """Verifica se `/data/nx620v/speedtest` + `cacert.pem` estão prontos no roteador e lê espaço livre em `/data`."""
    local_tgz = LOCAL_OOKLA_DIR / f"ookla-speedtest-{OOKLA_VERSION}-linux-aarch64.tgz"
    local_cached = local_tgz.is_file()
    csv_count = len(_SERVER_CATALOG.cached_csv_servers())

    remote_ok = False
    ca_ok = False
    remote_md5 = ""
    data_free_mb: Optional[float] = None
    wan_iface = ""
    router_reachable = False

    try:
        raw = ssh_bridge.run_shell(
            f"export PATH=/sbin:/usr/sbin:/bin:/usr/bin; "
            f'echo "BIN_MD5=$(md5sum {REMOTE_OOKLA_BIN} 2>/dev/null | awk \'{{print $1}}\')"; '
            f'echo "CA_OK=$([ -s {REMOTE_OOKLA_CA} ] && echo 1 || echo 0)"; '
            f'echo "DATA_FREE_KB=$(df /data 2>/dev/null | awk \'NR==2 {{print $4}}\')"; '
            f"WAN_IF=$(awk '$2==\"00000000\" {{print $1; exit}}' /proc/net/route 2>/dev/null); "
            f'echo "WAN_IF=$WAN_IF"',
            timeout=10.0,
            retry=True,
        )
        router_reachable = True
        for ln in raw.splitlines():
            s = ln.strip()
            if s.startswith("BIN_MD5="):
                remote_md5 = s.split("=", 1)[1].strip().lower()
            elif s.startswith("CA_OK="):
                ca_ok = s.split("=", 1)[1].strip() == "1"
            elif s.startswith("DATA_FREE_KB="):
                kb = s.split("=", 1)[1].strip()
                if kb.isdigit():
                    data_free_mb = round(int(kb) / 1024.0, 1)
            elif s.startswith("WAN_IF="):
                wan_iface = s.split("=", 1)[1].strip()
        remote_ok = (remote_md5 == OOKLA_BIN_MD5) and ca_ok
    except Exception as exc:
        logger.debug("get_ookla_status sem acesso ao roteador: %s", exc)

    return {
        "version": OOKLA_VERSION,
        "installed": remote_ok,
        "binary_ok": remote_md5 == OOKLA_BIN_MD5,
        "ca_ok": ca_ok,
        "remote_path": REMOTE_OOKLA_BIN,
        "ca_path": REMOTE_OOKLA_CA,
        "remote_md5": remote_md5,
        "expected_md5": OOKLA_BIN_MD5,
        "eula_accepted": bool(eula_accepted),
        "local_cached": local_cached,
        "data_free_mb": data_free_mb,
        "wan_iface": wan_iface,
        "router_reachable": router_reachable,
        "csv_catalog_count": csv_count,
    }


def install_ookla_on_router(
    ssh_bridge: PersistentSSHBridge,
    force: bool = False,
) -> Dict[str, Any]:
    """
    Baixa a release oficial aarch64 no PC (SHA-256 verificado), empacota `cacert.pem`
    e instala 1x de forma persistente em `/data/nx620v/` no NX620v.
    """
    tgz_bytes, _ = download_ookla_local(force=force)
    ca_bytes = _get_ca_bundle_bytes()

    ssh_bridge.ensure_connected()
    t0 = time.perf_counter()

    # Checa se já está instalado e íntegro antes de reenviar
    if not force:
        cur = get_ookla_status(ssh_bridge, eula_accepted=True)
        if cur["installed"]:
            cur["elapsed_sec"] = round(time.perf_counter() - t0, 2)
            cur["already_installed"] = True
            return cur

    ssh_bridge.run_shell("killall speedtest 2>/dev/null || true", timeout=6.0)
    _ssh_upload_b64(ssh_bridge, tgz_bytes, REMOTE_OOKLA_DIR, "ookla.tgz")
    _ssh_upload_b64(ssh_bridge, ca_bytes, REMOTE_OOKLA_DIR, "cacert.pem")

    out = ssh_bridge.run_shell(
        f"export PATH=/sbin:/usr/sbin:/bin:/usr/bin; "
        f"cd {REMOTE_OOKLA_DIR} && tar -xzf ookla.tgz speedtest && rm -f ookla.tgz && "
        f"chmod +x {REMOTE_OOKLA_BIN} && md5sum {REMOTE_OOKLA_BIN} {REMOTE_OOKLA_CA}",
        timeout=30.0,
    )
    if OOKLA_BIN_MD5 not in out.lower():
        raise SpeedtestError(f"MD5 do /data/nx620v/speedtest após extração não confere. Saída: {out[:200]}")

    st = get_ookla_status(ssh_bridge, eula_accepted=True)
    st["elapsed_sec"] = round(time.perf_counter() - t0, 2)
    st["already_installed"] = False
    return st


def remove_ookla_from_router(ssh_bridge: PersistentSSHBridge) -> Dict[str, Any]:
    """Remove o binário da Ookla e certificados auxiliares de `/data/nx620v/`."""
    ssh_bridge.run_shell(
        f"killall speedtest 2>/dev/null || true; "
        f"rm -rf {REMOTE_OOKLA_BIN} {REMOTE_OOKLA_CA} {REMOTE_OOKLA_DIR}/.config {REMOTE_OOKLA_DIR}/ookla.tgz",
        timeout=10.0,
    )
    return get_ookla_status(ssh_bridge, eula_accepted=False)


# ==============================================================================
# Catálogo de servidores Ookla (servidores próximos ao vivo + CSV completo)
# ==============================================================================

class OoklaServerCatalog:
    def __init__(self) -> None:
        self._lock = threading.RLock()
        self._nearby: List[Dict[str, Any]] = []
        self._nearby_ts: float = 0.0
        self._csv_servers: List[Dict[str, Any]] = []
        self._csv_loaded: bool = False

    def cached_csv_servers(self) -> List[Dict[str, Any]]:
        with self._lock:
            if not self._csv_loaded and LOCAL_SERVERS_CSV.is_file():
                try:
                    self._load_csv_file(LOCAL_SERVERS_CSV)
                except Exception as exc:
                    logger.debug("Falha ao ler cache CSV de servidores: %s", exc)
            return self._csv_servers

    def _load_csv_file(self, path: Path) -> List[Dict[str, Any]]:
        rows: List[Dict[str, Any]] = []
        with path.open("r", encoding="utf-8", errors="replace", newline="") as f:
            reader = csv.DictReader(f)
            for row in reader:
                sid_s = (row.get("id") or "").strip()
                if not sid_s.isdigit():
                    continue
                sid = int(sid_s)
                sponsor = (row.get("sponsor") or "").strip()
                location = (row.get("name") or "").strip()
                country = (row.get("country") or "").strip()
                cc = (row.get("cc") or "").strip().upper()
                host = (row.get("host") or "").strip()
                search_key = _norm_search(f"{sid} {sponsor} {location} {country} {cc} {host}")
                rows.append({
                    "id": sid,
                    "name": sponsor or location,
                    "location": location,
                    "country": country,
                    "cc": cc,
                    "host": host,
                    "source": "catalog",
                    "_k": search_key,
                })
        self._csv_servers = rows
        self._csv_loaded = True
        return rows

    def sync_csv(self, force: bool = False) -> Dict[str, Any]:
        """Baixa e indexa o catálogo CSV de servidores Ookla (~15 mil servidores)."""
        with self._lock:
            need_dl = force or (not LOCAL_SERVERS_CSV.is_file())
            if not need_dl:
                age = time.time() - LOCAL_SERVERS_CSV.stat().st_mtime
                if age > 7 * 86400:
                    need_dl = True
            if need_dl:
                LOCAL_OOKLA_BASE.mkdir(parents=True, exist_ok=True)
                req = urllib.request.Request(SERVERS_CSV_URL, headers={"User-Agent": "nx620v-suite/3.0"})
                with urllib.request.urlopen(req, timeout=30) as resp:
                    raw = resp.read(12 * 1024 * 1024)
                tmp = LOCAL_SERVERS_CSV.with_suffix(".csv.tmp")
                tmp.write_bytes(raw)
                os.replace(tmp, LOCAL_SERVERS_CSV)
                self._csv_loaded = False
            servers = self._load_csv_file(LOCAL_SERVERS_CSV)
            return {"count": len(servers), "synced": need_dl}

    def list_nearby(
        self,
        ssh_bridge: PersistentSSHBridge,
        refresh: bool = False,
        iface: str = "",
    ) -> List[Dict[str, Any]]:
        """Consulta os servidores mais próximos ao vivo direto pelo `speedtest --servers --format=json` no NX620v."""
        clean_if = (iface or "").strip()
        cache_key = clean_if
        with self._lock:
            if not refresh and self._nearby and getattr(self, "_nearby_key", "") == cache_key and (time.time() - self._nearby_ts) < 120.0:
                return list(self._nearby)

        iface_arg = ""
        if clean_if and re.fullmatch(r"[a-zA-Z0-9_.-]{2,24}", clean_if):
            iface_arg = f" --interface={shlex.quote(clean_if)}"

        raw = ssh_bridge.run_shell(
            f"export PATH=/sbin:/usr/sbin:/bin:/usr/bin; export HOME={REMOTE_OOKLA_DIR}; "
            f"{REMOTE_OOKLA_BIN} --accept-license --accept-gdpr --ca-certificate={REMOTE_OOKLA_CA}"
            f"{iface_arg} --servers --format=json 2>&1",
            timeout=25.0,
            retry=True,
        )
        parsed: List[Dict[str, Any]] = []
        for ln in raw.splitlines():
            s = ln.strip()
            if s.startswith("{") and '"serverList"' in s:
                try:
                    obj = json.loads(s)
                    for srv in obj.get("servers") or []:
                        sid = srv.get("id")
                        if sid is None:
                            continue
                        parsed.append({
                            "id": int(sid),
                            "name": str(srv.get("name") or ""),
                            "location": str(srv.get("location") or ""),
                            "country": str(srv.get("country") or ""),
                            "cc": "BR" if str(srv.get("country") or "").lower() == "brazil" else "",
                            "host": str(srv.get("host") or ""),
                            "source": "nearby",
                        })
                except ValueError:
                    pass
        with self._lock:
            if parsed:
                self._nearby = parsed
                self._nearby_key = cache_key
                self._nearby_ts = time.time()
            return list(self._nearby) if getattr(self, "_nearby_key", "") == cache_key else parsed

    def search(
        self,
        ssh_bridge: PersistentSSHBridge,
        query: str = "",
        refresh_nearby: bool = False,
        limit: int = 40,
        allow_csv_sync: bool = True,
    ) -> Dict[str, Any]:
        nearby: List[Dict[str, Any]] = []
        nearby_err = ""
        try:
            nearby = self.list_nearby(ssh_bridge, refresh=refresh_nearby)
        except Exception as exc:
            nearby_err = str(exc)

        q = _norm_search(query)
        safe_limit = max(5, min(100, int(limit or 40)))

        if not q:
            return {
                "servers": nearby[:safe_limit],
                "nearby_count": len(nearby),
                "catalog_count": len(self.cached_csv_servers()),
                "nearby_error": nearby_err,
            }

        # Garante que o catálogo CSV esteja disponível ao pesquisar
        csv_rows = self.cached_csv_servers()
        if not csv_rows and allow_csv_sync:
            try:
                self.sync_csv(force=False)
                csv_rows = self.cached_csv_servers()
            except Exception as exc:
                logger.warning("Falha ao sincronizar catálogo CSV de servidores Ookla: %s", exc)

        tokens = [tok for tok in q.split() if tok]
        results: List[Dict[str, Any]] = []
        seen_ids = set()

        # 1. Servidores próximos ao vivo que casam com a busca vêm primeiro
        for srv in nearby:
            hay = _norm_search(f"{srv['id']} {srv['name']} {srv['location']} {srv['country']} {srv['host']}")
            if all(tok in hay for tok in tokens):
                results.append(srv)
                seen_ids.add(srv["id"])

        # 2. Catálogo CSV completo: prioriza ID exato, depois Brasil (BR), depois resto do mundo
        exact_matches: List[Dict[str, Any]] = []
        br_matches: List[Dict[str, Any]] = []
        other_matches: List[Dict[str, Any]] = []
        q_is_id = q.isdigit()
        q_id = int(q) if q_is_id else -1

        for row in csv_rows:
            sid = row["id"]
            if sid in seen_ids:
                continue
            if q_is_id and sid == q_id:
                exact_matches.append({k: v for k, v in row.items() if k != "_k"})
                seen_ids.add(sid)
                continue
            hay = row["_k"]
            if all(tok in hay for tok in tokens):
                clean = {k: v for k, v in row.items() if k != "_k"}
                if row["cc"] == "BR":
                    br_matches.append(clean)
                else:
                    other_matches.append(clean)
                if len(exact_matches) + len(br_matches) >= safe_limit * 2 and len(other_matches) >= safe_limit:
                    break

        combined = (results + exact_matches + br_matches + other_matches)[:safe_limit]
        return {
            "servers": combined,
            "nearby_count": len(nearby),
            "catalog_count": len(csv_rows),
            "nearby_error": nearby_err,
        }


_SERVER_CATALOG = OoklaServerCatalog()


def sync_servers_csv(force: bool = False) -> Dict[str, Any]:
    return _SERVER_CATALOG.sync_csv(force=force)


def search_ookla_servers(
    ssh_bridge: PersistentSSHBridge,
    query: str = "",
    refresh_nearby: bool = False,
    limit: int = 40,
) -> Dict[str, Any]:
    return _SERVER_CATALOG.search(ssh_bridge, query=query, refresh_nearby=refresh_nearby, limit=limit)


def list_nearby_ookla_servers(
    ssh_bridge: PersistentSSHBridge,
    refresh: bool = False,
    iface: str = "",
) -> List[Dict[str, Any]]:
    return _SERVER_CATALOG.list_nearby(ssh_bridge, refresh=refresh, iface=iface)


# ==============================================================================
# Extração de snapshot RF/Wi-Fi para correlação e histórico
# ==============================================================================

def _build_wan_rf_snapshot(tel: Optional[Dict[str, Any]], cpu_busy_pct: Optional[float]) -> Tuple[Dict[str, Any], str]:
    tel = tel or {}
    serving = tel.get("serving") or {}
    ca = tel.get("ca") or {}
    therms = tel.get("thermals") or {}
    fan = tel.get("fan") or {}

    is_endc = bool(ca.get("is_endc"))
    carriers = ca.get("carriers") or []
    nr_pcc = next((c for c in carriers if c.get("tech") == "NR" and c.get("is_pcc")), None)
    lte_pcc = next((c for c in carriers if c.get("tech") == "LTE" and c.get("is_pcc")), None)
    rf_ref = nr_pcc if (is_endc and nr_pcc is not None) else (nr_pcc or lte_pcc or {})

    rat = tel.get("tech_badge") or serving.get("rat_name") or tel.get("rat_active_name") or ""
    combo = ca.get("combo") or serving.get("ca_combo") or serving.get("band") or ""
    total_bw = ca.get("total_dl_bw_mhz") if ca.get("total_dl_bw_mhz") is not None else (
        serving.get("total_dl_bw_mhz") if serving.get("total_dl_bw_mhz") is not None else serving.get("dl_bw_mhz")
    )
    rf_band = ca.get("rf_band") or rf_ref.get("band") or serving.get("band") or ""
    rsrp = rf_ref.get("rsrp") if rf_ref.get("rsrp") is not None else serving.get("rsrp")
    rsrq = rf_ref.get("rsrq") if rf_ref.get("rsrq") is not None else serving.get("rsrq")
    sinr = rf_ref.get("sinr") if rf_ref.get("sinr") is not None else serving.get("sinr")
    pci = rf_ref.get("pci") if rf_ref.get("pci") is not None else serving.get("pci")
    arfcn = rf_ref.get("arfcn") if rf_ref.get("arfcn") is not None else serving.get("arfcn")
    operator = serving.get("operator") or ""
    cqi_val = ca.get("cqi") if ca.get("cqi") is not None else serving.get("cqi")
    ri_val = ca.get("ri") if ca.get("ri") is not None else serving.get("ri")

    pa_temps = [v for k, v in therms.items() if k in ("nrpa_ntc", "ltepa_ntc", "md_5g", "md_4g") and v is not None]
    pa_temp = max(pa_temps) if pa_temps else None
    soc_temp = therms.get("soc_max")
    peak_temp = fan.get("peak_temp") if fan.get("peak_temp") is not None else (
        max([v for v in therms.values() if isinstance(v, (int, float))], default=None)
    )

    snap = {
        "rat": rat,
        "is_endc": is_endc,
        "operator": operator,
        "band": serving.get("band") or "",
        "rf_band": rf_band,
        "anchor_band": ca.get("anchor_band") or (lte_pcc.get("band") if is_endc and lte_pcc else None),
        "ca_combo": combo,
        "total_dl_bw_mhz": total_bw,
        "pci": pci,
        "arfcn": arfcn,
        "rsrp": rsrp,
        "rsrq": rsrq,
        "sinr": sinr,
        "cqi": cqi_val,
        "ri": ri_val,
        "soc_temp": soc_temp,
        "pa_temp": pa_temp,
        "peak_temp": peak_temp,
        "fan_rpm": fan.get("rpm"),
        "cpu_busy_pct": cpu_busy_pct,
    }
    parts: List[str] = []
    if rat:
        parts.append(str(rat))
    if combo:
        parts.append(f"{combo}" + (f" ({total_bw}MHz)" if total_bw else ""))
    if pci is not None:
        parts.append(f"PCI {pci}")
    if rsrp is not None:
        parts.append(f"RSRP {rsrp}")
    if sinr is not None:
        parts.append(f"SINR {sinr}")
    return snap, " · ".join(parts)


def _build_lan_rf_summary(lan_res: Dict[str, Any]) -> str:
    parts = [lan_res.get("iface") or "rai0"]
    clients = lan_res.get("sta_clients") or []
    if clients:
        c = clients[0]
        if c.get("tx_bw"):
            parts.append(f"{c['tx_bw']}")
        if c.get("tx_mcs"):
            parts.append(f"MCS {c['tx_mcs']}/{c.get('rx_mcs', '')}")
        if c.get("tx_phy_mbps"):
            parts.append(f"PHY {c['tx_phy_mbps']} Mbps")
    dl = lan_res.get("download") or {}
    if dl.get("delta_tx_per_pct") is not None:
        parts.append(f"PER {dl['delta_tx_per_pct']}%")
    return " · ".join(parts)


# ==============================================================================
# Execução direta do Ookla Speedtest CLI no NX620v (streaming JSONL)
# ==============================================================================

def run_wan_speedtest(
    ssh_bridge: PersistentSSHBridge,
    server_id: Optional[int] = None,
    iface: str = "",
    fan_svc: Any = None,
    use_boost: bool = True,
    on_event: Optional[Callable[[Dict[str, Any]], None]] = None,
    cancel_event: Optional[threading.Event] = None,
    proc_holder: Optional[List[Optional[subprocess.Popen]]] = None,
    get_telemetry_fn: Optional[Callable[[], Dict[str, Any]]] = None,
) -> Dict[str, Any]:
    """
    Executa `/data/nx620v/speedtest` direto na interface WAN do modem Quectel (`ccmni*`),
    com streaming JSONL em tempo real, boost de CPU 2 GHz + Fan TURBO e snapshot RF correlacionado.
    """
    def emit(ev: Dict[str, Any]) -> None:
        if on_event is not None:
            try:
                on_event(ev)
            except Exception:
                pass

    def _run_shell(cmd: str, timeout: float = 10.0) -> str:
        return ssh_bridge.run_shell(cmd, timeout=timeout, retry=True)

    with _SPEEDTEST_LOCK:
        ssh_bridge.ensure_connected()
        # Confere presença do binário e CA antes de iniciar
        st = get_ookla_status(ssh_bridge, eula_accepted=True)
        if not st["installed"]:
            raise SpeedtestError(
                "Ookla Speedtest CLI ainda não está instalado em /data/nx620v/. Clique em Instalar primeiro."
            )

        target_iface = (iface or "").strip() or st.get("wan_iface") or detect_wan_interface(_run_shell)
        if target_iface and not re.fullmatch(r"[a-zA-Z0-9_.-]{2,24}", target_iface):
            raise ValueError(f"Interface WAN inválida: '{target_iface}'")

        boost_cm = performance_boost_guard(_run_shell, fan_svc=fan_svc) if use_boost else _noop_boost()
        with boost_cm as boost_meta:
            emit({
                "type": "phase",
                "phase": "preparing",
                "iface": target_iface,
                "server_id": server_id,
                "boost": boost_meta,
            })

            cpu_pre = _parse_cpu_line(
                _run_shell('_c=""; read -r _c < /proc/stat 2>/dev/null; echo "$_c"', 6.0)
            )
            dl_curve: List[Dict[str, Any]] = []
            ul_curve: List[Dict[str, Any]] = []
            rf_timeline: List[Dict[str, Any]] = []
            phase_box = ["preparing"]
            sampler_stop = threading.Event()
            wan_t0 = time.perf_counter()
            final_obj: Optional[Dict[str, Any]] = None
            start_obj: Optional[Dict[str, Any]] = None
            err_lines: List[str] = []

            def _rf_sampler_loop() -> None:
                while not sampler_stop.is_set():
                    if cancel_event is not None and cancel_event.is_set():
                        break
                    try:
                        if parse_edmfapp_ca is not None:
                            at_part = (
                                'echo "__CA__"; /usr/sbin/mobile_cli send_at_cmd "AT+EDMFAPP=6,4"; '
                                'echo "__MS__"; /usr/sbin/mobile_cli send_at_cmd "AT+EDMFAPP=6,10"; '
                            )
                        else:
                            at_part = ""
                        cleanup_part = f"; {MP_CLNT_CLEANUP_SH}" if (at_part and MP_CLNT_CLEANUP_SH) else ""
                        raw_s = _run_shell(
                            at_part
                            + 'echo "__TH__"; for _z in /sys/class/thermal/thermal_zone*; do '
                            '[ -d "$_z" ] || continue; _t=""; _v=""; '
                            'read -r _t < "$_z/type" 2>/dev/null; read -r _v < "$_z/temp" 2>/dev/null; '
                            'echo "${_z##*/}:$_t:$_v"; done'
                            + cleanup_part,
                            8.0,
                        )
                        m_ca = re.search(r"__CA__\s*\n(.*?)(?=\n__MS__|\Z)", raw_s, re.S)
                        m_ms = re.search(r"__MS__\s*\n(.*?)(?=\n__TH__|\Z)", raw_s, re.S)
                        m_th = re.search(r"__TH__\s*\n(.*)", raw_s, re.S)
                        ca_p = parse_edmfapp_ca(m_ca.group(1) if m_ca else "", m_ms.group(1) if m_ms else "") if parse_edmfapp_ca else {}
                        th_p = _parse_thermal_lines(m_th.group(1) if m_th else "")
                        carriers_p = ca_p.get("carriers") or []
                        nr_pcc_p = next((c for c in carriers_p if c.get("tech") == "NR" and c.get("is_pcc")), None)
                        pcc = nr_pcc_p if (ca_p.get("is_endc") and nr_pcc_p is not None) else next(
                            (c for c in carriers_p if c.get("is_pcc")),
                            carriers_p[0] if carriers_p else {},
                        )
                        sample = {
                            "t_s": round(time.perf_counter() - wan_t0, 1),
                            "phase": phase_box[0],
                            "rf_band": ca_p.get("rf_band") or pcc.get("band"),
                            "ri": ca_p.get("ri"),
                            "ul_ri": ca_p.get("ul_ri"),
                            "dl_mod": ca_p.get("dl_mod"),
                            "dl_mod_name": ca_p.get("dl_mod_name"),
                            "ul_mod": ca_p.get("ul_mod"),
                            "ul_mod_name": ca_p.get("ul_mod_name"),
                            "dl_mcs": ca_p.get("dl_mcs"),
                            "ul_mcs": ca_p.get("ul_mcs"),
                            "dl_prb": ca_p.get("dl_prb"),
                            "cqi": ca_p.get("cqi"),
                            "rsrp": pcc.get("rsrp"),
                            "rsrq": pcc.get("rsrq"),
                            "sinr": pcc.get("sinr"),
                            "tx_pwr": ca_p.get("tx_pwr"),
                            "soc_temp": th_p.get("soc_temp"),
                            "pa_temp": th_p.get("pa_temp"),
                            "peak_temp": th_p.get("peak_temp"),
                        }
                        rf_timeline.append(sample)
                        agg = _summarize_rf_timeline(rf_timeline)
                        emit({
                            "type": "rf_sample",
                            "sample": sample,
                            "rank_distribution": agg["rank_distribution"],
                            "dl_mod_distribution": agg["dl_mod_distribution"],
                            "ul_mod_distribution": agg["ul_mod_distribution"],
                        })
                    except Exception:
                        pass
                    sampler_stop.wait(1.0)

            sampler_thread = threading.Thread(target=_rf_sampler_loop, daemon=True, name="wan-rf-sampler")
            sampler_thread.start()

            cmd_parts = [
                REMOTE_OOKLA_BIN,
                "--accept-license",
                "--accept-gdpr",
                f"--ca-certificate={REMOTE_OOKLA_CA}",
                "--format=jsonl",
                "--progress=yes",
                "--progress-update-interval=250",
            ]
            if target_iface:
                cmd_parts.append(f"--interface={shlex.quote(target_iface)}")
            if server_id is not None and int(server_id) > 0:
                cmd_parts.append(f"--server-id={int(server_id)}")

            remote_cmd = (
                f"export PATH=/sbin:/usr/sbin:/bin:/usr/bin\n"
                f"export HOME={REMOTE_OOKLA_DIR}\n"
                f"exec {' '.join(cmd_parts)} 2>&1\n"
            )

            host, user, password, port = ssh_bridge.get_credentials()
            askpass = _create_askpass_file(password)
            proc: Optional[subprocess.Popen] = None
            try:
                env = os.environ.copy()
                env["SSH_ASKPASS"] = askpass
                env["SSH_ASKPASS_REQUIRE"] = "force"
                env["DISPLAY"] = "none"
                proc = subprocess.Popen(
                    _ssh_cmd(host, user, port),
                    stdin=subprocess.PIPE,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.STDOUT,
                    env=env,
                    bufsize=0,
                )
                if proc_holder is not None:
                    proc_holder[0] = proc
                assert proc.stdin is not None and proc.stdout is not None
                proc.stdin.write(remote_cmd.encode("utf-8"))
                proc.stdin.flush()

                for raw_b in proc.stdout:
                    if cancel_event is not None and cancel_event.is_set():
                        break
                    line = raw_b.decode("utf-8", errors="replace").strip()
                    if not line:
                        continue
                    if not line.startswith("{"):
                        if "[error]" in line.lower() or "error" in line.lower():
                            err_lines.append(line)
                        continue
                    try:
                        obj = json.loads(line)
                    except ValueError:
                        continue
                    ev_type = obj.get("type")
                    if ev_type == "testStart":
                        start_obj = obj
                        srv = obj.get("server") or {}
                        iface_info = obj.get("interface") or {}
                        emit({
                            "type": "start",
                            "isp": obj.get("isp") or "",
                            "interface": iface_info.get("name") or target_iface,
                            "internal_ip": iface_info.get("internalIp") or "",
                            "external_ip": iface_info.get("externalIp") or "",
                            "server": {
                                "id": srv.get("id"),
                                "name": srv.get("name") or "",
                                "location": srv.get("location") or "",
                                "country": srv.get("country") or "",
                                "host": srv.get("host") or "",
                                "ip": srv.get("ip") or "",
                            },
                        })
                    elif ev_type == "ping":
                        phase_box[0] = "ping"
                        p = obj.get("ping") or {}
                        emit({
                            "type": "ping",
                            "latency_ms": round(float(p.get("latency") or 0.0), 2),
                            "jitter_ms": round(float(p.get("jitter") or 0.0), 2),
                            "progress": round(float(p.get("progress") or 0.0), 3),
                        })
                    elif ev_type == "download":
                        phase_box[0] = "download"
                        d = obj.get("download") or {}
                        bw = float(d.get("bandwidth") or 0.0)
                        mbps = round(bw * 8.0 / 1_000_000.0, 2)
                        lat = d.get("latency") or {}
                        pt = {
                            "mbps": mbps,
                            "bytes": int(d.get("bytes") or 0),
                            "elapsed_ms": int(d.get("elapsed") or 0),
                            "latency_iqm": round(float(lat.get("iqm") or 0.0), 2) if lat.get("iqm") is not None else None,
                            "progress": round(float(d.get("progress") or 0.0), 3),
                        }
                        dl_curve.append(pt)
                        emit({"type": "download", **pt})
                    elif ev_type == "upload":
                        phase_box[0] = "upload"
                        u = obj.get("upload") or {}
                        bw = float(u.get("bandwidth") or 0.0)
                        mbps = round(bw * 8.0 / 1_000_000.0, 2)
                        lat = u.get("latency") or {}
                        pt = {
                            "mbps": mbps,
                            "bytes": int(u.get("bytes") or 0),
                            "elapsed_ms": int(u.get("elapsed") or 0),
                            "latency_iqm": round(float(lat.get("iqm") or 0.0), 2) if lat.get("iqm") is not None else None,
                            "progress": round(float(u.get("progress") or 0.0), 3),
                        }
                        ul_curve.append(pt)
                        emit({"type": "upload", **pt})
                    elif ev_type == "result":
                        final_obj = obj
                    elif ev_type == "log":
                        if str(obj.get("level") or "").lower() == "error":
                            err_lines.append(str(obj.get("message") or ""))

                try:
                    proc.wait(timeout=5.0)
                except subprocess.TimeoutExpired:
                    proc.kill()
            finally:
                sampler_stop.set()
                sampler_thread.join(timeout=3.0)
                if MP_CLNT_CLEANUP_SH:
                    try:
                        _run_shell(MP_CLNT_CLEANUP_SH, 6.0)
                    except Exception:
                        pass
                if proc_holder is not None:
                    proc_holder[0] = None
                if proc is not None:
                    try:
                        if proc.poll() is None:
                            proc.kill()
                            proc.wait(timeout=2.0)
                    except Exception:
                        pass
                    for stream in (proc.stdin, proc.stdout, proc.stderr):
                        if stream:
                            try:
                                stream.close()
                            except Exception:
                                pass
                _remove_askpass_file(askpass)
                if cancel_event is not None and cancel_event.is_set():
                    try:
                        _run_shell("killall speedtest 2>/dev/null || true", 6.0)
                    except Exception:
                        pass

            if cancel_event is not None and cancel_event.is_set():
                raise SpeedtestError("Teste WAN cancelado pelo usuário.")

            if final_obj is None:
                detail = " | ".join(err_lines[-3:]) if err_lines else "Nenhum resultado final retornado pelo speedtest CLI."
                raise SpeedtestError(f"Speedtest WAN falhou: {detail}")

            cpu_post = _parse_cpu_line(
                _run_shell('_c=""; read -r _c < /proc/stat 2>/dev/null; echo "$_c"', 6.0)
            )
            cpu_busy_pct = _calc_cpu_pct(cpu_pre, cpu_post)
            tel_now = get_telemetry_fn() if get_telemetry_fn is not None else {}
            rf_snap, rf_summary = _build_wan_rf_snapshot(tel_now, cpu_busy_pct)
            rf_agg = _summarize_rf_timeline(rf_timeline)
            if rf_agg["rank_distribution"]["avg_rank"] is not None:
                rf_summary = (rf_summary + f" · RI {rf_agg['rank_distribution']['avg_rank']}").strip(" ·")
            if rf_timeline:
                last_mod = next((s.get("dl_mod_name") for s in reversed(rf_timeline) if s.get("dl_mod_name")), None)
                if last_mod:
                    rf_snap["dl_mod_name"] = last_mod
                for key in ("rsrp", "sinr", "cqi"):
                    if rf_snap.get(key) is None:
                        val = next((s.get(key) for s in reversed(rf_timeline) if s.get(key) is not None), None)
                        if val is not None:
                            rf_snap[key] = val
                rf_snap["avg_rank"] = rf_agg["rank_distribution"]["avg_rank"]
                rf_snap["max_rank"] = rf_agg["rank_distribution"]["max_rank"]

            ping_d = final_obj.get("ping") or {}
            dl_d = final_obj.get("download") or {}
            ul_d = final_obj.get("upload") or {}
            dl_lat = dl_d.get("latency") or {}
            ul_lat = ul_d.get("latency") or {}
            srv_d = final_obj.get("server") or (start_obj.get("server") if start_obj else {}) or {}
            if_d = final_obj.get("interface") or (start_obj.get("interface") if start_obj else {}) or {}
            res_d = final_obj.get("result") or {}

            dl_mbps = round(float(dl_d.get("bandwidth") or 0.0) * 8.0 / 1_000_000.0, 2)
            ul_mbps = round(float(ul_d.get("bandwidth") or 0.0) * 8.0 / 1_000_000.0, 2)
            ping_ms = round(float(ping_d.get("latency") or 0.0), 2)
            jitter_ms = round(float(ping_d.get("jitter") or 0.0), 2)
            pkt_loss = final_obj.get("packetLoss")
            pkt_loss_val = round(float(pkt_loss), 2) if isinstance(pkt_loss, (int, float)) else None

            return {
                "timestamp": final_obj.get("timestamp") or "",
                "isp": final_obj.get("isp") or "",
                "iface": if_d.get("name") or target_iface,
                "internal_ip": if_d.get("internalIp") or "",
                "external_ip": if_d.get("externalIp") or "",
                "server": {
                    "id": srv_d.get("id"),
                    "name": srv_d.get("name") or "",
                    "location": srv_d.get("location") or "",
                    "country": srv_d.get("country") or "",
                    "host": srv_d.get("host") or "",
                    "ip": srv_d.get("ip") or "",
                },
                "ping": {
                    "latency_ms": ping_ms,
                    "jitter_ms": jitter_ms,
                    "low_ms": round(float(ping_d.get("low") or 0.0), 2),
                    "high_ms": round(float(ping_d.get("high") or 0.0), 2),
                },
                "download": {
                    "mbps": dl_mbps,
                    "bandwidth_bps": int(dl_d.get("bandwidth") or 0),
                    "bytes": int(dl_d.get("bytes") or 0),
                    "elapsed_ms": int(dl_d.get("elapsed") or 0),
                    "latency_iqm": round(float(dl_lat.get("iqm") or 0.0), 2) if dl_lat.get("iqm") is not None else None,
                    "latency_low": round(float(dl_lat.get("low") or 0.0), 2) if dl_lat.get("low") is not None else None,
                    "latency_high": round(float(dl_lat.get("high") or 0.0), 2) if dl_lat.get("high") is not None else None,
                    "latency_jitter": round(float(dl_lat.get("jitter") or 0.0), 2) if dl_lat.get("jitter") is not None else None,
                    "curve": dl_curve,
                },
                "upload": {
                    "mbps": ul_mbps,
                    "bandwidth_bps": int(ul_d.get("bandwidth") or 0),
                    "bytes": int(ul_d.get("bytes") or 0),
                    "elapsed_ms": int(ul_d.get("elapsed") or 0),
                    "latency_iqm": round(float(ul_lat.get("iqm") or 0.0), 2) if ul_lat.get("iqm") is not None else None,
                    "latency_low": round(float(ul_lat.get("low") or 0.0), 2) if ul_lat.get("low") is not None else None,
                    "latency_high": round(float(ul_lat.get("high") or 0.0), 2) if ul_lat.get("high") is not None else None,
                    "latency_jitter": round(float(ul_lat.get("jitter") or 0.0), 2) if ul_lat.get("jitter") is not None else None,
                    "curve": ul_curve,
                },
                "packet_loss": pkt_loss_val,
                "result_id": res_d.get("id") or "",
                "result_url": res_d.get("url") or "",
                "boost": boost_meta,
                "rf_snapshot": rf_snap,
                "rf_summary": rf_summary,
                "rf_timeline": rf_timeline,
                "rank_distribution": rf_agg["rank_distribution"],
                "dl_mod_distribution": rf_agg["dl_mod_distribution"],
                "ul_mod_distribution": rf_agg["ul_mod_distribution"],
                "thermal_profile": rf_agg["thermal_profile"],
            }


# ==============================================================================
# Gerenciador unificado de execuções ao vivo (WAN + LAN) com SSE e cancelamento
# ==============================================================================

class SpeedtestRunManager:
    def __init__(
        self,
        ssh_bridge: PersistentSSHBridge,
        fan_svc: Any,
        db: Any,
        get_telemetry_fn: Callable[[], Dict[str, Any]],
    ) -> None:
        self.ssh = ssh_bridge
        self.fan_svc = fan_svc
        self.db = db
        self.get_telemetry_fn = get_telemetry_fn

        self._lock = threading.RLock()
        self._active: Optional[Dict[str, Any]] = None
        self._cancel_event: Optional[threading.Event] = None
        self._proc_holder: List[Optional[subprocess.Popen]] = [None]
        self._subscribers: List["queue.Queue[Dict[str, Any]]"] = []

    def is_running(self) -> bool:
        with self._lock:
            return self._active is not None and self._active.get("status") == "running"

    def get_active_state(self) -> Optional[Dict[str, Any]]:
        with self._lock:
            if self._active is None:
                return None
            return {
                "run_id": self._active["run_id"],
                "kind": self._active["kind"],
                "status": self._active["status"],
                "phase": self._active["phase"],
                "started_at": self._active["started_at"],
                "note": self._active.get("note", ""),
                "meta": dict(self._active.get("meta") or {}),
                "ping": self._active.get("ping"),
                "dl_curve": list(self._active.get("dl_curve") or []),
                "ul_curve": list(self._active.get("ul_curve") or []),
                "rf_timeline": list(self._active.get("rf_timeline") or []),
                "rank_distribution": self._active.get("rank_distribution"),
                "dl_mod_distribution": self._active.get("dl_mod_distribution"),
                "ul_mod_distribution": self._active.get("ul_mod_distribution"),
                "saved_run": self._active.get("saved_run"),
                "error": self._active.get("error") or "",
            }

    def subscribe(self) -> "queue.Queue[Dict[str, Any]]":
        q: "queue.Queue[Dict[str, Any]]" = queue.Queue(maxsize=256)
        with self._lock:
            self._subscribers.append(q)
            snap = self.get_active_state()
        if snap is not None:
            try:
                q.put_nowait({"type": "snapshot", "state": snap})
            except queue.Full:
                pass
        return q

    def unsubscribe(self, q: "queue.Queue[Dict[str, Any]]") -> None:
        with self._lock:
            if q in self._subscribers:
                self._subscribers.remove(q)

    def _publish(self, event: Dict[str, Any]) -> None:
        with self._lock:
            if self._active is not None:
                ev_type = event.get("type")
                if ev_type == "phase" and event.get("phase"):
                    self._active["phase"] = event["phase"]
                    if event.get("iface"):
                        self._active.setdefault("meta", {})["iface"] = event["iface"]
                elif ev_type == "start":
                    self._active["phase"] = "ping"
                    self._active.setdefault("meta", {}).update({
                        "isp": event.get("isp", ""),
                        "iface": event.get("interface", ""),
                        "server": event.get("server") or {},
                    })
                elif ev_type == "ping":
                    self._active["phase"] = "ping"
                    self._active["ping"] = {
                        "latency_ms": event.get("latency_ms"),
                        "jitter_ms": event.get("jitter_ms"),
                        "progress": event.get("progress"),
                    }
                elif ev_type == "download":
                    self._active["phase"] = "download"
                    self._active["dl_curve"].append({
                        "mbps": event.get("mbps"),
                        "instant_mbps": event.get("instant_mbps"),
                        "elapsed_ms": event.get("elapsed_ms"),
                        "progress": event.get("progress"),
                        "latency_iqm": event.get("latency_iqm"),
                    })
                elif ev_type == "upload":
                    self._active["phase"] = "upload"
                    self._active["ul_curve"].append({
                        "mbps": event.get("mbps"),
                        "instant_mbps": event.get("instant_mbps"),
                        "elapsed_ms": event.get("elapsed_ms"),
                        "progress": event.get("progress"),
                        "latency_iqm": event.get("latency_iqm"),
                    })
                elif ev_type == "rf_sample":
                    if event.get("sample"):
                        self._active.setdefault("rf_timeline", []).append(event["sample"])
                    if event.get("rank_distribution") is not None:
                        self._active["rank_distribution"] = event["rank_distribution"]
                    if event.get("dl_mod_distribution") is not None:
                        self._active["dl_mod_distribution"] = event["dl_mod_distribution"]
                    if event.get("ul_mod_distribution") is not None:
                        self._active["ul_mod_distribution"] = event["ul_mod_distribution"]
            subs = list(self._subscribers)
        for q in subs:
            try:
                q.put_nowait(event)
            except queue.Full:
                try:
                    q.get_nowait()
                    q.put_nowait(event)
                except Exception:
                    pass

    def start_wan(
        self,
        server_id: Optional[int] = None,
        iface: str = "",
        note: str = "",
    ) -> Dict[str, Any]:
        eula_ok = self.db.get_settings().get("ookla_eula_accepted") == "1"
        if not eula_ok:
            raise SpeedtestError("Aceite a licença (EULA/GDPR) da Ookla antes de iniciar o teste WAN.")
        clean_if = (iface or "").strip()
        if clean_if and not re.fullmatch(r"[a-zA-Z0-9_.-]{2,24}", clean_if):
            raise SpeedtestError(f"Interface inválida: {clean_if}")
        if server_id is not None and int(server_id) <= 0:
            raise SpeedtestError("server_id inválido.")

        with self._lock:
            if self.is_running():
                raise SpeedtestError("Já existe um Speedtest em execução. Aguarde concluir ou cancele primeiro.")
            run_id = uuid.uuid4().hex[:10]
            cancel_ev = threading.Event()
            self._cancel_event = cancel_ev
            self._proc_holder = [None]
            self._active = {
                "run_id": run_id,
                "kind": "wan",
                "status": "running",
                "phase": "preparing",
                "started_at": time.time(),
                "note": (note or "").strip()[:300],
                "meta": {"server_id": server_id, "iface": iface},
                "ping": None,
                "dl_curve": [],
                "ul_curve": [],
                "rf_timeline": [],
                "rank_distribution": None,
                "dl_mod_distribution": None,
                "ul_mod_distribution": None,
                "saved_run": None,
                "error": "",
            }

        def _worker() -> None:
            try:
                self._publish({"type": "run_started", "run_id": run_id, "kind": "wan"})
                res = run_wan_speedtest(
                    ssh_bridge=self.ssh,
                    server_id=server_id,
                    iface=iface,
                    fan_svc=self.fan_svc,
                    use_boost=True,
                    on_event=lambda ev: self._publish({"run_id": run_id, "kind": "wan", **ev}),
                    cancel_event=cancel_ev,
                    proc_holder=self._proc_holder,
                    get_telemetry_fn=self.get_telemetry_fn,
                )
                srv = res.get("server") or {}
                saved = self.db.add_speedtest_run({
                    "ts": time.time(),
                    "kind": "wan",
                    "dl_mbps": (res.get("download") or {}).get("mbps"),
                    "ul_mbps": (res.get("upload") or {}).get("mbps"),
                    "ping_ms": (res.get("ping") or {}).get("latency_ms"),
                    "jitter_ms": (res.get("ping") or {}).get("jitter_ms"),
                    "packet_loss": res.get("packet_loss"),
                    "dl_latency_ms": (res.get("download") or {}).get("latency_iqm"),
                    "ul_latency_ms": (res.get("upload") or {}).get("latency_iqm"),
                    "iface": res.get("iface") or "",
                    "server_id": srv.get("id"),
                    "server_name": srv.get("name") or "",
                    "server_location": f"{srv.get('location', '')}, {srv.get('country', '')}".strip(", "),
                    "isp": res.get("isp") or "",
                    "result_url": res.get("result_url") or "",
                    "note": (note or "").strip()[:300],
                    "rf_summary": res.get("rf_summary") or "",
                    "result": res,
                })
                with self._lock:
                    if self._active and self._active["run_id"] == run_id:
                        self._active["status"] = "done"
                        self._active["phase"] = "done"
                        self._active["saved_run"] = saved
                self._publish({"type": "done", "run_id": run_id, "kind": "wan", "saved_run": saved})
            except Exception as exc:
                cancelled = cancel_ev.is_set()
                status_s = "cancelled" if cancelled else "error"
                msg = str(exc)
                with self._lock:
                    if self._active and self._active["run_id"] == run_id:
                        self._active["status"] = status_s
                        self._active["phase"] = status_s
                        self._active["error"] = msg
                self._publish({"type": status_s, "run_id": run_id, "kind": "wan", "error": msg})

        threading.Thread(target=_worker, daemon=True, name=f"speedtest-wan-{run_id}").start()
        return self.get_active_state() or {}

    def start_lan(
        self,
        duration_secs: int = 5,
        streams: int = 4,
        mode: str = "both",
        iface: str = "rai0",
        note: str = "",
    ) -> Dict[str, Any]:
        if mode not in ("both", "dl", "ul"):
            raise SpeedtestError(f"Modo LAN inválido: {mode}")
        if int(duration_secs) < 1 or int(duration_secs) > 60:
            raise SpeedtestError("Duração LAN inválida (use 1–60 s).")
        if int(streams) < 1 or int(streams) > 16:
            raise SpeedtestError("Fluxos TCP inválidos (use 1–16).")
        with self._lock:
            if self.is_running():
                raise SpeedtestError("Já existe um Speedtest em execução. Aguarde concluir ou cancele primeiro.")
            run_id = uuid.uuid4().hex[:10]
            cancel_ev = threading.Event()
            self._cancel_event = cancel_ev
            self._proc_holder = [None]
            self._active = {
                "run_id": run_id,
                "kind": "lan",
                "status": "running",
                "phase": "preparing",
                "started_at": time.time(),
                "note": (note or "").strip()[:300],
                "meta": {"iface": iface, "mode": mode, "duration_secs": duration_secs, "streams": streams},
                "ping": None,
                "dl_curve": [],
                "ul_curve": [],
                "rf_timeline": [],
                "rank_distribution": None,
                "dl_mod_distribution": None,
                "ul_mod_distribution": None,
                "saved_run": None,
                "error": "",
            }

        def _worker() -> None:
            try:
                self._publish({"type": "run_started", "run_id": run_id, "kind": "lan"})
                res = run_lan_speedtest(
                    host=self.ssh.host,
                    run_shell_fn=lambda cmd, timeout=10.0: self.ssh.run_shell(cmd, timeout=timeout, retry=True),
                    duration_secs=duration_secs,
                    streams=streams,
                    mode=mode,
                    iface=iface,
                    fan_svc=self.fan_svc,
                    use_boost=True,
                    on_event=lambda ev: self._publish({"run_id": run_id, "kind": "lan", **ev}),
                    cancel_event=cancel_ev,
                )
                ping = res.get("ping") or {}
                dl = res.get("download") or {}
                ul = res.get("upload") or {}
                saved = self.db.add_speedtest_run({
                    "ts": time.time(),
                    "kind": "lan",
                    "dl_mbps": dl.get("mbps") if dl else None,
                    "ul_mbps": ul.get("mbps") if ul else None,
                    "ping_ms": ping.get("median_ms"),
                    "jitter_ms": ping.get("jitter_ms"),
                    "packet_loss": None,
                    "dl_latency_ms": None,
                    "ul_latency_ms": None,
                    "iface": res.get("iface") or iface,
                    "server_id": None,
                    "server_name": f"NX620v LAN ({res.get('iface') or iface})",
                    "server_location": f"{res.get('streams', streams)} fluxos · {res.get('duration_secs', duration_secs)}s",
                    "isp": (
                        "LAN Ethernet"
                        if (res.get("iface") or iface).startswith("eth")
                        else ("LAN Wi-Fi 5 GHz" if (res.get("iface") or iface) == "rai0" else "LAN Wi-Fi 2.4 GHz")
                    ),
                    "result_url": "",
                    "note": (note or "").strip()[:300],
                    "rf_summary": _build_lan_rf_summary(res),
                    "result": res,
                })
                with self._lock:
                    if self._active and self._active["run_id"] == run_id:
                        self._active["status"] = "done"
                        self._active["phase"] = "done"
                        self._active["saved_run"] = saved
                self._publish({"type": "done", "run_id": run_id, "kind": "lan", "saved_run": saved})
            except Exception as exc:
                cancelled = cancel_ev.is_set()
                status_s = "cancelled" if cancelled else "error"
                msg = str(exc)
                with self._lock:
                    if self._active and self._active["run_id"] == run_id:
                        self._active["status"] = status_s
                        self._active["phase"] = status_s
                        self._active["error"] = msg
                self._publish({"type": status_s, "run_id": run_id, "kind": "lan", "error": msg})

        threading.Thread(target=_worker, daemon=True, name=f"speedtest-lan-{run_id}").start()
        return self.get_active_state() or {}

    def cancel(self) -> Dict[str, Any]:
        with self._lock:
            ev = self._cancel_event
            proc = self._proc_holder[0] if self._proc_holder else None
            kind = self._active.get("kind") if self._active else None
        if ev is not None:
            ev.set()
        if proc is not None:
            try:
                proc.kill()
            except Exception:
                pass
        if kind == "wan":
            try:
                self.ssh.run_shell("killall speedtest 2>/dev/null || true", timeout=6.0)
            except Exception:
                pass
        elif kind == "lan":
            stop_speedd(lambda cmd, timeout=6.0: self.ssh.run_shell(cmd, timeout=timeout, retry=False))
        return {"ok": True, "cancelled": ev is not None}
