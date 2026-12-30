package com.nx620v.suite.core

import com.nx620v.suite.data.SpeedtestLiveState
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.Call
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.io.IOException
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.Locale
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import javax.net.ssl.SSLContext
import javax.net.ssl.X509TrustManager
import kotlin.concurrent.thread
import kotlin.math.abs

class NxRouterApiException(
    val statusCode: Int,
    message: String,
    cause: Throwable? = null,
) : RuntimeException(message, cause)

class CertPinMismatchException(
    val expectedSha256: String,
    val actualSha256: String,
) : CertificateException(
    "Certificado TLS do roteador mudou! Esperado ${expectedSha256.take(23)}..., recebido ${actualSha256.take(23)}.... Revalide em Conexão do Roteador.",
)

data class TlsInfoResult(
    val enabled: Boolean,
    val forceHttps: Boolean,
    val sha256Fingerprint: String,
    val notAfter: String,
    val sans: List<String>,
)

data class AuthCheckResult(
    val pinRequired: Boolean,
    val authorized: Boolean,
    val pinSetupPending: Boolean,
)

/**
 * Lightweight HTTPS/WebSocket/SSE thin-client for the embedded Go `nx-router` daemon (:8620).
 * Implements Trust-On-First-Use (TOFU) SHA-256 certificate pinning for the router's self-signed
 * ECDSA P-256 certificate, optional PIN header (`X-UI-Pin`), and same-origin headers.
 */
