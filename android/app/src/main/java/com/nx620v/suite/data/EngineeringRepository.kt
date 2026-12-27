package com.nx620v.suite.data

import com.nx620v.suite.core.SshBridge
import com.nx620v.suite.core.TPLinkGdprClient

class EngineeringRepository(
    private val ssh: SshBridge,
    private val api: TPLinkGdprClient,
) {
    /**
     * Sends an AT command via safe `/usr/sbin/mobile_cli send_at_cmd`.
     * Blocks known modem-hanging AT queries (`mpr_ctrl`, `ue_cap_query`, `drdi_combine_idx`, `AT+EGMC=0,"EndcMaxPwr"`).
     */
    fun sendAt(command: String): String {
        val clean = SshBridge.validateAtCommand(command)
        val blocked = Regex(
            """at\+egmc\s*=\s*0\s*,\s*"?(mpr_ctrl|ue_cap_query|drdi_combine_idx|endcmaxpwr)"?""",
            RegexOption.IGNORE_CASE,
        ).containsMatchIn(clean)
        require(!blocked) {
            "Comando AT+EGMC bloqueado por segurança: este subcomando trava a fila AT do modem RG500L-EU."
        }
        return ssh.at(clean, timeoutMs = 20_000L)
    }

    fun runShell(command: String): String {
        val clean = command.trim()
        require(clean.isNotEmpty()) { "Command is empty" }
        require("/proc/rtl8367s/reset" !in clean) {
            "Blocked unsafe access to /proc/rtl8367s/reset (causes instant router reboot)"
        }
        require(!Regex("""\bkillall\b[^;&|]*\bubus\b""").containsMatchIn(clean)) {
            "Blocked unsafe 'killall ubus' (breaks 5G SA PDN)"
        }
        require(!Regex("""\bmipc_wan_cli\b[^;&|]*--at_cmd\b""").containsMatchIn(clean)) {
            "Blocked unsafe 'mipc_wan_cli --at_cmd' (use mobile_cli send_at_cmd)"
        }
        return ssh.runShell("export PATH=/sbin:/usr/sbin:/bin:/usr/bin; $clean 2>&1", timeoutMs = 25_000L)
    }

    fun fetchLogs(source: String, lines: Int = 100, filter: String = ""): String {
        val n = lines.coerceIn(10, 300)
        val base = when (source) {
            "dmesg" -> "dmesg"
            "logread" -> "logread"
            "ubus" -> """/bin/ubus call log read '{"lines":$n,"stream":false,"oneshot":true}'"""
            else -> error("Invalid log source: $source")
        }
        val cleanFilter = filter.trim()
        val cmd = if (cleanFilter.isNotEmpty()) {
            "$base 2>&1 | grep -iE -- ${SshBridge.shellQuote(cleanFilter)} | tail -n $n"
        } else {
            "$base 2>&1 | tail -n $n"
        }
        return ssh.runShell(cmd, timeoutMs = 12_000L, retry = true)
    }

    fun runTr181(oid: String, op: String, stack: String, kvLines: String): String {
        val data = linkedMapOf<String, String>()
        if (stack.isNotBlank()) data["stack"] = stack.trim()
        for (ln in kvLines.lineSequence()) {
            val idx = ln.indexOf('=')
            if (idx > 0) {
                val k = ln.substring(0, idx).trim()
                val v = ln.substring(idx + 1).trim()
                if (k.isNotEmpty()) data[k] = v
            }
        }
        val res = api.dm(oid.trim(), op.trim(), data)
        return res.raw.toString()
    }

    companion object {
        val SAFE_AT_PRESETS = listOf(
            "ATI",
            "AT+ECELL",
            "AT+EPBSEH?",
            "AT+ERAT?",
            "AT+E5GOPT?",
            "AT+EMMCHLCK?",
            "AT+CSCON?",
            "AT+CGDCONT?",
            """AT+QNWCFG="lte_rsrp"""",
            """AT+QNWCFG="nr5g_ssb_rsrp"""",
        )
    }
}
