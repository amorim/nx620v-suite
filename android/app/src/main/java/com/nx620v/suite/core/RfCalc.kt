package com.nx620v.suite.core

import kotlin.math.roundToInt

data class LteBandInfo(
    val band: Int,
    val name: String,
    val duplex: String,
    val dlLowMhz: Double,
    val dlEarfcnLow: Int,
    val dlEarfcnHigh: Int,
)

data class UmtsBandInfo(
    val band: Int,
    val name: String,
    val dlOffsetMhz: Double,
    val uarfcnLow: Int,
    val uarfcnHigh: Int,
    val stepMhz: Double = 0.2,
)

data class NrBandInfo(
    val band: Int,
    val name: String,
    val lowMhz: Double,
    val highMhz: Double,
)

data class EpbsehBands(
    val gsmHex: String,
    val umtsHex: String,
    val lteHex: String,
    val nrHex: String,
    val umts: List<Int>,
    val lte: List<Int>,
    val nr: List<Int>,
)

object RfCalc {

    const val DEFAULT_EPBSEH_GSM = "0000009a"
    const val DEFAULT_EPBSEH_UMTS = "00000091"
    const val DEFAULT_EPBSEH_LTE = "880800D5000007A0"
    const val DEFAULT_EPBSEH_NR = "080800D5000001A000003000"

    val SUPPORTED_UMTS_BANDS = listOf(1, 5, 8)
    val SUPPORTED_LTE_BANDS = listOf(1, 3, 5, 7, 8, 20, 28, 32, 38, 40, 41, 42, 43)
    val SUPPORTED_NR_BANDS = listOf(1, 3, 5, 7, 8, 20, 28, 38, 40, 41, 77, 78)

    val LTE_BANDS: List<LteBandInfo> = listOf(
        LteBandInfo(1, "B1 (2100 MHz)", "FDD", 2110.0, 0, 599),
        LteBandInfo(2, "B2 (1900 MHz)", "FDD", 1930.0, 600, 1199),
        LteBandInfo(3, "B3 (1800 MHz)", "FDD", 1805.0, 1200, 1949),
        LteBandInfo(4, "B4 (1700/2100 AWS)", "FDD", 2110.0, 1950, 2399),
        LteBandInfo(5, "B5 (850 MHz)", "FDD", 869.0, 2400, 2649),
        LteBandInfo(7, "B7 (2600 MHz)", "FDD", 2620.0, 2750, 3449),
        LteBandInfo(8, "B8 (900 MHz)", "FDD", 925.0, 3450, 3799),
        LteBandInfo(12, "B12 (700 MHz)", "FDD", 729.0, 5010, 5179),
        LteBandInfo(13, "B13 (700 MHz)", "FDD", 746.0, 5180, 5279),
        LteBandInfo(14, "B14 (700 MHz)", "FDD", 758.0, 5280, 5379),
        LteBandInfo(17, "B17 (700 MHz)", "FDD", 734.0, 5730, 5849),
        LteBandInfo(18, "B18 (800 MHz)", "FDD", 860.0, 5850, 5999),
        LteBandInfo(19, "B19 (800 MHz)", "FDD", 875.0, 6000, 6149),
        LteBandInfo(20, "B20 (800 MHz DD)", "FDD", 791.0, 6150, 6449),
        LteBandInfo(25, "B25 (1900 MHz)", "FDD", 1930.0, 8040, 8689),
        LteBandInfo(26, "B26 (850 MHz)", "FDD", 859.0, 8690, 9039),
        LteBandInfo(28, "B28 (700 MHz APT)", "FDD", 758.0, 9210, 9659),
        LteBandInfo(30, "B30 (2300 MHz)", "FDD", 2350.0, 9770, 9869),
        LteBandInfo(32, "B32 (1500 MHz SDL)", "SDL", 1452.0, 9920, 10359),
        LteBandInfo(34, "B34 (2000 MHz TDD)", "TDD", 2010.0, 36200, 36349),
        LteBandInfo(38, "B38 (2600 MHz TDD)", "TDD", 2570.0, 37750, 38249),
        LteBandInfo(39, "B39 (1900 MHz TDD)", "TDD", 1880.0, 38250, 38649),
        LteBandInfo(40, "B40 (2300 MHz TDD)", "TDD", 2300.0, 38650, 39649),
        LteBandInfo(41, "B41 (2500 MHz TDD)", "TDD", 2496.0, 39650, 41589),
        LteBandInfo(42, "B42 (3500 MHz TDD)", "TDD", 3400.0, 41590, 43589),
        LteBandInfo(43, "B43 (3700 MHz TDD)", "TDD", 3600.0, 43590, 45589),
        LteBandInfo(46, "B46 (5200 MHz LAA)", "TDD", 5150.0, 46790, 54539),
        LteBandInfo(48, "B48 (3500 MHz CBRS)", "TDD", 3550.0, 55240, 56739),
        LteBandInfo(66, "B66 (AWS-3)", "FDD", 2110.0, 66436, 67335),
        LteBandInfo(71, "B71 (600 MHz)", "FDD", 617.0, 68586, 68935),
    )

