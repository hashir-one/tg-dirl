package `in`.hxdev.auroraflix.data.download

import android.content.Context
import android.os.Environment
import `in`.hxdev.auroraflix.data.local.UserPreferences
import `in`.hxdev.auroraflix.data.model.CatalogSubtitleDto
import `in`.hxdev.auroraflix.player.ClusterRangeMath
import java.io.File
import java.io.IOException
import java.io.RandomAccessFile
import java.util.BitSet
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.sync.withPermit
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import okhttp3.OkHttpClient
import okhttp3.Request

object RangePartitionMath {
    const val CHUNK_SIZE = 2L * 1024L * 1024L // 2 MiB aligned chunks across cluster bots

    data class ByteRange(
        val index: Int,
        val start: Long,
        val endInclusive: Long,
    )

    fun computeRanges(totalSize: Long, chunkSize: Long = CHUNK_SIZE): List<ByteRange> {
        if (totalSize <= 0L || chunkSize <= 0L) return emptyList()
        val count = ((totalSize + chunkSize - 1L) / chunkSize).toInt()
        val out = ArrayList<ByteRange>(count)
        var offset = 0L
        var idx = 0
        while (offset < totalSize) {
            val end = ClusterRangeMath.computeChunkEnd(offset, totalSize, chunkSize)
            out.add(ByteRange(index = idx, start = offset, endInclusive = end))
            offset = end + 1L
            idx++
        }
        return out
    }
}

@Serializable
data class OfflineSubtitleRecord(
    val language: String,
    val fileName: String,
    val localPath: String,
)

@Serializable
enum class OfflineStatus {
    QUEUED,
    DOWNLOADING,
    PAUSED,
    COMPLETED,
    FAILED,
}

@Serializable
data class OfflineDownloadItem(
    val msgId: Int,
    val titleId: Long,
    val title: String,
    val episodeLabel: String = "",
    val season: Int = 0,
    val episode: Int = 0,
    val qualityLabel: String = "",
    val posterUrl: String = "",
    val fileName: String,
    val downloadUrl: String,
    val totalBytes: Long = 0L,
    val downloadedBytes: Long = 0L,
    val speedBytesPerSec: Long = 0L,
    val status: OfflineStatus = OfflineStatus.QUEUED,
    val localFilePath: String = "",
    val errorMessage: String = "",
    val subtitles: List<OfflineSubtitleRecord> = emptyList(),
    val addedAtMs: Long = System.currentTimeMillis(),
) {
    fun progressFraction(): Float {
        if (status == OfflineStatus.COMPLETED) return 1f
        if (totalBytes <= 0L) return 0f
        return (downloadedBytes.toFloat() / totalBytes.toFloat()).coerceIn(0f, 1f)
    }
}

