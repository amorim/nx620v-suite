package com.nx620v.suite.ui.screens

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.OpenInNew
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.NewReleases
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Restore
import androidx.compose.material.icons.filled.Router
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.SystemUpdate
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.path
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.nx620v.suite.BuildConfig
import com.nx620v.suite.data.UpdateRelease
import com.nx620v.suite.data.UpdateStatus
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.SignalPoor
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

private val GitHubIcon: ImageVector by lazy {
    ImageVector.Builder(
        name = "GitHubMark",
        defaultWidth = 24.dp,
        defaultHeight = 24.dp,
        viewportWidth = 24f,
        viewportHeight = 24f,
    ).apply {
        path(fill = SolidColor(Color.Black)) {
            moveTo(12f, 2f)
            curveTo(6.48f, 2f, 2f, 6.58f, 2f, 12.26f)
            curveTo(2f, 16.79f, 4.87f, 20.64f, 8.84f, 22f)
            curveTo(9.34f, 22.09f, 9.52f, 21.78f, 9.52f, 21.52f)
            curveTo(9.52f, 21.28f, 9.51f, 20.49f, 9.51f, 19.65f)
            curveTo(6.73f, 20.27f, 6.14f, 18.43f, 6.14f, 18.43f)
            curveTo(5.68f, 17.25f, 5.03f, 16.94f, 5.03f, 16.94f)
            curveTo(4.12f, 16.3f, 5.1f, 16.31f, 5.1f, 16.31f)
            curveTo(6.1f, 16.38f, 6.63f, 17.37f, 6.63f, 17.37f)
            curveTo(7.52f, 18.93f, 8.97f, 18.48f, 9.54f, 18.22f)
            curveTo(9.63f, 17.56f, 9.89f, 17.11f, 10.18f, 16.86f)
            curveTo(7.96f, 16.6f, 5.62f, 15.72f, 5.62f, 11.78f)
            curveTo(5.62f, 10.66f, 6.01f, 9.74f, 6.65f, 9.03f)
            curveTo(6.55f, 8.77f, 6.2f, 7.72f, 6.75f, 6.31f)
            curveTo(6.75f, 6.31f, 7.59f, 6.03f, 9.5f, 7.36f)
            curveTo(10.3f, 7.13f, 11.15f, 7.02f, 12f, 7.02f)
            curveTo(12.85f, 7.02f, 13.7f, 7.13f, 14.5f, 7.36f)
            curveTo(16.41f, 6.03f, 17.25f, 6.31f, 17.25f, 6.31f)
            curveTo(17.8f, 7.72f, 17.45f, 8.77f, 17.35f, 9.03f)
            curveTo(17.99f, 9.74f, 18.38f, 10.66f, 18.38f, 11.78f)
            curveTo(18.38f, 15.73f, 16.04f, 16.6f, 13.81f, 16.85f)
            curveTo(14.17f, 17.17f, 14.5f, 17.79f, 14.5f, 18.75f)
            curveTo(14.5f, 20.12f, 14.49f, 21.22f, 14.49f, 21.52f)
            curveTo(14.49f, 21.78f, 14.67f, 22.1f, 15.18f, 22f)
            curveTo(19.14f, 20.64f, 22f, 16.79f, 22f, 12.26f)
            curveTo(22f, 6.58f, 17.52f, 2f, 12f, 2f)
            close()
        }
    }.build()
}

