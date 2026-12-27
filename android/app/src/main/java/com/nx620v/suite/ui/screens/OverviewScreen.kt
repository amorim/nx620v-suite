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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ShowChart
import androidx.compose.material.icons.filled.CellTower
import androidx.compose.material.icons.filled.DeviceThermostat
import androidx.compose.material.icons.filled.GraphicEq
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Layers
import androidx.compose.material.icons.filled.Memory
import androidx.compose.material.icons.filled.NetworkCheck
import androidx.compose.material.icons.filled.SatelliteAlt
import androidx.compose.material.icons.filled.SettingsInputAntenna
import androidx.compose.material.icons.filled.SimCard
import androidx.compose.material.icons.filled.Sms
import androidx.compose.material.icons.filled.Speed
import androidx.compose.material3.AssistChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.Destination
import com.nx620v.suite.ui.components.MetricTile
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.SignalSparkline
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.AccentCyan
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.SignalPoor
import com.nx620v.suite.ui.theme.rsrpColor
import com.nx620v.suite.ui.theme.sinrColor
import java.util.Locale

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun OverviewScreen(
    state: AppUiState,
    onNavigate: (Destination) -> Unit,
) {
    val t = state.telemetry
    val serving = t.serving
    val ca = t.ca
    val peakTemp = t.thermals.values.maxOrNull()

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (state.connectionError != null) {
            item {
                Surface(
                    color = MaterialTheme.colorScheme.errorContainer,
                    shape = MaterialTheme.shapes.medium,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(
                        text = state.connectionError,
                        color = MaterialTheme.colorScheme.onErrorContainer,
                        style = MaterialTheme.typography.bodySmall,
                        modifier = Modifier.padding(12.dp),
                    )
                }
            }
        }

        // Primary Cellular Signal Card (5G SA, 5G NSA EN-DC, 4G/4G+, 3G WCDMA/HSPA+, 2G)
        item {
            val is3g = serving?.rat in setOf(2, 4, 5, 6)
            val isEndc = ca.isEndc
            val primaryRsrp = if (isEndc && ca.rfRsrp != null) ca.rfRsrp else serving?.rsrp
            val primaryRsrq = if (isEndc && ca.rfRsrq != null) ca.rfRsrq else serving?.rsrq
            val primarySinr = if (isEndc && ca.rfSinr != null) ca.rfSinr else serving?.sinr
            val primaryBand = ca.rfBand?.takeIf { it.isNotBlank() } ?: (serving?.band ?: "-")
            val nrPcc = ca.carriers.firstOrNull { it.tech == "NR" && it.isPcc }
            val primaryPci = if (isEndc && nrPcc?.pci != null) nrPcc.pci else serving?.pci
            val primaryArfcn = if (isEndc && nrPcc?.arfcn != null) nrPcc.arfcn else serving?.arfcn
            val badgeText = t.techBadge.takeIf { it != "-" } ?: t.ratActiveName
            val badgeColor = when {
                badgeText.startsWith("5G") -> SignalGood
                badgeText.startsWith("4G") -> MaterialTheme.colorScheme.primary
                badgeText.startsWith("3G") -> SignalFair
                else -> MaterialTheme.colorScheme.outline
            }
            SectionCard(
                title = serving?.operator?.takeIf { it != "-" } ?: t.deviceModel,
                icon = Icons.Filled.CellTower,
                trailing = {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (t.atStale) {
                            StatusPill("AT STALE", SignalFair)
                        }
                        StatusPill(text = badgeText, color = badgeColor)
                    }
                },
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    MetricTile(
                        label = if (is3g) "RSCP" else "RSRP",
                        value = primaryRsrp?.let { String.format(Locale.US, "%.0f", it) } ?: "-",
                        unit = "dBm",
                        accent = rsrpColor(primaryRsrp),
                        modifier = Modifier.weight(1f),
                    )
                    MetricTile(
                        label = if (is3g) "Ec/No" else "RSRQ",
                        value = primaryRsrq?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                        unit = "dB",
                        modifier = Modifier.weight(1f),
                    )
                    if (!is3g) {
                        MetricTile(
                            label = "SINR",
                            value = primarySinr?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                            unit = "dB",
                            accent = sinrColor(primarySinr),
                            modifier = Modifier.weight(1f),
                        )
                    } else {
                        MetricTile(
                            label = "Freq",
                            value = serving?.freqMhz?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                            unit = "MHz",
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    MetricTile("Band", primaryBand, modifier = Modifier.weight(1f))
                    MetricTile(if (is3g) "PSC" else "PCI", primaryPci?.toString() ?: "-", modifier = Modifier.weight(1f))
                    MetricTile(if (is3g) "UARFCN" else "ARFCN", primaryArfcn?.toString() ?: "-", modifier = Modifier.weight(1f))
                }
                if (isEndc && !ca.anchorBand.isNullOrBlank()) {
                    Surface(
                        shape = RoundedCornerShape(10.dp),
                        color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.4f),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(
                            text = buildString {
                                append("LTE Anchor: ${ca.anchorBand}")
                                ca.anchorBwMhz?.let { bw ->
                                    val s = if (bw % 1.0 == 0.0) bw.toInt().toString() else String.format(Locale.US, "%.1f", bw)
                                    append(" ($s MHz)")
                                }
                                ca.anchorPci?.let { append(" · PCI $it") }
                                ca.anchorRsrp?.let { append(" · %.0f dBm".format(Locale.US, it)) }
                                ca.anchorSinr?.let { append(" · SINR %.1f dB".format(Locale.US, it)) }
                            },
                            style = MaterialTheme.typography.labelSmall,
                            fontFamily = FontFamily.Monospace,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                        )
                    }
                }
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    val idLabel = if (is3g) "RNC/CID" else "eNB/gNB"
                    val idVal = if (serving?.enbId != null && serving.sectorId != null) {
                        "${serving.enbId}/${serving.sectorId}"
                    } else {
                        serving?.enbId?.toString() ?: "-"
                    }
                    Text(
                        text = "$idLabel: $idVal  •  ${if (is3g) "LAC" else "TAC"}: ${serving?.tac?.ifBlank { "-" } ?: "-"}",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    if (t.lock.enabled) {
                        StatusPill("LOCKED", SignalFair)
                    }
                }
            }
        }

        // Carrier Aggregation (AT+EDMFAPP — rich multi-tech breakdown)
        if (ca.active) {
            item {
                val bwLabel = ca.totalDlBwMhz?.let {
                    if (it % 1.0 == 0.0) "${it.toInt()} MHz" else String.format(Locale.US, "%.1f MHz", it)
                }.orEmpty()
                SectionCard(
                    title = when {
                        ca.isEndc -> "5G NSA EN-DC Aggregation"
                        ca.carriers.any { it.tech == "NR" } -> "5G SA Carrier Info"
                        ca.carriers.any { it.tech == "3G" } -> "3G UMTS Carrier Info"
                        ca.isCa -> "4G+ Carrier Aggregation"
                        else -> "LTE Carrier Info"
                    },
                    icon = Icons.Filled.Layers,
                    trailing = {
                        StatusPill(
                            text = listOfNotNull(
                                "${ca.carrierCount}CC",
                                bwLabel.takeIf { it.isNotEmpty() },
                            ).joinToString(" · "),
                            color = if (ca.isCa || ca.isEndc) SignalGood else MaterialTheme.colorScheme.primary,
                        )
                    },
                ) {
                    if (ca.summary.isNotBlank()) {
                        Text(
                            text = ca.summary,
                            style = MaterialTheme.typography.bodyMedium,
                            fontWeight = FontWeight.SemiBold,
                            fontFamily = FontFamily.Monospace,
                        )
                    }
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        ca.carriers.forEach { c ->
                            val bwTxt = c.dlBwMhz?.let { bw ->
                                val s = if (bw % 1.0 == 0.0) bw.toInt().toString() else String.format(Locale.US, "%.1f", bw)
                                " ${s}M"
                            }.orEmpty()
                            val col = when (c.tech) {
                                "NR" -> SignalGood
                                "3G" -> SignalFair
                                else -> MaterialTheme.colorScheme.primary
                            }
                            StatusPill("${c.role} ${c.band}$bwTxt", col)
                        }
                    }
                    if (ca.dlModName != null || ca.ri != null || ca.cqi != null) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            MetricTile("DL Mod", ca.dlModName ?: "-", modifier = Modifier.weight(1f))
                            MetricTile("UL Mod", ca.ulModName ?: "-", modifier = Modifier.weight(1f))
                            MetricTile("Rank / CQI", "R${ca.ri ?: "-"} / ${ca.cqi ?: "-"}", modifier = Modifier.weight(1f))
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            MetricTile("DL/UL MCS", "${ca.dlMcs ?: "-"}/${ca.ulMcs ?: "-"}", modifier = Modifier.weight(1f))
                            MetricTile("TX Pwr", ca.txPwr?.toString() ?: "-", unit = "dBm", modifier = Modifier.weight(1f))
                            MetricTile("SCS / PRB", "${ca.scsKhz ?: "-"}k / ${ca.dlPrb ?: "-"}", modifier = Modifier.weight(1f))
                        }
                    }
                    ca.carriers.forEachIndexed { idx, c ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = buildString {
                                        append("${c.tech} ${c.role} ${c.band}")
                                        c.dlBwMhz?.let { bw ->
                                            val s = if (bw % 1.0 == 0.0) bw.toInt().toString() else String.format(Locale.US, "%.1f", bw)
                                            append(" ${s}M")
                                        }
                                        c.scsKhz?.let { append(" · ${it}kHz") }
                                        c.pci?.let { append(" · PCI $it") }
                                    },
                                    style = MaterialTheme.typography.labelMedium,
                                    fontFamily = FontFamily.Monospace,
                                    fontWeight = if (c.isPcc) FontWeight.SemiBold else FontWeight.Normal,
                                )
                                Text(
                                    text = "${c.rsrp?.let { "%.0f".format(Locale.US, it) } ?: "-"} dBm",
                                    style = MaterialTheme.typography.labelMedium,
                                    fontFamily = FontFamily.Monospace,
                                    color = rsrpColor(c.rsrp),
                                )
                            }
                            val subParts = buildList {
                                c.arfcn?.let { add("CH $it") }
                                c.freqMhz?.let { add(String.format(Locale.US, "%.1f MHz", it)) }
                                c.sinr?.let { add(String.format(Locale.US, "SINR %.1f", it)) }
                                c.ri?.let { add("RI $it") }
                                c.dlModName?.let { add("DL $it${c.dlMcs?.let { m -> "($m)" }.orEmpty()}") }
                                c.cqi?.let { add("CQI $it") }
                                c.dlPrb?.let { add("PRB $it") }
                            }
                            if (subParts.isNotEmpty()) {
                                Text(
                                    text = subParts.joinToString(" · "),
                                    style = MaterialTheme.typography.labelSmall,
                                    fontFamily = FontFamily.Monospace,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                    }
                }
            }
        }

        // Rolling 60s Rank Index & Modulation Distribution
        if (state.rankDistribution.samples > 0 || state.dlModDistribution.samples > 0) {
            item {
                val rd = state.rankDistribution
                SectionCard(
                    title = "Rank Index & Modulation (60s)",
                    icon = Icons.Filled.GraphicEq,
                    trailing = {
                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                            ca.rfBand?.let { b -> StatusPill(b, MaterialTheme.colorScheme.primary) }
                            if (rd.avgRank != null) {
                                StatusPill("RI ${String.format(Locale.US, "%.2f", rd.avgRank)}", SignalGood)
                            }
                        }
                    },
                ) {
                    val rankColors = mapOf(
                        1 to SignalFair,
                        2 to AccentCyan,
                        3 to MaterialTheme.colorScheme.primary,
                        4 to SignalGood,
                    )
                    (1..4).forEach { r ->
                        val pct = rd.pctByRank[r] ?: 0.0
                        val col = rankColors[r] ?: MaterialTheme.colorScheme.primary
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                text = "R$r (${r}×${r})",
                                style = MaterialTheme.typography.labelSmall,
                                fontFamily = FontFamily.Monospace,
                                modifier = Modifier.width(64.dp),
                            )
                            LinearProgressIndicator(
                                progress = { (pct / 100.0).toFloat().coerceIn(0f, 1f) },
                                color = col,
                                modifier = Modifier
                                    .weight(1f)
                                    .height(8.dp)
                                    .clip(RoundedCornerShape(4.dp)),
                            )
                            Text(
                                text = String.format(Locale.US, "%.0f%%", pct),
                                style = MaterialTheme.typography.labelSmall,
                                fontFamily = FontFamily.Monospace,
                                textAlign = TextAlign.End,
                                modifier = Modifier.width(36.dp),
                            )
                        }
                    }
                    if (state.dlModDistribution.pctByName.isNotEmpty()) {
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text("DL:", style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.Bold)
                            state.dlModDistribution.pctByName.forEach { (name, pct) ->
                                StatusPill("$name ${pct.toInt()}%", MaterialTheme.colorScheme.primary)
                            }
                        }
                    }
                    if (state.ulModDistribution.pctByName.isNotEmpty()) {
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text("UL:", style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.Bold)
                            state.ulModDistribution.pctByName.forEach { (name, pct) ->
                                StatusPill("$name ${pct.toInt()}%", MaterialTheme.colorScheme.tertiary)
                            }
                        }
                    }
                }
            }
        }

        // Live Signal Trend
        item {
            SectionCard(
                title = "RF Signal Trend",
                icon = Icons.AutoMirrored.Filled.ShowChart,
                trailing = {
                    Text(
                        "RSRP / SINR",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                },
            ) {
                SignalSparkline(samples = state.signalHistory)
            }
        }

        // Throughput & WAN IP
        item {
            SectionCard(
                title = "WAN & Traffic",
                icon = Icons.Filled.Speed,
                trailing = {
                    if (t.wanIface.isNotEmpty()) {
                        StatusPill(t.wanIface, MaterialTheme.colorScheme.primary)
                    }
                },
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    MetricTile(
                        label = "Download",
                        value = String.format(Locale.US, "%.2f", t.system.dlMbps),
                        unit = "Mbps",
                        accent = SignalGood,
                        modifier = Modifier.weight(1f),
                    )
                    MetricTile(
                        label = "Upload",
                        value = String.format(Locale.US, "%.2f", t.system.ulMbps),
                        unit = "Mbps",
                        accent = MaterialTheme.colorScheme.primary,
                        modifier = Modifier.weight(1f),
                    )
                }
                Text(
                    text = "IPv4: ${t.ipv4.ifBlank { "-" }}",
                    style = MaterialTheme.typography.bodySmall,
                    fontFamily = FontFamily.Monospace,
                )
                if (t.ipv6.isNotBlank()) {
                    Text(
                        text = "IPv6: ${t.ipv6}",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }

        // System, Thermals & Fan
        item {
            SectionCard(
                title = "System & Thermals",
                icon = Icons.Filled.DeviceThermostat,
                trailing = {
                    val color = when (t.throttling.state) {
                        "throttling" -> SignalPoor
                        "warning" -> SignalFair
                        "normal" -> SignalGood
                        else -> MaterialTheme.colorScheme.outline
                    }
                    StatusPill(t.throttling.state.uppercase(), color)
                },
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    MetricTile(
                        label = "Peak Temp",
                        value = peakTemp?.let { String.format(Locale.US, "%.1f", it) } ?: "-",
                        unit = "°C",
                        accent = when {
                            peakTemp == null -> MaterialTheme.colorScheme.onSurface
                            peakTemp >= 85.0 -> SignalPoor
                            peakTemp >= 70.0 -> SignalFair
                            else -> SignalGood
                        },
                        modifier = Modifier.weight(1f),
                    )
                    MetricTile(
                        label = "Fan",
                        value = t.fanRpm?.toString() ?: t.fanGear?.let { "G$it" } ?: "-",
                        unit = if (t.fanRpm != null) "RPM" else "",
                        modifier = Modifier.weight(1f),
                    )
                    MetricTile(
                        label = "CPU / RAM",
                        value = "${t.system.cpuPct?.toInt() ?: "-"}%/${t.system.memPct?.toInt() ?: "-"}%",
                        modifier = Modifier.weight(1f),
                    )
                }
                if (t.ethPorts.isNotEmpty()) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        t.ethPorts.forEach { ep ->
                            StatusPill(
                                text = "${ep.name}: ${if (ep.linkUp) ep.speed ?: "UP" else "DOWN"}",
                                color = if (ep.linkUp) SignalGood else MaterialTheme.colorScheme.outline,
                            )
                        }
                    }
                }
            }
        }

        // Active & Neighbor Cells
        if (t.cells.isNotEmpty()) {
            item {
                SectionCard(
                    title = "Detected Cells (${t.cells.size})",
                    icon = Icons.Filled.NetworkCheck,
                ) {
                    t.cells.take(8).forEachIndexed { idx, cell ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Text(
                                        text = "${cell.band}  PCI ${cell.pci ?: "-"}",
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = if (cell.isServing) FontWeight.Bold else FontWeight.Normal,
                                        fontFamily = FontFamily.Monospace,
                                    )
                                    if (cell.isServing) {
                                        StatusPill("SERVING", MaterialTheme.colorScheme.primary)
                                    }
                                }
                                Text(
                                    text = "ARFCN ${cell.arfcn ?: "-"}  •  ${cell.ratName}",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            Column(horizontalAlignment = Alignment.End) {
                                Text(
                                    text = "${cell.rsrp?.let { "%.0f".format(Locale.US, it) } ?: "-"} dBm",
                                    fontFamily = FontFamily.Monospace,
                                    fontWeight = FontWeight.SemiBold,
                                    color = rsrpColor(cell.rsrp),
                                    style = MaterialTheme.typography.bodyMedium,
                                )
                                Text(
                                    text = "SINR ${cell.sinr?.let { "%.1f".format(Locale.US, it) } ?: "-"} dB",
                                    fontFamily = FontFamily.Monospace,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                    }
                }
            }
        }

        // Quick Shortcuts + Device Info
        item {
            SectionCard(title = "Quick Tools", icon = Icons.Filled.Info) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    AssistChip(
                        onClick = { onNavigate(Destination.SPEEDTEST) },
                        label = { Text("Speedtest") },
                        leadingIcon = { Icon(Icons.Filled.Speed, null) },
                    )
                    AssistChip(
                        onClick = { onNavigate(Destination.STARLINK) },
                        label = { Text("Starlink D2D") },
                        leadingIcon = { Icon(Icons.Filled.SatelliteAlt, null) },
                    )
                    AssistChip(
                        onClick = { onNavigate(Destination.ESIM) },
                        label = { Text("eSIM") },
                        leadingIcon = { Icon(Icons.Filled.SimCard, null) },
                    )
                    AssistChip(
                        onClick = { onNavigate(Destination.ANTENNA) },
                        label = { Text("Antenna & MIMO") },
                        leadingIcon = { Icon(Icons.Filled.SettingsInputAntenna, null) },
                    )
                    AssistChip(
                        onClick = { onNavigate(Destination.COMMS) },
                        label = { Text("SMS / USSD") },
                        leadingIcon = { Icon(Icons.Filled.Sms, null) },
                    )
                    AssistChip(
                        onClick = { onNavigate(Destination.HARDWARE) },
                        label = { Text("Fan & Diag") },
                        leadingIcon = { Icon(Icons.Filled.Memory, null) },
                    )
                }
                if (t.firmwareVersion.isNotBlank() || t.uptimeSec != null) {
                    val upStr = t.uptimeSec?.let { s -> "${s / 3600}h ${(s % 3600) / 60}m" } ?: "-"
                    Text(
                        text = "FW: ${t.firmwareVersion.ifBlank { "-" }}  •  Uptime: $upStr",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
    }
}
