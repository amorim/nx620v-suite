package com.nx620v.suite.core

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class NxRouterThinClientTest {
    private val json = Json { ignoreUnknownKeys = true; isLenient = true }

    @Test
    fun parseTelemetryMapsFullEndcSnapshot() {
        val raw = """
        {
          "ts": 1735000000.5,
          "at_updated_at": 1735000000.0,
          "rat_active": 11,
          "rat_active_name": "5G NSA",
          "tech_badge": "5G NSA",
          "wan_iface": "ccmni2",
          "ipv4": "100.64.0.42",
          "uptime_s": 4321,
          "thermals": {"soc_max": 58.5, "nrpa_ntc": 49.0},
          "fan": {"actual_gear": 2, "rpm": 2650},
          "system": {"cpu_pct": 14.2, "cpu_mhz": 1600, "cpu_gov": "schedutil", "dl_mbps": 420.5, "ul_mbps": 52.1},
          "serving": {"is_serving": true, "rat": 11, "rat_name": "NR", "plmn": "72403", "operator": "TIM", "band": "n78", "pci": 321, "rsrp": -82.0, "sinr": 21.5},
          "ca": {
            "active": true, "is_ca": true, "is_endc": true, "carrier_count": 2, "active_carrier_count": 2,
            "combo": "B3 + n78", "total_dl_bw_mhz": 120.0, "ri": 4, "dl_mod": 3, "dl_mod_name": "256QAM",
            "rf_band": "n78", "rf_rsrp": -82.0, "rf_sinr": 21.5,
            "carriers": [
              {"label": "NR PCC", "role": "PCC", "tech": "NR", "is_pcc": true, "band": "n78", "dl_bw_mhz": 100.0, "ri": 4}
            ]
          },
          "eth_ports": [{"name": "eth1", "link_up": true, "speed": "1000M", "duplex": "FD"}]
        }
        """.trimIndent()
        val snap = NxRouterJsonMapper.parseTelemetry(json.parseToJsonElement(raw).jsonObject)
        assertEquals("5G NSA", snap.techBadge)
        assertEquals("ccmni2", snap.wanIface)
        assertEquals(4321L, snap.uptimeSec)
        assertEquals(2650, snap.fanRpm)
        assertEquals(2, snap.fanGear)
        assertEquals(58.5, snap.thermals["soc_max"]!!, 0.01)
        assertTrue(snap.ca.isEndc)
        assertEquals("B3 + n78", snap.ca.combo)
        assertEquals(120.0, snap.ca.totalDlBwMhz!!, 0.01)
        assertEquals(1, snap.ca.carriers.size)
        assertEquals(1000, snap.ethPorts.first().speedMbps)
        assertNotNull(snap.serving)
        assertEquals("TIM", snap.serving!!.operator)
    }

    @Test
    fun parseWifiAndNetloadAndSpeedtestHistory() {
        val wifiRaw = """
        {
          "driver_5g": {"channel": 36, "center_channel": 50, "bw_raw": "3", "is_160mhz": true},
          "base2": {"active": true, "applying": false, "calibration_mode": "E0", "state": "active_e0"},
          "stat_5g": {"temp_c": 54, "util_pct": 11}
        }
        """.trimIndent()
        val wifi = NxRouterJsonMapper.parseWifi(json.parseToJsonElement(wifiRaw).jsonObject)
        assertTrue(wifi.driver5g.is160Mhz)
        assertEquals("E0", wifi.base2.calibrationMode)
        assertEquals(54, wifi.stat5g.tempC)

        val nlRaw = """
        {
          "ok": true,
          "already_running": true,
          "state": {"running": true, "status": "running", "server_code": "sao", "current_mbps": 185.4, "threads": 8, "history": [120.0, 185.4]}
        }
        """.trimIndent()
        val nl = NxRouterJsonMapper.parseNetloadState(json.parseToJsonElement(nlRaw).jsonObject)
        assertTrue(nl.running)
        assertTrue(nl.alreadyRunning)
        assertEquals(185.4, nl.currentMbps, 0.01)
        assertEquals(2, nl.history.size)

        val histRaw = """
        {
          "runs": [
            {"id": 1, "ts": 1735000100, "kind": "lan", "dl_mbps": 912.5, "ul_mbps": 845.0, "ping_ms": 1.2, "server_name": "NX620v LAN", "server_location": "4 fluxos · 5s"}
          ]
        }
        """.trimIndent()
        val hist = NxRouterJsonMapper.parseSpeedtestHistory(json.parseToJsonElement(histRaw).jsonObject)
        assertEquals(1, hist.size)
        assertEquals("lan", hist[0].mode)
        assertEquals(912.5, hist[0].downloadMbps!!, 0.01)
    }

    @Test
    fun parseValidAndInvalidNxAcsBundle() {
        val valid = """
        {
          "schema_version": 2,
          "device_uid": "nx-abc123",
          "name": "Casa Principal",
          "ipsec": {
            "remoteGWAddress": "203.0.113.10",
            "localIPAddress": "192.168.1.1",
            "remoteIPAddress": "10.210.0.1",
            "PSK": "super-random-256bit-psk-value",
            "ph1MyId": "nx-abc123.nxacs.local",
            "ph1PeerId": "acs.nxacs.local"
          },
          "cwmp": {
            "URL": "http://10.210.0.1:7547/tr069",
            "username": "nx-abc123",
            "password": "cwmp-pass-value",
            "periodicInformEnable": "0"
          },
          "ssh": {"remoteHost": "10.210.0.1", "remotePort": "22"},
          "http": {"remoteHost": "10.210.0.1", "remotePort": "80"}
        }
        """.trimIndent()
        val bundle = OfflineBootstrapHelper.parseNxAcsBundle(valid)
        assertEquals(2, bundle.schemaVersion)
        assertEquals("nx-abc123", bundle.deviceUid)
        assertEquals("203.0.113.10", bundle.remoteGwAddress)
        assertEquals("10.210.0.1", bundle.mgmtIp)
        assertEquals("0", bundle.cwmpFields["periodicInformEnable"])

        try {
            OfflineBootstrapHelper.parseNxAcsBundle("""{"schema_version":2,"ipsec":{},"cwmp":{}}""")
            fail("Expected IllegalArgumentException for missing required IPsec/CWMP fields")
        } catch (_: IllegalArgumentException) {
            // expected
        }
    }

    @Test
    fun normalizeCertFingerprint() {
        assertEquals("AA:BB:CC", NxRouterClient.normalizeFingerprint("  aa-bb-cc "))
        assertFalse(NxRouterClient.normalizeFingerprint("").isNotBlank())
    }

    @Test
    fun parseRouterUpdateStatusAndBinaryValidation() {
        val raw = """
        {
          "current_version": "2.0.0",
          "latest_version": "2.1.0",
          "tag_name": "v2.1.0",
          "update_available": true,
          "auto_update": false,
          "checking": false,
          "applying": false,
          "stage": "idle",
          "has_rollback": true,
          "last_checked_at": 1735000200.0,
          "error": ""
        }
        """.trimIndent()
        val st = NxRouterJsonMapper.parseRouterUpdateStatus(json.parseToJsonElement(raw).jsonObject)
        assertEquals("2.0.0", st.currentVersion)
        assertEquals("2.1.0", st.latestVersion)
        assertTrue(st.updateAvailable)
        assertFalse(st.autoUpdate)
        assertTrue(st.hasRollback)

        val validElf = ByteArray(72)
        validElf[0] = 0x7f
        validElf[1] = 'E'.code.toByte()
        validElf[2] = 'L'.code.toByte()
        validElf[3] = 'F'.code.toByte()
        validElf[4] = 2
        validElf[5] = 1
        validElf[18] = 0xb7.toByte()
        validElf[19] = 0x00
        assertTrue(OfflineBootstrapHelper.isValidArm64Elf(validElf))
        assertFalse(OfflineBootstrapHelper.isValidArm64Elf("not-elf".toByteArray()))

        val sha = "a".repeat(64)
        assertEquals(sha, OfflineBootstrapHelper.parseSha256SumsLine("$sha  nx-router-linux-arm64\n", "nx-router-linux-arm64"))
        assertEquals(sha, OfflineBootstrapHelper.parseSha256SumsLine("$sha  *dist/nx-router-linux-arm64\n", "nx-router-linux-arm64"))
        assertEquals(null, OfflineBootstrapHelper.parseSha256SumsLine("short  nx-router-linux-arm64\n", "nx-router-linux-arm64"))
    }
}
