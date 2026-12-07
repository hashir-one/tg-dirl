package `in`.hxdev.auroraflix.ui.screens

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.automirrored.rounded.OpenInNew
import androidx.compose.material.icons.rounded.Bookmark
import androidx.compose.material.icons.rounded.BookmarkBorder
import androidx.compose.material.icons.rounded.CheckCircle
import androidx.compose.material.icons.rounded.Download
import androidx.compose.material.icons.rounded.DownloadDone
import androidx.compose.material.icons.rounded.PlayArrow
import androidx.compose.material.icons.rounded.SmartDisplay
import androidx.compose.material.icons.rounded.Star
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.data.download.OfflineDownloadItem
import `in`.hxdev.auroraflix.data.download.OfflineDownloadManager
import `in`.hxdev.auroraflix.data.download.OfflineStatus
import `in`.hxdev.auroraflix.data.model.CastMemberDto
import `in`.hxdev.auroraflix.data.model.CatalogEpisodeGroupDto
import `in`.hxdev.auroraflix.data.model.CatalogFileDto
import `in`.hxdev.auroraflix.data.model.CatalogTitleDetailDto
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import `in`.hxdev.auroraflix.ui.components.AuroraGlossyButton
import `in`.hxdev.auroraflix.ui.components.AuroraPosterImage
import `in`.hxdev.auroraflix.ui.components.GoldQualityBadge
import `in`.hxdev.auroraflix.ui.components.PosterCard
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldDeep
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.ObsidianElevated
import `in`.hxdev.auroraflix.ui.theme.StatusEmerald
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import `in`.hxdev.auroraflix.util.formatFileSize
import `in`.hxdev.auroraflix.util.formatRuntimeSec
import java.util.Locale
import kotlinx.coroutines.launch

