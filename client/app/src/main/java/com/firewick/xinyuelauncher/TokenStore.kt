package com.firewick.xinyuelauncher

import android.content.Context

/** Token 会话：SharedPreferences 持久化，仅存 token/nickname，不存密码。 */
class TokenStore(context: Context) {
    private val prefs = context.getSharedPreferences("xinyue_session", Context.MODE_PRIVATE)

    fun save(token: String, nickname: String?) {
        prefs.edit()
            .putString(KEY_TOKEN, token)
            .putString(KEY_NICK, nickname ?: "")
            .apply()
    }

    val token: String? get() = prefs.getString(KEY_TOKEN, null)
    val nickname: String? get() = prefs.getString(KEY_NICK, null)

    fun clear() { prefs.edit().clear().apply() }

    companion object {
        private const val KEY_TOKEN = "token"
        private const val KEY_NICK = "nickname"
    }
}
