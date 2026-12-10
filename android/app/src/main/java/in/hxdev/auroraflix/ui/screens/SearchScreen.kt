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
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.rounded.Clear
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.data.model.CatalogTitleDto
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import `in`.hxdev.auroraflix.ui.components.AuroraVaultMiniCrest
import `in`.hxdev.auroraflix.ui.components.PosterCard
import `in`.hxdev.auroraflix.ui.components.auroraPureGlass
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.ObsidianElevated
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@Composable
fun SearchScreen(
    initialGenre: String,
    apiClient: AuroraApiClient,
    onBack: () -> Unit,
    onOpenDetail: (Long) -> Unit,
    showBackButton: Boolean = true,
) {
    var query by remember { mutableStateOf("") }
    var selectedType by remember { mutableStateOf("") }
    var selectedGenre by remember { mutableStateOf(initialGenre) }
    var items by remember { mutableStateOf<List<CatalogTitleDto>>(emptyList()) }
    var total by remember { mutableStateOf(0) }
    var loading by remember { mutableStateOf(true) }
    val scope = rememberCoroutineScope()
    val snackbar = remember { SnackbarHostState() }

    fun toggleWatchlist(item: CatalogTitleDto) {
        val next = !item.inMyList
        items = items.map { if (it.id == item.id) it.copy(inMyList = next) else it }
        scope.launch {
            apiClient.setWatchlist(item.id, next)
                .onSuccess { confirmed ->
                    items = items.map { if (it.id == item.id) it.copy(inMyList = confirmed) else it }
                    snackbar.showSnackbar(if (confirmed) "Added to My List" else "Removed from My List")
                }
                .onFailure {
                    items = items.map { if (it.id == item.id) it.copy(inMyList = !next) else it }
                }
        }
    }

    LaunchedEffect(query, selectedType, selectedGenre) {
        if (query.isNotBlank()) delay(220)
        loading = true
        apiClient.searchCatalog(
            query = query,
            mediaType = selectedType,
            genre = selectedGenre,
            limit = 90,
        ).onSuccess { resp ->
            items = resp.items
            total = resp.total
        }
        loading = false
    }

    Scaffold(
        containerColor = ObsidianBg,
        snackbarHost = {
            SnackbarHost(
                hostState = snackbar,
                modifier = Modifier.navigationBarsPadding().padding(bottom = 84.dp),
            )
        },
        topBar = {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(
                        Brush.verticalGradient(
                            0.0f to ObsidianBg.copy(alpha = 0.88f),
                            1.0f to Color.Transparent,
                        ),
                    )
                    .statusBarsPadding()
                    .padding(horizontal = 14.dp, vertical = 8.dp),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .auroraPureGlass(shape = RoundedCornerShape(22.dp), strong = true)
                        .padding(horizontal = 14.dp, vertical = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            if (showBackButton) {
                                IconButton(onClick = onBack) {
                                    Icon(Icons.AutoMirrored.Rounded.ArrowBack, contentDescription = "Back", tint = TextPrimary)
                                }
                            } else {
                                AuroraVaultMiniCrest(size = 22.dp)
                                Spacer(Modifier.width(8.dp))
                            }
                            Text(
                                text = if (selectedGenre.isNotBlank()) selectedGenre else "Browse Catalog",
                                color = TextPrimary,
                                fontWeight = FontWeight.Bold,
                                fontSize = 18.sp,
                            )
                        }
                        Box(
                            modifier = Modifier
                                .auroraPureGlass(shape = CircleShape, accentRim = true)
                                .padding(horizontal = 10.dp, vertical = 4.dp),
                        ) {
                            Text(
                                text = if (loading) "Loading..." else "$total titles",
                                color = GoldBright,
                                fontSize = 11.sp,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                    }
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        OutlinedTextField(
                            value = query,
                            onValueChange = { query = it },
                            placeholder = { Text("Search movies, series, 4K...", color = TextSecondary) },
                            leadingIcon = { Icon(Icons.Rounded.Search, null, tint = GoldPrimary) },
                            trailingIcon = {
                                if (query.isNotBlank()) {
                                    IconButton(onClick = { query = "" }) {
                                        Icon(Icons.Rounded.Clear, null, tint = TextSecondary)
                                    }
                                }
                            },
                            singleLine = true,
                            shape = RoundedCornerShape(14.dp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedBorderColor = GoldBright,
                                unfocusedBorderColor = Color.White.copy(alpha = 0.22f),
                                focusedContainerColor = Color(0x330B0C12),
                                unfocusedContainerColor = Color(0x280B0C12),
                                focusedTextColor = TextPrimary,
                                unfocusedTextColor = TextPrimary,
                                cursorColor = GoldBright,
                            ),
                            modifier = Modifier.weight(1f),
                        )
                    }
                    LazyRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        val types = listOf("" to "All", "movie" to "Movies", "series" to "Series")
                        items(types) { (key, label) ->
                            val active = selectedType == key && selectedGenre.isBlank()
                            FilterPill(
                                label = label,
                                selected = active,
                                onClick = {
                                    selectedType = key
                                    if (key.isEmpty()) selectedGenre = ""
                                },
                            )
                        }
                        if (selectedGenre.isNotBlank()) {
                            item {
                                FilterPill(
                                    label = "Genre: $selectedGenre ✕",
                                    selected = true,
                                    onClick = { selectedGenre = "" },
                                )
                            }
                        }
                    }
                }
            }
        },
    ) { padding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(padding),
        ) {
            when {
                loading -> {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(color = GoldBright)
                    }
                }
                items.isEmpty() -> {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        Text("No matching titles found ($total)", color = TextSecondary)
                    }
                }
                else -> {
                    val navBottomClearance = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
                    LazyVerticalGrid(
                        columns = GridCells.Adaptive(minSize = 110.dp),
                        contentPadding = PaddingValues(
                            start = 14.dp,
                            end = 14.dp,
                            top = 14.dp,
                            bottom = 104.dp + navBottomClearance,
                        ),
                        verticalArrangement = Arrangement.spacedBy(14.dp),
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        items(items, key = { it.id }) { item ->
                            PosterCard(
                                item = item,
                                onClick = { onOpenDetail(item.id) },
                                onToggleWatchlist = { toggleWatchlist(item) },
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun FilterPill(label: String, selected: Boolean, onClick: () -> Unit) {
    Box(
        modifier = Modifier
            .clip(RoundedCornerShape(20.dp))
            .background(if (selected) GoldPrimary else ObsidianCard)
            .border(1.dp, if (selected) GoldBright else GoldBorder, RoundedCornerShape(20.dp))
            .clickable(onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 7.dp),
    ) {
        Text(
            text = label,
            color = if (selected) GoldInk else TextPrimary,
            fontSize = 12.sp,
            fontWeight = FontWeight.SemiBold,
        )
    }
}
