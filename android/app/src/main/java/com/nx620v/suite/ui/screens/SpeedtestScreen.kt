package com.nx620v.suite.ui.screens

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.AddAlarm
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.CloudDownload
import androidx.compose.material.icons.filled.DeleteOutline
import androidx.compose.material.icons.filled.Downloading
import androidx.compose.material.icons.filled.History
import androidx.compose.material.icons.filled.Memory
import androidx.compose.material.icons.filled.OpenInBrowser
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Public
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.RestartAlt
import androidx.compose.material.icons.filled.Router
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Share
import androidx.compose.material.icons.filled.Speed
import androidx.compose.material.icons.filled.Stop
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.PrimaryTabRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Tab
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.UiCatalogs
import com.nx620v.suite.data.NetloadServer
import com.nx620v.suite.data.OoklaServer
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.SignalPoor
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SpeedtestScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    var tab by remember { mutableIntStateOf(0) }
    var lanDuration by remember { mutableIntStateOf(5) }
    var lanStreams by remember { mutableIntStateOf(4) }
    var showServerPicker by remember { mutableStateOf(false) }

    // NetLoad configuration state (synced automatically when attaching to a live router instance)
    var nlServerCode by remember { mutableStateOf("sao") }
    var nlCustomUrl by remember { mutableStateOf("") }
    var nlThreads by remember { mutableIntStateOf(8) }
    var nlRateMbps by remember { mutableStateOf(0.0) }
    var nlCustomRateText by remember { mutableStateOf("") }
    var nlDurationSec by remember { mutableStateOf(300L) }
    var nlTargetMbText by remember { mutableStateOf("") }
    var showNetloadServerPicker by remember { mutableStateOf(false) }
    var lastAttachedRunId by remember { mutableStateOf("") }

    val st = state.speedtest
    val ookla = state.ooklaStatus
    val nl = state.netload
    val context = LocalContext.current
    val timeFmt = remember { SimpleDateFormat("dd/MM HH:mm", Locale.getDefault()) }

    LaunchedEffect(nl.runId, nl.running) {
        if (nl.running && nl.runId.isNotBlank() && lastAttachedRunId != nl.runId) {
            lastAttachedRunId = nl.runId
            if (nl.serverCode.isNotBlank() && nl.serverCode != "custom") {
                nlServerCode = nl.serverCode
                nlCustomUrl = ""
            } else if (nl.url.isNotBlank()) {
                nlCustomUrl = nl.url
            }
            nlThreads = nl.threads.coerceIn(1, 32)
            nlRateMbps = nl.rateLimitMbps
            nlCustomRateText = if (nl.rateLimitMbps > 0.0) {
                if (nl.rateLimitMbps % 1.0 == 0.0) nl.rateLimitMbps.toLong().toString() else nl.rateLimitMbps.toString()
            } else ""
            nlDurationSec = nl.durationSec
        } else if (!nl.running) {
            lastAttachedRunId = ""
        }
    }

    if (showServerPicker) {
        OoklaServerPickerDialog(
            state = state,
            vm = vm,
            onDismiss = { showServerPicker = false },
            onSelect = { srv ->
                vm.selectOoklaServer(srv)
                showServerPicker = false
            },
        )
    }

    if (showNetloadServerPicker) {
        NetloadServerPickerDialog(
            selectedCode = nlServerCode,
            onDismiss = { showNetloadServerPicker = false },
            onSelect = { srv ->
                nlServerCode = srv.code
                nlCustomUrl = ""
                showNetloadServerPicker = false
            },
        )
    }

    Column(modifier = Modifier.fillMaxSize()) {
        PrimaryTabRow(selectedTabIndex = tab) {
            Tab(selected = tab == 0, onClick = { tab = 0; vm.checkOoklaStatus() }, text = { Text("WAN (Ookla)") })
            Tab(selected = tab == 1, onClick = { tab = 1 }, text = { Text("LAN (Wi-Fi)") })
            Tab(
                selected = tab == 2,
                onClick = { tab = 2; vm.startNetloadPolling() },
                text = { Text(if (nl.running) "NetLoad ●" else "NetLoad") },
            )
        }

        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (tab == 2) {
                // Dedicated NetLoad in RAM tab (atomic single-instance shared with PC Web)
                item {
                    val statusColor = when (nl.status) {
                        "running" -> SignalGood
                        "paused" -> SignalFair
                        "error" -> SignalPoor
                        "finished" -> MaterialTheme.colorScheme.primary
                        else -> MaterialTheme.colorScheme.outline
                    }
                    val statusText = when (nl.status) {
                        "running" -> "EM EXECUÇÃO"
                        "paused" -> "PAUSADO"
                        "finished" -> "CONCLUÍDO"
                        "stopped" -> "PARADO"
                        "error" -> "ERRO"
                        else -> "OCIOSO"
                    }
                    SectionCard(
                        title = "NetLoad em RAM (NX620v)",
                        icon = Icons.Filled.Downloading,
                        helpTip = "Gera tráfego HTTP contínuo descartado em RAM (zero desgaste da flash) para estresse térmico/RF.",
                        trailing = { StatusPill(text = statusText, color = statusColor) },
                    ) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            StatusPill("RAM /var/tmp · 0 B flash", MaterialTheme.colorScheme.primary)
                            if (nl.pid > 0) {
                                StatusPill("PID ${nl.pid}", MaterialTheme.colorScheme.secondary)
                            }
                            if (nl.rateLimitMbps > 0.0) {
                                StatusPill("Limite ${nl.rateLimitMbps.toInt()} Mbps", SignalFair)
                            }
                        }
                        if (nl.errorMsg.isNotBlank()) {
                            Text(
                                text = nl.errorMsg,
                                style = MaterialTheme.typography.bodySmall,
                                color = SignalPoor,
                            )
                        }
                        if (nl.running) {
                            val progress = when {
                                nl.targetBytes > 0L -> (nl.totalBytes.toDouble() / nl.targetBytes.toDouble()).toFloat().coerceIn(0f, 1f)
                                nl.durationSec > 0L -> (nl.elapsedSec / nl.durationSec.toDouble()).toFloat().coerceIn(0f, 1f)
                                else -> null
                            }
                            if (progress != null) {
                                LinearProgressIndicator(progress = { progress }, modifier = Modifier.fillMaxWidth())
                            } else {
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                            }
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            MetricTile(
                                label = "Taxa Atual",
                                value = String.format(Locale.US, "%.1f", nl.currentMbps),
                                unit = "Mbps",
                                accent = if (nl.running && !nl.paused) SignalGood else MaterialTheme.colorScheme.primary,
                                modifier = Modifier.weight(1f),
                            )
                            MetricTile(
                                label = "Média / Pico",
                                value = "${String.format(Locale.US, "%.0f", nl.avgMbps)}/${String.format(Locale.US, "%.0f", nl.peakMbps)}",
                                unit = "Mbps",
                                modifier = Modifier.weight(1f),
                            )
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            MetricTile(
                                label = "Transferido",
                                value = formatNetloadBytes(nl.totalBytes),
                                unit = if (nl.targetBytes > 0L) "/ ${formatNetloadBytes(nl.targetBytes)}" else "RAM",
                                modifier = Modifier.weight(1f),
                            )
                            MetricTile(
                                label = "Tempo / Threads",
                                value = formatNetloadDuration(nl.elapsedSec),
                                unit = "${nl.activeThreads}/${nl.threads}T",
                                modifier = Modifier.weight(1f),
                            )
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            MetricTile(
                                label = "Ping sob Carga",
                                value = nl.pingMs?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                                unit = "ms",
                                modifier = Modifier.weight(1f),
                            )
                            MetricTile(
                                label = "Jitter",
                                value = nl.jitterMs?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                                unit = "ms",
                                modifier = Modifier.weight(1f),
                            )
                            MetricTile(
                                label = "Perda",
                                value = String.format(Locale.US, "%.0f", nl.packetLossPct),
                                unit = "%",
                                modifier = Modifier.weight(1f),
                            )
                        }
                        if (nl.history.size >= 2) {
                            ThroughputCurve(dl = nl.history, ul = emptyList())
                        }
                        Text(
                            text = buildString {
                                append("Alvo: ${nl.serverLabel}")
                                if (nl.serverIp.isNotBlank()) append(" (${nl.serverIp})")
                                if (nl.durationSec > 0L && nl.running) {
                                    append(" · Restante ${formatNetloadDuration(nl.remainingSec)}")
                                }
                                if (nl.runId.isNotBlank()) append("\nInstância ${nl.runId}")
                            },
                            style = MaterialTheme.typography.labelSmall,
                            fontFamily = FontFamily.Monospace,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }

                item {
                    val activeSrv = remember(nlServerCode) { UiCatalogs.findNetloadServer(nlServerCode) }
                    SectionCard(
                        title = "Configuração e Controle",
                        icon = Icons.Filled.Memory,
                    ) {
                        // DataPacket server selector
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.45f),
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable(enabled = !nl.running && !state.netloadBusy) { showNetloadServerPicker = true },
                        ) {
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 10.dp),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = "Servidor DataPacket (10 GB)",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                    Text(
                                        text = "${activeSrv.label} · ${activeSrv.code.uppercase()} (${activeSrv.ip})",
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                Icon(Icons.Filled.Search, contentDescription = "Escolher servidor NetLoad")
                            }
                        }

                        if (!nl.running) {
                            OutlinedTextField(
                                value = nlCustomUrl,
                                onValueChange = { nlCustomUrl = it },
                                label = { Text("URL personalizada (opcional)") },
                                placeholder = { Text("https://... (vazio usa o servidor acima)") },
                                singleLine = true,
                                enabled = !state.netloadBusy,
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }

                        // Threads (live-tunable)
                        Text("Threads (ajustável ao vivo)", style = MaterialTheme.typography.labelMedium)
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            listOf(1, 2, 4, 8, 16, 32).forEach { n ->
                                val selected = (if (nl.running) nl.threads else nlThreads) == n
                                FilterChip(
                                    selected = selected,
                                    enabled = !state.netloadBusy,
                                    onClick = {
                                        nlThreads = n
                                        if (nl.running) vm.controlNetload(threads = n)
                                    },
                                    label = { Text("${n}T") },
                                )
                            }
                        }

                        // Rate limit (live-tunable)
                        Text("Limite de Taxa (ajustável ao vivo)", style = MaterialTheme.typography.labelMedium)
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            listOf(0.0, 50.0, 100.0, 250.0, 500.0).forEach { r ->
                                val cur = if (nl.running) nl.rateLimitMbps else nlRateMbps
                                val selected = kotlin.math.abs(cur - r) < 0.5
                                FilterChip(
                                    selected = selected,
                                    enabled = !state.netloadBusy,
                                    onClick = {
                                        nlRateMbps = r
                                        nlCustomRateText = if (r > 0.0) r.toInt().toString() else ""
                                        if (nl.running) vm.controlNetload(rateMbps = r)
                                    },
                                    label = { Text(if (r == 0.0) "MAX" else "${r.toInt()}M") },
                                )
                            }
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            OutlinedTextField(
                                value = nlCustomRateText,
                                onValueChange = { nlCustomRateText = it.filter { ch -> ch.isDigit() || ch == '.' || ch == ',' } },
                                label = { Text("Taxa manual (Mbps)") },
                                placeholder = { Text("0 = MAX") },
                                singleLine = true,
                                enabled = !state.netloadBusy,
                                modifier = Modifier.weight(1f),
                            )
                            OutlinedButton(
                                enabled = !state.netloadBusy,
                                onClick = {
                                    val cleaned = nlCustomRateText.trim().replace(',', '.')
                                    val parsed = if (cleaned.isEmpty()) 0.0 else cleaned.toDoubleOrNull()
                                    if (parsed == null || !parsed.isFinite() || parsed < 0.0 || parsed > 10000.0) {
                                        return@OutlinedButton
                                    }
                                    nlRateMbps = parsed
                                    if (nl.running) vm.controlNetload(rateMbps = parsed)
                                },
                            ) { Text("Aplicar") }
                        }

                        if (!nl.running) {
                            // Duration & optional data cap
                            Text("Duração", style = MaterialTheme.typography.labelMedium)
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                listOf("1m" to 60L, "5m" to 300L, "10m" to 600L, "30m" to 1800L, "∞" to 0L).forEach { (lbl, sec) ->
                                    FilterChip(
                                        selected = nlDurationSec == sec,
                                        enabled = !state.netloadBusy,
                                        onClick = { nlDurationSec = sec },
                                        label = { Text(lbl) },
                                    )
                                }
                            }
                            OutlinedTextField(
                                value = nlTargetMbText,
                                onValueChange = { nlTargetMbText = it.filter { ch -> ch.isDigit() } },
                                label = { Text("Limite de volume em MB (opcional)") },
                                placeholder = { Text("0 = sem limite") },
                                singleLine = true,
                                enabled = !state.netloadBusy,
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Button(
                                    onClick = {
                                        vm.startNetload(
                                            serverCode = nlServerCode,
                                            customUrl = nlCustomUrl,
                                            threads = nlThreads,
                                            rateMbps = nlRateMbps,
                                            durationSec = nlDurationSec,
                                            targetMb = nlTargetMbText.toLongOrNull() ?: 0L,
                                        )
                                    },
                                    enabled = !state.netloadBusy,
                                    modifier = Modifier.weight(1f),
                                ) {
                                    Icon(Icons.Filled.PlayArrow, contentDescription = null)
                                    Text(" Iniciar NetLoad")
                                }
                                if (nl.status != "idle") {
                                    OutlinedButton(
                                        onClick = { vm.resetNetload() },
                                        enabled = !state.netloadBusy,
                                    ) {
                                        Icon(Icons.Filled.RestartAlt, contentDescription = "Limpar")
                                    }
                                }
                            }
                        } else {
                            // Live control actions (shared atomically with PC Web!)
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                FilledTonalButton(
                                    onClick = { vm.controlNetload(pause = !nl.paused) },
                                    enabled = !state.netloadBusy,
                                ) {
                                    Icon(
                                        if (nl.paused) Icons.Filled.PlayArrow else Icons.Filled.Pause,
                                        contentDescription = null,
                                    )
                                    Text(if (nl.paused) " Retomar" else " Pausar")
                                }
                                OutlinedButton(
                                    onClick = { vm.controlNetload(extendSec = 600L, toast = "+10 min adicionados") },
                                    enabled = !state.netloadBusy,
                                ) {
                                    Icon(Icons.Filled.AddAlarm, contentDescription = null)
                                    Text(" +10 min")
                                }
                                Button(
                                    onClick = { vm.controlNetload(stop = true, toast = "NetLoad encerrado") },
                                    enabled = !state.netloadBusy,
                                    colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                                ) {
                                    Icon(Icons.Filled.Stop, contentDescription = null)
                                    Text(" Parar")
                                }
                            }
                        }
                    }
                }
            } else {
            // Shared Live Results Card (WAN / LAN)
            item {
                SectionCard(
                    title = if (st.mode == "lan") "LAN Throughput" else "Speedtest Results",
                    icon = Icons.Filled.Speed,
                    trailing = {
                        if (st.phase.isNotBlank()) {
                            val pillColor = when {
                                st.running -> MaterialTheme.colorScheme.primary
                                st.phase == "error" -> SignalPoor
                                st.phase == "cancelled" -> SignalFair
                                else -> SignalGood
                            }
                            StatusPill(
                                text = st.phase.uppercase(),
                                color = pillColor,
                            )
                        }
                    },
                ) {
                    if (st.running) {
                        LinearProgressIndicator(
                            progress = { st.progress.coerceIn(0f, 1f) },
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        MetricTile(
                            label = "Download",
                            value = st.downloadMbps?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                            unit = "Mbps",
                            accent = SignalGood,
                            modifier = Modifier.weight(1f),
                        )
                        MetricTile(
                            label = "Upload",
                            value = st.uploadMbps?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                            unit = "Mbps",
                            accent = MaterialTheme.colorScheme.primary,
                            modifier = Modifier.weight(1f),
                        )
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        MetricTile(
                            label = "Ping",
                            value = st.pingMs?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                            unit = "ms",
                            modifier = Modifier.weight(1f),
                        )
                        MetricTile(
                            label = "Jitter",
                            value = st.jitterMs?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                            unit = "ms",
                            modifier = Modifier.weight(1f),
                        )
                        if (st.packetLossPct != null) {
                            MetricTile(
                                label = "Loss",
                                value = String.format(Locale.US, "%.1f", st.packetLossPct),
                                unit = "%",
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                    if (st.dlCurve.size >= 2 || st.ulCurve.size >= 2) {
                        ThroughputCurve(dl = st.dlCurve, ul = st.ulCurve)
                    }
                    if (st.rfSummary.isNotBlank() || st.peakTempC != null) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            if (st.rfSummary.isNotBlank()) {
                                StatusPill(st.rfSummary, MaterialTheme.colorScheme.primary)
                            }
                            st.peakTempC?.let { temp ->
                                val col = when {
                                    temp >= 85.0 -> SignalPoor
                                    temp >= 70.0 -> SignalFair
                                    else -> SignalGood
                                }
                                StatusPill(String.format(Locale.US, "Peak %.1f°C", temp), col)
                            }
                        }
                    }
                    if (st.serverLabel.isNotBlank() || st.detail.isNotBlank()) {
                        Text(
                            text = listOf(st.serverLabel, st.detail).filter { it.isNotBlank() }.joinToString("\n"),
                            style = MaterialTheme.typography.labelSmall,
                            fontFamily = FontFamily.Monospace,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    if (st.resultUrl.isNotBlank()) {
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            FilledTonalButton(
                                onClick = {
                                    runCatching {
                                        val uri = Uri.parse(st.resultUrl)
                                        if (uri.scheme == "https" || uri.scheme == "http") {
                                            context.startActivity(Intent(Intent.ACTION_VIEW, uri))
                                        }
                                    }
                                },
                            ) {
                                Icon(Icons.Filled.OpenInBrowser, contentDescription = null)
                                Text(" Open Result")
                            }
                            OutlinedButton(
                                onClick = {
                                    val shareText = buildString {
                                        append("NX620v Speedtest: ")
                                        st.downloadMbps?.let { append("DL %.1f Mbps ".format(Locale.US, it)) }
                                        st.uploadMbps?.let { append("/ UL %.1f Mbps ".format(Locale.US, it)) }
                                        st.pingMs?.let { append("/ Ping %.1f ms ".format(Locale.US, it)) }
                                        if (st.rfSummary.isNotBlank()) append("(${st.rfSummary}) ")
                                        append(st.resultUrl)
                                    }
                                    runCatching {
                                        val intent = Intent(Intent.ACTION_SEND).apply {
                                            type = "text/plain"
                                            putExtra(Intent.EXTRA_TEXT, shareText)
                                        }
                                        context.startActivity(Intent.createChooser(intent, "Share Speedtest Result"))
                                    }
                                },
                            ) {
                                Icon(Icons.Filled.Share, contentDescription = null)
                                Text(" Share")
                            }
                        }
                    }
                }
            }

            if (tab == 0) {
                // WAN Ookla CLI on Router
                item {
                    SectionCard(
                        title = "Router Ookla WAN CLI",
                        icon = Icons.Filled.Public,
                        helpTip = "Ookla usa o binário oficial no roteador; na aba LAN mede o enlace local Wi-Fi/cabo.",
                        trailing = {
                            StatusPill(
                                text = if (ookla.installed) "INSTALLED" else "NOT INSTALLED",
                                color = if (ookla.installed) SignalGood else MaterialTheme.colorScheme.outline,
                            )
                        },
                    ) {
                        if (!ookla.installed) {
                            Button(
                                onClick = { vm.installOokla() },
                                enabled = !state.busy && !st.running,
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Install Ookla CLI 1.2.0 on Router") }
                        } else {
                            // Current selected server summary
                            val selSrv = state.selectedOoklaServer
                            Surface(
                                shape = RoundedCornerShape(12.dp),
                                color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.45f),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable(enabled = !st.running) { showServerPicker = true },
                            ) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(horizontal = 12.dp, vertical = 10.dp),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(
                                            text = "Servidor Ookla",
                                            style = MaterialTheme.typography.labelSmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                        Text(
                                            text = if (selSrv != null) {
                                                "${selSrv.name} (${selSrv.location}) · #${selSrv.id}"
                                            } else {
                                                "Automático (melhor servidor próximo)"
                                            },
                                            style = MaterialTheme.typography.bodyMedium,
                                            fontWeight = FontWeight.Medium,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    Icon(Icons.Filled.Search, contentDescription = "Escolher servidor")
                                }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                if (st.running && st.mode == "wan") {
                                    Button(
                                        onClick = { vm.cancelSpeedtest() },
                                        colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                                        modifier = Modifier.weight(1f),
                                    ) { Text("Stop") }
                                } else {
                                    Button(
                                        onClick = { vm.runWanSpeedtest() },
                                        enabled = !state.busy && !st.running,
                                        modifier = Modifier.weight(1f),
                                    ) { Text("Start WAN Test") }
                                }
                                OutlinedButton(
                                    onClick = { showServerPicker = true },
                                    enabled = !st.running,
                                ) { Text("Servidores") }
                            }
                        }
                    }
                }
            } else {
                // LAN nx_speedd (Phone Wi-Fi <-> NX620v)
                item {
                    SectionCard(title = "LAN Speedtest (Phone ↔ Router)", icon = Icons.Filled.Router) {
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            listOf(5, 10).forEach { s ->
                                FilterChip(selected = lanDuration == s, onClick = { lanDuration = s }, label = { Text("${s}s") })
                            }
                            listOf(4, 8).forEach { n ->
                                FilterChip(selected = lanStreams == n, onClick = { lanStreams = n }, label = { Text("$n streams") })
                            }
                        }
                        if (st.running && st.mode == "lan") {
                            Button(
                                onClick = { vm.cancelSpeedtest() },
                                colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Stop LAN Test") }
                        } else {
                            FilledTonalButton(
                                onClick = { vm.runLanSpeedtest(lanDuration, lanStreams) },
                                enabled = !state.busy && !st.running,
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Start LAN Burst (nx_speedd)") }
                        }
                    }
                }
            }
            // Speedtest Local History
            if (state.speedtestHistory.isNotEmpty()) {
                item {
                    SectionCard(
                        title = "Recent Tests (${state.speedtestHistory.size})",
                        icon = Icons.Filled.History,
                        trailing = {
                            IconButton(onClick = { vm.clearSpeedtestHistory() }) {
                                Icon(Icons.Filled.DeleteOutline, contentDescription = "Clear history")
                            }
                        },
                    ) {
                        state.speedtestHistory.take(12).forEachIndexed { idx, h ->
                            if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = "${h.mode.uppercase()} · DL ${h.downloadMbps?.let { "%.1f".format(Locale.US, it) } ?: "-"} / UL ${h.uploadMbps?.let { "%.1f".format(Locale.US, it) } ?: "-"} Mbps",
                                        style = MaterialTheme.typography.bodySmall,
                                        fontFamily = FontFamily.Monospace,
                                    )
                                    Text(
                                        text = listOfNotNull(
                                            timeFmt.format(Date(h.timestampMs)),
                                            h.pingMs?.let { "${"%.1f".format(Locale.US, it)}ms" },
                                            h.rfSummary.takeIf { it.isNotBlank() },
                                            h.peakTempC?.let { "${"%.1f".format(Locale.US, it)}°C" },
                                        ).joinToString(" · "),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                                if (h.resultUrl.isNotBlank()) {
                                    IconButton(
                                        onClick = {
                                            runCatching {
                                                val uri = Uri.parse(h.resultUrl)
                                                if (uri.scheme == "https" || uri.scheme == "http") {
                                                    context.startActivity(Intent(Intent.ACTION_VIEW, uri))
                                                }
                                            }
                                        },
                                    ) {
                                        Icon(Icons.Filled.OpenInBrowser, contentDescription = "Open Ookla URL")
                                    }
                                }
                            }
                        }
                    }
                }
            }
            } // end else (WAN / LAN)
        }
    }
}

