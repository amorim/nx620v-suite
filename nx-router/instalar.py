#!/usr/bin/env python3
"""Instala ou atualiza o nx-router no NX620v, por SSH. Precisa só do Python 3.9+ e do programa ssh.

    python nx-router/instalar.py                 instala ou atualiza com a última versão publicada
    python nx-router/instalar.py status          mostra a versão instalada e a disponível
    python nx-router/instalar.py iniciar|parar|pin|voltar|remover
    python nx-router/instalar.py --versao 1.2.3-1
    python nx-router/instalar.py --arquivo nx-router/dist/nx-router

O IP e a senha são pedidos na hora. Também podem vir de NX620V_HOST e NX620V_ADMIN_PASS, no ambiente
ou no arquivo .env do projeto. A senha não é salva por este script.
"""
from __future__ import annotations

import argparse
import base64
import getpass
import hashlib
import json
import os
import re
import shlex
import sys
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Tuple

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "cli"))

REPO = "diogosilvan/nx620v-suite"
ASSET = "nx-router-linux-arm64"
TAG = re.compile(r"nx-router-v(\d+)\.(\d+)\.(\d+)-(\d+)")
DIR = "/data/nx-router"
BIN = f"{DIR}/nx-router"
MAX_SIZE = 64 << 20

WARNING = """
======================================================================
  AVISO: PROGRAMA EXPERIMENTAL E NÃO OFICIAL. USE POR SUA CONTA E RISCO.

  Sem garantia de nenhum tipo. Os autores não se responsabilizam por
  danos, perda de garantia, bloqueio de linha, perda de perfis de eSIM,
  falta de internet ou aparelho inutilizado.
  Sem vínculo com a TP-Link, Quectel, MediaTek ou operadoras.
======================================================================
"""


class Failure(Exception):
    pass


# ---- versões publicadas ----
def version_key(tag: str) -> Optional[Tuple[int, ...]]:
    m = TAG.fullmatch(tag or "")
    return tuple(map(int, m.groups())) if m else None


def fetch(url: str, limit: int, progress: Callable[[int, int], None] = lambda a, b: None) -> bytes:
    req = urllib.request.Request(url, headers={"User-Agent": "nx-router-instalador", "Accept": "*/*"})
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            total, out = int(r.headers.get("Content-Length") or 0), bytearray()
            while chunk := r.read(1 << 16):
                out += chunk
                if len(out) > limit:
                    raise Failure("o arquivo é maior do que o esperado")
                progress(len(out), total)
            return bytes(out)
    except urllib.error.HTTPError as exc:
        if exc.code in (403, 429):
            raise Failure("o GitHub limitou as consultas; tente mais tarde ou use --arquivo") from exc
        raise Failure(f"o GitHub respondeu HTTP {exc.code}") from exc
    except (urllib.error.URLError, TimeoutError, ConnectionError) as exc:
        raise Failure(f"sem acesso ao GitHub ({getattr(exc, 'reason', exc)}); use --arquivo") from exc


def choose(releases: List[Dict[str, Any]], wanted: str = "") -> Dict[str, Any]:
    """Maior versão do nx-router que tenha o binário e o SHA-256 informado pelo GitHub."""
    found = []
    for r in releases:
        key = version_key(r.get("tag_name", ""))
        if not key or r.get("draft") or (wanted and r["tag_name"] != f"nx-router-v{wanted}"):
            continue
        for a in r.get("assets", []):
            digest, url = str(a.get("digest") or ""), str(a.get("browser_download_url") or "")
            if (a.get("name") == ASSET and re.fullmatch(r"sha256:[0-9a-f]{64}", digest)
                    and url.startswith(f"https://github.com/{REPO}/releases/download/")):
                found.append((key, {"version": r["tag_name"][len("nx-router-v"):], "pre": bool(r.get("prerelease")),
                                    "url": url, "sha256": digest[7:], "page": r.get("html_url", "")}))
    if not found:
        raise Failure(f"a versão {wanted} não foi encontrada" if wanted else "nenhuma versão publicada foi encontrada")
    return max(found, key=lambda x: x[0])[1]


def latest(wanted: str = "") -> Dict[str, Any]:
    raw = fetch(f"https://api.github.com/repos/{REPO}/releases?per_page=100", 8 << 20)
    return choose(json.loads(raw), wanted)


def check_elf(data: bytes) -> None:
    # ELF de 64 bits, little-endian, para AArch64 (0xB7)
    if data[:6] != b"\x7fELF\x02\x01" or data[18:20] != b"\xb7\x00":
        raise Failure("esse arquivo não é um programa para o processador do NX620v")


