package com.nx620v.suite.update

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import com.nx620v.suite.BuildConfig
import com.nx620v.suite.data.UpdateRelease
import com.nx620v.suite.data.UpdateStatus
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.io.FileOutputStream
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

class AppUpdater(private val context: Context) {
    private val appContext = context.applicationContext
    private val httpClient = OkHttpClient.Builder()
        .connectTimeout(12, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .callTimeout(180, TimeUnit.SECONDS)
        .followRedirects(true)
        .build()

    fun checkForUpdate(currentVersionCode: Int = BuildConfig.VERSION_CODE): UpdateRelease? {
        val url = "https://api.github.com/repos/${BuildConfig.GITHUB_REPO}/releases/latest"
        val req = Request.Builder()
            .url(url)
            .header("Accept", "application/vnd.github+json")
            .header("User-Agent", "nx620v-suite/${BuildConfig.VERSION_NAME}")
            .get()
            .build()
        val body = httpClient.newCall(req).execute().use { resp ->
            if (!resp.isSuccessful) error("GitHub API HTTP ${resp.code}")
            resp.body.string()
        }
        val release = parseGitHubReleaseJson(body) ?: return null
        return if (release.versionCode > currentVersionCode) release else null
    }

    fun canInstallPackages(): Boolean = appContext.packageManager.canRequestPackageInstalls()

    fun createInstallPermissionIntent(): Intent =
        Intent(
            Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
            Uri.parse("package:${appContext.packageName}"),
        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    /**
     * Downloads APK, verifies size + SHA-256 + package/signature compatibility, builds `base.dm`,
     * and pre-stages a `PackageInstaller.Session` ready for instant commit.
     */
    fun downloadAndStage(
        release: UpdateRelease,
        onStatus: (UpdateStatus) -> Unit,
    ): Int {
        require(isAllowedHttpsUrl(release.apkUrl)) { "URL do APK inválida ou insegura (esperado HTTPS)." }
        val updatesDir = File(appContext.cacheDir, "updates").apply { mkdirs() }
        // Clean old cached APKs
        updatesDir.listFiles()?.forEach { f ->
            if (f.name != "update_${release.versionCode}.apk") f.delete()
        }
        val apkFile = File(updatesDir, "update_${release.versionCode}.apk")
        val tmpFile = File(updatesDir, "update_${release.versionCode}.apk.part")

        if (!apkFile.isFile || release.apkSize <= 0L || apkFile.length() != release.apkSize) {
            val req = Request.Builder()
                .url(release.apkUrl)
                .header("User-Agent", "nx620v-suite/${BuildConfig.VERSION_NAME}")
                .get()
                .build()
            try {
                httpClient.newCall(req).execute().use { resp ->
                    if (!resp.request.url.isHttps) error("Redirecionamento inseguro para HTTP bloqueado.")
                    if (!resp.isSuccessful) error("Erro ao baixar APK (HTTP ${resp.code})")
                    val body = resp.body
                    val total = body.contentLength().takeIf { it > 0L } ?: release.apkSize
                    var downloaded = 0L
                    var lastEmitMs = 0L
                    body.byteStream().use { input ->
                        FileOutputStream(tmpFile).use { output ->
                            val buf = ByteArray(64 * 1024)
                            while (true) {
                                val n = input.read(buf)
                                if (n < 0) break
                                output.write(buf, 0, n)
                                downloaded += n
                                val now = System.currentTimeMillis()
                                if (now - lastEmitMs >= 120L || (total > 0L && downloaded >= total)) {
                                    lastEmitMs = now
                                    onStatus(UpdateStatus.Downloading(release, downloaded, total))
                                }
                            }
                        }
                    }
                }
                val actualLen = tmpFile.length()
                if (release.apkSize > 0L && actualLen != release.apkSize) {
                    tmpFile.delete()
                    error("Tamanho do APK baixado não confere ($actualLen vs ${release.apkSize} bytes).")
                }
                if (!tmpFile.renameTo(apkFile)) {
                    tmpFile.copyTo(apkFile, overwrite = true)
                    tmpFile.delete()
                }
            } catch (t: Throwable) {
                tmpFile.delete()
                throw t
            }
        }

        // SHA-256 verification is fail-closed when a .sha256 sidecar is published
        if (!release.sha256Url.isNullOrBlank()) {
            require(isAllowedHttpsUrl(release.sha256Url)) { "URL do checksum SHA-256 inválida ou insegura." }
            onStatus(UpdateStatus.Staging(release, "Verificando SHA-256…"))
            val expectedHash = fetchExpectedSha256(release.sha256Url)
                ?: run {
                    apkFile.delete()
                    error("Não foi possível validar o arquivo SHA-256 da release.")
                }
            val actualHash = sha256File(apkFile)
            if (!actualHash.equals(expectedHash, ignoreCase = true)) {
                apkFile.delete()
                error("Falha na verificação SHA-256 do APK baixado.")
            }
        }

        // Verify APK package name & signing certificate against installed app
        onStatus(UpdateStatus.Staging(release, "Validando assinatura do APK…"))
        verifyApkSignature(apkFile)

        // Build base.dm dex metadata for ART AOT compilation during install
        onStatus(UpdateStatus.Staging(release, "Preparando sessão PackageInstaller + perfil ART…"))
        val dmBytes = DexMetadata.buildFromApk(apkFile)

        val installer = appContext.packageManager.packageInstaller
        abandonStaleSessions(installer)

        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(appContext.packageName)
            setSize(apkFile.length() + (dmBytes?.size?.toLong() ?: 0L))
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                setPackageSource(PackageInstaller.PACKAGE_SOURCE_DOWNLOADED_FILE)
            }
        }
        val sessionId = installer.createSession(params)
        try {
            installer.openSession(sessionId).use { session ->
                session.openWrite("base.apk", 0, apkFile.length()).use { out ->
                    apkFile.inputStream().use { input ->
                        input.copyTo(out, bufferSize = 64 * 1024)
                    }
                    session.fsync(out)
                }
                if (dmBytes != null && dmBytes.isNotEmpty()) {
                    session.openWrite("base.dm", 0, dmBytes.size.toLong()).use { out ->
                        out.write(dmBytes)
                        session.fsync(out)
                    }
                }
            }
        } catch (t: Throwable) {
            runCatching { installer.abandonSession(sessionId) }
            throw t
        }
        return sessionId
    }

