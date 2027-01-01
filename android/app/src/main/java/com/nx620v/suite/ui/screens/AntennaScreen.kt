package com.nx620v.suite.ui.screens

import androidx.compose.foundation.Canvas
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
import androidx.compose.material.icons.filled.GridView
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.SettingsInputAntenna
import androidx.compose.material.icons.filled.SignalCellularAlt
import androidx.compose.material3.Button
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.BeamPanelInfo
import com.nx620v.suite.data.BeamPrecoderInfo
import com.nx620v.suite.data.BeamformingSnapshot
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.rsrpColor
import com.nx620v.suite.ui.theme.sinrColor
import kotlinx.coroutines.delay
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

private fun beamMiddled(idx: Int, count: Int): Int =
    if (count <= 1) idx else (idx + count / 2) % count

@Composable
private fun PmiBeamGridCanvas(
    panel: BeamPanelInfo,
    precoder: BeamPrecoderInfo?,
    trail: List<Float>,
) {
    val cols = panel.cols.coerceAtLeast(1)
    val rows = panel.rows.coerceAtLeast(1)
    val accent = MaterialTheme.colorScheme.primary
    val track = MaterialTheme.colorScheme.onSurface.copy(alpha = 0.08f)
    val guide = MaterialTheme.colorScheme.onSurface.copy(alpha = 0.18f)
    val heightDp = if (rows == 1) 26.dp else (rows.coerceAtMost(12) * 12).dp

    Canvas(
        modifier = Modifier
            .fillMaxWidth()
            .height(heightDp),
    ) {
        val cellW = size.width / cols
        val cellH = size.height / rows
        val gap = if (cellW > 12.dp.toPx()) 2.dp.toPx() else 1.25.dp.toPx()
        val corner = CornerRadius(minOf(4.dp.toPx(), cellW / 4f, cellH / 4f))
        val boxW = (cellW - gap).coerceAtLeast(2f)
        val boxH = (cellH - gap).coerceAtLeast(2f)

        fun cellOffset(c: Int, r: Int): Offset =
            Offset(beamMiddled(c, cols) * cellW + gap / 2f, (rows - 1 - r) * cellH + gap / 2f)

        for (r in 0 until rows) {
            for (c in 0 until cols) {
                val at = cellOffset(c, r)
                drawRoundRect(track, at, Size(boxW, boxH), corner)
                val share = trail.getOrNull(r * cols + c) ?: 0f
                if (share > 0.005f) {
                    val alpha = (0.12f * minOf(1f, share * 8f) + 0.34f * share).coerceIn(0f, 0.55f)
                    drawRoundRect(accent.copy(alpha = alpha), at, Size(boxW, boxH), corner)
                }
            }
        }
        if (cols > 1) {
            val cx = beamMiddled(0, cols) * cellW
            drawLine(
                color = guide,
                start = Offset(cx, 0f),
                end = Offset(cx, size.height),
                strokeWidth = 1.dp.toPx(),
                pathEffect = PathEffect.dashPathEffect(floatArrayOf(6f, 6f)),
            )
        }
        if (precoder != null) {
            val sc = precoder.secondCol
            val sr = precoder.secondRow
            if (sc != null && sr != null && sc in 0 until cols && sr in 0 until rows) {
                val strokeW = 1.5.dp.toPx()
                val at = cellOffset(sc, sr) + Offset(strokeW / 2f, strokeW / 2f)
                drawRoundRect(
                    color = accent.copy(alpha = 0.85f),
                    topLeft = at,
                    size = Size((boxW - strokeW).coerceAtLeast(2f), (boxH - strokeW).coerceAtLeast(2f)),
                    cornerRadius = corner,
                    style = Stroke(width = strokeW),
                )
            }
            val w = precoder.width.coerceAtLeast(1)
            val vis0 = beamMiddled(precoder.col.coerceIn(0, cols - 1), cols)
            val y = (rows - 1 - precoder.row.coerceIn(0, rows - 1)) * cellH + gap / 2f
            if (w == 1 || vis0 + w <= cols) {
                drawRoundRect(
                    color = accent.copy(alpha = 0.88f),
                    topLeft = Offset(vis0 * cellW + gap / 2f, y),
                    size = Size((cellW * w - gap).coerceAtLeast(2f), boxH),
                    cornerRadius = corner,
                )
            } else {
                for (i in 0 until w) {
                    val vis = beamMiddled((precoder.col + i) % cols, cols)
                    drawRoundRect(
                        color = accent.copy(alpha = 0.88f),
                        topLeft = Offset(vis * cellW + gap / 2f, y),
                        size = Size(boxW, boxH),
                        cornerRadius = corner,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun BeamformingSection(
    snap: BeamformingSnapshot,
    live: Boolean,
    selectedPanel: String,
    enablingDiag: Boolean,
    onToggleLive: () -> Unit,
    onSelectPanel: (String) -> Unit,
    onEnableDiag: () -> Unit,
) {
    val panel = snap.panel
    val precoder = snap.precoder
    val statusText = when {
        !live -> "PAUSADO"
        snap.connected -> "AO VIVO"
        snap.error.isNotBlank() -> "INDISPONÍVEL"
        else -> "CONECTANDO"
    }
    val statusColor = when {
        !live -> MaterialTheme.colorScheme.outline
        snap.connected -> MaterialTheme.colorScheme.tertiary
        snap.error.isNotBlank() -> MaterialTheme.colorScheme.error
        else -> MaterialTheme.colorScheme.primary
    }

    SectionCard(
        title = "Beamforming 5G NR",
        icon = Icons.Filled.GridView,
        helpTip = "Acompanha em tempo real os feixes SSB da célula servidora e a grade de precodificação PMI (Type I Single-Panel) com rastro de 10 s. A captura encerra ao sair desta tela.",
        trailing = { StatusPill(text = statusText, color = statusColor) },
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (live) {
                OutlinedButton(onClick = onToggleLive, modifier = Modifier.weight(1f)) { Text("Pausar") }
            } else {
                Button(onClick = onToggleLive, modifier = Modifier.weight(1f)) { Text("Iniciar") }
            }
            if (!snap.connected && snap.error.isNotBlank()) {
                FilledTonalButton(
                    onClick = onEnableDiag,
                    enabled = !enablingDiag,
                    modifier = Modifier.weight(1f),
                ) {
                    Text(if (enablingDiag) "Ativando…" else "Ativar diagnóstico")
                }
            }
        }

        // Seletor de painel (Auto + principais paineis Type I)
        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            listOf("auto" to "Auto", "8x2" to "8×2 (32p)", "4x4" to "4×4 (32p)", "4x2" to "4×2 (16p)", "4x1" to "4×1 (8p)", "2x2" to "2×2 (8p)", "2x1" to "2×1 (4p)").forEach { (key, label) ->
                FilterChip(
                    selected = selectedPanel == key,
                    onClick = { onSelectPanel(key) },
                    label = { Text(label, style = MaterialTheme.typography.labelSmall) },
                )
            }
        }

        if (!snap.nrAvailable) {
            Text(
                text = "Conectado em 4G LTE — Beamforming 5G NR indisponível.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        if (snap.held) {
            Text(
                text = "5G NSA — preservando última leitura 5G (há ${snap.heldAgeSec ?: 0} s).",
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.tertiary,
            )
        }

        if (snap.pci != null || panel != null || snap.puschTxPwr != null || snap.pucchTxPwr != null) {
            val meta = buildList {
                if (snap.pci != null) add("n${snap.band ?: "?"} · PCI ${snap.pci}")
                if (panel != null) add("Painel ${panel.n1}×${panel.n2} (${panel.ports}p · ${panel.source})")
                if (snap.connected) add("CSI 10s: ${snap.csiCount10s}")
                snap.puschTxPwr?.let { add("PUSCH ${String.format(Locale.US, "%.1f", it)} dBm") }
                snap.pucchTxPwr?.let { add("PUCCH ${String.format(Locale.US, "%.1f", it)} dBm") }
                snap.pathLossDb?.let { add("PL $it dB") }
            }.joinToString(" · ")
            Text(
                text = meta,
                style = MaterialTheme.typography.labelSmall,
                fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }

        if (snap.ssbBeams.isNotEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    text = "Feixes SSB (Célula Servidora)",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                snap.ssbBeams.take(8).forEach { bm ->
                    val lbl = buildString {
                        append("SSB ${bm.ssb}")
                        if (bm.serving) append(" ●")
                        if (bm.sinr != null) append(" · SINR ${bm.sinr} dB")
                    }
                    RxChainBarRow(label = lbl, valueDbm = bm.rsrp)
                }
            }
        }

        if (panel != null && panel.cols > 0 && panel.rows > 0) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = "Grade PMI (${panel.cols} × ${panel.rows}) · índice 0 central · rastro 10 s",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                PmiBeamGridCanvas(panel = panel, precoder = precoder, trail = snap.trail)
            }
        } else if (snap.connected) {
            Text(
                text = "Conectado ao modem — gere tráfego 5G NR para exibir relatórios CSI/PMI na grade.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }

        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            MetricTile(
                label = "PMI i1",
                value = precoder?.let { "${it.i11}/${it.i12}/${it.i13}" } ?: "—",
                unit = if (precoder?.halved == true) "×2" else "",
                modifier = Modifier.weight(1f),
            )
            MetricTile(
                label = "PMI i2",
                value = precoder?.i2?.toString() ?: "—",
                modifier = Modifier.weight(1f),
            )
            MetricTile(
                label = "Rank",
                value = precoder?.rank?.toString() ?: "—",
                modifier = Modifier.weight(1f),
            )
            MetricTile(
                label = "CQI",
                value = precoder?.cqi?.toString() ?: "—",
                modifier = Modifier.weight(1f),
            )
        }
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

    LaunchedEffect(state.beamformingLive, state.beamformingPanel) {
        if (!state.beamformingLive) return@LaunchedEffect
        while (true) {
            vm.pollBeamformingOnce()
            delay(700L)
        }
    }
    DisposableEffect(Unit) {
        onDispose { vm.stopBeamformingCapture() }
    }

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

        // Beamforming 5G NR (grade PMI + feixes SSB sob demanda)
        item {
            BeamformingSection(
                snap = state.beamforming,
                live = state.beamformingLive,
                selectedPanel = state.beamformingPanel,
                enablingDiag = state.beamformingEnablingDiag,
                onToggleLive = { vm.toggleBeamformingLive() },
                onSelectPanel = { vm.setBeamformingPanel(it) },
                onEnableDiag = { vm.enableBeamformingDiagStream() },
            )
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
