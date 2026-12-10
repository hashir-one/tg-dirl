package `in`.hxdev.auroraflix.data.update

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import androidx.core.content.FileProvider
import `in`.hxdev.auroraflix.BuildConfig
import `in`.hxdev.auroraflix.data.local.UserPreferences
import `in`.hxdev.auroraflix.data.model.AppInfoResponse
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.net.URI
import java.net.URLEncoder
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import kotlin.coroutines.cancellation.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.Request

object AppUpdateMath {
    private val selfHostedApkPaths = setOf(
        "/download/auroraplay.apk",
        "/download/auroraflix.apk",
        "/download/app",
        "/app/auroraplay.apk",
        "/app/auroraflix.apk",
    )

    fun parseVersionSegments(raw: String): List<Int>? {
        val cleaned = raw.trim().trimStart('v', 'V').substringBefore('+').substringBefore('-')
        if (cleaned.isEmpty()) return null
        val parts = cleaned.split('.')
        val out = ArrayList<Int>(parts.size)
        var anyDigit = false
        for (part in parts) {
            val digits = part.trim().takeWhile { it.isDigit() }
            if (digits.isEmpty()) {
                out.add(0)
            } else {
                anyDigit = true
                out.add(digits.toIntOrNull() ?: Int.MAX_VALUE)
            }
        }
        return if (anyDigit) out else null
    }

    fun compareAppVersions(remote: String, local: String): Int {
        val r = parseVersionSegments(remote) ?: return 0
        val l = parseVersionSegments(local) ?: return 0
        val count = maxOf(r.size, l.size)
        for (i in 0 until count) {
            val rv = r.getOrElse(i) { 0 }
            val lv = l.getOrElse(i) { 0 }
            if (rv != lv) return rv.compareTo(lv)
        }
        return 0
    }

    fun resolveApkDownloadUrl(serverBaseUrl: String, reportedUrl: String, remoteVersion: String): String {
        val cleanBase = serverBaseUrl.trim().trimEnd('/')
        val cleanReported = reportedUrl.trim()
        val resolved = when {
            cleanReported.isEmpty() -> {
                if (cleanBase.isEmpty()) return "" else "$cleanBase/download/auroraplay.apk"
            }
            cleanReported.startsWith("/") -> {
                if (cleanBase.isEmpty()) cleanReported else "$cleanBase$cleanReported"
            }
            cleanBase.isNotEmpty() -> {
                val path = runCatching { URI(cleanReported).path.orEmpty() }.getOrDefault("")
                if (path.lowercase() in selfHostedApkPaths) {
                    val preferredPath = if (path.equals("/download/auroraflix.apk", ignoreCase = true)) {
                        "/download/auroraplay.apk"
                    } else {
                        path
                    }
                    "$cleanBase$preferredPath"
                } else {
                    cleanReported
                }
            }
            else -> cleanReported
        }
        val cleanVer = remoteVersion.trim()
        if (cleanVer.isEmpty()) return resolved
        val sep = if ('?' in resolved) '&' else '?'
        return "$resolved${sep}v=${URLEncoder.encode(cleanVer, "UTF-8")}"
    }

    fun sanitizeVersionFileTag(version: String): String {
        val safe = version.trim().replace(Regex("[^A-Za-z0-9._-]"), "_")
        return safe.ifBlank { "latest" }
    }

    fun computeSha256Hex(file: File): String {
        val digest = MessageDigest.getInstance("SHA-256")
        val buf = ByteArray(65_536)
        file.inputStream().use { input ->
            while (true) {
                val read = input.read(buf)
                if (read <= 0) break
                digest.update(buf, 0, read)
            }
        }
        return digest.digest().joinToString("") { "%02x".format(it) }
    }

    fun isApkArchive(file: File): Boolean {
        if (!file.isFile || file.length() < 4L) return false
        return runCatching {
            file.inputStream().use { input ->
                val b0 = input.read()
                val b1 = input.read()
                b0 == 'P'.code && b1 == 'K'.code
            }
        }.getOrDefault(false)
    }

    fun verifyFileIntegrity(file: File, expectedSha256: String, expectedSize: Long): Boolean {
        if (!file.isFile || file.length() <= 0L) return false
        if (expectedSize > 0L && file.length() != expectedSize) return false
        val cleanHash = expectedSha256.trim().lowercase()
        if (cleanHash.isNotEmpty()) {
            val actual = runCatching { computeSha256Hex(file) }.getOrNull() ?: return false
            if (!actual.equals(cleanHash, ignoreCase = true)) return false
        }
        return true
    }
}

