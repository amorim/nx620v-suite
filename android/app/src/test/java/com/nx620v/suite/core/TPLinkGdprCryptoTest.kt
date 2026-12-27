package com.nx620v.suite.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class TPLinkGdprCryptoTest {

    @Test
    fun md5HexMatchesStandardDigest() {
        assertEquals("21232f297a57a5a743894a0e4a801fc3", TPLinkGdprCrypto.md5Hex("admin"))
    }

    @Test
    fun aesRoundTripWith16DigitAsciiKeyAndIv() {
        val key = "1234567890123456"
        val iv = "6543210987654321"
        val msg = "{\"operation\":\"go\",\"oid\":\"DEV2_DEV_INFO\"}\r\n"
        val enc = TPLinkGdprCrypto.aesEncrypt(msg, key, iv)
        val dec = TPLinkGdprCrypto.aesDecrypt(enc, key, iv)
        assertEquals(msg, dec)
    }

    @Test
    fun rsaNopad512Produces128HexCharsPer64ByteChunk() {
        // 512-bit modulus (128 hex chars)
        val nHex = "d5a3b2c1".repeat(16)
        val eHex = "010001"
        val shortSig = TPLinkGdprCrypto.rsaEncryptNopad512("h=abc&s=123", nHex, eHex)
        assertEquals(128, shortSig.length)
        assertTrue(shortSig.all { it in '0'..'9' || it in 'a'..'f' })

        // 65-byte input spans 2 blocks -> 256 hex chars
        val twoBlockSig = TPLinkGdprCrypto.rsaEncryptNopad512("A".repeat(65), nHex, eHex)
        assertEquals(256, twoBlockSig.length)
    }
}
