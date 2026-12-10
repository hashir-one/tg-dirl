package `in`.hxdev.auroraflix.data.local

import android.content.Context
import android.content.SharedPreferences
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

data class PlaybackPreferences(
    val activeProfileId: Long = 0L,
    val activeProfileName: String = "",
    val activeProfileAvatar: String = "gold_crown",
    val activeProfileKids: Boolean = false,
    val preferredAudioLang: String = "",
    val skipSeconds: Int = 10,
    val autoPlayNextEpisode: Boolean = true,
    val downloadThreads: Int = 4,
    val themeId: String = THEME_GOLD,
    val dismissedUpdateVersion: String = "",
    val dismissedUpdateAtMs: Long = 0L,
)

const val THEME_CRIMSON = "crimson_cinema"
const val THEME_CYAN = "electric_aurora"
const val THEME_GOLD = "champagne_gold"

class UserPreferences(context: Context) {
    private val prefs: SharedPreferences =
        context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    private val _state = MutableStateFlow(readState())
    val state: StateFlow<PlaybackPreferences> = _state.asStateFlow()

    val current: PlaybackPreferences
        get() = _state.value

    fun setActiveProfile(id: Long, name: String, avatarId: String, isKids: Boolean) {
        prefs.edit()
            .putLong(KEY_PROFILE_ID, id)
            .putString(KEY_PROFILE_NAME, name)
            .putString(KEY_PROFILE_AVATAR, avatarId)
            .putBoolean(KEY_PROFILE_KIDS, isKids)
            .apply()
        _state.value = readState()
    }

    fun clearActiveProfile() {
        prefs.edit()
            .remove(KEY_PROFILE_ID)
            .remove(KEY_PROFILE_NAME)
            .remove(KEY_PROFILE_AVATAR)
            .remove(KEY_PROFILE_KIDS)
            .apply()
        _state.value = readState()
    }

    fun setPreferredAudioLang(lang: String) {
        prefs.edit().putString(KEY_AUDIO_LANG, lang.trim().lowercase()).apply()
        _state.value = readState()
    }

    fun setSkipSeconds(seconds: Int) {
        val clean = when (seconds) {
            15 -> 15
            20 -> 20
            30 -> 30
            else -> 10
        }
        prefs.edit().putInt(KEY_SKIP_SEC, clean).apply()
        _state.value = readState()
    }

    fun setAutoPlayNextEpisode(enabled: Boolean) {
        prefs.edit().putBoolean(KEY_AUTO_NEXT, enabled).apply()
        _state.value = readState()
    }

    fun setDownloadThreads(threads: Int) {
        val clean = threads.coerceIn(2, 8)
        prefs.edit().putInt(KEY_DL_THREADS, clean).apply()
        _state.value = readState()
    }

    fun setThemeId(themeId: String) {
        val clean = when (themeId) {
            THEME_CRIMSON, THEME_CYAN -> themeId
            else -> THEME_GOLD
        }
        prefs.edit().putString(KEY_THEME_ID, clean).apply()
        _state.value = readState()
    }

    fun snoozeUpdateVersion(version: String, nowMs: Long = System.currentTimeMillis()) {
        val clean = version.trim()
        if (clean.isEmpty()) return
        prefs.edit()
            .putString(KEY_DISMISSED_UPDATE_VER, clean)
            .putLong(KEY_DISMISSED_UPDATE_AT, nowMs)
            .apply()
        _state.value = readState()
    }

    fun clearSnoozedUpdate() {
        prefs.edit()
            .remove(KEY_DISMISSED_UPDATE_VER)
            .remove(KEY_DISMISSED_UPDATE_AT)
            .apply()
        _state.value = readState()
    }

    private fun readState(): PlaybackPreferences = PlaybackPreferences(
        activeProfileId = prefs.getLong(KEY_PROFILE_ID, 0L),
        activeProfileName = prefs.getString(KEY_PROFILE_NAME, "").orEmpty(),
        activeProfileAvatar = prefs.getString(KEY_PROFILE_AVATAR, "gold_crown").orEmpty().ifBlank { "gold_crown" },
        activeProfileKids = prefs.getBoolean(KEY_PROFILE_KIDS, false),
        preferredAudioLang = prefs.getString(KEY_AUDIO_LANG, "").orEmpty(),
        skipSeconds = prefs.getInt(KEY_SKIP_SEC, 10),
        autoPlayNextEpisode = prefs.getBoolean(KEY_AUTO_NEXT, true),
        downloadThreads = prefs.getInt(KEY_DL_THREADS, 4).coerceIn(2, 8),
        themeId = prefs.getString(KEY_THEME_ID, THEME_GOLD).orEmpty().ifBlank { THEME_GOLD },
        dismissedUpdateVersion = prefs.getString(KEY_DISMISSED_UPDATE_VER, "").orEmpty(),
        dismissedUpdateAtMs = prefs.getLong(KEY_DISMISSED_UPDATE_AT, 0L),
    )

    companion object {
        private const val PREFS_NAME = "auroraflix_user_prefs"
        private const val KEY_PROFILE_ID = "active_profile_id"
        private const val KEY_PROFILE_NAME = "active_profile_name"
        private const val KEY_PROFILE_AVATAR = "active_profile_avatar"
        private const val KEY_PROFILE_KIDS = "active_profile_kids"
        private const val KEY_AUDIO_LANG = "preferred_audio_lang"
        private const val KEY_SKIP_SEC = "skip_seconds"
        private const val KEY_AUTO_NEXT = "auto_next_episode"
        private const val KEY_DL_THREADS = "download_threads"
        private const val KEY_THEME_ID = "theme_id"
        private const val KEY_DISMISSED_UPDATE_VER = "dismissed_update_version"
        private const val KEY_DISMISSED_UPDATE_AT = "dismissed_update_at_ms"
    }
}
