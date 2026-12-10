package `in`.hxdev.auroraflix.ui.screens

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Bookmark
import androidx.compose.material.icons.rounded.BookmarkBorder
import androidx.compose.material.icons.rounded.Info
import androidx.compose.material.icons.rounded.PlayArrow
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material.icons.rounded.Star
import androidx.compose.material.icons.rounded.Sync
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.data.local.UserPreferences
import `in`.hxdev.auroraflix.data.model.CatalogHomeDto
import `in`.hxdev.auroraflix.data.model.CatalogTitleDto
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import `in`.hxdev.auroraflix.ui.components.AuroraGlossyButton
import `in`.hxdev.auroraflix.ui.components.AuroraPosterImage
import `in`.hxdev.auroraflix.ui.components.AuroraVaultMiniCrest
import `in`.hxdev.auroraflix.ui.components.ContinueWatchingCard
import `in`.hxdev.auroraflix.ui.components.GoldQualityBadge
import `in`.hxdev.auroraflix.ui.components.PosterCard
import `in`.hxdev.auroraflix.ui.components.ProfileAvatarBadge
import `in`.hxdev.auroraflix.ui.theme.GlassBorderSoft
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.StatusEmerald
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import `in`.hxdev.auroraflix.util.formatRuntimeSec
import java.util.Locale
import kotlinx.coroutines.launch

