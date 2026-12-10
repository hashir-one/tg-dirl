package `in`.hxdev.auroraflix.ui.components

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.AutoAwesome
import androidx.compose.material.icons.rounded.Bolt
import androidx.compose.material.icons.rounded.Bookmark
import androidx.compose.material.icons.rounded.BookmarkBorder
import androidx.compose.material.icons.rounded.ChildCare
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Diamond
import androidx.compose.material.icons.rounded.Download
import androidx.compose.material.icons.rounded.Home
import androidx.compose.material.icons.rounded.Movie
import androidx.compose.material.icons.rounded.Person
import androidx.compose.material.icons.rounded.PlayArrow
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material.icons.rounded.Star
import androidx.compose.material.icons.rounded.WorkspacePremium
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import coil.compose.SubcomposeAsyncImage
import coil.request.ImageRequest
import `in`.hxdev.auroraflix.data.model.CatalogTitleDto
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldDeep
import `in`.hxdev.auroraflix.ui.theme.GoldGlossBrush
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.ObsidianElevated
import `in`.hxdev.auroraflix.ui.theme.ObsidianSurface
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import java.util.Locale
import kotlin.math.cos
import kotlin.math.sin

@Composable
fun AuroraPosterImage(
    primaryUrl: String,
    fallbackUrl: String,
    title: String,
    modifier: Modifier = Modifier,
    contentScale: ContentScale = ContentScale.Crop,
) {
    val context = LocalContext.current
    var useFallback by remember(primaryUrl, fallbackUrl) { mutableStateOf(false) }
    val activeUrl = if (!useFallback && primaryUrl.isNotBlank()) primaryUrl else fallbackUrl

    if (activeUrl.isBlank()) {
        ArtworkPlaceholder(title = title, modifier = modifier)
        return
    }

    SubcomposeAsyncImage(
        model = ImageRequest.Builder(context)
            .data(activeUrl)
            .crossfade(true)
            .build(),
        contentDescription = title,
        contentScale = contentScale,
        modifier = modifier.background(ObsidianElevated),
        loading = {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(
                        Brush.verticalGradient(listOf(ObsidianElevated, ObsidianCard))
                    )
            )
        },
        error = {
            if (!useFallback && fallbackUrl.isNotBlank() && fallbackUrl != primaryUrl) {
                useFallback = true
            }
            ArtworkPlaceholder(title = title, modifier = Modifier.fillMaxSize())
        },
    )
}

