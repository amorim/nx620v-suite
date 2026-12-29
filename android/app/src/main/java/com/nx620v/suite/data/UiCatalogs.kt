package com.nx620v.suite.data

import java.util.Locale

/**
 * Lightweight UI-only static catalogs and pure display helpers used by the thin-client screens.
 * All router/modem execution and parsing runs exclusively inside `nx-router` on the NX620v.
 */
object UiCatalogs {
    val VALID_160_CHANNELS: Set<Int> = setOf(36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128)

    val RF_PERF_BLOCK_KEYS: List<String> = listOf(
        "srs",
        "ca_endc",
        "ul_ca_4g",
        "lte_2d1u",
        "qam",
        "rohc",
        "plmn_ca_filters",
    )

    val EDMFAPP_MOD_NAMES: Map<Int, String> = mapOf(
        0 to "BPSK",
        1 to "QPSK",
        2 to "16QAM",
        3 to "64QAM",
        4 to "256QAM",
    )

    val SAFE_AT_PRESETS: List<String> = listOf(
        "ATI",
        "AT+ECELL",
        "AT+EPBSEH?",
        "AT+ERAT?",
        "AT+E5GOPT?",
        "AT+EMMCHLCK?",
        "AT+CSCON?",
        "AT+CGDCONT?",
        """AT+QNWCFG="lte_rsrp"""",
        """AT+QNWCFG="nr5g_ssb_rsrp"""",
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

    val NETLOAD_SERVERS: List<NetloadServer> = listOf(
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

    fun findNetloadServer(code: String?): NetloadServer {
        val q = (code ?: "sao").trim().lowercase(Locale.US)
        return NETLOAD_SERVERS.firstOrNull { it.code == q } ?: NETLOAD_SERVERS.first()
    }
}
