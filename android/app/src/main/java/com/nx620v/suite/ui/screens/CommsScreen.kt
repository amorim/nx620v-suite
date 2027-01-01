package com.nx620v.suite.ui.screens

import androidx.compose.foundation.BorderStroke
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
import androidx.compose.material.icons.filled.Dialpad
import androidx.compose.material.icons.filled.SimCard
import androidx.compose.material.icons.filled.Sms
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.PrimaryTabRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Tab
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.SmsSendResult
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.LocalNxSemanticColors

private fun smsResultText(r: SmsSendResult): String {
    val main = when ("${r.via}_${r.state}") {
        "modem_sent" -> "O modem informou que o SMS foi enviado."
        "modem_failed" -> "O modem informou que o SMS não foi enviado."
        "modem_unknown" -> "O modem não confirmou o envio. Veja a caixa de saída antes de tentar de novo."
        "vowifi_sent" -> "A operadora aceitou o SMS, mas ainda não confirmou a entrega. Confira depois na caixa de saída."
        "vowifi_delivered" -> "A operadora confirmou a entrega do SMS."
        "vowifi_failed" -> "A operadora avisou que não entregou o SMS. Os próximos automáticos vão pelo modem."
        "vowifi_unknown" -> "A operadora não confirmou o SMS pelo VoWiFi. Ele pode ter saído ou não, então nada foi reenviado. Os próximos automáticos vão pelo modem."
        else -> "SMS (${r.via}): ${r.state}"
    }
    val note = when (r.note) {
        "unavailable" -> " O VoWiFi não estava disponível."
        "doubt" -> " O último SMS pelo VoWiFi não foi entregue ou ficou sem confirmação."
        "fallback_4g" -> " Enviado com alternância temporária para 4G (5G SA restaurado)."
        else -> ""
    }
    return main + note
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun CommsScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val sem = LocalNxSemanticColors.current
    var tab by remember { mutableIntStateOf(0) }
    var smsNumber by remember { mutableStateOf("") }
    var smsBody by remember { mutableStateOf("") }
    var smsVia by remember { mutableStateOf("auto") }
    var showResendDialog by remember { mutableStateOf(false) }
    var ussdCode by remember { mutableStateOf("*846#") }

    val phoneInstalled = state.phoneStatus.installed.isNotBlank()
    val result = state.smsSendResult

    LaunchedEffect(result) {
        if (result != null && (result.state == "sent" || result.state == "delivered")) {
            smsBody = ""
        }
    }

    Column(modifier = Modifier.fillMaxSize()) {
        PrimaryTabRow(selectedTabIndex = tab) {
            Tab(selected = tab == 0, onClick = { tab = 0 }, text = { Text("SMS") })
            Tab(selected = tab == 1, onClick = { tab = 1 }, text = { Text("USSD") })
            Tab(selected = tab == 2, onClick = { tab = 2; vm.loadSimInfo() }, text = { Text("SIM") })
        }

        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            when (tab) {
                0 -> {
                    item {
                        SectionCard(title = "Enviar SMS", icon = Icons.Filled.Sms) {
                            OutlinedTextField(
                                value = smsNumber,
                                onValueChange = { smsNumber = it },
                                label = { Text("Número") },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Phone),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = smsBody,
                                onValueChange = { smsBody = it },
                                label = { Text("Mensagem") },
                                minLines = 2,
                                modifier = Modifier.fillMaxWidth(),
                            )
                            if (phoneInstalled) {
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    listOf("auto" to "Automático", "modem" to "Modem", "vowifi" to "VoWiFi").forEach { (k, lbl) ->
                                        FilterChip(
                                            selected = smsVia == k,
                                            onClick = { smsVia = k },
                                            label = { Text(lbl) },
                                        )
                                    }
                                }
                                Text(
                                    text = when (smsVia) {
                                        "modem" -> "Envia sempre pela rede móvel."
                                        "vowifi" -> "Só envia pelo VoWiFi. Se a linha não estiver pronta, nada é enviado."
                                        else -> "Usa o VoWiFi com a linha registrada e celulares do Brasil. Nos outros casos, usa o modem."
                                    },
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            Button(
                                onClick = { vm.sendSms(smsNumber, smsBody, if (phoneInstalled) smsVia else "modem") },
                                enabled = !state.busy && smsNumber.isNotBlank() && smsBody.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Enviar SMS") }

                            if (result != null) {
                                val (bg, fg) = when {
                                    result.state == "failed" -> MaterialTheme.colorScheme.errorContainer to MaterialTheme.colorScheme.onErrorContainer
                                    result.state == "unknown" -> MaterialTheme.colorScheme.tertiaryContainer to MaterialTheme.colorScheme.onTertiaryContainer
                                    else -> MaterialTheme.colorScheme.secondaryContainer to MaterialTheme.colorScheme.onSecondaryContainer
                                }
                                Surface(
                                    shape = RoundedCornerShape(10.dp),
                                    color = bg,
                                    modifier = Modifier.fillMaxWidth(),
                                ) {
                                    Column(modifier = Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                        Text(smsResultText(result), style = MaterialTheme.typography.bodySmall, color = fg)
                                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                            if (result.via == "vowifi" && (result.state == "unknown" || result.state == "failed")) {
                                                OutlinedButton(
                                                    onClick = {
                                                        if (result.state == "failed") vm.sendSms(smsNumber, smsBody, "modem")
                                                        else showResendDialog = true
                                                    },
                                                    enabled = !state.busy,
                                                ) { Text("Reenviar pelo modem") }
                                            }
                                            TextButton(onClick = { vm.clearSmsSendResult() }) { Text("Fechar") }
                                        }
                                    }
                                }
                            }
                        }
                    }
                    item {
                        SectionCard(title = "Mensagens", icon = Icons.Filled.Sms) {
                            val inbox = state.smsInbox
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                if (inbox?.box == 0) {
                                    Button(onClick = { vm.readSms(0) }, enabled = !state.busy) { Text("Inbox") }
                                } else {
                                    FilledTonalButton(onClick = { vm.readSms(0) }, enabled = !state.busy) { Text("Inbox") }
                                }
                                if (inbox?.box == 1) {
                                    Button(onClick = { vm.readSms(1) }, enabled = !state.busy) { Text("Outbox") }
                                } else {
                                    OutlinedButton(onClick = { vm.readSms(1) }, enabled = !state.busy) { Text("Outbox") }
                                }
                            }

                            if (inbox != null) {
                                listOf("modem" to inbox.modemSource, "vowifi" to inbox.vowifiSource)
                                    .filter { it.second == "error" }
                                    .forEach { (src, _) ->
                                        Surface(
                                            shape = RoundedCornerShape(10.dp),
                                            color = MaterialTheme.colorScheme.tertiaryContainer,
                                            modifier = Modifier.fillMaxWidth(),
                                        ) {
                                            Text(
                                                text = "Não consegui ler os SMS de: ${if (src == "modem") "Modem" else "VoWiFi"}. A lista pode estar incompleta.",
                                                style = MaterialTheme.typography.bodySmall,
                                                color = MaterialTheme.colorScheme.onTertiaryContainer,
                                                modifier = Modifier.padding(10.dp),
                                            )
                                        }
                                    }

                                if (inbox.messages.isEmpty()) {
                                    Text("Nenhum SMS.", style = MaterialTheme.typography.bodySmall)
                                } else {
                                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                        inbox.messages.forEach { m ->
                                            Surface(
                                                shape = RoundedCornerShape(10.dp),
                                                border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
                                                modifier = Modifier.fillMaxWidth(),
                                            ) {
                                                Column(
                                                    modifier = Modifier.padding(10.dp),
                                                    verticalArrangement = Arrangement.spacedBy(4.dp),
                                                ) {
                                                    FlowRow(
                                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                                        verticalArrangement = Arrangement.spacedBy(4.dp),
                                                    ) {
                                                        Text(
                                                            text = "${m.peer.ifBlank { "—" }} · ${m.time}",
                                                            style = MaterialTheme.typography.labelSmall,
                                                            fontWeight = FontWeight.SemiBold,
                                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                                        )
                                                        m.via.forEach { v ->
                                                            StatusPill(
                                                                text = if (v == "vowifi") "VoWiFi" else "Modem",
                                                                color = if (v == "vowifi") MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                                                            )
                                                        }
                                                        if (m.unconfirmed) {
                                                            StatusPill(text = "Sem confirmação", color = sem.warning)
                                                        }
                                                        if (m.delivery.isNotBlank()) {
                                                            StatusPill(
                                                                text = if (m.delivery == "failed") "Não entregue" else "Entregue",
                                                                color = if (m.delivery == "failed") MaterialTheme.colorScheme.error else sem.success,
                                                            )
                                                        }
                                                    }
                                                    SelectionContainer {
                                                        Text(
                                                            text = m.text,
                                                            style = MaterialTheme.typography.bodySmall,
                                                        )
                                                    }
                                                }
                                            }
                                        }
                                    }
                                }
                            } else if (state.smsOutput.isNotBlank()) {
                                SelectionContainer {
                                    Text(
                                        text = state.smsOutput,
                                        style = MaterialTheme.typography.bodySmall,
                                        fontFamily = FontFamily.Monospace,
                                    )
                                }
                            }
                        }
                    }
                }
                1 -> {
                    item {
                        SectionCard(title = "Discador USSD", icon = Icons.Filled.Dialpad) {
                            OutlinedTextField(
                                value = ussdCode,
                                onValueChange = { ussdCode = it },
                                label = { Text("Código USSD") },
                                singleLine = true,
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Button(
                                onClick = { vm.sendUssd(ussdCode) },
                                enabled = !state.busy && ussdCode.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Enviar USSD") }
                            if (state.ussdOutput.isNotBlank()) {
                                SelectionContainer {
                                    Text(
                                        text = state.ussdOutput,
                                        style = MaterialTheme.typography.bodySmall,
                                        fontFamily = FontFamily.Monospace,
                                    )
                                }
                            }
                        }
                    }
                }
                2 -> {
                    item {
                        SectionCard(title = "Identidade SIM & Modem", icon = Icons.Filled.SimCard) {
                            FilledTonalButton(onClick = { vm.loadSimInfo() }, enabled = !state.busy) { Text("Atualizar SIM") }
                            val sim = state.simInfo
                            if (sim != null) {
                                SelectionContainer {
                                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text("CPIN: ${sim.cpin}", fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
                                        Text("ICCID: ${sim.iccid}", fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
                                        Text("IMSI: ${sim.imsi}", fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
                                        Text("IMEI: ${sim.imei}", fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
                                        if (sim.mobileCli.isNotBlank()) {
                                            Text(sim.mobileCli, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.labelSmall)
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

    if (showResendDialog) {
        AlertDialog(
            onDismissRequest = { showResendDialog = false },
            title = { Text("Reenviar pelo modem") },
            text = { Text("Se o primeiro SMS saiu, a pessoa vai receber duas vezes, e a operadora pode cobrar os dois.") },
            dismissButton = { TextButton(onClick = { showResendDialog = false }) { Text("Cancelar") } },
            confirmButton = {
                Button(onClick = {
                    showResendDialog = false
                    vm.sendSms(smsNumber, smsBody, "modem")
                }) { Text("Reenviar") }
            },
        )
    }
}