private fun formatNetloadBytes(bytes: Long): String {
    if (bytes <= 0L) return "0 B"
    val gb = bytes / (1024.0 * 1024.0 * 1024.0)
    if (gb >= 1.0) return String.format(Locale.US, "%.2f GB", gb)
    val mb = bytes / (1024.0 * 1024.0)
    if (mb >= 1.0) return String.format(Locale.US, "%.1f MB", mb)
    val kb = bytes / 1024.0
    return String.format(Locale.US, "%.0f KB", kb)
}

private fun formatNetloadDuration(sec: Double): String {
    val s = sec.toLong().coerceAtLeast(0L)
    val h = s / 3600L
    val m = (s % 3600L) / 60L
    val r = s % 60L
    return if (h > 0L) {
        String.format(Locale.US, "%d:%02d:%02d", h, m, r)
    } else {
        String.format(Locale.US, "%02d:%02d", m, r)
    }
}

@Composable
private fun NetloadServerPickerDialog(
    selectedCode: String,
    onDismiss: () -> Unit,
    onSelect: (NetloadServer) -> Unit,
) {
    var query by remember { mutableStateOf("") }
    val filtered = remember(query) {
        val q = query.trim().lowercase(Locale.US)
        if (q.isEmpty()) {
            UiCatalogs.NETLOAD_SERVERS
        } else {
            UiCatalogs.NETLOAD_SERVERS.filter {
                it.city.lowercase(Locale.US).contains(q) ||
                    it.country.lowercase(Locale.US).contains(q) ||
                    it.code.contains(q) ||
                    it.regionName.lowercase(Locale.US).contains(q) ||
                    it.ip.contains(q)
            }
        }
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Servidor DataPacket (10 GB)", style = MaterialTheme.typography.titleMedium) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(
                    value = query,
                    onValueChange = { query = it },
                    label = { Text("Buscar cidade, código ou região") },
                    placeholder = { Text("Ex.: sao, Miami, Europa…") },
                    singleLine = true,
                    trailingIcon = if (query.isNotEmpty()) {
                        {
                            IconButton(onClick = { query = "" }) {
                                Icon(Icons.Filled.Clear, contentDescription = "Limpar")
                            }
                        }
                    } else null,
                    modifier = Modifier.fillMaxWidth(),
                )
                Text(
                    text = "${filtered.size} de ${UiCatalogs.NETLOAD_SERVERS.size} servidores disponíveis",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                LazyColumn(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 340.dp),
                ) {
                    itemsIndexed(filtered, key = { _, srv -> srv.code }) { idx, srv ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.3f))
                        val isSel = srv.code == selectedCode
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable { onSelect(srv) }
                                .padding(vertical = 8.dp, horizontal = 4.dp),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = "${srv.label} · ${srv.code.uppercase()}",
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = if (isSel) FontWeight.Bold else FontWeight.Normal,
                                    color = if (isSel) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Text(
                                    text = "${srv.regionName} · ${srv.ip}",
                                    style = MaterialTheme.typography.labelSmall,
                                    fontFamily = FontFamily.Monospace,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            if (isSel) StatusPill("ATIVO", SignalGood)
                        }
                    }
                }
            }
        },
        confirmButton = {
            TextButton(onClick = onDismiss) { Text("Fechar") }
        },
    )
}

