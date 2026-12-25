"""
Ponte entre o lpac (https://github.com/estkme-group/lpac) e o eUICC do NX620v.

O lpac roda neste computador, como processo separado, em modo stdio: cada pedido
sai como uma linha JSON e espera a resposta. O painel entrega os APDUs ao chip
por AT+CGLA. O binário oficial é baixado sob demanda, com SHA-256 fixo, para
web/data/lpac/ (fora do Git).

Cada execução tem um modo ("read", "notify" ou "download") que limita os APDUs
repassados ao chip e os endereços HTTPS que o lpac pode chamar.
"""

from __future__ import annotations

import hashlib
import http.client
import io
import json
import os
import platform
import re
import ssl
import subprocess
import threading
import urllib.request
import zipfile
from pathlib import Path
from typing import Any, Callable, Dict, Optional, Sequence, Tuple

# A 2.3.0 falha em modo stdio: driver/apdu/stdio.c trata o envio bem-sucedido como erro
# ("euicc_init"). Só trocar de versão depois de conferir isso.
LPAC_VERSION = "2.2.1"
_BASE_URL = f"https://github.com/estkme-group/lpac/releases/download/v{LPAC_VERSION}/"
_INSTALL_DIR = Path(__file__).resolve().parents[1] / "data" / "lpac" / LPAC_VERSION
_MAX_DOWNLOAD = 8 * 1024 * 1024

# (sistema, arquitetura) -> (arquivo, SHA-256). A release 2.2.1 não publica hashes;
# estes são dos arquivos oficiais baixados em 2026-12-24.
_WIN_X64 = ("lpac-windows-x86_64-mingw.zip", "be01d65219cd41f5d62cac60f3795366cf409b2f85fdbb545466e048246d3203")
_WIN_ARM = ("lpac-windows-arm64-mingw.zip", "b525ed60d4533620ccd2fdf164e28ef9585901742af35c6bc9d70043e4395416")
_LINUX_X64 = ("lpac-linux-x86_64.zip", "530d9a856b307072cd3e340b2fd3b9e7167ebcbd327757217c3a3729a7f1553b")
_MAC = ("lpac-darwin-universal.zip", "67b7f9cd4278fd0ef6fd0c6206d3efe8e627e5a3e5f1b516774ec8cf9c11849e")
_ASSETS = {
    ("windows", "amd64"): _WIN_X64,
    ("windows", "arm64"): _WIN_ARM,
    ("linux", "x86_64"): _LINUX_X64,
    ("darwin", "x86_64"): _MAC,
    ("darwin", "arm64"): _MAC,
}

READ_COMMANDS = {("chip", "info"), ("profile", "list"), ("notification", "list")}
# Pedidos ES10 aceitos por modo. Ativar, desativar, apagar, renomear e zerar o chip ficam sempre de fora.
_READ_TAGS = {"BF3C", "BF3E", "BF20", "BF22", "BF2D", "BF28"}
_TAGS = {
    "read": _READ_TAGS,
    "notify": {"BF2B", "BF30"},
    # Desafio, autenticação, preparo, cancelamento e os segmentos do pacote do perfil.
    "download": {"BF2E", "BF20", "BF38", "BF21", "BF41", "BF36", "A0", "A1", "A2", "A3", "86", "87", "88"},
}
_ES9 = "/gsma/rsp2/es9plus/"
_PATHS = {
    "read": set(),
    "notify": {_ES9 + "handleNotification"},
    "download": {_ES9 + n for n in
                 ("initiateAuthentication", "authenticateClient", "getBoundProfilePackage", "cancelSession")},
}
_HOST_RE = re.compile(r"(?=.{4,253}(?::|$))(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9](?::\d{1,5})?", re.I)
_MAX_RESPONSE = 6 * 1024 * 1024


class LpacError(RuntimeError):
    pass


def _asset() -> Optional[Tuple[str, str]]:
    return _ASSETS.get((platform.system().lower(), platform.machine().lower()))


def _exe() -> Path:
    return _INSTALL_DIR / ("lpac.exe" if os.name == "nt" else "lpac")


def status() -> Dict[str, Any]:
    return {"version": LPAC_VERSION, "supported": _asset() is not None, "installed": _exe().is_file()}


