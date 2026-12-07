package `in`.hxdev.auroraflix.ui.theme

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.data.local.THEME_GOLD

@Composable
fun AuroraFlixTheme(
    themeId: String = THEME_GOLD,
    content: @Composable () -> Unit,
) {
    val palette = paletteForTheme(themeId)
    val colorScheme = darkColorScheme(
        primary = palette.accentPrimary,
        onPrimary = palette.accentInk,
        primaryContainer = palette.accentDeep,
        onPrimaryContainer = palette.accentBright,
        secondary = palette.accentBright,
        onSecondary = palette.accentInk,
        background = palette.bg,
        onBackground = palette.textPrimary,
        surface = palette.surface,
        onSurface = palette.textPrimary,
        surfaceVariant = palette.elevated,
        onSurfaceVariant = palette.textSecondary,
        outline = palette.border,
        error = StatusDanger,
    )

    val typography = Typography(
        displaySmall = TextStyle(
            fontWeight = FontWeight.ExtraBold,
            fontSize = 30.sp,
            lineHeight = 36.sp,
            letterSpacing = (-0.5).sp,
            color = palette.textPrimary,
        ),
        headlineSmall = TextStyle(
            fontWeight = FontWeight.Bold,
            fontSize = 22.sp,
            lineHeight = 28.sp,
            color = palette.textPrimary,
        ),
        titleLarge = TextStyle(
            fontWeight = FontWeight.Bold,
            fontSize = 19.sp,
            lineHeight = 24.sp,
            color = palette.textPrimary,
        ),
        titleMedium = TextStyle(
            fontWeight = FontWeight.SemiBold,
            fontSize = 15.sp,
            lineHeight = 20.sp,
            color = palette.textPrimary,
        ),
        bodyMedium = TextStyle(
            fontWeight = FontWeight.Normal,
            fontSize = 14.sp,
            lineHeight = 20.sp,
            color = palette.textSecondary,
        ),
        labelMedium = TextStyle(
            fontWeight = FontWeight.SemiBold,
            fontSize = 11.sp,
            lineHeight = 14.sp,
            letterSpacing = 0.4.sp,
            color = palette.accentBright,
        ),
    )

    CompositionLocalProvider(LocalAuroraPalette provides palette) {
        MaterialTheme(
            colorScheme = colorScheme,
            typography = typography,
            content = content,
        )
    }
}
