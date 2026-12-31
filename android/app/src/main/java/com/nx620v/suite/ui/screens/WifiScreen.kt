package com.nx620v.suite.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Bolt
import androidx.compose.material.icons.filled.Devices
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Radar
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Speed
import androidx.compose.material.icons.filled.Wifi
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.WifiRadioInfo
import com.nx620v.suite.data.UiCatalogs
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.NxHelpLabel
import com.nx620v.suite.ui.components.NxTooltip
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun WifiScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val wifi = state.wifi
    val drv5 = wifi.driver5g
    val b2 = wifi.base2
    var selected160Ch by remember(state.config.wifi160Channel) { mutableIntStateOf(state.config.wifi160Channel) }
    var txp2g by remember { mutableIntStateOf(100) }
    var txp5g by remember { mutableIntStateOf(100) }
    var editingRadio by remember { mutableStateOf<WifiRadioInfo?>(null) }
    var pending160Action by remember { mutableStateOf<(() -> Unit)?>(null) }

    pending160Action?.let { onConfirm ->
        AlertDialog(
            onDismissRequest = { pending160Action = null },
            title = { Text("Modo 160 MHz em fase de testes") },
            text = {
                Text(
                    "O suporte a 160 MHz (E0 em RAM) ainda está sob testes e validação em diferentes lotes de hardware. " +
                        "Em algumas unidades, pode apresentar PER elevado, velocidade abaixo de 80 MHz ou instabilidade na rede 5 GHz. " +
                        "Para uso diário estável, recomenda-se evitar este modo e manter 80 MHz.",
                )
            },
            dismissButton = {
                TextButton(onClick = { pending160Action = null }) { Text("Cancelar") }
            },
            confirmButton = {
                Button(
                    onClick = {
                        pending160Action = null
                        onConfirm()
                    },
                ) { Text("Ativar mesmo assim") }
            },
        )
    }

    editingRadio?.let { radio ->
        var ssid by remember(radio.iface) { mutableStateOf(radio.ssid) }
        var password by remember(radio.iface) { mutableStateOf("") }
        var hidden by remember(radio.iface) { mutableStateOf(radio.hidden) }
        var autoCh by remember(radio.iface) { mutableStateOf(radio.autoChannel) }
        var chText by remember(radio.iface) { mutableStateOf(radio.channel?.toString().orEmpty()) }
        val is5g = radio.iface == "rai0"
        val is5g160Active = is5g && (drv5.is160Mhz || b2.active || radio.bandwidth == "160MHz")
        var bw by remember(radio.iface) {
            val initBw = radio.bandwidth.ifBlank { if (is5g) "80MHz" else "40MHz" }
            mutableStateOf(if (is5g160Active) "160MHz" else initBw)
        }
        val bwChoices = if (is5g) listOf("20MHz", "40MHz", "80MHz", "160MHz") else listOf("20MHz", "40MHz")
        val parsedCh = if (!autoCh) chText.toIntOrNull() else null
        val invalid160Ch = is5g && bw == "160MHz" && !autoCh && parsedCh !in UiCatalogs.VALID_160_CHANNELS
        AlertDialog(
            onDismissRequest = { editingRadio = null },
            title = { Text("Editar Rádio ${radio.band}") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    OutlinedTextField(value = ssid, onValueChange = { ssid = it }, label = { Text("SSID") }, singleLine = true)
                    OutlinedTextField(
                        value = password,
                        onValueChange = { password = it },
                        label = { Text("Nova Senha (opcional)") },
                        visualTransformation = PasswordVisualTransformation(),
                        singleLine = true,
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text("Canal Automático")
                        Switch(checked = autoCh, onCheckedChange = { autoCh = it })
                    }
                    if (!autoCh) {
                        OutlinedTextField(
                            value = chText,
                            onValueChange = { chText = it.filter(Char::isDigit) },
                            label = { Text("Canal") },
                            singleLine = true,
                        )
                    }
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        bwChoices.forEach { opt ->
                            FilterChip(selected = bw == opt, onClick = { bw = opt }, label = { Text(opt) })
                        }
                    }
                    if (is5g && bw == "160MHz") {
                        Text(
                            if (invalid160Ch) {
                                "160 MHz requires channel 36-64 or 100-128."
                            } else {
                                "TR-181 stores 80MHz and the router re-applies the 160 MHz RAM patch automatically after restart."
                            },
                            style = MaterialTheme.typography.bodySmall,
                            color = if (invalid160Ch) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        NxHelpLabel(
                            text = "SSID Oculto",
                            tip = "Oculta o nome da rede (SSID) na lista pública de redes Wi-Fi.",
                            modifier = Modifier.weight(1f),
                        )
                        Switch(checked = hidden, onCheckedChange = { hidden = it })
                    }
                }
            },
            dismissButton = { TextButton(onClick = { editingRadio = null }) { Text("Cancelar") } },
            confirmButton = {
                Button(
                    enabled = !invalid160Ch,
                    onClick = {
                        val runSave = {
                            vm.updateWifiSsid(
                                iface = radio.iface,
                                ssid = ssid,
                                password = password.ifBlank { null },
                                hidden = hidden,
                                channel = if (!autoCh) parsedCh else null,
                                autoChannel = autoCh,
                                bandwidth = bw,
                            )
                        }
                        editingRadio = null
                        if (is5g && bw == "160MHz") {
                            pending160Action = runSave
                        } else {
                            runSave()
                        }
                    },
                ) { Text("Salvar") }
            },
        )
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // 5 GHz 160 MHz E0 Autonomous RAM Patch
        item {
            val ctx = LocalContext.current
            val badgeText = when {
                b2.applying -> b2.state.ifBlank { "APLICANDO..." }
                b2.active && drv5.is160Mhz -> "160 MHz E0"
                drv5.is160Mhz -> "160 MHz"
                else -> drv5.bwRaw.ifBlank { "80 MHz STOCK" }
            }
            val badgeColor = when {
                b2.applying -> SignalFair
                b2.active && drv5.is160Mhz -> SignalGood
                drv5.is160Mhz -> MaterialTheme.colorScheme.primary
                else -> MaterialTheme.colorScheme.outline
            }
            SectionCard(
                title = "5 GHz 160 MHz (E0 RAM)",
                icon = Icons.Filled.Speed,
                helpTip = "Ativa largura de 160 MHz no 5 GHz via módulo E0 (experimental; alguns canais exigem espera DFS CAC).",
                trailing = {
                    NxTooltip(
                        tip = "Exporta um relatório Markdown sanitizado com EEPROM 5 GHz, canal e contadores de PER.",
                    ) {
                        Surface(
                            color = badgeColor.copy(alpha = 0.16f),
                            shape = RoundedCornerShape(999.dp),
                            modifier = Modifier
                                .clip(RoundedCornerShape(999.dp))
                                .clickable(enabled = !state.busy && !b2.applying) {
                                    vm.exportWifiDebugMarkdown(ctx)
                                },
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                            ) {
                                if (!b2.applying) {
                                    Icon(
                                        imageVector = Icons.Filled.Download,
                                        contentDescription = "Baixar relatório técnico Wi-Fi (.md)",
                                        tint = badgeColor,
                                        modifier = Modifier.size(14.dp),
                                    )
                                    Spacer(Modifier.width(4.dp))
                                }
                                Text(
                                    text = badgeText,
                                    style = MaterialTheme.typography.labelSmall,
                                    fontWeight = FontWeight.SemiBold,
                                    color = badgeColor,
                                )
                            }
                        }
                    }
                },
            ) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    MetricTile("Ch", drv5.channel?.toString() ?: "-", modifier = Modifier.weight(1f))
                    MetricTile("Center", drv5.centerChannel?.toString() ?: "-", modifier = Modifier.weight(1f))
                    MetricTile("Util", wifi.stat5g.utilPct?.let { "$it%" } ?: "-", modifier = Modifier.weight(1f))
                }
                if (b2.e2p197.isNotBlank() || b2.detail.isNotBlank() || b2.e0FallbackReason.isNotBlank()) {
                    Text(
                        text = buildString {
                            if (b2.e2p197.isNotBlank()) append("e2p 0x197=${b2.e2p197} · 0x190=${b2.e2p190} ")
                            if (b2.primedBlocks.isNotEmpty()) append("· primed=${b2.primedBlocks.joinToString(",") { "cen$it" }} ")
                            if (b2.detail.isNotBlank()) append("\n${b2.detail}")
                            if (b2.e0FallbackReason.isNotBlank()) append("\nE0 indisponível: ${b2.e0FallbackReason}")
                        }.trim(),
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                val block1 = UiCatalogs.VALID_160_CHANNELS.filter { it in 36..64 }
                val block2 = UiCatalogs.VALID_160_CHANNELS.filter { it in 100..128 }
                Text(
                    text = "Bloco 1 (36–64 · Centro 50 — recomendado)",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    block1.forEach { ch ->
                        FilterChip(
                            selected = selected160Ch == ch,
                            onClick = { selected160Ch = ch },
                            label = { Text("$ch") },
                        )
                    }
                }
                Text(
                    text = "Bloco 2 (100–128 · Centro 114 · DFS)",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    block2.forEach { ch ->
                        FilterChip(
                            selected = selected160Ch == ch,
                            onClick = { selected160Ch = ch },
                            label = { Text("$ch") },
                        )
                    }
                }
                Text(
                    text = "Canais 132–165 (ex.: 149) operam apenas até 80 MHz no espectro 5 GHz.",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = {
                            val ch = selected160Ch
                            pending160Action = { vm.applyWifi160Mhz(ch, forceReprime = false) }
                        },
                        enabled = !state.busy && !b2.applying,
                        modifier = Modifier.weight(1f),
                    ) { Text("Aplicar 160 MHz (Ch $selected160Ch)") }
                    OutlinedButton(
                        onClick = { vm.revertWifi160Mhz() },
                        enabled = !state.busy && !b2.applying,
                    ) { Text("Reverter 80M") }
                }
            }
        }

        // Radios & SSIDs + Live TxPower
        item {
            SectionCard(
                title = "Rádios & SSIDs",
                icon = Icons.Filled.Wifi,
                helpTip = "Liga ou desliga fisicamente cada interface de rádio Wi-Fi no roteador.",
                trailing = {
                    IconButton(onClick = { vm.refreshWifi() }, enabled = !state.busy) {
                        Icon(Icons.Filled.Refresh, contentDescription = "Atualizar Wi-Fi")
                    }
                },
            ) {
                if (wifi.radios.isEmpty()) {
                    Text("Toque em atualizar para carregar os rádios Wi-Fi.", style = MaterialTheme.typography.bodySmall)
                } else {
                    wifi.radios.forEachIndexed { idx, radio ->
                        if (idx > 0) HorizontalDivider()
                        val st = if (radio.iface == "rai0") wifi.stat5g else wifi.stat2g
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text("${radio.band} • ${radio.ssid.ifBlank { radio.iface }}", style = MaterialTheme.typography.titleSmall)
                                Text(
                                    if (radio.enabled) {
                                        "Ch ${radio.channel ?: "Auto"} · ${radio.bandwidth.ifBlank { "-" }} · TxP ${radio.transmitPower.ifBlank { "-" }}% · Util ${st.utilPct ?: "-"}% · ${st.tempC ?: "-"}°C"
                                    } else {
                                        "Rádio desligado"
                                    },
                                    style = MaterialTheme.typography.labelSmall,
                                    fontFamily = FontFamily.Monospace,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            IconButton(onClick = { editingRadio = radio }, enabled = !state.busy) {
                                Icon(Icons.Filled.Edit, contentDescription = "Edit SSID")
                            }
                            Switch(
                                checked = radio.enabled,
                                onCheckedChange = { vm.toggleWifiRadio(radio.stack, it) },
                                enabled = !state.busy,
                            )
                        }
                    }
                }
            }
        }

        // TxP Live Control
        item {
            val radio5On = wifi.radios.firstOrNull { it.iface == "rai0" }?.enabled ?: true
            val radio2On = wifi.radios.firstOrNull { it.iface == "ra0" }?.enabled ?: true
            SectionCard(
                title = "TxP Live (Instantâneo · PowerDropCtrl)",
                icon = Icons.Filled.Bolt,
                helpTip = "Ajusta a potência de transmissão do rádio em tempo real sem derrubar o Wi-Fi.",
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("5 GHz (rai0) · $txp5g%", style = MaterialTheme.typography.labelMedium)
                    state.txpDrop5gDbm?.let { drop ->
                        StatusPill("Drop ${drop} dB", if (drop != 0) SignalFair else SignalGood)
                    }
                }
                Slider(
                    value = txp5g.toFloat(),
                    onValueChange = { txp5g = it.toInt().coerceIn(1, 100) },
                    valueRange = 1f..100f,
                    enabled = !state.busy && radio5On,
                )
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    listOf(25, 50, 75, 100).forEach { pct ->
                        FilterChip(
                            selected = txp5g == pct,
                            onClick = { txp5g = pct },
                            enabled = !state.busy && radio5On,
                            label = { Text("$pct%") },
                        )
                    }
                    FilledTonalButton(
                        onClick = { vm.setWifiTxPowerLive("rai0", txp5g) },
                        enabled = !state.busy && radio5On,
                    ) { Text(if (radio5On) "Aplicar 5G" else "Rádio OFF") }
                }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("2.4 GHz (ra0) · $txp2g%", style = MaterialTheme.typography.labelMedium)
                    state.txpDrop2gDbm?.let { drop ->
                        StatusPill("Drop ${drop} dB", if (drop != 0) SignalFair else SignalGood)
                    }
                }
                Slider(
                    value = txp2g.toFloat(),
                    onValueChange = { txp2g = it.toInt().coerceIn(1, 100) },
                    valueRange = 1f..100f,
                    enabled = !state.busy && radio2On,
                )
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    listOf(25, 50, 75, 100).forEach { pct ->
                        FilterChip(
                            selected = txp2g == pct,
                            onClick = { txp2g = pct },
                            enabled = !state.busy && radio2On,
                            label = { Text("$pct%") },
                        )
                    }
                    FilledTonalButton(
                        onClick = { vm.setWifiTxPowerLive("ra0", txp2g) },
                        enabled = !state.busy && radio2On,
                    ) { Text(if (radio2On) "Aplicar 2.4G" else "Rádio OFF") }
                }
            }
        }

        // Connected Wi-Fi Clients
        item {
            SectionCard(title = "Clientes Conectados (${wifi.clients.size})", icon = Icons.Filled.Devices) {
                if (wifi.clients.isEmpty()) {
                    Text("Nenhum cliente Wi-Fi conectado.", style = MaterialTheme.typography.bodySmall)
                } else {
                    wifi.clients.forEachIndexed { idx, c ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    c.hostName.ifBlank { c.mac },
                                    fontFamily = if (c.hostName.isBlank()) FontFamily.Monospace else FontFamily.Default,
                                    style = MaterialTheme.typography.bodySmall,
                                    fontWeight = if (c.hostName.isNotBlank()) FontWeight.Medium else FontWeight.Normal,
                                )
                                val sub = listOfNotNull(
                                    c.mac.takeIf { c.hostName.isNotBlank() && it.isNotBlank() },
                                    c.ip.takeIf { it.isNotBlank() },
                                    listOf(c.band, c.standard).filter { it.isNotBlank() }.joinToString(" ").takeIf { it.isNotBlank() },
                                ).joinToString(" · ")
                                if (sub.isNotBlank()) {
                                    Text(sub, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                }
                            }
                            Column(horizontalAlignment = Alignment.End) {
                                Text("${c.signalDbm ?: "-"} dBm", fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
                                Text("TX ${c.txRateMbps} / RX ${c.rxRateMbps}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }
                }
            }
        }

        // Site Survey
        item {
            SectionCard(title = "Site Survey", icon = Icons.Filled.Radar) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    FilledTonalButton(onClick = { vm.runSiteSurvey("ra0") }, enabled = !state.busy) { Text("Scan 2.4 GHz") }
                    OutlinedButton(onClick = { vm.runSiteSurvey("rai0") }, enabled = !state.busy) { Text("Scan 5 GHz") }
                }
                if (state.siteSurveyOutput.isNotBlank()) {
                    Text(
                        text = state.siteSurveyOutput.take(3000),
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                    )
                }
            }
        }
    }
}