class OfflineDownloadManager(
    context: Context,
    private val streamClient: OkHttpClient,
    private val userPreferences: UserPreferences,
) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val json = Json {
        ignoreUnknownKeys = true
        prettyPrint = true
    }

    private val rootDir: File = run {
        val base = context.getExternalFilesDir(Environment.DIRECTORY_MOVIES) ?: context.filesDir
        val legacyDir = File(base, "AuroraFlix")
        val primaryDir = File(base, "AuroraPlay")
        val target = if (legacyDir.exists() && !primaryDir.exists()) legacyDir else primaryDir
        target.apply { mkdirs() }
    }
    private val mediaDir: File = File(rootDir, "media").apply { mkdirs() }
    private val subsDir: File = File(rootDir, "subtitles").apply { mkdirs() }
    private val indexFile: File = File(rootDir, "downloads.json")

    private val writeMutex = Mutex()
    private val activeJobs = ConcurrentHashMap<Int, Job>()

    private val _downloads = MutableStateFlow<List<OfflineDownloadItem>>(emptyList())
    val downloads: StateFlow<List<OfflineDownloadItem>> = _downloads.asStateFlow()

    init {
        loadFromDisk()
    }

    fun getCompletedItem(msgId: Int): OfflineDownloadItem? {
        val item = _downloads.value.firstOrNull { it.msgId == msgId && it.status == OfflineStatus.COMPLETED }
            ?: return null
        val f = File(item.localFilePath)
        return if (f.exists() && f.length() > 0L) item else null
    }

    fun enqueueDownload(
        msgId: Int,
        titleId: Long,
        title: String,
        episodeLabel: String,
        season: Int,
        episode: Int,
        qualityLabel: String,
        posterUrl: String,
        fileName: String,
        downloadUrl: String,
        knownSizeBytes: Long,
        subtitles: List<CatalogSubtitleDto> = emptyList(),
    ) {
        val existing = _downloads.value.firstOrNull { it.msgId == msgId }
        if (existing != null && existing.status == OfflineStatus.COMPLETED && File(existing.localFilePath).exists()) {
            return
        }
        val cleanName = fileName.replace(Regex("[^a-zA-Z0-9._\\- ()]"), "_").ifBlank { "video_$msgId.mp4" }
        val targetPath = File(mediaDir, "${msgId}_$cleanName").absolutePath

        val item = OfflineDownloadItem(
            msgId = msgId,
            titleId = titleId,
            title = title,
            episodeLabel = episodeLabel,
            season = season,
            episode = episode,
            qualityLabel = qualityLabel,
            posterUrl = posterUrl,
            fileName = fileName,
            downloadUrl = downloadUrl,
            totalBytes = knownSizeBytes,
            downloadedBytes = existing?.downloadedBytes ?: 0L,
            status = OfflineStatus.QUEUED,
            localFilePath = targetPath,
            subtitles = existing?.subtitles ?: emptyList(),
        )
        updateItem(item)
        startWorker(item, subtitles)
    }

    fun pauseDownload(msgId: Int) {
        activeJobs.remove(msgId)?.cancel()
        val cur = _downloads.value.firstOrNull { it.msgId == msgId } ?: return
        if (cur.status == OfflineStatus.COMPLETED) return
        updateItem(cur.copy(status = OfflineStatus.PAUSED, speedBytesPerSec = 0L))
    }

    fun resumeDownload(msgId: Int, freshDownloadUrl: String? = null) {
        val cur = _downloads.value.firstOrNull { it.msgId == msgId } ?: return
        if (cur.status == OfflineStatus.COMPLETED && File(cur.localFilePath).exists()) return
        val next = if (!freshDownloadUrl.isNullOrBlank()) {
            cur.copy(downloadUrl = freshDownloadUrl, status = OfflineStatus.QUEUED, errorMessage = "")
        } else {
            cur.copy(status = OfflineStatus.QUEUED, errorMessage = "")
        }
        updateItem(next)
        startWorker(next, emptyList())
    }

    fun deleteDownload(msgId: Int) {
        activeJobs.remove(msgId)?.cancel()
        val cur = _downloads.value.firstOrNull { it.msgId == msgId }
        scope.launch {
            if (cur != null) {
                runCatching { File(cur.localFilePath).delete() }
                runCatching { File(cur.localFilePath + ".part").delete() }
                runCatching { File(cur.localFilePath + ".chunks").delete() }
                cur.subtitles.forEach { s -> runCatching { File(s.localPath).delete() } }
            }
            writeMutex.withLock {
                _downloads.value = _downloads.value.filterNot { it.msgId == msgId }
                saveLocked()
            }
        }
    }

    private fun startWorker(initial: OfflineDownloadItem, subtitles: List<CatalogSubtitleDto>) {
        activeJobs.remove(initial.msgId)?.cancel()
        val job = scope.launch {
            val partFile = File(initial.localFilePath + ".part")
            val chunkFile = File(initial.localFilePath + ".chunks")
            val finalFile = File(initial.localFilePath)

            try {
                updateItem(initial.copy(status = OfflineStatus.DOWNLOADING, errorMessage = ""))
                val totalSize = probeContentLength(initial.downloadUrl, initial.totalBytes)
                if (totalSize <= 0L) {
                    throw IOException("Could not determine file size from stream server")
                }

                val savedSubs = downloadSubtitles(initial.msgId, subtitles, initial.subtitles)
                val ranges = RangePartitionMath.computeRanges(totalSize)
                val bitSet = readChunkBitmap(chunkFile, ranges.size)
                val alreadyDoneBytes = ranges.filter { bitSet.get(it.index) }.sumOf { it.endInclusive - it.start + 1L }

                val raf = RandomAccessFile(partFile, "rw")
                raf.use { r -> r.setLength(totalSize) }

                val completedBytes = AtomicLong(alreadyDoneBytes)
                val cancelFlag = AtomicBoolean(false)
                val rafLock = Mutex()
                val bitmapLock = Mutex()
                val workers = userPreferences.current.downloadThreads.coerceIn(2, 8)
                val sem = Semaphore(workers)

                updateItem(
                    initial.copy(
                        totalBytes = totalSize,
                        downloadedBytes = alreadyDoneBytes,
                        status = OfflineStatus.DOWNLOADING,
                        subtitles = savedSubs,
                    )
                )

                val tickerJob = launch {
                    var lastBytes = completedBytes.get()
                    var lastTime = System.currentTimeMillis()
                    while (!cancelFlag.get()) {
                        delay(700L)
                        val nowBytes = completedBytes.get()
                        val now = System.currentTimeMillis()
                        val elapsedMs = (now - lastTime).coerceAtLeast(1L)
                        val speed = ((nowBytes - lastBytes).coerceAtLeast(0L) * 1000L) / elapsedMs
                        lastBytes = nowBytes
                        lastTime = now
                        _downloads.value.firstOrNull { it.msgId == initial.msgId }?.let { cur ->
                            if (cur.status == OfflineStatus.DOWNLOADING) {
                                updateItem(
                                    cur.copy(
                                        totalBytes = totalSize,
                                        downloadedBytes = nowBytes.coerceAtMost(totalSize),
                                        speedBytesPerSec = speed,
                                    ),
                                    persist = false,
                                )
                            }
                        }
                    }
                }

                try {
                    coroutineScope {
                        val pending = ranges.filterNot { bitSet.get(it.index) }
                        pending.map { chunk ->
                            async(Dispatchers.IO) {
                                sem.withPermit {
                                    if (cancelFlag.get()) return@withPermit
                                    val bytes = fetchChunkWithRetry(initial.downloadUrl, chunk.start, chunk.endInclusive)
                                    rafLock.withLock {
                                        RandomAccessFile(partFile, "rw").use { out ->
                                            out.seek(chunk.start)
                                            out.write(bytes)
                                        }
                                    }
                                    completedBytes.addAndGet(bytes.size.toLong())
                                    bitmapLock.withLock {
                                        bitSet.set(chunk.index)
                                        writeChunkBitmap(chunkFile, bitSet)
                                    }
                                }
                            }
                        }.awaitAll()
                    }
                } finally {
                    cancelFlag.set(true)
                    tickerJob.cancel()
                }

                if (finalFile.exists()) finalFile.delete()
                if (!partFile.renameTo(finalFile)) {
                    throw IOException("Failed to finalize downloaded media file")
                }
                chunkFile.delete()

                updateItem(
                    initial.copy(
                        totalBytes = totalSize,
                        downloadedBytes = totalSize,
                        speedBytesPerSec = 0L,
                        status = OfflineStatus.COMPLETED,
                        subtitles = savedSubs,
                        errorMessage = "",
                    )
                )
            } catch (_: CancellationException) {
                val cur = _downloads.value.firstOrNull { it.msgId == initial.msgId }
                if (cur != null && cur.status == OfflineStatus.DOWNLOADING) {
                    updateItem(cur.copy(status = OfflineStatus.PAUSED, speedBytesPerSec = 0L))
                }
            } catch (t: Throwable) {
                val cur = _downloads.value.firstOrNull { it.msgId == initial.msgId } ?: initial
                updateItem(
                    cur.copy(
                        status = OfflineStatus.FAILED,
                        speedBytesPerSec = 0L,
                        errorMessage = t.message ?: "Download failed",
                    )
                )
            } finally {
                activeJobs.remove(initial.msgId)
            }
        }
        activeJobs[initial.msgId] = job
    }

    private fun probeContentLength(url: String, hint: Long): Long {
        if (hint > 0L) return hint
        val req = Request.Builder()
            .url(url)
            .header("Range", "bytes=0-0")
            .get()
            .build()
        streamClient.newCall(req).execute().use { resp ->
            val fromRange = ClusterRangeMath.parseContentRangeTotal(resp.header("Content-Range"))
            if (fromRange > 0L) return fromRange
            val len = resp.header("Content-Length")?.toLongOrNull() ?: -1L
            if (len > 1L) return len
        }
        return -1L
    }

    private fun fetchChunkWithRetry(url: String, start: Long, endInclusive: Long): ByteArray {
        var attempt = 0
        var lastErr: Throwable? = null
        while (attempt < 4) {
            attempt++
            try {
                val req = Request.Builder()
                    .url(url)
                    .header("Range", ClusterRangeMath.buildRangeHeader(start, endInclusive))
                    .get()
                    .build()
                streamClient.newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful && resp.code != 206) {
                        throw IOException("HTTP ${resp.code} on range $start-$endInclusive")
                    }
                    val expected = (endInclusive - start + 1L).toInt()
                    val contentLen = resp.header("Content-Length")?.toLongOrNull() ?: -1L
                    val bodyStream = resp.body?.byteStream() ?: throw IOException("Empty chunk body")
                    val data = ClusterRangeMath.readBoundedSegment(
                        stream = bodyStream,
                        statusCode = resp.code,
                        contentLength = contentLen,
                        maxAllowedBytes = expected,
                        expectPartial = true,
                    )
                    if (data.size != expected && resp.code == 206) {
                        throw IOException("Truncated chunk ${data.size} != $expected")
                    }
                    return data
                }
            } catch (t: Throwable) {
                lastErr = t
                if (attempt < 4) {
                    Thread.sleep(300L * attempt)
                }
            }
        }
        throw lastErr ?: IOException("Range request failed")
    }

    private fun downloadSubtitles(
        msgId: Int,
        subtitles: List<CatalogSubtitleDto>,
        existing: List<OfflineSubtitleRecord>,
    ): List<OfflineSubtitleRecord> {
        if (subtitles.isEmpty()) return existing
        val out = ArrayList<OfflineSubtitleRecord>(subtitles.size)
        subtitles.forEachIndexed { idx, sub ->
            if (sub.streamUrl.isBlank()) return@forEachIndexed
            val clean = sub.fileName.replace(Regex("[^a-zA-Z0-9._\\-]"), "_").ifBlank { "sub_${msgId}_$idx.srt" }
            val dest = File(subsDir, "${msgId}_$clean")
            runCatching {
                val req = Request.Builder().url(sub.streamUrl).get().build()
                streamClient.newCall(req).execute().use { resp ->
                    if (resp.isSuccessful) {
                        val bytes = resp.body?.bytes()
                        if (bytes != null && bytes.isNotEmpty()) {
                            dest.writeBytes(bytes)
                            out.add(OfflineSubtitleRecord(sub.language, sub.fileName, dest.absolutePath))
                        }
                    }
                }
            }
        }
        return if (out.isNotEmpty()) out else existing
    }

    private fun readChunkBitmap(file: File, totalChunks: Int): BitSet {
        if (!file.exists()) return BitSet(totalChunks)
        return runCatching { BitSet.valueOf(file.readBytes()) }.getOrElse { BitSet(totalChunks) }
    }

    private fun writeChunkBitmap(file: File, bs: BitSet) {
        runCatching { file.writeBytes(bs.toByteArray()) }
    }

    private fun updateItem(item: OfflineDownloadItem, persist: Boolean = true) {
        scope.launch {
            if (persist) {
                writeMutex.withLock {
                    replaceInState(item)
                    saveLocked()
                }
            } else {
                replaceInState(item)
            }
        }
    }

    private fun replaceInState(item: OfflineDownloadItem) {
        val current = _downloads.value.toMutableList()
        val idx = current.indexOfFirst { it.msgId == item.msgId }
        if (idx >= 0) {
            current[idx] = item
        } else {
            current.add(0, item)
        }
        _downloads.value = current
    }

    private fun loadFromDisk() {
        if (!indexFile.exists()) return
        runCatching {
            val loaded = json.decodeFromString<List<OfflineDownloadItem>>(indexFile.readText())
            _downloads.value = loaded.map { item ->
                if (item.status == OfflineStatus.DOWNLOADING || item.status == OfflineStatus.QUEUED) {
                    item.copy(status = OfflineStatus.PAUSED, speedBytesPerSec = 0L)
                } else {
                    item
                }
            }
        }
    }

    private fun saveLocked() {
        runCatching {
            val tmp = File(rootDir, "downloads.json.tmp")
            tmp.writeText(json.encodeToString(_downloads.value))
            if (indexFile.exists()) indexFile.delete()
            tmp.renameTo(indexFile)
        }
    }
}
