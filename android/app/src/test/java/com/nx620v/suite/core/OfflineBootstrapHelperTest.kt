package com.nx620v.suite.core

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayInputStream
import java.util.zip.ZipInputStream

class OfflineBootstrapHelperTest {
    @Test
    fun compressZipSingleRoundTripsPayload() {
        val raw = "nx620v-router-binary-chunk-0123456789".repeat(1024).toByteArray(Charsets.UTF_8)
        val zipped = OfflineBootstrapHelper.compressZipSingle("nx-router.new", raw)
        assertTrue("Expected ZIP smaller than raw payload", zipped.size < raw.size)
        assertEquals("Expected PKZIP flags=0x0000 for BusyBox unzip compatibility", 0, zipped[6].toInt())
        assertEquals("Expected PKZIP flags=0x0000 for BusyBox unzip compatibility", 0, zipped[7].toInt())

        ZipInputStream(ByteArrayInputStream(zipped)).use { zis ->
            val entry = zis.nextEntry
            assertEquals("nx-router.new", entry?.name)
            val extracted = zis.readBytes()
            assertArrayEquals(raw, extracted)
        }
    }
}
