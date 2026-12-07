package `in`.hxdev.auroraflix.util

import java.util.Locale

fun formatFileSize(bytes: Long): String {
    if (bytes <= 0L) return "0 B"
    val kib = 1024.0
    val mib = kib * 1024.0
    val gib = mib * 1024.0
    return when {
        bytes >= gib -> String.format(Locale.US, "%.2f GiB", bytes / gib)
        bytes >= mib -> String.format(Locale.US, "%.1f MiB", bytes / mib)
        bytes >= kib -> String.format(Locale.US, "%.1f KiB", bytes / kib)
        else -> "$bytes B"
    }
}

fun formatRuntimeSec(seconds: Int): String {
    if (seconds <= 0) return ""
    val hrs = seconds / 3600
    val mins = (seconds % 3600) / 60
    return if (hrs > 0) "${hrs}h ${mins}m" else "${maxOf(1, mins)}m"
}

fun formatDurationMs(ms: Long): String {
    val totalSec = (ms / 1000L).coerceAtLeast(0L)
    val hrs = totalSec / 3600L
    val mins = (totalSec % 3600L) / 60L
    val secs = totalSec % 60L
    return if (hrs > 0L) {
        String.format(Locale.US, "%d:%02d:%02d", hrs, mins, secs)
    } else {
        String.format(Locale.US, "%02d:%02d", mins, secs)
    }
}

fun normalizeServerUrl(raw: String): String {
    var trimmed = raw.trim().trimEnd('/')
    if (trimmed.isEmpty()) return ""
    if (!trimmed.startsWith("http://", ignoreCase = true) && !trimmed.startsWith("https://", ignoreCase = true)) {
        trimmed = "https://$trimmed"
    }
    return trimmed
}

fun friendlyAudioCodecName(sampleMimeType: String?): String =
    when (sampleMimeType?.lowercase()) {
        "audio/eac3" -> "E-AC3 (DD+)"
        "audio/eac3-joc" -> "DD+ Atmos"
        "audio/ac3" -> "AC3"
        "audio/vnd.dts" -> "DTS"
        "audio/vnd.dts.hd", "audio/vnd.dts.hd;profile=lbr" -> "DTS-HD"
        "audio/true-hd" -> "TrueHD"
        "audio/flac" -> "FLAC"
        "audio/opus" -> "Opus"
        "audio/vorbis" -> "Vorbis"
        "audio/mp4a-latm", "audio/aac" -> "AAC"
        "audio/mpeg", "audio/mpeg-l2" -> "MP3"
        "audio/raw" -> "PCM"
        else -> sampleMimeType?.substringAfter("/")?.uppercase().orEmpty()
    }

fun formatLanguageDisplay(langCode: String?): String {
    val clean = langCode?.trim().orEmpty()
    if (clean.isEmpty() || clean.equals("und", ignoreCase = true)) return ""
    return Locale.forLanguageTag(clean).getDisplayLanguage(Locale.ENGLISH).ifBlank { clean.uppercase() }
}

fun buildAudioTrackDisplayLabel(
    trackIndex: Int,
    label: String?,
    language: String?,
    channelCount: Int,
    sampleMimeType: String?,
): String {
    val lang = formatLanguageDisplay(language)
    val chLabel = when {
        channelCount >= 8 -> "7.1"
        channelCount == 6 -> "5.1"
        channelCount == 2 -> "Stereo"
        channelCount == 1 -> "Mono"
        channelCount > 0 -> "${channelCount}ch"
        else -> ""
    }
    val codec = friendlyAudioCodecName(sampleMimeType)
    val parts = buildList {
        if (!label.isNullOrBlank()) add(label.trim())
        if (lang.isNotBlank() && (label.isNullOrBlank() || !label.contains(lang, ignoreCase = true))) add(lang)
        if (chLabel.isNotBlank()) add(chLabel)
        if (codec.isNotBlank()) add(codec)
    }
    return if (parts.isEmpty()) "Audio Track #${trackIndex + 1}" else parts.joinToString(" • ")
}
