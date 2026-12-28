from __future__ import annotations

import tempfile
import unittest
from pathlib import Path
from unittest.mock import MagicMock, patch

from web.backend import app as web_app
from web.backend.app import _build_saved_boot_items, _parse_semver
from web.backend.db import AppDatabase
from web.backend.modem_service import RF_PERF_BLOCKS, RF_PERF_GUARD_FLAGS, ModemService
from web.backend.netload_service import (
    NETLOAD_REGIONS,
    NetloadService,
    build_control_payload,
    find_server,
    parse_router_status,
    validate_custom_url,
)
from web.backend.ssh_session import PersistentSSHBridge
from web.backend.wifi_service import WifiEngineeringService


class TestV120Backend(unittest.TestCase):
    def test_ssh_at_blacklist_blocks_known_hanging_commands(self):
        for bad in (
            'AT+EGMC=0,"mpr_ctrl"',
            "AT+EGMC=0,'mpr_ctrl'",
            'AT+EGMC=0, mpr_ctrl',
            'AT+ECELL;+EGMC=0,"mpr_ctrl"',
            'AT+EGMC=0,"ue_cap_query"',
            'AT+EGMC=0,"drdi_combine_idx"',
            'AT+EGMC=0,"EndcMaxPwr"',
            'at+egmc=0,"endcmaxpwr"',
        ):
            with self.assertRaises(ValueError):
                PersistentSSHBridge._validate_at_cmd(bad)
        self.assertEqual(
            PersistentSSHBridge._validate_at_cmd('AT+EGMC=0,"nr_lpwr"'),
            'AT+EGMC=0,"nr_lpwr"',
        )

    def test_rf_perf_profile_keeps_pusch_lbrm_guard_zero(self):
        ssh = MagicMock()
        api = MagicMock()
        svc = ModemService(ssh, api)

        sent_batches = []

        def fake_at_batch(cmds, sleep_after=None, timeout=25.0, retry=False):
            sent_batches.append(list(cmds))
            out = []
            for c in cmds:
                if 'AT+ESBP=7,"SBP_NR_CAP_DISABLE_PUSCH_LBRM"' in c:
                    out.append("+ESBP: 0\nOK")
                elif (
                    'AT+ESBP=7,"SBP_CHECK_DL256QAM_PLMN_TABLE"' in c
                    or 'AT+ESBP=7,"SBP_DISABLE_UL64QAM_WHEN_CA_DISABLED"' in c
                    or 'AT+ESBP=7,"SBP_R13_NO_OTHER_2D1U_CA"' in c
                    or 'AT+ESBP=8,"SBP_CONFIG_INTER_INTRA_UL_CA_DISABLE"' in c
                    or 'AT+ESBP=7,"SBP_DISABLE_LTE_BAND_BY_PLMN"' in c
                    or 'AT+ESBP=7,"SBP_DISABLE_PARTIAL_BAND_BY_SIM_PLMN"' in c
                    or 'AT+ESBP=7,"SBP_ERRC_CAPABILITY_OFF_BY_PLMN"' in c
                    or 'AT+ESBP=7,"SBP_CA_SELECTION_TABLE_FILTER"' in c
                    or 'AT+ESBP=7,"SBP_WW_SUPPORT_BAND_AND_CA_COMB_FILTER"' in c
                    or 'AT+ESBP=7,"SBP_NR_PLMN_BASED_BAND_41_AMPR"' in c
                ):
                    out.append("+ESBP: 0\nOK")
                elif c.startswith("AT+ESBP=7,"):
                    out.append("+ESBP: 1\nOK")
                else:
                    out.append("OK")
            return out

        ssh.at_batch.side_effect = fake_at_batch
        res = svc.apply_rf_perf_profile({k: True for k in RF_PERF_BLOCKS}, renegotiate=True)
        self.assertTrue(res["ok"])
        self.assertEqual(res["state"], "max")
        self.assertEqual(res["total_blocks"], 7)
        self.assertEqual(res["pusch_lbrm_disabled"], 0)
        write_batch = sent_batches[0]
        self.assertIn('AT+ESBP=6,"SBP_CONFIG_INTER_INTRA_UL_CA_DISABLE",0', write_batch)
        self.assertIn('AT+ESBP=5,"SBP_SKIP_GLOBAL_SKU_CA_BAND_CUSTOMIZATION",1', write_batch)
        self.assertIn('AT+ESBP=5,"SBP_R13_NO_OTHER_2D1U_CA",0', write_batch)
        self.assertIn('AT+ESBP=5,"SBP_SKIP_CA_CUSTOMIZATION",1', write_batch)
        for fn in (
            "SBP_DISABLE_LTE_BAND_BY_PLMN",
            "SBP_DISABLE_PARTIAL_BAND_BY_SIM_PLMN",
            "SBP_ERRC_CAPABILITY_OFF_BY_PLMN",
            "SBP_CA_SELECTION_TABLE_FILTER",
            "SBP_WW_SUPPORT_BAND_AND_CA_COMB_FILTER",
            "SBP_NR_PLMN_BASED_BAND_41_AMPR",
        ):
            self.assertIn(f'AT+ESBP=5,"{fn}",0', write_batch)
        self.assertFalse(any("SBP_CAPABILITY_SIZE_TABLE_FILTER" in c for c in write_batch))
        for guard_flag, guard_val in RF_PERF_GUARD_FLAGS.items():
            self.assertIn(f'AT+ESBP=5,"{guard_flag}",{guard_val}', write_batch)
        self.assertIn("AT+CFUN=4", write_batch)
        self.assertIn("AT+CFUN=1", write_batch)

        with self.assertRaises(ValueError):
            svc.apply_rf_perf_profile({"invalid_block": True}, renegotiate=False)

        # Readback mismatch must flip ok=False and report the mismatched flag
        def fake_at_batch_mismatch(cmds, sleep_after=None, timeout=25.0, retry=False):
            out = []
            for c in cmds:
                if 'AT+ESBP=7,"SBP_UE_CAP_SRS_TXPORTSWITCH"' in c:
                    out.append("+ESBP: 0\nOK")
                elif c.startswith("AT+ESBP=7,"):
                    out.append("+ESBP: 1\nOK")
                else:
                    out.append("OK")
            return out

        ssh.at_batch.side_effect = fake_at_batch_mismatch
        res_mm = svc.apply_rf_perf_profile({"srs": True}, renegotiate=False)
        self.assertFalse(res_mm["ok"])
        self.assertTrue(any("readback SBP_UE_CAP_SRS_TXPORTSWITCH" in e for e in res_mm["errors"]))

    def test_wifi_live_txpower_uses_power_drop_ctrl_and_reads_dbm(self):
        with tempfile.TemporaryDirectory() as td:
            db = AppDatabase(Path(td) / "test.db")
            ssh = MagicMock()
            api = MagicMock()
            wifi = WifiEngineeringService(ssh, api, db)

            def fake_shell(cmd, timeout=12.0, retry=False):
                if "/sys/class/net/" in cmd:
                    return "up\n0x1003\n"
                self.assertIn("PercentageCtrl=1", cmd)
                self.assertIn("PowerDropCtrl=50", cmd)
                self.assertIn("TxPower=50", cmd)
                self.assertIn("TxPowerInfo=0", cmd)
                return "[ 10.0] Percentage: Enable\n[ 10.1] Power Drop: 3 [dbm]\n"

            ssh.run_shell.side_effect = fake_shell
            res = wifi.set_tx_power_live("rai0", 50)
            self.assertTrue(res["ok"])
            self.assertEqual(res["percent"], 50)
            self.assertEqual(res["power_drop_dbm"], 3)
            self.assertIs(res["percentage_enabled"], True)
            self.assertEqual(db.get_settings()["boot_wifi_txp_rai0"], "50")

            # Missing dmesg marker -> percentage_enabled must be None (not faked True)
            ssh.run_shell.side_effect = lambda cmd, timeout=12.0, retry=False: "up\n0x1003\n" if "/sys/class/net/" in cmd else ""
            res_empty = wifi.set_tx_power_live("rai0", 75, save_boot_profile=False)
            self.assertTrue(res_empty["ok"])
            self.assertIsNone(res_empty["percentage_enabled"])

            # Driver error rejection (e.g. Invalid parameter)
            ssh.run_shell.side_effect = lambda cmd, timeout=12.0, retry=False: "up\n0x1003\n" if "/sys/class/net/" in cmd else "Invalid parameter\n"
            res_rej = wifi.set_tx_power_live("rai0", 50)
            self.assertFalse(res_rej["ok"])

            ssh.run_shell.side_effect = lambda cmd, timeout=12.0, retry=False: "down\n0x1002\n"
            with self.assertRaises(ValueError):
                wifi.set_tx_power_live("ra0", 50)

    def test_wifi_160_guard_waits_for_post_reboot_confirmation(self):
        with tempfile.TemporaryDirectory() as td:
            db = AppDatabase(Path(td) / "test.db")
            db.set_settings({
                "wifi_160_enforce": "1",
                "wifi_160_channel": "36",
                "last_boot_epoch": "2000",
                "dismissed_boot_epoch": "1000",
            })
            ssh = MagicMock()
            api = MagicMock()
            wifi = WifiEngineeringService(ssh, api, db)
            wifi.apply_160mhz_live = MagicMock()
            wifi.check_and_enforce_160mhz(router_uptime=30)
            wifi.check_and_enforce_160mhz(router_uptime=180)
            wifi.apply_160mhz_live.assert_not_called()

    def test_boot_profile_apply_uses_reason_kwarg_and_keeps_prompt_on_error(self):
        with tempfile.TemporaryDirectory() as td:
            tmp_db = AppDatabase(Path(td) / "boot.db")
            tmp_db.set_settings({
                "wifi_160_enforce": "1",
                "wifi_160_channel": "36",
                "last_boot_epoch": "5000",
                "dismissed_boot_epoch": "1000",
            })
            fake_wifi = MagicMock()
            fake_wifi.apply_160mhz_live.return_value = {"ok": True}
            with patch.object(web_app, "db", tmp_db), patch.object(web_app, "wifi_svc", fake_wifi):
                res = web_app._apply_boot_profile_keys(["wifi_160"])
                self.assertTrue(res["ok"])
                fake_wifi.apply_160mhz_live.assert_called_once_with(channel=36, enable_guard=True, reason="boot_prompt")
                self.assertEqual(tmp_db.get_settings()["dismissed_boot_epoch"], "5000")

                tmp_db.set_settings({"last_boot_epoch": "9000"})
                fake_wifi.apply_160mhz_live.return_value = {"ok": False, "error": "boom"}
                res_err = web_app._apply_boot_profile_keys(["wifi_160"])
                self.assertFalse(res_err["ok"])
                self.assertIn("wifi_160", res_err["errors"])
                self.assertEqual(tmp_db.get_settings()["dismissed_boot_epoch"], "5000")

    def test_saved_boot_items_and_semver(self):
        items = _build_saved_boot_items(
            {
                "wifi_160_enforce": "1",
                "wifi_160_channel": "36",
                "boot_wifi_txp_rai0": "50",
                "boot_wifi_txp_ra0": "100",
                "boot_fan_mode": "manual",
                "fan_manual_gear": "bad",
                "boot_cpu_governor": "performance",
                "boot_hwnat_enabled": "0",
                "boot_mimo_4g": "2x2",
            }
        )
        keys = [i["key"] for i in items]
        self.assertEqual(keys, ["wifi_160", "wifi_txp_rai0", "fan", "cpu_governor", "hwnat", "mimo_4g"])
        self.assertGreater(_parse_semver("v1.2.1"), _parse_semver("1.2.0"))
        self.assertGreater(_parse_semver("v1.3"), _parse_semver("1.2.9"))
        self.assertGreater(_parse_semver("1.2.1"), _parse_semver("1.2.1-beta.1"))
        self.assertEqual(_parse_semver("1.2.0"), _parse_semver("v1.2.0"))

    def test_netload_catalog_status_parsing_and_control_payload(self):
        total = sum(len(r["servers"]) for r in NETLOAD_REGIONS)
        self.assertEqual(total, 63)
        sao = find_server("sao")
        self.assertEqual(sao["code"], "sao")
        self.assertEqual(sao["ip"], "138.199.4.1")
        self.assertEqual(find_server("nonexistent")["code"], "sao")

        alive_raw = (
            'ALIVE=1\n'
            '{"run_id":"nl_1","pid":999,"status":"running","server_code":"sao",'
            '"threads":8,"active_threads":8,"current_mbps":442.5,"peak_mbps":455.0,'
            '"history":[300.0,true,442.5]}\n'
        )
        st = parse_router_status(alive_raw)
        self.assertTrue(st["running"])
        self.assertFalse(st["paused"])
        self.assertEqual(st["status"], "running")
        self.assertEqual(st["run_id"], "nl_1")
        self.assertEqual(st["history"], [300.0, 442.5])

        # Stale state.json (status=running) when process died (ALIVE=0) -> normalized to stopped
        dead_raw = alive_raw.replace("ALIVE=1", "ALIVE=0")
        st_dead = parse_router_status(dead_raw)
        self.assertFalse(st_dead["running"])
        self.assertEqual(st_dead["status"], "stopped")
        self.assertEqual(st_dead["current_mbps"], 0.0)
        self.assertEqual(st_dead["active_threads"], 0)

        payload = build_control_payload(pause=True, rate_mbps=100, threads=16, extend_sec=600)
        self.assertIn("pause=1", payload)
        self.assertIn("rate_mbps=100.00", payload)
        self.assertIn("threads=16", payload)
        self.assertIn("extend_sec=600", payload)
        with self.assertRaises(ValueError):
            build_control_payload(rate_mbps=float("nan"))
        with self.assertRaises(ValueError):
            build_control_payload(rate_mbps=float("inf"))

        url, lbl = validate_custom_url("https://example.com/10gb.bin")
        self.assertEqual(url, "https://example.com/10gb.bin")
        self.assertEqual(lbl, "example.com")
        for bad_url in (
            "https://example.com/\r\nX-Injected: 1",
            "http://127.0.0.1/file",
            "http://192.168.1.1/file",
            "http://localhost/file",
            "https://user:pass@example.com/file",
            "ftp://example.com/file",
            "https://example.com/" + "a" * 520,
        ):
            with self.assertRaises(ValueError):
                validate_custom_url(bad_url)

        ssh = MagicMock()
        svc = NetloadService(ssh)
        svc.ensure_deployed = MagicMock()
        ssh.run_shell.return_value = '{"ok":false,"error":"invalid_url"}'
        with self.assertRaises(RuntimeError):
            svc.start(custom_url="https://example.com/test.bin")

    def test_rf_perf_queries_only_esbp7_nvram(self):
        ssh = MagicMock()
        api = MagicMock()
        svc = ModemService(ssh, api)

        target_map = {fn: opt for entries in RF_PERF_BLOCKS.values() for fn, opt, _ in entries}
        for gf, gv in RF_PERF_GUARD_FLAGS.items():
            target_map[gf] = gv

        sent = []

        def fake_at_batch(cmds, retry=False):
            sent.extend(cmds)
            return [f"+ESBP: {target_map[c.split('\"')[1]]}\nOK" for c in cmds]

        ssh.at_batch.side_effect = fake_at_batch
        res = svc.get_rf_perf_profile()
        for c in sent:
            if '"SBP_CONFIG_INTER_INTRA_UL_CA_DISABLE"' in c:
                self.assertTrue(c.startswith("AT+ESBP=8,"), msg=c)
            else:
                self.assertTrue(c.startswith("AT+ESBP=7,"), msg=c)
        self.assertFalse(res["runtime_read_supported"])
        self.assertEqual(res["active_blocks"], 7)
        self.assertEqual(res["total_blocks"], 7)
        self.assertEqual(res["state"], "max")
        for blk in res["blocks"].values():
            self.assertTrue(blk["nvram_active"])
            self.assertTrue(blk["active"])

    def test_boot_profile_rf_perf_and_fast_reboot_clears_dismissed(self):
        items = _build_saved_boot_items({"boot_rf_perf_blocks": "srs,qam,invalid"})
        self.assertEqual(items, [{
            "key": "rf_perf",
            "label": "Capacidades Avançadas 5G/4G",
            "detail": "2 bloco(s) AT+ESBP · CFUN 4→1",
        }])

        with tempfile.TemporaryDirectory() as td:
            tmp_db = AppDatabase(Path(td) / "boot_rf.db")
            now_sec = 1_700_000_060
            tmp_db.set_settings({
                "boot_rf_perf_blocks": "srs,qam",
                "last_router_uptime": "60",
                "last_boot_epoch": str(now_sec - 60),
                "dismissed_boot_epoch": str(now_sec - 60),
            })
            fake_modem = MagicMock()
            fake_modem.apply_rf_perf_profile.return_value = {"ok": True}
            with (
                patch.object(web_app, "db", tmp_db),
                patch.object(web_app, "modem_svc", fake_modem),
                patch.object(web_app.time, "time", return_value=float(now_sec)),
            ):
                # Fast reboot (< 90s shift): uptime 60 -> 15 must clear dismissed_boot_epoch and raise pending
                prompt = web_app._evaluate_reboot_prompt(15)
                self.assertTrue(prompt["reboot_detected"])
                self.assertTrue(prompt["pending"])
                self.assertEqual(tmp_db.get_settings()["dismissed_boot_epoch"], "")

                # Failed apply keeps prompt pending
                fake_modem.apply_rf_perf_profile.return_value = {"ok": False, "errors": ["AT error"]}
                res_err = web_app._apply_boot_profile_keys(["rf_perf"])
                self.assertFalse(res_err["ok"])
                self.assertIn("rf_perf", res_err["errors"])
                self.assertEqual(tmp_db.get_settings()["dismissed_boot_epoch"], "")

                # Successful apply calls renegotiate=True and dismisses current boot epoch
                fake_modem.apply_rf_perf_profile.return_value = {"ok": True}
                res_ok = web_app._apply_boot_profile_keys(["rf_perf"])
                self.assertTrue(res_ok["ok"])
                fake_modem.apply_rf_perf_profile.assert_called_with({"qam": True, "srs": True}, renegotiate=True)
                self.assertEqual(tmp_db.get_settings()["dismissed_boot_epoch"], str(now_sec - 15))


if __name__ == "__main__":
    unittest.main()
