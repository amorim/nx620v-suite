package com.nx620v.suite

import android.content.Intent
import android.net.Uri
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.splashscreen.SplashScreen.Companion.installSplashScreen
import androidx.lifecycle.ViewModelProvider
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.CellTower
import androidx.compose.material.icons.filled.Dashboard
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Memory
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.SatelliteAlt
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.SettingsInputAntenna
import androidx.compose.material.icons.filled.SimCard
import androidx.compose.material.icons.filled.Sms
import androidx.compose.material.icons.filled.Speed
import androidx.compose.material.icons.filled.Terminal
import androidx.compose.material.icons.filled.Wifi
import androidx.compose.material.icons.filled.WifiOff
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Checkbox
import androidx.compose.material3.DrawerValue
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalDrawerSheet
import androidx.compose.material3.ModalNavigationDrawer
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationDrawerItem
import androidx.compose.material3.NavigationDrawerItemDefaults
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.rememberDrawerState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import com.nx620v.suite.core.LocalNetworkPermission
import com.nx620v.suite.data.UpdateRelease
import com.nx620v.suite.data.UpdateStatus
import com.nx620v.suite.ui.Destination
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.ReleaseNotesDialog
import com.nx620v.suite.ui.components.RouterSettingsDialog
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.components.UpdateBanner
import com.nx620v.suite.ui.screens.AntennaScreen
import com.nx620v.suite.ui.screens.AppInfoScreen
import com.nx620v.suite.ui.screens.CommsScreen
import com.nx620v.suite.ui.screens.EngineeringScreen
import com.nx620v.suite.ui.screens.EsimScreen
import com.nx620v.suite.ui.screens.HardwareScreen
import com.nx620v.suite.ui.screens.OverviewScreen
import com.nx620v.suite.ui.screens.RadioScreen
import com.nx620v.suite.ui.screens.SpeedtestScreen
import com.nx620v.suite.ui.screens.StarlinkScreen
import com.nx620v.suite.ui.screens.WifiScreen
import com.nx620v.suite.ui.theme.NX620vTheme
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.SignalPoor
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        installSplashScreen()
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        dispatchDeepLink(intent)
        setContent {
            NX620vTheme {
                NX620vApp()
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        dispatchDeepLink(intent)
    }

    private fun dispatchDeepLink(intent: Intent?) {
        val raw = intent?.dataString ?: return
        ViewModelProvider(this)[MainViewModel::class.java].handleDeepLinkUri(raw)
    }
}

private fun Destination.icon(): ImageVector = when (this) {
    Destination.OVERVIEW -> Icons.Filled.Dashboard
    Destination.RADIO -> Icons.Filled.CellTower
    Destination.ANTENNA -> Icons.Filled.SettingsInputAntenna
    Destination.HARDWARE -> Icons.Filled.Memory
    Destination.WIFI -> Icons.Filled.Wifi
    Destination.SPEEDTEST -> Icons.Filled.Speed
    Destination.STARLINK -> Icons.Filled.SatelliteAlt
    Destination.ESIM -> Icons.Filled.SimCard
    Destination.COMMS -> Icons.Filled.Sms
    Destination.ENGINEERING -> Icons.Filled.Terminal
    Destination.APP -> Icons.Filled.Info
}

private val DRAWER_SECTIONS: List<Pair<String, List<Destination>>> = listOf(
    "Monitoramento" to listOf(Destination.OVERVIEW, Destination.SPEEDTEST),
    "Celular & Rádio" to listOf(Destination.RADIO, Destination.ANTENNA, Destination.STARLINK, Destination.ESIM, Destination.COMMS),
    "Rede & Sistema" to listOf(Destination.WIFI, Destination.HARDWARE, Destination.ENGINEERING),
)

private const val TELEGRAM_INVITE_URL =
    "https://t.me/rfsystems?text=Ol%C3%A1!%20Instalei%20o%20NX620v%20Suite%20no%20meu%20roteador%20e%20gostaria%20de%20solicitar%20um%20convite%20para%20ativar%20o%20Boot%20Autom%C3%A1tico."
private const val SELF_HOSTED_GUIDE_URL =
    "https://github.com/londresarthur/nx620v-suite/blob/main/docs/how-to/servidor-nx-acs-self-hosted.md"

