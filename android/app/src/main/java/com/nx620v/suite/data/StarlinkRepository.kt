package com.nx620v.suite.data

import com.nx620v.suite.core.RfCalc
import com.nx620v.suite.core.SshBridge
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * Starlink Direct-to-Cell (D2D) Satellite Hunter + Turbo Attach for TP-Link NX620v.
 * Parity with Web backend:
 * 1. Pauses mobiledog (SIGSTOP) to prevent watchdog reboots between LEO passes.
 * 2. Disables IMS/VoLTE and forces roaming enabled (`mobile_cli set_roam_switch 1`).
 * 3. Configures IPv4-only Initial Attach APN BEFORE cycling RF (`CFUN=4->1`).
 * 4. Isolates RF to LTE-only + derived LTE band + EARFCN without PCI (`mode=3`) + `AT+CEMODE=0`.
 * 5. Triggers Fast PDN via real `ubus call modem_pdn start` and sends light RRC keepalive.
 * 6. Tracks LEO pass history (duration, PCIs, peak RSRP/SINR, IPv4, attach time) and restores IMS/APN on exit.
 */
class StarlinkRepository(
    private val ssh: SshBridge,
    private val modemRepo: ModemRepository,
    private val hardwareRepo: HardwareRepository,
) {
    private val stateLock = Any()

    @Volatile var active: Boolean = false
        private set
    @Volatile var earfcn: Int = 3425
        private set
    @Volatile var plmn: String = "72435"
        private set
    @Volatile var apn: String = "zap.vivo.com.br"
        private set
    @Volatile var ipv4Only: Boolean = true
        private set
    @Volatile var fastPdn: Boolean = true
        private set
    @Volatile var pauseMobiledog: Boolean = true
        private set
    @Volatile var forcePlmn: Boolean = false
        private set
    @Volatile var keepalive: Boolean = true
        private set

    @Volatile
    private var prevCemode: Int = 2
    @Volatile
    private var apnChangedForStarlink: Boolean = false
    private val opLock = Any()
    private var lastFastPdnMs: Long = 0L
    private var lastKeepaliveMs: Long = 0L
    private val actionsLog = ArrayDeque<String>(40)
    private val passes = mutableListOf<StarlinkPassRecord>()
    private var activePass: StarlinkPassRecord? = null
    private var nextPassId: Int = 1

    fun reset() {
        synchronized(stateLock) {
            active = false
            apnChangedForStarlink = false
            prevCemode = 2
            lastFastPdnMs = 0L
            lastKeepaliveMs = 0L
            activePass = null
            passes.clear()
            actionsLog.clear()
            nextPassId = 1
        }
    }

    private fun logAction(msg: String) {
        val ts = SimpleDateFormat("HH:mm:ss", Locale.getDefault()).format(Date())
        synchronized(stateLock) {
            if (actionsLog.size >= 40) actionsLog.removeFirst()
            actionsLog.addLast("[$ts] $msg")
        }
    }

    fun evaluateAndTick(snap: TelemetrySnapshot): StarlinkStatus {
        var shouldTriggerFastPdn = false
        var shouldSendKeepalive = false
        val nowMs = System.currentTimeMillis()
        val wanIf = snap.wanIface.ifBlank { "ccmni2" }

        val status = synchronized(stateLock) {
            // Do NOT auto-set active=true on EARFCN lock alone: terrestrial Vivo B7 also uses EARFCN 3425.
            val serving = snap.serving
            val reg4gOk = snap.reg4g == 1 || snap.reg4g == 5
            val lockIsTarget = active && snap.lock.enabled && snap.lock.earfcn == earfcn
            val isServingSat = serving != null && (serving.rat == 7 || serving.rat == 13) && if (active) {
                serving.arfcn == earfcn || (plmn.isNotBlank() && serving.plmn == plmn)
            } else {
                plmn.isNotBlank() && serving.plmn == plmn
            }

            val detected = isServingSat || (lockIsTarget && reg4gOk)
            val hasIp = detected && snap.ipv4.isNotBlank()

            if (detected) {
                val pci = serving?.pci
                val rsrp = serving?.rsrp
                val sinr = serving?.sinr
                val cur = activePass
                if (cur == null) {
                    val rec = StarlinkPassRecord(
                        id = nextPassId++,
                        startedAtMs = nowMs,
                        earfcn = earfcn,
                        plmn = serving?.plmn?.ifBlank { plmn } ?: plmn,
                        pcis = listOfNotNull(pci),
                        bestRsrp = rsrp,
                        bestSinr = sinr,
                        ipv4 = snap.ipv4,
                        attachMs = if (snap.ipv4.isNotBlank()) 0L else null,
                    )
                    activePass = rec
                    passes.add(0, rec)
                    if (passes.size > 30) passes.removeAt(passes.lastIndex)
                    logAction("SATÉLITE DETECTADO! Passagem #${rec.id} · PCI ${pci ?: "-"} · RSRP ${rsrp?.toInt() ?: "-"} dBm")
                } else {
                    val updatedPcis = if (pci != null && pci !in cur.pcis) {
                        logAction("Handover LEO -> novo PCI $pci (Passagem #${cur.id})")
                        cur.pcis + pci
                    } else cur.pcis
                    val updatedBestRsrp = when {
                        rsrp == null -> cur.bestRsrp
                        cur.bestRsrp == null || rsrp > cur.bestRsrp -> rsrp
                        else -> cur.bestRsrp
                    }
                    val updatedBestSinr = when {
                        sinr == null -> cur.bestSinr
                        cur.bestSinr == null || sinr > cur.bestSinr -> sinr
                        else -> cur.bestSinr
                    }
                    val updatedAttachMs = if (cur.attachMs == null && snap.ipv4.isNotBlank()) {
                        (nowMs - cur.startedAtMs).coerceAtLeast(0L)
                    } else cur.attachMs
                    val updated = cur.copy(
                        pcis = updatedPcis,
                        bestRsrp = updatedBestRsrp,
                        bestSinr = updatedBestSinr,
                        ipv4 = snap.ipv4.ifBlank { cur.ipv4 },
                        attachMs = updatedAttachMs,
                    )
                    activePass = updated
                    val idx = passes.indexOfFirst { it.id == updated.id }
                    if (idx >= 0) passes[idx] = updated
                }

                if (active && fastPdn && reg4gOk && snap.ipv4.isBlank() && (nowMs - lastFastPdnMs) > 5_000L) {
                    lastFastPdnMs = nowMs
                    shouldTriggerFastPdn = true
                }
                if (active && keepalive && snap.ipv4.isNotBlank() && (nowMs - lastKeepaliveMs) > 10_000L) {
                    lastKeepaliveMs = nowMs
                    shouldSendKeepalive = true
                }
            } else {
                closeActivePassLocked(nowMs)
            }

            val detail = when {
                !active && !detected -> "Inativo"
                hasIp -> "Satélite com IP (${serving?.band ?: "B7"} · PCI ${serving?.pci ?: "-"} · ${snap.ipv4})"
                detected -> "Satélite detectado (${serving?.band ?: "B7"} · PCI ${serving?.pci ?: "-"} · aguardando IP)"
                else -> "Caçando EARFCN $earfcn (PLMN $plmn)…"
            }
            StarlinkStatus(
                active = active,
                satelliteDetected = detected,
                satelliteHasIp = hasIp,
                earfcn = earfcn,
                plmn = plmn,
                apn = apn,
                ipv4Only = ipv4Only,
                fastPdn = fastPdn,
                pauseMobiledog = pauseMobiledog,
                forcePlmn = forcePlmn,
                keepalive = keepalive,
                detail = detail,
                actionsLog = actionsLog.toList(),
                passes = passes.toList(),
            )
        }

        if (shouldTriggerFastPdn) {
            runCatching { fastPdnDial() }
                .onSuccess { logAction("[Turbo PDN] Disparado: ${it.take(80)}") }
                .onFailure { logAction("[Turbo PDN erro] ${it.message}") }
        }
        if (shouldSendKeepalive && Regex("""^[A-Za-z0-9_.-]{1,32}$""").matches(wanIf)) {
            runCatching {
                ssh.runShell("ping -c 1 -W 2 -I ${SshBridge.shellQuote(wanIf)} 1.1.1.1 >/dev/null 2>&1 || true", timeoutMs = 4_000L)
            }
        }
        return status
    }

    private fun closeActivePassLocked(nowMs: Long) {
        val cur = activePass ?: return
        val closed = cur.copy(endedAtMs = nowMs)
        val idx = passes.indexOfFirst { it.id == closed.id }
        if (idx >= 0) passes[idx] = closed
        activePass = null
        val durSec = ((nowMs - closed.startedAtMs) / 1000L).coerceAtLeast(1L)
        logAction("Passagem #${closed.id} encerrada (${durSec}s · PCIs ${closed.pcis} · IP ${closed.ipv4.ifBlank { "não" }})")
    }

    fun activate(
        earfcn: Int = 3425,
        plmn: String = "72435",
        apn: String = "zap.vivo.com.br",
        ipv4Only: Boolean = true,
        fastPdn: Boolean = true,
        pauseMobiledog: Boolean = true,
        forcePlmn: Boolean = false,
        keepalive: Boolean = true,
    ): String = synchronized(opLock) {
        require(earfcn in 0..262143) { "EARFCN inválido (0-262143)" }
        val cleanPlmn = plmn.trim()
        require(Regex("""^\d{5,6}$""").matches(cleanPlmn)) { "PLMN inválido (5-6 dígitos)" }
        val cleanApn = apn.replace(Regex("[^a-zA-Z0-9._-]"), "").trim()
        require(cleanApn.isNotEmpty()) { "APN obrigatória" }
        // Validate EARFCN BEFORE making any modem/daemon side effects!
        val bandInfo = RfCalc.earfcnToInfo(earfcn)?.first
            ?: error("EARFCN LTE desconhecido: $earfcn")
        val lteBand = bandInfo.band
        val lHex = RfCalc.encodeEpbsehWords(listOf(lteBand), 2)

        synchronized(stateLock) {
            this.earfcn = earfcn
            this.plmn = cleanPlmn
            this.apn = cleanApn
            this.ipv4Only = ipv4Only
            this.fastPdn = fastPdn
            this.pauseMobiledog = pauseMobiledog
            this.forcePlmn = forcePlmn
            this.keepalive = keepalive
        }

        // Save previous CEMODE for clean restore
        runCatching {
            val cmRaw = ssh.at("AT+CEMODE?", retry = true)
            Regex("""\+CEMODE:\s*(\d+)""").find(cmRaw)?.groupValues?.get(1)?.toIntOrNull()?.let { prevCemode = it }
        }

        // 1. Pause mobiledog to avoid watchdog reboots without signal
        if (pauseMobiledog) {
            runCatching { hardwareRepo.controlMobiledog("pause") }
            logAction("mobiledog pausado (SIGSTOP)")
        }

        // 2. Disable IMS/VoLTE and enable Roaming (essential for 72435 D2D roaming)
        runCatching { ssh.at("AT+EIMSCFG=0,0,0,0,0,0", timeoutMs = 8_000L) }
        runCatching { ssh.runShell("/usr/sbin/mobile_cli set_roam_switch 1 2>&1 || true", timeoutMs = 6_000L) }
        logAction("IMS OFF + Roaming ON")

        // 3. Configure IPv4-only Initial Attach APN BEFORE RF cycle so IP attaches immediately
        var apnWarn: String? = null
        if (ipv4Only) {
            apnWarn = runCatching { modemRepo.setApnIa(cleanApn, 1) }.exceptionOrNull()?.message
            if (apnWarn == null) apnChangedForStarlink = true
            logAction(if (apnWarn == null) "IA APN IPv4-only configurado: $cleanApn" else "Aviso IA APN: $apnWarn")
        }

        // 4. Isolate band + EARFCN (no PCI, mode 3), CEMODE=0, PLMN, CFUN 4->1
        val cmds = mutableListOf(
            "AT+ERAT=3",
            """AT+EPBSEH="${RfCalc.DEFAULT_EPBSEH_GSM}","${RfCalc.DEFAULT_EPBSEH_UMTS}","$lHex","${RfCalc.DEFAULT_EPBSEH_NR}"""",
            "AT+CEMODE=0",
            "AT+EMMCHLCK=1,7,0,$earfcn,,3",
            if (forcePlmn) """AT+COPS=1,2,"$cleanPlmn",7""" else "AT+COPS=0",
        )
        val cfunIdx = cmds.size
        cmds.add("AT+CFUN=4")
        cmds.add("AT+CFUN=1")
        val outs = ssh.atBatch(cmds, mapOf(cfunIdx to 1.5), timeoutMs = 25_000L)
        val badCmd = outs.firstOrNull { o ->
            val u = o.uppercase(Locale.US)
            u.isBlank() || ("ERROR" in u && "OK" !in u)
        }
        if (badCmd != null) {
            error("Modem rejeitou ativação Starlink D2D: ${badCmd.ifBlank { "sem resposta" }}")
        }

        synchronized(stateLock) { active = true }
        logAction("Turbo Attach armado: B$lteBand EARFCN $earfcn (sem PCI) · PLMN $cleanPlmn")
        return@synchronized if (apnWarn != null) {
            "Starlink D2D ativo (B$lteBand EARFCN $earfcn · aviso APN: $apnWarn)"
        } else {
            "Starlink D2D ativo (B$lteBand EARFCN $earfcn · PLMN $cleanPlmn)"
        }
    }

    fun deactivate(): String = synchronized(opLock) {
        val wasApnChanged: Boolean
        val curApn: String
        synchronized(stateLock) {
            closeActivePassLocked(System.currentTimeMillis())
            wasApnChanged = apnChangedForStarlink
            curApn = apn
            active = false
            apnChangedForStarlink = false
        }
        val errors = mutableListOf<String>()
        val restoreCemode = if (prevCemode in 0..3) prevCemode else 2
        runCatching { ssh.at("AT+CEMODE=$restoreCemode", timeoutMs = 10_000L) }.onFailure { errors.add("CEMODE: ${it.message}") }
        runCatching { ssh.at("AT+EIMSCFG=1,0,0,0,1,0", timeoutMs = 10_000L) }.onFailure { errors.add("IMS: ${it.message}") }
        if (wasApnChanged) {
            runCatching { modemRepo.setApnIa(curApn, 3) }.onFailure { errors.add("IA APN: ${it.message}") }
        }
        runCatching { hardwareRepo.controlMobiledog("resume") }
        runCatching { hardwareRepo.controlMobiledog("start") }.onFailure { errors.add("mobiledog: ${it.message}") }
        runCatching { modemRepo.unlockAll() }.onFailure { errors.add("unlockAll: ${it.message}") }
        logAction("Rede normal restaurada (CEMODE=$restoreCemode, IMS ON, bandas padrão)")
        if (errors.isNotEmpty()) {
            error("Restauração parcial: ${errors.joinToString(" | ")}")
        }
        return@synchronized "Starlink D2D desativado e rede 5G/4G restaurada"
    }

    fun fastPdnDial(): String {
        val safeApn = apn.replace(Regex("[^a-zA-Z0-9._-]"), "").ifBlank { "zap.vivo.com.br" }
        val ipType = if (ipv4Only) 1 else 3
        val payload = """{"apn":"$safeApn","pincode":"","user":"","password":"","auth_type":0,"ip_type":$ipType}"""
        val out = ssh.runShell(
            "/bin/ubus call modem_pdn start ${SshBridge.shellQuote(payload)} 2>&1",
            timeoutMs = 12_000L,
        ).trim()
        logAction("Fast PDN ubus ($safeApn, ip_type=$ipType): ${out.ifBlank { "OK" }.take(80)}")
        return out.ifBlank { "Fast PDN disparado via ubus" }
    }
}