@Composable
fun HomeScreen(
    apiClient: AuroraApiClient,
    userPreferences: UserPreferences,
    onOpenDetail: (Long) -> Unit,
    onPlayTitle: (CatalogTitleDto) -> Unit,
    onOpenSearch: (genre: String) -> Unit,
    onOpenProfiles: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val snackbar = remember { SnackbarHostState() }
    val prefs by userPreferences.state.collectAsState()
    var home by remember { mutableStateOf<CatalogHomeDto?>(null) }
    var loading by remember { mutableStateOf(true) }
    var syncing by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    val listState = rememberLazyListState()
    val topBarSolid by remember {
        derivedStateOf { listState.firstVisibleItemIndex > 0 || listState.firstVisibleItemScrollOffset > 72 }
    }
    val topBarTopColor by animateColorAsState(
        targetValue = if (topBarSolid) Color(0xF60A0A10) else ObsidianBg.copy(alpha = 0.92f),
        animationSpec = tween(220),
        label = "home_bar_top",
    )
    val topBarBottomColor by animateColorAsState(
        targetValue = if (topBarSolid) Color(0xEF0B0B12) else Color.Transparent,
        animationSpec = tween(220),
        label = "home_bar_bottom",
    )
    val hairlineAlpha by animateFloatAsState(
        targetValue = if (topBarSolid) 1f else 0f,
        animationSpec = tween(220),
        label = "home_bar_hairline",
    )

    fun loadHome() {
        scope.launch {
            loading = home == null
            errorMsg = null
            apiClient.getHome()
                .onSuccess { home = it }
                .onFailure { errorMsg = it.message }
            loading = false
        }
    }

    fun syncChannel() {
        if (syncing) return
        syncing = true
        scope.launch {
            val res = apiClient.triggerSync(full = false)
            syncing = false
            res.onSuccess { sr ->
                val sum = sr.summary
                val msg = if (sum != null) {
                    "Synced ${sum.indexed} media (${sum.duplicates} dupes skipped)"
                } else {
                    "Channel catalog synced"
                }
                snackbar.showSnackbar(msg)
                loadHome()
            }.onFailure { err ->
                snackbar.showSnackbar("Sync failed: ${err.message}")
            }
        }
    }

    fun applyWatchlistLocally(src: CatalogHomeDto, item: CatalogTitleDto, add: Boolean): CatalogHomeDto {
        val nextItem = item.copy(inMyList = add)
        fun List<CatalogTitleDto>.patchList(): List<CatalogTitleDto> =
            map { if (it.id == item.id) it.copy(inMyList = add) else it }
        val nextMyList = if (add) {
            listOf(nextItem) + src.myList.filterNot { it.id == item.id }
        } else {
            src.myList.filterNot { it.id == item.id }
        }
        return src.copy(
            featured = src.featured?.let { if (it.id == item.id) it.copy(inMyList = add) else it },
            continueWatching = src.continueWatching.patchList(),
            myList = nextMyList,
            recentlyAdded = src.recentlyAdded.patchList(),
            movies = src.movies.patchList(),
            series = src.series.patchList(),
        )
    }

    fun toggleWatchlist(item: CatalogTitleDto) {
        val next = !item.inMyList
        home?.let { cur -> home = applyWatchlistLocally(cur, item, next) }
        scope.launch {
            apiClient.setWatchlist(item.id, next)
                .onSuccess { confirmed ->
                    home?.let { cur -> home = applyWatchlistLocally(cur, item, confirmed) }
                    snackbar.showSnackbar(if (confirmed) "Added to My List" else "Removed from My List")
                }
                .onFailure { err ->
                    home?.let { cur -> home = applyWatchlistLocally(cur, item, !next) }
                    snackbar.showSnackbar("Watchlist failed: ${err.message ?: "Network error"}")
                }
        }
    }

    LaunchedEffect(prefs.activeProfileId) { loadHome() }

    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner, prefs.activeProfileId) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME && home != null) {
                loadHome()
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    Scaffold(
        containerColor = ObsidianBg,
        snackbarHost = {
            SnackbarHost(
                hostState = snackbar,
                modifier = Modifier.navigationBarsPadding().padding(bottom = 84.dp),
            )
        },
    ) { innerPadding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(bottom = innerPadding.calculateBottomPadding()),
        ) {
            when {
                loading -> {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(color = GoldBright)
                    }
                }
                errorMsg != null && home == null -> {
                    Column(
                        modifier = Modifier
                            .fillMaxSize()
                            .padding(24.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.Center,
                    ) {
                        Text("Could not load catalog", style = MaterialTheme.typography.titleLarge)
                        Spacer(Modifier.height(8.dp))
                        Text(errorMsg.orEmpty(), color = TextSecondary)
                        Spacer(Modifier.height(18.dp))
                        Button(
                            onClick = { loadHome() },
                            colors = ButtonDefaults.buttonColors(containerColor = GoldPrimary, contentColor = GoldInk),
                        ) {
                            Text("Retry", fontWeight = FontWeight.Bold)
                        }
                    }
                }
                else -> {
                    val data = home ?: CatalogHomeDto()
                    val emptyCatalog = data.recentlyAdded.isEmpty() && data.movies.isEmpty() && data.series.isEmpty()
                    val navBottomClearance = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
                    LazyColumn(
                        state = listState,
                        modifier = Modifier.fillMaxSize(),
                        contentPadding = PaddingValues(bottom = 104.dp + navBottomClearance),
                    ) {
                        item {
                            if (data.featured != null) {
                                HeroBanner(
                                    item = data.featured,
                                    onPlay = { onPlayTitle(data.featured) },
                                    onDetails = { onOpenDetail(data.featured.id) },
                                    onToggleWatchlist = { toggleWatchlist(data.featured) },
                                )
                            } else {
                                Spacer(Modifier.statusBarsPadding().height(76.dp))
                            }
                        }

                        if (data.genres.isNotEmpty()) {
                            item {
                                LazyRow(
                                    contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    items(data.genres) { genre ->
                                        Box(
                                            modifier = Modifier
                                                .clip(RoundedCornerShape(20.dp))
                                                .background(ObsidianCard)
                                                .border(1.dp, GoldBorder, RoundedCornerShape(20.dp))
                                                .clickable { onOpenSearch(genre) }
                                                .padding(horizontal = 14.dp, vertical = 7.dp),
                                        ) {
                                            Text(genre, color = GoldBright, fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                                        }
                                    }
                                }
                            }
                        }

                        if (emptyCatalog) {
                            item {
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(24.dp)
                                        .clip(RoundedCornerShape(18.dp))
                                        .background(ObsidianCard)
                                        .border(1.dp, GoldBorder, RoundedCornerShape(18.dp))
                                        .padding(24.dp),
                                    horizontalAlignment = Alignment.CenterHorizontally,
                                ) {
                                    Text("No movies indexed yet", style = MaterialTheme.typography.titleLarge)
                                    Spacer(Modifier.height(6.dp))
                                    Text(
                                        "Tap Sync LOG_CHANNEL below to backfill existing channel posts automatically.",
                                        color = TextSecondary,
                                    )
                                    Spacer(Modifier.height(16.dp))
                                    Button(
                                        onClick = { syncChannel() },
                                        enabled = !syncing,
                                        colors = ButtonDefaults.buttonColors(containerColor = GoldPrimary, contentColor = GoldInk),
                                    ) {
                                        Icon(Icons.Rounded.Sync, null)
                                        Spacer(Modifier.width(8.dp))
                                        Text(if (syncing) "Syncing..." else "Sync LOG_CHANNEL", fontWeight = FontWeight.Bold)
                                    }
                                }
                            }
                        }

                        if (data.continueWatching.isNotEmpty()) {
                            item {
                                ShelfHeader(title = "Continue Watching")
                                LazyRow(
                                    contentPadding = PaddingValues(horizontal = 16.dp),
                                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                                ) {
                                    items(data.continueWatching, key = { "cw_${it.id}" }) { item ->
                                        ContinueWatchingCard(
                                            item = item,
                                            onPlayClick = { onPlayTitle(item) },
                                            onDetailClick = { onOpenDetail(item.id) },
                                            onRemoveClick = {
                                                scope.launch {
                                                    apiClient.removeContinueWatching(item.id)
                                                        .onSuccess { loadHome() }
                                                }
                                            },
                                        )
                                    }
                                }
                                Spacer(Modifier.height(18.dp))
                            }
                        }

                        if (data.myList.isNotEmpty()) {
                            item {
                                PosterShelf(
                                    title = "My List",
                                    items = data.myList,
                                    keyPrefix = "mylist",
                                    onOpenDetail = onOpenDetail,
                                    onToggleWatchlist = ::toggleWatchlist,
                                )
                            }
                        }

                        if (data.recentlyAdded.isNotEmpty()) {
                            item {
                                PosterShelf(
                                    title = "Recently Added",
                                    items = data.recentlyAdded,
                                    keyPrefix = "recent",
                                    onOpenDetail = onOpenDetail,
                                    onToggleWatchlist = ::toggleWatchlist,
                                )
                            }
                        }

                        if (data.movies.isNotEmpty()) {
                            item {
                                PosterShelf(
                                    title = "Movies",
                                    items = data.movies,
                                    keyPrefix = "mov",
                                    onOpenDetail = onOpenDetail,
                                    onToggleWatchlist = ::toggleWatchlist,
                                )
                            }
                        }

                        if (data.series.isNotEmpty()) {
                            item {
                                PosterShelf(
                                    title = "TV Series & Anime",
                                    items = data.series,
                                    keyPrefix = "ser",
                                    onOpenDetail = onOpenDetail,
                                    onToggleWatchlist = ::toggleWatchlist,
                                )
                            }
                        }
                    }
                }
            }

            // Floating Glass Top Bar (smoothly morphs into smoked obsidian scrim when scrolled)
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(
                        Brush.verticalGradient(
                            0.0f to topBarTopColor,
                            0.72f to if (topBarSolid) topBarTopColor else ObsidianBg.copy(alpha = 0.52f),
                            1.0f to topBarBottomColor,
                        ),
                    ),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .statusBarsPadding()
                        .padding(horizontal = 16.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        modifier = Modifier.weight(1f, fill = false),
                    ) {
                        AuroraVaultMiniCrest(size = 22.dp)
                        Spacer(Modifier.width(7.dp))
                        Text(
                            text = "AURORAPLAY",
                            color = GoldBright,
                            fontWeight = FontWeight.Black,
                            fontSize = 18.sp,
                            letterSpacing = 1.5.sp,
                            maxLines = 1,
                            softWrap = false,
                        )
                        home?.let { h ->
                            Spacer(Modifier.width(8.dp))
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                modifier = Modifier
                                    .clip(RoundedCornerShape(50))
                                    .background(Color(0xC812121A))
                                    .border(1.dp, GoldBorder, RoundedCornerShape(50))
                                    .padding(horizontal = 8.dp, vertical = 3.dp),
                            ) {
                                Box(
                                    modifier = Modifier
                                        .size(6.5.dp)
                                        .clip(CircleShape)
                                        .background(StatusEmerald),
                                )
                                Spacer(Modifier.width(5.dp))
                                Text(
                                    text = "${h.clusterWorkers} Bots",
                                    color = TextPrimary,
                                    fontSize = 11.sp,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            }
                        }
                    }

                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        // Unified Smoked-Glass Action Capsule (Sync + Search)
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            modifier = Modifier
                                .clip(RoundedCornerShape(50))
                                .background(Color(0xC814141E))
                                .border(1.dp, GoldBorder, RoundedCornerShape(50))
                                .padding(horizontal = 4.dp, vertical = 2.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(34.dp)
                                    .clip(CircleShape)
                                    .clickable { syncChannel() },
                                contentAlignment = Alignment.Center,
                            ) {
                                if (syncing) {
                                    CircularProgressIndicator(color = GoldBright, strokeWidth = 2.dp, modifier = Modifier.size(16.dp))
                                } else {
                                    Icon(Icons.Rounded.Refresh, contentDescription = "Sync Channel", tint = GoldBright, modifier = Modifier.size(19.dp))
                                }
                            }
                            Box(
                                modifier = Modifier
                                    .width(1.dp)
                                    .height(16.dp)
                                    .background(GlassBorderSoft),
                            )
                            Box(
                                modifier = Modifier
                                    .size(34.dp)
                                    .clip(CircleShape)
                                    .clickable { onOpenSearch("") },
                                contentAlignment = Alignment.Center,
                            ) {
                                Icon(Icons.Rounded.Search, contentDescription = "Search", tint = TextPrimary, modifier = Modifier.size(19.dp))
                            }
                        }

                        Box(
                            modifier = Modifier
                                .clip(CircleShape)
                                .border(1.5.dp, GoldBright.copy(alpha = 0.65f), CircleShape)
                                .clickable(onClick = onOpenProfiles)
                                .padding(2.dp),
                        ) {
                            ProfileAvatarBadge(
                                avatarId = prefs.activeProfileAvatar,
                                isKids = prefs.activeProfileKids,
                                size = 30.dp,
                                highlighted = true,
                            )
                        }
                    }
                }
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(1.dp)
                        .alpha(hairlineAlpha)
                        .background(
                            Brush.horizontalGradient(
                                listOf(Color.Transparent, GoldBright.copy(alpha = 0.62f), Color.Transparent),
                            ),
                        ),
                )
            }
        }
    }
}

