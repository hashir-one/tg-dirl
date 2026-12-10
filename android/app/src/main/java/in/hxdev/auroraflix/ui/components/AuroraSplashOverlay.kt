package `in`.hxdev.auroraflix.ui.components

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.EnterTransition
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.LinearOutSlowInEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.cos
import kotlin.math.roundToInt
import kotlin.math.sin

/**
 * Full-screen Stage 2 cinema reveal that seamlessly follows Android's
 * native [androidx.core.splashscreen.SplashScreen] window without flashing,
 * while background initialization/profile checks complete underneath.
 */
@Composable
fun AuroraSplashOverlay(
    visible: Boolean,
    modifier: Modifier = Modifier,
) {
    AnimatedVisibility(
        visible = visible,
        modifier = modifier.fillMaxSize(),
        enter = EnterTransition.None,
        exit = fadeOut(animationSpec = tween(durationMillis = 360, easing = FastOutSlowInEasing)) +
            scaleOut(targetScale = 1.04f, animationSpec = tween(durationMillis = 360, easing = FastOutSlowInEasing)),
    ) {
        val emblemScale = remember { Animatable(0.86f) }
        val emblemAlpha = remember { Animatable(0.75f) }
        val sheenOffset = remember { Animatable(-0.45f) }
        val wordAlpha = remember { Animatable(0f) }
        val wordSlideDp = remember { Animatable(12f) }
        val barProgress = remember { Animatable(0f) }

        val infinite = rememberInfiniteTransition(label = "splash_ambient")
        val ambientPulse by infinite.animateFloat(
            initialValue = 0.78f,
            targetValue = 1.06f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 2200, easing = FastOutSlowInEasing),
                repeatMode = RepeatMode.Reverse,
            ),
            label = "aura_pulse",
        )
        val barShimmer by infinite.animateFloat(
            initialValue = -0.35f,
            targetValue = 1.35f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 1200, easing = LinearEasing),
                repeatMode = RepeatMode.Restart,
            ),
            label = "bar_shimmer",
        )

        LaunchedEffect(Unit) {
            launch {
                emblemAlpha.animateTo(1f, tween(240, easing = LinearOutSlowInEasing))
            }
            launch {
                emblemScale.animateTo(
                    1f,
                    spring(
                        dampingRatio = 0.72f,
                        stiffness = Spring.StiffnessLow,
                    ),
                )
            }
            launch {
                delay(110L)
                wordAlpha.animateTo(1f, tween(380, easing = FastOutSlowInEasing))
            }
            launch {
                delay(110L)
                wordSlideDp.animateTo(0f, tween(420, easing = FastOutSlowInEasing))
            }
            launch {
                delay(180L)
                sheenOffset.animateTo(1.45f, tween(820, easing = FastOutSlowInEasing))
            }
            launch {
                delay(180L)
                barProgress.animateTo(1f, tween(760, easing = FastOutSlowInEasing))
            }
        }

        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(Color(0xFF050507))
                .pointerInput(Unit) {
                    // Absorb clicks cleanly while overlay covers active startup destinations.
                    awaitPointerEventScope {
                        while (true) {
                            awaitPointerEvent()
                        }
                    }
                },
            contentAlignment = Alignment.Center,
        ) {
            // Subtle warm studio radial aura behind the Vault Prism
            Canvas(modifier = Modifier.fillMaxSize()) {
                val center = Offset(size.width * 0.5f, size.height * 0.44f)
                val glowRadius = size.minDimension * 0.62f * ambientPulse
                drawCircle(
                    brush = Brush.radialGradient(
                        0.0f to Color(0x2CD4AF37),
                        0.38f to Color(0x14F6DF8A),
                        0.72f to Color(0x069E7818),
                        1.0f to Color.Transparent,
                        center = center,
                        radius = glowRadius,
                    ),
                    radius = glowRadius,
                    center = center,
                )
            }

            Column(
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.Center,
            ) {
                // Sculpted Vault Prism Emblem matched identically to adaptive icon
                Canvas(
                    modifier = Modifier
                        .size(116.dp)
                        .graphicsLayer {
                            scaleX = emblemScale.value
                            scaleY = emblemScale.value
                            alpha = emblemAlpha.value
                        },
                ) {
                    val w = size.width
                    val h = size.height
                    val cx = w * 0.5f
                    val cy = h * 0.5f
                    val outerRadius = w * 0.43f
                    val innerRadius = w * 0.365f

                    fun hexPath(radius: Float): Path {
                        val p = Path()
                        for (i in 0 until 6) {
                            val angleRad = Math.toRadians((-90 + i * 60).toDouble())
                            val x = cx + (radius * cos(angleRad)).toFloat()
                            val y = cy + (radius * sin(angleRad)).toFloat()
                            if (i == 0) p.moveTo(x, y) else p.lineTo(x, y)
                        }
                        p.close()
                        return p
                    }

                    val outerHex = hexPath(outerRadius)
                    val innerHex = hexPath(innerRadius)

                    // Outer hex obsidian vault body
                    drawPath(
                        path = outerHex,
                        brush = Brush.radialGradient(
                            0.0f to Color(0xFF1A1922),
                            0.72f to Color(0xFF0C0C11),
                            1.0f to Color(0xFF07070B),
                            center = Offset(cx, cy - outerRadius * 0.18f),
                            radius = outerRadius * 1.25f,
                        ),
                    )

                    // Outer metallic gold chamfer bezel
                    drawPath(
                        path = outerHex,
                        brush = Brush.linearGradient(
                            0.0f to Color(0xFFFFF5CE),
                            0.48f to Color(0xFFD4AF37),
                            1.0f to Color(0xFF87610F),
                            start = Offset(cx - outerRadius * 0.85f, cy - outerRadius),
                            end = Offset(cx + outerRadius * 0.85f, cy + outerRadius),
                        ),
                        style = Stroke(
                            width = w * 0.044f,
                            cap = StrokeCap.Round,
                            join = StrokeJoin.Round,
                        ),
                    )

                    // Inner delicate bevel ring
                    drawPath(
                        path = innerHex,
                        color = Color(0x42F6DF8A),
                        style = Stroke(
                            width = w * 0.015f,
                            join = StrokeJoin.Round,
                        ),
                    )

                    // Sculpted 2-Facet Champagne Gold Play Prism
                    val triLeft = cx - outerRadius * 0.30f
                    val triRight = cx + outerRadius * 0.56f
                    val triTop = cy - outerRadius * 0.50f
                    val triBot = cy + outerRadius * 0.50f

                    val upperFacet = Path().apply {
                        moveTo(triLeft, triTop)
                        lineTo(triRight, cy)
                        lineTo(triLeft, cy)
                        close()
                    }
                    val lowerFacet = Path().apply {
                        moveTo(triLeft, cy)
                        lineTo(triRight, cy)
                        lineTo(triLeft, triBot)
                        close()
                    }
                    val ridgeFacet = Path().apply {
                        moveTo(triLeft, triTop)
                        lineTo(triRight, cy)
                        lineTo(triRight - outerRadius * 0.11f, cy)
                        lineTo(triLeft, triTop + outerRadius * 0.075f)
                        close()
                    }

                    drawPath(
                        path = upperFacet,
                        brush = Brush.linearGradient(
                            0.0f to Color(0xFFFFF7D6),
                            0.60f to Color(0xFFE8C764),
                            1.0f to Color(0xFFD4AF37),
                            start = Offset(triLeft, triTop),
                            end = Offset(triRight, cy),
                        ),
                    )
                    drawPath(
                        path = lowerFacet,
                        brush = Brush.linearGradient(
                            0.0f to Color(0xFFD4AF37),
                            0.62f to Color(0xFFA8801C),
                            1.0f to Color(0xFF825D0D),
                            start = Offset(triLeft, cy),
                            end = Offset(triRight, triBot),
                        ),
                    )
                    drawPath(
                        path = ridgeFacet,
                        color = Color(0x48FFFFFF),
                    )

                    // Diagonal metallic sheen sweep tightly masked to the Vault Prism
                    if (sheenOffset.value in -0.45f..1.45f) {
                        val bandStart = w * sheenOffset.value
                        val bandWidth = w * 0.38f
                        clipPath(outerHex) {
                            drawRect(
                                brush = Brush.linearGradient(
                                    0.0f to Color.Transparent,
                                    0.5f to Color(0x52FFF7D6),
                                    1.0f to Color.Transparent,
                                    start = Offset(bandStart, 0f),
                                    end = Offset(bandStart + bandWidth, h * 0.82f),
                                ),
                            )
                        }
                    }
                }

                Spacer(modifier = Modifier.height(22.dp))

                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    modifier = Modifier
                        .alpha(wordAlpha.value)
                        .offset {
                            IntOffset(
                                x = 0,
                                y = wordSlideDp.value.dp.toPx().roundToInt(),
                            )
                        },
                ) {
                    Text(
                        text = "AURORAPLAY",
                        fontSize = 20.sp,
                        fontWeight = FontWeight.ExtraBold,
                        letterSpacing = 6.5.sp,
                        color = Color(0xFFFAF5E8),
                    )
                    Spacer(modifier = Modifier.height(6.dp))
                    Text(
                        text = "PRIVATE CINEMA",
                        fontSize = 10.sp,
                        fontWeight = FontWeight.SemiBold,
                        letterSpacing = 3.8.sp,
                        color = Color(0xFFD4AF37).copy(alpha = 0.78f),
                    )
                }

                Spacer(modifier = Modifier.height(20.dp))

                // Sleek molten gold cinema loading filament
                Box(
                    modifier = Modifier
                        .width(116.dp)
                        .height(3.dp)
                        .alpha(wordAlpha.value)
                        .clip(RoundedCornerShape(999.dp))
                        .background(Color(0x26FFFFFF)),
                ) {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth(barProgress.value.coerceIn(0f, 1f))
                            .height(3.dp)
                            .clip(RoundedCornerShape(999.dp))
                            .background(
                                Brush.horizontalGradient(
                                    colors = listOf(
                                        Color(0xFF9E7818),
                                        Color(0xFFD4AF37),
                                        Color(0xFFFFF4C8),
                                        Color(0xFFD4AF37),
                                    ),
                                    startX = barShimmer * 240f,
                                    endX = barShimmer * 240f + 160f,
                                ),
                            ),
                    )
                }
            }
        }
    }
}
