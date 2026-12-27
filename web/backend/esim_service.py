"""
Gestão de eSIM (eUICC) do NX620v por comandos AT.

O modem do NX620v expõe o gerenciador de perfis (ISD-R) por AT+CCHO/AT+CGLA
(o AT+CSIM para SELECT por AID é recusado neste modem). Este serviço abre o
canal lógico, envia comandos ES10b/ES10c (GET EID, memória, lista de perfis,
enable, delete) e fecha o canal. Baixar perfis e avisar a operadora passam pelo
lpac (lpac_bridge.py), sempre em uma tarefa em segundo plano por vez.
"""

from __future__ import annotations

import base64
import json
import re
import threading
import time
from contextlib import contextmanager
from typing import Any, Callable, Dict, Iterator, List, Optional, Tuple

from . import lpac_bridge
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


def _is_complete(b: bytes, tag: int) -> bool:
    """A resposta é um único TLV com essa tag e exatamente o tamanho declarado?"""
    items = _parse_tlvs(b)
    if len(items) != 1 or items[0][0] != tag:
        return False
    header = tag.to_bytes(2 if tag > 0xFF else 1, "big")
    # Reconstrói o cabeçalho: aceita comprimento em 1, 2 ou 3 bytes.
    first = b[len(header)]
    size = 1 + (first & 0x7F if first & 0x80 else 0)
    declared = first if size == 1 else int.from_bytes(b[len(header) + 1:len(header) + size], "big")
    return b.startswith(header) and len(b) == len(header) + size + declared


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


def _text(raw: bytes) -> str:
    """Textos do perfil são UTF-8; alguns cartões antigos gravam em Latin-1."""
    try:
        return raw.decode("utf-8").strip()
    except UnicodeDecodeError:
        return raw.decode("latin1").strip()


def _iccid_digits(raw: bytes) -> str:
    """ICCID vem em BCD com nibbles trocados; devolve os dígitos legíveis."""
    s = "".join(f"{y & 0x0F:X}{y >> 4:X}" for y in raw)
    return s.rstrip("F")


class EsimError(RuntimeError):
    pass


def parse_activation_code(code: str) -> Tuple[str, str, bool]:
    """LPA:1$servidor$matching-id[$oid[$1]] -> (servidor, matching id, exige código de confirmação).

    Feito aqui porque o lpac ignora campos vazios e perderia a marca de confirmação em `...$id$$1`.
    """
    text = (code or "").strip()
    if text[:4].upper() == "LPA:":
        text = text[4:]
    parts = text.split("$")
    if not 3 <= len(parts) <= 5 or parts[0] != "1":
        raise EsimError("Código de ativação inválido. O formato é LPA:1$servidor$código")
    host, matching = parts[1].strip(), parts[2].strip()
    if not lpac_bridge.valid_host(host):
        raise EsimError("O código de ativação tem um endereço de servidor inválido")
    if not re.fullmatch(r"[\x21-\x7e]{0,255}", matching):
        raise EsimError("O código de ativação tem caracteres inválidos")
    return host, matching, len(parts) == 5 and parts[4].strip() == "1"


# Etapas informadas pelo lpac -> (fase mostrada na página, % estimada)
DOWNLOAD_PHASES = {
    "es10b_get_euicc_challenge_and_info": ("connect", 3),
    "es9p_initiate_authentication": ("auth", 6),
    "es10b_authenticate_server": ("auth", 9),
    "es9p_authenticate_client": ("auth", 13),
    "es10b_prepare_download": ("fetch", 18),
    "es9p_get_bound_profile_package": ("fetch", 22),
    "es10b_load_bound_profile_package": ("install", 30),
    "es10b_cancel_session": ("cancel", 0),
}
PREVIEW_TIMEOUT = 300
INSTALL_HINTS = {
    "insufficient_memory": "memória insuficiente no chip",
    "iccid_already_exists": "esse perfil já está instalado no chip",
    "pe_processing_error": "o chip recusou um elemento do perfil",
    "interruption": "a transferência do perfil foi interrompida",
    "ppr": "o perfil tem regras que este chip não aceita",
}


