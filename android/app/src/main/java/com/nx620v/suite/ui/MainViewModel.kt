package com.nx620v.suite.ui

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.nx620v.suite.core.LocalNetworkPermission
import com.nx620v.suite.core.RouterConfig
import com.nx620v.suite.core.SettingsStore
import com.nx620v.suite.core.SshBridge
import com.nx620v.suite.core.TPLinkGdprClient
import com.nx620v.suite.data.EngineeringRepository
import com.nx620v.suite.data.EsimInfo
import com.nx620v.suite.data.EsimRepository
import com.nx620v.suite.data.HardwareOverview
import com.nx620v.suite.data.HardwareRepository
import com.nx620v.suite.data.ModDistribution
import com.nx620v.suite.data.ModemRepository
import com.nx620v.suite.data.OoklaServer
import com.nx620v.suite.data.OoklaStatus
import com.nx620v.suite.data.RankDistribution
import com.nx620v.suite.data.RfModRankSample
import com.nx620v.suite.data.SignalSample
import com.nx620v.suite.data.SimInfo
import com.nx620v.suite.data.SpeedtestLiveState
import com.nx620v.suite.data.SpeedtestRepository
import com.nx620v.suite.data.TelemetrySnapshot
import com.nx620v.suite.data.WifiFullState
import com.nx620v.suite.data.WifiRepository
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

enum class Destination(val label: String) {
    OVERVIEW("Overview"),
    RADIO("Radio"),
    ANTENNA("Antenna & MIMO"),
    HARDWARE("Hardware"),
    WIFI("Wi-Fi"),
    SPEEDTEST("Speedtest"),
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
    val wifi: WifiFullState = WifiFullState(),
    val siteSurveyOutput: String = "",
    val esim: EsimInfo? = null,
    val ooklaStatus: OoklaStatus = OoklaStatus(),
    val ooklaServers: List<OoklaServer> = emptyList(),
    val selectedOoklaServerId: Int? = null,
    val speedtest: SpeedtestLiveState = SpeedtestLiveState(),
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

    private val _state = MutableStateFlow(AppUiState())
    val state: StateFlow<AppUiState> = _state.asStateFlow()

    private var pollJob: Job? = null
    @Volatile private var exclusiveOpActive: Boolean = false

