package com.nx620v.suite.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color

// Semantic signal & status accents matching Web M3 theme (m3Theme.ts)
val SignalGood = Color(0xFF1B7F46)
val SignalFair = Color(0xFFD97706)
val SignalPoor = Color(0xFFDC2626)
val AccentCyan = Color(0xFF0284C7)

data class NxSemanticColors(
    val success: Color,
    val successContainer: Color,
    val onSuccessContainer: Color,
    val warning: Color,
    val warningContainer: Color,
    val onWarningContainer: Color,
    val info: Color,
    val infoContainer: Color,
    val onInfoContainer: Color,
)

private val LightSemanticColors = NxSemanticColors(
    success = Color(0xFF1B7F46),
    successContainer = Color(0xFFC8F1D5),
    onSuccessContainer = Color(0xFF073B1D),
    warning = Color(0xFFA15C00),
    warningContainer = Color(0xFFFFDEA6),
    onWarningContainer = Color(0xFF2B1700),
    info = Color(0xFF026AA7),
    infoContainer = Color(0xFFCBE7FF),
    onInfoContainer = Color(0xFF001E30),
)

private val DarkSemanticColors = NxSemanticColors(
    success = Color(0xFF6EE7B7),
    successContainer = Color(0xFF14532D),
    onSuccessContainer = Color(0xFFBBF7D0),
    warning = Color(0xFFFBBF24),
    warningContainer = Color(0xFF5C3B00),
    onWarningContainer = Color(0xFFFFDEA6),
    info = Color(0xFF7DD3FC),
    infoContainer = Color(0xFF004A6E),
    onInfoContainer = Color(0xFFCBE7FF),
)

val LocalNxSemanticColors = staticCompositionLocalOf { DarkSemanticColors }

// Exact Material 3 tonal palette aligned 1:1 with Web UI (web/frontend/src/theme/m3Theme.ts)
private val DarkScheme = darkColorScheme(
    primary = Color(0xFFADC6FF),
    onPrimary = Color(0xFF002E69),
    primaryContainer = Color(0xFF1B438F),
    onPrimaryContainer = Color(0xFFD8E2FF),
    secondary = Color(0xFFBFC6DC),
    onSecondary = Color(0xFF293041),
    secondaryContainer = Color(0xFF3E4759),
    onSecondaryContainer = Color(0xFFDBE2F9),
    tertiary = Color(0xFFDDBCE0),
    onTertiary = Color(0xFF3F2844),
    tertiaryContainer = Color(0xFF573E5C),
    onTertiaryContainer = Color(0xFFFAD8FD),
    background = Color(0xFF111318),
    onBackground = Color(0xFFE2E2E9),
    surface = Color(0xFF111318),
    onSurface = Color(0xFFE2E2E9),
    surfaceDim = Color(0xFF111318),
    surfaceContainerLowest = Color(0xFF0C0E13),
    surfaceContainerLow = Color(0xFF191C20),
    surfaceContainer = Color(0xFF1D2024),
    surfaceContainerHigh = Color(0xFF282A2F),
    surfaceContainerHighest = Color(0xFF33353A),
    surfaceVariant = Color(0xFF282A2F),
    onSurfaceVariant = Color(0xFFC4C6D0),
    outline = Color(0xFF8E9099),
    outlineVariant = Color(0xFF44474E),
    error = Color(0xFFFFB4AB),
    onError = Color(0xFF690005),
    errorContainer = Color(0xFF93000A),
    onErrorContainer = Color(0xFFFFDAD6),
)

private val LightScheme = lightColorScheme(
    primary = Color(0xFF355CA8),
    onPrimary = Color(0xFFFFFFFF),
    primaryContainer = Color(0xFFD8E2FF),
    onPrimaryContainer = Color(0xFF001A41),
    secondary = Color(0xFF575E71),
    onSecondary = Color(0xFFFFFFFF),
    secondaryContainer = Color(0xFFDBE2F9),
    onSecondaryContainer = Color(0xFF141B2C),
    tertiary = Color(0xFF705575),
    onTertiary = Color(0xFFFFFFFF),
    tertiaryContainer = Color(0xFFFAD8FD),
    onTertiaryContainer = Color(0xFF29132E),
    background = Color(0xFFF9F9FF),
    onBackground = Color(0xFF191C20),
    surface = Color(0xFFF9F9FF),
    onSurface = Color(0xFF191C20),
    surfaceDim = Color(0xFFD9D9E0),
    surfaceContainerLowest = Color(0xFFFFFFFF),
    surfaceContainerLow = Color(0xFFF3F3FA),
    surfaceContainer = Color(0xFFEDEDF4),
    surfaceContainerHigh = Color(0xFFE7E8EE),
    surfaceContainerHighest = Color(0xFFE2E2E9),
    surfaceVariant = Color(0xFFE7E8EE),
    onSurfaceVariant = Color(0xFF44474E),
    outline = Color(0xFF74777F),
    outlineVariant = Color(0xFFC4C6D0),
    error = Color(0xFFBA1A1A),
    onError = Color(0xFFFFFFFF),
    errorContainer = Color(0xFFFFDAD6),
    onErrorContainer = Color(0xFF410002),
)

@Composable
fun NX620vTheme(
    darkTheme: Boolean = isSystemInDarkTheme(),
    content: @Composable () -> Unit,
) {
    val scheme = if (darkTheme) DarkScheme else LightScheme
    val semantics = if (darkTheme) DarkSemanticColors else LightSemanticColors
    CompositionLocalProvider(LocalNxSemanticColors provides semantics) {
        MaterialTheme(
            colorScheme = scheme,
            content = content,
        )
    }
}

fun rsrpColor(rsrp: Double?): Color = when {
    rsrp == null -> Color.Gray
    rsrp >= -90.0 -> SignalGood
    rsrp >= -105.0 -> SignalFair
    else -> SignalPoor
}

fun sinrColor(sinr: Double?): Color = when {
    sinr == null -> Color.Gray
    sinr >= 13.0 -> SignalGood
    sinr >= 3.0 -> SignalFair
    else -> SignalPoor
}
