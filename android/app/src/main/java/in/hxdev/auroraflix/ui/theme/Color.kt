package `in`.hxdev.auroraflix.ui.theme

import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import `in`.hxdev.auroraflix.data.local.THEME_CRIMSON
import `in`.hxdev.auroraflix.data.local.THEME_CYAN
import `in`.hxdev.auroraflix.data.local.THEME_GOLD

@Immutable
data class AuroraPalette(
    val id: String,
    val bg: Color,
    val surface: Color,
    val card: Color,
    val elevated: Color,
    val border: Color,
    val borderStrong: Color,
    val accentPrimary: Color,
    val accentBright: Color,
    val accentDeep: Color,
    val accentInk: Color,
    val textPrimary: Color = Color(0xFFFAFAFC),
    val textSecondary: Color = Color(0xFFA6A6B2),
)

val CrimsonPalette = AuroraPalette(
    id = "crimson_cinema",
    bg = Color(0xFF000000),
    surface = Color(0xFF0A0A0E),
    card = Color(0xFF14141A),
    elevated = Color(0xFF1D1D25),
    border = Color(0x33FFFFFF),
    borderStrong = Color(0x99FF3B44),
    accentPrimary = Color(0xFFE50914),
    accentBright = Color(0xFFFF4D58),
    accentDeep = Color(0xFFB20710),
    accentInk = Color(0xFFFFFFFF),
)

val CyanPalette = AuroraPalette(
    id = "electric_aurora",
    bg = Color(0xFF05070C),
    surface = Color(0xFF0C1018),
    card = Color(0xFF121824),
    elevated = Color(0xFF1B2333),
    border = Color(0x4038BDF8),
    borderStrong = Color(0x997DD3FC),
    accentPrimary = Color(0xFF0EA5E9),
    accentBright = Color(0xFF38BDF8),
    accentDeep = Color(0xFF0369A1),
    accentInk = Color(0xFF04131E),
)

val GoldPalette = AuroraPalette(
    id = THEME_GOLD,
    bg = Color(0xFF040406),
    surface = Color(0xFF0A0A0E),
    card = Color(0xFF13131A),
    elevated = Color(0xFF1C1B24),
    border = Color(0x52D4AF37),
    borderStrong = Color(0xCCF6DF8A),
    accentPrimary = Color(0xFFD4AF37),
    accentBright = Color(0xFFF6DF8A),
    accentDeep = Color(0xFF9E7818),
    accentInk = Color(0xFF0B0904),
    textPrimary = Color(0xFFFAF7F0),
    textSecondary = Color(0xFFA8A194),
)

fun paletteForTheme(themeId: String): AuroraPalette = when (themeId) {
    THEME_CRIMSON -> CrimsonPalette
    THEME_CYAN -> CyanPalette
    THEME_GOLD -> GoldPalette
    else -> GoldPalette
}

val LocalAuroraPalette = staticCompositionLocalOf { GoldPalette }

val ObsidianBg: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.bg
val ObsidianSurface: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.surface
val ObsidianCard: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.card
val ObsidianElevated: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.elevated
val GlassBorderSoft = Color(0x18FFFFFF)
val GoldBorder: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.border
val GoldBorderStrong: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.borderStrong

val GoldPrimary: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.accentPrimary
val GoldBright: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.accentBright
val GoldDeep: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.accentDeep
val GoldInk: Color @Composable @ReadOnlyComposable get() = LocalAuroraPalette.current.accentInk

val GoldGlossBrush: Brush
    @Composable get() = Brush.verticalGradient(
        0.0f to GoldBright,
        0.52f to GoldPrimary,
        1.0f to GoldDeep,
    )

val ObsidianGlossBrush: Brush
    @Composable get() = Brush.verticalGradient(
        0.0f to ObsidianElevated.copy(alpha = 0.92f),
        1.0f to ObsidianSurface.copy(alpha = 0.88f),
    )

val TextPrimary = Color(0xFFFAFAFC)
val TextSecondary = Color(0xFFA6A6B2)
val StatusEmerald = Color(0xFF10B981)
val StatusDanger = Color(0xFFEF4444)
