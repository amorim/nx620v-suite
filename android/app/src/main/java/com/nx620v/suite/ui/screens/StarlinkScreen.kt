package com.nx620v.suite.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Bolt
import androidx.compose.material.icons.filled.CellTower
import androidx.compose.material.icons.filled.History
import androidx.compose.material.icons.filled.SatelliteAlt
import androidx.compose.material.icons.filled.Terminal
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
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
import com.nx620v.suite.ui.components.NxHelpLabel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.rsrpColor
import com.nx620v.suite.ui.theme.sinrColor
import java.text.SimpleDateFormat
import java.util.Date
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
    val timeFmt = remember { SimpleDateFormat("HH:mm:ss", Locale.getDefault()) }

    var earfcnText by remember(sl.earfcn) { mutableStateOf(sl.earfcn.toString()) }
    var plmnText by remember(sl.plmn) { mutableStateOf(sl.plmn) }
    var apnText by remember(sl.apn) { mutableStateOf(sl.apn) }
    var ipv4Only by remember(sl.ipv4Only) { mutableStateOf(sl.ipv4Only) }
    var fastPdn by remember(sl.fastPdn) { mutableStateOf(sl.fastPdn) }
    var pauseMobiledog by remember(sl.pauseMobiledog) { mutableStateOf(sl.pauseMobiledog) }
    var forcePlmn by remember(sl.forcePlmn) { mutableStateOf(sl.forcePlmn) }
    var keepalive by remember(sl.keepalive) { mutableStateOf(sl.keepalive) }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        item {
            val badgeText = when {
                sl.satelliteHasIp -> "SAT + IP"
                sl.satelliteDetected -> "SATÉLITE"
                sl.active -> "CAÇANDO LEO"
                else -> "INATIVO"
            }
            val badgeColor = when {
                sl.satelliteHasIp || sl.satelliteDetected -> SignalGood
                sl.active -> SignalFair
                else -> MaterialTheme.colorScheme.outline
            }
            SectionCard(
                title = "Starlink Direct-to-Cell (D2D)",
                icon = Icons.Filled.SatelliteAlt,
                helpTip = "Aplica perfil LTE / PLMN / APN otimizado para captura Starlink Direct-to-Cell (D2D).",
                trailing = { StatusPill(badgeText, badgeColor) },
            ) {
                Text(
                    text = sl.detail.ifBlank { "Isola LTE B7 / EARFCN 3425, desativa IMS, habilita roaming e otimiza Turbo Attach IPv4-only para passagens LEO." },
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
                    label = { Text("Initial Attach APN") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                StarlinkToggleRow(
                    title = "IA APN IPv4-only",
                    subtitle = "Grava IPv4 no LTE Attach antes do ciclo RF (sem aguardar IPv6 SLAAC)",
                    tip = "Força contexto PDP somente IPv4 na APN Starlink para acelerar o attach.",
                    checked = ipv4Only,
                    onCheckedChange = { ipv4Only = it },
                )
                StarlinkToggleRow(
                    title = "Fast PDN automático (ubus)",
                    subtitle = "Dispara ubus call modem_pdn start assim que registrar",
                    tip = "Dispara a ativação do PDN imediatamente após o attach na célula.",
                    checked = fastPdn,
                    onCheckedChange = { fastPdn = it },
                )
                StarlinkToggleRow(
                    title = "Pausar mobiledog",
                    subtitle = "Evita reboots do watchdog entre passagens de satélite",
                    tip = "Pausa o watchdog do firmware para evitar reset do modem durante a passagem do satélite.",
                    checked = pauseMobiledog,
                    onCheckedChange = { pauseMobiledog = it },
                )
                StarlinkToggleRow(
                    title = "Forçar PLMN manual (AT+COPS=1)",
                    subtitle = "Trava busca na operadora alvo em vez de seleção automática",
                    tip = "Seleciona explicitamente o PLMN configurado em vez de busca automática de rede.",
                    checked = forcePlmn,
                    onCheckedChange = { forcePlmn = it },
                )
                StarlinkToggleRow(
                    title = "Keepalive RRC",
                    subtitle = "Ping leve a cada 10s com IP ativo para manter RRC conectado",
                    tip = "Envia sondas leves periódicas para manter ativa a sessão de dados via satélite.",
                    checked = keepalive,
                    onCheckedChange = { keepalive = it },
                )
                val parsedEarfcn = earfcnText.toIntOrNull()
                val earfcnValid = parsedEarfcn != null && RfCalc.earfcnToInfo(parsedEarfcn) != null
                val plmnValid = Regex("""^\d{5,6}$""").matches(plmnText.trim())
                val apnValid = apnText.trim().isNotEmpty()
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = {
                            val e = parsedEarfcn ?: return@Button
                            vm.activateStarlink(e, plmnText, apnText, ipv4Only, fastPdn, pauseMobiledog, forcePlmn, keepalive)
                        },
                        enabled = !state.busy && earfcnValid && plmnValid && apnValid,
                    ) { Text(if (sl.active) "Reaplicar D2D" else "Ativar Caçador") }
                    OutlinedButton(
                        onClick = { vm.deactivateStarlink() },
                        enabled = !state.busy && sl.active,
                        colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                    ) { Text("Restaurar anterior") }
                    FilledTonalButton(
                        onClick = { vm.fastPdnStarlink() },
                        enabled = !state.busy,
                    ) {
                        Icon(Icons.Filled.Bolt, contentDescription = null)
                        Text(" Forçar PDN")
                    }
                }
            }
        }

        item {
            val liveEnb = sl.currentEnbId ?: t.starlinkEnbId ?: serving?.enbId?.toInt()
            SectionCard(
                title = "Sinal Ao Vivo",
                icon = Icons.Filled.CellTower,
                trailing = liveEnb?.let { enb -> { StatusPill("Satélite eNB $enb", SignalGood) } },
            ) {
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
                    MetricTile(
                        label = "Satélite eNB",
                        value = liveEnb?.toString() ?: "-",
                        modifier = Modifier.weight(1f),
                    )
                }
                Text(
                    text = "PLMN: ${serving?.plmn?.ifBlank { "-" } ?: "-"} · PCI: ${serving?.pci ?: "-"} · EARFCN: ${serving?.arfcn ?: "-"} · IPv4: ${t.ipv4.ifBlank { "-" }}",
                    style = MaterialTheme.typography.labelSmall,
                    fontFamily = FontFamily.Monospace,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }

        if (sl.actionsLog.isNotEmpty()) {
            item {
                SectionCard(title = "Log Turbo Attach", icon = Icons.Filled.Terminal) {
                    Surface(
                        color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.5f),
                        shape = MaterialTheme.shapes.medium,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(
                            text = sl.actionsLog.takeLast(15).joinToString("\n"),
                            style = MaterialTheme.typography.labelSmall,
                            fontFamily = FontFamily.Monospace,
                            modifier = Modifier.padding(12.dp),
                        )
                    }
                }
            }
        }

        if (sl.passes.isNotEmpty()) {
            item {
                SectionCard(title = "Passagens LEO (${sl.passes.size})", icon = Icons.Filled.History) {
                    sl.passes.take(10).forEachIndexed { idx, p ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                        val dur = p.endedAtMs?.let { "${((it - p.startedAtMs) / 1000L).coerceAtLeast(1L)}s" } ?: "Ativa"
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            val enbSummary = p.enbIds.ifEmpty { listOf("-") }.joinToString(",")
                            Text(
                                text = "#${p.id} · ${timeFmt.format(Date(p.startedAtMs))} ($dur) · Sat eNB: $enbSummary · PCIs: ${p.pcis.ifEmpty { listOf("-") }.joinToString(",")}",
                                style = MaterialTheme.typography.bodySmall,
                                fontFamily = FontFamily.Monospace,
                            )
                            Text(
                                text = "RSRP ${p.bestRsrp?.let { kotlin.math.round(it).toInt() } ?: "-"} dBm · SINR ${p.bestSinr?.let { String.format(Locale.US, "%.1f", it) } ?: "-"} dB · IP ${p.ipv4.ifBlank { "-" }}${p.attachMs?.let { " · Attach ${it}ms" } ?: ""}",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun StarlinkToggleRow(
    title: String,
    subtitle: String,
    tip: String = "",
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(modifier = Modifier.weight(1f)) {
            if (tip.isNotBlank()) {
                NxHelpLabel(text = title, tip = tip)
            } else {
                Text(title, style = MaterialTheme.typography.bodyMedium)
            }
            Text(subtitle, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Switch(checked = checked, onCheckedChange = onCheckedChange)
    }
}