def install() -> Dict[str, Any]:
    """Baixa o lpac oficial, confere o SHA-256 e extrai só os arquivos esperados."""
    asset = _asset()
    if not asset:
        raise LpacError(f"Sem lpac pronto para {platform.system()} {platform.machine()}")
    name, digest = asset
    try:
        with urllib.request.urlopen(_BASE_URL + name, timeout=30) as resp:
            blob = resp.read(_MAX_DOWNLOAD + 1)
    except OSError as exc:
        raise LpacError(f"Não foi possível baixar o lpac: {exc}") from exc
    if hashlib.sha256(blob).hexdigest() != digest:
        raise LpacError("O arquivo baixado não confere com o SHA-256 esperado; nada foi instalado")
    exe = _exe()
    _INSTALL_DIR.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(io.BytesIO(blob)) as zf:
        # O executável vai por último: a presença dele é o que marca a instalação como completa.
        names = [n for n in zf.namelist() if n.startswith("LICENSE") or n == "libcurl.dll"] + [exe.name]
        for n in names:
            dest = _INSTALL_DIR / Path(n).name
            tmp = dest.with_name(dest.name + ".tmp")
            tmp.write_bytes(zf.read(n))
            if dest == exe and os.name != "nt":
                tmp.chmod(0o755)
            os.replace(tmp, dest)
    return status()


def valid_host(host: str) -> bool:
    return bool(_HOST_RE.fullmatch(host or ""))


class _ApduGuard:
    """Confere o pedido ES10 no primeiro bloco de cada STORE DATA; os blocos seguintes são continuação."""

    def __init__(self, mode: str):
        self.tags = _TAGS[mode]
        self.in_segment = False

    def check(self, apdu: str) -> None:
        ins, p1 = apdu[2:4], apdu[4:6]
        if ins == "C0":
            return
        if ins != "E2" or p1 not in ("11", "91"):
            raise LpacError(f"APDU bloqueado: {apdu[:8]}")
        if not self.in_segment:
            tag = apdu[10:14] if apdu[11:12] == "F" and apdu[10:11] in "13579BDF" else apdu[10:12]
            if tag not in self.tags:
                raise LpacError(f"Pedido ao chip bloqueado neste modo: {tag}")
        self.in_segment = p1 == "11"


def _https_post(host: str, path: str, body: bytes, headers: Dict[str, str], log: Callable[[str], None]) -> Tuple[int, bytes]:
    """POST ao servidor da operadora, sem seguir redirecionamentos e sem repetir."""
    name, _, port = host.partition(":")
    context = ssl.create_default_context()
    conn = http.client.HTTPSConnection(name, int(port or 443), timeout=60, context=context)
    try:
        try:
            conn.connect()
        except ssl.SSLCertVerificationError:
            # Muitos SM-DP+ usam a CA da GSMA, fora das CAs do sistema (o lpac também não verifica).
            # No download, o próprio chip autentica o servidor (AuthenticateServer). No envio de avisos
            # ninguém confere; o endereço vem do chip e o aviso é assinado, sem segredos.
            conn.close()
            log("Certificado do servidor fora das CAs do sistema; "
                + ("identidade do servidor não verificada." if path.endswith("handleNotification")
                   else "quem autentica o servidor é o chip."))
            context = ssl.create_default_context()
            context.check_hostname = False
            context.verify_mode = ssl.CERT_NONE
            conn = http.client.HTTPSConnection(name, int(port or 443), timeout=60, context=context)
            conn.connect()
        conn.request("POST", path, body=body, headers=headers)
        resp = conn.getresponse()
        data = resp.read(_MAX_RESPONSE + 1)
        if len(data) > _MAX_RESPONSE:
            raise LpacError("resposta da operadora grande demais")
        return resp.status, data
    finally:
        conn.close()


def _validate_args(mode: str, args: Sequence[str]) -> None:
    ok = {
        "read": tuple(args) in READ_COMMANDS,
        "notify": len(args) == 4 and tuple(args[:3]) == ("notification", "process", "-r") and args[3].isdigit(),
        "download": tuple(args[:3]) == ("profile", "download", "-p"),
    }[mode]
    if not ok:
        raise LpacError("Subcomando do lpac não permitido")


