package com.nx620v.suite.ui.components

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.HelpOutline
import androidx.compose.material.icons.filled.MyLocation
import androidx.compose.material.icons.filled.Visibility
import androidx.compose.material.icons.filled.VisibilityOff
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.PlainTooltip
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TooltipBox
import androidx.compose.material3.TooltipDefaults
import androidx.compose.material3.rememberTooltipState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.text.TextStyle
import kotlinx.coroutines.launch
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.nx620v.suite.core.RouterConfig
import com.nx620v.suite.data.RfModRankSample
import com.nx620v.suite.data.SignalSample
import com.nx620v.suite.ui.theme.LocalNxSemanticColors
import java.util.Locale

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun NxTooltip(
    tip: String,
    modifier: Modifier = Modifier,
    content: @Composable () -> Unit,
) {
    if (tip.isBlank()) {
        content()
        return
    }
    val tooltipState = rememberTooltipState()
    TooltipBox(
        positionProvider = TooltipDefaults.rememberPlainTooltipPositionProvider(),
        tooltip = {
            PlainTooltip {
                Text(text = tip, style = MaterialTheme.typography.bodySmall)
            }
        },
        state = tooltipState,
        modifier = modifier,
    ) {
        content()
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun NxHelpIcon(
    tip: String,
    modifier: Modifier = Modifier,
) {
    if (tip.isBlank()) return
    val tooltipState = rememberTooltipState(isPersistent = true)
    val scope = rememberCoroutineScope()
    TooltipBox(
        positionProvider = TooltipDefaults.rememberPlainTooltipPositionProvider(),
        tooltip = {
            PlainTooltip {
                Text(text = tip, style = MaterialTheme.typography.bodySmall)
            }
        },
        state = tooltipState,
        modifier = modifier,
    ) {
        IconButton(
            onClick = { scope.launch { tooltipState.show() } },
            modifier = Modifier.size(26.dp),
        ) {
            Icon(
                imageVector = Icons.AutoMirrored.Filled.HelpOutline,
                contentDescription = tip,
                tint = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.72f),
                modifier = Modifier.size(16.dp),
            )
        }
    }
}

@Composable
fun NxHelpLabel(
    text: String,
    tip: String,
    modifier: Modifier = Modifier,
    style: TextStyle = MaterialTheme.typography.bodyMedium,
    fontWeight: FontWeight? = null,
) {
    NxTooltip(tip = tip, modifier = modifier) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            Text(
                text = text,
                style = style,
                fontWeight = fontWeight,
                modifier = Modifier.weight(1f, fill = false),
            )
            NxHelpIcon(tip = tip)
        }
    }
}

