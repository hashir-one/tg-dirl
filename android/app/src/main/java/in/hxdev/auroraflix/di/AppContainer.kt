package `in`.hxdev.auroraflix.di

import android.content.Context
import coil.ImageLoader
import coil.disk.DiskCache
import coil.memory.MemoryCache
import `in`.hxdev.auroraflix.data.download.OfflineDownloadManager
import `in`.hxdev.auroraflix.data.local.AuthStorage
import `in`.hxdev.auroraflix.data.local.UserPreferences
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import `in`.hxdev.auroraflix.data.update.AppUpdateManager
import `in`.hxdev.auroraflix.player.ClusterRangeDataSource
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow

class AppContainer(context: Context) {
    private val appContext = context.applicationContext

    private val _unauthorizedEvents = MutableSharedFlow<Unit>(extraBufferCapacity = 1)
    val unauthorizedEvents: SharedFlow<Unit> = _unauthorizedEvents

    private var mirrorsListener: ((tier1: List<String>, overflow: List<String>) -> Unit)? = null

    val authStorage = AuthStorage(appContext)
    val userPreferences = UserPreferences(appContext)
    val apiClient = AuroraApiClient(
        authStorage = authStorage,
        userPreferences = userPreferences,
        onUnauthorized = { _unauthorizedEvents.tryEmit(Unit) },
        onMirrorsDiscovered = { tier1, overflow -> mirrorsListener?.invoke(tier1, overflow) },
    )

    val downloadManager = OfflineDownloadManager(
        context = appContext,
        streamClient = apiClient.streamClient,
        userPreferences = userPreferences,
    )

    val appUpdateManager = AppUpdateManager(
        appContext = appContext,
        apiClient = apiClient,
        userPreferences = userPreferences,
    )

    val mediaDataSourceFactory = ClusterRangeDataSource.Factory(apiClient.streamClient).also { factory ->
        mirrorsListener = { tier1, overflow -> factory.setTieredOrigins(tier1, overflow) }
    }

    val imageLoader: ImageLoader = ImageLoader.Builder(appContext)
        .okHttpClient(apiClient.apiClient)
        .crossfade(true)
        .memoryCache {
            MemoryCache.Builder(appContext)
                .maxSizePercent(0.12)
                .build()
        }
        .diskCache {
            DiskCache.Builder()
                .directory(appContext.cacheDir.resolve("poster_cache"))
                .maxSizeBytes(120L * 1024L * 1024L)
                .build()
        }
        .build()
}
