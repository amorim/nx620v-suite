package com.nx620v.suite.ui

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.nx620v.suite.core.LocalNetworkPermission
import com.nx620v.suite.core.RouterConfig
import com.nx620v.suite.core.SettingsStore
import com.nx620v.suite.core.SshBridge
import com.nx620v.suite.core.TPLinkGdprClient
import com.nx620v.suite.data.BandScanEntry
import com.nx620v.suite.data.EngineeringRepository
import com.nx620v.suite.data.EsimInfo
import com.nx620v.suite.data.EsimRepository
import com.nx620v.suite.data.HardwareOverview
import com.nx620v.suite.data.HardwareRepository
import com.nx620v.suite.data.LanClientInfo
import com.nx620v.suite.data.ModDistribution
import com.nx620v.suite.data.ModemRepository
import com.nx620v.suite.data.OoklaServer
import com.nx620v.suite.data.OoklaStatus
import com.nx620v.suite.data.RankDistribution
import com.nx620v.suite.data.RfModRankSample
import com.nx620v.suite.data.SignalSample
import com.nx620v.suite.data.SimInfo
import com.nx620v.suite.data.SpeedtestHistoryItem
import com.nx620v.suite.data.SpeedtestLiveState
import com.nx620v.suite.data.SpeedtestRepository
import com.nx620v.suite.data.StarlinkRepository
import com.nx620v.suite.data.StarlinkStatus
import com.nx620v.suite.data.TelemetrySnapshot
import com.nx620v.suite.data.WifiFullState
import com.nx620v.suite.data.WifiRepository
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.util.Locale
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong

enum class Destination(val label: String) {
    OVERVIEW("Overview"),
    RADIO("Radio"),
    ANTENNA("Antenna & MIMO"),
    HARDWARE("Hardware"),
    WIFI("Wi-Fi"),
    SPEEDTEST("Speedtest"),
    STARLINK("Starlink D2D"),
    ESIM("eSIM"),
    COMMS("Comms"),
    ENGINEERING("Engineering"),
}

data class AppUiState(
    val config: RouterConfig = RouterConfig(),
    val destination: Destination = Destination.OVERVIEW,
    val connected: Boolean = false,
    val localNetworkGranted: Boolean = true,
    val pollingPaused: Boolean = false,
    val busy: Boolean = false,
    val connectionError: String? = null,
    val showSettingsDialog: Boolean = false,
    val detectedGateway: String? = null,
    val snackbarMessage: String? = null,
    val telemetry: TelemetrySnapshot = TelemetrySnapshot(),
    val signalHistory: List<SignalSample> = emptyList(),
    val modRankHistory: List<RfModRankSample> = emptyList(),
    val rankDistribution: RankDistribution = RankDistribution(),
    val dlModDistribution: ModDistribution = ModDistribution(),
    val ulModDistribution: ModDistribution = ModDistribution(),
    val hardware: HardwareOverview = HardwareOverview(),
    val lanClients: List<LanClientInfo> = emptyList(),
    val diagOutput: String = "",
    val wifi: WifiFullState = WifiFullState(),
    val siteSurveyOutput: String = "",
    val bandScanResults: List<BandScanEntry> = emptyList(),
    val bandScanProgress: String = "",
    val starlink: StarlinkStatus = StarlinkStatus(),
    val esim: EsimInfo? = null,
    val ooklaStatus: OoklaStatus = OoklaStatus(),
    val ooklaServers: List<OoklaServer> = emptyList(),
    val selectedOoklaServerId: Int? = null,
    val speedtest: SpeedtestLiveState = SpeedtestLiveState(),
    val speedtestHistory: List<SpeedtestHistoryItem> = emptyList(),
    val smsOutput: String = "",
    val ussdOutput: String = "",
    val simInfo: SimInfo? = null,
    val atOutput: String = "",
    val shellOutput: String = "",
    val logsOutput: String = "",
    val tr181Output: String = "",
)

class MainViewModel(app: Application) : AndroidViewModel(app) {

    private val settingsStore = SettingsStore(app)
    private val api = TPLinkGdprClient()
    private val ssh = SshBridge(api)
    private val modemRepo = ModemRepository(ssh, api)
    private val hardwareRepo = HardwareRepository(ssh, api)
    private val wifiRepo = WifiRepository(ssh, api)
    private val esimRepo = EsimRepository(ssh)
    private val speedtestRepo = SpeedtestRepository(app, ssh)
    private val engRepo = EngineeringRepository(ssh, api)
    private val starlinkRepo = StarlinkRepository(ssh, modemRepo, hardwareRepo)

    private val _state = MutableStateFlow(AppUiState())
    val state: StateFlow<AppUiState> = _state.asStateFlow()

    private var pollJob: Job? = null
    private var wifi160PollJob: Job? = null
    private var lastRecordedAtMs: Long = 0L
    private val exclusiveOpCount = AtomicInteger(0)
    private val busyCount = AtomicInteger(0)
    private val pollMutex = Mutex()
    private val speedtestRunId = AtomicLong(0L)
    private val speedtestCancelledRunId = AtomicLong(-1L)

    private val isExclusiveOp: Boolean get() = exclusiveOpCount.get() > 0

    private fun beginBusy() {
        busyCount.incrementAndGet()
        _state.update { it.copy(busy = true) }
    }

    private fun endBusy() {
        val rem = busyCount.decrementAndGet().let { if (it <= 0) { busyCount.set(0); 0 } else it }
        _state.update { it.copy(busy = rem > 0) }
    }

