package `in`.hxdev.auroraflix.player

/**
 * Pure cumulative multi-tap seek helper supporting rapid left/right double-tap sequences
 * (e.g. -10s -> -20s -> -30s / +10s -> +20s -> +30s) without redundant seek bursts.
 */
object MultiTapSeekCalculator {
    const val SIDE_LEFT = -1
    const val SIDE_NONE = 0
    const val SIDE_RIGHT = 1

    data class MultiTapState(
        val side: Int = SIDE_NONE,
        val accumulatedMs: Long = 0L,
        val tapCount: Int = 0,
        val lastTapAtMs: Long = 0L,
    )

    fun registerTap(
        prev: MultiTapState,
        side: Int,
        stepMs: Long,
        nowMs: Long,
        windowMs: Long = 800L,
    ): MultiTapState {
        require(side == SIDE_LEFT || side == SIDE_RIGHT) { "Side must be SIDE_LEFT or SIDE_RIGHT" }
        val continueChain = prev.side == side && prev.tapCount > 0 && (nowMs - prev.lastTapAtMs) <= windowMs
        return if (continueChain) {
            MultiTapState(
                side = side,
                accumulatedMs = prev.accumulatedMs + (side * stepMs),
                tapCount = prev.tapCount + 1,
                lastTapAtMs = nowMs,
            )
        } else {
            MultiTapState(
                side = side,
                accumulatedMs = side * stepMs,
                tapCount = 1,
                lastTapAtMs = nowMs,
            )
        }
    }

    fun clampTargetPosition(basePositionMs: Long, deltaMs: Long, durationMs: Long): Long {
        val upper = if (durationMs > 0L) durationMs else Long.MAX_VALUE
        return (basePositionMs + deltaMs).coerceIn(0L, upper)
    }
}
