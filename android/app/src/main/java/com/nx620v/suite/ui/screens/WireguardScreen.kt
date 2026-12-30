package com.nx620v.suite.ui.screens

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Color as AndroidColor
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.OpenInNew
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.DeleteForever
import androidx.compose.material.icons.filled.PowerSettingsNew
import androidx.compose.material.icons.filled.Public
import androidx.compose.material.icons.filled.QrCode2
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Share
import androidx.compose.material.icons.filled.Speed
import androidx.compose.material.icons.filled.UploadFile
import androidx.compose.material.icons.filled.VpnKey
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.PrimaryTabRow
import androidx.compose.material3.Switch
import androidx.compose.material3.Tab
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.Destination
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.SignalPoor
import java.util.Locale

private fun formatWgBytes(bytes: Long): String {
    if (bytes <= 0L) return "0 B"
    val units = arrayOf("B", "KiB", "MiB", "GiB", "TiB")
    var v = bytes.toDouble()
    var i = 0
    while (v >= 1024.0 && i < units.lastIndex) {
        v /= 1024.0
        i++
    }
    return if (v >= 100.0 || i == 0) String.format(Locale.US, "%.0f %s", v, units[i])
    else String.format(Locale.US, "%.1f %s", v, units[i])
}

private fun formatWgHandshake(sec: Long): String {
    if (sec <= 0L) return "--"
    val diff = ((System.currentTimeMillis() / 1000L) - sec).coerceAtLeast(0L)
    return when {
        diff < 60L -> "${diff}s"
        diff < 3600L -> "${diff / 60}m ${diff % 60}s"
        else -> "${diff / 3600}h ${(diff % 3600) / 60}m"
    }
}

private fun generateLocalQrBitmap(text: String, sizePx: Int = 512): Bitmap? = runCatching {
    val hints = mapOf(EncodeHintType.MARGIN to 2)
    val matrix = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, sizePx, sizePx, hints)
    val pixels = IntArray(sizePx * sizePx)
    for (y in 0 until sizePx) {
        val offset = y * sizePx
        for (x in 0 until sizePx) {
            pixels[offset + x] = if (matrix[x, y]) AndroidColor.BLACK else AndroidColor.WHITE
        }
    }
    Bitmap.createBitmap(sizePx, sizePx, Bitmap.Config.ARGB_8888).apply {
        setPixels(pixels, 0, sizePx, 0, 0, sizePx, sizePx)
    }
}.getOrNull()

