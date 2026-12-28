package com.nx620v.suite

import com.nx620v.suite.core.BootProfileDetector
import com.nx620v.suite.data.CommandCatalogs
import com.nx620v.suite.data.ModemRepository
import com.nx620v.suite.data.NetloadRepository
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
        assertTrue(CommandCatalogs.AT_CATALOG.size >= 300)
        assertTrue(CommandCatalogs.SSH_CATALOG.size >= 200)
        assertTrue(CommandCatalogs.TR181_CATALOG.size >= 40)
        assertTrue(CommandCatalogs.ESBP_CATALOG.size >= 20)

        val srs = CommandCatalogs.filter(CommandCatalogs.AT_CATALOG, "SRS_TXPORTSWITCH")
        assertTrue(srs.any { "SBP_UE_CAP_SRS_TXPORTSWITCH" in it.cmd })

        val txp = CommandCatalogs.filter(CommandCatalogs.SSH_CATALOG, "PowerDropCtrl")
        assertTrue(txp.isNotEmpty())

        val mobileCli = CommandCatalogs.filter(CommandCatalogs.SSH_CATALOG, "get_all_stat", categoryPrefix = "mobile_cli")
        assertTrue(mobileCli.isNotEmpty())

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

    @Test
    fun netloadCatalogStatusParsingAndControlSpec() {
        assertEquals(63, NetloadRepository.SERVERS.size)
        val sao = NetloadRepository.findServer("sao")
        assertEquals("sao", sao.code)
        assertEquals("138.199.4.1", sao.ip)
        assertEquals("sao", NetloadRepository.findServer("unknown").code)

        val aliveRaw = """
            ALIVE=1
            {"run_id":"nl_42","pid":777,"status":"running","server_code":"sao","threads":8,"active_threads":8,"current_mbps":450.5,"peak_mbps":480.0,"history":[350.0,450.5]}
        """.trimIndent()
        val live = NetloadRepository.parseRouterStatus(aliveRaw)
        assertTrue(live.running)
        assertFalse(live.paused)
        assertEquals("running", live.status)
        assertEquals("nl_42", live.runId)
        assertEquals(listOf(350.0, 450.5), live.history)

        // Process dead (ALIVE=0) -> normalizes stale running state to stopped
        val dead = NetloadRepository.parseRouterStatus(aliveRaw.replace("ALIVE=1", "ALIVE=0"))
        assertFalse(dead.running)
        assertEquals("stopped", dead.status)
        assertEquals(0, dead.activeThreads)
        assertEquals(0.0, dead.currentMbps, 0.001)

        val spec = NetloadRepository.buildControlSpec(pause = true, rateMbps = 100.0, threads = 16, extendSec = 600L)
        assertEquals("pause=1;rate_mbps=100.00;threads=16;extend_sec=600", spec)

        // Null error_msg must not become literal "null"
        val nullErr = NetloadRepository.parseRouterStatus("""ALIVE=0
{"status":"error","error_msg":null,"history":[10.0,null]}""")
        assertEquals("", nullErr.errorMsg)
        assertEquals(listOf(10.0), nullErr.history)

        // validateCustomUrl blocks CRLF, private/loopback IPs, userinfo, and non-HTTP schemes
        assertEquals("https://example.com/file.bin", NetloadRepository.validateCustomUrl("https://example.com/file.bin").first)
        for (bad in listOf(
            "https://example.com/\r\nX-Test: 1",
            "http://127.0.0.1/file",
            "http://192.168.1.1/file",
            "http://localhost/file",
            "https://user:pass@example.com/file",
            "ftp://example.com/file",
        )) {
            var threw = false
            try {
                NetloadRepository.validateCustomUrl(bad)
            } catch (_: IllegalArgumentException) {
                threw = true
            }
            assertTrue("Expected reject for $bad", threw)
        }
    }

    @Test
    fun securityBlacklistsCatalogInvariantsAndCsvBom() {
        // SshBridge AT+EGMC hang blacklist catches quotes, single quotes, unquoted, and chained commands
        for (bad in listOf(
            """AT+EGMC=0,"mpr_ctrl"""",
            "AT+EGMC=0,'mpr_ctrl'",
            "AT+EGMC=0, mpr_ctrl",
            """AT+ECELL;+EGMC=0,"mpr_ctrl"""",
            """AT+EGMC=0,"EndcMaxPwr"""",
        )) {
            assertTrue("Expected blocked AT: $bad", com.nx620v.suite.core.SshBridge.isBlockedAtCommand(bad))
        }
        assertFalse(com.nx620v.suite.core.SshBridge.isBlockedAtCommand("""AT+EGMC=0,"nr_lpwr""""))

        // 2.4 GHz iwpriv commands must target ra0, not rai0
        val bad24 = com.nx620v.suite.data.CommandCatalogs.SSH_CATALOG.filter { entry ->
            entry.cmd.startsWith("iwpriv rai0 set ") &&
                listOf("HtBssCoex=", "ShortSlot=", "CountryRegion=").any { it in entry.cmd }
        }
        assertTrue("2.4 GHz iwpriv commands must use ra0: ${bad24.map { it.cmd }}", bad24.isEmpty())

        // No duplicate commands in catalogs
        assertEquals(
            com.nx620v.suite.data.CommandCatalogs.AT_CATALOG.size,
            com.nx620v.suite.data.CommandCatalogs.AT_CATALOG.map { it.cmd }.toSet().size,
        )
        assertEquals(
            com.nx620v.suite.data.CommandCatalogs.SSH_CATALOG.size,
            com.nx620v.suite.data.CommandCatalogs.SSH_CATALOG.map { it.cmd }.toSet().size,
        )

        // Parameterized dangerous AT commands caught by fallback
        assertTrue(com.nx620v.suite.data.CommandCatalogs.isDangerous("""AT+ECLCK="SC",0,"1234"""", emptyList()))
        assertTrue(com.nx620v.suite.data.CommandCatalogs.isDangerous("AT+CGLA=1,4,\"00A4\"", emptyList()))

        // CSV with UTF-8 BOM parses properly
        val bomCsv = "\uFEFFid,sponsor,name,country,cc,host\n30306,\"Vivo Fibra\",\"São Paulo\",Brazil,BR,sp.vivo.com:8080\n"
        val parsed = com.nx620v.suite.data.SpeedtestRepository.parseServersCsv(bomCsv)
        assertEquals(1, parsed.size)
        assertEquals(30306, parsed[0].id)

        // AppUpdater.parseVersionCode anchored and bounded
        assertEquals(10201, AppUpdater.parseVersionCode("v1.2.1"))
        assertEquals(10300, AppUpdater.parseVersionCode("v1.3"))
        assertEquals(0, AppUpdater.parseVersionCode("v1.2.100"))
        assertEquals(0, AppUpdater.parseVersionCode("foo-2026.12.27-v1.3.0"))
        assertNull(AppUpdater.parseGitHubReleaseJson("""{"tag_name":"v1.3.0","body":null,"assets":[{"name":"a.apk","browser_download_url":"http://insecure/a.apk","size":123}]}"""))
    }

    @Test
    fun fastRebootClearsDismissedAndRfPerfParsesNvramFlags() {
        val profile = SavedBootProfile(rfPerfBlocks = setOf("srs", "ca_endc"))
        assertEquals(listOf("rf_perf"), profile.toPromptItems().map { it.key })

        // Fast reboot (< 90s epoch shift): uptime dropped 60 -> 15 must clear dismissed and trigger prompt
        val fastReboot = BootProfileDetector.evaluate(
            uptimeSec = 15L,
            nowEpochSec = 1_700_000_060L,
            lastUptimeSec = 60L,
            lastBootEpochSec = 1_700_000_000L,
            dismissedBootEpochSec = 1_700_000_000L,
            profile = profile,
        )
        assertTrue(fastReboot.rebootDetected)
        assertTrue(fastReboot.clearDismissed)
        assertNull(fastReboot.newDismissedBootEpochSec)
        assertTrue(fastReboot.prompt.pending)
        assertEquals(listOf("rf_perf"), fastReboot.prompt.items.map { it.key })

        val allFlags = ModemRepository.RF_PERF_BLOCKS.values.flatMap { it.flags.keys } + ModemRepository.RF_PERF_GUARD_FLAG
        val nvramTarget = mutableMapOf<String, Int>()
        ModemRepository.RF_PERF_BLOCKS.forEach { (_, def) ->
            def.flags.forEach { (flag, pair) ->
                nvramTarget[flag] = pair.first
            }
        }
        nvramTarget[ModemRepository.RF_PERF_GUARD_FLAG] = 0

        val parsed = ModemRepository.parseRfPerfProfile(
            allFlags = allFlags,
            nvramOuts = allFlags.map { "+ESBP: ${nvramTarget[it]}\nOK" },
        )
        assertEquals(7, parsed.activeBlocks)
        assertEquals(7, parsed.totalBlocks)
        assertEquals("max", parsed.state)
        assertEquals(0, parsed.puschLbrmDisabled)
        assertTrue(parsed.blocks.all { it.nvramActive && it.active })
        assertEquals(8 to 6, ModemRepository.RF_PERF_FLAG_MODES["SBP_CONFIG_INTER_INTRA_UL_CA_DISABLE"])
        assertEquals(0 to 255, ModemRepository.RF_PERF_BLOCKS["ul_ca_4g"]!!.flags["SBP_CONFIG_INTER_INTRA_UL_CA_DISABLE"])
        assertEquals(1 to 0, ModemRepository.RF_PERF_BLOCKS["ul_ca_4g"]!!.flags["SBP_SKIP_GLOBAL_SKU_CA_BAND_CUSTOMIZATION"])
        assertEquals(0 to 1, ModemRepository.RF_PERF_BLOCKS["lte_2d1u"]!!.flags["SBP_R13_NO_OTHER_2D1U_CA"])
        assertEquals(1 to 0, ModemRepository.RF_PERF_BLOCKS["ca_endc"]!!.flags["SBP_SKIP_CA_CUSTOMIZATION"])
        val filterBlock = ModemRepository.RF_PERF_BLOCKS["plmn_ca_filters"]!!
        assertEquals("Remover Filtros PLMN & CA", filterBlock.label)
        assertEquals(6, filterBlock.flags.size)
        assertTrue(filterBlock.flags.values.all { it == (0 to 1) })
        assertTrue(filterBlock.flags.containsKey("SBP_NR_PLMN_BASED_BAND_41_AMPR"))
        assertFalse(allFlags.contains("SBP_CAPABILITY_SIZE_TABLE_FILTER"))
        assertEquals("UL CA 4G (Inter/Intra-banda)", ModemRepository.RF_PERF_BLOCKS["ul_ca_4g"]!!.label)
        assertEquals("Combos 4G 2DL+1UL Extras", ModemRepository.RF_PERF_BLOCKS["lte_2d1u"]!!.label)
    }
}
