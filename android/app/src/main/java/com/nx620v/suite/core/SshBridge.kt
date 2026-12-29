package com.nx620v.suite.core

import com.jcraft.jsch.ChannelShell
import com.jcraft.jsch.JSch
import com.jcraft.jsch.Session
import java.io.BufferedInputStream
import java.io.BufferedOutputStream
import java.io.BufferedReader
import java.io.ByteArrayOutputStream
import java.io.InputStreamReader
import java.io.OutputStream
import java.util.Properties
import java.util.UUID
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

class SshBridgeException(message: String, cause: Throwable? = null) : RuntimeException(message, cause)

/**
 * Persistent Dropbear SSH shell bridge for TP-Link NX620v.
 * Uses a single non-PTY shell channel framed with unique start/end markers for sub-100ms command latency.
 * Auto-enables SSH via [TPLinkGdprClient.ensureSshEnabled] on connection refusal.
 *
 * CRITICAL HARDWARE SAFETY:
 * Always runs AT commands via `/usr/sbin/mobile_cli send_at_cmd` (NEVER `mipc_wan_cli --at_cmd`).
 */
class SshBridge(
    private val api: TPLinkGdprClient? = null,
) {
    private val lock = Any()
    @Volatile private var session: Session? = null
    @Volatile private var channel: ChannelShell? = null
    private var stdin: OutputStream? = null
    private var lineQueue = LinkedBlockingQueue<String>()
    private var readerThread: Thread? = null

    @Volatile var host: String = "192.168.1.1"
        private set
    @Volatile var port: Int = 22
        private set
    @Volatile var username: String = "admin"
        private set
    @Volatile var password: String = ""
        private set
    @Volatile var connected: Boolean = false
        private set
    @Volatile var lastError: String = ""
        private set
    @Volatile private var configEpoch: Long = 0L

    fun configure(host: String, password: String, username: String = "admin", port: Int = 22) {
        // Bump epoch and disconnect any in-flight session outside the lock so a stuck connect() aborts immediately
        configEpoch++
        runCatching { channel?.disconnect() }
        runCatching { session?.disconnect() }
        synchronized(lock) {
            closeLocked()
            this.host = TPLinkGdprClient.sanitizeHost(host)
            this.password = password
            this.username = username.trim().ifEmpty { "admin" }
            this.port = port
            this.lastError = ""
        }
    }

    fun close() {
        synchronized(lock) { closeLocked() }
    }

    private fun closeLocked() {
        connected = false
        runCatching { stdin?.close() }
        stdin = null
        runCatching { channel?.disconnect() }
        channel = null
        runCatching { session?.disconnect() }
        session = null
        readerThread?.interrupt()
        readerThread = null
        lineQueue = LinkedBlockingQueue()
    }

    private fun isAuthError(msg: String): Boolean {
        val low = msg.lowercase()
        return "auth fail" in low || "auth cancel" in low || "permission denied" in low
    }

    private fun spawnLocked() {
        closeLocked()
        if (host.isBlank()) throw SshBridgeException("Router host is empty")
        if (password.isBlank()) throw SshBridgeException("SSH password is empty")

        val jsch = JSch()
        val s = jsch.getSession(username, host, port)
        session = s
        s.setPassword(password)
        val cfg = Properties().apply {
            put("StrictHostKeyChecking", "no")
            put("PreferredAuthentications", "password,keyboard-interactive")
        }
        s.setConfig(cfg)
        s.setServerAliveInterval(15_000)
        s.setServerAliveCountMax(3)

        try {
            s.connect(7_000)
            val ch = s.openChannel("shell") as ChannelShell
            ch.setPty(false)
            val input = ch.inputStream
            val output = ch.outputStream
            ch.connect(5_000)

            val queue = LinkedBlockingQueue<String>()
            val reader = Thread({
                try {
                    BufferedReader(InputStreamReader(input, Charsets.UTF_8)).use { br ->
                        while (true) {
                            val line = br.readLine() ?: break
                            queue.offer(line)
                        }
                    }
                } catch (_: Exception) {
                } finally {
                    queue.offer(EOF_SENTINEL)
                }
            }, "nx620v-ssh-reader").apply {
                isDaemon = true
                start()
            }

            session = s
            channel = ch
            stdin = output
            lineQueue = queue
            readerThread = reader

            // Synchronize prompt with unique marker
            val initMarker = "__INIT_${UUID.randomUUID().toString().take(8)}__"
            output.write("echo $initMarker\n".toByteArray(Charsets.UTF_8))
            output.flush()

            val deadline = System.currentTimeMillis() + 8_000L
            while (System.currentTimeMillis() < deadline) {
                val rem = (deadline - System.currentTimeMillis()).coerceAtLeast(100L)
                val line = queue.poll(minOf(rem, 400L), TimeUnit.MILLISECONDS) ?: continue
                if (line == EOF_SENTINEL) {
                    closeLocked()
                    throw SshBridgeException("SSH shell closed during handshake")
                }
                if (initMarker in line) {
                    connected = true
                    lastError = ""
                    return
                }
            }
            closeLocked()
            throw SshBridgeException("Timeout waiting for SSH shell prompt")
        } catch (e: SshBridgeException) {
            throw e
        } catch (e: Exception) {
            runCatching { s.disconnect() }
            closeLocked()
            throw SshBridgeException("SSH connect failed ($host:$port): ${e.message}", e)
        }
    }

    fun ensureConnected() {
        synchronized(lock) { ensureConnectedLocked() }
    }

    private fun ensureConnectedLocked() {
        val startEpoch = configEpoch
        val ch = channel
        val s = session
        if (connected && s != null && s.isConnected && ch != null && ch.isConnected) {
            return
        }
        try {
            spawnLocked()
        } catch (exc: SshBridgeException) {
            if (configEpoch != startEpoch) throw SshBridgeException("SSH configuration changed")
            lastError = exc.message.orEmpty()
            if (isAuthError(lastError)) throw exc
            if (api != null) {
                try {
                    api.ensureSshEnabled(lifetimeSeconds = 7200, forceRestart = false)
                    Thread.sleep(600)
                    if (configEpoch != startEpoch) throw SshBridgeException("SSH configuration changed")
                    try {
                        spawnLocked()
                        return
                    } catch (exc2: SshBridgeException) {
                        if (configEpoch != startEpoch) throw SshBridgeException("SSH configuration changed")
                        if (isAuthError(exc2.message.orEmpty())) {
                            lastError = exc2.message.orEmpty()
                            throw exc2
                        }
                        api.ensureSshEnabled(lifetimeSeconds = 7200, forceRestart = true)
                        Thread.sleep(900)
                        if (configEpoch != startEpoch) throw SshBridgeException("SSH configuration changed")
                        spawnLocked()
                        return
                    }
                } catch (autoExc: Exception) {
                    if (configEpoch != startEpoch) throw SshBridgeException("SSH configuration changed", autoExc)
                    lastError = "${exc.message} | auto-enable SSH: ${autoExc.message}"
                }
            }
            throw SshBridgeException(lastError, exc)
        }
    }

    fun runShell(command: String, timeoutMs: Long = 20_000L, retry: Boolean = false): String {
        synchronized(lock) {
            ensureConnectedLocked()
            val out = stdin ?: throw SshBridgeException("SSH stdin unavailable")
            val token = UUID.randomUUID().toString().replace("-", "").take(10)
            val startMarker = "__S_${token}__"
            val endMarker = "__E_${token}__"
            val payload = "echo $startMarker\n$command\necho $endMarker\n"

            try {
                out.write(payload.toByteArray(Charsets.UTF_8))
                out.flush()
            } catch (e: Exception) {
                closeLocked()
                if (retry) return runShell(command, timeoutMs, retry = false)
                throw SshBridgeException("SSH write failed: ${e.message}", e)
            }

            val collected = StringBuilder()
            var capturing = false
            val deadline = System.currentTimeMillis() + timeoutMs
            while (System.currentTimeMillis() < deadline) {
                val rem = (deadline - System.currentTimeMillis()).coerceAtLeast(50L)
                val ln = lineQueue.poll(minOf(rem, 400L), TimeUnit.MILLISECONDS)
                if (ln == null) {
                    if (session?.isConnected != true || channel?.isConnected != true) {
                        closeLocked()
                        if (retry && !capturing) return runShell(command, timeoutMs, retry = false)
                        throw SshBridgeException("SSH session dropped during command execution")
                    }
                    continue
                }
                if (ln == EOF_SENTINEL) {
                    closeLocked()
                    if (retry && !capturing) return runShell(command, timeoutMs, retry = false)
                    throw SshBridgeException("SSH stream ended")
                }
                if (startMarker in ln) {
                    capturing = true
                    continue
                }
                if (endMarker in ln) {
                    if (capturing) {
                        val before = ln.substringBefore(endMarker)
                        if (before.isNotEmpty()) collected.append(before).append('\n')
                    }
                    return collected.toString()
                }
                if (capturing) {
                    collected.append(ln).append('\n')
                }
            }
            closeLocked()
            throw SshBridgeException("SSH command timed out (${timeoutMs / 1000}s)")
        }
    }

    fun at(command: String, timeoutMs: Long = 15_000L, retry: Boolean = false): String {
        return atBatch(listOf(command), timeoutMs = timeoutMs, retry = retry).firstOrNull().orEmpty()
    }

    fun atBatch(
        commands: List<String>,
        sleepAfterSec: Map<Int, Double> = emptyMap(),
        timeoutMs: Long = 25_000L,
        retry: Boolean = false,
    ): List<String> {
        val parts = ArrayList<String>(commands.size * 2)
        commands.forEachIndexed { idx, rawCmd ->
            val cmd = validateAtCommand(rawCmd)
            val quoted = shellQuote(cmd)
            parts.add("echo \"__ATB_${idx}__\"; /usr/sbin/mobile_cli send_at_cmd $quoted; echo \"__ATE_${idx}__\"")
            val delay = sleepAfterSec[idx]
            if (delay != null && delay > 0) {
                parts.add("sleep %.2f".format(java.util.Locale.US, delay))
            }
        }
        parts.add(MP_CLNT_CLEANUP_SH)
        val raw = runShell(parts.joinToString("\n"), timeoutMs = timeoutMs, retry = retry)
        return commands.indices.map { idx ->
            val m = Regex("""__ATB_${idx}__(.*?)__ATE_${idx}__""", RegexOption.DOT_MATCHES_ALL).find(raw)
            cleanAt(m?.groupValues?.get(1).orEmpty())
        }
    }

    /**
     * Runs a command and streams stdout line-by-line (e.g. for live Ookla JSONL speedtest progress).
     */
    fun runShellStreaming(
        command: String,
        timeoutMs: Long = 120_000L,
        onLine: (String) -> Unit,
    ): String {
        synchronized(lock) {
            ensureConnectedLocked()
            val out = stdin ?: throw SshBridgeException("SSH stdin unavailable")
            val token = UUID.randomUUID().toString().replace("-", "").take(10)
            val startMarker = "__S_${token}__"
            val endMarker = "__E_${token}__"
            val payload = "echo $startMarker\n$command\necho $endMarker\n"
            try {
                out.write(payload.toByteArray(Charsets.UTF_8))
                out.flush()
            } catch (e: Exception) {
                closeLocked()
                throw SshBridgeException("SSH write failed: ${e.message}", e)
            }

            val collected = StringBuilder()
            var capturing = false
            val deadline = System.currentTimeMillis() + timeoutMs
            while (System.currentTimeMillis() < deadline) {
                val rem = (deadline - System.currentTimeMillis()).coerceAtLeast(50L)
                val ln = lineQueue.poll(minOf(rem, 400L), TimeUnit.MILLISECONDS)
                if (ln == null) {
                    if (session?.isConnected != true || channel?.isConnected != true) {
                        closeLocked()
                        throw SshBridgeException("SSH session dropped during streaming command")
                    }
                    continue
                }
                if (ln == EOF_SENTINEL) {
                    closeLocked()
                    throw SshBridgeException("SSH stream ended")
                }
                if (startMarker in ln) {
                    capturing = true
                    continue
                }
                if (endMarker in ln) {
                    if (capturing) {
                        val before = ln.substringBefore(endMarker)
                        if (before.isNotEmpty()) {
                            collected.append(before).append('\n')
                            onLine(before)
                        }
                    }
                    return collected.toString()
                }
                if (capturing) {
                    collected.append(ln).append('\n')
                    onLine(ln)
                }
            }
            closeLocked()
            throw SshBridgeException("SSH streaming command timed out (${timeoutMs / 1000}s)")
        }
    }

    /**
     * Streams raw binary bytes to [remotePath] over a dedicated non-PTY shell channel running
     * Dropbear's `scp -t` on the already-authenticated SSH session (zero base64 overhead).
     */
    fun scpUpload(
        remotePath: String,
        data: ByteArray,
        timeoutMs: Long = 120_000L,
        onProgress: (sent: Long, total: Long) -> Unit = { _, _ -> },
    ) {
        synchronized(lock) {
            ensureConnectedLocked()
            val s = session ?: throw SshBridgeException("SSH session unavailable")
            val ch = s.openChannel("shell") as ChannelShell
            ch.setPty(false)
            try {
                val inp = BufferedInputStream(ch.inputStream, 8192)
                val out = BufferedOutputStream(ch.outputStream, 65536)
                ch.connect(minOf(timeoutMs.toInt(), 10_000))

                fun readLineRaw(): String {
                    val buf = ByteArrayOutputStream(128)
                    while (true) {
                        val b = inp.read()
                        if (b == -1) throw SshBridgeException("SSH stream ended during SCP handshake")
                        if (b == '\n'.code) break
                        if (b != '\r'.code) buf.write(b)
                    }
                    return buf.toString("UTF-8")
                }

                fun readScpAck() {
                    val b = inp.read()
                    when (b) {
                        0 -> return
                        1, 2 -> {
                            val msg = runCatching { readLineRaw() }.getOrDefault("")
                            throw SshBridgeException("SCP retornou erro: ${msg.ifBlank { "código $b" }}")
                        }
                        -1 -> throw SshBridgeException("Conexão SCP encerrada inesperadamente")
                        else -> throw SshBridgeException("Resposta inesperada do SCP (0x%02x)".format(b))
                    }
                }

                // Consume MOTD/banner cleanly before launching `scp -t`
                val readyMarker = "__NX_SCP_READY__"
                out.write("echo \"__NX_SCP\"\"_READY__\"\n".toByteArray(Charsets.UTF_8))
                out.flush()
                while (true) {
                    val line = readLineRaw()
                    if (line == readyMarker) break
                }

                out.write("export PATH=/sbin:/usr/sbin:/bin:/usr/bin\nscp -t $remotePath\n".toByteArray(Charsets.UTF_8))
                out.flush()
                readScpAck()

                val fileName = remotePath.substringAfterLast('/')
                out.write("C0644 ${data.size} $fileName\n".toByteArray(Charsets.UTF_8))
                out.flush()
                readScpAck()

                val total = data.size.toLong()
                var sent = 0L
                var lastReportedPct = -1
                val step = 32 * 1024
                var offset = 0
                while (offset < data.size) {
                    val len = minOf(step, data.size - offset)
                    out.write(data, offset, len)
                    offset += len
                    sent += len
                    val pct = if (total > 0L) ((sent * 100L) / total).toInt() else 100
                    if (pct != lastReportedPct) {
                        lastReportedPct = pct
                        onProgress(sent, total)
                    }
                }
                out.write(0)
                out.flush()
                readScpAck()
                runCatching { out.close() }
            } catch (e: SshBridgeException) {
                throw e
            } catch (e: Exception) {
                throw SshBridgeException("Falha no envio SCP: ${e.message}", e)
            } finally {
                runCatching { ch.disconnect() }
            }
        }
    }

    /**
     * Runs a quick one-shot SSH exec command on a separate session outside [lock].
     * Used for non-blocking cancellation (e.g. killing Ookla CLI during a streaming run)
     * or passive sysfs sampling while the primary shell is busy.
     */
    fun runEphemeralShell(command: String, timeoutMs: Long = 8_000L): String {
        val h = host
        val p = port
        val u = username
        val pw = password
        if (h.isBlank() || pw.isBlank()) throw SshBridgeException("SSH credentials not configured")
        val jsch = JSch()
        val s = jsch.getSession(u, h, p)
        s.setPassword(pw)
        s.setConfig(
            Properties().apply {
                put("StrictHostKeyChecking", "no")
                put("PreferredAuthentications", "password,keyboard-interactive")
            }
        )
        var ch: com.jcraft.jsch.ChannelExec? = null
        return try {
            s.connect(minOf(timeoutMs.toInt(), 6_000))
            ch = s.openChannel("exec") as com.jcraft.jsch.ChannelExec
            ch.setCommand(command)
            val inp = ch.inputStream
            val err = ch.errStream
            ch.connect(minOf(timeoutMs.toInt(), 5_000))
            val out = StringBuilder()
            val buf = ByteArray(4096)
            val errBuf = ByteArray(2048)
            var closed = false
            val deadline = System.currentTimeMillis() + timeoutMs
            while (System.currentTimeMillis() < deadline) {
                while (inp.available() > 0) {
                    val n = inp.read(buf)
                    if (n <= 0) break
                    out.append(String(buf, 0, n, Charsets.UTF_8))
                }
                while (err.available() > 0) {
                    val n = err.read(errBuf)
                    if (n <= 0) break
                }
                if (ch.isClosed) {
                    closed = true
                    break
                }
                Thread.sleep(50)
            }
            while (inp.available() > 0) {
                val n = inp.read(buf)
                if (n <= 0) break
                out.append(String(buf, 0, n, Charsets.UTF_8))
            }
            if (!closed) {
                throw SshBridgeException("Ephemeral SSH command timed out (${timeoutMs / 1000}s)")
            }
            out.toString()
        } finally {
            runCatching { ch?.disconnect() }
            runCatching { s.disconnect() }
        }
    }

    companion object {
        private const val EOF_SENTINEL = "\u0000__SSH_EOF__\u0000"

        /**
         * Cleans dead `/var/tmp/mp_clnt_<pid>{,_resp}` Unix sockets leaked by `/usr/sbin/mobile_cli`.
         * Preserves active daemon sockets by checking `/proc/$pid`.
         */
        const val MP_CLNT_CLEANUP_SH =
            "_rm=\"\"; _n=0; " +
                "for _s in /var/tmp/mp_clnt_*; do " +
                "[ -e \"\$_s\" ] || break; " +
                "_p=\"\${_s#/var/tmp/mp_clnt_}\"; _p=\"\${_p%_resp}\"; " +
                "case \"\$_p\" in \"\"|*[!0-9]*) continue;; esac; " +
                "[ -d \"/proc/\$_p\" ] && continue; " +
                "_rm=\"\$_rm \$_s\"; _n=\$((_n+1)); " +
                "if [ \"\$_n\" -ge 80 ]; then rm -f \$_rm; _rm=\"\"; _n=0; fi; " +
                "done; " +
                "[ -n \"\$_rm\" ] && rm -f \$_rm"

        private val BLOCKED_EGMC_REGEX = Regex(
            """(?:at)?\+egmc\s*=\s*0\s*,\s*["']?(mpr_ctrl|ue_cap_query|drdi_combine_idx|endcmaxpwr)["']?""",
            RegexOption.IGNORE_CASE,
        )

        fun isBlockedAtCommand(cmd: String): Boolean = BLOCKED_EGMC_REGEX.containsMatchIn(cmd)

        fun validateAtCommand(cmd: String): String {
            val clean = cmd.trim()
            require(clean.isNotEmpty()) { "AT command cannot be empty" }
            require('\r' !in clean && '\n' !in clean && '\u0000' !in clean) {
                "AT command cannot contain newline or NUL"
            }
            require(!isBlockedAtCommand(clean)) {
                "Comando AT+EGMC bloqueado por segurança: este subcomando trava a fila AT do modem RG500L-EU."
            }
            return clean
        }

        fun shellQuote(arg: String): String = "'" + arg.replace("'", "'\"'\"'") + "'"

        fun cleanAt(chunk: String): String =
            chunk.replace("\r", "")
                .lineSequence()
                .map { it.trim() }
                .filter { it.isNotEmpty() && it != "stop log print." && it != "AT response:" }
                .joinToString("\n")
    }
}
