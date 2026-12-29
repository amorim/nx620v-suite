"""Gera THIRD_PARTY_LICENSES.txt com os avisos de tudo o que vai no binário.

Uso, em nx-router (com web/frontend/node_modules instalado e o módulo Go baixado):
    python tools/gen_licenses.py
O executável do Go vem do PATH ou da variável GO.
"""
import json
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
FRONT = ROOT.parent / "web" / "frontend"
GO = os.environ.get("GO", "go")
# Só usados para montar a página; o código deles não vai no resultado.
BUILD_ONLY = {"@emotion/babel-plugin", "typescript"}


def notices(folder: Path) -> str:
    files = sorted(f for f in folder.iterdir()
                   if f.is_file() and f.name.upper().startswith(("LICENSE", "LICENCE", "NOTICE", "COPYING")))
    return "\n\n".join(f.read_text(encoding="utf-8", errors="replace").replace("\r\n", "\n").strip() for f in files)


def npm():
    lock = json.loads((FRONT / "package-lock.json").read_text(encoding="utf-8"))["packages"]
    seen, todo = set(), [("", n) for n in lock[""]["dependencies"]]
    while todo:
        parent, name = todo.pop()
        if name in BUILD_ONLY or name.startswith("@types/"):
            continue
        base = parent  # mesma busca do Node: a cópia aninhada vence a da raiz
        while True:
            key = f"{base}/node_modules/{name}" if base else f"node_modules/{name}"
            if key in lock or not base:
                break
            base = base.rpartition("/node_modules/")[0]
        if key in seen or key not in lock:
            continue
        seen.add(key)
        todo += [(key, d) for d in lock[key].get("dependencies", {})]
    for key in sorted(seen):
        folder = FRONT / key
        meta = json.loads((folder / "package.json").read_text(encoding="utf-8"))
        if meta["version"] != lock[key]["version"]:
            sys.exit(f"{key}: instalada {meta['version']}, esperada {lock[key]['version']}; rode npm ci")
        yield f"{meta['name']} {meta['version']}", lock[key].get("license", "?"), notices(folder), meta


def go():
    env = dict(os.environ, GOOS="linux", GOARCH="arm64", CGO_ENABLED="0")
    run = lambda *a: subprocess.run([GO, *a], cwd=ROOT, env=env, check=True, capture_output=True, text=True).stdout
    yield f"Go {run('env', 'GOVERSION').strip()} (biblioteca padrão)", "BSD-3-Clause", notices(Path(run("env", "GOROOT").strip())), {}
    mods = set(run("list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}{{end}}{{end}}", ".").split("\n"))
    for m in sorted(filter(None, mods)):
        name, folder = m.split("|")
        yield name, "MIT", notices(Path(folder)), {}


groups, missing = {}, []
items = [*go(), *npm()]
for name, kind, text, meta in items:
    if not text:
        author = meta.get("author") or ""
        author = author if isinstance(author, str) else author.get("name", "")
        missing.append(f"{name} ({kind}) {author}".strip())
        continue
    groups.setdefault(text, []).append(f"{name} ({kind})")
out = ["Componentes de terceiros incluídos no binário nx-router",
       "O nx-router em si é distribuído sob a GNU GPL 3.0 (arquivo LICENSE).", "",
       *[f"- {n} ({k})" for n, k, _, _ in items]]
if missing:
    out += ["", "Pacotes que declaram a licença, mas não trazem o texto dela:", *[f"- {m}" for m in missing]]
for text, names in groups.items():
    out += ["", "=" * 78, *names, "=" * 78, "", text]
(ROOT / "THIRD_PARTY_LICENSES.txt").write_text("\n".join(out) + "\n", encoding="utf-8", newline="\n")
print(len(items), "componentes,", len(groups), "textos; sem texto:", missing)
