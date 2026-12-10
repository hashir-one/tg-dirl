package `in`.hxdev.auroraflix.ui.screens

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
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.Logout
import androidx.compose.material.icons.rounded.Bolt
import androidx.compose.material.icons.rounded.Bookmark
import androidx.compose.material.icons.rounded.Download
import androidx.compose.material.icons.rounded.FastForward
import androidx.compose.material.icons.rounded.Key
import androidx.compose.material.icons.rounded.Language
import androidx.compose.material.icons.rounded.Palette
import androidx.compose.material.icons.rounded.PlayArrow
import androidx.compose.material.icons.rounded.SkipNext
import androidx.compose.material.icons.rounded.SwapHoriz
import androidx.compose.material.icons.rounded.Sync
import androidx.compose.material.icons.rounded.SystemUpdate
import androidx.compose.material.icons.rounded.Tune
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.BuildConfig
import `in`.hxdev.auroraflix.data.download.OfflineDownloadManager
import `in`.hxdev.auroraflix.data.download.OfflineStatus
import `in`.hxdev.auroraflix.data.local.AuthStorage
import `in`.hxdev.auroraflix.data.local.THEME_CRIMSON
import `in`.hxdev.auroraflix.data.local.THEME_CYAN
import `in`.hxdev.auroraflix.data.local.THEME_GOLD
import `in`.hxdev.auroraflix.data.local.UserPreferences
import `in`.hxdev.auroraflix.data.model.CatalogHomeDto
import `in`.hxdev.auroraflix.data.model.CatalogTitleDto
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import `in`.hxdev.auroraflix.data.update.AppUpdateManager
import `in`.hxdev.auroraflix.data.update.AppUpdateMath
import `in`.hxdev.auroraflix.data.update.AppUpdateState
import `in`.hxdev.auroraflix.ui.components.AuroraGlossyButton
import `in`.hxdev.auroraflix.ui.components.AuroraVaultMiniCrest
import `in`.hxdev.auroraflix.ui.components.ContinueWatchingCard
import `in`.hxdev.auroraflix.ui.components.PosterCard
import `in`.hxdev.auroraflix.ui.components.ProfileAvatarBadge
import `in`.hxdev.auroraflix.ui.theme.GlassBorderSoft
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldDeep
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.ObsidianElevated
import `in`.hxdev.auroraflix.ui.theme.StatusDanger
import `in`.hxdev.auroraflix.ui.theme.StatusEmerald
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import `in`.hxdev.auroraflix.util.formatFileSize
import java.net.URI
import kotlinx.coroutines.launch

