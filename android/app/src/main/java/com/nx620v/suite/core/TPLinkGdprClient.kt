package com.nx620v.suite.core

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.ConnectionPool
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.IOException
import java.util.concurrent.TimeUnit

class TPLinkApiException(message: String, cause: Throwable? = null) : RuntimeException(message, cause)

data class DmResult(
    val success: Boolean,
    val errorCode: Int?,
    val dataObj: JsonObject?,
    val dataList: List<JsonObject>,
    val raw: JsonObject,
)

/**
 * Direct-to-router TP-Link BBA 3.0 GDPR encrypted HTTP client (`/cgi_gdpr?9`).
 * Ported faithfully from `web/backend/tplink_api.py`.
 */
class TPLinkGdprClient(
    host: String = "192.168.1.1",
    password: String = "",
    username: String = "admin",
) {
    private val lock = Any()
    private val json = Json { ignoreUnknownKeys = true; isLenient = true }
    private val plainTextMediaType = "text/plain; charset=utf-8".toMediaType()

    private val httpClient = OkHttpClient.Builder()
        .connectTimeout(7, TimeUnit.SECONDS)
        .readTimeout(15, TimeUnit.SECONDS)
        .writeTimeout(10, TimeUnit.SECONDS)
        .connectionPool(ConnectionPool(0, 1, TimeUnit.SECONDS))
        .protocols(listOf(Protocol.HTTP_1_1))
        .retryOnConnectionFailure(false)
        .followRedirects(true)
        .build()

    @Volatile var host: String = sanitizeHost(host)
        private set
    @Volatile var password: String = password
        private set
    @Volatile var username: String = username.trim().ifEmpty { "admin" }
        private set

    private var rsaN: String = ""
    private var rsaE: String = ""
    private var seq: Long = 0L
    private var aesKey: String = ""
    private var aesIv: String = ""
    private var pwdHash: String = ""
    private var sessionId: String = ""
    private var tokenId: String = ""
    private var loggedIn: Boolean = false
    private var sessionDepth: Int = 0
    @Volatile private var sessionEpoch: Long = 0L

    val isLoggedIn: Boolean
        get() = synchronized(lock) { loggedIn }

    fun configure(host: String, password: String, username: String = "admin") {
        // Abort any in-flight HTTP call (e.g. timing out on an unreachable IP) before waiting for lock
        sessionEpoch++
        httpClient.dispatcher.cancelAll()
        synchronized(lock) {
            this.host = sanitizeHost(host)
            this.password = password
            this.username = username.trim().ifEmpty { "admin" }
            resetSessionLocked()
        }
    }

    fun resetSession() {
        synchronized(lock) { resetSessionLocked() }
    }

    private fun resetSessionLocked() {
        loggedIn = false
        sessionId = ""
        tokenId = ""
        rsaN = ""
        rsaE = ""
        seq = 0L
        aesKey = ""
        aesIv = ""
        pwdHash = ""
    }

    private val baseUrl: String
        get() = "http://${sanitizeHost(host)}"

    private val loginPagePath: String
        get() = if (username.equals("admin", ignoreCase = true)) "/superadmin" else "/"

    fun login() {
        synchronized(lock) { loginLocked() }
    }

    private fun loginLocked() {
        if (host.isBlank()) throw TPLinkApiException("Router host is empty")
        if (password.isBlank()) throw TPLinkApiException("Router password is empty")

        resetSessionLocked()

        // 1. Prime landing page (/superadmin or /)
        httpClient.newCall(
            Request.Builder()
                .url("$baseUrl$loginPagePath")
                .header("Referer", "$baseUrl$loginPagePath")
                .header("Connection", "close")
                .header("Accept-Encoding", "identity")
                .get()
                .build()
        ).execute().use { it.body.string() }

        // 2. Fetch RSA-512 public key and sequence number
        val parmResp = httpClient.newCall(
            Request.Builder()
                .url("$baseUrl/cgi/getGDPRParm")
                .header("Referer", "$baseUrl$loginPagePath")
                .header("Connection", "close")
                .header("Accept-Encoding", "identity")
                .post("".toRequestBody(plainTextMediaType))
                .build()
        ).execute().use { resp ->
            if (!resp.isSuccessful) throw TPLinkApiException("getGDPRParm failed: HTTP ${resp.code}")
            resp.body.string()
        }

        val nnMatch = Regex("""var\s+nn\s*=\s*"([0-9a-fA-F]+)"""").find(parmResp)
        val eeMatch = Regex("""var\s+ee\s*=\s*"([0-9a-fA-F]+)"""").find(parmResp)
        val seqMatch = Regex("""var\s+seq\s*=\s*"(\d+)"""").find(parmResp)
        if (nnMatch == null || eeMatch == null || seqMatch == null) {
            throw TPLinkApiException("Invalid getGDPRParm response from $host")
        }

        rsaN = nnMatch.groupValues[1]
        rsaE = eeMatch.groupValues[1]
        seq = seqMatch.groupValues[1].toLongOrNull()
            ?: throw TPLinkApiException("Invalid seq number in getGDPRParm response")
        aesKey = TPLinkGdprCrypto.randomAsciiDigits(16)
        aesIv = TPLinkGdprCrypto.randomAsciiDigits(16)
        pwdHash = TPLinkGdprCrypto.md5Hex(username + password)

        // 3. Build & encrypt login payload
        val loginPayload = buildJsonObject {
            put("data", buildJsonObject {
                put("UserName", JsonPrimitive(TPLinkGdprCrypto.base64Encode(username)))
                put("Passwd", JsonPrimitive(TPLinkGdprCrypto.base64Encode(password)))
                put("Action", JsonPrimitive("1"))
                put("stack", JsonPrimitive("0,0,0,0,0,0"))
                put("pstack", JsonPrimitive("0,0,0,0,0,0"))
            })
            put("operation", JsonPrimitive("cgi"))
            put("oid", JsonPrimitive("/cgi/login"))
        }.toString()

        val encData = TPLinkGdprCrypto.aesEncrypt(loginPayload, aesKey, aesIv)
        val seqSum = seq + encData.length
        val signPlain = "key=$aesKey&iv=$aesIv&h=$pwdHash&s=$seqSum"
        val sign = TPLinkGdprCrypto.rsaEncryptNopad512(signPlain, rsaN, rsaE)
        val postBody = "sign=$sign\r\ndata=$encData\r\n"

        var extractedCookie = ""
        val loginBody = httpClient.newCall(
            Request.Builder()
                .url("$baseUrl/cgi_gdpr?9")
                .header("Referer", "$baseUrl$loginPagePath")
                .header("Connection", "close")
                .header("Accept-Encoding", "identity")
                .post(postBody.toRequestBody(plainTextMediaType))
                .build()
        ).execute().use { resp ->
            if (!resp.isSuccessful) throw TPLinkApiException("Login HTTP ${resp.code}")
            for (cookie in resp.headers("Set-Cookie")) {
                if ("deleted" in cookie.lowercase()) continue
                val m = Regex("""JSESSIONID=([^;\s]+)""").find(cookie)
                if (m != null) {
                    extractedCookie = m.groupValues[1]
                    break
                }
            }
            resp.body.string()
        }

        if ("user account has logged in" in loginBody.lowercase()) {
            throw TPLinkApiException("Web session conflict: log out of the router web UI first")
        }

        if (extractedCookie.isEmpty()) {
            throw TPLinkApiException("TP-Link login rejected (no valid JSESSIONID cookie; check password)")
        }
        sessionId = extractedCookie

        // 4. Fetch TokenID from authenticated landing page
        val tokenPage = httpClient.newCall(
            Request.Builder()
                .url("$baseUrl$loginPagePath")
                .header("Cookie", "JSESSIONID=$sessionId")
                .header("Referer", "$baseUrl$loginPagePath")
                .header("Connection", "close")
                .header("Accept-Encoding", "identity")
                .get()
                .build()
        ).execute().use { resp -> resp.body.string() }

        if ("user account has logged in" in tokenPage.lowercase()) {
            resetSessionLocked()
            throw TPLinkApiException("Web session conflict: log out of the router web UI first")
        }

        val tokMatch = Regex("""var\s+token\s*=\s*"([^"]+)"""").find(tokenPage)
        tokenId = tokMatch?.groupValues?.get(1).orEmpty()
        if (tokenId.isEmpty()) {
            resetSessionLocked()
            throw TPLinkApiException("TokenID not found after login")
        }
        loggedIn = true
    }

    /**
     * Releases the active `/cgi/logout` session immediately so the router's web GUI stays unlocked.
     */
    fun logout() {
        synchronized(lock) { logoutLocked() }
    }

    private fun logoutLocked() {
        if (!loggedIn || sessionId.isEmpty() || tokenId.isEmpty() || aesKey.isEmpty()) {
            resetSessionLocked()
            return
        }
        runCatching {
            val payload = buildJsonObject {
                put("data", buildJsonObject {
                    put("stack", JsonPrimitive("0,0,0,0,0,0"))
                    put("pstack", JsonPrimitive("0,0,0,0,0,0"))
                })
                put("operation", JsonPrimitive("cgi"))
                put("oid", JsonPrimitive("/cgi/logout"))
            }.toString() + "\r\n"
            val encData = TPLinkGdprCrypto.aesEncrypt(payload, aesKey, aesIv)
            val sign = TPLinkGdprCrypto.rsaEncryptNopad512("h=$pwdHash&s=${seq + encData.length}", rsaN, rsaE)
            val body = "sign=$sign\r\ndata=$encData\r\n"
            httpClient.newCall(
                Request.Builder()
                    .url("$baseUrl/cgi_gdpr?9")
                    .header("Referer", "$baseUrl/")
                    .header("Cookie", "JSESSIONID=$sessionId")
                    .header("TokenID", tokenId)
                    .header("Connection", "close")
                    .header("Accept-Encoding", "identity")
                    .post(body.toRequestBody(plainTextMediaType))
                    .build()
            ).execute().use { it.body.string() }
        }
        resetSessionLocked()
    }

    /**
     * Keeps an ephemeral HTTP session open for a batch of TR-181 calls and logs out cleanly on exit.
     */
    fun <T> withSession(block: () -> T): T {
        synchronized(lock) {
            val epoch = sessionEpoch
            sessionDepth++
            return try {
                block()
            } finally {
                sessionDepth = (sessionDepth - 1).coerceAtLeast(0)
                if (sessionDepth == 0 && sessionEpoch == epoch) {
                    logoutLocked()
                }
            }
        }
    }

    fun dm(
        oid: String,
        op: String = "go",
        data: Map<String, String> = emptyMap(),
    ): DmResult {
        synchronized(lock) {
            if (sessionDepth == 0) {
                return withSession { dm(oid, op, data) }
            }
            if (!loggedIn) loginLocked()
            val isReadOnly = op == "go" || op == "gl"
            return try {
                dmOnceLocked(oid, op, data)
            } catch (e: IOException) {
                // Never retry non-idempotent mutations on socket errors
                if (isReadOnly) {
                    loginLocked()
                    dmOnceLocked(oid, op, data)
                } else {
                    throw TPLinkApiException("Network error on $op $oid: ${e.message}", e)
                }
            } catch (e: SessionExpiredException) {
                if (isReadOnly) {
                    loginLocked()
                    dmOnceLocked(oid, op, data)
                } else {
                    resetSessionLocked()
                    throw TPLinkApiException("Session expired during $op $oid (not retried): ${e.message}", e)
                }
            }
        }
    }

    private class SessionExpiredException(msg: String) : RuntimeException(msg)

    private fun dmOnceLocked(
        oid: String,
        op: String,
        data: Map<String, String>,
    ): DmResult {
        val defaultStack = if (op == "gl" || oid in ZERO_STACK_OIDS) "0,0,0,0,0,0" else "1,0,0,0,0,0"
        val merged = LinkedHashMap<String, String>()
        merged["stack"] = defaultStack
        merged["pstack"] = "0,0,0,0,0,0"
        merged.putAll(data)

        val payload = buildJsonObject {
            put("data", buildJsonObject {
                merged.forEach { (k, v) -> put(k, JsonPrimitive(v)) }
            })
            put("operation", JsonPrimitive(op))
            put("oid", JsonPrimitive(oid))
        }.toString() + "\r\n"

        val encData = TPLinkGdprCrypto.aesEncrypt(payload, aesKey, aesIv)
        val seqSum = seq + encData.length
        val signPlain = "h=$pwdHash&s=$seqSum"
        val sign = TPLinkGdprCrypto.rsaEncryptNopad512(signPlain, rsaN, rsaE)
        val body = "sign=$sign\r\ndata=$encData\r\n"

        val reqBuilder = Request.Builder()
            .url("$baseUrl/cgi_gdpr?9")
            .header("Referer", "$baseUrl/")
            .header("Cookie", "JSESSIONID=$sessionId")
            .header("Connection", "close")
            .header("Accept-Encoding", "identity")
            .post(body.toRequestBody(plainTextMediaType))
        if (tokenId.isNotEmpty()) {
            reqBuilder.header("TokenID", tokenId)
        }

        val rawResp = httpClient.newCall(reqBuilder.build()).execute().use { resp ->
            if (resp.code == 401 || resp.code == 403) {
                throw SessionExpiredException("HTTP ${resp.code}")
            }
            if (!resp.isSuccessful) {
                throw TPLinkApiException("DM $op $oid HTTP ${resp.code}")
            }
            resp.body.string()
        }

        if (rawResp.contains("login.htm") || rawResp.contains("var nn=")) {
            throw SessionExpiredException("Session redirected to login")
        }

        val decrypted = try {
            TPLinkGdprCrypto.aesDecrypt(rawResp, aesKey, aesIv)
        } catch (e: Exception) {
            if (op == "go" || op == "gl") {
                throw SessionExpiredException("Response decrypt failed (session likely expired)")
            }
            throw TPLinkApiException("Response decrypt failed during $op $oid", e)
        }

        val root = runCatching { json.parseToJsonElement(decrypted).jsonObject }.getOrElse {
            throw TPLinkApiException("Malformed DM JSON for $op $oid: ${decrypted.take(160)}")
        }
        val errCode = root["errorcode"]?.jsonPrimitive?.intOrNull
        if (errCode == 401 || errCode == 9805 || (errCode == 500 && (op == "go" || op == "gl"))) {
            throw SessionExpiredException("TP-Link errorcode=$errCode")
        }

        val dataElem: JsonElement? = root["data"]
        val dataObj = dataElem as? JsonObject
        val dataList = when (dataElem) {
            is JsonArray -> dataElem.mapNotNull { it as? JsonObject }
            is JsonObject -> listOf(dataElem)
            else -> emptyList()
        }
        return DmResult(
            success = errCode == 0 || errCode == null,
            errorCode = errCode,
            dataObj = dataObj,
            dataList = dataList,
            raw = root,
        )
    }

    fun ensureSshEnabled(lifetimeSeconds: Int = 7200, forceRestart: Boolean = false): DmResult {
        return withSession {
            if (!forceRestart) {
                val cur = runCatching { dm("DEV2_SSH_CFG", "go", mapOf("stack" to "0,0,0,0,0,0")) }.getOrNull()
                if (cur?.dataObj?.str("localEnabled") == "1") {
                    return@withSession cur
                }
            } else {
                runCatching {
                    dm("DEV2_SSH_CFG", "so", mapOf("stack" to "0,0,0,0,0,0", "localEnabled" to "0"))
                }
                Thread.sleep(300)
            }
            dm(
                "DEV2_SSH_CFG",
                "so",
                mapOf(
                    "stack" to "0,0,0,0,0,0",
                    "localEnabled" to "1",
                    "sessionLifeTime" to lifetimeSeconds.toString(),
                ),
            )
        }
    }

    fun getDeviceInfo(): Map<String, String> =
        dm("DEV2_DEV_INFO", "go", mapOf("stack" to "0,0,0,0,0,0")).dataObj.toStringMap()

    fun getLinkStatus(): Map<String, String> =
        dm("DEV2_LTE_LINK_CFG", "go", mapOf("stack" to "1,0,0,0,0,0")).dataObj.toStringMap()

    fun getServingCells(): List<Map<String, String>> =
        dm("DEV2_LTE_SERVING_CELL_INFO", "gl", mapOf("stack" to "0,0,0,0,0,0")).dataList.map { it.toStringMap() }

    fun getWanCfg(): Map<String, String> =
        dm("DEV2_LTE_WAN_CFG", "go", mapOf("stack" to "1,0,0,0,0,0")).dataObj.toStringMap()

    fun get4gCellLock(): Map<String, String> =
        dm("DEV2_LTE_4G_CELL_LOCK", "go", mapOf("stack" to "1,0,0,0,0,0")).dataObj.toStringMap()

    fun get5gCellLock(): Map<String, String> =
        dm("DEV2_LTE_5G_CELL_LOCK", "go", mapOf("stack" to "1,0,0,0,0,0")).dataObj.toStringMap()

    fun set4gCellLock(enable: Boolean, earfcn: Int? = null, pci: Int? = null): DmResult {
        val payload = linkedMapOf(
            "stack" to "1,0,0,0,0,0",
            "lteCelllockEnable" to if (enable) "1" else "0",
        )
        if (enable && earfcn != null) payload["EARFCN"] = earfcn.toString()
        if (enable && pci != null) payload["pci"] = pci.toString()
        return dm("DEV2_LTE_4G_CELL_LOCK", "so", payload)
    }

    fun set5gCellLock(
        enable: Boolean,
        nrarfcn: Int? = null,
        pci: Int? = null,
        scs: Int = 30,
        band: Int? = null,
    ): DmResult {
        val payload = linkedMapOf(
            "stack" to "1,0,0,0,0,0",
            "nrCelllockEnable" to if (enable) "1" else "0",
        )
        if (enable) {
            if (nrarfcn != null) payload["NRARFCN"] = nrarfcn.toString()
            if (pci != null) payload["pci"] = pci.toString()
            payload["scs"] = scs.toString()
            if (band != null) payload["band"] = band.toString()
        }
        return dm("DEV2_LTE_5G_CELL_LOCK", "so", payload)
    }

    fun setNetworkMode(preferredMode: String): DmResult =
        dm(
            "DEV2_LTE_WAN_CFG",
            "so",
            mapOf(
                "stack" to "1,0,0,0,0,0",
                "networkPreferredModeSelected" to preferredMode,
            ),
        )

    companion object {
        fun sanitizeHost(raw: String): String {
            var s = raw.trim()
            if (s.startsWith("http://", ignoreCase = true)) s = s.substring(7)
            else if (s.startsWith("https://", ignoreCase = true)) s = s.substring(8)
            s = s.substringBefore("/").substringBefore("?").substringBefore("#").trim()
            if ("@" in s) s = s.substringAfterLast("@").trim()
            if (s.startsWith("[")) {
                val end = s.indexOf(']')
                if (end > 0) return s.substring(0, end + 1)
            } else if (s.count { it == ':' } == 1) {
                s = s.substringBefore(":").trim()
            }
            return s
        }

        private val ZERO_STACK_OIDS = setOf(
            "DEV2_DEV_INFO",
            "DEV2_SSH_CFG",
            "DEV2_TELNET_CFG",
            "DEV2_MANAGEMENT_SERVER",
            "DEV2_BULKDATA",
            "DEV2_WIFI_BANDSTEERING",
            "DEV2_X_TP_EASYMESH",
            "FW_CHECK",
            "FW_AUTO_UPGRADE",
            "FW_FORCE_UPGRADE",
            "MOBILEDOG_CFG",
            "MOBILEDOG_STATUS",
        )
    }
}

fun JsonObject?.str(key: String): String =
    this?.get(key)?.let { elem ->
        if (elem is JsonPrimitive) elem.content else elem.toString()
    }.orEmpty()

fun JsonObject?.toStringMap(): Map<String, String> {
    if (this == null) return emptyMap()
    val out = LinkedHashMap<String, String>(size)
    for ((k, v) in this) {
        out[k] = if (v is JsonPrimitive) v.content else v.toString()
    }
    return out
}
