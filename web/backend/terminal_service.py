"""
Terminal Root SSH interativo sobre WebSocket (/ws/terminal) para o TP-Link NX620v.

Nota técnica do Dropbear no NX620v (BBA 3.0):
- Abrir canal com `get_pty()` dispara o wrapper de login/rate-limit da TP-Link.
- Abrir `transport.open_session()` + `invoke_shell()` SEM PTY cai direto no
  BusyBox ash com UID 0 (root) após o banner "Welcome to BBA 3.0 Platform".
- Este serviço acopla essa sessão root limpa ao xterm.js no navegador, fornecendo
  eco local, edição de linha (Backspace, Ctrl+U, Ctrl+W), histórico (setas cima/baixo),
  Ctrl+C (limpeza de linha / sinalização), Ctrl+L, normalização CRLF e prompt colorido `root@NX620v:/# `.
"""

from __future__ import annotations

import asyncio
import json
import logging
import socket
import threading
import uuid
from collections import deque
from typing import Deque, Optional

import paramiko
from fastapi import WebSocket, WebSocketDisconnect

from .config import SSH_STRICT_HOST_KEY
from .ssh_session import KNOWN_HOSTS_PATH
from .tplink_api import TPLinkGDPRClient

logger = logging.getLogger(__name__)

PROMPT = "\x1b[1;32mroot@NX620v\x1b[0m:\x1b[1;36m/\x1b[0m# "


def _to_crlf(text: str) -> str:
    return text.replace("\r\n", "\n").replace("\n", "\r\n")


class _TofuHostKeyPolicy(paramiko.MissingHostKeyPolicy):
    """Pinagem TOFU (Trust On First Use): aceita e grava chave na 1ª conexão em `web/data/known_hosts`."""

    def __init__(self, known_hosts_path) -> None:
        self.known_hosts_path = known_hosts_path

    def missing_host_key(self, client: paramiko.SSHClient, hostname: str, key: paramiko.PKey) -> None:
        client.get_host_keys().add(hostname, key.get_name(), key)
        self.known_hosts_path.parent.mkdir(parents=True, exist_ok=True)
        try:
            client.save_host_keys(str(self.known_hosts_path))
        except Exception as exc:
            logger.warning("Não foi possível salvar host key SSH em %s: %s", self.known_hosts_path, exc)


class ParamikoRootShell:
    """Mantém canal SSH root (`open_session` + `invoke_shell` sem PTY) no Dropbear."""

    def __init__(
        self,
        host: str,
        user: str,
        password: str,
        port: int = 22,
        api: Optional[TPLinkGDPRClient] = None,
        cols: int = 120,
        rows: int = 30,
    ) -> None:
        self.host = host
        self.user = user
        self.password = password
        self.port = port
        self.api = api
        self.cols = max(20, min(400, int(cols)))
        self.rows = max(5, min(150, int(rows)))
        self.client: Optional[paramiko.SSHClient] = None
        self.chan: Optional[paramiko.Channel] = None
        self.init_marker = f"__TERM_INIT_{uuid.uuid4().hex[:8]}__"
        self._closed = False

    def connect(self) -> None:
        if not self.password:
            raise RuntimeError(
                "Senha admin/SSH não configurada. Defina NX620V_ADMIN_PASS no .env ou nas Configurações."
            )

        last_err: Optional[Exception] = None
        for attempt in range(2):
            client = paramiko.SSHClient()
            if SSH_STRICT_HOST_KEY:
                KNOWN_HOSTS_PATH.parent.mkdir(parents=True, exist_ok=True)
                if KNOWN_HOSTS_PATH.exists():
                    try:
                        client.load_host_keys(str(KNOWN_HOSTS_PATH))
                    except Exception as exc:
                        logger.warning("Falha ao carregar known_hosts (%s): %s", KNOWN_HOSTS_PATH, exc)
                client.set_missing_host_key_policy(_TofuHostKeyPolicy(KNOWN_HOSTS_PATH))
            else:
                client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
            try:
                client.connect(
                    hostname=self.host,
                    port=self.port,
                    username=self.user,
                    password=self.password,
                    timeout=8.0,
                    banner_timeout=8.0,
                    auth_timeout=8.0,
                    allow_agent=False,
                    look_for_keys=False,
                )
                transport = client.get_transport()
                if transport is None:
                    raise RuntimeError("Transporte SSH indisponível")
                chan = transport.open_session()
                chan.invoke_shell()
                chan.settimeout(0.15)
                self.client = client
                self.chan = chan
                # Ajusta PATH, dimensões virtuais e combina stderr no stdout; marcador suprime eco inicial
                chan.send(
                    f"export PATH=/sbin:/usr/sbin:/bin:/usr/bin TERM=xterm-256color "
                    f"COLUMNS={self.cols} LINES={self.rows}; exec 2>&1; echo {self.init_marker}\n"
                )
                return
            except paramiko.BadHostKeyException as exc:
                try:
                    client.close()
                except Exception:
                    pass
                raise RuntimeError(
                    f"Chave SSH do host {self.host} mudou! O Dropbear do NX620v regenera chave efêmera "
                    f"em RAM a cada reboot/reinício. Defina NX620V_SSH_STRICT_HOST_KEY=0 no .env ou "
                    f"apague {KNOWN_HOSTS_PATH}. Detalhe: {exc}"
                ) from exc
            except paramiko.AuthenticationException as exc:
                try:
                    client.close()
                except Exception:
                    pass
                raise RuntimeError(f"Autenticação SSH recusada em {self.host}:{self.port}: senha incorreta.") from exc
            except Exception as exc:
                last_err = exc
                try:
                    client.close()
                except Exception:
                    pass
                if attempt == 0 and self.api is not None:
                    try:
                        self.api.ensure_ssh_enabled(lifetime=7200, force_restart=False)
                        continue
                    except Exception as exc2:
                        logger.warning("Falha ao reabilitar SSH via /superadmin para terminal: %s", exc2)
                break
        raise RuntimeError(f"Falha ao abrir sessão SSH root em {self.host}:{self.port}: {last_err}")

    def write(self, data: str) -> None:
        if self.chan and not self._closed:
            try:
                self.chan.send(data)
            except Exception:
                pass

    def close(self) -> None:
        self._closed = True
        if self.chan:
            try:
                self.chan.close()
            except Exception:
                pass
            self.chan = None
        if self.client:
            try:
                self.client.close()
            except Exception:
                pass
            self.client = None


