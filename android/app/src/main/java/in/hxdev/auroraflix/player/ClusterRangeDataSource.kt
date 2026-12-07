package `in`.hxdev.auroraflix.player

import android.net.Uri
import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.PlaybackException
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.BaseDataSource
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSourceException
import androidx.media3.datasource.DataSpec
import java.io.IOException
import java.io.InputStream
import java.util.concurrent.Callable
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.Future
import java.util.concurrent.atomic.AtomicBoolean
import okhttp3.Call
import okhttp3.OkHttpClient
import okhttp3.Request

object ClusterRangeMath {
    const val CHUNK_SIZE_BYTES = 2L * 1024L * 1024L // 2 MiB aligned chunks across 19+ bot workers
    const val PREFETCH_AHEAD_CHUNKS = 3

    fun computeChunkEnd(start: Long, totalSize: Long, maxChunkBytes: Long = CHUNK_SIZE_BYTES): Long {
        val rawEnd = start + maxChunkBytes - 1L
        return if (totalSize > 0L && rawEnd >= totalSize) totalSize - 1L else rawEnd
    }

    fun buildRangeHeader(start: Long, endInclusive: Long?): String =
        if (endInclusive != null && endInclusive >= start) "bytes=$start-$endInclusive" else "bytes=$start-"

    fun parseContentRangeTotal(header: String?): Long {
        if (header.isNullOrBlank()) return -1L
        val slash = header.lastIndexOf('/')
        if (slash < 0 || slash + 1 >= header.length) return -1L
        val totalPart = header.substring(slash + 1).trim()
        if (totalPart == "*") return -1L
        return totalPart.toLongOrNull() ?: -1L
    }
}

/**
 * Multi-connection Media3 DataSource that accelerates large MKV/MP4 playback by striping sequential
 * 2 MiB HTTP Range requests concurrently across oracle.hxdev.in -> 307 files.hxdev.in & wa.hxdev.in workers,
 * while issuing instant single-range requests for small seek/cue probes.
 */