    init {
        val cfg = settingsStore.load()
        val gw = settingsStore.detectWifiGateway()
        val hasLocalNetwork = LocalNetworkPermission.isGranted(app)
        applyConfigInternal(cfg)
        _state.update {
            it.copy(
                config = cfg,
                detectedGateway = gw,
                localNetworkGranted = hasLocalNetwork,
                showSettingsDialog = cfg.password.isBlank(),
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
                connectionError = if (granted) null else it.connectionError,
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
        settingsStore.save(cfg)
        pollJob?.cancel()
        val hasLocalNetwork = LocalNetworkPermission.isGranted(getApplication())
        _state.update {
            it.copy(
                config = cfg,
                localNetworkGranted = hasLocalNetwork,
                showSettingsDialog = false,
                connectionError = null,
                pollingPaused = false,
                busy = true,
            )
        }
        viewModelScope.launch {
            withContext(Dispatchers.IO) {
                applyConfigInternal(cfg)
            }
            if (hasLocalNetwork) {
                _state.update { it.copy(busy = false) }
                startPolling()
            } else {
                _state.update {
                    it.copy(
                        busy = false,
                        connected = false,
                        snackbarMessage = "Local network permission required to connect to the router",
                    )
                }
            }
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
                if (!cur.pollingPaused && !exclusiveOpActive && cur.config.password.isNotBlank()) {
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
        if (exclusiveOpActive || !hasLocalNetworkAccess()) return
        viewModelScope.launch { pollOnce(includeExtraRf) }
    }

    private suspend fun pollOnce(includeExtraRf: Boolean) {
        if (!hasLocalNetworkAccess()) return
        val result = withContext(Dispatchers.IO) {
            runCatching { modemRepo.collectTelemetry(includeExtraRf = includeExtraRf, includeCa = true) }
        }
        result.onSuccess { snap ->
            val cfg = _state.value.config
            if (cfg.fanMode == "curve" && !exclusiveOpActive) {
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
            val sample = SignalSample(
                timestampMs = snap.timestampMs,
                rsrp = snap.serving?.rsrp,
                sinr = snap.serving?.sinr,
                dlMbps = snap.system.dlMbps,
                ulMbps = snap.system.ulMbps,
            )
            val modRankSample = RfModRankSample(
                timestampMs = snap.timestampMs,
                ri = snap.ca.ri,
                dlMod = snap.ca.dlMod,
                ulMod = snap.ca.ulMod,
                dlMcs = snap.ca.dlMcs,
                ulMcs = snap.ca.ulMcs,
            )
            val cutoffMs = snap.timestampMs - 60_000L // Rolling 60-second window (matches upstream 464f553)
            _state.update { prev ->
                val updatedHistory = (prev.signalHistory + sample).takeLast(45)
                val updatedModRank = (prev.modRankHistory + modRankSample)
                    .filter { it.timestampMs >= cutoffMs }
                    .takeLast(60)
                prev.copy(
                    connected = true,
                    connectionError = null,
                    telemetry = snap,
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

    private fun runAction(
        label: String,
        refreshAfter: Boolean = true,
        block: () -> String,
    ) {
        if (!hasLocalNetworkAccess()) {
            _state.update { it.copy(snackbarMessage = "Local network permission required") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching(block) }
            res.onSuccess { msg ->
                _state.update { it.copy(busy = false, snackbarMessage = msg.ifBlank { "$label done" }) }
                if (refreshAfter) pollOnce(_state.value.destination == Destination.ANTENNA)
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "$label failed: ${err.message}") }
            }
        }
    }

    // --- Radio actions ---

    fun setRat(mode: String) = runAction("RAT $mode") { modemRepo.setRat(mode); "RAT set to $mode" }
    fun set5gOpt(opt: String) = runAction("5G Option") { modemRepo.set5gOpt(opt); "5G mode set to $opt" }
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

    fun refreshHardware() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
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
    }

    fun setFanMode(mode: String, manualGear: Int = _state.value.config.fanManualGear) {
        val nextCfg = _state.value.config.copy(fanMode = mode, fanManualGear = manualGear.coerceIn(0, 3))
        settingsStore.save(nextCfg)
        _state.update { it.copy(config = nextCfg) }
        runAction("Fan $mode", refreshAfter = false) {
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
        refreshHardware()
    }

    fun updateFanCurve(t1: Double, t2: Double, t3: Double, hyst: Double) {
        val nextCfg = _state.value.config.copy(fanT1 = t1, fanT2 = t2, fanT3 = t3, fanHysteresis = hyst)
        settingsStore.save(nextCfg)
        _state.update { it.copy(config = nextCfg, snackbarMessage = "Fan curve saved") }
        if (nextCfg.fanMode == "curve") setFanMode("curve")
    }

    fun setCpuGovernor(gov: String) {
        runAction("CPU Governor", refreshAfter = false) { hardwareRepo.setCpuGovernor(gov); "CPU governor: $gov" }
        refreshHardware()
    }
    fun setHwnat(enabled: Boolean) {
        runAction("HWNAT", refreshAfter = false) { hardwareRepo.setHwnat(enabled); "HWNAT ${if (enabled) "enabled" else "disabled"}" }
        refreshHardware()
    }
    fun setSwitchOption(hwLed: Boolean? = null, portMirror: Boolean? = null) {
        runAction("Switch RTL8367S", refreshAfter = false) { hardwareRepo.setSwitchOption(hwLed, portMirror); "Switch updated" }
        refreshHardware()
    }
    fun setLed(name: String, brightness: Int) {
        runAction("LED $name", refreshAfter = false) { hardwareRepo.setLed(name, brightness = brightness); "LED $name -> $brightness" }
        refreshHardware()
    }
    fun setTelemetryPrivacy(block: Boolean) {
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

    // --- Wi-Fi actions ---

    fun refreshWifi() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { wifiRepo.getFullState() } }
            res.onSuccess { w -> _state.update { it.copy(busy = false, wifi = w) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "Wi-Fi load failed: ${err.message}") } }
        }
    }

    fun applyWifi160Mhz(channel: Int, forceReprime: Boolean = false) {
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
                        snackbarMessage = "Autonomous 160 MHz E1/T4 dispatched on ch $channel (~65-90s DFS CAC)",
                    )
                }
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "160 MHz failed: ${err.message}") }
            }
        }
    }

    fun revertWifi160Mhz() {
        runAction("Revert 160 MHz", refreshAfter = false) { wifiRepo.revert160MhzStock() }
    }

    fun setWifiTxPowerLive(iface: String, percent: Int) {
        runAction("TxP Live", refreshAfter = false) { wifiRepo.setTxPowerLive(iface, percent) }
        refreshWifi()
    }

    fun toggleWifiRadio(stack: String, enabled: Boolean) {
        runAction("Wi-Fi Radio", refreshAfter = false) { wifiRepo.setRadioEnabled(stack, enabled) }
        refreshWifi()
    }

    fun updateWifiSsid(iface: String, ssid: String, password: String?, hidden: Boolean) {
        runAction("Update SSID", refreshAfter = false) { wifiRepo.updateSsid(iface, ssid, password, hidden) }
        refreshWifi()
    }

    fun runSiteSurvey(iface: String) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { wifiRepo.siteSurvey(iface) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, siteSurveyOutput = out) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "Site survey failed: ${err.message}") } }
        }
    }

    // --- eSIM (eUICC) actions ---

    fun loadEsim() {
        if (!hasLocalNetworkAccess()) return
        viewModelScope.launch {
            exclusiveOpActive = true
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { esimRepo.readInfo() } }
            exclusiveOpActive = false
            res.onSuccess { info -> _state.update { it.copy(busy = false, esim = info) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "eSIM: ${err.message}") } }
        }
    }

    fun enableEsimProfile(iccid: String, resetMode: String = "cfun0") {
        viewModelScope.launch {
            exclusiveOpActive = true
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { esimRepo.enableProfile(iccid, resetMode) } }
            exclusiveOpActive = false
            res.onSuccess { msg ->
                _state.update { it.copy(busy = false, snackbarMessage = msg) }
                loadEsim()
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "eSIM activate failed: ${err.message}") }
            }
        }
    }

    fun setEsimNickname(iccid: String, nickname: String) {
        viewModelScope.launch {
            exclusiveOpActive = true
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { esimRepo.setNickname(iccid, nickname) } }
            exclusiveOpActive = false
            res.onSuccess { msg ->
                _state.update { it.copy(busy = false, snackbarMessage = msg) }
                loadEsim()
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "eSIM nickname failed: ${err.message}") }
            }
        }
    }

    fun deleteEsimProfile(iccid: String, confirmLast4: String) {
        viewModelScope.launch {
            exclusiveOpActive = true
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { esimRepo.deleteProfile(iccid, confirmLast4) } }
            exclusiveOpActive = false
            res.onSuccess { msg ->
                _state.update { it.copy(busy = false, snackbarMessage = msg) }
                loadEsim()
            }.onFailure { err ->
                _state.update { it.copy(busy = false, snackbarMessage = "eSIM delete failed: ${err.message}") }
            }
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
        viewModelScope.launch {
            exclusiveOpActive = true
            _state.update { it.copy(busy = true, speedtest = it.speedtest.copy(detail = "Starting Ookla CLI install...")) }
            val res = withContext(Dispatchers.IO) {
                runCatching {
                    speedtestRepo.installOoklaOnRouter { msg ->
                        _state.update { it.copy(speedtest = it.speedtest.copy(detail = msg)) }
                    }
                }
            }
            exclusiveOpActive = false
            res.onSuccess { st ->
                _state.update {
                    it.copy(
                        busy = false,
                        ooklaStatus = st,
                        speedtest = it.speedtest.copy(detail = "Ookla CLI installed on router"),
                        snackbarMessage = "Ookla CLI installed on /data/nx620v/",
                    )
                }
            }.onFailure { err ->
                _state.update {
                    it.copy(
                        busy = false,
                        speedtest = it.speedtest.copy(detail = "Install failed: ${err.message}"),
                        snackbarMessage = "Ookla install failed: ${err.message}",
                    )
                }
            }
        }
    }

    fun loadOoklaServers() {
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

    fun runWanSpeedtest() {
        if (!hasLocalNetworkAccess()) {
            _state.update { it.copy(snackbarMessage = "Local network permission required") }
            return
        }
        viewModelScope.launch {
            exclusiveOpActive = true
            val wanIf = _state.value.telemetry.wanIface
            val srvId = _state.value.selectedOoklaServerId
            val res = withContext(Dispatchers.IO) {
                runCatching {
                    speedtestRepo.runWanSpeedtest(wanIf, srvId) { live ->
                        _state.update { it.copy(speedtest = live) }
                    }
                }
            }
            exclusiveOpActive = false
            res.onFailure { err ->
                _state.update {
                    it.copy(
                        speedtest = it.speedtest.copy(running = false, detail = "WAN test failed: ${err.message}"),
                        snackbarMessage = "WAN Speedtest failed: ${err.message}",
                    )
                }
            }
        }
    }

    fun runLanSpeedtest(durationSec: Int = 5, streams: Int = 4) {
        if (!hasLocalNetworkAccess()) {
            _state.update { it.copy(snackbarMessage = "Local network permission required") }
            return
        }
        viewModelScope.launch {
            exclusiveOpActive = true
            val host = _state.value.config.host
            val res = withContext(Dispatchers.IO) {
                runCatching {
                    speedtestRepo.runLanSpeedtest(host, durationSec, streams) { live ->
                        _state.update { it.copy(speedtest = live) }
                    }
                }
            }
            exclusiveOpActive = false
            res.onFailure { err ->
                _state.update {
                    it.copy(
                        speedtest = it.speedtest.copy(running = false, detail = "LAN test failed: ${err.message}"),
                        snackbarMessage = "LAN Speedtest failed: ${err.message}",
                    )
                }
            }
        }
    }

    fun cancelSpeedtest() {
        viewModelScope.launch(Dispatchers.IO) {
            speedtestRepo.cancel()
        }
        _state.update { it.copy(speedtest = it.speedtest.copy(running = false, detail = "Cancelled")) }
    }

    // --- Comms actions ---

    fun readSms(box: Int) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { modemRepo.readSms(box) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, smsOutput = out.ifBlank { "(empty)" }) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "SMS read failed: ${err.message}") } }
        }
    }

    fun sendSms(number: String, text: String) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { modemRepo.sendSms(number, text) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, smsOutput = out, snackbarMessage = "SMS sent") } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "SMS failed: ${err.message}") } }
        }
    }

    fun sendUssd(code: String) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { modemRepo.sendUssd(code) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, ussdOutput = out.ifBlank { "(no response)" }) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "USSD failed: ${err.message}") } }
        }
    }

    fun loadSimInfo() {
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { modemRepo.getSimInfo() } }
            res.onSuccess { info -> _state.update { it.copy(busy = false, simInfo = info) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "SIM read failed: ${err.message}") } }
        }
    }

    // --- Engineering actions ---

    fun sendAtCommand(cmd: String) {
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
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { engRepo.fetchLogs(source, 120, filter) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, logsOutput = out.ifBlank { "(no log entries)" }) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "Logs failed: ${err.message}") } }
        }
    }

    fun runTr181(oid: String, op: String, stack: String, kv: String) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true) }
            val res = withContext(Dispatchers.IO) { runCatching { engRepo.runTr181(oid, op, stack, kv) } }
            res.onSuccess { out -> _state.update { it.copy(busy = false, tr181Output = out) } }
                .onFailure { err -> _state.update { it.copy(busy = false, snackbarMessage = "TR-181 failed: ${err.message}") } }
        }
    }

    override fun onCleared() {
        pollJob?.cancel()
        ssh.close()
        super.onCleared()
    }
}