def _tokenize_input(data: str) -> list[str]:
    """Separa sequências ANSI (ESC [ ... / ESC O ...) de caracteres comuns para evitar lixo no buffer."""
    tokens: list[str] = []
    i = 0
    n = len(data)
    while i < n:
        ch = data[i]
        if ch == "\x1b" and i + 1 < n:
            nxt = data[i + 1]
            if nxt == "[":
                # CSI: ESC [ <params> <final byte 0x40..0x7E>
                j = i + 2
                while j < n and not (0x40 <= ord(data[j]) <= 0x7E):
                    j += 1
                if j < n:
                    tokens.append(data[i : j + 1])
                    i = j + 1
                    continue
            elif nxt == "O" and i + 2 < n:
                tokens.append(data[i : i + 3])
                i += 3
                continue
        tokens.append(ch)
        i += 1
    return tokens


async def handle_terminal_websocket(
    ws: WebSocket,
    host: str,
    user: str,
    password: str,
    api: Optional[TPLinkGDPRClient] = None,
    cols: int = 120,
    rows: int = 30,
) -> None:
    await ws.accept()
    session = ParamikoRootShell(host=host, user=user, password=password, api=api, cols=cols, rows=rows)
    loop = asyncio.get_running_loop()
    stop_evt = threading.Event()
    prompt_lock = threading.Lock()
    prompt_shown = False

    try:
        await asyncio.to_thread(session.connect)
    except Exception as exc:
        await ws.send_text(json.dumps({"type": "error", "message": str(exc)}, ensure_ascii=False))
        await ws.close(code=1011)
        return

    await ws.send_text(json.dumps({"type": "ready", "host": host, "user": user}, ensure_ascii=False))

    async def send_out(text: str) -> None:
        if stop_evt.is_set():
            return
        try:
            await ws.send_text(json.dumps({"type": "output", "data": text}, ensure_ascii=False))
        except Exception:
            stop_evt.set()

    def _reader() -> None:
        nonlocal prompt_shown
        chan = session.chan
        idle_ticks = 0
        init_seen = False
        init_buf = ""
        while not stop_evt.is_set() and chan is not None:
            try:
                if chan.exit_status_ready() and not chan.recv_ready():
                    break
                data = chan.recv(4096)
                if not data:
                    break
                idle_ticks = 0
                decoded = data.decode("utf-8", errors="replace")
                if not init_seen:
                    init_buf += decoded
                    if session.init_marker in init_buf:
                        init_seen = True
                        after = init_buf.split(session.init_marker, 1)[1].lstrip("\r\n")
                        init_buf = ""
                        if after:
                            asyncio.run_coroutine_threadsafe(send_out(_to_crlf(after)), loop)
                        with prompt_lock:
                            prompt_shown = True
                        asyncio.run_coroutine_threadsafe(send_out(PROMPT), loop)
                    elif len(init_buf) > 4096:
                        init_seen = True
                        asyncio.run_coroutine_threadsafe(send_out(_to_crlf(init_buf)), loop)
                        init_buf = ""
                    continue
                text = _to_crlf(decoded)
                asyncio.run_coroutine_threadsafe(send_out(text), loop)
            except socket.timeout:
                idle_ticks += 1
                with prompt_lock:
                    need_prompt = (not prompt_shown) and idle_ticks >= 3
                    if need_prompt:
                        prompt_shown = True
                if need_prompt:
                    if not init_seen:
                        init_seen = True
                        if init_buf:
                            asyncio.run_coroutine_threadsafe(send_out(_to_crlf(init_buf)), loop)
                            init_buf = ""
                    asyncio.run_coroutine_threadsafe(send_out("\r\n" + PROMPT), loop)
                continue
            except Exception:
                break
        if not stop_evt.is_set():
            try:
                asyncio.run_coroutine_threadsafe(
                    ws.send_text(json.dumps({"type": "closed"}, ensure_ascii=False)),
                    loop,
                )
            except Exception:
                pass

    reader_thread = threading.Thread(target=_reader, daemon=True)
    reader_thread.start()

    line_buf = ""
    history: Deque[str] = deque(maxlen=500)
    hist_idx = 0

    async def replace_line(new_text: str) -> None:
        nonlocal line_buf
        clear_seq = "\r\x1b[2K" + PROMPT + new_text
        line_buf = new_text
        await send_out(clear_seq)

    try:
        while True:
            raw = await ws.receive_text()
            try:
                msg = json.loads(raw)
            except Exception:
                msg = {"type": "input", "data": raw}
            mtype = msg.get("type")
            if mtype == "ping":
                await ws.send_text('{"type":"pong"}')
                continue
            if mtype == "resize":
                c = int(msg.get("cols") or session.cols)
                r = int(msg.get("rows") or session.rows)
                session.cols = max(20, min(400, c))
                session.rows = max(5, min(150, r))
                continue
            if mtype != "input":
                continue

            data = str(msg.get("data", ""))
            for tok in _tokenize_input(data):
                # Setas de histórico (CSI ou SS3)
                if tok in ("\x1b[A", "\x1bOA"):
                    if history and hist_idx > 0:
                        hist_idx -= 1
                        await replace_line(history[hist_idx])
                    continue
                if tok in ("\x1b[B", "\x1bOB"):
                    if history and hist_idx < len(history) - 1:
                        hist_idx += 1
                        await replace_line(history[hist_idx])
                    else:
                        hist_idx = len(history)
                        await replace_line("")
                    continue
                # Ignora demais sequências ESC (setas esq/dir, bracketed paste, F-keys) sem sujar line_buf
                if tok.startswith("\x1b"):
                    continue

                ch = tok
                if ch in ("\r", "\n"):
                    cmd = line_buf
                    line_buf = ""
                    await send_out("\r\n")
                    if cmd.strip():
                        if not history or history[-1] != cmd:
                            history.append(cmd)
                        hist_idx = len(history)
                        with prompt_lock:
                            prompt_shown = False
                        session.write(cmd + "\n")
                    else:
                        await send_out(PROMPT)
                elif ch == "\x03":  # Ctrl+C
                    line_buf = ""
                    # Sem PTY no Dropbear, Ctrl+C limpa a linha atual e envia ETX; para comandos bloqueantes use Desconectar/Conectar
                    session.write("\x03")
                    await send_out("^C\r\n" + PROMPT)
                elif ch == "\x04":  # Ctrl+D
                    if not line_buf:
                        session.write("exit\n")
                elif ch == "\x15":  # Ctrl+U (limpar linha)
                    await replace_line("")
                elif ch == "\x17":  # Ctrl+W (apagar última palavra)
                    trimmed = line_buf.rstrip()
                    cut = trimmed.rfind(" ")
                    await replace_line(trimmed[: cut + 1] if cut >= 0 else "")
                elif ch == "\x0c":  # Ctrl+L (clear)
                    await send_out("\x1b[2J\x1b[H" + PROMPT + line_buf)
                elif ch in ("\x7f", "\b"):  # Backspace
                    if line_buf:
                        line_buf = line_buf[:-1]
                        await send_out("\b \b")
                elif ord(ch) >= 32 and not (0x80 <= ord(ch) <= 0x9F):
                    line_buf += ch
                    await send_out(ch)
    except WebSocketDisconnect:
        pass
    finally:
        stop_evt.set()
        session.close()
