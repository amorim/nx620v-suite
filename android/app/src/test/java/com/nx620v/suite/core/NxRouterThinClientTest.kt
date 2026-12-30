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

    @Test
    fun parseTelemetryExtraRfChainsAndThrottlingWarnings() {
        val raw = """
        {
          "ts": 1735000300.0,
          "throttling": {
            "state": "warning",
            "active_labels": ["CPU Freq Cap"],
            "trm_warnings": ["PA quente"],
            "devices": []
          },
          "extra_rf": {
            "lte_rsrp_chains": "+QNWCFG: \"lte_rsrp\",-89,-91,-93,-95\nOK",
            "nr_ssb_rsrp_chains": "+QNWCFG: \"nr5g_ssb_rsrp\",-81,-84,-86,-88\nOK",
            "errc_nr_meas": "+ERRC: 1,78,630000",
            "lte_mimo": "+EGMC: \"rx_mimo_set\",1,1,1,1,1,1",
            "nr_mimo_downgrade": "+ESBP: 0",
            "ca_band_info": "B3(20MHz) + n78(100MHz)",
            "fast_dormancy": "+EFD: 255,0"
          }
        }
        """.trimIndent()
        val snap = NxRouterJsonMapper.parseTelemetry(json.parseToJsonElement(raw).jsonObject)
        assertEquals(listOf(-89.0, -91.0, -93.0, -95.0), snap.antennaChains.lteRsrp)
        assertEquals(listOf(-81.0, -84.0, -86.0, -88.0), snap.antennaChains.nrRsrp)
        assertEquals("+ERRC: 1,78,630000", snap.antennaChains.errcNrMeas)
        assertEquals("+EGMC: \"rx_mimo_set\",1,1,1,1,1,1", snap.antennaChains.lteMimoRaw)
        assertEquals("+ESBP: 0", snap.antennaChains.nrMimoRaw)
        assertEquals("B3(20MHz) + n78(100MHz)", snap.antennaChains.caBandInfo)
        assertEquals(listOf("PA quente"), snap.throttling.warnings)
    }

    @Test
    fun parseRealGoHardwareOverviewFanPrivacyLanClientsRfPerfBandScanAnatel() {
        val hwRaw = """
        {
          "cpufreq": {"cur_mhz": 2000, "governor": "schedutil", "available_governors": ["schedutil", "performance"]},
          "hwnat": {"enabled": true},
          "switch_rtl8367s": {"hw_led": 1, "port_mirror": 0},
          "master_led": 1,
          "antenna": {"main_gpio": 0, "div_gpio": 0, "tr181_type": "0"},
          "wan_cfg": {"roamingEnabled": "1", "imsSwitch": "1", "antennaType": "0"},
          "ethernet_ports": [{"id": "eth1", "label": "LAN 2.5G", "up": true, "speed_short": "2.5G", "speed_mbps": 2500, "duplex": "Full"}],
          "arp": [
            {"ip": "192.168.1.10", "flags": "0x2", "mac": "aa:bb:cc:dd:ee:01", "dev": "br0"},
            {"ip": "192.168.1.99", "flags": "0x0", "mac": "00:00:00:00:00:00", "dev": "br0"}
          ],
          "dhcp_clients": [
            {"IPAddress": "192.168.1.10", "chaddr": "AA:BB:CC:DD:EE:01", "hostName": "Workstation"}
          ],
          "leds": [{"name": "status:blue", "brightness": 1, "max_brightness": 1, "trigger": "none", "triggers": ["none", "timer"]}],
          "fan": {
            "mode": "curve", "gear": 2, "gear_name": "MID", "pct": 65, "rpm": 2400, "peak_temp": 66.5,
            "emergency_override": false, "boost_active": false,
            "config": {"mode": "curve", "manual_gear": 2, "temp_low": 55, "temp_mid": 65, "temp_turbo": 72, "hysteresis": 3}
          },
          "privacy": {
            "locked": false,
            "tr181": {"enableCWMP": "1", "fwCheckEnable": "0", "fwAutoUpgradeEnable": "0", "bulkDataEnable": "0"},
            "daemons": [{"name": "cwmp", "running": true, "paused": false, "pid": "1234"}]
          }
        }
        """.trimIndent()
        val hwObj = json.parseToJsonElement(hwRaw).jsonObject
        val hw = NxRouterJsonMapper.parseHardware(hwObj)
        assertEquals(2000, hw.cpuFreq.curMhz)
        assertEquals("schedutil", hw.cpuFreq.governor)
        assertEquals(listOf("schedutil", "performance"), hw.cpuFreq.availableGovernors)
        assertEquals(true, hw.hwnatEnabled)
        assertEquals(1, hw.switchHwLed)
        assertEquals(0, hw.switchPortMirror)
        assertEquals("0", hw.antennaType)
        assertEquals(0, hw.antennaMainGpio)
        assertEquals(true, hw.roamingEnabled)
        assertEquals(true, hw.imsSwitch)
        assertEquals(1, hw.ethPorts.size)
        assertEquals(2500, hw.ethPorts[0].speedMbps)
        assertEquals(1, hw.leds.size)
        assertEquals("curve", hw.fan.mode)
        assertEquals(2, hw.fan.actualGear)
        assertEquals("MID", hw.fan.gearName)
        assertEquals(65, hw.fan.pct)
        assertEquals(55.0, hw.fan.tempLow!!, 0.01)
        assertEquals(72.0, hw.fan.tempTurbo!!, 0.01)
        assertEquals(true, hw.privacy.cwmpEnabled)
        assertEquals(false, hw.privacy.fwCheckEnabled)

        val lan = NxRouterJsonMapper.parseLanClients(hwObj)
        assertEquals(1, lan.size)
        assertEquals("Workstation", lan[0].hostname)
        assertEquals("192.168.1.10", lan[0].ip)

        val rfPerfRaw = """
        {
          "ok": true, "state": "partial", "active_blocks": 1, "total_blocks": 2, "pusch_lbrm_disabled": 0,
          "blocks": {
            "nr_srs_tx": {"label": "SRS Tx Switching", "description": "1T4R", "active": true, "nvram_active": true},
            "nr_ul_256qam": {"label": "NR UL 256QAM", "description": "256QAM UL", "active": false, "nvram_active": false}
          }
        }
        """.trimIndent()
        val rfPerf = NxRouterJsonMapper.parseRfPerf(json.parseToJsonElement(rfPerfRaw).jsonObject)
        assertEquals(2, rfPerf.blocks.size)
        assertEquals("nr_srs_tx", rfPerf.blocks[0].key)
        assertTrue(rfPerf.blocks[0].active)

        val scanRaw = """
        {
          "results": {
            "3": [{"is_serving": true, "rsrp": -88.0, "sinr": 14.5, "pci": 120, "arfcn": 1301}],
            "1": [{"is_serving": false, "rsrp": -95.0, "sinr": 9.0, "pci": 42, "arfcn": 250}]
          }
        }
        """.trimIndent()
        val scan = NxRouterJsonMapper.parseBandScan(json.parseToJsonElement(scanRaw).jsonObject)
        assertEquals(2, scan.size)
        assertEquals(1, scan[0].band)
        assertEquals(3, scan[1].band)
        assertEquals(-88.0, scan[1].rsrp!!, 0.01)
        assertEquals(1301, scan[1].earfcn)

        val anatelSyncRaw = """{"running": true, "phase": "importing", "progress": 42.5, "imported": 1200, "error": ""}"""
        val syncState = NxRouterJsonMapper.parseAnatelSync(json.parseToJsonElement(anatelSyncRaw).jsonObject)
        assertTrue(syncState.running)
        assertEquals(43, syncState.progress)
        assertEquals(1200, syncState.imported)

        val sitesRaw = """
        {
          "count": 1,
          "sites": [{"station_id": 99, "entity": "TIM", "city": "SP", "uf": "SP", "address": "Av", "lat": -23.5, "lon": -46.6, "bands_text": "n78", "vendors_text": "ERICSSON", "has_massive_mimo": true, "techs": []}]
        }
        """.trimIndent()
        val sites = NxRouterJsonMapper.parseAnatelSites(json.parseToJsonElement(sitesRaw).jsonObject)
        assertEquals("ERICSSON", sites[0].vendors)

        val wgRaw = """
        {
          "active": true, "mode": "server", "active_mode": "server", "engine": "wireguard-go",
          "engine_available": true, "iface": "wg0", "mtu": 1420, "boot_reapply": true, "error": "",
          "wan": {"type": "cgnat", "ipv4": "100.64.1.2", "ipv6": "2804:1::1", "ipv6_direct": true, "iface": "ccmni2", "mtu": 1500, "suggested_mtu": 1420, "lan_cidr": "192.168.1.0/24"},
          "total_rx_bytes": 1024, "total_tx_bytes": 2048, "active_peers": 1,
          "server": {
            "enabled": true, "listen_port": 51820, "address_v4": "10.66.66.1/24", "address_v6": "fd42:62:62::1/64",
            "dns": "1.1.1.1", "mtu": 0, "endpoint": "vpn.example.com", "allow_panel_access": true,
            "public_key": "PUBKEY123",
            "peers": [{"id": "p-1", "name": "Celular", "enabled": true, "access_mode": "split", "address_v4": "10.66.66.2/32", "public_key": "PPUB1", "has_preshared_key": true, "privkey_wiped": false, "rx_bytes": 1024, "tx_bytes": 2048, "last_handshake_sec": 1735000000, "online": true}]
          },
          "client": {"configured": false, "enabled": false, "persistent_keepalive": 25}
        }
        """.trimIndent()
        val wg = NxRouterJsonMapper.parseWireguardStatus(json.parseToJsonElement(wgRaw).jsonObject)
        assertTrue(wg.active)
        assertEquals("server", wg.activeMode)
        assertEquals("cgnat", wg.wan.type)
        assertTrue(wg.wan.ipv6Direct)
        assertTrue(wg.server.allowPanelAccess)
        assertEquals(1, wg.server.peers.size)
        assertEquals("Celular", wg.server.peers[0].name)
        assertTrue(wg.server.peers[0].online)
    }
}
