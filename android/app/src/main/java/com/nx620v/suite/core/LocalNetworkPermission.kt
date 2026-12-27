package com.nx620v.suite.core

import android.Manifest
import android.app.Activity
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat

/**
 * Runtime permission helper for Android 17 (API 37+) Local Network Protections.
 * Apps targeting SDK 37+ must hold [Manifest.permission.ACCESS_LOCAL_NETWORK] before
 * opening HTTP, SSH, or raw TCP sockets to LAN hosts such as the router.
 */
object LocalNetworkPermission {
    const val REQUIRED_API_LEVEL: Int = 37
    const val PERMISSION: String = Manifest.permission.ACCESS_LOCAL_NETWORK

    fun isRequired(sdkInt: Int = Build.VERSION.SDK_INT): Boolean =
        sdkInt >= REQUIRED_API_LEVEL

    fun isGranted(context: Context, sdkInt: Int = Build.VERSION.SDK_INT): Boolean {
        if (!isRequired(sdkInt)) return true
        return ContextCompat.checkSelfPermission(context, PERMISSION) ==
            PackageManager.PERMISSION_GRANTED
    }

    fun shouldShowRationale(context: Context, sdkInt: Int = Build.VERSION.SDK_INT): Boolean {
        if (!isRequired(sdkInt)) return false
        val activity = context.findActivity() ?: return false
        return ActivityCompat.shouldShowRequestPermissionRationale(activity, PERMISSION)
    }

    fun createAppSettingsIntent(context: Context): Intent =
        Intent(
            Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
            Uri.fromParts("package", context.packageName, null),
        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    private tailrec fun Context.findActivity(): Activity? = when (this) {
        is Activity -> this
        is ContextWrapper -> baseContext.findActivity()
        else -> null
    }
}