    private suspend fun <T> runCatchingNonCancel(block: suspend () -> T): Result<T> = try {
        Result.success(block())
    } catch (ce: CancellationException) {
        throw ce
    } catch (t: Throwable) {
        Result.failure(t)
    }

    init {
        val cfg = settingsStore.load()
        val gw = settingsStore.detectWifiGateway()
        val hasLocalNetwork = LocalNetworkPermission.isGranted(app)
        val savedHist = settingsStore.loadSpeedtestHistory()
        applyConfigInternal(cfg)
        _state.update {
            it.copy(
                config = cfg,
                detectedGateway = gw,
                localNetworkGranted = hasLocalNetwork,
                showSettingsDialog = cfg.password.isBlank(),
                speedtestHistory = savedHist,
            )
        }
        if (cfg.password.isNotBlank() && hasLocalNetwork) {
            startPolling()
        }
    }

    private fun hasLocalNetworkAccess(): Boolean {
        val granted = LocalNetworkPermission.isGranted(getApplication())
        if (!granted && _state.value.localNetworkGranted) {
            pollJob?.cancel()
            _state.update {
                it.copy(
                    localNetworkGranted = false,
                    connected = false,
                )
            }
        }
        return granted
    }

    fun onLocalNetworkPermissionChanged(granted: Boolean) {
        val wasGranted = _state.value.localNetworkGranted
        val gw = settingsStore.detectWifiGateway()
        _state.update {
            it.copy(
                localNetworkGranted = granted,
                detectedGateway = gw ?: it.detectedGateway,
                connected = if (granted) it.connected else false,
                connectionError = if (granted && !wasGranted) null else it.connectionError,
            )
        }
        if (granted) {
            val cur = _state.value
            if ((!wasGranted || pollJob?.isActive != true) && cur.config.password.isNotBlank() && !cur.pollingPaused) {
                startPolling()
                when (cur.destination) {
                    Destination.HARDWARE -> refreshHardware()
                    Destination.WIFI -> refreshWifi()
                    Destination.SPEEDTEST -> checkOoklaStatus()
                    Destination.COMMS -> if (cur.simInfo == null) loadSimInfo()
                    else -> Unit
                }
            }
        } else {
            pollJob?.cancel()
        }
    }

    private fun applyConfigInternal(cfg: RouterConfig) {
        api.configure(cfg.host, cfg.password, cfg.username)
        ssh.configure(cfg.host, cfg.password, cfg.username, cfg.sshPort)
    }

    fun selectDestination(dest: Destination) {
        _state.update { it.copy(destination = dest) }
        if (!hasLocalNetworkAccess()) return
        when (dest) {
            Destination.ANTENNA -> refreshTelemetryNow(includeExtraRf = true)
            Destination.HARDWARE -> refreshHardware()
            Destination.WIFI -> refreshWifi()
            Destination.ESIM -> if (_state.value.esim == null) loadEsim()
            Destination.SPEEDTEST -> checkOoklaStatus()
            Destination.COMMS -> if (_state.value.simInfo == null) loadSimInfo()
            else -> Unit
        }
    }

    fun openSettings(open: Boolean) {
        _state.update {
            it.copy(
                showSettingsDialog = open,
                detectedGateway = if (open) settingsStore.detectWifiGateway() else it.detectedGateway,
            )
        }
    }

    fun clearSnackbar() {
        _state.update { it.copy(snackbarMessage = null) }
    }

    fun saveConfigAndConnect(cfg: RouterConfig) {
        val prev = _state.value.config
        val cleanCfg = cfg.copy(
            host = TPLinkGdprClient.sanitizeHost(cfg.host).ifEmpty { settingsStore.detectWifiGateway() ?: "192.168.1.1" },
            username = cfg.username.trim().ifEmpty { "admin" },
            sshPort = cfg.sshPort.coerceIn(1, 65535),
        )
        settingsStore.save(cleanCfg)
        pollJob?.cancel()
        wifi160PollJob?.cancel()
        val endpointChanged = prev.host != cleanCfg.host || prev.sshPort != cleanCfg.sshPort || prev.username != cleanCfg.username
        val hasLocalNetwork = LocalNetworkPermission.isGranted(getApplication())
        if (endpointChanged) {
            lastRecordedAtMs = 0L
        }
        _state.update {
            val base = if (endpointChanged) {
                it.copy(
                    connected = false,
                    telemetry = TelemetrySnapshot(),
                    signalHistory = emptyList(),
                    modRankHistory = emptyList(),
                    rankDistribution = RankDistribution(),
                    dlModDistribution = ModDistribution(),
                    ulModDistribution = ModDistribution(),
                    hardware = HardwareOverview(),
                    lanClients = emptyList(),
                    diagOutput = "",
                    wifi = WifiFullState(),
                    siteSurveyOutput = "",
                    esim = null,
                    ooklaStatus = OoklaStatus(),
                    ooklaServers = emptyList(),
                    selectedOoklaServerId = null,
                    bandScanResults = emptyList(),
                    bandScanProgress = "",
                    starlink = StarlinkStatus(),
                    simInfo = null,
                    smsOutput = "",
                    ussdOutput = "",
                    atOutput = "",
                    shellOutput = "",
                    logsOutput = "",
                    tr181Output = "",
                )
            } else it
            base.copy(
                config = cleanCfg,
                localNetworkGranted = hasLocalNetwork,
                showSettingsDialog = false,
                connectionError = null,
                pollingPaused = false,
            )
        }
        beginBusy()
        viewModelScope.launch {
            try {
                withContext(Dispatchers.IO) {
                    if (endpointChanged) {
                        modemRepo.resetCache()
                        hardwareRepo.resetCache()
                    }
                    applyConfigInternal(cleanCfg)
                }
            } finally {
                endBusy()
            }
            if (hasLocalNetwork) {
                startPolling()
            } else {
                _state.update {
                    it.copy(
                        connected = false,
                        snackbarMessage = "Local network permission required to connect to the router",
                    )
                }
            }
        }
    }