    val UMTS_BANDS: List<UmtsBandInfo> = listOf(
        UmtsBandInfo(1, "W1 (2100 MHz)", 0.0, 10562, 10838, 0.2),
        UmtsBandInfo(2, "W2 (1900 MHz)", 0.0, 9662, 9938, 0.2),
        UmtsBandInfo(4, "W4 (1700/2100 AWS)", 1805.0, 1537, 1738, 0.2),
        UmtsBandInfo(5, "W5 (850 MHz)", 0.0, 4357, 4458, 0.2),
        UmtsBandInfo(8, "W8 (900 MHz)", 340.0, 2937, 3088, 0.2),
    )

    val NR_BANDS: List<NrBandInfo> = listOf(
        NrBandInfo(1, "n1 (2100 MHz)", 2110.0, 2170.0),
        NrBandInfo(2, "n2 (1900 MHz)", 1930.0, 1990.0),
        NrBandInfo(3, "n3 (1800 MHz)", 1805.0, 1880.0),
        NrBandInfo(5, "n5 (850 MHz)", 869.0, 894.0),
        NrBandInfo(7, "n7 (2600 MHz)", 2620.0, 2690.0),
        NrBandInfo(8, "n8 (900 MHz)", 925.0, 960.0),
        NrBandInfo(12, "n12 (700 MHz)", 729.0, 746.0),
        NrBandInfo(13, "n13 (700 MHz)", 746.0, 756.0),
        NrBandInfo(14, "n14 (700 MHz)", 758.0, 768.0),
        NrBandInfo(18, "n18 (800 MHz)", 860.0, 875.0),
        NrBandInfo(20, "n20 (800 MHz)", 791.0, 821.0),
        NrBandInfo(25, "n25 (1900 MHz)", 1930.0, 1995.0),
        NrBandInfo(26, "n26 (850 MHz)", 859.0, 894.0),
        NrBandInfo(28, "n28 (700 MHz)", 758.0, 803.0),
        NrBandInfo(30, "n30 (2300 MHz)", 2350.0, 2360.0),
        NrBandInfo(38, "n38 (2600 MHz TDD)", 2570.0, 2620.0),
        NrBandInfo(40, "n40 (2300 MHz TDD)", 2300.0, 2400.0),
        NrBandInfo(41, "n41 (2500 MHz TDD)", 2496.0, 2690.0),
        NrBandInfo(48, "n48 (3500 MHz CBRS)", 3550.0, 3700.0),
        NrBandInfo(66, "n66 (AWS-3)", 2110.0, 2200.0),
        NrBandInfo(71, "n71 (600 MHz)", 617.0, 652.0),
        NrBandInfo(77, "n77 (3300-4200 MHz)", 3300.0, 4200.0),
        NrBandInfo(78, "n78 (3300-3800 MHz)", 3300.0, 3800.0),
        NrBandInfo(79, "n79 (4400-5000 MHz)", 4400.0, 5000.0),
        NrBandInfo(257, "n257 (28 GHz mmWave)", 26500.0, 29500.0),
        NrBandInfo(258, "n258 (26 GHz mmWave)", 24250.0, 27500.0),
        NrBandInfo(260, "n260 (39 GHz mmWave)", 37000.0, 40000.0),
        NrBandInfo(261, "n261 (28 GHz mmWave)", 27500.0, 28350.0),
    )

    private val PLMN_OPERATORS: Map<String, String> = mapOf(
        "72402" to "TIM",
        "72403" to "TIM",
        "72404" to "TIM",
        "72405" to "Claro",
        "72406" to "Vivo",
        "72410" to "Vivo",
        "72411" to "Vivo",
        "72415" to "Sercomtel",
        "72416" to "Oi",
        "72417" to "Surf",
        "72423" to "Vivo",
        "72431" to "Oi",
        "72432" to "Algar",
        "72433" to "Algar",
        "72434" to "Algar",
        "72435" to "Vivo Starlink (D2D)",
        "72439" to "Nextel / Claro",
        "72454" to "Brisanet",
        "72499" to "Unifique",
    )

    fun earfcnToInfo(earfcn: Int): Pair<LteBandInfo, Double>? {
        if (earfcn < 0) return null
        for (b in LTE_BANDS) {
            if (earfcn in b.dlEarfcnLow..b.dlEarfcnHigh) {
                val freq = ((b.dlLowMhz + 0.1 * (earfcn - b.dlEarfcnLow)) * 100.0).roundToInt() / 100.0
                return b to freq
            }
        }
        return null
    }

