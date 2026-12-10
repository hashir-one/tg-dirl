package `in`.hxdev.auroraflix.ui.components

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.BuildConfig
import `in`.hxdev.auroraflix.data.model.AppInfoResponse
import `in`.hxdev.auroraflix.data.update.AppUpdateState
import `in`.hxdev.auroraflix.data.update.AppUpdateUiState
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldDeep
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.StatusDanger
import `in`.hxdev.auroraflix.ui.theme.StatusEmerald
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import `in`.hxdev.auroraflix.util.formatFileSize
import java.io.File

@Composable
fun AppUpdateDialog(
    uiState: AppUpdateUiState,
    onStartUpdate: (AppInfoResponse) -> Unit,
    onOpenPermissionSettings: (AppInfoResponse, File) -> Unit,
    onCancelDownload: () -> Unit,
    onDismiss: (snooze: Boolean) -> Unit,
) {
    val visible = uiState.dialogVisible && (
        uiState.status is AppUpdateState.Available ||
            uiState.status is AppUpdateState.Downloading ||
            uiState.status is AppUpdateState.PermissionRequired ||
            uiState.status is AppUpdateState.Error
        )

    AnimatedVisibility(
        visible = visible,
        enter = fadeIn(tween(200)) + scaleIn(
            initialScale = 0.92f,
            animationSpec = tween(220, easing = FastOutSlowInEasing),
        ),
        exit = fadeOut(tween(150)) + scaleOut(
            targetScale = 0.94f,
            animationSpec = tween(150),
        ),
    ) {
        val cardShape = RoundedCornerShape(22.dp)
        val status = uiState.status
        val canBackdropDismiss = status !is AppUpdateState.Downloading

        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(Color(0xBE040406))
                .clickable(
                    interactionSource = remember { MutableInteractionSource() },
                    indication = null,
                    onClick = {
                        if (canBackdropDismiss) {
                            onDismiss(status is AppUpdateState.Available)
                        }
                    },
                )
                .padding(24.dp),
            contentAlignment = Alignment.Center,
        ) {
            Column(
                modifier = Modifier
                    .widthIn(max = 390.dp)
                    .fillMaxWidth()
                    .clip(cardShape)
                    .background(
                        Brush.verticalGradient(
                            0.0f to Color(0xF51A1A24),
                            1.0f to Color(0xF20D0D14),
                        ),
                    )
                    .border(
                        width = 1.dp,
                        brush = Brush.verticalGradient(
                            0.0f to GoldBright.copy(alpha = 0.72f),
                            0.45f to GoldBorder,
                            1.0f to GoldDeep.copy(alpha = 0.35f),
                        ),
                        shape = cardShape,
                    )
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                        onClick = {},
                    )
                    .padding(22.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                when (status) {
                    is AppUpdateState.Available -> {
                        val info = status.info
                        val readyOnDisk = status.downloadedFile != null
                        UpdateHeaderRow(
                            eyebrow = if (readyOnDisk) "READY TO INSTALL" else "UPDATE AVAILABLE",
                            eyebrowColor = if (readyOnDisk) StatusEmerald else GoldBright,
                            badge = "v${BuildConfig.VERSION_NAME} → v${info.appVersion}",
                        )
                        Text(
                            text = "AuroraPlay v${info.appVersion}",
                            color = TextPrimary,
                            fontSize = 19.sp,
                            fontWeight = FontWeight.Bold,
                        )
                        val metaLine = buildString {
                            if (info.apkSize > 0L) append("Package: ${formatFileSize(info.apkSize)}")
                            if (readyOnDisk) {
                                if (isNotEmpty()) append(" • ")
                                append("SHA-256 Verified")
                            }
                        }
                        if (metaLine.isNotEmpty()) {
                            Text(metaLine, color = TextSecondary, fontSize = 12.sp)
                        }
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(max = 150.dp)
                                .clip(RoundedCornerShape(12.dp))
                                .background(Color(0x6608080D))
                                .border(1.dp, GoldBorder, RoundedCornerShape(12.dp))
                                .verticalScroll(rememberScrollState())
                                .padding(12.dp),
                        ) {
                            Text(
                                text = info.releaseNotes.ifBlank {
                                    "Includes the latest streaming engine optimizations, reliability fixes, and UI enhancements."
                                },
                                color = TextSecondary,
                                fontSize = 13.sp,
                                lineHeight = 19.sp,
                            )
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            OutlinedButton(
                                onClick = { onDismiss(true) },
                                border = BorderStroke(1.dp, GoldBorder),
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f).height(44.dp),
                            ) {
                                Text("Later", color = TextSecondary, fontWeight = FontWeight.SemiBold)
                            }
                            AuroraGlossyButton(
                                onClick = { onStartUpdate(info) },
                                height = 44.dp,
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1.35f),
                            ) {
                                Text(
                                    text = if (readyOnDisk) "Install Now" else "Update Now",
                                    fontWeight = FontWeight.Bold,
                                )
                            }
                        }
                    }

                    is AppUpdateState.Downloading -> {
                        val info = status.info
                        val hasTotal = status.totalBytes > 0L
                        val fraction = if (hasTotal) {
                            (status.downloadedBytes.toFloat() / status.totalBytes.toFloat()).coerceIn(0f, 1f)
                        } else {
                            0f
                        }
                        val pct = (fraction * 100f).toInt()
                        UpdateHeaderRow(
                            eyebrow = "DOWNLOADING UPDATE",
                            eyebrowColor = GoldBright,
                            badge = "v${info.appVersion}",
                        )
                        Text(
                            text = "Fetching verified AuroraPlay APK...",
                            color = TextPrimary,
                            fontSize = 17.sp,
                            fontWeight = FontWeight.Bold,
                        )
                        if (hasTotal) {
                            LinearProgressIndicator(
                                progress = { fraction },
                                color = GoldPrimary,
                                trackColor = Color(0x29FFFFFF),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .height(7.dp)
                                    .clip(RoundedCornerShape(50)),
                            )
                        } else {
                            LinearProgressIndicator(
                                color = GoldPrimary,
                                trackColor = Color(0x29FFFFFF),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .height(7.dp)
                                    .clip(RoundedCornerShape(50)),
                            )
                        }
                        val progressText = if (hasTotal) {
                            "${formatFileSize(status.downloadedBytes)} / ${formatFileSize(status.totalBytes)} ($pct%)"
                        } else {
                            "Downloaded ${formatFileSize(status.downloadedBytes)}"
                        }
                        Text(progressText, color = GoldBright, fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                        Text(
                            text = "SHA-256 checksum is verified automatically before launching Android installer.",
                            color = TextSecondary,
                            fontSize = 12.sp,
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            OutlinedButton(
                                onClick = onCancelDownload,
                                border = BorderStroke(1.dp, StatusDanger.copy(alpha = 0.65f)),
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f).height(44.dp),
                            ) {
                                Text("Cancel", color = StatusDanger, fontWeight = FontWeight.SemiBold)
                            }
                            OutlinedButton(
                                onClick = { onDismiss(false) },
                                border = BorderStroke(1.dp, GoldBorder),
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f).height(44.dp),
                            ) {
                                Text("Hide", color = TextPrimary, fontWeight = FontWeight.SemiBold)
                            }
                        }
                    }

                    is AppUpdateState.PermissionRequired -> {
                        UpdateHeaderRow(
                            eyebrow = "PERMISSION NEEDED",
                            eyebrowColor = GoldBright,
                            badge = "v${status.info.appVersion} Verified",
                        )
                        Text(
                            text = "Allow App Update Installs",
                            color = TextPrimary,
                            fontSize = 18.sp,
                            fontWeight = FontWeight.Bold,
                        )
                        Text(
                            text = "Android requires a one-time 'Install unknown apps' permission for AuroraPlay to install updates directly. Enable it in Settings and return to continue automatically.",
                            color = TextSecondary,
                            fontSize = 13.sp,
                            lineHeight = 19.sp,
                        )
                        Spacer(Modifier.height(2.dp))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            OutlinedButton(
                                onClick = { onDismiss(false) },
                                border = BorderStroke(1.dp, GoldBorder),
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f).height(44.dp),
                            ) {
                                Text("Later", color = TextSecondary, fontWeight = FontWeight.SemiBold)
                            }
                            AuroraGlossyButton(
                                onClick = { onOpenPermissionSettings(status.info, status.apkFile) },
                                height = 44.dp,
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1.35f),
                            ) {
                                Text("Open Settings", fontWeight = FontWeight.Bold)
                            }
                        }
                    }

                    is AppUpdateState.Error -> {
                        UpdateHeaderRow(
                            eyebrow = "UPDATE ERROR",
                            eyebrowColor = StatusDanger,
                            badge = status.info?.appVersion?.takeIf { it.isNotBlank() }?.let { "v$it" },
                        )
                        Text(
                            text = "Could not complete update",
                            color = TextPrimary,
                            fontSize = 18.sp,
                            fontWeight = FontWeight.Bold,
                        )
                        Text(
                            text = status.message,
                            color = TextSecondary,
                            fontSize = 13.sp,
                            lineHeight = 19.sp,
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            OutlinedButton(
                                onClick = { onDismiss(false) },
                                border = BorderStroke(1.dp, GoldBorder),
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f).height(44.dp),
                            ) {
                                Text("Close", color = TextSecondary, fontWeight = FontWeight.SemiBold)
                            }
                            status.info?.let { retryInfo ->
                                AuroraGlossyButton(
                                    onClick = { onStartUpdate(retryInfo) },
                                    height = 44.dp,
                                    shape = RoundedCornerShape(12.dp),
                                    modifier = Modifier.weight(1.25f),
                                ) {
                                    Text("Retry", fontWeight = FontWeight.Bold)
                                }
                            }
                        }
                    }

                    else -> Unit
                }
            }
        }
    }
}

@Composable
private fun UpdateHeaderRow(
    eyebrow: String,
    eyebrowColor: Color,
    badge: String?,
) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = eyebrow.uppercase(),
            color = eyebrowColor,
            fontSize = 11.sp,
            fontWeight = FontWeight.ExtraBold,
            letterSpacing = 1.2.sp,
        )
        if (!badge.isNullOrBlank()) {
            Box(
                modifier = Modifier
                    .clip(RoundedCornerShape(8.dp))
                    .background(Color(0x1FFFFFFF))
                    .padding(horizontal = 8.dp, vertical = 3.dp),
            ) {
                Text(badge, color = TextSecondary, fontSize = 11.sp, fontWeight = FontWeight.SemiBold)
            }
        }
    }
}