    fun resetRfStats() {
        lastRecordedAtMs = 0L
        _state.update {
            it.copy(
                signalHistory = emptyList(),
                modRankHistory = emptyList(),
                rankDistribution = RankDistribution(),
                dlModDistribution = ModDistribution(),
                ulModDistribution = ModDistribution(),
            )
        }
    }

    fun togglePolling() {
        val nextPaused = !_state.value.pollingPaused
        _state.update { it.copy(pollingPaused = nextPaused) }
        if (nextPaused) {
            pollJob?.cancel()
        } else if (hasLocalNetworkAccess()) {
            startPolling()
        }
    }

    private fun startPolling() {
        pollJob?.cancel()
        if (!hasLocalNetworkAccess()) return
        pollJob = viewModelScope.launch {
            while (isActive) {
                val cur = _state.value
                if (!cur.pollingPaused && !isExclusiveOp && cur.config.password.isNotBlank()) {
                    if (!hasLocalNetworkAccess()) break
                    val wantExtra = cur.destination == Destination.ANTENNA
                    pollOnce(wantExtra)
                }
                val intervalMs = (_state.value.config.pollIntervalSec.coerceIn(2, 30)) * 1000L
                delay(intervalMs)
            }
        }
    }

    fun refreshTelemetryNow(includeExtraRf: Boolean = false) {
        if (isExclusiveOp || !hasLocalNetworkAccess()) return
        viewModelScope.launch { pollOnce(includeExtraRf) }
    }

    private suspend fun pollOnce(includeExtraRf: Boolean) {
        if (!hasLocalNetworkAccess() || isExclusiveOp) return
        pollMutex.withLock {
            if (!hasLocalNetworkAccess() || isExclusiveOp) return
            val result = runCatchingNonCancel {
                withContext(Dispatchers.IO) {
                    modemRepo.collectTelemetry(includeExtraRf = includeExtraRf, includeCa = true)
                }
            }
            result.onSuccess { snap ->
                val cfg = _state.value.config
                if (cfg.fanMode == "curve" && !isExclusiveOp) {
                    withContext(Dispatchers.IO) {
                        runCatching {
                            hardwareRepo.evaluateAndApplyFanCurve(
                                peakTempC = snap.thermals.values.maxOrNull(),
                                t1 = cfg.fanT1,
                                t2 = cfg.fanT2,
                                t3 = cfg.fanT3,
                                hysteresis = cfg.fanHysteresis,
                            )
                        }
                    }
                }
                // Prioritize NR PCC RF metrics in EN-DC for signal trend
                val rsrpVal = if (snap.ca.isEndc && snap.ca.rfRsrp != null) snap.ca.rfRsrp else snap.serving?.rsrp
                val sinrVal = if (snap.ca.isEndc && snap.ca.rfSinr != null) snap.ca.rfSinr else snap.serving?.sinr
                val sample = SignalSample(
                    timestampMs = snap.timestampMs,
                    rsrp = rsrpVal,
                    sinr = sinrVal,
                    dlMbps = snap.system.dlMbps,
                    ulMbps = snap.system.ulMbps,
                )
                // Deduplicate 60s Rank/Mod rolling window by actual AT sample timestamp
                val isFreshAt = snap.atUpdatedAtMs > 0L && snap.atUpdatedAtMs != lastRecordedAtMs
                val modRankSample = if (isFreshAt) {
                    lastRecordedAtMs = snap.atUpdatedAtMs
                    RfModRankSample(
                        timestampMs = snap.atUpdatedAtMs,
                        ri = snap.ca.ri,
                        dlMod = snap.ca.dlMod,
                        ulMod = snap.ca.ulMod,
                        dlMcs = snap.ca.dlMcs,
                        ulMcs = snap.ca.ulMcs,
                    )
                } else null
                val cutoffMs = snap.timestampMs - 60_000L
                val slStatus = starlinkRepo.evaluateStatus(snap)
                _state.update { prev ->
                    val updatedHistory = (prev.signalHistory + sample).takeLast(45)
                    val updatedModRank = (if (modRankSample != null) prev.modRankHistory + modRankSample else prev.modRankHistory)
                        .filter { it.timestampMs >= cutoffMs }
                        .takeLast(60)
                    prev.copy(
                        connected = true,
                        connectionError = null,
                        telemetry = snap,
                        starlink = slStatus,
                        signalHistory = updatedHistory,
                        modRankHistory = updatedModRank,
                        rankDistribution = ModemRepository.computeRankDistribution(updatedModRank),
                        dlModDistribution = ModemRepository.computeModDistribution(updatedModRank.map { it.dlMod }),
                        ulModDistribution = ModemRepository.computeModDistribution(updatedModRank.map { it.ulMod }),
                    )
                }
            }.onFailure { err ->
                _state.update {
                    it.copy(
                        connected = false,
                        connectionError = err.message ?: "Connection failed",
                    )
                }
            }
        }
    }