@OptIn(UnstableApi::class)
class ClusterRangeDataSource(
    private val client: OkHttpClient,
    private val executor: ExecutorService,
) : BaseDataSource(/* isNetwork = */ true) {

    class Factory(private val client: OkHttpClient) : DataSource.Factory {
        private val sharedExecutor: ExecutorService = Executors.newCachedThreadPool()
        override fun createDataSource(): DataSource = ClusterRangeDataSource(client, sharedExecutor)
    }

    private var currentUri: Uri? = null
    private var position: Long = 0L
    private var bytesRemaining: Long = C.LENGTH_UNSET.toLong()
    private var totalFileSize: Long = -1L
    private var directMode = false
    private var transferStartedFlag = false

    private var directCall: Call? = null
    private var directStream: InputStream? = null

    private val closedFlag = AtomicBoolean(false)
    private val activeCalls = ConcurrentHashMap.newKeySet<Call>()
    private val chunkFutures = ConcurrentHashMap<Long, Future<ByteArray>>()

    private var activeChunkStart: Long = -1L
    private var activeChunkBytes: ByteArray? = null
    private var activeChunkOffset: Int = 0

    override fun open(dataSpec: DataSpec): Long {
        closedFlag.set(false)
        transferStartedFlag = false
        currentUri = dataSpec.uri
        position = dataSpec.position
        totalFileSize = -1L
        activeChunkStart = -1L
        activeChunkBytes = null
        activeChunkOffset = 0
        directMode = false

        transferInitializing(dataSpec)

        val url = dataSpec.uri.toString()
        val smallBoundedProbe = dataSpec.length != C.LENGTH_UNSET.toLong() &&
            dataSpec.length > 0L &&
            dataSpec.length <= ClusterRangeMath.CHUNK_SIZE_BYTES

        if (smallBoundedProbe) {
            directMode = true
            val end = dataSpec.position + dataSpec.length - 1L
            val req = Request.Builder()
                .url(url)
                .header("Range", ClusterRangeMath.buildRangeHeader(dataSpec.position, end))
                .build()
            val call = client.newCall(req)
            directCall = call
            val resp = call.execute()
            if (resp.code == 416) {
                resp.close()
                throw DataSourceException(PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE)
            }
            if (!resp.isSuccessful) {
                val code = resp.code
                resp.close()
                throw IOException("HTTP $code opening stream segment")
            }
            directStream = resp.body?.byteStream() ?: throw IOException("Empty response body")
            bytesRemaining = dataSpec.length
            transferStarted(dataSpec)
            transferStartedFlag = true
            return bytesRemaining
        }

        // Sequential / large playback: fetch initial 2 MiB window, discover total length, and warm 3 parallel chunks ahead.
        val initEnd = ClusterRangeMath.computeChunkEnd(dataSpec.position, -1L)
        val firstChunk = fetchChunkSync(url, dataSpec.position, initEnd)
        activeChunkStart = dataSpec.position
        activeChunkBytes = firstChunk.bytes
        activeChunkOffset = 0
        totalFileSize = firstChunk.totalSize

        bytesRemaining = if (totalFileSize > 0L) {
            (totalFileSize - dataSpec.position).coerceAtLeast(0L)
        } else {
            C.LENGTH_UNSET.toLong()
        }

        scheduleLookahead(url, dataSpec.position + firstChunk.bytes.size.toLong())
        transferStarted(dataSpec)
        transferStartedFlag = true
        return bytesRemaining
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        if (length == 0) return 0
        if (bytesRemaining == 0L) return C.RESULT_END_OF_INPUT

        if (directMode) {
            val stream = directStream ?: return C.RESULT_END_OF_INPUT
            val readLimit = if (bytesRemaining == C.LENGTH_UNSET.toLong()) length else minOf(length.toLong(), bytesRemaining).toInt()
            if (readLimit <= 0) return C.RESULT_END_OF_INPUT
            val n = stream.read(buffer, offset, readLimit)
            if (n < 0) return C.RESULT_END_OF_INPUT
            if (bytesRemaining != C.LENGTH_UNSET.toLong()) bytesRemaining -= n
            bytesTransferred(n)
            return n
        }

        val currentArr = activeChunkBytes
        if (currentArr == null || activeChunkOffset >= currentArr.size) {
            val nextStart = position
            if (totalFileSize > 0L && nextStart >= totalFileSize) {
                return C.RESULT_END_OF_INPUT
            }
            val url = currentUri?.toString() ?: return C.RESULT_END_OF_INPUT
            val nextBytes = takeOrFetchChunk(url, nextStart) ?: return C.RESULT_END_OF_INPUT
            activeChunkStart = nextStart
            activeChunkBytes = nextBytes
            activeChunkOffset = 0
            scheduleLookahead(url, nextStart + nextBytes.size.toLong())
        }

        val ready = activeChunkBytes ?: return C.RESULT_END_OF_INPUT
        val avail = ready.size - activeChunkOffset
        if (avail <= 0) return C.RESULT_END_OF_INPUT

        val toCopy = minOf(length, avail)
        System.arraycopy(ready, activeChunkOffset, buffer, offset, toCopy)
        activeChunkOffset += toCopy
        position += toCopy
        if (bytesRemaining != C.LENGTH_UNSET.toLong()) {
            bytesRemaining = (bytesRemaining - toCopy).coerceAtLeast(0L)
        }
        bytesTransferred(toCopy)
        return toCopy
    }

    override fun getUri(): Uri? = currentUri

    override fun close() {
        closedFlag.set(true)
        directCall?.cancel()
        directCall = null
        runCatching { directStream?.close() }
        directStream = null

        activeCalls.forEach { it.cancel() }
        activeCalls.clear()
        chunkFutures.values.forEach { it.cancel(true) }
        chunkFutures.clear()

        activeChunkBytes = null
        activeChunkOffset = 0
        currentUri = null
        if (transferStartedFlag) {
            transferStartedFlag = false
            transferEnded()
        }
    }

    private fun scheduleLookahead(url: String, fromOffset: Long) {
        if (closedFlag.get() || totalFileSize <= 0L || fromOffset >= totalFileSize) return
        var cursor = fromOffset
        for (i in 0 until ClusterRangeMath.PREFETCH_AHEAD_CHUNKS) {
            if (cursor >= totalFileSize || closedFlag.get()) break
            val start = cursor
            val end = ClusterRangeMath.computeChunkEnd(start, totalFileSize)
            if (!chunkFutures.containsKey(start)) {
                chunkFutures[start] = executor.submit(Callable {
                    fetchChunkSync(url, start, end).bytes
                })
            }
            cursor = end + 1L
        }
    }

    private fun takeOrFetchChunk(url: String, start: Long): ByteArray? {
        if (closedFlag.get()) return null
        val fut = chunkFutures.remove(start)
        if (fut != null) {
            return try {
                val bytes = fut.get()
                if (bytes.isEmpty()) null else bytes
            } catch (_: Exception) {
                if (closedFlag.get()) null else fetchDirectFallback(url, start)
            }
        }
        val bytes = fetchDirectFallback(url, start)
        return if (bytes.isEmpty()) null else bytes
    }

    private fun fetchDirectFallback(url: String, start: Long): ByteArray {
        val end = ClusterRangeMath.computeChunkEnd(start, totalFileSize)
        return fetchChunkSync(url, start, end).bytes
    }

    private data class FetchedChunk(val bytes: ByteArray, val totalSize: Long)

    private fun fetchChunkSync(url: String, start: Long, endInclusive: Long): FetchedChunk {
        if (closedFlag.get()) throw IOException("DataSource closed")
        val req = Request.Builder()
            .url(url)
            .header("Range", ClusterRangeMath.buildRangeHeader(start, endInclusive))
            .build()
        val call = client.newCall(req)
        activeCalls.add(call)
        try {
            call.execute().use { resp ->
                if (resp.code == 416) {
                    return FetchedChunk(ByteArray(0), totalFileSize)
                }
                if (!resp.isSuccessful) {
                    throw IOException("HTTP ${resp.code} fetching chunk $start-$endInclusive")
                }
                val parsedTotal = ClusterRangeMath.parseContentRangeTotal(resp.header("Content-Range"))
                val lenHeader = resp.header("Content-Length")?.toLongOrNull() ?: -1L
                val knownTotal = when {
                    parsedTotal > 0L -> parsedTotal
                    resp.code == 200 && start == 0L && lenHeader > 0L -> lenHeader
                    else -> totalFileSize
                }
                val bytes = resp.body?.bytes() ?: ByteArray(0)
                return FetchedChunk(bytes, knownTotal)
            }
        } finally {
            activeCalls.remove(call)
        }
    }
}