class EsimService:
    # O RG500L-EU recusa (+CME ERROR: 100) linhas AT perto de 256 caracteres: AT+CGLA passou com
    # 115 bytes de APDU e falhou com 120. Com 100 bytes de dados por bloco sobra margem.
    MAX_BLOCK = 100

    def __init__(self, ssh: PersistentSSHBridge):
        self.ssh = ssh
        self._lock = threading.RLock()
        self._depth = 0
        self._job_lock = threading.Lock()
        self._job: Optional[Dict[str, Any]] = None
        self._job_thread: Optional[threading.Thread] = None
        self._decision = threading.Event()
        self._accepted = False

    @property
    def busy(self) -> bool:
        """Lido pelo poller de telemetria para não intercalar AT."""
        return self._depth > 0

    @contextmanager
    def _exclusive(self) -> Iterator[None]:
        """Uma operação de eSIM por vez; recusa na hora se houver tarefa em segundo plano."""
        job = self._job_thread
        if job and job.is_alive() and job is not threading.current_thread():
            raise EsimError("Há uma operação de eSIM em andamento; aguarde ela terminar")
        if not self._lock.acquire(timeout=60):
            raise EsimError("O eSIM está ocupado com outra operação")
        self._depth += 1
        try:
            yield
        finally:
            self._depth -= 1
            self._lock.release()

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

    def _transmit(self, ch: int, apdu_hex: str, timeout: float = 20.0) -> str:
        """Envia um APDU por AT+CGLA, tratando 61xx (GET RESPONSE) e 6Cxx. Devolve hex com SW."""
        cla = 0x80 | ch
        acc = ""
        apdu = apdu_hex.upper()
        for _ in range(64):
            raw = self._at(f'AT+CGLA={ch},{len(apdu)},"{apdu}"', timeout=timeout)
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
            elif sw[:2] == "6C" and len(apdu) == 10:  # Le errado: repete com o tamanho indicado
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
        # Um bloco perdido no meio da resposta faria perfis sumirem da lista, e a exclusão e o
        # download decidem o resultado por ela. Lista incompleta é relida e, se persistir, recusada.
        for _ in range(3):
            out = self._transmit(ch, f"{cla:02X}E2910003BF2D00")
            if out[-4:] != "9000":
                raise EsimError(f"lista de perfis retornou SW {out[-4:]}")
            data = bytes.fromhex(out[:-4])
            if _is_complete(data, 0xBF2D):
                break
        else:
            raise EsimError("O chip devolveu a lista de perfis incompleta; tente ler de novo")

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
                "provider": _text(f.get(0x91, b"")),
                "name": _text(f.get(0x92, b"")),
                "nickname": _text(f.get(0x90, b"")),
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
                "free_ram": int.from_bytes(res[0x83], "big") if 0x83 in res else None,
            }
        except (EsimError, ValueError):
            return None  # informação extra: não impede a leitura dos perfis

    def read_info(self) -> Dict[str, Any]:
        with self._exclusive():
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

    # ---- leitura pelo lpac ----
    def _open_aid(self, aid: str) -> int:
        if not re.fullmatch(r"[0-9A-F]{10,32}", aid):
            raise EsimError("AID inválido")
        raw = self._at(f'AT+CCHO="{aid}"')
        m = re.search(r"\+CCHO:\s*(\d+)", raw) or re.search(r"(?m)^\s*(\d+)\s*$", raw)
        if not m:
            raise EsimError(f"o chip não abriu o canal: {raw.strip()[:80]}")
        return int(m.group(1))

    def _lpac(self, *args: str, **options: Any) -> Any:
        sequence = 0  # número do próximo bloco (P2) dentro do segmento atual

        def transmit(ch: int, apdu: str) -> str:
            nonlocal sequence
            if apdu[2:4] != "E2":
                return self._transmit(ch, f"{0x80 | ch:02X}{apdu[2:]}")
            # O lpac 2.2.1 usa blocos fixos de 120 bytes, longos demais para o AT deste modem.
            # Redivide o STORE DATA e renumera os blocos; para o chip o segmento é o mesmo.
            data, last = apdu[10:], apdu[4:6] == "91"
            size = self.MAX_BLOCK * 2
            parts = [data[i:i + size] for i in range(0, len(data), size)] or [""]
            body = ""
            out = "9000"
            for i, part in enumerate(parts):
                final = last and i == len(parts) - 1
                # No último bloco do segmento o chip processa tudo antes de responder; pode passar de 30 s.
                slow = final and options.get("mode") == "download"
                out = self._transmit(
                    ch, f"{0x80 | ch:02X}E2{'91' if final else '11'}{sequence & 0xFF:02X}{len(part) // 2:02X}{part}",
                    timeout=180.0 if slow else 20.0)
                sequence = 0 if final else sequence + 1
                body += out[:-4]
                if out[-4:-2] not in ("90", "91"):
                    break
            return body + out[-4:]

        return lpac_bridge.run(args, self._open_aid, self._close_channel, transmit, **options)

    def read_with_lpac(self) -> Dict[str, Any]:
        """Lê o chip pelo lpac, compara com a leitura própria do painel e lista os avisos pendentes."""
        with self._exclusive():
            own = self.read_info()
            try:
                chip = self._lpac("chip", "info") or {}
                profiles = self._lpac("profile", "list") or []
                notifications = self._lpac("notification", "list") or []
            except lpac_bridge.LpacError as exc:
                raise EsimError(str(exc)) from exc
        names = {p["iccid"]: p["provider"] for p in own["profiles"]}
        return {
            "eid_match": bool(own["eid"]) and chip.get("eidValue") == own["eid"],
            "profiles_match": {(p.get("iccid"), p.get("profileState") == "enabled") for p in profiles}
            == {(p["iccid"], p["active"]) for p in own["profiles"]},
            "notifications": [
                {
                    "seq": n.get("seqNumber"),
                    "operation": n.get("profileManagementOperation") or "",
                    "iccid": n.get("iccid") or "",
                    "provider": names.get(n.get("iccid") or "", ""),
                    "address": n.get("notificationAddress") or "",
                }
                for n in notifications
            ],
        }

    # ---- tarefas em segundo plano (avisos e download) ----
    def job_status(self) -> Optional[Dict[str, Any]]:
        with self._job_lock:
            return json.loads(json.dumps(self._job)) if self._job else None

    def _update(self, **fields: Any) -> None:
        with self._job_lock:
            if self._job:
                self._job.update(fields)

    def _log(self, text: str) -> None:
        with self._job_lock:
            if self._job:
                self._job["log"] = (self._job["log"] + [f"{time.strftime('%H:%M:%S')} {text}"])[-200:]

    def _start_job(self, kind: str, work: Callable[[], Any]) -> Dict[str, Any]:
        if not lpac_bridge.status()["installed"]:
            raise EsimError("Baixe o lpac antes de continuar")

        def body() -> None:
            try:
                with self._exclusive():
                    result = work()
                self._update(state="done", pct=100, result=result, preview=None)
            except Exception as exc:
                self._log(f"Falhou: {exc}")
                self._update(state="error", error=str(exc), preview=None)

        with self._job_lock:
            if self._job_thread and self._job_thread.is_alive():
                raise EsimError("Há uma operação de eSIM em andamento; aguarde ela terminar")
            self._job = {"kind": kind, "state": "running", "phase": "connect", "pct": 0, "log": [],
                         "preview": None, "result": None, "error": ""}
            self._job_thread = threading.Thread(target=body, daemon=True, name=f"esim-{kind}")
            self._job_thread.start()
        return self.job_status() or {}

    def _pending(self) -> List[Dict[str, Any]]:
        return self._lpac("notification", "list") or []

    def _send(self, items: List[Dict[str, Any]]) -> List[Dict[str, Any]]:
        """Envia cada aviso ao servidor dele; o lpac só o tira do chip depois que o servidor aceita."""
        results = []
        for n in sorted(items, key=lambda x: int(x["seqNumber"])):
            seq = int(n["seqNumber"])
            entry = {"seq": seq, "operation": n.get("profileManagementOperation") or "", "ok": True, "error": ""}
            try:
                self._lpac("notification", "process", "-r", str(seq), mode="notify",
                           host=n.get("notificationAddress") or "", timeout=120.0, log=self._log)
                self._log(f"Aviso {seq} enviado.")
            except Exception as exc:
                entry.update(ok=False, error=str(exc))
                self._log(f"Aviso {seq} não enviado: {exc}")
            results.append(entry)
        return results

    def start_send_notifications(self, seqs: List[int]) -> Dict[str, Any]:
        wanted = set(seqs)
        if not wanted:
            raise EsimError("Escolha ao menos um aviso")

        def work() -> Dict[str, Any]:
            self._update(phase="notify", pct=10)
            items = [n for n in self._pending() if n.get("seqNumber") in wanted]
            if len(items) != len(wanted):
                raise EsimError("A lista de avisos mudou; leia os avisos de novo")
            return {"notifications": self._send(items)}

        return self._start_job("notify", work)

    def start_download(self, code: str, confirm: str = "", send_imei: bool = False) -> Dict[str, Any]:
        host, matching, needs_confirm = parse_activation_code(code)
        confirm = confirm.strip()
        if needs_confirm and not confirm:
            raise EsimError("Esta operadora exige o código de confirmação")
        if not re.fullmatch(r"[\x20-\x7e]{0,64}", confirm):
            raise EsimError("Código de confirmação inválido")
        return self._start_job("download", lambda: self._download(host, matching, confirm, send_imei))

    def decide_download(self, accept: bool) -> Dict[str, Any]:
        """Resposta do usuário à prévia do perfil."""
        with self._job_lock:
            if not self._job or self._job["state"] != "preview" or self._decision.is_set():
                raise EsimError("Não há perfil aguardando confirmação")
            self._accepted = accept
            self._decision.set()
        return self.job_status() or {}

    def _download(self, host: str, matching: str, confirm: str, send_imei: bool) -> Dict[str, Any]:
        own = self.read_info()
        before = {p["iccid"] for p in own["profiles"]}
        old_seqs = {n.get("seqNumber") for n in self._pending()}
        args = ["profile", "download", "-p", "-s", host]
        if matching:
            args += ["-m", matching]
        if confirm:
            args += ["-c", confirm]
        if send_imei:
            m = re.search(r"(?<!\d)\d{15}(?!\d)", self._at("AT+CGSN"))
            if not m:
                raise EsimError("Não consegui ler o IMEI do modem")
            args += ["-i", m.group(0)]

        meta: Dict[str, Any] = {}
        state: Dict[str, Any] = {"cc": False, "declined": "", "total": 0, "sent": 0}

        def on_progress(message: str, data: Any) -> None:
            if message == "es8p_meatadata_parse" and isinstance(data, dict):  # grafia do próprio lpac
                meta.update(iccid=data.get("iccid") or "", provider=data.get("serviceProviderName") or "",
                            name=data.get("profileName") or "")
            elif message in DOWNLOAD_PHASES:
                phase, pct = DOWNLOAD_PHASES[message]
                self._update(phase=phase, **({"pct": pct} if pct else {}))

        def on_http(step: str, code: int, body: bytes) -> None:
            if code // 100 != 2:
                return
            try:
                reply = json.loads(body)
                if step == "authenticateClient":
                    signed = _find_tag(base64.b64decode(reply["smdpSigned2"]), 0x30) or b""
                    state["cc"] = any(dict(_parse_tlvs(signed)).get(0x01, b""))
                elif step == "getBoundProfilePackage":
                    state["total"] = len(reply["boundProfilePackage"]) * 3 // 4
            except (KeyError, TypeError, ValueError):
                pass  # só serve para a prévia e a barra; quem valida a resposta é o lpac

        def on_apdu(size: int) -> None:
            if state["total"]:
                state["sent"] += size
                self._update(pct=30 + int(65 * min(1.0, state["sent"] / state["total"])))

        def on_preview() -> bool:
            if meta.get("iccid") in before:
                state["declined"] = "Esse perfil já está instalado no chip"
                return False
            if state["cc"] and not confirm:
                state["declined"] = "A operadora exige o código de confirmação; informe e tente de novo"
                return False
            self._accepted = False
            self._decision.clear()
            memory = own.get("memory") or {}
            self._update(state="preview", phase="preview", pct=15, preview={
                **{k: meta.get(k, "") for k in ("iccid", "provider", "name")},
                "server": host, "free_nvm": memory.get("free_nvm")})
            answered = self._decision.wait(PREVIEW_TIMEOUT)
            self._update(state="running", preview=None)
            if not (answered and self._accepted):
                state["declined"] = "Instalação cancelada" if answered else "Tempo para confirmar esgotado"
                return False
            self._log("Instalação confirmada.")
            return True

        failure = ""
        self._log(f"Conectando a {host}.")
        try:
            self._lpac(*args, mode="download", host=host, timeout=1500.0, log=self._log, on_progress=on_progress,
                       on_http=on_http, on_preview=on_preview, on_apdu=on_apdu)
        except Exception as exc:
            failure = state["declined"] or str(exc)
            hint = next((h for k, h in INSTALL_HINTS.items() if k in failure), "")
            failure += f" — {hint}" if hint else ""

        # A lista do chip decide: a resposta final pode se perder com o perfil já instalado.
        new: List[Dict[str, Any]] = []
        if not state["declined"]:
            self._update(phase="verify", pct=96)
            for attempt in range(4 if failure and state["total"] else 1):
                if attempt:
                    time.sleep(15)
                try:
                    new = [p for p in self.read_info()["profiles"] if p["iccid"] not in before]
                    break
                except Exception as exc:
                    self._log(f"Ainda não consegui reler o chip: {exc}")
            else:
                raise EsimError(f"Resultado incerto. Leia o eSIM antes de tentar de novo ({failure})")
        if not new and not failure:
            failure = "O lpac terminou sem erro, mas nenhum perfil novo apareceu no chip"

        # Sucesso ou falha, o chip gera um aviso; sem ele a operadora pode não liberar uma nova tentativa.
        sent: List[Dict[str, Any]] = []
        if state["total"]:
            self._update(phase="notify", pct=98)
            try:
                sent = self._send([n for n in self._pending() if n.get("seqNumber") not in old_seqs])
            except Exception as exc:
                self._log(f"Não consegui listar os avisos: {exc}")
        if not new:
            raise EsimError(failure)
        if failure:
            self._log(f"O lpac informou erro, mas o perfil está no chip: {failure}")
        return {"iccid": new[0]["iccid"], "provider": new[0]["provider"], "unconfirmed": bool(failure),
                "notifications": sent}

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

    def enable(self, iccid: str, reset: str = "cfun0") -> Dict[str, Any]:
        """Ativa o perfil pelo ICCID. Desativa o atual. Depois reinicia o modem e confere."""
        want = re.sub(r"\D", "", iccid)
        if len(want) < 10:
            raise EsimError("ICCID inválido")
        if reset not in ("cfun0", "cfun4", "cfun11"):
            raise EsimError("Tipo de reinício do modem inválido")
        log: List[str] = []
        with self._exclusive():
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
            # Reinicia o modem para reler o SIM (o painel fala por LAN, não cai com isto).
            # No RG500L-EU o CFUN=4 não basta: ele mantém o SIM ligado e o modem segue no perfil antigo.
            try:
                seq = {"cfun0": [("AT+CFUN=0", 10), ("AT+CFUN=1", 0)],
                       "cfun4": [("AT+CFUN=4", 4), ("AT+CFUN=1", 0)],
                       "cfun11": [("AT+CFUN=1,1", 20)]}[reset]
                log.append("Reiniciando o modem para carregar o perfil novo...")
                for cmd, wait in seq:
                    self._at(cmd, timeout=30.0)
                    if wait:
                        time.sleep(wait)
            except Exception as exc:
                log.append(f"Aviso no reset do modem: {exc}")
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
        with self._exclusive():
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

    # ---- apelido ----
    NICKNAME_MAX = 64  # bytes em UTF-8 (SGP.22, SetNicknameRequest)
    NICKNAME_RESULT = {1: "ICCID não encontrado", 127: "erro indefinido no eUICC"}

    def set_nickname(self, iccid: str, nickname: str) -> Dict[str, Any]:
        """Grava o apelido do perfil no chip; vazio remove. Não troca de perfil nem reinicia o modem."""
        want, name = iccid.strip(), nickname.strip()
        if not name.isprintable():
            raise EsimError("O apelido tem caracteres inválidos")
        raw_name = name.encode("utf-8")
        if len(raw_name) > self.NICKNAME_MAX:
            raise EsimError(f"Apelido longo demais: o limite é de {self.NICKNAME_MAX} bytes (acentos e emojis ocupam mais)")
        with self._exclusive():
            ch, _ = self._open_channel()
            try:
                target = next((p for p in self._read_profiles(ch) if p["iccid"] == want), None)
                if not target:
                    raise EsimError("perfil com esse ICCID não está no chip")
                raw_iccid = bytes.fromhex(target["iccid_raw"])
                inner = bytes([0x5A, len(raw_iccid)]) + raw_iccid + bytes([0x90, len(raw_name)]) + raw_name
                data = bytes([0xBF, 0x29]) + _der_len(len(inner)) + inner
                out = self._transmit(ch, (bytes([0x80 | ch, 0xE2, 0x91, 0x00, len(data)]) + data).hex().upper())
                if out[-4:] != "9000":
                    raise EsimError(f"comando de apelido retornou SW {out[-4:]}")
                res = _find_tag(bytes.fromhex(out[:-4]), 0x80)
                code = res[0] if res else 0xFF
                if code != 0:
                    raise EsimError(f"eUICC recusou o apelido: {self.NICKNAME_RESULT.get(code, code)}")
                saved = next((p["nickname"] for p in self._read_profiles(ch) if p["iccid"] == want), None)
                if saved != name:
                    raise EsimError("O chip respondeu OK, mas o apelido não mudou")
                return {"ok": True, "iccid": want, "nickname": name}
            finally:
                self._close_channel(ch)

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
