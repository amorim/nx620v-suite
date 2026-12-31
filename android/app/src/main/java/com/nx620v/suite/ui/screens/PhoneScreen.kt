package com.nx620v.suite.ui.screens

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.horizontalScroll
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
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Call
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.History
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.PhoneInTalk
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.SimCard
import androidx.compose.material.icons.filled.Sms
import androidx.compose.material.icons.filled.VpnKey
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.PhoneProfile
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.Destination
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.NxHelpLabel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.LocalNxSemanticColors
import kotlinx.coroutines.delay
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

private val PHONE_CARRIERS = mapOf(
    "724-02" to "TIM", "724-03" to "TIM", "724-04" to "TIM",
    "724-05" to "Claro",
    "724-06" to "Vivo", "724-10" to "Vivo", "724-11" to "Vivo", "724-23" to "Vivo",
    "724-32" to "Algar", "724-33" to "Algar", "724-34" to "Algar",
)

private val LOG_KINDS = listOf(
    "all" to "Tudo",
    "line" to "Linha",
    "call" to "Chamadas",
    "phone" to "Telefones",
    "sms" to "SMS",
    "sim" to "Chip",
    "ims" to "VoLTE",
)

private fun carrierName(network: String): String =
    PHONE_CARRIERS[network]?.let { "$it ($network)" } ?: network

private fun profileLabel(p: PhoneProfile): String =
    "${p.name.ifBlank { carrierName(p.network) }} · …${p.tail}"

private fun fmtClock(sec: Long): String =
    runCatching { SimpleDateFormat("HH:mm:ss", Locale.getDefault()).format(Date(sec * 1000L)) }.getOrDefault("--:--")

private fun fmtHm(sec: Long): String =
    runCatching { SimpleDateFormat("HH:mm", Locale.getDefault()).format(Date(sec * 1000L)) }.getOrDefault("--:--")

private fun fmtStamp(sec: Long): String =
    runCatching { SimpleDateFormat("dd/MM HH:mm:ss", Locale.getDefault()).format(Date(sec * 1000L)) }.getOrDefault("--")

private fun fmtSpan(sec: Long): String {
    val n = sec.coerceAtLeast(0L)
    val h = n / 3600
    val m = (n % 3600) / 60
    return when {
        h > 0 -> "$h h $m min"
        m > 0 -> "$m min ${n % 60} s"
        else -> "$n s"
    }
}

private fun lineStateLabel(state: String): String = when (state) {
    "off" -> "Desligada"
    "starting" -> "Iniciando"
    "registering" -> "Conectando à operadora"
    "registered" -> "Registrada"
    "recovering" -> "Reconectando"
    "failed" -> "Falhou"
    "blocked" -> "Aguardando você"
    else -> state
}

private fun endedByLabel(v: String): String = when (v) {
    "phone" -> "Telefone"
    "remote party" -> "Outra ponta"
    "duration limit" -> "Limite de duração"
    "shutdown" -> "Desligamento da linha"
    "no audio from the phone" -> "Falta de áudio do telefone"
    "missing ACK" -> "Telefone sem resposta"
    else -> v.ifBlank { "--" }
}

