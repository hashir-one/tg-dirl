package `in`.hxdev.auroraflix.data.local

import android.content.Context
import android.content.SharedPreferences
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKeys
import `in`.hxdev.auroraflix.BuildConfig

data class StoredSession(
    val serverUrl: String,
    val token: String,
    val userKey: String,
    val brandName: String,
) {
    val isValid: Boolean
        get() = serverUrl.isNotBlank() && token.isNotBlank()
}

class AuthStorage(context: Context) {
    private val prefs: SharedPreferences = createPrefs(context)

    fun load(): StoredSession? {
        val url = prefs.getString(KEY_SERVER_URL, "")?.trim().orEmpty()
        val tok = prefs.getString(KEY_TOKEN, "")?.trim().orEmpty()
        if (url.isEmpty() || tok.isEmpty()) return null
        return StoredSession(
            serverUrl = url,
            token = tok,
            userKey = prefs.getString(KEY_USER_KEY, "").orEmpty(),
            brandName = prefs.getString(KEY_BRAND_NAME, "AuroraPlay").orEmpty().ifBlank { "AuroraPlay" },
        )
    }

    fun save(session: StoredSession) {
        prefs.edit()
            .putString(KEY_SERVER_URL, session.serverUrl.trimEnd('/'))
            .putString(KEY_TOKEN, session.token)
            .putString(KEY_USER_KEY, session.userKey)
            .putString(KEY_BRAND_NAME, session.brandName)
            .apply()
    }

    fun lastServerUrl(): String =
        prefs.getString(KEY_LAST_SERVER_URL, BuildConfig.DEFAULT_SERVER_URL)
            .orEmpty()
            .ifBlank { BuildConfig.DEFAULT_SERVER_URL }

    fun saveLastServerUrl(url: String) {
        prefs.edit().putString(KEY_LAST_SERVER_URL, url.trimEnd('/')).apply()
    }

    fun clearSession() {
        val lastUrl = prefs.getString(KEY_SERVER_URL, null)
        prefs.edit()
            .remove(KEY_TOKEN)
            .remove(KEY_USER_KEY)
            .apply {
                if (!lastUrl.isNullOrBlank()) {
                    putString(KEY_LAST_SERVER_URL, lastUrl)
                }
            }
            .apply()
    }

    companion object {
        private const val PREF_FILE = "auroraflix_secure_auth"
        private const val KEY_SERVER_URL = "server_url"
        private const val KEY_LAST_SERVER_URL = "last_server_url"
        private const val KEY_TOKEN = "token"
        private const val KEY_USER_KEY = "user_key"
        private const val KEY_BRAND_NAME = "brand_name"

        private fun createPrefs(context: Context): SharedPreferences {
            return try {
                val masterKeyAlias = MasterKeys.getOrCreate(MasterKeys.AES256_GCM_SPEC)
                EncryptedSharedPreferences.create(
                    PREF_FILE,
                    masterKeyAlias,
                    context.applicationContext,
                    EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
                    EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
                )
            } catch (_: Throwable) {
                context.applicationContext.getSharedPreferences(PREF_FILE + "_fallback", Context.MODE_PRIVATE)
            }
        }
    }
}
