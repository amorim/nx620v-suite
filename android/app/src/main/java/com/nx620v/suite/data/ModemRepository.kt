package com.nx620v.suite.data

import com.nx620v.suite.core.EpbsehBands
import com.nx620v.suite.core.RfCalc
import com.nx620v.suite.core.SshBridge
import com.nx620v.suite.core.TPLinkGdprClient
import kotlin.math.roundToInt

class ModemRepository(
    private val ssh: SshBridge,
    private val api: TPLinkGdprClient,
) {
    private val cacheLock = Any()
    private var prevCpu: Pair<Long, Long>? = null
    private var prevNet: Triple<Long, Long, Long>? = null
    private var cachedAtRaw: String = ""
    private var lastAtFetchMs: Long = 0L
    private var lastAtOkMs: Long = 0L
    private var lastAtFailed: Boolean = false
    private var cachedDeviceModel: String = "TP-Link NX620v"
    private var cachedFirmwareVersion: String = ""
    private var cachedAntennaType: String? = null
    private var cachedLockState: LockState? = null

    fun resetCache() {
        synchronized(cacheLock) {
            prevCpu = null
            prevNet = null
            cachedAtRaw = ""
            lastAtFetchMs = 0L
            lastAtOkMs = 0L
            lastAtFailed = false
            cachedDeviceModel = "TP-Link NX620v"
            cachedFirmwareVersion = ""
            cachedAntennaType = null
            cachedLockState = null
        }
    }

    private fun invalidateAtCache() {
        synchronized(cacheLock) {
            lastAtFetchMs = 0L
        }
    }

    private fun assertNoAtError(outputs: List<String>, action: String) {
        val errLine = outputs.asSequence()
            .flatMap { it.lineSequence() }
            .map { it.trim() }
            .firstOrNull { it == "ERROR" || it.startsWith("+CME ERROR:") || it.startsWith("+CMS ERROR:") }
        if (errLine != null) error("$action rejected by modem: $errLine")
    }

    /**
     * 100% SSH telemetry (zero periodic TR-181 logins so the router web UI is never locked out).
     * Includes CA + Rank Index + DL/UL Modulation via `AT+EDMFAPP=6,4` & `AT+EDMFAPP=6,10`,
     * and cleans leaked `/var/tmp/mp_clnt_*` Unix sockets after `mobile_cli` calls.
     */
    fun collectTelemetry(includeExtraRf: Boolean = false, includeCa: Boolean = true): TelemetrySnapshot {
        val nowMs = System.currentTimeMillis()

        // Phase 1: fast 100% passive Linux/sysfs read (uses BusyBox ash builtins to minimize forks)
        val passiveParts = mutableListOf(
            """echo "__B_WANIF__"; awk '${'$'}2=="00000000" {print ${'$'}1; exit}' /proc/net/route 2>/dev/null || true""",
            """echo "__B_IP__"; for _c in /sys/class/net/ccmni*; do [ -d "${'$'}_c" ] || continue; _fl=""; read -r _fl < "${'$'}_c/flags" 2>/dev/null; [ ${'$'}(( ${'$'}{_fl:-0} & 1 )) -eq 0 ] && continue; _n="${'$'}{_c##*/}"; _out=${'$'}(/sbin/ifconfig "${'$'}_n" 2>/dev/null | grep -E "inet |inet6 "); [ -n "${'$'}_out" ] && echo "IF=${'$'}_n" && echo "${'$'}_out"; done""",
            """echo "__B_MDOG__"; _p=${'$'}(pidof mobiledog 2>/dev/null | awk '{print ${'$'}1}'); if [ -n "${'$'}_p" ]; then _st=${'$'}(awk '{print ${'$'}3}' /proc/${'$'}_p/stat 2>/dev/null || echo "?"); echo "${'$'}_p:${'$'}_st"; fi""",
            """echo "__B_THERM__"; for _z in /sys/class/thermal/thermal_zone*; do [ -d "${'$'}_z" ] || continue; _t=""; _v=""; read -r _t < "${'$'}_z/type" 2>/dev/null; read -r _v < "${'$'}_z/temp" 2>/dev/null; echo "${'$'}{_z##*/}:${'$'}_t:${'$'}_v"; done""",
            """echo "__B_SYS__"; _cpu=""; read -r _cpu < /proc/stat 2>/dev/null; echo "${'$'}_cpu"; grep -E "^(MemTotal|MemFree|MemAvailable|Buffers|Cached):" /proc/meminfo; grep -E "ccmni[0-9]+:" /proc/net/dev 2>/dev/null || true; _ck=""; _cg=""; read -r _ck < /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null; read -r _cg < /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null; echo "CPU_KHZ:${'$'}_ck"; echo "CPU_GOV:${'$'}_cg"; echo "CT_CNT:${'$'}(cat /proc/sys/net/netfilter/nf_conntrack_count 2>/dev/null)"; echo "CT_MAX:${'$'}(cat /proc/sys/net/netfilter/nf_conntrack_max 2>/dev/null)"; _u=""; read -r _u _ < /proc/uptime 2>/dev/null; echo "UPTIME:${'$'}{_u%%.*}" """,
            """echo "__B_FAN__"; grep "^FAN" /proc/tp_led 2>/dev/null || true""",
            """echo "__B_FANRPM__"; for _f in /proc/fan-speed/*/speed; do [ -r "${'$'}_f" ] || break; _v=${'$'}(cat "${'$'}_f" 2>/dev/null); [ -n "${'$'}_v" ] && echo "${'$'}_v"; done""",
            """echo "__B_THROT__"; for _c in /sys/class/thermal/cooling_device*; do [ -d "${'$'}_c" ] || continue; _t=""; _cs=""; _ms=""; read -r _t < "${'$'}_c/type" 2>/dev/null; read -r _cs < "${'$'}_c/cur_state" 2>/dev/null; read -r _ms < "${'$'}_c/max_state" 2>/dev/null; echo "${'$'}{_c##*/}:${'$'}_t:${'$'}_cs:${'$'}_ms"; done""",
            """echo "__B_ANT__"; cat /proc/tp_lte_ant_switch 2>/dev/null || true""",
            """echo "__B_ETHPHY__"; cat /proc/rtl8367s/phy_status 2>/dev/null || true""",
            """echo "__B_ETHBR__"; cat /proc/rtl8367s/hw_bridge 2>/dev/null || true""",
            """echo "__B_ETH1__"; cat /proc/mtketh/eth1_state 2>/dev/null || true""",
        )
        val fwCached = synchronized(cacheLock) { cachedFirmwareVersion }
        if (fwCached.isEmpty()) {
            passiveParts.add("""echo "__B_DEVINFO__"; cat /etc/platform_ver 2>/dev/null || true; echo "---"; cat /etc/vendor_info 2>/dev/null || true""")
        }
        passiveParts.add("""echo "__B_END__" """)

        val passiveRaw = ssh.runShell(passiveParts.joinToString("\n"), timeoutMs = 12_000L, retry = true)

        // Phase 2: AT queries (soft-failed so busy/wedged mobile_cli never knocks dashboard offline)
        val shouldFetchAt = synchronized(cacheLock) {
            includeExtraRf || nowMs - lastAtFetchMs > 4_000L || cachedAtRaw.isEmpty()
        }
        if (shouldFetchAt) {
            val atParts = mutableListOf(
                """echo "__B_ERAT__"; /usr/sbin/mobile_cli send_at_cmd "AT+ERAT?" """,
                """echo "__B_LCK__"; /usr/sbin/mobile_cli send_at_cmd "AT+EMMCHLCK?" """,
                """echo "__B_CEREG__"; /usr/sbin/mobile_cli send_at_cmd "AT+CEREG?" """,
                """echo "__B_C5G__"; /usr/sbin/mobile_cli send_at_cmd "AT+C5GREG?" """,
                """echo "__B_ECELL__"; /usr/sbin/mobile_cli send_at_cmd "AT+ECELL" """,
                """echo "__B_EPBSEH__"; /usr/sbin/mobile_cli send_at_cmd "AT+EPBSEH?" """,
                """echo "__B_5GOPT__"; /usr/sbin/mobile_cli send_at_cmd "AT+E5GOPT?" """,
            )
            if (includeCa) {
                atParts.addAll(
                    listOf(
                        """echo "__B_EDMFCA__"; /usr/sbin/mobile_cli send_at_cmd "AT+EDMFAPP=6,4" """,
                        """echo "__B_EDMFMEAS__"; /usr/sbin/mobile_cli send_at_cmd "AT+EDMFAPP=6,10" """,
                    )
                )
            }
            if (includeExtraRf) {
                atParts.addAll(
                    listOf(
                        """echo "__B_LRSRP__"; /usr/sbin/mobile_cli send_at_cmd 'AT+QNWCFG="lte_rsrp"'""",
                        """echo "__B_LSINR__"; /usr/sbin/mobile_cli send_at_cmd 'AT+QNWCFG="lte_sinr"'""",
                        """echo "__B_NRSRP__"; /usr/sbin/mobile_cli send_at_cmd 'AT+QNWCFG="nr5g_ssb_rsrp"'""",
                        """echo "__B_NSINR__"; /usr/sbin/mobile_cli send_at_cmd 'AT+QNWCFG="nr5g_ssb_sinr"'""",
                        """echo "__B_CA__"; /usr/sbin/mobile_cli get_modem_ca_band_info 2>/dev/null || true""",
                        """echo "__B_MIMO4__"; /usr/sbin/mobile_cli send_at_cmd 'AT+EGMC=0,"rx_mimo_set"'""",
                        """echo "__B_MIMO5__"; /usr/sbin/mobile_cli send_at_cmd 'AT+ESBP=8,"SBP_NR_SA_RX_DOWNGRADE"'""",
                        """echo "__B_LTPUT__"; /usr/sbin/mobile_cli send_at_cmd 'AT+QNWCFG="lte_throughput_info"'""",
                        """echo "__B_NTPUT__"; /usr/sbin/mobile_cli send_at_cmd 'AT+QNWCFG="nr5g_throughput_info"'""",
                        """echo "__B_CSCON__"; /usr/sbin/mobile_cli send_at_cmd "AT+CSCON?" """,
                    )
                )
            }
            atParts.add(SshBridge.MP_CLNT_CLEANUP_SH)
            atParts.add("""echo "__B_END__" """)
            runCatching {
                ssh.runShell(atParts.joinToString("\n"), timeoutMs = 12_000L, retry = false)
            }.onSuccess {
                synchronized(cacheLock) {
                    if (it.isNotBlank()) {
                        cachedAtRaw = it
                        lastAtOkMs = nowMs
                        lastAtFailed = false
                    } else {
                        lastAtFailed = true
                    }
                    lastAtFetchMs = nowMs
                }
            }.onFailure {
                synchronized(cacheLock) {
                    lastAtFetchMs = nowMs + 8_000L
                    lastAtFailed = true
                }
            }
        }

        val (atRawSnap, atOkSnap, atFailedSnap) = synchronized(cacheLock) {
            Triple(cachedAtRaw, lastAtOkMs, lastAtFailed)
        }
        val raw = passiveRaw + "\n" + atRawSnap

        fun sec(name: String, cleanAt: Boolean = true): String {
            val m = Regex("""__B_${name}__\s*(.*?)(?=__B_[A-Z0-9_]+__|$)""", RegexOption.DOT_MATCHES_ALL).find(raw)
            val v = m?.groupValues?.get(1).orEmpty()
            return if (cleanAt) SshBridge.cleanAt(v) else v.trim()
        }

        val devInfoRaw = sec("DEVINFO", cleanAt = false)
        if (devInfoRaw.isNotBlank() && fwCached.isEmpty()) {
            val parts = devInfoRaw.split("---")
            val platLine = parts.getOrNull(0)?.lineSequence()?.firstOrNull { it.isNotBlank() }?.trim().orEmpty()
            val platVer = platLine.substringAfter("version:", platLine).trim()
            val vendorTxt = parts.getOrNull(1).orEmpty()
            val verno = Regex("""(?m)^VERNO=(.+)$""").find(vendorTxt)?.groupValues?.get(1)?.trim().orEmpty()
            val platform = Regex("""(?m)^PLATFORM=(.+)$""").find(vendorTxt)?.groupValues?.get(1)?.trim().orEmpty()
            val modelMatch = Regex("""(?m)^(?:model|product)[=:\s]+([^\r\n]+)""", RegexOption.IGNORE_CASE).find(vendorTxt)
            val mName = modelMatch?.groupValues?.get(1)?.trim()?.trim('"').orEmpty()
            synchronized(cacheLock) {
                if (platVer.isNotEmpty()) cachedFirmwareVersion = platVer
                else if (verno.isNotEmpty()) cachedFirmwareVersion = verno
                if (mName.isNotEmpty()) cachedDeviceModel = mName
                else if (platform.isNotEmpty()) cachedDeviceModel = "TP-Link NX620v ($platform)"
            }
        }

        val ethPorts = parsePhysicalEthernetPorts(
            phyStatusRaw = sec("ETHPHY", cleanAt = false),
            hwBridgeRaw = sec("ETHBR", cleanAt = false),
            eth1StateRaw = sec("ETH1", cleanAt = false),
        )

        val antRaw = sec("ANT", cleanAt = false)
        val antTypeSnap = synchronized(cacheLock) {
            Regex("""MAIN ANT GPIO\(\d+\)=(\d)""").find(antRaw)?.groupValues?.get(1)?.let { gpio ->
                // On NX620v GPIO=1 means external SMA, GPIO=0 means internal
                cachedAntennaType = gpio
            }
            cachedAntennaType
        }

        val eratRaw = sec("ERAT")
        val ratMatch = Regex("""(?m)^\+ERAT:\s*(\d+)(?:,\s*(\d+))?(?:,\s*(\d+))?""").find(eratRaw)
        val ratActive = ratMatch?.groupValues?.getOrNull(1)?.toIntOrNull()
        val ratPref = ratMatch?.groupValues?.getOrNull(3)?.toIntOrNull()

        val e5gOpt = Regex("""(?m)^\+E5GOPT:\s*(\d+)""").find(sec("5GOPT"))?.groupValues?.get(1)?.toIntOrNull()
        val reg4g = Regex("""(?m)^\+CEREG:\s*(?:\d+,\s*)?(\d+)""").find(sec("CEREG"))?.groupValues?.get(1)?.toIntOrNull()
        val reg5g = Regex("""(?m)^\+C5GREG:\s*(?:\d+,\s*)?(\d+)""").find(sec("C5G"))?.groupValues?.get(1)?.toIntOrNull()

        val lckRaw = sec("LCK")
        val lckMatch = Regex("""(?m)^\+EMMCHLCK:\s*1,\s*(\d+),\s*(\d+),\s*(\d+),\s*(\d*)""").find(lckRaw)
        val lockState = synchronized(cacheLock) {
            val next = when {
                lckMatch != null -> LockState(
                    enabled = true,
                    rat = lckMatch.groupValues[1].toIntOrNull(),
                    earfcn = lckMatch.groupValues[3].toIntOrNull(),
                    pci = lckMatch.groupValues[4].toIntOrNull(),
                    raw = lckMatch.value,
                )
                lckRaw.isBlank() -> cachedLockState ?: LockState(enabled = false, raw = "")
                else -> LockState(enabled = false, raw = lckRaw.lineSequence().firstOrNull().orEmpty())
            }
            cachedLockState = next
            next
        }

        val bands = RfCalc.decodeEpbsehResponse(sec("EPBSEH"))
        val cells = parseEcell(sec("ECELL"))
        val rawCaInfo = parseEdmfappCa(sec("EDMFCA"), sec("EDMFMEAS"))
        val caInfo = if (ratActive in setOf(0, 1, 3, 255)) CaInfo() else rawCaInfo
        val serving = cells.firstOrNull { it.isServing } ?: cells.firstOrNull()

        // Parse WAN IPs
        val wanRouteIf = sec("WANIF", cleanAt = false).lineSequence().firstOrNull()?.trim().orEmpty()
        val ifIps = linkedMapOf<String, Pair<String, String>>()
        var curIf = ""
        for (ln in sec("IP", cleanAt = false).lineSequence()) {
            if (ln.startsWith("IF=")) {
                curIf = ln.substringAfter("=").trim()
                ifIps.putIfAbsent(curIf, "" to "")
            } else if (curIf.isNotEmpty()) {
                val cur = ifIps[curIf] ?: ("" to "")
                var v4 = cur.first
                var v6 = cur.second
                val m4 = Regex("""inet addr:([0-9.]+)""").find(ln)
                if (m4 != null && v4.isEmpty()) v4 = m4.groupValues[1]
                val m6 = Regex("""inet6 addr:\s*([0-9a-fA-F:]+)/""").find(ln)
                if (m6 != null) {
                    val cand = m6.groupValues[1]
                    if (v6.isEmpty() || (v6.lowercase().startsWith("fe80") && !cand.lowercase().startsWith("fe80"))) {
                        v6 = cand
                    }
                }
                ifIps[curIf] = v4 to v6
            }
        }
        val wanIface = when {
            wanRouteIf in ifIps -> wanRouteIf
            wanRouteIf.startsWith("ccmni") -> wanRouteIf
            else -> ifIps.entries.firstOrNull { it.value.first.isNotEmpty() }?.key ?: ifIps.keys.firstOrNull().orEmpty()
        }
        val ipv4 = ifIps[wanIface]?.first?.ifEmpty { null }
            ?: ifIps.values.firstOrNull { it.first.isNotEmpty() }?.first.orEmpty()
        val ipv6 = ifIps[wanIface]?.second?.ifEmpty { null }
            ?: ifIps.values.firstOrNull { it.second.isNotEmpty() }?.second.orEmpty()

        val mdogRaw = sec("MDOG", cleanAt = false)
        val mobiledogState = when {
            mdogRaw.isEmpty() -> "stopped"
            mdogRaw.substringAfter(":", "").uppercase().startsWith("T") -> "paused"
            else -> "running"
        }

        val thermals = linkedMapOf<String, Double>()
        for (ln in sec("THERM", cleanAt = false).lineSequence()) {
            val p = ln.split(":")
            if (p.size >= 3) {
                val zname = p[0].trim()
                val ztype = p[1].trim().ifEmpty { zname }
                val rawT = p[2].trim().toIntOrNull()
                if (rawT != null) {
                    val degC = (rawT / 100.0).roundToInt() / 10.0
                    if (degC > -50.0) {
                        val key = if (ztype !in thermals) ztype else "${ztype}_$zname"
                        thermals[key] = degC
                    }
                }
            }
        }

        var cpuPct: Double? = null
        var cpuMhz: Int? = null
        var cpuGov = ""
        var ctCnt: Int? = null
        var ctMax: Int? = null
        var uptimeSec: Long? = null
        var memTotal = 0L
        var memAvail = 0L
        var memFree = 0L
        var memBuf = 0L
        var memCache = 0L
        var rxBytes = 0L
        var txBytes = 0L

        for (ln in sec("SYS", cleanAt = false).lineSequence()) {
            when {
                ln.startsWith("cpu ") -> {
                    val nums = ln.split(Regex("\\s+")).drop(1).mapNotNull { it.toLongOrNull() }.take(8)
                    if (nums.size >= 4) {
                        val total = nums.sum()
                        val idle = nums[3] + (nums.getOrNull(4) ?: 0L)
                        synchronized(cacheLock) {
                            prevCpu?.let { (pt, pi) ->
                                val dt = total - pt
                                val di = idle - pi
                                if (dt > 0 && di in 0..dt) {
                                    cpuPct = (((100.0 * (dt - di) / dt).coerceIn(0.0, 100.0)) * 10.0).roundToInt() / 10.0
                                }
                            }
                            prevCpu = total to idle
                        }
                    }
                }
                ln.startsWith("CPU_KHZ:") -> cpuMhz = ln.substringAfter(":").trim().toIntOrNull()?.let { (it / 1000.0).roundToInt() }
                ln.startsWith("CPU_GOV:") -> cpuGov = ln.substringAfter(":").trim()
                ln.startsWith("CT_CNT:") -> ctCnt = ln.substringAfter(":").trim().toIntOrNull()
                ln.startsWith("CT_MAX:") -> ctMax = ln.substringAfter(":").trim().toIntOrNull()
                ln.startsWith("UPTIME:") -> uptimeSec = ln.substringAfter(":").trim().toLongOrNull()
                ln.startsWith("MemTotal:") -> memTotal = ln.split(Regex("\\s+")).getOrNull(1)?.toLongOrNull() ?: 0L
                ln.startsWith("MemAvailable:") -> memAvail = ln.split(Regex("\\s+")).getOrNull(1)?.toLongOrNull() ?: 0L
                ln.startsWith("MemFree:") -> memFree = ln.split(Regex("\\s+")).getOrNull(1)?.toLongOrNull() ?: 0L
                ln.startsWith("Buffers:") -> memBuf = ln.split(Regex("\\s+")).getOrNull(1)?.toLongOrNull() ?: 0L
                ln.startsWith("Cached:") -> memCache = ln.split(Regex("\\s+")).getOrNull(1)?.toLongOrNull() ?: 0L
                Regex("""ccmni\d+:""").containsMatchIn(ln) -> {
                    val toks = ln.substringAfter(":").trim().split(Regex("\\s+"))
                    if (toks.size >= 9) {
                        rxBytes += toks[0].toLongOrNull() ?: 0L
                        txBytes += toks[8].toLongOrNull() ?: 0L
                    }
                }
            }
        }
        val avail = if (memAvail > 0) memAvail else (memFree + memBuf + memCache)
        val memUsed = (memTotal - avail).coerceAtLeast(0L)
        val memPct = if (memTotal > 0) ((100.0 * memUsed / memTotal) * 10.0).roundToInt() / 10.0 else null

        var dlMbps = 0.0
        var ulMbps = 0.0
        synchronized(cacheLock) {
            if (rxBytes > 0 || txBytes > 0) {
                val p = prevNet
                if (p == null) {
                    prevNet = Triple(nowMs, rxBytes, txBytes)
                } else {
                    val (pts, prx, ptx) = p
                    val dtSec = (nowMs - pts) / 1000.0
                    if (rxBytes < prx || txBytes < ptx) {
                        prevNet = Triple(nowMs, rxBytes, txBytes)
                    } else if (dtSec > 0.2) {
                        dlMbps = ((((rxBytes - prx) * 8.0) / (dtSec * 1_000_000.0)) * 100.0).roundToInt() / 100.0
                        ulMbps = ((((txBytes - ptx) * 8.0) / (dtSec * 1_000_000.0)) * 100.0).roundToInt() / 100.0
                        prevNet = Triple(nowMs, rxBytes, txBytes)
                    }
                }
            } else {
                prevNet = null
            }
        }

        val fanGear = parseFanGearFromTpLed(sec("FAN", cleanAt = false))
        val fanRpm = Regex("""(\d+)""").find(sec("FANRPM", cleanAt = false))?.groupValues?.get(1)?.toIntOrNull()

        val cooling = mutableListOf<CoolingDeviceInfo>()
        for (ln in sec("THROT", cleanAt = false).lineSequence()) {
            val p = ln.split(":")
            if (p.size >= 4 && p[0].startsWith("cooling_device")) {
                val cur = p[2].trim().toIntOrNull() ?: 0
                val max = p[3].trim().toIntOrNull() ?: 0
                val type = p[1].trim()
                cooling.add(
                    CoolingDeviceInfo(
                        id = p[0].trim(),
                        type = type,
                        label = COOLING_LABELS[type] ?: type,
                        curState = cur,
                        maxState = max,
                        active = cur > 0,
                    )
                )
            }
        }
        val activeLabels = cooling.filter { it.active }.map { "${it.label} (${it.curState}/${it.maxState})" }
        val warnings = buildList {
            thermals["soc_dram_ntc"]?.takeIf { it >= 75.0 }?.let { add("soc_dram $it°C") }
            thermals["ltepa_ntc"]?.takeIf { it >= 77.0 }?.let { add("ltepa $it°C") }
            thermals["nrpa_ntc"]?.takeIf { it >= 77.0 }?.let { add("nrpa $it°C") }
            thermals["soc_max"]?.takeIf { it >= 85.0 }?.let { add("soc_max $it°C") }
        }
        val throtState = when {
            activeLabels.isNotEmpty() -> "throttling"
            warnings.isNotEmpty() -> "warning"
            cooling.isNotEmpty() -> "normal"
            else -> "unknown"
        }

        val chains = if (includeExtraRf) {
            AntennaChains(
                lteRsrp = parseQnwcfgDoubles(sec("LRSRP")),
                lteSinr = parseQnwcfgDoubles(sec("LSINR")),
                nrRsrp = parseQnwcfgDoubles(sec("NRSRP")),
                nrSinr = parseQnwcfgDoubles(sec("NSINR")),
                lteMimoRaw = sec("MIMO4"),
                nrMimoRaw = sec("MIMO5"),
                caBandInfo = sec("CA", cleanAt = false),
                rrcState = sec("CSCON"),
                lteThroughput = sec("LTPUT"),
                nrThroughput = sec("NTPUT"),
            )
        } else {
            AntennaChains()
        }

        val techBadge = resolveTechBadge(ratActive, caInfo)
        val e5gSaEnabled = e5gOpt?.let { it == 3 || it == 7 }

        val (modelSnap, fwSnap) = synchronized(cacheLock) { cachedDeviceModel to cachedFirmwareVersion }

        return TelemetrySnapshot(
            timestampMs = nowMs,
            atUpdatedAtMs = atOkSnap,
            atStale = atFailedSnap,
            connectedSsh = ssh.connected,
            ratActive = ratActive,
            ratActiveName = ratActive?.let { ACTIVE_RAT_NAMES[it] ?: "RAT($it)" } ?: "-",
            techBadge = techBadge,
            ratPref = ratPref,
            ratPrefName = ratPref?.let { ERAT_PREF_NAMES[it] ?: it.toString() } ?: "-",
            e5gOpt = e5gOpt,
            e5gOptName = e5gOpt?.let { E5GOPT_NAMES[it] ?: it.toString() } ?: "-",
            e5gSaEnabled = e5gSaEnabled,
            reg4g = reg4g,
            reg5g = reg5g,
            lock = lockState,
            bands = bands,
            ca = caInfo,
            serving = serving,
            cells = cells,
            wanIface = wanIface,
            ipv4 = ipv4,
            ipv6 = ipv6,
            mobiledogState = mobiledogState,
            thermals = thermals,
            throttling = ThrottlingInfo(throtState, activeLabels, warnings, cooling),
            system = SystemMetrics(
                cpuPct = cpuPct,
                cpuMhz = cpuMhz,
                cpuGov = cpuGov,
                memPct = memPct,
                memUsedMb = if (memTotal > 0) ((memUsed / 1024.0) * 10.0).roundToInt() / 10.0 else null,
                memTotalMb = if (memTotal > 0) ((memTotal / 1024.0) * 10.0).roundToInt() / 10.0 else null,
                dlMbps = dlMbps,
                ulMbps = ulMbps,
                conntrackCount = ctCnt,
                conntrackMax = ctMax,
            ),
            ethPorts = ethPorts,
            fanGear = fanGear,
            fanRpm = fanRpm,
            antennaType = antTypeSnap,
            antennaChains = chains,
            deviceModel = modelSnap,
            firmwareVersion = fwSnap,
            uptimeSec = uptimeSec,
        )
    }

    // --- Radio Controls ---

    fun setRat(modeKey: String, persistWeb: Boolean = false, cycle: Boolean = true): String {
        val key = modeKey.lowercase()
        val code = RAT_CODES[key] ?: error("Invalid RAT mode: $modeKey")
        val cmds = mutableListOf("AT+ERAT=$code")
        val sleeps = mutableMapOf<Int, Double>()
        if (cycle) {
            cmds.addAll(listOf("AT+CFUN=4", "AT+CFUN=1"))
            sleeps[1] = 1.5
        }
        val outs = ssh.atBatch(cmds, sleeps)
        invalidateAtCache()
        assertNoAtError(outs.take(1), "AT+ERAT=$code")
        if (persistWeb) {
            val webMode = when (key) {
                "3g" -> "3G Only"
                "4g" -> "4G Only"
                "5g" -> "5G Only"
                "auto", "5g4g3g", "3g4g5g" -> "5G Preferred"
                else -> null
            }
            if (webMode != null) {
                val res = api.setNetworkMode(webMode)
                if (!res.success) error("Web network mode update rejected (err=${res.errorCode ?: -1})")
            }
        }
        return outs.joinToString("\n")
    }

    fun set5gOpt(optKey: String, cycle: Boolean = true): String {
        val code = E5GOPT_CODES[optKey.lowercase()] ?: error("Invalid 5G option: $optKey")
        val cmds = mutableListOf("AT+E5GOPT=$code")
        val sleeps = mutableMapOf<Int, Double>()
        if (cycle) {
            cmds.addAll(listOf("AT+CFUN=4", "AT+CFUN=1"))
            sleeps[1] = 1.5
        }
        val outs = ssh.atBatch(cmds, sleeps)
        invalidateAtCache()
        assertNoAtError(outs.take(1), "AT+E5GOPT=$code")
        return outs.joinToString("\n")
    }

    /**
     * Toggles 5G SA (Standalone) on/off.
     * - enabled = true:  AT+E5GOPT=7 (SA + NSA) + RF cycle
     * - enabled = false: AT+E5GOPT=5 (NSA Only); if RAT is 5G Only (15/16) -> 5G+4G (19), if 5G+3G (17/18) -> 5G+4G+3G (21).
     */
    fun set5gSaEnabled(enabled: Boolean): String {
        val targetOpt = if (enabled) 7 else 5
        val cmds = mutableListOf("AT+E5GOPT=$targetOpt")
        var switchedRatTo: Int? = null
        if (!enabled) {
            val eratRaw = runCatching { ssh.at("AT+ERAT?", retry = true) }.getOrDefault("")
            val ratPref = Regex("""(?m)^\+ERAT:\s*\d+,\s*\d+,\s*(\d+)""").find(eratRaw)?.groupValues?.get(1)?.toIntOrNull()
            if (ratPref in setOf(15, 16)) {
                cmds.add("AT+ERAT=19")
                switchedRatTo = 19
            } else if (ratPref in setOf(17, 18)) {
                cmds.add("AT+ERAT=21")
                switchedRatTo = 21
            }
        }
        val cfun4Idx = cmds.size
        cmds.add("AT+CFUN=4")
        cmds.add("AT+CFUN=1")
        cmds.add("AT+E5GOPT?")
        cmds.add("AT+ERAT?")
        val outs = ssh.atBatch(cmds, mapOf(cfun4Idx to 1.5))
        invalidateAtCache()
        assertNoAtError(outs.take(cfun4Idx), "AT+E5GOPT=$targetOpt")
        val verifiedOpt = Regex("""(?m)^\+E5GOPT:\s*(\d+)""").find(outs[outs.size - 2])?.groupValues?.get(1)?.toIntOrNull()
        if (verifiedOpt != null && verifiedOpt != targetOpt) {
            error("Modem reported E5GOPT=$verifiedOpt after requesting $targetOpt")
        }
        val switchedName = switchedRatTo?.let { ERAT_PREF_NAMES[it] ?: it.toString() }
        return if (enabled) {
            "5G SA enabled (SA + NSA)"
        } else if (switchedName != null) {
            "5G SA disabled (NSA active; RAT switched to $switchedName)"
        } else {
            "5G SA disabled (NSA active)"
        }
    }

    /**
     * Scans selected LTE bands sequentially using AT+EPBSEH and restores original band mask, lock & RAT in finally.
     */
    fun scanLteBands(bands: List<Int>, dwellSec: Double = 4.5, onProgress: (String) -> Unit = {}): List<BandScanEntry> {
        val cleanBands = bands.filter { it in 1..64 }.distinct().sorted()
        require(cleanBands.isNotEmpty()) { "Select at least one LTE band to scan" }
        val safeDwell = dwellSec.coerceIn(2.0, 15.0)
        val initOuts = ssh.atBatch(listOf("AT+EPBSEH?", "AT+EMMCHLCK?", "AT+ERAT?"), retry = true)
        val origBands = RfCalc.decodeEpbsehResponse(initOuts.getOrElse(0) { "" })
            ?: error("Could not read current band mask")
        val origLockRaw = initOuts.getOrElse(1) { "" }
        val eratRaw = initOuts.getOrElse(2) { "" }
        val origRat = Regex("""(?m)^\+ERAT:\s*\d+,\s*\d+,\s*(\d+)""").find(eratRaw)?.groupValues?.get(1)?.toIntOrNull() ?: 21
        val gHex = origBands.gsmHex.ifBlank { RfCalc.DEFAULT_EPBSEH_GSM }
        val uHex = origBands.umtsHex.ifBlank { RfCalc.DEFAULT_EPBSEH_UMTS }
        val nrHex = origBands.nrHex.ifBlank { RfCalc.DEFAULT_EPBSEH_NR }
        val results = mutableListOf<BandScanEntry>()
        try {
            ssh.atBatch(listOf("AT+EMMCHLCK=0", "AT+ERAT=3"))
            for (b in cleanBands) {
                onProgress("Scanning B$b...")
                val lHex = RfCalc.encodeEpbsehWords(listOf(b), 2)
                ssh.atBatch(
                    listOf("""AT+EPBSEH="$gHex","$uHex","$lHex","$nrHex"""", "AT+CFUN=4", "AT+CFUN=1"),
                    mapOf(1 to 1.2),
                    timeoutMs = (safeDwell * 1000L).toLong() + 15_000L,
                )
                Thread.sleep((safeDwell * 1000.0).toLong())
                val cells = parseEcell(ssh.at("AT+ECELL", timeoutMs = 12_000L))
                val matching = cells.filter { it.band == "B$b" }
                val best = matching.maxByOrNull { it.rsrp ?: -200.0 }
                results.add(
                    BandScanEntry(
                        band = b,
                        rsrp = best?.rsrp,
                        sinr = best?.sinr,
                        pci = best?.pci,
                        earfcn = best?.arfcn,
                        cellCount = matching.size,
                    )
                )
            }
        } finally {
            onProgress("Restoring original bands...")
            runCatching {
                val restoreCmds = mutableListOf("""AT+EPBSEH="$gHex","$uHex","${origBands.lteHex}","$nrHex"""")
                val mLck = Regex("""(?m)^\+EMMCHLCK:\s*(1,[^\r\n]+)""").find(origLockRaw)
                if (mLck != null) {
                    restoreCmds.add("AT+EMMCHLCK=${mLck.groupValues[1].trim()}")
                }
                restoreCmds.add("AT+ERAT=$origRat")
                val cfunIdx = restoreCmds.size
                restoreCmds.add("AT+CFUN=4")
                restoreCmds.add("AT+CFUN=1")
                ssh.atBatch(restoreCmds, mapOf(cfunIdx to 1.5), timeoutMs = 25_000L)
            }
            invalidateAtCache()
        }
        return results
    }

    fun lockBands(lte: List<Int>?, nr: List<Int>?, cycle: Boolean = true): EpbsehBands? {
        require(lte == null || lte.isNotEmpty()) { "Select at least one LTE band" }
        require(nr == null || nr.isNotEmpty()) { "Select at least one NR band" }
        val cur = RfCalc.decodeEpbsehResponse(ssh.at("AT+EPBSEH?", retry = true))
            ?: error("Could not read current bands via AT+EPBSEH?")
        val gHex = cur.gsmHex.ifBlank { RfCalc.DEFAULT_EPBSEH_GSM }
        val uHex = cur.umtsHex.ifBlank { RfCalc.DEFAULT_EPBSEH_UMTS }
        val lHex = if (lte != null) RfCalc.encodeEpbsehWords(lte, 2) else cur.lteHex
        val nHex = if (nr != null) RfCalc.encodeEpbsehWords(nr, 3) else cur.nrHex
        val setCmd = """AT+EPBSEH="$gHex","$uHex","$lHex","$nHex""""
        val cmds = mutableListOf(setCmd)
        val sleeps = mutableMapOf<Int, Double>()
        if (cycle) {
            cmds.addAll(listOf("AT+CFUN=4", "AT+CFUN=1"))
            sleeps[1] = 1.5
        }
        cmds.add("AT+EPBSEH?")
        val outs = ssh.atBatch(cmds, sleeps)
        invalidateAtCache()
        assertNoAtError(outs.take(1), "AT+EPBSEH")
        return RfCalc.decodeEpbsehResponse(outs.lastOrNull().orEmpty())
    }

    fun lockEarfcn(
        earfcn: Int,
        pci: Int? = null,
        rat: Int = 7,
        mode: Int = 3,
        ratMode: String? = null,
        cycle: Boolean = true,
    ): String {
        require(rat in setOf(0, 2, 7)) { "Invalid RAT for AT+EMMCHLCK: $rat" }
        require(mode in setOf(0, 3)) { "Invalid lock mode: $mode" }
        require(earfcn in 0..262143) { "EARFCN/ARFCN out of range: $earfcn" }
        require(pci == null || pci in 0..1007) { "PCI/PSC out of range: $pci" }
        val effectiveRatMode = ratMode ?: when (rat) {
            7 -> "4g"
            2 -> "3g"
            else -> "2g"
        }
        val eratCode = RAT_CODES[effectiveRatMode.lowercase()] ?: error("Invalid RAT mode: $effectiveRatMode")
        val cmd = if (pci == null) {
            "AT+EMMCHLCK=1,$rat,0,$earfcn,,$mode"
        } else {
            "AT+EMMCHLCK=1,$rat,0,$earfcn,$pci,$mode"
        }
        val cmds = mutableListOf("AT+ERAT=$eratCode", cmd)
        val sleeps = mutableMapOf(0 to 0.4)
        if (cycle) {
            cmds.addAll(listOf("AT+CFUN=4", "AT+CFUN=1"))
            sleeps[2] = 1.5
        }
        cmds.add("AT+EMMCHLCK?")
        val outs = ssh.atBatch(cmds, sleeps)
        invalidateAtCache()
        assertNoAtError(outs.take(2), "Channel lock")
        return outs.joinToString("\n")
    }

    fun set4gCellLock(enable: Boolean, earfcn: Int? = null, pci: Int? = null): String {
        val res = api.withSession { api.set4gCellLock(enable, earfcn, pci) }
        invalidateAtCache()
        if (!res.success) error("4G Cell Lock rejected (err=${res.errorCode ?: -1})")
        return "4G Cell Lock ${if (enable) "enabled" else "disabled"} (err=${res.errorCode ?: 0})"
    }

    fun set5gCellLock(enable: Boolean, nrarfcn: Int? = null, pci: Int? = null, scs: Int = 30, band: Int? = null): String {
        val res = api.withSession { api.set5gCellLock(enable, nrarfcn, pci, scs, band) }
        invalidateAtCache()
        if (!res.success) error("5G Cell Lock rejected (err=${res.errorCode ?: -1})")
        return "5G Cell Lock ${if (enable) "enabled" else "disabled"} (err=${res.errorCode ?: 0})"
    }

    fun setMimo(tech: String, mode: String): String {
        val t = tech.lowercase()
        val m = mode.lowercase()
        require(t in setOf("4g", "5g")) { "Invalid MIMO tech: $tech" }
        require(m in setOf("4x4", "2x2")) { "Invalid MIMO mode: $mode" }
        val outs = if (t == "4g") {
            val cmd = if (m == "4x4") {
                """AT+EGMC=1,"rx_mimo_set",1,1,1,1,1,1"""
            } else {
                """AT+EGMC=1,"rx_mimo_set",1,0,0,1,1,1"""
            }
            ssh.atBatch(listOf(cmd, """AT+EGMC=0,"rx_mimo_set""""))
        } else {
            val v = if (m == "4x4") 0 else 3
            val cmd = """AT+ESBP=6,"SBP_NR_SA_RX_DOWNGRADE",$v"""
            ssh.atBatch(listOf(cmd, """AT+ESBP=8,"SBP_NR_SA_RX_DOWNGRADE""""))
        }
        invalidateAtCache()
        assertNoAtError(outs.take(1), "MIMO $tech $mode")
        return outs.joinToString("\n")
    }

    fun readRfPerfProfile(): RfPerfProfile {
        val allFlags = RF_PERF_BLOCKS.values.flatMap { it.flags.keys } + RF_PERF_GUARD_FLAG
        val nvramCmds = allFlags.map { flag ->
            val rMode = RF_PERF_FLAG_MODES[flag]?.first ?: 7
            """AT+ESBP=$rMode,"$flag""""
        }
        val nvramOuts = ssh.atBatch(nvramCmds, timeoutMs = 30_000L, retry = true)
        return parseRfPerfProfile(allFlags, nvramOuts)
    }

    fun applyRfPerfProfile(blocks: Map<String, Boolean>, renegotiate: Boolean = true): RfPerfProfile {
        val unknown = blocks.keys.filter { it !in RF_PERF_BLOCKS }
        require(unknown.isEmpty()) { "Invalid RF block(s): ${unknown.joinToString()}" }
        val cmds = mutableListOf<String>()
        RF_PERF_BLOCKS.forEach { (key, def) ->
            val enable = blocks[key] ?: return@forEach
            def.flags.forEach { (flag, pair) ->
                val targetVal = if (enable) pair.first else pair.second
                val wMode = RF_PERF_FLAG_MODES[flag]?.second ?: 5
                cmds.add("""AT+ESBP=$wMode,"$flag",$targetVal""")
            }
        }
        require(cmds.isNotEmpty()) { "No valid RF blocks selected" }
        // Safeguard: NEVER allow SBP_NR_CAP_DISABLE_PUSCH_LBRM=1 (breaks 5G SA UL)
        val guardWMode = RF_PERF_FLAG_MODES[RF_PERF_GUARD_FLAG]?.second ?: 5
        cmds.add("""AT+ESBP=$guardWMode,"$RF_PERF_GUARD_FLAG",0""")
        val writeOuts = ssh.atBatch(cmds, timeoutMs = 40_000L)
        assertNoAtError(writeOuts, "RF 5G/4G profile")
        if (renegotiate) {
            val cfunOuts = ssh.atBatch(listOf("AT+CFUN=4", "AT+CFUN=1"), sleepAfterSec = mapOf(0 to 3.0), timeoutMs = 20_000L)
            assertNoAtError(cfunOuts, "RF 5G/4G renegotiation")
            Thread.sleep(2_000L)
        }
        invalidateAtCache()
        return readRfPerfProfile()
    }

    fun setAntennaExternal(external: Boolean): String {
        val v = if (external) "1" else "0"
        val res = api.dm(
            "DEV2_LTE_WAN_CFG",
            "so",
            mapOf("stack" to "1,0,0,0,0,0", "antennaType" to v),
        )
        if (!res.success) error("Antenna switch rejected (err=${res.errorCode ?: -1})")
        synchronized(cacheLock) { cachedAntennaType = v }
        return "Antenna switched to ${if (external) "External" else "Internal"} (err=${res.errorCode ?: 0})"
    }

    fun setApnIa(apn: String, pdpType: Int = 1): String {
        require(pdpType in 1..3) { "Invalid PDP type: $pdpType (use 1=IP, 2=IPV6, 3=IPV4V6)" }
        val safe = apn.replace(Regex("[^a-zA-Z0-9._-]"), "").trim()
        require(safe.isNotEmpty()) { "APN is empty" }
        val pdpStr = when (pdpType) {
            2 -> "IPV6"
            3 -> "IPV4V6"
            else -> "IP"
        }
        val atFb = """AT+CGDCONT=1,"$pdpStr","$safe""""
        return ssh.runShell(
            "mipc_wan_cli --apn_ia_set ${SshBridge.shellQuote(safe)} $pdpType $pdpType 2>&1 || " +
                "/usr/sbin/mobile_cli send_at_cmd ${SshBridge.shellQuote(atFb)} 2>&1"
        )
    }

    fun unlockAll(): String {
        val cmds = listOf(
            "AT+EMMCHLCK=0",
            "AT+EPRATL=0",
            "AT+COPS=0",
            "AT+E5GOPT=7",
            """AT+EPBSEH="${RfCalc.DEFAULT_EPBSEH_GSM}","${RfCalc.DEFAULT_EPBSEH_UMTS}","${RfCalc.DEFAULT_EPBSEH_LTE}","${RfCalc.DEFAULT_EPBSEH_NR}"""",
            "AT+ERAT=21",
            "AT+CFUN=4",
            "AT+CFUN=1",
        )
        val out = ssh.atBatch(cmds, mapOf(6 to 1.5))
        invalidateAtCache()
        runCatching {
            api.withSession {
                api.set4gCellLock(false)
                api.set5gCellLock(false)
            }
        }
        return out.joinToString("\n")
    }

    // --- Comms: SMS, USSD, SIM ---

    fun readSms(box: Int): String {
        require(box in 0..2) { "Invalid SMS box: $box (use 0..2)" }
        return ssh.runShell("/usr/sbin/mobile_cli sms read_sms $box 2>&1", timeoutMs = 12_000L, retry = true)
    }

    fun sendSms(number: String, text: String): String {
        val safeNum = number.replace(Regex("[^0-9+*#]"), "")
        val cleanText = text.replace("\r", " ").replace("\n", " ").trim()
        require(safeNum.isNotEmpty() && cleanText.isNotEmpty()) { "Phone number and message are required" }
        return ssh.runShell(
            "/usr/sbin/mobile_cli sms send_sms ${SshBridge.shellQuote(safeNum)} ${SshBridge.shellQuote(cleanText)} 2>&1",
            timeoutMs = 15_000L,
        )
    }

    fun sendUssd(code: String): String {
        val safe = code.replace(Regex("[^0-9*#]"), "")
        require(safe.isNotEmpty()) { "Invalid USSD code" }
        return ssh.at("""AT+CUSD=1,"$safe",15""", timeoutMs = 20_000L)
    }

    fun getSimInfo(): SimInfo {
        val outs = ssh.atBatch(listOf("AT+CPIN?", "AT+ICCID", "AT+CIMI", "AT+CGSN"), retry = true)
        val mc = ssh.runShell(
            "/usr/sbin/mobile_cli sim get_sim_stat 2>&1; /usr/sbin/mobile_cli sim get_imsi 2>&1; /usr/sbin/mobile_cli sim get_pin_times 2>&1",
            retry = true,
        )
        return SimInfo(
            cpin = outs.getOrElse(0) { "" },
            iccid = outs.getOrElse(1) { "" },
            imsi = outs.getOrElse(2) { "" },
            imei = outs.getOrElse(3) { "" },
            mobileCli = mc.trim(),
        )
    }

    companion object {
        private val SENTINELS = setOf(255, 32767, -32768, 65535, -32767)

        data class RfPerfBlockDef(
            val label: String,
            val description: String,
            val flags: Map<String, Pair<Int, Int>>, // flag -> (targetMax, factoryDefault)
        )

        const val RF_PERF_GUARD_FLAG = "SBP_NR_CAP_DISABLE_PUSCH_LBRM"

        // Flag -> (readMode, writeMode). Booleans default to (7, 5); integers use (8, 6).
        val RF_PERF_FLAG_MODES: Map<String, Pair<Int, Int>> = mapOf(
            "SBP_CONFIG_INTER_INTRA_UL_CA_DISABLE" to (8 to 6),
        )

        fun parseRfPerfProfile(
            allFlags: List<String>,
            nvramOuts: List<String>,
        ): RfPerfProfile {
            val esbpRe = Regex("""\+ESBP:\s*(-?\d+)""")
            val nvramVals = mutableMapOf<String, Int?>()
            allFlags.forEachIndexed { idx, flag ->
                nvramVals[flag] = esbpRe.find(nvramOuts.getOrElse(idx) { "" })?.groupValues?.get(1)?.toIntOrNull()
            }
            val blockStates = RF_PERF_BLOCKS.map { (key, def) ->
                val nvramActive = def.flags.all { (flag, pair) -> nvramVals[flag] == pair.first }
                RfPerfBlockState(
                    key = key,
                    label = def.label,
                    description = def.description,
                    active = nvramActive,
                    nvramActive = nvramActive,
                )
            }
            val activeCount = blockStates.count { it.active }
            val state = when (activeCount) {
                blockStates.size -> "max"
                0 -> "default"
                else -> "partial"
            }
            return RfPerfProfile(
                state = state,
                activeBlocks = activeCount,
                totalBlocks = blockStates.size,
                puschLbrmDisabled = nvramVals[RF_PERF_GUARD_FLAG],
                blocks = blockStates,
            )
        }

        val RF_PERF_BLOCKS: LinkedHashMap<String, RfPerfBlockDef> = linkedMapOf(
            "srs" to RfPerfBlockDef(
                label = "SRS TX Port Switching (Beamforming 5G)",
                description = "Habilita SRS TX Port Switching (t1r4/t2r4) na NVRAM para ganhos de beamforming em TDD 5G.",
                flags = mapOf("SBP_UE_CAP_SRS_TXPORTSWITCH" to (1 to 0)),
            ),
            "ca_endc" to RfPerfBlockDef(
                label = "Combos CA / EN-DC / MR-DC",
                description = "Libera combos fallback NR/LTE CA, pula customização restritiva de CA, otimiza MR-DC e RX/TX simultâneo inter-banda em EN-DC.",
                flags = linkedMapOf(
                    "SBP_NR_REPORT_FALLBACK_CA" to (1 to 0),
                    "SBP_NR_CA_FALLBACK_BAND_WIDTH_CLASS" to (1 to 0),
                    "SBP_NR_CA_WHITE_LIST_FALLBACK" to (1 to 0),
                    "SBP_LTE_REPORT_FALLBACK_CA" to (1 to 0),
                    "SBP_UTILIZE_MRDC_CAP_SIZE" to (1 to 0),
                    "SBP_SET_SIMULTANEOUSRXTXINTERBANDENDC_AS_SUPPORT" to (1 to 0),
                    "SBP_INTER_BAND_CONTIGUOUS_MRDC_SUPPORT" to (1 to 0),
                    "SBP_SKIP_CA_CUSTOMIZATION" to (1 to 0),
                ),
            ),
            "ul_ca_4g" to RfPerfBlockDef(
                label = "UL CA 4G (Inter/Intra-banda)",
                description = "Libera agregação de upload 2CC no 4G LTE (desativa bloqueio inter/intra-banda e pula filtro SKU de bandas CA).",
                flags = linkedMapOf(
                    "SBP_CONFIG_INTER_INTRA_UL_CA_DISABLE" to (0 to 255),
                    "SBP_SKIP_GLOBAL_SKU_CA_BAND_CUSTOMIZATION" to (1 to 0),
                ),
            ),
            "lte_2d1u" to RfPerfBlockDef(
                label = "Combos 4G 2DL+1UL Extras",
                description = "Remove a restrição Rel-13 que omite combinações adicionais 2DL+1UL em LTE.",
                flags = linkedMapOf(
                    "SBP_R13_NO_OTHER_2D1U_CA" to (0 to 1),
                ),
            ),
            "qam" to RfPerfBlockDef(
                label = "Modulação DL 256-QAM & UL 64-QAM",
                description = "Remove restrição de tabela PLMN para DL 256-QAM e mantém UL 64-QAM ativo sem CA.",
                flags = linkedMapOf(
                    "SBP_CHECK_DL256QAM_PLMN_TABLE" to (0 to 1),
                    "SBP_DISABLE_UL64QAM_WHEN_CA_DISABLED" to (0 to 1),
                ),
            ),
            "rohc" to RfPerfBlockDef(
                label = "ROHC TCP 5G SA",
                description = "Habilita compressão de cabeçalho TCP ROHC (bidirecional e uplink-only) em 5G SA.",
                flags = linkedMapOf(
                    "SBP_5G_SA_ROHC_TCP_PROFILE_SUPPORT" to (1 to 0),
                    "SBP_5G_SA_UPLINK_ONLY_ROHC_TCP_PROFILE_SUPPORT" to (1 to 0),
                ),
            ),
            "plmn_ca_filters" to RfPerfBlockDef(
                label = "Remover Filtros PLMN & CA",
                description = "Desabilita filtros regionais de bandas/capacidades por PLMN, A-MPR de n41 por PLMN e seleção global de combos CA (mantém o filtro de tamanho RRC intacto).",
                flags = linkedMapOf(
                    "SBP_DISABLE_LTE_BAND_BY_PLMN" to (0 to 1),
                    "SBP_DISABLE_PARTIAL_BAND_BY_SIM_PLMN" to (0 to 1),
                    "SBP_ERRC_CAPABILITY_OFF_BY_PLMN" to (0 to 1),
                    "SBP_CA_SELECTION_TABLE_FILTER" to (0 to 1),
                    "SBP_WW_SUPPORT_BAND_AND_CA_COMB_FILTER" to (0 to 1),
                    "SBP_NR_PLMN_BASED_BAND_41_AMPR" to (0 to 1),
                ),
            ),
        )

        val LTE_BW_KHZ = mapOf(0 to 1400, 1 to 3000, 2 to 5000, 3 to 10000, 4 to 15000, 5 to 20000)
        val NR_BW_KHZ = mapOf(
            0 to 5000, 1 to 10000, 2 to 15000, 3 to 20000, 4 to 25000, 5 to 30000,
            6 to 40000, 7 to 50000, 8 to 60000, 9 to 80000, 10 to 90000, 11 to 100000,
            12 to 200000, 13 to 400000, 14 to 70000,
        )
        val EDMFAPP_MOD_NAMES = mapOf(0 to "BPSK", 1 to "QPSK", 2 to "16QAM", 3 to "64QAM", 4 to "256QAM")

        val RAT_CODES = mapOf(
            "2g" to 0,
            "3g" to 1,
            "4g" to 3,
            "4g3g" to 5,
            "3g4g" to 5,
            "5g" to 15,
            "5g3g" to 17,
            "3g5g" to 17,
            "5g4g" to 19,
            "4g5g" to 19,
            "5g4g3g" to 21,
            "3g4g5g" to 21,
            "auto" to 21,
        )

        fun techsToRatKey(has3g: Boolean, has4g: Boolean, has5g: Boolean): Pair<String, String>? = when {
            has5g && has4g && has3g -> "auto" to "5G + 4G + 3G"
            has5g && has4g && !has3g -> "5g4g" to "5G + 4G"
            has5g && !has4g && has3g -> "5g3g" to "5G + 3G"
            has5g && !has4g && !has3g -> "5g" to "5G Only"
            !has5g && has4g && has3g -> "4g3g" to "4G + 3G"
            !has5g && has4g && !has3g -> "4g" to "4G Only"
            !has5g && !has4g && has3g -> "3g" to "3G Only"
            else -> null
        }

        fun ratPrefToTechs(ratPref: Int?): Triple<Boolean, Boolean, Boolean>? = when (ratPref) {
            1, 2 -> Triple(true, false, false)
            3, 4 -> Triple(false, true, false)
            5, 6 -> Triple(true, true, false)
            15, 16 -> Triple(false, false, true)
            17, 18 -> Triple(true, false, true)
            19, 20 -> Triple(false, true, true)
            21, 22 -> Triple(true, true, true)
            else -> null
        }

        val ACTIVE_RAT_NAMES = mapOf(
            0 to "2G (GSM)", 1 to "2G (GSM)", 2 to "3G (WCDMA)", 3 to "2G (EDGE)",
            4 to "3G (HSDPA)", 5 to "3G (HSUPA)", 6 to "3G (HSPA+)", 7 to "4G (LTE)",
            8 to "5G (NR)", 9 to "4G (LTE-M)", 10 to "5G (NR-5GC)", 11 to "5G (NR)",
            12 to "5G (NG-RAN)", 13 to "5G NSA (EN-DC)", 14 to "4G (LTE-A)", 255 to "No Service",
        )

        val ERAT_PREF_NAMES = mapOf(
            0 to "2G Only", 1 to "3G Only", 2 to "3G + 2G", 3 to "4G Only", 4 to "4G + 2G",
            5 to "4G + 3G", 6 to "4G + 3G + 2G", 15 to "5G Only", 16 to "5G + 2G",
            17 to "5G + 3G", 18 to "5G + 3G + 2G", 19 to "5G + 4G", 20 to "5G + 4G + 2G",
            21 to "5G + 4G + 3G", 22 to "5G + 4G + 3G", 255 to "Unknown (255)",
        )

        val E5GOPT_CODES = mapOf("off" to 1, "sa" to 3, "nsa" to 5, "both" to 7)
        val E5GOPT_NAMES = mapOf(1 to "Off", 3 to "SA Only", 5 to "NSA Only", 7 to "SA + NSA")

        private val COOLING_LABELS = mapOf(
            "thermal-cpufreq-0" to "CPU Freq",
            "thermal-devfreq-0" to "DRAM / Bus",
            "tx-pwr-pa1" to "PA 4G TX",
            "tx-pwr-pa2" to "PA 5G TX",
            "mutt-pa1" to "Modem MUTT 5G",
            "mutt-pa2" to "Modem MUTT 4G",
            "scg-off-pa2" to "5G SCG Off",
        )

        private fun isValidRaw(v: Int?): Boolean = v != null && v !in SENTINELS

        fun parseQnwcfgDoubles(raw: String): List<Double> {
            val line = raw.lineSequence().firstOrNull { it.trimStart().startsWith("+QNWCFG:") } ?: return emptyList()
            val afterKey = line.substringAfter(":", "").substringAfter(",", "")
            if (afterKey.isBlank()) return emptyList()
            return afterKey
                .split(",")
                .mapNotNull { tok ->
                    val d = tok.trim().trim('"').toDoubleOrNull()
                    if (d != null && d !in setOf(255.0, 32767.0, -32768.0, -32767.0, 65535.0)) d else null
                }
        }

        /**
         * Decodes real `/proc/tp_led` FAN0/FAN1/FAN2 columns (matching upstream `fan_service.py`):
         *   Gear 0 = OFF   (FAN0=1)
         *   Gear 1 = LOW   (FAN0=0, FAN1=1, FAN2=0)
         *   Gear 2 = MID   (FAN0=0, FAN1=0, FAN2=1)
         *   Gear 3 = TURBO (FAN0=0, FAN1=0, FAN2=0)
         */
        fun parseFanGearFromTpLed(raw: String): Int? {
            if (raw.isBlank()) return null
            val vals = mutableMapOf<String, Int>()
            for (ln in raw.lines()) {
                val m = Regex("""^(FAN[012])\s+\d+\s+\d+\s+\d+\s+\d+\s+(\d+)""").find(ln.trim())
                if (m != null) {
                    vals[m.groupValues[1]] = m.groupValues[2].toInt()
                }
            }
            if (vals.isEmpty()) return null
            if ((vals["FAN0"] ?: 1) == 1) return 0
            val f1 = vals["FAN1"] ?: 0
            val f2 = vals["FAN2"] ?: 0
            return when {
                f1 == 1 && f2 == 0 -> 1
                f1 == 0 && f2 == 1 -> 2
                else -> 3
            }
        }

        private data class EdmfMeas(
            val rsrp: Double? = null,
            val rsrq: Double? = null,
            val sinr: Double? = null,
            val rssi: Double? = null,
            val ri: Int? = null,
            val cqi: Int? = null,
            val txPwr: Int? = null,
        )

        fun resolveTechBadge(ratActive: Int?, ca: CaInfo): String {
            if (ca.isEndc || ratActive == 13) return "5G NSA"
            if (ratActive in setOf(8, 10, 11, 12)) return "5G SA"
            if (ratActive in setOf(7, 9, 14)) return if (ca.isCa) "4G+" else "4G"
            if (ratActive == 6) return "3G+ (HSPA+)"
            if (ratActive in setOf(2, 4, 5)) return "3G"
            if (ratActive in setOf(0, 1, 3)) return "2G"
            if (ca.active) {
                val techs = ca.carriers.map { it.tech }.toSet()
                if ("NR" in techs && "LTE" in techs) return "5G NSA"
                if ("NR" in techs) return "5G SA"
                if ("LTE" in techs) return if (ca.isCa) "4G+" else "4G"
                if ("3G" in techs) return "3G"
            }
            return "-"
        }

        /**
         * Parses real physical Ethernet ports on TP-Link NX620v:
         * - RTL8367S switch `/proc/rtl8367s/phy_status` + `/proc/rtl8367s/hw_bridge` -> LAN 1 & LAN 2
         * - MediaTek 2.5G PHY `/proc/mtketh/eth1_state` -> 2.5G (WAN/LAN)
         * Avoids the fixed 1000Mb/s CPU-to-switch GMAC link reported by `ethtool eth0`.
         */
        fun parsePhysicalEthernetPorts(
            phyStatusRaw: String,
            hwBridgeRaw: String,
            eth1StateRaw: String,
        ): List<EthPortInfo> {
            val bridgeMap = linkedMapOf<Int, String>()
            val brRe = Regex("""port\s*=\s*(\d+)\s+dev\s*=\s*(\S+)(?:\s+group\s*=\s*(-?\d+))?""")
            for (ln in hwBridgeRaw.replace("\r", "").lineSequence()) {
                val m = brRe.find(ln) ?: continue
                val pNum = m.groupValues[1].toIntOrNull() ?: continue
                val dev = m.groupValues[2]
                val grp = m.groupValues.getOrNull(3)?.takeIf { it.isNotEmpty() }?.toIntOrNull()
                if (dev.startsWith("eth0.") && (grp == null || grp >= 0)) {
                    bridgeMap[pNum] = dev
                }
            }
            val utpPorts = if (bridgeMap.isNotEmpty()) bridgeMap.keys.sorted() else listOf(1, 2)

            val statusLines = phyStatusRaw.replace("\r", "")
                .lineSequence()
                .map { it.trim() }
                .filter { it.isNotEmpty() }
                .map { it.split(Regex("\\s+")) }
                .toList()

            val linkCols = statusLines.getOrNull(0).orEmpty()
            val speedCols = statusLines.getOrNull(1).orEmpty()
            val duplexCols = statusLines.getOrNull(2).orEmpty()

            val out = mutableListOf<EthPortInfo>()
            utpPorts.forEachIndexed { idx, utp ->
                val linkUp = linkCols.getOrNull(utp)?.equals("1") == true
                val rawSpd = speedCols.getOrNull(utp)?.trim()?.uppercase().orEmpty()
                val rawDup = duplexCols.getOrNull(utp)?.trim()?.uppercase().orEmpty()
                val speedMbps = if (!linkUp) 0 else when (rawSpd) {
                    "10M", "0" -> 10
                    "100M", "1" -> 100
                    "1000M", "1G", "2" -> 1000
                    "2500M", "2.5G", "3" -> 2500
                    else -> rawSpd.removeSuffix("M").toIntOrNull() ?: 0
                }
                val speedStr = if (linkUp && speedMbps > 0) "${speedMbps}Mb/s" else null
                val dupStr = if (!linkUp) null else when (rawDup) {
                    "FD", "FULL", "1" -> "Full"
                    "HD", "HALF", "0" -> "Half"
                    else -> null
                }
                out.add(
                    EthPortInfo(
                        id = "lan${idx + 1}",
                        name = "LAN ${idx + 1}",
                        linkUp = linkUp,
                        speed = speedStr,
                        duplex = dupStr,
                        speedMbps = speedMbps,
                    )
                )
            }

            val linkMatch = Regex("""link\s*:\s*(\d+)""", RegexOption.IGNORE_CASE).find(eth1StateRaw)
            val spdMatch = Regex("""speed\s*:\s*(\d+)""", RegexOption.IGNORE_CASE).find(eth1StateRaw)
            val dupMatch = Regex("""duplex\s*:\s*(\d+)""", RegexOption.IGNORE_CASE).find(eth1StateRaw)
            val linkUp = linkMatch?.groupValues?.get(1) == "1"
            val speedMbps = if (linkUp) spdMatch?.groupValues?.get(1)?.toIntOrNull() ?: 0 else 0
            val dupStr = if (!linkUp) null else when (dupMatch?.groupValues?.get(1)) {
                "1" -> "Full"
                "0" -> "Half"
                else -> null
            }
            out.add(
                EthPortInfo(
                    id = "eth1",
                    name = "2.5G",
                    linkUp = linkUp,
                    speed = if (linkUp && speedMbps > 0) "${speedMbps}Mb/s" else null,
                    duplex = dupStr,
                    speedMbps = speedMbps,
                )
            )
            return out
        }

        private fun parseEdmfappMeas(raw: String): Map<String, EdmfMeas> {
            val out = mutableMapOf<String, EdmfMeas>()
            if (raw.isBlank()) return out
            val lineRe = Regex("""^\+EDMFAPP:\s*6,10,\s*"([^"]+)"\s*,(.*)$""")
            for (ln in raw.replace("\r", "").lineSequence()) {
                val m = lineRe.matchEntire(ln.trim()) ?: continue
                val label = m.groupValues[1].trim()
                val vals = m.groupValues[2].split(",").map { it.trim().toIntOrNull() }
                val isNr = label.uppercase().startsWith("NR")
                if (isNr) {
                    // Verified live on RG500L-EU: vals[2] is below RSRP (not RSSI), vals[5] can be 0 when RI=2,
                    // vals[8] exceeds 15 (not CQI), and vals[11] is an RX metric (not TX power).
                    val rsrp = vals.getOrNull(3)?.takeIf { it in 1..126 }?.let { (-156 + it).toDouble() }?.takeIf { it in -156.0..-25.0 }
                    val rsrq = vals.getOrNull(4)?.takeIf { it in 1..126 }?.let { ((-43.0 + it * 0.5) * 10.0).roundToInt() / 10.0 }?.takeIf { it in -43.0..20.0 }
                    val sinr = vals.getOrNull(10)?.takeIf { it in 0..127 }?.let { if (it > 0 || rsrp != null) ((-23.0 + it * 0.5) * 10.0).roundToInt() / 10.0 else null }?.takeIf { it in -23.0..45.0 }
                    out[label] = EdmfMeas(rsrp = rsrp, rsrq = rsrq, sinr = sinr)
                } else {
                    val rssiV = vals.getOrNull(5)
                    val rsrpIdx = vals.getOrNull(2)
                    val rsrqIdx = vals.getOrNull(3)
                    val sinrIdx = vals.getOrNull(4)
                    val deactivated = rssiV == -140 && rsrpIdx in setOf(null, 0, 1) && rsrqIdx in setOf(null, -1, 0)
                    if (!deactivated) {
                        val rssi = rssiV?.takeIf { it in -139..-20 }?.toDouble()
                        val rsrp = rsrpIdx?.takeIf { it in 1..119 }?.let { (-140 + it).toDouble() }?.takeIf { it in -139.9..-25.0 }
                        val rsrq = if (rsrp != null) rsrqIdx?.takeIf { it in 0..40 }?.let { ((-20.0 + it * 0.5) * 10.0).roundToInt() / 10.0 } else null
                        val sinr = if (rsrp != null) sinrIdx?.takeIf { it in 0..127 }?.let { ((-20.0 + it * 0.5) * 10.0).roundToInt() / 10.0 } else null
                        out[label] = EdmfMeas(rsrp = rsrp, rsrq = rsrq, sinr = sinr, rssi = rssi)
                    }
                }
            }
            return out
        }

        fun parseEdmfappCa(rawCa: String, rawMeas: String = ""): CaInfo {
            if (rawCa.isBlank()) return CaInfo()
            val measMap = parseEdmfappMeas(rawMeas)
            val carriers = mutableListOf<CaCarrierInfo>()
            val lineRe = Regex("""^\+EDMFAPP:\s*6,4,\s*"([^"]+)"\s*,(.*)$""")
            // Strictly require 5 integer fields so the 3-int header line (`+EDMFAPP: 6,4,<rat>,<lte_cc>,<nr_cc>`, e.g. `6,4,11,0,1`) is never misparsed as 3G UMTS
            val umtsRe = Regex("""^\+EDMFAPP:\s*6,4,\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)$""")

            for (ln in rawCa.replace("\r", "").lineSequence()) {
                val trimmed = ln.trim()
                val m = lineRe.matchEntire(trimmed)
                if (m == null) {
                    // 3G UMTS format: +EDMFAPP: 6,4,<band>,<psc>,<uarfcn>,0,0 (header only has 3 ints)
                    val um = umtsRe.matchEntire(trimmed) ?: continue
                    val uBand = um.groupValues[1].toIntOrNull() ?: continue
                    val uPsc = um.groupValues[2].toIntOrNull() ?: continue
                    val uArfcn = um.groupValues[3].toIntOrNull() ?: continue
                    if (uBand !in 1..32 || uPsc !in 0..511 || uArfcn < 400) continue
                    val uInfo = RfCalc.uarfcnToInfo(uArfcn)
                    val bandLabel = uInfo?.first?.band?.let { "W$it" } ?: "W$uBand"
                    carriers.add(
                        CaCarrierInfo(
                            label = "3G PCC",
                            role = "PCC",
                            tech = "3G",
                            isPcc = true,
                            band = bandLabel,
                            pci = uPsc,
                            arfcn = uArfcn,
                            freqMhz = uInfo?.second,
                            dlBwMhz = 5.0,
                            ulBwMhz = 5.0,
                        )
                    )
                    continue
                }
                val label = m.groupValues[1].trim()
                val up = label.uppercase()
                if (!up.startsWith("LTE ") && !up.startsWith("NR ")) continue
                val vals = m.groupValues[2].split(",").map { it.trim().toIntOrNull() }
                val isNr = up.startsWith("NR")
                val isPcc = "PCC" in up
                val bwTable = if (isNr) NR_BW_KHZ else LTE_BW_KHZ

                var bandNum: Int?
                var pci: Int?
                var arfcn: Int?
                var dlBwCode: Int?
                var ulBwCode: Int?
                var dlStateVal: Int? = 2
                var ulStateVal: Int? = 2
                var dlRank: Int? = null
                var ulRank: Int? = null
                var ulMod: Int? = null
                var dlMod: Int? = null
                var ulMcs: Int? = null
                var dlMcs: Int? = null
                var txPwrCa: Int? = null
                var cqiCa: Int? = null
                var dlPrb: Int? = null
                var scsKhz: Int? = null

                if (isPcc) {
                    if (vals.size < 5) continue
                    bandNum = vals[0]; pci = vals[1]; arfcn = vals[2]; dlBwCode = vals[3]; ulBwCode = vals[4]
                    if (vals.size >= 13) {
                        dlRank = vals[5]?.takeIf { it in 1..4 }
                        ulRank = vals[6]?.takeIf { it in 1..4 }
                        ulMod = vals[7]?.takeIf { it in 0..4 }
                        dlMod = vals[8]?.takeIf { it in 0..4 }
                        ulMcs = vals[11]?.takeIf { it in 0..31 }
                        dlMcs = vals[12]?.takeIf { it in 0..31 }
                    }
                    txPwrCa = vals.getOrNull(13)?.takeIf { it in -50..35 }
                    cqiCa = vals.getOrNull(16)?.takeIf { it in 0..15 }
                    dlPrb = vals.getOrNull(18)?.takeIf { it in 0..512 }
                    if (isNr) {
                        val isFr2 = (bandNum != null && bandNum >= 257) || (arfcn != null && arfcn >= 2016667)
                        val rawMu = vals.getOrNull(21)
                        val muScs = when (rawMu) {
                            0 -> 15
                            1 -> 30
                            2 -> 60
                            3 -> 120
                            4 -> 240
                            15, 30, 60, 120, 240 -> rawMu
                            else -> null
                        }
                        scsKhz = when {
                            muScs != null && !isFr2 && muScs <= 60 -> muScs
                            muScs != null && isFr2 && muScs >= 60 -> muScs
                            isFr2 -> 120
                            bandNum in setOf(38, 40, 41, 48, 77, 78, 79) -> 30
                            else -> 15
                        }
                    } else {
                        scsKhz = 15
                    }
                } else {
                    if (vals.size < 7) continue
                    val dlState = vals[0]; val ulState = vals[1]
                    if ((dlState == null || dlState == 0) && (ulState == null || ulState == 0)) continue
                    dlStateVal = dlState
                    ulStateVal = ulState
                    bandNum = vals[2]; pci = vals[3]; arfcn = vals[4]; dlBwCode = vals[5]; ulBwCode = vals[6]
                    if (!isNr) scsKhz = 15
                }

                val maxBand = if (isNr) 512 else 254
                if (bandNum == null || bandNum !in 1..maxBand) continue
                pci = pci?.takeIf { it in 0..(if (isNr) 1007 else 503) }
                arfcn = arfcn?.takeIf { it >= 0 }

                val dlBwMhz = dlBwCode?.let { bwTable[it] }?.let { it / 1000.0 }
                val ulBwMhz = ulBwCode?.let { bwTable[it] }?.let { it / 1000.0 }
                val freqMhz = if (arfcn != null) {
                    if (isNr) RfCalc.nrarfcnToFreqMhz(arfcn) else RfCalc.earfcnToInfo(arfcn)?.second
                } else null

                val meas = measMap[label]
                val sccIdx = Regex("""SCC\s*(\d+)""").find(up)?.groupValues?.get(1)
                carriers.add(
                    CaCarrierInfo(
                        label = label,
                        role = if (isPcc) "PCC" else if (sccIdx != null) "SCC $sccIdx" else "SCC",
                        tech = if (isNr) "NR" else "LTE",
                        isPcc = isPcc,
                        band = if (isNr) "n$bandNum" else "B$bandNum",
                        pci = pci,
                        arfcn = arfcn,
                        freqMhz = freqMhz,
                        dlBwMhz = dlBwMhz,
                        ulBwMhz = ulBwMhz,
                        dlState = dlStateVal,
                        ulState = ulStateVal,
                        scsKhz = scsKhz,
                        rsrp = meas?.rsrp,
                        rsrq = meas?.rsrq,
                        sinr = meas?.sinr,
                        cqi = cqiCa ?: meas?.cqi,
                        ri = dlRank ?: meas?.ri,
                        ulRi = ulRank,
                        dlMod = dlMod,
                        dlModName = dlMod?.let { EDMFAPP_MOD_NAMES[it] },
                        ulMod = ulMod,
                        ulModName = ulMod?.let { EDMFAPP_MOD_NAMES[it] },
                        dlMcs = dlMcs,
                        ulMcs = ulMcs,
                        dlPrb = dlPrb,
                        txPwr = txPwrCa ?: meas?.txPwr,
                    )
                )
            }

            if (carriers.isEmpty()) return CaInfo()
            val lteC = carriers.filter { it.tech == "LTE" }
            val nrC = carriers.filter { it.tech == "NR" }
            val umtsC = carriers.filter { it.tech == "3G" }
            val lteCombo = lteC.joinToString("+") { it.band }
            val nrCombo = nrC.joinToString("+") { it.band }
            val isEndc = lteC.isNotEmpty() && nrC.isNotEmpty()
            val combo = when {
                isEndc -> "$lteCombo + $nrCombo"
                lteCombo.isNotEmpty() -> lteCombo
                nrCombo.isNotEmpty() -> nrCombo
                else -> umtsC.joinToString("+") { it.band }
            }
            val dlSum = carriers.mapNotNull { it.dlBwMhz }.sum().takeIf { it > 0 }
            val activeCarriers = carriers.filter { it.isPcc || it.dlState == 2 }
            val activeDlSum = activeCarriers.mapNotNull { it.dlBwMhz }.sum().takeIf { it > 0 }
            val ulSum = carriers.mapNotNull { it.ulBwMhz }.sum().takeIf { it > 0 }
            // In EN-DC, prioritize NR PCC as the primary RF reference for Rank/Mod/MCS/RSRP/SINR
            val nrPcc = nrC.firstOrNull { it.isPcc } ?: nrC.firstOrNull()
            val ltePcc = lteC.firstOrNull { it.isPcc } ?: lteC.firstOrNull()
            val rfRef = if (isEndc && nrPcc != null) nrPcc else (carriers.firstOrNull { it.isPcc } ?: carriers.first())

            fun fmtBw(v: Double): String = if (v % 1.0 == 0.0) v.toInt().toString() else String.format(java.util.Locale.US, "%.1f", v)
            val summaryParts = carriers.map { c ->
                val bwTxt = c.dlBwMhz?.let { "(${fmtBw(it)}M)" }.orEmpty()
                "${c.band}$bwTxt"
            }
            val summary = summaryParts.joinToString(" + ") +
                (dlSum?.let { " = ${fmtBw(it)} MHz" }.orEmpty()) +
                (if (carriers.size > 1) " (${carriers.size}CC)" else "")

            return CaInfo(
                active = true,
                isCa = carriers.size > 1,
                isEndc = isEndc,
                carrierCount = carriers.size,
                activeCarrierCount = activeCarriers.size,
                combo = combo,
                summary = summary,
                totalDlBwMhz = dlSum,
                activeDlBwMhz = activeDlSum,
                totalUlBwMhz = ulSum,
                cqi = rfRef.cqi,
                ri = rfRef.ri,
                ulRi = rfRef.ulRi,
                dlMod = rfRef.dlMod,
                dlModName = rfRef.dlModName,
                ulMod = rfRef.ulMod,
                ulModName = rfRef.ulModName,
                dlMcs = rfRef.dlMcs,
                ulMcs = rfRef.ulMcs,
                dlPrb = rfRef.dlPrb,
                txPwr = rfRef.txPwr,
                scsKhz = rfRef.scsKhz,
                rfBand = rfRef.band,
                rfTech = rfRef.tech,
                rfRsrp = rfRef.rsrp,
                rfRsrq = rfRef.rsrq,
                rfSinr = rfRef.sinr,
                anchorBand = if (isEndc) ltePcc?.band else null,
                anchorBwMhz = if (isEndc) ltePcc?.dlBwMhz else null,
                anchorPci = if (isEndc) ltePcc?.pci else null,
                anchorRsrp = if (isEndc) ltePcc?.rsrp else null,
                anchorSinr = if (isEndc) ltePcc?.sinr else null,
                carriers = carriers,
            )
        }

        fun computeRankDistribution(samples: List<RfModRankSample>): RankDistribution {
            val valid = samples.mapNotNull { it.ri?.takeIf { r -> r in 1..4 } }
            if (valid.isEmpty()) return RankDistribution()
            val n = valid.size
            val pcts = (1..4).associateWith { r -> (valid.count { it == r } * 100.0) / n }
            return RankDistribution(
                samples = n,
                avgRank = valid.average(),
                maxRank = valid.maxOrNull(),
                pctByRank = pcts,
            )
        }

        fun computeModDistribution(codes: List<Int?>): ModDistribution {
            val valid = codes.mapNotNull { it?.takeIf { c -> c in 0..4 } }
            if (valid.isEmpty()) return ModDistribution()
            val n = valid.size
            val pcts = linkedMapOf<String, Double>()
            for ((code, name) in EDMFAPP_MOD_NAMES) {
                val cnt = valid.count { it == code }
                if (cnt > 0) pcts[name] = (cnt * 100.0) / n
            }
            return ModDistribution(samples = n, pctByName = pcts)
        }

        fun parseEcell(raw: String): List<CellInfo> {
            val m = Regex("""(?m)^\+ECELL:\s*(.+)""").find(raw) ?: return emptyList()
            val intRe = Regex("""^-?[0-9]+$""")
            fun parseIntAscii(s: String): Int? = if (intRe.matches(s)) s.toIntOrNull() else null
            val tokens = m.groupValues[1].split(",").map { it.trim() }
            val count = tokens.firstOrNull()?.let { parseIntAscii(it) } ?: return emptyList()
            if (count <= 0) return emptyList()
            val fields = tokens.drop(1)
            val maxChunks = fields.size / 15
            if (maxChunks <= 0) return emptyList()
            val nCells = minOf(count, maxChunks)
            val out = ArrayList<CellInfo>(nCells)
            var firstRat: Int? = null
            val invalidCids = setOf("", "0", "0000000", "00000000", "000000000", "00FFFFFFF", "FFFFFFF", "FFFFFFFF", "FFFFFFFFF")
            val invalidTacs = setOf("", "0", "FFFF", "FFFFFF", "FFFFFFF")

            for (i in 0 until nCells) {
                val ch = fields.subList(i * 15, (i + 1) * 15)
                val rat = parseIntAscii(ch[0]) ?: -1
                if (i == 0) firstRat = rat
                val cid = ch[1].trim('"')
                val tac = ch[2].trim('"')
                val mcc = ch[3].trim('"')
                val mnc = ch[4].trim('"')
                val pci = parseIntAscii(ch[5])?.takeIf { it in 0..1007 }
                val arfcn = parseIntAscii(ch[14])?.takeIf { it >= 0 }

                val cidValid = cid.uppercase() !in invalidCids
                val tacValid = tac.uppercase() !in invalidTacs
                val isServing = (i == 0) || (firstRat != null && rat != firstRat && cidValid && tacValid)

                var rsrp: Double? = null
                var rsrq: Double? = null
                var sinr: Double? = null
                var band = "-"
                var freqMhz: Double? = null

                val isEndcNr = rat == 13 && arfcn != null && arfcn >= 100000 && RfCalc.earfcnToInfo(arfcn) == null
                val isLte = rat in setOf(7, 9, 14) || (rat == 13 && !isEndcNr)
                val isNr = rat in setOf(8, 10, 11, 12) || isEndcNr

                if (isLte) {
                    val v8 = parseIntAscii(ch[8])
                    val v6 = parseIntAscii(ch[6])
                    val v9 = parseIntAscii(ch[9])
                    val v11 = parseIntAscii(ch[11])
                    val allZero = (v8 == null || v8 == 0) && (v9 == null || v9 == 0) && (v11 == null || v11 == 0)
                    if (!allZero) {
                        if (isValidRaw(v8) && v8 != 0) {
                            val cand = ((v8!! / 4.0) * 10.0).roundToInt() / 10.0
                            if (cand in -145.0..-0.1) rsrp = cand
                        } else if (isValidRaw(v6) && v6 != null && v6 in 1..97) {
                            val cand = (-140 + v6).toDouble()
                            if (cand in -145.0..-0.1) rsrp = cand
                        }
                        if (isValidRaw(v9) && !(v9 == 0 && rsrp == null)) {
                            val cand = ((v9!! / 4.0) * 10.0).roundToInt() / 10.0
                            if (cand in -40.0..0.0) rsrq = cand
                        }
                        if (isValidRaw(v11) && (v11 != 0 || rsrp != null)) {
                            val cand = v11!!.toDouble()
                            if (cand in -30.0..60.0) sinr = cand
                        }
                    }
                    if (arfcn != null) {
                        RfCalc.earfcnToInfo(arfcn)?.let { (bInfo, f) ->
                            band = "B${bInfo.band}"
                            freqMhz = f
                        }
                    }
                } else if (isNr) {
                    val v6 = parseIntAscii(ch[6])
                    val v7 = parseIntAscii(ch[7])
                    val v11 = parseIntAscii(ch[11])
                    if (isValidRaw(v6) && v6 != null && v6 in 1..126) {
                        val cand = (-156 + v6).toDouble()
                        if (cand in -156.0..-25.0) rsrp = cand
                    }
                    if (isValidRaw(v7) && v7 != null && v7 in 1..126) {
                        val cand = ((-43.0 + v7 * 0.5) * 10.0).roundToInt() / 10.0
                        if (cand in -43.0..20.0) rsrq = cand
                    }
                    if (isValidRaw(v11) && v11 != null && v11 in 1..127) {
                        val cand = ((-23.0 + v11 * 0.5) * 10.0).roundToInt() / 10.0
                        if (cand in -23.0..45.0) sinr = cand
                    }
                    if (arfcn != null) {
                        val (f, bList) = RfCalc.nrarfcnToBands(arfcn)
                        freqMhz = f
                        band = if (bList.isNotEmpty()) bList.joinToString("/") else "NR"
                    }
                } else if (rat in 0..6) {
                    val v8 = parseIntAscii(ch[8])
                    val v9 = parseIntAscii(ch[9])
                    val v6 = parseIntAscii(ch[6])
                    val v7 = parseIntAscii(ch[7])
                    val is3g = rat in setOf(2, 4, 5, 6)
                    if (isValidRaw(v8) && v8!! < 0) {
                        val cand = ((v8 / 4.0) * 10.0).roundToInt() / 10.0
                        if (cand in -130.0..-25.0) rsrp = cand
                    } else if (isValidRaw(v6) && v6 != null && v6 > 0 && (!is3g || v6 <= 96)) {
                        // Verified against live T750 3G capture: v6=49, v8=-288 (-72 dBm) => -121 + v6
                        val base = if (is3g) -121 else -111
                        val cand = (base + v6).toDouble()
                        if (cand in -125.0..-25.0) rsrp = cand
                    }
                    if (is3g) {
                        if (isValidRaw(v9) && v9!! < 0) {
                            val cand = ((v9 / 4.0) * 10.0).roundToInt() / 10.0
                            if (cand in -32.0..0.0) rsrq = cand
                        } else if (isValidRaw(v7) && v7 != null && v7 in 0..49) {
                            val cand = ((-24.5 + v7 * 0.5) * 10.0).roundToInt() / 10.0
                            if (cand in -32.0..0.0) rsrq = cand
                        }
                        if (arfcn != null) {
                            RfCalc.uarfcnToInfo(arfcn)?.let { (uInfo, f) ->
                                band = "W${uInfo.band}"
                                freqMhz = f
                            } ?: run { band = "3G" }
                        } else {
                            band = "3G"
                        }
                    } else {
                        band = "2G"
                    }
                }

                val (enbId, sectorId) = RfCalc.parseCellIdToEnb(cid, rat)
                out.add(
                    CellInfo(
                        isServing = isServing,
                        rat = rat,
                        ratName = ACTIVE_RAT_NAMES[rat] ?: "RAT($rat)",
                        cellId = if (cidValid) cid else "",
                        enbId = enbId,
                        sectorId = sectorId,
                        tac = if (tacValid) tac else "",
                        plmn = RfCalc.formatPlmn(mcc, mnc),
                        operator = RfCalc.plmnToOperator(mcc, mnc),
                        pci = pci,
                        arfcn = arfcn,
                        band = band,
                        freqMhz = freqMhz,
                        rsrp = rsrp,
                        rsrq = rsrq,
                        sinr = sinr,
                    )
                )
            }
            return out
        }
    }
}