private fun copyToClipboard(ctx: Context, label: String, text: String) {
    val cm = ctx.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
    cm.setPrimaryClip(ClipData.newPlainText(label, text))
    Toast.makeText(ctx, "$label copiado.", Toast.LENGTH_SHORT).show()
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun PhoneScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val context = LocalContext.current
    val sem = LocalNxSemanticColors.current
    val status = state.phoneStatus
    val busy = state.phoneBusy
    val installed = status.installed.isNotBlank()
    val installing = status.installing
    val volte = status.mode == "volte"
    val otherMode = if (volte) "vowifi" else "volte"
    val canUpdate = installed && status.outdated

    var accepted by remember { mutableStateOf(false) }
    var userInput by remember(status.user) { mutableStateOf(status.user) }
    var passInput by remember { mutableStateOf("") }
    var portInput by remember(status.port) { mutableStateOf(status.port.toString()) }
    var areaInput by remember(status.areaCode) { mutableStateOf(status.areaCode) }
    var maxInput by remember(status.maxCallMinutes) { mutableStateOf(status.maxCallMinutes.toString()) }

    var logKind by remember { mutableStateOf("all") }
    var technical by remember { mutableStateOf(false) }

    var activeDialog by remember { mutableStateOf<String?>(null) } // password, mode, ims, wifi, remove, removeWifi
    var purgeSms by remember { mutableStateOf(false) }

    LaunchedEffect(installing, installed) {
        while (true) {
            delay(if (installing) 1000L else 5000L)
            vm.refreshPhone(includeLog = installed, silent = true)
        }
    }

    val dirty = userInput != status.user ||
        portInput != status.port.toString() ||
        maxInput != status.maxCallMinutes.toString() ||
        areaInput != status.areaCode ||
        passInput.isNotEmpty()

    val lineColor = when (status.line.state) {
        "registered" -> sem.success
        "starting", "registering" -> MaterialTheme.colorScheme.primary
        "recovering", "blocked" -> sem.warning
        "failed" -> MaterialTheme.colorScheme.error
        else -> MaterialTheme.colorScheme.onSurfaceVariant
    }

    val journal = state.phoneJournal
    val events = (journal?.events ?: emptyList()).filter { e ->
        (technical || e.level != "debug") && (logKind == "all" || e.kind == logKind)
    }
    val calls = journal?.calls ?: emptyList()
    val phones = journal?.phones ?: emptyList()
    val nowSec = System.currentTimeMillis() / 1000L

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // 1. Card Principal: Estado, Linha Ligada e Modo VoLTE / VoWiFi
        item {
            SectionCard(
                title = "Sua linha no celular (VoLTE ou VoWiFi)",
                icon = Icons.Filled.PhoneInTalk,
                trailing = {
                    StatusPill(
                        text = if (installed) lineStateLabel(status.line.state) else "Não instalado",
                        color = if (installed) lineColor else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                },
            ) {
                Text(
                    text = "Ligue e atenda pela linha do chip em um aplicativo de telefone SIP.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                PhoneAlertBanner(
                    title = "Não serve para emergências.",
                    body = "Números como 190, 192 e 193 são recusados. Tenha sempre outro telefone à mão.",
                    containerColor = MaterialTheme.colorScheme.tertiaryContainer,
                    contentColor = MaterialTheme.colorScheme.onTertiaryContainer,
                )

                if (installed) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        NxHelpLabel(
                            text = "Linha ligada",
                            tip = "Registra a linha do chip na operadora pelo modo escolhido (VoLTE ou VoWiFi) e libera o ramal SIP na rede local.",
                            modifier = Modifier.weight(1f),
                        )
                        Switch(
                            checked = status.enabled,
                            enabled = !busy && !installing,
                            onCheckedChange = { vm.configurePhone(enabled = it) },
                        )
                    }

                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    Text(
                        text = "Caminho das chamadas",
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = FontWeight.SemiBold,
                    )
                    listOf("volte", "vowifi").forEach { m ->
                        val ready = if (m == "volte") status.volteReady else status.wifiReady
                        val enabledRadio = !busy && !installing && (status.mode == m || ready)
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.Top,
                        ) {
                            RadioButton(
                                selected = status.mode == m,
                                enabled = enabledRadio,
                                onClick = {
                                    if (status.mode != m) activeDialog = "mode"
                                },
                            )
                            Column(modifier = Modifier.padding(top = 10.dp)) {
                                Text(
                                    text = if (m == "volte") "VoLTE, pelo modem (recomendado)" else "VoWiFi, pela internet (reserva)",
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = if (status.mode == m) FontWeight.SemiBold else FontWeight.Normal,
                                )
                                Text(
                                    text = when {
                                        m == "volte" && !status.volteReady -> "O componente instalado não traz o VoLTE."
                                        m == "volte" -> "Usa a rede da operadora direto, sem túnel. Precisa de sinal e de a operadora aceitar o VoLTE neste modem."
                                        else -> "Para quando o VoLTE não registrar ou faltar sinal. É opcional, e poucas operadoras aceitam."
                                    },
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (!canUpdate && !status.wifiReady) {
                            OutlinedButton(
                                onClick = { activeDialog = "wifi" },
                                enabled = !busy && !installing,
                            ) { Text("Instalar o VoWiFi") }
                        }
                        if (status.wifiReady && volte) {
                            TextButton(
                                onClick = {
                                    purgeSms = false
                                    activeDialog = "removeWifi"
                                },
                                enabled = !busy && !installing,
                            ) { Text("Remover o VoWiFi") }
                        }
                    }

                    status.profile?.let { prof ->
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = "Perfil do chip: ${profileLabel(prof)} · ${carrierName(prof.network)}",
                                style = MaterialTheme.typography.bodySmall,
                                fontWeight = FontWeight.Medium,
                            )
                            val pColor = when (prof.state) {
                                "allowed" -> sem.success
                                "denied" -> MaterialTheme.colorScheme.error
                                else -> sem.warning
                            }
                            StatusPill(
                                text = when (prof.state) {
                                    "allowed" -> "Autorizado"
                                    "denied" -> "Não autorizado"
                                    else -> "Novo"
                                },
                                color = pColor,
                            )
                        }
                        if (prof.state != "allowed") {
                            val serverMsg = if (!volte) {
                                when (prof.server) {
                                    "yes" -> " A operadora tem um servidor de VoWiFi, mas ainda pode recusar a linha."
                                    "no" -> " Não encontrei um servidor de VoWiFi desta operadora."
                                    else -> " Ainda não consegui verificar o servidor da operadora."
                                }
                            } else {
                                ""
                            }
                            PhoneAlertBanner(
                                title = if (prof.state == "new") "Autorização necessária" else "Perfil recusado",
                                body = (if (prof.state == "new") "Usar este perfil? A linha fica parada até você decidir. Ligações e cobranças serão deste perfil." else "Você não autorizou este perfil.") + serverMsg,
                                containerColor = MaterialTheme.colorScheme.tertiaryContainer,
                                contentColor = MaterialTheme.colorScheme.onTertiaryContainer,
                            )
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Button(
                                    onClick = { vm.approvePhoneProfile(prof.id, true, "Perfil autorizado.") },
                                    enabled = !busy,
                                ) { Text("Autorizar") }
                                if (prof.state == "new") {
                                    OutlinedButton(
                                        onClick = { vm.approvePhoneProfile(prof.id, false, "Perfil não autorizado.") },
                                        enabled = !busy,
                                    ) { Text("Não autorizar") }
                                }
                            }
                        }
                    }

                    status.nextAttempt?.let { nextTs ->
                        PhoneAlertBanner(
                            title = "Reconexão agendada",
                            body = "Próxima tentativa às ${fmtClock(nextTs)}.",
                            containerColor = MaterialTheme.colorScheme.secondaryContainer,
                            contentColor = MaterialTheme.colorScheme.onSecondaryContainer,
                        )
                    }

                    if (status.line.message.isNotBlank() && status.line.state != "blocked") {
                        PhoneAlertBanner(
                            title = if (status.line.state == "failed") "Erro na linha" else "Status da linha",
                            body = status.line.message,
                            containerColor = if (status.line.state == "failed") MaterialTheme.colorScheme.errorContainer else MaterialTheme.colorScheme.secondaryContainer,
                            contentColor = if (status.line.state == "failed") MaterialTheme.colorScheme.onErrorContainer else MaterialTheme.colorScheme.onSecondaryContainer,
                        )
                    }

                    if (status.line.state != "off" && status.line.state != "blocked") {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            StatusPill(
                                text = if (status.line.voice) "Voz pronta" else "Sem voz",
                                color = if (status.line.voice) sem.success else MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            StatusPill(
                                text = when {
                                    status.line.sms -> "SMS pronto"
                                    volte -> "SMS pelo modem"
                                    else -> "Sem SMS"
                                },
                                color = if (status.line.sms) sem.success else MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            if (status.line.inCall) {
                                StatusPill(text = "Em chamada", color = MaterialTheme.colorScheme.primary)
                            }
                            status.line.expiresAt?.let { exp ->
                                StatusPill(text = "Registro até ${fmtHm(exp)}", color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                            if (status.line.code.isNotBlank()) {
                                StatusPill(text = status.line.code, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }

                    status.info?.let { info ->
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            PhoneKvRow("Componente ligado há", fmtSpan(nowSec - info.since))
                            PhoneKvRow("Operadora (MCC-MNC)", carrierName(info.network))
                            if (!volte) {
                                PhoneKvRow(
                                    "Última resposta da operadora",
                                    info.aliveAt?.let { "há ${fmtSpan(nowSec - it)}" } ?: "--",
                                )
                            }
                            PhoneKvRow(
                                "Telefones que já conectaram",
                                if (phones.isEmpty()) "Nenhum" else phones.joinToString(", ") { it.ip },
                            )
                            PhoneKvRow("Chamadas", calls.size.toString())
                            PhoneKvRow("Reinícios da linha", status.restarts.toString())
                            PhoneKvRow("Memória em uso", if (info.memoryKb > 0) "${info.memoryKb / 1024} MB" else "--")
                        }
                        if (phones.isEmpty()) {
                            PhoneAlertBanner(
                                title = "Nenhum telefone conectado",
                                body = "Use os dados de \"Conta para o telefone\" em um aplicativo SIP, com o celular no Wi-Fi deste roteador.",
                                containerColor = MaterialTheme.colorScheme.secondaryContainer,
                                contentColor = MaterialTheme.colorScheme.onSecondaryContainer,
                            )
                        }
                    }

                    if (status.line.state != "off") {
                        OutlinedButton(
                            onClick = { vm.restartPhoneLine() },
                            enabled = !busy,
                        ) { Text("Reiniciar a linha") }
                    }
                }
            }
        }

        // 2. Cartão de Instalação / Atualização
        if (!installed || canUpdate || installing || status.installError.isNotBlank()) {
            item {
                val title = when {
                    canUpdate -> "Versão ${status.available} disponível"
                    installed -> "Instalar o VoWiFi (opcional)"
                    else -> "Instalar o componente"
                }
                SectionCard(title = title, icon = Icons.Filled.Download) {
                    Text(
                        text = when {
                            status.wifiReady -> "Atualiza o ramal, o VoLTE e o VoWiFi: cerca de 16 MB para baixar."
                            installed && !canUpdate -> "É uma reserva para o VoLTE: cerca de 9 MB para baixar e 22 MB no roteador."
                            else -> "São programas separados do painel: o ramal e o VoLTE. Cerca de 7 MB para baixar e 17 MB no roteador."
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    if (status.installError.isNotBlank()) {
                        PhoneAlertBanner(
                            title = "Erro na instalação",
                            body = status.installError,
                            containerColor = MaterialTheme.colorScheme.errorContainer,
                            contentColor = MaterialTheme.colorScheme.onErrorContainer,
                        )
                    }
                    Text(
                        text = "• As chamadas saem pela sua linha e podem ser cobradas conforme o seu plano.\n" +
                            "• Foi testado em poucas redes do Brasil. A operadora pode recusar a linha, e só números brasileiros comuns são aceitos.\n" +
                            "• Recurso experimental, sem garantia e sem vínculo com a operadora. O uso é por sua conta e risco.",
                        style = MaterialTheme.typography.bodySmall,
                    )
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = "Software livre sob licença GNU AGPL 3.0.",
                            style = MaterialTheme.typography.bodySmall,
                            modifier = Modifier.weight(1f),
                        )
                        if (status.sourceUrl.isNotBlank()) {
                            TextButton(
                                onClick = {
                                    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(status.sourceUrl))) }
                                },
                            ) { Text("Código-fonte") }
                        }
                    }
                    if (!installed || canUpdate) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Checkbox(
                                checked = accepted,
                                enabled = !installing,
                                onCheckedChange = { accepted = it },
                            )
                            Text(
                                text = "Li os avisos e aceito a licença",
                                style = MaterialTheme.typography.bodySmall,
                            )
                        }
                    }
                    if (installing) {
                        if (status.total > 0) {
                            LinearProgressIndicator(
                                progress = { (status.got.toFloat() / status.total.toFloat()).coerceIn(0f, 1f) },
                                modifier = Modifier.fillMaxWidth(),
                            )
                        } else {
                            LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                        }
                        Text(
                            text = "Baixando e conferindo: ${String.format(Locale.US, "%.1f", status.got / 1e6)} MB",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    } else if (!installed || canUpdate) {
                        Button(
                            onClick = { vm.installPhone("phone") },
                            enabled = !busy && accepted,
                            modifier = Modifier.fillMaxWidth(),
                        ) { Text(if (installed) "Atualizar" else "Baixar e instalar") }
                    }
                }
            }
        }

        // 3. Conta SIP para o telefone
        if (installed) {
            item {
                SectionCard(title = "Conta para o telefone", icon = Icons.Filled.VpnKey) {
                    Text(
                        text = "Use em um aplicativo SIP, como o Linphone, com o celular no Wi-Fi deste roteador. Quem tiver a senha pode fazer ligações pagas.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    state.phoneAccount?.let { acc ->
                        SelectionContainer {
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                PhoneCopyRow("Servidor", "${acc.server}:${acc.port}", context)
                                PhoneCopyRow("Transporte", acc.transport, context)
                                PhoneCopyRow("Usuário", acc.user, context)
                                PhoneCopyRow("Senha", acc.password, context)
                                PhoneCopyRow("Codecs (ordem)", acc.codecs.joinToString(", "), context)
                            }
                        }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(
                            onClick = {
                                if (state.phoneAccount != null) vm.hidePhoneAccount() else vm.loadPhoneAccount()
                            },
                            enabled = !busy,
                        ) { Text(if (state.phoneAccount != null) "Ocultar" else "Mostrar") }
                        TextButton(
                            onClick = { activeDialog = "password" },
                            enabled = !busy,
                        ) { Text("Gerar outra senha") }
                    }
                    Text(
                        text = "No Android, permita que o aplicativo SIP rode em segundo plano, ou ele não toca. No iPhone, ele só toca enquanto estiver aberto.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }

            // 4. Ajustes do ramal
            item {
                SectionCard(title = "Ajustes", icon = Icons.Filled.Settings) {
                    Text(
                        text = "Salvar reinicia a linha por alguns segundos e derruba uma chamada em andamento.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    OutlinedTextField(
                        value = userInput,
                        onValueChange = { userInput = it },
                        label = { Text("Usuário") },
                        supportingText = { Text("Letras sem acento, números, ponto ou hífen.") },
                        singleLine = true,
                        enabled = !busy,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = passInput,
                        onValueChange = { passInput = it },
                        label = { Text("Senha própria (opcional)") },
                        supportingText = { Text("De 12 a 64 caracteres. Vazio mantém a atual.") },
                        visualTransformation = PasswordVisualTransformation(),
                        singleLine = true,
                        enabled = !busy,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedTextField(
                            value = portInput,
                            onValueChange = { portInput = it.filter(Char::isDigit).take(5) },
                            label = { Text("Porta UDP") },
                            supportingText = { Text("Padrão: 5062") },
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            singleLine = true,
                            enabled = !busy,
                            modifier = Modifier.weight(1f),
                        )
                        OutlinedTextField(
                            value = areaInput,
                            onValueChange = { areaInput = it.filter(Char::isDigit).take(3) },
                            label = { Text("DDD") },
                            supportingText = { Text("Opcional") },
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            singleLine = true,
                            enabled = !busy,
                            modifier = Modifier.weight(1f),
                        )
                    }
                    OutlinedTextField(
                        value = maxInput,
                        onValueChange = { maxInput = it.filter(Char::isDigit).take(4) },
                        label = { Text("Duração máxima (minutos)") },
                        supportingText = { Text("De 1 a 600. A chamada é encerrada ao chegar nesse tempo.") },
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        singleLine = true,
                        enabled = !busy,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    if (!volte) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            NxHelpLabel(
                                text = "Desligar o VoLTE do modem com a linha registrada",
                                tip = "Evita que a operadora divida chamadas e SMS entre o VoWiFi e o VoLTE interno do modem.",
                                modifier = Modifier.weight(1f),
                            )
                            Switch(
                                checked = status.imsOff,
                                enabled = !busy,
                                onCheckedChange = { checked ->
                                    if (checked) activeDialog = "ims"
                                    else vm.configurePhone(imsOff = false, doneMessage = "Salvo.")
                                },
                            )
                        }
                        if (status.imsChanged) {
                            PhoneAlertBanner(
                                title = "VoLTE do modem alterado",
                                body = "O VoLTE do modem está desligado pelo painel.",
                                containerColor = MaterialTheme.colorScheme.tertiaryContainer,
                                contentColor = MaterialTheme.colorScheme.onTertiaryContainer,
                            )
                        }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            onClick = {
                                vm.configurePhone(
                                    user = if (userInput != status.user) userInput else null,
                                    password = passInput.ifBlank { null },
                                    port = if (portInput != status.port.toString()) portInput.toIntOrNull() else null,
                                    areaCode = if (areaInput != status.areaCode) areaInput else null,
                                    maxCallMinutes = if (maxInput != status.maxCallMinutes.toString()) maxInput.toIntOrNull() else null,
                                    doneMessage = "Salvo.",
                                )
                                passInput = ""
                            },
                            enabled = !busy && dirty,
                        ) { Text("Salvar") }
                        TextButton(
                            onClick = {
                                userInput = status.user
                                passInput = ""
                                portInput = status.port.toString()
                                areaInput = status.areaCode
                                maxInput = status.maxCallMinutes.toString()
                            },
                            enabled = !busy && dirty,
                        ) { Text("Desfazer") }
                    }
                }
            }

            // 5. Perfis conhecidos
            if (status.profiles.isNotEmpty()) {
                item {
                    SectionCard(title = "Perfis conhecidos", icon = Icons.Filled.SimCard) {
                        Text(
                            text = "Um perfil autorizado registra sozinho quando volta a ser usado.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        status.profiles.forEach { p ->
                            Surface(
                                shape = RoundedCornerShape(10.dp),
                                border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Column(
                                    modifier = Modifier.padding(10.dp),
                                    verticalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.SpaceBetween,
                                        modifier = Modifier.fillMaxWidth(),
                                    ) {
                                        Text(
                                            text = profileLabel(p) + if (p.active) " · em uso" else "",
                                            style = MaterialTheme.typography.bodySmall,
                                            fontWeight = FontWeight.Medium,
                                            modifier = Modifier.weight(1f),
                                        )
                                        StatusPill(
                                            text = if (p.state == "allowed") "Autorizado" else "Não autorizado",
                                            color = if (p.state == "allowed") sem.success else MaterialTheme.colorScheme.error,
                                        )
                                    }
                                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        TextButton(
                                            onClick = {
                                                val allow = p.state != "allowed"
                                                vm.approvePhoneProfile(
                                                    p.id,
                                                    allow,
                                                    if (allow) "Perfil autorizado." else "Perfil não autorizado.",
                                                )
                                            },
                                            enabled = !busy,
                                        ) { Text(if (p.state == "allowed") "Não autorizar" else "Autorizar") }
                                        TextButton(
                                            onClick = { vm.approvePhoneProfile(p.id, null, "Perfil esquecido.") },
                                            enabled = !busy,
                                            colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                                        ) { Text("Esquecer") }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // 6. Chamadas atendidas
            item {
                SectionCard(title = "Chamadas", icon = Icons.Filled.Call) {
                    Text(
                        text = "Só as que foram atendidas, desde que o painel ligou. Os números não são guardados.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    if (calls.isEmpty()) {
                        Text("Nenhuma chamada ainda.", style = MaterialTheme.typography.bodySmall)
                    } else {
                        calls.forEach { c ->
                            Surface(
                                shape = RoundedCornerShape(10.dp),
                                border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Column(
                                    modifier = Modifier.padding(10.dp),
                                    verticalArrangement = Arrangement.spacedBy(2.dp),
                                ) {
                                    Text(
                                        text = "${fmtStamp(c.at)} · ${if (c.incoming) "Recebida" else "Feita"} · ${fmtSpan(c.seconds.toLong())}",
                                        style = MaterialTheme.typography.bodySmall,
                                        fontWeight = FontWeight.Medium,
                                    )
                                    val codecs = if (c.carrierCodec.isNotBlank()) "${c.codec} / ${c.carrierCodec}" else c.codec
                                    Text(
                                        text = "Codec: ${codecs.ifBlank { "--" }} · Perda: ${c.lost?.toString() ?: "--"} · Fim: ${endedByLabel(c.endedBy)}",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            // 7. Registro de eventos
            item {
                SectionCard(title = "Registro", icon = Icons.Filled.History) {
                    Text(
                        text = "O que aconteceu desde que o painel ligou. Fica só na memória, sem números de telefone nem dados do chip.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        LOG_KINDS.forEach { (k, lbl) ->
                            FilterChip(
                                selected = logKind == k,
                                onClick = { logKind = k },
                                label = { Text(lbl) },
                            )
                        }
                    }
                    if (events.isEmpty()) {
                        Text("Nada por aqui ainda.", style = MaterialTheme.typography.bodySmall)
                    } else {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(max = 320.dp)
                                .verticalScroll(rememberScrollState()),
                        ) {
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                events.forEach { e ->
                                    val color = when (e.level) {
                                        "ok" -> sem.success
                                        "warn" -> sem.warning
                                        "error" -> MaterialTheme.colorScheme.error
                                        "debug" -> MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.65f)
                                        else -> MaterialTheme.colorScheme.onSurface
                                    }
                                    Column {
                                        Text(
                                            text = "${fmtStamp(e.at)} · ${e.text.ifBlank { e.raw }}" + if (e.count > 1) " (${e.count}x)" else "",
                                            style = MaterialTheme.typography.bodySmall,
                                            color = color,
                                        )
                                        if (technical && e.text.isNotBlank() && e.raw.isNotBlank()) {
                                            Text(
                                                text = e.raw,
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
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text("Detalhes técnicos", style = MaterialTheme.typography.bodySmall)
                        Switch(checked = technical, onCheckedChange = { technical = it })
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(
                            enabled = journal != null && journal.events.isNotEmpty(),
                            onClick = {
                                val text = (journal?.events ?: emptyList()).reversed().joinToString("\n") { e ->
                                    val rawPart = if (e.raw.isNotBlank() && e.text.isNotBlank()) " | ${e.raw}" else ""
                                    val cntPart = if (e.count > 1) " (x${e.count})" else ""
                                    "${fmtStamp(e.at)} [${e.kind}/${e.level}] ${e.text.ifBlank { e.raw }}$rawPart$cntPart"
                                }
                                copyToClipboard(context, "Registro Telefone", text)
                            },
                        ) { Text("Copiar registro") }
                        TextButton(
                            enabled = journal != null && journal.events.isNotEmpty(),
                            onClick = { vm.clearPhoneLog() },
                        ) { Text("Limpar") }
                    }
                }
            }

            // 8. Atalho para SMS na Comms
            item {
                SectionCard(title = "SMS", icon = Icons.Filled.Sms) {
                    Text(
                        text = "Os SMS do VoWiFi e do modem ficam juntos na aba Comms.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    FilledTonalButton(onClick = { vm.selectDestination(Destination.COMMS) }) {
                        Text("Abrir a Comms")
                    }
                }
            }

            // 9. Sobre / Licenças / Remover
            item {
                SectionCard(title = "Componente instalado: versão ${status.installed}", icon = Icons.Filled.Info) {
                    Text(
                        text = "O componente é software livre, sob a licença GNU AGPL 3.0.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (status.sourceUrl.isNotBlank()) {
                            OutlinedButton(
                                onClick = {
                                    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(status.sourceUrl))) }
                                },
                            ) { Text("Código-fonte") }
                        }
                        OutlinedButton(onClick = { vm.loadPhoneLicense() }) { Text("Licenças") }
                        TextButton(
                            onClick = {
                                purgeSms = false
                                activeDialog = "remove"
                            },
                            enabled = !busy && !installing,
                            colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                        ) { Text("Remover") }
                    }
                }
            }
        }
    }

    // --- Diálogos de Confirmação ---
    when (activeDialog) {
        "password" -> AlertDialog(
            onDismissRequest = { activeDialog = null },
            title = { Text("Gerar outra senha") },
            text = { Text("A linha reinicia, uma chamada em andamento cai, e os telefones configurados precisam da senha nova.") },
            dismissButton = { TextButton(onClick = { activeDialog = null }) { Text("Cancelar") } },
            confirmButton = {
                Button(onClick = {
                    activeDialog = null
                    vm.configurePhone(newPassword = true, doneMessage = "Salvo.", reloadAccountAfter = true)
                }) { Text("Gerar outra senha") }
            },
        )
        "mode" -> AlertDialog(
            onDismissRequest = { activeDialog = null },
            title = { Text(if (otherMode == "volte") "Usar o VoLTE?" else "Usar o VoWiFi?") },
            text = {
                Text(
                    if (otherMode == "volte") {
                        "A linha reinicia e uma chamada em andamento cai. O painel liga o VoLTE do modem enquanto a linha estiver ativa, e um telefone analógico ligado ao roteador pode tocar junto. Os dados do aplicativo não mudam."
                    } else {
                        "A linha reinicia e uma chamada em andamento cai. O VoLTE do modem volta a ficar como estava antes."
                    },
                )
            },
            dismissButton = { TextButton(onClick = { activeDialog = null }) { Text("Cancelar") } },
            confirmButton = {
                Button(onClick = {
                    activeDialog = null
                    vm.configurePhone(mode = otherMode, doneMessage = "Salvo.")
                }) { Text("Trocar") }
            },
        )
        "ims" -> AlertDialog(
            onDismissRequest = { activeDialog = null },
            title = { Text("Desligar o VoLTE do modem com a linha registrada") },
            text = {
                Text(
                    "O telefone analógico ligado ao roteador pode parar de fazer e receber chamadas, inclusive para o 190. A internet pode cair por instantes. O painel religa o VoLTE quando você desliga a linha, quando ela fica 10 minutos fora ou quando o painel é encerrado.",
                )
            },
            dismissButton = { TextButton(onClick = { activeDialog = null }) { Text("Cancelar") } },
            confirmButton = {
                Button(onClick = {
                    activeDialog = null
                    vm.configurePhone(imsOff = true, doneMessage = "Salvo.")
                }) { Text("Entendi, ativar") }
            },
        )
        "wifi" -> AlertDialog(
            onDismissRequest = { activeDialog = null },
            title = { Text("Instalar o VoWiFi (opcional)") },
            text = {
                Text(
                    "É uma reserva para o VoLTE: cerca de 9 MB para baixar e 22 MB no roteador. O caminho das chamadas não muda até você escolher.\n\n" +
                        "• A operadora precisa oferecer VoWiFi para esta linha.\n" +
                        "• Com a linha no VoWiFi, os SMS podem chegar por ele e aparecem na aba Comms junto com os do modem.\n" +
                        "• Software livre sob licença GNU AGPL 3.0.",
                )
            },
            dismissButton = { TextButton(onClick = { activeDialog = null }) { Text("Cancelar") } },
            confirmButton = {
                Button(onClick = {
                    activeDialog = null
                    vm.installPhone("vowifi")
                }) { Text("Aceitar e instalar") }
            },
        )
        "remove", "removeWifi" -> {
            val removingWifi = activeDialog == "removeWifi"
            AlertDialog(
                onDismissRequest = { activeDialog = null },
                title = { Text(if (removingWifi) "Remover o VoWiFi" else "Remover componente") },
                text = {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(
                            if (removingWifi) "Só os programas do VoWiFi são apagados. A linha por VoLTE continua."
                            else "A linha é desligada e todos os programas, inclusive o VoWiFi, são apagados do roteador.",
                        )
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Checkbox(checked = purgeSms, onCheckedChange = { purgeSms = it })
                            Text("Apagar também os SMS do VoWiFi", style = MaterialTheme.typography.bodySmall)
                        }
                    }
                },
                dismissButton = { TextButton(onClick = { activeDialog = null }) { Text("Cancelar") } },
                confirmButton = {
                    Button(
                        colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                        onClick = {
                            activeDialog = null
                            if (!removingWifi) accepted = false
                            vm.removePhone(part = if (removingWifi) "vowifi" else "phone", purge = purgeSms)
                        },
                    ) { Text("Remover") }
                },
            )
        }
    }

    state.phoneLicense?.let { lic ->
        AlertDialog(
            onDismissRequest = { vm.dismissPhoneLicense() },
            title = { Text("Licenças") },
            text = {
                Box(
                    modifier = Modifier
                        .heightIn(max = 380.dp)
                        .verticalScroll(rememberScrollState()),
                ) {
                    SelectionContainer {
                        Text(lic, style = MaterialTheme.typography.labelSmall, fontFamily = FontFamily.Monospace)
                    }
                }
            },
            confirmButton = { TextButton(onClick = { vm.dismissPhoneLicense() }) { Text("Fechar") } },
        )
    }
}

@Composable
private fun PhoneAlertBanner(
    title: String,
    body: String,
    containerColor: Color,
    contentColor: Color,
) {
    Surface(
        shape = RoundedCornerShape(10.dp),
        color = containerColor,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(modifier = Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.SemiBold, color = contentColor)
            Text(body, style = MaterialTheme.typography.bodySmall, color = contentColor)
        }
    }
}

@Composable
private fun PhoneKvRow(label: String, value: String) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(label, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.Medium)
    }
}

@Composable
private fun PhoneCopyRow(label: String, value: String, context: Context) {
    Surface(
        shape = RoundedCornerShape(8.dp),
        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = 10.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(label, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text(value, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
            }
            IconButton(onClick = { copyToClipboard(context, label, value) }) {
                Icon(Icons.Filled.ContentCopy, contentDescription = "Copiar $label")
            }
        }
    }
}
