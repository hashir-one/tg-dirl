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
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlin.math.roundToInt
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Full-screen Stage 2 Aurora cinema reveal matching the Aurora Ribbon Play icon,
 * featuring atmospheric Northern-Lights waves, a Pure Glass prism badge,
 * and choreographed Aurora · Play wordmark.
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
        val emblemScale = remember { Animatable(0.76f) }
        val emblemAlpha = remember { Animatable(0.70f) }
        val orbitalAlpha = remember { Animatable(0f) }
        val sheenOffset = remember { Animatable(-0.55f) }
        val wordAlpha = remember { Animatable(0f) }
        val wordSlideDp = remember { Animatable(14f) }
        val wordSpacingSp = remember { Animatable(4.8f) }
        val subtitleAlpha = remember { Animatable(0f) }
        val barProgress = remember { Animatable(0f) }

        val infinite = rememberInfiniteTransition(label = "splash_aurora")
        val ambientPulse by infinite.animateFloat(
            initialValue = 0.85f,
            targetValue = 1.12f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 2500, easing = FastOutSlowInEasing),
                repeatMode = RepeatMode.Reverse,
            ),
            label = "aura_pulse",
        )
        val orbitalSpin by infinite.animateFloat(
            initialValue = 0f,
            targetValue = 360f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 7600, easing = LinearEasing),
                repeatMode = RepeatMode.Restart,
            ),
            label = "orbital_spin",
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
                emblemAlpha.animateTo(1f, tween(360, easing = LinearOutSlowInEasing))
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
                orbitalAlpha.animateTo(1f, tween(600, easing = FastOutSlowInEasing))
            }
            launch {
                delay(260L)
                sheenOffset.animateTo(1.55f, tween(980, easing = FastOutSlowInEasing))
            }
            launch {
                delay(260L)
                wordAlpha.animateTo(1f, tween(520, easing = FastOutSlowInEasing))
            }
            launch {
                delay(260L)
                wordSlideDp.animateTo(0f, tween(580, easing = FastOutSlowInEasing))
            }
            launch {
                delay(260L)
                wordSpacingSp.animateTo(0.6f, tween(760, easing = FastOutSlowInEasing))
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
                .background(Color(0xFF040509))
                .pointerInput(Unit) {
                    awaitPointerEventScope {
                        while (true) {
                            awaitPointerEvent()
                        }
                    }
                },
            contentAlignment = Alignment.Center,
        ) {
            // Northern-Lights Aurora Backdrop Curtains + Ambient Spotlight
            Canvas(modifier = Modifier.fillMaxSize()) {
                val center = Offset(size.width * 0.5f, size.height * 0.42f)
                val glowRadius = size.minDimension * 0.72f * ambientPulse
                drawCircle(
                    brush = Brush.radialGradient(
                        0.0f to Color(0x2E34D399),
                        0.36f to Color(0x2238BDF8),
                        0.68f to Color(0x18D4AF37),
                        1.0f to Color.Transparent,
                        center = center,
                        radius = glowRadius,
                    ),
                    radius = glowRadius,
                    center = center,
                )

                val curtain1 = Path().apply {
                    moveTo(-size.width * 0.08f, size.height * 0.39f)
                    cubicTo(
                        size.width * 0.28f,
                        size.height * 0.27f,
                        size.width * 0.56f,
                        size.height * 0.44f,
                        size.width * 1.08f,
                        size.height * 0.32f,
                    )
                }
                drawPath(
                    path = curtain1,
                    brush = Brush.horizontalGradient(
                        listOf(Color.Transparent, Color(0x2238BDF8), Color(0x2434D399), Color.Transparent),
                    ),
                    style = Stroke(width = 36.dp.toPx(), cap = StrokeCap.Round),
                )

                val curtain2 = Path().apply {
                    moveTo(-size.width * 0.06f, size.height * 0.45f)
                    cubicTo(
                        size.width * 0.34f,
                        size.height * 0.36f,
                        size.width * 0.64f,
                        size.height * 0.51f,
                        size.width * 1.06f,
                        size.height * 0.40f,
                    )
                }
                drawPath(
                    path = curtain2,
                    brush = Brush.horizontalGradient(
                        listOf(Color.Transparent, Color(0x20D4AF37), Color(0x26F6DF8A), Color.Transparent),
                    ),
                    style = Stroke(width = 22.dp.toPx(), cap = StrokeCap.Round),
                )
            }

            Column(
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.Center,
            ) {
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier.size(172.dp),
                ) {
                    // Rotating Teal -> Emerald -> Gold Orbital Aurora Ring
                    Canvas(
                        modifier = Modifier
                            .fillMaxSize()
                            .alpha(orbitalAlpha.value),
                    ) {
                        val pad = size.width * 0.05f
                        val arcRect = Size(size.width - pad * 2f, size.height - pad * 2f)
                        rotate(degrees = orbitalSpin) {
                            drawArc(
                                brush = Brush.sweepGradient(
                                    0.0f to Color.Transparent,
                                    0.32f to Color(0xAA38BDF8),
                                    0.58f to Color(0xB834D399),
                                    0.82f to Color(0xCCF6DF8A),
                                    1.0f to Color.Transparent,
                                ),
                                startAngle = 0f,
                                sweepAngle = 240f,
                                useCenter = false,
                                topLeft = Offset(pad, pad),
                                size = arcRect,
                                style = Stroke(width = 1.8.dp.toPx(), cap = StrokeCap.Round),
                            )
                        }
                    }

                    // Pure Crystal Glass Container framing the Aurora Ribbon Play Emblem
                    Box(
                        modifier = Modifier
                            .size(124.dp)
                            .graphicsLayer {
                                scaleX = emblemScale.value
                                scaleY = emblemScale.value
                                alpha = emblemAlpha.value
                            }
                            .auroraPureGlass(shape = RoundedCornerShape(34.dp), strong = true),
                        contentAlignment = Alignment.Center,
                    ) {
                        Canvas(modifier = Modifier.size(96.dp)) {
                            drawAuroraRibbonEmblem()
                            if (sheenOffset.value in -0.55f..1.55f) {
                                val bandStart = size.width * sheenOffset.value
                                val bandWidth = size.width * 0.36f
                                drawRect(
                                    brush = Brush.linearGradient(
                                        0.0f to Color.Transparent,
                                        0.5f to Color(0x48FFFFFF),
                                        1.0f to Color.Transparent,
                                        start = Offset(bandStart, 0f),
                                        end = Offset(bandStart + bandWidth, size.height * 0.85f),
                                    ),
                                )
                            }
                        }
                    }
                }

                Spacer(modifier = Modifier.height(16.dp))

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
                    AuroraPlayWordmark(
                        fontSize = 25.sp,
                        letterSpacing = wordSpacingSp.value.sp,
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
                                        listOf(Color.Transparent, Color(0x9934D399)),
                                    ),
                                ),
                        )
                        Text(
                            text = "PRIVATE CINEMA",
                            fontSize = 10.sp,
                            fontWeight = FontWeight.SemiBold,
                            letterSpacing = 3.4.sp,
                            color = Color(0xFFF6DF8A).copy(alpha = 0.84f),
                        )
                        Box(
                            modifier = Modifier
                                .width(22.dp)
                                .height(1.dp)
                                .background(
                                    Brush.horizontalGradient(
                                        listOf(Color(0x99F6DF8A), Color.Transparent),
                                    ),
                                ),
                        )
                    }
                }

                Spacer(modifier = Modifier.height(22.dp))

                // Sleek Aurora-to-Gold shimmering loading filament
                Box(
                    modifier = Modifier
                        .width(136.dp)
                        .height(3.5.dp)
                        .alpha(wordAlpha.value)
                        .clip(RoundedCornerShape(999.dp))
                        .background(Color(0x24FFFFFF)),
                ) {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth(barProgress.value.coerceIn(0f, 1f))
                            .height(3.5.dp)
                            .clip(RoundedCornerShape(999.dp))
                            .background(
                                Brush.horizontalGradient(
                                    colors = listOf(
                                        Color(0xFF38BDF8),
                                        Color(0xFF34D399),
                                        Color(0xFFF6DF8A),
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