class NxRouterClient(
    private val onCertificatePinned: ((host: String, sha256: String) -> Unit)? = null,
) {
    private val json = Json { ignoreUnknownKeys = true; isLenient = true }
    private val jsonMedia = "application/json; charset=utf-8".toMediaType()
    private val binMedia = "application/octet-stream".toMediaType()

    @Volatile var host: String = "192.168.1.1"
        private set
    @Volatile var port: Int = 8620
        private set
    @Volatile var uiPin: String = ""
        private set
    @Volatile var useHttps: Boolean = true
        private set
    @Volatile var pinnedSha256: String = ""
        private set
    @Volatile var lastSeenCertSha256: String = ""
        private set

    @Volatile private var httpClient: OkHttpClient = buildClient("", "192.168.1.1")
    @Volatile private var streamClient: OkHttpClient = buildClient("", "192.168.1.1", readTimeoutSec = 0L)

    fun configure(
        host: String,
        port: Int = 8620,
        uiPin: String = "",
        useHttps: Boolean = true,
        pinnedSha256: String = "",
    ) {
        val cleanHost = TPLinkGdprClient.sanitizeHost(host).ifEmpty { "192.168.1.1" }
        val cleanPort = port.coerceIn(1, 65535)
        val cleanPin = normalizeFingerprint(pinnedSha256)
        val rebuild = this.host != cleanHost || this.pinnedSha256 != cleanPin
        this.host = cleanHost
        this.port = cleanPort
        this.uiPin = uiPin.trim()
        this.useHttps = useHttps
        this.pinnedSha256 = cleanPin
        if (rebuild) {
            this.lastSeenCertSha256 = cleanPin
            httpClient = buildClient(cleanPin, cleanHost)
            streamClient = buildClient(cleanPin, cleanHost, readTimeoutSec = 0L)
        }
    }

    val scheme: String get() = if (useHttps) "https" else "http"
    val wsScheme: String get() = if (useHttps) "wss" else "ws"
    val baseUrl: String get() = "$scheme://$host:$port"

    private fun buildClient(expectedPin: String, targetHost: String, readTimeoutSec: Long = 30L): OkHttpClient {
        val trustManager = object : X509TrustManager {
            override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) = Unit
            override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
                val leaf = chain?.firstOrNull()
                    ?: throw CertificateException("Certificado TLS ausente do servidor.")
                val fp = certSha256(leaf)
                lastSeenCertSha256 = fp
                val currentPin = pinnedSha256.ifBlank { expectedPin }
                if (currentPin.isNotBlank()) {
                    if (!currentPin.equals(fp, ignoreCase = true)) {
                        throw CertPinMismatchException(currentPin, fp)
                    }
                } else {
                    // TOFU: pin leaf cert SHA-256 on first connection to this router
                    pinnedSha256 = fp
                    onCertificatePinned?.invoke(targetHost, fp)
                }
            }

            override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
        }

        val sslCtx = SSLContext.getInstance("TLS")
        sslCtx.init(null, arrayOf(trustManager), SecureRandom())

        return OkHttpClient.Builder()
            .sslSocketFactory(sslCtx.socketFactory, trustManager)
            .hostnameVerifier { hostname, _ ->
                // Router cert is bound to LAN IP / SANs and verified via SHA-256 leaf pin above
                hostname.equals(targetHost, ignoreCase = true) || hostname == "127.0.0.1"
            }
            .connectTimeout(5, TimeUnit.SECONDS)
            .readTimeout(readTimeoutSec, TimeUnit.SECONDS)
            .writeTimeout(20, TimeUnit.SECONDS)
            .pingInterval(20, TimeUnit.SECONDS)
            .retryOnConnectionFailure(true)
            .build()
    }

    private fun baseRequest(path: String): Request.Builder {
        val normPath = if (path.startsWith("/")) path else "/$path"
        val rb = Request.Builder()
            .url("$baseUrl$normPath")
            .header("Origin", baseUrl)
            .header("Accept", "application/json")
        val pin = uiPin
        if (pin.isNotEmpty()) {
            rb.header("X-UI-Pin", pin)
        }
        return rb
    }

    fun probeHealth(timeoutMs: Long = 2500L): Boolean {
        val probeClient = httpClient.newBuilder()
            .connectTimeout(timeoutMs, TimeUnit.MILLISECONDS)
            .readTimeout(timeoutMs, TimeUnit.MILLISECONDS)
            .retryOnConnectionFailure(false)
            .build()
        return runCatching {
            probeClient.newCall(baseRequest("/healthz").get().build()).execute().use { resp ->
                resp.isSuccessful && resp.body.string().contains("nx-router ok")
            }
        }.getOrDefault(false)
    }

    fun getTlsInfo(): TlsInfoResult {
        val obj = getJson("/api/tls/info")
        val sans = (obj["sans"] as? JsonArray)
            ?.mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
            .orEmpty()
        return TlsInfoResult(
            enabled = obj["enabled"]?.jsonPrimitive?.booleanOrNull ?: false,
            forceHttps = obj["force_https"]?.jsonPrimitive?.booleanOrNull ?: false,
            sha256Fingerprint = obj["sha256_fingerprint"]?.jsonPrimitive?.contentOrNull.orEmpty(),
            notAfter = obj["not_after"]?.jsonPrimitive?.contentOrNull.orEmpty(),
            sans = sans,
        )
    }

    fun checkAuth(): AuthCheckResult {
        val obj = getJson("/api/auth/check")
        return AuthCheckResult(
            pinRequired = obj["pin_required"]?.jsonPrimitive?.booleanOrNull ?: false,
            authorized = obj["authorized"]?.jsonPrimitive?.booleanOrNull ?: true,
            pinSetupPending = obj["pin_setup_pending"]?.jsonPrimitive?.booleanOrNull ?: false,
        )
    }

    fun getJson(path: String, timeoutSec: Long? = null): JsonObject =
        executeJson(baseRequest(path).get().build(), timeoutSec)

    fun getText(path: String, timeoutSec: Long? = null): Pair<String, String> {
        val req = baseRequest(path)
            .header("Accept", "text/markdown, text/plain, */*")
            .get()
            .build()
        val client = if (timeoutSec != null) {
            httpClient.newBuilder().readTimeout(timeoutSec, TimeUnit.SECONDS).build()
        } else {
            httpClient
        }
        client.newCall(req).execute().use { resp ->
            val raw = resp.body.string()
            if (!resp.isSuccessful) {
                val detail = runCatching {
                    json.parseToJsonElement(raw).jsonObject["detail"]?.jsonPrimitive?.contentOrNull
                }.getOrNull()
                throw NxRouterApiException(
                    statusCode = resp.code,
                    message = detail?.takeIf { it.isNotBlank() } ?: "HTTP ${resp.code} em ${req.url.encodedPath}",
                )
            }
            val cd = resp.header("Content-Disposition").orEmpty()
            val fname = Regex("""filename="?([^";\r\n]+)"?""")
                .find(cd)?.groupValues?.getOrNull(1)?.trim()
                ?.takeIf { it.isNotBlank() }
                ?: "nx620v-wifi-160mhz-debug.md"
            return fname to raw
        }
    }

    fun postJson(path: String, body: JsonObject = buildJsonObject {}, timeoutSec: Long? = null): JsonObject =
        executeJson(baseRequest(path).post(body.toString().toRequestBody(jsonMedia)).build(), timeoutSec)

    fun putJson(path: String, body: JsonObject = buildJsonObject {}, timeoutSec: Long? = null): JsonObject =
        executeJson(baseRequest(path).put(body.toString().toRequestBody(jsonMedia)).build(), timeoutSec)

    fun patchJson(path: String, body: JsonObject, timeoutSec: Long? = null): JsonObject =
        executeJson(baseRequest(path).patch(body.toString().toRequestBody(jsonMedia)).build(), timeoutSec)

    fun deleteJson(path: String, timeoutSec: Long? = null): JsonObject =
        executeJson(baseRequest(path).delete().build(), timeoutSec)

    private fun executeJson(request: Request, timeoutSec: Long? = null): JsonObject {
        val client = if (timeoutSec != null) {
            httpClient.newBuilder().readTimeout(timeoutSec, TimeUnit.SECONDS).build()
        } else {
            httpClient
        }
        try {
            client.newCall(request).execute().use { resp ->
                val raw = resp.body.string()
                if (!resp.isSuccessful) {
                    val detail = runCatching {
                        json.parseToJsonElement(raw).jsonObject["detail"]?.jsonPrimitive?.contentOrNull
                    }.getOrNull()
                    throw NxRouterApiException(
                        statusCode = resp.code,
                        message = detail?.takeIf { it.isNotBlank() } ?: "HTTP ${resp.code} em ${request.url.encodedPath}",
                    )
                }
                if (raw.isBlank()) return buildJsonObject {}
                val el: JsonElement = json.parseToJsonElement(raw)
                return el as? JsonObject ?: buildJsonObject { put("data", el) }
            }
        } catch (ce: CertPinMismatchException) {
            throw ce
        } catch (ae: NxRouterApiException) {
            throw ae
        } catch (io: IOException) {
            val cause = findCause<CertPinMismatchException>(io)
            if (cause != null) throw cause
            throw NxRouterApiException(0, io.message ?: "Falha de rede ao conectar em $baseUrl", io)
        }
    }

    /**
     * Opens a persistent WebSocket to `/ws/telemetry` for real-time telemetry frames
     * AND cross-device `state_sync` events (`wifi`, `fan`, `radio`, `privacy`, `settings`, etc.).
     */
    fun openTelemetryWebSocket(
        onTelemetry: (JsonObject) -> Unit,
        onStateSync: (scope: String) -> Unit,
        onOpen: () -> Unit = {},
        onFailure: (Throwable) -> Unit = {},
    ): WebSocket {
        val pinParam = if (uiPin.isNotEmpty()) "?pin=${java.net.URLEncoder.encode(uiPin, "UTF-8")}" else ""
        val req = Request.Builder()
            .url("$wsScheme://$host:$port/ws/telemetry$pinParam")
            .header("Origin", baseUrl)
            .apply { if (uiPin.isNotEmpty()) header("X-UI-Pin", uiPin) }
            .build()
        return streamClient.newWebSocket(
            req,
            object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    onOpen()
                }

                override fun onMessage(webSocket: WebSocket, text: String) {
                    runCatching {
                        val obj = json.parseToJsonElement(text).jsonObject
                        val type = obj["type"]?.jsonPrimitive?.contentOrNull
                        if (type == "state_sync") {
                            val scope = obj["reason"]?.jsonPrimitive?.contentOrNull
                                ?: obj["scope"]?.jsonPrimitive?.contentOrNull
                                ?: ""
                            onStateSync(scope)
                        } else if (type == "telemetry") {
                            val dataObj = (obj["data"] as? JsonObject) ?: obj
                            onTelemetry(dataObj)
                        } else {
                            onTelemetry(obj)
                        }
                    }
                }

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    onFailure(findCause<CertPinMismatchException>(t) ?: t)
                }

                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                    if (code != 1000) {
                        onFailure(IOException("WebSocket encerrado ($code): $reason"))
                    }
                }
            },
        )
    }

    /**
     * Consumes `/api/speedtest/stream` Server-Sent Events synchronously on the calling IO thread.
     * Returns the OkHttp [Call] so the caller can cancel it at any time.
     */
    fun streamSpeedtestSse(
        onEvent: (JsonObject) -> Unit,
        stopCondition: (JsonObject) -> Boolean,
    ): Call {
        val pinParam = if (uiPin.isNotEmpty()) "?pin=${java.net.URLEncoder.encode(uiPin, "UTF-8")}" else ""
        val req = baseRequest("/api/speedtest/stream$pinParam")
            .header("Accept", "text/event-stream")
            .get()
            .build()
        val call = streamClient.newCall(req)
        call.execute().use { resp ->
            if (!resp.isSuccessful) {
                throw NxRouterApiException(resp.code, "SSE speedtest falhou: HTTP ${resp.code}")
            }
            val source = resp.body.source()
            while (!call.isCanceled()) {
                val line = source.readUtf8Line() ?: break
                if (!line.startsWith("data:")) continue
                val payload = line.removePrefix("data:").trim()
                if (payload.isEmpty()) continue
                val obj = runCatching { json.parseToJsonElement(payload).jsonObject }.getOrNull() ?: continue
                onEvent(obj)
                if (stopCondition(obj)) break
            }
        }
        return call
    }

    /**
     * Native multi-stream HTTP LAN speedtest directly against `nx-router`'s
     * `/api/speedtest/lan/ping`, `/dl`, `/ul`, and `/record` endpoints.
     */
    fun runHttpLanSpeedtest(
        durationSec: Int = 5,
        streams: Int = 4,
        cancelled: AtomicBoolean,
        onProgress: (SpeedtestLiveState) -> Unit,
    ): SpeedtestLiveState {
        val dur = durationSec.coerceIn(2, 15)
        val nStreams = streams.coerceIn(1, 8)
        var state = SpeedtestLiveState(
            running = true,
            mode = "lan",
            phase = "ping",
            progress = 0.05f,
            serverLabel = "NX620v LAN ($host)",
            detail = "Medindo latência LAN...",
        )
        onProgress(state)

        // 1. Ping & jitter (1 warmup + 8 samples)
        val rtts = mutableListOf<Double>()
        for (i in 0 until 9) {
            if (cancelled.get()) return state.copy(running = false, phase = "cancelled", detail = "Cancelado")
            val t0 = System.nanoTime()
            getJson("/api/speedtest/lan/ping?n=$i")
            val ms = (System.nanoTime() - t0) / 1_000_000.0
            if (i > 0) rtts.add(ms)
        }
        val pingMs = if (rtts.isNotEmpty()) rtts.average() else 0.0
        val jitterMs = if (rtts.size > 1) {
            (1 until rtts.size).sumOf { abs(rtts[it] - rtts[it - 1]) } / (rtts.size - 1)
        } else 0.0

        state = state.copy(
            phase = "download",
            pingMs = round2(pingMs),
            jitterMs = round2(jitterMs),
            progress = 0.12f,
            detail = "Download LAN ($nStreams× HTTP · ${dur}s)...",
        )
        onProgress(state)

        // 2. Multi-stream Download
        val dlBytes = AtomicLong(0L)
        val dlCurve = mutableListOf<Double>()
        val dlStop = AtomicBoolean(false)
        val dlStartNs = System.nanoTime()
        val dlEndNs = dlStartNs + dur * 1_000_000_000L
        val dlWorkers = (0 until nStreams).map { idx ->
            thread(start = true, isDaemon = true, name = "nx-lan-dl-$idx") {
                val buf = ByteArray(65536)
                var seq = 0
                while (!dlStop.get() && !cancelled.get() && System.nanoTime() < dlEndNs) {
                    val call = streamClient.newCall(baseRequest("/api/speedtest/lan/dl?mb=8&w=$idx&s=${seq++}").get().build())
                    runCatching {
                        call.execute().use { resp ->
                            if (!resp.isSuccessful) return@use
                            val stream = resp.body.byteStream()
                            while (!dlStop.get() && !cancelled.get() && System.nanoTime() < dlEndNs) {
                                val n = stream.read(buf)
                                if (n <= 0) break
                                dlBytes.addAndGet(n.toLong())
                            }
                        }
                    }
                }
            }
        }
        while (!cancelled.get() && System.nanoTime() < dlEndNs) {
            Thread.sleep(250)
            val elapsedSec = ((System.nanoTime() - dlStartNs) / 1e9).coerceAtLeast(0.05)
            val mbps = round2(dlBytes.get() * 8.0 / elapsedSec / 1e6)
            dlCurve.add(mbps)
            val frac = (elapsedSec / dur).toFloat().coerceIn(0f, 1f)
            state = state.copy(
                liveMbps = mbps,
                downloadMbps = mbps,
                progress = 0.12f + frac * 0.42f,
                dlCurve = dlCurve.toList(),
            )
            onProgress(state)
        }
        dlStop.set(true)
        dlWorkers.forEach { runCatching { it.join(1500) } }
        if (cancelled.get()) return state.copy(running = false, phase = "cancelled", detail = "Cancelado")
        val dlMbps = round2(dlBytes.get() * 8.0 / ((System.nanoTime() - dlStartNs) / 1e9).coerceAtLeast(0.1) / 1e6)

        // 3. Multi-stream Upload (2 MiB chunks)
        state = state.copy(
            phase = "upload",
            downloadMbps = dlMbps,
            progress = 0.56f,
            detail = "Upload LAN ($nStreams× HTTP · ${dur}s)...",
        )
        onProgress(state)

        val chunk = ByteArray(2 * 1024 * 1024) { i -> ((i * 31) and 0xFF).toByte() }
        val ulBytes = AtomicLong(0L)
        val ulCurve = mutableListOf<Double>()
        val ulStop = AtomicBoolean(false)
        val ulStartNs = System.nanoTime()
        val ulEndNs = ulStartNs + dur * 1_000_000_000L
        val ulWorkers = (0 until nStreams).map { idx ->
            thread(start = true, isDaemon = true, name = "nx-lan-ul-$idx") {
                var seq = 0
                while (!ulStop.get() && !cancelled.get() && System.nanoTime() < ulEndNs) {
                    val req = baseRequest("/api/speedtest/lan/ul?w=$idx&s=${seq++}")
                        .post(chunk.toRequestBody(binMedia))
                        .build()
                    runCatching {
                        streamClient.newCall(req).execute().use { resp ->
                            if (resp.isSuccessful) {
                                resp.body.string()
                                ulBytes.addAndGet(chunk.size.toLong())
                            }
                        }
                    }
                }
            }
        }
        while (!cancelled.get() && System.nanoTime() < ulEndNs) {
            Thread.sleep(250)
            val elapsedSec = ((System.nanoTime() - ulStartNs) / 1e9).coerceAtLeast(0.05)
            val mbps = round2(ulBytes.get() * 8.0 / elapsedSec / 1e6)
            ulCurve.add(mbps)
            val frac = (elapsedSec / dur).toFloat().coerceIn(0f, 1f)
            state = state.copy(
                liveMbps = mbps,
                uploadMbps = mbps,
                progress = 0.56f + frac * 0.40f,
                ulCurve = ulCurve.toList(),
            )
            onProgress(state)
        }
        ulStop.set(true)
        ulWorkers.forEach { runCatching { it.join(1500) } }
        if (cancelled.get()) return state.copy(running = false, phase = "cancelled", detail = "Cancelado")
        val ulMbps = round2(ulBytes.get() * 8.0 / ((System.nanoTime() - ulStartNs) / 1e9).coerceAtLeast(0.1) / 1e6)

        // 4. Persist to nx-router SQLite history
        runCatching {
            postJson(
                "/api/speedtest/lan/record",
                buildJsonObject {
                    put("iface", JsonPrimitive("auto"))
                    put("mode", JsonPrimitive("both"))
                    put("duration_secs", JsonPrimitive(dur))
                    put("streams", JsonPrimitive(nStreams))
                    put("ping_ms", JsonPrimitive(round2(pingMs)))
                    put("jitter_ms", JsonPrimitive(round2(jitterMs)))
                    put("dl_mbps", JsonPrimitive(dlMbps))
                    put("ul_mbps", JsonPrimitive(ulMbps))
                    put("dl_bytes", JsonPrimitive(dlBytes.get()))
                    put("ul_bytes", JsonPrimitive(ulBytes.get()))
                    put("note", JsonPrimitive("Android LAN HTTP"))
                },
            )
        }

        val done = state.copy(
            running = false,
            phase = "done",
            progress = 1f,
            liveMbps = ulMbps,
            downloadMbps = dlMbps,
            uploadMbps = ulMbps,
            pingMs = round2(pingMs),
            jitterMs = round2(jitterMs),
            detail = "Concluído · DL ${String.format(Locale.US, "%.1f", dlMbps)} / UL ${String.format(Locale.US, "%.1f", ulMbps)} Mbps",
        )
        onProgress(done)
        return done
    }

    companion object {
        fun certSha256(cert: X509Certificate): String {
            val digest = MessageDigest.getInstance("SHA-256").digest(cert.encoded)
            return digest.joinToString(":") { "%02X".format(it) }
        }

        fun normalizeFingerprint(raw: String): String =
            raw.trim().uppercase(Locale.US).replace("-", ":")

        private fun round2(v: Double): Double = kotlin.math.round(v * 100.0) / 100.0

        private inline fun <reified T : Throwable> findCause(t: Throwable?): T? {
            var cur = t
            while (cur != null) {
                if (cur is T) return cur
                cur = cur.cause
            }
            return null
        }
    }
}
