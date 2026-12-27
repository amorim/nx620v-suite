package com.nx620v.suite.data

import com.nx620v.suite.core.RfCalc
import com.nx620v.suite.core.SshBridge

/**
 * Starlink Direct-to-Cell (D2D) Satellite Hunter mode for TP-Link NX620v.
 * Isolates RF to LTE Band 7 / EARFCN 3425 (or custom D2D EARFCN), pauses mobiledog,
 * forces PS-only (AT+CEMODE=0) and IPv4-only Initial Attach APN for fast LEO pass attach.
 */
class StarlinkRepository(
    private val ssh: SshBridge,
    private val modemRepo: ModemRepository,
    private val hardwareRepo: HardwareRepository,
) {
    @Volatile var active: Boolean = false
        private set
    @Volatile var earfcn: Int = 3425
        private set
    @Volatile var plmn: String = "72435"
        private set
    @Volatile var apn: String = "zap.vivo.com.br"
        private set

    fun evaluateStatus(snap: TelemetrySnapshot): StarlinkStatus {
        val serving = snap.serving
        val onEarfcn = serving?.arfcn == earfcn
        val onPlmn = serving?.plmn == plmn
        val detected = active && serving != null && (onEarfcn || onPlmn) && serving.rsrp != null
        val detail = when {
            !active -> "Inactive"
            detected && snap.ipv4.isNotBlank() -> "Satellite linked (${serving.band} PCI ${serving.pci ?: "-"} · IP ${snap.ipv4})"
            detected -> "Satellite detected (${serving.band} PCI ${serving.pci ?: "-"} · waiting IP)"
            else -> "Hunting EARFCN $earfcn (PLMN $plmn)..."
        }
        return StarlinkStatus(
            active = active,
            satelliteDetected = detected,
            earfcn = earfcn,
            plmn = plmn,
            apn = apn,
            detail = detail,
        )
    }

    fun activate(
        earfcn: Int = 3425,
        plmn: String = "72435",
        apn: String = "zap.vivo.com.br",
        pauseMobiledog: Boolean = true,
        forcePlmn: Boolean = false,
    ): String {
        require(earfcn in 0..262143) { "Invalid EARFCN" }
        val cleanPlmn = plmn.trim()
        require(Regex("""^\d{5,6}$""").matches(cleanPlmn)) { "Invalid PLMN (5-6 digits)" }
        val cleanApn = apn.replace(Regex("[^a-zA-Z0-9._-]"), "").trim()
        require(cleanApn.isNotEmpty()) { "APN is required" }

        this.earfcn = earfcn
        this.plmn = cleanPlmn
        this.apn = cleanApn

        if (pauseMobiledog) {
            runCatching { hardwareRepo.controlMobiledog("pause") }
        }
        val bandInfo = RfCalc.earfcnToInfo(earfcn)?.first
            ?: error("Unknown LTE EARFCN: $earfcn")
        val lteBand = bandInfo.band
        val lHex = RfCalc.encodeEpbsehWords(listOf(lteBand), 2)
        val cmds = mutableListOf(
            "AT+ERAT=3",
            """AT+EPBSEH="${RfCalc.DEFAULT_EPBSEH_GSM}","${RfCalc.DEFAULT_EPBSEH_UMTS}","$lHex","${RfCalc.DEFAULT_EPBSEH_NR}"""",
            "AT+CEMODE=0",
            "AT+EMMCHLCK=1,7,0,$earfcn,,3",
        )
        if (forcePlmn) {
            cmds.add("""AT+COPS=1,2,"$cleanPlmn",7""")
        } else {
            cmds.add("AT+COPS=0")
        }
        val cfunIdx = cmds.size
        cmds.add("AT+CFUN=4")
        cmds.add("AT+CFUN=1")
        ssh.atBatch(cmds, mapOf(cfunIdx to 1.5), timeoutMs = 25_000L)
        val apnErr = runCatching { modemRepo.setApnIa(cleanApn, 1) }.exceptionOrNull()?.message
        active = true
        return if (apnErr != null) {
            "Starlink D2D active (B$lteBand EARFCN $earfcn · PLMN $cleanPlmn · APN warning: $apnErr)"
        } else {
            "Starlink D2D active (B$lteBand EARFCN $earfcn · PLMN $cleanPlmn)"
        }
    }

    fun deactivate(): String {
        active = false
        val errors = mutableListOf<String>()
        runCatching { ssh.at("AT+CEMODE=2", timeoutMs = 10_000L) }.onFailure { errors.add("CEMODE: ${it.message}") }
        runCatching { modemRepo.unlockAll() }.onFailure { errors.add("unlockAll: ${it.message}") }
        runCatching { hardwareRepo.controlMobiledog("start") }.onFailure { errors.add("mobiledog: ${it.message}") }
        if (errors.isNotEmpty()) {
            error("Partial Starlink restore: ${errors.joinToString(" | ")}")
        }
        return "Starlink D2D deactivated & normal 5G/4G restored"
    }

    fun fastPdnDial(): String {
        return ssh.runShell(
            "/usr/sbin/mobile_cli data connect 1 2>&1 || /usr/sbin/mobile_cli send_at_cmd 'AT+CGACT=1,1' 2>&1",
            timeoutMs = 12_000L,
        ).trim().ifBlank { "Fast PDN dial dispatched" }
    }
}
