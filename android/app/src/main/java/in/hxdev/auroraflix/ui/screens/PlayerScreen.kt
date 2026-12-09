package `in`.hxdev.auroraflix.ui.screens

import android.app.Activity
import android.app.PictureInPictureParams
import android.content.Context
import android.content.Intent
import android.content.pm.ActivityInfo
import android.graphics.Typeface
import android.media.AudioManager
import android.net.Uri
import android.os.Build
import android.util.Rational
import android.view.WindowManager
import androidx.activity.compose.BackHandler
import androidx.annotation.OptIn
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.automirrored.rounded.OpenInNew
import androidx.compose.material.icons.automirrored.rounded.PlaylistPlay
import androidx.compose.material.icons.automirrored.rounded.VolumeUp
import androidx.compose.material.icons.rounded.AspectRatio
import androidx.compose.material.icons.rounded.Bookmark
import androidx.compose.material.icons.rounded.BookmarkBorder
import androidx.compose.material.icons.rounded.Brightness6
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Forward10
import androidx.compose.material.icons.rounded.HighQuality
import androidx.compose.material.icons.rounded.Lock
import androidx.compose.material.icons.rounded.LockOpen
import androidx.compose.material.icons.rounded.PictureInPictureAlt
import androidx.compose.material.icons.rounded.Replay10
import androidx.compose.material.icons.rounded.SkipNext
import androidx.compose.material.icons.rounded.Speed
import androidx.compose.material.icons.rounded.Subtitles
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.PlaybackParameters
import androidx.media3.common.Player
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.TrackSelectionParameters
import androidx.media3.common.Tracks
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.DefaultDataSource
import androidx.media3.datasource.TransferListener
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.mediacodec.MediaCodecSelector
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.exoplayer.upstream.DefaultAllocator
import androidx.media3.extractor.DefaultExtractorsFactory
import androidx.media3.ui.AspectRatioFrameLayout
import androidx.media3.ui.CaptionStyleCompat
import androidx.media3.ui.PlayerView
import io.github.anilbeesetti.nextlib.media3ext.ffdecoder.NextRenderersFactory
import `in`.hxdev.auroraflix.data.download.OfflineDownloadManager
import `in`.hxdev.auroraflix.data.local.UserPreferences
import `in`.hxdev.auroraflix.data.model.CatalogEpisodeGroupDto
import `in`.hxdev.auroraflix.data.model.CatalogFileDto
import `in`.hxdev.auroraflix.data.model.CatalogTitleDetailDto
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import `in`.hxdev.auroraflix.player.ClusterRangeDataSource
import `in`.hxdev.auroraflix.player.MultiTapSeekCalculator
import `in`.hxdev.auroraflix.ui.components.AuroraExitConfirmDialog
import `in`.hxdev.auroraflix.ui.components.AuroraPosterImage
import `in`.hxdev.auroraflix.ui.components.GoldQualityBadge
import `in`.hxdev.auroraflix.ui.components.PlayPauseMorphIcon
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldGlossBrush
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.ObsidianElevated
import `in`.hxdev.auroraflix.ui.theme.StatusDanger
import `in`.hxdev.auroraflix.ui.theme.StatusEmerald
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import `in`.hxdev.auroraflix.util.buildAudioTrackDisplayLabel
import `in`.hxdev.auroraflix.util.formatDurationMs
import `in`.hxdev.auroraflix.util.formatFileSize
import `in`.hxdev.auroraflix.util.formatLanguageDisplay
import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private enum class PlayerSheetType {
    NONE,
    TRACKS,
    EPISODES,
    QUALITY,
    SPEED,
}