@Composable
private fun OoklaServerPickerDialog(
    state: AppUiState,
    vm: MainViewModel,
    onDismiss: () -> Unit,
    onSelect: (OoklaServer?) -> Unit,
) {
    var query by remember { mutableStateOf("") }

    LaunchedEffect(Unit) {
        if (state.ooklaServers.isEmpty() || state.ooklaCatalogCount == 0) {
            vm.loadOoklaServers()
        }
    }

    var results by remember { mutableStateOf<List<com.nx620v.suite.data.OoklaServer>>(emptyList()) }
    LaunchedEffect(query, state.ooklaServers, state.ooklaCatalogCount) {
        results = kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) {
            vm.searchOoklaServers(query)
        }
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text("Selecionar Servidor", style = MaterialTheme.typography.titleMedium)
                Row {
                    IconButton(onClick = { vm.loadOoklaServers() }, enabled = !state.busy) {
                        Icon(Icons.Filled.Refresh, contentDescription = "Atualizar próximos")
                    }
                    IconButton(onClick = { vm.syncOoklaCatalog(force = true) }, enabled = !state.busy) {
                        Icon(Icons.Filled.CloudDownload, contentDescription = "Sincronizar catálogo")
                    }
                }
            }
        },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(
                    value = query,
                    onValueChange = { query = it },
                    label = { Text("Buscar por ID, nome, cidade ou país") },
                    placeholder = { Text("Ex.: 30306, São Paulo, Claro…") },
                    singleLine = true,
                    trailingIcon = if (query.isNotEmpty()) {
                        {
                            IconButton(onClick = { query = "" }) {
                                Icon(Icons.Filled.Clear, contentDescription = "Limpar")
                            }
                        }
                    } else null,
                    modifier = Modifier.fillMaxWidth(),
                )
                Text(
                    text = "${state.ooklaServers.size} próximos · ${state.ooklaCatalogCount} no catálogo global",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                LazyColumn(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 340.dp),
                ) {
                    // Automático sempre fixo em 1º lugar
                    item(key = "auto_server") {
                        val isAuto = state.selectedOoklaServerId == null
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable { onSelect(null) }
                                .padding(vertical = 10.dp, horizontal = 4.dp),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    "Automático (melhor servidor próximo)",
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = if (isAuto) FontWeight.Bold else FontWeight.Medium,
                                    color = if (isAuto) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                                )
                                Text(
                                    "Seleção automática por menor latência",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            if (isAuto) StatusPill("ATIVO", SignalGood)
                        }
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                    }
                    itemsIndexed(results, key = { _, srv -> srv.id }) { idx, srv ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.3f))
                        val isSelected = state.selectedOoklaServerId == srv.id
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable { onSelect(srv) }
                                .padding(vertical = 8.dp, horizontal = 4.dp),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = srv.name.ifBlank { "Server #${srv.id}" },
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = if (isSelected) FontWeight.Bold else FontWeight.Normal,
                                    color = if (isSelected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Text(
                                    text = listOf(srv.location, srv.country, "#${srv.id}")
                                        .filter { it.isNotBlank() }
                                        .joinToString(" · "),
                                    style = MaterialTheme.typography.labelSmall,
                                    fontFamily = FontFamily.Monospace,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (srv.isNearby) {
                                StatusPill("PRÓXIMO", SignalGood)
                            } else if (srv.countryCode.isNotBlank()) {
                                StatusPill(srv.countryCode, MaterialTheme.colorScheme.primary)
                            }
                        }
                    }
                }
            }
        },
        confirmButton = {
            TextButton(onClick = onDismiss) { Text("Fechar") }
        },
    )
}

@Composable
private fun ThroughputCurve(dl: List<Double>, ul: List<Double>) {
    val dlColor = SignalGood
    val ulColor = MaterialTheme.colorScheme.primary
    val maxMbps = ((dl + ul).maxOrNull() ?: 100.0).coerceAtLeast(10.0) * 1.1

    Canvas(
        modifier = Modifier
            .fillMaxWidth()
            .height(92.dp)
            .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.25f), RoundedCornerShape(12.dp))
            .padding(8.dp),
    ) {
        val w = size.width
        val h = size.height
        fun drawCurve(vals: List<Double>, color: Color) {
            if (vals.size < 2) return
            val path = Path()
            val step = w / (vals.size - 1).coerceAtLeast(1)
            vals.forEachIndexed { i, v ->
                val x = i * step
                val y = (h - (v / maxMbps).coerceIn(0.0, 1.0) * h).toFloat()
                if (i == 0) path.moveTo(x, y) else path.lineTo(x, y)
            }
            drawPath(path, color = color, style = Stroke(width = 4f, cap = StrokeCap.Round))
        }
        drawCurve(dl, dlColor)
        drawCurve(ul, ulColor)
    }
}