@Composable
fun DetailScreen(
    titleId: Long,
    apiClient: AuroraApiClient,
    downloadManager: OfflineDownloadManager,
    onBack: () -> Unit,
    onPlayFile: (titleId: Long, msgId: Int, resumeMs: Long) -> Unit,
    onOpenDetail: (Long) -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val snackbar = remember { SnackbarHostState() }
    val downloads by downloadManager.downloads.collectAsState()

    var detail by remember { mutableStateOf<CatalogTitleDetailDto?>(null) }
    var inMyList by remember { mutableStateOf(false) }
    var loading by remember { mutableStateOf(true) }
    var selectedSeason by remember { mutableIntStateOf(0) }
    val selectedEpisodeEditions = remember { mutableStateMapOf<String, Int>() }

    LaunchedEffect(titleId) {
        loading = true
        apiClient.getTitleDetail(titleId)
            .onSuccess { d ->
                detail = d
                inMyList = d.title.inMyList
                if (d.seasons.isNotEmpty() && selectedSeason == 0) {
                    selectedSeason = d.seasons.first().season
                }
            }
            .onFailure { snackbar.showSnackbar(it.message ?: "Failed to load title") }
        loading = false
    }

    val downloadsByMsg = remember(downloads) { downloads.associateBy { it.msgId } }

    fun triggerOfflineDownload(file: CatalogFileDto, episodeLabel: String) {
        val t = detail?.title ?: return
        val matchingSubs = detail?.subtitles.orEmpty().filter {
            (it.season == file.season && it.episode == file.episode) || (it.season == 0 && it.episode == 0)
        }
        downloadManager.enqueueDownload(
            msgId = file.msgId,
            titleId = t.id,
            title = t.title,
            episodeLabel = episodeLabel,
            season = file.season,
            episode = file.episode,
            qualityLabel = file.qualityLabel.ifBlank { file.resolution },
            posterUrl = t.artworkPoster(),
            fileName = file.fileName,
            downloadUrl = file.downloadUrl,
            knownSizeBytes = file.size,
            subtitles = matchingSubs,
        )
        scope.launch { snackbar.showSnackbar("Downloading ${file.qualityLabel.ifBlank { file.resolution }} offline...") }
    }

    Scaffold(
        containerColor = ObsidianBg,
        snackbarHost = { SnackbarHost(snackbar) },
    ) { innerPadding ->
        if (loading || detail == null) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(innerPadding),
                contentAlignment = Alignment.Center,
            ) {
                if (loading) CircularProgressIndicator(color = GoldBright)
                else Text("Title unavailable", color = TextSecondary)
            }
            return@Scaffold
        }

        val d = detail!!
        val title = d.title
        val isSeries = title.mediaType == "series" || d.seasons.isNotEmpty()
        val seasonsList = d.seasons
        val primaryFile = remember(d, selectedSeason) {
            val resumeId = d.progress?.msgId ?: 0
            d.files.firstOrNull { it.msgId == resumeId } ?: d.files.firstOrNull()
        }
        val primaryOffline = primaryFile?.let { downloadsByMsg[it.msgId] }

        LazyColumn(
            modifier = Modifier
                .fillMaxSize()
                .padding(bottom = innerPadding.calculateBottomPadding()),
            contentPadding = PaddingValues(bottom = 42.dp),
        ) {
            // Backdrop Hero + Actions
            item {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(340.dp),
                ) {
                    AuroraPosterImage(
                        primaryUrl = title.artworkBackdrop(),
                        fallbackUrl = title.artworkPoster(),
                        title = title.title,
                        modifier = Modifier.fillMaxSize(),
                    )
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .background(
                                Brush.verticalGradient(
                                    0.0f to ObsidianBg.copy(alpha = 0.6f),
                                    0.45f to Color.Transparent,
                                    1.0f to ObsidianBg,
                                )
                            )
                    )
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .statusBarsPadding()
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        IconButton(
                            onClick = onBack,
                            modifier = Modifier
                                .clip(CircleShape)
                                .background(Color(0x990A0A0D))
                                .border(1.dp, GoldBorder, CircleShape),
                        ) {
                            Icon(Icons.AutoMirrored.Rounded.ArrowBack, contentDescription = "Back", tint = TextPrimary)
                        }
                        IconButton(
                            onClick = {
                                val target = !inMyList
                                inMyList = target
                                scope.launch {
                                    apiClient.setWatchlist(title.id, target)
                                        .onSuccess {
                                            snackbar.showSnackbar(if (target) "Added to My List" else "Removed from My List")
                                        }
                                        .onFailure {
                                            inMyList = !target
                                        }
                                }
                            },
                            modifier = Modifier
                                .clip(CircleShape)
                                .background(Color(0x990A0A0D))
                                .border(1.dp, if (inMyList) GoldBright else GoldBorder, CircleShape),
                        ) {
                            Icon(
                                imageVector = if (inMyList) Icons.Rounded.Bookmark else Icons.Rounded.BookmarkBorder,
                                contentDescription = "My List",
                                tint = if (inMyList) GoldBright else TextPrimary,
                            )
                        }
                    }

                    Column(
                        modifier = Modifier
                            .align(Alignment.BottomStart)
                            .padding(horizontal = 16.dp, vertical = 8.dp),
                    ) {
                        Text(title.title, style = MaterialTheme.typography.headlineLarge, fontWeight = FontWeight.Black)
                        Spacer(Modifier.height(6.dp))
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            if (title.year > 0) GoldQualityBadge("${title.year}")
                            if (title.runtimeSec > 0) GoldQualityBadge(formatRuntimeSec(title.runtimeSec))
                            if (title.rating > 0.0) {
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    Icon(Icons.Rounded.Star, null, tint = GoldBright, modifier = Modifier.size(14.dp))
                                    Spacer(Modifier.width(3.dp))
                                    Text(String.format(Locale.US, "%.1f", title.rating), color = GoldBright, fontWeight = FontWeight.Bold, fontSize = 12.sp)
                                }
                            }
                            if (title.bestQualityLabel.isNotBlank()) {
                                GoldQualityBadge(title.bestQualityLabel)
                            }
                        }
                    }
                }
            }

            // Overview + Action Buttons
            item {
                Column(modifier = Modifier.padding(horizontal = 16.dp)) {
                    if (title.genres.isNotBlank()) {
                        Text(title.genres, color = GoldBright.copy(alpha = 0.85f), fontSize = 12.sp, fontWeight = FontWeight.Medium)
                        Spacer(Modifier.height(8.dp))
                    }
                    if (title.overview.isNotBlank()) {
                        Text(title.overview, color = TextSecondary, fontSize = 14.sp, lineHeight = 20.sp)
                        Spacer(Modifier.height(14.dp))
                    }

                    if (primaryFile != null) {
                        val resumePos = d.progress?.positionMs ?: 0L
                        val canResume = resumePos > 5000L
                        val offlineReady = primaryOffline?.status == OfflineStatus.COMPLETED
                        AuroraGlossyButton(
                            onClick = {
                                val startMs = if (primaryFile.msgId == d.progress?.msgId && canResume) resumePos else 0L
                                onPlayFile(title.id, primaryFile.msgId, startMs)
                            },
                            height = 48.dp,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Icon(Icons.Rounded.PlayArrow, null)
                            Spacer(Modifier.width(6.dp))
                            Text(
                                text = when {
                                    offlineReady && canResume -> "Resume Offline"
                                    offlineReady -> "Play Offline"
                                    canResume -> "Resume"
                                    isSeries && primaryFile.season > 0 -> "Play S%02dE%02d".format(primaryFile.season, primaryFile.episode)
                                    else -> "Play Movie"
                                },
                                fontWeight = FontWeight.ExtraBold,
                            )
                        }

                        Spacer(Modifier.height(12.dp))

                        // Sleek Netflix-style 1-row Secondary Action Bar
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(14.dp))
                                .background(ObsidianCard)
                                .border(1.dp, GoldBorder, RoundedCornerShape(14.dp))
                                .padding(vertical = 8.dp),
                            horizontalArrangement = Arrangement.SpaceEvenly,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            DetailActionIconTile(
                                icon = if (inMyList) Icons.Rounded.Bookmark else Icons.Rounded.BookmarkBorder,
                                label = if (inMyList) "In My List" else "My List",
                                active = inMyList,
                                onClick = {
                                    val target = !inMyList
                                    inMyList = target
                                    scope.launch {
                                        apiClient.setWatchlist(title.id, target)
                                            .onSuccess {
                                                snackbar.showSnackbar(if (target) "Added to My List" else "Removed from My List")
                                            }
                                            .onFailure { inMyList = !target }
                                    }
                                },
                            )
                            if (d.trailerUrl.isNotBlank()) {
                                DetailActionIconTile(
                                    icon = Icons.Rounded.SmartDisplay,
                                    label = "Trailer",
                                    active = false,
                                    onClick = {
                                        runCatching {
                                            context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(d.trailerUrl)))
                                        }
                                    },
                                )
                            }
                            if (!isSeries) {
                                DetailActionIconTile(
                                    icon = if (offlineReady) Icons.Rounded.DownloadDone else Icons.Rounded.Download,
                                    label = when (primaryOffline?.status) {
                                        OfflineStatus.COMPLETED -> "Downloaded"
                                        OfflineStatus.DOWNLOADING -> "${(primaryOffline.progressFraction() * 100).toInt()}%"
                                        OfflineStatus.PAUSED -> "Resume"
                                        else -> "Offline"
                                    },
                                    active = offlineReady || primaryOffline?.status == OfflineStatus.DOWNLOADING,
                                    onClick = {
                                        if (primaryOffline?.status == OfflineStatus.DOWNLOADING) {
                                            downloadManager.pauseDownload(primaryFile.msgId)
                                        } else if (primaryOffline?.status == OfflineStatus.PAUSED || primaryOffline?.status == OfflineStatus.FAILED) {
                                            downloadManager.resumeDownload(primaryFile.msgId, primaryFile.downloadUrl)
                                        } else {
                                            triggerOfflineDownload(primaryFile, "")
                                        }
                                    },
                                )
                            }
                            DetailActionIconTile(
                                icon = Icons.AutoMirrored.Rounded.OpenInNew,
                                label = "VLC / Ext",
                                active = false,
                                onClick = {
                                    val intent = Intent(Intent.ACTION_VIEW).apply {
                                        setDataAndType(Uri.parse(primaryFile.streamUrl), "video/*")
                                        putExtra("title", title.title)
                                    }
                                    runCatching { context.startActivity(Intent.createChooser(intent, "Open in External Player")) }
                                },
                            )
                        }
                    }
                    Spacer(Modifier.height(20.dp))
                }
            }

            // Cast Row (if TMDB credits available)
            if (d.cast.isNotEmpty()) {
                item {
                    Text(
                        text = "Cast",
                        style = MaterialTheme.typography.titleLarge,
                        modifier = Modifier.padding(horizontal = 16.dp),
                    )
                    Spacer(Modifier.height(10.dp))
                    LazyRow(
                        contentPadding = PaddingValues(horizontal = 16.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        items(d.cast, key = { it.id }) { member ->
                            CastCard(member)
                        }
                    }
                    Spacer(Modifier.height(20.dp))
                }
            }

            // Series Seasons & Grouped Episodes
            if (isSeries && seasonsList.isNotEmpty()) {
                item {
                    Text(
                        text = "Episodes",
                        style = MaterialTheme.typography.titleLarge,
                        modifier = Modifier.padding(horizontal = 16.dp),
                    )
                    Spacer(Modifier.height(10.dp))
                    LazyRow(
                        contentPadding = PaddingValues(horizontal = 16.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        items(seasonsList, key = { it.season }) { seasonGroup ->
                            val active = selectedSeason == seasonGroup.season
                            Box(
                                modifier = Modifier
                                    .clip(RoundedCornerShape(12.dp))
                                    .background(if (active) GoldPrimary else ObsidianCard)
                                    .border(1.dp, if (active) GoldBright else GoldBorder, RoundedCornerShape(12.dp))
                                    .clickable { selectedSeason = seasonGroup.season }
                                    .padding(horizontal = 16.dp, vertical = 9.dp),
                            ) {
                                Text(
                                    text = "Season ${seasonGroup.season} (${seasonGroup.episodes.size})",
                                    color = if (active) GoldInk else TextPrimary,
                                    fontWeight = FontWeight.Bold,
                                    fontSize = 13.sp,
                                )
                            }
                        }
                    }
                    Spacer(Modifier.height(14.dp))
                }

                val currentSeasonEpisodes = seasonsList.firstOrNull { it.season == selectedSeason }?.episodes
                    ?: seasonsList.first().episodes
                items(currentSeasonEpisodes, key = { "s${it.season}e${it.episode}" }) { ep ->
                    val epKey = "${ep.season}:${ep.episode}"
                    val chosenMsgId = selectedEpisodeEditions[epKey] ?: ep.bestFile?.msgId ?: 0
                    val activeEdition = ep.editions.firstOrNull { it.msgId == chosenMsgId } ?: ep.bestFile
                    val offlineItem = activeEdition?.let { downloadsByMsg[it.msgId] }

                    GroupedEpisodeCard(
                        ep = ep,
                        activeEdition = activeEdition,
                        offlineItem = offlineItem,
                        onSelectEdition = { file -> selectedEpisodeEditions[epKey] = file.msgId },
                        onPlay = { file ->
                            val resume = if (!ep.completed && ep.resumePositionMs > 5000L && file.msgId == (d.progress?.msgId ?: 0)) ep.resumePositionMs else 0L
                            onPlayFile(title.id, file.msgId, resume)
                        },
                        onDownload = { file ->
                            triggerOfflineDownload(file, "S%02dE%02d • %s".format(ep.season, ep.episode, ep.name))
                        },
                    )
                    Spacer(Modifier.height(10.dp))
                }
            } else {
                // Movie Editions List
                item {
                    Text(
                        text = if (isSeries) "Available Episodes" else "Available Versions & Quality",
                        style = MaterialTheme.typography.titleLarge,
                        modifier = Modifier.padding(horizontal = 16.dp),
                    )
                    Spacer(Modifier.height(10.dp))
                }
                items(d.files, key = { it.msgId }) { file ->
                    val offline = downloadsByMsg[file.msgId]
                    FileOptionRow(
                        file = file,
                        isSeries = isSeries,
                        offlineItem = offline,
                        onPlay = {
                            val resume = if (file.msgId == d.progress?.msgId) d.progress.positionMs else 0L
                            onPlayFile(title.id, file.msgId, resume)
                        },
                        onDownload = { triggerOfflineDownload(file, "") },
                    )
                    Spacer(Modifier.height(10.dp))
                }
            }

            // More Like This
            if (d.similarTitles.isNotEmpty()) {
                item {
                    Spacer(Modifier.height(12.dp))
                    Text(
                        text = "More Like This",
                        style = MaterialTheme.typography.titleLarge,
                        modifier = Modifier.padding(horizontal = 16.dp),
                    )
                    Spacer(Modifier.height(10.dp))
                    LazyRow(
                        contentPadding = PaddingValues(horizontal = 16.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        items(d.similarTitles, key = { "sim_${it.id}" }) { sim ->
                            PosterCard(item = sim, onClick = { onOpenDetail(sim.id) })
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun CastCard(member: CastMemberDto) {
    Column(
        modifier = Modifier
            .width(84.dp)
            .clip(RoundedCornerShape(12.dp))
            .background(ObsidianCard)
            .border(1.dp, GoldBorder, RoundedCornerShape(12.dp))
            .padding(6.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Box(
            modifier = Modifier
                .size(62.dp)
                .clip(CircleShape)
                .background(ObsidianElevated),
        ) {
            AuroraPosterImage(
                primaryUrl = member.profileUrl,
                fallbackUrl = "",
                title = member.name,
                modifier = Modifier.fillMaxSize(),
            )
        }
        Spacer(Modifier.height(6.dp))
        Text(member.name, color = TextPrimary, fontSize = 11.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (member.character.isNotBlank()) {
            Text(member.character, color = TextSecondary, fontSize = 10.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
private fun GroupedEpisodeCard(
    ep: CatalogEpisodeGroupDto,
    activeEdition: CatalogFileDto?,
    offlineItem: OfflineDownloadItem?,
    onSelectEdition: (CatalogFileDto) -> Unit,
    onPlay: (CatalogFileDto) -> Unit,
    onDownload: (CatalogFileDto) -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp)
            .clip(RoundedCornerShape(14.dp))
            .background(ObsidianCard)
            .border(1.dp, GoldBorder, RoundedCornerShape(14.dp))
            .clickable(enabled = activeEdition != null) { activeEdition?.let(onPlay) }
            .padding(12.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(
                modifier = Modifier
                    .width(126.dp)
                    .aspectRatio(16f / 9f)
                    .clip(RoundedCornerShape(10.dp)),
            ) {
                AuroraPosterImage(
                    primaryUrl = ep.stillUrl,
                    fallbackUrl = activeEdition?.thumbUrl.orEmpty(),
                    title = ep.name,
                    modifier = Modifier.fillMaxSize(),
                )
                Box(
                    modifier = Modifier
                        .align(Alignment.Center)
                        .size(34.dp)
                        .clip(CircleShape)
                        .background(GoldPrimary.copy(alpha = 0.9f)),
                    contentAlignment = Alignment.Center,
                ) {
                    Icon(Icons.Rounded.PlayArrow, null, tint = GoldInk, modifier = Modifier.size(22.dp))
                }
                if (ep.completed) {
                    Box(
                        modifier = Modifier
                            .align(Alignment.TopStart)
                            .padding(5.dp)
                            .clip(RoundedCornerShape(6.dp))
                            .background(Color(0xCC064E3B))
                            .padding(horizontal = 5.dp, vertical = 2.dp),
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(Icons.Rounded.CheckCircle, null, tint = StatusEmerald, modifier = Modifier.size(11.dp))
                            Spacer(Modifier.width(3.dp))
                            Text("Watched", color = StatusEmerald, fontSize = 9.sp, fontWeight = FontWeight.Bold)
                        }
                    }
                } else if (ep.progressFraction() > 0.02f) {
                    LinearProgressIndicator(
                        progress = { ep.progressFraction() },
                        color = GoldPrimary,
                        trackColor = Color(0x66000000),
                        gapSize = 0.dp,
                        drawStopIndicator = {},
                        modifier = Modifier.align(Alignment.BottomCenter).fillMaxWidth().height(3.dp),
                    )
                }
            }

            Spacer(Modifier.width(12.dp))

            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = "E%02d • %s".format(ep.episode, ep.name),
                    color = TextPrimary,
                    fontWeight = FontWeight.Bold,
                    fontSize = 14.sp,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                val meta = buildList {
                    if (ep.runtimeSec > 0) add(formatRuntimeSec(ep.runtimeSec))
                    activeEdition?.let { add(formatFileSize(it.size)) }
                }.joinToString(" • ")
                if (meta.isNotBlank()) {
                    Text(meta, color = GoldDeep, fontSize = 11.sp, fontWeight = FontWeight.SemiBold)
                }
                if (ep.overview.isNotBlank()) {
                    Spacer(Modifier.height(4.dp))
                    Text(ep.overview, color = TextSecondary, fontSize = 11.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }

            if (activeEdition != null) {
                IconButton(onClick = { onDownload(activeEdition) }) {
                    val done = offlineItem?.status == OfflineStatus.COMPLETED
                    Icon(
                        imageVector = if (done) Icons.Rounded.DownloadDone else Icons.Rounded.Download,
                        contentDescription = "Save Offline",
                        tint = if (done) StatusEmerald else GoldBright,
                    )
                }
            }
        }

        if (ep.editions.isNotEmpty()) {
            Spacer(Modifier.height(8.dp))
            LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                items(ep.editions, key = { it.msgId }) { file ->
                    val selected = activeEdition?.msgId == file.msgId
                    Box(
                        modifier = Modifier
                            .clip(RoundedCornerShape(8.dp))
                            .background(if (selected) GoldPrimary.copy(alpha = 0.22f) else ObsidianElevated)
                            .border(1.dp, if (selected) GoldBright else GoldBorder, RoundedCornerShape(8.dp))
                            .clickable { onSelectEdition(file) }
                            .padding(horizontal = 9.dp, vertical = 4.dp),
                    ) {
                        Text(
                            text = "${file.resolution.ifBlank { file.qualityLabel }} • ${formatFileSize(file.size)}",
                            color = if (selected) GoldBright else TextSecondary,
                            fontSize = 11.sp,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun FileOptionRow(
    file: CatalogFileDto,
    isSeries: Boolean,
    offlineItem: OfflineDownloadItem?,
    onPlay: () -> Unit,
    onDownload: () -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp)
            .clip(RoundedCornerShape(14.dp))
            .background(ObsidianCard)
            .border(1.dp, GoldBorder, RoundedCornerShape(14.dp))
            .clickable(onClick = onPlay)
            .padding(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (file.thumbUrl.isNotBlank()) {
            Box(
                modifier = Modifier
                    .width(96.dp)
                    .aspectRatio(16f / 9f)
                    .clip(RoundedCornerShape(8.dp)),
            ) {
                AuroraPosterImage(
                    primaryUrl = file.thumbUrl,
                    fallbackUrl = file.thumbUrl,
                    title = file.fileName,
                    modifier = Modifier.fillMaxSize(),
                )
            }
            Spacer(Modifier.width(12.dp))
        }
        Column(modifier = Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (isSeries && file.episode > 0) {
                    Text(
                        text = "S%02dE%02d".format(file.season, file.episode),
                        color = GoldBright,
                        fontWeight = FontWeight.ExtraBold,
                        fontSize = 13.sp,
                    )
                }
                GoldQualityBadge(text = file.qualityLabel.ifBlank { file.resolution })
                Text(
                    text = formatFileSize(file.size),
                    color = TextSecondary,
                    fontSize = 12.sp,
                )
            }
            Spacer(Modifier.height(4.dp))
            Text(
                text = file.fileName,
                color = TextPrimary,
                fontSize = 12.sp,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (file.durationSec > 0) {
                Text(
                    text = formatRuntimeSec(file.durationSec),
                    color = TextSecondary,
                    fontSize = 11.sp,
                )
            }
        }
        IconButton(onClick = onDownload) {
            val done = offlineItem?.status == OfflineStatus.COMPLETED
            Icon(
                imageVector = if (done) Icons.Rounded.DownloadDone else Icons.Rounded.Download,
                contentDescription = "Save Offline",
                tint = if (done) StatusEmerald else GoldBright,
            )
        }
        IconButton(
            onClick = onPlay,
            modifier = Modifier
                .size(40.dp)
                .clip(CircleShape)
                .background(GoldPrimary),
        ) {
            Icon(Icons.Rounded.PlayArrow, contentDescription = "Play", tint = GoldInk)
        }
    }
}

@Composable
private fun DetailActionIconTile(
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    label: String,
    active: Boolean,
    onClick: () -> Unit,
) {
    Column(
        modifier = Modifier
            .clip(RoundedCornerShape(10.dp))
            .clickable(onClick = onClick)
            .padding(horizontal = 12.dp, vertical = 6.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Icon(
            imageVector = icon,
            contentDescription = label,
            tint = if (active) GoldPrimary else TextPrimary,
            modifier = Modifier.size(22.dp),
        )
        Spacer(Modifier.height(4.dp))
        Text(
            text = label,
            color = if (active) GoldBright else TextSecondary,
            fontSize = 11.sp,
            fontWeight = FontWeight.Medium,
            textAlign = TextAlign.Center,
            maxLines = 1,
        )
    }
}
