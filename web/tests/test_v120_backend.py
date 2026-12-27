from __future__ import annotations

import tempfile
import unittest
from pathlib import Path
from unittest.mock import MagicMock

from web.backend.app import _build_saved_boot_items, _parse_semver
from web.backend.db import AppDatabase
from web.backend.modem_service import RF_PERF_BLOCKS, RF_PERF_GUARD_FLAGS, ModemService
from web.backend.ssh_session import PersistentSSHBridge
from web.backend.wifi_service import WifiEngineeringService


class TestV120Backend(unittest.TestCase):
    def test_ssh_at_blacklist_blocks_known_hanging_commands(self):
        for bad in (
            'AT+EGMC=0,"mpr_ctrl"',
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
        self.assertEqual(res["pusch_lbrm_disabled"], 0)
        write_batch = sent_batches[0]
        for guard_flag, guard_val in RF_PERF_GUARD_FLAGS.items():
            self.assertIn(f'AT+ESBP=5,"{guard_flag}",{guard_val}', write_batch)
        self.assertIn("AT+CFUN=4", write_batch)
        self.assertIn("AT+CFUN=1", write_batch)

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

            ssh.run_shell.side_effect = lambda cmd, timeout=12.0, retry=False: "down\n0x1002\n"
            with self.assertRaises(ValueError):
                wifi.set_tx_power_live("ra0", 50)

    def test_saved_boot_items_and_semver(self):
        items = _build_saved_boot_items(
            {
                "wifi_160_enforce": "1",
                "wifi_160_channel": "36",
                "boot_wifi_txp_rai0": "50",
                "boot_wifi_txp_ra0": "100",
                "boot_fan_mode": "manual",
                "fan_manual_gear": "3",
                "boot_cpu_governor": "performance",
                "boot_hwnat_enabled": "0",
                "boot_mimo_4g": "2x2",
            }
        )
        keys = [i["key"] for i in items]
        self.assertEqual(keys, ["wifi_160", "wifi_txp_rai0", "fan", "cpu_governor", "hwnat", "mimo_4g"])
        self.assertGreater(_parse_semver("v1.2.1"), _parse_semver("1.2.0"))
        self.assertEqual(_parse_semver("1.2.0"), _parse_semver("v1.2.0"))


if __name__ == "__main__":
    unittest.main()
