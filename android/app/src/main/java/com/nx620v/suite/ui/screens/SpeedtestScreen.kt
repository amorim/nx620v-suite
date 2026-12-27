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
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.CloudDownload
import androidx.compose.material.icons.filled.DeleteOutline
import androidx.compose.material.icons.filled.History
import androidx.compose.material.icons.filled.OpenInBrowser
import androidx.compose.material.icons.filled.Public
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Router
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Share
import androidx.compose.material.icons.filled.Speed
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
    val st = state.speedtest
    val ookla = state.ooklaStatus
    val context = LocalContext.current
    val timeFmt = remember { SimpleDateFormat("dd/MM HH:mm", Locale.getDefault()) }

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

    Column(modifier = Modifier.fillMaxSize()) {
        PrimaryTabRow(selectedTabIndex = tab) {
            Tab(selected = tab == 0, onClick = { tab = 0; vm.checkOoklaStatus() }, text = { Text("WAN (Ookla)") })
            Tab(selected = tab == 1, onClick = { tab = 1 }, text = { Text("LAN (Wi-Fi)") })
        }

        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // Shared Live Results Card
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
        }
    }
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

    val results = remember(query, state.ooklaServers, state.ooklaCatalogCount) {
        vm.searchOoklaServers(query)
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
