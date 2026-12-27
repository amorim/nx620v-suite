package com.nx620v.suite.data

import com.nx620v.suite.core.SshBridge
import com.nx620v.suite.core.TPLinkGdprClient
import com.nx620v.suite.core.toStringMap
import kotlin.math.roundToInt

/**
 * Hardware, thermals, fan control, CPU governor, HWNAT, RTL8367S switch, LEDs,
 * privacy/telemetry kill-switch, Remote Diag Stream (TCP RAM-only), mobiledog,
 * LAN clients, network diagnostics, and power actions.
 *
 * CRITICAL HARDWARE SAFETY:
 * - NEVER read or write `/proc/rtl8367s/reset` (instant switch crash/reboot).
 * - NEVER run `killall ubus` (breaks 5G SA PDN).
 */
class HardwareRepository(
    private val ssh: SshBridge,
    private val api: TPLinkGdprClient,
) {
    private var currentCurveGear: Int? = null
    private var fanTachoInitialized: Boolean = false
    private var savedPrivacyValues: Map<String, Map<String, String>> = emptyMap()

    fun resetCache() {
        currentCurveGear = null
        fanTachoInitialized = false
        savedPrivacyValues = emptyMap()
    }

    fun getHardwareOverview(
        fanMode: String,
        fanManualGear: Int,
        thermals: Map<String, Double>,
    ): HardwareOverview {
        val wanCfg = runCatching { api.getWanCfg() }.getOrDefault(emptyMap())
        val privacy = getPrivacyStatus()
        val diagStream = getDiagStreamStatus()

        val shell = """
            echo "__S_CPU__"
            echo "CUR=${'$'}(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null)"
            echo "GOV=${'$'}(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null)"
            echo "AGOV=${'$'}(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_available_governors 2>/dev/null)"
            echo "__S_ANT__"
            cat /proc/tp_lte_ant_switch 2>/dev/null
            cat /proc/tp_led_switch 2>/dev/null
            echo "__S_ETHPHY__"
            cat /proc/rtl8367s/phy_status 2>/dev/null || true
            echo "__S_ETHBR__"
            cat /proc/rtl8367s/hw_bridge 2>/dev/null || true
            echo "__S_ETH1__"
            cat /proc/mtketh/eth1_state 2>/dev/null || true
            echo "__S_SW__"
            cat /proc/rtl8367s/hw_led /proc/rtl8367s/port_mirror 2>/dev/null
            echo "__S_HNAT__"
            cat /proc/hnat/disabling_hwnat 2>/dev/null
            echo "__S_DF__"
            df -P / /data /tmp 2>/dev/null
            echo "__S_PS__"
            ps 2>/dev/null
            echo "__S_LEDS__"
            for l in /sys/class/leds/*; do [ -d "${'$'}l" ] && printf "%s\t%s\t%s\t%s\n" "${'$'}(basename ${'$'}l)" "${'$'}(cat ${'$'}l/brightness 2>/dev/null)" "${'$'}(cat ${'$'}l/max_brightness 2>/dev/null)" "${'$'}(cat ${'$'}l/trigger 2>/dev/null | tr '\n' ' ')"; done
            echo "__S_FAN__"
            grep "^FAN" /proc/tp_led 2>/dev/null || true
            echo "__S_FANRPM__"
            cat /proc/fan-speed/*/speed 2>/dev/null || true
            echo "__S_END__"
        """.trimIndent()

        val raw = ssh.runShell(shell, timeoutMs = 15_000L, retry = true)
        fun sec(k: String): String =
            Regex("""__S_${k}__\s*(.*?)(?=__S_[A-Z0-9]+__|$)""", RegexOption.DOT_MATCHES_ALL)
                .find(raw)?.groupValues?.get(1)?.trim().orEmpty()

        val cpuKv = sec("CPU").lineSequence().mapNotNull {
            val idx = it.indexOf('=')
            if (idx > 0) it.substring(0, idx).trim() to it.substring(idx + 1).trim() else null
        }.toMap()

        val antRaw = sec("ANT")
        val mainGpio = Regex("""MAIN ANT GPIO\(\d+\)=(\d)""").find(antRaw)?.groupValues?.get(1)?.toIntOrNull()
        val divGpio = Regex("""DIV ANT GPIO\(\d+\)=(\d)""").find(antRaw)?.groupValues?.get(1)?.toIntOrNull()
        val masterLed = Regex("""led_switch=(\d)""").find(antRaw)?.groupValues?.get(1)?.toIntOrNull()

        val ethPorts = ModemRepository.parsePhysicalEthernetPorts(
            phyStatusRaw = sec("ETHPHY"),
            hwBridgeRaw = sec("ETHBR"),
            eth1StateRaw = sec("ETH1"),
        )

        val swRaw = sec("SW")
        val hwLed = Regex("""hw_led=(\d)""").find(swRaw)?.groupValues?.get(1)?.toIntOrNull()
        val portMirror = Regex("""port_mirror\s*=\s*(\d)""").find(swRaw)?.groupValues?.get(1)?.toIntOrNull()

        val disHnat = Regex("""disabling_hwnat=(\d)""").find(sec("HNAT"))?.groupValues?.get(1)
        val hwnatEnabled = disHnat?.let { it == "0" }

        val storage = mutableListOf<StorageMount>()
        val seenMounts = mutableSetOf<String>()
        for (ln in sec("DF").lineSequence().drop(1)) {
            val toks = ln.trim().split(Regex("\\s+"))
            if (toks.size >= 6 && toks[1].toLongOrNull() != null && toks[2].toLongOrNull() != null) {
                val mnt = toks[5]
                if (seenMounts.add(mnt)) {
                    storage.add(
                        StorageMount(
                            mount = mnt,
                            totalMb = ((toks[1].toLong() / 1024.0) * 10.0).roundToInt() / 10.0,
                            usedMb = ((toks[2].toLong() / 1024.0) * 10.0).roundToInt() / 10.0,
                            usePct = toks[4],
                        )
                    )
                }
            }
        }

        val psText = sec("PS")
        val daemons = WATCHED_DAEMONS.map { matchDaemon(psText, it) }

        val leds = sec("LEDS").lineSequence().mapNotNull { ln ->
            val p = ln.split("\t")
            if (p.size >= 4) {
                val trigRaw = p[3].trim()
                val curTrig = Regex("""\[([^\]]+)]""").find(trigRaw)?.groupValues?.get(1) ?: "none"
                LedInfo(
                    name = p[0].trim(),
                    brightness = p[1].trim().toIntOrNull() ?: 0,
                    maxBrightness = p[2].trim().toIntOrNull() ?: 255,
                    trigger = curTrig,
                    triggers = trigRaw.split(Regex("\\s+")).map { it.trim('[', ']') }.filter { it.isNotEmpty() },
                )
            } else null
        }.toList()

        val actualGear = ModemRepository.parseFanGearFromTpLed(sec("FAN"))
        val rpm = Regex("""(\d+)""").find(sec("FANRPM"))?.groupValues?.get(1)?.toIntOrNull()
        val thermalEngine = matchDaemon(psText, "thermal_engine")
        val peakTemp = thermals.values.maxOrNull()

        return HardwareOverview(
            cpuFreq = CpuFreqInfo(
                curMhz = cpuKv["CUR"]?.toIntOrNull()?.div(1000),
                governor = cpuKv["GOV"].orEmpty(),
                availableGovernors = cpuKv["AGOV"].orEmpty().split(Regex("\\s+")).filter { it.isNotBlank() },
            ),
            hwnatEnabled = hwnatEnabled,
            switchHwLed = hwLed,
            switchPortMirror = portMirror,
            masterLed = masterLed,
            antennaMainGpio = mainGpio,
            antennaDivGpio = divGpio,
            antennaType = wanCfg["antennaType"],
            roamingEnabled = wanCfg["roamingEnabled"]?.let { it == "1" },
            imsSwitch = wanCfg["imsSwitch"]?.let { it == "1" },
            ethPorts = ethPorts,
            storage = storage,
            daemons = daemons,
            leds = leds,
            fan = FanStatus(
                mode = fanMode,
                targetGear = if (fanMode == "manual") fanManualGear else (currentCurveGear ?: 0),
                actualGear = actualGear,
                rpm = rpm,
                peakTempC = peakTemp,
                thermalEnginePaused = thermalEngine.paused,
                failsafeActive = (peakTemp ?: 0.0) >= FAN_FAILSAFE_C,
            ),
            privacy = privacy,
            diagStream = diagStream,
        )
    }

    // --- Fan Control ---

    fun initFanTachometer() {
        if (fanTachoInitialized) return
        val cmd = """
            insmod /lib/modules/fan_speed.ko 2>/dev/null || true
            echo pullsel 11 1 > /sys/devices/platform/10005000.pinctrl/mt_gpio 2>/dev/null || true
            for f in /proc/fan-speed/*; do [ -e "${'$'}f/switch" ] && echo 1 > "${'$'}f/switch" 2>/dev/null; done
            ls /proc/fan-speed/*/speed >/dev/null 2>&1 && echo __TACH_OK__ || true
        """.trimIndent()
        val out = runCatching { ssh.runShell(cmd, timeoutMs = 8_000L) }.getOrDefault("")
        if ("__TACH_OK__" in out) {
            fanTachoInitialized = true
        }
    }

    fun applyFanManual(gear: Int): String {
        val g = gear.coerceIn(0, 3)
        currentCurveGear = null
        // Only load fan_speed.ko when leaving factory mode (matches upstream 843e961)
        initFanTachometer()
        return ssh.runShell(
            "killall -STOP thermal_engine 2>/dev/null || true; /lib/fan_speed set $g 2>&1",
            timeoutMs = 8_000L,
        )
    }

    fun applyFanFactory(): String {
        // Never load fan_speed.ko in factory mode
        currentCurveGear = null
        return ssh.runShell("killall -CONT thermal_engine 2>/dev/null || true", timeoutMs = 8_000L)
    }

    fun evaluateAndApplyFanCurve(
        peakTempC: Double?,
        t1: Double,
        t2: Double,
        t3: Double,
        hysteresis: Double,
    ): Int {
        val prev = currentCurveGear
        val next = computeCurveGear(peakTempC, prev ?: 0, t1, t2, t3, hysteresis)
        if (prev == null || next != prev) {
            applyFanManual(next)
            currentCurveGear = next
        }
        return next
    }

    // --- CPU / HWNAT / Switch / LEDs ---

    fun setCpuGovernor(governor: String): String {
        val g = governor.trim().lowercase()
        require(g in ALLOWED_GOVERNORS) { "Invalid CPU governor: $governor" }
        return ssh.runShell(
            "for f in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo $g > ${'$'}f 2>&1; done; cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor",
            timeoutMs = 8_000L,
        )
    }

    fun setHwnat(enabled: Boolean): String {
        val v = if (enabled) "0" else "1"
        return ssh.runShell("echo $v > /proc/hnat/disabling_hwnat 2>&1; cat /proc/hnat/disabling_hwnat 2>&1", timeoutMs = 8_000L)
    }

    /**
     * Only allows `hw_led` and `port_mirror`. NEVER touches `/proc/rtl8367s/reset`.
     */
    fun setSwitchOption(hwLed: Boolean? = null, portMirror: Boolean? = null): String {
        val cmds = mutableListOf<String>()
        hwLed?.let { cmds.add("echo ${if (it) 1 else 0} > /proc/rtl8367s/hw_led 2>&1") }
        portMirror?.let { cmds.add("echo ${if (it) 1 else 0} > /proc/rtl8367s/port_mirror 2>&1") }
        require(cmds.isNotEmpty()) { "No switch option specified" }
        cmds.add("cat /proc/rtl8367s/hw_led /proc/rtl8367s/port_mirror 2>&1")
        return ssh.runShell(cmds.joinToString("; "), timeoutMs = 8_000L)
    }

    fun setLed(name: String, brightness: Int? = null, trigger: String? = null): String {
        require(Regex("^[a-zA-Z0-9:_-]+$").matches(name)) { "Invalid LED name" }
        require(brightness != null || trigger != null) { "Specify brightness or trigger" }
        val cmds = mutableListOf<String>()
        if (trigger != null) {
            require(Regex("^[a-zA-Z0-9_-]+$").matches(trigger)) { "Invalid LED trigger" }
            cmds.add("echo $trigger > /sys/class/leds/$name/trigger")
        }
        if (brightness != null) {
            val b = brightness.coerceIn(0, 255)
            cmds.add("echo $b > /sys/class/leds/$name/brightness")
        }
        return ssh.runShell(cmds.joinToString(" && ") + " 2>&1", timeoutMs = 8_000L)
    }

    // --- Privacy / Telemetry Kill-Switch ---

    fun getPrivacyStatus(): PrivacyStatus {
        var ms: Map<String, String> = emptyMap()
        var fc: Map<String, String> = emptyMap()
        var fa: Map<String, String> = emptyMap()
        var bd: Map<String, String> = emptyMap()
        runCatching {
            api.withSession {
                ms = runCatching { api.dm("DEV2_MANAGEMENT_SERVER", "go", mapOf("stack" to "0,0,0,0,0,0")).dataObj.toStringMap() }.getOrDefault(emptyMap())
                fc = runCatching { api.dm("FW_CHECK", "go", mapOf("stack" to "0,0,0,0,0,0")).dataObj.toStringMap() }.getOrDefault(emptyMap())
                fa = runCatching { api.dm("FW_AUTO_UPGRADE", "go", mapOf("stack" to "0,0,0,0,0,0")).dataObj.toStringMap() }.getOrDefault(emptyMap())
                bd = runCatching { api.dm("DEV2_BULKDATA", "go", mapOf("stack" to "0,0,0,0,0,0")).dataObj.toStringMap() }.getOrDefault(emptyMap())
            }
        }
        val psRaw = runCatching { ssh.runShell("ps 2>/dev/null", timeoutMs = 8_000L, retry = true) }.getOrDefault("")
        return PrivacyStatus(
            cwmpEnabled = ms["enableCWMP"]?.let { it == "1" },
            fwCheckEnabled = fc["enable"]?.let { it == "1" },
            fwAutoUpgradeEnabled = fa["enable"]?.let { it == "1" },
            bulkDataEnabled = bd["enable"]?.let { it == "1" },
            daemons = TELEMETRY_DAEMONS.map { matchDaemon(psRaw, it) },
        )
    }

    fun setTelemetryPrivacy(blockTelemetry: Boolean): PrivacyStatus {
        val errors = mutableListOf<String>()
        runCatching {
            api.withSession {
                if (blockTelemetry) {
                    if (savedPrivacyValues.isEmpty()) {
                        val snap = mutableMapOf<String, Map<String, String>>()
                        listOf("DEV2_MANAGEMENT_SERVER", "FW_CHECK", "FW_AUTO_UPGRADE", "FW_FORCE_UPGRADE", "DEV2_BULKDATA").forEach { oid ->
                            runCatching {
                                snap[oid] = api.dm(oid, "go", mapOf("stack" to "0,0,0,0,0,0")).dataObj.toStringMap()
                            }
                        }
                        savedPrivacyValues = snap
                    }
                    fun writeOff(oid: String, body: Map<String, String>) {
                        runCatching {
                            val r = api.dm(oid, "so", body)
                            if (!r.success) errors.add("$oid(err=${r.errorCode})")
                        }.onFailure { errors.add("$oid(${it.message})") }
                    }
                    writeOff("DEV2_MANAGEMENT_SERVER", mapOf("stack" to "0,0,0,0,0,0", "enableCWMP" to "0", "periodicInformEnable" to "0", "upgradesManaged" to "0"))
                    writeOff("FW_CHECK", mapOf("stack" to "0,0,0,0,0,0", "enable" to "0"))
                    writeOff("FW_AUTO_UPGRADE", mapOf("stack" to "0,0,0,0,0,0", "enable" to "0"))
                    writeOff("FW_FORCE_UPGRADE", mapOf("stack" to "0,0,0,0,0,0", "enable" to "0"))
                    writeOff("DEV2_BULKDATA", mapOf("stack" to "0,0,0,0,0,0", "enable" to "0"))
                } else {
                    val msOrig = savedPrivacyValues["DEV2_MANAGEMENT_SERVER"]
                    val fcOrig = savedPrivacyValues["FW_CHECK"]
                    val faOrig = savedPrivacyValues["FW_AUTO_UPGRADE"]
                    val ffOrig = savedPrivacyValues["FW_FORCE_UPGRADE"]
                    val bdOrig = savedPrivacyValues["DEV2_BULKDATA"]
                    fun restore(oid: String, body: Map<String, String>) {
                        runCatching {
                            val r = api.dm(oid, "so", body)
                            if (!r.success) errors.add("$oid(err=${r.errorCode})")
                        }.onFailure { errors.add("$oid(${it.message})") }
                    }
                    restore(
                        "DEV2_MANAGEMENT_SERVER",
                        mapOf(
                            "stack" to "0,0,0,0,0,0",
                            "enableCWMP" to (msOrig?.get("enableCWMP") ?: "1"),
                            "periodicInformEnable" to (msOrig?.get("periodicInformEnable") ?: "1"),
                            "upgradesManaged" to (msOrig?.get("upgradesManaged") ?: "0"),
                        ),
                    )
                    restore("FW_CHECK", mapOf("stack" to "0,0,0,0,0,0", "enable" to (fcOrig?.get("enable") ?: "1")))
                    if (faOrig?.get("enable") != null) {
                        restore("FW_AUTO_UPGRADE", mapOf("stack" to "0,0,0,0,0,0", "enable" to faOrig.getValue("enable")))
                    }
                    if (ffOrig?.get("enable") != null) {
                        restore("FW_FORCE_UPGRADE", mapOf("stack" to "0,0,0,0,0,0", "enable" to ffOrig.getValue("enable")))
                    }
                    if (bdOrig?.get("enable") != null) {
                        restore("DEV2_BULKDATA", mapOf("stack" to "0,0,0,0,0,0", "enable" to bdOrig.getValue("enable")))
                    }
                    savedPrivacyValues = emptyMap()
                }
            }
        }.onFailure { errors.add("TR-181(${it.message})") }

        val sig = if (blockTelemetry) "-STOP" else "-CONT"
        val cmd = TELEMETRY_DAEMONS.joinToString("; ") { "killall $sig $it 2>/dev/null || true" }
        ssh.runShell(cmd, timeoutMs = 8_000L)
        if (errors.isNotEmpty()) {
            error("Partial privacy update: ${errors.joinToString(", ")}")
        }
        return getPrivacyStatus()
    }

    // --- Remote Diag Stream (TCP via built-in emdlogger1, RAM-only) ---

    fun getDiagStreamStatus(): DiagStreamStatus {
        val raw = runCatching {
            ssh.runShell(
                """
                echo "__D_IP__"
                ifconfig br0 2>/dev/null | awk '/inet addr:/{sub(/addr:/,"",${'$'}2); print ${'$'}2; exit}'
                echo "__D_PS__"
                ps 2>/dev/null | grep -E "emdlogger1|log_controld" | grep -v grep
                echo "__D_NET__"
                netstat -tlpn 2>/dev/null | grep emdlogger1
                echo "__D_END__"
                """.trimIndent(),
                timeoutMs = 8_000L,
                retry = true,
            )
        }.getOrDefault("")

        fun sec(k: String): String =
            Regex("""__D_${k}__\s*(.*?)(?=__D_[A-Z0-9]+__|$)""", RegexOption.DOT_MATCHES_ALL)
                .find(raw)?.groupValues?.get(1)?.trim().orEmpty()

        val lanIp = Regex("""\b(\d{1,3}(?:\.\d{1,3}){3})\b""").find(sec("IP"))?.groupValues?.get(1) ?: ssh.host
        var emdPid: Int? = null
        var lcRunning = false
        for (ln in sec("PS").lineSequence()) {
            val toks = ln.trim().split(Regex("\\s+"))
            if ("emdlogger1" in ln) emdPid = toks.firstOrNull()?.toIntOrNull()
            if ("log_controld" in ln) lcRunning = true
        }
        var listenIp: String? = null
        var listenPort: Int? = null
        for (ln in sec("NET").lineSequence()) {
            val m = Regex("""(?:\b(\d{1,3}(?:\.\d{1,3}){3})|:::?|\[::\]):(\d+)\b""").find(ln)
            if (m != null) {
                val rawIp = m.groupValues[1]
                listenIp = if (rawIp.isEmpty() || rawIp == "0.0.0.0") lanIp else rawIp
                listenPort = m.groupValues[2].toIntOrNull()
                break
            }
        }
        return DiagStreamStatus(
            running = listenPort != null || emdPid != null,
            listening = listenPort != null,
            ip = listenIp ?: lanIp,
            port = listenPort ?: 10001,
            pid = emdPid,
            logControld = lcRunning,
        )
    }

    fun setDiagStream(enabled: Boolean, port: Int = 10001): DiagStreamStatus {
        require(port in 1024..65535) { "Invalid TCP port (use 1024-65535)" }
        if (!enabled) {
            ssh.runShell(
                """
                killall emdlogger1 log_controld 2>/dev/null || true
                sleep 0.5
                killall -9 emdlogger1 log_controld 2>/dev/null || true
                sleep 0.3
                if [ -f /tmp/system_diag.bak ]; then
                    cp /tmp/system_diag.bak /tmp/config_uci/system && rm -f /tmp/system_diag.bak
                fi
                """.trimIndent(),
                timeoutMs = 10_000L,
            )
            return getDiagStreamStatus()
        }

        val lanIpRaw = ssh.runShell(
            "ifconfig br0 2>/dev/null | awk '/inet addr:/{sub(/addr:/,\"\",\$2); print \$2; exit}'",
            timeoutMs = 5_000L,
        )
        val lanIp = Regex("""\b(\d{1,3}(?:\.\d{1,3}){3})\b""").find(lanIpRaw)?.groupValues?.get(1) ?: ssh.host

        val origOut = ssh.runShell(
            """
            killall emdlogger1 log_controld 2>/dev/null || true
            sleep 0.3
            killall -9 emdlogger1 log_controld 2>/dev/null || true
            if [ ! -f /tmp/system_diag.bak ] && [ -f /tmp/config_uci/system ]; then
                cp /tmp/config_uci/system /tmp/system_diag.bak
            fi
            echo '__CFG_START__'
            cat /tmp/system_diag.bak 2>/dev/null || cat /tmp/config_uci/system 2>/dev/null
            echo '__CFG_END__'
            """.trimIndent(),
            timeoutMs = 10_000L,
        )
        var cfg = Regex("""__CFG_START__\s*(.*?)__CFG_END__""", RegexOption.DOT_MATCHES_ALL)
            .find(origOut)?.groupValues?.get(1).orEmpty()
            .replace("\r\n", "\n")
            .replace("\r", "\n")
        if (cfg.isBlank()) {
            error("Could not read /tmp/config_uci/system before enabling Diag Stream")
        }

        fun setOpt(text: String, key: String, value: String): String {
            val pat = Regex("""^(\s*option\s+${Regex.escape(key)}\s+).*$""", RegexOption.MULTILINE)
            return if (pat.containsMatchIn(text)) {
                pat.replace(text) { mr -> "${mr.groupValues[1]}'$value'" }
            } else {
                text.trimEnd('\n') + "\n\toption $key '$value'\n"
            }
        }
        cfg = setOpt(cfg, "md_start", "1")
        cfg = setOpt(cfg, "md_save_mode", "4")
        cfg = setOpt(cfg, "md_log_ip", lanIp)
        cfg = setOpt(cfg, "md_log_port", port.toString())
        if (!cfg.endsWith("\n")) cfg += "\n"

        ssh.runShell(
            "cat <<'__DIAG_CFG__' > /tmp/config_uci/system\n${cfg}__DIAG_CFG__\n" +
                "/usr/bin/emdlogger1 >/dev/null 2>&1 &\n" +
                "sleep 1.5\n" +
                "/usr/bin/log_controld >/dev/null 2>&1 &",
            timeoutMs = 12_000L,
        )

        var st = getDiagStreamStatus()
        repeat(6) {
            if (st.listening) return st
            Thread.sleep(500)
            st = getDiagStreamStatus()
        }
        return st
    }

    // --- Network Diagnostics, LAN Clients & Revert All ---

    fun runNetworkDiag(tool: String, target: String): String {
        val cleanTarget = target.trim()
        require(Regex("^[a-zA-Z0-9._:-]{1,128}$").matches(cleanTarget)) {
            "Invalid target host/IP: $target"
        }
        val quoted = SshBridge.shellQuote(cleanTarget)
        val cmd = when (tool.lowercase()) {
            "ping" -> "ping -c 4 -W 3 $quoted 2>&1"
            "traceroute" -> "traceroute -m 15 -w 2 -n $quoted 2>&1"
            "nslookup" -> "nslookup $quoted 2>&1"
            else -> error("Invalid diagnostic tool: $tool")
        }
        return ssh.runShell("export PATH=/sbin:/usr/sbin:/bin:/usr/bin; $cmd", timeoutMs = 25_000L)
    }

    fun getLanClients(): List<LanClientInfo> {
        val raw = ssh.runShell(
            """
            echo "__L_LEASES__"
            cat /tmp/dhcp.leases /var/tmp/dhcp.leases /var/lib/misc/dnsmasq.leases 2>/dev/null || true
            echo "__L_ARP__"
            cat /proc/net/arp 2>/dev/null || true
            echo "__L_END__"
            """.trimIndent(),
            timeoutMs = 8_000L,
            retry = true,
        )
        fun sec(k: String): String =
            Regex("""__L_${k}__\s*(.*?)(?=__L_[A-Z0-9]+__|$)""", RegexOption.DOT_MATCHES_ALL)
                .find(raw)?.groupValues?.get(1)?.trim().orEmpty()

        val leaseNames = mutableMapOf<String, String>()
        for (ln in sec("LEASES").lineSequence()) {
            val p = ln.trim().split(Regex("\\s+"))
            if (p.size >= 4) {
                val mac = p[1].lowercase()
                val host = p[3].takeUnless { it == "*" }.orEmpty()
                if (host.isNotEmpty()) leaseNames[mac] = host
            }
        }
        val out = mutableListOf<LanClientInfo>()
        for (ln in sec("ARP").lineSequence().drop(1)) {
            val p = ln.trim().split(Regex("\\s+"))
            if (p.size >= 6) {
                val ip = p[0]
                val flags = p[2]
                val mac = p[3].lowercase()
                val iface = p[5]
                if (flags == "0x0" || mac == "00:00:00:00:00:00") continue
                out.add(
                    LanClientInfo(
                        ip = ip,
                        mac = mac.uppercase(),
                        hostname = leaseNames[mac].orEmpty(),
                        iface = iface,
                    )
                )
            }
        }
        return out.sortedBy { it.ip }
    }

    fun revertAllMods(
        modemRepo: ModemRepository,
        wifiRepo: WifiRepository,
        starlinkRepo: StarlinkRepository? = null,
    ): String {
        val steps = mutableListOf<String>()
        val failed = mutableListOf<String>()
        fun step(name: String, block: () -> Unit) {
            runCatching(block).onSuccess { steps.add(name) }.onFailure { failed.add("$name(${it.message?.take(32)})") }
        }
        step("Fan=Factory") { applyFanFactory() }
        step("CPU=schedutil") { setCpuGovernor("schedutil") }
        step("HWNAT=ON") { setHwnat(true) }
        step("Telemetry=Restored") { setTelemetryPrivacy(false) }
        step("DiagTCP=OFF") { setDiagStream(false) }
        step("mobiledog=ON") { controlMobiledog("start") }
        step("Starlink=OFF") {
            if (starlinkRepo != null && starlinkRepo.active) starlinkRepo.deactivate()
            else ssh.at("AT+CEMODE=2", timeoutMs = 10_000L)
        }
        step("RF5G=Default") {
            modemRepo.applyRfPerfProfile(
                ModemRepository.RF_PERF_BLOCKS.keys.associateWith { false },
                renegotiate = false,
            )
        }
        step("Radio=Unlocked") { modemRepo.unlockAll() }
        step("WiFi5G") {
            val mounted = ssh.runShell("mount | grep -q 'tmpfs on /var/run/misc/misc_ro' && echo 1 || echo 0", timeoutMs = 5_000L)
            if ("1" in mounted) {
                wifiRepo.revert160MhzStock()
            }
        }
        return buildString {
            append("Reverted: ").append(steps.joinToString(", "))
            if (failed.isNotEmpty()) append(" | Failed: ").append(failed.joinToString(", "))
        }
    }

    // --- Mobiledog & Power ---

    fun controlMobiledog(action: String): String = when (action.lowercase()) {
        "pause" -> ssh.runShell("killall -STOP mobiledog 2>&1 || true; pidof mobiledog || true")
        "resume" -> ssh.runShell("killall -CONT mobiledog 2>&1 || true; pidof mobiledog || true")
        "stop" -> ssh.runShell("killall -CONT mobiledog 2>/dev/null || true; killall mobiledog 2>&1 || true; sleep 0.2; pidof mobiledog || true")
        "start" -> ssh.runShell(
            "if pidof mobiledog >/dev/null; then killall -CONT mobiledog 2>/dev/null || true; " +
                "else /usr/sbin/mobiledog >/dev/null 2>&1 & fi; sleep 0.3; pidof mobiledog || true"
        )
        else -> error("Invalid mobiledog action: $action")
    }

    fun powerAction(action: String): String = when (action.lowercase()) {
        "rf_cycle" -> ssh.atBatch(listOf("AT+CFUN=4", "AT+CFUN=1"), mapOf(0 to 1.5)).joinToString("\n")
        "airplane_on" -> ssh.at("AT+CFUN=4")
        "airplane_off" -> ssh.at("AT+CFUN=1")
        "modem_reboot" -> ssh.at("AT+CFUN=1,1")
        "router_reboot" -> {
            runCatching { ssh.runShell("(sleep 0.5; reboot) >/dev/null 2>&1 & echo REBOOT_SCHEDULED", timeoutMs = 6_000L) }
                .getOrDefault("Reboot dispatched")
        }
        else -> error("Invalid power action: $action")
    }

    companion object {
        const val FAN_FAILSAFE_C = 92.0
        private val ALLOWED_GOVERNORS = setOf("conservative", "ondemand", "userspace", "powersave", "performance", "schedutil")
        private val TELEMETRY_DAEMONS = listOf("cwmp", "obuspa", "cloud-brd", "cloud_client", "cloud_https", "qoeStatisticsHandler")
        private val WATCHED_DAEMONS = listOf(
            "ql_ril_service", "atcid", "mobile", "mobiledog", "thermal_engine",
            "dnsmasq", "dropbear", "cwmp", "obuspa", "cloud-brd", "cloud_client",
        )

        fun computeCurveGear(
            peakTempC: Double?,
            currentGear: Int,
            t1: Double,
            t2: Double,
            t3: Double,
            hysteresis: Double,
        ): Int {
            if (peakTempC == null) return currentGear.coerceIn(0, 3)
            if (peakTempC >= FAN_FAILSAFE_C) return 3
            val h = hysteresis.coerceAtLeast(1.0)
            var g = currentGear.coerceIn(0, 3)
            // Step up immediately
            if (peakTempC >= t3) return 3
            if (peakTempC >= t2 && g < 2) g = 2
            if (peakTempC >= t1 && g < 1) g = 1
            // Step down with hysteresis
            if (g == 3 && peakTempC < t3 - h) g = if (peakTempC >= t2) 2 else if (peakTempC >= t1) 1 else 0
            if (g == 2 && peakTempC < t2 - h) g = if (peakTempC >= t1) 1 else 0
            if (g == 1 && peakTempC < t1 - h) g = 0
            return g
        }

        private fun matchDaemon(psText: String, name: String): DaemonStatus {
            for (ln in psText.lineSequence()) {
                val p = ln.trim().split(Regex("\\s+"))
                if (p.size >= 5 && p[0].all { it.isDigit() }) {
                    val exe = p[4].trim('[', ']').substringAfterLast('/')
                    if (exe == name) {
                        return DaemonStatus(
                            name = name,
                            running = true,
                            paused = p[3].uppercase().startsWith("T"),
                            pid = p[0],
                        )
                    }
                }
            }
            return DaemonStatus(name = name, running = false, paused = false, pid = "")
        }
    }
}
