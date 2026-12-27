package com.nx620v.suite.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

class RfCalcTest {

    @Test
    fun earfcnLookupResolvesBandAndFrequency() {
        val b3 = RfCalc.earfcnToInfo(1500)
        assertNotNull(b3)
        assertEquals(3, b3!!.first.band)
        assertEquals(1835.0, b3.second, 0.01)

        val b28 = RfCalc.earfcnToInfo(9410)
        assertNotNull(b28)
        assertEquals(28, b28!!.first.band)
        assertEquals(778.0, b28.second, 0.01)
    }

    @Test
    fun nrarfcnLookupResolvesN78() {
        val (freq, bands) = RfCalc.nrarfcnToBands(636666)
        assertNotNull(freq)
        assertEquals(3549.99, freq!!, 0.02)
        assertTrue("n78" in bands)
        assertTrue("n77" in bands)
    }

    @Test
    fun uarfcnLookupResolvesW5() {
        val w5 = RfCalc.uarfcnToInfo(4379)
        assertNotNull(w5)
        assertEquals(5, w5!!.first.band)
        assertEquals(875.8, w5.second, 0.05)
    }

    @Test
    fun epbsehBitmaskEncodeDecodeRoundTrip() {
        val lteHex = RfCalc.encodeEpbsehWords(RfCalc.SUPPORTED_LTE_BANDS, 2)
        assertEquals(RfCalc.DEFAULT_EPBSEH_LTE, lteHex)
        assertEquals(RfCalc.SUPPORTED_LTE_BANDS, RfCalc.decodeEpbsehWords(lteHex))

        val nrHex = RfCalc.encodeEpbsehWords(RfCalc.SUPPORTED_NR_BANDS, 3)
        assertEquals(RfCalc.DEFAULT_EPBSEH_NR, nrHex)
        assertEquals(RfCalc.SUPPORTED_NR_BANDS, RfCalc.decodeEpbsehWords(nrHex))
    }

    @Test
    fun decodeEpbsehResponseParsesAtOutput() {
        val resp = "+EPBSEH: \"0000009a\",\"00000091\",\"880800D5000007A0\",\"080800D5000001A000003000\"\r\nOK"
        val parsed = RfCalc.decodeEpbsehResponse(resp)
        assertNotNull(parsed)
        assertEquals(RfCalc.SUPPORTED_LTE_BANDS, parsed!!.lte)
        assertEquals(RfCalc.SUPPORTED_NR_BANDS, parsed.nr)
        assertEquals(RfCalc.SUPPORTED_UMTS_BANDS, parsed.umts)
    }
}
