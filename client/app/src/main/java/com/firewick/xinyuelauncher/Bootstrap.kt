package com.firewick.xinyuelauncher

import android.content.Context
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import org.json.JSONObject
import java.util.concurrent.TimeUnit

/**
 * 启动引导（免重装热接入）。
 *
 * APK 内只写死一个稳定的引导域名 BOOTSTRAP_URL；真实服务端地址、资源 CDN、
 * 全活动/跳过教程开关、公告、维护、强制更新等全部由服务端 /bootstrap 下发。
 * 管理后台改配置后，用户下次启动即生效——无需卸载重装 APK。
 *
 * 配置带 TTL 缓存到本地（SharedPreferences）：离线时回退到上次缓存，
 * 再回退到 BuildConfig 内置默认值，保证任何情况下都能启动。
 */
object Bootstrap {

    data class Features(val allActivitiesOpen: Boolean, val skipTutorial: Boolean)
    data class ServerSeed(val id: String, val name: String, val capacity: Int, val status: String)

    data class Config(
        val serverBase: String,
        val assetCdnBase: String,
        val adminBase: String,
        val gamePackage: String,
        val tags: List<String>,
        val servers: List<ServerSeed>,
        val features: Features,
        val notice: String,
        val maintenance: Boolean,
        val maintenanceNote: String,
        val forceUpdate: Boolean,
        val minVersion: String,
        val updateUrl: String,
        val ttlSec: Int,
        val raw: String
    )

    private const val PREF = "xinyue_bootstrap"
    private const val KEY_CACHE = "config_json"
    private const val KEY_TS = "fetched_at"

    private val client = OkHttpClient.Builder()
        .connectTimeout(8, TimeUnit.SECONDS)
        .readTimeout(8, TimeUnit.SECONDS)
        .build()

    /** 按 TTL 拉取；失败依次回退缓存、内置默认。永远返回可用配置。 */
    suspend fun load(ctx: Context): Config = withContext(Dispatchers.IO) {
        val cached = readCache(ctx)
        val fresh = tryFetch()
        when {
            fresh != null -> {
                saveCache(ctx, fresh.raw)
                fresh
            }
            cached != null -> cached
            else -> fromDefaults()
        }
    }

    /** 强制刷新（忽略 TTL），供「检查更新」等手动触发。 */
    suspend fun refresh(ctx: Context): Config = withContext(Dispatchers.IO) {
        val fresh = tryFetch()
        if (fresh != null) {
            saveCache(ctx, fresh.raw)
            fresh
        } else readCache(ctx) ?: fromDefaults()
    }

    private fun tryFetch(): Config? {
        return try {
            val url = BuildConfig.BOOTSTRAP_URL.trimEnd('/') + "/bootstrap"
            val req = Request.Builder().url(url).get().build()
            client.newCall(req).execute().use { resp ->
                if (resp.code !in 200..299) return null
                val body = resp.body?.string() ?: return null
                parse(body)
            }
        } catch (e: Exception) {
            null
        }
    }

    private fun parse(json: String): Config? {
        return try {
            val root = JSONObject(json)
            val c = root.optJSONObject("config") ?: return null
            val tags = mutableListOf<String>()
            c.optJSONArray("asset_tags")?.let { arr ->
                for (i in 0 until arr.length()) arr.optString(i).takeIf { it.isNotBlank() }?.let { tags.add(it) }
            }
            val servers = mutableListOf<ServerSeed>()
            c.optJSONArray("servers")?.let { arr ->
                for (i in 0 until arr.length()) {
                    val s = arr.optJSONObject(i) ?: continue
                    servers.add(ServerSeed(
                        s.optString("id"), s.optString("name"),
                        s.optInt("capacity", 500), s.optString("status", "open")
                    ))
                }
            }
            Config(
                serverBase = c.optString("server_base", BuildConfig.SERVER_BASE),
                assetCdnBase = c.optString("asset_cdn_base", BuildConfig.ASSET_CDN_BASE),
                adminBase = c.optString("admin_base", ""),
                gamePackage = c.optString("game_package", BuildConfig.GAME_PACKAGE),
                tags = if (tags.isEmpty()) listOf("base", "ui", "character", "story", "audio") else tags,
                servers = if (servers.isEmpty()) defaultServers() else servers,
                features = Features(
                    allActivitiesOpen = c.optBoolean("all_activities_open", true),
                    skipTutorial = c.optBoolean("skip_tutorial", true)
                ),
                notice = c.optString("notice", ""),
                maintenance = c.optBoolean("maintenance", false),
                maintenanceNote = c.optString("maintenance_note", ""),
                forceUpdate = c.optBoolean("force_update", false),
                minVersion = c.optString("min_version", ""),
                updateUrl = c.optString("update_url", ""),
                ttlSec = c.optInt("ttl_sec", 300),
                raw = json
            )
        } catch (e: Exception) {
            null
        }
    }

    private fun defaultServers(): List<ServerSeed> = listOf(
        ServerSeed("s1", "新月一区 · 初鸣", 500, "open"),
        ServerSeed("s2", "新月二区 · 潮涌", 500, "open"),
        ServerSeed("s3", "新月三区 · 长明", 500, "open")
    )

    private fun fromDefaults(): Config = Config(
        serverBase = BuildConfig.SERVER_BASE,
        assetCdnBase = BuildConfig.ASSET_CDN_BASE,
        adminBase = "",
        gamePackage = BuildConfig.GAME_PACKAGE,
        tags = listOf("base", "ui", "character", "story", "audio"),
        servers = defaultServers(),
        features = Features(true, true),
        notice = "",
        maintenance = false,
        maintenanceNote = "",
        forceUpdate = false,
        minVersion = "",
        updateUrl = "",
        ttlSec = 300,
        raw = ""
    )

    private fun readCache(ctx: Context): Config? {
        val sp = ctx.getSharedPreferences(PREF, Context.MODE_PRIVATE)
        val ts = sp.getLong(KEY_TS, 0L)
        val ttl = sp.getInt("ttl_sec", 300) * 1000L
        if (ts <= 0 || System.currentTimeMillis() - ts > ttl) return null
        val raw = sp.getString(KEY_CACHE, null) ?: return null
        return parse(raw)
    }

    private fun saveCache(ctx: Context, raw: String) {
        val ttl = try { JSONObject(raw).optJSONObject("config")?.optInt("ttl_sec", 300) ?: 300 } catch (e: Exception) { 300 }
        ctx.getSharedPreferences(PREF, Context.MODE_PRIVATE).edit()
            .putString(KEY_CACHE, raw)
            .putLong(KEY_TS, System.currentTimeMillis())
            .putInt("ttl_sec", ttl)
            .apply()
    }
}
