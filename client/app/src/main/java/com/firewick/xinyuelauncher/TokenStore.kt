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

    /** 选服状态：登录成功后绑定，换服时覆盖。 */
    fun saveServer(id: String, name: String) {
        prefs.edit()
            .putString(KEY_SERVER_ID, id)
            .putString(KEY_SERVER_NAME, name)
            .apply()
    }

    val serverId: String? get() = prefs.getString(KEY_SERVER_ID, null)
    val serverName: String? get() = prefs.getString(KEY_SERVER_NAME, null)

    fun clear() { prefs.edit().clear().apply() }

    companion object {
        private const val KEY_TOKEN = "token"
        private const val KEY_NICK = "nickname"
        private const val KEY_SERVER_ID = "serverId"
        private const val KEY_SERVER_NAME = "serverName"
    }
}
