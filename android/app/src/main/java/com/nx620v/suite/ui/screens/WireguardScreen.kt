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
import androidx.compose.material.icons.filled.Edit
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
import com.nx620v.suite.data.WgClientProfile
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.Destination
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.NxHelpLabel
import com.nx620v.suite.ui.components.NxTooltip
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

    // Cloudflare WARP pairing dialog
    var showWarpDialog by remember { mutableStateOf(false) }
    var warpName by remember { mutableStateOf("") }
    var warpLicense by remember { mutableStateOf("") }
    var warpMtu by remember { mutableStateOf("1280") }
    var warpEndpointMode by remember { mutableStateOf("auto") }
    var warpIpv4Only by remember { mutableStateOf(false) }
    var warpConnect by remember { mutableStateOf(true) }
    var warpBoot by remember { mutableStateOf(false) }
    var newPeerName by remember { mutableStateOf("") }
    var newPeerMode by remember { mutableStateOf("split") }
    var newPeerPsk by remember { mutableStateOf(true) }
    var newPeerAllowPanel by remember(srv.allowPanelAccess) { mutableStateOf(srv.allowPanelAccess) }

    // Client profile Add/Edit dialog state
    var showClientDialog by remember { mutableStateOf(false) }
    var cliEditId by remember { mutableStateOf<String?>(null) }
    var cliNameText by remember { mutableStateOf("") }
    var cliConfText by remember { mutableStateOf("") }
    var cliMtuText by remember { mutableStateOf("0") }
    var cliKeepaliveText by remember { mutableStateOf("25") }
    var cliBlockV6 by remember { mutableStateOf(true) }
    var cliForceDns by remember { mutableStateOf(true) }
    var cliKillSwitch by remember { mutableStateOf(false) }
    var cliRequireInternet by remember { mutableStateOf(false) }

    fun openNewClientDialog() {
        cliEditId = null
        cliNameText = ""
        cliConfText = ""
        cliMtuText = "0"
        cliKeepaliveText = "25"
        cliBlockV6 = true
        cliForceDns = true
        cliKillSwitch = false
        cliRequireInternet = false
        showClientDialog = true
    }

    fun openEditClientDialog(p: WgClientProfile) {
        cliEditId = p.id
        cliNameText = p.name
        cliConfText = ""
        cliMtuText = p.mtu.toString()
        cliKeepaliveText = p.persistentKeepalive.toString()
        cliBlockV6 = p.blockIpv6Leak
        cliForceDns = p.forceTunnelDns
        cliKillSwitch = p.killSwitch
        cliRequireInternet = p.requireTunnelInternet
        showClientDialog = true
    }

    val openConfLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        runCatching {
            ctx.contentResolver.openInputStream(uri)?.bufferedReader()?.use { it.readText() }
        }.getOrNull()?.let { content ->
            cliConfText = content
        }
    }

    // Add / Edit Client Profile Dialog
    if (showClientDialog) {
        AlertDialog(
            onDismissRequest = { if (!state.busy) showClientDialog = false },
            title = { Text(if (cliEditId == null) "Novo Perfil Cliente (.conf)" else "Editar Perfil Cliente") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    OutlinedButton(
                        onClick = { openConfLauncher.launch(arrayOf("text/*", "application/octet-stream", "*/*")) },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Icon(Icons.Filled.UploadFile, contentDescription = null, modifier = Modifier.size(16.dp))
                        Spacer(Modifier.size(6.dp))
                        Text("Carregar arquivo .conf")
                    }
                    OutlinedTextField(
                        value = cliNameText,
                        onValueChange = { cliNameText = it },
                        label = { Text("Nome do Perfil") },
                        placeholder = { Text("Proton BR / Mullvad / Casa") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = cliConfText,
                        onValueChange = { cliConfText = it },
                        label = { Text(if (cliEditId == null) "Configuração .conf" else "Substituir .conf (opcional)") },
                        minLines = 5,
                        maxLines = 10,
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
                    HorizontalDivider()
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            NxHelpLabel(
                                text = "Bloquear IPv6 Leak",
                                tip = "Rejeita IPv6 da LAN via ip6tables enquanto uma VPN só IPv4 estiver ativa, impedindo vazamento pela operadora.",
                            )
                            Text(
                                "Rejeita IPv6 da LAN para WAN em VPNs só IPv4.",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        Switch(checked = cliBlockV6, onCheckedChange = { cliBlockV6 = it })
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            NxHelpLabel(
                                text = "Forçar DNS do túnel",
                                tip = "Redireciona consultas DNS (:53) da LAN para o DNS IPv4 do .conf por dentro de wg0, evitando vazamento de DNS.",
                            )
                            Text(
                                "Redireciona porta 53 da LAN para o DNS do .conf.",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        Switch(checked = cliForceDns, onCheckedChange = { cliForceDns = it })
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            NxHelpLabel(
                                text = "Kill-Switch IPv4",
                                tip = "Bloqueia todo tráfego IPv4 da LAN fora de wg0 enquanto ativa; o acesso local ao painel continua livre.",
                            )
                            Text(
                                "Bloqueia tráfego IPv4 da LAN fora de wg0.",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        Switch(
                            checked = cliKillSwitch,
                            onCheckedChange = {
                                cliKillSwitch = it
                                if (it) cliRequireInternet = false
                            },
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            NxHelpLabel(
                                text = "Só rotear com internet no túnel",
                                tip = "Valida conectividade real através de wg0 antes de mover o tráfego da LAN; faz fallback automático para WAN após 3 falhas e retorna quando recuperar.",
                            )
                            Text(
                                "Fallback automático para WAN se o túnel cair (mutuamente exclusivo com Kill-Switch).",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        Switch(
                            checked = cliRequireInternet,
                            onCheckedChange = {
                                cliRequireInternet = it
                                if (it) cliKillSwitch = false
                            },
                        )
                    }
                }
            },
            dismissButton = {
                TextButton(onClick = { showClientDialog = false }, enabled = !state.busy) { Text("Cancelar") }
            },
            confirmButton = {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (cliEditId == null) {
                        OutlinedButton(
                            enabled = !state.busy && cliConfText.isNotBlank(),
                            onClick = {
                                vm.saveWireguardClientProfile(
                                    id = null,
                                    conf = cliConfText.trim(),
                                    name = cliNameText,
                                    mtu = cliMtuText.toIntOrNull() ?: 0,
                                    keepalive = cliKeepaliveText.toIntOrNull() ?: 25,
                                    blockIpv6Leak = cliBlockV6,
                                    forceTunnelDns = cliForceDns,
                                    killSwitch = cliKillSwitch,
                                    requireTunnelInternet = cliRequireInternet,
                                    connect = false,
                                ) { showClientDialog = false }
                            },
                        ) { Text("Salvar") }
                        Button(
                            enabled = !state.busy && cliConfText.isNotBlank(),
                            onClick = {
                                vm.saveWireguardClientProfile(
                                    id = null,
                                    conf = cliConfText.trim(),
                                    name = cliNameText,
                                    mtu = cliMtuText.toIntOrNull() ?: 0,
                                    keepalive = cliKeepaliveText.toIntOrNull() ?: 25,
                                    blockIpv6Leak = cliBlockV6,
                                    forceTunnelDns = cliForceDns,
                                    killSwitch = cliKillSwitch,
                                    requireTunnelInternet = cliRequireInternet,
                                    connect = true,
                                ) { showClientDialog = false }
                            },
                        ) { Text("Conectar") }
                    } else {
                        Button(
                            enabled = !state.busy,
                            onClick = {
                                vm.saveWireguardClientProfile(
                                    id = cliEditId,
                                    conf = cliConfText.trim().takeIf { it.isNotEmpty() },
                                    name = cliNameText,
                                    mtu = cliMtuText.toIntOrNull() ?: 0,
                                    keepalive = cliKeepaliveText.toIntOrNull() ?: 25,
                                    blockIpv6Leak = cliBlockV6,
                                    forceTunnelDns = cliForceDns,
                                    killSwitch = cliKillSwitch,
                                    requireTunnelInternet = cliRequireInternet,
                                    connect = false,
                                ) { showClientDialog = false }
                            },
                        ) { Text("Salvar") }
                    }
                }
            },
        )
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
                        NxHelpLabel(
                            text = "Usar PresharedKey (PSK)",
                            tip = "Adiciona uma chave pré-compartilhada de 256 bits sobre o X25519 como camada extra pós-quântica.",
                            modifier = Modifier.weight(1f),
                        )
                        Switch(checked = newPeerPsk, onCheckedChange = { newPeerPsk = it })
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        NxHelpLabel(
                            text = "Permitir acesso ao painel (:8620)",
                            tip = "Libera apenas o IP deste peer no firewall do kernel para acessar a porta 8620.",
                            modifier = Modifier.weight(1f),
                        )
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

    if (showWarpDialog) {
        AlertDialog(
            onDismissRequest = { if (!state.busy) showWarpDialog = false },
            title = { Text("Parear Cloudflare WARP") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Text(
                        "Registra um perfil WireGuard diretamente na API da Cloudflare (WARP gratuito ou chave WARP+) e salva na lista de clientes.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    OutlinedTextField(
                        value = warpName,
                        onValueChange = { warpName = it },
                        label = { Text("Nome do perfil (opcional)") },
                        placeholder = { Text("Cloudflare WARP") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = warpLicense,
                        onValueChange = { warpLicense = it },
                        label = { Text("Chave WARP+ (opcional)") },
                        placeholder = { Text("Deixe vazio para WARP grátis") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Text("MTU", style = MaterialTheme.typography.labelMedium)
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        listOf("1280", "1360", "1420").forEach { m ->
                            FilterChip(
                                selected = warpMtu == m,
                                onClick = { warpMtu = m },
                                label = { Text(m) },
                            )
                        }
                    }
                    Text("Endpoint", style = MaterialTheme.typography.labelMedium)
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        listOf("auto" to "Auto", "ipv6" to "IPv6", "ipv4" to "IPv4", "host" to "Host").forEach { (k, lbl) ->
                            FilterChip(
                                selected = warpEndpointMode == k,
                                onClick = { warpEndpointMode = k },
                                label = { Text(lbl) },
                            )
                        }
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text("Somente IPv4 no túnel", style = MaterialTheme.typography.bodySmall)
                        Switch(checked = warpIpv4Only, onCheckedChange = { warpIpv4Only = it })
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text("Conectar após parear", style = MaterialTheme.typography.bodySmall)
                        Switch(checked = warpConnect, onCheckedChange = { warpConnect = it })
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text("Ativar \"Subir no boot\"", style = MaterialTheme.typography.bodySmall)
                        Switch(checked = warpBoot, onCheckedChange = { warpBoot = it })
                    }
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        vm.enrollWireguardWarp(
                            name = warpName,
                            licenseKey = warpLicense,
                            mtu = warpMtu.toIntOrNull() ?: 1280,
                            endpointMode = warpEndpointMode,
                            ipv4Only = warpIpv4Only,
                            connect = warpConnect,
                            bootReapply = if (warpBoot) true else null,
                        ) {
                            showWarpDialog = false
                        }
                    },
                    enabled = !state.busy,
                ) { Text("Gerar WARP") }
            },
            dismissButton = {
                TextButton(onClick = { showWarpDialog = false }, enabled = !state.busy) { Text("Cancelar") }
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
                    if (wg.active && !wg.bootReapply) {
                        Text(
                            text = "Aviso: WireGuard está ativo agora, mas \"Subir no boot\" está desligado — o túnel não voltará sozinho após reiniciar.",
                            style = MaterialTheme.typography.bodySmall,
                            color = SignalFair,
                        )
                    }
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
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            NxHelpLabel(
                                text = "Subir no boot",
                                tip = "Sobe a interface wg0 automaticamente toda vez que o roteador reiniciar.",
                            )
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
                                NxHelpLabel(
                                    text = "Permitir acesso administrativo completo via VPN",
                                    tip = "Autoriza peers permitidos da VPN a acessar todas as portas do roteador (painel :8620, interface original :80, SSH, etc.) por dentro de wg0.",
                                )
                                Text(
                                    "Libera todas as portas do roteador para peers autorizados em wg0.",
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
                                        NxTooltip(
                                            tip = "Libera apenas o IP deste peer no firewall do kernel para acessar todas as portas do roteador (:8620, :80, SSH, etc.).",
                                        ) {
                                            FilterChip(
                                                selected = srv.allowPanelAccess && p.allowPanelAccess,
                                                enabled = !state.busy && srv.allowPanelAccess,
                                                onClick = {
                                                    vm.toggleWireguardPeerPanelAccess(p.id, p.name, !p.allowPanelAccess)
                                                },
                                                label = {
                                                    Text(
                                                        if (srv.allowPanelAccess && p.allowPanelAccess) "Admin completo"
                                                        else if (srv.allowPanelAccess) "Sem admin"
                                                        else "Admin VPN desativado",
                                                        style = MaterialTheme.typography.labelSmall,
                                                    )
                                                },
                                            )
                                        }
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
                // Client Sub-tab (Multi-profile saved VPN list + Anti-Leak)
                item {
                    SectionCard(
                        title = "Perfis Cliente (${wg.clientProfiles.size})",
                        icon = Icons.Filled.VpnKey,
                        trailing = {
                            FilledTonalButton(onClick = { openNewClientDialog() }, enabled = !state.busy) {
                                Icon(Icons.Filled.Add, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(Modifier.size(4.dp))
                                Text("Novo .conf")
                            }
                        },
                    ) {
                        Text(
                            text = "Salve vários perfis .conf e alterne em 1 toque. Perfis somente IPv4 bloqueiam automaticamente vazamento de IPv6 da LAN via ip6tables REJECT sem mexer no modem.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        OutlinedButton(
                            onClick = {
                                warpBoot = wg.bootReapply
                                showWarpDialog = true
                            },
                            enabled = !state.busy,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Icon(Icons.Filled.Public, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(Modifier.size(6.dp))
                            Text("Parear Cloudflare WARP")
                        }
                        if (wg.active && wg.activeMode == "client") {
                            OutlinedButton(
                                onClick = { vm.disconnectWireguardClient() },
                                enabled = !state.busy,
                                colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Icon(Icons.Filled.PowerSettingsNew, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(Modifier.size(6.dp))
                                Text("Desconectar VPN ativa")
                            }
                        }

                        if (wg.clientProfiles.isEmpty()) {
                            Text(
                                "Nenhum perfil cliente salvo. Toque em Novo .conf para importar uma VPN.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        } else {
                            wg.clientProfiles.forEachIndexed { idx, cp ->
                                if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.SpaceBetween,
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        Text(
                                            text = cp.name.ifBlank { cp.endpoint },
                                            style = MaterialTheme.typography.titleSmall,
                                            fontWeight = FontWeight.Bold,
                                            modifier = Modifier.weight(1f),
                                        )
                                        IconButton(onClick = { openEditClientDialog(cp) }, enabled = !state.busy) {
                                            Icon(Icons.Filled.Edit, contentDescription = "Editar")
                                        }
                                        IconButton(onClick = { vm.deleteWireguardClientProfile(cp.id) }, enabled = !state.busy) {
                                            Icon(Icons.Filled.Delete, contentDescription = "Remover", tint = MaterialTheme.colorScheme.error)
                                        }
                                    }
                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        StatusPill(
                                            text = when {
                                                cp.online -> "Handshake OK"
                                                cp.active -> "Aguardando handshake"
                                                else -> "Parado"
                                            },
                                            color = when {
                                                cp.online -> SignalGood
                                                cp.active -> SignalFair
                                                else -> MaterialTheme.colorScheme.outline
                                            },
                                        )
                                        StatusPill(if (cp.ipv4Only) "IPv4-only" else "Dual-stack", MaterialTheme.colorScheme.secondary)
                                        if (cp.ipv4Only && cp.blockIpv6Leak) {
                                            StatusPill("Anti-IPv6", MaterialTheme.colorScheme.tertiary)
                                        }
                                        if (cp.forceTunnelDns && cp.dns.isNotBlank()) {
                                            StatusPill("DNS VPN", MaterialTheme.colorScheme.tertiary)
                                        }
                                        if (cp.killSwitch) {
                                            StatusPill("Kill-Switch", SignalFair)
                                        }
                                        if (cp.requireTunnelInternet && !cp.active) {
                                            StatusPill("Auto-Fallback", MaterialTheme.colorScheme.tertiary)
                                        }
                                        if (cp.active && cp.requireTunnelInternet && cli.tunnelHealth != "disabled") {
                                            val (hTxt, hCol) = when (cli.tunnelHealth) {
                                                "ok" -> "Túnel OK" to SignalGood
                                                "fallback" -> "Fallback WAN" to SignalFair
                                                else -> "Sondando túnel…" to MaterialTheme.colorScheme.primary
                                            }
                                            StatusPill(hTxt, hCol)
                                        }
                                    }
                                    Text(
                                        text = "${cp.endpoint} · ${cp.addressV4}${if (cp.addressV6.isNotBlank()) ", ${cp.addressV6}" else ""}",
                                        style = MaterialTheme.typography.labelSmall,
                                        fontFamily = FontFamily.Monospace,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                    if (cp.active) {
                                        Text(
                                            text = "RX ${formatWgBytes(cp.rxBytes)} · TX ${formatWgBytes(cp.txBytes)} · HS ${formatWgHandshake(cp.lastHandshakeSec)}",
                                            style = MaterialTheme.typography.labelSmall,
                                            fontFamily = FontFamily.Monospace,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                    }
                                    if (cp.active) {
                                        OutlinedButton(
                                            onClick = { vm.disconnectWireguardClient() },
                                            enabled = !state.busy,
                                            colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error),
                                            modifier = Modifier.fillMaxWidth(),
                                        ) { Text("Desconectar") }
                                    } else {
                                        Button(
                                            onClick = { vm.connectWireguardClientProfile(cp.id) },
                                            enabled = !state.busy,
                                            modifier = Modifier.fillMaxWidth(),
                                        ) { Text("Conectar") }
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
