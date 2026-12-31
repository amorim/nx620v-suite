package com.nx620v.suite.core

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RmfMapperTest {

    @Test
    fun parseTelemetryHandlesStringBandsTacDecUlcaAndPower() {
        val raw = """
            {
              "ts": 1700000000.0,
              "bands": {
                "umts": ["W1", "W8"],
                "lte": ["B1", "B3", "B28"],
                "nr": ["N78"]
              },
              "serving": {
                "is_serving": true,
                "rat": 7,
                "rat_name": "4G LTE",
                "tac": "C58F",
                "tac_dec": 50575,
                "band": "B3",
                "pci": 120
              },
              "ca": {
                "active": true,
                "is_ca": true,
                "is_ulca": true,
                "ul_carrier_count": 2,
                "ul_combo": "B3+B28",
                "active_ul_bw_mhz": 30.0,
                "carriers": [
                  {"label": "LTE PCC", "role": "PCC", "tech": "LTE", "is_pcc": true, "band": "B3", "dl_bw_mhz": 20.0, "ul_state": 2, "ul_active": true},
                  {"label": "LTE SCC1", "role": "SCC1", "tech": "LTE", "is_pcc": false, "band": "B28", "dl_bw_mhz": 10.0, "ul_state": 2, "ul_active": true}
                ]
              },
              "power": {
                "available": true,
                "source": "mt635x-auxadc",
                "measured_only": true,
                "vsys_mv": 3888.0,
                "vsys_raw": 23594,
                "vsys_min_mv": 3875.0,
                "vsys_max_mv": 3890.0,
                "vsys_droop_mv": 15.0,
                "vsys_samples": 12,
                "channels": [
                  {"id": "vsys", "channel": "BATADC", "name": "Entrada PMIC (VSYS)", "label": "Entrada PMIC (VSYS)", "group": "input", "unit": "V", "mv": 3888.0, "v": 3.888, "raw": 23594, "state": "measured"},
                  {"id": "tsx_crystal", "channel": "TSX_TEMP", "name": "Cristal RF TSX (26 MHz)", "label": "Cristal RF TSX (26 MHz)", "group": "crystal", "unit": "mV", "mv": 461.0, "v": 0.461, "raw": 8319, "state": "measured"}
                ]
              },
              "hw_sensors": {
                "thermal_zones": [
                  {"id": "soc_max", "zone": "thermal_zone0", "label": "SoC Max", "group": "soc", "temp_c": 57.6, "passive_trip_c": 95.0, "critical_trip_c": 122.0, "headroom_c": 37.4}
                ],
                "cpu_residency": {
                  "available": true,
                  "cur_mhz": 1387,
                  "total_ticks": 1000,
                  "total_trans": 42,
                  "states": [
                    {"mhz": 500, "ticks": 750, "pct": 75.0},
                    {"mhz": 2000, "ticks": 250, "pct": 25.0}
                  ]
                },
                "pcie_links": [
                  {"slot": "0000:01:00.0", "vendor": "0x14c3", "device": "0x7915", "label": "MediaTek MT7915 Wi-Fi 6", "is_bridge": false, "cur_speed": "5 GT/s", "cur_width": 1, "max_speed": "5 GT/s", "max_width": 1, "degraded": false}
                ]
              }
            }
        """.trimIndent()

        val tel = NxRouterJsonMapper.parseTelemetry(Json.parseToJsonElement(raw).jsonObject)
        assertEquals(listOf(1, 3, 28), tel.bands?.lte)
        assertEquals(listOf(78), tel.bands?.nr)
        assertEquals(listOf(1, 8), tel.bands?.umts)
        assertEquals("C58F", tel.serving?.tac)
        assertEquals(50575, tel.serving?.tacDec)
        assertTrue(tel.ca.isUlca)
        assertEquals(2, tel.ca.ulCarrierCount)
        assertEquals("B3+B28", tel.ca.ulCombo)
        assertEquals(30.0, tel.ca.activeUlBwMhz ?: 0.0, 0.01)
        assertTrue(tel.ca.carriers.all { it.ulActive })
        assertTrue(tel.power.available)
        assertTrue(tel.power.measuredOnly)
        assertEquals(3888.0, tel.power.vsysMv ?: 0.0, 0.1)
        assertEquals(15.0, tel.power.vsysDroopMv ?: 0.0, 0.1)
        assertEquals(2, tel.power.rails.size)
        assertEquals(1, tel.hwSensors.thermalZones.size)
        assertEquals(37.4, tel.hwSensors.thermalZones[0].headroomC ?: 0.0, 0.1)
        assertTrue(tel.hwSensors.cpuResidency.available)
        assertEquals(2, tel.hwSensors.cpuResidency.states.size)
        assertEquals(1, tel.hwSensors.pcieLinks.size)
        assertFalse(tel.hwSensors.pcieLinks[0].degraded)
    }

    @Test
    fun parseWireguardHealthCheckAndConfigProfiles() {
        val wgRaw = """
            {
              "active": true,
              "mode": "client",
              "active_mode": "client",
              "boot_reapply": false,
              "client_profiles": [
                {
                  "id": "p1",
                  "name": "VPN Casa",
                  "active": true,
                  "online": true,
                  "require_tunnel_internet": true,
                  "kill_switch": false
                }
              ],
              "client": {
                "configured": true,
                "enabled": true,
                "online": true,
                "require_tunnel_internet": true,
                "tunnel_health": "fallback",
                "tunnel_routing_active": false,
                "tunnel_health_failures": 3
              }
            }
        """.trimIndent()
        val wg = NxRouterJsonMapper.parseWireguardStatus(Json.parseToJsonElement(wgRaw).jsonObject)
        assertTrue(wg.clientProfiles.first().requireTunnelInternet)
        assertFalse(wg.clientProfiles.first().killSwitch)
        assertEquals("fallback", wg.client.tunnelHealth)
        assertFalse(wg.client.tunnelRoutingActive)
        assertEquals(3, wg.client.tunnelHealthFailures)

        val profRaw = """
            {
              "presets": [
                {
                  "id": 7,
                  "name": "Campo 5G",
                  "description": "Perfil completo",
                  "config": {
                    "type": "profile",
                    "radio": {"rat": "5g4g"},
                    "hardware": {"fan_mode": "curve"},
                    "wifi": {"wifi_160_enabled": false}
                  }
                }
              ]
            }
        """.trimIndent()
        val profiles = NxRouterJsonMapper.parseConfigProfiles(Json.parseToJsonElement(profRaw).jsonObject)
        assertEquals(1, profiles.size)
        assertEquals("Campo 5G", profiles[0].name)
        assertEquals(listOf("Rádio", "Hardware", "Wi-Fi"), profiles[0].sections)
    }
}
