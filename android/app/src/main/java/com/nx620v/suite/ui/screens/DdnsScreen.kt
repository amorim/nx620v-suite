package com.nx620v.suite.ui.screens

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.OpenInNew
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Dns
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Public
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Sync
import androidx.compose.material.icons.filled.VpnKey
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.DdnsProfile
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.Destination
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.NxHelpLabel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalFair
import com.nx620v.suite.ui.theme.SignalGood
import com.nx620v.suite.ui.theme.SignalPoor

private fun formatDdnsAgo(ts: Double): String {
    if (ts <= 0.0) return "--"
    val diff = ((System.currentTimeMillis() / 1000L) - ts.toLong()).coerceAtLeast(0L)
    return when {
        diff < 60L -> "${diff}s"
        diff < 3600L -> "${diff / 60}m"
        diff < 86400L -> "${diff / 3600}h"
        else -> "${diff / 86400}d"
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun DdnsScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val ctx = LocalContext.current
    val ddns = state.ddns
    val wan = ddns.wan
    val providers = ddns.providers

    var showDialog by remember { mutableStateOf(false) }
    var editId by remember { mutableStateOf<String?>(null) }
    var provider by remember { mutableStateOf("duckdns") }
    var domain by remember { mutableStateOf("") }
    var ipMode by remember { mutableStateOf("auto") }
    var token by remember { mutableStateOf("") }
    var username by remember { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var zoneId by remember { mutableStateOf("") }
    var serverUrl by remember { mutableStateOf("") }
    var customUrl by remember { mutableStateOf("") }
    var useForWg by remember { mutableStateOf(true) }
    var hasExistingToken by remember { mutableStateOf(false) }
    var hasExistingPass by remember { mutableStateOf(false) }

    fun openCreate(presetProvider: String = "duckdns") {
        editId = null
        provider = presetProvider
        domain = ""
        ipMode = "auto"
        token = ""
        username = ""
        password = ""
        zoneId = ""
        serverUrl = ""
        customUrl = ""
        useForWg = ddns.profiles.isEmpty()
        hasExistingToken = false
        hasExistingPass = false
        showDialog = true
    }

    fun openEdit(p: DdnsProfile) {
        editId = p.id
        provider = p.provider
        domain = if (p.provider == "duckdns") p.domain.removeSuffix(".duckdns.org") else p.domain
        ipMode = p.ipMode
        token = ""
        username = p.username
        password = ""
        zoneId = p.zoneId
        serverUrl = p.serverUrl
        customUrl = p.customUrl
        useForWg = p.useForWireGuard
        hasExistingToken = p.hasToken
        hasExistingPass = p.hasPassword
        showDialog = true
    }

    if (showDialog) {
        val meta = providers.find { it.id == provider } ?: providers.firstOrNull()
        AlertDialog(
            onDismissRequest = { if (!state.busy) showDialog = false },
            title = { Text(if (editId == null) "Novo DDNS" else "Editar DDNS") },
            text = {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Text("Provedor", style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.SemiBold)
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        providers.forEach { pv ->
                            FilterChip(
                                selected = provider == pv.id,
                                onClick = { provider = pv.id },
                                label = {
                                    Text(if (pv.recommended) "${pv.name} ★" else pv.name)
                                },
                            )
                        }
                    }

                    if (meta != null) {
                        Text(
                            text = meta.hint,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        if (meta.signupUrl.isNotBlank()) {
                            OutlinedButton(
                                onClick = {
                                    runCatching {
                                        ctx.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(meta.signupUrl)))
                                    }
                                },
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Icon(Icons.AutoMirrored.Filled.OpenInNew, contentDescription = null, modifier = Modifier.size(16.dp))
                                Spacer(Modifier.size(6.dp))
                                Text("Abrir ${meta.name}")
                            }
                        }
                    }

                    OutlinedTextField(
                        value = domain,
                        onValueChange = { domain = it },
                        label = {
                            Text(
                                when (provider) {
                                    "duckdns" -> "Subdomínio (ex.: meu-nx)"
                                    "custom" -> "Domínio (opcional)"
                                    else -> "Domínio / Hostname"
                                },
                            )
                        },
                        supportingText = if (provider == "duckdns") {
                            { Text(".duckdns.org será adicionado automaticamente") }
                        } else null,
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )

                    if (meta?.needsToken == true) {
                        OutlinedTextField(
                            value = token,
                            onValueChange = { token = it },
                            label = { Text(if (provider == "freedns") "Token ou URL Direta" else "Token de API") },
                            placeholder = if (hasExistingToken) {
                                { Text("Manter credencial atual") }
                            } else null,
                            visualTransformation = PasswordVisualTransformation(),
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    if (meta?.optionalZoneId == true) {
                        OutlinedTextField(
                            value = zoneId,
                            onValueChange = { zoneId = it },
                            label = { Text("Zone ID (opcional)") },
                            placeholder = { Text("Descoberto automaticamente") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    if (meta?.needsServerUrl == true) {
                        OutlinedTextField(
                            value = serverUrl,
                            onValueChange = { serverUrl = it },
                            label = { Text("URL DynDNS2") },
                            placeholder = { Text("https://members.dyndns.org/nic/update") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    if (meta?.needsCustomUrl == true) {
                        OutlinedTextField(
                            value = customUrl,
                            onValueChange = { customUrl = it },
                            label = { Text("URL Customizada") },
                            supportingText = { Text("Placeholders: {ipv4}, {ipv6}, {domain}") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    if (meta?.needsUserPass == true || provider == "custom") {
                        OutlinedTextField(
                            value = username,
                            onValueChange = { username = it },
                            label = { Text(if (provider == "custom") "Usuário (opcional)" else "Usuário") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = password,
                            onValueChange = { password = it },
                            label = { Text(if (provider == "custom") "Senha (opcional)" else "Senha") },
                            placeholder = if (hasExistingPass) {
                                { Text("Manter senha atual") }
                            } else null,
                            visualTransformation = PasswordVisualTransformation(),
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    if (provider == "custom") {
                        OutlinedTextField(
                            value = token,
                            onValueChange = { token = it },
                            label = { Text("Bearer Token (opcional)") },
                            visualTransformation = PasswordVisualTransformation(),
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    NxHelpLabel(
                        text = "Política de IPv4 / IPv6",
                        tip = "No modo Auto publica A+AAAA em IPv4 público e limpa A (só AAAA) quando detecta CGNAT.",
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        listOf(
                            "auto" to "Auto (CGNAT)",
                            "ipv6" to "Só IPv6",
                            "ipv4" to "Só IPv4",
                            "dual" to "Dual-stack",
                        ).forEach { (id, lbl) ->
                            FilterChip(
                                selected = ipMode == id,
                                onClick = { ipMode = id },
                                label = { Text(lbl) },
                            )
                        }
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            NxHelpLabel(
                                text = "Padrão do WireGuard",
                                tip = "Preenche este domínio automaticamente como Endpoint ao criar ou exportar peers WireGuard.",
                            )
                            Text(
                                "Usa este domínio como Endpoint ao exportar peers.",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        Switch(checked = useForWg, onCheckedChange = { useForWg = it })
                    }
                }
            },
            dismissButton = {
                TextButton(onClick = { showDialog = false }, enabled = !state.busy) {
                    Text("Cancelar")
                }
            },
            confirmButton = {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    OutlinedButton(
                        enabled = !state.busy,
                        onClick = {
                            vm.saveDdnsProfile(
                                id = editId,
                                provider = provider,
                                domain = domain,
                                ipMode = ipMode,
                                token = token,
                                username = username,
                                password = password,
                                zoneId = zoneId,
                                serverUrl = serverUrl,
                                customUrl = customUrl,
                                useForWireGuard = useForWg,
                                runTest = false,
                            ) { showDialog = false }
                        },
                    ) { Text("Salvar") }
                    Button(
                        enabled = !state.busy,
                        onClick = {
                            vm.saveDdnsProfile(
                                id = editId,
                                provider = provider,
                                domain = domain,
                                ipMode = ipMode,
                                token = token,
                                username = username,
                                password = password,
                                zoneId = zoneId,
                                serverUrl = serverUrl,
                                customUrl = customUrl,
                                useForWireGuard = useForWg,
                                runTest = true,
                            ) { showDialog = false }
                        },
                    ) { Text("Salvar e testar") }
                }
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

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        item {
            SectionCard(
                title = "DNS Dinâmico (DDNS)",
                icon = Icons.Filled.Public,
                helpTip = "Mantém um domínio apontando para o IPv4/IPv6 atual da WAN, inclusive em trocas de chip ou IP.",
                trailing = {
                    Row {
                        IconButton(onClick = { vm.refreshDdns() }, enabled = !state.busy) {
                            Icon(Icons.Filled.Refresh, contentDescription = "Atualizar DDNS")
                        }
                        FilledTonalButton(onClick = { openCreate("duckdns") }, enabled = !state.busy) {
                            Icon(Icons.Filled.Add, contentDescription = null, modifier = Modifier.size(16.dp))
                            Spacer(Modifier.size(4.dp))
                            Text("Novo")
                        }
                    }
                },
            ) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    StatusPill(wanLabel, wanColor)
                    if (wan.ipv6Direct) StatusPill("IPv6 Direto", MaterialTheme.colorScheme.tertiary)
                    if (ddns.defaultWireguardHost.isNotBlank()) {
                        StatusPill("VPN: ${ddns.defaultWireguardHost}", MaterialTheme.colorScheme.primary)
                    }
                }
                Text(
                    text = buildString {
                        append(if (wan.iface.isNotBlank()) "WAN ${wan.iface}" else "WAN --")
                        if (wan.ipv4.isNotBlank()) append(" · IPv4 ${wan.ipv4}")
                        if (wan.ipv6.isNotBlank()) append(" · IPv6 ${wan.ipv6}")
                    },
                    style = MaterialTheme.typography.labelSmall,
                    fontFamily = FontFamily.Monospace,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Text(
                    text = "Monitora a WAN localmente a cada 20 s e retoma automaticamente no boot. Em CGNAT (modo Auto), limpa o registro A e publica apenas AAAA (IPv6).",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }

        item {
            SectionCard(
                title = "Domínios Configurados (${ddns.profiles.size})",
                icon = Icons.Filled.Dns,
            ) {
                if (ddns.profiles.isEmpty()) {
                    Text(
                        "Nenhum domínio DDNS configurado. Selecione um provedor gratuito/open-source abaixo para começar:",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        providers.take(5).forEach { pv ->
                            if (pv.recommended) {
                                Button(onClick = { openCreate(pv.id) }, enabled = !state.busy) {
                                    Text("${pv.name} ★")
                                }
                            } else {
                                OutlinedButton(onClick = { openCreate(pv.id) }, enabled = !state.busy) {
                                    Text(pv.name)
                                }
                            }
                        }
                    }
                } else {
                    ddns.profiles.forEachIndexed { idx, p ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f))
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = p.domain.ifBlank { p.name },
                                    style = MaterialTheme.typography.titleSmall,
                                    fontFamily = FontFamily.Monospace,
                                    fontWeight = FontWeight.Bold,
                                    modifier = Modifier.weight(1f),
                                )
                                Switch(
                                    checked = p.enabled,
                                    onCheckedChange = { vm.toggleDdnsEnabled(p.id, it) },
                                    enabled = !state.busy,
                                )
                            }
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                val stColor = when (p.runtime.status) {
                                    "ok" -> SignalGood
                                    "error" -> SignalPoor
                                    "waiting_wan" -> SignalFair
                                    else -> MaterialTheme.colorScheme.outline
                                }
                                val stLabel = when (p.runtime.status) {
                                    "ok" -> "Atualizado"
                                    "error" -> "Erro"
                                    "waiting_wan" -> "Aguardando WAN"
                                    "disabled" -> "Desativado"
                                    else -> "Pendente"
                                }
                                StatusPill(stLabel, stColor)
                                StatusPill(
                                    providers.find { it.id == p.provider }?.name ?: p.provider,
                                    MaterialTheme.colorScheme.secondary,
                                )
                                StatusPill(
                                    when (p.ipMode) {
                                        "ipv6" -> "Só IPv6"
                                        "ipv4" -> "Só IPv4"
                                        "dual" -> "Dual-stack"
                                        else -> "Auto (CGNAT)"
                                    },
                                    MaterialTheme.colorScheme.outline,
                                )
                                if (p.useForWireGuard) {
                                    StatusPill("Padrão VPN", MaterialTheme.colorScheme.primary)
                                }
                            }
                            Text(
                                text = buildString {
                                    append("A: ${p.runtime.lastIpv4.ifBlank { "--" }}")
                                    append(" · AAAA: ${p.runtime.lastIpv6.ifBlank { "--" }}")
                                    if (p.runtime.lastOkAt > 0.0) append(" · OK há ${formatDdnsAgo(p.runtime.lastOkAt)}")
                                },
                                style = MaterialTheme.typography.labelSmall,
                                fontFamily = FontFamily.Monospace,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            if (p.runtime.message.isNotBlank()) {
                                Text(
                                    text = p.runtime.message,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = if (p.runtime.status == "error") SignalPoor else MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            if (p.runtime.dnsCheckedAt > 0.0) {
                                val resolved = (p.runtime.dnsIpv4 + p.runtime.dnsIpv6).joinToString(", ").ifBlank { "--" }
                                Text(
                                    text = "DNS (${if (p.runtime.dnsMatches) "OK" else "propagando"}): $resolved",
                                    style = MaterialTheme.typography.labelSmall,
                                    fontFamily = FontFamily.Monospace,
                                    color = if (p.runtime.dnsMatches) SignalGood else SignalFair,
                                )
                            }
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                OutlinedButton(
                                    onClick = { vm.forceUpdateDdns(p.id, p.domain.ifBlank { p.name }) },
                                    enabled = !state.busy && p.enabled,
                                ) {
                                    Icon(Icons.Filled.Sync, contentDescription = null, modifier = Modifier.size(16.dp))
                                    Spacer(Modifier.size(4.dp))
                                    Text("Atualizar")
                                }
                                if (p.domain.isNotBlank()) {
                                    OutlinedButton(
                                        onClick = { vm.testDdns(p.id) },
                                        enabled = !state.busy,
                                    ) {
                                        Icon(Icons.Filled.Dns, contentDescription = null, modifier = Modifier.size(16.dp))
                                        Spacer(Modifier.size(4.dp))
                                        Text("DNS")
                                    }
                                }
                                if (!p.useForWireGuard && p.domain.isNotBlank()) {
                                    OutlinedButton(
                                        onClick = { vm.setDefaultWireguardDdns(p.id, p.domain) },
                                        enabled = !state.busy,
                                    ) {
                                        Icon(Icons.Filled.VpnKey, contentDescription = null, modifier = Modifier.size(16.dp))
                                        Spacer(Modifier.size(4.dp))
                                        Text("Usar na VPN")
                                    }
                                }
                                IconButton(onClick = { openEdit(p) }, enabled = !state.busy) {
                                    Icon(Icons.Filled.Edit, contentDescription = "Editar")
                                }
                                IconButton(onClick = { vm.deleteDdnsProfile(p.id) }, enabled = !state.busy) {
                                    Icon(Icons.Filled.Delete, contentDescription = "Remover", tint = MaterialTheme.colorScheme.error)
                                }
                            }
                        }
                    }
                }
            }
        }

        if (ddns.defaultWireguardHost.isNotBlank()) {
            item {
                OutlinedButton(
                    onClick = { vm.selectDestination(Destination.WIREGUARD) },
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Icon(Icons.Filled.VpnKey, contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(Modifier.size(6.dp))
                    Text("Abrir WireGuard VPN")
                }
            }
        }
    }
}