# ---- roteador ----
class Router:
    def __init__(self, host: str, password: str):
        from modem_at import RG500LModem
        from tplink_api import TPLinkGDPRClient
        api = TPLinkGDPRClient(host=host)
        api.configure(password=password, username="admin")
        self.modem = RG500LModem(host=host, ssh_password=password, api_client=api)

    def run(self, script: str, timeout: float = 90) -> Tuple[int, str]:
        """Executa no roteador e devolve (código de saída, saída)."""
        out = self.modem.run_shell(["export PATH=/sbin:/usr/sbin:/bin:/usr/bin", "echo __NX_INI__", "(",
                                    script, ") 2>&1 </dev/null", "echo __NX_FIM_$?__"], timeout=timeout)
        m = re.search(r"__NX_INI__\r?\n(.*?)__NX_FIM_(\d+)__", out, re.S)
        # O cliente liga o SSH e repete o comando se a conexão falhar. Isso só serve para a primeira:
        # repetir uma troca pela metade seria pior do que parar com erro.
        self.modem.api_client = None
        if not m:
            raise Failure("a conexão com o roteador caiu no meio do comando")
        return int(m[2]), m[1].replace("\r", "").strip()

    def upload(self, data: bytes, path: str) -> None:
        text = base64.encodebytes(data).decode("ascii")
        script = f"openssl enc -d -base64 > {path} <<'NXEOF'\n{text}NXEOF\nopenssl dgst -sha256 {path}"
        _, out = self.run(script, timeout=300)
        if hashlib.sha256(data).hexdigest() not in out:
            self.run(f"rm -f {path}")
            raise Failure("o arquivo chegou incompleto ao roteador; nada foi trocado")


def installed(r: Router) -> Dict[str, Any]:
    _, out = r.run(f"""uname -m
[ -x /usr/sbin/mobile_cli ] && echo modem=1
[ -x {BIN} ] && echo existe=1
[ -x {BIN} ] && echo "versao=$({BIN} version 2>/dev/null)"
{BIN} status >/dev/null 2>&1 && echo rodando=1
[ -f {BIN}.old ] && echo anterior=1
grep -Eq '"(pin|pin_hash)": *"[^"]' {DIR}/config.json 2>/dev/null && echo pin=1
df -P /data | tail -n 1""")
    if "aarch64" not in out or "modem=1" not in out:
        raise Failure("esse aparelho não parece ser um NX620v")
    version = re.search(r"^versao=(\d[\w.-]*)$", out, re.M)
    free = re.search(r"\s\d+\s+\d+\s+(\d+)\s+\d+%\s+/data\s*$", out)
    return {"exists": "existe=1" in out, "version": version[1] if version else "", "running": "rodando=1" in out,
            "old": "anterior=1" in out, "pin": "pin=1" in out, "free_kb": int(free[1]) if free else 0}


def describe(s: Dict[str, Any]) -> str:
    if not s["exists"]:
        return "não instalado"
    return f"{s['version'] or 'anterior à 1.2.3-1'} ({'rodando' if s['running'] else 'parado'})"


# ---- comandos ----
def ask(question: str, yes: bool) -> bool:
    return yes or input(f"{question} [s/N] ").strip().lower() in ("s", "sim")


def bar(done: int, total: int) -> None:
    if total and sys.stdout.isatty():
        print(f"\rBaixando… {100 * done // total}%", end="", flush=True)


def set_pin(r: Router) -> None:
    if not sys.stdin.isatty():
        raise Failure("falta definir o PIN; rode: python nx-router/instalar.py pin")
    print("\nCrie o PIN do painel (mínimo de 6 caracteres). Ele dá acesso total ao roteador.")
    while True:
        pin = getpass.getpass("PIN: ").strip()
        if len(pin) >= 6 and pin.isprintable() and pin == getpass.getpass("Repita: ").strip():
            break
        print("Os PINs não conferem ou são curtos demais. Tente de novo.")
    code, out = r.run(f"printf '%s\\n' {shlex.quote(pin)} | {BIN} set-pin")
    if code:
        raise Failure(out)