    fun commitSession(sessionId: Int) {
        val installer = appContext.packageManager.packageInstaller
        val intent = Intent(appContext, UpdateInstallReceiver::class.java).apply {
            action = ACTION_INSTALL_RESULT
        }
        val flags = PendingIntent.FLAG_UPDATE_CURRENT or
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) PendingIntent.FLAG_MUTABLE else 0
        val pendingIntent = PendingIntent.getBroadcast(appContext, sessionId, intent, flags)
        installer.openSession(sessionId).use { session ->
            session.commit(pendingIntent.intentSender)
        }
    }

    fun abandonSession(sessionId: Int) {
        runCatching { appContext.packageManager.packageInstaller.abandonSession(sessionId) }
    }

    fun cleanupDownloadedApks() {
        runCatching {
            File(appContext.cacheDir, "updates").listFiles()?.forEach { it.delete() }
        }
    }

    private fun abandonStaleSessions(installer: PackageInstaller) {
        runCatching {
            installer.mySessions.forEach { info ->
                runCatching { installer.abandonSession(info.sessionId) }
            }
        }
    }

    private fun fetchExpectedSha256(url: String): String? {
        return runCatching {
            val req = Request.Builder()
                .url(url)
                .header("User-Agent", "nx620v-suite/${BuildConfig.VERSION_NAME}")
                .get()
                .build()
            httpClient.newCall(req).execute().use { resp ->
                if (!resp.request.url.isHttps || !resp.isSuccessful) return null
                val txt = resp.body.string().trim()
                Regex("""^(?:sha256:)?([0-9a-fA-F]{64})(?:\s+.*)?$""").find(txt)?.groupValues?.get(1)?.lowercase()
            }
        }.getOrNull()
    }

    private fun verifyApkSignature(apkFile: File) {
        val pm = appContext.packageManager
        val flags = PackageManager.GET_SIGNING_CERTIFICATES
        val apkInfo = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            pm.getPackageArchiveInfo(apkFile.absolutePath, PackageManager.PackageInfoFlags.of(flags.toLong()))
        } else {
            @Suppress("DEPRECATION")
            pm.getPackageArchiveInfo(apkFile.absolutePath, flags)
        } ?: error("Arquivo APK inválido ou corrompido.")

        if (apkInfo.packageName != appContext.packageName) {
            error("Pacote incompatível (${apkInfo.packageName} vs ${appContext.packageName}). Instale via GitHub Releases.")
        }

        val installedInfo = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            pm.getPackageInfo(appContext.packageName, PackageManager.PackageInfoFlags.of(flags.toLong()))
        } else {
            @Suppress("DEPRECATION")
            pm.getPackageInfo(appContext.packageName, flags)
        }

        val apkSi = apkInfo.signingInfo ?: error("Assinatura do APK ausente.")
        val instSi = installedInfo.signingInfo ?: error("Assinatura da instalação atual indisponível.")
        val apkCurrent = apkSi.apkContentsSigners.orEmpty().map { sha256Bytes(it.toByteArray()) }.toSet()
        val instCurrent = instSi.apkContentsSigners.orEmpty().map { sha256Bytes(it.toByteArray()) }.toSet()
        if (apkCurrent.isEmpty() || instCurrent.isEmpty()) {
            error("Assinatura do APK vazia ou ilegível.")
        }
        val match = if (apkSi.hasMultipleSigners() || instSi.hasMultipleSigners()) {
            apkCurrent == instCurrent
        } else {
            val apkHistory = apkSi.signingCertificateHistory.orEmpty().map { sha256Bytes(it.toByteArray()) }.toSet() + apkCurrent
            (instCurrent intersect apkHistory).isNotEmpty()
        }
        if (!match) {
            error("Assinatura do APK difere da instalação atual. Desinstale a versão de teste ou instale manualmente pelo GitHub.")
        }
    }

    private fun sha256File(file: File): String {
        val md = MessageDigest.getInstance("SHA-256")
        file.inputStream().use { input ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buf)
                if (n < 0) break
                md.update(buf, 0, n)
            }
        }
        return md.digest().joinToString("") { "%02x".format(it) }
    }

    private fun sha256Bytes(bytes: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }

    companion object {
        internal const val ACTION_INSTALL_RESULT = "com.nx620v.suite.ACTION_UPDATE_INSTALL_RESULT"
        private val json = Json { ignoreUnknownKeys = true; isLenient = true }

        @Volatile
        var installEventListener: ((Boolean, String) -> Unit)? = null

        fun notifyInstallEvent(success: Boolean, message: String) {
            installEventListener?.invoke(success, message)
        }

        fun isAllowedHttpsUrl(url: String): Boolean {
            val u = url.trim()
            if (!u.startsWith("https://", ignoreCase = true)) return false
            return u.none { it.code <= 0x20 || it.code == 0x7F }
        }

        fun parseVersionCode(tagOrVersion: String): Int {
            val clean = tagOrVersion.trim().removePrefix("v").removePrefix("V")
            val m = Regex("""^(\d+)\.(\d+)(?:\.(\d+))?(?:-[A-Za-z0-9._-]+)?$""").matchEntire(clean) ?: return 0
            val major = m.groupValues[1].toIntOrNull() ?: return 0
            val minor = m.groupValues[2].toIntOrNull() ?: return 0
            val patch = m.groupValues[3].takeIf { it.isNotEmpty() }?.toIntOrNull() ?: 0
            if (major < 0 || minor !in 0..99 || patch !in 0..99 || major > 200_000) return 0
            return major * 10_000 + minor * 100 + patch
        }

        fun parseGitHubReleaseJson(rawJson: String): UpdateRelease? {
            return runCatching {
                val obj = json.parseToJsonElement(rawJson).jsonObject
                val tag = obj["tag_name"]?.jsonPrimitive?.contentOrNull?.trim().orEmpty()
                val versionCode = parseVersionCode(tag)
                if (versionCode <= 0) return null
                val versionName = tag.removePrefix("v").removePrefix("V")
                val assets = obj["assets"]?.jsonArray.orEmpty()
                var apkName = ""
                var apkUrl = ""
                var apkSize = 0L
                val shaAssets = linkedMapOf<String, String>()
                for (el in assets) {
                    val a = el.jsonObject
                    val name = a["name"]?.jsonPrimitive?.contentOrNull.orEmpty()
                    val dlUrl = a["browser_download_url"]?.jsonPrimitive?.contentOrNull.orEmpty()
                    if (name.endsWith(".apk", ignoreCase = true) && apkUrl.isEmpty() && isAllowedHttpsUrl(dlUrl)) {
                        apkName = name
                        apkUrl = dlUrl
                        apkSize = a["size"]?.jsonPrimitive?.longOrNull ?: 0L
                    } else if (name.endsWith(".apk.sha256", ignoreCase = true) && isAllowedHttpsUrl(dlUrl)) {
                        shaAssets[name.lowercase()] = dlUrl
                    }
                }
                if (apkUrl.isEmpty()) return null
                val sha256Url = shaAssets["${apkName.lowercase()}.sha256"]
                    ?: shaAssets.values.singleOrNull()
                UpdateRelease(
                    versionName = versionName,
                    versionCode = versionCode,
                    tagName = tag,
                    releaseNotes = obj["body"]?.jsonPrimitive?.contentOrNull.orEmpty().take(6000),
                    releaseUrl = obj["html_url"]?.jsonPrimitive?.contentOrNull.orEmpty().takeIf(::isAllowedHttpsUrl).orEmpty(),
                    apkUrl = apkUrl,
                    apkSize = apkSize,
                    sha256Url = sha256Url,
                    publishedAt = obj["published_at"]?.jsonPrimitive?.contentOrNull.orEmpty(),
                )
            }.getOrNull()
        }
    }
}
