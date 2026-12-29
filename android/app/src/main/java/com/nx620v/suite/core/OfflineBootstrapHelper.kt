package com.nx620v.suite.core

import com.nx620v.suite.BuildConfig
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.security.MessageDigest
import java.util.Base64
import java.util.Locale
import java.util.concurrent.TimeUnit
import java.util.zip.CRC32
import java.util.zip.Deflater

data class NxAcsBundle(
    val schemaVersion: Int,
    val deviceUid: String,
    val name: String,
    val remoteGwAddress: String,
    val mgmtIp: String,
    val localLanIp: String,
    val psk: String,
    val myFqdn: String,
    val peerId: String,
    val ipsecFields: Map<String, String>,
    val cwmpFields: Map<String, String>,
    val sshFields: Map<String, String>,
    val httpFields: Map<String, String>,
)

/**
 * Lightweight native LAN bootstrap helper for two offline / provisioning tasks:
 *  1. 1-tap offline LAN wake: starts `/data/nx-router/nx-router start` via GDPR + SSH when `:8620` is down.
 *  2. `.nxacs.json` importer: parses a signed ProvisionBundle (v2) and provisions IPsec, TR-069,
 *     and management ACL objects on the NX620v directly over LAN GDPR API (no PC required).
 */
object OfflineBootstrapHelper {
    private val json = Json { ignoreUnknownKeys = true; isLenient = true }
    private const val REMOTE_BIN = "/data/nx-router/nx-router"
    private const val ROUTER_ASSET_NAME = "nx-router-linux-arm64"
    private const val MIN_DATA_FREE_KB = 35 * 1024
    private const val MAX_ROUTER_BIN_BYTES = 48 * 1024 * 1024
    private val semverTagRegex = Regex("""^(?:nx-router-)?v?(\d+)\.(\d+)\.(\d+)(?:-(\d+))?$""")
    private val sha256HexRegex = Regex("""^[0-9a-fA-F]{64}$""")

    private val httpClient: OkHttpClient by lazy {
        OkHttpClient.Builder()
            .connectTimeout(15, TimeUnit.SECONDS)
            .readTimeout(90, TimeUnit.SECONDS)
            .followRedirects(true)
            .build()
    }

    internal fun isValidArm64Elf(data: ByteArray): Boolean =
        data.size >= 64 &&
            data[0] == 0x7f.toByte() &&
            data[1] == 'E'.code.toByte() &&
            data[2] == 'L'.code.toByte() &&
            data[3] == 'F'.code.toByte() &&
            data[4] == 2.toByte() &&
            data[5] == 1.toByte() &&
            data[18] == 0xb7.toByte() &&
            data[19] == 0x00.toByte()

    internal fun parseSha256SumsLine(body: String, assetName: String): String? {
        for (rawLine in body.lines()) {
            val parts = rawLine.trim().split(Regex("""\s+"""))
            if (parts.size < 2) continue
            val candidateFile = parts[1].removePrefix("*").substringAfterLast('/')
            if (candidateFile == assetName && sha256HexRegex.matches(parts[0])) {
                return parts[0].lowercase(Locale.US)
            }
        }
        return null
    }

