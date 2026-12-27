package com.nx620v.suite.ui.screens

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Public
import androidx.compose.material.icons.filled.Router
import androidx.compose.material.icons.filled.Speed
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.PrimaryTabRow
import androidx.compose.material3.Tab
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalGood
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
    val st = state.speedtest
    val ookla = state.ooklaStatus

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
                            StatusPill(
                                text = st.phase.uppercase(),
                                color = if (st.running) MaterialTheme.colorScheme.primary else SignalGood,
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
                    if (st.serverLabel.isNotBlank() || st.detail.isNotBlank()) {
                        Text(
                            text = listOf(st.serverLabel, st.detail).filter { it.isNotBlank() }.joinToString("\n"),
                            style = MaterialTheme.typography.labelSmall,
                            fontFamily = FontFamily.Monospace,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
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
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                if (st.running) {
                                    Button(
                                        onClick = { vm.cancelSpeedtest() },
                                        colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                                        modifier = Modifier.weight(1f),
                                    ) { Text("Stop") }
                                } else {
                                    Button(
                                        onClick = { vm.runWanSpeedtest() },
                                        enabled = !state.busy,
                                        modifier = Modifier.weight(1f),
                                    ) { Text("Start WAN Test") }
                                }
                                OutlinedButton(
                                    onClick = { vm.loadOoklaServers() },
                                    enabled = !state.busy && !st.running,
                                ) { Text("Servers") }
                            }
                            if (state.ooklaServers.isNotEmpty()) {
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    FilterChip(
                                        selected = state.selectedOoklaServerId == null,
                                        onClick = { vm.selectOoklaServer(null) },
                                        label = { Text("Auto") },
                                    )
                                    state.ooklaServers.take(8).forEach { srv ->
                                        FilterChip(
                                            selected = state.selectedOoklaServerId == srv.id,
                                            onClick = { vm.selectOoklaServer(srv.id) },
                                            label = { Text("${srv.name} (${srv.location})") },
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            } else {
                // LAN nx_speedd (Phone Wi-Fi <-> NX620v)
                item {
                    SectionCard(title = "LAN Speedtest (Phone ↔ Router)", icon = Icons.Filled.Router) {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            listOf(5, 10).forEach { s ->
                                FilterChip(selected = lanDuration == s, onClick = { lanDuration = s }, label = { Text("${s}s") })
                            }
                            listOf(4, 8).forEach { n ->
                                FilterChip(selected = lanStreams == n, onClick = { lanStreams = n }, label = { Text("$n streams") })
                            }
                        }
                        if (st.running) {
                            Button(
                                onClick = { vm.cancelSpeedtest() },
                                colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Stop LAN Test") }
                        } else {
                            FilledTonalButton(
                                onClick = { vm.runLanSpeedtest(lanDuration, lanStreams) },
                                enabled = !state.busy,
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Start LAN Burst (nx_speedd)") }
                        }
                    }
                }
            }
        }
    }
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
