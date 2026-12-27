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
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Code
import androidx.compose.material.icons.filled.Description
import androidx.compose.material.icons.filled.Storage
import androidx.compose.material.icons.filled.Terminal
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.PrimaryTabRow
import androidx.compose.material3.Surface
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
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.EngineeringRepository
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.SectionCard

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun EngineeringScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    var tab by remember { mutableIntStateOf(0) }
    var atCmd by remember { mutableStateOf("AT+ECELL") }
    var shellCmd by remember { mutableStateOf("uname -a; uptime") }
    var logSource by remember { mutableStateOf("dmesg") }
    var logFilter by remember { mutableStateOf("") }
    var dmOid by remember { mutableStateOf("DEV2_DEV_INFO") }
    var dmOp by remember { mutableStateOf("go") }
    var dmStack by remember { mutableStateOf("0,0,0,0,0,0") }
    var dmKv by remember { mutableStateOf("") }

    Column(modifier = Modifier.fillMaxSize()) {
        PrimaryTabRow(selectedTabIndex = tab) {
            Tab(selected = tab == 0, onClick = { tab = 0 }, text = { Text("AT") })
            Tab(selected = tab == 1, onClick = { tab = 1 }, text = { Text("SSH") })
            Tab(selected = tab == 2, onClick = { tab = 2 }, text = { Text("Logs") })
            Tab(selected = tab == 3, onClick = { tab = 3 }, text = { Text("TR-181") })
        }

        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            when (tab) {
                0 -> {
                    item {
                        SectionCard(title = "AT Console", icon = Icons.Filled.Code) {
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                EngineeringRepository.SAFE_AT_PRESETS.forEach { preset ->
                                    AssistChip(
                                        onClick = {
                                            atCmd = preset
                                            vm.sendAtCommand(preset)
                                        },
                                        enabled = !state.busy,
                                        label = { Text(preset, style = MaterialTheme.typography.labelSmall) },
                                    )
                                }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedTextField(
                                    value = atCmd,
                                    onValueChange = { atCmd = it },
                                    label = { Text("AT Command") },
                                    singleLine = true,
                                    modifier = Modifier.weight(1f),
                                )
                                Button(
                                    onClick = { vm.sendAtCommand(atCmd) },
                                    enabled = !state.busy && atCmd.isNotBlank(),
                                ) { Text("Send") }
                            }
                            TerminalOutputBox(state.atOutput.ifBlank { "AT responses appear here." })
                        }
                    }
                }
                1 -> {
                    item {
                        SectionCard(title = "Root SSH Shell", icon = Icons.Filled.Terminal) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedTextField(
                                    value = shellCmd,
                                    onValueChange = { shellCmd = it },
                                    label = { Text("Shell Command") },
                                    singleLine = true,
                                    modifier = Modifier.weight(1f),
                                )
                                Button(
                                    onClick = { vm.runShellCommand(shellCmd) },
                                    enabled = !state.busy && shellCmd.isNotBlank(),
                                ) { Text("Run") }
                            }
                            TerminalOutputBox(state.shellOutput.ifBlank { "Shell output appears here." })
                        }
                    }
                }
                2 -> {
                    item {
                        SectionCard(title = "Router Logs", icon = Icons.Filled.Description) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                listOf("dmesg", "logread", "ubus").forEach { src ->
                                    FilterChip(selected = logSource == src, onClick = { logSource = src }, label = { Text(src) })
                                }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedTextField(
                                    value = logFilter,
                                    onValueChange = { logFilter = it },
                                    label = { Text("Regex Filter (optional)") },
                                    singleLine = true,
                                    modifier = Modifier.weight(1f),
                                )
                                Button(
                                    onClick = { vm.fetchLogs(logSource, logFilter) },
                                    enabled = !state.busy,
                                ) { Text("Load") }
                            }
                            TerminalOutputBox(state.logsOutput.ifBlank { "Tap Load to fetch logs." })
                        }
                    }
                }
                3 -> {
                    item {
                        SectionCard(title = "TR-181 DM Runner", icon = Icons.Filled.Storage) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                listOf("go", "gl", "so").forEach { op ->
                                    FilterChip(selected = dmOp == op, onClick = { dmOp = op }, label = { Text(op) })
                                }
                            }
                            OutlinedTextField(
                                value = dmOid,
                                onValueChange = { dmOid = it },
                                label = { Text("OID") },
                                singleLine = true,
                                modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = dmStack,
                                onValueChange = { dmStack = it },
                                label = { Text("Stack") },
                                singleLine = true,
                                modifier = Modifier.fillMaxWidth(),
                            )
                            if (dmOp == "so") {
                                OutlinedTextField(
                                    value = dmKv,
                                    onValueChange = { dmKv = it },
                                    label = { Text("Fields (key=value per line)") },
                                    minLines = 2,
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            }
                            Button(
                                onClick = { vm.runTr181(dmOid, dmOp, dmStack, dmKv) },
                                enabled = !state.busy && dmOid.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Execute DM") }
                            TerminalOutputBox(state.tr181Output.ifBlank { "TR-181 JSON response appears here." })
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun TerminalOutputBox(text: String) {
    Surface(
        color = MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.5f),
        shape = MaterialTheme.shapes.medium,
        modifier = Modifier.fillMaxWidth(),
    ) {
        SelectionContainer {
            Text(
                text = text,
                fontFamily = FontFamily.Monospace,
                style = MaterialTheme.typography.labelSmall,
                modifier = Modifier.padding(12.dp),
            )
        }
    }
}