    internal fun sha256Hex(data: ByteArray): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(data)
        return digest.joinToString("") { "%02x".format(it) }
    }

    /**
     * Builds a minimal PKZIP 2.0 single-entry archive with flags=0x0000 (no data descriptor),
     * required because BusyBox `unzip` on the NX620v rejects flag bit 3 (0x0008).
     */
    internal fun compressZipSingle(entryName: String, data: ByteArray): ByteArray {
        val deflater = Deflater(Deflater.BEST_SPEED, /* nowrap = */ true)
        val compOut = ByteArrayOutputStream(data.size / 2)
        try {
            deflater.setInput(data)
            deflater.finish()
            val buf = ByteArray(32 * 1024)
            while (!deflater.finished()) {
                val n = deflater.deflate(buf)
                if (n > 0) compOut.write(buf, 0, n)
            }
        } finally {
            deflater.end()
        }
        val compBytes = compOut.toByteArray()
        val crc = CRC32().apply { update(data) }.value.toInt()
        val nameBytes = entryName.toByteArray(Charsets.UTF_8)
        val compLen = compBytes.size
        val rawLen = data.size
        val nameLen = nameBytes.size.toShort()

        val lfhSize = 30 + nameBytes.size
        val cdOffset = lfhSize + compLen
        val cdSize = 46 + nameBytes.size
        val totalSize = cdOffset + cdSize + 22

        val bb = ByteBuffer.allocate(totalSize).order(ByteOrder.LITTLE_ENDIAN)
        // Local File Header (flags = 0x0000, method = 8 deflate)
        bb.putInt(0x04034b50)
        bb.putShort(20)
        bb.putShort(0)
        bb.putShort(8)
        bb.putShort(0)
        bb.putShort(0)
        bb.putInt(crc)
        bb.putInt(compLen)
        bb.putInt(rawLen)
        bb.putShort(nameLen)
        bb.putShort(0)
        bb.put(nameBytes)
        bb.put(compBytes)

        // Central Directory File Header
        bb.putInt(0x02014b50)
        bb.putShort(20)
        bb.putShort(20)
        bb.putShort(0)
        bb.putShort(8)
        bb.putShort(0)
        bb.putShort(0)
        bb.putInt(crc)
        bb.putInt(compLen)
        bb.putInt(rawLen)
        bb.putShort(nameLen)
        bb.putShort(0)
        bb.putShort(0)
        bb.putShort(0)
        bb.putShort(0)
        bb.putInt(0)
        bb.putInt(0)
        bb.put(nameBytes)

        // End of Central Directory Record
        bb.putInt(0x06054b50)
        bb.putShort(0)
        bb.putShort(0)
        bb.putShort(1)
        bb.putShort(1)
        bb.putInt(cdSize)
        bb.putInt(cdOffset)
        bb.putShort(0)

        return bb.array()
    }

    private fun parseVersionTuple(tag: String): Pair<IntArray, String>? {
        val m = semverTagRegex.matchEntire(tag.trim()) ?: return null
        val a = m.groupValues[1].toIntOrNull() ?: return null
        val b = m.groupValues[2].toIntOrNull() ?: return null
        val c = m.groupValues[3].toIntOrNull() ?: return null
        val d = m.groupValues[4].toIntOrNull() ?: 0
        val label = if (m.groupValues[4].isNotEmpty()) "$a.$b.$c-$d" else "$a.$b.$c"
        return intArrayOf(a, b, c, d) to label
    }

    private fun isNewerTuple(a: IntArray, b: IntArray): Boolean {
        for (i in 0 until 4) {
            if (a[i] != b[i]) return a[i] > b[i]
        }
        return false
    }

    private data class DownloadedRouterBinary(
        val version: String,
        val bytes: ByteArray,
        val sha256: String,
    )

    private fun fetchLatestRouterBinary(
        repo: String,
        onStatus: (String) -> Unit,
    ): DownloadedRouterBinary {
        val url = "https://api.github.com/repos/$repo/releases?per_page=15"
        onStatus("Consultando última versão do nx-router em $repo...")
        val req = Request.Builder()
            .url(url)
            .header("Accept", "application/vnd.github+json")
            .header("User-Agent", "NX620v-Suite-Android/${BuildConfig.VERSION_NAME}")
            .build()
        val rels: JsonArray = httpClient.newCall(req).execute().use { resp ->
            if (!resp.isSuccessful) {
                throw IllegalStateException("GitHub Releases retornou HTTP ${resp.code}.")
            }
            val text = resp.body?.string().orEmpty()
            json.parseToJsonElement(text).jsonArray
        }

        var bestTuple: IntArray? = null
        var bestVer = ""
        var bestBinUrl = ""
        var bestDigest = ""
        var bestSumsUrl = ""

        for (el in rels) {
            val r = el as? JsonObject ?: continue
            if ((r["draft"] as? JsonPrimitive)?.booleanOrNull == true) continue
            val tag = (r["tag_name"] as? JsonPrimitive)?.contentOrNull.orEmpty()
            val parsed = parseVersionTuple(tag) ?: continue
            val assets = (r["assets"] as? JsonArray) ?: continue
            var binUrl = ""
            var digest = ""
            var sumsUrl = ""
            for (aEl in assets) {
                val a = aEl as? JsonObject ?: continue
                val name = (a["name"] as? JsonPrimitive)?.contentOrNull.orEmpty()
                val dl = (a["browser_download_url"] as? JsonPrimitive)?.contentOrNull.orEmpty()
                when (name) {
                    ROUTER_ASSET_NAME -> {
                        binUrl = dl
                        digest = (a["digest"] as? JsonPrimitive)?.contentOrNull.orEmpty()
                    }
                    "SHA256SUMS.txt" -> sumsUrl = dl
                }
            }
            if (binUrl.isBlank()) continue
            if (bestTuple == null || isNewerTuple(parsed.first, bestTuple)) {
                bestTuple = parsed.first
                bestVer = parsed.second
                bestBinUrl = binUrl
                bestDigest = digest
                bestSumsUrl = sumsUrl
            }
        }
        if (bestBinUrl.isBlank()) {
            throw IllegalStateException("Nenhuma release com $ROUTER_ASSET_NAME encontrada em $repo.")
        }

        var expectedSha = bestDigest.lowercase(Locale.US)
            .takeIf { it.startsWith("sha256:") }
            ?.removePrefix("sha256:")
            ?.takeIf { sha256HexRegex.matches(it) }
        if (expectedSha == null && bestSumsUrl.isNotBlank()) {
            val sReq = Request.Builder()
                .url(bestSumsUrl)
                .header("User-Agent", "NX620v-Suite-Android/${BuildConfig.VERSION_NAME}")
                .build()
            httpClient.newCall(sReq).execute().use { sResp ->
                if (sResp.isSuccessful) {
                    expectedSha = parseSha256SumsLine(sResp.body?.string().orEmpty(), ROUTER_ASSET_NAME)
                }
            }
        }
        if (expectedSha.isNullOrBlank()) {
            throw IllegalStateException("Release sem checksum SHA-256 verificável; instalação abortada.")
        }

        onStatus("Baixando nx-router v$bestVer...")
        val dlReq = Request.Builder()
            .url(bestBinUrl)
            .header("User-Agent", "NX620v-Suite-Android/${BuildConfig.VERSION_NAME}")
            .build()
        val binBytes = httpClient.newCall(dlReq).execute().use { dlResp ->
            if (!dlResp.isSuccessful) {
                throw IllegalStateException("Falha ao baixar $ROUTER_ASSET_NAME (HTTP ${dlResp.code}).")
            }
            val data = dlResp.body?.bytes() ?: throw IllegalStateException("Download vazio.")
            if (data.size > MAX_ROUTER_BIN_BYTES) {
                throw IllegalStateException("Binário excede o limite de 48 MB.")
            }
            data
        }

        if (!isValidArm64Elf(binBytes)) {
            throw IllegalStateException("Arquivo baixado não é um binário ELF AArch64 válido.")
        }
        val actualSha = sha256Hex(binBytes)
        if (!actualSha.equals(expectedSha, ignoreCase = true)) {
            throw IllegalStateException("SHA-256 divergente no download (${actualSha.take(12)} vs ${expectedSha.take(12)}).")
        }
        return DownloadedRouterBinary(bestVer, binBytes, actualSha)
    }

    fun installNxRouterViaLan(
        ssh: SshBridge,
        nxRouter: NxRouterClient,
        repo: String = BuildConfig.GITHUB_REPO,
        onStatus: (String) -> Unit = {},
        adminPass: String = "",
        onFreshInstall: () -> Unit = {},
    ): Boolean {
        onStatus("Verificando compatibilidade e espaço em /data no NX620v...")
        val chk = ssh.runShell(
            "export PATH=/sbin:/usr/sbin:/bin:/usr/bin; uname -m; [ -x /usr/sbin/mobile_cli ] && echo MODEM=1; command -v scp >/dev/null 2>&1 && echo HAS_SCP=1; command -v unzip >/dev/null 2>&1 && echo HAS_UNZIP=1; df -P /data | tail -n 1",
            timeoutMs = 15_000L,
        )
        if ("aarch64" !in chk || "MODEM=1" !in chk) {
            throw IllegalStateException("O aparelho em ${ssh.host} não parece ser um TP-Link NX620v.")
        }
        for (ln in chk.lines()) {
            if ("/data" in ln) {
                val cols = ln.trim().split(Regex("""\s+"""))
                val freeKb = cols.getOrNull(3)?.toIntOrNull()
                if (freeKb != null && freeKb > 0 && freeKb < MIN_DATA_FREE_KB) {
                    throw IllegalStateException("Espaço insuficiente em /data (${freeKb / 1024} MB livres; mínimo 35 MB).")
                }
            }
        }

        val dl = fetchLatestRouterBinary(repo, onStatus)
        val hasScp = "HAS_SCP=1" in chk
        val hasUnzip = "HAS_UNZIP=1" in chk

        val shaOut: String = if (hasScp && hasUnzip) {
            onStatus("Comprimindo nx-router v${dl.version} para envio rápido...")
            val zipBytes = compressZipSingle("nx-router.new", dl.bytes)
            val zipMb = String.format(Locale.US, "%.1f", zipBytes.size / (1024.0 * 1024.0))
            ssh.scpUpload("/tmp/nx-router-upload.zip", zipBytes) { sent, total ->
                val pct = if (total > 0L) ((sent * 100L) / total).toInt() else 100
                onStatus("Enviando nx-router v${dl.version} ($zipMb MB · $pct%)...")
            }
            onStatus("Extraindo e verificando integridade SHA-256 no roteador...")
            ssh.runShell(
                "export PATH=/sbin:/usr/sbin:/bin:/usr/bin; mkdir -p /data/nx-router && rm -f /data/nx-router/nx-router.new && unzip -o /tmp/nx-router-upload.zip -d /data/nx-router >/dev/null 2>&1; RC=${'$'}?; rm -f /tmp/nx-router-upload.zip; echo __UZ_RC=${'$'}RC; [ \"${'$'}RC\" -eq 0 ] && openssl dgst -sha256 /data/nx-router/nx-router.new",
                timeoutMs = 45_000L,
            )
        } else if (hasScp) {
            ssh.runShell("mkdir -p /data/nx-router && rm -f /data/nx-router/nx-router.new", timeoutMs = 10_000L)
            val rawMb = String.format(Locale.US, "%.1f", dl.bytes.size / (1024.0 * 1024.0))
            ssh.scpUpload("/data/nx-router/nx-router.new", dl.bytes) { sent, total ->
                val pct = if (total > 0L) ((sent * 100L) / total).toInt() else 100
                onStatus("Enviando nx-router v${dl.version} ($rawMb MB · $pct%)...")
            }
            onStatus("Verificando integridade SHA-256 no roteador...")
            ssh.runShell("export PATH=/sbin:/usr/sbin:/bin:/usr/bin; openssl dgst -sha256 /data/nx-router/nx-router.new", timeoutMs = 20_000L)
        } else {
            val total = dl.bytes.size
            ssh.runShell("mkdir -p /data/nx-router && rm -f /data/nx-router/nx-router.new", timeoutMs = 10_000L)
            val chunkBytes = 512 * 1024
            val b64 = Base64.getMimeEncoder(76, byteArrayOf('\n'.code.toByte()))
            var offset = 0
            while (offset < total) {
                val end = minOf(offset + chunkBytes, total)
                val slice = dl.bytes.copyOfRange(offset, end)
                val encoded = b64.encodeToString(slice)
                val pct = ((end.toLong() * 100L) / total.toLong()).toInt()
                onStatus("Enviando nx-router v${dl.version} para o roteador ($pct%)...")
                ssh.runShell(
                    "openssl enc -d -base64 >> /data/nx-router/nx-router.new <<'NXEOF'\n$encoded\nNXEOF",
                    timeoutMs = 30_000L,
                )
                offset = end
            }
            onStatus("Verificando integridade SHA-256 no roteador...")
            ssh.runShell("export PATH=/sbin:/usr/sbin:/bin:/usr/bin; openssl dgst -sha256 /data/nx-router/nx-router.new", timeoutMs = 20_000L)
        }

        if (!shaOut.lowercase(Locale.US).contains(dl.sha256.lowercase(Locale.US))) {
            runCatching { ssh.runShell("rm -f /data/nx-router/nx-router.new /tmp/nx-router-upload.zip", timeoutMs = 5_000L) }
            throw IllegalStateException("SHA-256 no roteador não conferiu após o envio; instalação cancelada.")
        }

        onStatus("Instalando e iniciando nx-router v${dl.version}...")
        val instCmd = """
            export PATH=/sbin:/usr/sbin:/bin:/usr/bin
            chmod 755 /data/nx-router/nx-router.new
            /data/nx-router/nx-router.new install 2>&1
            RC=${'$'}?
            if [ "${'$'}RC" -eq 0 ]; then
              if [ ! -f /tmp/nx-router-wd.pid ] || ! kill -0 "${'$'}(cat /tmp/nx-router-wd.pid 2>/dev/null)" 2>/dev/null; then
                cat > /tmp/nx-router-wd.sh <<'NXWD'
#!/bin/sh
trap '' HUP
echo ${'$'}${'$'} > /tmp/nx-router-wd.pid
while true; do
  sleep 30
  /data/nx-router/nx-router status >/dev/null 2>&1 || /data/nx-router/nx-router start >/dev/null 2>&1
done
NXWD
                chmod 700 /tmp/nx-router-wd.sh
                trap '' HUP
                (/bin/sh /tmp/nx-router-wd.sh </dev/null >/dev/null 2>&1 &)
              fi
            fi
            echo __INST_RC=${'$'}RC
        """.trimIndent()
        val instOut = ssh.runShell(instCmd, timeoutMs = 45_000L)
        if ("__INST_RC=0" !in instOut) {
            throw IllegalStateException("Falha ao instalar nx-router no roteador: ${instOut.takeLast(240)}")
        }

        // Clear any stale pinned TLS cert from a previous installation before probing :8620
        onFreshInstall()

        onStatus("Aguardando painel embarcado responder em :${nxRouter.port}...")
        repeat(24) {
            if (nxRouter.probeHealth(timeoutMs = 1200L)) {
                seedAdminPassIfEmpty(nxRouter, adminPass)
                return true
            }
            Thread.sleep(500L)
        }
        val ok = nxRouter.probeHealth(timeoutMs = 2000L)
        if (ok) seedAdminPassIfEmpty(nxRouter, adminPass)
        return ok
    }

    private fun seedAdminPassIfEmpty(nxRouter: NxRouterClient, adminPass: String) {
        if (adminPass.isBlank()) return
        runCatching {
            val boot = nxRouter.getJson("/api/bootstrap", timeoutSec = 5L)
            val pinReq = boot["pin_required"]?.jsonPrimitive?.booleanOrNull ?: false
            val settings = boot["settings"] as? JsonObject
            val existing = settings?.get("admin_pass")?.jsonPrimitive?.contentOrNull.orEmpty()
            if (!pinReq && existing.isBlank()) {
                nxRouter.postJson(
                    "/api/settings",
                    buildJsonObject { put("admin_pass", JsonPrimitive(adminPass)) },
                    timeoutSec = 5L,
                )
            }
        }
    }

    fun wakeNxRouterViaLan(
        api: TPLinkGdprClient,
        ssh: SshBridge,
        nxRouter: NxRouterClient,
        onStatus: (String) -> Unit = {},
        onFreshInstall: () -> Unit = {},
    ): Boolean {
        if (api.password.isBlank()) {
            throw IllegalStateException("Informe a senha de administrador em Conexão do Roteador para acordar o nx-router via LAN.")
        }
        onStatus("Habilitando acesso SSH local via API do roteador...")
        api.ensureSshEnabled(lifetimeSeconds = 7200, forceRestart = false)

        onStatus("Executando $REMOTE_BIN start no NX620v...")
        val wakeCmd = """
            if [ ! -x $REMOTE_BIN ]; then echo __MISSING__; else
              $REMOTE_BIN start 2>&1; RC=${'$'}?
              if [ "${'$'}RC" -eq 0 ]; then
                if [ ! -f /tmp/nx-router-wd.pid ] || ! kill -0 "${'$'}(cat /tmp/nx-router-wd.pid 2>/dev/null)" 2>/dev/null; then
                  cat > /tmp/nx-router-wd.sh <<'NXWD'
#!/bin/sh
trap '' HUP
echo ${'$'}${'$'} > /tmp/nx-router-wd.pid
while true; do
  sleep 30
  /data/nx-router/nx-router status >/dev/null 2>&1 || /data/nx-router/nx-router start >/dev/null 2>&1
done
NXWD
                  chmod 700 /tmp/nx-router-wd.sh
                  trap '' HUP
                  (/bin/sh /tmp/nx-router-wd.sh </dev/null >/dev/null 2>&1 &)
                fi
              fi
              echo __EXIT__${'$'}RC
            fi
        """.trimIndent()
        val out = ssh.runShell(wakeCmd, timeoutMs = 25_000L)
        if ("__MISSING__" in out) {
            onStatus("nx-router não encontrado no roteador. Iniciando instalação automática...")
            return installNxRouterViaLan(
                ssh = ssh,
                nxRouter = nxRouter,
                repo = BuildConfig.GITHUB_REPO,
                onStatus = onStatus,
                adminPass = api.password,
                onFreshInstall = onFreshInstall,
            )
        }

        onStatus("Aguardando painel embarcado responder em :${nxRouter.port}...")
        repeat(20) {
            if (nxRouter.probeHealth(timeoutMs = 1200L)) {
                seedAdminPassIfEmpty(nxRouter, api.password)
                return true
            }
            Thread.sleep(500L)
        }
        val ok = nxRouter.probeHealth(timeoutMs = 2000L)
        if (ok) seedAdminPassIfEmpty(nxRouter, api.password)
        return ok
    }

    fun runSafeShell(ssh: SshBridge, command: String): String {
        val clean = command.trim()
        require(clean.isNotEmpty()) { "Command is empty" }
        require("/proc/rtl8367s/reset" !in clean) {
            "Blocked unsafe access to /proc/rtl8367s/reset (causes instant router reboot)"
        }
        require(!Regex("""\bkillall\b[^;&|]*\bubus\b""").containsMatchIn(clean)) {
            "Blocked unsafe 'killall ubus' (breaks 5G SA PDN)"
        }
        require(!Regex("""\bmipc_wan_cli\b[^;&|]*--at_cmd(?:_[A-Za-z0-9]+)?\b""").containsMatchIn(clean)) {
            "Blocked unsafe 'mipc_wan_cli --at_cmd' (use mobile_cli send_at_cmd)"
        }
        require(!SshBridge.isBlockedAtCommand(clean)) {
            "Blocked unsafe AT+EGMC subcommand inside shell command (hangs RG500L-EU AT queue)"
        }
        return ssh.runShell("export PATH=/sbin:/usr/sbin:/bin:/usr/bin; $clean 2>&1", timeoutMs = 25_000L)
    }

    fun parseNxAcsBundle(rawJson: String): NxAcsBundle {
        val root = runCatching { json.parseToJsonElement(rawJson).jsonObject }
            .getOrElse { throw IllegalArgumentException("Arquivo .nxacs.json inválido: ${it.message}") }
        val schema = root["schema_version"]?.jsonPrimitive?.intOrNull ?: 1
        if (schema !in 1..2) {
            throw IllegalArgumentException("Versão de schema .nxacs.json não suportada: $schema")
        }
        val uid = root["device_uid"]?.jsonPrimitive?.contentOrNull?.trim().orEmpty()
        val name = root["name"]?.jsonPrimitive?.contentOrNull?.trim().orEmpty()
        val ipsec = (root["ipsec"] as? JsonObject)
            ?: throw IllegalArgumentException("Seção 'ipsec' ausente no .nxacs.json")
        val cwmp = (root["cwmp"] as? JsonObject)
            ?: throw IllegalArgumentException("Seção 'cwmp' ausente no .nxacs.json")
        val ssh = root["ssh"] as? JsonObject
        val http = root["http"] as? JsonObject

        fun JsonObject.toFlatMap(): Map<String, String> = buildMap {
            for ((k, v) in this@toFlatMap) {
                val p = v as? JsonPrimitive ?: continue
                p.contentOrNull?.let { put(k, it) }
            }
        }

        val ipsecMap = ipsec.toFlatMap()
        val cwmpMap = cwmp.toFlatMap()
        val gw = ipsecMap["remoteGWAddress"].orEmpty()
        val mgmt = ipsecMap["remoteIPAddress"].orEmpty()
        val psk = ipsecMap["PSK"].orEmpty()
        val myId = ipsecMap["ph1MyId"].orEmpty()
        val peerId = ipsecMap["ph1PeerId"].orEmpty()
        if (gw.isBlank() || mgmt.isBlank() || psk.isBlank()) {
            throw IllegalArgumentException("Campos obrigatórios de IPSec ausentes (remoteGWAddress, remoteIPAddress ou PSK).")
        }
        if (cwmpMap["URL"].isNullOrBlank()) {
            throw IllegalArgumentException("Campo obrigatório 'cwmp.URL' ausente no .nxacs.json.")
        }
        return NxAcsBundle(
            schemaVersion = schema,
            deviceUid = uid.ifBlank { myId.substringBefore(".") },
            name = name.ifBlank { uid.ifBlank { "NX620v" } },
            remoteGwAddress = gw,
            mgmtIp = mgmt,
            localLanIp = ipsecMap["localIPAddress"].orEmpty().ifBlank { "192.168.1.1" },
            psk = psk,
            myFqdn = myId,
            peerId = peerId,
            ipsecFields = ipsecMap,
            cwmpFields = cwmpMap,
            sshFields = ssh?.toFlatMap().orEmpty(),
            httpFields = http?.toFlatMap().orEmpty(),
        )
    }

    /**
     * Provisions IPSec, TR-069 (CWMP), SSH and HTTP remote-host ACLs on the NX620v using the
     * standard TP-Link GDPR data-model objects from a parsed `.nxacs.json` bundle.
     */
    fun provisionNxAcsBundle(
        api: TPLinkGdprClient,
        bundle: NxAcsBundle,
        onStatus: (String) -> Unit = {},
    ): String {
        if (api.password.isBlank()) {
            throw IllegalStateException("Informe a senha de administrador em Conexão do Roteador para provisionar o perfil ACS.")
        }
        return api.withSession {
            // 1. Enable DPD & replace DEV2_IPSEC_CFG entry cleanly (connName + ao with pstack)
            val connName = "nxacs_${bundle.deviceUid}".take(24)
            onStatus("Configurando túnel IPSec (${bundle.remoteGwAddress} → ${bundle.mgmtIp})...")
            api.dm("DEV2_IPSEC", "so", mapOf("stack" to "0,0,0,0,0,0", "enableDPD" to "1"))
            val existing = api.dm("DEV2_IPSEC_CFG", "gl", mapOf("stack" to "0,0,0,0,0,0")).dataList
            existing.forEach { row ->
                val cname = row.str("connName")
                val id = row.str("ph1MyId")
                if (cname == connName || cname.startsWith("nxacs_") || cname.startsWith("nx_test") ||
                    (bundle.myFqdn.isNotBlank() && id == bundle.myFqdn)
                ) {
                    val st = row.str("stack")
                    if (st.isNotBlank()) api.dm("DEV2_IPSEC_CFG", "do", mapOf("stack" to st))
                }
            }

            val ipsecPayload = linkedMapOf(
                "stack" to "0,0,0,0,0,0",
                "pstack" to "0,0,0,0,0,0",
                "enable" to "1",
                "connName" to connName,
            )
            ipsecPayload.putAll(bundle.ipsecFields)
            val rIpsec = api.dm("DEV2_IPSEC_CFG", "ao", ipsecPayload)
            if (!rIpsec.success) {
                throw TPLinkApiException("Falha ao aplicar DEV2_IPSEC_CFG (código ${rIpsec.errorCode})")
            }

            // 2. Configure DEV2_MANAGEMENT_SERVER (TR-069 boot wake)
            onStatus("Configurando despertador TR-069 (${bundle.cwmpFields["URL"]})...")
            val cwmpPayload = linkedMapOf(
                "stack" to "0,0,0,0,0,0",
                "enableCWMP" to "1",
            )
            cwmpPayload.putAll(bundle.cwmpFields)
            val rCwmp = api.dm("DEV2_MANAGEMENT_SERVER", "so", cwmpPayload)
            if (!rCwmp.success) {
                throw TPLinkApiException("Falha ao aplicar DEV2_MANAGEMENT_SERVER (código ${rCwmp.errorCode})")
            }

            // 3. Restrict remote SSH and HTTP exclusively to the private management tunnel IP
            val remoteIp = bundle.sshFields["remoteHost"].orEmpty().ifBlank { bundle.mgmtIp }
            onStatus("Restringindo acesso remoto SSH/HTTP exclusivamente para $remoteIp...")
            val sshPayload = linkedMapOf(
                "stack" to "0,0,0,0,0,0",
                "localEnabled" to "1",
                "remoteEnabled" to "1",
                "remoteAll" to "0",
                "remoteHost" to remoteIp,
                "remotePort" to bundle.sshFields["remotePort"].orEmpty().ifBlank { "22" },
                "sessionLifeTime" to bundle.sshFields["sessionLifeTime"].orEmpty().ifBlank { "0" },
            )
            api.dm("DEV2_SSH_CFG", "so", sshPayload)

            val httpIp = bundle.httpFields["remoteHost"].orEmpty().ifBlank { bundle.mgmtIp }
            val httpPayload = linkedMapOf(
                "stack" to "0,0,0,0,0,0",
                "httpRemoteEnabled" to "1",
                "httpRemotePort" to bundle.httpFields["remotePort"].orEmpty().ifBlank { "80" },
                "remoteAll" to "0",
                "remoteHost" to httpIp,
            )
            runCatching { api.dm("DEV2_HTTP_CFG", "so", httpPayload) }

            "Perfil ACS '${bundle.name}' (${bundle.deviceUid}) aplicado ao NX620v com sucesso (túnel ${bundle.mgmtIp})."
        }
    }
}
