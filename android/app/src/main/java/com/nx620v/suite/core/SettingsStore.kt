package com.nx620v.suite.core

import android.content.Context
import android.content.SharedPreferences
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import com.nx620v.suite.data.SpeedtestHistoryItem
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import java.net.Inet4Address

data class RouterConfig(
    val host: String = "192.168.1.1",
    val sshPort: Int = 22,
    val username: String = "admin",
    val password: String = "",
    val pollIntervalSec: Int = 4,
    val wifi160Channel: Int = 36,
    val diagPort: Int = 10001,
    val fanMode: String = "factory", // factory, manual, curve
    val fanManualGear: Int = 2,
    val fanT1: Double = 55.0,
    val fanT2: Double = 65.0,
    val fanT3: Double = 75.0,
    val fanHysteresis: Double = 3.0,
)

class SettingsStore(private val context: Context) {
    private val prefs: SharedPreferences =
        context.applicationContext.getSharedPreferences("nx620v_suite_prefs", Context.MODE_PRIVATE)
    private val json = Json { ignoreUnknownKeys = true; isLenient = true }

    fun detectWifiGateway(): String? {
        return runCatching {
            val cm = context.applicationContext.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
                ?: return null
            val active = cm.activeNetwork ?: return null
            val caps = cm.getNetworkCapabilities(active) ?: return null
            if (!caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) &&
                !caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
            ) {
                return null
            }
            val lp = cm.getLinkProperties(active) ?: return null
            lp.routes
                .firstOrNull { it.isDefaultRoute && it.gateway is Inet4Address }
                ?.gateway
                ?.hostAddress
        }.getOrNull()
    }

    fun load(): RouterConfig {
        val savedHost = prefs.getString(KEY_HOST, null)?.trim().orEmpty()
        val effectiveHost = savedHost.ifEmpty { detectWifiGateway() ?: "192.168.1.1" }
        val rawFanMode = prefs.getString(KEY_FAN_MODE, "factory").orEmpty()
        val fanMode = if (rawFanMode in setOf("factory", "manual", "curve")) rawFanMode else "factory"
        val rawT1 = prefs.getFloat(KEY_FAN_T1, 55f).toDouble().coerceIn(30.0, 90.0)
        val rawT2 = prefs.getFloat(KEY_FAN_T2, 65f).toDouble().coerceIn(30.0, 90.0)
        val rawT3 = prefs.getFloat(KEY_FAN_T3, 75f).toDouble().coerceIn(30.0, 90.0)
        val t1 = rawT1
        val t2 = maxOf(rawT2, t1 + 1.0).coerceAtMost(91.0)
        val t3 = maxOf(rawT3, t2 + 1.0).coerceAtMost(92.0)
        return RouterConfig(
            host = effectiveHost,
            sshPort = prefs.getInt(KEY_SSH_PORT, 22).coerceIn(1, 65535),
            username = prefs.getString(KEY_USER, "admin").orEmpty().ifBlank { "admin" },
            password = prefs.getString(KEY_PASS, "").orEmpty(),
            pollIntervalSec = prefs.getInt(KEY_POLL_SEC, 4).coerceIn(2, 30),
            wifi160Channel = prefs.getInt(KEY_WIFI_160_CH, 36),
            diagPort = prefs.getInt(KEY_DIAG_PORT, 10001).coerceIn(1024, 65535),
            fanMode = fanMode,
            fanManualGear = prefs.getInt(KEY_FAN_GEAR, 2).coerceIn(0, 3),
            fanT1 = t1,
            fanT2 = t2,
            fanT3 = t3,
            fanHysteresis = prefs.getFloat(KEY_FAN_HYST, 3f).toDouble().coerceIn(1.0, 15.0),
        )
    }

    fun save(config: RouterConfig) {
        prefs.edit()
            .putString(KEY_HOST, config.host.trim())
            .putInt(KEY_SSH_PORT, config.sshPort)
            .putString(KEY_USER, config.username.trim())
            .putString(KEY_PASS, config.password)
            .putInt(KEY_POLL_SEC, config.pollIntervalSec)
            .putInt(KEY_WIFI_160_CH, config.wifi160Channel)
            .putInt(KEY_DIAG_PORT, config.diagPort)
            .putString(KEY_FAN_MODE, config.fanMode)
            .putInt(KEY_FAN_GEAR, config.fanManualGear)
            .putFloat(KEY_FAN_T1, config.fanT1.toFloat())
            .putFloat(KEY_FAN_T2, config.fanT2.toFloat())
            .putFloat(KEY_FAN_T3, config.fanT3.toFloat())
            .putFloat(KEY_FAN_HYST, config.fanHysteresis.toFloat())
            .apply()
    }

    fun loadSpeedtestHistory(): List<SpeedtestHistoryItem> {
        val raw = prefs.getString(KEY_SPEEDTEST_HIST, null).orEmpty()
        if (raw.isBlank()) return emptyList()
        return runCatching {
            json.parseToJsonElement(raw).jsonArray.mapNotNull { el ->
                val o = el.jsonObject
                SpeedtestHistoryItem(
                    timestampMs = o["ts"]?.jsonPrimitive?.longOrNull ?: 0L,
                    mode = o["mode"]?.jsonPrimitive?.content.orEmpty(),
                    downloadMbps = o["dl"]?.jsonPrimitive?.doubleOrNull,
                    uploadMbps = o["ul"]?.jsonPrimitive?.doubleOrNull,
                    pingMs = o["ping"]?.jsonPrimitive?.doubleOrNull,
                    jitterMs = o["jitter"]?.jsonPrimitive?.doubleOrNull,
                    serverLabel = o["server"]?.jsonPrimitive?.content.orEmpty(),
                    resultUrl = o["url"]?.jsonPrimitive?.content.orEmpty(),
                    rfSummary = o["rf"]?.jsonPrimitive?.content.orEmpty(),
                    peakTempC = o["temp"]?.jsonPrimitive?.doubleOrNull,
                )
            }
        }.getOrDefault(emptyList())
    }

    fun saveSpeedtestHistory(items: List<SpeedtestHistoryItem>) {
        val arr = JsonArray(
            items.take(50).map { it ->
                buildJsonObject {
                    put("ts", JsonPrimitive(it.timestampMs))
                    put("mode", JsonPrimitive(it.mode))
                    it.downloadMbps?.takeIf { v -> v.isFinite() }?.let { v -> put("dl", JsonPrimitive(v)) }
                    it.uploadMbps?.takeIf { v -> v.isFinite() }?.let { v -> put("ul", JsonPrimitive(v)) }
                    it.pingMs?.takeIf { v -> v.isFinite() }?.let { v -> put("ping", JsonPrimitive(v)) }
                    it.jitterMs?.takeIf { v -> v.isFinite() }?.let { v -> put("jitter", JsonPrimitive(v)) }
                    put("server", JsonPrimitive(it.serverLabel))
                    put("url", JsonPrimitive(it.resultUrl))
                    put("rf", JsonPrimitive(it.rfSummary))
                    it.peakTempC?.takeIf { v -> v.isFinite() }?.let { v -> put("temp", JsonPrimitive(v)) }
                }
            }
        )
        prefs.edit().putString(KEY_SPEEDTEST_HIST, arr.toString()).apply()
    }

    companion object {
        private const val KEY_HOST = "host"
        private const val KEY_SSH_PORT = "ssh_port"
        private const val KEY_USER = "username"
        private const val KEY_PASS = "password"
        private const val KEY_POLL_SEC = "poll_sec"
        private const val KEY_WIFI_160_CH = "wifi_160_ch"
        private const val KEY_DIAG_PORT = "diag_port"
        private const val KEY_FAN_MODE = "fan_mode"
        private const val KEY_FAN_GEAR = "fan_gear"
        private const val KEY_FAN_T1 = "fan_t1"
        private const val KEY_FAN_T2 = "fan_t2"
        private const val KEY_FAN_T3 = "fan_t3"
        private const val KEY_FAN_HYST = "fan_hyst"
        private const val KEY_SPEEDTEST_HIST = "speedtest_history_v1"
    }
}
