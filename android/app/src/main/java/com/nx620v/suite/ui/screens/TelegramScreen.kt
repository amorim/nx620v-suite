package com.nx620v.suite.ui.screens

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.widget.Toast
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
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.Link
import androidx.compose.material.icons.filled.Notifications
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
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.NxHelpLabel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.LocalNxSemanticColors
import kotlinx.coroutines.delay

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun TelegramScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val context = LocalContext.current
    val sem = LocalNxSemanticColors.current
    val status = state.telegramStatus
    val busy = state.telegramBusy
    val pairing = status.pairing

    var tokenInput by remember { mutableStateOf("") }
    var tempInput by remember(status.tempMax) { mutableStateOf(status.tempMax.toInt().toString()) }
    var confirmUnlink by remember { mutableStateOf(false) }
    var deadlineMs by remember(pairing?.link) { mutableLongStateOf(if (pairing != null) System.currentTimeMillis() + 600_000L else 0L) }
    var leftSec by remember { mutableLongStateOf(0L) }

    LaunchedEffect(pairing != null) {
        while (true) {
            delay(if (pairing != null) 2000L else 5000L)
            vm.refreshTelegram(silent = true)
        }
    }

    LaunchedEffect(deadlineMs) {
        if (deadlineMs <= 0L) {
            leftSec = 0L
            return@LaunchedEffect
        }
        while (true) {
            val rem = ((deadlineMs - System.currentTimeMillis()) / 1000L).coerceAtLeast(0L)
            leftSec = rem
            if (rem == 0L) break
            delay(1000L)
        }
    }

    val (chipText, chipColor) = when {
        !status.configured -> "Não vinculado" to MaterialTheme.colorScheme.onSurfaceVariant
        status.busy -> "Mudança de rede em andamento" to sem.warning
        !status.running -> "Desligado" to MaterialTheme.colorScheme.onSurfaceVariant
        status.online -> "Conectado" to sem.success
        else -> "Sem conexão" to MaterialTheme.colorScheme.error
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // 1. Status e Controles Principais
        item {
            SectionCard(
                title = "Bot do Telegram",
                icon = Icons.AutoMirrored.Filled.Send,
                trailing = { StatusPill(text = chipText, color = chipColor) },
            ) {
                Text(
                    text = "Consulte e controle o NX620v pelo Telegram, de qualquer lugar. O roteador só faz conexões de saída: nenhuma porta é aberta para a internet.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                if (status.error.isNotBlank()) {
                    Surface(
                        shape = RoundedCornerShape(10.dp),
                        color = MaterialTheme.colorScheme.errorContainer,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(
                            text = status.error,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onErrorContainer,
                            modifier = Modifier.padding(10.dp),
                        )
                    }
                }
                if (status.configured && pairing == null) {
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            text = "Bot: ${if (status.botUsername.isNotBlank()) "@${status.botUsername}" else "--"}",
                            style = MaterialTheme.typography.bodySmall,
                            fontWeight = FontWeight.Medium,
                        )
                        Text(
                            text = "Dono: ${status.ownerName.ifBlank { "--" }}",
                            style = MaterialTheme.typography.bodySmall,
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        NxHelpLabel(
                            text = "Bot ligado",
                            tip = "Ativa ou pausa o bot do Telegram rodando dentro do painel.",
                            modifier = Modifier.weight(1f),
                        )
                        Switch(
                            checked = status.enabled,
                            enabled = !busy,
                            onCheckedChange = { vm.configureTelegram(enabled = it) },
                        )
                    }
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text("Idioma do bot:", style = MaterialTheme.typography.bodySmall)
                        FilterChip(
                            selected = status.lang == "pt",
                            onClick = { if (status.lang != "pt") vm.configureTelegram(lang = "pt") },
                            enabled = !busy,
                            label = { Text("Português") },
                        )
                        FilterChip(
                            selected = status.lang == "en",
                            onClick = { if (status.lang != "en") vm.configureTelegram(lang = "en") },
                            enabled = !busy,
                            label = { Text("English") },
                        )
                    }
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(
                            onClick = { vm.testTelegram() },
                            enabled = !busy,
                        ) { Text("Enviar teste") }
                        if (status.botUsername.isNotBlank()) {
                            TextButton(
                                onClick = {
                                    runCatching {
                                        context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse("https://t.me/${status.botUsername}")))
                                    }
                                },
                            ) { Text("Abrir @${status.botUsername}") }
                        }
                    }
                    Text(
                        text = "Trocas de eSIM, modo e bandas pedem confirmação e voltam sozinhas se a internet não retornar em 4 minutos.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                Surface(
                    shape = RoundedCornerShape(10.dp),
                    color = MaterialTheme.colorScheme.tertiaryContainer,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(
                        text = "Quem entrar na sua conta do Telegram também controla o roteador. Ative a verificação em duas etapas no Telegram. As conversas com bots passam pelos servidores do Telegram sem criptografia de ponta a ponta.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onTertiaryContainer,
                        modifier = Modifier.padding(10.dp),
                    )
                }
            }
        }

        // 2. Importar nx-bot legado
        if (status.importable && pairing == null) {
            item {
                SectionCard(title = "Você já tem o nx-bot separado neste roteador", icon = Icons.Filled.Download) {
                    Text(
                        text = "Dá para trazer o vínculo e os avisos para cá. O programa separado será desligado e não ligará mais.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Button(onClick = { vm.importTelegram() }, enabled = !busy) { Text("Importar") }
                }
            }
        }

        // 3. Pareamento em andamento
        if (pairing != null) {
            item {
                SectionCard(title = "Abra o bot no seu celular", icon = Icons.Filled.Link) {
                    Text(
                        text = "Toque no botão abaixo e aperte Iniciar no Telegram. Quem fizer isso primeiro vira o dono: não mostre este código a ninguém.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        SelectionContainer(modifier = Modifier.weight(1f)) {
                            Text(
                                text = "Código: ${pairing.code}",
                                style = MaterialTheme.typography.bodyMedium,
                                fontFamily = FontFamily.Monospace,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                        IconButton(onClick = {
                            val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                            cm?.setPrimaryClip(ClipData.newPlainText("Código Telegram", pairing.code))
                            Toast.makeText(context, "Código copiado.", Toast.LENGTH_SHORT).show()
                        }) {
                            Icon(Icons.Filled.ContentCopy, contentDescription = "Copiar código")
                        }
                    }
                    Text(
                        text = "Esperando você tocar em Iniciar. Restam ${leftSec / 60}:${(leftSec % 60).toString().padStart(2, '0')}.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            onClick = {
                                runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(pairing.link))) }
                            },
                        ) { Text("Abrir no Telegram") }
                        TextButton(onClick = { vm.cancelTelegramPairing() }, enabled = !busy) { Text("Cancelar") }
                    }
                }
            }
        }

        // 4. Vincular novo bot
        if (!status.configured && pairing == null) {
            item {
                SectionCard(title = "Vincular o bot", icon = Icons.Filled.Link) {
                    Text(
                        text = "1. No Telegram, abra o @BotFather e envie /newbot. Escolha um nome e um usuário que termine em bot.",
                        style = MaterialTheme.typography.bodySmall,
                    )
                    FilledTonalButton(
                        onClick = {
                            runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse("https://t.me/BotFather"))) }
                        },
                    ) { Text("Abrir o @BotFather") }
                    Text(
                        text = "2. Cole aqui o token que ele enviar. O token fica só no roteador e não aparece mais nesta tela.",
                        style = MaterialTheme.typography.bodySmall,
                    )
                    OutlinedTextField(
                        value = tokenInput,
                        onValueChange = { tokenInput = it },
                        label = { Text("Token do bot") },
                        visualTransformation = PasswordVisualTransformation(),
                        singleLine = true,
                        enabled = !busy,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Button(
                        onClick = {
                            val tok = tokenInput.trim()
                            if (tok.isNotEmpty()) {
                                vm.setupTelegram(tok)
                                tokenInput = ""
                            }
                        },
                        enabled = !busy && tokenInput.isNotBlank(),
                        modifier = Modifier.fillMaxWidth(),
                    ) { Text("Continuar") }
                }
            }
        }

        // 5. Avisos e SMS no bot
        if (status.configured && pairing == null) {
            item {
                SectionCard(title = "Avisos", icon = Icons.Filled.Notifications) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        NxHelpLabel(
                            text = "Internet, reinício e temperatura",
                            tip = "Envia avisos automáticos quando a conexão cai/volta, após reinício ou acima da temperatura limite.",
                            modifier = Modifier.weight(1f),
                        )
                        Switch(
                            checked = status.alerts,
                            enabled = !busy,
                            onCheckedChange = { vm.configureTelegram(alerts = it) },
                        )
                    }
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        OutlinedTextField(
                            value = tempInput,
                            onValueChange = { tempInput = it.filter { c -> c.isDigit() || c == '.' || c == ',' }.take(5) },
                            label = { Text("Avisar acima de (°C)") },
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                            singleLine = true,
                            enabled = !busy && status.alerts,
                            modifier = Modifier.weight(1f),
                        )
                        OutlinedButton(
                            enabled = !busy && status.alerts && tempInput.replace(',', '.').toDoubleOrNull()?.let { it != status.tempMax } == true,
                            onClick = {
                                tempInput.replace(',', '.').toDoubleOrNull()?.let { v ->
                                    vm.configureTelegram(tempMax = v)
                                }
                            },
                        ) { Text("Salvar") }
                    }

                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        NxHelpLabel(
                            text = "Avisar quando chegar SMS",
                            tip = "Notifica no Telegram quando um novo SMS chega pelo modem ou pelo VoWiFi.",
                            modifier = Modifier.weight(1f),
                        )
                        Switch(
                            checked = status.smsAlert,
                            enabled = !busy,
                            onCheckedChange = { vm.configureTelegram(smsAlert = it) },
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        NxHelpLabel(
                            text = "Enviar a mensagem completa no aviso",
                            tip = "Inclui remetente e texto completo do SMS direto na notificação do Telegram (padrão envia só o aviso).",
                            modifier = Modifier.weight(1f),
                        )
                        Switch(
                            checked = status.smsAlert && status.smsPush,
                            enabled = !busy && status.smsAlert,
                            onCheckedChange = { vm.configureTelegram(smsPush = it) },
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        NxHelpLabel(
                            text = "Permitir ler a caixa de SMS com /sms",
                            tip = "Libera o comando /sms no chat do bot para ler mensagens recebidas.",
                            modifier = Modifier.weight(1f),
                        )
                        Switch(
                            checked = status.smsText,
                            enabled = !busy,
                            onCheckedChange = { vm.configureTelegram(smsText = it) },
                        )
                    }
                    Text(
                        text = "Os SMS passam pelos servidores do Telegram, inclusive códigos de banco e de login.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )

                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    Text(
                        text = "Troca o dono ou a conta do Telegram com o mesmo bot. Até concluir, o bot atual fica parado.",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(onClick = { vm.setupTelegram("") }, enabled = !busy) { Text("Vincular de novo") }
                        TextButton(
                            onClick = { confirmUnlink = true },
                            enabled = !busy,
                            colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
                        ) { Text("Desvincular") }
                    }
                }
            }
        }
    }

    if (confirmUnlink) {
        AlertDialog(
            onDismissRequest = { confirmUnlink = false },
            title = { Text("Desvincular") },
            text = { Text("Apagar do roteador o token e o vínculo? Para usar de novo, será preciso colar o token outra vez.") },
            dismissButton = { TextButton(onClick = { confirmUnlink = false }) { Text("Cancelar") } },
            confirmButton = {
                Button(
                    colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                    onClick = {
                        confirmUnlink = false
                        vm.unlinkTelegram()
                    },
                ) { Text("Desvincular") }
            },
        )
    }
}
