package com.nx620v.suite

import com.nx620v.suite.core.BootProfileDetector
import com.nx620v.suite.data.CommandCatalogs
import com.nx620v.suite.data.OoklaServer
import com.nx620v.suite.data.SavedBootProfile
import com.nx620v.suite.data.SpeedtestRepository
import com.nx620v.suite.data.WifiRepository
import com.nx620v.suite.update.AppUpdater
import com.nx620v.suite.update.DexMetadata
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayInputStream
import java.util.zip.ZipEntry
import java.util.zip.ZipInputStream

class V120FeaturesTest {

    @Test
    fun commandCatalogsFilterAndDangerDetection() {
        val srs = CommandCatalogs.filter(CommandCatalogs.AT_CATALOG, "SRS_TXPORTSWITCH")
        assertTrue(srs.any { "SBP_UE_CAP_SRS_TXPORTSWITCH" in it.cmd })

        val txp = CommandCatalogs.filter(CommandCatalogs.SSH_CATALOG, "PowerDropCtrl")
        assertTrue(txp.isNotEmpty())

        val tr = CommandCatalogs.filter(CommandCatalogs.TR181_CATALOG, "WIFI_RADIO")
        assertTrue(tr.any { it.cmd == "DEV2_WIFI_RADIO" })

        assertTrue(CommandCatalogs.isDangerous("AT+CFUN=4", CommandCatalogs.AT_CATALOG))
        assertTrue(CommandCatalogs.isDangerous("reboot", CommandCatalogs.SSH_CATALOG))
        assertFalse(CommandCatalogs.isDangerous("AT+ECELL", CommandCatalogs.AT_CATALOG))
    }

    @Test
    fun speedtestCsvParseAndSearchRanking() {
        val csv = """
            id,sponsor,name,country,cc,host
            30306,"Grupo GTD","São Paulo",Brazil,BR,sp.gtd.net.br:8080
            12345,"Claro","Rio de Janeiro",Brazil,BR,rj.claro.com.br:8080
            99999,"Global ISP","New York",United States,US,ny.global.com:8080
        """.trimIndent()
        val parsed = SpeedtestRepository.parseServersCsv(csv)
        assertEquals(3, parsed.size)
        assertEquals("Grupo GTD", parsed[0].name)
        assertEquals("São Paulo", parsed[0].location)

        val nearby = listOf(
            OoklaServer(12345, "Claro", "Rio de Janeiro", "Brazil", "rj.claro.com.br:8080", "BR", isNearby = true)
        )

        // Exact ID search ranks exact match first
        val byId = SpeedtestRepository.searchServers("30306", nearby, parsed)
        assertEquals(30306, byId.first().id)

        // Accent-insensitive search ("sao paulo") matches "São Paulo"
        val byCity = SpeedtestRepository.searchServers("sao paulo", nearby, parsed)
        assertEquals(1, byCity.size)
        assertEquals(30306, byCity.first().id)

        // Empty query puts nearby first, then BR, then global
        val all = SpeedtestRepository.searchServers("", nearby, parsed)
        assertEquals(listOf(12345, 30306, 99999), all.map { it.id })
    }

