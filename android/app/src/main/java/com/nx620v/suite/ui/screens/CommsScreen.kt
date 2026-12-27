package com.nx620v.suite.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Dialpad
import androidx.compose.material.icons.filled.SimCard
import androidx.compose.material.icons.filled.Sms
import androidx.compose.material3.Button
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.PrimaryTabRow
import androidx.compose.material3.Tab
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.SectionCard

@Composable
fun CommsScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    var tab by remember { mutableIntStateOf(0) }
    var smsNumber by remember { mutableStateOf("") }
    var smsBody by remember { mutableStateOf("") }
    var ussdCode by remember { mutableStateOf("*846#") }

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
                        SectionCard(title = "Send SMS", icon = Icons.Filled.Sms) {
                            OutlinedTextField(
                                value = smsNumber,
                                onValueChange = { smsNumber = it },
                                label = { Text("Destination Number") },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Phone),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = smsBody,
                                onValueChange = { smsBody = it },
                                label = { Text("Message") },
                                minLines = 2,
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Button(
                                onClick = { vm.sendSms(smsNumber, smsBody) },
                                enabled = !state.busy && smsNumber.isNotBlank() && smsBody.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Send SMS") }
                        }
                    }
                    item {
                        SectionCard(title = "Messages", icon = Icons.Filled.Sms) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                FilledTonalButton(onClick = { vm.readSms(0) }, enabled = !state.busy) { Text("Inbox") }
                                OutlinedButton(onClick = { vm.readSms(1) }, enabled = !state.busy) { Text("Outbox") }
                            }
                            if (state.smsOutput.isNotBlank()) {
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
                        SectionCard(title = "USSD Dialer", icon = Icons.Filled.Dialpad) {
                            OutlinedTextField(
                                value = ussdCode,
                                onValueChange = { ussdCode = it },
                                label = { Text("USSD Code") },
                                singleLine = true,
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Button(
                                onClick = { vm.sendUssd(ussdCode) },
                                enabled = !state.busy && ussdCode.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Send USSD") }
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
                        SectionCard(title = "SIM & Modem Identity", icon = Icons.Filled.SimCard) {
                            FilledTonalButton(onClick = { vm.loadSimInfo() }, enabled = !state.busy) { Text("Refresh SIM") }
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
}