def run(
    args: Sequence[str],
    open_channel: Callable[[str], int],
    close_channel: Callable[[int], None],
    transmit: Callable[[int, str], str],
    timeout: float = 60.0,
    mode: str = "read",
    host: str = "",
    on_progress: Callable[[str, Any], None] = lambda message, data: None,
    on_preview: Callable[[], bool] = lambda: False,
    on_http: Callable[[str, int, bytes], None] = lambda step, code, body: None,
    on_apdu: Callable[[int], None] = lambda size: None,
    log: Callable[[str], None] = lambda text: None,
) -> Any:
    """Executa um subcomando do lpac e devolve o campo `data`. `host` é o único servidor permitido."""
    _validate_args(mode, args)
    if mode != "read" and not valid_host(host):
        raise LpacError("Endereço de servidor inválido")
    exe = _exe()
    if not exe.is_file():
        raise LpacError("O lpac ainda não está instalado")
    guard = _ApduGuard(mode)

    env = {k: v for k, v in os.environ.items() if not k.startswith(("LPAC_", "LIBEUICC_", "NX620V_"))}
    env.update(LPAC_APDU="stdio", LPAC_HTTP="stdio")
    proc = subprocess.Popen(
        [str(exe), *args], cwd=str(_INSTALL_DIR), env=env, text=True, encoding="utf-8", errors="replace",
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
    )
    expired = threading.Event()

    def _kill() -> None:
        expired.set()
        proc.kill()

    watchdog = threading.Timer(timeout, _kill)
    watchdog.daemon = True
    watchdog.start()
    channel: Optional[int] = None
    problem = ""
    final: Optional[Dict[str, Any]] = None

    def answer(payload: Dict[str, Any]) -> Dict[str, Any]:
        nonlocal channel, problem
        func, param = payload.get("func"), str(payload.get("param") or "").upper()
        if func in ("connect", "disconnect"):
            return {"ecode": 0}
        try:
            if func == "logic_channel_open":
                channel = open_channel(param)
                return {"ecode": channel}
            if func == "logic_channel_close":
                if channel is not None:
                    close_channel(channel)
                    channel = None
                return {"ecode": 0}
            if func == "transmit":
                if channel is None:
                    raise LpacError("APDU sem canal aberto")
                guard.check(param)
                data = transmit(channel, param)
                on_apdu(len(param) // 2)
                return {"ecode": 0, "data": data}
            raise LpacError(f"pedido desconhecido do lpac: {func}")
        except Exception as exc:
            # Sem reenvio: o APDU pode ter chegado ao chip mesmo sem resposta.
            problem = problem or str(exc)
            return {"ecode": -1}

    def answer_http(payload: Dict[str, Any]) -> Dict[str, Any]:
        nonlocal problem
        url = str(payload.get("url") or "")
        try:
            prefix = f"https://{host}/"
            path = url[len(prefix) - 1:] if host and url.lower().startswith(prefix.lower()) else ""
            if path not in _PATHS[mode]:
                raise LpacError("o lpac tentou acessar um endereço não permitido")
            headers = {}
            for item in payload.get("headers") or []:
                key, sep, value = str(item).partition(":")
                if sep and key.strip().lower() in ("user-agent", "x-admin-protocol", "content-type"):
                    headers[key.strip()] = value.strip()
            step = path.rsplit("/", 1)[-1]
            code, body = _https_post(host, path, bytes.fromhex(str(payload.get("tx") or "")), headers, log)
            log(f"{host} {step}: HTTP {code} ({len(body)} bytes)")
            on_http(step, code, body)
            return {"rcode": code, "rx": body.hex()}
        except Exception as exc:
            problem = problem or f"falha ao falar com a operadora: {exc}"
            return {"rcode": 500, "rx": ""}

    try:
        assert proc.stdin and proc.stdout
        for line in proc.stdout:
            try:
                msg = json.loads(line)
            except ValueError:
                continue
            if not isinstance(msg, dict):
                continue
            kind, payload = msg.get("type"), msg.get("payload") or {}
            if kind == "lpa":
                final = payload
                break
            if kind == "apdu":
                reply = {"type": "apdu", "payload": answer(payload)}
            elif kind == "http":
                reply = {"type": "http", "payload": answer_http(payload)}
            elif kind == "progress" and payload.get("message") == "preview":
                # O lpac lê UM caractere; uma quebra de linha aqui viraria a próxima resposta JSON.
                proc.stdin.write("y" if on_preview() else "n")
                proc.stdin.flush()
                continue
            elif kind == "progress":
                on_progress(str(payload.get("message") or ""), payload.get("data"))
                continue
            else:
                continue
            try:
                proc.stdin.write(json.dumps(reply) + "\n")
                proc.stdin.flush()
            except OSError:
                break
    finally:
        watchdog.cancel()
        if final is not None:
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                pass
        if proc.poll() is None:
            proc.kill()
        proc.wait()
        for stream in (proc.stdin, proc.stdout):
            try:
                stream.close()
            except OSError:
                pass
        if channel is not None:
            close_channel(channel)

    if final is None:
        why = f"não terminou em {timeout:.0f}s" if expired.is_set() else "encerrou sem resultado"
        raise LpacError(f"O lpac {why}" + (f": {problem}" if problem else ""))
    if final.get("code") != 0:
        # Sem os argumentos na mensagem: no download eles contêm o código de ativação.
        detail = ": ".join(str(x) for x in (final.get("message"), final.get("data")) if x)
        raise LpacError(f"lpac {args[0]} {args[1]}: {detail}" + (f" ({problem})" if problem else ""))
    return final.get("data")
