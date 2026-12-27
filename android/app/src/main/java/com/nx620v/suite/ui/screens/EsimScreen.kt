package com.nx620v.suite.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.SimCard
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.EsimProfile
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalGood
import java.util.Locale

@Composable
fun EsimScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val esim = state.esim
    var editingNick by remember { mutableStateOf<EsimProfile?>(null) }
    var deletingProf by remember { mutableStateOf<EsimProfile?>(null) }

    editingNick?.let { prof ->
        var nick by remember(prof.iccid) { mutableStateOf(prof.nickname) }
        AlertDialog(
            onDismissRequest = { editingNick = null },
            title = { Text("Profile Nickname") },
            text = {
                val byteLen = nick.trim().toByteArray(Charsets.UTF_8).size
                OutlinedTextField(
                    value = nick,
                    onValueChange = { nick = it },
                    label = { Text("Nickname ($byteLen/64 bytes)") },
                    isError = byteLen > 64,
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
            },
            dismissButton = { TextButton(onClick = { editingNick = null }) { Text("Cancel") } },
            confirmButton = {
                Button(
                    onClick = {
                        vm.setEsimNickname(prof.iccid, nick)
                        editingNick = null
                    },
                    enabled = !state.busy && nick.trim().toByteArray(Charsets.UTF_8).size <= 64,
                ) { Text("Save") }
            },
        )
    }

    deletingProf?.let { prof ->
        var last4 by remember(prof.iccid) { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { deletingProf = null },
            title = { Text("Delete eSIM Profile?") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        "Permanently deletes ${prof.provider.ifBlank { prof.iccid }}. Enter the last 4 digits (${prof.iccid.takeLast(4)}) to confirm.",
                        style = MaterialTheme.typography.bodySmall,
                    )
                    OutlinedTextField(
                        value = last4,
                        onValueChange = { last4 = it.filter(Char::isDigit).take(4) },
                        label = { Text("Last 4 digits") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            },
            dismissButton = { TextButton(onClick = { deletingProf = null }) { Text("Cancel") } },
            confirmButton = {
                Button(
                    onClick = {
                        vm.deleteEsimProfile(prof.iccid, last4)
                        deletingProf = null
                    },
                    enabled = !state.busy && last4 == prof.iccid.takeLast(4),
                    colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                ) { Text("Delete") }
            },
        )
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        item {
            SectionCard(
                title = "eUICC Chip",
                icon = Icons.Filled.SimCard,
                trailing = {
                    IconButton(onClick = { vm.loadEsim() }, enabled = !state.busy) {
                        Icon(Icons.Filled.Refresh, contentDescription = "Read eSIM")
                    }
                },
            ) {
                if (esim == null) {
                    Text(
                        "Tap refresh to read eUICC profiles over AT+CCHO/AT+CGLA.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    FilledTonalButton(onClick = { vm.loadEsim() }, enabled = !state.busy) { Text("Read eSIM") }
                } else {
                    Text(
                        text = "EID: ${esim.eid.ifBlank { "-" }}",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                    )
                    val mem = esim.memory
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (mem != null) {
                            MetricTile(
                                label = "Free NVM",
                                value = String.format(Locale.US, "%.1f", mem.freeNvmBytes / 1024.0),
                                unit = "KB",
                                modifier = Modifier.weight(1f),
                            )
                            MetricTile(
                                label = "Free RAM",
                                value = if (mem.freeRamBytes >= 0L) String.format(Locale.US, "%.1f", mem.freeRamBytes / 1024.0) else "-",
                                unit = if (mem.freeRamBytes >= 0L) "KB" else "",
                                modifier = Modifier.weight(1f),
                            )
                        }
                        MetricTile(
                            label = "Profiles",
                            value = esim.profiles.size.toString(),
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
            }
        }

        if (esim != null) {
            item {
                SectionCard(title = "Installed Profiles (${esim.profiles.size})", icon = Icons.Filled.SimCard) {
                    if (esim.profiles.isEmpty()) {
                        Text("No eSIM profiles found.", style = MaterialTheme.typography.bodySmall)
                    } else {
                        esim.profiles.forEachIndexed { idx, p ->
                            if (idx > 0) HorizontalDivider()
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(
                                            text = p.nickname.ifBlank { p.provider.ifBlank { p.name.ifBlank { "Profile" } } },
                                            style = MaterialTheme.typography.titleSmall,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                        if (p.provider.isNotBlank() && p.nickname.isNotBlank()) {
                                            Text(p.provider, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                        }
                                        Text(
                                            text = p.iccid,
                                            style = MaterialTheme.typography.labelSmall,
                                            fontFamily = FontFamily.Monospace,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                    }
                                    StatusPill(
                                        text = if (p.active) "ACTIVE" else "DISABLED",
                                        color = if (p.active) SignalGood else MaterialTheme.colorScheme.outline,
                                    )
                                }
                                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    if (!p.active) {
                                        FilledTonalButton(
                                            onClick = { vm.enableEsimProfile(p.iccid, "cfun0") },
                                            enabled = !state.busy,
                                        ) { Text("Activate") }
                                    }
                                    IconButton(onClick = { editingNick = p }, enabled = !state.busy) {
                                        Icon(Icons.Filled.Edit, contentDescription = "Edit nickname")
                                    }
                                    if (!p.active) {
                                        IconButton(onClick = { deletingProf = p }, enabled = !state.busy) {
                                            Icon(Icons.Filled.Delete, contentDescription = "Delete profile", tint = MaterialTheme.colorScheme.error)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
