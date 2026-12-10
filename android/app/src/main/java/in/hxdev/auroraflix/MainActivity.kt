package `in`.hxdev.auroraflix

import android.content.pm.ActivityInfo
import android.content.res.Configuration
import android.net.Uri
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.core.splashscreen.SplashScreen.Companion.installSplashScreen
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.Alignment
import androidx.compose.ui.unit.dp
import androidx.compose.material3.Scaffold
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.navigation.NavType
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import androidx.navigation.navArgument
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import `in`.hxdev.auroraflix.data.download.OfflineStatus
import `in`.hxdev.auroraflix.data.update.AppUpdateState
import `in`.hxdev.auroraflix.di.AppContainer
import `in`.hxdev.auroraflix.ui.components.AppUpdateDialog
import `in`.hxdev.auroraflix.ui.components.AuroraBottomNavBar
import `in`.hxdev.auroraflix.ui.components.AuroraExitConfirmDialog
import `in`.hxdev.auroraflix.ui.components.AuroraSplashOverlay
import `in`.hxdev.auroraflix.ui.screens.DetailScreen
import `in`.hxdev.auroraflix.ui.screens.DownloadsScreen
import `in`.hxdev.auroraflix.ui.screens.HomeScreen
import `in`.hxdev.auroraflix.ui.screens.LoginScreen
import `in`.hxdev.auroraflix.ui.screens.MyProfileScreen
import `in`.hxdev.auroraflix.ui.screens.ProfilePickerScreen
import `in`.hxdev.auroraflix.ui.screens.SearchScreen
import `in`.hxdev.auroraflix.ui.theme.AuroraPlayTheme
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import androidx.navigation.NavHostController
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.withTimeoutOrNull

private object AuroraLaunchSession {
    var splashCompleted = false
}

private suspend fun syncProfilesAndRoute(
    container: AppContainer,
    navController: NavHostController,
    timeoutMs: Long,
): Boolean {
    val resp = withTimeoutOrNull(timeoutMs) {
        container.apiClient.getProfiles().getOrNull()
    } ?: return false

    val list = resp.profiles
    val curId = container.userPreferences.current.activeProfileId
    val matched = list.firstOrNull { it.id == curId } ?: list.firstOrNull()
    if (matched != null) {
        container.userPreferences.setActiveProfile(matched.id, matched.name, matched.avatarId, matched.isKids)
    }
    if (list.size >= 2) {
        navController.navigate("profiles") {
            launchSingleTop = true
        }
        return true
    }
    return false
}

class MainActivity : ComponentActivity() {
    private var inPipState by mutableStateOf(false)

    override fun onCreate(savedInstanceState: Bundle?) {
        val splashScreen = installSplashScreen()
        splashScreen.setOnExitAnimationListener { provider ->
            provider.remove()
        }
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)

        val container = (application as AuroraApplication).container
        val startDest = if (container.authStorage.load()?.isValid == true) "home" else "login"

