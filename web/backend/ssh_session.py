"""
Ponte SSH persistente para o TP-Link NX620v (Dropbear BBA 3.0).
Mantém um shell SSH vivo (evitando o overhead de handshake a cada comando AT),
reconecta automaticamente (reativando SSH via /superadmin se necessário),
e oferece stream dedicado para `ubus listen` e captura `tcpdump` (.pcap).
"""

from __future__ import annotations

import os
import queue
import re
import shlex
import subprocess
import tempfile
import threading
import time
import uuid
from typing import Callable, Dict, List, Optional, Sequence

from .tplink_api import TPLinkGDPRClient


class SSHError(RuntimeError):
    pass


def _create_askpass_file(password: str) -> str:
    if os.name == "nt":
        fd, path = tempfile.mkstemp(prefix="nx620v_ap_", suffix=".cmd")
        with os.fdopen(fd, "w", encoding="ascii") as f:
            esc = (
                password.replace("^", "^^")
                .replace("&", "^&")
                .replace("|", "^|")
                .replace("<", "^<")
                .replace(">", "^>")
                .replace("%", "%%")
            )
            f.write(f"@echo {esc}\r\n")
        return path
    fd, path = tempfile.mkstemp(prefix="nx620v_ap_", suffix=".sh")
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        f.write("#!/bin/sh\nprintf '%s\\n' " + shlex.quote(password) + "\n")
    os.chmod(path, 0o700)
    return path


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
        "ConnectTimeout=6",
        "-o",
        "ServerAliveInterval=15",
        "-o",
        "ServerAliveCountMax=3",
        "-o",
        "PubkeyAuthentication=no",
        f"{user}@{host}",
    ]


