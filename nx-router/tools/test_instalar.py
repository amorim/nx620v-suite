"""Testes do instalar.py com GitHub e roteador simulados:  python tools/test_instalar.py"""
import argparse
import contextlib
import hashlib
import io
import re
import sys
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import instalar as ins  # noqa: E402

ELF = b"\x7fELF\x02\x01" + bytes(12) + b"\xb7\x00" + bytes(5000)


def release(version, pre=False, data=ELF, **extra):
    asset = {"name": ins.ASSET, "digest": "sha256:" + hashlib.sha256(data).hexdigest(),
             "browser_download_url": f"https://github.com/{ins.REPO}/releases/download/nx-router-v{version}/{ins.ASSET}"}
    return {"tag_name": f"nx-router-v{version}", "prerelease": pre, "html_url": "pagina", "assets": [{**asset, **extra}]}


class Fake:
    def __init__(self, version="", pin=True, running=True, fail="", model="aarch64\nmodem=1"):
        self.v, self.pin, self.running, self.fail, self.model, self.log, self.sent = version, pin, running, fail, model, [], b""

    def run(self, script, timeout=0):
        self.log.append(script)
        if script.startswith("uname"):
            return 0, "\n".join(filter(None, [self.model, self.v and f"existe=1\nversao={self.v}", self.v and self.running and "rodando=1",
                                              self.pin and "pin=1", "ubi0 300000 5000 240000 3% /data"]))
        if " install" in script and self.fail:
            return 1, self.fail
        return 0, "instalado 9"

    def upload(self, data, path):
        self.sent = data


def go(router, releases=None, answers=(), data=ELF, **args):
    a = argparse.Namespace(**{"versao": "", "arquivo": None, "sim": False, **args})
    out = io.StringIO()
    with mock.patch.object(ins, "latest", lambda w="": ins.choose(releases or [], w)), \
            mock.patch.object(ins, "fetch", lambda *_: data), mock.patch("builtins.input", side_effect=list(answers)), \
            mock.patch.object(ins.sys, "stdin", mock.Mock(isatty=lambda: True)), \
            mock.patch.object(ins.getpass, "getpass", lambda *_: "123456"), contextlib.redirect_stdout(out):
        ins.install(router, a, "10.0.0.1")
    return out.getvalue()


class Tests(unittest.TestCase):
    def test_reconhece_pin_salvo(self):
        # As chaves procuradas no config.json (pin legado ou pin_hash PBKDF2) precisam bater com store.go.
        store = (Path(__file__).resolve().parents[1] / "store.go").read_text(encoding="utf-8")
        key = re.search(r'PIN\s+string\s+`json:"([^",]+)', store)[1]
        key_hash = re.search(r'PINHash\s+string\s+`json:"([^",]+)', store)[1]
        r = Fake("1.2.3-1")
        ins.installed(r)
        self.assertIn(f'"({key}|{key_hash})": *', r.log[0])

    def test_escolha(self):
        rs = [release("1.2.9-1"), release("1.2.10-1", pre=True), release("1.2.10-2", digest=None), {"tag_name": "v9.9.9", "assets": []},
              release("1.3.0-1", browser_download_url="https://example.com/x"), {**release("2.0.0-1"), "draft": True}]
        self.assertEqual(ins.choose(rs)["version"], "1.2.10-1")
        self.assertEqual(ins.choose(rs, "1.2.9-1")["version"], "1.2.9-1")
        for bad in ("9.9.9-9", "1.2.9"):
            self.assertRaises(ins.Failure, ins.choose, rs, bad)
        self.assertRaises(ins.Failure, ins.choose, [])

    def test_atualiza_com_aviso(self):
        r = Fake("1.2.3-1")
        out = go(r, [release("1.2.4-1", pre=True)], ["s"])
        self.assertIn("NÃO OFICIAL", out)
        self.assertEqual(r.sent, ELF)
        self.assertTrue(any(".new install" in x for x in r.log))

    def test_recusa_nao_muda_nada(self):
        r = Fake("1.2.3-1")
        self.assertIn("Nada foi alterado", go(r, [release("1.2.4-1")], [""]))
        self.assertEqual((r.sent, len(r.log)), (b"", 1))

    def test_ja_atualizado(self):
        r = Fake("1.2.4-1")
        self.assertIn("Já está", go(r, [release("1.2.4-1")]))
        self.assertEqual(len(r.log), 1)

    def test_primeira_vez_pin_opcional(self):
        r = Fake(pin=False)
        out = go(r, [release("1.2.4-1")], ["s"])
        self.assertTrue(any(".new install" in x for x in r.log))
        self.assertIn("PIN é opcional", out)
        self.assertIn("https://10.0.0.1:8620", out)

    def test_falhas(self):
        with self.assertRaisesRegex(ins.Failure, "não confere"):
            go(Fake(), [release("1.2.4-1")], ["s"], data=ELF + b"x")
        with self.assertRaisesRegex(ins.Failure, "processador"):
            go(Fake(), [release("1.2.4-1", data=b"MZ" + bytes(99))], ["s"], data=b"MZ" + bytes(99))
        with self.assertRaisesRegex(ins.Failure, "não parece"):
            go(Fake(model="mips"), [release("1.2.4-1")], ["s"])
        r = Fake("1.2.3-1", fail="a anterior voltou")
        with self.assertRaisesRegex(ins.Failure, "a anterior voltou"):
            go(r, [release("1.2.4-1")], ["s"])
        self.assertIn("rm -f", r.log[-1])


if __name__ == "__main__":
    unittest.main()