@Composable
fun SectionCard(
    title: String,
    icon: ImageVector,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    helpTip: String? = null,
    trailing: (@Composable () -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    Surface(
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(16.dp),
        color = MaterialTheme.colorScheme.surfaceContainerLow,
        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
    ) {
        Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Row(
                    modifier = Modifier.weight(1f),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Icon(
                        imageVector = icon,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.primary,
                        modifier = Modifier.size(19.dp),
                    )
                    Spacer(Modifier.width(8.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Text(
                                text = title,
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            if (!helpTip.isNullOrBlank()) {
                                NxHelpIcon(tip = helpTip)
                            }
                        }
                        if (!subtitle.isNullOrBlank()) {
                            Text(
                                text = subtitle,
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
                if (trailing != null) trailing()
            }
            content()
        }
    }
}

@Composable
fun MetricTile(
    label: String,
    value: String,
    modifier: Modifier = Modifier,
    accent: Color = MaterialTheme.colorScheme.onSurface,
    unit: String = "",
    subtitle: String? = null,
) {
    Surface(
        modifier = modifier,
        shape = RoundedCornerShape(12.dp),
        color = MaterialTheme.colorScheme.surfaceContainer,
    ) {
        Column(modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp)) {
            Text(
                text = label,
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Spacer(Modifier.height(2.dp))
            Row(verticalAlignment = Alignment.Bottom) {
                Text(
                    text = value,
                    style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.Bold,
                    fontFamily = FontFamily.Monospace,
                    color = accent,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (unit.isNotEmpty()) {
                    Spacer(Modifier.width(3.dp))
                    Text(
                        text = unit,
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                    )
                }
            }
            if (!subtitle.isNullOrBlank()) {
                Spacer(Modifier.height(2.dp))
                Text(
                    text = subtitle,
                    style = MaterialTheme.typography.labelSmall,
                    fontFamily = FontFamily.Monospace,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
fun StatusPill(
    text: String,
    color: Color,
    modifier: Modifier = Modifier,
) {
    Surface(
        modifier = modifier,
        shape = RoundedCornerShape(8.dp),
        color = color.copy(alpha = 0.16f),
    ) {
        Text(
            text = text,
            color = color,
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
        )
    }
}

@Composable
fun MiniSparkline(
    values: List<Double?>,
    color: Color,
    min: Double,
    max: Double,
    modifier: Modifier = Modifier,
) {
    Canvas(
        modifier = modifier
            .fillMaxWidth()
            .height(28.dp),
    ) {
        if (values.size < 2) return@Canvas
        val w = size.width
        val h = size.height
        val stepX = w / (values.size - 1).coerceAtLeast(1)
        val span = (max - min).coerceAtLeast(1.0)
        val path = Path()
        var started = false
        values.forEachIndexed { idx, v ->
            if (v != null) {
                val x = idx * stepX
                val norm = ((v - min) / span).coerceIn(0.0, 1.0)
                val y = (h - 2f - norm * (h - 4f)).toFloat()
                if (!started) {
                    path.moveTo(x, y)
                    started = true
                } else {
                    path.lineTo(x, y)
                }
            } else {
                started = false
            }
        }
        if (!path.isEmpty) {
            drawPath(
                path,
                color = color,
                style = Stroke(width = 3.5f, cap = StrokeCap.Round, join = StrokeJoin.Round),
            )
        }
    }
}

@Composable
fun TrafficPulseBars(
    mbpsValues: List<Double>,
    modifier: Modifier = Modifier,
) {
    val barColor = MaterialTheme.colorScheme.primary
    val emptyColor = MaterialTheme.colorScheme.surfaceContainerHighest
    val padded = List((24 - mbpsValues.size).coerceAtLeast(0)) { 0.0 } + mbpsValues.takeLast(24)
    val peak = (padded.maxOrNull() ?: 1.0).coerceAtLeast(1.0)
    Row(
        modifier = modifier
            .fillMaxWidth()
            .height(34.dp),
        horizontalArrangement = Arrangement.spacedBy(2.dp),
        verticalAlignment = Alignment.Bottom,
    ) {
        padded.forEach { v ->
            val frac = (v / peak).toFloat().coerceIn(0.10f, 1.0f)
            Box(
                modifier = Modifier
                    .weight(1f)
                    .height((34f * frac).dp)
                    .clip(RoundedCornerShape(2.dp))
                    .background(if (v > 0.0) barColor.copy(alpha = 0.78f) else emptyColor.copy(alpha = 0.45f)),
            )
        }
    }
}

@Composable
fun SignalSparkline(
    samples: List<SignalSample>,
    mode: String = "rf",
    modifier: Modifier = Modifier,
) {
    val sem = LocalNxSemanticColors.current
    val primaryCol = MaterialTheme.colorScheme.primary
    val tertiaryCol = MaterialTheme.colorScheme.tertiary
    val gridColor = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.45f)

    if (samples.size < 2) {
        Box(
            modifier = modifier
                .fillMaxWidth()
                .height(140.dp)
                .background(MaterialTheme.colorScheme.surfaceContainer, RoundedCornerShape(12.dp)),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                "Coletando histórico de telemetria...",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        return
    }

    val series: List<Triple<String, List<Double?>, Triple<Double, Double, Color>>> = if (mode == "temp") {
        listOf(
            Triple("SoC", samples.map { it.socTemp }, Triple(35.0, 95.0, sem.warning)),
            Triple("PA 5G", samples.map { it.pa5Temp }, Triple(35.0, 95.0, tertiaryCol)),
            Triple("PA 4G", samples.map { it.pa4Temp }, Triple(35.0, 95.0, sem.info)),
            Triple("Wi-Fi 5G", samples.map { it.wifi5Temp }, Triple(35.0, 95.0, primaryCol)),
        )
    } else {
        listOf(
            Triple("RSRP (dBm)", samples.map { it.rsrp }, Triple(-130.0, -60.0, primaryCol)),
            Triple("SINR (dB)", samples.map { it.sinr }, Triple(-10.0, 35.0, sem.success)),
        )
    }

    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            series.forEach { (label, vals, meta) ->
                val latest = vals.lastOrNull { it != null }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Box(
                        modifier = Modifier
                            .size(8.dp)
                            .clip(RoundedCornerShape(4.dp))
                            .background(meta.third),
                    )
                    Text(
                        text = if (latest != null) {
                            "$label ${String.format(Locale.US, "%.0f", latest)}"
                        } else label,
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
        Canvas(
            modifier = Modifier
                .fillMaxWidth()
                .height(132.dp)
                .background(MaterialTheme.colorScheme.surfaceContainer, RoundedCornerShape(12.dp))
                .padding(10.dp),
        ) {
            val w = size.width
            val h = size.height
            val stepX = w / (samples.size - 1).coerceAtLeast(1)

            for (frac in listOf(0.25f, 0.5f, 0.75f)) {
                drawLine(gridColor, Offset(0f, h * frac), Offset(w, h * frac), strokeWidth = 1f)
            }

            series.forEach { (_, values, meta) ->
                val (minVal, maxVal, color) = meta
                val path = Path()
                var started = false
                val span = (maxVal - minVal).coerceAtLeast(1.0)
                values.forEachIndexed { idx, v ->
                    if (v != null) {
                        val x = idx * stepX
                        val norm = ((v - minVal) / span).coerceIn(0.0, 1.0)
                        val y = (h - norm * h).toFloat()
                        if (!started) {
                            path.moveTo(x, y)
                            started = true
                        } else {
                            path.lineTo(x, y)
                        }
                    } else {
                        started = false
                    }
                }
                if (!path.isEmpty) {
                    drawPath(
                        path,
                        color = color,
                        style = Stroke(width = 4f, cap = StrokeCap.Round, join = StrokeJoin.Round),
                    )
                }
            }
        }
    }
}

@Composable
fun ModulationRankTimelineChart(
    samples: List<RfModRankSample>,
    modifier: Modifier = Modifier,
) {
    val sem = LocalNxSemanticColors.current
    val dlColor = MaterialTheme.colorScheme.primary
    val ulColor = MaterialTheme.colorScheme.tertiary
    val riColor = sem.success
    val gridColor = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.45f)

    if (samples.size < 2) return

    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
            listOf("DL Mod" to dlColor, "UL Mod" to ulColor, "Rank (RI)" to riColor).forEach { (lbl, col) ->
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Box(modifier = Modifier.size(8.dp).clip(RoundedCornerShape(4.dp)).background(col))
                    Text(lbl, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
        Canvas(
            modifier = Modifier
                .fillMaxWidth()
                .height(92.dp)
                .background(MaterialTheme.colorScheme.surfaceContainer, RoundedCornerShape(12.dp))
                .padding(8.dp),
        ) {
            val w = size.width
            val h = size.height
            val stepX = w / (samples.size - 1).coerceAtLeast(1)
            for (frac in listOf(0.25f, 0.5f, 0.75f)) {
                drawLine(gridColor, Offset(0f, h * frac), Offset(w, h * frac), strokeWidth = 1f)
            }

            fun drawStep(values: List<Double?>, minV: Double, maxV: Double, color: Color) {
                val path = Path()
                var started = false
                val span = (maxV - minV).coerceAtLeast(1.0)
                values.forEachIndexed { idx, v ->
                    if (v != null) {
                        val x = idx * stepX
                        val norm = ((v - minV) / span).coerceIn(0.0, 1.0)
                        val y = (h - norm * h).toFloat()
                        if (!started) {
                            path.moveTo(x, y)
                            started = true
                        } else {
                            path.lineTo(x, y)
                        }
                    } else {
                        started = false
                    }
                }
                if (!path.isEmpty) {
                    drawPath(path, color = color, style = Stroke(width = 3.5f, cap = StrokeCap.Round))
                }
            }

            drawStep(samples.map { it.dlMod?.toDouble() }, 0.0, 5.0, dlColor)
            drawStep(samples.map { it.ulMod?.toDouble() }, 0.0, 5.0, ulColor)
            drawStep(samples.map { it.ri?.toDouble() }, 1.0, 4.0, riColor)
        }
    }
}

@Composable
fun DangerConfirmDialog(
    title: String,
    message: String,
    confirmLabel: String = "Confirmar",
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = { Text(message) },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("Cancelar") }
        },
        confirmButton = {
            Button(
                onClick = onConfirm,
                colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
            ) {
                Text(confirmLabel)
            }
        },
    )
}

@Composable
fun RouterSettingsDialog(
    initial: RouterConfig,
    detectedGateway: String?,
    tlsFingerprint: String = initial.pinnedCertSha256,
    onDismiss: () -> Unit,
    onSave: (RouterConfig) -> Unit,
    onWakeViaLan: (() -> Unit)? = null,
    onImportNxAcs: (() -> Unit)? = null,
    onResetCertPin: (() -> Unit)? = null,
) {
    var host by remember(initial) { mutableStateOf(initial.host) }
    var routerPort by remember(initial) { mutableStateOf(initial.routerPort.toString()) }
    var uiPin by remember(initial) { mutableStateOf(initial.uiPin) }
    var useHttps by remember(initial) { mutableStateOf(initial.useHttps) }
    var port by remember(initial) { mutableStateOf(initial.sshPort.toString()) }
    var user by remember(initial) { mutableStateOf(initial.username) }
    var pass by remember(initial) { mutableStateOf(initial.password) }
    var poll by remember(initial) { mutableStateOf(initial.pollIntervalSec.toString()) }
    var showPass by remember { mutableStateOf(false) }
    var showPin by remember { mutableStateOf(false) }

    fun currentConfig(): RouterConfig = initial.copy(
        host = host.trim().ifEmpty { detectedGateway ?: "192.168.1.1" },
        routerPort = routerPort.toIntOrNull()?.coerceIn(1, 65535) ?: 8620,
        uiPin = uiPin.trim(),
        useHttps = useHttps,
        useEmbeddedDaemon = true,
        sshPort = port.toIntOrNull()?.coerceIn(1, 65535) ?: 22,
        username = user.trim().ifEmpty { "admin" },
        password = pass,
        pollIntervalSec = poll.toIntOrNull()?.coerceIn(2, 30) ?: 4,
    )

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Conexão do Roteador") },
        text = {
            Column(
                modifier = Modifier.verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                OutlinedTextField(
                    value = host,
                    onValueChange = { host = it },
                    label = { Text("IP / Host do Roteador") },
                    singleLine = true,
                    trailingIcon = if (!detectedGateway.isNullOrBlank()) {
                        {
                            IconButton(onClick = { host = detectedGateway }) {
                                Icon(Icons.Filled.MyLocation, contentDescription = "Usar gateway ($detectedGateway)")
                            }
                        }
                    } else null,
                    supportingText = if (!detectedGateway.isNullOrBlank() && host != detectedGateway) {
                        { Text("Gateway detectado: $detectedGateway") }
                    } else null,
                    modifier = Modifier.fillMaxWidth(),
                )

                Row(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedTextField(
                        value = routerPort,
                        onValueChange = { routerPort = it.filter(Char::isDigit) },
                        label = { Text("Porta") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.width(104.dp),
                    )
                    Row(
                        modifier = Modifier.weight(1f),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text("HTTPS + Pinning", style = MaterialTheme.typography.bodySmall)
                        Switch(checked = useHttps, onCheckedChange = { useHttps = it })
                    }
                }

                OutlinedTextField(
                    value = uiPin,
                    onValueChange = { uiPin = it },
                    label = { Text("PIN do Painel (opcional)") },
                    singleLine = true,
                    visualTransformation = if (showPin) VisualTransformation.None else PasswordVisualTransformation(),
                    trailingIcon = {
                        IconButton(onClick = { showPin = !showPin }) {
                            Icon(
                                if (showPin) Icons.Filled.VisibilityOff else Icons.Filled.Visibility,
                                contentDescription = "Mostrar PIN",
                            )
                        }
                    },
                    modifier = Modifier.fillMaxWidth(),
                )

                if (tlsFingerprint.isNotBlank()) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("Certificado TLS fixado (SHA-256)", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            Text(
                                tlsFingerprint.take(29) + "…",
                                style = MaterialTheme.typography.bodySmall,
                                fontFamily = FontFamily.Monospace,
                            )
                        }
                        if (onResetCertPin != null) {
                            TextButton(onClick = onResetCertPin) { Text("Limpar") }
                        }
                    }
                }

                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f))
                Text(
                    "Bootstrap Offline (LAN) & Perfil ACS",
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = MaterialTheme.colorScheme.primary,
                )

                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = user,
                        onValueChange = { user = it },
                        label = { Text("Usuário") },
                        singleLine = true,
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = port,
                        onValueChange = { port = it.filter(Char::isDigit) },
                        label = { Text("SSH") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.width(88.dp),
                    )
                }
                OutlinedTextField(
                    value = pass,
                    onValueChange = { pass = it },
                    label = { Text("Senha Superadmin (p/ LAN offline/ACS)") },
                    singleLine = true,
                    visualTransformation = if (showPass) VisualTransformation.None else PasswordVisualTransformation(),
                    trailingIcon = {
                        IconButton(onClick = { showPass = !showPass }) {
                            Icon(
                                if (showPass) Icons.Filled.VisibilityOff else Icons.Filled.Visibility,
                                contentDescription = "Mostrar senha",
                            )
                        }
                    },
                    modifier = Modifier.fillMaxWidth(),
                )

                if (onWakeViaLan != null || onImportNxAcs != null) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        if (onWakeViaLan != null) {
                            OutlinedButton(
                                onClick = {
                                    onSave(currentConfig())
                                    onWakeViaLan()
                                },
                                modifier = Modifier.weight(1f),
                            ) {
                                Text("Iniciar via LAN", maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        if (onImportNxAcs != null) {
                            OutlinedButton(
                                onClick = {
                                    onSave(currentConfig())
                                    onImportNxAcs()
                                },
                                modifier = Modifier.weight(1f),
                            ) {
                                Text("Importar ACS", maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                }

                OutlinedTextField(
                    value = poll,
                    onValueChange = { poll = it.filter(Char::isDigit) },
                    label = { Text("Intervalo de atualização (s)") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("Cancelar") }
        },
        confirmButton = {
            Button(
                onClick = { onSave(currentConfig()) },
            ) {
                Text("Conectar")
            }
        },
    )
}