    private fun runAction(
        label: String,
        refreshAfter: Boolean = true,
        afterAction: (suspend () -> Unit)? = null,
        block: () -> String,
    ) {
        if (!hasLocalNetworkAccess()) {
            _state.update { it.copy(snackbarMessage = "Local network permission required") }
            return
        }
        viewModelScope.launch {
            beginBusy()
            try {
                val res = runCatchingNonCancel { withContext(Dispatchers.IO) { block() } }
                res.onSuccess { msg ->
                    _state.update { it.copy(snackbarMessage = msg.ifBlank { "$label done" }) }
                    if (refreshAfter) pollOnce(_state.value.destination == Destination.ANTENNA)
                    afterAction?.invoke()
                }.onFailure { err ->
                    _state.update { it.copy(snackbarMessage = "$label failed: ${err.message}") }
                }
            } finally {
                endBusy()
            }
        }
    }

    // --- Radio actions ---

    fun setRat(mode: String) = runAction("RAT $mode") { modemRepo.setRat(mode); "RAT set to $mode" }
    fun set5gOpt(opt: String) = runAction("5G Option") { modemRepo.set5gOpt(opt); "5G mode set to $opt" }
    fun set5gSaEnabled(enabled: Boolean) = runAction("5G SA") { modemRepo.set5gSaEnabled(enabled) }
    fun scanLteBands(bands: List<Int>) {
        if (!hasLocalNetworkAccess() || isExclusiveOp) {
            if (!hasLocalNetworkAccess()) _state.update { it.copy(snackbarMessage = "Local network permission required") }
            return
        }
        viewModelScope.launch {
            exclusiveOpCount.incrementAndGet()
            beginBusy()
            _state.update { it.copy(bandScanProgress = "Starting scan (${bands.size} bands)...", bandScanResults = emptyList()) }
            try {
                val res = runCatchingNonCancel {
                    withContext(Dispatchers.IO) {
                        modemRepo.scanLteBands(bands) { msg ->
                            _state.update { it.copy(bandScanProgress = msg) }
                        }
                    }
                }
                res.onSuccess { list ->
                    _state.update {
                        it.copy(
                            bandScanResults = list,
                            bandScanProgress = "Scan complete (${list.size} bands)",
                            snackbarMessage = "Scanned ${list.size} LTE bands",
                        )
                    }
                }.onFailure { err ->
                    _state.update {
                        it.copy(
                            bandScanProgress = "Error: ${err.message}",
                            snackbarMessage = "Band scan failed: ${err.message}",
                        )
                    }
                }
            } finally {
                exclusiveOpCount.decrementAndGet()
                endBusy()
            }
            pollOnce(false)
        }
    }
    fun applyBandLock(lte: List<Int>, nr: List<Int>) = runAction("Band Lock") {
        modemRepo.lockBands(lte = lte, nr = nr)
        "Applied ${lte.size} LTE + ${nr.size} NR bands"
    }
    fun lockEarfcn(earfcn: Int, pci: Int?) = runAction("EARFCN Lock") {
        modemRepo.lockEarfcn(earfcn, pci)
        "EARFCN $earfcn locked"
    }
    fun set4gCellLock(enable: Boolean, earfcn: Int?, pci: Int?) = runAction("4G Cell Lock") {
        modemRepo.set4gCellLock(enable, earfcn, pci)
    }
    fun set5gCellLock(enable: Boolean, arfcn: Int?, pci: Int?, scs: Int, band: Int?) = runAction("5G Cell Lock") {
        modemRepo.set5gCellLock(enable, arfcn, pci, scs, band)
    }
    fun setMimo(tech: String, mode: String) = runAction("MIMO $tech $mode") {
        modemRepo.setMimo(tech, mode)
        "$tech MIMO set to $mode"
    }
    fun setAntennaExternal(external: Boolean) = runAction("Antenna") {
        modemRepo.setAntennaExternal(external)
    }
    fun setApnIa(apn: String, pdpType: Int) = runAction("APN IA") {
        modemRepo.setApnIa(apn, pdpType)
        "APN IA updated: $apn"
    }
    fun unlockAllRadio() = runAction("Unlock All") {
        modemRepo.unlockAll()
        "All locks cleared & default bands restored"
    }

    // --- Hardware actions ---

    private suspend fun refreshHardwareSuspend() {
        val cfg = _state.value.config
        val therms = _state.value.telemetry.thermals
        val res = withContext(Dispatchers.IO) {
            runCatching { hardwareRepo.getHardwareOverview(cfg.fanMode, cfg.fanManualGear, therms) }
        }
        res.onSuccess { hw ->
            _state.update { it.copy(busy = false, hardware = hw, connected = true) }
        }.onFailure { err ->
            _state.update { it.copy(busy = false, snackbarMessage = "Hardware load failed: ${err.message}") }
        }
    }

