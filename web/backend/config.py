"""
Carregamento de configuração via arquivo .env (na raiz do repositório) e variáveis de ambiente.
Nenhuma credencial sensível deve ficar hardcoded no código-fonte.
"""

from __future__ import annotations

import os
from pathlib import Path

from dotenv import load_dotenv

REPO_ROOT = Path(__file__).resolve().parent.parent.parent
WEB_DIR = REPO_ROOT / "web"

# Carrega .env da raiz do repositório (e, se existir, dentro de web/)
load_dotenv(REPO_ROOT / ".env", override=False)
load_dotenv(WEB_DIR / ".env", override=False)


def env_str(key: str, default: str = "") -> str:
    return (os.environ.get(key) or default).strip()


def env_int(key: str, default: int, min_val: int | None = None, max_val: int | None = None) -> int:
    raw = os.environ.get(key, "").strip()
    if raw.isdigit():
        val = int(raw)
        if (min_val is None or val >= min_val) and (max_val is None or val <= max_val):
            return val
    return default


def env_bool(key: str, default: bool = True) -> bool:
    raw = os.environ.get(key, "").strip().lower()
    if not raw:
        return default
    return raw not in ("0", "false", "no", "off")


DEFAULT_HOST = env_str("NX620V_HOST", "192.168.1.1")
DEFAULT_ADMIN_PASS = env_str("NX620V_ADMIN_PASS", "")
DEFAULT_USER_PASS = env_str("NX620V_USER_PASS", "")  # Legado (mantido apenas por compatibilidade)
DEFAULT_BIND = env_str("NX620V_BIND", "127.0.0.1")
DEFAULT_PORT = env_int("NX620V_PORT", 8620, min_val=1, max_val=65535)
DEFAULT_UI_PIN = env_str("NX620V_UI_PIN", "")
# Dropbear do TP-Link NX620v gera chave RSA efêmera em RAM a cada reboot/reinício do serviço SSH.
# Por padrão desativado (0) para não bloquear reconexões após reboot; defina =1 para pinagem TOFU estrita.
SSH_STRICT_HOST_KEY = env_bool("NX620V_SSH_STRICT_HOST_KEY", False)