sealed class AppUpdateState {
    data object Idle : AppUpdateState()
    data object Checking : AppUpdateState()
    data class UpToDate(val currentVersion: String) : AppUpdateState()
    data class Available(
        val info: AppInfoResponse,
        val downloadedFile: File? = null,
    ) : AppUpdateState()
    data class Downloading(
        val info: AppInfoResponse,
        val downloadedBytes: Long,
        val totalBytes: Long,
    ) : AppUpdateState()
    data class PermissionRequired(
        val info: AppInfoResponse,
        val apkFile: File,
    ) : AppUpdateState()
    data class Error(
        val info: AppInfoResponse?,
        val message: String,
    ) : AppUpdateState()
}

data class AppUpdateUiState(
    val status: AppUpdateState = AppUpdateState.Idle,
    val dialogVisible: Boolean = false,
    val latestKnownInfo: AppInfoResponse? = null,
)

class AppUpdateManager(
    private val appContext: Context,
    private val apiClient: AuroraApiClient,
    private val userPreferences: UserPreferences,
) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    private val _uiState = MutableStateFlow(AppUpdateUiState())
    val uiState: StateFlow<AppUpdateUiState> = _uiState.asStateFlow()

    private val downloadHttpClient = apiClient.apiClient.newBuilder()
        .readTimeout(45, TimeUnit.SECONDS)
        .callTimeout(10, TimeUnit.MINUTES)
        .build()

    @Volatile
    private var downloadJob: Job? = null

    @Volatile
    private var autoCheckedThisSession = false

    private val updatesDir: File
        get() = File(appContext.cacheDir, "updates").apply { mkdirs() }

    suspend fun checkForUpdate(force: Boolean = false): Result<AppUpdateState> = withContext(Dispatchers.IO) {
        if (!force && autoCheckedThisSession) {
            return@withContext Result.success(_uiState.value.status)
        }
        if (!force) {
            autoCheckedThisSession = true
        } else {
            val currentStatus = _uiState.value.status
            if (currentStatus is AppUpdateState.Downloading) {
                _uiState.update { it.copy(dialogVisible = true) }
                return@withContext Result.success(currentStatus)
            }
            _uiState.update { it.copy(status = AppUpdateState.Checking) }
        }

        pruneStaleUpdates(BuildConfig.VERSION_NAME)

        val res = apiClient.getAppInfo()
        val info = res.getOrElse { err ->
            val msg = err.message ?: "Unable to check updates"
            if (force) {
                _uiState.update { prev ->
                    prev.copy(
                        status = AppUpdateState.Error(prev.latestKnownInfo, msg),
                    )
                }
            }
            return@withContext Result.failure(err)
        }

        val remoteVersion = info.appVersion.trim()
        val resolvedUrl = AppUpdateMath.resolveApkDownloadUrl(
            serverBaseUrl = apiClient.activeServerUrl(),
            reportedUrl = info.apkDownloadUrl,
            remoteVersion = remoteVersion,
        )
        val hasNewerVersion = info.ok &&
            remoteVersion.isNotEmpty() &&
            resolvedUrl.isNotEmpty() &&
            AppUpdateMath.compareAppVersions(remoteVersion, BuildConfig.VERSION_NAME) > 0

        if (!hasNewerVersion) {
            val upToDate = AppUpdateState.UpToDate(BuildConfig.VERSION_NAME)
            _uiState.value = AppUpdateUiState(
                status = upToDate,
                dialogVisible = false,
                latestKnownInfo = info,
            )
            return@withContext Result.success(upToDate)
        }

        if (force) {
            userPreferences.clearSnoozedUpdate()
        }
        val cachedFile = findVerifiedCachedApk(info)
        val nextStatus = AppUpdateState.Available(info = info, downloadedFile = cachedFile)
        val showNow = force || !isVersionSnoozed(remoteVersion)
        _uiState.value = AppUpdateUiState(
            status = nextStatus,
            dialogVisible = showNow,
            latestKnownInfo = info,
        )
        return@withContext Result.success(nextStatus)
    }

    fun openUpdatePrompt() {
        val current = _uiState.value
        if (current.status is AppUpdateState.Downloading ||
            current.status is AppUpdateState.PermissionRequired ||
            current.status is AppUpdateState.Available
        ) {
            _uiState.update { it.copy(dialogVisible = true) }
            return
        }
        val info = current.latestKnownInfo ?: return
        if (AppUpdateMath.compareAppVersions(info.appVersion, BuildConfig.VERSION_NAME) > 0) {
            val cached = findVerifiedCachedApk(info)
            _uiState.update {
                it.copy(
                    status = AppUpdateState.Available(info, cached),
                    dialogVisible = true,
                )
            }
        }
    }

    fun dismissDialog(snooze: Boolean = true) {
        val current = _uiState.value
        if (current.status is AppUpdateState.Downloading) {
            _uiState.update { it.copy(dialogVisible = false) }
            return
        }
        if (snooze) {
            val ver = when (val st = current.status) {
                is AppUpdateState.Available -> st.info.appVersion
                is AppUpdateState.PermissionRequired -> st.info.appVersion
                is AppUpdateState.Error -> st.info?.appVersion.orEmpty()
                else -> current.latestKnownInfo?.appVersion.orEmpty()
            }
            if (ver.isNotBlank()) {
                userPreferences.snoozeUpdateVersion(ver)
            }
        }
        _uiState.update { it.copy(dialogVisible = false) }
    }

    fun cancelDownload() {
        downloadJob?.cancel()
        downloadJob = null
        cleanupPartialFiles()
        val info = (_uiState.value.status as? AppUpdateState.Downloading)?.info
            ?: _uiState.value.latestKnownInfo
        _uiState.update {
            it.copy(
                status = if (info != null) AppUpdateState.Available(info, null) else AppUpdateState.Idle,
                dialogVisible = false,
            )
        }
    }

    fun startUpdateFlow(info: AppInfoResponse) {
        if (downloadJob?.isActive == true) {
            _uiState.update { it.copy(dialogVisible = true) }
            return
        }
        val verifiedCached = findVerifiedCachedApk(info)
        if (verifiedCached != null) {
            launchInstallerOrRequestPermission(info, verifiedCached)
            return
        }
        downloadJob = scope.launch {
            downloadVerifyAndInstall(info)
        }
    }

    fun openInstallPermissionSettings(info: AppInfoResponse, apkFile: File) {
        val intent = Intent(
            Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
            Uri.parse("package:${appContext.packageName}"),
        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        try {
            appContext.startActivity(intent)
        } catch (_: ActivityNotFoundException) {
            _uiState.update {
                it.copy(
                    status = AppUpdateState.Error(info, "Open Android Settings -> Install unknown apps for AuroraPlay to continue."),
                    dialogVisible = true,
                )
            }
        }
    }

    fun onHostResumed() {
        val st = _uiState.value.status as? AppUpdateState.PermissionRequired ?: return
        if (appContext.packageManager.canRequestPackageInstalls()) {
            launchInstallerOrRequestPermission(st.info, st.apkFile)
        }
    }

    private suspend fun downloadVerifyAndInstall(info: AppInfoResponse) {
        val dlUrl = AppUpdateMath.resolveApkDownloadUrl(
            serverBaseUrl = apiClient.activeServerUrl(),
            reportedUrl = info.apkDownloadUrl,
            remoteVersion = info.appVersion,
        )
        if (dlUrl.isEmpty()) {
            _uiState.update {
                it.copy(
                    status = AppUpdateState.Error(info, "No APK download URL available from server."),
                    dialogVisible = true,
                )
            }
            return
        }

        val dir = updatesDir
        val tag = AppUpdateMath.sanitizeVersionFileTag(info.appVersion)
        val partFile = File(dir, "AuroraPlay-v$tag.apk.part")
        val finalFile = File(dir, "AuroraPlay-v$tag.apk")
        partFile.delete()

        val initialTotal = info.apkSize.coerceAtLeast(0L)
        _uiState.update {
            it.copy(
                status = AppUpdateState.Downloading(info, 0L, initialTotal),
                dialogVisible = true,
            )
        }

        try {
            val req = Request.Builder()
                .url(dlUrl)
                .header("Cache-Control", "no-cache")
                .get()
                .build()

            downloadHttpClient.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) {
                    throw IOException("Download failed (HTTP ${resp.code})")
                }
                val body = resp.body ?: throw IOException("Empty APK download response")
                val reportedLen = body.contentLength()
                val totalBytes = when {
                    reportedLen > 0L -> reportedLen
                    initialTotal > 0L -> initialTotal
                    else -> 0L
                }

                val digest = MessageDigest.getInstance("SHA-256")
                val buf = ByteArray(65_536)
                var downloaded = 0L
                var lastEmitMs = 0L

                body.byteStream().use { input ->
                    FileOutputStream(partFile).use { output ->
                        while (true) {
                            currentCoroutineContext().ensureActive()
                            val n = input.read(buf)
                            if (n <= 0) break
                            output.write(buf, 0, n)
                            digest.update(buf, 0, n)
                            downloaded += n

                            val now = System.currentTimeMillis()
                            if (now - lastEmitMs >= 120L) {
                                lastEmitMs = now
                                _uiState.update { prev ->
                                    prev.copy(
                                        status = AppUpdateState.Downloading(info, downloaded, totalBytes),
                                    )
                                }
                            }
                        }
                        output.fd.sync()
                    }
                }

                _uiState.update { prev ->
                    prev.copy(status = AppUpdateState.Downloading(info, downloaded, maxOf(totalBytes, downloaded)))
                }

                if (!AppUpdateMath.isApkArchive(partFile)) {
                    throw IOException("Downloaded file is not a valid Android APK package")
                }
                if (info.apkSize > 0L && partFile.length() != info.apkSize) {
                    throw IOException("Incomplete APK download (${partFile.length()} of ${info.apkSize} bytes)")
                }
                val actualHash = digest.digest().joinToString("") { "%02x".format(it) }
                val expectedHash = info.apkSha256.trim().lowercase()
                if (expectedHash.isNotEmpty() && !actualHash.equals(expectedHash, ignoreCase = true)) {
                    throw IOException("APK checksum verification failed")
                }

                if (finalFile.exists()) {
                    finalFile.delete()
                }
                if (!partFile.renameTo(finalFile)) {
                    partFile.copyTo(finalFile, overwrite = true)
                    partFile.delete()
                }
            }

            launchInstallerOrRequestPermission(info, finalFile)
        } catch (ce: CancellationException) {
            partFile.delete()
            throw ce
        } catch (t: Throwable) {
            partFile.delete()
            _uiState.update {
                it.copy(
                    status = AppUpdateState.Error(info, t.message ?: "Update download failed"),
                    dialogVisible = true,
                )
            }
        }
    }

    fun launchInstallerOrRequestPermission(info: AppInfoResponse, apkFile: File) {
        if (!apkFile.isFile || !AppUpdateMath.isApkArchive(apkFile)) {
            _uiState.update {
                it.copy(
                    status = AppUpdateState.Error(info, "Update APK missing or invalid"),
                    dialogVisible = true,
                )
            }
            return
        }

        if (!appContext.packageManager.canRequestPackageInstalls()) {
            _uiState.update {
                it.copy(
                    status = AppUpdateState.PermissionRequired(info, apkFile),
                    dialogVisible = true,
                )
            }
            return
        }

        _uiState.update {
            it.copy(
                status = AppUpdateState.Available(info, apkFile),
                dialogVisible = true,
            )
        }

        runCatching {
            val contentUri = FileProvider.getUriForFile(
                appContext,
                "${appContext.packageName}.fileprovider",
                apkFile,
            )
            val installIntent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(contentUri, "application/vnd.android.package-archive")
                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            appContext.startActivity(installIntent)
        }.onFailure { err ->
            _uiState.update {
                it.copy(
                    status = AppUpdateState.Error(info, err.message ?: "Unable to launch package installer"),
                    dialogVisible = true,
                )
            }
        }
    }

    private fun isVersionSnoozed(remoteVersion: String): Boolean {
        val prefs = userPreferences.current
        if (!prefs.dismissedUpdateVersion.equals(remoteVersion, ignoreCase = true)) {
            return false
        }
        val elapsed = System.currentTimeMillis() - prefs.dismissedUpdateAtMs
        return elapsed in 0L until SNOOZE_DURATION_MS
    }

    private fun findVerifiedCachedApk(info: AppInfoResponse): File? {
        val tag = AppUpdateMath.sanitizeVersionFileTag(info.appVersion)
        val candidate = File(updatesDir, "AuroraPlay-v$tag.apk")
        if (!candidate.isFile) return null
        if (!AppUpdateMath.isApkArchive(candidate)) {
            candidate.delete()
            return null
        }
        if (!AppUpdateMath.verifyFileIntegrity(candidate, info.apkSha256, info.apkSize)) {
            candidate.delete()
            return null
        }
        return candidate
    }

    private fun pruneStaleUpdates(installedVersion: String) {
        val files = updatesDir.listFiles() ?: return
        for (f in files) {
            if (f.name.endsWith(".part")) {
                f.delete()
                continue
            }
            val verMatch = Regex("^AuroraPlay-v(.+)\\.apk$").find(f.name)
            val fileVer = verMatch?.groupValues?.getOrNull(1)
            if (fileVer == null || AppUpdateMath.compareAppVersions(fileVer, installedVersion) <= 0) {
                f.delete()
            }
        }
    }

    private fun cleanupPartialFiles() {
        updatesDir.listFiles()?.forEach { file ->
            if (file.name.endsWith(".part")) {
                file.delete()
            }
        }
    }

    companion object {
        private const val SNOOZE_DURATION_MS = 24L * 60L * 60L * 1000L
    }
}