private val BOTTOM_DESTINATIONS = listOf(
    Destination.OVERVIEW,
    Destination.RADIO,
    Destination.SPEEDTEST,
    Destination.WIFI,
    Destination.HARDWARE,
)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun NX620vApp(vm: MainViewModel = viewModel()) {
    val state by vm.state.collectAsStateWithLifecycle()
    val drawerState = rememberDrawerState(DrawerValue.Closed)
    val scope = rememberCoroutineScope()
    val snackbarHostState = remember { SnackbarHostState() }
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    var hasPromptedLocalNet by rememberSaveable { mutableStateOf(false) }
    var releaseNotesTarget by remember { mutableStateOf<UpdateRelease?>(null) }

    fun handleInstallStaged(release: UpdateRelease, sessionId: Int) {
        if (!vm.canInstallPackages()) {
            scope.launch {
                snackbarHostState.showSnackbar("Permita instalar apps desconhecidos e toque em Instalar novamente.")
            }
            runCatching { context.startActivity(vm.createInstallPermissionIntent()) }
        } else {
            vm.commitStagedUpdate(release, sessionId)
        }
    }

    val localNetworkLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.RequestPermission(),
    ) { granted ->
        vm.onLocalNetworkPermissionChanged(granted || LocalNetworkPermission.isGranted(context))
    }

    val nxAcsPickerLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.OpenDocument(),
    ) { uri ->
        if (uri != null) {
            val raw = runCatching {
                context.contentResolver.openInputStream(uri)?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }
            }.getOrNull()
            if (!raw.isNullOrBlank()) {
                vm.importNxAcsBundle(raw)
            }
        }
    }

    LaunchedEffect(Unit) {
        if (LocalNetworkPermission.isRequired()) {
            val granted = LocalNetworkPermission.isGranted(context)
            vm.onLocalNetworkPermissionChanged(granted)
            if (!granted && !hasPromptedLocalNet) {
                hasPromptedLocalNet = true
                localNetworkLauncher.launch(LocalNetworkPermission.PERMISSION)
            }
        }
    }

    DisposableEffect(lifecycleOwner, context) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME && LocalNetworkPermission.isRequired()) {
                vm.onLocalNetworkPermissionChanged(LocalNetworkPermission.isGranted(context))
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    LaunchedEffect(state.snackbarMessage) {
        val msg = state.snackbarMessage
        if (msg != null) {
            snackbarHostState.showSnackbar(msg)
            vm.clearSnackbar()
        }
    }

    if (state.showSettingsDialog) {
        RouterSettingsDialog(
            initial = state.config,
            detectedGateway = state.detectedGateway,
            tlsFingerprint = state.tlsFingerprint,
            onDismiss = { vm.openSettings(false) },
            onSave = { vm.saveConfigAndConnect(it) },
            onWakeViaLan = { vm.wakeNxRouterViaLan() },
            onImportNxAcs = { nxAcsPickerLauncher.launch(arrayOf("application/json", "text/plain", "*/*")) },
            onResetCertPin = { vm.resetPinnedCertificate() },
        )
    }

    releaseNotesTarget?.let { rel ->
        ReleaseNotesDialog(
            release = rel,
            onDismiss = { releaseNotesTarget = null },
        )
    }

    state.pendingEnrollInvite?.let { invite ->
        var routerName by remember(invite.ticket) {
            mutableStateOf(invite.label.ifBlank { "NX620v" })
        }
        var adminPass by remember(invite.ticket) { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { if (!state.routerAcsBusy) vm.dismissPendingEnrollInvite() },
            title = { Text("Ativar Boot Automático") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Text(
                        "Sua senha de administrador é cifrada localmente no NX620v com HPKE pós-quântico (ML-KEM-768 + X25519) antes do envio.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    if (invite.enrollUrl.isNotBlank()) {
                        Text(
                            text = "Servidor: ${invite.enrollUrl}",
                            style = MaterialTheme.typography.labelMedium,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                    if (invite.expiresAt.isNotBlank()) {
                        val formattedExp = remember(invite.expiresAt) {
                            runCatching {
                                val dt = Instant.parse(invite.expiresAt).atZone(ZoneId.systemDefault())
                                DateTimeFormatter.ofPattern("dd/MM/yyyy HH:mm").format(dt)
                            }.getOrDefault(invite.expiresAt)
                        }
                        Text(
                            text = if (invite.expired) {
                                "Este convite já expirou."
                            } else {
                                "Convite válido até: $formattedExp"
                            },
                            style = MaterialTheme.typography.labelSmall,
                            color = if (invite.expired) SignalPoor else MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    if (state.nxRouterOffline) {
                        Text(
                            text = "O painel embarcado (nx-router) ainda não está ativo na LAN. Acorde-o primeiro e depois conclua a ativação.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.error,
                        )
                        OutlinedButton(
                            enabled = !state.busy && !state.routerAcsBusy,
                            onClick = { vm.wakeNxRouterViaLan() },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text("Acordar NX620v na LAN")
                        }
                    }
                    OutlinedTextField(
                        value = routerName,
                        onValueChange = { routerName = it },
                        label = { Text("Nome deste roteador") },
                        singleLine = true,
                        enabled = !state.routerAcsBusy,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = adminPass,
                        onValueChange = { adminPass = it },
                        label = { Text("Senha Superadmin") },
                        singleLine = true,
                        enabled = !state.routerAcsBusy,
                        visualTransformation = PasswordVisualTransformation(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    if (state.routerAcsBusy) {
                        LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                    }
                }
            },
            dismissButton = {
                TextButton(
                    enabled = !state.routerAcsBusy,
                    onClick = { vm.dismissPendingEnrollInvite() },
                ) { Text("Cancelar") }
            },
            confirmButton = {
                Button(
                    enabled = !state.routerAcsBusy && !invite.expired && !state.nxRouterOffline,
                    onClick = {
                        vm.enrollRouterWithInvite(
                            ticket = invite.ticket,
                            name = routerName.ifBlank { "NX620v" },
                            adminPass = adminPass,
                        )
                    },
                ) { Text("Ativar") }
            },
        )
    }

    state.tlsPinMismatch?.let { mismatch ->
        AlertDialog(
            onDismissRequest = { vm.dismissTlsPinMismatch() },
            title = { Text("Certificado TLS alterado") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        "O certificado HTTPS do NX620v mudou — isso é normal após reinstalar a suíte do zero ou resetar o roteador. Deseja limpar o certificado salvo e confiar no novo?",
                        style = MaterialTheme.typography.bodySmall,
                    )
                    Text(
                        text = "Anterior: ${mismatch.expectedSha256.take(29)}…\nNovo:     ${mismatch.actualSha256.take(29)}…",
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { vm.dismissTlsPinMismatch() }) {
                    Text("Cancelar")
                }
            },
            confirmButton = {
                Button(onClick = { vm.resetPinnedCertificate() }) {
                    Text("Limpar TLS e reconectar")
                }
            },
        )
    }

    val acsStatus = state.routerAcsStatus
    val showAcsWelcomePrompt =
        state.connected &&
            acsStatus != null &&
            !acsStatus.enrolled &&
            !state.acsPromptDismissedForever &&
            !state.acsPromptDismissedSession &&
            state.pendingEnrollInvite == null &&
            !state.showSettingsDialog &&
            !state.rebootPrompt.pending

    if (showAcsWelcomePrompt) {
        AlertDialog(
            onDismissRequest = { vm.dismissAcsPrompt(forever = false) },
            title = { Text("Ativar Boot Automático no NX620v") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Text(
                        "Com o Boot Automático ativo, o painel desperta sozinho após qualquer reboot ou queda de energia — mesmo sob CGNAT — dispensando reabrir aplicativos no PC ou celular.",
                        style = MaterialTheme.typography.bodySmall,
                    )
                    Text(
                        "Sua senha Superadmin é cifrada localmente no roteador com HPKE pós-quântico, o túnel abre por poucos segundos no boot e você pode desvincular em 1 clique (Kill Switch). Se não pretende hospedar um servidor próprio, solicite um convite gratuito (sujeito à disponibilidade) diretamente ao autor no Telegram.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Button(
                        onClick = {
                            runCatching {
                                context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(TELEGRAM_INVITE_URL)))
                            }
                        },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Icon(Icons.AutoMirrored.Filled.Send, contentDescription = null, modifier = Modifier.size(16.dp))
                        Spacer(Modifier.width(8.dp))
                        Text("Solicitar convite no Telegram (@rfsystems)")
                    }
                    OutlinedButton(
                        onClick = {
                            vm.dismissAcsPrompt(forever = false)
                            vm.selectDestination(Destination.APP)
                        },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text("Já tenho um convite")
                    }
                    TextButton(
                        onClick = {
                            runCatching {
                                context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(SELF_HOSTED_GUIDE_URL)))
                            }
                        },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text("Hospedar servidor próprio (self-hosted)")
                    }
                }
            },
            dismissButton = {
                TextButton(onClick = { vm.dismissAcsPrompt(forever = true) }) {
                    Text("Não mostrar novamente")
                }
            },
            confirmButton = {
                TextButton(onClick = { vm.dismissAcsPrompt(forever = false) }) {
                    Text("Lembrar depois")
                }
            },
        )
    }

    if (state.rebootPrompt.pending && state.rebootPrompt.items.isNotEmpty()) {
        val items = state.rebootPrompt.items
        val itemKeysSig = items.joinToString("|") { it.key }
        var selectedKeys by remember(state.rebootPrompt.bootEpochSec, itemKeysSig) {
            mutableStateOf(items.map { it.key }.toSet())
        }
        AlertDialog(
            onDismissRequest = { /* Require explicit button to dismiss permanently */ },
            title = { Text("Roteador reiniciado") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        "O NX620v reiniciou e perdeu configurações mantidas apenas em RAM. Selecione o que deseja reaplicar agora:",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    items.forEach { item ->
                        val checked = item.key in selectedKeys
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable {
                                    selectedKeys = if (checked) selectedKeys - item.key else selectedKeys + item.key
                                },
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Checkbox(
                                checked = checked,
                                onCheckedChange = { c ->
                                    selectedKeys = if (c) selectedKeys + item.key else selectedKeys - item.key
                                },
                            )
                            Column(modifier = Modifier.weight(1f)) {
                                Text(item.label, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium)
                                Text(item.detail, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }
                }
            },
            dismissButton = {
                TextButton(onClick = { vm.dismissRebootPrompt() }) {
                    Text("Ignorar")
                }
            },
            confirmButton = {
                Button(
                    enabled = selectedKeys.isNotEmpty() && !state.busy,
                    onClick = { vm.applyRebootPrompt(selectedKeys) },
                ) {
                    Text("Aplicar selecionadas")
                }
            },
        )
    }

    ModalNavigationDrawer(
        drawerState = drawerState,
        drawerContent = {
            ModalDrawerSheet(modifier = Modifier.verticalScroll(rememberScrollState())) {
                Spacer(Modifier.height(14.dp))
                Column(modifier = Modifier.padding(horizontal = 24.dp, vertical = 8.dp)) {
                    Text(
                        "NX620v Suite",
                        style = MaterialTheme.typography.titleLarge,
                        fontWeight = FontWeight.Bold,
                    )
                    Text(
                        "${state.config.host} · v${BuildConfig.VERSION_NAME}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }

                val hasUpdateBadge = state.updateStatus is UpdateStatus.Available || state.updateStatus is UpdateStatus.ReadyToInstall

                DRAWER_SECTIONS.forEach { (sectionTitle, destinations) ->
                    HorizontalDivider(
                        modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp),
                        color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f),
                    )
                    Text(
                        text = sectionTitle.uppercase(),
                        style = MaterialTheme.typography.labelSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = MaterialTheme.colorScheme.primary,
                        modifier = Modifier.padding(horizontal = 24.dp, vertical = 4.dp),
                    )
                    destinations.forEach { dest ->
                        NavigationDrawerItem(
                            label = { Text(dest.label) },
                            icon = { Icon(dest.icon(), contentDescription = null) },
                            selected = state.destination == dest,
                            onClick = {
                                vm.selectDestination(dest)
                                scope.launch { drawerState.close() }
                            },
                            modifier = Modifier.padding(NavigationDrawerItemDefaults.ItemPadding),
                        )
                    }
                }

                HorizontalDivider(
                    modifier = Modifier.padding(horizontal = 20.dp, vertical = 8.dp),
                    color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f),
                )
                Text(
                    text = "APLICATIVO",
                    style = MaterialTheme.typography.labelSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = MaterialTheme.colorScheme.primary,
                    modifier = Modifier.padding(horizontal = 24.dp, vertical = 4.dp),
                )
                NavigationDrawerItem(
                    label = { Text("Aplicativo & Atualizações") },
                    icon = { Icon(Destination.APP.icon(), contentDescription = null) },
                    badge = if (hasUpdateBadge) {
                        { StatusPill("NOVA", SignalGood) }
                    } else null,
                    selected = state.destination == Destination.APP,
                    onClick = {
                        vm.selectDestination(Destination.APP)
                        scope.launch { drawerState.close() }
                    },
                    modifier = Modifier.padding(NavigationDrawerItemDefaults.ItemPadding),
                )
                NavigationDrawerItem(
                    label = { Text("Conexão do Roteador") },
                    icon = { Icon(Icons.Filled.Settings, contentDescription = null) },
                    selected = false,
                    onClick = {
                        scope.launch { drawerState.close() }
                        vm.openSettings(true)
                    },
                    modifier = Modifier.padding(NavigationDrawerItemDefaults.ItemPadding),
                )
                Spacer(Modifier.height(16.dp))
            }
        },
    ) {
        Scaffold(
            snackbarHost = { SnackbarHost(snackbarHostState) },
            topBar = {
                Column {
                    TopAppBar(
                        navigationIcon = {
                            IconButton(onClick = { scope.launch { drawerState.open() } }) {
                                Icon(Icons.Filled.Menu, contentDescription = "Menu")
                            }
                        },
                        title = {
                            Text(
                                text = state.destination.label,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                        actions = {
                            StatusPill(
                                text = if (state.connected) state.config.host else "OFFLINE",
                                color = if (state.connected) SignalGood else SignalPoor,
                                modifier = Modifier
                                    .padding(end = 4.dp)
                                    .clickable { vm.openSettings(true) },
                            )
                            IconButton(onClick = { vm.togglePolling() }) {
                                Icon(
                                    if (state.pollingPaused) Icons.Filled.PlayArrow else Icons.Filled.Pause,
                                    contentDescription = "Pause or resume polling",
                                )
                            }
                            IconButton(
                                onClick = {
                                    when (state.destination) {
                                        Destination.WIFI -> vm.refreshWifi()
                                        Destination.HARDWARE -> vm.refreshHardware()
                                        Destination.ESIM -> vm.loadEsim()
                                        Destination.SPEEDTEST -> {
                                            vm.checkOoklaStatus()
                                            vm.refreshNetloadStatus()
                                        }
                                        Destination.ANTENNA -> vm.refreshTelemetryNow(includeExtraRf = true)
                                        else -> vm.refreshTelemetryNow(includeExtraRf = false)
                                    }
                                },
                                enabled = !state.busy && !state.netloadBusy,
                            ) {
                                Icon(Icons.Filled.Refresh, contentDescription = "Refresh")
                            }
                        },
                    )
                    if (state.busy) {
                        LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                    }
                    if (state.destination != Destination.APP) {
                        UpdateBanner(
                            status = state.updateStatus,
                            onDownload = { vm.downloadAndStageUpdate(it) },
                            onInstall = { rel, sid -> handleInstallStaged(rel, sid) },
                            onShowNotes = { releaseNotesTarget = it },
                            onDismiss = { vm.dismissUpdateBanner() },
                        )
                    }
                    if (state.bootstrapStatus.isNotBlank()) {
                        Surface(
                            color = MaterialTheme.colorScheme.secondaryContainer,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                text = state.bootstrapStatus,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSecondaryContainer,
                                modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
                            )
                        }
                    } else if (state.nxRouterOffline && state.config.useEmbeddedDaemon && state.localNetworkGranted) {
                        Surface(
                            color = MaterialTheme.colorScheme.tertiaryContainer,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 16.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = "nx-router offline em ${state.config.host}:${state.config.routerPort}",
                                        style = MaterialTheme.typography.labelLarge,
                                        fontWeight = FontWeight.SemiBold,
                                        color = MaterialTheme.colorScheme.onTertiaryContainer,
                                    )
                                    Text(
                                        text = "Se o roteador ligou sem internet, inicie o serviço pela LAN.",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.onTertiaryContainer,
                                    )
                                }
                                TextButton(
                                    onClick = {
                                        if (state.config.password.isNotBlank()) {
                                            vm.wakeNxRouterViaLan()
                                        } else {
                                            vm.openSettings(true)
                                        }
                                    },
                                    enabled = !state.busy,
                                ) {
                                    Text(
                                        text = if (state.config.password.isNotBlank()) "Iniciar via LAN" else "Configurar",
                                        fontWeight = FontWeight.SemiBold,
                                        color = MaterialTheme.colorScheme.onTertiaryContainer,
                                    )
                                }
                            }
                        }
                    }
                    if (!state.localNetworkGranted && LocalNetworkPermission.isRequired()) {
                        val canPromptAgain = !hasPromptedLocalNet ||
                            LocalNetworkPermission.shouldShowRationale(context)
                        LocalNetworkPermissionBanner(
                            canPromptAgain = canPromptAgain,
                            onGrantClick = {
                                if (canPromptAgain) {
                                    hasPromptedLocalNet = true
                                    localNetworkLauncher.launch(LocalNetworkPermission.PERMISSION)
                                } else {
                                    runCatching { context.startActivity(LocalNetworkPermission.createAppSettingsIntent(context)) }
                                }
                            },
                            onOpenSettingsClick = {
                                runCatching { context.startActivity(LocalNetworkPermission.createAppSettingsIntent(context)) }
                            },
                        )
                    }
                }
            },
            bottomBar = {
                NavigationBar {
                    BOTTOM_DESTINATIONS.forEach { dest ->
                        NavigationBarItem(
                            selected = state.destination == dest,
                            onClick = { vm.selectDestination(dest) },
                            icon = { Icon(dest.icon(), contentDescription = dest.label) },
                            label = { Text(dest.label, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) },
                        )
                    }
                }
            },
        ) { innerPadding ->
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(innerPadding),
            ) {
                when (state.destination) {
                    Destination.OVERVIEW -> OverviewScreen(state, onNavigate = { vm.selectDestination(it) })
                    Destination.RADIO -> RadioScreen(state, vm)
                    Destination.ANTENNA -> AntennaScreen(state, vm)
                    Destination.HARDWARE -> HardwareScreen(state, vm)
                    Destination.WIFI -> WifiScreen(state, vm)
                    Destination.SPEEDTEST -> SpeedtestScreen(state, vm)
                    Destination.STARLINK -> StarlinkScreen(state, vm)
                    Destination.ESIM -> EsimScreen(state, vm)
                    Destination.COMMS -> CommsScreen(state, vm)
                    Destination.ENGINEERING -> EngineeringScreen(state, vm)
                    Destination.APP -> AppInfoScreen(
                        state = state,
                        vm = vm,
                        onInstallStaged = { rel, sid -> handleInstallStaged(rel, sid) },
                        onShowReleaseNotes = { releaseNotesTarget = it },
                    )
                }
            }
        }
    }
}

@Composable
private fun LocalNetworkPermissionBanner(
    canPromptAgain: Boolean,
    onGrantClick: () -> Unit,
    onOpenSettingsClick: () -> Unit,
) {
    Surface(
        color = MaterialTheme.colorScheme.errorContainer,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Icon(
                imageVector = Icons.Filled.WifiOff,
                contentDescription = null,
                tint = MaterialTheme.colorScheme.onErrorContainer,
            )
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = "Local network access required",
                    style = MaterialTheme.typography.labelLarge,
                    fontWeight = FontWeight.SemiBold,
                    color = MaterialTheme.colorScheme.onErrorContainer,
                )
                Text(
                    text = "Allow local network access so the app can reach your router over LAN.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onErrorContainer,
                )
            }
            if (canPromptAgain) {
                TextButton(onClick = onGrantClick) {
                    Text(
                        text = "Allow",
                        color = MaterialTheme.colorScheme.onErrorContainer,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            } else {
                TextButton(onClick = onOpenSettingsClick) {
                    Text(
                        text = "Settings",
                        color = MaterialTheme.colorScheme.onErrorContainer,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        }
    }
}
