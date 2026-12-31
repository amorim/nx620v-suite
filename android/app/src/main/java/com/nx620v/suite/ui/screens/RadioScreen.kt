package com.nx620v.suite.ui.screens

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Bolt
import androidx.compose.material.icons.filled.Bookmark
import androidx.compose.material.icons.filled.Calculate
import androidx.compose.material.icons.filled.CellTower
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.LockOpen
import androidx.compose.material.icons.filled.NetworkCell
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Radar
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.SettingsEthernet
import androidx.compose.material.icons.filled.Tune
import androidx.compose.material.icons.filled.UploadFile
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.nx620v.suite.core.RfCalc
import com.nx620v.suite.data.UiCatalogs
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.DangerConfirmDialog
import com.nx620v.suite.ui.components.NxHelpLabel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.rsrpColor
import java.util.Locale

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun RadioScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val ctx = LocalContext.current
    val t = state.telemetry
    var selectedLte by remember(state.config.host) {
        mutableStateOf(t.bands?.lte?.toSet()?.takeIf { it.isNotEmpty() } ?: RfCalc.SUPPORTED_LTE_BANDS.toSet())
    }
    var selectedNr by remember(state.config.host) {
        mutableStateOf(t.bands?.nr?.toSet()?.takeIf { it.isNotEmpty() } ?: RfCalc.SUPPORTED_NR_BANDS.toSet())
    }

    var tech3g by remember(state.config.host) { mutableStateOf(true) }
    var tech4g by remember(state.config.host) { mutableStateOf(true) }
    var tech5g by remember(state.config.host) { mutableStateOf(true) }
    var initializedRat by remember(state.config.host) { mutableStateOf(false) }

    val bandKey = remember(t.bands) {
        t.bands?.let { it.lte.sorted() to it.nr.sorted() }
    }
    LaunchedEffect(bandKey) {
        val b = t.bands ?: return@LaunchedEffect
        if (b.lte.isNotEmpty() || b.nr.isNotEmpty()) {
            selectedLte = b.lte.toSet()
            selectedNr = b.nr.toSet()
        }
    }

    // Config Profiles capture/import dialogs
    var showCaptureProfile by remember { mutableStateOf(false) }
    var profName by remember { mutableStateOf("") }
    var profDesc by remember { mutableStateOf("") }
    var profRadio by remember { mutableStateOf(true) }
    var profHardware by remember { mutableStateOf(true) }
    var profWifi by remember { mutableStateOf(true) }

    val importProfileLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        runCatching {
            ctx.contentResolver.openInputStream(uri)?.bufferedReader()?.use { it.readText() }
        }.getOrNull()?.let { raw ->
            vm.importConfigProfile(raw)
        }
    }

    if (showCaptureProfile) {
        AlertDialog(
            onDismissRequest = { if (!state.busy) showCaptureProfile = false },
            title = { Text("Capturar Perfil Atual") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = profName,
                        onValueChange = { profName = it },
                        label = { Text("Nome do perfil") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = profDesc,
                        onValueChange = { profDesc = it },
                        label = { Text("Descrição (opcional)") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(checked = profRadio, onCheckedChange = { profRadio = it })
                        Text("Rádio (RAT, 5G SA, Bandas, RF NVRAM)", style = MaterialTheme.typography.bodySmall)
                    }
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(checked = profHardware, onCheckedChange = { profHardware = it })
                        Text("Hardware (Cooler, CPU, HWNAT, LEDs)", style = MaterialTheme.typography.bodySmall)
                    }
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(checked = profWifi, onCheckedChange = { profWifi = it })
                        Text("Wi-Fi (160 MHz, canal, TxP)", style = MaterialTheme.typography.bodySmall)
                    }
                    Text(
                        "Senhas Wi-Fi, credenciais do roteador, chaves WireGuard e tokens DDNS nunca são exportados.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { showCaptureProfile = false }, enabled = !state.busy) { Text("Cancelar") }
            },
            confirmButton = {
                Button(
                    enabled = !state.busy && profName.isNotBlank() && (profRadio || profHardware || profWifi),
                    onClick = {
                        val n = profName.trim()
                        val d = profDesc.trim()
                        vm.captureConfigProfile(n, d, profRadio, profHardware, profWifi) {
                            showCaptureProfile = false
                            profName = ""
                            profDesc = ""
                        }
                    },
                ) { Text("Salvar") }
            },
        )
    }

    LaunchedEffect(t.ratPref) {
        if (!initializedRat && t.ratPref != null) {
            UiCatalogs.ratPrefToTechs(t.ratPref)?.let { (u, l, n) ->
                tech3g = u
                tech4g = l
                tech5g = n
                initializedRat = true
            }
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
    var calcChannelText by remember { mutableStateOf("") }
    var calcTech by remember { mutableStateOf("4G") }
    var confirmUnlock by remember { mutableStateOf(false) }

    if (confirmUnlock) {
        DangerConfirmDialog(
            title = "Remover todas as travas de rádio?",
            message = "Limpa travas de EARFCN/célula, restaura bandas LTE/NR padrão e reinicia o RF.",
            confirmLabel = "Destravar tudo",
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
        // RAT Technology Checkboxes & 5G SA Toggle
        item {
            val saKnown = t.e5gSaEnabled != null
            val saOn = t.e5gSaEnabled == true
            val ratSelection = UiCatalogs.techsToRatKey(tech3g, tech4g, tech5g)
            SectionCard(
                title = "Tecnologias (RAT) & 5G",
                icon = Icons.Filled.NetworkCell,
                helpTip = "Define a tecnologia celular preferencial (5G Preferencial, Somente 5G, Somente 4G, etc.).",
                trailing = { StatusPill(t.ratPrefName, MaterialTheme.colorScheme.primary) },
            ) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(checked = tech5g, onCheckedChange = { tech5g = it })
                        Text("5G", style = MaterialTheme.typography.bodyMedium)
                    }
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(checked = tech4g, onCheckedChange = { tech4g = it })
                        Text("4G", style = MaterialTheme.typography.bodyMedium)
                    }
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(checked = tech3g, onCheckedChange = { tech3g = it })
                        Text("3G", style = MaterialTheme.typography.bodyMedium)
                    }
                }
                if (tech5g && !tech4g) {
                    Text(
                        text = "5G sem 4G opera apenas em 5G SA (Standalone) — 5G NSA requer âncora 4G.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                Button(
                    onClick = { ratSelection?.let { (key, _) -> vm.setRat(key) } },
                    enabled = !state.busy && ratSelection != null,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(ratSelection?.let { "Aplicar ${it.second}" } ?: "Selecione ao menos 1 tecnologia")
                }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(modifier = Modifier.weight(1f)) {
                        NxHelpLabel(
                            text = "5G SA (Standalone)",
                            tip = "Ativa ou desativa 5G Standalone (SA); desativado opera em 5G NSA ancorado no 4G.",
                            style = MaterialTheme.typography.titleSmall,
                        )
                        Text(
                            text = when {
                                !saKnown -> "Lendo estado 5G do modem..."
                                saOn -> "Ativo (${t.e5gOptName})"
                                else -> "Desativado — 5G opera em modo NSA (EN-DC)"
                            },
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    Switch(
                        checked = saOn,
                        onCheckedChange = { vm.set5gSaEnabled(it) },
                        enabled = !state.busy && saKnown,
                    )
                }
            }
        }

        // Advanced 5G/4G RF Capabilities (AT+ESBP)
        item {
            val rfPerf = state.rfPerf
            val needsReneg = state.rfPerfPendingRenegotiation ||
                (state.rebootPrompt.pending && state.rebootPrompt.items.any { it.key == "rf_perf" })
            var rfDraft by remember(rfPerf) {
                mutableStateOf(rfPerf?.blocks?.associate { it.key to it.active } ?: emptyMap())
            }
            val rfDirty = rfPerf != null && rfPerf.blocks.any { (rfDraft[it.key] ?: it.active) != it.active }
            val stateLabel = when {
                needsReneg -> "PENDENTE"
                rfPerf?.state == "max" -> "MÁXIMO"
                rfPerf?.state == "partial" -> "PARCIAL ${rfPerf.activeBlocks}/${rfPerf.totalBlocks}"
                rfPerf?.state == "default" -> "PADRÃO"
                else -> "LER"
            }
            val stateColor = when {
                needsReneg -> SignalFair
                rfPerf?.state == "max" -> SignalGood
                rfPerf?.state == "partial" -> SignalFair
                else -> MaterialTheme.colorScheme.outline
            }
            SectionCard(
                title = "Capacidades Avançadas 5G/4G",
                icon = Icons.Filled.Bolt,
                helpTip = "Ajusta flags avançadas AT+ESBP do modem MediaTek (CA, MIMO, SA) e cicla CFUN 4→1.",
                trailing = {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        StatusPill(stateLabel, stateColor)
                        IconButton(onClick = { vm.loadRfPerfProfile() }, enabled = !state.busy) {
                            Icon(Icons.Filled.Refresh, contentDescription = "Ler perfil RF")
                        }
                    }
                },
            ) {
                Text(
                    text = "Flags AT+ESBP=7/8 (NVRAM) no baseband T750, com renegociação RRC (CFUN 4→1).",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Button(
                        onClick = { vm.applyRfPerfMax() },
                        enabled = !state.busy,
                        modifier = Modifier.weight(1f),
                    ) {
                        Text("Liberar 5G Max.")
                    }
                    OutlinedButton(
                        onClick = { vm.restoreRfPerfDefault() },
                        enabled = !state.busy,
                    ) {
                        Text("Padrão")
                    }
                }
                if (rfPerf == null) {
                    Text(
                        text = "Consultando estado real no modem…",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                } else {
                    if (needsReneg) {
                        Text(
                            "Reboot detectado: as flags AT+ESBP=7/8 podem continuar salvas na NVRAM, mas o modem pode exigir reaplicação/renegociação (CFUN 4→1).",
                            style = MaterialTheme.typography.labelSmall,
                            color = SignalFair,
                        )
                    }
                    if (rfPerf.puschLbrmDisabled == 1) {
                        Text(
                            "Aviso: SBP_NR_CAP_DISABLE_PUSCH_LBRM está em 1 (pode degradar UL 5G SA). Aplique ou restaure o perfil para corrigir para 0.",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.error,
                        )
                    }
                    rfPerf.blocks.forEachIndexed { idx, blk ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                        val checked = rfDraft[blk.key] ?: blk.active
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text(blk.label, style = MaterialTheme.typography.titleSmall)
                                Text(
                                    blk.description,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            Switch(
                                checked = checked,
                                onCheckedChange = { v -> rfDraft = rfDraft + (blk.key to v) },
                                enabled = !state.busy,
                            )
                        }
                    }
                    if (rfDirty || needsReneg) {
                        FilledTonalButton(
                            onClick = {
                                val targetMap = if (rfDirty) {
                                    rfDraft
                                } else {
                                    rfPerf.blocks.associate { it.key to it.nvramActive }
                                }
                                vm.applyRfPerfProfile(targetMap)
                            },
                            enabled = !state.busy,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(if (rfDirty) "Aplicar Blocos Selecionados" else "Reaplicar NVRAM no Modem")
                        }
                    }
                }
            }
        }

        // Band Locks (AT+EPBSEH)
        item {
            SectionCard(
                title = "Trava de Bandas LTE & NR",
                icon = Icons.Filled.Tune,
                helpTip = "Restringe o modem a operar apenas nas bandas LTE e 5G NR marcadas.",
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
                        enabled = !state.busy,
                    ) {
                        Text("Select All")
                    }
                }
            }
        }

        // 4G Cell / EARFCN Lock
        item {
            SectionCard(
                title = "4G Cell / EARFCN Lock",
                icon = Icons.Filled.Lock,
                helpTip = "Trava o modem em um PCI e EARFCN específicos até destravar ou reiniciar.",
            ) {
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
            SectionCard(
                title = "5G NR Cell Lock",
                icon = Icons.Filled.CellTower,
                helpTip = "Trava o modem em um PCI e NR-ARFCN específicos até destravar ou reiniciar.",
            ) {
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
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = nrBandText,
                        onValueChange = { nrBandText = it.filter(Char::isDigit) },
                        label = { Text("NR Band (e.g. 78)") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        listOf(15, 30, 60, 120).forEach { s ->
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

        // MIMO & APN IA
        item {
            SectionCard(title = "MIMO & APN IA", icon = Icons.Filled.SettingsEthernet) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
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
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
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

        // ARFCN / EARFCN / UARFCN Calculator
        item {
            val chVal = calcChannelText.toIntOrNull()
            val calcSummary = remember(chVal, calcTech) {
                if (chVal == null) "" else when (calcTech) {
                    "5G" -> {
                        val (freq, bands) = RfCalc.nrarfcnToBands(chVal)
                        if (freq != null) {
                            "${String.format(Locale.US, "%.2f", freq)} MHz · ${bands.ifEmpty { listOf("NR") }.joinToString("/")}"
                        } else "Invalid NR-ARFCN"
                    }
                    "3G" -> {
                        val info = RfCalc.uarfcnToInfo(chVal)
                        if (info != null) {
                            "${info.first.name} · ${String.format(Locale.US, "%.1f", info.second)} MHz"
                        } else "Invalid UARFCN"
                    }
                    else -> {
                        val info = RfCalc.earfcnToInfo(chVal)
                        if (info != null) {
                            "${info.first.name} (${info.first.duplex}) · ${String.format(Locale.US, "%.1f", info.second)} MHz"
                        } else "Invalid EARFCN"
                    }
                }
            }
            SectionCard(title = "RF Channel Calculator", icon = Icons.Filled.Calculate) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf("5G" to "NR-ARFCN", "4G" to "EARFCN", "3G" to "UARFCN").forEach { (k, lbl) ->
                        FilterChip(selected = calcTech == k, onClick = { calcTech = k }, label = { Text(lbl) })
                    }
                }
                OutlinedTextField(
                    value = calcChannelText,
                    onValueChange = { calcChannelText = it.filter(Char::isDigit) },
                    label = { Text("Channel Number") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.fillMaxWidth(),
                )
                if (calcSummary.isNotBlank()) {
                    Text(
                        text = calcSummary,
                        style = MaterialTheme.typography.bodyMedium,
                        fontFamily = FontFamily.Monospace,
                        color = SignalGood,
                    )
                }
            }
        }

        // LTE Band Scanner
        item {
            SectionCard(
                title = "LTE Band Scanner",
                icon = Icons.Filled.Radar,
                trailing = {
                    if (state.bandScanProgress.isNotBlank()) {
                        StatusPill(state.bandScanProgress.take(18), SignalFair)
                    }
                },
            ) {
                Text(
                    text = "Scans selected LTE bands sequentially and restores your original band mask automatically.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                FilledTonalButton(
                    onClick = { vm.scanLteBands(selectedLte.sorted()) },
                    enabled = !state.busy && selectedLte.isNotEmpty(),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text("Scan Selected LTE Bands (${selectedLte.size})")
                }
                if (state.bandScanResults.isNotEmpty()) {
                    state.bandScanResults.forEachIndexed { idx, r ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = "B${r.band} · PCI ${r.pci ?: "-"} · CH ${r.earfcn ?: "-"} (${r.cellCount})",
                                style = MaterialTheme.typography.labelMedium,
                                fontFamily = FontFamily.Monospace,
                            )
                            Text(
                                text = r.rsrp?.let { String.format(Locale.US, "%.0f dBm", it) } ?: "No signal",
                                style = MaterialTheme.typography.labelMedium,
                                fontFamily = FontFamily.Monospace,
                                color = rsrpColor(r.rsrp),
                            )
                        }
                    }
                }
            }
        }

        // Perfis de Configuração (Snapshots operacionais sem segredos)
        item {
            SectionCard(
                title = "Perfis de Configuração (${state.configProfiles.size})",
                icon = Icons.Filled.Bookmark,
                helpTip = "Salva e compartilha snapshots operacionais (Rádio, Hardware e Wi-Fi) em JSON sanitizado sem nenhuma senha ou chave privada.",
                trailing = {
                    IconButton(onClick = { vm.refreshConfigProfiles() }, enabled = !state.busy) {
                        Icon(Icons.Filled.Refresh, contentDescription = "Atualizar perfis")
                    }
                },
            ) {
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = { showCaptureProfile = true },
                        enabled = !state.busy,
                        modifier = Modifier.weight(1f),
                    ) {
                        Icon(Icons.Filled.Add, contentDescription = null, modifier = Modifier.size(16.dp))
                        Spacer(Modifier.size(4.dp))
                        Text("Capturar atual")
                    }
                    OutlinedButton(
                        onClick = { importProfileLauncher.launch(arrayOf("application/json", "text/*", "*/*")) },
                        enabled = !state.busy,
                    ) {
                        Icon(Icons.Filled.UploadFile, contentDescription = null, modifier = Modifier.size(16.dp))
                        Spacer(Modifier.size(4.dp))
                        Text("Importar JSON")
                    }
                }
                if (state.configProfiles.isEmpty()) {
                    Text(
                        text = "Nenhum perfil salvo ainda. Capture o estado atual ou importe um arquivo .json.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                } else {
                    state.configProfiles.forEachIndexed { idx, p ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(p.name, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                                    p.sections.forEach { sec ->
                                        StatusPill(sec, MaterialTheme.colorScheme.secondary)
                                    }
                                }
                                if (p.description.isNotBlank()) {
                                    Text(
                                        text = p.description,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                            }
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                IconButton(onClick = { vm.applyConfigProfile(p.id) }, enabled = !state.busy) {
                                    Icon(Icons.Filled.PlayArrow, contentDescription = "Aplicar perfil", tint = MaterialTheme.colorScheme.primary)
                                }
                                IconButton(onClick = { vm.exportConfigProfile(ctx, p.id) }, enabled = !state.busy) {
                                    Icon(Icons.Filled.Download, contentDescription = "Exportar JSON")
                                }
                                IconButton(onClick = { vm.deleteConfigProfile(p.id) }, enabled = !state.busy) {
                                    Icon(Icons.Filled.Delete, contentDescription = "Remover perfil", tint = MaterialTheme.colorScheme.error)
                                }
                            }
                        }
                    }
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