@Composable
private fun HeroBanner(
    item: CatalogTitleDto,
    onPlay: () -> Unit,
    onDetails: () -> Unit,
    onToggleWatchlist: () -> Unit,
) {
    val screenH = LocalConfiguration.current.screenHeightDp
    val heroHeight = (screenH * 0.50f).dp.coerceIn(320.dp, 455.dp)
    Box(
        modifier = Modifier
            .fillMaxWidth()
            .height(heroHeight),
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
                .background(
                    Brush.verticalGradient(
                        0.0f to ObsidianBg.copy(alpha = 0.55f),
                        0.38f to Color.Transparent,
                        0.72f to ObsidianBg.copy(alpha = 0.80f),
                        1.0f to ObsidianBg,
                    )
                )
        )
        Column(
            modifier = Modifier
                .align(Alignment.BottomStart)
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 14.dp),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                GoldQualityBadge(text = if (item.mediaType == "series") "SERIES" else "FEATURED")
                if (item.bestQualityLabel.isNotBlank()) {
                    GoldQualityBadge(text = item.bestQualityLabel)
                }
                if (item.rating > 0.0) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Icon(Icons.Rounded.Star, null, tint = GoldBright, modifier = Modifier.size(14.dp))
                        Spacer(Modifier.width(3.dp))
                        Text(String.format(Locale.US, "%.1f", item.rating), color = GoldBright, fontWeight = FontWeight.Bold, fontSize = 12.sp)
                    }
                }
            }
            Spacer(Modifier.height(8.dp))
            Text(
                text = item.title,
                style = MaterialTheme.typography.displaySmall,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            val metaLine = buildList {
                if (item.year > 0) add(item.year.toString())
                val rt = formatRuntimeSec(item.runtimeSec)
                if (rt.isNotBlank()) add(rt)
                if (item.genres.isNotBlank()) add(item.genres)
            }.joinToString("  •  ")
            if (metaLine.isNotBlank()) {
                Spacer(Modifier.height(4.dp))
                Text(metaLine, color = GoldBright.copy(alpha = 0.85f), fontSize = 12.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            if (item.overview.isNotBlank()) {
                Spacer(Modifier.height(6.dp))
                Text(
                    text = item.overview,
                    color = TextSecondary,
                    fontSize = 13.sp,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Spacer(Modifier.height(14.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                AuroraGlossyButton(
                    onClick = onPlay,
                    height = 46.dp,
                    modifier = Modifier.weight(1f),
                ) {
                    Icon(Icons.Rounded.PlayArrow, null)
                    Spacer(Modifier.width(4.dp))
                    Text(
                        text = if (item.resumePositionMs > 5000L) "Resume" else "Play Now",
                        fontWeight = FontWeight.ExtraBold,
                    )
                }
                OutlinedButton(
                    onClick = onDetails,
                    border = androidx.compose.foundation.BorderStroke(1.dp, GoldBorder),
                    colors = ButtonDefaults.outlinedButtonColors(
                        containerColor = Color(0xC213131A),
                        contentColor = TextPrimary,
                    ),
                    shape = RoundedCornerShape(12.dp),
                    contentPadding = PaddingValues(horizontal = 10.dp),
                    modifier = Modifier.weight(1f).height(46.dp),
                ) {
                    Icon(Icons.Rounded.Info, null, tint = GoldBright, modifier = Modifier.size(18.dp))
                    Spacer(Modifier.width(5.dp))
                    Text(
                        text = "Versions",
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                OutlinedButton(
                    onClick = onToggleWatchlist,
                    border = androidx.compose.foundation.BorderStroke(
                        1.dp,
                        if (item.inMyList) GoldBright else GoldBorder,
                    ),
                    colors = ButtonDefaults.outlinedButtonColors(
                        containerColor = if (item.inMyList) GoldPrimary.copy(alpha = 0.22f) else Color(0xC213131A),
                        contentColor = if (item.inMyList) GoldBright else TextPrimary,
                    ),
                    shape = RoundedCornerShape(12.dp),
                    contentPadding = PaddingValues(0.dp),
                    modifier = Modifier.size(46.dp),
                ) {
                    Icon(
                        imageVector = if (item.inMyList) Icons.Rounded.Bookmark else Icons.Rounded.BookmarkBorder,
                        contentDescription = if (item.inMyList) "In My List" else "Add to My List",
                        tint = if (item.inMyList) GoldBright else TextPrimary,
                        modifier = Modifier.size(20.dp),
                    )
                }
            }
        }
    }
}

@Composable
private fun ShelfHeader(title: String) {
    Text(
        text = title,
        style = MaterialTheme.typography.titleLarge,
        modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 10.dp),
    )
}

@Composable
private fun PosterShelf(
    title: String,
    items: List<CatalogTitleDto>,
    keyPrefix: String,
    onOpenDetail: (Long) -> Unit,
    onToggleWatchlist: (CatalogTitleDto) -> Unit,
) {
    ShelfHeader(title = title)
    LazyRow(
        contentPadding = PaddingValues(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        items(items, key = { "${keyPrefix}_${it.id}" }) { item ->
            PosterCard(
                item = item,
                onClick = { onOpenDetail(item.id) },
                onToggleWatchlist = { onToggleWatchlist(item) },
            )
        }
    }
    Spacer(Modifier.height(18.dp))
}
