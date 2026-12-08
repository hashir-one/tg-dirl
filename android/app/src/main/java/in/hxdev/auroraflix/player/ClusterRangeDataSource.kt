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
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.InterruptedIOException
import java.net.SocketTimeoutException
import java.util.concurrent.Callable
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.Future
import java.util.concurrent.Semaphore
import java.util.concurrent.atomic.AtomicBoolean
import okhttp3.Call
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response

object ClusterRangeMath {
    const val CHUNK_SIZE_BYTES = 1L * 1024L * 1024L // 1 MiB aligned with Telegram MTProto blocks
    const val PROBE_FAST_BYTES = 512L * 1024L       // 512 KiB initial/probe threshold routed locally on oracle (~0.3s)
    const val PREFETCH_AHEAD_CHUNKS = 1

    fun computeChunkEnd(start: Long, totalSize: Long, maxChunkBytes: Long = CHUNK_SIZE_BYTES): Long {
        val rawEnd = start + maxChunkBytes - 1L
        return if (totalSize > 0L && rawEnd >= totalSize) totalSize - 1L else rawEnd
    }

    fun computeInitialProgressiveEnd(start: Long, totalSize: Long): Long {
        val alignedEnd = ((start / CHUNK_SIZE_BYTES) + 1L) * CHUNK_SIZE_BYTES - 1L
        val cappedEnd = minOf(alignedEnd, start + PROBE_FAST_BYTES - 1L)
        return if (totalSize > 0L && cappedEnd >= totalSize) totalSize - 1L else cappedEnd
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

    fun canonicalUrlKey(url: String): String {
        val parsed = url.toHttpUrlOrNull() ?: return url.substringBefore('?')
        return "${parsed.scheme}://${parsed.host}:${parsed.port}${parsed.encodedPath}"
    }

    fun withLocalOriginParam(url: String): String {
        val parsed = url.toHttpUrlOrNull() ?: return if (url.contains('?')) "$url&local=1" else "$url?local=1"
        if (parsed.queryParameter("local") == "1") return url
        return parsed.newBuilder().addQueryParameter("local", "1").build().toString()
    }

    fun isSubtitleUrl(url: String): Boolean {
        val path = url.substringBefore('?').lowercase()
        return path.endsWith(".srt") || path.endsWith(".vtt") || path.endsWith(".ass") || path.endsWith(".ssa")
    }

    fun isRetryableHttpCode(code: Int): Boolean =
        code == 403 || code == 408 || code == 429 || code == 500 || code == 502 || code == 503 || code == 504

    fun readBoundedSegment(
        stream: InputStream,
        statusCode: Int,
        contentLength: Long,
        maxAllowedBytes: Int,
        expectPartial: Boolean = true,
    ): ByteArray {
        require(maxAllowedBytes > 0) { "maxAllowedBytes must be positive" }
        if (expectPartial && statusCode != 206) {
            if (contentLength <= 0L || contentLength > maxAllowedBytes.toLong()) {
                throw IOException("Expected HTTP 206 partial content, got HTTP $statusCode (Content-Length=$contentLength)")
            }
        }
        if (contentLength > maxAllowedBytes.toLong()) {
            throw IOException("Segment Content-Length $contentLength exceeds limit $maxAllowedBytes")
        }
        stream.use { input ->
            if (contentLength > 0L) {
                val targetLen = contentLength.toInt()
                val buf = ByteArray(targetLen)
                var total = 0
                while (total < targetLen) {
                    val read = input.read(buf, total, targetLen - total)
                    if (read < 0) break
                    total += read
                }
                return if (total == targetLen) buf else buf.copyOf(total)
            }
            val out = ByteArrayOutputStream(minOf(maxAllowedBytes, 65_536))
            val scratch = ByteArray(16 * 1024)
            var total = 0
            while (true) {
                val read = input.read(scratch)
                if (read < 0) break
                total += read
                if (total > maxAllowedBytes) {
                    throw IOException("Range response exceeded max segment bytes ($maxAllowedBytes)")
                }
                out.write(scratch, 0, read)
            }
            return out.toByteArray()
        }
    }
}

class ByteBoundedChunkCache(private val maxBytes: Int) {
    private val map = LinkedHashMap<String, ByteArray>(32, 0.75f, true)
    private var totalBytes: Long = 0L