@Composable
fun AppInfoScreen(
    state: AppUiState,
    vm: MainViewModel,
    onInstallStaged: (UpdateRelease, Int) -> Unit,
    onShowReleaseNotes: (UpdateRelease) -> Unit,
) {
    val context = LocalContext.current
    val status = state.updateStatus
    val routerUpd = state.routerUpdateStatus
    val routerAcs = state.routerAcsStatus
    var confirmRouterApply by remember { mutableStateOf(false) }
    var confirmRouterRollback by remember { mutableStateOf(false) }
    var showAcsEnrollDialog by remember { mutableStateOf(false) }
    var confirmAcsRevoke by remember { mutableStateOf(false) }
    var acsTicketInput by remember { mutableStateOf("") }
    var acsNameInput by remember { mutableStateOf("NX620v") }
    val repoUrl = "https://github.com/${BuildConfig.GITHUB_REPO}"
    val releasesUrl = "$repoUrl/releases"

    LaunchedEffect(state.connected) {
        if (state.connected) {
            vm.refreshRouterUpdateStatus()
            vm.refreshRouterAcsStatus()
        }
    }

    if (showAcsEnrollDialog) {
        AlertDialog(
            onDismissRequest = { if (!state.routerAcsBusy) showAcsEnrollDialog = false },
            title = { Text("Ativar Boot Automático") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "Cole o link ou token de convite (nxinv1.). Sua senha /superadmin será cifrada localmente no roteador com HPKE pós-quântico antes do envio.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    OutlinedTextField(
                        value = acsTicketInput,
                        onValueChange = { acsTicketInput = it },
                        label = { Text("Link ou token de convite") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = acsNameInput,
                        onValueChange = { acsNameInput = it },
                        label = { Text("Nome do roteador") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            },
            confirmButton = {
                Button(
                    enabled = !state.routerAcsBusy && acsTicketInput.isNotBlank(),
                    onClick = {
                        vm.enrollRouterWithInvite(acsTicketInput, acsNameInput, state.config.password)
                        showAcsEnrollDialog = false
                        acsTicketInput = ""
                    },
                ) { Text("Ativar") }
            },
            dismissButton = {
                TextButton(
                    enabled = !state.routerAcsBusy,
                    onClick = { showAcsEnrollDialog = false },
                ) { Text("Cancelar") }
            },
        )
    }

    if (confirmAcsRevoke) {
        AlertDialog(
            onDismissRequest = { confirmAcsRevoke = false },
            title = { Text("Desvincular Boot Automático") },
            text = {
                Text("Remover IPSec/TR-069 deste NX620v e apagar as credenciais do cofre remoto?")
            },
            confirmButton = {
                Button(
                    onClick = {
                        confirmAcsRevoke = false
                        vm.revokeRouterAcs()
                    },
                ) { Text("Desvincular") }
            },
            dismissButton = {
                TextButton(onClick = { confirmAcsRevoke = false }) { Text("Cancelar") }
            },
        )
    }

    if (confirmRouterApply && routerUpd != null) {
        AlertDialog(
            onDismissRequest = { confirmRouterApply = false },
            title = { Text("Atualizar painel no roteador") },
            text = {
                Text(
                    "Baixar e instalar a versão v${routerUpd.latestVersion} diretamente no NX620v? " +
                        "O painel será reiniciado por alguns segundos.",
                )
            },
            confirmButton = {
                Button(
                    onClick = {
                        confirmRouterApply = false
                        vm.applyRouterUpdate()
                    },
                ) { Text("Atualizar agora") }
            },
            dismissButton = {
                TextButton(onClick = { confirmRouterApply = false }) { Text("Cancelar") }
            },
        )
    }

    if (confirmRouterRollback) {
        AlertDialog(
            onDismissRequest = { confirmRouterRollback = false },
            title = { Text("Reverter versão anterior") },
            text = {
                Text("Restaurar a versão anterior do painel salva em /data/nx-router/ no roteador?")
            },
            confirmButton = {
                Button(
                    onClick = {
                        confirmRouterRollback = false
                        vm.rollbackRouterUpdate()
                    },
                ) { Text("Reverter") }
            },
            dismissButton = {
                TextButton(onClick = { confirmRouterRollback = false }) { Text("Cancelar") }
            },
        )
    }

    fun openUrl(url: String) {
        if (!url.startsWith("https://", ignoreCase = true)) return
        runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url))) }
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // Card 1: Identidade do Aplicativo & GitHub
        item {
            SectionCard(title = "NX620v Suite", icon = Icons.Filled.Info) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(14.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(54.dp)
                            .clip(RoundedCornerShape(16.dp))
                            .background(MaterialTheme.colorScheme.primaryContainer),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = "NX",
                            style = MaterialTheme.typography.titleLarge,
                            fontWeight = FontWeight.Bold,
                            color = MaterialTheme.colorScheme.onPrimaryContainer,
                        )
                    }
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            text = "NX620v Suite",
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.Bold,
                        )
                        Text(
                            text = "v${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE} · ${BuildConfig.GIT_COMMIT})",
                            style = MaterialTheme.typography.bodySmall,
                            fontFamily = FontFamily.Monospace,
                            color = MaterialTheme.colorScheme.primary,
                        )
                        Text(
                            text = "TP-Link NX620v · RG500L-EU (T750) + MT7915",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }

                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.45f))

                Surface(
                    shape = RoundedCornerShape(14.dp),
                    color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.45f),
                    modifier = Modifier
                        .fillMaxWidth()
                        .clickable { openUrl(repoUrl) },
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 14.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Icon(
                            imageVector = GitHubIcon,
                            contentDescription = "GitHub",
                            tint = MaterialTheme.colorScheme.onSurface,
                            modifier = Modifier.size(24.dp),
                        )
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = "Repositório no GitHub",
                                style = MaterialTheme.typography.bodyMedium,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                text = BuildConfig.GITHUB_REPO,
                                style = MaterialTheme.typography.labelSmall,
                                fontFamily = FontFamily.Monospace,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        Icon(
                            imageVector = Icons.AutoMirrored.Filled.OpenInNew,
                            contentDescription = "Abrir GitHub",
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.size(18.dp),
                        )
                    }
                }
            }
        }

        // Card 2: Atualizações Rápidas OTA
        item {
            val (pillText, pillColor) = when (status) {
                is UpdateStatus.Checking -> "VERIFICANDO" to MaterialTheme.colorScheme.primary
                is UpdateStatus.UpToDate -> "ATUALIZADO" to SignalGood
                is UpdateStatus.Available -> "v${status.release.versionName}" to SignalFair
                is UpdateStatus.UpdatingRouter -> "ROTEADOR" to MaterialTheme.colorScheme.primary
                is UpdateStatus.Downloading -> "BAIXANDO" to MaterialTheme.colorScheme.primary
                is UpdateStatus.Staging -> "PREPARANDO" to MaterialTheme.colorScheme.primary
                is UpdateStatus.ReadyToInstall -> "PRONTO" to SignalGood
                is UpdateStatus.Error -> "ERRO" to SignalPoor
                is UpdateStatus.Idle -> "v${BuildConfig.VERSION_NAME}" to MaterialTheme.colorScheme.outline
            }
            val busyUpdate = status is UpdateStatus.Checking ||
                status is UpdateStatus.UpdatingRouter ||
                status is UpdateStatus.Downloading ||
                status is UpdateStatus.Staging

            SectionCard(
                title = "Atualizações do Aplicativo",
                icon = Icons.Filled.SystemUpdate,
                trailing = { StatusPill(pillText, pillColor) },
            ) {
                Surface(
                    shape = RoundedCornerShape(14.dp),
                    color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.45f),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        when (status) {
                            is UpdateStatus.Idle -> {
                                Text(
                                    text = "Verifique o GitHub Releases para baixar e instalar novas versões diretamente pelo aplicativo.",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            is UpdateStatus.Checking -> {
                                Text(
                                    text = "Consultando última release no GitHub…",
                                    style = MaterialTheme.typography.bodySmall,
                                )
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                            }
                            is UpdateStatus.UpToDate -> {
                                val fmt = SimpleDateFormat("HH:mm", Locale.getDefault())
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Icon(Icons.Filled.CheckCircle, contentDescription = null, tint = SignalGood, modifier = Modifier.size(20.dp))
                                    Column {
                                        Text(
                                            text = "Você está na versão mais recente",
                                            style = MaterialTheme.typography.bodyMedium,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                        Text(
                                            text = "Verificado às ${fmt.format(Date(status.checkedAtMs))}",
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                    }
                                }
                            }
                            is UpdateStatus.Available -> {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Icon(Icons.Filled.NewReleases, contentDescription = null, tint = SignalFair, modifier = Modifier.size(22.dp))
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(
                                            text = "Nova versão v${status.release.versionName} disponível",
                                            style = MaterialTheme.typography.bodyMedium,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                        val mb = if (status.release.apkSize > 0L) {
                                            String.format(Locale.US, "%.1f MB · ", status.release.apkSize / (1024.0 * 1024.0))
                                        } else ""
                                        Text(
                                            text = "${mb}APK verificado com SHA-256 e pré-carregamento ART.",
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                    }
                                }
                                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    Button(
                                        onClick = { vm.downloadAndStageUpdate(status.release) },
                                        modifier = Modifier.weight(1f),
                                    ) {
                                        Icon(Icons.Filled.Download, contentDescription = null, modifier = Modifier.size(18.dp))
                                        Spacer(Modifier.width(6.dp))
                                        Text("Baixar v${status.release.versionName}")
                                    }
                                    OutlinedButton(onClick = { onShowReleaseNotes(status.release) }) {
                                        Text("Novidades")
                                    }
                                }
                            }
                            is UpdateStatus.UpdatingRouter -> {
                                Text(
                                    text = status.detail,
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = FontWeight.Medium,
                                )
                                Text(
                                    text = "A suíte embarcada no NX620v é atualizada primeiro antes de instalar a nova versão do aplicativo.",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                            }
                            is UpdateStatus.Downloading -> {
                                if (status.totalBytes > 0L) {
                                    val frac = (status.downloadedBytes.toFloat() / status.totalBytes.toFloat()).coerceIn(0f, 1f)
                                    val pct = (frac * 100).toInt()
                                    Text(
                                        text = "Baixando v${status.release.versionName} ($pct%)…",
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                    )
                                    LinearProgressIndicator(progress = { frac }, modifier = Modifier.fillMaxWidth())
                                } else {
                                    Text(
                                        text = "Baixando v${status.release.versionName}…",
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                    )
                                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                                }
                            }
                            is UpdateStatus.Staging -> {
                                Text(
                                    text = status.detail,
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = FontWeight.Medium,
                                )
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                            }
                            is UpdateStatus.ReadyToInstall -> {
                                Text(
                                    text = "v${status.release.versionName} pronta para instalar",
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = FontWeight.SemiBold,
                                    color = SignalGood,
                                )
                                Text(
                                    text = "APK verificado e pré-carregado na sessão PackageInstaller com perfil ART.",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    Button(
                                        onClick = { onInstallStaged(status.release, status.sessionId) },
                                        modifier = Modifier.weight(1f),
                                    ) {
                                        Icon(Icons.Filled.SystemUpdate, contentDescription = null, modifier = Modifier.size(18.dp))
                                        Spacer(Modifier.width(6.dp))
                                        Text("Instalar agora")
                                    }
                                    OutlinedButton(onClick = { onShowReleaseNotes(status.release) }) {
                                        Text("Novidades")
                                    }
                                }
                            }
                            is UpdateStatus.Error -> {
                                Text(
                                    text = status.message,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = SignalPoor,
                                )
                                status.release?.let { rel ->
                                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        OutlinedButton(onClick = { vm.downloadAndStageUpdate(rel) }) {
                                            Text("Tentar novamente")
                                        }
                                        if (rel.releaseUrl.isNotBlank()) {
                                            TextButton(onClick = { openUrl(rel.releaseUrl) }) {
                                                Text("Abrir no GitHub")
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(modifier = Modifier.weight(1f)) {
                        Text("Download automático", style = MaterialTheme.typography.bodyMedium)
                        Text(
                            text = "Baixa novas versões em segundo plano ao abrir o app",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    Switch(
                        checked = state.autoDownloadUpdates,
                        onCheckedChange = { vm.setAutoDownloadUpdates(it) },
                    )
                }

                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    FilledTonalButton(
                        onClick = { vm.checkForAppUpdates(manual = true) },
                        enabled = !busyUpdate,
                        modifier = Modifier.weight(1f),
                    ) {
                        Icon(Icons.Filled.Refresh, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(Modifier.width(6.dp))
                        Text("Verificar atualizações")
                    }
                    OutlinedButton(onClick = { openUrl(releasesUrl) }) {
                        Text("Releases")
                    }
                }
            }
        }

        // Card 3: Painel no Roteador (nx-router) — Atualização Standalone
        item {
            val rBusy = state.routerUpdateBusy || (routerUpd?.checking == true) || (routerUpd?.applying == true)
            val (rPillText, rPillColor) = when {
                !state.connected || routerUpd == null -> "OFFLINE" to MaterialTheme.colorScheme.outline
                routerUpd.applying -> "ATUALIZANDO" to MaterialTheme.colorScheme.primary
                routerUpd.checking -> "VERIFICANDO" to MaterialTheme.colorScheme.primary
                routerUpd.updateAvailable -> "v${routerUpd.latestVersion}" to SignalFair
                routerUpd.error.isNotBlank() -> "ERRO" to SignalPoor
                else -> "v${routerUpd.currentVersion.ifBlank { "-" }}" to SignalGood
            }

            SectionCard(
                title = "Painel no Roteador (nx-router)",
                icon = Icons.Filled.Router,
                trailing = { StatusPill(rPillText, rPillColor) },
            ) {
                if (!state.connected || routerUpd == null) {
                    Text(
                        text = "Conecte-se ao nx-router na rede local para gerenciar atualizações do painel embarcado.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                } else {
                    Surface(
                        shape = RoundedCornerShape(14.dp),
                        color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.45f),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            when {
                                routerUpd.applying -> {
                                    Text(
                                        text = "Baixando e aplicando atualização no roteador…",
                                        style = MaterialTheme.typography.bodySmall,
                                        fontWeight = FontWeight.Medium,
                                    )
                                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                                }
                                routerUpd.checking -> {
                                    Text(
                                        text = "Verificando novas versões para o NX620v…",
                                        style = MaterialTheme.typography.bodySmall,
                                    )
                                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                                }
                                routerUpd.updateAvailable -> {
                                    Text(
                                        text = "Nova versão v${routerUpd.latestVersion} disponível",
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                    Text(
                                        text = "Atual: v${routerUpd.currentVersion} · Download direto pelo roteador com verificação SHA-256.",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                    Button(
                                        onClick = { confirmRouterApply = true },
                                        enabled = !rBusy,
                                        modifier = Modifier.fillMaxWidth(),
                                    ) {
                                        Icon(Icons.Filled.Download, contentDescription = null, modifier = Modifier.size(18.dp))
                                        Spacer(Modifier.width(6.dp))
                                        Text("Atualizar roteador para v${routerUpd.latestVersion}")
                                    }
                                }
                                else -> {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Icon(Icons.Filled.CheckCircle, contentDescription = null, tint = SignalGood, modifier = Modifier.size(20.dp))
                                        Text(
                                            text = "Painel atualizado (v${routerUpd.currentVersion})",
                                            style = MaterialTheme.typography.bodyMedium,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                }
                            }
                            if (routerUpd.error.isNotBlank()) {
                                Text(
                                    text = routerUpd.error,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = SignalPoor,
                                )
                            }
                        }
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("Aplicar atualizações automaticamente", style = MaterialTheme.typography.bodyMedium)
                            Text(
                                text = "O roteador verifica novas versões periodicamente; ative para aplicar sem confirmação",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        Switch(
                            checked = routerUpd.autoUpdate,
                            enabled = !rBusy,
                            onCheckedChange = { vm.setRouterAutoUpdate(it) },
                        )
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        FilledTonalButton(
                            onClick = { vm.checkRouterUpdate() },
                            enabled = !rBusy,
                            modifier = Modifier.weight(1f),
                        ) {
                            Icon(Icons.Filled.Refresh, contentDescription = null, modifier = Modifier.size(18.dp))
                            Spacer(Modifier.width(6.dp))
                            Text("Verificar agora")
                        }
                        if (routerUpd.hasRollback) {
                            OutlinedButton(
                                onClick = { confirmRouterRollback = true },
                                enabled = !rBusy,
                            ) {
                                Icon(Icons.Filled.Restore, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(Modifier.width(6.dp))
                                Text("Reverter")
                            }
                        }
                    }
                }
            }
        }

        // Card 4a: Persistência pós-boot (para todos os usuários)
        if (state.connected) {
            item {
                val rp = state.rebootPrompt
                val modeLabel = when (rp.mode) {
                    "auto" -> "AUTOMÁTICO"
                    "prompt" -> "PERGUNTAR"
                    else -> "DESLIGADO"
                }
                SectionCard(
                    title = "Persistência pós-boot",
                    icon = Icons.Filled.Restore,
                    trailing = {
                        StatusPill(
                            text = modeLabel,
                            color = when (rp.mode) {
                                "auto" -> SignalGood
                                "prompt" -> SignalFair
                                else -> MaterialTheme.colorScheme.outline
                            },
                        )
                    },
                ) {
                    Text(
                        text = "Ajustes salvos para reaplicação após reinício: ${rp.items.size}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    OutlinedButton(
                        onClick = { vm.openBootProfileDialog() },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text("Gerenciar persistência pós-boot")
                    }
                }
            }
        }

        // Card 4b: Boot Automático (nx-acs) — Convite HPKE & Kill Switch
        if (state.connected && routerAcs != null) {
            item {
                SectionCard(
                    title = "Boot Automático (nx-acs)",
                    icon = Icons.Filled.Router,
                    trailing = {
                        StatusPill(
                            if (routerAcs.enrolled) "ATIVO" else "INATIVO",
                            if (routerAcs.enrolled) SignalGood else MaterialTheme.colorScheme.outline,
                        )
                    },
                ) {
                    if (routerAcs.enrolled) {
                        Text(
                            text = "${routerAcs.name.ifBlank { routerAcs.deviceUid }} · ${routerAcs.mgmtIp}",
                            style = MaterialTheme.typography.bodySmall,
                            fontFamily = FontFamily.Monospace,
                        )
                        OutlinedButton(
                            onClick = { confirmAcsRevoke = true },
                            enabled = !state.routerAcsBusy,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text("Desvincular (Kill Switch)")
                        }
                    } else {
                        Text(
                            text = "Ative com um link de convite para despertar a suíte automaticamente após reboots sob CGNAT.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        FilledTonalButton(
                            onClick = { showAcsEnrollDialog = true },
                            enabled = !state.routerAcsBusy,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text("Ativar com convite")
                        }
                        OutlinedButton(
                            onClick = {
                                openUrl(
                                    "https://t.me/rfsystems?text=Ol%C3%A1!%20Instalei%20o%20NX620v%20Suite%20no%20meu%20roteador%20e%20gostaria%20de%20solicitar%20um%20convite%20para%20ativar%20o%20Boot%20Autom%C3%A1tico.",
                                )
                            },
                            enabled = !state.routerAcsBusy,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Icon(Icons.AutoMirrored.Filled.Send, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(Modifier.width(8.dp))
                            Text("Solicitar convite no Telegram (@rfsystems)")
                        }
                    }
                }
            }
        }

        // Card 5: Atalho de Conexão com o Roteador
        item {
            SectionCard(title = "Conexão do Roteador", icon = Icons.Filled.Router) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = "${state.config.host}:${state.config.sshPort}",
                            style = MaterialTheme.typography.bodyMedium,
                            fontFamily = FontFamily.Monospace,
                            fontWeight = FontWeight.SemiBold,
                        )
                        Text(
                            text = "Usuário: ${state.config.username} · Polling: ${state.config.pollIntervalSec}s",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    FilledTonalButton(onClick = { vm.openSettings(true) }) {
                        Icon(Icons.Filled.Settings, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(Modifier.width(6.dp))
                        Text("Configurar")
                    }
                }
            }
        }

        item { Spacer(Modifier.height(12.dp)) }
    }
}