@Composable
fun ArtworkPlaceholder(title: String, modifier: Modifier = Modifier) {
    Box(
        modifier = modifier
            .background(
                Brush.linearGradient(
                    listOf(Color(0xFF1A1710), ObsidianCard, ObsidianBg)
                )
            )
            .padding(12.dp),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.Center,
        ) {
            Icon(
                imageVector = Icons.Rounded.Movie,
                contentDescription = null,
                tint = GoldPrimary.copy(alpha = 0.72f),
                modifier = Modifier.size(34.dp),
            )
            Spacer(modifier = Modifier.height(8.dp))
            Text(
                text = title,
                style = MaterialTheme.typography.titleMedium.copy(fontSize = 13.sp),
                color = TextPrimary,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
fun GoldQualityBadge(text: String, modifier: Modifier = Modifier) {
    if (text.isBlank()) return
    Box(
        modifier = modifier
            .clip(RoundedCornerShape(6.dp))
            .background(Color(0xCC0A0907))
            .border(1.dp, GoldBorder, RoundedCornerShape(6.dp))
            .padding(horizontal = 6.dp, vertical = 2.dp),
    ) {
        Text(
            text = text,
            color = GoldBright,
            fontSize = 10.sp,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
fun WatchlistBookmarkPill(
    inMyList: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    size: Dp = 28.dp,
) {
    val popScale by animateFloatAsState(
        targetValue = if (inMyList) 1.06f else 1.0f,
        animationSpec = spring(
            dampingRatio = Spring.DampingRatioMediumBouncy,
            stiffness = Spring.StiffnessMediumLow,
        ),
        label = "bookmarkScale",
    )
    Box(
        modifier = modifier
            .size(size)
            .scale(popScale)
            .clip(CircleShape)
            .background(if (inMyList) GoldPrimary else Color(0xBD09090D))
            .border(1.dp, if (inMyList) GoldBright else GoldBorder, CircleShape)
            .clickable(onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Icon(
            imageVector = if (inMyList) Icons.Rounded.Bookmark else Icons.Rounded.BookmarkBorder,
            contentDescription = if (inMyList) "Remove from My List" else "Add to My List",
            tint = if (inMyList) GoldInk else TextPrimary,
            modifier = Modifier.size(size * 0.56f),
        )
    }
}

@Composable
fun PlayPauseMorphIcon(
    isPause: Boolean,
    tint: Color,
    modifier: Modifier = Modifier,
) {
    val t by animateFloatAsState(
        targetValue = if (isPause) 1f else 0f,
        animationSpec = tween(durationMillis = 220, easing = FastOutSlowInEasing),
        label = "playPauseMorph",
    )
    Canvas(modifier = modifier) {
        val sx = this.size.width / 24f
        val sy = this.size.height / 24f
        fun lx(x0: Float, x1: Float) = (x0 + (x1 - x0) * t) * sx
        fun ly(y0: Float, y1: Float) = (y0 + (y1 - y0) * t) * sy

        // Left half: Play triangle left half <-> Pause left bar
        val leftPath = Path().apply {
            moveTo(lx(7f, 6f), ly(4.5f, 5f))
            lineTo(lx(12.5f, 10f), ly(8.25f, 5f))
            lineTo(lx(12.5f, 10f), ly(15.75f, 19f))
            lineTo(lx(7f, 6f), ly(19.5f, 19f))
            close()
        }
        // Right half: Play triangle tip <-> Pause right bar
        val rightPath = Path().apply {
            moveTo(lx(12.5f, 14f), ly(8.25f, 5f))
            lineTo(lx(19f, 18f), ly(12f, 5f))
            lineTo(lx(19f, 18f), ly(12f, 19f))
            lineTo(lx(12.5f, 14f), ly(15.75f, 19f))
            close()
        }
        drawPath(leftPath, color = tint)
        drawPath(rightPath, color = tint)
    }
}

@Composable
fun PosterCard(
    item: CatalogTitleDto,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onToggleWatchlist: (() -> Unit)? = null,
) {
    Column(
        modifier = modifier
            .width(126.dp)
            .clip(RoundedCornerShape(12.dp))
            .clickable(onClick = onClick),
    ) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .aspectRatio(2f / 3f)
                .clip(RoundedCornerShape(12.dp))
                .border(1.dp, GoldBorder, RoundedCornerShape(12.dp)),
        ) {
            AuroraPosterImage(
                primaryUrl = item.artworkPoster(),
                fallbackUrl = item.thumbUrl,
                title = item.title,
                modifier = Modifier.fillMaxSize(),
            )
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(
                        Brush.verticalGradient(
                            0.62f to Color.Transparent,
                            1.0f to ObsidianBg.copy(alpha = 0.85f),
                        )
                    )
            )
            if (onToggleWatchlist != null) {
                WatchlistBookmarkPill(
                    inMyList = item.inMyList,
                    onClick = onToggleWatchlist,
                    modifier = Modifier
                        .align(Alignment.TopStart)
                        .padding(6.dp),
                )
            }
            if (item.rating > 0.0) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    modifier = Modifier
                        .align(Alignment.TopEnd)
                        .padding(6.dp)
                        .clip(RoundedCornerShape(6.dp))
                        .background(Color(0xB809090D))
                        .padding(horizontal = 5.dp, vertical = 2.dp),
                ) {
                    Icon(
                        imageVector = Icons.Rounded.Star,
                        contentDescription = null,
                        tint = GoldBright,
                        modifier = Modifier.size(11.dp),
                    )
                    Spacer(Modifier.width(2.dp))
                    Text(
                        text = String.format(Locale.US, "%.1f", item.rating),
                        color = TextPrimary,
                        fontSize = 10.sp,
                        fontWeight = FontWeight.Bold,
                    )
                }
            }
        }
        Spacer(Modifier.height(6.dp))
        Text(
            text = item.title,
            style = MaterialTheme.typography.titleMedium.copy(fontSize = 13.sp),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        val resShort = item.bestQualityLabel.substringBefore(" • ").trim()
        val sub = buildList {
            if (item.year > 0) add(item.year.toString())
            if (item.mediaType == "series" && item.episodeCount > 0) add("${item.episodeCount} ep")
            else if (resShort.isNotBlank()) add(resShort)
        }.joinToString(" • ")
        if (sub.isNotBlank()) {
            Text(
                text = sub,
                color = TextSecondary,
                fontSize = 11.sp,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
fun ContinueWatchingCard(
    item: CatalogTitleDto,
    onPlayClick: () -> Unit,
    onDetailClick: () -> Unit,
    modifier: Modifier = Modifier,
    onRemoveClick: (() -> Unit)? = null,
) {
    Column(
        modifier = modifier
            .width(214.dp)
            .clip(RoundedCornerShape(14.dp))
            .background(ObsidianCard)
            .border(1.dp, GoldBorder, RoundedCornerShape(14.dp))
            .clickable(onClick = onPlayClick),
    ) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .aspectRatio(16f / 9f),
        ) {
            AuroraPosterImage(
                primaryUrl = item.artworkBackdrop(),
                fallbackUrl = item.thumbUrl,
                title = item.title,
                modifier = Modifier.fillMaxSize(),
            )
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(ObsidianBg.copy(alpha = 0.28f))
            )
            if (onRemoveClick != null) {
                Box(
                    modifier = Modifier
                        .align(Alignment.TopEnd)
                        .padding(6.dp)
                        .size(26.dp)
                        .clip(CircleShape)
                        .background(Color(0xBB08080C))
                        .border(1.dp, Color(0x44FFFFFF), CircleShape)
                        .clickable(onClick = onRemoveClick),
                    contentAlignment = Alignment.Center,
                ) {
                    Icon(
                        imageVector = Icons.Rounded.Close,
                        contentDescription = "Remove from Continue Watching",
                        tint = TextPrimary,
                        modifier = Modifier.size(14.dp),
                    )
                }
            }
            Box(
                modifier = Modifier
                    .align(Alignment.Center)
                    .size(40.dp)
                    .clip(RoundedCornerShape(50))
                    .background(Color(0xCC0A0A0E))
                    .border(1.5.dp, GoldPrimary, RoundedCornerShape(50)),
                contentAlignment = Alignment.Center,
            ) {
                Icon(
                    imageVector = Icons.Rounded.PlayArrow,
                    contentDescription = "Resume",
                    tint = Color.White,
                    modifier = Modifier.size(24.dp),
                )
            }
            LinearProgressIndicator(
                progress = { item.progressFraction() },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .height(3.dp),
                color = GoldPrimary,
                trackColor = Color(0x66000000),
                gapSize = 0.dp,
                drawStopIndicator = {},
            )
        }
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clickable(onClick = onDetailClick)
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = item.title,
                    style = MaterialTheme.typography.titleMedium.copy(fontSize = 13.sp),
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = item.bestQualityLabel.ifBlank { "Tap to resume" },
                    color = GoldDeep,
                    fontSize = 11.sp,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

val PROFILE_AVATAR_IDS = listOf(
    "gold_crown",
    "crimson_bolt",
    "amber_star",
    "cobalt_wave",
    "mint_leaf",
    "obsidian_diamond",
)

@Composable
fun ProfileAvatarBadge(
    avatarId: String,
    isKids: Boolean = false,
    size: Dp = 64.dp,
    highlighted: Boolean = false,
) {
    val (colors, icon) = when {
        isKids || avatarId == "mint_leaf" -> listOf(Color(0xFF0E7490), Color(0xFF10B981)) to Icons.Rounded.ChildCare
        avatarId == "crimson_bolt" -> listOf(Color(0xFF7F1D1D), Color(0xFFEF4444)) to Icons.Rounded.Bolt
        avatarId == "amber_star" -> listOf(Color(0xFF78350F), Color(0xFFF59E0B)) to Icons.Rounded.Star
        avatarId == "cobalt_wave" -> listOf(Color(0xFF1E3A8A), Color(0xFF3B82F6)) to Icons.Rounded.AutoAwesome
        avatarId == "obsidian_diamond" -> listOf(Color(0xFF312E81), Color(0xFF8B5CF6)) to Icons.Rounded.Diamond
        else -> listOf(Color(0xFF855E12), Color(0xFFD4AF37)) to Icons.Rounded.WorkspacePremium
    }
    Box(
        modifier = Modifier
            .size(size)
            .clip(RoundedCornerShape(16.dp))
            .background(Brush.linearGradient(colors))
            .border(
                width = if (highlighted) 2.5.dp else 1.2.dp,
                color = if (highlighted) GoldBright else GoldBorder,
                shape = RoundedCornerShape(16.dp),
            ),
        contentAlignment = Alignment.Center,
    ) {
        Icon(
            imageVector = icon,
            contentDescription = null,
            tint = Color.White,
            modifier = Modifier.size(size * 0.52f),
        )
    }
}

@Composable
fun AuroraGlossyButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    height: Dp = 48.dp,
    shape: RoundedCornerShape = RoundedCornerShape(12.dp),
    content: @Composable RowScope.() -> Unit,
) {
    CompositionLocalProvider(LocalContentColor provides if (enabled) GoldInk else TextSecondary) {
        Row(
            modifier = modifier
                .height(height)
                .clip(shape)
                .background(
                    brush = if (enabled) GoldGlossBrush else Brush.verticalGradient(listOf(ObsidianElevated, ObsidianSurface)),
                )
                .border(
                    width = 1.dp,
                    brush = Brush.verticalGradient(
                        0.0f to GoldBright.copy(alpha = if (enabled) 0.88f else 0.2f),
                        1.0f to GoldDeep.copy(alpha = if (enabled) 0.55f else 0.12f),
                    ),
                    shape = shape,
                )
                .clickable(enabled = enabled, onClick = onClick)
                .padding(horizontal = 16.dp),
            horizontalArrangement = Arrangement.Center,
            verticalAlignment = Alignment.CenterVertically,
            content = content,
        )
    }
}

fun DrawScope.drawAuroraRibbonEmblem(
    cx: Float = size.width * 0.5f,
    cy: Float = size.height * 0.5f,
    emblemSize: Float = minOf(size.width, size.height),
): Path {
    val s = emblemSize / 108f
    val ox = cx - emblemSize * 0.5f
    val oy = cy - emblemSize * 0.5f

    val topRibbon = Path().apply {
        moveTo(ox + 26f * s, oy + 28f * s)
        cubicTo(ox + 44f * s, oy + 16f * s, ox + 66f * s, oy + 24f * s, ox + 85f * s, oy + 48f * s)
        cubicTo(ox + 70f * s, oy + 40f * s, ox + 50f * s, oy + 35f * s, ox + 34f * s, oy + 42f * s)
        close()
    }
    drawPath(
        path = topRibbon,
        brush = Brush.linearGradient(
            0.0f to Color(0xFF38BDF8),
            0.52f to Color(0xFF34D399),
            1.0f to Color(0xFFF6DF8A),
            start = Offset(ox + 18f * s, oy + 22f * s),
            end = Offset(ox + 88f * s, oy + 56f * s),
        ),
    )

    val playWing = Path().apply {
        moveTo(ox + 34f * s, oy + 31f * s)
        lineTo(ox + 84f * s, oy + 54f * s)
        lineTo(ox + 34f * s, oy + 77f * s)
        cubicTo(ox + 39f * s, oy + 63f * s, ox + 39f * s, oy + 45f * s, ox + 34f * s, oy + 31f * s)
        close()
    }
    drawPath(
        path = playWing,
        brush = Brush.linearGradient(
            0.0f to Color(0xFFFFF7D6),
            0.55f to Color(0xFFE6C35A),
            1.0f to Color(0xFFD4AF37),
            start = Offset(ox + 30f * s, oy + 30f * s),
            end = Offset(ox + 86f * s, oy + 62f * s),
        ),
    )

    val lowerRibbon = Path().apply {
        moveTo(ox + 26f * s, oy + 80f * s)
        cubicTo(ox + 44f * s, oy + 92f * s, ox + 66f * s, oy + 84f * s, ox + 85f * s, oy + 60f * s)
        cubicTo(ox + 70f * s, oy + 68f * s, ox + 50f * s, oy + 73f * s, ox + 34f * s, oy + 66f * s)
        close()
    }
    drawPath(
        path = lowerRibbon,
        brush = Brush.linearGradient(
            0.0f to Color(0xFFD4AF37),
            1.0f to Color(0xFF825D0D),
            start = Offset(ox + 24f * s, oy + 62f * s),
            end = Offset(ox + 84f * s, oy + 86f * s),
        ),
    )

    val innerCore = Path().apply {
        moveTo(ox + 39f * s, oy + 42f * s)
        lineTo(ox + 67f * s, oy + 54f * s)
        lineTo(ox + 39f * s, oy + 66f * s)
        close()
    }
    drawPath(path = innerCore, color = Color(0xFF0A0B10))

    val specularRim = Path().apply {
        moveTo(ox + 34f * s, oy + 31f * s)
        lineTo(ox + 84f * s, oy + 54f * s)
        lineTo(ox + 79f * s, oy + 54f * s)
        lineTo(ox + 34.8f * s, oy + 33.5f * s)
        close()
    }
    drawPath(path = specularRim, color = Color(0x48FFFFFF))

    return playWing
}

@Composable
fun AuroraVaultMiniCrest(
    size: Dp = 24.dp,
    modifier: Modifier = Modifier,
) {
    Canvas(modifier = modifier.size(size)) {
        drawAuroraRibbonEmblem()
    }
}

@Composable
fun AuroraPlayWordmark(
    fontSize: TextUnit = 19.sp,
    letterSpacing: TextUnit = 0.4.sp,
    modifier: Modifier = Modifier,
) {
    val dotColor = GoldBright
    val playColor = GoldBright
    Text(
        text = buildAnnotatedString {
            withStyle(SpanStyle(color = Color(0xFFFAF7F0), fontWeight = FontWeight.ExtraBold)) {
                append("Aurora")
            }
            withStyle(SpanStyle(color = dotColor, fontWeight = FontWeight.Black)) {
                append(" · ")
            }
            withStyle(SpanStyle(color = playColor, fontWeight = FontWeight.ExtraBold)) {
                append("Play")
            }
        },
        fontSize = fontSize,
        letterSpacing = letterSpacing,
        maxLines = 1,
        softWrap = false,
        modifier = modifier,
    )
}

@Composable
fun Modifier.auroraPureGlass(
    shape: Shape,
    strong: Boolean = false,
    accentRim: Boolean = false,
): Modifier {
    val topBase = if (strong) Color(0xB811131C) else Color(0x8810121B)
    val botBase = if (strong) Color(0xCA090A10) else Color(0xA608090E)
    val sheenTop = if (strong) Color.White.copy(alpha = 0.14f) else Color.White.copy(alpha = 0.11f)
    val rimTop = if (accentRim) GoldBright.copy(alpha = 0.42f) else Color.White.copy(alpha = 0.28f)
    val rimMid = if (accentRim) GoldBorder else Color.White.copy(alpha = 0.12f)
    val rimBot = if (accentRim) GoldDeep.copy(alpha = 0.18f) else Color.White.copy(alpha = 0.06f)
    return this
        .clip(shape)
        .background(Brush.verticalGradient(listOf(topBase, botBase)))
        .background(
            Brush.verticalGradient(
                0.0f to sheenTop,
                0.45f to Color.White.copy(alpha = 0.02f),
                1.0f to Color.Transparent,
            ),
        )
        .border(
            width = 1.dp,
            brush = Brush.verticalGradient(
                0.0f to rimTop,
                0.45f to rimMid,
                1.0f to rimBot,
            ),
            shape = shape,
        )
}

private data class DockTabItem(
    val route: String,
    val label: String,
    val icon: ImageVector,
    val badgeCount: Int = 0,
)

@Composable
fun AuroraBottomNavBar(
    currentBaseRoute: String,
    activeDownloadCount: Int,
    onSelectTab: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val tabs = listOf(
        DockTabItem("home", "Home", Icons.Rounded.Home),
        DockTabItem("search", "Search", Icons.Rounded.Search),
        DockTabItem("downloads", "Saved", Icons.Rounded.Download, activeDownloadCount),
        DockTabItem("profile", "Profile", Icons.Rounded.Person),
    )
    val dockShape = RoundedCornerShape(26.dp)

    Box(
        modifier = modifier
            .fillMaxWidth()
            .background(
                Brush.verticalGradient(
                    0.0f to Color.Transparent,
                    0.46f to ObsidianBg.copy(alpha = 0.72f),
                    1.0f to ObsidianBg.copy(alpha = 0.94f),
                ),
            )
            .navigationBarsPadding()
            .padding(horizontal = 16.dp, vertical = 10.dp),
        contentAlignment = Alignment.Center,
    ) {
        Row(
            modifier = Modifier
                .widthIn(max = 520.dp)
                .fillMaxWidth()
                .height(64.dp)
                .auroraPureGlass(shape = dockShape, strong = true)
                .padding(horizontal = 6.dp, vertical = 5.dp),
            horizontalArrangement = Arrangement.spacedBy(4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            tabs.forEach { tab ->
                val selected = currentBaseRoute == tab.route
                val itemShape = RoundedCornerShape(20.dp)
                val bgColor by animateColorAsState(
                    targetValue = if (selected) Color.White.copy(alpha = 0.12f) else Color.Transparent,
                    animationSpec = tween(220),
                    label = "dock_bg_${tab.route}",
                )
                val borderColor by animateColorAsState(
                    targetValue = if (selected) Color.White.copy(alpha = 0.28f) else Color.Transparent,
                    animationSpec = tween(220),
                    label = "dock_border_${tab.route}",
                )
                val tintColor by animateColorAsState(
                    targetValue = if (selected) GoldBright else TextSecondary,
                    animationSpec = tween(200),
                    label = "dock_tint_${tab.route}",
                )
                val iconScale by animateFloatAsState(
                    targetValue = if (selected) 1.08f else 1f,
                    animationSpec = spring(dampingRatio = 0.7f, stiffness = Spring.StiffnessMediumLow),
                    label = "dock_scale_${tab.route}",
                )

                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxHeight()
                        .clip(itemShape)
                        .background(bgColor)
                        .border(1.dp, borderColor, itemShape)
                        .clickable(
                            interactionSource = remember { MutableInteractionSource() },
                            indication = null,
                            onClick = { onSelectTab(tab.route) },
                        ),
                    contentAlignment = Alignment.Center,
                ) {
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Box(contentAlignment = Alignment.TopEnd) {
                            Icon(
                                imageVector = tab.icon,
                                contentDescription = if (tab.route == "profile") "My AuroraPlay" else tab.label,
                                tint = tintColor,
                                modifier = Modifier
                                    .size(21.dp)
                                    .scale(iconScale),
                            )
                            if (tab.badgeCount > 0) {
                                Box(
                                    modifier = Modifier
                                        .offset(x = 8.dp, y = (-3).dp)
                                        .clip(CircleShape)
                                        .background(GoldPrimary)
                                        .padding(horizontal = 4.dp, vertical = 0.dp),
                                ) {
                                    Text(
                                        text = if (tab.badgeCount > 9) "9+" else "${tab.badgeCount}",
                                        color = GoldInk,
                                        fontSize = 9.sp,
                                        fontWeight = FontWeight.Black,
                                        lineHeight = 11.sp,
                                    )
                                }
                            }
                        }
                        Text(
                            text = tab.label,
                            color = tintColor,
                            fontSize = 11.sp,
                            fontWeight = if (selected) FontWeight.Bold else FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
    }
}

@Composable
fun AuroraExitConfirmDialog(
    visible: Boolean,
    eyebrow: String,
    title: String,
    subtitle: String,
    stayText: String,
    confirmText: String,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
    badgeText: String? = null,
) {
    AnimatedVisibility(
        visible = visible,
        enter = fadeIn(tween(200)) + scaleIn(
            initialScale = 0.92f,
            animationSpec = tween(220, easing = FastOutSlowInEasing),
        ),
        exit = fadeOut(tween(150)) + scaleOut(
            targetScale = 0.94f,
            animationSpec = tween(150),
        ),
    ) {
        val cardShape = RoundedCornerShape(22.dp)
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(Color(0xBE040406))
                .clickable(
                    interactionSource = remember { MutableInteractionSource() },
                    indication = null,
                    onClick = onDismiss,
                )
                .padding(24.dp),
            contentAlignment = Alignment.Center,
        ) {
            Column(
                modifier = Modifier
                    .widthIn(max = 370.dp)
                    .fillMaxWidth()
                    .clip(cardShape)
                    .background(
                        Brush.verticalGradient(
                            0.0f to Color(0xF51A1A24),
                            1.0f to Color(0xF20D0D14),
                        ),
                    )
                    .border(
                        width = 1.dp,
                        brush = Brush.verticalGradient(
                            0.0f to GoldBright.copy(alpha = 0.72f),
                            0.45f to GoldBorder,
                            1.0f to GoldDeep.copy(alpha = 0.35f),
                        ),
                        shape = cardShape,
                    )
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                        onClick = {},
                    )
                    .padding(22.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = eyebrow.uppercase(),
                        color = GoldBright,
                        fontSize = 11.sp,
                        fontWeight = FontWeight.ExtraBold,
                        letterSpacing = 1.2.sp,
                    )
                    if (!badgeText.isNullOrBlank()) {
                        Box(
                            modifier = Modifier
                                .clip(RoundedCornerShape(8.dp))
                                .background(Color(0x1FFFFFFF))
                                .padding(horizontal = 8.dp, vertical = 3.dp),
                        ) {
                            Text(badgeText, color = TextSecondary, fontSize = 11.sp, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
                Text(
                    text = title,
                    color = TextPrimary,
                    fontSize = 18.sp,
                    fontWeight = FontWeight.Bold,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = subtitle,
                    color = TextSecondary,
                    fontSize = 13.sp,
                    lineHeight = 18.sp,
                )
                Spacer(Modifier.height(4.dp))
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    OutlinedButton(
                        onClick = onDismiss,
                        border = BorderStroke(1.dp, GoldBorder),
                        shape = RoundedCornerShape(12.dp),
                        modifier = Modifier
                            .weight(1f)
                            .height(44.dp),
                    ) {
                        Text(stayText, color = TextPrimary, fontWeight = FontWeight.SemiBold, fontSize = 13.sp, maxLines = 1)
                    }
                    AuroraGlossyButton(
                        onClick = onConfirm,
                        height = 44.dp,
                        shape = RoundedCornerShape(12.dp),
                        modifier = Modifier.weight(1f),
                    ) {
                        Text(confirmText, fontWeight = FontWeight.ExtraBold, fontSize = 13.sp, maxLines = 1)
                    }
                }
            }
        }
    }
}
