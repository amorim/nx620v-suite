package com.nx620v.suite.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.CellWifi
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.SettingsInputAntenna
import androidx.compose.material.icons.filled.SignalCellularAlt
import androidx.compose.material3.Button
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.rsrpColor
import com.nx620v.suite.ui.theme.sinrColor
import java.util.Locale

private fun isInvalidChainRsrp(v: Double): Boolean =
    v >= 0.0 || v <= -141.0 || v == 255.0 || v == 32767.0

@Composable
private fun RxChainBarRow(
    label: String,
    valueDbm: Double,
) {
    val invalid = isInvalidChainRsrp(valueDbm)
    val frac = if (invalid) 0f else (((valueDbm + 140.0) / 80.0).toFloat()).coerceIn(0.02f, 1f)
    val barColor = if (invalid) MaterialTheme.colorScheme.outlineVariant else rsrpColor(valueDbm)
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = label,
                style = MaterialTheme.typography.labelMedium,
                fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text(
                text = if (invalid) "--" else String.format(Locale.US, "%.0f dBm", valueDbm),
                style = MaterialTheme.typography.labelMedium,
                fontWeight = FontWeight.SemiBold,
                fontFamily = FontFamily.Monospace,
                color = if (invalid) MaterialTheme.colorScheme.onSurfaceVariant else barColor,
            )
        }
        LinearProgressIndicator(
            progress = { frac },
            modifier = Modifier
                .fillMaxWidth()
                .height(8.dp)
                .clip(RoundedCornerShape(4.dp)),
            color = barColor,
            trackColor = MaterialTheme.colorScheme.surfaceContainerHighest,
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AntennaScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val t = state.telemetry
    val hw = state.hardware
    val chains = t.antennaChains
    val effectiveAntType = hw.antennaType ?: t.antennaType
    val antKnown = effectiveAntType == "0" || effectiveAntType == "1"
    val isExternal = effectiveAntType == "1"
    val rrcState = state.rrcState.ifBlank { chains.rrcState }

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
                helpTip = "Alterna entre as antenas internas do chassi e os conectores SMA externos traseiros.",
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
                if (hw.antennaMainGpio != null || hw.antennaDivGpio != null) {
                    Text(
                        text = "GPIO · MAIN=${hw.antennaMainGpio ?: "-"} · DIV=${hw.antennaDivGpio ?: "-"}",
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }

        // Per-Antenna LTE Chains
        item {
            SectionCard(
                title = "Cadeias Rx LTE (por Antena)",
                icon = Icons.Filled.SignalCellularAlt,
                trailing = {
                    IconButton(onClick = { vm.refreshAntennaPage() }, enabled = !state.busy) {
                        Icon(Icons.Filled.Refresh, contentDescription = "Atualizar cadeias")
                    }
                },
            ) {
                val hasLteValid = chains.lteRsrp.any { !isInvalidChainRsrp(it) }
                if (chains.lteRsrp.isEmpty() && chains.lteSinr.isEmpty()) {
                    Text(
                        text = if (chains.lteRsrpRaw.isNotBlank()) {
                            chains.lteRsrpRaw
                        } else {
                            "Toque em atualizar para consultar as cadeias Rx por antena."
                        },
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = if (chains.lteRsrpRaw.isNotBlank()) FontFamily.Monospace else null,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                } else {
                    if (chains.lteRsrp.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            chains.lteRsrp.take(4).forEachIndexed { idx, v ->
                                RxChainBarRow(label = "LTE RX$idx", valueDbm = v)
                            }
                        }
                        if (!hasLteValid) {
                            Text(
                                text = "Nenhuma portadora LTE ativa no momento.",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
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
                val hasNrValid = chains.nrRsrp.any { !isInvalidChainRsrp(it) }
                if (chains.nrRsrp.isEmpty() && chains.nrSinr.isEmpty()) {
                    Text(
                        text = if (chains.nrRsrpRaw.isNotBlank()) {
                            chains.nrRsrpRaw
                        } else {
                            "Nenhuma medição de cadeia 5G NR ativa."
                        },
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = if (chains.nrRsrpRaw.isNotBlank()) FontFamily.Monospace else null,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                } else {
                    if (chains.nrRsrp.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            chains.nrRsrp.take(4).forEachIndexed { idx, v ->
                                RxChainBarRow(label = "5G NR SSB RX$idx", valueDbm = v)
                            }
                        }
                        if (!hasNrValid) {
                            Text(
                                text = "Nenhuma portadora 5G NR ativa no momento.",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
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
                if (chains.errcNrMeas.isNotBlank()) {
                    Text(
                        text = "ERRC NR: ${chains.errcNrMeas.replace("\n", " | ")}",
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }

        // MIMO & CA Info
        item {
            SectionCard(
                title = "Detalhes MIMO & CA",
                icon = Icons.Filled.SettingsInputAntenna,
                helpTip = "Alterna entre 4x4 e 2x2 cadeias de recepção MIMO no 4G LTE e 5G NR.",
            ) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    FilledTonalButton(onClick = { vm.setMimo("4g", "4x4") }, enabled = !state.busy) { Text("4G 4×4") }
                    OutlinedButton(onClick = { vm.setMimo("4g", "2x2") }, enabled = !state.busy) { Text("4G 2×2") }
                    FilledTonalButton(onClick = { vm.setMimo("5g", "4x4") }, enabled = !state.busy) { Text("5G 4×4") }
                    OutlinedButton(onClick = { vm.setMimo("5g", "2x2") }, enabled = !state.busy) { Text("5G 2×2") }
                }
                if (chains.lteMimoRaw.isNotBlank()) {
                    Text(
                        text = "4G MIMO: ${chains.lteMimoRaw.replace("\n", " | ")}",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                if (chains.nrMimoRaw.isNotBlank()) {
                    Text(
                        text = "5G NR MIMO: ${chains.nrMimoRaw.replace("\n", " | ")}",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                if (chains.caBandInfo.isNotBlank()) {
                    Text(
                        text = "CA: ${chains.caBandInfo}",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                    )
                }
                if (rrcState.isNotBlank()) {
                    Text(
                        text = "RRC: $rrcState",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                    )
                }
            }
        }
    }
}