@Composable
fun MyProfileScreen(
    apiClient: AuroraApiClient,
    authStorage: AuthStorage,
    userPreferences: UserPreferences,
    downloadManager: OfflineDownloadManager,
    appUpdateManager: AppUpdateManager,
    onSwitchProfile: () -> Unit,
    onOpenDownloads: () -> Unit,
    onOpenDetail: (Long) -> Unit,
    onPlayTitle: (CatalogTitleDto) -> Unit,
    onLogout: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val snackbar = remember { SnackbarHostState() }
    val prefs by userPreferences.state.collectAsState()
    val downloads by downloadManager.downloads.collectAsState()
    val updateUi by appUpdateManager.uiState.collectAsState()
    val session = remember { authStorage.load() }
    val serverHost = remember(session?.serverUrl) {
        runCatching { URI(session?.serverUrl.orEmpty()).host.orEmpty() }
            .getOrDefault("")
            .ifBlank { session?.serverUrl?.removePrefix("https://")?.removePrefix("http://").orEmpty() }
            .ifBlank { "Cluster Connected" }
    }

    var home by remember { mutableStateOf<CatalogHomeDto?>(null) }
    var canChangePassword by remember { mutableStateOf(false) }
    var showPasswordDialog by remember { mutableStateOf(false) }
    var syncing by remember { mutableStateOf(false) }
    var checkingUpdate by remember { mutableStateOf(false) }

    fun refresh() {
        scope.launch {
            apiClient.getHome().onSuccess { home = it }
            apiClient.getProfiles().onSuccess { resp ->
                canChangePassword = resp.canChangePassword
                if (prefs.activeProfileId <= 0L && resp.profiles.isNotEmpty()) {
                    val def = resp.profiles.first()
                    userPreferences.setActiveProfile(def.id, def.name, def.avatarId, def.isKids)
                }
            }
        }
    }

    LaunchedEffect(prefs.activeProfileId) { refresh() }

    val completedCount = downloads.count { it.status == OfflineStatus.COMPLETED }
    val activeCount = downloads.count { it.status == OfflineStatus.DOWNLOADING || it.status == OfflineStatus.QUEUED }
    val offlineTotalBytes = downloads.filter { it.status == OfflineStatus.COMPLETED }.sumOf { it.totalBytes }
    val myList = home?.myList.orEmpty()
    val cw = home?.continueWatching.orEmpty()
    val navBottomClearance = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()

    Box(modifier = Modifier.fillMaxSize()) {
        Scaffold(
            containerColor = ObsidianBg,
            snackbarHost = {
                SnackbarHost(
                    hostState = snackbar,
                    modifier = Modifier.navigationBarsPadding().padding(bottom = 84.dp),
                )
            },
        ) { _ ->
            LazyColumn(
                modifier = Modifier
                    .fillMaxSize()
                    .statusBarsPadding(),
                contentPadding = PaddingValues(
                    start = 16.dp,
                    end = 16.dp,
                    top = 12.dp,
                    bottom = 108.dp + navBottomClearance,
                ),
                verticalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                // Cinema Passport Header Strip
                item {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = "CINEMA PASSPORT",
                                color = GoldBright,
                                fontSize = 11.sp,
                                fontWeight = FontWeight.ExtraBold,
                                letterSpacing = 1.4.sp,
                            )
                            Spacer(Modifier.height(2.dp))
                            Text(
                                text = "My AuroraPlay",
                                style = MaterialTheme.typography.headlineMedium,
                                fontWeight = FontWeight.Bold,
                            )
                        }
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            modifier = Modifier
                                .clip(RoundedCornerShape(50))
                                .background(ObsidianCard)
                                .border(1.dp, GoldBorder, RoundedCornerShape(50))
                                .padding(horizontal = 10.dp, vertical = 5.dp),
                        ) {
                            AuroraVaultMiniCrest(size = 15.dp)
                            Text(
                                text = serverHost,
                                color = TextSecondary,
                                fontSize = 11.sp,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }

                // Cinema Passport Identity Hero Card
                item {
                    val passportShape = RoundedCornerShape(22.dp)
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(passportShape)
                            .background(
                                Brush.verticalGradient(
                                    0.0f to ObsidianElevated,
                                    1.0f to ObsidianCard,
                                ),
                            )
                            .background(
                                Brush.horizontalGradient(
                                    0.0f to Color.Transparent,
                                    0.65f to GoldPrimary.copy(alpha = 0.08f),
                                    1.0f to GoldBright.copy(alpha = 0.14f),
                                ),
                            )
                            .border(
                                width = 1.dp,
                                brush = Brush.verticalGradient(
                                    0.0f to GoldBright.copy(alpha = 0.62f),
                                    0.5f to GoldBorder,
                                    1.0f to GoldDeep.copy(alpha = 0.28f),
                                ),
                                shape = passportShape,
                            )
                            .padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(14.dp),
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Box(
                                modifier = Modifier
                                    .clip(CircleShape)
                                    .border(1.5.dp, GoldBright.copy(alpha = 0.72f), CircleShape)
                                    .clickable(onClick = onSwitchProfile)
                                    .padding(3.dp),
                            ) {
                                ProfileAvatarBadge(
                                    avatarId = prefs.activeProfileAvatar,
                                    isKids = prefs.activeProfileKids,
                                    size = 64.dp,
                                    highlighted = true,
                                )
                            }
                            Spacer(Modifier.width(14.dp))
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Text(
                                    text = prefs.activeProfileName.ifBlank { session?.userKey?.removePrefix("user:") ?: "Viewer" },
                                    style = MaterialTheme.typography.titleLarge,
                                    fontWeight = FontWeight.ExtraBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Text(
                                    text = "Account: ${session?.userKey?.removePrefix("user:") ?: "Authenticated"}",
                                    color = TextSecondary,
                                    fontSize = 12.sp,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Row(
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(50))
                                            .background(
                                                if (prefs.activeProfileKids) StatusEmerald.copy(alpha = 0.16f)
                                                else GoldPrimary.copy(alpha = 0.16f),
                                            )
                                            .padding(horizontal = 8.dp, vertical = 2.dp),
                                    ) {
                                        Text(
                                            text = if (prefs.activeProfileKids) "Kids Safe • Filtered" else "Standard Profile",
                                            color = if (prefs.activeProfileKids) StatusEmerald else GoldBright,
                                            fontSize = 11.sp,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(50))
                                            .background(StatusEmerald.copy(alpha = 0.14f))
                                            .padding(horizontal = 7.dp, vertical = 2.dp),
                                    ) {
                                        Box(modifier = Modifier.size(6.dp).clip(CircleShape).background(StatusEmerald))
                                        Spacer(Modifier.width(4.dp))
                                        Text(
                                            text = "${home?.clusterWorkers ?: 1} Bots",
                                            color = StatusEmerald,
                                            fontSize = 11.sp,
                                            fontWeight = FontWeight.SemiBold,
                                        )
                                    }
                                }
                            }
                        }

                        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            AuroraGlossyButton(
                                onClick = onSwitchProfile,
                                height = 42.dp,
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f),
                            ) {
                                Icon(Icons.Rounded.SwapHoriz, null, modifier = Modifier.size(17.dp))
                                Spacer(Modifier.width(6.dp))
                                Text("Switch Profile", fontWeight = FontWeight.Bold, fontSize = 13.sp)
                            }
                            if (canChangePassword) {
                                OutlinedButton(
                                    onClick = { showPasswordDialog = true },
                                    border = BorderStroke(1.dp, GoldBorder),
                                    shape = RoundedCornerShape(12.dp),
                                    modifier = Modifier.height(42.dp),
                                ) {
                                    Icon(Icons.Rounded.Key, null, tint = GoldBright, modifier = Modifier.size(16.dp))
                                    Spacer(Modifier.width(6.dp))
                                    Text("Password", color = GoldBright, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                                }
                            }
                        }
                    }
                }

                // 3-Tile Activity Stats Deck
                item {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        ProfileStatTile(
                            icon = Icons.Rounded.Bookmark,
                            value = "${myList.size}",
                            label = "My List",
                            accentColor = GoldBright,
                            modifier = Modifier.weight(1f),
                        )
                        ProfileStatTile(
                            icon = Icons.Rounded.PlayArrow,
                            value = "${cw.size}",
                            label = "Watching",
                            accentColor = TextPrimary,
                            modifier = Modifier.weight(1f),
                        )
                        ProfileStatTile(
                            icon = Icons.Rounded.Download,
                            value = if (offlineTotalBytes > 0L) formatFileSize(offlineTotalBytes) else "$completedCount",
                            label = if (activeCount > 0) "$activeCount active" else "$completedCount saved",
                            accentColor = StatusEmerald,
                            onClick = onOpenDownloads,
                            modifier = Modifier.weight(1f),
                        )
                    }
                }

                // My List Section
                if (myList.isNotEmpty()) {
                    item {
                        SectionTitleWithCount("My List", myList.size)
                        Spacer(Modifier.height(10.dp))
                        LazyRow(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            items(myList, key = { "prof_ml_${it.id}" }) { item ->
                                PosterCard(item = item, onClick = { onOpenDetail(item.id) })
                            }
                        }
                    }
                }

                // Continue Watching with Clear Action
                if (cw.isNotEmpty()) {
                    item {
                        SectionTitleWithCount("Continue Watching", cw.size)
                        Spacer(Modifier.height(10.dp))
                        LazyRow(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            items(cw, key = { "prof_cw_${it.id}" }) { item ->
                                ContinueWatchingCard(
                                    item = item,
                                    onPlayClick = { onPlayTitle(item) },
                                    onDetailClick = { onOpenDetail(item.id) },
                                    onRemoveClick = {
                                        scope.launch {
                                            apiClient.removeContinueWatching(item.id)
                                                .onSuccess { refresh() }
                                        }
                                    },
                                )
                            }
                        }
                    }
                }

                // Grouped Icon-Badged Playback & Experience Deck
                item {
                    val deckShape = RoundedCornerShape(18.dp)
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(deckShape)
                            .background(ObsidianCard)
                            .border(1.dp, GoldBorder, deckShape)
                            .padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(14.dp),
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            SettingIconBadge(Icons.Rounded.Tune, GoldBright)
                            Column {
                                Text("Playback & Experience", style = MaterialTheme.typography.titleMedium, color = TextPrimary, fontWeight = FontWeight.Bold)
                                Text("Customize themes, codecs, seek steps & stream threads", color = TextSecondary, fontSize = 11.sp)
                            }
                        }

                        DeckDivider()

                        // App Theme Switcher
                        Column(verticalArrangement = Arrangement.spacedBy(9.dp)) {
                            SettingRowLabel(
                                icon = Icons.Rounded.Palette,
                                title = "Appearance & Accent Theme",
                                subtitle = "Updates cards, dock, highlights & player controls live",
                            )
                            val themes = listOf(
                                Triple(THEME_GOLD, "Glossy Gold", Color(0xFFF6DF8A)),
                                Triple(THEME_CRIMSON, "Crimson", Color(0xFFE50914)),
                                Triple(THEME_CYAN, "Midnight Cyan", Color(0xFF0EA5E9)),
                            )
                            LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                items(themes) { (id, title, swatch) ->
                                    val active = prefs.themeId == id
                                    Row(
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(20.dp))
                                            .background(if (active) GoldPrimary.copy(alpha = 0.18f) else ObsidianElevated)
                                            .border(
                                                width = if (active) 1.5.dp else 1.dp,
                                                color = if (active) GoldBright else GoldBorder,
                                                shape = RoundedCornerShape(20.dp),
                                            )
                                            .clickable { userPreferences.setThemeId(id) }
                                            .padding(horizontal = 12.dp, vertical = 7.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        Box(modifier = Modifier.size(10.dp).clip(CircleShape).background(swatch))
                                        Text(
                                            text = title,
                                            color = if (active) Color.White else TextSecondary,
                                            fontSize = 12.sp,
                                            fontWeight = FontWeight.Bold,
                                        )
                                    }
                                }
                            }
                        }

                        DeckDivider()

                        // Preferred Audio Language
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            SettingRowLabel(
                                icon = Icons.Rounded.Language,
                                title = "Preferred Audio Language",
                                subtitle = "Automatically prioritized in multi-audio MKV streams",
                            )
                            val langs = listOf(
                                "" to "Auto",
                                "en" to "English",
                                "hi" to "Hindi",
                                "ml" to "Malayalam",
                                "ta" to "Tamil",
                                "te" to "Telugu",
                                "ja" to "Japanese",
                            )
                            LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                items(langs) { (code, label) ->
                                    val active = prefs.preferredAudioLang == code
                                    Box(
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(20.dp))
                                            .background(if (active) GoldPrimary else ObsidianElevated)
                                            .border(1.dp, if (active) GoldBright else GoldBorder, RoundedCornerShape(20.dp))
                                            .clickable { userPreferences.setPreferredAudioLang(code) }
                                            .padding(horizontal = 12.dp, vertical = 6.dp),
                                    ) {
                                        Text(label, color = if (active) GoldInk else TextPrimary, fontSize = 12.sp, fontWeight = FontWeight.Bold)
                                    }
                                }
                            }
                        }

                        DeckDivider()

                        // Skip Duration
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Row(
                                modifier = Modifier.weight(1f),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                SettingIconBadge(Icons.Rounded.FastForward, GoldBright)
                                Column {
                                    Text("Seek Step", color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                                    Text("Double-tap skip", color = TextSecondary, fontSize = 11.sp)
                                }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                                listOf(10, 15, 20, 30).forEach { sec ->
                                    val active = prefs.skipSeconds == sec
                                    Box(
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(if (active) GoldPrimary else ObsidianElevated)
                                            .border(1.dp, if (active) GoldBright else Color.Transparent, RoundedCornerShape(10.dp))
                                            .clickable { userPreferences.setSkipSeconds(sec) }
                                            .padding(horizontal = 9.dp, vertical = 6.dp),
                                    ) {
                                        Text("${sec}s", color = if (active) GoldInk else TextPrimary, fontSize = 12.sp, fontWeight = FontWeight.Bold)
                                    }
                                }
                            }
                        }

                        DeckDivider()

                        // Auto-play next episode
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Row(
                                modifier = Modifier.weight(1f),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                SettingIconBadge(Icons.Rounded.SkipNext, GoldBright)
                                Column {
                                    Text("Auto-Play Next Episode", color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                                    Text("8-second countdown before advancing", color = TextSecondary, fontSize = 11.sp)
                                }
                            }
                            Switch(
                                checked = prefs.autoPlayNextEpisode,
                                onCheckedChange = { userPreferences.setAutoPlayNextEpisode(it) },
                                colors = SwitchDefaults.colors(checkedThumbColor = GoldInk, checkedTrackColor = GoldPrimary),
                            )
                        }

                        DeckDivider()

                        // Multi-bot download threads
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Row(
                                modifier = Modifier.weight(1f),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                SettingIconBadge(Icons.Rounded.Bolt, GoldBright)
                                Column {
                                    Text("Range Threads", color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                                    Text("Parallel edge bots", color = TextSecondary, fontSize = 11.sp)
                                }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                listOf(2, 4, 8).forEach { count ->
                                    val active = prefs.downloadThreads == count
                                    Box(
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(if (active) GoldPrimary else ObsidianElevated)
                                            .border(1.dp, if (active) GoldBright else Color.Transparent, RoundedCornerShape(10.dp))
                                            .clickable { userPreferences.setDownloadThreads(count) }
                                            .padding(horizontal = 10.dp, vertical = 6.dp),
                                    ) {
                                        Text("${count}x", color = if (active) GoldInk else TextPrimary, fontSize = 12.sp, fontWeight = FontWeight.Bold)
                                    }
                                }
                            }
                        }
                    }
                }

                // Live Cluster & Account Controls
                item {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(18.dp))
                            .background(ObsidianCard)
                            .border(1.dp, GoldBorder, RoundedCornerShape(18.dp))
                            .padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Box(modifier = Modifier.size(8.dp).clip(CircleShape).background(StatusEmerald))
                                Spacer(Modifier.width(8.dp))
                                Text(
                                    text = "Cluster Online • ${home?.clusterWorkers ?: 1} Bots",
                                    color = TextPrimary,
                                    fontWeight = FontWeight.Bold,
                                    fontSize = 14.sp,
                                )
                            }
                            val nodeCount = home?.clusterNodes.orEmpty().size
                            if (nodeCount > 0) {
                                Text(
                                    text = "$nodeCount mirrors",
                                    color = StatusEmerald,
                                    fontSize = 11.sp,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                        }
                        val nodes = home?.clusterNodes.orEmpty()
                        if (nodes.isNotEmpty()) {
                            LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                items(nodes) { node ->
                                    Box(
                                        modifier = Modifier
                                            .clip(RoundedCornerShape(8.dp))
                                            .background(ObsidianElevated)
                                            .border(1.dp, GlassBorderSoft, RoundedCornerShape(8.dp))
                                            .padding(horizontal = 9.dp, vertical = 4.dp),
                                    ) {
                                        Text(node, color = TextSecondary, fontSize = 11.sp, fontWeight = FontWeight.Medium)
                                    }
                                }
                            }
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            OutlinedButton(
                                enabled = !syncing,
                                onClick = {
                                    syncing = true
                                    scope.launch {
                                        apiClient.triggerSync(full = false)
                                            .onSuccess { sr ->
                                                val sum = sr.summary
                                                snackbar.showSnackbar("Synced ${sum?.indexed ?: 0} items (${sum?.duplicates ?: 0} dupes skipped)")
                                                refresh()
                                            }
                                            .onFailure { snackbar.showSnackbar(it.message ?: "Sync failed") }
                                        syncing = false
                                    }
                                },
                                border = BorderStroke(1.dp, GoldBorder),
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f).height(42.dp),
                            ) {
                                Icon(Icons.Rounded.Sync, null, tint = GoldBright, modifier = Modifier.size(16.dp))
                                Spacer(Modifier.width(6.dp))
                                Text(if (syncing) "Syncing..." else "Sync Catalog", color = GoldBright, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                            }
                            OutlinedButton(
                                onClick = onLogout,
                                border = BorderStroke(1.dp, StatusDanger.copy(alpha = 0.6f)),
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f).height(42.dp),
                            ) {
                                Icon(Icons.AutoMirrored.Rounded.Logout, null, tint = StatusDanger, modifier = Modifier.size(16.dp))
                                Spacer(Modifier.width(6.dp))
                                Text("Sign Out", color = StatusDanger, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
                            }
                        }
                    }
                }

                // App Version & In-App Online Updater
                item {
                    val remoteVer = updateUi.latestKnownInfo?.appVersion?.trim().orEmpty()
                    val updateReady = remoteVer.isNotEmpty() &&
                        AppUpdateMath.compareAppVersions(remoteVer, BuildConfig.VERSION_NAME) > 0
                    val isDownloadingUpdate = updateUi.status is AppUpdateState.Downloading

                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(18.dp))
                            .background(ObsidianCard)
                            .border(1.dp, GoldBorder, RoundedCornerShape(18.dp))
                            .padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(40.dp)
                                    .clip(RoundedCornerShape(12.dp))
                                    .background(GoldPrimary.copy(alpha = 0.14f))
                                    .border(1.dp, GoldBorder, RoundedCornerShape(12.dp)),
                                contentAlignment = Alignment.Center,
                            ) {
                                AuroraVaultMiniCrest(size = 24.dp)
                            }
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = "AuroraPlay v${BuildConfig.VERSION_NAME} (build ${BuildConfig.VERSION_CODE})",
                                    color = TextPrimary,
                                    fontWeight = FontWeight.Bold,
                                    fontSize = 14.sp,
                                )
                                Text(
                                    text = when {
                                        isDownloadingUpdate -> "Downloading update package..."
                                        updateReady -> "Update v$remoteVer available for in-app install"
                                        else -> "Signed OTA updates verified via SHA-256"
                                    },
                                    color = if (updateReady) GoldBright else TextSecondary,
                                    fontSize = 12.sp,
                                )
                            }
                        }
                        AuroraGlossyButton(
                            enabled = !checkingUpdate,
                            onClick = {
                                if (isDownloadingUpdate) {
                                    appUpdateManager.openUpdatePrompt()
                                    return@AuroraGlossyButton
                                }
                                checkingUpdate = true
                                scope.launch {
                                    appUpdateManager.checkForUpdate(force = true)
                                        .onSuccess { st ->
                                            if (st is AppUpdateState.UpToDate) {
                                                snackbar.showSnackbar("You're on the latest AuroraPlay v${BuildConfig.VERSION_NAME}")
                                            }
                                        }
                                        .onFailure { err ->
                                            snackbar.showSnackbar(err.message ?: "Unable to check for updates")
                                        }
                                    checkingUpdate = false
                                }
                            },
                            height = 42.dp,
                            shape = RoundedCornerShape(12.dp),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Icon(Icons.Rounded.SystemUpdate, null, modifier = Modifier.size(17.dp))
                            Spacer(Modifier.width(8.dp))
                            Text(
                                text = when {
                                    checkingUpdate -> "Checking Server..."
                                    isDownloadingUpdate -> "View Download Progress"
                                    updateReady -> "Install Update v$remoteVer"
                                    else -> "Check for Updates"
                                },
                                fontWeight = FontWeight.Bold,
                                fontSize = 13.sp,
                            )
                        }
                    }
                }
            }
        }
    }

    if (showPasswordDialog) {
        ChangePasswordDialog(
            apiClient = apiClient,
            onDismiss = { showPasswordDialog = false },
            onChanged = {
                showPasswordDialog = false
                scope.launch { snackbar.showSnackbar("Password updated successfully") }
            },
        )
    }
}

