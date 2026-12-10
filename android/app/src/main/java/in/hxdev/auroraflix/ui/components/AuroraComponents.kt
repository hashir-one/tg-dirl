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
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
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

@Composable
fun AuroraVaultMiniCrest(
    size: Dp = 24.dp,
    modifier: Modifier = Modifier,
) {
    val accentPrimary = GoldPrimary
    val accentBright = GoldBright
    val accentDeep = GoldDeep
    val cardBg = ObsidianCard
    Canvas(modifier = modifier.size(size)) {
        val w = this.size.width
        val h = this.size.height
        val cx = w * 0.5f
        val cy = h * 0.5f
        val r = w * 0.44f
        val hex = Path().apply {
            for (i in 0 until 6) {
                val rad = Math.toRadians((-90 + i * 60).toDouble())
                val x = cx + (r * cos(rad)).toFloat()
                val y = cy + (r * sin(rad)).toFloat()
                if (i == 0) moveTo(x, y) else lineTo(x, y)
            }
            close()
        }
        drawPath(path = hex, color = cardBg)
        drawPath(
            path = hex,
            brush = Brush.linearGradient(listOf(accentBright, accentPrimary, accentDeep)),
            style = Stroke(width = w * 0.08f, cap = StrokeCap.Round, join = StrokeJoin.Round),
        )
        val tri = Path().apply {
            moveTo(cx - r * 0.28f, cy - r * 0.44f)
            lineTo(cx + r * 0.52f, cy)
            lineTo(cx - r * 0.28f, cy + r * 0.44f)
            close()
        }
        drawPath(
            path = tri,
            brush = Brush.verticalGradient(listOf(accentBright, accentPrimary)),
        )
    }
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
                    0.46f to ObsidianBg.copy(alpha = 0.78f),
                    1.0f to ObsidianBg.copy(alpha = 0.96f),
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
                .clip(dockShape)
                .background(
                    Brush.verticalGradient(
                        0.0f to Color(0xF0171722),
                        1.0f to Color(0xF50B0B11),
                    ),
                )
                .border(
                    width = 1.dp,
                    brush = Brush.verticalGradient(
                        0.0f to GoldBright.copy(alpha = 0.50f),
                        0.45f to GoldBorder,
                        1.0f to GoldDeep.copy(alpha = 0.24f),
                    ),
                    shape = dockShape,
                )
                .padding(horizontal = 6.dp, vertical = 5.dp),
            horizontalArrangement = Arrangement.spacedBy(4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            tabs.forEach { tab ->
                val selected = currentBaseRoute == tab.route
                val itemShape = RoundedCornerShape(20.dp)
                val bgColor by animateColorAsState(
                    targetValue = if (selected) GoldPrimary.copy(alpha = 0.18f) else Color.Transparent,
                    animationSpec = tween(220),
                    label = "dock_bg_${tab.route}",
                )
                val borderColor by animateColorAsState(
                    targetValue = if (selected) GoldBright.copy(alpha = 0.36f) else Color.Transparent,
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
