package com.nx620v.suite.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Bolt
import androidx.compose.material.icons.filled.CellTower
import androidx.compose.material.icons.filled.SatelliteAlt
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.nx620v.suite.core.RfCalc
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.rsrpColor
import com.nx620v.suite.ui.theme.sinrColor
import java.util.Locale

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun StarlinkScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val sl = state.starlink
    val t = state.telemetry
    val serving = t.serving

    var earfcnText by remember(sl.earfcn) { mutableStateOf(sl.earfcn.toString()) }
    var plmnText by remember(sl.plmn) { mutableStateOf(sl.plmn) }
    var apnText by remember(sl.apn) { mutableStateOf(sl.apn) }
    var pauseMobiledog by remember { mutableStateOf(true) }
    var forcePlmn by remember { mutableStateOf(false) }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        item {
            val badgeText = when {
                sl.satelliteDetected -> "SATELLITE LINKED"
                sl.active -> "HUNTING LEO"
                else -> "INACTIVE"
            }
            val badgeColor = when {
                sl.satelliteDetected -> SignalGood
                sl.active -> SignalFair
                else -> MaterialTheme.colorScheme.outline
            }
            SectionCard(
                title = "Starlink Direct-to-Cell (D2D)",
                icon = Icons.Filled.SatelliteAlt,
                trailing = { StatusPill(badgeText, badgeColor) },
            ) {
                Text(
                    text = sl.detail.ifBlank { "Isolates LTE B7 / EARFCN 3425, pauses mobiledog, and optimizes PS-only attach for LEO passes." },
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = earfcnText,
                        onValueChange = { earfcnText = it.filter(Char::isDigit) },
                        label = { Text("EARFCN") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = plmnText,
                        onValueChange = { plmnText = it.filter(Char::isDigit) },
                        label = { Text("PLMN") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.weight(1f),
                    )
                }
                OutlinedTextField(
                    value = apnText,
                    onValueChange = { apnText = it },
                    label = { Text("Initial Attach APN (IPv4)") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("Pause mobiledog during hunt", style = MaterialTheme.typography.bodyMedium)
                    Switch(checked = pauseMobiledog, onCheckedChange = { pauseMobiledog = it })
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("Force PLMN lock (AT+COPS=1)", style = MaterialTheme.typography.bodyMedium)
                    Switch(checked = forcePlmn, onCheckedChange = { forcePlmn = it })
                }
                val parsedEarfcn = earfcnText.toIntOrNull()
                val earfcnValid = parsedEarfcn != null && RfCalc.earfcnToInfo(parsedEarfcn) != null
                val plmnValid = Regex("""^\d{5,6}$""").matches(plmnText.trim())
                val apnValid = apnText.trim().isNotEmpty()
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = {
                            val e = parsedEarfcn ?: return@Button
                            vm.activateStarlink(e, plmnText, apnText, pauseMobiledog, forcePlmn)
                        },
                        enabled = !state.busy && earfcnValid && plmnValid && apnValid,
                    ) { Text(if (sl.active) "Re-Apply D2D" else "Activate D2D") }
                    OutlinedButton(
                        onClick = { vm.deactivateStarlink() },
                        enabled = !state.busy,
                        colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                    ) { Text("Deactivate & Restore") }
                    FilledTonalButton(
                        onClick = { vm.fastPdnStarlink() },
                        enabled = !state.busy,
                    ) {
                        androidx.compose.material3.Icon(Icons.Filled.Bolt, contentDescription = null)
                        Text(" Fast PDN")
                    }
                }
            }
        }

        item {
            SectionCard(title = "Live Serving Signal", icon = Icons.Filled.CellTower) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    MetricTile(
                        label = "RSRP",
                        value = serving?.rsrp?.let { String.format(Locale.US, "%.0f", it) } ?: "-",
                        unit = "dBm",
                        accent = rsrpColor(serving?.rsrp),
                        modifier = Modifier.weight(1f),
                    )
                    MetricTile(
                        label = "SINR",
                        value = serving?.sinr?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                        unit = "dB",
                        accent = sinrColor(serving?.sinr),
                        modifier = Modifier.weight(1f),
                    )
                    MetricTile("Band", serving?.band ?: "-", modifier = Modifier.weight(1f))
                }
                Text(
                    text = "PLMN: ${serving?.plmn?.ifBlank { "-" } ?: "-"} · PCI: ${serving?.pci ?: "-"} · EARFCN: ${serving?.arfcn ?: "-"} · IPv4: ${t.ipv4.ifBlank { "-" }}",
                    style = MaterialTheme.typography.labelSmall,
                    fontFamily = FontFamily.Monospace,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
}
