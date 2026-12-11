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
import java.util.concurrent.CountDownLatch
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.Future
import java.util.concurrent.Semaphore
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import okhttp3.Call
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response

object ClusterRangeMath {
    const val CHUNK_SIZE_BYTES = 1L * 1024L * 1024L     // 1 MiB aligned MTProto block boundary
    const val STREAM_CHUNK_BYTES = 2L * 1024L * 1024L   // 2 MiB sequential HTTP range size (~4x faster worker throughput)
    const val PROBE_FAST_BYTES = 512L * 1024L           // 512 KiB fast initial/probe read routed locally on origin
    const val PREFETCH_AHEAD_CHUNKS = 3                 // 3 x 2 MiB = 6 MiB active multi-stream pipeline
    const val HEDGE_DELAY_MS = 1_800L                   // Soft deadline before hedging slow worker chunks
    const val TIER1_SOLO_HEDGE_DELAY_MS = 3_400L        // Patient deadline when a single Tier-1 VPS serves long-haul DCs

    fun hedgeDelayMs(isTier1Origin: Boolean, tier1Count: Int): Long =
        if (isTier1Origin && tier1Count <= 1) TIER1_SOLO_HEDGE_DELAY_MS else HEDGE_DELAY_MS

    fun computeChunkEnd(start: Long, totalSize: Long, maxChunkBytes: Long = CHUNK_SIZE_BYTES): Long {
        val rawEnd = start + maxChunkBytes - 1L
        return if (totalSize > 0L && rawEnd >= totalSize) totalSize - 1L else rawEnd
    }

