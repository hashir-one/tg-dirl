package `in`.hxdev.auroraflix

import android.app.Application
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

    override fun newImageLoader(): ImageLoader = container.imageLoader
}
