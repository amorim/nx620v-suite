package com.nx620v.suite.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class LocalNetworkPermissionTest {

    @Test
    fun permissionConstantMatchesPlatformName() {
        assertEquals("android.permission.ACCESS_LOCAL_NETWORK", LocalNetworkPermission.PERMISSION)
    }

    @Test
    fun requiredOnlyOnApi37AndAbove() {
        assertFalse(LocalNetworkPermission.isRequired(sdkInt = 28))
        assertFalse(LocalNetworkPermission.isRequired(sdkInt = 35))
        assertFalse(LocalNetworkPermission.isRequired(sdkInt = 36))
        assertTrue(LocalNetworkPermission.isRequired(sdkInt = 37))
        assertTrue(LocalNetworkPermission.isRequired(sdkInt = 38))
    }
}