class PersistentSSHBridge:
    """Mantém um shell SSH aberto para execução sub-100ms de comandos shell e AT."""

    def __init__(
        self,
        host: str = "192.168.1.1",
        user: str = "admin",
        password: str = "",
        port: int = 22,
        api: Optional[TPLinkGDPRClient] = None,
    ):
        self.host = host
        self.user = user
        self.password = password
        self.port = port
        self.api = api
        self._lock = threading.RLock()
        self._proc: Optional[subprocess.Popen] = None
        self._reader_thread: Optional[threading.Thread] = None
        self._line_queue: "queue.Queue[Optional[str]]" = queue.Queue()
        self._askpass_path: Optional[str] = None
        self.connected = False
        self.last_error = ""

    def configure(self, host: str, password: str, user: str = "admin", port: int = 22) -> None:
        with self._lock:
            self.close()
            self.host = host
            self.password = password
            self.user = user
            self.port = port

    def close(self) -> None:
        with self._lock:
            self.connected = False
            if self._proc is not None:
                try:
                    self._proc.terminate()
                    self._proc.wait(timeout=1.5)
                except Exception:
                    try:
                        self._proc.kill()
                    except Exception:
                        pass
                self._proc = None
            if self._askpass_path and os.path.exists(self._askpass_path):
                try:
                    os.remove(self._askpass_path)
                except OSError:
                    pass
                self._askpass_path = None

    def _stdout_reader(self, proc: subprocess.Popen, q: "queue.Queue[Optional[str]]") -> None:
        assert proc.stdout is not None
        try:
            for raw in proc.stdout:
                q.put(raw.decode("utf-8", errors="replace"))
        except Exception:
            pass
        finally:
            q.put(None)

    def _spawn(self) -> None:
        self.close()
        self._askpass_path = _create_askpass_file(self.password)
        env = os.environ.copy()
        env["SSH_ASKPASS"] = self._askpass_path
        env["SSH_ASKPASS_REQUIRE"] = "force"
        env["DISPLAY"] = "none"
        self._line_queue = queue.Queue()
        proc = subprocess.Popen(
            _ssh_cmd(self.host, self.user, self.port),
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=env,
            bufsize=0,
        )
        self._proc = proc
        self._reader_thread = threading.Thread(target=self._stdout_reader, args=(proc, self._line_queue), daemon=True)
        self._reader_thread.start()

        # Sincroniza prompt inicial com marcador único
        marker = f"__INIT_{uuid.uuid4().hex[:8]}__"
        assert proc.stdin is not None
        proc.stdin.write(f"echo {marker}\n".encode("utf-8"))
        proc.stdin.flush()

        deadline = time.time() + 10.0
        while time.time() < deadline:
            try:
                line = self._line_queue.get(timeout=0.5)
            except queue.Empty:
                if proc.poll() is not None:
                    err = (proc.stderr.read().decode("utf-8", errors="replace") if proc.stderr else "").strip()
                    raise SSHError(f"SSH encerrou na conexão: {err}")
                continue
            if line is None:
                err = (proc.stderr.read().decode("utf-8", errors="replace") if proc.stderr else "").strip()
                raise SSHError(f"SSH fechou: {err}")
            if marker in line:
                self.connected = True
                self.last_error = ""
                return
        raise SSHError("Timeout aguardando shell SSH")

    def ensure_connected(self) -> None:
        with self._lock:
            if self._proc is not None and self._proc.poll() is None and self.connected:
                return
            try:
                self._spawn()
            except SSHError as exc:
                self.last_error = str(exc)
                if self.api is not None:
                    try:
                        # Primeiro apenas ativa SSH se estiver desativado (pós-reboot) sem derrubar Dropbear
                        self.api.ensure_ssh_enabled(lifetime=7200, force_restart=False)
                        time.sleep(0.6)
                        try:
                            self._spawn()
                            return
                        except SSHError:
                            # Fallback: reinicia Dropbear somente se continuar recusando
                            self.api.ensure_ssh_enabled(lifetime=7200, force_restart=True)
                            time.sleep(0.9)
                            self._spawn()
                            return
                    except Exception as exc2:
                        self.last_error = f"{exc} | auto-enable SSH: {exc2}"
                raise SSHError(self.last_error)

    def run_shell(self, command: str, timeout: float = 20.0, _retry: bool = True) -> str:
        with self._lock:
            self.ensure_connected()
            assert self._proc is not None and self._proc.stdin is not None
            token = uuid.uuid4().hex[:10]
            start_m = f"__S_{token}__"
            end_m = f"__E_{token}__"
            payload = f"echo {start_m}\n{command}\necho {end_m}\n"
            try:
                self._proc.stdin.write(payload.encode("utf-8"))
                self._proc.stdin.flush()
            except Exception as exc:
                self.close()
                if _retry:
                    return self.run_shell(command, timeout=timeout, _retry=False)
                raise SSHError(f"Falha ao escrever no SSH: {exc}")

            lines: List[str] = []
            capturing = False
            deadline = time.time() + timeout
            while time.time() < deadline:
                rem = max(0.1, min(0.5, deadline - time.time()))
                try:
                    ln = self._line_queue.get(timeout=rem)
                except queue.Empty:
                    if self._proc.poll() is not None:
                        self.close()
                        if _retry:
                            return self.run_shell(command, timeout=timeout, _retry=False)
                        raise SSHError("Sessão SSH caiu durante execução")
                    continue
                if ln is None:
                    self.close()
                    if _retry:
                        return self.run_shell(command, timeout=timeout, _retry=False)
                    raise SSHError("Stream SSH encerrado")
                if start_m in ln:
                    capturing = True
                    continue
                if end_m in ln:
                    return "".join(lines)
                if capturing:
                    lines.append(ln)

            self.close()
            raise SSHError(f"Timeout ({timeout}s) executando comando SSH")

    @staticmethod
    def clean_at(chunk: str) -> str:
        out = []
        for raw in chunk.replace("\r", "").splitlines():
            s = raw.strip()
            if not s or s == "stop log print." or s == "AT response:":
                continue
            out.append(s)
        return "\n".join(out)

    def at_batch(self, commands: Sequence[str], sleep_after: Optional[Dict[int, float]] = None, timeout: float = 25.0) -> List[str]:
        parts: List[str] = []
        for idx, cmd in enumerate(commands):
            q = "'" + cmd.replace("'", "'\"'\"'") + "'"
            # Usa mobile_cli send_at_cmd em vez de mipc_wan_cli --at_cmd (mipc_wan_cli abre/fecha ttyCMIPC6 e fecha ccmni2/5G!)
            parts.append(f'echo "__ATB_{idx}__"; /usr/sbin/mobile_cli send_at_cmd {q}; echo "__ATE_{idx}__"')
            if sleep_after and idx in sleep_after:
                parts.append(f"sleep {sleep_after[idx]}")
        raw = self.run_shell("\n".join(parts), timeout=timeout)
        results: List[str] = []
        for idx in range(len(commands)):
            m = re.search(rf"__ATB_{idx}__(.*?)__ATE_{idx}__", raw, re.S)
            results.append(self.clean_at(m.group(1)) if m else "")
        return results

    def at(self, command: str, timeout: float = 12.0) -> str:
        return self.at_batch([command], timeout=timeout)[0]

    def capture_pcap(self, interface: str = "ccmni2", duration_sec: int = 10, bpf_filter: str = "") -> bytes:
        """Captura pacotes via tcpdump no roteador por N segundos e retorna bytes .pcap."""
        if not re.fullmatch(r"[a-zA-Z0-9_.-]+", interface):
            raise ValueError("Interface inválida")
        duration_sec = max(1, min(60, int(duration_sec)))
        safe_filter = re.sub(r"[^a-zA-Z0-9 .:()/=<>!-]", "", bpf_filter or "").strip()
        askpass = _create_askpass_file(self.password)
        try:
            env = os.environ.copy()
            env["SSH_ASKPASS"] = askpass
            env["SSH_ASKPASS_REQUIRE"] = "force"
            env["DISPLAY"] = "none"
            # Usa tcpdump gravando em /tmp/cap.pcap, dorme duration_sec, mata tcpdump e envia base64/raw
            tmp_f = f"/tmp/nx_cap_{uuid.uuid4().hex[:6]}.pcap"
            script = (
                f"/usr/sbin/tcpdump -i {interface} -s 0 -w {tmp_f} {safe_filter} >/dev/null 2>&1 &\n"
                f"TPID=$!\n"
                f"sleep {duration_sec}\n"
                f"kill -INT $TPID 2>/dev/null; sleep 0.4; kill -9 $TPID 2>/dev/null\n"
                f"echo __PCAP_HEX_START__\n"
                f"hexdump -ve '1/1 \"%.2x\"' {tmp_f} 2>/dev/null\n"
                f"echo __PCAP_HEX_END__\n"
                f"rm -f {tmp_f}\n"
                f"exit\n"
            )
            proc = subprocess.run(
                _ssh_cmd(self.host, self.user, self.port),
                input=script.encode("utf-8"),
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                env=env,
                timeout=duration_sec + 25,
            )
            out = proc.stdout.decode("latin1", errors="ignore")
            m = re.search(r"__PCAP_HEX_START__\s*([0-9a-fA-F\s]+)\s*__PCAP_HEX_END__", out)
            if not m:
                raise SSHError("Nenhum pacote capturado ou tcpdump falhou.")
            return bytes.fromhex(re.sub(r"\s+", "", m.group(1)))
        finally:
            if os.path.exists(askpass):
                try:
                    os.remove(askpass)
                except OSError:
                    pass