@kotlin.OptIn(ExperimentalMaterial3Api::class)
@OptIn(UnstableApi::class)
@Composable
fun PlayerScreen(
    titleId: Long,
    initialMsgId: Int,
    initialResumeMs: Long,
    isInPictureInPicture: Boolean,
    apiClient: AuroraApiClient,
    userPreferences: UserPreferences,
    downloadManager: OfflineDownloadManager,
    dataSourceFactory: DataSource.Factory,
    onBack: () -> Unit,
) {
    val context = LocalContext.current
    val activity = context as? Activity
    val scope = rememberCoroutineScope()
    val prefs by userPreferences.state.collectAsState()
    val skipMs = prefs.skipSeconds * 1000L

    var currentMsgId by remember(initialMsgId) { mutableIntStateOf(initialMsgId) }
    var pendingSeekMs by remember(initialResumeMs) { mutableLongStateOf(initialResumeMs) }

    var detail by remember { mutableStateOf<CatalogTitleDetailDto?>(null) }
    var activeFile by remember { mutableStateOf<CatalogFileDto?>(null) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var buffering by remember { mutableStateOf(true) }
    var isPlaying by remember { mutableStateOf(false) }
    var playWhenReadyState by remember { mutableStateOf(true) }
    var durationMs by remember { mutableLongStateOf(0L) }
    var positionMs by remember { mutableLongStateOf(initialResumeMs) }
    var playbackEnded by remember { mutableStateOf(false) }
    var inMyList by remember(titleId) { mutableStateOf(false) }

    var showHud by remember { mutableStateOf(true) }
    var hudInteractionTick by remember { mutableIntStateOf(0) }
    var locked by remember { mutableStateOf(false) }
    var activeSheet by remember { mutableStateOf(PlayerSheetType.NONE) }
    var seekDragPos by remember { mutableStateOf<Float?>(null) }
    var playbackSpeed by remember { mutableFloatStateOf(1.0f) }
    var resizeMode by remember { mutableIntStateOf(AspectRatioFrameLayout.RESIZE_MODE_FIT) }
    var resizeBanner by remember { mutableStateOf<String?>(null) }

    var multiTapState by remember { mutableStateOf(MultiTapSeekCalculator.MultiTapState()) }
    var multiTapAnchorPosMs by remember { mutableLongStateOf(initialResumeMs) }
    var pendingSeekTargetMs by remember { mutableStateOf<Long?>(null) }
    var skipBurstTick by remember { mutableIntStateOf(0) }
    var lastRawTapAtMs by remember { mutableLongStateOf(0L) }
    var lastRawTapSide by remember { mutableIntStateOf(MultiTapSeekCalculator.SIDE_NONE) }
    var pendingSingleTapJob by remember { mutableStateOf<Job?>(null) }
    var playPulseTick by remember { mutableIntStateOf(0) }
    var playHaloVisible by remember { mutableStateOf(false) }

    var currentTracks by remember { mutableStateOf(Tracks.EMPTY) }
    var appliedPreferredAudioForMsg by remember { mutableIntStateOf(0) }

    var meterType by remember { mutableStateOf<String?>(null) } // "brightness" or "volume"
    var meterPercent by remember { mutableIntStateOf(50) }
    var meterHideTick by remember { mutableIntStateOf(0) }

    var nextPromptDismissedForMsg by remember { mutableIntStateOf(0) }
    var nextCountdownSec by remember { mutableIntStateOf(8) }
    val failedEditionIds = remember { mutableStateListOf<Int>() }
    var autoFallbackAttempted by remember { mutableStateOf(false) }

    var showExitConfirm by remember { mutableStateOf(false) }
    var wasPlayingBeforeExitPrompt by remember { mutableStateOf(false) }
    var isExitingPlayer by remember { mutableStateOf(false) }
    var progressSavedOnExit by remember { mutableStateOf(false) }

    val offlineRecord = remember(currentMsgId) { downloadManager.getCompletedItem(currentMsgId) }

    val routingDataSourceFactory = remember(context, dataSourceFactory) {
        val fileFactory = DefaultDataSource.Factory(context)
        DataSource.Factory {
            object : DataSource {
                private var delegate: DataSource? = null
                private var pendingListener: TransferListener? = null
                override fun addTransferListener(transferListener: TransferListener) {
                    pendingListener = transferListener
                    delegate?.addTransferListener(transferListener)
                }

                override fun open(dataSpec: DataSpec): Long {
                    val scheme = dataSpec.uri.scheme?.lowercase()
                    val ds = if (scheme == "http" || scheme == "https") {
                        dataSourceFactory.createDataSource()
                    } else {
                        fileFactory.createDataSource()
                    }
                    pendingListener?.let { ds.addTransferListener(it) }
                    delegate = ds
                    return ds.open(dataSpec)
                }

                override fun read(buffer: ByteArray, offset: Int, length: Int): Int =
                    delegate?.read(buffer, offset, length) ?: C.RESULT_END_OF_INPUT

                override fun getUri(): Uri? = delegate?.uri
                override fun getResponseHeaders(): Map<String, List<String>> = delegate?.responseHeaders ?: emptyMap()
                override fun close() {
                    try {
                        delegate?.close()
                    } finally {
                        delegate = null
                    }
                }
            }
        }
    }

    val exoPlayer = remember(context) {
        val codecSelector = MediaCodecSelector { mimeType, requiresSecure, requiresTunneling ->
            val primary = MediaCodecSelector.DEFAULT.getDecoderInfos(mimeType, requiresSecure, requiresTunneling)
            if (mimeType == MimeTypes.VIDEO_DOLBY_VISION) {
                val hevcFallback = MediaCodecSelector.DEFAULT.getDecoderInfos(
                    MimeTypes.VIDEO_H265,
                    requiresSecure,
                    requiresTunneling,
                )
                (primary + hevcFallback).distinctBy { it.name }
            } else {
                primary
            }
        }
        val renderersFactory = NextRenderersFactory(context)
            .setExtensionRendererMode(DefaultRenderersFactory.EXTENSION_RENDERER_MODE_ON)
            .setEnableDecoderFallback(true)
            .setMediaCodecSelector(codecSelector)
        val extractorsFactory = DefaultExtractorsFactory()
            .setConstantBitrateSeekingEnabled(true)
        val loadControl = DefaultLoadControl.Builder()
            .setAllocator(DefaultAllocator(/* trimOnReset = */ true, C.DEFAULT_BUFFER_SEGMENT_SIZE))
            .setBufferDurationsMs(10_000, 25_000, 900, 1_800)
            .setTargetBufferBytes(20 * 1024 * 1024)
            .setPrioritizeTimeOverSizeThresholds(false)
            .build()
        val audioAttributes = AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA)
            .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE)
            .build()
        ExoPlayer.Builder(context, renderersFactory)
            .setMediaSourceFactory(DefaultMediaSourceFactory(routingDataSourceFactory, extractorsFactory))
            .setLoadControl(loadControl)
            .setAudioAttributes(audioAttributes, /* handleAudioFocus = */ true)
            .build()
            .apply {
                trackSelectionParameters = trackSelectionParameters.buildUpon()
                    .setAudioOffloadPreferences(
                        TrackSelectionParameters.AudioOffloadPreferences.Builder()
                            .setAudioOffloadMode(TrackSelectionParameters.AudioOffloadPreferences.AUDIO_OFFLOAD_MODE_DISABLED)
                            .build()
                    )
                    .build()
                playWhenReady = true
            }
    }

    // Immersive fullscreen & landscape handling
    DisposableEffect(activity) {
        activity?.requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
        val window = activity?.window
        if (window != null) {
            window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
            WindowCompat.setDecorFitsSystemWindows(window, false)
            val ctrl = WindowInsetsControllerCompat(window, window.decorView)
            ctrl.hide(WindowInsetsCompat.Type.systemBars())
            ctrl.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        }
        onDispose {
            if (window != null) {
                window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                WindowInsetsControllerCompat(window, window.decorView).show(WindowInsetsCompat.Type.systemBars())
            }
            activity?.requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT
        }
    }

    LaunchedEffect(titleId) {
        apiClient.getTitleDetail(titleId)
            .onSuccess {
                detail = it
                inMyList = it.title.inMyList
            }
            .onFailure {
                if (offlineRecord == null) {
                    errorMsg = it.message ?: "Unable to fetch stream metadata"
                }
            }
    }

    LaunchedEffect(detail, currentMsgId, offlineRecord) {
        val d = detail
        val targetFile = d?.files?.firstOrNull { it.msgId == currentMsgId }
            ?: if (offlineRecord != null) {
                CatalogFileDto(
                    msgId = offlineRecord.msgId,
                    titleId = offlineRecord.titleId,
                    fileName = offlineRecord.fileName,
                    size = offlineRecord.totalBytes,
                    qualityLabel = offlineRecord.qualityLabel,
                    season = offlineRecord.season,
                    episode = offlineRecord.episode,
                )
            } else {
                d?.files?.firstOrNull()
            }

        if (targetFile != null) {
            activeFile = targetFile
            errorMsg = null
            playbackEnded = false

            val localOffline = downloadManager.getCompletedItem(targetFile.msgId)
            val mediaUri = if (localOffline != null) {
                Uri.fromFile(File(localOffline.localFilePath))
            } else {
                Uri.parse(targetFile.streamUrl)
            }

            val subConfigs = if (localOffline != null && localOffline.subtitles.isNotEmpty()) {
                localOffline.subtitles.map { sub ->
                    MediaItem.SubtitleConfiguration.Builder(Uri.fromFile(File(sub.localPath)))
                        .setMimeType(subtitleMimeType(sub.fileName))
                        .setLanguage(sub.language)
                        .setLabel("${formatLanguageDisplay(sub.language).ifBlank { sub.language.uppercase() }} (Offline)")
                        .build()
                }
            } else {
                d?.subtitles.orEmpty().filter {
                    (it.season == targetFile.season && it.episode == targetFile.episode) ||
                        (it.season == 0 && it.episode == 0)
                }.map { sub ->
                    MediaItem.SubtitleConfiguration.Builder(Uri.parse(sub.streamUrl))
                        .setMimeType(subtitleMimeType(sub.fileName))
                        .setLanguage(sub.language)
                        .setLabel("${formatLanguageDisplay(sub.language).ifBlank { sub.language.uppercase() }} • ${sub.fileName}")
                        .build()
                }
            }

            val item = MediaItem.Builder()
                .setUri(mediaUri)
                .setSubtitleConfigurations(subConfigs)
                .build()

            exoPlayer.setMediaItem(item)
            if (pendingSeekMs > 2000L) {
                exoPlayer.seekTo(pendingSeekMs)
                pendingSeekMs = 0L
            }
            exoPlayer.prepare()
            exoPlayer.playWhenReady = true
        }
    }

    val currentEpisodeEditions = remember(detail, activeFile) {
        val f = activeFile ?: return@remember emptyList()
        if (detail?.seasons.orEmpty().isNotEmpty() && f.season > 0) {
            detail?.seasons.orEmpty()
                .flatMap { it.episodes }
                .firstOrNull { it.season == f.season && it.episode == f.episode }
                ?.editions.orEmpty()
        } else {
            detail?.files.orEmpty()
        }
    }
    val latestEpisodeEditions by rememberUpdatedState(currentEpisodeEditions)
    val latestActiveFile by rememberUpdatedState(activeFile)

    // Player listener & automatic Preferred Audio selection
    DisposableEffect(exoPlayer) {
        val listener = object : Player.Listener {
            override fun onPlaybackStateChanged(playbackState: Int) {
                buffering = playbackState == Player.STATE_BUFFERING
                playbackEnded = playbackState == Player.STATE_ENDED
                if (exoPlayer.duration > 0) durationMs = exoPlayer.duration
            }

            override fun onIsPlayingChanged(playing: Boolean) {
                isPlaying = playing
            }

            override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
                playWhenReadyState = playWhenReady
            }

            override fun onTracksChanged(tracks: Tracks) {
                currentTracks = tracks
                val prefLang = prefs.preferredAudioLang.trim().lowercase()
                if (prefLang.isNotBlank() && appliedPreferredAudioForMsg != currentMsgId) {
                    val audioGroups = tracks.groups.filter { it.type == C.TRACK_TYPE_AUDIO }
                    outer@ for (grp in audioGroups) {
                        for (i in 0 until grp.length) {
                            val fmt = grp.getTrackFormat(i)
                            val code = fmt.language?.lowercase().orEmpty()
                            val label = fmt.label?.lowercase().orEmpty()
                            if (code.startsWith(prefLang) || label.contains(prefLang) ||
                                formatLanguageDisplay(code).lowercase().contains(prefLang)
                            ) {
                                exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                                    .buildUpon()
                                    .setOverrideForType(TrackSelectionOverride(grp.mediaTrackGroup, i))
                                    .build()
                                appliedPreferredAudioForMsg = currentMsgId
                                break@outer
                            }
                        }
                    }
                    appliedPreferredAudioForMsg = currentMsgId
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                buffering = false
                if (error.cause is OutOfMemoryError || error.cause?.cause is OutOfMemoryError) {
                    (dataSourceFactory as? ClusterRangeDataSource.Factory)?.clearCache()
                }
                val failedId = latestActiveFile?.msgId ?: currentMsgId
                if (failedId > 0 && failedId !in failedEditionIds) {
                    failedEditionIds.add(failedId)
                }
                val isDecoderErr = error.errorCode == PlaybackException.ERROR_CODE_DECODER_INIT_FAILED ||
                    error.errorCode == PlaybackException.ERROR_CODE_DECODING_FAILED ||
                    error.errorCode == PlaybackException.ERROR_CODE_DECODER_QUERY_FAILED ||
                    error.errorCode == PlaybackException.ERROR_CODE_PARSING_CONTAINER_UNSUPPORTED ||
                    error.errorCode == PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED
                val altEdition = pickCompatibleEdition(latestEpisodeEditions, failedId, failedEditionIds)
                if (isDecoderErr && altEdition != null && !autoFallbackAttempted) {
                    autoFallbackAttempted = true
                    errorMsg = null
                    buffering = true
                    val keepPos = exoPlayer.currentPosition.coerceAtLeast(0L)
                    pendingSeekMs = if (keepPos > 2000L) keepPos else 0L
                    currentMsgId = altEdition.msgId
                    appliedPreferredAudioForMsg = 0
                    return
                }
                errorMsg = error.cause?.localizedMessage ?: error.localizedMessage ?: "Playback failed"
            }
        }
        exoPlayer.addListener(listener)
        onDispose {
            if (!progressSavedOnExit) {
                val pos = exoPlayer.currentPosition
                val dur = exoPlayer.duration
                val fileId = latestActiveFile?.msgId ?: currentMsgId
                if (fileId > 0 && pos > 5000L && dur > 0L) {
                    CoroutineScope(SupervisorJob() + Dispatchers.IO).launch {
                        apiClient.saveProgress(titleId, fileId, pos, dur)
                    }
                }
            }
            exoPlayer.removeListener(listener)
            exoPlayer.release()
        }
    }

    // Periodic progress tracker & DB sync
    LaunchedEffect(exoPlayer, activeFile) {
        var tick = 0
        while (true) {
            if (exoPlayer.playbackState == Player.STATE_READY || exoPlayer.playbackState == Player.STATE_BUFFERING) {
                val p = exoPlayer.currentPosition.coerceAtLeast(0L)
                val d = exoPlayer.duration.coerceAtLeast(0L)
                positionMs = p
                if (d > 0L) durationMs = d
                if (exoPlayer.isPlaying && ++tick % 10 == 0) {
                    val fid = activeFile?.msgId ?: currentMsgId
                    if (fid > 0 && p > 5000L) {
                        apiClient.saveProgress(titleId, fid, p, d)
                    }
                }
            }
            delay(1000L)
        }
    }

    // Auto-hide HUD after 4s idle
    LaunchedEffect(showHud, hudInteractionTick, locked, activeSheet) {
        if (showHud && activeSheet == PlayerSheetType.NONE) {
            delay(4200L)
            showHud = false
        }
    }

    LaunchedEffect(skipBurstTick) {
        val target = pendingSeekTargetMs
        if (target != null && multiTapState.tapCount > 0) {
            delay(180L)
            exoPlayer.seekTo(target)
            positionMs = target
            delay(720L)
            multiTapState = MultiTapSeekCalculator.MultiTapState()
            pendingSeekTargetMs = null
        }
    }

    LaunchedEffect(playPulseTick) {
        if (playPulseTick > 0) {
            playHaloVisible = true
            delay(320L)
            playHaloVisible = false
        }
    }

    LaunchedEffect(resizeBanner) {
        if (resizeBanner != null) {
            delay(900L)
            resizeBanner = null
        }
    }

    LaunchedEffect(meterHideTick) {
        if (meterType != null) {
            delay(850L)
            meterType = null
        }
    }

    // Compute episode playlist across all seasons for S01E10 -> S02E01 seamless progression
    val orderedEpisodes = remember(detail) {
        detail?.seasons.orEmpty().flatMap { s ->
            s.episodes.mapNotNull { ep -> ep.bestFile?.let { bf -> ep to bf } }
        }
    }
    val currentEpisodeMeta = remember(detail, activeFile) {
        val f = activeFile ?: return@remember null
        orderedEpisodes.firstOrNull { (ep, _) -> ep.season == f.season && ep.episode == f.episode }?.first
    }
    val nextEpisodePair = remember(orderedEpisodes, activeFile) {
        val f = activeFile ?: return@remember null
        val curIdx = orderedEpisodes.indexOfFirst { (ep, _) ->
            ep.season == f.season && ep.episode == f.episode
        }
        if (curIdx >= 0 && curIdx + 1 < orderedEpisodes.size) {
            orderedEpisodes[curIdx + 1]
        } else {
            val allFiles = detail?.files.orEmpty()
            val fIdx = allFiles.indexOfFirst { it.msgId == f.msgId }
            val nextRaw = if (fIdx >= 0 && fIdx + 1 < allFiles.size && detail?.title?.mediaType == "series") allFiles[fIdx + 1] else null
            nextRaw?.let { nf ->
                CatalogEpisodeGroupDto(season = nf.season, episode = nf.episode, name = "Episode ${nf.episode}") to nf
            }
        }
    }
    val nearEndForNext = nextEpisodePair != null &&
        nextPromptDismissedForMsg != currentMsgId &&
        (playbackEnded || (durationMs > 60_000L && positionMs >= durationMs - 14_000L))

    fun switchToEpisode(epFile: CatalogFileDto, startPosMs: Long = 0L) {
        val prevFid = activeFile?.msgId ?: currentMsgId
        val prevPos = exoPlayer.currentPosition
        val prevDur = exoPlayer.duration
        if (prevFid > 0 && prevPos > 5000L) {
            scope.launch { apiClient.saveProgress(titleId, prevFid, prevPos, prevDur) }
        }
        pendingSeekMs = startPosMs
        currentMsgId = epFile.msgId
        appliedPreferredAudioForMsg = 0
        nextPromptDismissedForMsg = 0
        activeSheet = PlayerSheetType.NONE
    }

    // 8-second auto-advance timer
    val nextEpisodeTarget = if (nearEndForNext && prefs.autoPlayNextEpisode) nextEpisodePair else null
    LaunchedEffect(nextEpisodeTarget?.second?.msgId) {
        val nextTarget = nextEpisodeTarget ?: return@LaunchedEffect
        for (sec in 8 downTo 1) {
            nextCountdownSec = sec
            delay(1000L)
        }
        switchToEpisode(nextTarget.second, 0L)
    }

    val audioManager = remember(context) { context.getSystemService(Context.AUDIO_SERVICE) as AudioManager }
    var currentBrightness by remember {
        mutableFloatStateOf(
            activity?.window?.attributes?.screenBrightness?.takeIf { it >= 0f } ?: 0.55f
        )
    }

    fun requestPlayerExit() {
        if (isExitingPlayer) return
        wasPlayingBeforeExitPrompt = exoPlayer.playWhenReady || exoPlayer.isPlaying
        exoPlayer.playWhenReady = false
        showExitConfirm = true
    }

    fun triggerAccumulatedSkip(side: Int) {
        val now = System.currentTimeMillis()
        val base = if (multiTapState.tapCount == 0 || multiTapState.side != side || (now - multiTapState.lastTapAtMs) > 800L) {
            exoPlayer.currentPosition.coerceAtLeast(0L).also { multiTapAnchorPosMs = it }
        } else {
            multiTapAnchorPosMs
        }
        val next = MultiTapSeekCalculator.registerTap(
            prev = multiTapState,
            side = side,
            stepMs = skipMs,
            nowMs = now,
            windowMs = 800L,
        )
        multiTapState = next
        pendingSeekTargetMs = MultiTapSeekCalculator.clampTargetPosition(base, next.accumulatedMs, durationMs)
        skipBurstTick++
        hudInteractionTick++
    }

    fun dismissExitConfirm() {
        showExitConfirm = false
        if (wasPlayingBeforeExitPrompt) {
            exoPlayer.playWhenReady = true
        }
    }

    fun triggerAnimatedExit() {
        if (isExitingPlayer) return
        showExitConfirm = false
        exoPlayer.playWhenReady = false
        val pos = exoPlayer.currentPosition
        val dur = exoPlayer.duration
        val fileId = latestActiveFile?.msgId ?: currentMsgId
        if (!progressSavedOnExit && fileId > 0 && pos > 5000L && dur > 0L) {
            progressSavedOnExit = true
            CoroutineScope(SupervisorJob() + Dispatchers.IO).launch {
                apiClient.saveProgress(titleId, fileId, pos, dur)
            }
        }
        isExitingPlayer = true
    }

    BackHandler(enabled = !isInPictureInPicture && !isExitingPlayer) {
        when {
            showExitConfirm -> dismissExitConfirm()
            activeSheet != PlayerSheetType.NONE -> activeSheet = PlayerSheetType.NONE
            locked -> {
                locked = false
                showHud = true
                hudInteractionTick++
            }
            errorMsg != null -> triggerAnimatedExit()
            else -> requestPlayerExit()
        }
    }

    val exitScale by animateFloatAsState(
        targetValue = if (isExitingPlayer) 0.84f else 1f,
        animationSpec = tween(durationMillis = 270, easing = FastOutSlowInEasing),
        label = "playerExitScale",
    )
    val exitShiftY by animateDpAsState(
        targetValue = if (isExitingPlayer) 26.dp else 0.dp,
        animationSpec = tween(durationMillis = 270, easing = FastOutSlowInEasing),
        label = "playerExitShift",
    )
    val exitCorner by animateDpAsState(
        targetValue = if (isExitingPlayer) 26.dp else 0.dp,
        animationSpec = tween(durationMillis = 240, easing = FastOutSlowInEasing),
        label = "playerExitCorner",
    )
    val exitVeilAlpha by animateFloatAsState(
        targetValue = if (isExitingPlayer) 1f else 0f,
        animationSpec = tween(durationMillis = 260, easing = FastOutSlowInEasing),
        label = "playerExitVeil",
    )
    val exitShiftPx = with(LocalDensity.current) { exitShiftY.toPx() }

    LaunchedEffect(isExitingPlayer) {
        if (isExitingPlayer) {
            delay(285L)
            exoPlayer.stop()
            onBack()
        }
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(ObsidianBg),
    ) {
    Box(
        modifier = Modifier
            .fillMaxSize()
            .graphicsLayer {
                scaleX = exitScale
                scaleY = exitScale
                translationY = exitShiftPx
                alpha = 1f - (exitVeilAlpha * 0.92f)
                shape = RoundedCornerShape(exitCorner)
                clip = exitCorner > 0.dp
            }
            .background(Color.Black),
    ) {
        val hudVisibleNow = showHud && !isInPictureInPicture && activeSheet == PlayerSheetType.NONE
        AndroidView(
            factory = { ctx ->
                PlayerView(ctx).apply {
                    player = exoPlayer
                    useController = false
                    keepScreenOn = true
                    setResizeMode(resizeMode)
                    subtitleView?.apply {
                        setApplyEmbeddedStyles(false)
                        setApplyEmbeddedFontSizes(false)
                        setStyle(
                            CaptionStyleCompat(
                                android.graphics.Color.WHITE,
                                android.graphics.Color.TRANSPARENT,
                                android.graphics.Color.TRANSPARENT,
                                CaptionStyleCompat.EDGE_TYPE_DROP_SHADOW,
                                android.graphics.Color.BLACK,
                                Typeface.DEFAULT_BOLD,
                            )
                        )
                    }
                }
            },
            update = { pv ->
                if (pv.player !== exoPlayer) pv.player = exoPlayer
                pv.setResizeMode(resizeMode)
                pv.subtitleView?.setBottomPaddingFraction(if (hudVisibleNow) 0.23f else 0.08f)
            },
            modifier = Modifier.fillMaxSize(),
        )

        // Gesture capture layer (Instant multi-tap 10->20->30s seek / HUD toggle / Brightness & Volume vertical drag)
        if (!isInPictureInPicture) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .pointerInput(locked, skipMs, durationMs) {
                        awaitEachGesture {
                            awaitFirstDown(requireUnconsumed = false)
                            val up = waitForUpOrCancellation() ?: return@awaitEachGesture
                            val tapSide = if (up.position.x < size.width / 2f) {
                                MultiTapSeekCalculator.SIDE_LEFT
                            } else {
                                MultiTapSeekCalculator.SIDE_RIGHT
                            }
                            if (locked) {
                                showHud = !showHud
                                hudInteractionTick++
                                return@awaitEachGesture
                            }
                            val now = System.currentTimeMillis()
                            val continuingBurst = multiTapState.tapCount > 0 &&
                                multiTapState.side == tapSide &&
                                (now - multiTapState.lastTapAtMs) <= 800L
                            val isSecondTapInWindow = !continuingBurst &&
                                lastRawTapSide == tapSide &&
                                (now - lastRawTapAtMs) <= 280L

                            if (continuingBurst || isSecondTapInWindow) {
                                pendingSingleTapJob?.cancel()
                                pendingSingleTapJob = null
                                lastRawTapAtMs = 0L
                                triggerAccumulatedSkip(tapSide)
                            } else {
                                lastRawTapAtMs = now
                                lastRawTapSide = tapSide
                                pendingSingleTapJob?.cancel()
                                pendingSingleTapJob = scope.launch {
                                    delay(250L)
                                    showHud = !showHud
                                    hudInteractionTick++
                                }
                            }
                        }
                    }
                    .pointerInput(locked) {
                        detectVerticalDragGestures { change, dragAmount ->
                            if (locked) return@detectVerticalDragGestures
                            val x = change.position.x
                            val h = size.height.coerceAtLeast(1)
                            val deltaNorm = (-dragAmount / (h * 0.72f))
                            if (x < size.width / 2f) {
                                currentBrightness = (currentBrightness + deltaNorm).coerceIn(0.04f, 1.0f)
                                activity?.window?.let { win ->
                                    val lp = win.attributes
                                    lp.screenBrightness = currentBrightness
                                    win.attributes = lp
                                }
                                meterType = "brightness"
                                meterPercent = (currentBrightness * 100f).toInt().coerceIn(4, 100)
                                meterHideTick++
                            } else {
                                val maxVol = audioManager.getStreamMaxVolume(AudioManager.STREAM_MUSIC).coerceAtLeast(1)
                                val curVol = audioManager.getStreamVolume(AudioManager.STREAM_MUSIC)
                                if (kotlin.math.abs(dragAmount) > 16f) {
                                    val dir = if (dragAmount < 0) AudioManager.ADJUST_RAISE else AudioManager.ADJUST_LOWER
                                    audioManager.adjustStreamVolume(AudioManager.STREAM_MUSIC, dir, 0)
                                }
                                val updatedVol = audioManager.getStreamVolume(AudioManager.STREAM_MUSIC)
                                meterType = "volume"
                                meterPercent = ((updatedVol.toFloat() / maxVol.toFloat()) * 100f).toInt().coerceIn(0, 100)
                                if (updatedVol == curVol && kotlin.math.abs(dragAmount) > 20f) {
                                    meterPercent = ((curVol.toFloat() / maxVol.toFloat()) * 100f).toInt()
                                }
                                meterHideTick++
                            }
                        }
                    },
            )
        }

        // Edge Brightness / Volume Glass Meters
        AnimatedVisibility(
            visible = meterType == "brightness",
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier
                .align(Alignment.CenterStart)
                .padding(start = 24.dp),
        ) {
            VerticalEdgeMeter(
                icon = Icons.Rounded.Brightness6,
                percent = meterPercent,
                label = "Brightness",
            )
        }

        AnimatedVisibility(
            visible = meterType == "volume",
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier
                .align(Alignment.CenterEnd)
                .padding(end = 24.dp),
        ) {
            VerticalEdgeMeter(
                icon = Icons.AutoMirrored.Rounded.VolumeUp,
                percent = meterPercent,
                label = "Volume",
            )
        }

        // Curved Left / Right Cumulative Multi-Tap Seek Ripples (-10s -> -20s -> -30s / +10s -> +20s -> +30s)
        AnimatedVisibility(
            visible = multiTapState.tapCount > 0 && multiTapState.side == MultiTapSeekCalculator.SIDE_LEFT,
            enter = fadeIn(tween(130)),
            exit = fadeOut(tween(220)),
            modifier = Modifier
                .align(Alignment.CenterStart)
                .fillMaxHeight()
                .fillMaxWidth(0.42f),
        ) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .clip(RoundedCornerShape(topEnd = 220.dp, bottomEnd = 220.dp))
                    .background(
                        Brush.horizontalGradient(
                            0.0f to GoldPrimary.copy(alpha = 0.30f),
                            0.72f to GoldPrimary.copy(alpha = 0.12f),
                            1.0f to Color.Transparent,
                        )
                    ),
                contentAlignment = Alignment.Center,
            ) {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Text("\u00AB\u00AB", color = GoldBright, fontWeight = FontWeight.Black, fontSize = 22.sp)
                    Spacer(Modifier.height(4.dp))
                    Text(
                        "${(multiTapState.accumulatedMs / 1000L)}s",
                        color = Color.White,
                        fontWeight = FontWeight.Black,
                        fontSize = 20.sp,
                    )
                    pendingSeekTargetMs?.let { target ->
                        Text(
                            "\u2192 ${formatDurationMs(target)}",
                            color = GoldBright,
                            fontWeight = FontWeight.SemiBold,
                            fontSize = 12.sp,
                        )
                    }
                }
            }
        }

        AnimatedVisibility(
            visible = multiTapState.tapCount > 0 && multiTapState.side == MultiTapSeekCalculator.SIDE_RIGHT,
            enter = fadeIn(tween(130)),
            exit = fadeOut(tween(220)),
            modifier = Modifier
                .align(Alignment.CenterEnd)
                .fillMaxHeight()
                .fillMaxWidth(0.42f),
        ) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .clip(RoundedCornerShape(topStart = 220.dp, bottomStart = 220.dp))
                    .background(
                        Brush.horizontalGradient(
                            0.0f to Color.Transparent,
                            0.28f to GoldPrimary.copy(alpha = 0.12f),
                            1.0f to GoldPrimary.copy(alpha = 0.30f),
                        )
                    ),
                contentAlignment = Alignment.Center,
            ) {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Text("\u00BB\u00BB", color = GoldBright, fontWeight = FontWeight.Black, fontSize = 22.sp)
                    Spacer(Modifier.height(4.dp))
                    Text(
                        "+${(multiTapState.accumulatedMs / 1000L)}s",
                        color = Color.White,
                        fontWeight = FontWeight.Black,
                        fontSize = 20.sp,
                    )
                    pendingSeekTargetMs?.let { target ->
                        Text(
                            "\u2192 ${formatDurationMs(target)}",
                            color = GoldBright,
                            fontWeight = FontWeight.SemiBold,
                            fontSize = 12.sp,
                        )
                    }
                }
            }
        }

        // Top-center resize banner pill (never collides with center Play/Pause button)
        resizeBanner?.let { txt ->
            Box(
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .statusBarsPadding()
                    .padding(top = 68.dp)
                    .clip(RoundedCornerShape(24.dp))
                    .background(Color(0xDC0D0D12))
                    .border(1.dp, GoldBright, RoundedCornerShape(24.dp))
                    .padding(horizontal = 20.dp, vertical = 9.dp),
            ) {
                Text(txt, color = GoldBright, fontWeight = FontWeight.Black, fontSize = 15.sp)
            }
        }

        // Only show standalone dead-center spinner when HUD is hidden (otherwise integrated ring wraps Play/Pause button cleanly)
        if (buffering && errorMsg == null && (!showHud || isInPictureInPicture)) {
            CircularProgressIndicator(
                color = GoldBright,
                modifier = Modifier.align(Alignment.Center),
            )
        }

        // Error Card with Compatible Edition Switcher & External Player Escape Hatch
        errorMsg?.let { err ->
            val altEdition = pickCompatibleEdition(currentEpisodeEditions, currentMsgId, failedEditionIds)
            Column(
                modifier = Modifier
                    .align(Alignment.Center)
                    .padding(24.dp)
                    .clip(RoundedCornerShape(16.dp))
                    .background(ObsidianCard)
                    .border(1.dp, StatusDanger, RoundedCornerShape(16.dp))
                    .padding(20.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Text("Stream Playback Issue", color = StatusDanger, fontWeight = FontWeight.Bold, fontSize = 16.sp)
                Spacer(Modifier.height(6.dp))
                Text(err, color = TextSecondary, fontSize = 13.sp)
                Spacer(Modifier.height(14.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Button(
                        onClick = {
                            (dataSourceFactory as? ClusterRangeDataSource.Factory)?.clearCache()
                            errorMsg = null
                            buffering = true
                            exoPlayer.prepare()
                            exoPlayer.playWhenReady = true
                        },
                        colors = ButtonDefaults.buttonColors(containerColor = GoldPrimary, contentColor = GoldInk),
                    ) {
                        Text("Retry", fontWeight = FontWeight.Bold)
                    }
                    if (altEdition != null) {
                        Button(
                            onClick = {
                                errorMsg = null
                                buffering = true
                                val keepPos = exoPlayer.currentPosition.coerceAtLeast(0L)
                                switchToEpisode(altEdition, if (keepPos > 2000L) keepPos else 0L)
                            },
                            colors = ButtonDefaults.buttonColors(containerColor = ObsidianElevated, contentColor = GoldBright),
                            border = BorderStroke(1.dp, GoldBright),
                        ) {
                            Text(
                                "Try ${altEdition.resolution.ifBlank { "Alt" }}",
                                fontWeight = FontWeight.Bold,
                            )
                        }
                    }
                    activeFile?.let { file ->
                        if (file.streamUrl.isNotBlank()) {
                            OutlinedButton(
                                onClick = {
                                    val i = Intent(Intent.ACTION_VIEW).apply {
                                        setDataAndType(Uri.parse(file.streamUrl), "video/*")
                                    }
                                    runCatching { context.startActivity(Intent.createChooser(i, "Play with VLC / External")) }
                                },
                                border = BorderStroke(1.dp, GoldBorder),
                            ) {
                                Icon(Icons.AutoMirrored.Rounded.OpenInNew, null, tint = GoldBright, modifier = Modifier.size(16.dp))
                                Spacer(Modifier.width(4.dp))
                                Text("Open VLC", color = GoldBright)
                            }
                        }
                    }
                }
            }
        }

        // 8-Second Auto-Next Episode Countdown Card
        AnimatedVisibility(
            visible = nearEndForNext && !isInPictureInPicture && errorMsg == null,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier
                .align(Alignment.BottomEnd)
                .padding(end = 24.dp, bottom = if (showHud) 128.dp else 28.dp),
        ) {
            nextEpisodePair?.let { (nextEp, nextFile) ->
                Column(
                    modifier = Modifier
                        .width(290.dp)
                        .clip(RoundedCornerShape(14.dp))
                        .background(Color(0xEA121218))
                        .border(1.dp, GoldBright, RoundedCornerShape(14.dp))
                        .padding(14.dp),
                ) {
                    Text(
                        text = if (prefs.autoPlayNextEpisode) "Up Next in ${nextCountdownSec}s" else "Next Episode Ready",
                        color = GoldBright,
                        fontSize = 11.sp,
                        fontWeight = FontWeight.ExtraBold,
                    )
                    Spacer(Modifier.height(4.dp))
                    Text(
                        text = "S%02dE%02d • %s".format(nextEp.season, nextEp.episode, nextEp.name.ifBlank { nextFile.fileName }),
                        color = TextPrimary,
                        fontWeight = FontWeight.Bold,
                        fontSize = 13.sp,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Spacer(Modifier.height(10.dp))
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            onClick = { switchToEpisode(nextFile, 0L) },
                            colors = ButtonDefaults.buttonColors(containerColor = GoldPrimary, contentColor = GoldInk),
                            modifier = Modifier.weight(1f).height(36.dp),
                            contentPadding = PaddingValues(horizontal = 8.dp),
                        ) {
                            Icon(Icons.Rounded.SkipNext, null, modifier = Modifier.size(18.dp))
                            Spacer(Modifier.width(4.dp))
                            Text("Play Now", fontWeight = FontWeight.ExtraBold, fontSize = 12.sp)
                        }
                        OutlinedButton(
                            onClick = { nextPromptDismissedForMsg = currentMsgId },
                            border = BorderStroke(1.dp, GoldBorder),
                            modifier = Modifier.height(36.dp),
                            contentPadding = PaddingValues(horizontal = 10.dp),
                        ) {
                            Text("Cancel", color = TextSecondary, fontSize = 12.sp)
                        }
                    }
                }
            }
        }

        // Pro Cinema HUD Overlay
        AnimatedVisibility(
            visible = showHud && !isInPictureInPicture && activeSheet == PlayerSheetType.NONE,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier.fillMaxSize(),
        ) {
            if (locked) {
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .padding(24.dp),
                ) {
                    IconButton(
                        onClick = { locked = false; hudInteractionTick++ },
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .clip(CircleShape)
                            .background(Color(0xCC121218))
                            .border(1.dp, GoldBright, CircleShape),
                    ) {
                        Icon(Icons.Rounded.LockOpen, contentDescription = "Unlock Screen", tint = GoldBright)
                    }
                }
            } else {
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .background(
                            Brush.verticalGradient(
                                0.0f to Color(0xBB050507),
                                0.25f to Color.Transparent,
                                0.68f to Color.Transparent,
                                1.0f to Color(0xDC050507),
                            )
                        )
                        .statusBarsPadding()
                        .navigationBarsPadding()
                        .padding(horizontal = 18.dp, vertical = 12.dp),
                ) {
                    // Top Bar
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .align(Alignment.TopCenter),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.weight(1f)) {
                            IconButton(onClick = {
                                if (errorMsg != null) triggerAnimatedExit() else requestPlayerExit()
                            }) {
                                Icon(Icons.AutoMirrored.Rounded.ArrowBack, contentDescription = "Back", tint = Color.White)
                            }
                            Column {
                                Text(
                                    text = detail?.title?.title ?: offlineRecord?.title ?: "Playing",
                                    color = Color.White,
                                    fontWeight = FontWeight.Bold,
                                    fontSize = 15.sp,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                activeFile?.let { f ->
                                    val subLine = buildList {
                                        if (f.season > 0 && f.episode > 0) {
                                            val epTitle = currentEpisodeMeta?.name?.takeIf { it.isNotBlank() }
                                            add("S%02dE%02d".format(f.season, f.episode) + if (epTitle != null) " • $epTitle" else "")
                                        }
                                        if (f.qualityLabel.isNotBlank()) add(f.qualityLabel)
                                        if (offlineRecord != null) add("Offline File")
                                    }.joinToString("  •  ")
                                    if (subLine.isNotBlank()) {
                                        Text(subLine, color = GoldBright, fontSize = 11.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            }
                        }

                        Row(verticalAlignment = Alignment.CenterVertically) {
                            IconButton(onClick = {
                                val next = !inMyList
                                inMyList = next
                                hudInteractionTick++
                                scope.launch {
                                    apiClient.setWatchlist(titleId, next)
                                        .onSuccess { confirmed -> inMyList = confirmed }
                                        .onFailure { inMyList = !next }
                                }
                            }) {
                                Icon(
                                    imageVector = if (inMyList) Icons.Rounded.Bookmark else Icons.Rounded.BookmarkBorder,
                                    contentDescription = if (inMyList) "In My List" else "Add to My List",
                                    tint = if (inMyList) GoldBright else Color.White,
                                )
                            }
                            IconButton(onClick = { locked = true; hudInteractionTick++ }) {
                                Icon(Icons.Rounded.Lock, contentDescription = "Lock Screen", tint = Color.White)
                            }
                            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                                IconButton(onClick = {
                                    runCatching {
                                        val pipParams = PictureInPictureParams.Builder()
                                            .setAspectRatio(Rational(16, 9))
                                            .build()
                                        activity?.enterPictureInPictureMode(pipParams)
                                    }
                                }) {
                                    Icon(Icons.Rounded.PictureInPictureAlt, contentDescription = "Picture in Picture", tint = Color.White)
                                }
                            }
                        }
                    }

                    // Center Transport Controls
                    val showAsPause = (playWhenReadyState || isPlaying) && !playbackEnded
                    val playBtnScale by animateFloatAsState(
                        targetValue = if (playHaloVisible) 0.90f else 1f,
                        animationSpec = spring(
                            dampingRatio = Spring.DampingRatioMediumBouncy,
                            stiffness = Spring.StiffnessMedium,
                        ),
                        label = "playBtnScale",
                    )
                    val haloScale by animateFloatAsState(
                        targetValue = if (playHaloVisible) 1.42f else 1.0f,
                        animationSpec = tween(durationMillis = 320, easing = FastOutSlowInEasing),
                        label = "playHaloScale",
                    )

                    Row(
                        modifier = Modifier.align(Alignment.Center),
                        horizontalArrangement = Arrangement.spacedBy(32.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(horizontalAlignment = Alignment.CenterHorizontally) {
                            IconButton(
                                onClick = { triggerAccumulatedSkip(MultiTapSeekCalculator.SIDE_LEFT) },
                                modifier = Modifier.size(52.dp).clip(CircleShape).background(Color(0x77000000)),
                            ) {
                                Icon(Icons.Rounded.Replay10, contentDescription = "Rewind", tint = Color.White, modifier = Modifier.size(30.dp))
                            }
                            Text("-${prefs.skipSeconds}s", color = Color.White.copy(alpha = 0.78f), fontSize = 10.sp)
                        }
                        Box(contentAlignment = Alignment.Center) {
                            if (playHaloVisible) {
                                Box(
                                    modifier = Modifier
                                        .size(68.dp)
                                        .scale(haloScale)
                                        .clip(CircleShape)
                                        .border(2.dp, GoldBright.copy(alpha = 0.55f), CircleShape),
                                )
                            }
                            if (buffering && playWhenReadyState) {
                                CircularProgressIndicator(
                                    color = GoldBright,
                                    strokeWidth = 3.dp,
                                    modifier = Modifier.size(78.dp),
                                )
                            }
                            IconButton(
                                onClick = {
                                    if (exoPlayer.playWhenReady) {
                                        exoPlayer.pause()
                                    } else {
                                        if (exoPlayer.playbackState == Player.STATE_ENDED) {
                                            exoPlayer.seekTo(0L)
                                        }
                                        exoPlayer.play()
                                    }
                                    playPulseTick++
                                    hudInteractionTick++
                                },
                                modifier = Modifier
                                    .size(68.dp)
                                    .scale(playBtnScale)
                                    .clip(CircleShape)
                                    .background(GoldGlossBrush)
                                    .border(2.dp, GoldBright, CircleShape),
                            ) {
                                PlayPauseMorphIcon(
                                    isPause = showAsPause,
                                    tint = GoldInk,
                                    modifier = Modifier.size(34.dp),
                                )
                            }
                        }
                        Column(horizontalAlignment = Alignment.CenterHorizontally) {
                            IconButton(
                                onClick = { triggerAccumulatedSkip(MultiTapSeekCalculator.SIDE_RIGHT) },
                                modifier = Modifier.size(52.dp).clip(CircleShape).background(Color(0x77000000)),
                            ) {
                                Icon(Icons.Rounded.Forward10, contentDescription = "Forward", tint = Color.White, modifier = Modifier.size(30.dp))
                            }
                            Text("+${prefs.skipSeconds}s", color = Color.White.copy(alpha = 0.78f), fontSize = 10.sp)
                        }
                    }

                    // Bottom Scrubber + Seek Tooltip + Action Dock
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .align(Alignment.BottomCenter),
                    ) {
                        val effectiveDuration = durationMs.coerceAtLeast(1L)
                        val sliderFraction = seekDragPos ?: (positionMs.toFloat() / effectiveDuration.toFloat()).coerceIn(0f, 1f)
                        val displayPos = if (seekDragPos != null) (seekDragPos!! * effectiveDuration).toLong() else positionMs

                        if (seekDragPos != null) {
                            val deltaMs = displayPos - positionMs
                            val sign = if (deltaMs >= 0) "+" else "-"
                            Box(
                                modifier = Modifier
                                    .align(Alignment.CenterHorizontally)
                                    .padding(bottom = 4.dp)
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(Color(0xDD121218))
                                    .border(1.dp, GoldBright, RoundedCornerShape(10.dp))
                                    .padding(horizontal = 10.dp, vertical = 4.dp),
                            ) {
                                Text(
                                    text = "${formatDurationMs(displayPos)} ($sign${formatDurationMs(kotlin.math.abs(deltaMs))})",
                                    color = GoldBright,
                                    fontSize = 12.sp,
                                    fontWeight = FontWeight.Bold,
                                )
                            }
                        }

                        val sliderColors = SliderDefaults.colors(
                            thumbColor = GoldBright,
                            activeTrackColor = GoldPrimary,
                            inactiveTrackColor = Color(0x55FFFFFF),
                        )
                        val sliderInteraction = remember { MutableInteractionSource() }
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(
                                text = formatDurationMs(displayPos),
                                color = Color.White,
                                fontSize = 12.sp,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Slider(
                                value = sliderFraction,
                                onValueChange = {
                                    seekDragPos = it
                                    hudInteractionTick++
                                },
                                onValueChangeFinished = {
                                    val target = ((seekDragPos ?: 0f) * effectiveDuration).toLong()
                                    exoPlayer.seekTo(target)
                                    positionMs = target
                                    seekDragPos = null
                                },
                                interactionSource = sliderInteraction,
                                colors = sliderColors,
                                thumb = {
                                    Box(
                                        modifier = Modifier
                                            .size(14.dp)
                                            .clip(CircleShape)
                                            .background(GoldBright)
                                            .border(2.dp, GoldPrimary, CircleShape),
                                    )
                                },
                                track = { sliderState ->
                                    SliderDefaults.Track(
                                        sliderState = sliderState,
                                        colors = sliderColors,
                                        drawStopIndicator = {},
                                        thumbTrackGapSize = 0.dp,
                                        modifier = Modifier.height(4.dp),
                                    )
                                },
                                modifier = Modifier
                                    .weight(1f)
                                    .padding(horizontal = 10.dp),
                            )
                            Text(
                                text = formatDurationMs(durationMs),
                                color = Color.White.copy(alpha = 0.8f),
                                fontSize = 12.sp,
                            )
                        }

                        // Netflix Bottom Action Dock
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceEvenly,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            if (detail?.seasons.orEmpty().isNotEmpty()) {
                                DockButton(
                                    icon = Icons.AutoMirrored.Rounded.PlaylistPlay,
                                    label = "Episodes",
                                    onClick = { activeSheet = PlayerSheetType.EPISODES; hudInteractionTick++ },
                                )
                            }
                            DockButton(
                                icon = Icons.Rounded.HighQuality,
                                label = activeFile?.resolution?.ifBlank { "Quality" } ?: "Quality",
                                onClick = { activeSheet = PlayerSheetType.QUALITY; hudInteractionTick++ },
                            )
                            DockButton(
                                icon = Icons.Rounded.Subtitles,
                                label = "Audio & Subs",
                                onClick = { activeSheet = PlayerSheetType.TRACKS; hudInteractionTick++ },
                            )
                            DockButton(
                                icon = Icons.Rounded.Speed,
                                label = if (playbackSpeed == 1.0f) "1.0x" else "${playbackSpeed}x",
                                onClick = { activeSheet = PlayerSheetType.SPEED; hudInteractionTick++ },
                            )
                            DockButton(
                                icon = Icons.Rounded.AspectRatio,
                                label = when (resizeMode) {
                                    AspectRatioFrameLayout.RESIZE_MODE_FILL -> "Stretch"
                                    AspectRatioFrameLayout.RESIZE_MODE_ZOOM -> "Zoom"
                                    else -> "Fit"
                                },
                                onClick = {
                                    resizeMode = when (resizeMode) {
                                        AspectRatioFrameLayout.RESIZE_MODE_FIT -> AspectRatioFrameLayout.RESIZE_MODE_ZOOM
                                        AspectRatioFrameLayout.RESIZE_MODE_ZOOM -> AspectRatioFrameLayout.RESIZE_MODE_FILL
                                        else -> AspectRatioFrameLayout.RESIZE_MODE_FIT
                                    }
                                    resizeBanner = when (resizeMode) {
                                        AspectRatioFrameLayout.RESIZE_MODE_ZOOM -> "Aspect: Zoomed"
                                        AspectRatioFrameLayout.RESIZE_MODE_FILL -> "Aspect: Stretched"
                                        else -> "Aspect: Fit"
                                    }
                                    hudInteractionTick++
                                },
                            )
                        }
                    }
                }
            }
        }

        // Right-Docked Landscape Side Panel (keeps video visible on the left)
        AnimatedVisibility(
            visible = activeSheet != PlayerSheetType.NONE,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier.fillMaxSize(),
        ) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(Color(0x77000000))
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                    ) { activeSheet = PlayerSheetType.NONE },
            )
        }
        AnimatedVisibility(
            visible = activeSheet != PlayerSheetType.NONE,
            enter = fadeIn() + slideInHorizontally(initialOffsetX = { it }),
            exit = fadeOut() + slideOutHorizontally(targetOffsetX = { it }),
            modifier = Modifier.align(Alignment.CenterEnd),
        ) {
            Column(
                modifier = Modifier
                    .width(370.dp)
                    .fillMaxHeight()
                    .background(Color(0xF00B0B10))
                    .border(1.dp, GoldBorder)
                    .statusBarsPadding()
                    .navigationBarsPadding()
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                    ) { /* absorb panel clicks */ }
                    .padding(vertical = 8.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
                    horizontalArrangement = Arrangement.End,
                ) {
                    IconButton(onClick = { activeSheet = PlayerSheetType.NONE }) {
                        Icon(Icons.Rounded.Close, contentDescription = "Close panel", tint = TextPrimary)
                    }
                }
                Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
                    when (activeSheet) {
                        PlayerSheetType.TRACKS -> {
                            TrackPickerSheetContent(
                                tracks = currentTracks,
                                exoPlayer = exoPlayer,
                                onClose = { activeSheet = PlayerSheetType.NONE },
                            )
                        }
                        PlayerSheetType.EPISODES -> {
                            EpisodesDrawerSheet(
                                detail = detail,
                                currentMsgId = currentMsgId,
                                onPickEpisode = { file -> switchToEpisode(file, 0L) },
                            )
                        }
                        PlayerSheetType.QUALITY -> {
                            Column(modifier = Modifier.verticalScroll(rememberScrollState())) {
                                QualityPickerSheet(
                                    editions = currentEpisodeEditions,
                                    currentMsgId = currentMsgId,
                                    onPickQuality = { targetFile ->
                                        val keepPos = exoPlayer.currentPosition
                                        switchToEpisode(targetFile, keepPos)
                                    },
                                )
                            }
                        }
                        PlayerSheetType.SPEED -> {
                            Column(modifier = Modifier.verticalScroll(rememberScrollState())) {
                                SpeedPickerSheet(
                                    currentSpeed = playbackSpeed,
                                    onPickSpeed = { spd ->
                                        playbackSpeed = spd
                                        exoPlayer.playbackParameters = PlaybackParameters(spd)
                                        activeSheet = PlayerSheetType.NONE
                                    },
                                )
                            }
                        }
                        PlayerSheetType.NONE -> Unit
                    }
                }
            }
        }
        if (exitVeilAlpha > 0.01f) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(ObsidianBg.copy(alpha = exitVeilAlpha)),
            )
        }
    }
    AuroraExitConfirmDialog(
        visible = showExitConfirm && !isExitingPlayer && !isInPictureInPicture,
        eyebrow = "Leave Playback?",
        title = "Exit ${detail?.title?.title ?: offlineRecord?.title ?: "Video Player"}",
        subtitle = if (positionMs > 5000L) {
            "Your resume position (${formatDurationMs(positionMs)}) will sync automatically."
        } else {
            "Return to title details?"
        },
        badgeText = "Paused",
        stayText = "Keep Watching",
        confirmText = "Save & Exit",
        onDismiss = { dismissExitConfirm() },
        onConfirm = { triggerAnimatedExit() },
    )
    }
}

