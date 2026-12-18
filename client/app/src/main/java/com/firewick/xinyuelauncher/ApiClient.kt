package com.firewick.xinyuelauncher

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONObject
import java.util.concurrent.TimeUnit

/**
 * 网络层：对接 Go 后端的账号认证与资源分发接口。
 * 全部走 OkHttp，IO 切到 Dispatchers.IO。
 */
object ApiClient {
    private val jsonType = "application/json; charset=utf-8".toMediaType()
    private val client = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .build()

    // 运行时由 Bootstrap 下发覆盖；默认值仅作离线回退。
    @Volatile
    var serverBase: String = BuildConfig.SERVER_BASE
    @Volatile
    var assetCdnBase: String = BuildConfig.ASSET_CDN_BASE
    @Volatile
    var gamePackage: String = BuildConfig.GAME_PACKAGE

    /** 应用引导配置（免重装热接入的核心：改这里即改全部请求走向）。 */
    fun applyConfig(cfg: Bootstrap.Config) {
        if (cfg.serverBase.isNotBlank()) serverBase = cfg.serverBase.trimEnd('/')
        if (cfg.assetCdnBase.isNotBlank()) assetCdnBase = cfg.assetCdnBase.trimEnd('/')
        if (cfg.gamePackage.isNotBlank()) gamePackage = cfg.gamePackage
    }

    data class AuthResult(val ok: Boolean, val token: String?, val message: String, val nickname: String?)
    data class RemotePackage(val path: String, val size: Long, val hash: String, val tag: String, val url: String)
    data class ServerInfo(
        val id: String, val name: String, val capacity: Int,
        val players: Int, val status: String, val selected: Boolean
    )
    data class ServerList(val servers: List<ServerInfo>, val current: String)
    data class EnterResult(val ok: Boolean, val name: String, val message: String)

    private fun post(path: String, body: String): Triple<Int, String, String?> {
        val req = Request.Builder()
            .url(serverBase.trimEnd('/') + path)
            .post(body.toRequestBody(jsonType))
            .build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body?.string() ?: ""
            return Triple(resp.code, text, null)
        }
    }

    private fun postAuth(path: String, body: String, token: String): Pair<Int, String> {
        val req = Request.Builder()
            .url(serverBase.trimEnd('/') + path)
            .header("Authorization", "Bearer $token")
            .post(body.toRequestBody(jsonType))
            .build()
        client.newCall(req).execute().use { resp ->
            return Pair(resp.code, resp.body?.string() ?: "")
        }
    }

    /** 注册：账号+密码（无手机号/验证码） */
    suspend fun register(username: String, password: String, nickname: String): AuthResult = withContext(Dispatchers.IO) {
        try {
            val body = JSONObject().apply {
                put("username", username); put("password", password); put("nickname", nickname)
            }.toString()
            val (code, text, _) = post("/auth/register", body)
            parseAuth(code, text, "注册成功")
        } catch (e: Exception) {
            AuthResult(false, null, "网络错误: ${e.message}", null)
        }
    }

    /** 登录 */
    suspend fun login(username: String, password: String): AuthResult = withContext(Dispatchers.IO) {
        try {
            val body = JSONObject().apply {
                put("username", username); put("password", password)
            }.toString()
            val (code, text, _) = post("/auth/login", body)
            parseAuth(code, text, "登录成功")
        } catch (e: Exception) {
            AuthResult(false, null, "网络错误: ${e.message}", null)
        }
    }

    private fun parseAuth(code: Int, text: String, okMsg: String): AuthResult {
        return try {
            val o = JSONObject(text)
            if (code in 200..299) {
                val token = o.optString("token", "")
                val nick = o.optJSONObject("user")?.optString("nickname")
                AuthResult(token.isNotEmpty(), token.ifEmpty { null }, okMsg, nick)
            } else {
                AuthResult(false, null, o.optString("error", "失败($code)"), null)
            }
        } catch (e: Exception) {
            AuthResult(false, null, "解析失败: ${e.message}", null)
        }
    }

    /** 校验 token 是否有效（/auth/me） */
    suspend fun verifyToken(token: String): Boolean = withContext(Dispatchers.IO) {
        try {
            val req = Request.Builder()
                .url(serverBase.trimEnd('/') + "/auth/me")
                .header("Authorization", "Bearer $token")
                .get().build()
            client.newCall(req).execute().use { it.code in 200..299 }
        } catch (e: Exception) { false }
    }

    /** 拉取区服列表（含实时人数与是否已选中）；token 与商城互通。 */
    suspend fun fetchServers(token: String): ServerList = withContext(Dispatchers.IO) {
        try {
            val req = Request.Builder()
                .url(serverBase.trimEnd('/') + "/portal/servers")
                .header("Authorization", "Bearer $token")
                .get().build()
            client.newCall(req).execute().use { resp ->
                val o = JSONObject(resp.body?.string() ?: "{}")
                val arr = o.optJSONArray("servers")
                val list = mutableListOf<ServerInfo>()
                if (arr != null) for (i in 0 until arr.length()) {
                    val s = arr.getJSONObject(i)
                    list.add(ServerInfo(
                        id = s.optString("id"), name = s.optString("name"),
                        capacity = s.optInt("capacity"), players = s.optInt("players"),
                        status = s.optString("status", "open"),
                        selected = s.optBoolean("selected", false)
                    ))
                }
                ServerList(list, o.optString("currentServer", ""))
            }
        } catch (e: Exception) {
            ServerList(emptyList(), "")
        }
    }

    /** 进入/切换区服；服务端校验人数上限。 */
    suspend fun enterServer(token: String, serverId: String): EnterResult = withContext(Dispatchers.IO) {
        try {
            val body = JSONObject().put("serverId", serverId).toString()
            val (code, text) = postAuth("/portal/server/enter", body, token)
            val o = JSONObject(text)
            if (code in 200..299) {
                EnterResult(o.optBoolean("ok", true), o.optString("name", ""),
                    o.optString("message", "已进入区服"))
            } else {
                EnterResult(false, "", o.optString("error", "进入失败($code)"))
            }
        } catch (e: Exception) {
            EnterResult(false, "", "网络错误: ${e.message}")
        }
    }

    /**
     * 按 tag 拉取待下载资源列表。done 为本地已完成的 hash 集合，服务端据此过滤。
     * 返回 allDone=true 表示该 tag 已全部下载完。
     */
    suspend fun fetchPackages(tag: String, done: Set<String>): Pair<Boolean, List<RemotePackage>> = withContext(Dispatchers.IO) {
        try {
            val doneStr = done.joinToString(",")
            val url = serverBase.trimEnd('/') + "/asset/next?channel=android&tag=$tag&done=$doneStr"
            val req = Request.Builder().url(url).get().build()
            client.newCall(req).execute().use { resp ->
                val o = JSONObject(resp.body?.string() ?: "{}")
                val allDone = o.optBoolean("allDone", false)
                val arr = o.optJSONArray("packages")
                val list = mutableListOf<RemotePackage>()
                if (arr != null) for (i in 0 until arr.length()) {
                    val p = arr.getJSONObject(i)
                    list.add(RemotePackage(
                        path = p.optString("path"),
                        size = p.optLong("size"),
                        hash = p.optString("hash"),
                        tag = p.optString("tag", tag),
                        url = p.optString("url")
                    ))
                }
                Pair(allDone, list)
            }
        } catch (e: Exception) {
            Pair(false, emptyList())
        }
    }
}
