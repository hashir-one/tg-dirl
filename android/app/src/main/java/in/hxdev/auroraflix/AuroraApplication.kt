package `in`.hxdev.auroraflix

import android.app.Application
import android.content.ComponentCallbacks2
import coil.ImageLoader
import coil.ImageLoaderFactory
import `in`.hxdev.auroraflix.di.AppContainer

class AuroraApplication : Application(), ImageLoaderFactory {
    lateinit var container: AppContainer
        private set

    override fun onCreate() {
        super.onCreate()
        container = AppContainer(this)
    }

    override fun onLowMemory() {
        super.onLowMemory()
        container.mediaDataSourceFactory.clearCache()
        container.imageLoader.memoryCache?.clear()
    }

    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        if (level >= ComponentCallbacks2.TRIM_MEMORY_BACKGROUND) {
            container.mediaDataSourceFactory.clearCache()
            container.imageLoader.memoryCache?.clear()
        }
    }

    override fun newImageLoader(): ImageLoader = container.imageLoader
}