private fun subtitleMimeType(fileName: String): String = when {
    fileName.endsWith(".vtt", ignoreCase = true) -> MimeTypes.TEXT_VTT
    fileName.endsWith(".ass", ignoreCase = true) || fileName.endsWith(".ssa", ignoreCase = true) -> MimeTypes.TEXT_SSA
    else -> MimeTypes.APPLICATION_SUBRIP
}

@Composable
private fun DockButton(
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    label: String,
    onClick: () -> Unit,
) {
    Row(
        modifier = Modifier
            .clip(RoundedCornerShape(10.dp))
            .clickable(onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        Icon(icon, contentDescription = label, tint = GoldBright, modifier = Modifier.size(18.dp))
        Text(label, color = Color.White, fontSize = 12.sp, fontWeight = FontWeight.SemiBold, maxLines = 1)
    }
}

@Composable
private fun VerticalEdgeMeter(
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    percent: Int,
    label: String,
) {
    Column(
        modifier = Modifier
            .clip(RoundedCornerShape(16.dp))
            .background(Color(0xCC0B0B10))
            .border(1.dp, GoldBorder, RoundedCornerShape(16.dp))
            .padding(horizontal = 10.dp, vertical = 12.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(icon, contentDescription = label, tint = GoldBright, modifier = Modifier.size(18.dp))
        Box(
            modifier = Modifier
                .width(6.dp)
                .height(92.dp)
                .clip(RoundedCornerShape(4.dp))
                .background(Color(0x44FFFFFF)),
        ) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .fillMaxHeight(percent.coerceIn(0, 100) / 100f)
                    .align(Alignment.BottomCenter)
                    .clip(RoundedCornerShape(4.dp))
                    .background(GoldPrimary),
            )
        }
        Text("$percent%", color = TextPrimary, fontSize = 11.sp, fontWeight = FontWeight.Bold)
    }
}