    fun refreshHardware() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            refreshHardwareSuspend()
        }
    }

    fun setFanMode(mode: String, manualGear: Int = _state.value.config.fanManualGear) {
        val nextCfg = _state.value.config.copy(fanMode = mode, fanManualGear = manualGear.coerceIn(0, 3))
        settingsStore.save(nextCfg)
        _state.update { it.copy(config = nextCfg) }
        runAction("Fan $mode", refreshAfter = false, afterAction = { refreshHardwareSuspend() }) {
            when (mode) {
                "factory" -> { hardwareRepo.applyFanFactory(); "Fan returned to factory thermal_engine" }
                "manual" -> { hardwareRepo.applyFanManual(nextCfg.fanManualGear); "Fan locked to Gear ${nextCfg.fanManualGear}" }
                "curve" -> {
                    val g = hardwareRepo.evaluateAndApplyFanCurve(
                        peakTempC = _state.value.telemetry.thermals.values.maxOrNull(),
                        t1 = nextCfg.fanT1, t2 = nextCfg.fanT2, t3 = nextCfg.fanT3, hysteresis = nextCfg.fanHysteresis,
                    )
                    "Fan curve active (Gear $g)"
                }
                else -> "Fan updated"
            }
        }
    }

    fun updateFanCurve(t1: Double, t2: Double, t3: Double, hyst: Double) {
        val c1 = t1.coerceIn(30.0, 90.0)
        val c2 = maxOf(t2, c1 + 1.0).coerceAtMost(91.0)
        val c3 = maxOf(t3, c2 + 1.0).coerceAtMost(92.0)
        val ch = hyst.coerceIn(1.0, 15.0)
        val nextCfg = _state.value.config.copy(fanT1 = c1, fanT2 = c2, fanT3 = c3, fanHysteresis = ch)
        settingsStore.save(nextCfg)
        _state.update { it.copy(config = nextCfg, snackbarMessage = "Fan curve saved (${c1.toInt()}/${c2.toInt()}/${c3.toInt()}°C, hyst ${ch.toInt()}°C)") }
        if (nextCfg.fanMode == "curve") setFanMode("curve")
    }

    fun setCpuGovernor(gov: String) = runAction("CPU Governor", refreshAfter = false, afterAction = { refreshHardwareSuspend() }) {
        hardwareRepo.setCpuGovernor(gov)
        "CPU governor: $gov"
    }
    fun setHwnat(enabled: Boolean) = runAction("HWNAT", refreshAfter = false, afterAction = { refreshHardwareSuspend() }) {
        hardwareRepo.setHwnat(enabled)
        "HWNAT ${if (enabled) "enabled" else "disabled"}"
    }
    fun setSwitchOption(hwLed: Boolean? = null, portMirror: Boolean? = null) = runAction("Switch RTL8367S", refreshAfter = false, afterAction = { refreshHardwareSuspend() }) {
        hardwareRepo.setSwitchOption(hwLed, portMirror)
        "Switch updated"
    }
    fun setLed(name: String, brightness: Int) = runAction("LED $name", refreshAfter = false, afterAction = { refreshHardwareSuspend() }) {
        hardwareRepo.setLed(name, brightness = brightness)
        "LED $name -> $brightness"
    }
    fun runNetworkDiag(tool: String, target: String) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true, diagOutput = "Running $tool $target...") }
            val res = withContext(Dispatchers.IO) { runCatching { hardwareRepo.runNetworkDiag(tool, target) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, diagOutput = out.ifBlank { "(empty)" }) } }
                .onFailure { err -> _state.update { it.copy(busy = false, diagOutput = "Error: ${err.message}", snackbarMessage = "$tool failed: ${err.message}") } }
        }
    }
    fun refreshLanClients() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { hardwareRepo.getLanClients() } }
            res.onSuccess { list -> _state.update { it.copy(busy = false, lanClients = list) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "LAN clients failed: ${err.message}") } }
        }
    }
    fun revertAllMods() = runAction("Revert All Mods", refreshAfter = true, afterAction = { refreshHardwareSuspend() }) {
        val nextCfg = _state.value.config.copy(fanMode = "factory")
        settingsStore.save(nextCfg)
        _state.update { it.copy(config = nextCfg) }
        hardwareRepo.revertAllMods(modemRepo, wifiRepo, starlinkRepo)
    }
    fun setTelemetryPrivacy(block: Boolean) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { hardwareRepo.setTelemetryPrivacy(block) } }
            res.onSuccess { p ->
                _state.update {
                    it.copy(
                        busy = false,
                        hardware = it.hardware.copy(privacy = p),
                        snackbarMessage = if (block) "External telemetry paused" else "Telemetry restored",
                    )
                }
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "Privacy failed: ${err.message}") }
            }
        }
    }
    fun setDiagStream(enabled: Boolean, port: Int) {
        if (!hasLocalNetworkAccess()) return
        val nextCfg = _state.value.config.copy(diagPort = port.coerceIn(1024, 65535))
        settingsStore.save(nextCfg)
        _state.update { it.copy(config = nextCfg, busy = true) }
        viewModelScope.launch {
            val res = withContext(Dispatchers.IO) { runCatching { hardwareRepo.setDiagStream(enabled, nextCfg.diagPort) } }
            res.onSuccess { ds ->
                _state.update {
                    it.copy(
                        busy = false,
                        hardware = it.hardware.copy(diagStream = ds),
                        snackbarMessage = if (enabled) "Diag TCP streaming on ${ds.endpoint}" else "Diag TCP stopped",
                    )
                }
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "Diag Stream error: ${err.message}") }
            }
        }
    }
    fun controlMobiledog(action: String) = runAction("mobiledog $action") {
        hardwareRepo.controlMobiledog(action)
        "mobiledog: $action"
    }
    fun powerAction(action: String) = runAction("Power: $action", refreshAfter = action != "router_reboot") {
        hardwareRepo.powerAction(action)
        "Power action '$action' sent"
    }

    // --- Starlink D2D actions ---

    fun activateStarlink(earfcn: Int, plmn: String, apn: String, pauseMobiledog: Boolean, forcePlmn: Boolean) =
        runAction("Starlink D2D", refreshAfter = true) {
            starlinkRepo.activate(earfcn, plmn, apn, pauseMobiledog, forcePlmn)
        }

    fun deactivateStarlink() = runAction("Restore Normal", refreshAfter = true) {
        starlinkRepo.deactivate()
    }

    fun fastPdnStarlink() = runAction("Fast PDN Dial", refreshAfter = true) {
        starlinkRepo.fastPdnDial()
    }

    // --- Wi-Fi actions ---

    private suspend fun refreshWifiSuspend() {
        val res = withContext(Dispatchers.IO) { runCatching { wifiRepo.getFullState() } }
        res.onSuccess { w -> _state.update { it.copy(busy = false, wifi = w) } }
            .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "Wi-Fi load failed: ${err.message}") } }
    }

    fun refreshWifi() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            refreshWifiSuspend()
        }
    }

    private fun startWifi160AutoPoll() {
        wifi160PollJob?.cancel()
        wifi160PollJob = viewModelScope.launch {
            repeat(22) {
                delay(6_000L)
                if (!hasLocalNetworkAccess()) return@launch
                if (isExclusiveOp) return@repeat
                val res = runCatchingNonCancel { withContext(Dispatchers.IO) { wifiRepo.getFullState() } }
                res.onSuccess { w ->
                    _state.update { it.copy(wifi = w) }
                    if (!w.base2.applying) return@launch
                }
            }
        }
    }

    fun applyWifi160Mhz(channel: Int, forceReprime: Boolean = false) {
        if (!hasLocalNetworkAccess()) return
        val nextCfg = _state.value.config.copy(wifi160Channel = channel)
        settingsStore.save(nextCfg)
        _state.update { it.copy(config = nextCfg, busy = true) }
        viewModelScope.launch {
            val res = withContext(Dispatchers.IO) { runCatching { wifiRepo.apply160MhzAutonomous(channel, forceReprime) } }
            res.onSuccess { b2 ->
                _state.update {
                    it.copy(
                        busy = false,
                        wifi = it.wifi.copy(base2 = b2),
                        snackbarMessage = "160 MHz E1/T4 dispatched on ch $channel (~65-90s DFS CAC)",
                    )
                }
                startWifi160AutoPoll()
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "160 MHz failed: ${err.message}") }
            }
        }
    }

    fun revertWifi160Mhz() {
        runAction("Revert 160 MHz", refreshAfter = false, afterAction = { startWifi160AutoPoll() }) {
            wifiRepo.revert160MhzStock()
        }
    }

    fun setWifiTxPowerLive(iface: String, percent: Int) = runAction("TxP Live", refreshAfter = false, afterAction = { refreshWifiSuspend() }) {
        wifiRepo.setTxPowerLive(iface, percent)
    }

    fun toggleWifiRadio(stack: String, enabled: Boolean) = runAction("Wi-Fi Radio", refreshAfter = false, afterAction = { refreshWifiSuspend() }) {
        wifiRepo.setRadioEnabled(stack, enabled)
    }

    fun updateWifiSsid(
        iface: String,
        ssid: String,
        password: String?,
        hidden: Boolean,
        channel: Int? = null,
        autoChannel: Boolean? = null,
        bandwidth: String? = null,
        securityMode: String? = null,
    ) {
        val snap = _state.value
        val is5g = iface == "rai0"
        val cur160 = is5g && (snap.wifi.driver5g.is160Mhz || snap.wifi.base2.active)
        val fallbackCh = snap.wifi.driver5g.channel?.takeIf { it in WifiRepository.VALID_160_CHANNELS }
            ?: snap.config.wifi160Channel.takeIf { it in WifiRepository.VALID_160_CHANNELS }
            ?: 36
        val autoPoll160 = is5g && (cur160 || bandwidth == "160MHz")
        runAction(
            "Update Wi-Fi",
            refreshAfter = false,
            afterAction = {
                refreshWifiSuspend()
                if (autoPoll160) startWifi160AutoPoll()
            },
        ) {
            wifiRepo.updateSsid(
                iface = iface,
                ssid = ssid,
                password = password,
                hidden = hidden,
                channel = channel,
                autoChannel = autoChannel,
                bandwidth = bandwidth,
                securityMode = securityMode,
                currently160Mhz = cur160,
                fallback160Channel = fallbackCh,
            )
        }
    }

    fun runSiteSurvey(iface: String) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { wifiRepo.siteSurvey(iface) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, siteSurveyOutput = out) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "Site survey failed: ${err.message}") } }
        }
    }

    // --- eSIM (eUICC) actions ---

    fun loadEsim() {
        if (!hasLocalNetworkAccess() || isExclusiveOp) return
        viewModelScope.launch {
            exclusiveOpCount.incrementAndGet()
            beginBusy()
            try {
                val res = runCatchingNonCancel { withContext(Dispatchers.IO) { esimRepo.readInfo() } }
                res.onSuccess { info -> _state.update { it.copy(esim = info) } }
                    .onFailure { err -> _state.update { it.copy(snackbarMessage = "eSIM: ${err.message}") } }
            } finally {
                exclusiveOpCount.decrementAndGet()
                endBusy()
            }
        }
    }

    fun enableEsimProfile(iccid: String, resetMode: String = "cfun0") {
        if (!hasLocalNetworkAccess() || isExclusiveOp) return
        viewModelScope.launch {
            exclusiveOpCount.incrementAndGet()
            beginBusy()
            var ok = false
            try {
                val res = runCatchingNonCancel { withContext(Dispatchers.IO) { esimRepo.enableProfile(iccid, resetMode) } }
                res.onSuccess { msg ->
                    ok = true
                    _state.update { it.copy(snackbarMessage = msg) }
                }.onFailure { err ->
                    _state.update { it.copy(snackbarMessage = "eSIM activate failed: ${err.message}") }
                }
            } finally {
                exclusiveOpCount.decrementAndGet()
                endBusy()
            }
            if (ok) loadEsim()
        }
    }

    fun setEsimNickname(iccid: String, nickname: String) {
        if (!hasLocalNetworkAccess() || isExclusiveOp) return
        viewModelScope.launch {
            exclusiveOpCount.incrementAndGet()
            beginBusy()
            var ok = false
            try {
                val res = runCatchingNonCancel { withContext(Dispatchers.IO) { esimRepo.setNickname(iccid, nickname) } }
                res.onSuccess { msg ->
                    ok = true
                    _state.update { it.copy(snackbarMessage = msg) }
                }.onFailure { err ->
                    _state.update { it.copy(snackbarMessage = "eSIM nickname failed: ${err.message}") }
                }
            } finally {
                exclusiveOpCount.decrementAndGet()
                endBusy()
            }
            if (ok) loadEsim()
        }
    }

    fun deleteEsimProfile(iccid: String, confirmLast4: String) {
        if (!hasLocalNetworkAccess() || isExclusiveOp) return
        viewModelScope.launch {
            exclusiveOpCount.incrementAndGet()
            beginBusy()
            var ok = false
            try {
                val res = runCatchingNonCancel { withContext(Dispatchers.IO) { esimRepo.deleteProfile(iccid, confirmLast4) } }
                res.onSuccess { msg ->
                    ok = true
                    _state.update { it.copy(snackbarMessage = msg) }
                }.onFailure { err ->
                    _state.update { it.copy(snackbarMessage = "eSIM delete failed: ${err.message}") }
                }
            } finally {
                exclusiveOpCount.decrementAndGet()
                endBusy()
            }
            if (ok) loadEsim()
        }
    }

    // --- Speedtest actions (WAN Ookla CLI + LAN nx_speedd) ---

    fun checkOoklaStatus() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            val res = withContext(Dispatchers.IO) { runCatching { speedtestRepo.getOoklaStatus() } }
            res.onSuccess { st -> _state.update { it.copy(ooklaStatus = st) } }
        }
    }

    fun installOokla() {
        if (!hasLocalNetworkAccess() || isExclusiveOp) return
        viewModelScope.launch {
            exclusiveOpCount.incrementAndGet()
            beginBusy()
            _state.update { it.copy(speedtest = it.speedtest.copy(detail = "Starting Ookla CLI install...")) }
            try {
                val res = runCatchingNonCancel {
                    withContext(Dispatchers.IO) {
                        speedtestRepo.installOoklaOnRouter { msg ->
                            _state.update { it.copy(speedtest = it.speedtest.copy(detail = msg)) }
                        }
                    }
                }
                res.onSuccess { st ->
                    _state.update {
                        it.copy(
                            ooklaStatus = st,
                            speedtest = it.speedtest.copy(detail = "Ookla CLI installed on router"),
                            snackbarMessage = "Ookla CLI installed on /data/nx620v/",
                        )
                    }
                }.onFailure { err ->
                    _state.update {
                        it.copy(
                            speedtest = it.speedtest.copy(detail = "Install failed: ${err.message}"),
                            snackbarMessage = "Ookla install failed: ${err.message}",
                        )
                    }
                }
            } finally {
                exclusiveOpCount.decrementAndGet()
                endBusy()
            }
        }
    }

    fun loadOoklaServers() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val wanIf = _state.value.telemetry.wanIface
            val res = withContext(Dispatchers.IO) { runCatching { speedtestRepo.listOoklaServers(wanIf) } }
            res.onSuccess { list ->
                _state.update { it.copy(busy = false, ooklaServers = list) }
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "Servers load failed: ${err.message}") }
            }
        }
    }

    fun selectOoklaServer(id: Int?) {
        _state.update { it.copy(selectedOoklaServerId = id) }
    }

    private fun recordSpeedtestHistory(finalState: SpeedtestLiveState) {
        if (finalState.phase != "done") return
        if (finalState.downloadMbps == null && finalState.uploadMbps == null) return
        val item = SpeedtestHistoryItem(
            timestampMs = System.currentTimeMillis(),
            mode = finalState.mode,
            downloadMbps = finalState.downloadMbps,
            uploadMbps = finalState.uploadMbps,
            pingMs = finalState.pingMs,
            jitterMs = finalState.jitterMs,
            serverLabel = finalState.serverLabel,
            resultUrl = finalState.resultUrl,
            rfSummary = finalState.rfSummary,
            peakTempC = finalState.peakTempC,
        )
        val next = (listOf(item) + _state.value.speedtestHistory).take(50)
        settingsStore.saveSpeedtestHistory(next)
        _state.update { it.copy(speedtestHistory = next) }
    }

    fun clearSpeedtestHistory() {
        settingsStore.saveSpeedtestHistory(emptyList())
        _state.update { it.copy(speedtestHistory = emptyList(), snackbarMessage = "Speedtest history cleared") }
    }

    fun runWanSpeedtest() {
        if (!hasLocalNetworkAccess() || isExclusiveOp) {
            if (!hasLocalNetworkAccess()) _state.update { it.copy(snackbarMessage = "Local network permission required") }
            return
        }
        val runId = speedtestRunId.incrementAndGet()
        viewModelScope.launch {
            exclusiveOpCount.incrementAndGet()
            beginBusy()
            val tel = _state.value.telemetry
            val wanIf = tel.wanIface
            val srvId = _state.value.selectedOoklaServerId
            val rfSnap = listOfNotNull(
                tel.techBadge.takeIf { it != "-" },
                tel.ca.combo.takeIf { it.isNotBlank() } ?: tel.serving?.band?.takeIf { it != "-" },
                tel.ca.totalDlBwMhz?.let { if (it % 1.0 == 0.0) "${it.toInt()} MHz" else String.format(Locale.US, "%.1f MHz", it) },
                (tel.ca.rfRsrp ?: tel.serving?.rsrp)?.let { "RSRP ${it.toInt()} dBm" },
                (tel.ca.rfSinr ?: tel.serving?.sinr)?.let { "SINR ${String.format(Locale.US, "%.1f", it)} dB" },
            ).joinToString(" · ")
            val peakT = tel.thermals.values.maxOrNull()
            try {
                val res = runCatchingNonCancel {
                    withContext(Dispatchers.IO) {
                        speedtestRepo.runWanSpeedtest(wanIf, srvId, rfSnap, peakT) { live ->
                            if (speedtestRunId.get() == runId && speedtestCancelledRunId.get() != runId) {
                                _state.update { it.copy(speedtest = live) }
                            }
                        }
                    }
                }
                res.onSuccess { finalState ->
                    if (speedtestRunId.get() == runId && speedtestCancelledRunId.get() != runId) {
                        recordSpeedtestHistory(finalState)
                    }
                }.onFailure { err ->
                    if (speedtestRunId.get() == runId && speedtestCancelledRunId.get() != runId) {
                        _state.update {
                            it.copy(
                                speedtest = it.speedtest.copy(running = false, phase = "error", detail = "WAN test failed: ${err.message}"),
                                snackbarMessage = "WAN Speedtest failed: ${err.message}",
                            )
                        }
                    }
                }
            } finally {
                exclusiveOpCount.decrementAndGet()
                endBusy()
            }
        }
    }

    fun runLanSpeedtest(durationSec: Int = 5, streams: Int = 4) {
        if (!hasLocalNetworkAccess() || isExclusiveOp) {
            if (!hasLocalNetworkAccess()) _state.update { it.copy(snackbarMessage = "Local network permission required") }
            return
        }
        val runId = speedtestRunId.incrementAndGet()
        viewModelScope.launch {
            exclusiveOpCount.incrementAndGet()
            beginBusy()
            val host = _state.value.config.host
            try {
                val res = runCatchingNonCancel {
                    withContext(Dispatchers.IO) {
                        speedtestRepo.runLanSpeedtest(host, durationSec, streams) { live ->
                            if (speedtestRunId.get() == runId && speedtestCancelledRunId.get() != runId) {
                                _state.update { it.copy(speedtest = live) }
                            }
                        }
                    }
                }
                res.onSuccess { finalState ->
                    if (speedtestRunId.get() == runId && speedtestCancelledRunId.get() != runId) {
                        recordSpeedtestHistory(finalState)
                    }
                }.onFailure { err ->
                    if (speedtestRunId.get() == runId && speedtestCancelledRunId.get() != runId) {
                        _state.update {
                            it.copy(
                                speedtest = it.speedtest.copy(running = false, phase = "error", detail = "LAN test failed: ${err.message}"),
                                snackbarMessage = "LAN Speedtest failed: ${err.message}",
                            )
                        }
                    }
                }
            } finally {
                exclusiveOpCount.decrementAndGet()
                endBusy()
            }
        }
    }

    fun cancelSpeedtest() {
        speedtestCancelledRunId.set(speedtestRunId.get())
        viewModelScope.launch(Dispatchers.IO) {
            speedtestRepo.cancel()
        }
        _state.update { it.copy(speedtest = it.speedtest.copy(running = false, phase = "cancelled", detail = "Cancelled")) }
    }

    // --- Comms actions ---

    fun readSms(box: Int) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { modemRepo.readSms(box) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, smsOutput = out.ifBlank { "(empty)" }) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "SMS read failed: ${err.message}") } }
        }
    }

    fun sendSms(number: String, text: String) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { modemRepo.sendSms(number, text) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, smsOutput = out, snackbarMessage = "SMS sent") } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "SMS failed: ${err.message}") } }
        }
    }

    fun sendUssd(code: String) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { modemRepo.sendUssd(code) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, ussdOutput = out.ifBlank { "(no response)" }) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "USSD failed: ${err.message}") } }
        }
    }

    fun loadSimInfo() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { modemRepo.getSimInfo() } }
            res.onSuccess { info -> _state.update { it.copy(busy = false, simInfo = info) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "SIM read failed: ${err.message}") } }
        }
    }

    // --- Engineering actions ---

    fun sendAtCommand(cmd: String) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { engRepo.sendAt(cmd) } }
            res.onSuccess { out ->
                _state.update { prev ->
                    val appended = (prev.atOutput + "\n> $cmd\n$out\n").takeLast(8000)
                    prev.copy(busy = false, atOutput = appended.trimStart())
                }
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = err.message ?: "AT failed") }
            }
        }
    }

    fun runShellCommand(cmd: String) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { engRepo.runShell(cmd) } }
            res.onSuccess { out ->
                _state.update { prev ->
                    val appended = (prev.shellOutput + "\n# $cmd\n$out\n").takeLast(12000)
                    prev.copy(busy = false, shellOutput = appended.trimStart())
                }
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = err.message ?: "Shell failed") }
            }
        }
    }

    fun fetchLogs(source: String, filter: String) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { engRepo.fetchLogs(source, 120, filter) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, logsOutput = out.ifBlank { "(no log entries)" }) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "Logs failed: ${err.message}") } }
        }
    }

    fun runTr181(oid: String, op: String, stack: String, kv: String) {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { engRepo.runTr181(oid, op, stack, kv) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, tr181Output = out) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "TR-181 failed: ${err.message}") } }
        }
    }

    override fun onCleared() {
        pollJob?.cancel()
        wifi160PollJob?.cancel()
        ssh.close()
        super.onCleared()
    }
}
