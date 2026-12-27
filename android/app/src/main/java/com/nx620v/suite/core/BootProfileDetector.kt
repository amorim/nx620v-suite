package com.nx620v.suite.core

import com.nx620v.suite.data.RebootPromptState
import com.nx620v.suite.data.SavedBootProfile
import kotlin.math.abs

data class BootDetectionOutcome(
    val rebootDetected: Boolean,
    val newLastUptimeSec: Long?,
    val newLastBootEpochSec: Long?,
    val newDismissedBootEpochSec: Long?,
    val prompt: RebootPromptState,
)

object BootProfileDetector {
    private const val UPTIME_DROP_MARGIN_SEC = 15L
    private const val BOOT_EPOCH_SHIFT_SEC = 90L

    fun evaluate(
        uptimeSec: Long?,
        nowEpochSec: Long,
        lastUptimeSec: Long?,
        lastBootEpochSec: Long?,
        dismissedBootEpochSec: Long?,
        profile: SavedBootProfile,
    ): BootDetectionOutcome {
        var effBootEpoch = lastBootEpochSec
        var effDismissed = dismissedBootEpochSec
        var rebootDetected = false

        if (uptimeSec != null && uptimeSec >= 0L) {
            val currentBootEpoch = nowEpochSec - uptimeSec
            if (effBootEpoch == null) {
                // First observation: record baseline without falsely triggering prompt
                effBootEpoch = currentBootEpoch
                effDismissed = currentBootEpoch
            } else {
                val uptimeDropped = lastUptimeSec != null && (uptimeSec + UPTIME_DROP_MARGIN_SEC) < lastUptimeSec
                val epochShifted = abs(currentBootEpoch - effBootEpoch) > BOOT_EPOCH_SHIFT_SEC
                if (uptimeDropped || epochShifted) {
                    rebootDetected = true
                    effBootEpoch = currentBootEpoch
                }
            }
        }

        val items = profile.toPromptItems()
        val pending = items.isNotEmpty() &&
            effBootEpoch != null &&
            (effDismissed == null || abs(effBootEpoch - effDismissed) > BOOT_EPOCH_SHIFT_SEC)

        return BootDetectionOutcome(
            rebootDetected = rebootDetected,
            newLastUptimeSec = uptimeSec ?: lastUptimeSec,
            newLastBootEpochSec = effBootEpoch,
            newDismissedBootEpochSec = effDismissed,
            prompt = RebootPromptState(
                pending = pending,
                bootEpochSec = effBootEpoch,
                items = items,
            ),
        )
    }
}
