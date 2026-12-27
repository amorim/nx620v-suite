package com.nx620v.suite.update

import java.io.ByteArrayOutputStream
import java.io.File
import java.util.zip.CRC32
import java.util.zip.ZipEntry
import java.util.zip.ZipFile
import java.util.zip.ZipOutputStream

/**
 * Extracts ART baseline profiles (`assets/dexopt/baseline.prof` + `baseline.profm`)
 * from a verified APK and packages them into a `base.dm` (Dex Metadata) archive
 * so Android `installd`/`dexopt` performs AOT compilation during OTA installation.
 */
object DexMetadata {
    private val PROF_MAGIC = byteArrayOf('p'.code.toByte(), 'r'.code.toByte(), 'o'.code.toByte(), 0)
    private val PROFM_MAGIC = byteArrayOf('p'.code.toByte(), 'r'.code.toByte(), 'm'.code.toByte(), 0)

    fun buildFromApk(apkFile: File): ByteArray? {
        return runCatching {
            ZipFile(apkFile).use { zip ->
                val profEntry = zip.getEntry("assets/dexopt/baseline.prof") ?: return null
                val profBytes = zip.getInputStream(profEntry).use { it.readBytes() }
                if (profBytes.size < 8 || !hasProfMagic(profBytes)) return null

                val profmEntry = zip.getEntry("assets/dexopt/baseline.profm")
                val profmBytes = profmEntry?.let { e ->
                    zip.getInputStream(e).use { it.readBytes() }
                        .takeIf { it.size >= 8 && hasMagic(it, PROFM_MAGIC) }
                }

                buildDmArchive(profBytes, profmBytes)
            }
        }.getOrNull()
    }

    internal fun buildDmArchive(profBytes: ByteArray, profmBytes: ByteArray?): ByteArray {
        val baos = ByteArrayOutputStream(profBytes.size + (profmBytes?.size ?: 0) + 512)
        ZipOutputStream(baos).use { zos ->
            writeStoredEntry(zos, "primary.prof", profBytes)
            if (profmBytes != null && profmBytes.isNotEmpty()) {
                writeStoredEntry(zos, "primary.profm", profmBytes)
            }
        }
        return baos.toByteArray()
    }

    private fun writeStoredEntry(zos: ZipOutputStream, name: String, data: ByteArray) {
        val crc = CRC32().apply { update(data) }.value
        val entry = ZipEntry(name).apply {
            method = ZipEntry.STORED
            size = data.size.toLong()
            compressedSize = data.size.toLong()
            this.crc = crc
        }
        zos.putNextEntry(entry)
        zos.write(data)
        zos.closeEntry()
    }

    private fun hasProfMagic(bytes: ByteArray): Boolean = hasMagic(bytes, PROF_MAGIC)

    private fun hasMagic(bytes: ByteArray, magic: ByteArray): Boolean {
        if (bytes.size < magic.size) return false
        for (i in magic.indices) {
            if (bytes[i] != magic[i]) return false
        }
        return true
    }
}
