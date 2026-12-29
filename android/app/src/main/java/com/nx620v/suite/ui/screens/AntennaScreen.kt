package com.nx620v.suite.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.CellWifi
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.SettingsInputAntenna
import androidx.compose.material.icons.filled.SignalCellularAlt
import androidx.compose.material3.Button
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.rsrpColor
import com.nx620v.suite.ui.theme.sinrColor
import java.util.Locale

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AntennaScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val t = state.telemetry
    val chains = t.antennaChains
    val antKnown = t.antennaType != null
    val isExternal = t.antennaType == "1"

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // Internal / External Antenna Switch
        item {
            SectionCard(
                title = "Fonte da Antena",
                icon = Icons.Filled.SettingsInputAntenna,
                trailing = {
                    StatusPill(
                        text = when {
                            !antKnown -> "DESCONHECIDA"
                            isExternal -> "EXTERNA"
                            else -> "INTERNA"
                        },
                        color = if (antKnown) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outline,
                    )
                },
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (antKnown && !isExternal) {
                        Button(
                            onClick = { vm.setAntennaExternal(false) },
                            enabled = !state.busy,
                            modifier = Modifier.weight(1f),
                        ) { Text("Interna") }
                        OutlinedButton(
                            onClick = { vm.setAntennaExternal(true) },
                            enabled = !state.busy,
                            modifier = Modifier.weight(1f),
                        ) { Text("Externa (SMA)") }
                    } else if (antKnown && isExternal) {
                        OutlinedButton(
                            onClick = { vm.setAntennaExternal(false) },
                            enabled = !state.busy,
                            modifier = Modifier.weight(1f),
                        ) { Text("Interna") }
                        Button(
                            onClick = { vm.setAntennaExternal(true) },
                            enabled = !state.busy,
                            modifier = Modifier.weight(1f),
                        ) { Text("Externa (SMA)") }
                    } else {
                        OutlinedButton(
                            onClick = { vm.setAntennaExternal(false) },
                            enabled = !state.busy,
                            modifier = Modifier.weight(1f),
                        ) { Text("Interna") }
                        OutlinedButton(
                            onClick = { vm.setAntennaExternal(true) },
                            enabled = !state.busy,
                            modifier = Modifier.weight(1f),
                        ) { Text("Externa (SMA)") }
                    }
                }
            }
        }

        // Per-Antenna LTE Chains
        item {
            SectionCard(
                title = "Cadeias Rx LTE (por Antena)",
                icon = Icons.Filled.SignalCellularAlt,
                trailing = {
                    IconButton(onClick = { vm.refreshTelemetryNow(includeExtraRf = true) }, enabled = !state.busy) {
                        Icon(Icons.Filled.Refresh, contentDescription = "Atualizar cadeias")
                    }
                },
            ) {
                if (chains.lteRsrp.isEmpty() && chains.lteSinr.isEmpty()) {
                    Text(
                        "Toque em atualizar para consultar as cadeias Rx por antena.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                } else {
                    if (chains.lteRsrp.isNotEmpty()) {
                        chains.lteRsrp.take(4).withIndex().toList().chunked(2).forEach { pair ->
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                pair.forEach { (idx, v) ->
                                    MetricTile(
                                        label = "ANT$idx RSRP",
                                        value = String.format(Locale.US, "%.0f", v),
                                        unit = "dBm",
                                        accent = rsrpColor(v),
                                        modifier = Modifier.weight(1f),
                                    )
                                }
                            }
                        }
                    }
                    if (chains.lteSinr.isNotEmpty()) {
                        chains.lteSinr.take(4).withIndex().toList().chunked(2).forEach { pair ->
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                pair.forEach { (idx, v) ->
                                    MetricTile(
                                        label = "ANT$idx SINR",
                                        value = String.format(Locale.US, "%.1f", v),
                                        unit = "dB",
                                        accent = sinrColor(v),
                                        modifier = Modifier.weight(1f),
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        // Per-Antenna 5G NR SSB Chains
        item {
            SectionCard(title = "Cadeias Rx 5G NR SSB", icon = Icons.Filled.CellWifi) {
                if (chains.nrRsrp.isEmpty() && chains.nrSinr.isEmpty()) {
                    Text(
                        "Nenhuma medição de cadeia 5G NR ativa.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                } else {
                    if (chains.nrRsrp.isNotEmpty()) {
                        chains.nrRsrp.take(4).withIndex().toList().chunked(2).forEach { pair ->
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                pair.forEach { (idx, v) ->
                                    MetricTile(
                                        label = "NR$idx RSRP",
                                        value = String.format(Locale.US, "%.0f", v),
                                        unit = "dBm",
                                        accent = rsrpColor(v),
                                        modifier = Modifier.weight(1f),
                                    )
                                }
                            }
                        }
                    }
                    if (chains.nrSinr.isNotEmpty()) {
                        chains.nrSinr.take(4).withIndex().toList().chunked(2).forEach { pair ->
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                pair.forEach { (idx, v) ->
                                    MetricTile(
                                        label = "NR$idx SINR",
                                        value = String.format(Locale.US, "%.1f", v),
                                        unit = "dB",
                                        accent = sinrColor(v),
                                        modifier = Modifier.weight(1f),
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        // MIMO & CA Info
        item {
            SectionCard(title = "Detalhes MIMO & CA", icon = Icons.Filled.SettingsInputAntenna) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    FilledTonalButton(onClick = { vm.setMimo("4g", "4x4") }, enabled = !state.busy) { Text("4G 4×4") }
                    OutlinedButton(onClick = { vm.setMimo("4g", "2x2") }, enabled = !state.busy) { Text("4G 2×2") }
                    FilledTonalButton(onClick = { vm.setMimo("5g", "4x4") }, enabled = !state.busy) { Text("5G 4×4") }
                    OutlinedButton(onClick = { vm.setMimo("5g", "2x2") }, enabled = !state.busy) { Text("5G 2×2") }
                }
                if (chains.caBandInfo.isNotBlank()) {
                    Text(
                        text = chains.caBandInfo,
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                    )
                }
                if (chains.rrcState.isNotBlank()) {
                    Text(
                        text = "RRC: ${chains.rrcState}",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                    )
                }
            }
        }
    }
}
