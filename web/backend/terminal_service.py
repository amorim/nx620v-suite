"""
Terminal Root SSH interativo sobre WebSocket (/ws/terminal) para o TP-Link NX620v.

Nota técnica do Dropbear no NX620v (BBA 3.0):
- Abrir canal com `get_pty()` dispara o wrapper de login/rate-limit da TP-Link.
- Abrir `transport.open_session()` + `invoke_shell()` SEM PTY cai direto no
  BusyBox ash com UID 0 (root) após o banner "Welcome to BBA 3.0 Platform".
- Este serviço acopla essa sessão root limpa ao xterm.js no navegador, fornecendo
  eco local, edição de linha (Backspace), histórico (setas cima/baixo), Ctrl+C,
  Ctrl+L, normalização CRLF e prompt colorido `root@NX620v# `.
"""

from __future__ import annotations

import asyncio
import json
import socket
import threading
from typing import List, Optional

import paramiko
from fastapi import WebSocket, WebSocketDisconnect

from .tplink_api import TPLinkGDPRClient

PROMPT = "\x1b[1;32mroot@NX620v\x1b[0m:\x1b[1;36m/\x1b[0m# "


def _to_crlf(text: str) -> str:
    return text.replace("\r\n", "\n").replace("\n", "\r\n")


class ParamikoRootShell:
    """Mantém canal SSH root (`open_session` + `invoke_shell` sem PTY) no Dropbear."""

    def __init__(
        self,
        host: str,
        user: str,
        password: str,
        port: int = 22,
        api: Optional[TPLinkGDPRClient] = None,
    ) -> None:
        self.host = host
        self.user = user
        self.password = password
        self.port = port
        self.api = api
        self.client: Optional[paramiko.SSHClient] = None
        self.chan: Optional[paramiko.Channel] = None
        self._closed = False

    def connect(self) -> None:
        if not self.password:
            raise RuntimeError(
                "Senha admin/SSH não configurada. Defina NX620V_ADMIN_PASS no .env ou nas Configurações."
            )

        last_err: Optional[Exception] = None
        for attempt in range(2):
            client = paramiko.SSHClient()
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
                # Ajusta PATH completo, combina stderr no stdout e limpa eco inicial
                chan.send("export PATH=/sbin:/usr/sbin:/bin:/usr/bin TERM=xterm-256color; exec 2>&1\n")
                return
            except Exception as exc:
                last_err = exc
                try:
                    client.close()
                except Exception:
                    pass
                if attempt == 0 and self.api is not None:
                    try:
                        self.api.ensure_ssh_enabled(lifetime_sec=7200, restart=False)
                        continue
                    except Exception:
                        pass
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


async def handle_terminal_websocket(
    ws: WebSocket,
    host: str,
    user: str,
    password: str,
    api: Optional[TPLinkGDPRClient] = None,
    cols: int = 120,
    rows: int = 30,
) -> None:
    _ = (cols, rows)
    await ws.accept()
    session = ParamikoRootShell(host=host, user=user, password=password, api=api)
    loop = asyncio.get_running_loop()
    stop_evt = threading.Event()

    try:
        await asyncio.to_thread(session.connect)
    except Exception as exc:
        await ws.send_text(json.dumps({"type": "error", "message": str(exc)}, ensure_ascii=False))
        await ws.close(code=1011)
        return

    await ws.send_text(json.dumps({"type": "ready", "host": host, "user": user}, ensure_ascii=False))

    async def send_out(text: str) -> None:
        try:
            await ws.send_text(json.dumps({"type": "output", "data": text}, ensure_ascii=False))
        except Exception:
            pass

    prompt_shown = False

    def _reader() -> None:
        nonlocal prompt_shown
        chan = session.chan
        idle_ticks = 0
        while not stop_evt.is_set() and chan is not None:
            try:
                if chan.exit_status_ready() and not chan.recv_ready():
                    break
                data = chan.recv(4096)
                if not data:
                    break
                idle_ticks = 0
                text = _to_crlf(data.decode("utf-8", errors="replace"))
                asyncio.run_coroutine_threadsafe(send_out(text), loop)
            except socket.timeout:
                idle_ticks += 1
                if not prompt_shown and idle_ticks >= 3:
                    prompt_shown = True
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
    history: List[str] = []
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
                continue
            if mtype != "input":
                continue

            data = str(msg.get("data", ""))
            # Setas de histórico (ESC [ A / ESC [ B)
            if data == "\x1b[A":
                if history and hist_idx > 0:
                    hist_idx -= 1
                    await replace_line(history[hist_idx])
                continue
            if data == "\x1b[B":
                if history and hist_idx < len(history) - 1:
                    hist_idx += 1
                    await replace_line(history[hist_idx])
                else:
                    hist_idx = len(history)
                    await replace_line("")
                continue

            for ch in data:
                if ch in ("\r", "\n"):
                    cmd = line_buf
                    line_buf = ""
                    await send_out("\r\n")
                    if cmd.strip():
                        if not history or history[-1] != cmd:
                            history.append(cmd)
                        hist_idx = len(history)
                        session.write(cmd + "\n")
                        # Agenda prompt após pequeno intervalo para comandos curtos
                        prompt_shown = False
                    else:
                        await send_out(PROMPT)
                elif ch == "\x03":  # Ctrl+C
                    line_buf = ""
                    session.write("\x03\n")
                    await send_out("^C\r\n" + PROMPT)
                elif ch == "\x0c":  # Ctrl+L (clear)
                    await send_out("\x1b[2J\x1b[H" + PROMPT + line_buf)
                elif ch in ("\x7f", "\b"):  # Backspace
                    if line_buf:
                        line_buf = line_buf[:-1]
                        await send_out("\b \b")
                elif ord(ch) >= 32:
                    line_buf += ch
                    await send_out(ch)
    except WebSocketDisconnect:
        pass
    finally:
        stop_evt.set()
        session.close()
