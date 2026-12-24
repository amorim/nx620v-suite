"""
Ponto de entrada da interface Web NOC do nx620v-suite.

Uso:
    python web/run.py

Variáveis de ambiente suportadas (ou via arquivo .env na raiz):
    NX620V_HOST        IP do roteador (padrão: 192.168.1.1)
    NX620V_ADMIN_PASS  Senha de administrador / SSH (/superadmin)
    NX620V_PORT        Porta HTTP local (padrão: 8620)
    NX620V_UI_PIN      PIN opcional para proteger a interface web
"""

from __future__ import annotations

import sys
from pathlib import Path

WEB_DIR = Path(__file__).resolve().parent
if str(WEB_DIR) not in sys.path:
    sys.path.insert(0, str(WEB_DIR))

import uvicorn  # noqa: E402
from backend.config import DEFAULT_PORT  # noqa: E402

if __name__ == "__main__":
    print(f"Iniciando nx620v-suite Web NOC em http://0.0.0.0:{DEFAULT_PORT} ...")
    uvicorn.run("backend.app:app", host="0.0.0.0", port=DEFAULT_PORT, reload=False, log_level="info")
