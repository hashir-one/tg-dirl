package `in`.hxdev.auroraflix.ui.screens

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
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Delete
import androidx.compose.material.icons.rounded.Download
import androidx.compose.material.icons.rounded.Pause
import androidx.compose.material.icons.rounded.PlayArrow
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.data.download.OfflineDownloadItem
import `in`.hxdev.auroraflix.data.download.OfflineDownloadManager
import `in`.hxdev.auroraflix.data.download.OfflineStatus
import `in`.hxdev.auroraflix.data.local.UserPreferences
import `in`.hxdev.auroraflix.ui.components.AuroraPosterImage
import `in`.hxdev.auroraflix.ui.components.AuroraVaultMiniCrest
import `in`.hxdev.auroraflix.ui.components.GoldQualityBadge
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.StatusDanger
import `in`.hxdev.auroraflix.ui.theme.StatusEmerald
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import `in`.hxdev.auroraflix.util.formatFileSize

@Composable
fun DownloadsScreen(
    downloadManager: OfflineDownloadManager,
    userPreferences: UserPreferences,
    onPlayOffline: (titleId: Long, msgId: Int) -> Unit,
    onOpenDetail: (Long) -> Unit,
) {
    val items by downloadManager.downloads.collectAsState()
    val prefs by userPreferences.state.collectAsState()

    Scaffold(containerColor = ObsidianBg) { inner ->
        Column(
            modifier = Modifier
                .fillMaxSize()
                .statusBarsPadding()
                .padding(bottom = inner.calculateBottomPadding()),
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(
                        Brush.verticalGradient(
                            0.0f to ObsidianBg,
                            1.0f to ObsidianCard.copy(alpha = 0.7f),
                        ),
                    )
                    .padding(horizontal = 16.dp, vertical = 14.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        AuroraVaultMiniCrest(size = 20.dp)
                        Spacer(Modifier.width(8.dp))
                        Text("Offline Downloads", style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold)
                    }
                    Box(
                        modifier = Modifier
                            .clip(RoundedCornerShape(50))
                            .background(ObsidianCard)
                            .border(1.dp, GoldBorder, RoundedCornerShape(50))
                            .padding(horizontal = 10.dp, vertical = 4.dp),
                    ) {
                        Text(
                            text = "${prefs.downloadThreads}x • ${items.size} files",
                            color = GoldBright,
                            fontSize = 11.sp,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
                Spacer(Modifier.height(10.dp))
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(1.dp)
                        .background(Brush.horizontalGradient(listOf(Color.Transparent, GoldBorder, Color.Transparent))),
                )
            }

            if (items.isEmpty()) {
                Box(modifier = Modifier.fillMaxSize().padding(32.dp), contentAlignment = Alignment.Center) {
                    Column(horizontalAlignment = Alignment.CenterHorizontally) {
                        Icon(Icons.Rounded.Download, null, tint = GoldPrimary.copy(alpha = 0.6f), modifier = Modifier.size(56.dp))
                        Spacer(Modifier.height(12.dp))
                        Text("No offline downloads yet", style = MaterialTheme.typography.titleMedium, color = TextPrimary)
                        Spacer(Modifier.height(6.dp))
                        Text(
                            text = "Open any movie or episode and tap Save Offline for zero-buffering flight & travel playback.",
                            color = TextSecondary,
                            fontSize = 13.sp,
                        )
                    }
                }
            } else {
                val navBottomClearance = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
                LazyColumn(
                    contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 10.dp, bottom = 104.dp + navBottomClearance),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    items(items, key = { it.msgId }) { item ->
                        DownloadCard(
                            item = item,
                            onPlay = { onPlayOffline(item.titleId, item.msgId) },
                            onPause = { downloadManager.pauseDownload(item.msgId) },
                            onResume = { downloadManager.resumeDownload(item.msgId) },
                            onDelete = { downloadManager.deleteDownload(item.msgId) },
                            onOpenDetail = { onOpenDetail(item.titleId) },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun DownloadCard(
    item: OfflineDownloadItem,
    onPlay: () -> Unit,
    onPause: () -> Unit,
    onResume: () -> Unit,
    onDelete: () -> Unit,
    onOpenDetail: () -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(14.dp))
            .background(ObsidianCard)
            .border(1.dp, GoldBorder, RoundedCornerShape(14.dp))
            .clickable {
                if (item.status == OfflineStatus.COMPLETED) onPlay() else onOpenDetail()
            }
            .padding(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            modifier = Modifier
                .width(72.dp)
                .aspectRatio(2f / 3f)
                .clip(RoundedCornerShape(8.dp)),
        ) {
            AuroraPosterImage(
                primaryUrl = item.posterUrl,
                fallbackUrl = item.posterUrl,
                title = item.title,
                modifier = Modifier.fillMaxSize(),
            )
        }
        Spacer(Modifier.width(12.dp))
        Column(modifier = Modifier.weight(1f)) {
            Text(item.title, color = TextPrimary, fontWeight = FontWeight.Bold, fontSize = 15.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (item.episodeLabel.isNotBlank()) {
                Text(item.episodeLabel, color = GoldBright, fontSize = 12.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            Spacer(Modifier.height(4.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                if (item.qualityLabel.isNotBlank()) {
                    GoldQualityBadge(text = item.qualityLabel.substringBefore(" • "))
                }
                val sizeLabel = when {
                    item.status == OfflineStatus.COMPLETED -> "Offline Ready • ${formatFileSize(item.totalBytes)}"
                    item.totalBytes > 0 -> "${formatFileSize(item.downloadedBytes)} / ${formatFileSize(item.totalBytes)}"
                    else -> "Preparing..."
                }
                Text(
                    text = sizeLabel,
                    color = if (item.status == OfflineStatus.COMPLETED) StatusEmerald else TextSecondary,
                    fontSize = 11.sp,
                )
            }
            if (item.status == OfflineStatus.DOWNLOADING || item.status == OfflineStatus.PAUSED || item.status == OfflineStatus.QUEUED) {
                Spacer(Modifier.height(6.dp))
                LinearProgressIndicator(
                    progress = { item.progressFraction() },
                    color = GoldPrimary,
                    trackColor = Color(0x44FFFFFF),
                    gapSize = 0.dp,
                    drawStopIndicator = {},
                    modifier = Modifier.fillMaxWidth().height(4.dp).clip(RoundedCornerShape(2.dp)),
                )
                Spacer(Modifier.height(4.dp))
                val speedText = if (item.status == OfflineStatus.DOWNLOADING && item.speedBytesPerSec > 0L) {
                    "${formatFileSize(item.speedBytesPerSec)}/s • ${(item.progressFraction() * 100).toInt()}%"
                } else if (item.status == OfflineStatus.PAUSED) {
                    "Paused • ${(item.progressFraction() * 100).toInt()}%"
                } else {
                    "Queued..."
                }
                Text(speedText, color = GoldBright, fontSize = 11.sp, fontWeight = FontWeight.Medium)
            } else if (item.status == OfflineStatus.FAILED) {
                Spacer(Modifier.height(4.dp))
                Text(item.errorMessage.ifBlank { "Download error" }, color = StatusDanger, fontSize = 11.sp, maxLines = 2)
            }
        }
        Spacer(Modifier.width(6.dp))
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            when (item.status) {
                OfflineStatus.COMPLETED -> {
                    IconButton(
                        onClick = onPlay,
                        modifier = Modifier.size(38.dp).clip(CircleShape).background(GoldPrimary),
                    ) {
                        Icon(Icons.Rounded.PlayArrow, contentDescription = "Play Offline", tint = GoldInk)
                    }
                }
                OfflineStatus.DOWNLOADING, OfflineStatus.QUEUED -> {
                    IconButton(onClick = onPause) {
                        Icon(Icons.Rounded.Pause, contentDescription = "Pause", tint = GoldBright)
                    }
                }
                OfflineStatus.PAUSED, OfflineStatus.FAILED -> {
                    IconButton(onClick = onResume) {
                        Icon(Icons.Rounded.Download, contentDescription = "Resume", tint = GoldBright)
                    }
                }
            }
            IconButton(onClick = onDelete) {
                Icon(Icons.Rounded.Delete, contentDescription = "Delete", tint = TextSecondary, modifier = Modifier.size(19.dp))
            }
        }
    }
}