@Composable
private fun EpisodesDrawerSheet(
    detail: CatalogTitleDetailDto?,
    currentMsgId: Int,
    onPickEpisode: (CatalogFileDto) -> Unit,
) {
    val seasons = detail?.seasons.orEmpty()
    var pickedSeason by remember(seasons) { mutableIntStateOf(seasons.firstOrNull()?.season ?: 1) }

    Column(modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp)) {
        Text("Episodes", color = GoldBright, fontWeight = FontWeight.Bold, fontSize = 17.sp)
        Spacer(Modifier.height(10.dp))
        LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            items(seasons, key = { it.season }) { s ->
                val sel = pickedSeason == s.season
                Box(
                    modifier = Modifier
                        .clip(RoundedCornerShape(10.dp))
                        .background(if (sel) GoldPrimary else ObsidianElevated)
                        .border(1.dp, if (sel) GoldBright else GoldBorder, RoundedCornerShape(10.dp))
                        .clickable { pickedSeason = s.season }
                        .padding(horizontal = 14.dp, vertical = 7.dp),
                ) {
                    Text("Season ${s.season}", color = if (sel) GoldInk else TextPrimary, fontWeight = FontWeight.Bold, fontSize = 12.sp)
                }
            }
        }
        Spacer(Modifier.height(12.dp))
        val eps = seasons.firstOrNull { it.season == pickedSeason }?.episodes.orEmpty()
        LazyColumn(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            items(eps, key = { "inplayer_s${it.season}e${it.episode}" }) { ep ->
                val file = ep.bestFile ?: return@items
                val isCurrent = ep.editions.any { it.msgId == currentMsgId }
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(if (isCurrent) GoldPrimary.copy(alpha = 0.20f) else ObsidianElevated)
                        .border(1.dp, if (isCurrent) GoldBright else GoldBorder, RoundedCornerShape(12.dp))
                        .clickable { onPickEpisode(file) }
                        .padding(10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Box(
                        modifier = Modifier.width(88.dp).aspectRatio(16f / 9f).clip(RoundedCornerShape(8.dp)),
                    ) {
                        AuroraPosterImage(ep.stillUrl, file.thumbUrl, ep.name, Modifier.fillMaxSize())
                    }
                    Spacer(Modifier.width(10.dp))
                    Column(modifier = Modifier.weight(1f)) {
                        Text(
                            text = "E%02d • %s".format(ep.episode, ep.name),
                            color = if (isCurrent) GoldBright else TextPrimary,
                            fontWeight = FontWeight.Bold,
                            fontSize = 13.sp,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (ep.overview.isNotBlank()) {
                            Text(ep.overview, color = TextSecondary, fontSize = 11.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        }
                    }
                    if (isCurrent) {
                        Text("PLAYING", color = StatusEmerald, fontSize = 10.sp, fontWeight = FontWeight.ExtraBold)
                    }
                }
            }
        }
        Spacer(Modifier.height(14.dp))
    }
}