    fun uarfcnToInfo(uarfcn: Int): Pair<UmtsBandInfo, Double>? {
        if (uarfcn < 0) return null
        if (uarfcn in 1007..1087) {
            val freq = ((670.0 + 0.2 * uarfcn) * 100.0).roundToInt() / 100.0
            return UMTS_BANDS.first { it.band == 5 } to freq
        }
        for (b in UMTS_BANDS) {
            if (uarfcn in b.uarfcnLow..b.uarfcnHigh) {
                val freq = ((b.dlOffsetMhz + b.stepMhz * uarfcn) * 100.0).roundToInt() / 100.0
                return b to freq
            }
        }
        return null
    }

    fun nrarfcnToFreqMhz(nrarfcn: Int): Double? = when (nrarfcn) {
        in 0..599999 -> ((0.005 * nrarfcn) * 1000.0).roundToInt() / 1000.0
        in 600000..2016666 -> ((3000.0 + 0.015 * (nrarfcn - 600000)) * 1000.0).roundToInt() / 1000.0
        in 2016667..3279165 -> ((24250.08 + 0.06 * (nrarfcn - 2016667)) * 1000.0).roundToInt() / 1000.0
        else -> null
    }

    fun nrarfcnToBands(nrarfcn: Int): Pair<Double?, List<String>> {
        val freq = nrarfcnToFreqMhz(nrarfcn) ?: return null to emptyList()
        val matches = NR_BANDS.filter { freq in it.lowMhz..it.highMhz }.map { "n${it.band}" }
        return freq to matches
    }

    fun encodeEpbsehWords(bands: Iterable<Int>, numWords: Int): String {
        val words = LongArray(numWords)
        for (b in bands) {
            require(b in 1..(numWords * 32)) { "Band $b out of range (1..${numWords * 32})" }
            val idx = (b - 1) / 32
            val bit = (b - 1) % 32
            words[idx] = words[idx] or (1L shl bit)
        }
        return words.joinToString("") { "%08X".format(java.util.Locale.US, it) }
    }

    fun decodeEpbsehWords(hexStr: String): List<Int> {
        val s = hexStr.trim().trim('"')
        if (s.isEmpty() || s.length % 8 != 0) return emptyList()
        val out = mutableListOf<Int>()
        for (wordIdx in 0 until s.length / 8) {
            val valWord = s.substring(wordIdx * 8, (wordIdx + 1) * 8).toLongOrNull(16) ?: return emptyList()
            for (bit in 0 until 32) {
                if ((valWord and (1L shl bit)) != 0L) {
                    out.add(wordIdx * 32 + bit + 1)
                }
            }
        }
        return out
    }

    fun decodeEpbsehResponse(raw: String): EpbsehBands? {
        val line = raw.replace("\r", "").lineSequence().map { it.trim() }.firstOrNull { it.startsWith("+EPBSEH:") } ?: return null
        val parts = line.substringAfter("+EPBSEH:").split(",").map { it.trim().trim('"') }
        if (parts.size < 4) return null
        return EpbsehBands(
            gsmHex = parts[0],
            umtsHex = parts[1],
            lteHex = parts[2],
            nrHex = parts[3],
            umts = decodeEpbsehWords(parts[1]),
            lte = decodeEpbsehWords(parts[2]),
            nr = decodeEpbsehWords(parts[3]),
        )
    }

    fun formatPlmn(mcc: String, mnc: String): String {
        val mccS = mcc.trim()
        val mncS = mnc.trim()
        if (mccS.isEmpty() || mncS.isEmpty() || !mccS.all { it.isDigit() } || !mncS.all { it.isDigit() }) return ""
        val mncNorm = if (mncS.length < 2) mncS.padStart(2, '0') else mncS
        return "$mccS$mncNorm"
    }

    fun plmnToOperator(mcc: String, mnc: String): String {
        val code = formatPlmn(mcc, mnc)
        return PLMN_OPERATORS[code] ?: code.ifEmpty { "-" }
    }

    fun parseCellIdToEnb(cellIdHex: String, rat: Int): Pair<Long?, Int?> {
        val s = cellIdHex.trim().trim('"')
        if (s.isEmpty() || s.uppercase().all { it == 'F' || it == '0' }) return null to null
        val value = s.toLongOrNull(16) ?: s.toLongOrNull() ?: return null to null
        if (value <= 0L) return null to null
        return when (rat) {
            7, 9, 14 -> (value shr 8) to (value and 0xFFL).toInt()
            13 -> if (value > 0xFFFFFFFL) (value shr 12) to (value and 0xFFFL).toInt() else (value shr 8) to (value and 0xFFL).toInt()
            8, 10, 11, 12 -> (value shr 12) to (value and 0xFFFL).toInt()
            2, 4, 5, 6 -> if (value > 0xFFFFL) (value shr 16) to (value and 0xFFFFL).toInt() else value to null
            else -> value to null
        }
    }
}
