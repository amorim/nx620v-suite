"""
Gestão de eSIM (eUICC) do NX620v por comandos AT.

O modem do NX620v expõe o gerenciador de perfis (ISD-R) por AT+CCHO/AT+CGLA
(o AT+CSIM para SELECT por AID é recusado neste modem). Este serviço abre o
canal lógico, envia comandos ES10b/ES10c (GET EID, memória, lista de perfis,
enable, delete) e fecha o canal. Sem lpac: cobre leitura, troca e exclusão. Download de perfil novo
(ES9+) não entra aqui — exigiria o lpac.
"""

from __future__ import annotations

import re
import threading
import time
from typing import Any, Dict, List, Optional, Tuple

from .ssh_session import PersistentSSHBridge

# AIDs do ISD-R (gerenciador de perfis). O padrão GSMA primeiro; variações de alguns cartões a seguir.
ISDR_AIDS = [
    "A0000005591010FFFFFFFF8900000100",  # GSMA padrão
    "A0000005591010FFFFFFFF8900050500",  # variação (ex.: 5ber)
    "A0000005591010000000008900000300",  # variação (ex.: eSIM.me)
]

PROFILE_STATE = {0: "desativado", 1: "ativo"}
PROFILE_CLASS = {0: "teste", 1: "provisionamento", 2: "operacional"}


def _parse_tlvs(b: bytes) -> List[Tuple[int, bytes]]:
    """BER-TLV simples: suporta tag de 1-2 bytes e comprimento curto/longo."""
    out: List[Tuple[int, bytes]] = []
    i = 0
    n = len(b)
    while i < n:
        tag = b[i]
        i += 1
        if (tag & 0x1F) == 0x1F:  # tag de 2 bytes
            if i >= n:
                break
            tag = (tag << 8) | b[i]
            i += 1
        if i >= n:
            break
        length = b[i]
        i += 1
        if length & 0x80:
            k = length & 0x7F
            length = int.from_bytes(b[i:i + k], "big")
            i += k
        out.append((tag, b[i:i + length]))
        i += length
    return out


def _find_tag(b: bytes, tag: int) -> Optional[bytes]:
    for t, v in _parse_tlvs(b):
        if t == tag:
            return v
        r = _find_tag(v, tag)
        if r is not None:
            return r
    return None


