package com.nx620v.suite.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ModemParserTest {

    @Test
    fun parseEcellExtractsLteAndEndcNrCells() {
        val raw = "+ECELL: 2," +
            "7,\"01A2B301\",\"1234\",\"724\",\"10\",120,45,0,-380,-40,0,18,0,0,1500," +
            "11,\"00A1B2C30\",\"5678\",\"724\",\"10\",350,62,20,0,0,0,70,0,0,636666\r\nOK"
        val cells = ModemRepository.parseEcell(raw)
        assertEquals(2, cells.size)

        val lte = cells[0]
        assertTrue(lte.isServing)
        assertEquals("B3", lte.band)
        assertEquals(120, lte.pci)
        assertEquals(-95.0, lte.rsrp!!, 0.1)
        assertEquals(-10.0, lte.rsrq!!, 0.1)
        assertEquals(18.0, lte.sinr!!, 0.1)
        assertEquals("Vivo", lte.operator)

        val nr = cells[1]
        assertTrue(nr.isServing)
        assertTrue(nr.band.contains("n78"))
        assertEquals(350, nr.pci)
        assertEquals(-94.0, nr.rsrp!!, 0.1)
        assertEquals(12.0, nr.sinr!!, 0.1)
    }

    @Test
    fun parseEdmfappCaExtractsComboRankAndModulation() {
        val caRaw = """
            +EDMFAPP: 6,4,"NR PCC",78,350,636666,11,11,4,2,3,4,0,1,24,27,18,0,0,15,0,273
            +EDMFAPP: 6,4,"NR SCC 1",2,0,40,497,472850,9,9
        """.trimIndent()
        val measRaw = """
            +EDMFAPP: 6,10,"NR PCC",1,0,-72,62,24,4,0,-90,15,0,74,18
        """.trimIndent()
        val ca = ModemRepository.parseEdmfappCa(caRaw, measRaw)
        assertTrue(ca.active)
        assertTrue(ca.isCa)
        assertEquals(2, ca.carrierCount)
        assertEquals("n78+n40", ca.combo)
        assertEquals(180.0, ca.totalDlBwMhz!!, 0.1)
        assertEquals(4, ca.ri)
        assertEquals("256QAM", ca.dlModName)
        assertEquals("64QAM", ca.ulModName)
        assertEquals(27, ca.dlMcs)
        assertEquals(15, ca.cqi)
        assertEquals(30, ca.scsKhz)
    }

    @Test
    fun parseFanGearFromTpLedMatchesRealColumnFormat() {
        val gear0 = "FAN0 0 0 0 0 1\nFAN1 0 0 0 0 0\nFAN2 0 0 0 0 0"
        val gear1 = "FAN0 0 0 0 0 0\nFAN1 0 0 0 0 1\nFAN2 0 0 0 0 0"
        val gear2 = "FAN0 0 0 0 0 0\nFAN1 0 0 0 0 0\nFAN2 0 0 0 0 1"
        val gear3 = "FAN0 0 0 0 0 0\nFAN1 0 0 0 0 0\nFAN2 0 0 0 0 0"
        assertEquals(0, ModemRepository.parseFanGearFromTpLed(gear0))
        assertEquals(1, ModemRepository.parseFanGearFromTpLed(gear1))
        assertEquals(2, ModemRepository.parseFanGearFromTpLed(gear2))
        assertEquals(3, ModemRepository.parseFanGearFromTpLed(gear3))
    }

    @Test
    fun fanCurveRespectsHysteresisAndEmergencyFailsafe() {
        assertEquals(0, HardwareRepository.computeCurveGear(50.0, 0, 55.0, 65.0, 75.0, 3.0))
        assertEquals(1, HardwareRepository.computeCurveGear(56.0, 0, 55.0, 65.0, 75.0, 3.0))
        assertEquals(2, HardwareRepository.computeCurveGear(66.0, 1, 55.0, 65.0, 75.0, 3.0))
        assertEquals(3, HardwareRepository.computeCurveGear(76.0, 2, 55.0, 65.0, 75.0, 3.0))
        assertEquals(3, HardwareRepository.computeCurveGear(73.0, 3, 55.0, 65.0, 75.0, 3.0))
        assertEquals(2, HardwareRepository.computeCurveGear(71.5, 3, 55.0, 65.0, 75.0, 3.0))
        assertEquals(3, HardwareRepository.computeCurveGear(92.0, 0, 95.0, 96.0, 97.0, 3.0))
    }

    @Test
    fun parseWifi160MhzDevInfoAndNormalizedUtil() {
        val dmesg = "==========wdev(0)==========\nchannel : 36\ncen_ch1 : 50\nvht_bw : (2,2)\nbw : 20/40/80/160C"
        val info = WifiRepository.parseDevInfo5g(dmesg)
        assertNotNull(info)
        assertEquals(36, info.channel)
        assertEquals(50, info.centerChannel)
        assertTrue(info.is160Mhz)

        val dmesg80 = "==========wdev(0)==========\nchannel : 149\ncen_ch1 : 155\nvht_bw : (1,1)\nbw : 20/40/80"
        assertFalse(WifiRepository.parseDevInfo5g(dmesg80).is160Mhz)

        val stat = WifiRepository.parseIwprivStat("CurrentTemperature = 55\nChannel Utilization = 128\n")
        assertEquals(128, stat.utilRaw)
        assertEquals(50, stat.utilPct)
    }

    @Test
    fun parseWifiBase2StatusAndEsimTlvHelpers() {
        val b2 = WifiRepository.parseBase2Status(
            "TMPFS=1\nPRIMED=1\nPRIMED_50=1\nLOCKED=0\n[0x0052]:0x0011\n[0x0190]:0x0064\n[0x0197]:0x0D00\nSTATE=DONE"
        )
        assertTrue(b2.active)
        assertEquals("T4", b2.calibrationMode)
        assertEquals(listOf(50), b2.primedBlocks)

        // Swapped-nibble BCD ICCID decoding & Enable/Delete APDU format
        val rawIccid = EsimRepository.hexToBytes("985510000000000000F1")
        assertEquals("8955010000000000001", EsimRepository.iccidDigits(rawIccid))
        val enableApdu = EsimRepository.buildEnableApdu(1, rawIccid, refresh = 0)
        assertTrue(enableApdu.startsWith("81E29100"))
        assertTrue("BF31" in enableApdu && "A0" in enableApdu)
        val deleteApdu = EsimRepository.buildDeleteApdu(1, rawIccid)
        assertTrue(deleteApdu.startsWith("81E29100"))
        assertTrue("BF33" in deleteApdu)
    }
}