    @Synchronized
    fun get(key: String): ByteArray? = map[key]

    @Synchronized
    fun put(key: String, value: ByteArray) {
        if (value.isEmpty() || value.size > maxBytes) return
        map.remove(key)?.let { prev -> totalBytes -= prev.size }
        map[key] = value
        totalBytes += value.size
        val it = map.entries.iterator()
        while (totalBytes > maxBytes && it.hasNext()) {
            val eldest = it.next()
            totalBytes -= eldest.value.size
            it.remove()
        }
    }

    @Synchronized
    fun currentBytes(): Long = totalBytes

    @Synchronized
    fun clear() {
        map.clear()
        totalBytes = 0L
    }
}

/**
 * Progressive streaming Media3 DataSource with shared 24 MiB bounded chunk cache, 1 MiB
 * cluster lookahead across worker nodes, zero full-chunk blocking on open(), and automatic
 * retry + origin (`?local=1`) failover when any remote worker throttles or fails.
 */
@OptIn(UnstableApi::class)
class ClusterRangeDataSource(
    private val client: OkHttpClient,
    private val factory: Factory,
) : BaseDataSource(/* isNetwork = */ true) {

    class Factory(private val client: OkHttpClient) : DataSource.Factory {
        internal val sharedExecutor: ExecutorService = Executors.newFixedThreadPool(3)
        internal val inflightGate = Semaphore(3)
        internal val chunkCache = ByteBoundedChunkCache(8 * 1024 * 1024)
        internal val knownLengths = ConcurrentHashMap<String, Long>()
        internal val originFallbackUntilMs = ConcurrentHashMap<String, Long>()

        override fun createDataSource(): DataSource = ClusterRangeDataSource(client, this)

        fun clearCache() {
            chunkCache.clear()
        }

        fun shouldPreferLocalOrigin(canonicalKey: String): Boolean {
            val until = originFallbackUntilMs[canonicalKey] ?: return false
            if (System.currentTimeMillis() < until) return true
            originFallbackUntilMs.remove(canonicalKey, until)
            return false
        }

        fun markWorkerDegraded(canonicalKey: String) {
            originFallbackUntilMs[canonicalKey] = System.currentTimeMillis() + 45_000L
        }
    }

    private data class ChunkSegment(
        val bytes: ByteArray,
        val totalSize: Long,
    )

    private var currentUri: Uri? = null
    private var canonicalKey: String = ""
    private var position: Long = 0L
    private var bytesRemaining: Long = C.LENGTH_UNSET.toLong()
    private var totalFileSize: Long = -1L
    private var transferStartedFlag = false

    private var directCall: Call? = null
    private var directResp: Response? = null
    private var directStream: InputStream? = null
    private var directRemaining: Long = 0L
    private var streamingOnlyMode = false

    private val closedFlag = AtomicBoolean(false)
    private val activeCalls = ConcurrentHashMap.newKeySet<Call>()
    private val chunkFutures = ConcurrentHashMap<Long, Future<ChunkSegment>>()

    private var activeChunkBytes: ByteArray? = null
    private var activeChunkOffset: Int = 0

    override fun open(dataSpec: DataSpec): Long {
        closedFlag.set(false)
        transferStartedFlag = false
        currentUri = dataSpec.uri
        val url = dataSpec.uri.toString()
        canonicalKey = ClusterRangeMath.canonicalUrlKey(url)
        position = dataSpec.position
        totalFileSize = factory.knownLengths[canonicalKey] ?: -1L
        activeChunkBytes = null
        activeChunkOffset = 0
        directRemaining = 0L
        streamingOnlyMode = false

        transferInitializing(dataSpec)

        val isSub = ClusterRangeMath.isSubtitleUrl(url)
        val isSmallBoundedProbe = dataSpec.length != C.LENGTH_UNSET.toLong() &&
            dataSpec.length > 0L &&
            dataSpec.length <= ClusterRangeMath.PROBE_FAST_BYTES

        // 1. Subtitles or bounded small header/seek probes: check cache first, otherwise stream directly without lookahead.
        if (isSub || isSmallBoundedProbe) {
            if (isSmallBoundedProbe && tryBindCachedRange(position, dataSpec.length)) {
                bytesRemaining = dataSpec.length
                transferStarted(dataSpec)
                transferStartedFlag = true
                return bytesRemaining
            }

            streamingOnlyMode = true
            val reqEnd = if (dataSpec.length != C.LENGTH_UNSET.toLong() && dataSpec.length > 0L) {
                position + dataSpec.length - 1L
            } else {
                null
            }
            val resp = executeWithRetryAndFallback(url, position, reqEnd, trackAsDirect = true)
            if (resp.code == 416) {
                resp.close()
                throw DataSourceException(PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE)
            }
            val parsedTotal = parseAndStoreTotal(resp, position)
            if (parsedTotal > 0L) totalFileSize = parsedTotal

            val bodyLen = resp.header("Content-Length")?.toLongOrNull() ?: C.LENGTH_UNSET.toLong()
            directResp = resp
            directStream = resp.body?.byteStream() ?: run {
                resp.close()
                throw IOException("Empty stream body")
            }
            bytesRemaining = if (dataSpec.length != C.LENGTH_UNSET.toLong()) {
                dataSpec.length
            } else if (totalFileSize > 0L) {
                (totalFileSize - position).coerceAtLeast(0L)
            } else {
                bodyLen
            }
            directRemaining = bytesRemaining
            transferStarted(dataSpec)
            transferStartedFlag = true
            return bytesRemaining
        }

        // 2. Large / sequential playback: check aligned 1 MiB chunk cache first for instant seek/probe hits!
        val alignedStart = (position / ClusterRangeMath.CHUNK_SIZE_BYTES) * ClusterRangeMath.CHUNK_SIZE_BYTES
        val cached = getCachedChunk(alignedStart)
        if (cached != null) {
            val offsetInChunk = (position - alignedStart).toInt()
            if (offsetInChunk in 0 until cached.size) {
                activeChunkBytes = cached
                activeChunkOffset = offsetInChunk
                val nextChunkStart = alignedStart + cached.size.toLong()
                bytesRemaining = computeRemaining(position)
                scheduleLookahead(url, nextChunkStart)
                transferStarted(dataSpec)
                transferStartedFlag = true
                return bytesRemaining
            }
        }

        // 3. Cache miss: open immediate progressive stream capped to <= 512 KiB (fast local origin route ~0.3s)
        // so ExoPlayer reads headers/frames at TTFB without blocking for a full 1-2 MiB chunk in RAM!
        val progEnd = ClusterRangeMath.computeInitialProgressiveEnd(position, totalFileSize)
        val resp = executeWithRetryAndFallback(url, position, progEnd, trackAsDirect = true)
        if (resp.code == 416) {
            resp.close()
            throw DataSourceException(PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE)
        }
        val parsedTotal = parseAndStoreTotal(resp, position)
        if (parsedTotal > 0L) totalFileSize = parsedTotal

        val segLen = resp.header("Content-Length")?.toLongOrNull()
            ?: ((if (totalFileSize > 0L) minOf(progEnd, totalFileSize - 1L) else progEnd) - position + 1L)

        directResp = resp
        directStream = resp.body?.byteStream() ?: run {
            resp.close()
            throw IOException("Empty initial stream body")
        }
        directRemaining = segLen.coerceAtLeast(0L)
        bytesRemaining = computeRemaining(position)

        // Pre-warm subsequent segments in parallel up to aligned 1 MiB boundaries!
        val nextStart = position + directRemaining
        scheduleLookahead(url, nextStart)

        transferStarted(dataSpec)
        transferStartedFlag = true
        return bytesRemaining
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        if (length == 0) return 0
        if (bytesRemaining == 0L) return C.RESULT_END_OF_INPUT

        // Read from active progressive initial stream if still open
        val stream = directStream
        if (stream != null) {
            val limit = if (directRemaining == C.LENGTH_UNSET.toLong()) {
                length
            } else {
                minOf(length.toLong(), directRemaining).toInt()
            }
            if (limit > 0) {
                val n = stream.read(buffer, offset, limit)
                if (n > 0) {
                    position += n
                    if (directRemaining != C.LENGTH_UNSET.toLong()) {
                        directRemaining = (directRemaining - n).coerceAtLeast(0L)
                    }
                    if (bytesRemaining != C.LENGTH_UNSET.toLong()) {
                        bytesRemaining = (bytesRemaining - n).coerceAtLeast(0L)
                    }
                    bytesTransferred(n)
                    return n
                }
            }
            closeDirectStream()
            if (streamingOnlyMode || bytesRemaining == 0L) {
                return C.RESULT_END_OF_INPUT
            }
        }

        val currentArr = activeChunkBytes
        if (currentArr == null || activeChunkOffset >= currentArr.size) {
            val nextStart = position
            if (totalFileSize > 0L && nextStart >= totalFileSize) {
                return C.RESULT_END_OF_INPUT
            }
            val url = currentUri?.toString() ?: return C.RESULT_END_OF_INPUT
            val nextBytes = takeOrFetchChunk(url, nextStart) ?: return C.RESULT_END_OF_INPUT
            activeChunkBytes = nextBytes
            activeChunkOffset = 0
            scheduleLookahead(url, nextStart + nextBytes.size.toLong())
        }

        val ready = activeChunkBytes ?: return C.RESULT_END_OF_INPUT
        val avail = ready.size - activeChunkOffset
        if (avail <= 0) return C.RESULT_END_OF_INPUT

        val maxAllowed = if (bytesRemaining == C.LENGTH_UNSET.toLong()) {
            avail
        } else {
            minOf(avail.toLong(), bytesRemaining).toInt()
        }
        if (maxAllowed <= 0) return C.RESULT_END_OF_INPUT
        val toCopy = minOf(length, maxAllowed)
        System.arraycopy(ready, activeChunkOffset, buffer, offset, toCopy)
        activeChunkOffset += toCopy
        position += toCopy
        if (bytesRemaining != C.LENGTH_UNSET.toLong()) {
            bytesRemaining = (bytesRemaining - toCopy).coerceAtLeast(0L)
        }
        bytesTransferred(toCopy)
        if (activeChunkOffset >= ready.size) {
            activeChunkBytes = null
            activeChunkOffset = 0
        }
        return toCopy
    }

    override fun getUri(): Uri? = currentUri

    override fun close() {
        closedFlag.set(true)
        closeDirectStream()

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

    private fun closeDirectStream() {
        directCall?.cancel()
        directCall = null
        runCatching { directStream?.close() }
        directStream = null
        runCatching { directResp?.close() }
        directResp = null
        directRemaining = 0L
    }

    private fun computeRemaining(pos: Long): Long =
        if (totalFileSize > 0L) (totalFileSize - pos).coerceAtLeast(0L) else C.LENGTH_UNSET.toLong()

    private fun parseAndStoreTotal(resp: Response, startPos: Long): Long {
        val parsedTotal = ClusterRangeMath.parseContentRangeTotal(resp.header("Content-Range"))
        val lenHeader = resp.header("Content-Length")?.toLongOrNull() ?: -1L
        val known = when {
            parsedTotal > 0L -> parsedTotal
            resp.code == 200 && startPos == 0L && lenHeader > 0L -> lenHeader
            else -> totalFileSize
        }
        if (known > 0L && canonicalKey.isNotEmpty()) {
            factory.knownLengths[canonicalKey] = known
        }
        return known
    }

    private fun chunkCacheKey(chunkStart: Long): String = "$canonicalKey@$chunkStart"

    private fun getCachedChunk(chunkStart: Long): ByteArray? {
        if (canonicalKey.isEmpty()) return null
        return factory.chunkCache.get(chunkCacheKey(chunkStart))
    }

    private fun putCachedChunk(chunkStart: Long, bytes: ByteArray) {
        if (canonicalKey.isEmpty() || bytes.isEmpty()) return
        // Only cache full/final aligned 1 MiB segments to preserve consistent aligned lookups.
        val isAligned = (chunkStart % ClusterRangeMath.CHUNK_SIZE_BYTES) == 0L
        val isExpectedLen = bytes.size.toLong() == ClusterRangeMath.CHUNK_SIZE_BYTES ||
            (totalFileSize > 0L && chunkStart + bytes.size == totalFileSize)
        if (isAligned && isExpectedLen) {
            factory.chunkCache.put(chunkCacheKey(chunkStart), bytes)
        }
    }

    private fun tryBindCachedRange(start: Long, wantedLength: Long): Boolean {
        val alignedStart = (start / ClusterRangeMath.CHUNK_SIZE_BYTES) * ClusterRangeMath.CHUNK_SIZE_BYTES
        val cached = getCachedChunk(alignedStart) ?: return false
        val offset = (start - alignedStart).toInt()
        if (offset < 0 || offset + wantedLength > cached.size) return false
        activeChunkBytes = cached
        activeChunkOffset = offset
        return true
    }

    private fun nextSegmentEnd(start: Long): Long {
        val alignedBoundaryEnd = ((start / ClusterRangeMath.CHUNK_SIZE_BYTES) + 1L) * ClusterRangeMath.CHUNK_SIZE_BYTES - 1L
        return if (totalFileSize > 0L && alignedBoundaryEnd >= totalFileSize) {
            totalFileSize - 1L
        } else {
            alignedBoundaryEnd
        }
    }

    private fun scheduleLookahead(url: String, fromOffset: Long) {
        if (closedFlag.get()) return
        if (totalFileSize > 0L && fromOffset >= totalFileSize) return

        var cursor = fromOffset
        for (i in 0 until ClusterRangeMath.PREFETCH_AHEAD_CHUNKS) {
            if (closedFlag.get()) break
            if (totalFileSize > 0L && cursor >= totalFileSize) break

            val start = cursor
            val end = nextSegmentEnd(start)
            val alignedCheck = if ((start % ClusterRangeMath.CHUNK_SIZE_BYTES) == 0L) getCachedChunk(start) else null
            if (alignedCheck == null && !chunkFutures.containsKey(start)) {
                chunkFutures[start] = factory.sharedExecutor.submit(Callable {
                    fetchSegmentWithGate(url, start, end)
                })
            }
            cursor = end + 1L
        }
    }

    private fun takeOrFetchChunk(url: String, start: Long): ByteArray? {
        if (closedFlag.get()) return null
        if ((start % ClusterRangeMath.CHUNK_SIZE_BYTES) == 0L) {
            getCachedChunk(start)?.let { return it }
        }
        val fut = chunkFutures.remove(start)
        if (fut != null) {
            return try {
                val seg = fut.get()
                if (seg.totalSize > 0L) totalFileSize = seg.totalSize
                if (seg.bytes.isEmpty()) null else seg.bytes
            } catch (_: Exception) {
                if (closedFlag.get()) null else fetchFallbackSegment(url, start)
            }
        }
        return fetchFallbackSegment(url, start)
    }

    private fun fetchFallbackSegment(url: String, start: Long): ByteArray? {
        val end = nextSegmentEnd(start)
        val seg = fetchChunkSync(url, start, end)
        if (seg.totalSize > 0L) totalFileSize = seg.totalSize
        return if (seg.bytes.isEmpty()) null else seg.bytes
    }

    private fun fetchSegmentWithGate(url: String, start: Long, endInclusive: Long): ChunkSegment {
        factory.inflightGate.acquire()
        return try {
            fetchChunkSync(url, start, endInclusive)
        } finally {
            factory.inflightGate.release()
        }
    }

    private fun fetchChunkSync(url: String, start: Long, endInclusive: Long): ChunkSegment {
        if ((start % ClusterRangeMath.CHUNK_SIZE_BYTES) == 0L) {
            getCachedChunk(start)?.let { cached ->
                return ChunkSegment(cached, totalFileSize)
            }
        }
        val resp = executeWithRetryAndFallback(url, start, endInclusive, trackAsDirect = false)
        resp.use { r ->
            if (r.code == 416) {
                return ChunkSegment(ByteArray(0), totalFileSize)
            }
            val knownTotal = parseAndStoreTotal(r, start)
            val bodyStream = r.body?.byteStream() ?: return ChunkSegment(ByteArray(0), knownTotal)
            val maxBytes = (endInclusive - start + 1L).coerceAtMost(ClusterRangeMath.CHUNK_SIZE_BYTES).toInt().coerceAtLeast(1)
            val contentLen = r.header("Content-Length")?.toLongOrNull() ?: -1L
            val bytes = ClusterRangeMath.readBoundedSegment(
                stream = bodyStream,
                statusCode = r.code,
                contentLength = contentLen,
                maxAllowedBytes = maxBytes,
                expectPartial = true,
            )
            putCachedChunk(start, bytes)
            return ChunkSegment(bytes, knownTotal)
        }
    }

    private fun executeWithRetryAndFallback(
        baseUrl: String,
        start: Long,
        endInclusive: Long?,
        trackAsDirect: Boolean,
    ): Response {
        var lastError: IOException? = null
        var forceLocal = factory.shouldPreferLocalOrigin(canonicalKey)

        for (attempt in 0 until 3) {
            if (closedFlag.get()) throw InterruptedIOException("DataSource closed")
            val targetUrl = if (forceLocal) ClusterRangeMath.withLocalOriginParam(baseUrl) else baseUrl
            val req = Request.Builder()
                .url(targetUrl)
                .header("Range", ClusterRangeMath.buildRangeHeader(start, endInclusive))
                .build()
            val call = client.newCall(req)
            if (trackAsDirect) {
                directCall = call
            } else {
                activeCalls.add(call)
            }

            try {
                val resp = call.execute()
                if (resp.isSuccessful || resp.code == 416) {
                    return resp
                }
                val code = resp.code
                val redirectedAway = resp.priorResponse != null
                resp.close()

                if (ClusterRangeMath.isRetryableHttpCode(code) && attempt < 2) {
                    if (redirectedAway || code == 403 || code == 429 || code == 502 || code == 503) {
                        forceLocal = true
                        factory.markWorkerDegraded(canonicalKey)
                    }
                    backoffSleep(attempt)
                    continue
                }
                throw IOException("HTTP $code opening stream segment")
            } catch (io: IOException) {
                if (closedFlag.get() || call.isCanceled()) throw io
                lastError = io
                if (attempt < 2 && (io is SocketTimeoutException || !forceLocal)) {
                    forceLocal = true
                    factory.markWorkerDegraded(canonicalKey)
                    backoffSleep(attempt)
                    continue
                }
                throw io
            } finally {
                if (!trackAsDirect) {
                    activeCalls.remove(call)
                }
            }
        }
        throw lastError ?: IOException("Failed opening stream segment after retries")
    }

    private fun backoffSleep(attempt: Int) {
        val ms = if (attempt == 0) 150L else 400L
        try {
            Thread.sleep(ms)
        } catch (ie: InterruptedException) {
            Thread.currentThread().interrupt()
            throw InterruptedIOException("Interrupted during retry backoff")
        }
    }
}
