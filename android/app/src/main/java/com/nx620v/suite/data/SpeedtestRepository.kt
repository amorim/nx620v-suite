package com.nx620v.suite.data

import android.content.Context
import com.nx620v.suite.core.SshBridge
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.io.IOException
import java.net.InetSocketAddress
import java.net.Socket
import java.net.SocketTimeoutException
import java.security.MessageDigest
import java.text.Normalizer
import java.util.Base64
import java.util.Locale
import java.util.Random
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.roundToInt
import kotlin.math.sqrt

/**
 * Integrated Speedtest for TP-Link NX620v:
 * 1. WAN Speedtest via official Ookla Speedtest CLI 1.2.0 aarch64 on router (`/data/nx620v/speedtest`)
 * 2. LAN Speedtest (Phone Wi-Fi <-> NX620v) via bundled `assets/nx_speedd` ARM64 daemon in RAM (`/var/tmp/nx_speedd`)
 * 3. Automatic CPU `performance` (2.0 GHz) + Fan `TURBO` boost during tests, safely restored afterwards.
 */
class SpeedtestRepository(
    private val context: Context,
    private val ssh: SshBridge,
) {
    private val json = Json { ignoreUnknownKeys = true; isLenient = true }
    private val httpClient = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .build()

    private val cancelFlag = AtomicBoolean(false)
    private val activeSockets = ConcurrentHashMap.newKeySet<Socket>()
    private val catalogLock = Any()
    private var cachedCatalog: List<OoklaServer> = emptyList()
    private var catalogLoaded: Boolean = false

    private val serversCsvFile: File
        get() = File(context.applicationContext.filesDir, "speedtest-servers.csv")

    fun loadCachedServersCatalog(): List<OoklaServer> {
        synchronized(catalogLock) {
            if (!catalogLoaded && serversCsvFile.isFile) {
                runCatching {
                    cachedCatalog = parseServersCsv(serversCsvFile.readText(Charsets.UTF_8))
                    catalogLoaded = true
                }
            }
            return cachedCatalog
        }
    }

    private val catalogSyncLock = Any()

    fun syncServersCatalog(force: Boolean = false): List<OoklaServer> = synchronized(catalogSyncLock) {
        val file = serversCsvFile
        val needDownload = force || !file.isFile || (System.currentTimeMillis() - file.lastModified()) > CATALOG_TTL_MS
        if (needDownload) {
            val req = Request.Builder()
                .url(SERVERS_CSV_URL)
                .header("User-Agent", "nx620v-suite/${com.nx620v.suite.BuildConfig.VERSION_NAME}")
                .get()
                .build()
            val bodyText = httpClient.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) error("Server catalog HTTP ${resp.code}")
                resp.body.string()
            }
            val parsed = parseServersCsv(bodyText)
            if (parsed.isEmpty()) error("Downloaded server catalog was empty")
            val tmp = File(file.parentFile, "${file.name}.tmp.${System.currentTimeMillis()}")
            tmp.writeText(bodyText, Charsets.UTF_8)
            if (!tmp.renameTo(file)) {
                tmp.copyTo(file, overwrite = true)
                tmp.delete()
            }
            synchronized(catalogLock) {
                cachedCatalog = parsed
                catalogLoaded = true
            }
            return@synchronized parsed
        }
        return@synchronized loadCachedServersCatalog()
    }

    fun cancel() {
        cancelFlag.set(true)
        activeSockets.forEach { s -> runCatching { s.close() } }
        activeSockets.clear()
        // Use an ephemeral SSH channel so cancelling a streaming WAN speedtest never deadlocks on ssh.lock
        runCatching { ssh.runEphemeralShell("killall speedtest nx_speedd 2>/dev/null || true", timeoutMs = 5_000L) }
    }

    private fun samplePassiveThermalCpu(): Pair<Double?, Double?> {
        val raw = runCatching {
            ssh.runEphemeralShell(
                "for _z in /sys/class/thermal/thermal_zone*; do [ -r \"\$_z/temp\" ] && cat \"\$_z/temp\"; done",
                timeoutMs = 4_000L,
            )
        }.getOrDefault("")
        val peak = raw.lineSequence()
            .mapNotNull { it.trim().toIntOrNull() }
            .map { (it / 100.0).roundToInt() / 10.0 }
            .filter { it > -40.0 && it < 150.0 }
            .maxOrNull()
        return peak to null
    }

    fun getOoklaStatus(): OoklaStatus {
        val raw = ssh.runShell(
            "[ -x $REMOTE_OOKLA_BIN ] && echo BIN=1 || echo BIN=0; " +
                "[ -f $REMOTE_OOKLA_CA ] && echo CA=1 || echo CA=0; " +
                "if [ -x $REMOTE_OOKLA_BIN ]; then $REMOTE_OOKLA_BIN --version 2>/dev/null | head -n 1; fi",
            timeoutMs = 10_000L,
            retry = true,
        )
        val hasBin = "BIN=1" in raw
        val hasCa = "CA=1" in raw
        val ver = raw.lineSequence().firstOrNull { "Speedtest" in it || "1." in it }?.trim().orEmpty()
        return OoklaStatus(installed = hasBin && hasCa, hasCaBundle = hasCa, version = ver)
    }

    /**
     * Downloads official Ookla Speedtest CLI 1.2.0 aarch64 tarball (SHA-256 verified) + CA bundle
     * on the phone and installs it once into `/data/nx620v/` on the router.
     */
    fun installOoklaOnRouter(onProgress: (String) -> Unit): OoklaStatus {
        onProgress("Downloading Ookla CLI $OOKLA_VERSION aarch64...")
        val tgzBytes = httpClient.newCall(Request.Builder().url(OOKLA_TGZ_URL).get().build()).execute().use { resp ->
            if (!resp.isSuccessful) error("Ookla download HTTP ${resp.code}")
            resp.body.bytes()
        }
        val sha = sha256Hex(tgzBytes)
        if (!sha.equals(OOKLA_TGZ_SHA256, ignoreCase = true)) {
            error("Ookla tarball SHA-256 mismatch")
        }

        onProgress("Downloading CA certificate bundle...")
        val caBytes = httpClient.newCall(Request.Builder().url(CACERT_URL).get().build()).execute().use { resp ->
            if (!resp.isSuccessful) error("CA bundle download HTTP ${resp.code}")
            resp.body.bytes()
        }

        ssh.runShell("mkdir -p $REMOTE_OOKLA_DIR", timeoutMs = 8_000L)
        onProgress("Uploading Ookla CLI to router (${tgzBytes.size / 1024} KB)...")
        uploadBytesToRouter(tgzBytes, "$REMOTE_OOKLA_DIR/ookla.tgz")
        onProgress("Uploading CA bundle (${caBytes.size / 1024} KB)...")
        uploadBytesToRouter(caBytes, REMOTE_OOKLA_CA)

        onProgress("Extracting & verifying MD5...")
        val out = ssh.runShell(
            "export PATH=/sbin:/usr/sbin:/bin:/usr/bin; " +
                "cd $REMOTE_OOKLA_DIR && tar -xzf ookla.tgz speedtest && rm -f ookla.tgz && " +
                "chmod +x $REMOTE_OOKLA_BIN && md5sum $REMOTE_OOKLA_BIN",
            timeoutMs = 30_000L,
        )
        if (OOKLA_BIN_MD5 !in out.lowercase()) {
            error("Extracted Ookla binary MD5 mismatch")
        }
        return getOoklaStatus()
    }

    fun listOoklaServers(wanIface: String): List<OoklaServer> {
        val ifArg = if (wanIface.isNotBlank() && Regex("^[a-zA-Z0-9._-]+$").matches(wanIface)) {
            " --interface=$wanIface"
        } else ""
        val raw = ssh.runShell(
            "export HOME=$REMOTE_OOKLA_DIR; " +
                "$REMOTE_OOKLA_BIN --accept-license --accept-gdpr --ca-certificate=$REMOTE_OOKLA_CA$ifArg --servers --format=json 2>&1",
            timeoutMs = 25_000L,
            retry = true,
        )
        val out = mutableListOf<OoklaServer>()
        for (ln in raw.lineSequence()) {
            val s = ln.trim()
            if (s.startsWith("{") && "\"serverList\"" in s) {
                runCatching {
                    val obj = json.parseToJsonElement(s).jsonObject
                    for (srvElem in obj["servers"]?.jsonArray.orEmpty()) {
                        val srv = srvElem.jsonObject
                        val id = srv["id"]?.jsonPrimitive?.intOrNull ?: continue
                        val country = srv["country"]?.jsonPrimitive?.content.orEmpty()
                        out.add(
                            OoklaServer(
                                id = id,
                                name = srv["name"]?.jsonPrimitive?.content.orEmpty(),
                                location = srv["location"]?.jsonPrimitive?.content.orEmpty(),
                                country = country,
                                host = srv["host"]?.jsonPrimitive?.content.orEmpty(),
                                countryCode = if (country.equals("Brazil", ignoreCase = true)) "BR" else "",
                                isNearby = true,
                            )
                        )
                    }
                }
            }
        }
        return out
    }

    fun runWanSpeedtest(
        wanIface: String,
        serverId: Int?,
        rfSummary: String = "",
        initialPeakTempC: Double? = null,
        onUpdate: (SpeedtestLiveState) -> Unit,
    ): SpeedtestLiveState {
        cancelFlag.set(false)
        val stateRef = AtomicReference(
            SpeedtestLiveState(
                running = true,
                mode = "wan",
                phase = "init",
                detail = "Boosting CPU & Fan, starting Ookla CLI...",
                rfSummary = rfSummary,
                peakTempC = initialPeakTempC,
            )
        )
        fun emit(transform: (SpeedtestLiveState) -> SpeedtestLiveState) {
            val next = stateRef.updateAndGet(transform)
            onUpdate(next)
        }
        onUpdate(stateRef.get())

        return withPerformanceBoost {
            val cmdParts = mutableListOf(
                REMOTE_OOKLA_BIN,
                "--accept-license",
                "--accept-gdpr",
                "--ca-certificate=$REMOTE_OOKLA_CA",
                "--format=jsonl",
                "--progress=yes",
                "--progress-update-interval=250",
            )
            if (wanIface.isNotBlank() && Regex("^[a-zA-Z0-9._-]+$").matches(wanIface)) {
                cmdParts.add("--interface=$wanIface")
            }
            if (serverId != null && serverId > 0) {
                cmdParts.add("--server-id=$serverId")
            }
            val cmd = "export PATH=/sbin:/usr/sbin:/bin:/usr/bin; export HOME=$REMOTE_OOKLA_DIR; ${cmdParts.joinToString(" ")} 2>&1"
            val dlCurve = mutableListOf<Double>()
            val ulCurve = mutableListOf<Double>()

            val samplerRunning = AtomicBoolean(true)
            val samplerThread = Thread({
                while (samplerRunning.get() && !cancelFlag.get()) {
                    try {
                        Thread.sleep(1500)
                        if (!samplerRunning.get() || cancelFlag.get()) break
                        val (peakT, _) = samplePassiveThermalCpu()
                        if (peakT != null && !cancelFlag.get()) {
                            emit { it.copy(peakTempC = peakT) }
                        }
                    } catch (_: InterruptedException) {
                        break
                    } catch (_: Exception) {
                    }
                }
            }, "nx620v-st-sampler").apply { isDaemon = true; start() }

            try {
                ssh.runShellStreaming(cmd, timeoutMs = 120_000L) { line ->
                    val s = line.trim()
                    if (!s.startsWith("{")) return@runShellStreaming
                    runCatching {
                        val obj = json.parseToJsonElement(s).jsonObject
                        when (obj["type"]?.jsonPrimitive?.content) {
                            "testStart" -> {
                                val srv = obj["server"]?.jsonObject
                                val srvLabel = listOfNotNull(
                                    srv?.get("name")?.jsonPrimitive?.content,
                                    srv?.get("location")?.jsonPrimitive?.content,
                                ).filter { it.isNotBlank() }.joinToString(" · ")
                                emit { it.copy(phase = "ping", serverLabel = srvLabel, detail = "Testing latency...") }
                            }
                            "ping" -> {
                                val p = obj["ping"]?.jsonObject
                                val lat = p?.get("latency")?.jsonPrimitive?.doubleOrNull
                                val jit = p?.get("jitter")?.jsonPrimitive?.doubleOrNull
                                val prog = p?.get("progress")?.jsonPrimitive?.doubleOrNull?.toFloat() ?: 0f
                                emit {
                                    it.copy(
                                        phase = "ping",
                                        pingMs = lat?.let { v -> (v * 100).roundToInt() / 100.0 },
                                        jitterMs = jit?.let { v -> (v * 100).roundToInt() / 100.0 },
                                        progress = prog * 0.15f,
                                        detail = "Ping ${lat?.let { v -> String.format(Locale.US, "%.1f ms", v) } ?: "..."}",
                                    )
                                }
                            }
                            "download" -> {
                                val d = obj["download"]?.jsonObject
                                val bw = d?.get("bandwidth")?.jsonPrimitive?.doubleOrNull ?: 0.0
                                val mbps = ((bw * 8.0 / 1_000_000.0) * 100.0).roundToInt() / 100.0
                                val prog = d?.get("progress")?.jsonPrimitive?.doubleOrNull?.toFloat() ?: 0f
                                synchronized(dlCurve) { dlCurve.add(mbps) }
                                val snapCurve = synchronized(dlCurve) { dlCurve.toList() }
                                emit {
                                    it.copy(
                                        phase = "download",
                                        liveMbps = mbps,
                                        downloadMbps = mbps,
                                        progress = 0.15f + prog * 0.42f,
                                        dlCurve = snapCurve,
                                        detail = String.format(Locale.US, "Download %.1f Mbps", mbps),
                                    )
                                }
                            }
                            "upload" -> {
                                val u = obj["upload"]?.jsonObject
                                val bw = u?.get("bandwidth")?.jsonPrimitive?.doubleOrNull ?: 0.0
                                val mbps = ((bw * 8.0 / 1_000_000.0) * 100.0).roundToInt() / 100.0
                                val prog = u?.get("progress")?.jsonPrimitive?.doubleOrNull?.toFloat() ?: 0f
                                synchronized(ulCurve) { ulCurve.add(mbps) }
                                val snapCurve = synchronized(ulCurve) { ulCurve.toList() }
                                emit {
                                    it.copy(
                                        phase = "upload",
                                        liveMbps = mbps,
                                        uploadMbps = mbps,
                                        progress = 0.57f + prog * 0.43f,
                                        ulCurve = snapCurve,
                                        detail = String.format(Locale.US, "Upload %.1f Mbps", mbps),
                                    )
                                }
                            }
                            "result" -> {
                                val p = obj["ping"]?.jsonObject
                                val d = obj["download"]?.jsonObject
                                val u = obj["upload"]?.jsonObject
                                val res = obj["result"]?.jsonObject
                                val dlMbps = d?.get("bandwidth")?.jsonPrimitive?.doubleOrNull?.let { ((it * 8.0 / 1_000_000.0) * 100.0).roundToInt() / 100.0 }
                                val ulMbps = u?.get("bandwidth")?.jsonPrimitive?.doubleOrNull?.let { ((it * 8.0 / 1_000_000.0) * 100.0).roundToInt() / 100.0 }
                                emit {
                                    it.copy(
                                        running = false,
                                        phase = if (cancelFlag.get()) "cancelled" else "done",
                                        progress = 1f,
                                        liveMbps = null,
                                        pingMs = p?.get("latency")?.jsonPrimitive?.doubleOrNull?.let { v -> (v * 100).roundToInt() / 100.0 } ?: it.pingMs,
                                        jitterMs = p?.get("jitter")?.jsonPrimitive?.doubleOrNull?.let { v -> (v * 100).roundToInt() / 100.0 } ?: it.jitterMs,
                                        downloadMbps = dlMbps ?: it.downloadMbps,
                                        uploadMbps = ulMbps ?: it.uploadMbps,
                                        packetLossPct = obj["packetLoss"]?.jsonPrimitive?.doubleOrNull,
                                        resultUrl = res?.get("url")?.jsonPrimitive?.content.orEmpty(),
                                        detail = if (cancelFlag.get()) "Cancelled" else "WAN test complete",
                                    )
                                }
                            }
                            "error" -> {
                                val msg = obj["message"]?.jsonPrimitive?.content ?: "Ookla CLI error"
                                emit { it.copy(running = false, phase = "error", detail = msg) }
                            }
                        }
                    }
                }
            } finally {
                samplerRunning.set(false)
                samplerThread.interrupt()
            }
            if (stateRef.get().running) {
                emit { it.copy(running = false, phase = if (cancelFlag.get()) "cancelled" else "done", progress = 1f) }
            }
            stateRef.get()
        }
    }

    /**
     * Runs a native Phone Wi-Fi <-> NX620v LAN speedtest via bundled ARM64 `nx_speedd` in RAM.
     */
    fun runLanSpeedtest(
        routerHost: String,
        durationSec: Int = 5,
        streams: Int = 4,
        onUpdate: (SpeedtestLiveState) -> Unit,
    ): SpeedtestLiveState {
        cancelFlag.set(false)
        var state = SpeedtestLiveState(
            running = true,
            mode = "lan",
            phase = "init",
            detail = "Preparing nx_speedd in router RAM...",
            serverLabel = "$routerHost:$DEFAULT_SPEEDD_PORT (LAN)",
        )
        onUpdate(state)

        return withPerformanceBoost {
            try {
                ensureSpeeddDeployed()
                val quotedHost = SshBridge.shellQuote(routerHost)
                ssh.runShell(
                    "killall nx_speedd 2>/dev/null || true; sleep 1; " +
                        "($REMOTE_SPEEDD_PATH $DEFAULT_SPEEDD_PORT $quotedHost 90 </dev/null >/var/tmp/nx_speedd.log 2>&1 &); sleep 1",
                    timeoutMs = 10_000L,
                )

                // 1. LAN Ping RTT
                state = state.copy(phase = "ping", detail = "Measuring LAN RTT...", progress = 0.08f)
                onUpdate(state)
                val (medianPing, jitter) = measureLanPing(routerHost, DEFAULT_SPEEDD_PORT)
                state = state.copy(pingMs = medianPing, jitterMs = jitter, progress = 0.15f)
                onUpdate(state)

                // 2. LAN Download burst (router -> phone)
                if (cancelFlag.get()) {
                    state = state.copy(running = false, phase = "cancelled", liveMbps = null, detail = "Cancelled")
                    onUpdate(state)
                    return@withPerformanceBoost state
                }
                val dlCurve = mutableListOf<Double>()
                val dlMbps = runTcpBurst(routerHost, DEFAULT_SPEEDD_PORT, isDownload = true, secs = durationSec, streams = streams) { curMbps, frac ->
                    dlCurve.add(curMbps)
                    state = state.copy(
                        phase = "download",
                        liveMbps = curMbps,
                        downloadMbps = curMbps,
                        progress = 0.15f + frac * 0.42f,
                        dlCurve = dlCurve.toList(),
                        detail = String.format(Locale.US, "LAN DL %.1f Mbps", curMbps),
                    )
                    onUpdate(state)
                }

                // 3. LAN Upload burst (phone -> router)
                if (cancelFlag.get()) {
                    state = state.copy(running = false, phase = "cancelled", liveMbps = null, downloadMbps = dlMbps, detail = "Cancelled")
                    onUpdate(state)
                    return@withPerformanceBoost state
                }
                val ulCurve = mutableListOf<Double>()
                val ulMbps = runTcpBurst(routerHost, DEFAULT_SPEEDD_PORT, isDownload = false, secs = durationSec, streams = streams) { curMbps, frac ->
                    ulCurve.add(curMbps)
                    state = state.copy(
                        phase = "upload",
                        liveMbps = curMbps,
                        uploadMbps = curMbps,
                        progress = 0.57f + frac * 0.43f,
                        ulCurve = ulCurve.toList(),
                        detail = String.format(Locale.US, "LAN UL %.1f Mbps", curMbps),
                    )
                    onUpdate(state)
                }

                val cancelled = cancelFlag.get()
                state = state.copy(
                    running = false,
                    phase = if (cancelled) "cancelled" else "done",
                    progress = 1f,
                    liveMbps = null,
                    downloadMbps = dlMbps,
                    uploadMbps = ulMbps,
                    detail = if (cancelled) "Cancelled" else "LAN test complete (${streams} streams × ${durationSec}s)",
                )
                onUpdate(state)
                state
            } finally {
                runCatching { ssh.runShell("killall nx_speedd 2>/dev/null || true", timeoutMs = 5_000L) }
            }
        }
    }

    private fun ensureSpeeddDeployed() {
        val bytes = context.assets.open("nx_speedd").use { it.readBytes() }
        val localMd5 = md5Hex(bytes)
        val curMd5 = ssh.runShell("md5sum $REMOTE_SPEEDD_PATH 2>/dev/null | awk '{print \$1}'", timeoutMs = 6_000L).trim()
        if (!curMd5.equals(localMd5, ignoreCase = true)) {
            ssh.runShell("killall nx_speedd 2>/dev/null || true; rm -f $REMOTE_SPEEDD_PATH", timeoutMs = 6_000L)
            uploadBytesToRouter(bytes, REMOTE_SPEEDD_PATH)
        }
        ssh.runShell("chmod +x $REMOTE_SPEEDD_PATH", timeoutMs = 6_000L)
    }

    private fun uploadBytesToRouter(bytes: ByteArray, remotePath: String) {
        val quotedPath = SshBridge.shellQuote(remotePath)
        val localMd5 = md5Hex(bytes)
        val b64 = Base64.getEncoder().encodeToString(bytes)
        ssh.runShell("rm -f $quotedPath", timeoutMs = 6_000L)
        val chunkChars = 24_000 // divisible by 4 for valid base64 blocks
        var offset = 0
        while (offset < b64.length) {
            val end = minOf(offset + chunkChars, b64.length)
            val slice = b64.substring(offset, end).chunked(76).joinToString("\n")
            val marker = "EOF_NX_B64_${offset}"
            ssh.runShell(
                "/usr/sbin/openssl base64 -d >> $quotedPath << '$marker'\n$slice\n$marker",
                timeoutMs = 20_000L,
            )
            offset = end
        }
        val remoteMd5 = ssh.runShell("md5sum $quotedPath 2>/dev/null | awk '{print \$1}'", timeoutMs = 8_000L).trim()
        if (!remoteMd5.equals(localMd5, ignoreCase = true)) {
            error("Upload MD5 mismatch for $remotePath (got=$remoteMd5 expected=$localMd5)")
        }
    }

    private fun measureLanPing(host: String, port: Int, count: Int = 5): Pair<Double, Double> {
        val samples = mutableListOf<Double>()
        repeat(count) {
            if (cancelFlag.get()) return@repeat
            val t0 = System.nanoTime()
            Socket().use { s ->
                activeSockets.add(s)
                try {
                    s.tcpNoDelay = true
                    s.connect(InetSocketAddress(host, port), 4_000)
                    s.soTimeout = 4_000
                    s.getOutputStream().write("GET /ping HTTP/1.1\r\nHost: lan\r\nConnection: close\r\n\r\n".toByteArray())
                    val buf = ByteArray(256)
                    val n = s.getInputStream().read(buf)
                    if (n > 0 && String(buf, 0, n).contains("pong")) {
                        samples.add(((System.nanoTime() - t0) / 1_000_000.0 * 100.0).roundToInt() / 100.0)
                    }
                } finally {
                    activeSockets.remove(s)
                }
            }
        }
        if (samples.isEmpty()) {
            if (cancelFlag.get()) return 0.0 to 0.0
            error("nx_speedd did not respond on $host:$port")
        }
        samples.sort()
        val median = samples[samples.size / 2]
        val mean = samples.average()
        val jitter = if (samples.size >= 2) {
            ((sqrt(samples.map { (it - mean) * (it - mean) }.average())) * 100.0).roundToInt() / 100.0
        } else 0.0
        return median to jitter
    }

    private fun runTcpBurst(
        host: String,
        port: Int,
        isDownload: Boolean,
        secs: Int,
        streams: Int,
        onTick: (Double, Float) -> Unit,
    ): Double {
        val safeStreams = streams.coerceAtLeast(1)
        val totalBytes = AtomicLong(0L)
        val connectedStreams = java.util.concurrent.atomic.AtomicInteger(0)
        val startNs = System.nanoTime()
        val durationMs = secs.coerceAtLeast(1) * 1000L
        val deadlineMs = System.currentTimeMillis() + durationMs
        val ulChunk = ByteArray(131072).also { Random().nextBytes(it) }
        val pool = Executors.newFixedThreadPool(safeStreams)
        val endNs: Long
        try {
            val futures = (0 until safeStreams).map {
                pool.submit {
                    runCatching {
                        Socket().use { s ->
                            activeSockets.add(s)
                            try {
                                s.tcpNoDelay = true
                                s.connect(InetSocketAddress(host, port), 5_000)
                                connectedStreams.incrementAndGet()
                                s.soTimeout = 200
                                val out = s.getOutputStream()
                                val inp = s.getInputStream()
                                if (isDownload) {
                                    val reqSecs = (secs + 1).coerceIn(2, 20)
                                    out.write("DL $reqSecs\n".toByteArray(Charsets.US_ASCII))
                                    out.flush()
                                    val buf = ByteArray(131072)
                                    while (!cancelFlag.get() && System.currentTimeMillis() < deadlineMs) {
                                        val n = try {
                                            inp.read(buf)
                                        } catch (_: SocketTimeoutException) {
                                            0
                                        } catch (_: IOException) {
                                            -1
                                        }
                                        if (n == -1) break
                                        if (n > 0) totalBytes.addAndGet(n.toLong())
                                    }
                                } else {
                                    out.write("UL\n".toByteArray(Charsets.US_ASCII))
                                    out.flush()
                                    while (!cancelFlag.get() && System.currentTimeMillis() < deadlineMs) {
                                        val ok = runCatching {
                                            out.write(ulChunk)
                                            totalBytes.addAndGet(ulChunk.size.toLong())
                                        }.isSuccess
                                        if (!ok) break
                                    }
                                    runCatching { s.shutdownOutput() }
                                }
                            } finally {
                                activeSockets.remove(s)
                            }
                        }
                    }
                }
            }

            var prevBytes = 0L
            var prevTimeNs = startNs
            while (!cancelFlag.get() && System.currentTimeMillis() < deadlineMs) {
                Thread.sleep(250)
                val nowNs = System.nanoTime()
                val curBytes = totalBytes.get()
                val dtSec = ((nowNs - prevTimeNs) / 1_000_000_000.0).coerceAtLeast(0.05)
                val instMbps = (((curBytes - prevBytes) * 8.0) / (dtSec * 1_000_000.0) * 100.0).roundToInt() / 100.0
                val frac = (((nowNs - startNs) / 1_000_000.0) / durationMs).toFloat().coerceIn(0f, 1f)
                onTick(instMbps, frac)
                prevBytes = curBytes
                prevTimeNs = nowNs
            }
            endNs = System.nanoTime()
            futures.forEach { runCatching { it.get(1500, TimeUnit.MILLISECONDS) } }
        } finally {
            pool.shutdownNow()
        }

        if (connectedStreams.get() == 0 && !cancelFlag.get()) {
            error("Failed to connect to nx_speedd on $host:$port")
        }
        val elapsedSec = ((endNs - startNs) / 1_000_000_000.0).coerceAtLeast(0.2)
        return (((totalBytes.get() * 8.0) / (elapsedSec * 1_000_000.0)) * 100.0).roundToInt() / 100.0
    }

    private fun <T> withPerformanceBoost(block: () -> T): T {
        val prevGov = runCatching {
            ssh.runShell("cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null || echo schedutil", timeoutMs = 6_000L).trim()
        }.getOrDefault("schedutil").ifBlank { "schedutil" }

        val prevFanRaw = runCatching {
            ssh.runShell(
                "p=\$(pidof thermal_engine 2>/dev/null | awk '{print \$1}'); te=0; " +
                    "[ -n \"\$p\" ] && st=\$(awk '{print \$3}' /proc/\$p/stat 2>/dev/null) && [ \"\$st\" != \"T\" ] && te=1; " +
                    "echo TE=\$te; grep '^FAN' /proc/tp_led 2>/dev/null || true",
                timeoutMs = 6_000L,
            )
        }.getOrDefault("")
        val prevTeRunning = "TE=1" in prevFanRaw
        val prevGear = ModemRepository.parseFanGearFromTpLed(prevFanRaw)

        runCatching {
            ssh.runShell(
                "for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo performance > \"\$g\" 2>/dev/null || true; done; " +
                    "killall -STOP thermal_engine 2>/dev/null || true; /lib/fan_speed set 3 2>/dev/null || true",
                timeoutMs = 8_000L,
            )
        }
        return try {
            block()
        } finally {
            runCatching {
                val safeGov = if (Regex("^[a-zA-Z0-9_-]{2,32}$").matches(prevGov)) prevGov else "schedutil"
                val fanRestore = if (prevTeRunning) {
                    "killall -CONT thermal_engine 2>/dev/null || true"
                } else if (prevGear != null) {
                    "/lib/fan_speed set $prevGear 2>/dev/null || true"
                } else {
                    "killall -CONT thermal_engine 2>/dev/null || true"
                }
                ssh.runShell(
                    "for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do echo $safeGov > \"\$g\" 2>/dev/null || true; done; $fanRestore",
                    timeoutMs = 8_000L,
                )
            }
        }
    }

    companion object {
        private const val REMOTE_SPEEDD_PATH = "/var/tmp/nx_speedd"
        private const val DEFAULT_SPEEDD_PORT = 5201
        private const val OOKLA_VERSION = "1.2.0"
        private const val OOKLA_TGZ_URL = "https://install.speedtest.net/app/cli/ookla-speedtest-$OOKLA_VERSION-linux-aarch64.tgz"
        private const val OOKLA_TGZ_SHA256 = "3953d231da3783e2bf8904b6dd72767c5c6e533e163d3742fd0437affa431bd3"
        private const val OOKLA_BIN_MD5 = "8ca30d165d5119f0c9fc38f4de484e81"
        private const val CACERT_URL = "https://curl.se/ca/cacert.pem"
        private const val REMOTE_OOKLA_DIR = "/data/nx620v"
        private const val REMOTE_OOKLA_BIN = "$REMOTE_OOKLA_DIR/speedtest"
        private const val REMOTE_OOKLA_CA = "$REMOTE_OOKLA_DIR/cacert.pem"
        private const val CATALOG_TTL_MS = 7L * 24L * 3600L * 1000L
        private const val SERVERS_CSV_URL =
            "https://gist.githubusercontent.com/stas-sl/eecfbf3ba2497d1171dcb28cc0fb73ee/raw/" +
                "242ea6054340e0019fab135cd5e4d5ec6120c37a/speedtest-servers.csv"

        private val DIACRITICS = Regex("\\p{InCombiningDiacriticalMarks}+")

        private fun norm(s: String): String {
            val nfd = Normalizer.normalize(s, Normalizer.Form.NFD)
            return DIACRITICS.replace(nfd, "").lowercase().trim()
        }

        internal fun parseCsvLine(line: String): List<String> {
            val cols = ArrayList<String>(10)
            val sb = StringBuilder()
            var inQuotes = false
            var i = 0
            while (i < line.length) {
                val c = line[i]
                if (inQuotes) {
                    if (c == '"') {
                        if (i + 1 < line.length && line[i + 1] == '"') {
                            sb.append('"')
                            i++
                        } else {
                            inQuotes = false
                        }
                    } else {
                        sb.append(c)
                    }
                } else {
                    when (c) {
                        '"' -> inQuotes = true
                        ',' -> {
                            cols.add(sb.toString())
                            sb.setLength(0)
                        }
                        else -> sb.append(c)
                    }
                }
                i++
            }
            cols.add(sb.toString())
            return cols
        }

        private fun splitCsvRecords(csv: String): List<String> {
            val records = mutableListOf<String>()
            val sb = StringBuilder()
            var inQuotes = false
            var i = 0
            while (i < csv.length) {
                val c = csv[i]
                if (c == '"') {
                    sb.append(c)
                    if (inQuotes && i + 1 < csv.length && csv[i + 1] == '"') {
                        sb.append('"')
                        i++
                    } else {
                        inQuotes = !inQuotes
                    }
                } else if ((c == '\n' || c == '\r') && !inQuotes) {
                    if (c == '\r' && i + 1 < csv.length && csv[i + 1] == '\n') i++
                    if (sb.isNotEmpty()) records.add(sb.toString())
                    sb.setLength(0)
                } else {
                    sb.append(c)
                }
                i++
            }
            if (sb.isNotEmpty()) records.add(sb.toString())
            return records
        }

        fun parseServersCsv(csvText: String): List<OoklaServer> {
            val cleanCsv = csvText.removePrefix("\uFEFF")
            val rows = splitCsvRecords(cleanCsv)
            if (rows.isEmpty()) return emptyList()
            val header = parseCsvLine(rows[0]).map { it.trim().lowercase() }
            val idxId = header.indexOf("id")
            val idxSponsor = header.indexOf("sponsor")
            val idxName = header.indexOf("name")
            val idxCountry = header.indexOf("country")
            val idxCc = header.indexOf("cc")
            val idxHost = header.indexOf("host")
            if (idxId < 0) return emptyList()
            val lines = rows.drop(1).iterator()

            val out = ArrayList<OoklaServer>(16_000)
            while (lines.hasNext()) {
                val rawLine = lines.next()
                if (rawLine.isBlank()) continue
                val cols = parseCsvLine(rawLine)
                val sid = cols.getOrNull(idxId)?.trim()?.toIntOrNull() ?: continue
                val sponsor = cols.getOrNull(idxSponsor)?.trim().orEmpty()
                val loc = cols.getOrNull(idxName)?.trim().orEmpty()
                val country = cols.getOrNull(idxCountry)?.trim().orEmpty()
                val cc = cols.getOrNull(idxCc)?.trim()?.uppercase().orEmpty()
                val host = cols.getOrNull(idxHost)?.trim().orEmpty()
                out.add(
                    OoklaServer(
                        id = sid,
                        name = sponsor.ifBlank { loc },
                        location = loc,
                        country = country,
                        host = host,
                        countryCode = cc,
                        isNearby = false,
                    )
                )
            }
            return out
        }

        fun searchServers(
            query: String,
            nearby: List<OoklaServer>,
            catalog: List<OoklaServer>,
            limit: Int = 60,
        ): List<OoklaServer> {
            val q = norm(query)
            val seenIds = HashSet<Int>(nearby.size + 128)
            val nearbyById = nearby.associateBy { it.id }

            if (q.isEmpty()) {
                val merged = ArrayList<OoklaServer>(limit)
                for (s in nearby) {
                    if (seenIds.add(s.id)) merged.add(s)
                    if (merged.size >= limit) return merged
                }
                for (s in catalog) {
                    if (s.countryCode == "BR" && seenIds.add(s.id)) {
                        merged.add(s)
                        if (merged.size >= limit) return merged
                    }
                }
                for (s in catalog) {
                    if (seenIds.add(s.id)) {
                        merged.add(s)
                        if (merged.size >= limit) return merged
                    }
                }
                return merged
            }

            val qInt = q.toIntOrNull()
            val tokens = q.split(Regex("\\s+")).filter { it.isNotEmpty() }
            val ranked = ArrayList<Pair<Int, OoklaServer>>()

            fun consider(srv: OoklaServer, isNearby: Boolean) {
                if (!seenIds.add(srv.id)) return
                val effective = if (isNearby) srv.copy(isNearby = true) else srv
                if (qInt != null && effective.id == qInt) {
                    ranked.add(0 to effective)
                    return
                }
                val hay = norm("${effective.id} ${effective.name} ${effective.location} ${effective.country} ${effective.countryCode} ${effective.host}")
                if (tokens.all { it in hay }) {
                    val score = when {
                        isNearby -> 1
                        effective.countryCode == "BR" -> 2
                        else -> 3
                    }
                    ranked.add(score to effective)
                }
            }

            for (s in nearby) consider(s, isNearby = true)
            for (s in catalog) consider(s, isNearby = s.id in nearbyById)

            return ranked.sortedWith(compareBy<Pair<Int, OoklaServer>> { it.first }.thenBy { it.second.name })
                .take(limit)
                .map { it.second }
        }

        private fun sha256Hex(bytes: ByteArray): String =
            MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }

        private fun md5Hex(bytes: ByteArray): String =
            MessageDigest.getInstance("MD5").digest(bytes).joinToString("") { "%02x".format(it) }
    }
}
