package com.nx620v.suite.update

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.os.Build

class UpdateInstallReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != AppUpdater.ACTION_INSTALL_RESULT) return
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        val message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty()

        when (status) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                val confirmIntent: Intent? = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                    intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)
                } else {
                    @Suppress("DEPRECATION")
                    intent.getParcelableExtra(Intent.EXTRA_INTENT)
                }
                if (confirmIntent != null) {
                    confirmIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    runCatching { context.startActivity(confirmIntent) }
                        .onFailure { AppUpdater.notifyInstallEvent(false, "Não foi possível abrir o instalador: ${it.message}") }
                }
            }
            PackageInstaller.STATUS_SUCCESS -> {
                AppUpdater.notifyInstallEvent(true, "Atualização instalada com sucesso.")
            }
            PackageInstaller.STATUS_FAILURE_ABORTED -> {
                AppUpdater.notifyInstallEvent(false, "Instalação cancelada pelo usuário.")
            }
            else -> {
                val detail = message.ifBlank { "Código de status $status" }
                AppUpdater.notifyInstallEvent(false, "Falha na instalação: $detail")
            }
        }
    }
}