        setContent {
            val userPrefs by container.userPreferences.state.collectAsState()
            val updateUi by container.appUpdateManager.uiState.collectAsState()

            DisposableEffect(this@MainActivity) {
                val observer = LifecycleEventObserver { _, event ->
                    if (event == Lifecycle.Event.ON_RESUME) {
                        container.appUpdateManager.onHostResumed()
                    }
                }
                this@MainActivity.lifecycle.addObserver(observer)
                onDispose {
                    this@MainActivity.lifecycle.removeObserver(observer)
                }
            }

            AuroraPlayTheme(themeId = userPrefs.themeId) {
                val navController = rememberNavController()
                val backStack by navController.currentBackStackEntryAsState()
                val currentRoute = backStack?.destination?.route.orEmpty()
                LaunchedEffect(currentRoute) {
                    if (!currentRoute.startsWith("player/")) {
                        requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT
                    }
                }
                val currentBaseRoute = when {
                    currentRoute.startsWith("home") -> "home"
                    currentRoute.startsWith("search") -> "search"
                    currentRoute.startsWith("downloads") -> "downloads"
                    currentRoute.startsWith("profile") && !currentRoute.startsWith("profiles") -> "profile"
                    else -> ""
                }
                val showBottomBar = currentBaseRoute.isNotEmpty()
                val downloads by container.downloadManager.downloads.collectAsState()
                val activeDownloads = downloads.count {
                    it.status == OfflineStatus.DOWNLOADING || it.status == OfflineStatus.QUEUED
                }

                var hasCheckedProfilesOnLaunch by remember { mutableStateOf(AuroraLaunchSession.splashCompleted) }
                var showSplashOverlay by remember { mutableStateOf(!AuroraLaunchSession.splashCompleted) }
                var showAppExitDialog by remember { mutableStateOf(false) }
                var showSignOutDialog by remember { mutableStateOf(false) }
                val isInitialLoggedIn = remember(startDest) { startDest == "home" }

                val canPromptAppExit = backStack != null &&
                    navController.previousBackStackEntry == null &&
                    !currentRoute.startsWith("player/") &&
                    !showSplashOverlay

                BackHandler(enabled = canPromptAppExit) {
                    showAppExitDialog = true
                }
                BackHandler(enabled = showAppExitDialog) {
                    showAppExitDialog = false
                }
                BackHandler(enabled = showSignOutDialog) {
                    showSignOutDialog = false
                }
                BackHandler(enabled = updateUi.dialogVisible && updateUi.status !is AppUpdateState.Downloading) {
                    container.appUpdateManager.dismissDialog(snooze = updateUi.status is AppUpdateState.Available)
                }

                LaunchedEffect(showSplashOverlay, currentRoute) {
                    if (!showSplashOverlay && !currentRoute.startsWith("player/")) {
                        container.appUpdateManager.checkForUpdate(force = false)
                    }
                }

                LaunchedEffect(showSplashOverlay) {
                    if (showSplashOverlay) {
                        val minShowcaseJob = async { delay(1950L) }
                        if (isInitialLoggedIn && !hasCheckedProfilesOnLaunch) {
                            hasCheckedProfilesOnLaunch = true
                            if (syncProfilesAndRoute(container, navController, timeoutMs = 2200L)) {
                                delay(50L)
                            }
                        }
                        minShowcaseJob.await()
                        AuroraLaunchSession.splashCompleted = true
                        showSplashOverlay = false
                    }
                }

                LaunchedEffect(currentBaseRoute) {
                    if (currentBaseRoute == "home" && !hasCheckedProfilesOnLaunch && !showSplashOverlay) {
                        hasCheckedProfilesOnLaunch = true
                        syncProfilesAndRoute(container, navController, timeoutMs = 5000L)
                    }
                }

                LaunchedEffect(Unit) {
                    container.unauthorizedEvents.collectLatest {
                        hasCheckedProfilesOnLaunch = false
                        container.userPreferences.clearActiveProfile()
                        navController.navigate("login") {
                            popUpTo(0) { inclusive = true }
                        }
                    }
                }

                Box(modifier = Modifier.fillMaxSize()) {
                    Scaffold(
                        containerColor = ObsidianBg,
                    ) { _ ->
                        Box(modifier = Modifier.fillMaxSize()) {
                            NavHost(
                            navController = navController,
                            startDestination = startDest,
                            popEnterTransition = {
                                fadeIn(tween(240)) + scaleIn(initialScale = 0.95f, animationSpec = tween(240))
                            },
                        ) {
                            composable("login") {
                                LoginScreen(
                                    apiClient = container.apiClient,
                                    onLoginSuccess = {
                                        navController.navigate("home") {
                                            popUpTo(0) { inclusive = true }
                                        }
                                    },
                                )
                            }

                            composable("profiles") {
                                ProfilePickerScreen(
                                    apiClient = container.apiClient,
                                    userPreferences = container.userPreferences,
                                    onProfileSelected = {
                                        navController.navigate("home") {
                                            popUpTo("home") { inclusive = true }
                                        }
                                    },
                                )
                            }

                            composable("home") {
                                HomeScreen(
                                    apiClient = container.apiClient,
                                    userPreferences = container.userPreferences,
                                    onOpenDetail = { titleId ->
                                        navController.navigate("detail/$titleId")
                                    },
                                    onPlayTitle = { item ->
                                        val msgId = if (item.resumeMsgId > 0) item.resumeMsgId else item.bestMsgId
                                        if (msgId > 0) {
                                            val resume = if (item.resumePositionMs > 5000L) item.resumePositionMs else 0L
                                            navController.navigate("player/${item.id}/$msgId/$resume")
                                        } else {
                                            navController.navigate("detail/${item.id}")
                                        }
                                    },
                                    onOpenSearch = { genre ->
                                        navController.navigate("search?genre=${Uri.encode(genre)}")
                                    },
                                    onOpenProfiles = {
                                        navController.navigate("profiles")
                                    },
                                )
                            }

                            composable(
                                route = "search?genre={genre}",
                                arguments = listOf(navArgument("genre") {
                                    type = NavType.StringType
                                    defaultValue = ""
                                }),
                            ) { entry ->
                                val genre = entry.arguments?.getString("genre").orEmpty()
                                SearchScreen(
                                    initialGenre = genre,
                                    apiClient = container.apiClient,
                                    showBackButton = genre.isNotBlank(),
                                    onBack = { navController.popBackStack() },
                                    onOpenDetail = { titleId -> navController.navigate("detail/$titleId") },
                                )
                            }

                            composable("downloads") {
                                DownloadsScreen(
                                    downloadManager = container.downloadManager,
                                    userPreferences = container.userPreferences,
                                    onPlayOffline = { titleId, msgId ->
                                        navController.navigate("player/$titleId/$msgId/0")
                                    },
                                    onOpenDetail = { titleId ->
                                        navController.navigate("detail/$titleId")
                                    },
                                )
                            }

                            composable("profile") {
                                MyProfileScreen(
                                    apiClient = container.apiClient,
                                    authStorage = container.authStorage,
                                    userPreferences = container.userPreferences,
                                    downloadManager = container.downloadManager,
                                    appUpdateManager = container.appUpdateManager,
                                    onSwitchProfile = {
                                        navController.navigate("profiles")
                                    },
                                    onOpenDownloads = {
                                        navController.navigate("downloads") {
                                            popUpTo("home") { saveState = true }
                                            launchSingleTop = true
                                        }
                                    },
                                    onOpenDetail = { titleId ->
                                        navController.navigate("detail/$titleId")
                                    },
                                    onPlayTitle = { item ->
                                        val msgId = if (item.resumeMsgId > 0) item.resumeMsgId else item.bestMsgId
                                        if (msgId > 0) {
                                            val resume = if (item.resumePositionMs > 5000L) item.resumePositionMs else 0L
                                            navController.navigate("player/${item.id}/$msgId/$resume")
                                        } else {
                                            navController.navigate("detail/${item.id}")
                                        }
                                    },
                                    onLogout = {
                                        showSignOutDialog = true
                                    },
                                )
                            }

                            composable(
                                route = "detail/{titleId}",
                                arguments = listOf(navArgument("titleId") { type = NavType.LongType }),
                            ) { entry ->
                                val titleId = entry.arguments?.getLong("titleId") ?: 0L
                                DetailScreen(
                                    titleId = titleId,
                                    apiClient = container.apiClient,
                                    downloadManager = container.downloadManager,
                                    onBack = { navController.popBackStack() },
                                    onPlayFile = { tid, msgId, resumeMs ->
                                        navController.navigate("player/$tid/$msgId/$resumeMs")
                                    },
                                    onOpenDetail = { nextId ->
                                        navController.navigate("detail/$nextId")
                                    },
                                )
                            }

                            composable(
                                route = "player/{titleId}/{msgId}/{resumeMs}",
                                arguments = listOf(
                                    navArgument("titleId") { type = NavType.LongType },
                                    navArgument("msgId") { type = NavType.IntType },
                                    navArgument("resumeMs") { type = NavType.LongType },
                                ),
                                popExitTransition = {
                                    fadeOut(tween(200)) + scaleOut(targetScale = 0.90f, animationSpec = tween(200))
                                },
                            ) { entry ->
                                val tid = entry.arguments?.getLong("titleId") ?: 0L
                                val msgId = entry.arguments?.getInt("msgId") ?: 0
                                val resumeMs = entry.arguments?.getLong("resumeMs") ?: 0L
                                `in`.hxdev.auroraflix.ui.screens.PlayerScreen(
                                    titleId = tid,
                                    initialMsgId = msgId,
                                    initialResumeMs = resumeMs,
                                    isInPictureInPicture = inPipState,
                                    apiClient = container.apiClient,
                                    userPreferences = container.userPreferences,
                                    downloadManager = container.downloadManager,
                                    dataSourceFactory = container.mediaDataSourceFactory,
                                    onBack = { navController.popBackStack() },
                                )
                            }
                        }
                        }
                    }

                    if (showBottomBar) {
                        AuroraBottomNavBar(
                            currentBaseRoute = currentBaseRoute,
                            activeDownloadCount = activeDownloads,
                            onSelectTab = { tab ->
                                val dest = if (tab == "search") "search?genre=" else tab
                                navController.navigate(dest) {
                                    popUpTo("home") { saveState = true }
                                    launchSingleTop = true
                                    restoreState = true
                                }
                            },
                            modifier = Modifier.align(Alignment.BottomCenter),
                        )
                    }

                    AuroraSplashOverlay(visible = showSplashOverlay)

                    AuroraExitConfirmDialog(
                        visible = showSignOutDialog,
                        eyebrow = "Session",
                        title = "Sign Out of AuroraPlay?",
                        subtitle = "You will return to the sign-in screen. Downloaded offline files stay safely stored on this device.",
                        stayText = "Stay Signed In",
                        confirmText = "Sign Out",
                        onDismiss = { showSignOutDialog = false },
                        onConfirm = {
                            showSignOutDialog = false
                            hasCheckedProfilesOnLaunch = false
                            container.authStorage.clearSession()
                            container.userPreferences.clearActiveProfile()
                            navController.navigate("login") {
                                popUpTo(0) { inclusive = true }
                            }
                        },
                    )

                    AuroraExitConfirmDialog(
                        visible = showAppExitDialog,
                        eyebrow = "AuroraPlay",
                        title = "Exit AuroraPlay?",
                        subtitle = if (activeDownloads > 0) {
                            "$activeDownloads active offline download(s) will pause if you close the app now."
                        } else {
                            "Are you sure you want to close the app?"
                        },
                        stayText = "Stay in App",
                        confirmText = "Exit App",
                        onDismiss = { showAppExitDialog = false },
                        onConfirm = {
                            showAppExitDialog = false
                            finish()
                        },
                    )

                    if (!showSplashOverlay && !currentRoute.startsWith("player/")) {
                        AppUpdateDialog(
                            uiState = updateUi,
                            onStartUpdate = { info -> container.appUpdateManager.startUpdateFlow(info) },
                            onOpenPermissionSettings = { info, apk ->
                                container.appUpdateManager.openInstallPermissionSettings(info, apk)
                            },
                            onCancelDownload = { container.appUpdateManager.cancelDownload() },
                            onDismiss = { snooze -> container.appUpdateManager.dismissDialog(snooze = snooze) },
                        )
                    }
                }
            }
        }
    }

    override fun onPictureInPictureModeChanged(isInPictureInPictureMode: Boolean, newConfig: Configuration) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        inPipState = isInPictureInPictureMode
    }
}
