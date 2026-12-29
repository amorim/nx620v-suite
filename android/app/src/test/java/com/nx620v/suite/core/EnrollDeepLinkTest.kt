package com.nx620v.suite.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Base64

class EnrollDeepLinkTest {

    private fun makeTicket(
        enrollUrl: String = "https://203.0.113.10:8443",
        label: String = "Casa do Joao",
        exp: String = "2099-01-01T00:00:00Z",
    ): String {
        val json = """{"v":2,"code":"NXINV-1234","enroll_url":"$enrollUrl","mldsa_sha256":"abc","exp":"$exp","label":"$label"}"""
        return "nxinv1." + Base64.getUrlEncoder().withoutPadding().encodeToString(json.toByteArray(Charsets.UTF_8))
    }

    @Test
    fun parsesCustomSchemeWithHost() {
        val ticket = makeTicket()
        val parsed = EnrollDeepLink.parseUri("nx620v://enroll?t=$ticket&host=192.168.1.1")
        assertNotNull(parsed)
        assertEquals(ticket, parsed!!.ticket)
        assertEquals("192.168.1.1", parsed.routerHost)
        assertEquals("https://203.0.113.10:8443", parsed.enrollUrl)
        assertEquals("Casa do Joao", parsed.label)
        assertFalse(parsed.expired)
    }

    @Test
    fun parsesHttpPathAndLegacyHashUrls() {
        val ticket = makeTicket()
        val clean = EnrollDeepLink.parseUri("http://192.168.1.1:8620/enroll?t=$ticket")
        assertNotNull(clean)
        assertEquals(ticket, clean!!.ticket)
        assertEquals("192.168.1.1", clean.routerHost)

        val legacy = EnrollDeepLink.parseUri("https://192.168.50.1:8620/#/enroll?t=$ticket")
        assertNotNull(legacy)
        assertEquals(ticket, legacy!!.ticket)
        assertEquals("192.168.50.1", legacy.routerHost)
    }

    @Test
    fun marksExpiredInviteAndRejectsInvalid() {
        val expiredTicket = makeTicket(exp = "2020-01-01T00:00:00Z")
        val parsed = EnrollDeepLink.parseUri("nx620v://enroll?t=$expiredTicket")
        assertNotNull(parsed)
        assertTrue(parsed!!.expired)

        assertNull(EnrollDeepLink.parseUri("https://192.168.1.1:8620/"))
        assertNull(EnrollDeepLink.parseUri("nx620v://enroll?t=invalid"))
    }
}
