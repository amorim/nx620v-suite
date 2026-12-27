package com.nx620v.suite.data

import android.content.Context
import com.nx620v.suite.core.SshBridge
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import java.net.InetAddress
import java.net.URI
import java.security.MessageDigest
import java.util.Locale

/**
 * Controller for the atomic in-RAM `nx_netload` engine on the TP-Link NX620v (`/var/tmp/nx_netload/`).
 *
 * Uses the exact same router-side lockdir, `state.json`, and `--ctl` protocol as the Web backend,
 * allowing PC (Web) and Phone (Android) to observe and control the exact same live instance
 * with zero conflict and zero flash writes.
 */
class NetloadRepository(
    private val context: Context,
    private val ssh: SshBridge,
) {
    @Volatile
    private var cachedMd5: String? = null
    private val deployLock = Any()

    private fun readAssetBytes(): ByteArray =
        context.assets.open("nx_netload").use { it.readBytes() }

    private fun localMd5(bytes: ByteArray): String {
        cachedMd5?.let { return it }
        val digest = MessageDigest.getInstance("MD5").digest(bytes)
        val hex = digest.joinToString("") { "%02x".format(it) }
        cachedMd5 = hex
        return hex
    }

    fun ensureDeployed() = synchronized(deployLock) {
        val raw = readAssetBytes()
        val wantMd5 = localMd5(raw)
        val curMd5 = ssh.runEphemeralShell(
            "[ -x $REMOTE_BIN ] && md5sum $REMOTE_BIN 2>/dev/null | awk '{print \$1}' || echo MISSING",
            timeoutMs = 6_000L,
        ).trim().lowercase(Locale.US)
        if (curMd5 == wantMd5) return@synchronized

        val tmpBin = "$REMOTE_BIN.tmp.${System.currentTimeMillis()}"
        ssh.runEphemeralShell("rm -f $tmpBin", timeoutMs = 5_000L)
        val step = 180
        val batch = mutableListOf<String>()
        var i = 0
        try {
            while (i < raw.size) {
                val end = (i + step).coerceAtMost(raw.size)
                val hx = buildString((end - i) * 4) {
                    for (j in i until end) {
                        val b = raw[j].toInt() and 0xFF
                        append("\\x")
                        append(HEX_CHARS[b ushr 4])
                        append(HEX_CHARS[b and 0x0F])
                    }
                }
                batch.add("echo -ne \"$hx\" >> $tmpBin")
                if (batch.size >= 12) {
                    ssh.runEphemeralShell(batch.joinToString("; "), timeoutMs = 20_000L)
                    batch.clear()
                }
                i = end
            }
            if (batch.isNotEmpty()) {
                ssh.runEphemeralShell(batch.joinToString("; "), timeoutMs = 20_000L)
            }
            val remMd5 = ssh.runEphemeralShell(
                "chmod 755 $tmpBin && MD5=\$(md5sum $tmpBin 2>/dev/null | awk '{print \$1}') && " +
                    "if [ \"\$MD5\" = \"$wantMd5\" ]; then ln -f $tmpBin $REMOTE_BIN && rm -f $tmpBin; else rm -f $tmpBin; fi && echo \"\$MD5\"",
                timeoutMs = 8_000L,
            ).trim().lowercase(Locale.US)
            if (remMd5 != wantMd5) {
                error("Falha ao implantar nx_netload em RAM (md5=$remMd5, esperado=$wantMd5)")
            }
        } catch (t: Throwable) {
            runCatching { ssh.runEphemeralShell("rm -f $tmpBin", timeoutMs = 4_000L) }
            throw t
        }
    }

    fun getStatus(): NetloadState {
        val cmd =
            "if [ -x $REMOTE_BIN ]; then $REMOTE_BIN --status; else " +
                SAFE_PID_ALIVE_SH +
                "ALIVE=0; " +
                "if [ -f $REMOTE_LOCK_PID ]; then " +
                "  P=\$(cat $REMOTE_LOCK_PID 2>/dev/null); " +
                "  if is_nl_pid \"\$P\"; then ALIVE=1; fi; " +
                "fi; " +
                "echo \"ALIVE=\$ALIVE\"; " +
                "[ -f $REMOTE_STATE_FILE ] && cat $REMOTE_STATE_FILE 2>/dev/null || true; fi"
        val raw = ssh.runEphemeralShell(cmd, timeoutMs = 6_000L)
        return parseRouterStatus(raw)
    }

    fun start(
        serverCode: String = "sao",
        customUrl: String = "",
        threads: Int = 8,
        rateMbps: Double = 0.0,
        durationSec: Long = 300L,
        targetMb: Long = 0L,
        iface: String = "",
    ): NetloadState {
        ensureDeployed()
        val srv = findServer(serverCode)
        val cleanCustom = customUrl.trim()
        val url: String
        val code: String
        val label: String
        val ip: String
        if (cleanCustom.isNotEmpty()) {
            val (validUrl, safeLabel) = validateCustomUrl(cleanCustom)
            url = validUrl
            code = "custom"
            label = safeLabel
            ip = ""
        } else {
            url = srv.url
            code = srv.code
            label = srv.label
            ip = srv.ip
        }

        require(rateMbps.isFinite()) { "Taxa inválida" }
        val thr = threads.coerceIn(1, 32)
        val rate = rateMbps.coerceIn(0.0, 10000.0)
        val dur = durationSec.coerceIn(0L, 86400L)
        val tmb = targetMb.coerceIn(0L, 1048576L)
        val ifaceClean = iface.trim()
        require(ifaceClean.isEmpty() || Regex("""^[A-Za-z0-9._-]{1,15}$""").matches(ifaceClean)) {
            "Interface inválida: $ifaceClean"
        }

        val args = mutableListOf(
            REMOTE_BIN,
            "--daemon",
            "--url", url,
            "--code", code,
            "--label", label,
            "--threads", thr.toString(),
            "--rate", String.format(Locale.US, "%.2f", rate),
            "--duration", dur.toString(),
            "--target-mb", tmb.toString(),
        )
        if (ip.isNotEmpty()) {
            args.add("--ip")
            args.add(ip)
        }
        if (ifaceClean.isNotEmpty()) {
            args.add("--iface")
            args.add(ifaceClean)
        }
        val cmdLine = args.joinToString(" ") { shellQuote(it) } + " 2>&1"
        val out = ssh.runEphemeralShell(cmdLine, timeoutMs = 10_000L).trim()

        var alreadyRunning = false
        var sawOkJson = false
        out.lineSequence().map { it.trim() }.filter { it.startsWith("{") && it.endsWith("}") }.forEach { line ->
            runCatching {
                val obj = json.parseToJsonElement(line).jsonObject
                if (obj["ok"]?.jsonPrimitive?.contentOrNull == "false") {
                    error("nx_netload falhou: ${obj["error"]?.jsonPrimitive?.contentOrNull ?: "erro"}")
                }
                sawOkJson = true
                if (obj["already_running"]?.jsonPrimitive?.contentOrNull == "true") {
                    alreadyRunning = true
                }
            }.onFailure {
                if (it is IllegalStateException) throw it
            }
        }
        if (!sawOkJson) {
            error("nx_netload não confirmou inicialização: ${out.ifBlank { "saída vazia" }}")
        }

        Thread.sleep(350L)
        return getStatus().copy(alreadyRunning = alreadyRunning)
    }

    fun control(
        pause: Boolean? = null,
        rateMbps: Double? = null,
        threads: Int? = null,
        extendSec: Long? = null,
        stop: Boolean = false,
    ): NetloadState {
        if (rateMbps != null) require(rateMbps.isFinite()) { "Taxa inválida" }
        val spec = buildControlSpec(
            pause = pause,
            rateMbps = rateMbps,
            threads = threads,
            extendSec = extendSec,
            stop = stop,
        )
        if (spec.isNotEmpty()) {
            val ctlOut = ssh.runEphemeralShell("$REMOTE_BIN --ctl ${shellQuote(spec)} 2>&1", timeoutMs = 5_000L).trim()
            if (ctlOut.replace(" ", "").contains("\"ok\":false")) {
                error("nx_netload --ctl falhou: $ctlOut")
            }
        }

        if (stop) {
            repeat(12) {
                Thread.sleep(250L)
                val st = getStatus()
                if (!st.running) return st
            }
            ssh.runEphemeralShell(
                SAFE_PID_ALIVE_SH +
                    "if [ -f $REMOTE_LOCK_PID ]; then " +
                    "  P=\$(cat $REMOTE_LOCK_PID 2>/dev/null); " +
                    "  if is_nl_pid \"\$P\"; then kill -TERM \"\$P\" 2>/dev/null || true; fi; " +
                    "fi",
                timeoutMs = 4_000L,
            )
            Thread.sleep(500L)
            return getStatus()
        }

        Thread.sleep(250L)
        return getStatus()
    }

    fun resetIdle(): NetloadState {
        val out = ssh.runEphemeralShell(
            SAFE_PID_ALIVE_SH +
                "ALIVE=0; " +
                "if [ -f $REMOTE_LOCK_PID ]; then P=\$(cat $REMOTE_LOCK_PID 2>/dev/null); if is_nl_pid \"\$P\"; then ALIVE=1; fi; fi; " +
                "if [ \"\$ALIVE\" = \"0\" ]; then rm -f $REMOTE_STATE_FILE; echo RESET_OK; else echo STILL_RUNNING; fi",
            timeoutMs = 5_000L,
        )
        if ("STILL_RUNNING" in out) return getStatus()
        return NetloadState()
    }

    companion object {
        const val REMOTE_BIN = "/var/tmp/nx_netload_bin"
        const val REMOTE_STATE_FILE = "/var/tmp/nx_netload/state.json"
        const val REMOTE_LOCK_PID = "/var/tmp/nx_netload/lockdir/pid"

        private const val SAFE_PID_ALIVE_SH =
            "is_nl_pid() { " +
                "_p=\"\$1\"; " +
                "case \"\$_p\" in \"\"|*[!0-9]*) return 1;; esac; " +
                "[ \"\$_p\" -gt 1 ] || return 1; " +
                "kill -0 \"\$_p\" 2>/dev/null || return 1; " +
                "_exe=\$(readlink \"/proc/\$_p/exe\" 2>/dev/null || true); " +
                "case \"\${_exe##*/}\" in nx_netload|nx_netload_*) return 0;; esac; " +
                "_a0=\$(tr '\\0' '\\n' < \"/proc/\$_p/cmdline\" 2>/dev/null | head -n 1 || true); " +
                "case \"\${_a0##*/}\" in nx_netload|nx_netload_*) return 0;; esac; " +
                "return 1; " +
                "}; "

        fun validateCustomUrl(rawUrl: String): Pair<String, String> {
            val url = rawUrl.trim()
            require(url.isNotEmpty()) { "URL personalizada vazia" }
            require(url.length < 512) { "URL personalizada excede 511 caracteres" }
            require(url.none { it.code <= 0x20 || it.code == 0x7F }) {
                "URL personalizada contém espaços ou caracteres de controle inválidos"
            }
            val uri = URI(url)
            val scheme = uri.scheme?.lowercase(Locale.US).orEmpty()
            require(scheme == "http" || scheme == "https") {
                "URL personalizada deve começar com http:// ou https://"
            }
            require(uri.userInfo == null && '@' !in uri.rawAuthority.orEmpty()) {
                "URL personalizada não pode conter credenciais (user:pass@)"
            }
            val host = uri.host?.trim()?.lowercase(Locale.US).orEmpty()
            require(host.isNotEmpty()) { "URL personalizada sem host válido" }
            require(host != "localhost" && !host.endsWith(".localhost") && !host.endsWith(".local")) {
                "URL personalizada não pode apontar para localhost/rede local"
            }
            val isIpLiteral = Regex("""^[0-9.]+$""").matches(host) || ':' in host
            if (isIpLiteral) {
                val addr = InetAddress.getByName(host)
                require(
                    !addr.isLoopbackAddress &&
                        !addr.isSiteLocalAddress &&
                        !addr.isLinkLocalAddress &&
                        !addr.isAnyLocalAddress &&
                        !addr.isMulticastAddress,
                ) { "URL personalizada não pode apontar para IP privado, loopback ou reservado" }
            }
            if (uri.port != -1) require(uri.port in 1..65535) { "Porta inválida na URL personalizada" }
            return url to host.take(48)
        }

        private val HEX_CHARS = charArrayOf('0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f')
        private val json = Json { ignoreUnknownKeys = true; isLenient = true }

        val SERVERS: List<NetloadServer> = listOf(
            // América Latina
            NetloadServer("sao", "São Paulo", "Brazil", "BR", "138.199.4.1", "latin-america", "América Latina"),
            NetloadServer("eze", "Buenos Aires", "Argentina", "AR", "169.150.214.140", "latin-america", "América Latina"),
            NetloadServer("scl", "Santiago", "Chile", "CL", "79.127.209.1", "latin-america", "América Latina"),
            NetloadServer("bog", "Bogotá", "Colombia", "CO", "169.150.228.129", "latin-america", "América Latina"),
            NetloadServer("lim", "Lima", "Peru", "PE", "79.127.252.129", "latin-america", "América Latina"),
            NetloadServer("qro", "Querétaro", "Mexico", "MX", "121.127.43.65", "latin-america", "América Latina"),
            // América do Norte
            NetloadServer("mia", "Miami", "United States", "US", "195.181.162.195", "north-america", "América do Norte"),
            NetloadServer("ash", "Ashburn", "United States", "US", "37.19.206.20", "north-america", "América do Norte"),
            NetloadServer("atl", "Atlanta", "United States", "US", "185.152.66.67", "north-america", "América do Norte"),
            NetloadServer("bos", "Boston", "United States", "US", "109.61.86.65", "north-america", "América do Norte"),
            NetloadServer("chi", "Chicago", "United States", "US", "185.93.1.65", "north-america", "América do Norte"),
            NetloadServer("dal", "Dallas", "United States", "US", "89.187.164.1", "north-america", "América do Norte"),
            NetloadServer("den", "Denver", "United States", "US", "84.17.63.68", "north-america", "América do Norte"),
            NetloadServer("hou", "Houston", "United States", "US", "37.19.216.1", "north-america", "América do Norte"),
            NetloadServer("lax", "Los Angeles", "United States", "US", "185.152.67.2", "north-america", "América do Norte"),
            NetloadServer("mca", "McAllen", "United States", "US", "79.127.222.33", "north-america", "América do Norte"),
            NetloadServer("mtl", "Montréal", "Canada", "CA", "79.127.177.1", "north-america", "América do Norte"),
            NetloadServer("nyc", "New York", "United States", "US", "185.59.223.8", "north-america", "América do Norte"),
            NetloadServer("sjc", "San Jose", "United States", "US", "156.146.53.53", "north-america", "América do Norte"),
            NetloadServer("sea", "Seattle", "United States", "US", "84.17.41.11", "north-america", "América do Norte"),
            NetloadServer("tor", "Toronto", "Canada", "CA", "138.199.57.129", "north-america", "América do Norte"),
            NetloadServer("van", "Vancouver", "Canada", "CA", "79.127.233.65", "north-america", "América do Norte"),
            // Europa
            NetloadServer("fra", "Frankfurt", "Germany", "DE", "185.102.219.93", "europe", "Europa"),
            NetloadServer("ams", "Amsterdam", "Netherlands", "NL", "185.102.218.1", "europe", "Europa"),
            NetloadServer("lon", "London", "United Kingdom", "GB", "185.59.221.51", "europe", "Europa"),
            NetloadServer("lis", "Lisbon", "Portugal", "PT", "109.61.94.65", "europe", "Europa"),
            NetloadServer("mad", "Madrid", "Spain", "ES", "185.93.3.50", "europe", "Europa"),
            NetloadServer("par", "Paris", "France", "FR", "185.93.2.193", "europe", "Europa"),
            NetloadServer("mil", "Milan", "Italy", "IT", "84.17.59.129", "europe", "Europa"),
            NetloadServer("zur", "Zürich", "Switzerland", "CH", "89.187.165.1", "europe", "Europa"),
            NetloadServer("ath", "Athens", "Greece", "GR", "169.150.252.2", "europe", "Europa"),
            NetloadServer("ber", "Berlin", "Germany", "DE", "79.127.123.1", "europe", "Europa"),
            NetloadServer("bor", "Bordeaux", "France", "FR", "152.233.38.1", "europe", "Europa"),
            NetloadServer("bra", "Bratislava", "Slovakia", "SK", "156.146.40.65", "europe", "Europa"),
            NetloadServer("bru", "Brussels", "Belgium", "BE", "207.211.214.65", "europe", "Europa"),
            NetloadServer("buc", "Bucharest", "Romania", "RO", "185.102.217.170", "europe", "Europa"),
            NetloadServer("bud", "Budapest", "Hungary", "HU", "79.127.133.1", "europe", "Europa"),
            NetloadServer("cph", "Copenhagen", "Denmark", "DK", "121.127.45.65", "europe", "Europa"),
            NetloadServer("dub", "Dublin", "Ireland", "IE", "87.249.137.8", "europe", "Europa"),
            NetloadServer("kyi", "Kyiv", "Ukraine", "UA", "37.19.218.65", "europe", "Europa"),
            NetloadServer("man", "Manchester", "United Kingdom", "GB", "152.233.2.1", "europe", "Europa"),
            NetloadServer("mrs", "Marseille", "France", "FR", "138.199.14.66", "europe", "Europa"),
            NetloadServer("osl", "Oslo", "Norway", "NO", "95.173.205.1", "europe", "Europa"),
            NetloadServer("plm", "Palermo", "Italy", "IT", "79.127.246.1", "europe", "Europa"),
            NetloadServer("prg", "Prague", "Czechia", "CZ", "185.152.65.113", "europe", "Europa"),
            NetloadServer("sof", "Sofia", "Bulgaria", "BG", "138.199.203.1", "europe", "Europa"),
            NetloadServer("sto", "Stockholm", "Sweden", "SE", "185.76.9.135", "europe", "Europa"),
            NetloadServer("vie", "Vienna", "Austria", "AT", "185.180.12.40", "europe", "Europa"),
            NetloadServer("war", "Warsaw", "Poland", "PL", "185.246.208.67", "europe", "Europa"),
            NetloadServer("zag", "Zagreb", "Croatia", "HR", "169.150.242.129", "europe", "Europa"),
            // Ásia-Pacífico
            NetloadServer("tyo", "Tokyo", "Japan", "JP", "89.187.160.1", "asia-pacific", "Ásia-Pacífico"),
            NetloadServer("sgp", "Singapore", "Singapore", "SG", "89.187.162.1", "asia-pacific", "Ásia-Pacífico"),
            NetloadServer("syd", "Sydney", "Australia", "AU", "143.244.63.144", "asia-pacific", "Ásia-Pacífico"),
            NetloadServer("hkg", "Hong Kong", "Hong Kong", "HK", "84.17.57.129", "asia-pacific", "Ásia-Pacífico"),
            NetloadServer("seo", "Seoul", "South Korea", "KR", "89.222.116.1", "asia-pacific", "Ásia-Pacífico"),
            NetloadServer("mel", "Melbourne", "Australia", "AU", "79.127.130.1", "asia-pacific", "Ásia-Pacífico"),
            NetloadServer("kul", "Kuala Lumpur", "Malaysia", "MY", "89.222.110.1", "asia-pacific", "Ásia-Pacífico"),
            NetloadServer("akl", "Auckland", "New Zealand", "NZ", "79.127.173.1", "asia-pacific", "Ásia-Pacífico"),
            // Oriente Médio e África
            NetloadServer("jnb", "Johannesburg", "South Africa", "ZA", "169.150.238.161", "middle-east-and-africa", "Oriente Médio e África"),
            NetloadServer("ist", "Istanbul", "Turkey", "TR", "156.146.52.1", "middle-east-and-africa", "Oriente Médio e África"),
            NetloadServer("fjr", "Fujairah", "United Arab Emirates", "AE", "89.222.117.129", "middle-east-and-africa", "Oriente Médio e África"),
            NetloadServer("los", "Lagos", "Nigeria", "NG", "185.111.108.65", "middle-east-and-africa", "Oriente Médio e África"),
            NetloadServer("tlv", "Tel Aviv", "Israel", "IL", "169.150.202.193", "middle-east-and-africa", "Oriente Médio e África"),
        )

        fun findServer(code: String?): NetloadServer {
            val q = (code ?: "sao").trim().lowercase(Locale.US)
            return SERVERS.firstOrNull { it.code == q } ?: SERVERS.first()
        }

        fun shellQuote(s: String): String = "'${s.replace("'", "'\"'\"'")}'"

        fun buildControlSpec(
            pause: Boolean? = null,
            rateMbps: Double? = null,
            threads: Int? = null,
            extendSec: Long? = null,
            stop: Boolean = false,
        ): String {
            val parts = mutableListOf<String>()
            if (stop) parts.add("stop=1")
            if (pause != null) parts.add("pause=${if (pause) 1 else 0}")
            if (rateMbps != null) {
                val r = rateMbps.coerceIn(0.0, 10000.0)
                parts.add("rate_mbps=${String.format(Locale.US, "%.2f", r)}")
            }
            if (threads != null) {
                parts.add("threads=${threads.coerceIn(1, 32)}")
            }
            if (extendSec != null && extendSec > 0L) {
                parts.add("extend_sec=${extendSec.coerceAtMost(86400L)}")
            }
            return parts.joinToString(";")
        }

        fun parseRouterStatus(raw: String): NetloadState {
            if (raw.isBlank()) return NetloadState()
            var alive = false
            var jsonLine = ""
            raw.lineSequence().forEach { line ->
                val s = line.trim()
                when {
                    s == "ALIVE=1" -> alive = true
                    s == "ALIVE=0" -> alive = false
                    s.startsWith("{") && s.endsWith("}") -> jsonLine = s
                }
            }
            if (jsonLine.isEmpty()) return NetloadState()

            return runCatching {
                val obj = json.parseToJsonElement(jsonLine).jsonObject
                val rawStatus = (obj["status"]?.jsonPrimitive?.contentOrNull ?: "idle").lowercase(Locale.US)
                val deadActive = (rawStatus == "running" || rawStatus == "paused") && !alive
                val finalStatus = if (deadActive) "stopped" else rawStatus
                val running = alive && (rawStatus == "running" || rawStatus == "paused")
                val paused = alive && rawStatus == "paused"
                val hist = obj["history"]?.jsonArray
                    ?.mapNotNull { el -> (el as? JsonPrimitive)?.doubleOrNull?.takeIf { it.isFinite() } }
                    ?.takeLast(60)
                    ?: emptyList()

                NetloadState(
                    running = running,
                    paused = paused,
                    status = finalStatus,
                    runId = obj["run_id"]?.jsonPrimitive?.contentOrNull.orEmpty(),
                    pid = obj["pid"]?.jsonPrimitive?.intOrNull ?: 0,
                    serverCode = obj["server_code"]?.jsonPrimitive?.contentOrNull ?: "sao",
                    serverLabel = obj["server_label"]?.jsonPrimitive?.contentOrNull ?: "São Paulo (BR)",
                    serverIp = obj["server_ip"]?.jsonPrimitive?.contentOrNull.orEmpty(),
                    url = obj["url"]?.jsonPrimitive?.contentOrNull.orEmpty(),
                    iface = obj["iface"]?.jsonPrimitive?.contentOrNull.orEmpty(),
                    threads = obj["threads"]?.jsonPrimitive?.intOrNull ?: 8,
                    activeThreads = if (deadActive) 0 else (obj["active_threads"]?.jsonPrimitive?.intOrNull ?: 0),
                    rateLimitMbps = obj["rate_limit_mbps"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
                    durationSec = obj["duration_sec"]?.jsonPrimitive?.longOrNull ?: 0L,
                    elapsedSec = obj["elapsed_sec"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
                    remainingSec = obj["remaining_sec"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
                    targetBytes = obj["target_bytes"]?.jsonPrimitive?.longOrNull ?: 0L,
                    totalBytes = obj["total_bytes"]?.jsonPrimitive?.longOrNull ?: 0L,
                    currentMbps = if (deadActive) 0.0 else (obj["current_mbps"]?.jsonPrimitive?.doubleOrNull ?: 0.0),
                    avgMbps = obj["avg_mbps"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
                    peakMbps = obj["peak_mbps"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
                    pingMs = obj["ping_ms"]?.jsonPrimitive?.doubleOrNull,
                    jitterMs = obj["jitter_ms"]?.jsonPrimitive?.doubleOrNull,
                    pingSent = obj["ping_sent"]?.jsonPrimitive?.longOrNull ?: 0L,
                    pingOk = obj["ping_ok"]?.jsonPrimitive?.longOrNull ?: 0L,
                    packetLossPct = obj["packet_loss_pct"]?.jsonPrimitive?.doubleOrNull ?: 0.0,
                    errors = obj["errors"]?.jsonPrimitive?.longOrNull ?: 0L,
                    reconnects = obj["reconnects"]?.jsonPrimitive?.longOrNull ?: 0L,
                    startedAt = obj["started_at"]?.jsonPrimitive?.longOrNull ?: 0L,
                    updatedAt = obj["updated_at"]?.jsonPrimitive?.longOrNull ?: 0L,
                    errorMsg = obj["error_msg"]?.jsonPrimitive?.contentOrNull.orEmpty(),
                    history = hist,
                )
            }.getOrDefault(NetloadState())
        }
    }
}
