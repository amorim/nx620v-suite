package com.nx620v.suite.data

import com.nx620v.suite.core.SshBridge

/**
 * Native Kotlin eSIM (eUICC) manager over AT+CCHO / AT+CGLA / AT+CCHC (SGP.22 ES10b/ES10c).
 * Ported faithfully from upstream `web/backend/esim_service.py`.
 */
class EsimRepository(
    private val ssh: SshBridge,
) {
    private val lock = Any()

    fun readInfo(): EsimInfo = synchronized(lock) {
        var ch: Int? = null
        try {
            val (openedCh, aid) = openChannel()
            ch = openedCh
            val eid = readEid(openedCh)
            val profiles = readProfiles(openedCh)
            val mem = readMemory(openedCh)
            EsimInfo(eid = eid, aid = aid, profiles = profiles, memory = mem)
        } finally {
            ch?.let { closeChannel(it) }
        }
    }

    fun enableProfile(iccid: String, resetMode: String = "cfun0"): String = synchronized(lock) {
        val want = iccid.filter(Char::isDigit)
        require(want.length >= 10) { "Invalid ICCID" }
        var ch: Int? = null
        val target: EsimProfile
        try {
            val (openedCh, _) = openChannel()
            ch = openedCh
            val profiles = readProfiles(openedCh)
            target = profiles.firstOrNull { p ->
                p.iccid.isNotEmpty() && (p.iccid == want || p.iccid.startsWith(want) || want.startsWith(p.iccid))
            } ?: error("Profile not found on eUICC")
            if (target.active) return "Profile ${target.iccid} is already active"

            val rawIccid = hexToBytes(target.iccidRaw)
            val out = transmit(openedCh, buildEnableApdu(openedCh, rawIccid, refresh = 0))
            if (!out.endsWith("9000")) error("EnableProfile returned SW ${out.takeLast(4)}")
            val res = findTag(hexToBytes(out.dropLast(4)), 0x80)
            val code = res?.firstOrNull()?.toInt()?.and(0xFF) ?: 0xFF
            if (code != 0) error("eUICC rejected enable (code=$code)")
        } finally {
            ch?.let { closeChannel(it) }
        }

        // Reset modem to reload new SIM profile (RG500L-EU requires AT+CFUN=0 -> AT+CFUN=1)
        when (resetMode) {
            "cfun4" -> ssh.atBatch(listOf("AT+CFUN=4", "AT+CFUN=1"), mapOf(0 to 4.0), timeoutMs = 30_000L)
            "cfun11" -> ssh.at("AT+CFUN=1,1", timeoutMs = 30_000L)
            else -> ssh.atBatch(listOf("AT+CFUN=0", "AT+CFUN=1"), mapOf(0 to 10.0), timeoutMs = 35_000L)
        }
        "Activated ${target.provider.ifBlank { target.iccid }} (modem reloaded)"
    }

    fun setNickname(iccid: String, nickname: String): String = synchronized(lock) {
        val want = iccid.trim()
        val cleanName = nickname.trim()
        val rawName = cleanName.toByteArray(Charsets.UTF_8)
        require(rawName.size <= 64) { "Nickname exceeds 64 UTF-8 bytes" }
        var ch: Int? = null
        try {
            val (openedCh, _) = openChannel()
            ch = openedCh
            val target = readProfiles(openedCh).firstOrNull { it.iccid == want }
                ?: error("Profile not found on eUICC")
            val rawIccid = hexToBytes(target.iccidRaw)
            val inner = byteArrayOf(0x5A, rawIccid.size.toByte()) + rawIccid +
                byteArrayOf(0x90.toByte(), rawName.size.toByte()) + rawName
            val data = byteArrayOf(0xBF.toByte(), 0x29) + derLen(inner.size) + inner
            val apdu = byteArrayOf(channelCla(openedCh).toByte(), 0xE2.toByte(), 0x91.toByte(), 0x00, data.size.toByte()) + data
            val out = transmit(openedCh, bytesToHex(apdu))
            if (!out.endsWith("9000")) error("SetNickname returned SW ${out.takeLast(4)}")
            val res = findTag(hexToBytes(out.dropLast(4)), 0x80)
            val code = res?.firstOrNull()?.toInt()?.and(0xFF) ?: 0xFF
            if (code != 0) error("eUICC rejected nickname (code=$code)")
            return "Nickname updated"
        } finally {
            ch?.let { closeChannel(it) }
        }
    }

    fun deleteProfile(iccid: String, confirmLast4: String): String = synchronized(lock) {
        val want = iccid.trim()
        require(Regex("""^\d{18,20}$""").matches(want)) { "Full 18-20 digit ICCID required" }
        require(confirmLast4.trim() == want.takeLast(4)) { "Confirmation does not match last 4 digits" }
        var ch: Int? = null
        try {
            val (openedCh, _) = openChannel()
            ch = openedCh
            val target = readProfiles(openedCh).firstOrNull { it.iccid == want }
                ?: error("Profile not found on eUICC")
            require(!target.active) { "Cannot delete active profile; switch to another profile first" }
            val out = transmit(openedCh, buildDeleteApdu(openedCh, hexToBytes(target.iccidRaw)))
            if (!out.endsWith("9000")) error("DeleteProfile returned SW ${out.takeLast(4)}")
            val res = findTag(hexToBytes(out.dropLast(4)), 0x80)
            val code = res?.firstOrNull()?.toInt()?.and(0xFF) ?: 0xFF
            if (code != 0) error("eUICC rejected delete (code=$code)")
            return "Deleted profile $want"
        } finally {
            ch?.let { closeChannel(it) }
        }
    }

    private fun openChannel(): Pair<Int, String> {
        var last = ""
        for (aid in ISDR_AIDS) {
            val raw = ssh.at("""AT+CCHO="$aid"""", timeoutMs = 15_000L)
            val m = Regex("""\+CCHO:\s*(\d+)""").find(raw)
                ?: Regex("""(?m)^\s*([0-9]|1[0-9])\s*$""").find(raw)
            if (m != null) {
                return m.groupValues[1].toInt() to aid
            }
            last = raw.trim()
        }
        error("No eUICC (ISD-R) responded. Card may not be an eSIM (${last.take(60)})")
    }

    private fun closeChannel(ch: Int) {
        runCatching { ssh.at("AT+CCHC=$ch", timeoutMs = 10_000L) }
    }

    private fun transmit(ch: Int, apduHex: String): String {
        val cla = channelCla(ch)
        val acc = StringBuilder()
        var apdu = apduHex.uppercase()
        repeat(64) {
            val raw = ssh.at("""AT+CGLA=$ch,${apdu.length},"$apdu"""", timeoutMs = 20_000L)
            val m = Regex("""\+CGLA:\s*(\d+)\s*,\s*"?([0-9A-Fa-f]*)""").find(raw)
                ?: error("Invalid AT+CGLA response: ${raw.trim().take(80)}")
            val out = m.groupValues[2].uppercase()
            if (out.length < 4) error("APDU response too short")
            val sw = out.takeLast(4)
            val body = out.dropLast(4)
            when {
                sw.startsWith("61") -> {
                    acc.append(body)
                    apdu = "%02XC00000%s".format(cla, sw.substring(2))
                }
                sw.startsWith("6C") && apdu.length == 10 -> {
                    apdu = apdu.substring(0, 8) + sw.substring(2)
                }
                else -> return acc.toString() + body + sw
            }
        }
        error("Too many 61xx GET RESPONSE iterations")
    }

    private fun readEid(ch: Int): String {
        val cla = channelCla(ch)
        val out = transmit(ch, "%02XE2910006BF3E035C015A".format(cla))
        if (!out.endsWith("9000")) return ""
        val v = findTag(hexToBytes(out.dropLast(4)), 0x5A) ?: return ""
        return bytesToHex(v)
    }

    private fun readMemory(ch: Int): EsimMemory? = runCatching {
        val cla = channelCla(ch)
        val out = transmit(ch, "%02XE2910003BF2200".format(cla))
        if (!out.endsWith("9000")) return null
        val info = findTag(hexToBytes(out.dropLast(4)), 0xBF22) ?: return null
        val ext = parseTlvs(info).firstOrNull { it.first == 0x84 }?.second ?: return null
        val res = parseTlvs(ext).toMap()
        val nvm = res[0x82] ?: return null
        val ram = res[0x83]
        EsimMemory(bytesToUnsignedLong(nvm), ram?.let { bytesToUnsignedLong(it) } ?: -1L)
    }.getOrNull()

    private fun readProfiles(ch: Int): List<EsimProfile> {
        val cla = channelCla(ch)
        var data: ByteArray? = null
        repeat(3) {
            val out = transmit(ch, "%02XE2910003BF2D00".format(cla))
            if (!out.endsWith("9000")) error("Profile list returned SW ${out.takeLast(4)}")
            val candidate = hexToBytes(out.dropLast(4))
            if (isComplete(candidate, 0xBF2D)) {
                data = candidate
                return@repeat
            }
        }
        val payload = data ?: error("Incomplete eSIM profile list; retry")
        val profiles = mutableListOf<EsimProfile>()
        fun walk(b: ByteArray) {
            for ((tag, value) in parseTlvs(b)) {
                when (tag) {
                    0xBF2D, 0xA0 -> walk(value)
                    0xE3 -> {
                        val fields = parseTlvs(value).toMap()
                        val rawIccid = fields[0x5A] ?: byteArrayOf()
                        val stByte = fields[0x9F70]?.firstOrNull()?.toInt()?.and(0xFF) ?: 0xFF
                        val clsByte = fields[0x95]?.firstOrNull()?.toInt()?.and(0xFF) ?: 0xFF
                        profiles.add(
                            EsimProfile(
                                iccid = iccidDigits(rawIccid),
                                iccidRaw = bytesToHex(rawIccid),
                                active = stByte == 1,
                                state = when (stByte) {
                                    0 -> "Disabled"
                                    1 -> "Active"
                                    else -> "?"
                                },
                                profileClass = when (clsByte) {
                                    0 -> "Test"
                                    1 -> "Provisioning"
                                    2 -> "Operational"
                                    else -> "?"
                                },
                                provider = decodeText(fields[0x91]),
                                name = decodeText(fields[0x92]),
                                nickname = decodeText(fields[0x90]),
                            )
                        )
                    }
                }
            }
        }
        walk(payload)
        return profiles
    }

    companion object {
        private val ISDR_AIDS = listOf(
            "A0000005591010FFFFFFFF8900000100", // Standard GSMA
            "A0000005591010FFFFFFFF8900050500", // 5ber variant
            "A0000005591010000000008900000300", // eSIM.me variant
        )

        fun parseTlvs(b: ByteArray): List<Pair<Int, ByteArray>> {
            val out = mutableListOf<Pair<Int, ByteArray>>()
            var i = 0
            val n = b.size
            while (i < n) {
                var tag = b[i++].toInt() and 0xFF
                if ((tag and 0x1F) == 0x1F) {
                    if (i >= n) break
                    tag = (tag shl 8) or (b[i++].toInt() and 0xFF)
                }
                if (i >= n) break
                var len = b[i++].toInt() and 0xFF
                if ((len and 0x80) != 0) {
                    val k = len and 0x7F
                    if (i + k > n) break
                    len = 0
                    repeat(k) { len = (len shl 8) or (b[i++].toInt() and 0xFF) }
                }
                val end = (i + len).coerceAtMost(n)
                out.add(tag to b.copyOfRange(i, end))
                i = end
            }
            return out
        }

        fun isComplete(b: ByteArray, expectedTag: Int): Boolean {
            val items = parseTlvs(b)
            if (items.size != 1 || items[0].first != expectedTag) return false
            val headerLen = if (expectedTag > 0xFF) 2 else 1
            if (b.size <= headerLen) return false
            val first = b[headerLen].toInt() and 0xFF
            val lenBytes = if ((first and 0x80) != 0) 1 + (first and 0x7F) else 1
            if (b.size < headerLen + lenBytes) return false
            val declared = if (lenBytes == 1) {
                first
            } else {
                var v = 0
                for (j in 1 until lenBytes) v = (v shl 8) or (b[headerLen + j].toInt() and 0xFF)
                v
            }
            return b.size == headerLen + lenBytes + declared
        }

        fun channelCla(ch: Int): Int = if (ch < 4) (0x80 or (ch and 0x03)) else (0xC0 or ((ch - 4) and 0x0F))

        fun findTag(b: ByteArray, targetTag: Int): ByteArray? {
            for ((t, v) in parseTlvs(b)) {
                if (t == targetTag) return v
                val firstByte = if (t > 0xFF) (t ushr 8) and 0xFF else t and 0xFF
                if ((firstByte and 0x20) != 0) {
                    val nested = findTag(v, targetTag)
                    if (nested != null) return nested
                }
            }
            return null
        }

        fun derLen(n: Int): ByteArray {
            if (n < 0x80) return byteArrayOf(n.toByte())
            val bytes = mutableListOf<Byte>()
            var rem = n
            while (rem > 0) {
                bytes.add(0, (rem and 0xFF).toByte())
                rem = rem ushr 8
            }
            return byteArrayOf((0x80 or bytes.size).toByte()) + bytes.toByteArray()
        }

        fun iccidDigits(raw: ByteArray): String =
            raw.joinToString("") { byte ->
                val v = byte.toInt() and 0xFF
                "%X%X".format(v and 0x0F, (v ushr 4) and 0x0F)
            }.trimEnd('F')

        fun buildEnableApdu(ch: Int, rawIccid: ByteArray, refresh: Int = 0): String {
            val pid = byteArrayOf(0x5A, rawIccid.size.toByte()) + rawIccid
            val a0 = byteArrayOf(0xA0.toByte(), pid.size.toByte()) + pid
            val inner = a0 + byteArrayOf(0x81.toByte(), 0x01, (refresh and 1).toByte())
            val data = byteArrayOf(0xBF.toByte(), 0x31) + derLen(inner.size) + inner
            val apdu = byteArrayOf(channelCla(ch).toByte(), 0xE2.toByte(), 0x91.toByte(), 0x00, data.size.toByte()) + data
            return bytesToHex(apdu)
        }

        fun buildDeleteApdu(ch: Int, rawIccid: ByteArray): String {
            val pid = byteArrayOf(0x5A, rawIccid.size.toByte()) + rawIccid
            val data = byteArrayOf(0xBF.toByte(), 0x33) + derLen(pid.size) + pid
            val apdu = byteArrayOf(channelCla(ch).toByte(), 0xE2.toByte(), 0x91.toByte(), 0x00, data.size.toByte()) + data
            return bytesToHex(apdu)
        }

        private fun decodeText(raw: ByteArray?): String {
            if (raw == null || raw.isEmpty()) return ""
            return String(raw, Charsets.UTF_8).trim()
        }

        private fun bytesToUnsignedLong(raw: ByteArray): Long {
            var v = 0L
            for (b in raw) v = (v shl 8) or (b.toLong() and 0xFFL)
            return v
        }

        fun hexToBytes(hex: String): ByteArray {
            val clean = hex.trim()
            require(clean.length % 2 == 0) { "Hex string must have even length" }
            val out = ByteArray(clean.length / 2)
            for (i in out.indices) {
                out[i] = clean.substring(i * 2, i * 2 + 2).toInt(16).toByte()
            }
            return out
        }

        fun bytesToHex(bytes: ByteArray): String =
            bytes.joinToString("") { "%02X".format(it.toInt() and 0xFF) }
    }
}