private fun copyToClipboard(ctx: Context, label: String, text: String) {
    val cm = ctx.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
    cm.setPrimaryClip(ClipData.newPlainText(label, text))
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun WireguardScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val ctx = LocalContext.current
    val wg = state.wireguard
    val srv = wg.server
    val cli = wg.client
    val wan = wg.wan

    var subTab by remember { mutableIntStateOf(0) }

    // Server form
    var portText by remember(srv.listenPort) { mutableStateOf(srv.listenPort.toString()) }
    var addr4Text by remember(srv.addressV4) { mutableStateOf(srv.addressV4.ifBlank { "10.66.66.1/24" }) }
    var addr6Text by remember(srv.addressV6) { mutableStateOf(srv.addressV6) }
    var dnsText by remember(srv.dns) { mutableStateOf(srv.dns.ifBlank { "1.1.1.1, 8.8.8.8" }) }
    var mtuText by remember(srv.mtu) { mutableStateOf(srv.mtu.toString()) }
    var endpointText by remember(srv.endpoint) { mutableStateOf(srv.endpoint) }
    var allowPanel by remember(srv.allowPanelAccess) { mutableStateOf(srv.allowPanelAccess) }

    // New peer dialog
    var showAddPeer by remember { mutableStateOf(false) }
    var newPeerName by remember { mutableStateOf("") }
    var newPeerMode by remember { mutableStateOf("split") }
    var newPeerPsk by remember { mutableStateOf(true) }
    var newPeerAllowPanel by remember(srv.allowPanelAccess) { mutableStateOf(srv.allowPanelAccess) }

    // Client form
    var cliNameText by remember(cli.name) { mutableStateOf(cli.name) }
    var cliConfText by remember { mutableStateOf("") }
    var cliMtuText by remember(cli.mtu) { mutableStateOf(cli.mtu.toString()) }
    var cliKeepaliveText by remember(cli.persistentKeepalive) { mutableStateOf(cli.persistentKeepalive.toString()) }

    val openConfLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        runCatching {
            ctx.contentResolver.openInputStream(uri)?.bufferedReader()?.use { it.readText() }
        }.getOrNull()?.let { content ->
            cliConfText = content
        }
    }

    // Add Peer Dialog
    if (showAddPeer) {
        AlertDialog(
            onDismissRequest = { showAddPeer = false },
            title = { Text("Novo Peer WireGuard") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    OutlinedTextField(
                        value = newPeerName,
                        onValueChange = { newPeerName = it },
                        label = { Text("Nome do Peer") },
                        placeholder = { Text("Celular / Notebook") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Text("Modo de roteamento", style = MaterialTheme.typography.labelMedium)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        FilterChip(
                            selected = newPeerMode == "split",
                            onClick = { newPeerMode = "split" },
                            label = { Text("Split (LAN)") },
                        )
                        FilterChip(
                            selected = newPeerMode == "full",
                            onClick = { newPeerMode = "full" },
                            label = { Text("Full Tunnel") },
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text("Usar PresharedKey (PSK)", style = MaterialTheme.typography.bodyMedium)
                        Switch(checked = newPeerPsk, onCheckedChange = { newPeerPsk = it })
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text("Permitir acesso ao painel (:8620)", style = MaterialTheme.typography.bodyMedium)
                        Switch(
                            checked = newPeerAllowPanel,
                            enabled = srv.allowPanelAccess,
                            onCheckedChange = { newPeerAllowPanel = it },
                        )
                    }
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        val name = newPeerName.trim().ifBlank { "Peer ${srv.peers.size + 1}" }
                        showAddPeer = false
                        newPeerName = ""
                        vm.addWireguardPeer(name, newPeerMode, newPeerPsk, newPeerAllowPanel)
                    },
                    enabled = !state.busy,
                ) { Text("Gerar Peer") }
            },
            dismissButton = {
                TextButton(onClick = { showAddPeer = false }) { Text("Cancelar") }
            },
        )
    }

    // Pairing / Export Modal (Local ZXing QR + .conf + Wipe Key)
    state.wgExportModal?.let { exp ->
        val qrBmp = remember(exp.conf) { generateLocalQrBitmap(exp.conf) }
        AlertDialog(
            onDismissRequest = { vm.dismissWireguardExport() },
            title = { Text("${exp.name} · WireGuard") },
            text = {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState()),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    if (qrBmp != null) {
                        Box(
                            modifier = Modifier
                                .size(220.dp)
                                .clip(RoundedCornerShape(12.dp))
                                .background(Color.White)
                                .padding(8.dp),
                        ) {
                            Image(
                                bitmap = qrBmp.asImageBitmap(),
                                contentDescription = "QR Code WireGuard",
                                modifier = Modifier.fillMaxSize(),
                            )
                        }
                    }
                    OutlinedTextField(
                        value = exp.conf,
                        onValueChange = {},
                        readOnly = true,
                        textStyle = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                        modifier = Modifier.fillMaxWidth(),
                        minLines = 6,
                        maxLines = 12,
                    )
                    Button(
                        onClick = { vm.exportWireguardToApp(ctx, exp.filename, exp.conf) },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Icon(Icons.AutoMirrored.Filled.OpenInNew, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(Modifier.size(8.dp))
                        Text("Abrir no WireGuard")
                    }
                    Text(
                        "Salva ${exp.filename} em Downloads e abre o WireGuard para importar em + → Importar de arquivo.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        FilledTonalButton(
                            onClick = {
                                copyToClipboard(ctx, exp.filename, exp.conf)
                                vm.notifyMessage("Configuração .conf copiada.")
                            },
                        ) {
                            Icon(Icons.Filled.ContentCopy, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(Modifier.size(6.dp))
                            Text("Copiar")
                        }
                        OutlinedButton(
                            onClick = { vm.shareWireguardConf(ctx, exp.filename, exp.conf) },
                        ) {
                            Icon(Icons.Filled.Share, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(Modifier.size(6.dp))
                            Text("Compartilhar .conf")
                        }
                        OutlinedButton(
                            onClick = { vm.wipeWireguardPeerKey(exp.peerId) },
                            enabled = !state.busy,
                            colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                        ) {
                            Icon(Icons.Filled.DeleteForever, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(Modifier.size(6.dp))
                            Text("Apagar chave do NX")
                        }
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = { vm.dismissWireguardExport() }) { Text("Fechar") }
            },
        )
    }

    val wanLabel = when (wan.type) {
        "public_ipv4" -> "IPv4 Público"
        "cgnat" -> "CGNAT"
        else -> "WAN Offline"
    }
    val wanColor = when (wan.type) {
        "public_ipv4" -> SignalGood
        "cgnat" -> SignalFair
        else -> MaterialTheme.colorScheme.outline
    }

    Column(modifier = Modifier.fillMaxSize()) {
        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // Header Card
            item {
                SectionCard(
                    title = "WireGuard VPN",
                    icon = Icons.Filled.VpnKey,
                    trailing = {
                        IconButton(onClick = { vm.refreshWireguard() }, enabled = !state.busy) {
                            Icon(Icons.Filled.Refresh, contentDescription = "Atualizar WireGuard")
                        }
                    },
                ) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        StatusPill(
                            text = if (wg.active) "ATIVO · ${wg.activeMode.uppercase(Locale.US)}" else "PARADO",
                            color = if (wg.active) SignalGood else MaterialTheme.colorScheme.outline,
                        )
                        StatusPill(wanLabel, wanColor)
                        if (wan.ipv6Direct) StatusPill("IPv6 Direto", MaterialTheme.colorScheme.tertiary)
                        if (wg.active && wg.mtu > 0) StatusPill("MTU ${wg.mtu}", MaterialTheme.colorScheme.primary)
                    }
                    Text(
                        text = buildString {
                            append("${wg.engine.ifBlank { "wireguard-go" }} · ${wg.iface}")
                            if (wan.iface.isNotBlank()) append(" · WAN ${wan.iface}")
                            if (wg.active) append(" · RX ${formatWgBytes(wg.totalRxBytes)} / TX ${formatWgBytes(wg.totalTxBytes)}")
                        },
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    if (wg.error.isNotBlank()) {
                        Text(
                            text = wg.error,
                            style = MaterialTheme.typography.bodySmall,
                            color = SignalPoor,
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text("Subir no boot", style = MaterialTheme.typography.bodyMedium)
                            Switch(
                                checked = wg.bootReapply,
                                onCheckedChange = { vm.setWireguardBootReapply(it) },
                                enabled = !state.busy,
                            )
                        }
                        OutlinedButton(onClick = { vm.selectDestination(Destination.SPEEDTEST) }) {
                            Icon(Icons.Filled.Speed, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(Modifier.size(6.dp))
                            Text("Speedtest")
                        }
                    }
                }
            }

            // Sub-tab selector: Servidor | Cliente
            item {
                PrimaryTabRow(selectedTabIndex = subTab) {
                    Tab(selected = subTab == 0, onClick = { subTab = 0 }, text = { Text("Servidor") })
                    Tab(selected = subTab == 1, onClick = { subTab = 1 }, text = { Text("Cliente") })
                }
            }

            if (subTab == 0) {
                if (wan.type == "cgnat") {
                    item {
                        SectionCard(title = "Aviso de WAN (CGNAT)", icon = Icons.Filled.VpnKey) {
                            Text(
                                text = if (wan.ipv6Direct) {
                                    "O IPv4 da WAN está em CGNAT. Para conexões externas diretas no modo Servidor, use o IPv6 global (ou DDNS apontando para ele) — ou utilize o modo Cliente."
                                } else {
                                    "O IPv4 da WAN está em CGNAT sem IPv6 global detectado. Conexões externas ao Servidor não alcançarão o roteador; use o modo Cliente para sair para um servidor WireGuard externo."
                                },
                                style = MaterialTheme.typography.bodySmall,
                                color = SignalFair,
                            )
                        }
                    }
                }

                // Compact DDNS status link (no duplicated DDNS controls)
                item {
                    SectionCard(
                        title = "DDNS Dinâmico",
                        icon = Icons.Filled.Public,
                        trailing = {
                            OutlinedButton(onClick = { vm.selectDestination(Destination.DDNS) }) {
                                Text(if (wg.ddns.domain.isNotBlank()) "Gerenciar" else "Configurar")
                            }
                        },
                    ) {
                        Text(
                            text = if (wg.ddns.domain.isNotBlank()) {
                                "Ativo: ${wg.ddns.domain} — peers exportados usam ${wg.effectiveEndpoint.ifBlank { wg.ddns.domain }} automaticamente."
                            } else {
                                "Sem DDNS ativo. Configure um domínio dinâmico para que os peers continuem funcionando ao trocar de chip ou IP."
                            },
                            style = MaterialTheme.typography.bodySmall,
                            color = if (wg.ddns.domain.isNotBlank()) SignalGood else MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        if (wg.peersOutdatedEndpoint > 0) {
                            Text(
                                text = "${wg.peersOutdatedEndpoint} peer(s) foram exportados com um endpoint anterior. Re-exporte o .conf ou QR Code.",
                                style = MaterialTheme.typography.labelSmall,
                                color = SignalFair,
                            )
                        }
                    }
                }

                // Server Configuration Card
                item {
                    val srvRunning = wg.active && wg.activeMode == "server"
                    SectionCard(
                        title = "Configuração do Servidor",
                        icon = Icons.Filled.VpnKey,
                        trailing = {
                            if (srvRunning) {
                                OutlinedButton(
                                    onClick = {
                                        vm.saveWireguardServer(
                                            enabled = false,
                                            listenPort = portText.toIntOrNull() ?: 51820,
                                            addressV4 = addr4Text,
                                            addressV6 = addr6Text,
                                            dns = dnsText,
                                            mtu = mtuText.toIntOrNull() ?: 0,
                                            endpoint = endpointText,
                                            allowPanelAccess = allowPanel,
                                        )
                                    },
                                    enabled = !state.busy,
                                    colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                                ) {
                                    Icon(Icons.Filled.PowerSettingsNew, contentDescription = null, modifier = Modifier.size(16.dp))
                                    Spacer(Modifier.size(4.dp))
                                    Text("Parar")
                                }
                            } else {
                                Button(
                                    onClick = {
                                        vm.saveWireguardServer(
                                            enabled = true,
                                            listenPort = portText.toIntOrNull() ?: 51820,
                                            addressV4 = addr4Text,
                                            addressV6 = addr6Text,
                                            dns = dnsText,
                                            mtu = mtuText.toIntOrNull() ?: 0,
                                            endpoint = endpointText,
                                            allowPanelAccess = allowPanel,
                                        )
                                    },
                                    enabled = !state.busy,
                                ) {
                                    Icon(Icons.Filled.PowerSettingsNew, contentDescription = null, modifier = Modifier.size(16.dp))
                                    Spacer(Modifier.size(4.dp))
                                    Text("Iniciar")
                                }
                            }
                        },
                    ) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            OutlinedTextField(
                                value = portText,
                                onValueChange = { portText = it.filter(Char::isDigit) },
                                label = { Text("Porta UDP") },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                modifier = Modifier.weight(1f),
                            )
                            OutlinedTextField(
                                value = mtuText,
                                onValueChange = { mtuText = it.filter(Char::isDigit) },
                                label = { Text("MTU (0=auto)") },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                modifier = Modifier.weight(1f),
                            )
                        }
                        OutlinedTextField(
                            value = endpointText,
                            onValueChange = { endpointText = it },
                            label = { Text("Endpoint Público / DDNS (opcional)") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            OutlinedTextField(
                                value = addr4Text,
                                onValueChange = { addr4Text = it },
                                label = { Text("Sub-rede IPv4") },
                                singleLine = true,
                                modifier = Modifier.weight(1f),
                            )
                            OutlinedTextField(
                                value = addr6Text,
                                onValueChange = { addr6Text = it },
                                label = { Text("Sub-rede IPv6") },
                                singleLine = true,
                                modifier = Modifier.weight(1f),
                            )
                        }
                        OutlinedTextField(
                            value = dnsText,
                            onValueChange = { dnsText = it },
                            label = { Text("DNS") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text("Permitir acesso ao painel (:8620) via VPN", style = MaterialTheme.typography.bodyMedium)
                                Text(
                                    "Autoriza wg0 no firewall LAN somente enquanto ativo.",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            Switch(checked = allowPanel, onCheckedChange = { allowPanel = it })
                        }
                        if (srv.publicKey.isNotBlank()) {
                            Text(
                                text = "PubKey: ${srv.publicKey}",
                                style = MaterialTheme.typography.labelSmall,
                                fontFamily = FontFamily.Monospace,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        FilledTonalButton(
                            onClick = {
                                vm.saveWireguardServer(
                                    enabled = srv.enabled,
                                    listenPort = portText.toIntOrNull() ?: 51820,
                                    addressV4 = addr4Text,
                                    addressV6 = addr6Text,
                                    dns = dnsText,
                                    mtu = mtuText.toIntOrNull() ?: 0,
                                    endpoint = endpointText,
                                    allowPanelAccess = allowPanel,
                                )
                            },
                            enabled = !state.busy,
                            modifier = Modifier.fillMaxWidth(),
                        ) { Text("Salvar Configuração") }
                    }
                }

                // Peers Card
                item {
                    SectionCard(
                        title = "Peers (${srv.peers.size})",
                        icon = Icons.Filled.QrCode2,
                        trailing = {
                            FilledTonalButton(onClick = { showAddPeer = true }, enabled = !state.busy) {
                                Icon(Icons.Filled.Add, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(Modifier.size(4.dp))
                                Text("Novo Peer")
                            }
                        },
                    ) {
                        if (srv.peers.isEmpty()) {
                            Text(
                                "Nenhum peer criado. Toque em Novo Peer para gerar chaves X25519, arquivo .conf e QR Code.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        } else {
                            srv.peers.forEachIndexed { idx, p ->
                                if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                            Text(p.name, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                                            StatusPill(if (p.online) "Online" else "Inativo", if (p.online) SignalGood else MaterialTheme.colorScheme.outline)
                                            StatusPill(if (p.accessMode == "full") "Full" else "Split", MaterialTheme.colorScheme.primary)
                                            if (p.privKeyWiped) StatusPill("Chave apagada", SignalFair)
                                            if (p.endpointOutdated) StatusPill("Re-exportar", SignalFair)
                                        }
                                        FilterChip(
                                            selected = srv.allowPanelAccess && p.allowPanelAccess,
                                            enabled = !state.busy && srv.allowPanelAccess,
                                            onClick = {
                                                vm.toggleWireguardPeerPanelAccess(p.id, p.name, !p.allowPanelAccess)
                                            },
                                            label = {
                                                Text(
                                                    if (srv.allowPanelAccess && p.allowPanelAccess) "Painel :8620 liberado"
                                                    else if (srv.allowPanelAccess) "Sem acesso ao painel"
                                                    else "Painel VPN desativado",
                                                    style = MaterialTheme.typography.labelSmall,
                                                )
                                            },
                                        )
                                        Text(
                                            text = "${p.addressV4} · RX ${formatWgBytes(p.rxBytes)} · TX ${formatWgBytes(p.txBytes)} · HS ${formatWgHandshake(p.lastHandshakeSec)}",
                                            style = MaterialTheme.typography.labelSmall,
                                            fontFamily = FontFamily.Monospace,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                    }
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        IconButton(
                                            onClick = { vm.exportWireguardPeer(p.id) },
                                            enabled = !state.busy && !p.privKeyWiped,
                                        ) {
                                            Icon(Icons.Filled.QrCode2, contentDescription = "QR e .conf")
                                        }
                                        Switch(
                                            checked = p.enabled,
                                            onCheckedChange = { vm.toggleWireguardPeer(p.id, it) },
                                            enabled = !state.busy,
                                        )
                                        IconButton(
                                            onClick = { vm.deleteWireguardPeer(p.id) },
                                            enabled = !state.busy,
                                        ) {
                                            Icon(Icons.Filled.Delete, contentDescription = "Remover", tint = MaterialTheme.colorScheme.error)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            } else {
                // Client Sub-tab
                item {
                    SectionCard(
                        title = "Perfil Cliente (.conf)",
                        icon = Icons.Filled.UploadFile,
                        trailing = {
                            OutlinedButton(onClick = { openConfLauncher.launch(arrayOf("text/*", "application/octet-stream", "*/*")) }) {
                                Icon(Icons.Filled.UploadFile, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(Modifier.size(4.dp))
                                Text("Abrir .conf")
                            }
                        },
                    ) {
                        OutlinedTextField(
                            value = cliNameText,
                            onValueChange = { cliNameText = it },
                            label = { Text("Nome do Perfil (opcional)") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = cliConfText,
                            onValueChange = { cliConfText = it },
                            label = { Text("Cole a configuração .conf") },
                            minLines = 6,
                            maxLines = 12,
                            textStyle = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            OutlinedTextField(
                                value = cliMtuText,
                                onValueChange = { cliMtuText = it.filter(Char::isDigit) },
                                label = { Text("MTU (0=auto)") },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                modifier = Modifier.weight(1f),
                            )
                            OutlinedTextField(
                                value = cliKeepaliveText,
                                onValueChange = { cliKeepaliveText = it.filter(Char::isDigit) },
                                label = { Text("Keepalive (s)") },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                                modifier = Modifier.weight(1f),
                            )
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Button(
                                onClick = {
                                    vm.saveWireguardClient(
                                        conf = cliConfText.trim().takeIf { it.isNotEmpty() },
                                        name = cliNameText.trim(),
                                        enabled = true,
                                        mtu = cliMtuText.toIntOrNull() ?: 0,
                                        keepalive = cliKeepaliveText.toIntOrNull() ?: 25,
                                    )
                                    cliConfText = ""
                                },
                                enabled = !state.busy && (cliConfText.isNotBlank() || cli.configured),
                                modifier = Modifier.weight(1f),
                            ) { Text("Conectar") }
                            if (wg.active && wg.activeMode == "client") {
                                OutlinedButton(
                                    onClick = {
                                        vm.saveWireguardClient(
                                            conf = null,
                                            name = cliNameText.trim(),
                                            enabled = false,
                                            mtu = cliMtuText.toIntOrNull() ?: 0,
                                            keepalive = cliKeepaliveText.toIntOrNull() ?: 25,
                                        )
                                    },
                                    enabled = !state.busy,
                                    colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                                ) { Text("Desconectar") }
                            }
                        }
                    }
                }

                item {
                    SectionCard(
                        title = "Status do Túnel Cliente",
                        icon = Icons.Filled.VpnKey,
                        trailing = {
                            if (cli.configured) {
                                TextButton(onClick = { vm.deleteWireguardClient() }, enabled = !state.busy) {
                                    Text("Remover", color = MaterialTheme.colorScheme.error)
                                }
                            }
                        },
                    ) {
                        if (!cli.configured) {
                            Text(
                                "Nenhum perfil cliente configurado. Cole ou carregue um arquivo .conf acima.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        } else {
                            StatusPill(
                                text = when {
                                    cli.online -> "Handshake OK"
                                    wg.active && wg.activeMode == "client" -> "Aguardando handshake"
                                    else -> "Parado"
                                },
                                color = when {
                                    cli.online -> SignalGood
                                    wg.active && wg.activeMode == "client" -> SignalFair
                                    else -> MaterialTheme.colorScheme.outline
                                },
                            )
                            Spacer(Modifier.height(4.dp))
                            Text("Endpoint: ${cli.endpoint}", style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
                            Text("Address: ${cli.addressV4}${if (cli.addressV6.isNotBlank()) ", ${cli.addressV6}" else ""}", style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
                            Text("AllowedIPs: ${cli.allowedIps}", style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
                            Text(
                                "RX ${formatWgBytes(cli.rxBytes)} · TX ${formatWgBytes(cli.txBytes)} · HS ${formatWgHandshake(cli.lastHandshakeSec)}",
                                style = MaterialTheme.typography.bodySmall,
                                fontFamily = FontFamily.Monospace,
                            )
                        }
                    }
                }
            }
        }
    }
}