    fun computeAlignedSegmentEnd(start: Long, totalSize: Long, alignBytes: Long = STREAM_CHUNK_BYTES): Long {
        val alignedEnd = ((start / alignBytes) + 1L) * alignBytes - 1L
        return if (totalSize > 0L && alignedEnd >= totalSize) totalSize - 1L else alignedEnd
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

    fun extractOrigin(url: String): String? {
        val parsed = url.toHttpUrlOrNull() ?: return null
        val isDefaultPort = (parsed.scheme == "https" && parsed.port == 443) ||
            (parsed.scheme == "http" && parsed.port == 80)
        return if (isDefaultPort) {
            "${parsed.scheme}://${parsed.host}"
        } else {
            "${parsed.scheme}://${parsed.host}:${parsed.port}"
        }
    }

    fun withLocalOriginParam(url: String): String {
        val parsed = url.toHttpUrlOrNull() ?: return if (url.contains('?')) "$url&local=1" else "$url?local=1"
        if (parsed.queryParameter("local") == "1") return url
        return parsed.newBuilder().addQueryParameter("local", "1").build().toString()
    }

    fun rewriteUrlOrigin(baseUrl: String, targetOrigin: String, forceLocalOriginParam: Boolean): String {
        val base = baseUrl.toHttpUrlOrNull() ?: return baseUrl
        val target = targetOrigin.trim().removeSuffix("/").toHttpUrlOrNull() ?: return baseUrl
        val builder = base.newBuilder()
            .scheme(target.scheme)
            .host(target.host)
            .port(target.port)
        builder.removeAllQueryParameters("local")
        if (forceLocalOriginParam) {
            builder.addQueryParameter("local", "1")
        }
        return builder.build().toString()
    }

    fun parseMirrorHeader(header: String?): List<String> {
        if (header.isNullOrBlank()) return emptyList()
        return header.split(',')
            .mapNotNull { extractOrigin(it.trim()) }
            .distinct()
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

/**
 * Rolling EWMA throughput + inflight-aware host selector with Tier-1 priority
 * (dedicated AuroraPlay app stream nodes) and automatic Tier-2 overflow failover.
 */
class MirrorHostSelector {
    data class HostStats(
        val origin: String,
        var ewmaBps: Double = 2_600_000.0,
        var inflight: Int = 0,
        var degradedUntilMs: Long = 0L,
        var consecutiveFailures: Int = 0,
        var consecutiveHedgeLosses: Int = 0,
    )

    private val tier1Order = LinkedHashSet<String>()
    private val overflowOrder = LinkedHashSet<String>()
    private val stats = HashMap<String, HostStats>()

    @Synchronized
    fun setMirrors(origins: List<String>) {
        setTieredMirrors(tier1Origins = emptyList(), overflowOrigins = origins)
    }

    @Synchronized
    fun setTieredMirrors(tier1Origins: List<String>, overflowOrigins: List<String>) {
        tier1Order.clear()
        overflowOrder.clear()
        for (raw in tier1Origins) {
            val clean = ClusterRangeMath.extractOrigin(raw) ?: continue
            tier1Order.add(clean)
            stats.getOrPut(clean) { HostStats(clean, ewmaBps = 3_400_000.0) }
        }
        for (raw in overflowOrigins) {
            val clean = ClusterRangeMath.extractOrigin(raw) ?: continue
            if (clean in tier1Order) continue
            overflowOrder.add(clean)
            stats.getOrPut(clean) { HostStats(clean, ewmaBps = 2_600_000.0) }
        }
    }

    @Synchronized
    fun snapshotTier1Origins(): Set<String> = tier1Order.toSet()

    @Synchronized
    fun isTier1Origin(origin: String?): Boolean = origin != null && origin in tier1Order

    @Synchronized
    fun tier1Count(): Int = tier1Order.size

    @Synchronized
    fun addDiscoveredMirror(origin: String?) {
        val clean = origin?.let(ClusterRangeMath::extractOrigin) ?: return
        if (clean in tier1Order || clean in overflowOrder) return
        overflowOrder.add(clean)
        stats.getOrPut(clean) { HostStats(clean, ewmaBps = 2_600_000.0) }
    }

    @Synchronized
    fun snapshotOrigins(primaryOrigin: String?): List<String> {
        val ordered = LinkedHashSet<String>(tier1Order)
        ordered.addAll(overflowOrder)
        if (!primaryOrigin.isNullOrBlank()) {
            ordered.add(primaryOrigin)
        }
        return ordered.toList()
    }

    @Synchronized
    fun hasAlternateHost(primaryOrigin: String?, currentOrigin: String?): Boolean {
        val all = snapshotOrigins(primaryOrigin)
        return all.any { it != currentOrigin }
    }

    @Synchronized
    fun acquireBestOrigin(
        primaryOrigin: String?,
        nowMs: Long,
        excludeOrigins: Set<String> = emptySet(),
    ): String? {
        val all = snapshotOrigins(primaryOrigin)
        if (all.isEmpty()) return null

        val nonExcluded = all.filterNot { it in excludeOrigins }.ifEmpty { all }
        val healthyTier1 = tier1Order.filter { origin ->
            origin !in excludeOrigins && (stats[origin]?.let { nowMs >= it.degradedUntilMs } ?: true)
        }
        val healthyTier2 = overflowOrder.filter { origin ->
            origin !in excludeOrigins && (stats[origin]?.let { nowMs >= it.degradedUntilMs } ?: true)
        }

        val candidatePool = when {
            healthyTier1.isNotEmpty() -> healthyTier1
            healthyTier2.isNotEmpty() -> healthyTier2
            else -> nonExcluded.filter { origin ->
                stats[origin]?.let { nowMs >= it.degradedUntilMs } ?: true
            }.ifEmpty { nonExcluded }
        }

        val chosen = candidatePool.maxByOrNull { origin ->
            val defaultBps = when {
                origin in tier1Order -> 3_400_000.0
                origin == primaryOrigin -> 1_900_000.0
                else -> 2_600_000.0
            }
            val st = stats.getOrPut(origin) { HostStats(origin, ewmaBps = defaultBps) }
            val penalty = if (nowMs < st.degradedUntilMs) 0.15 else 1.0
            (st.ewmaBps * penalty) / (1.0 + st.inflight.toDouble())
        } ?: nonExcluded.first()

        val selectedStats = stats.getOrPut(chosen) { HostStats(chosen) }
        selectedStats.inflight++
        return chosen
    }

    @Synchronized
    fun releaseInflight(origin: String?) {
        val key = origin ?: return
        val st = stats[key] ?: return
        if (st.inflight > 0) {
            st.inflight--
        }
    }

    @Synchronized
    fun recordSuccess(origin: String?, bytes: Long, elapsedMs: Long, nowMs: Long) {
        val key = origin ?: return
        val st = stats.getOrPut(key) { HostStats(key) }
        val safeMs = elapsedMs.coerceAtLeast(25L)
        val measuredBps = ((bytes.coerceAtLeast(1L) * 1000.0) / safeMs.toDouble())
            .coerceIn(64_000.0, 40_000_000.0)
        st.ewmaBps = (st.ewmaBps * 0.60) + (measuredBps * 0.40)
        st.consecutiveFailures = 0
        st.consecutiveHedgeLosses = 0
        if (nowMs >= st.degradedUntilMs || elapsedMs < 2_500L) {
            st.degradedUntilMs = 0L
        }
    }

    @Synchronized
    fun recordHedgeLoss(origin: String?, nowMs: Long) {
        val key = origin ?: return
        if (key !in tier1Order) {
            recordDegraded(key, 45_000L, nowMs)
            return
        }
        val st = stats.getOrPut(key) { HostStats(key, ewmaBps = 3_400_000.0) }
        st.consecutiveHedgeLosses++
        st.ewmaBps = (st.ewmaBps * 0.65).coerceAtLeast(250_000.0)
        if (st.consecutiveHedgeLosses >= 2) {
            st.degradedUntilMs = maxOf(st.degradedUntilMs, nowMs + 30_000L)
        }
    }

    @Synchronized
    fun recordDegraded(origin: String?, cooldownMs: Long, nowMs: Long) {
        val key = origin ?: return
        val st = stats.getOrPut(key) { HostStats(key) }
        st.ewmaBps = (st.ewmaBps * 0.30).coerceAtLeast(50_000.0)
        st.consecutiveFailures++
        st.degradedUntilMs = maxOf(st.degradedUntilMs, nowMs + cooldownMs)
    }

    @Synchronized
    fun currentStats(origin: String): HostStats? = stats[origin]?.copy()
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
 * Progressive streaming Media3 DataSource with direct worker mirror EWMA load balancing,
 * 2 MiB 3x parallel sliding-window prefetching, 512 KiB instant startup probes, 12 MiB
 * bounded chunk cache, and 1.8s hedged anti-stall racing across worker nodes.
 */
@OptIn(UnstableApi::class)
class ClusterRangeDataSource(
    private val client: OkHttpClient,
    private val factory: Factory,
) : BaseDataSource(/* isNetwork = */ true) {

    class Factory(private val client: OkHttpClient) : DataSource.Factory {
        internal val sharedExecutor: ExecutorService = Executors.newFixedThreadPool(6)
        internal val hedgeExecutor: ExecutorService = Executors.newCachedThreadPool()
        internal val inflightGate = Semaphore(6)
        internal val chunkCache = ByteBoundedChunkCache(12 * 1024 * 1024)
        internal val knownLengths = ConcurrentHashMap<String, Long>()
        internal val mirrorSelector = MirrorHostSelector()

        override fun createDataSource(): DataSource = ClusterRangeDataSource(client, this)

        fun setMirrorOrigins(origins: List<String>) {
            mirrorSelector.setMirrors(origins)
        }

        fun setTieredOrigins(tier1: List<String>, overflow: List<String>) {
            mirrorSelector.setTieredMirrors(tier1, overflow)
        }

        fun clearCache() {
            chunkCache.clear()
        }
    }

    private data class ChunkSegment(
        val bytes: ByteArray,
        val totalSize: Long,
        val servedOrigin: String? = null,
    )

    private data class PrefetchHandle(
        val endInclusive: Long,
        val targetOrigin: String?,
        val future: Future<ChunkSegment>,
    )

    private var currentUri: Uri? = null
    private var canonicalKey: String = ""
    private var primaryOrigin: String? = null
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
    private val chunkFutures = ConcurrentHashMap<Long, PrefetchHandle>()

    private var activeChunkBytes: ByteArray? = null
    private var activeChunkOffset: Int = 0

    override fun open(dataSpec: DataSpec): Long {
        closedFlag.set(false)
        transferStartedFlag = false
        currentUri = dataSpec.uri
        val url = dataSpec.uri.toString()
        canonicalKey = ClusterRangeMath.canonicalUrlKey(url)
        primaryOrigin = ClusterRangeMath.extractOrigin(url)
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

        // 1. Subtitles or bounded header/seek probes: check cache first, otherwise stream directly.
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
            val resp = executeProbeDirect(url, position, reqEnd)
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

        // 2. Large / sequential playback: check aligned 2 MiB (or 1 MiB) cache first for instant hits.
        findCachedSegmentForPos(position)?.let { (chunkStart, cached) ->
            val offsetInChunk = (position - chunkStart).toInt()
            if (offsetInChunk in 0 until cached.size) {
                activeChunkBytes = cached
                activeChunkOffset = offsetInChunk
                val nextChunkStart = chunkStart + cached.size.toLong()
                bytesRemaining = computeRemaining(position)
                scheduleLookahead(url, nextChunkStart)
                transferStarted(dataSpec)
                transferStartedFlag = true
                return bytesRemaining
            }
        }

        // 3. Cache miss: open immediate progressive stream capped to <= 512 KiB (fast local route)
        // so ExoPlayer starts headers/frames immediately while parallel 2 MiB lookahead fills behind it.
        val progEnd = ClusterRangeMath.computeInitialProgressiveEnd(position, totalFileSize)
        val resp = executeProbeDirect(url, position, progEnd)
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

        // Pre-warm next 3 x 2 MiB segments in parallel across healthy worker nodes!
        val nextStart = position + directRemaining
        scheduleLookahead(url, nextStart)

        transferStarted(dataSpec)
        transferStartedFlag = true
        return bytesRemaining
    }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
        if (length == 0) return 0
        if (bytesRemaining == 0L) return C.RESULT_END_OF_INPUT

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
            val nextBytes = takeOrHedgeChunk(url, nextStart) ?: return C.RESULT_END_OF_INPUT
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
        chunkFutures.values.forEach { it.future.cancel(true) }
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
        ingestMirrorsFromResponse(resp)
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

    private fun ingestMirrorsFromResponse(resp: Response) {
        val tier1Hdr = ClusterRangeMath.parseMirrorHeader(resp.header("X-Aurora-Tier1-Mirrors").orEmpty())
        val overflowHdr = ClusterRangeMath.parseMirrorHeader(resp.header("X-Aurora-Overflow-Mirrors").orEmpty())
        val legacyHdr = ClusterRangeMath.parseMirrorHeader(resp.header("X-Aurora-Mirrors").orEmpty())
        when {
            tier1Hdr.isNotEmpty() || overflowHdr.isNotEmpty() -> {
                val overflow = if (overflowHdr.isNotEmpty()) overflowHdr else legacyHdr.filterNot { it in tier1Hdr }
                factory.mirrorSelector.setTieredMirrors(tier1Hdr, overflow)
            }
            legacyHdr.isNotEmpty() -> {
                val knownTier1 = factory.mirrorSelector.snapshotTier1Origins()
                val preservedTier1 = legacyHdr.filter { it in knownTier1 }
                val rest = legacyHdr.filterNot { it in knownTier1 }
                if (preservedTier1.isNotEmpty()) {
                    factory.mirrorSelector.setTieredMirrors(preservedTier1, rest)
                } else {
                    factory.mirrorSelector.setMirrors(legacyHdr)
                }
            }
        }
        if (resp.priorResponse != null) {
            factory.mirrorSelector.addDiscoveredMirror(ClusterRangeMath.extractOrigin(resp.request.url.toString()))
        }
    }

    private fun chunkCacheKey(chunkStart: Long): String = "$canonicalKey@$chunkStart"

    private fun getCachedChunk(chunkStart: Long): ByteArray? {
        if (canonicalKey.isEmpty()) return null
        return factory.chunkCache.get(chunkCacheKey(chunkStart))
    }

    private fun findCachedSegmentForPos(pos: Long): Pair<Long, ByteArray>? {
        val start2M = (pos / ClusterRangeMath.STREAM_CHUNK_BYTES) * ClusterRangeMath.STREAM_CHUNK_BYTES
        getCachedChunk(start2M)?.let { arr ->
            if (pos < start2M + arr.size) return start2M to arr
        }
        val start1M = (pos / ClusterRangeMath.CHUNK_SIZE_BYTES) * ClusterRangeMath.CHUNK_SIZE_BYTES
        getCachedChunk(start1M)?.let { arr ->
            if (pos < start1M + arr.size) return start1M to arr
        }
        return null
    }

    private fun putCachedChunk(chunkStart: Long, bytes: ByteArray) {
        if (canonicalKey.isEmpty() || bytes.isEmpty()) return
        val aligned2M = (chunkStart % ClusterRangeMath.STREAM_CHUNK_BYTES) == 0L
        val aligned1M = (chunkStart % ClusterRangeMath.CHUNK_SIZE_BYTES) == 0L
        val isFull2M = aligned2M && bytes.size.toLong() == ClusterRangeMath.STREAM_CHUNK_BYTES
        val isFull1M = aligned1M && bytes.size.toLong() == ClusterRangeMath.CHUNK_SIZE_BYTES
        val isEofTail = (aligned2M || aligned1M) && totalFileSize > 0L && chunkStart + bytes.size == totalFileSize
        if (isFull2M || isFull1M || isEofTail) {
            factory.chunkCache.put(chunkCacheKey(chunkStart), bytes)
        }
    }

    private fun tryBindCachedRange(start: Long, wantedLength: Long): Boolean {
        val (chunkStart, cached) = findCachedSegmentForPos(start) ?: return false
        val offset = (start - chunkStart).toInt()
        if (offset < 0 || offset + wantedLength > cached.size) return false
        activeChunkBytes = cached
        activeChunkOffset = offset
        return true
    }

    private fun nextSegmentEnd(start: Long): Long =
        ClusterRangeMath.computeAlignedSegmentEnd(start, totalFileSize, ClusterRangeMath.STREAM_CHUNK_BYTES)

    private fun scheduleLookahead(url: String, fromOffset: Long) {
        if (closedFlag.get()) return
        if (totalFileSize > 0L && fromOffset >= totalFileSize) return

        var cursor = fromOffset
        for (i in 0 until ClusterRangeMath.PREFETCH_AHEAD_CHUNKS) {
            if (closedFlag.get()) break
            if (totalFileSize > 0L && cursor >= totalFileSize) break

            val start = cursor
            val end = nextSegmentEnd(start)
            val alreadyCached = if ((start % ClusterRangeMath.STREAM_CHUNK_BYTES) == 0L) {
                getCachedChunk(start) != null
            } else {
                false
            }
            if (!alreadyCached && !chunkFutures.containsKey(start)) {
                val selectedOrigin = factory.mirrorSelector.acquireBestOrigin(
                    primaryOrigin = primaryOrigin,
                    nowMs = System.currentTimeMillis(),
                )
                val fut = factory.sharedExecutor.submit(Callable {
                    fetchSegmentOnOrigin(url, start, end, selectedOrigin)
                })
                chunkFutures[start] = PrefetchHandle(
                    endInclusive = end,
                    targetOrigin = selectedOrigin,
                    future = fut,
                )
            }
            cursor = end + 1L
        }
    }

    private fun takeOrHedgeChunk(url: String, start: Long): ByteArray? {
        if (closedFlag.get()) return null
        findCachedSegmentForPos(start)?.let { (chunkStart, cached) ->
            if (chunkStart == start) return cached
        }
        val handle = chunkFutures.remove(start)
        if (handle != null) {
            return awaitOrHedgeSegment(url, start, handle)
        }
        val end = nextSegmentEnd(start)
        val origin = factory.mirrorSelector.acquireBestOrigin(primaryOrigin, System.currentTimeMillis())
        val fut = factory.sharedExecutor.submit(Callable {
            fetchSegmentOnOrigin(url, start, end, origin)
        })
        return awaitOrHedgeSegment(url, start, PrefetchHandle(end, origin, fut))
    }

    private fun awaitOrHedgeSegment(url: String, start: Long, primary: PrefetchHandle): ByteArray? {
        // Patient soft deadline on solo Tier-1 node avoids premature overflow to Tier-2 on long-haul DCs.
        val hedgeDelayMs = ClusterRangeMath.hedgeDelayMs(
            isTier1Origin = factory.mirrorSelector.isTier1Origin(primary.targetOrigin),
            tier1Count = factory.mirrorSelector.tier1Count(),
        )
        try {
            val seg = primary.future.get(hedgeDelayMs, TimeUnit.MILLISECONDS)
            if (seg.totalSize > 0L) totalFileSize = seg.totalSize
            return if (seg.bytes.isEmpty()) null else seg.bytes
        } catch (_: TimeoutException) {
            if (closedFlag.get()) {
                primary.future.cancel(true)
                return null
            }
        } catch (_: Exception) {
            if (closedFlag.get()) return null
            return fetchFallbackSegment(url, start, excludeOrigin = primary.targetOrigin)
        }

        // Slow/stalled primary: if an alternate mirror/origin is available, race both concurrently!
        val primaryOriginKey = primary.targetOrigin
        if (!factory.mirrorSelector.hasAlternateHost(primaryOrigin, primaryOriginKey)) {
            return try {
                val seg = primary.future.get()
                if (seg.totalSize > 0L) totalFileSize = seg.totalSize
                if (seg.bytes.isEmpty()) null else seg.bytes
            } catch (_: Exception) {
                if (closedFlag.get()) null else fetchFallbackSegment(url, start, excludeOrigin = null)
            }
        }

        val altOrigin = factory.mirrorSelector.acquireBestOrigin(
            primaryOrigin = primaryOrigin,
            nowMs = System.currentTimeMillis(),
            excludeOrigins = setOfNotNull(primaryOriginKey),
        )
        val hedgeFuture = factory.hedgeExecutor.submit(Callable {
            fetchSegmentOnOrigin(url, start, primary.endInclusive, altOrigin)
        })

        val winner = AtomicReference<ChunkSegment?>(null)
        val winnerIsHedge = AtomicBoolean(false)
        val latch = CountDownLatch(1)
        val remainingWatchers = AtomicInteger(2)

        fun watch(fut: Future<ChunkSegment>, isHedge: Boolean) {
            factory.hedgeExecutor.execute {
                try {
                    val seg = fut.get()
                    if (seg.bytes.isNotEmpty() || (totalFileSize > 0L && start >= totalFileSize)) {
                        if (winner.compareAndSet(null, seg)) {
                            winnerIsHedge.set(isHedge)
                            latch.countDown()
                        }
                    }
                } catch (_: Exception) {
                    // Waiter may still succeed on the competing branch.
                } finally {
                    if (remainingWatchers.decrementAndGet() == 0) {
                        latch.countDown()
                    }
                }
            }
        }

        watch(primary.future, isHedge = false)
        watch(hedgeFuture, isHedge = true)

        latch.await(18L, TimeUnit.SECONDS)
        val result = winner.get()
        if (result != null) {
            if (winnerIsHedge.get()) {
                primary.future.cancel(true)
                factory.mirrorSelector.recordHedgeLoss(primaryOriginKey, System.currentTimeMillis())
            } else {
                hedgeFuture.cancel(true)
            }
            if (result.totalSize > 0L) totalFileSize = result.totalSize
            return if (result.bytes.isEmpty()) null else result.bytes
        }

        primary.future.cancel(true)
        hedgeFuture.cancel(true)
        return if (closedFlag.get()) null else fetchFallbackSegment(url, start, excludeOrigin = primaryOriginKey)
    }

    private fun fetchFallbackSegment(url: String, start: Long, excludeOrigin: String?): ByteArray? {
        val end = nextSegmentEnd(start)
        val origin = factory.mirrorSelector.acquireBestOrigin(
            primaryOrigin = primaryOrigin,
            nowMs = System.currentTimeMillis(),
            excludeOrigins = setOfNotNull(excludeOrigin),
        )
        val seg = fetchSegmentOnOrigin(url, start, end, origin)
        if (seg.totalSize > 0L) totalFileSize = seg.totalSize
        return if (seg.bytes.isEmpty()) null else seg.bytes
    }

    private fun fetchSegmentOnOrigin(
        url: String,
        start: Long,
        endInclusive: Long,
        preAcquiredOrigin: String?,
    ): ChunkSegment {
        var currentOrigin = preAcquiredOrigin
        var mustReleasePreAcquired = preAcquiredOrigin != null

        try {
            factory.inflightGate.acquire()
            return try {
                if ((start % ClusterRangeMath.STREAM_CHUNK_BYTES) == 0L) {
                    getCachedChunk(start)?.let { cached ->
                        return ChunkSegment(cached, totalFileSize, currentOrigin)
                    }
                }
                val seg = fetchChunkWithFailover(url, start, endInclusive, currentOrigin)
                if (mustReleasePreAcquired) {
                    factory.mirrorSelector.releaseInflight(currentOrigin)
                    mustReleasePreAcquired = false
                }
                seg
            } finally {
                factory.inflightGate.release()
            }
        } finally {
            if (mustReleasePreAcquired) {
                factory.mirrorSelector.releaseInflight(currentOrigin)
            }
        }
    }

    private fun executeProbeDirect(baseUrl: String, start: Long, endInclusive: Long?): Response {
        var lastError: IOException? = null
        for (attempt in 0 until 3) {
            if (closedFlag.get()) throw InterruptedIOException("DataSource closed")
            val targetUrl = if (attempt == 0) baseUrl else ClusterRangeMath.withLocalOriginParam(baseUrl)
            val req = Request.Builder()
                .url(targetUrl)
                .header("Range", ClusterRangeMath.buildRangeHeader(start, endInclusive))
                .build()
            val call = client.newCall(req)
            directCall = call
            try {
                val resp = call.execute()
                if (resp.isSuccessful || resp.code == 416) {
                    ingestMirrorsFromResponse(resp)
                    return resp
                }
                val code = resp.code
                resp.close()
                if (ClusterRangeMath.isRetryableHttpCode(code) && attempt < 2) {
                    backoffSleep(attempt)
                    continue
                }
                throw IOException("HTTP $code opening probe segment")
            } catch (io: IOException) {
                if (closedFlag.get() || call.isCanceled()) throw io
                lastError = io
                if (attempt < 2) {
                    backoffSleep(attempt)
                    continue
                }
                throw io
            }
        }
        throw lastError ?: IOException("Failed opening probe segment")
    }

    private fun fetchChunkWithFailover(
        baseUrl: String,
        start: Long,
        endInclusive: Long,
        initialOrigin: String?,
    ): ChunkSegment {
        var lastError: IOException? = null
        val failedOrigins = LinkedHashSet<String>()
        var originToUse = initialOrigin
        var ownsInflight = false

        for (attempt in 0 until 3) {
            if (closedFlag.get()) throw InterruptedIOException("DataSource closed")
            if (attempt > 0) {
                originToUse = factory.mirrorSelector.acquireBestOrigin(
                    primaryOrigin = primaryOrigin,
                    nowMs = System.currentTimeMillis(),
                    excludeOrigins = failedOrigins,
                )
                ownsInflight = originToUse != null
            }

            val forceLocal = originToUse != null && originToUse == primaryOrigin
            val targetUrl = if (originToUse != null) {
                ClusterRangeMath.rewriteUrlOrigin(baseUrl, originToUse, forceLocalOriginParam = forceLocal)
            } else {
                ClusterRangeMath.withLocalOriginParam(baseUrl)
            }

            val tStart = System.currentTimeMillis()
            val req = Request.Builder()
                .url(targetUrl)
                .header("Range", ClusterRangeMath.buildRangeHeader(start, endInclusive))
                .build()
            val call = client.newCall(req)
            activeCalls.add(call)

            try {
                val r = call.execute()
                try {
                    ingestMirrorsFromResponse(r)
                    if (r.code == 416) {
                        return ChunkSegment(ByteArray(0), totalFileSize, originToUse)
                    }
                    if (!r.isSuccessful) {
                        val code = r.code
                        if (originToUse != null) {
                            failedOrigins.add(originToUse)
                            factory.mirrorSelector.recordDegraded(originToUse, 45_000L, System.currentTimeMillis())
                        }
                        if (ClusterRangeMath.isRetryableHttpCode(code) && attempt < 2) {
                            backoffSleep(attempt)
                            continue
                        }
                        throw IOException("HTTP $code reading chunk [$start-$endInclusive]")
                    }

                    val knownTotal = parseAndStoreTotal(r, start)
                    val bodyStream = r.body?.byteStream() ?: return ChunkSegment(ByteArray(0), knownTotal, originToUse)
                    val maxBytes = (endInclusive - start + 1L)
                        .coerceAtMost(ClusterRangeMath.STREAM_CHUNK_BYTES)
                        .toInt()
                        .coerceAtLeast(1)
                    val contentLen = r.header("Content-Length")?.toLongOrNull() ?: -1L
                    val bytes = ClusterRangeMath.readBoundedSegment(
                        stream = bodyStream,
                        statusCode = r.code,
                        contentLength = contentLen,
                        maxAllowedBytes = maxBytes,
                        expectPartial = true,
                    )
                    val elapsed = System.currentTimeMillis() - tStart
                    factory.mirrorSelector.recordSuccess(originToUse, bytes.size.toLong(), elapsed, System.currentTimeMillis())
                    putCachedChunk(start, bytes)
                    return ChunkSegment(bytes, knownTotal, originToUse)
                } finally {
                    r.close()
                }
            } catch (io: IOException) {
                if (closedFlag.get() || call.isCanceled()) throw io
                lastError = io
                if (originToUse != null) {
                    failedOrigins.add(originToUse)
                    factory.mirrorSelector.recordDegraded(originToUse, 45_000L, System.currentTimeMillis())
                }
                if (attempt < 2 && (io is SocketTimeoutException || attempt == 0)) {
                    backoffSleep(attempt)
                    continue
                }
                throw io
            } finally {
                activeCalls.remove(call)
                if (ownsInflight) {
                    factory.mirrorSelector.releaseInflight(originToUse)
                    ownsInflight = false
                }
            }
        }
        throw lastError ?: IOException("Failed reading chunk [$start-$endInclusive] after retries")
    }

    private fun backoffSleep(attempt: Int) {
        val ms = if (attempt == 0) 120L else 300L
        try {
            Thread.sleep(ms)
        } catch (ie: InterruptedException) {
            Thread.currentThread().interrupt()
            throw InterruptedIOException("Interrupted during retry backoff")
        }
    }
}