@Composable
private fun QualityPickerSheet(
    editions: List<CatalogFileDto>,
    currentMsgId: Int,
    onPickQuality: (CatalogFileDto) -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text("Video Quality / Edition", color = GoldBright, fontWeight = FontWeight.Bold, fontSize = 16.sp)
        if (editions.isEmpty()) {
            Text("Default stream quality active", color = TextSecondary, fontSize = 13.sp)
        } else {
            editions.forEach { file ->
                val selected = file.msgId == currentMsgId
                TrackRow(
                    label = "${file.qualityLabel.ifBlank { file.resolution }} • ${formatFileSize(file.size)}",
                    selected = selected,
                ) {
                    if (!selected) onPickQuality(file)
                }
            }
        }
        Spacer(Modifier.height(16.dp))
    }
}

@Composable
private fun SpeedPickerSheet(
    currentSpeed: Float,
    onPickSpeed: (Float) -> Unit,
) {
    val speeds = listOf(0.75f, 1.0f, 1.25f, 1.5f, 2.0f)
    Column(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text("Playback Speed", color = GoldBright, fontWeight = FontWeight.Bold, fontSize = 16.sp)
        speeds.forEach { spd ->
            TrackRow(label = "${spd}x" + if (spd == 1.0f) " (Normal)" else "", selected = currentSpeed == spd) {
                onPickSpeed(spd)
            }
        }
        Spacer(Modifier.height(16.dp))
    }
}