class UbusListenerThread:
    """Mantém um processo SSH dedicado rodando `ubus listen` para eventos push em tempo real."""

    TOPICS = [
        "ril.unsol.nw.signal",
        "ril.unsol.nw.ltethroughput",
        "ril.unsol.nw.nrthroughput",
        "ril.unsol.nw.data",
        "ril.unsol.nw.voice",
        "ril.unsol.nw.nitz",
        "ril.unsol.sms.pdu",
        "ril.unsol.sms.ussd",
    ]

    def __init__(self, bridge: PersistentSSHBridge, on_event: Callable[[str, str], None]):
        self.bridge = bridge
        self.on_event = on_event
        self._stop = threading.Event()
        self._thread: Optional[threading.Thread] = None
        self._proc: Optional[subprocess.Popen] = None
        self.running = False

    def start(self) -> None:
        if self._thread and self._thread.is_alive():
            return
        self._stop.clear()
        self._thread = threading.Thread(target=self._run, daemon=True)
        self._thread.start()

    def stop(self) -> None:
        self._stop.set()
        if self._proc:
            try:
                self._proc.terminate()
            except Exception:
                pass

    def _run(self) -> None:
        while not self._stop.is_set():
            # Aguarda a ponte SSH principal estar conectada para não disputar handshake/rate-limit no boot
            if not self.bridge.connected:
                time.sleep(2.5)
                continue
            askpass = None
            try:
                askpass = _create_askpass_file(self.bridge.password)
                env = os.environ.copy()
                env["SSH_ASKPASS"] = askpass
                env["SSH_ASKPASS_REQUIRE"] = "force"
                env["DISPLAY"] = "none"
                proc = subprocess.Popen(
                    _ssh_cmd(self.bridge.host, self.bridge.user, self.bridge.port),
                    stdin=subprocess.PIPE,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.PIPE,
                    env=env,
                    bufsize=0,
                )
                self._proc = proc
                assert proc.stdin is not None and proc.stdout is not None
                topics_str = " ".join(self.TOPICS)
                # NUNCA usar `killall ubus` (mata chamadas ubus call modem_pdn do firmware e derruba o 5G!)
                # `exec ubus listen` garante que apenas este listener encerra junto com a sessão SSH.
                proc.stdin.write(f"exec ubus listen {topics_str}\n".encode("utf-8"))
                proc.stdin.flush()
                self.running = True

                for raw in proc.stdout:
                    if self._stop.is_set():
                        break
                    line = raw.decode("utf-8", errors="replace").strip()
                    if not line or not line.startswith("{"):
                        continue
                    # ubus listen imprime: { "ril.unsol.nw.signal": { ... } }
                    m = re.match(r'^\{\s*"([^"]+)"\s*:\s*(.*)\}$', line)
                    topic = m.group(1) if m else "ubus"
                    self.on_event(topic, line)
            except Exception:
                pass
            finally:
                self.running = False
                if self._proc:
                    try:
                        self._proc.kill()
                    except Exception:
                        pass
                    self._proc = None
                if askpass and os.path.exists(askpass):
                    try:
                        os.remove(askpass)
                    except OSError:
                        pass
            if not self._stop.is_set():
                time.sleep(4.0)
