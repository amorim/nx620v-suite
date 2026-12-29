package com.nx620v.suite.core

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.net.URI
import java.net.URLDecoder
import java.time.Instant
import java.util.Base64

data class ParsedEnrollInvite(
    val ticket: String,
    val routerHost: String? = null,
    val enrollUrl: String = "",
    val label: String = "",
    val expiresAt: String = "",
    val expired: Boolean = false,
)

object EnrollDeepLink {
    private const val TICKET_PREFIX = "nxinv1."
    private val HOST_REGEX = Regex("^[A-Za-z0-9.-]{1,128}$")

    fun parseUri(rawUri: String?): ParsedEnrollInvite? {
        val raw = rawUri?.trim().orEmpty()
        if (raw.isEmpty()) return null

        val ticket = extractTicket(raw) ?: return null
        val host = extractHost(raw)
        return decodeTicketMetadata(ticket, host)
    }

    fun extractTicket(raw: String): String? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return null
        val candidate = if (trimmed.startsWith(TICKET_PREFIX)) {
            trimmed
        } else {
            val idx = trimmed.indexOf(TICKET_PREFIX)
            if (idx < 0) return null
            var rest = trimmed.substring(idx)
            val end = rest.indexOfAny(charArrayOf('&', ' ', '#', '\r', '\n'))
            if (end >= 0) rest = rest.substring(0, end)
            runCatching { URLDecoder.decode(rest, "UTF-8") }.getOrDefault(rest)
        }
        val clean = candidate.trim()
        if (!clean.startsWith(TICKET_PREFIX) || clean.length <= TICKET_PREFIX.length + 8) return null
        return clean
    }

    private fun extractHost(raw: String): String? {
        val uri = runCatching { URI(raw) }.getOrNull() ?: return null
        val scheme = uri.scheme?.lowercase().orEmpty()
        val queryHost = parseQueryParam(uri.rawQuery, "host")
            ?: uri.rawFragment?.substringAfter('?', "")?.let { parseQueryParam(it, "host") }
        if (!queryHost.isNullOrBlank() && HOST_REGEX.matches(queryHost)) {
            return queryHost
        }
        if ((scheme == "http" || scheme == "https") && !uri.host.isNullOrBlank() && HOST_REGEX.matches(uri.host)) {
            return uri.host
        }
        return null
    }

    private fun parseQueryParam(rawQuery: String?, key: String): String? {
        if (rawQuery.isNullOrBlank()) return null
        for (pair in rawQuery.split('&')) {
            val eq = pair.indexOf('=')
            if (eq <= 0) continue
            val k = runCatching { URLDecoder.decode(pair.substring(0, eq), "UTF-8") }.getOrDefault("")
            if (k == key) {
                return runCatching { URLDecoder.decode(pair.substring(eq + 1), "UTF-8") }.getOrNull()?.trim()
            }
        }
        return null
    }

    private fun decodeTicketMetadata(ticket: String, routerHost: String?): ParsedEnrollInvite {
        val b64 = ticket.removePrefix(TICKET_PREFIX)
        val obj = runCatching {
            val bytes = Base64.getUrlDecoder().decode(b64)
            Json.parseToJsonElement(String(bytes, Charsets.UTF_8)).jsonObject
        }.getOrNull()
        val enrollUrl = obj?.get("enroll_url")?.jsonPrimitive?.contentOrNull.orEmpty()
        val label = obj?.get("label")?.jsonPrimitive?.contentOrNull.orEmpty()
        val exp = obj?.get("exp")?.jsonPrimitive?.contentOrNull.orEmpty()
        val expired = if (exp.isNotBlank()) {
            runCatching { Instant.parse(exp).isBefore(Instant.now()) }.getOrDefault(false)
        } else {
            false
        }
        return ParsedEnrollInvite(
            ticket = ticket,
            routerHost = routerHost,
            enrollUrl = enrollUrl,
            label = label,
            expiresAt = exp,
            expired = expired,
        )
    }
}
