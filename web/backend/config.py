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


def env_int(key: str, default: int) -> int:
    raw = os.environ.get(key, "").strip()
    if raw.isdigit():
        return int(raw)
    return default


DEFAULT_HOST = env_str("NX620V_HOST", "192.168.1.1")
DEFAULT_ADMIN_PASS = env_str("NX620V_ADMIN_PASS", "")
DEFAULT_USER_PASS = env_str("NX620V_USER_PASS", "")
DEFAULT_PORT = env_int("NX620V_PORT", 8620)
DEFAULT_UI_PIN = env_str("NX620V_UI_PIN", "")