@OptIn(UnstableApi::class)
@Composable
private fun TrackPickerSheetContent(
    tracks: Tracks,
    exoPlayer: ExoPlayer,
    onClose: () -> Unit,
) {
    val audioGroups = tracks.groups.filter { it.type == C.TRACK_TYPE_AUDIO }
    val textGroups = tracks.groups.filter { it.type == C.TRACK_TYPE_TEXT }

    LazyColumn(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 20.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        item {
            Text("Audio Tracks (FFmpeg Multi-Codec)", color = GoldBright, fontWeight = FontWeight.Bold, fontSize = 16.sp)
        }
        if (audioGroups.isEmpty()) {
            item { Text("Default audio only", color = TextSecondary, fontSize = 13.sp) }
        } else {
            items(audioGroups) { grp ->
                for (i in 0 until grp.length) {
                    val fmt = grp.getTrackFormat(i)
                    val selected = grp.isTrackSelected(i)
                    val label = buildAudioTrackDisplayLabel(
                        trackIndex = i,
                        label = fmt.label,
                        language = fmt.language,
                        channelCount = fmt.channelCount,
                        sampleMimeType = fmt.sampleMimeType,
                    )
                    TrackRow(label = label, selected = selected) {
                        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                            .buildUpon()
                            .setOverrideForType(TrackSelectionOverride(grp.mediaTrackGroup, i))
                            .build()
                        onClose()
                    }
                }
            }
        }

        item {
            Spacer(Modifier.height(10.dp))
            Text("Subtitles", color = GoldBright, fontWeight = FontWeight.Bold, fontSize = 16.sp)
        }
        item {
            val subDisabled = exoPlayer.trackSelectionParameters.disabledTrackTypes.contains(C.TRACK_TYPE_TEXT)
            TrackRow(label = "Off", selected = subDisabled) {
                exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                    .buildUpon()
                    .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
                    .build()
                onClose()
            }
        }
        if (textGroups.isNotEmpty()) {
            items(textGroups) { grp ->
                for (i in 0 until grp.length) {
                    val fmt = grp.getTrackFormat(i)
                    val selected = grp.isTrackSelected(i)
                    val label = listOfNotNull(fmt.label, fmt.language?.uppercase()).joinToString(" • ").ifBlank { "Subtitle #${i + 1}" }
                    TrackRow(label = label, selected = selected) {
                        exoPlayer.trackSelectionParameters = exoPlayer.trackSelectionParameters
                            .buildUpon()
                            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
                            .setOverrideForType(TrackSelectionOverride(grp.mediaTrackGroup, i))
                            .build()
                        onClose()
                    }
                }
            }
        }
        item { Spacer(Modifier.height(20.dp)) }
    }
}