@Composable
private fun ProfileStatTile(
    icon: ImageVector,
    value: String,
    label: String,
    accentColor: Color,
    modifier: Modifier = Modifier,
    onClick: (() -> Unit)? = null,
) {
    val shape = RoundedCornerShape(16.dp)
    Column(
        modifier = modifier
            .clip(shape)
            .background(ObsidianCard)
            .border(1.dp, GoldBorder, shape)
            .then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier)
            .padding(horizontal = 10.dp, vertical = 12.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(3.dp),
    ) {
        Icon(icon, contentDescription = label, tint = accentColor, modifier = Modifier.size(18.dp))
        Text(
            text = value,
            color = accentColor,
            fontWeight = FontWeight.ExtraBold,
            fontSize = 16.sp,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = label,
            color = TextSecondary,
            fontSize = 11.sp,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
private fun SectionTitleWithCount(title: String, count: Int) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(title, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
        Box(
            modifier = Modifier
                .clip(RoundedCornerShape(50))
                .background(ObsidianCard)
                .border(1.dp, GoldBorder, RoundedCornerShape(50))
                .padding(horizontal = 10.dp, vertical = 3.dp),
        ) {
            Text("$count", color = GoldBright, fontSize = 11.sp, fontWeight = FontWeight.Bold)
        }
    }
}

@Composable
private fun SettingIconBadge(icon: ImageVector, tint: Color) {
    Box(
        modifier = Modifier
            .size(34.dp)
            .clip(RoundedCornerShape(10.dp))
            .background(GoldPrimary.copy(alpha = 0.14f))
            .border(1.dp, GoldBorder, RoundedCornerShape(10.dp)),
        contentAlignment = Alignment.Center,
    ) {
        Icon(icon, contentDescription = null, tint = tint, modifier = Modifier.size(18.dp))
    }
}

@Composable
private fun SettingRowLabel(
    icon: ImageVector,
    title: String,
    subtitle: String,
) {
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        SettingIconBadge(icon, GoldBright)
        Column(modifier = Modifier.weight(1f)) {
            Text(title, color = TextPrimary, fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
            Text(subtitle, color = TextSecondary, fontSize = 11.sp)
        }
    }
}

@Composable
private fun DeckDivider() {
    Box(
        modifier = Modifier
            .fillMaxWidth()
            .height(1.dp)
            .background(GlassBorderSoft),
    )
}

@Composable
private fun ChangePasswordDialog(
    apiClient: AuroraApiClient,
    onDismiss: () -> Unit,
    onChanged: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    var currentPw by remember { mutableStateOf("") }
    var newPw by remember { mutableStateOf("") }
    var confirmPw by remember { mutableStateOf("") }
    var saving by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf<String?>(null) }

    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = ObsidianCard,
        title = { Text("Change Password", color = GoldBright, fontWeight = FontWeight.Bold) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                val fieldColors = OutlinedTextFieldDefaults.colors(
                    focusedBorderColor = GoldBright,
                    unfocusedBorderColor = GoldBorder,
                    focusedTextColor = TextPrimary,
                    unfocusedTextColor = TextPrimary,
                )
                OutlinedTextField(
                    value = currentPw,
                    onValueChange = { currentPw = it },
                    label = { Text("Current Password") },
                    singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    colors = fieldColors,
                )
                OutlinedTextField(
                    value = newPw,
                    onValueChange = { newPw = it },
                    label = { Text("New Password") },
                    singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    colors = fieldColors,
                )
                OutlinedTextField(
                    value = confirmPw,
                    onValueChange = { confirmPw = it },
                    label = { Text("Confirm New Password") },
                    singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    colors = fieldColors,
                )
                if (errorMsg != null) {
                    Text(errorMsg.orEmpty(), color = StatusDanger, fontSize = 12.sp)
                }
            }
        },
        confirmButton = {
            Button(
                enabled = !saving && currentPw.isNotBlank() && newPw.length >= 4,
                onClick = {
                    if (newPw != confirmPw) {
                        errorMsg = "New passwords do not match"
                        return@Button
                    }
                    saving = true
                    errorMsg = null
                    scope.launch {
                        apiClient.changePassword(currentPw, newPw)
                            .onSuccess { onChanged() }
                            .onFailure { errorMsg = it.message ?: "Failed"; saving = false }
                    }
                },
                colors = ButtonDefaults.buttonColors(containerColor = GoldPrimary, contentColor = GoldInk),
            ) {
                Text(if (saving) "Saving..." else "Update", fontWeight = FontWeight.Bold)
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("Cancel", color = TextSecondary) }
        },
    )
}
