package com.nx620v.suite.ui.components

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
import androidx.compose.material.icons.filled.MyLocation
import androidx.compose.material.icons.filled.Visibility
import androidx.compose.material.icons.filled.VisibilityOff
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ElevatedCard
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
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
import com.nx620v.suite.data.SignalSample

@Composable
fun SectionCard(
    title: String,
    icon: ImageVector,
    modifier: Modifier = Modifier,
    trailing: (@Composable () -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    ElevatedCard(
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(16.dp),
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
                        modifier = Modifier.size(20.dp),
                    )
                    Spacer(Modifier.width(8.dp))
                    Text(
                        text = title,
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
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
) {
    Surface(
        modifier = modifier,
        shape = RoundedCornerShape(12.dp),
        color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.45f),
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
        shape = RoundedCornerShape(999.dp),
        color = color.copy(alpha = 0.16f),
    ) {
        Text(
            text = text,
            color = color,
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
        )
    }
}

@Composable
fun SignalSparkline(
    samples: List<SignalSample>,
    modifier: Modifier = Modifier,
) {
    val rsrpLineColor = MaterialTheme.colorScheme.primary
    val sinrLineColor = MaterialTheme.colorScheme.tertiary
    val gridColor = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f)

    if (samples.size < 2) {
        Box(
            modifier = modifier
                .fillMaxWidth()
                .height(96.dp)
                .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.25f), RoundedCornerShape(12.dp)),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                "Collecting signal history...",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        return
    }

    Canvas(
        modifier = modifier
            .fillMaxWidth()
            .height(96.dp)
            .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.25f), RoundedCornerShape(12.dp))
            .padding(8.dp),
    ) {
        val w = size.width
        val h = size.height
        val stepX = w / (samples.size - 1).coerceAtLeast(1)

        // Horizontal guide lines
        for (frac in listOf(0.25f, 0.5f, 0.75f)) {
            drawLine(gridColor, Offset(0f, h * frac), Offset(w, h * frac), strokeWidth = 1f)
        }

        fun drawSeries(values: List<Double?>, minVal: Double, maxVal: Double, color: Color) {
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
                drawPath(path, color = color, style = Stroke(width = 4f, cap = StrokeCap.Round))
            }
        }

        drawSeries(samples.map { it.rsrp }, -130.0, -60.0, rsrpLineColor)
        drawSeries(samples.map { it.sinr }, -10.0, 35.0, sinrLineColor)
    }
}

@Composable
fun DangerConfirmDialog(
    title: String,
    message: String,
    confirmLabel: String = "Confirm",
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = { Text(message) },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("Cancel") }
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
