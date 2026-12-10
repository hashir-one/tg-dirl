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
import androidx.compose.foundation.layout.Row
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
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.graphics.drawscope.rotate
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
 * native [androidx.core.splashscreen.SplashScreen] window with an orbital
 * gold reveal, multi-sweep Vault Prism sheen, and choreographed wordmark.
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
        exit = fadeOut(animationSpec = tween(durationMillis = 420, easing = FastOutSlowInEasing)) +
            scaleOut(targetScale = 1.05f, animationSpec = tween(durationMillis = 420, easing = FastOutSlowInEasing)),
    ) {
        val emblemScale = remember { Animatable(0.78f) }
        val emblemAlpha = remember { Animatable(0.72f) }
        val orbitalAlpha = remember { Animatable(0f) }
        val sheenOffset = remember { Animatable(-0.55f) }
        val sheen2Offset = remember { Animatable(-0.60f) }
        val wordAlpha = remember { Animatable(0f) }
        val wordSlideDp = remember { Animatable(16f) }
        val wordSpacingSp = remember { Animatable(11.5f) }
        val subtitleAlpha = remember { Animatable(0f) }
        val barProgress = remember { Animatable(0f) }

        val infinite = rememberInfiniteTransition(label = "splash_ambient")
        val ambientPulse by infinite.animateFloat(
            initialValue = 0.80f,
            targetValue = 1.10f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 2400, easing = FastOutSlowInEasing),
                repeatMode = RepeatMode.Reverse,
            ),
            label = "aura_pulse",
        )
        val orbitalSpin by infinite.animateFloat(
            initialValue = 0f,
            targetValue = 360f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 7200, easing = LinearEasing),
                repeatMode = RepeatMode.Restart,
            ),
            label = "orbital_spin",
        )
        val barShimmer by infinite.animateFloat(
            initialValue = -0.35f,
            targetValue = 1.35f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 1150, easing = LinearEasing),
                repeatMode = RepeatMode.Restart,
            ),
            label = "bar_shimmer",
        )

        LaunchedEffect(Unit) {
            launch {
                emblemAlpha.animateTo(1f, tween(340, easing = LinearOutSlowInEasing))
            }
            launch {
                emblemScale.animateTo(
                    1f,
                    spring(
                        dampingRatio = 0.68f,
                        stiffness = Spring.StiffnessLow,
                    ),
                )
            }
            launch {
                delay(120L)
                orbitalAlpha.animateTo(1f, tween(620, easing = FastOutSlowInEasing))
            }
            launch {
                delay(240L)
                sheenOffset.animateTo(1.55f, tween(920, easing = FastOutSlowInEasing))
            }
            launch {
                delay(760L)
                sheen2Offset.animateTo(1.55f, tween(860, easing = FastOutSlowInEasing))
            }
            launch {
                delay(260L)
                wordAlpha.animateTo(1f, tween(520, easing = FastOutSlowInEasing))
            }
            launch {
                delay(260L)
                wordSlideDp.animateTo(0f, tween(600, easing = FastOutSlowInEasing))
            }
            launch {
                delay(260L)
                wordSpacingSp.animateTo(6.5f, tween(760, easing = FastOutSlowInEasing))
            }
            launch {
                delay(520L)
                subtitleAlpha.animateTo(1f, tween(520, easing = FastOutSlowInEasing))
            }
            launch {
                delay(320L)
                barProgress.animateTo(1f, tween(1460, easing = FastOutSlowInEasing))
            }
        }

        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(Color(0xFF040406))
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
            // Warm studio radial spotlight behind the Vault Prism
            Canvas(modifier = Modifier.fillMaxSize()) {
                val center = Offset(size.width * 0.5f, size.height * 0.43f)
                val glowRadius = size.minDimension * 0.68f * ambientPulse
                drawCircle(
                    brush = Brush.radialGradient(
                        0.0f to Color(0x36D4AF37),
                        0.36f to Color(0x1AF6DF8A),
                        0.72f to Color(0x089E7818),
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
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier.size(168.dp),
                ) {
                    // Rotating concentric champagne-gold orbital arcs
                    Canvas(
                        modifier = Modifier
                            .fillMaxSize()
                            .alpha(orbitalAlpha.value),
                    ) {
                        val pad = size.width * 0.06f
                        val arcRect = Size(size.width - pad * 2f, size.height - pad * 2f)
                        val innerPad = size.width * 0.12f
                        val innerRect = Size(size.width - innerPad * 2f, size.height - innerPad * 2f)

                        rotate(degrees = orbitalSpin) {
                            drawArc(
                                brush = Brush.sweepGradient(
                                    0.0f to Color.Transparent,
                                    0.35f to Color(0xAAFFF5CE),
                                    0.65f to Color(0x66D4AF37),
                                    1.0f to Color.Transparent,
                                ),
                                startAngle = 0f,
                                sweepAngle = 210f,
                                useCenter = false,
                                topLeft = Offset(pad, pad),
                                size = arcRect,
                                style = Stroke(width = 1.6.dp.toPx(), cap = StrokeCap.Round),
                            )
                        }
                        rotate(degrees = -orbitalSpin * 0.6f) {
                            drawArc(
                                color = Color(0x38F6DF8A),
                                startAngle = 30f,
                                sweepAngle = 300f,
                                useCenter = false,
                                topLeft = Offset(innerPad, innerPad),
                                size = innerRect,
                                style = Stroke(
                                    width = 1.dp.toPx(),
                                    pathEffect = PathEffect.dashPathEffect(floatArrayOf(10f, 16f), 0f),
                                ),
                            )
                        }
                    }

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
                            color = Color(0x4DF6DF8A),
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

                        // Primary + subtle secondary specular sweep tightly masked inside the Vault Prism
                        clipPath(outerHex) {
                            if (sheenOffset.value in -0.55f..1.55f) {
                                val bandStart = w * sheenOffset.value
                                val bandWidth = w * 0.42f
                                drawRect(
                                    brush = Brush.linearGradient(
                                        0.0f to Color.Transparent,
                                        0.5f to Color(0x5EFFF7D6),
                                        1.0f to Color.Transparent,
                                        start = Offset(bandStart, 0f),
                                        end = Offset(bandStart + bandWidth, h * 0.85f),
                                    ),
                                )
                            }
                            if (sheen2Offset.value in -0.60f..1.55f) {
                                val band2Start = w * sheen2Offset.value
                                val band2Width = w * 0.24f
                                drawRect(
                                    brush = Brush.linearGradient(
                                        0.0f to Color.Transparent,
                                        0.5f to Color(0x3DFFF5CE),
                                        1.0f to Color.Transparent,
                                        start = Offset(band2Start, 0f),
                                        end = Offset(band2Start + band2Width, h * 0.85f),
                                    ),
                                )
                            }
                        }
                    }
                }

                Spacer(modifier = Modifier.height(14.dp))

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
                        fontSize = 21.sp,
                        fontWeight = FontWeight.ExtraBold,
                        letterSpacing = wordSpacingSp.value.sp,
                        color = Color(0xFFFAF5E8),
                    )
                    Spacer(modifier = Modifier.height(8.dp))
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        modifier = Modifier.alpha(subtitleAlpha.value),
                    ) {
                        Box(
                            modifier = Modifier
                                .width(22.dp)
                                .height(1.dp)
                                .background(
                                    Brush.horizontalGradient(
                                        listOf(Color.Transparent, Color(0x99D4AF37)),
                                    ),
                                ),
                        )
                        Text(
                            text = "PRIVATE CINEMA",
                            fontSize = 10.sp,
                            fontWeight = FontWeight.SemiBold,
                            letterSpacing = 3.6.sp,
                            color = Color(0xFFD4AF37).copy(alpha = 0.84f),
                        )
                        Box(
                            modifier = Modifier
                                .width(22.dp)
                                .height(1.dp)
                                .background(
                                    Brush.horizontalGradient(
                                        listOf(Color(0x99D4AF37), Color.Transparent),
                                    ),
                                ),
                        )
                    }
                }

                Spacer(modifier = Modifier.height(22.dp))

                // Sleek molten gold cinema loading filament
                Box(
                    modifier = Modifier
                        .width(136.dp)
                        .height(3.5.dp)
                        .alpha(wordAlpha.value)
                        .clip(RoundedCornerShape(999.dp))
                        .background(Color(0x26FFFFFF)),
                ) {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth(barProgress.value.coerceIn(0f, 1f))
                            .height(3.5.dp)
                            .clip(RoundedCornerShape(999.dp))
                            .background(
                                Brush.horizontalGradient(
                                    colors = listOf(
                                        Color(0xFF9E7818),
                                        Color(0xFFD4AF37),
                                        Color(0xFFFFF4C8),
                                        Color(0xFFD4AF37),
                                    ),
                                    startX = barShimmer * 280f,
                                    endX = barShimmer * 280f + 180f,
                                ),
                            ),
                    )
                }
            }
        }
    }
}