@Composable
private fun TrackRow(label: String, selected: Boolean, onClick: () -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(if (selected) GoldPrimary.copy(alpha = 0.22f) else Color.Transparent)
            .border(1.dp, if (selected) GoldBright else GoldBorder, RoundedCornerShape(10.dp))
            .clickable(onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, color = if (selected) GoldBright else TextPrimary, fontSize = 14.sp, fontWeight = if (selected) FontWeight.Bold else FontWeight.Normal)
        if (selected) {
            Text("ACTIVE", color = GoldBright, fontSize = 11.sp, fontWeight = FontWeight.Bold)
        }
    }
}

private val DV_TOKEN_RE = Regex("""\bdv\b""")

private fun pickCompatibleEdition(
    editions: List<CatalogFileDto>,
    failedId: Int,
    failedIds: List<Int>,
): CatalogFileDto? {
    return editions
        .asSequence()
        .filter { it.msgId != failedId && it.msgId !in failedIds && it.size >= 2_097_152L }
        .sortedBy { ed ->
            val tag = "${ed.fileName} ${ed.qualityLabel}".lowercase()
            val risky = tag.contains("dolby") ||
                tag.contains("dovi") ||
                DV_TOKEN_RE.containsMatchIn(tag) ||
                tag.contains("av1") ||
                tag.contains("hi10")
            if (risky) 1 else 0
        }
        .firstOrNull()
}