    @Test
    fun bootProfileDetectorLifecycle() {
        val profile = SavedBootProfile(wifi160Enabled = true, wifi160Channel = 36, cpuGovernor = "performance")

        // First observation records baseline without falsely prompting
        val first = BootProfileDetector.evaluate(
            uptimeSec = 3600L,
            nowEpochSec = 1_700_003_600L,
            lastUptimeSec = null,
            lastBootEpochSec = null,
            dismissedBootEpochSec = null,
            profile = profile,
        )
        assertFalse(first.rebootDetected)
        assertFalse(first.prompt.pending)
        assertEquals(1_700_000_000L, first.newLastBootEpochSec)

        // Normal progression does not fire
        val steady = BootProfileDetector.evaluate(
            uptimeSec = 3620L,
            nowEpochSec = 1_700_003_620L,
            lastUptimeSec = first.newLastUptimeSec,
            lastBootEpochSec = first.newLastBootEpochSec,
            dismissedBootEpochSec = first.newDismissedBootEpochSec,
            profile = profile,
        )
        assertFalse(steady.rebootDetected)
        assertFalse(steady.prompt.pending)

        // Router rebooted (uptime dropped from 3620 to 45) -> triggers prompt
        val rebooted = BootProfileDetector.evaluate(
            uptimeSec = 45L,
            nowEpochSec = 1_700_003_700L,
            lastUptimeSec = steady.newLastUptimeSec,
            lastBootEpochSec = steady.newLastBootEpochSec,
            dismissedBootEpochSec = steady.newDismissedBootEpochSec,
            profile = profile,
        )
        assertTrue(rebooted.rebootDetected)
        assertTrue(rebooted.prompt.pending)
        assertEquals(2, rebooted.prompt.items.size)

        // After dismissing that boot epoch, prompt clears
        val dismissed = BootProfileDetector.evaluate(
            uptimeSec = 60L,
            nowEpochSec = 1_700_003_715L,
            lastUptimeSec = rebooted.newLastUptimeSec,
            lastBootEpochSec = rebooted.newLastBootEpochSec,
            dismissedBootEpochSec = rebooted.newLastBootEpochSec,
            profile = profile,
        )
        assertFalse(dismissed.prompt.pending)
    }

    @Test
    fun wifiTxPowerInfoParserReadsRealPowerDrop() {
        val dmesg = """
            [ 1234.56] Percentage: Enable
            [ 1234.57] Power Drop: -3 [dbm]
        """.trimIndent()
        val (pctEn, drop) = WifiRepository.parseTxPowerInfo(dmesg)
        assertEquals(true, pctEn)
        assertEquals(-3, drop)
    }

    @Test
    fun appUpdaterSemverAndReleaseJsonAndDexMetadata() {
        assertEquals(10200, AppUpdater.parseVersionCode("v1.2.0"))
        assertEquals(10103, AppUpdater.parseVersionCode("1.1.3"))
        assertEquals(20512, AppUpdater.parseVersionCode("v2.5.12-beta"))

        val json = """
            {
              "tag_name": "v1.3.0",
              "html_url": "https://github.com/londresarthur/nx620v-suite/releases/tag/v1.3.0",
              "body": "Release notes here",
              "published_at": "2026-12-28T00:00:00Z",
              "assets": [
                {
                  "name": "nx620v-suite-v1.3.0-release.apk",
                  "size": 12345678,
                  "browser_download_url": "https://example.com/app.apk"
                },
                {
                  "name": "nx620v-suite-v1.3.0-release.apk.sha256",
                  "size": 96,
                  "browser_download_url": "https://example.com/app.apk.sha256"
                }
              ]
            }
        """.trimIndent()
        val rel = AppUpdater.parseGitHubReleaseJson(json)
        assertNotNull(rel)
        assertEquals(10300, rel!!.versionCode)
        assertEquals("1.3.0", rel.versionName)
        assertEquals("https://example.com/app.apk", rel.apkUrl)
        assertEquals("https://example.com/app.apk.sha256", rel.sha256Url)

        assertNull(AppUpdater.parseGitHubReleaseJson("""{"tag_name":"v1.3.0","assets":[]}"""))

        // Verify base.dm stores primary.prof and primary.profm uncompressed
        val prof = byteArrayOf('p'.code.toByte(), 'r'.code.toByte(), 'o'.code.toByte(), 0, 1, 2, 3, 4)
        val profm = byteArrayOf('p'.code.toByte(), 'r'.code.toByte(), 'm'.code.toByte(), 0, 5, 6)
        val dm = DexMetadata.buildDmArchive(prof, profm)
        val entries = mutableMapOf<String, Pair<Int, ByteArray>>()
        ZipInputStream(ByteArrayInputStream(dm)).use { zis ->
            while (true) {
                val e = zis.nextEntry ?: break
                entries[e.name] = e.method to zis.readBytes()
            }
        }
        assertTrue("primary.prof" in entries)
        assertTrue("primary.profm" in entries)
        assertEquals(ZipEntry.STORED, entries["primary.prof"]!!.first)
        assertEquals(ZipEntry.STORED, entries["primary.profm"]!!.first)
    }
}