def _der_len(n: int) -> bytes:
    if n < 0x80:
        return bytes([n])
    body = n.to_bytes((n.bit_length() + 7) // 8, "big")
    return bytes([0x80 | len(body)]) + body


def _iccid_digits(raw: bytes) -> str:
    """ICCID vem em BCD com nibbles trocados; devolve os dígitos legíveis."""
    s = "".join(f"{y & 0x0F:X}{y >> 4:X}" for y in raw)
    return s.rstrip("F")


class EsimError(RuntimeError):
    pass


class EsimService:
    def __init__(self, ssh: PersistentSSHBridge):
        self.ssh = ssh
        self._lock = threading.RLock()
        self.busy = False  # lido pelo poller de telemetria para não intercalar AT

    # ---- camada AT ----
    def _at(self, cmd: str, timeout: float = 20.0) -> str:
        return self.ssh.at(cmd, timeout=timeout)

    def _open_channel(self) -> Tuple[int, str]:
        last = ""
        for aid in ISDR_AIDS:
            raw = self._at(f'AT+CCHO="{aid}"')
            m = re.search(r"\+CCHO:\s*(\d+)", raw) or re.search(r"(?m)^\s*(\d+)\s*$", raw)
            if m:
                return int(m.group(1)), aid
            last = raw.strip()
        raise EsimError(
            f"Nenhum gerenciador de eSIM (ISD-R) respondeu. O chip pode não ser eSIM. Última resposta: {last[:80]}"
        )

    def _close_channel(self, ch: int) -> None:
        try:
            self._at(f"AT+CCHC={ch}")
        except Exception:
            pass

    def _transmit(self, ch: int, apdu_hex: str) -> str:
        """Envia um APDU por AT+CGLA, tratando 61xx (GET RESPONSE) e 6Cxx. Devolve hex com SW."""
        cla = 0x80 | ch
        acc = ""
        apdu = apdu_hex.upper()
        for _ in range(64):
            raw = self._at(f'AT+CGLA={ch},{len(apdu)},"{apdu}"')
            m = re.search(r'\+CGLA:\s*(\d+)\s*,\s*"?([0-9A-Fa-f]*)', raw)
            if not m:
                raise EsimError(f"AT+CGLA sem resposta válida: {raw.strip()[:80]}")
            out = m.group(2).upper()
            if len(out) < 4:
                raise EsimError("resposta APDU curta demais")
            sw, body = out[-4:], out[:-4]
            if sw[:2] == "61":  # mais dados disponíveis
                acc += body
                apdu = f"{cla:02X}C00000{sw[2:]}"
            elif sw[:2] == "6C":  # Le errado: repete com o tamanho indicado
                apdu = apdu[:8] + sw[2:]
            else:
                return acc + body + sw
        raise EsimError("GET RESPONSE em excesso")

    # ---- leitura ----
    def _read_eid(self, ch: int) -> str:
        cla = 0x80 | ch
        out = self._transmit(ch, f"{cla:02X}E2910006BF3E035C015A")
        if out[-4:] != "9000":
            return ""
        v = _find_tag(bytes.fromhex(out[:-4]), 0x5A)
        return v.hex().upper() if v else ""

    def _read_profiles(self, ch: int) -> List[Dict[str, Any]]:
        cla = 0x80 | ch
        out = self._transmit(ch, f"{cla:02X}E2910003BF2D00")
        if out[-4:] != "9000":
            raise EsimError(f"lista de perfis retornou SW {out[-4:]}")
        data = bytes.fromhex(out[:-4])

        def walk(b: bytes):
            for t, v in _parse_tlvs(b):
                if t in (0xBF2D, 0xA0):
                    yield from walk(v)
                elif t == 0xE3:
                    yield v

        profiles: List[Dict[str, Any]] = []
        for prof in walk(data):
            f = {t: v for t, v in _parse_tlvs(prof)}
            raw_iccid = f.get(0x5A, b"")
            state = f.get(0x9F70, b"\xff")
            cls = f.get(0x95, b"\xff")
            profiles.append({
                "iccid": _iccid_digits(raw_iccid),
                "iccid_raw": raw_iccid.hex().upper(),
                "state": PROFILE_STATE.get(state[0] if state else 255, "?"),
                "active": bool(state and state[0] == 1),
                "class": PROFILE_CLASS.get(cls[0] if cls else 255, "?"),
                "provider": f.get(0x91, b"").decode("latin1", "replace").strip(),
                "name": f.get(0x92, b"").decode("latin1", "replace").strip(),
                "nickname": f.get(0x90, b"").decode("latin1", "replace").strip(),
            })
        return profiles

    def _read_memory(self, ch: int) -> Optional[Dict[str, int]]:
        """Memória livre em bytes (EUICCInfo2, extCardResource). O chip não informa o total."""
        cla = 0x80 | ch
        try:
            out = self._transmit(ch, f"{cla:02X}E2910003BF2200")
            if out[-4:] != "9000":
                return None
            info = _find_tag(bytes.fromhex(out[:-4]), 0xBF22) or b""
            # Só no nível de cima: as tags 81/82/83 se repetem dentro do 84.
            ext = dict(_parse_tlvs(info)).get(0x84)
            res = dict(_parse_tlvs(ext)) if ext else {}
            if 0x82 not in res:
                return None
            return {
                "free_nvm": int.from_bytes(res[0x82], "big"),
                "free_ram": int.from_bytes(res.get(0x83, b""), "big"),
            }
        except (EsimError, ValueError):
            return None  # informação extra: não impede a leitura dos perfis

    def read_info(self) -> Dict[str, Any]:
        with self._lock:
            self.busy = True
            ch = None
            try:
                ch, aid = self._open_channel()
                eid = self._read_eid(ch)
                profiles = self._read_profiles(ch)
                return {"eid": eid, "aid": aid, "profiles": profiles, "count": len(profiles),
                        "memory": self._read_memory(ch)}
            finally:
                if ch is not None:
                    self._close_channel(ch)
                self.busy = False

    # ---- troca de perfil (enable) ----
    def _build_enable(self, ch: int, raw_iccid: bytes, refresh: int) -> str:
        # EnableProfileRequest (BF31): profileIdentifier é um CHOICE com tag explícito [0] = A0,
        # que envolve o ICCID (5A). Sem o A0 o eUICC recusa com resultado 0x7F (erro indefinido).
        pid = bytes([0x5A, len(raw_iccid)]) + raw_iccid
        a0 = bytes([0xA0, len(pid)]) + pid
        inner = a0 + bytes([0x81, 0x01, refresh & 1])
        data = bytes([0xBF, 0x31]) + _der_len(len(inner)) + inner
        apdu = bytes([0x80 | ch, 0xE2, 0x91, 0x00, len(data)]) + data
        return apdu.hex().upper()

    ENABLE_RESULT = {
        0: "ok", 1: "ICCID/AID não encontrado", 2: "perfil não estava desativado",
        3: "proibido por regra de política", 4: "reativação do mesmo perfil não permitida",
        5: "cartão ocupado (CAT)", 127: "erro indefinido no eUICC",
    }

    def enable(self, iccid: str, reset: str = "cfun4") -> Dict[str, Any]:
        """Ativa o perfil pelo ICCID. Desativa o atual. Depois reinicia o modem e confere."""
        want = re.sub(r"\D", "", iccid)
        if len(want) < 10:
            raise EsimError("ICCID inválido")
        log: List[str] = []
        with self._lock:
            self.busy = True
            try:
                ch = None
                try:
                    ch, _ = self._open_channel()
                    target = None
                    for p in self._read_profiles(ch):
                        if p["iccid"] == want or p["iccid"].startswith(want) or want.startswith(p["iccid"]):
                            target = p
                            break
                    if not target:
                        raise EsimError("perfil com esse ICCID não está no chip")
                    if target["active"]:
                        return {"ok": True, "already_active": True, "iccid": target["iccid"], "log": ["Perfil já estava ativo."]}
                    raw_iccid = bytes.fromhex(target["iccid_raw"])
                    out = self._transmit(ch, self._build_enable(ch, raw_iccid, refresh=0))
                    if out[-4:] != "9000":
                        raise EsimError(f"comando enable retornou SW {out[-4:]}")
                    res = _find_tag(bytes.fromhex(out[:-4]), 0x80)
                    code = res[0] if res else 0xFF
                    if code != 0:
                        raise EsimError(f"eUICC recusou a troca: {self.ENABLE_RESULT.get(code, code)}")
                    log.append(f"Perfil {target['iccid']} ({target['provider']}) ativado no chip.")
                finally:
                    if ch is not None:
                        self._close_channel(ch)
                # Reinicia o modem para reler o SIM (o painel fala por LAN, não cai com isto)
                try:
                    seq = {"cfun0": [("AT+CFUN=0", 10), ("AT+CFUN=1", 0)],
                           "cfun4": [("AT+CFUN=4", 4), ("AT+CFUN=1", 0)],
                           "cfun11": [("AT+CFUN=1,1", 20)]}.get(reset, [("AT+CFUN=4", 4), ("AT+CFUN=1", 0)])
                    log.append("Reiniciando o modem para carregar o perfil novo...")
                    for cmd, wait in seq:
                        self._at(cmd, timeout=30.0)
                        if wait:
                            time.sleep(wait)
                except Exception as exc:
                    log.append(f"Aviso no reset do modem: {exc}")
            finally:
                self.busy = False
        # Verifica fora do lock, dando tempo ao modem
        verified, modem_iccid = self._verify(want)
        log.append("Modem agora usa o perfil novo." if verified
                   else "Modem ainda não confirmou o ICCID novo; pode levar alguns segundos ou exigir reset mais forte.")
        return {"ok": True, "verified": verified, "iccid": want, "modem_iccid": modem_iccid, "log": log}

    # ---- exclusão de perfil (delete) ----
    @staticmethod
    def _build_delete(ch: int, raw_iccid: bytes) -> str:
        # DeleteProfileRequest (BF33) é o próprio CHOICE: o ICCID (5A) vai direto, sem o A0 do enable.
        pid = bytes([0x5A, len(raw_iccid)]) + raw_iccid
        data = bytes([0xBF, 0x33]) + _der_len(len(pid)) + pid
        return (bytes([0x80 | ch, 0xE2, 0x91, 0x00, len(data)]) + data).hex().upper()

    DELETE_RESULT = {
        1: "ICCID/AID não encontrado", 2: "o perfil não está desativado",
        3: "proibido por regra de política do perfil", 127: "erro indefinido no eUICC",
    }

    def delete(self, iccid: str, confirm: str) -> Dict[str, Any]:
        """Apaga um perfil desativado, de forma definitiva. `confirm` = 4 últimos dígitos do ICCID."""
        want = iccid.strip()
        if not re.fullmatch(r"\d{18,20}", want):
            raise EsimError("ICCID inválido: informe o número completo")
        if confirm.strip() != want[-4:]:
            raise EsimError("Confirmação não confere com os 4 últimos dígitos do ICCID")
        with self._lock:
            self.busy = True
            ch = None
            try:
                ch, _ = self._open_channel()
                # Aqui a comparação é exata, de propósito: nada de prefixo ao apagar.
                found = [p for p in self._read_profiles(ch) if p["iccid"] == want]
                if len(found) != 1:
                    raise EsimError("perfil com esse ICCID não está no chip")
                target = found[0]
                if target["state"] != PROFILE_STATE[0]:
                    raise EsimError("Só dá para apagar um perfil desativado. Ative outro perfil antes.")
                before = self._read_memory(ch)
                problem = ""
                try:
                    out = self._transmit(ch, self._build_delete(ch, bytes.fromhex(target["iccid_raw"])))
                    if out[-4:] != "9000":
                        problem = f"comando delete retornou SW {out[-4:]}"
                    else:
                        res = _find_tag(bytes.fromhex(out[:-4]), 0x80)
                        code = res[0] if res else 0xFF
                        if code != 0:
                            problem = f"eUICC recusou a exclusão: {self.DELETE_RESULT.get(code, code)}"
                except Exception as exc:
                    problem = f"sem resposta do chip: {exc}"
                # A lista do chip decide. O SSH pode ter caído depois de o chip já ter apagado.
                try:
                    self._close_channel(ch)
                    ch = None
                    ch, _ = self._open_channel()
                    remaining = self._read_profiles(ch)
                except Exception as exc:
                    raise EsimError(
                        f"Resultado incerto, releia o eSIM antes de tentar de novo ({problem or exc})"
                    ) from exc
                if any(p["iccid"] == want for p in remaining):
                    raise EsimError(problem or "O chip respondeu OK, mas o perfil continua na lista")
                after = self._read_memory(ch)
                freed = after["free_nvm"] - before["free_nvm"] if before and after else None
                return {"ok": True, "iccid": want, "provider": target["provider"],
                        "memory": after, "freed": freed, "count": len(remaining)}
            finally:
                if ch is not None:
                    self._close_channel(ch)
                self.busy = False

    def _verify(self, want: str, tries: int = 10) -> Tuple[bool, str]:
        cur = ""
        for _ in range(tries):
            time.sleep(4)
            try:
                raw = self._at("AT+ICCID")
            except Exception:
                continue
            m = re.search(r"(\d{18,22})", raw)
            cur = m.group(1) if m else cur
            if cur:
                a, b = cur.rstrip("F"), want.rstrip("F")
                if a == b or a.startswith(b) or b.startswith(a):
                    return True, cur
        return False, cur
