package com.nx620v.suite.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Code
import androidx.compose.material.icons.filled.Description
import androidx.compose.material.icons.filled.ExpandLess
import androidx.compose.material.icons.filled.ExpandMore
import androidx.compose.material.icons.filled.Storage
import androidx.compose.material.icons.filled.Terminal
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.CommandCatalogEntry
import com.nx620v.suite.data.CommandCatalogs
import com.nx620v.suite.data.UiCatalogs
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.DangerConfirmDialog
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.SignalPoor

private val AT_CATEGORY_FILTERS = listOf(
    "" to "Todos",
    "RF" to "RF",
    "5G" to "5G",
    "SBP" to "SBP",
    "Lock" to "Lock",
    "Rede" to "Rede",
    "PDN" to "PDN",
    "SIM" to "SIM",
    "IMS" to "IMS",
    "PERIGO" to "Críticos",
)

private val SSH_CATEGORY_FILTERS = listOf(
    "" to "Todos",
    "Wi-Fi" to "Wi-Fi",
    "iwpriv" to "iwpriv",
    "mobile_cli" to "mobile_cli",
    "SoC" to "SoC",
    "ubus" to "ubus",
    "HWNAT" to "HWNAT",
    "mipc" to "mipc",
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun EngineeringScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    var tab by remember { mutableIntStateOf(0) }
    var atCmd by remember { mutableStateOf("AT+ECELL") }
    var atCatFilter by remember { mutableStateOf("") }
    var shellCmd by remember { mutableStateOf("uname -a; uptime") }
    var sshCatFilter by remember { mutableStateOf("") }
    var logSource by remember { mutableStateOf("dmesg") }
    var logFilter by remember { mutableStateOf("") }
    var dmOid by remember { mutableStateOf("DEV2_DEV_INFO") }
    var dmOp by remember { mutableStateOf("go") }
    var dmStack by remember { mutableStateOf("0,0,0,0,0,0") }
    var dmKv by remember { mutableStateOf("") }
    var esbpFlag by remember { mutableStateOf("SBP_UE_CAP_SRS_TXPORTSWITCH") }
    var esbpVal by remember { mutableStateOf("1") }

    var pendingDangerAction by remember { mutableStateOf<Pair<String, () -> Unit>?>(null) }

    pendingDangerAction?.let { (cmdLabel, onExecute) ->
        DangerConfirmDialog(
            title = "Confirmar comando crítico",
            message = "Este comando pode derrubar a conexão, reiniciar o modem/roteador ou gravar em NVRAM:\n\n$cmdLabel",
            confirmLabel = "Executar mesmo assim",
            onDismiss = { pendingDangerAction = null },
            onConfirm = {
                pendingDangerAction = null
                onExecute()
            },
        )
    }

    fun dispatchAt(cmd: String) {
        if (CommandCatalogs.isDangerous(cmd, CommandCatalogs.AT_CATALOG)) {
            pendingDangerAction = cmd to { vm.sendAtCommand(cmd) }
        } else {
            vm.sendAtCommand(cmd)
        }
    }

    fun dispatchShell(cmd: String) {
        if (CommandCatalogs.isDangerous(cmd, CommandCatalogs.SSH_CATALOG)) {
            pendingDangerAction = cmd to { vm.runShellCommand(cmd) }
        } else {
            vm.runShellCommand(cmd)
        }
    }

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
                        SectionCard(
                            title = "Console AT (${CommandCatalogs.AT_CATALOG.size} comandos)",
                            icon = Icons.Filled.Code,
                        ) {
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                UiCatalogs.SAFE_AT_PRESETS.forEach { preset ->
                                    AssistChip(
                                        onClick = {
                                            atCmd = preset
                                            dispatchAt(preset)
                                        },
                                        enabled = !state.busy,
                                        label = { Text(preset, style = MaterialTheme.typography.labelSmall) },
                                    )
                                }
                            }
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                AT_CATEGORY_FILTERS.forEach { (prefix, label) ->
                                    FilterChip(
                                        selected = atCatFilter == prefix,
                                        onClick = { atCatFilter = prefix },
                                        label = { Text(label, style = MaterialTheme.typography.labelSmall) },
                                    )
                                }
                            }
                            CatalogAutocompleteInput(
                                value = atCmd,
                                onValueChange = { atCmd = it },
                                label = "Comando AT (digite ou abra o catálogo completo)",
                                catalog = CommandCatalogs.AT_CATALOG,
                                categoryPrefix = atCatFilter.ifBlank { null },
                                actionLabel = "Enviar",
                                actionEnabled = !state.busy && atCmd.isNotBlank(),
                                onAction = { dispatchAt(atCmd) },
                            )
                            TerminalOutputBox(state.atOutput.ifBlank { "Respostas AT aparecem aqui." })
                        }
                    }
                }
                1 -> {
                    item {
                        SectionCard(
                            title = "Root SSH Shell (${CommandCatalogs.SSH_CATALOG.size} comandos)",
                            icon = Icons.Filled.Terminal,
                        ) {
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                SSH_CATEGORY_FILTERS.forEach { (prefix, label) ->
                                    FilterChip(
                                        selected = sshCatFilter == prefix,
                                        onClick = { sshCatFilter = prefix },
                                        label = { Text(label, style = MaterialTheme.typography.labelSmall) },
                                    )
                                }
                            }
                            CatalogAutocompleteInput(
                                value = shellCmd,
                                onValueChange = { shellCmd = it },
                                label = "Shell (iwpriv, mobile_cli, mipc, ubus, hwnat, SoC…)",
                                catalog = CommandCatalogs.SSH_CATALOG,
                                categoryPrefix = sshCatFilter.ifBlank { null },
                                actionLabel = "Executar",
                                actionEnabled = !state.busy && shellCmd.isNotBlank(),
                                onAction = { dispatchShell(shellCmd) },
                            )
                            TerminalOutputBox(state.shellOutput.ifBlank { "Saída SSH aparece aqui." })
                        }
                    }
                }
                2 -> {
                    item {
                        SectionCard(title = "Logs do Roteador", icon = Icons.Filled.Description) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                listOf("dmesg" to "dmesg", "logread" to "logread", "ubus_log" to "ubus").forEach { (src, lbl) ->
                                    FilterChip(selected = logSource == src, onClick = { logSource = src }, label = { Text(lbl) })
                                }
                            }
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                CommandCatalogs.LOG_FILTER_PRESETS.forEach { (lbl, regex) ->
                                    AssistChip(
                                        onClick = {
                                            logFilter = regex
                                            vm.fetchLogs(logSource, regex)
                                        },
                                        enabled = !state.busy,
                                        label = { Text(lbl, style = MaterialTheme.typography.labelSmall) },
                                    )
                                }
                            }
                            Row(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                OutlinedTextField(
                                    value = logFilter,
                                    onValueChange = { logFilter = it },
                                    label = { Text("Filtro Regex (opcional)") },
                                    singleLine = true,
                                    modifier = Modifier.weight(1f),
                                )
                                Button(
                                    onClick = { vm.fetchLogs(logSource, logFilter) },
                                    enabled = !state.busy,
                                ) { Text("Ler") }
                            }
                            TerminalOutputBox(state.logsOutput.ifBlank { "Toque em Ler para carregar logs." })
                        }
                    }
                }
                3 -> {
                    item {
                        SectionCard(
                            title = "TR-181 DM Runner (${CommandCatalogs.TR181_CATALOG.size} OIDs)",
                            icon = Icons.Filled.Storage,
                        ) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                listOf("go", "gl", "so").forEach { op ->
                                    FilterChip(selected = dmOp == op, onClick = { dmOp = op }, label = { Text(op) })
                                }
                            }
                            CatalogAutocompleteInput(
                                value = dmOid,
                                onValueChange = { dmOid = it },
                                label = "OID TR-181 (digite para filtrar)",
                                catalog = CommandCatalogs.TR181_CATALOG,
                                categoryPrefix = null,
                                actionLabel = null,
                                actionEnabled = false,
                                onAction = {},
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
                                    label = { Text("Campos (chave=valor por linha)") },
                                    minLines = 2,
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            }
                            Button(
                                onClick = { vm.runTr181(dmOid, dmOp, dmStack, dmKv) },
                                enabled = !state.busy && dmOid.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Executar DM") }
                            TerminalOutputBox(state.tr181Output.ifBlank { "Resposta JSON TR-181 aparece aqui." })
                        }
                    }
                    item {
                        SectionCard(
                            title = "AT+ESBP (${CommandCatalogs.ESBP_CATALOG.size} flags)",
                            icon = Icons.Filled.Code,
                        ) {
                            CatalogAutocompleteInput(
                                value = esbpFlag,
                                onValueChange = { esbpFlag = it },
                                label = "Flag SBP",
                                catalog = CommandCatalogs.ESBP_CATALOG,
                                categoryPrefix = null,
                                actionLabel = null,
                                actionEnabled = false,
                                onAction = {},
                            )
                            Row(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                OutlinedTextField(
                                    value = esbpVal,
                                    onValueChange = { esbpVal = it.filter { ch -> ch.isDigit() || ch == '-' } },
                                    label = { Text("Valor") },
                                    singleLine = true,
                                    modifier = Modifier.weight(1f),
                                )
                                OutlinedButton(
                                    onClick = {
                                        val clean = esbpFlag.trim()
                                        if (clean.isNotEmpty()) {
                                            tab = 0
                                            atCmd = """AT+ESBP=7,"$clean""""
                                            vm.sendAtCommand(atCmd)
                                        }
                                    },
                                    enabled = !state.busy && esbpFlag.isNotBlank(),
                                ) { Text("Ler (=7)") }
                                Button(
                                    onClick = {
                                        val clean = esbpFlag.trim()
                                        val v = esbpVal.trim()
                                        if (clean.isNotEmpty() && v.isNotEmpty()) {
                                            val cmd = """AT+ESBP=5,"$clean",$v"""
                                            pendingDangerAction = cmd to {
                                                tab = 0
                                                atCmd = cmd
                                                vm.sendAtCommand(cmd)
                                            }
                                        }
                                    },
                                    enabled = !state.busy && esbpFlag.isNotBlank() && esbpVal.isNotBlank(),
                                ) { Text("Gravar (=5)") }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun CatalogAutocompleteInput(
    value: String,
    onValueChange: (String) -> Unit,
    label: String,
    catalog: List<CommandCatalogEntry>,
    categoryPrefix: String?,
    actionLabel: String?,
    actionEnabled: Boolean,
    onAction: () -> Unit,
) {
    var expanded by remember { mutableStateOf(false) }
    val suggestions = remember(value, catalog, categoryPrefix) {
        CommandCatalogs.filter(catalog, value, limit = 40, categoryPrefix = categoryPrefix)
    }

    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            OutlinedTextField(
                value = value,
                onValueChange = {
                    onValueChange(it)
                    expanded = true
                },
                label = { Text(label) },
                singleLine = true,
                trailingIcon = {
                    Row {
                        if (value.isNotEmpty()) {
                            IconButton(onClick = { onValueChange(""); expanded = true }) {
                                Icon(Icons.Filled.Clear, contentDescription = "Limpar")
                            }
                        }
                        IconButton(onClick = { expanded = !expanded }) {
                            Icon(
                                if (expanded) Icons.Filled.ExpandLess else Icons.Filled.ExpandMore,
                                contentDescription = "Catálogo",
                            )
                        }
                    }
                },
                modifier = Modifier.weight(1f),
            )
            if (actionLabel != null) {
                Button(
                    onClick = {
                        expanded = false
                        onAction()
                    },
                    enabled = actionEnabled,
                ) { Text(actionLabel) }
            }
        }

        if (expanded && suggestions.isNotEmpty()) {
            Surface(
                shape = RoundedCornerShape(12.dp),
                tonalElevation = 4.dp,
                shadowElevation = 2.dp,
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 300.dp),
            ) {
                Column(modifier = Modifier.verticalScroll(rememberScrollState())) {
                    suggestions.forEachIndexed { idx, entry ->
                        if (idx > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.4f))
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable {
                                    onValueChange(entry.cmd)
                                    expanded = false
                                }
                                .padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = entry.cmd,
                                    fontFamily = FontFamily.Monospace,
                                    fontWeight = FontWeight.SemiBold,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = if (entry.isDanger) SignalPoor else MaterialTheme.colorScheme.onSurface,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                StatusPill(
                                    text = entry.category,
                                    color = if (entry.isDanger) SignalPoor else MaterialTheme.colorScheme.primary,
                                )
                            }
                            Text(
                                text = entry.description,
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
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