def install(r: Router, a: argparse.Namespace, host: str) -> None:
    now = installed(r)
    print("No roteador:", describe(now))
    if a.arquivo:
        data, name, pre = Path(a.arquivo).read_bytes(), "arquivo local", True
        check_elf(data)
    else:
        rel = latest(a.versao)
        name, pre = rel["version"], rel["pre"]
        print(f"Disponível:  {name}{' (experimental)' if pre else ''}  {rel['page']}")
        if now["version"] == name and not a.versao:
            print("Já está na última versão.")
            if now["running"]:
                return
            if not now["pin"]:
                set_pin(r)
            return simple(r, "start", host)
    print(WARNING)
    if not ask(f"Aceita os riscos e quer instalar ({name})?", a.sim):
        print("Nada foi alterado.")
        return
    if not a.arquivo:
        print("Baixando…")
        data = fetch(rel["url"], MAX_SIZE, bar)
        print()
        if hashlib.sha256(data).hexdigest() != rel["sha256"]:
            raise Failure("o arquivo baixado não confere com o publicado; nada foi trocado")
        check_elf(data)
        print("Integridade conferida.")
    if now["free_kb"] * 1024 < len(data) + (8 << 20):
        raise Failure("não há espaço suficiente em /data")
    print("Enviando ao roteador…")
    r.run(f"mkdir -p {DIR} && chmod 700 {DIR}")
    r.upload(data, f"{BIN}.new")
    code, out = r.run(f"chmod 755 {BIN}.new && {BIN}.new version && {BIN}.new install", timeout=150)
    if code:
        r.run(f"rm -f {BIN}.new")
        raise Failure(out)
    print(out.splitlines()[-1] if out else "")
    if not now["pin"]:
        print("Dica: o PIN é opcional — configure pelo assistente no navegador ou via `python nx-router/instalar.py pin`.")
    print(f"Pronto. Abra https://{host}:8620 (ou http://{host}:8620)")


def simple(r: Router, command: str, host: str = "") -> None:
    code, out = r.run(f"[ -x {BIN} ] || {{ echo 'o nx-router não está instalado'; exit 1; }}; {BIN} {command}", timeout=150)
    if code:
        raise Failure(out)
    print(out)
    if host:
        print(f"Abra http://{host}:8620")


def remove(r: Router, a: argparse.Namespace) -> None:
    if not installed(r)["exists"]:
        print("O nx-router não está instalado.")
        return
    if not ask(f"Apagar o nx-router e as configurações dele ({DIR}) do roteador?", a.sim):
        print("Nada foi apagado.")
        return
    code, out = r.run(f"{BIN} stop; {BIN} status >/dev/null 2>&1 && exit 1; rm -rf {DIR} /tmp/nx-router.log /tmp/nx-router.lock /tmp/nx-router-sessions")
    if code:
        raise Failure(f"o painel não parou; nada foi apagado ({out})")
    print("Removido. Ajustes já feitos no modem ou no Wi-Fi não são desfeitos.")


def settings() -> Dict[str, str]:
    env: Dict[str, str] = {}
    f = ROOT / ".env"
    if f.is_file():
        for ln in f.read_text(encoding="utf-8-sig").splitlines():
            k, sep, v = ln.strip().partition("=")
            if sep and not k.startswith("#"):
                v = v.strip()
                env[k.strip()] = v[1:-1] if len(v) > 1 and v[0] == v[-1] and v[0] in "'\"" else v
    return {**env, **os.environ}


def main() -> int:
    for s in (sys.stdout, sys.stderr):
        s.reconfigure(encoding="utf-8", errors="replace")
    p = argparse.ArgumentParser(description="Instala ou atualiza o nx-router no NX620v.")
    p.add_argument("comando", nargs="?", default="instalar",
                   choices=["instalar", "status", "iniciar", "parar", "pin", "voltar", "remover"])
    p.add_argument("--host", help="IP do roteador")
    p.add_argument("--versao", default="", help="instala uma versão específica, como 1.2.3-1")
    p.add_argument("--arquivo", help="usa um binário do seu computador, sem baixar")
    p.add_argument("--sim", action="store_true", help="aceita o aviso e responde sim às perguntas")
    a = p.parse_args()
    env = settings()
    try:
        host = a.host or env.get("NX620V_HOST") or input("IP do roteador [192.168.1.1]: ").strip() or "192.168.1.1"
        password = env.get("NX620V_ADMIN_PASS") or getpass.getpass(f"Senha de administrador de {host}: ")
        r = Router(host, password)
        if a.comando == "instalar":
            install(r, a, host)
        elif a.comando == "status":
            now = installed(r)
            print("No roteador:", describe(now))
            rel = latest()
            print(f"Disponível:  {rel['version']}{' (experimental)' if rel['pre'] else ''}")
        elif a.comando == "pin":
            set_pin(r)
            print("PIN trocado. Se o painel estiver rodando, use parar e iniciar.")
        elif a.comando == "remover":
            remove(r, a)
        else:
            simple(r, {"iniciar": "start", "parar": "stop", "voltar": "rollback"}[a.comando],
                   "" if a.comando == "parar" else host)
        return 0
    except (KeyboardInterrupt, EOFError):
        print("\nCancelado.")
        return 130
    except Exception as exc:  # erros de rede, SSH e do roteador viram uma linha legível
        print(f"\nErro: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
