#!/usr/bin/env python3
"""Provision a TP-Link NX620v from an .nxacs.json bundle (IPSec + TR-069 + restricted SSHCfg)."""

from __future__ import annotations

import argparse
import json
import os
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "cli"))

from tplink_api import TPLinkGDPRClient


def _load_dotenv() -> dict[str, str]:
    out: dict[str, str] = {}
    env_file = REPO_ROOT / ".env"
    if env_file.is_file():
        for line in env_file.read_text(encoding="utf-8", errors="ignore").splitlines():
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                k, v = line.split("=", 1)
                out[k.strip()] = v.strip().strip('"').strip("'")
    return out


def apply_provision(host: str, password: str, bundle: dict) -> None:
    api = TPLinkGDPRClient(host=host)
    api.configure(password=password, username="admin")
    api.login(password, "admin")
    ipsec = bundle["ipsec"]
    cwmp = bundle["cwmp"]
    ssh = bundle["ssh"]
    http_cfg = bundle.get("http") or {"remoteHost": ssh["remoteHost"], "remotePort": "80"}
    conn_name = f"nxacs_{bundle['device_uid']}"[:24]

    if True:
        # 1. Enable IPSec DPD and upsert clean DEV2_IPSEC_CFG entry
        r_dpd = api.dm("DEV2_IPSEC", "so", {"stack": "0,0,0,0,0,0", "enableDPD": "1"})
        print("DEV2_IPSEC enableDPD=1:", r_dpd.get("success"), r_dpd.get("errorcode"))

        existing = api.dm("DEV2_IPSEC_CFG", "gl", {"stack": "0,0,0,0,0,0"}).get("data") or []
        for row in existing:
            cname = str(row.get("connName") or "")
            if cname == conn_name or cname.startswith("nx_test") or cname.startswith("nxacs_"):
                api.dm("DEV2_IPSEC_CFG", "do", {"stack": row["stack"]})
                print(f"Removed old IPSec entry {cname} ({row['stack']})")

        ipsec_payload = {
            "stack": "0,0,0,0,0,0",
            "pstack": "0,0,0,0,0,0",
            "enable": "1",
            "connName": conn_name,
            **ipsec,
        }
        r_ipsec = api.dm("DEV2_IPSEC_CFG", "ao", ipsec_payload)
        if not r_ipsec.get("success"):
            raise RuntimeError(f"DEV2_IPSEC_CFG failed: {r_ipsec}")
        print(f"DEV2_IPSEC_CFG '{conn_name}' applied (remote={ipsec['remoteGWAddress']} tunnel={ipsec['localIPAddress']}<->{ipsec['remoteIPAddress']})")

        # 2. Restrict remote SSH strictly to the private IPSec management IP (/32)
        r_ssh = api.dm("DEV2_SSH_CFG", "so", {
            "stack": "0,0,0,0,0,0",
            "localEnabled": "1",
            "remoteEnabled": "1",
            "remoteAll": "0",
            "remoteHost": ssh["remoteHost"],
            "remotePort": ssh.get("remotePort", "22"),
            "sessionLifeTime": ssh.get("sessionLifeTime", "0"),
        })
        if not r_ssh.get("success"):
            raise RuntimeError(f"DEV2_SSH_CFG failed: {r_ssh}")
        print(f"DEV2_SSH_CFG applied (remoteAll=0, remoteHost={ssh['remoteHost']}, sessionLifeTime={ssh.get('sessionLifeTime', '0')})")

        # 3. Point TR-069 CWMP at the private IPSec management IP so boot wakes IPSec automatically
        # Default periodicInformEnable="0" (ephemeral boot-only mode: zero standing tunnel after boot!)
        r_cwmp = api.dm("DEV2_MANAGEMENT_SERVER", "so", {
            "stack": "0,0,0,0,0,0",
            "enableCWMP": "1",
            "URL": cwmp["URL"],
            "username": cwmp["username"],
            "password": cwmp["password"],
            "periodicInformEnable": cwmp.get("periodicInformEnable", "0"),
            "periodicInformInterval": cwmp.get("periodicInformInterval", "86400"),
            "X_TP_BoundIfName": cwmp.get("X_TP_BoundIfName", "LAN"),
        })
        if not r_cwmp.get("success"):
            raise RuntimeError(f"DEV2_MANAGEMENT_SERVER failed: {r_cwmp}")
        print(f"DEV2_MANAGEMENT_SERVER applied (URL={cwmp['URL']}, periodic={cwmp.get('periodicInformEnable', '0')}, BoundIf={cwmp.get('X_TP_BoundIfName', 'LAN')})")

        # 4. Allow GDPR HTTP strictly from the private IPSec management IP (/32) so cold boot can wake dropbear
        # Applied LAST because changing DEV2_HTTP_CFG briefly restarts httpd.
        try:
            r_http = api.dm("DEV2_HTTP_CFG", "so", {
                "stack": "0,0,0,0,0,0",
                "httpRemoteEnabled": "1",
                "httpRemotePort": http_cfg.get("remotePort", "80"),
                "remoteAll": "0",
                "remoteHost": http_cfg["remoteHost"],
            })
            if not r_http.get("success"):
                raise RuntimeError(f"DEV2_HTTP_CFG failed: {r_http}")
        except Exception as exc:
            if "Conexão perdida" not in str(exc):
                raise
        print(f"DEV2_HTTP_CFG applied (httpRemoteEnabled=1, remoteAll=0, remoteHost={http_cfg['remoteHost']})")


def main() -> None:
    ap = argparse.ArgumentParser(description="Provision NX620v from .nxacs.json")
    ap.add_argument("bundle", type=Path, help="Path to .nxacs.json")
    ap.add_argument("--host", default="", help="Router IP (default from env/.env)")
    ap.add_argument("--password", default="", help="Router admin password (default from env/.env)")
    args = ap.parse_args()

    dotenv = _load_dotenv()
    host = args.host or os.environ.get("NX620V_HOST") or dotenv.get("NX620V_HOST") or "192.168.1.1"
    password = args.password or os.environ.get("NX620V_ADMIN_PASS") or dotenv.get("NX620V_ADMIN_PASS") or ""
    if not password:
        raise SystemExit("Admin password not found in --password, NX620V_ADMIN_PASS or .env")

    bundle = json.loads(args.bundle.read_text(encoding="utf-8-sig"))
    apply_provision(host, password, bundle)
    print("PROVISION_OK")


if __name__ == "__main__":
    main()
