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
import androidx.compose.material.icons.filled.CellTower
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.LockOpen
import androidx.compose.material.icons.filled.NetworkCell
import androidx.compose.material.icons.filled.SettingsEthernet
import androidx.compose.material.icons.filled.Tune
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.nx620v.suite.core.RfCalc
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.DangerConfirmDialog
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun RadioScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val t = state.telemetry
    var selectedLte by remember { mutableStateOf(RfCalc.SUPPORTED_LTE_BANDS.toSet()) }
    var selectedNr by remember { mutableStateOf(RfCalc.SUPPORTED_NR_BANDS.toSet()) }
    var initializedBands by remember { mutableStateOf(false) }

    LaunchedEffect(t.bands) {
        if (!initializedBands && t.bands != null) {
            selectedLte = t.bands.lte.toSet().ifEmpty { RfCalc.SUPPORTED_LTE_BANDS.toSet() }
            selectedNr = t.bands.nr.toSet().ifEmpty { RfCalc.SUPPORTED_NR_BANDS.toSet() }
            initializedBands = true
        }
    }

    var earfcnText by remember { mutableStateOf("") }
    var pci4gText by remember { mutableStateOf("") }
    var nrarfcnText by remember { mutableStateOf("") }
    var pci5gText by remember { mutableStateOf("") }
    var nrBandText by remember { mutableStateOf("78") }
    var nrScs by remember { mutableStateOf(30) }
    var apnText by remember { mutableStateOf("") }
    var pdpType by remember { mutableStateOf(1) }
    var confirmUnlock by remember { mutableStateOf(false) }

    if (confirmUnlock) {
        DangerConfirmDialog(
            title = "Unlock All Radio Locks?",
            message = "Clears EARFCN/cell locks, restores default LTE/NR bands, and cycles RF.",
            confirmLabel = "Unlock All",
            onDismiss = { confirmUnlock = false },
            onConfirm = {
                confirmUnlock = false
                vm.unlockAllRadio()
            },
        )
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // RAT & 5G Options
        item {
            SectionCard(
                title = "RAT & 5G Mode",
                icon = Icons.Filled.NetworkCell,
                trailing = { StatusPill(t.ratPrefName, MaterialTheme.colorScheme.primary) },
            ) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf("auto" to "Auto", "5g4g" to "5G+4G", "5g" to "5G Only", "4g" to "4G Only", "3g" to "3G Only").forEach { (key, label) ->
                        FilledTonalButton(onClick = { vm.setRat(key) }, enabled = !state.busy) { Text(label) }
                    }
                }
                Text("5G SA / NSA (${t.e5gOptName})", style = MaterialTheme.typography.labelMedium)
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf("both" to "SA + NSA", "sa" to "SA Only", "nsa" to "NSA Only", "off" to "5G Off").forEach { (key, label) ->
                        OutlinedButton(onClick = { vm.set5gOpt(key) }, enabled = !state.busy) { Text(label) }
                    }
                }
            }
        }

        // Band Locks (AT+EPBSEH)
        item {
            SectionCard(
                title = "LTE & NR Band Lock",
                icon = Icons.Filled.Tune,
                trailing = {
                    Text(
                        "${selectedLte.size} LTE / ${selectedNr.size} NR",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                },
            ) {
                Text("LTE Bands", style = MaterialTheme.typography.labelMedium)
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    RfCalc.SUPPORTED_LTE_BANDS.forEach { b ->
                        val sel = b in selectedLte
                        FilterChip(
                            selected = sel,
                            onClick = { selectedLte = if (sel) selectedLte - b else selectedLte + b },
                            label = { Text("B$b") },
                        )
                    }
                }
                Text("5G NR Bands", style = MaterialTheme.typography.labelMedium)
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    RfCalc.SUPPORTED_NR_BANDS.forEach { b ->
                        val sel = b in selectedNr
                        FilterChip(
                            selected = sel,
                            onClick = { selectedNr = if (sel) selectedNr - b else selectedNr + b },
                            label = { Text("n$b") },
                        )
                    }
                }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = { vm.applyBandLock(selectedLte.sorted(), selectedNr.sorted()) },
                        enabled = !state.busy && (selectedLte.isNotEmpty() || selectedNr.isNotEmpty()),
                    ) {
                        Text("Apply Bands")
                    }
                    OutlinedButton(
                        onClick = {
                            selectedLte = RfCalc.SUPPORTED_LTE_BANDS.toSet()
                            selectedNr = RfCalc.SUPPORTED_NR_BANDS.toSet()
                        },
                    ) {
                        Text("Select All")
                    }
                }
            }
        }

        // 4G Cell / EARFCN Lock
        item {
            SectionCard(title = "4G Cell / EARFCN Lock", icon = Icons.Filled.Lock) {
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
                        value = pci4gText,
                        onValueChange = { pci4gText = it.filter(Char::isDigit) },
                        label = { Text("PCI (optional)") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.weight(1f),
                    )
                }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Button(
                        onClick = {
                            val e = earfcnText.toIntOrNull() ?: return@Button
                            vm.lockEarfcn(e, pci4gText.toIntOrNull())
                        },
                        enabled = !state.busy && earfcnText.isNotBlank(),
                    ) { Text("AT Lock") }
                    FilledTonalButton(
                        onClick = {
                            vm.set4gCellLock(true, earfcnText.toIntOrNull(), pci4gText.toIntOrNull())
                        },
                        enabled = !state.busy && earfcnText.isNotBlank() && pci4gText.isNotBlank(),
                    ) { Text("TR-181 Lock") }
                    OutlinedButton(
                        onClick = { vm.set4gCellLock(false, null, null) },
                        enabled = !state.busy,
                    ) { Text("Disable 4G") }
                }
            }
        }

        // 5G NR Cell Lock
        item {
            SectionCard(title = "5G NR Cell Lock", icon = Icons.Filled.CellTower) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = nrarfcnText,
                        onValueChange = { nrarfcnText = it.filter(Char::isDigit) },
                        label = { Text("NR-ARFCN") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = pci5gText,
                        onValueChange = { pci5gText = it.filter(Char::isDigit) },
                        label = { Text("PCI") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.weight(1f),
                    )
                }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = nrBandText,
                        onValueChange = { nrBandText = it.filter(Char::isDigit) },
                        label = { Text("NR Band (e.g. 78)") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.weight(1f),
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        listOf(15, 30).forEach { s ->
                            FilterChip(selected = nrScs == s, onClick = { nrScs = s }, label = { Text("${s}kHz") })
                        }
                    }
                }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = {
                            vm.set5gCellLock(true, nrarfcnText.toIntOrNull(), pci5gText.toIntOrNull(), nrScs, nrBandText.toIntOrNull())
                        },
                        enabled = !state.busy && nrarfcnText.isNotBlank() && pci5gText.isNotBlank(),
                    ) { Text("Lock 5G Cell") }
                    OutlinedButton(
                        onClick = { vm.set5gCellLock(false, null, null, nrScs, null) },
                        enabled = !state.busy,
                    ) { Text("Disable 5G") }
                }
            }
        }

        // MIMO & APN IA & Unlock All
        item {
            SectionCard(title = "MIMO & APN IA", icon = Icons.Filled.SettingsEthernet) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    FilledTonalButton(onClick = { vm.setMimo("4g", "4x4") }, enabled = !state.busy) { Text("4G 4×4") }
                    OutlinedButton(onClick = { vm.setMimo("4g", "2x2") }, enabled = !state.busy) { Text("4G 2×2") }
                    FilledTonalButton(onClick = { vm.setMimo("5g", "4x4") }, enabled = !state.busy) { Text("5G 4×4") }
                    OutlinedButton(onClick = { vm.setMimo("5g", "2x2") }, enabled = !state.busy) { Text("5G 2×2") }
                }
                OutlinedTextField(
                    value = apnText,
                    onValueChange = { apnText = it },
                    label = { Text("Initial Attach APN") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf(1 to "IPv4", 2 to "IPv6", 3 to "IPv4v6").forEach { (id, lbl) ->
                        FilterChip(selected = pdpType == id, onClick = { pdpType = id }, label = { Text(lbl) })
                    }
                    Button(
                        onClick = { vm.setApnIa(apnText, pdpType) },
                        enabled = !state.busy && apnText.isNotBlank(),
                    ) { Text("Set APN") }
                }
            }
        }

        item {
            SectionCard(title = "Reset Radio Locks", icon = Icons.Filled.LockOpen) {
                Button(
                    onClick = { confirmUnlock = true },
                    enabled = !state.busy,
                    colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text("Unlock All & Restore Factory Bands")
                }
            }
        }
    }
}
