package com.nx620v.suite.core

import java.math.BigInteger
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.spec.IvParameterSpec
import javax.crypto.spec.SecretKeySpec

/**
 * Cryptographic primitives for TP-Link BBA 3.0 `/cgi_gdpr?9` protocol:
 * - MD5(username + password) hex digest
 * - AES-128-CBC with PKCS7 padding (PKCS5Padding on JVM/Android)
 * - Unpadded RSA-512 (64-byte zero-right-padded blocks, modPow -> 128 lowercase hex chars)
 */
object TPLinkGdprCrypto {

    private val secureRandom = SecureRandom()

    fun md5Hex(input: String): String {
        val digest = MessageDigest.getInstance("MD5").digest(input.toByteArray(Charsets.UTF_8))
        return digest.joinToString("") { "%02x".format(it) }
    }

    fun randomAsciiDigits(length: Int = 16): String {
        val chars = CharArray(length) { ('0'.code + secureRandom.nextInt(10)).toChar() }
        return String(chars)
    }

    fun base64Encode(text: String): String =
        Base64.getEncoder().encodeToString(text.toByteArray(Charsets.UTF_8))

    fun aesEncrypt(plaintext: String, keyAscii16: String, ivAscii16: String): String {
        val keyBytes = keyAscii16.toByteArray(Charsets.US_ASCII)
        val ivBytes = ivAscii16.toByteArray(Charsets.US_ASCII)
        require(keyBytes.size == 16 && ivBytes.size == 16) { "AES key and IV must be 16 ASCII bytes" }
        val cipher = Cipher.getInstance("AES/CBC/PKCS5Padding")
        cipher.init(Cipher.ENCRYPT_MODE, SecretKeySpec(keyBytes, "AES"), IvParameterSpec(ivBytes))
        val encrypted = cipher.doFinal(plaintext.toByteArray(Charsets.UTF_8))
        return Base64.getEncoder().encodeToString(encrypted)
    }

    fun aesDecrypt(base64Ciphertext: String, keyAscii16: String, ivAscii16: String): String {
        val keyBytes = keyAscii16.toByteArray(Charsets.US_ASCII)
        val ivBytes = ivAscii16.toByteArray(Charsets.US_ASCII)
        require(keyBytes.size == 16 && ivBytes.size == 16) { "AES key and IV must be 16 ASCII bytes" }
        val cleaned = base64Ciphertext.trim().replace("\r", "").replace("\n", "")
        val raw = Base64.getDecoder().decode(cleaned)
        val cipher = Cipher.getInstance("AES/CBC/PKCS5Padding")
        cipher.init(Cipher.DECRYPT_MODE, SecretKeySpec(keyBytes, "AES"), IvParameterSpec(ivBytes))
        val decrypted = cipher.doFinal(raw)
        return String(decrypted, Charsets.UTF_8)
    }

    /**
     * TP-Link RSA-512 nopad signature: splits UTF-8 plaintext into 64-byte chunks,
     * right-pads the final chunk with 0x00, computes c = m^e mod n, formats each block
     * as 128 lowercase hex characters, and concatenates them.
     */
    fun rsaEncryptNopad512(plaintext: String, nHex: String, eHex: String): String {
        val n = BigInteger(nHex.trim(), 16)
        val e = BigInteger(eHex.trim(), 16)
        val raw = plaintext.toByteArray(Charsets.UTF_8)
        val out = StringBuilder()
        var offset = 0
        while (offset < raw.size) {
            val block = ByteArray(64)
            val len = minOf(64, raw.size - offset)
            System.arraycopy(raw, offset, block, 0, len)
            val m = BigInteger(1, block)
            val c = m.modPow(e, n)
            out.append(c.toString(16).padStart(128, '0').lowercase())
            offset += 64
        }
        return out.toString()
    }
}
