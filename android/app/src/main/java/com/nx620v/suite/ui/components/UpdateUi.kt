package com.nx620v.suite.ui.components

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.OpenInBrowser
import androidx.compose.material.icons.filled.SystemUpdate
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.nx620v.suite.BuildConfig
import com.nx620v.suite.data.UpdateRelease
import com.nx620v.suite.data.UpdateStatus

@Composable
fun UpdateBanner(
    status: UpdateStatus,
    onDownload: (UpdateRelease) -> Unit,
    onInstall: (UpdateRelease, Int) -> Unit,
    onShowNotes: (UpdateRelease) -> Unit,
    onDismiss: () -> Unit,
) {
    val context = LocalContext.current
    when (status) {
        is UpdateStatus.Available -> {
            Surface(
                color = MaterialTheme.colorScheme.primaryContainer,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(
                        Icons.Filled.SystemUpdate,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.onPrimaryContainer,
                    )
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = "Nova versão v${status.release.versionName}",
                            style = MaterialTheme.typography.labelLarge,
                            fontWeight = FontWeight.SemiBold,
                            color = MaterialTheme.colorScheme.onPrimaryContainer,
                        )
                        Text(
                            text = "Toque para baixar e instalar via atualização rápida.",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onPrimaryContainer,
                        )
                    }
                    TextButton(onClick = { onShowNotes(status.release) }) {
                        Text("Novidades", color = MaterialTheme.colorScheme.onPrimaryContainer)
                    }
                    Button(onClick = { onDownload(status.release) }) {
                        Text("Baixar")
                    }
                    IconButton(onClick = onDismiss) {
                        Icon(
                            Icons.Filled.Close,
                            contentDescription = "Fechar",
                            tint = MaterialTheme.colorScheme.onPrimaryContainer,
                        )
                    }
                }
            }
        }

        is UpdateStatus.UpdatingRouter -> {
            Surface(
                color = MaterialTheme.colorScheme.secondaryContainer,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(
                        text = status.detail,
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                    )
                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                }
            }
        }

        is UpdateStatus.Downloading -> {
            val frac = if (status.totalBytes > 0L) (status.downloadedBytes.toFloat() / status.totalBytes.toFloat()).coerceIn(0f, 1f) else 0f
            val pct = (frac * 100).toInt()
            Surface(
                color = MaterialTheme.colorScheme.secondaryContainer,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(
                        text = "Baixando v${status.release.versionName} ($pct%)…",
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                    )
                    LinearProgressIndicator(progress = { frac }, modifier = Modifier.fillMaxWidth())
                }
            }
        }

        is UpdateStatus.Staging -> {
            Surface(
                color = MaterialTheme.colorScheme.secondaryContainer,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(
                        text = status.detail,
                        style = MaterialTheme.typography.labelMedium,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                    )
                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                }
            }
        }

        is UpdateStatus.ReadyToInstall -> {
            Surface(
                color = MaterialTheme.colorScheme.tertiaryContainer,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(
                        Icons.Filled.SystemUpdate,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.onTertiaryContainer,
                    )
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = "v${status.release.versionName} pronta para instalar",
                            style = MaterialTheme.typography.labelLarge,
                            fontWeight = FontWeight.SemiBold,
                            color = MaterialTheme.colorScheme.onTertiaryContainer,
                        )
                        Text(
                            text = "APK verificado e pré-carregado com perfil ART.",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onTertiaryContainer,
                        )
                    }
                    Button(onClick = { onInstall(status.release, status.sessionId) }) {
                        Text("Instalar")
                    }
                }
            }
        }

        is UpdateStatus.Error -> {
            Surface(
                color = MaterialTheme.colorScheme.errorContainer,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = status.message,
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onErrorContainer,
                        modifier = Modifier.weight(1f),
                    )
                    status.release?.releaseUrl?.takeIf { it.startsWith("https://", ignoreCase = true) }?.let { url ->
                        TextButton(
                            onClick = {
                                runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url))) }
                            },
                        ) {
                            Text("GitHub", color = MaterialTheme.colorScheme.onErrorContainer)
                        }
                    }
                    IconButton(onClick = onDismiss) {
                        Icon(
                            Icons.Filled.Close,
                            contentDescription = "Fechar",
                            tint = MaterialTheme.colorScheme.onErrorContainer,
                        )
                    }
                }
            }
        }

        else -> Unit
    }
}

@Composable
fun ReleaseNotesDialog(
    release: UpdateRelease,
    onDismiss: () -> Unit,
) {
    val context = LocalContext.current
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Novidades · v${release.versionName}") },
        text = {
            Column(
                modifier = Modifier.verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = release.releaseNotes.ifBlank { "Sem notas de versão detalhadas." },
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        },
        dismissButton = {
            if (release.releaseUrl.startsWith("https://", ignoreCase = true)) {
                TextButton(
                    onClick = {
                        runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(release.releaseUrl))) }
                    },
                ) {
                    Icon(Icons.Filled.OpenInBrowser, contentDescription = null)
                    Text(" GitHub")
                }
            }
        },
        confirmButton = {
            TextButton(onClick = onDismiss) { Text("Fechar") }
        },
    )
}

@Composable
fun UpdateSettingsSection(
    updateStatus: UpdateStatus,
    autoDownload: Boolean,
    onToggleAutoDownload: (Boolean) -> Unit,
    onCheckUpdates: () -> Unit,
    onDownload: (UpdateRelease) -> Unit,
    onInstall: (UpdateRelease, Int) -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f))
        Text(
            text = "Versão e Atualizações",
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.SemiBold,
        )
        Text(
            text = "v${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE} · ${BuildConfig.GIT_COMMIT})",
            style = MaterialTheme.typography.labelSmall,
            fontFamily = FontFamily.Monospace,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text("Baixar atualizações automaticamente", style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
            Switch(checked = autoDownload, onCheckedChange = onToggleAutoDownload)
        }
        when (updateStatus) {
            is UpdateStatus.Checking -> {
                Text("Verificando GitHub Releases…", style = MaterialTheme.typography.labelSmall)
            }
            is UpdateStatus.UpToDate -> {
                Text("Você já está na versão mais recente.", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
            }
            is UpdateStatus.UpdatingRouter -> {
                Text(updateStatus.detail, style = MaterialTheme.typography.labelSmall)
                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            }
            is UpdateStatus.Available -> {
                Button(onClick = { onDownload(updateStatus.release) }, modifier = Modifier.fillMaxWidth()) {
                    Icon(Icons.Filled.Download, contentDescription = null)
                    Text(" Baixar v${updateStatus.release.versionName}")
                }
            }
            is UpdateStatus.ReadyToInstall -> {
                Button(onClick = { onInstall(updateStatus.release, updateStatus.sessionId) }, modifier = Modifier.fillMaxWidth()) {
                    Icon(Icons.Filled.SystemUpdate, contentDescription = null)
                    Text(" Instalar v${updateStatus.release.versionName}")
                }
            }
            else -> Unit
        }
        OutlinedButton(
            onClick = onCheckUpdates,
            enabled = updateStatus !is UpdateStatus.Checking &&
                updateStatus !is UpdateStatus.UpdatingRouter &&
                updateStatus !is UpdateStatus.Downloading &&
                updateStatus !is UpdateStatus.Staging,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Text("Verificar atualizações")
        }
    }
}
