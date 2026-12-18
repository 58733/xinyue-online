package com.firewick.xinyuelauncher

import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.Typeface
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.view.Gravity
import android.view.View
import android.widget.*
import androidx.appcompat.app.AppCompatActivity
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.launch

/**
 * 原生启动器主界面（Kotlin，非 WebView/H5）。
 * 流程：启动引导（bootstrap，免重装热接入） → 账号密码登录/注册 →
 *       Token 会话 → 版本/资源更新 → 拉起官方游戏内核（带全活动/跳过教程开关）。
 */
class LauncherActivity : AppCompatActivity() {

    private lateinit var tokenStore: TokenStore
    private lateinit var downloader: AssetDownloader

    private lateinit var etUser: EditText
    private lateinit var etPass: EditText
    private lateinit var etNick: EditText
    private lateinit var btnSubmit: Button
    private lateinit var btnToggle: Button
    private lateinit var btnUpdate: Button
    private lateinit var btnStart: Button
    private lateinit var btnRefresh: Button
    private lateinit var tvStatus: TextView
    private lateinit var tvNotice: TextView
    private lateinit var progressBar: ProgressBar
    private lateinit var logo: ImageView

    // 选服 UI
    private lateinit var serverBox: LinearLayout
    private lateinit var serverButtons: LinearLayout
    private lateinit var btnChangeServer: Button
    private var currentServer: Bootstrap.ServerSeed? = null

    private var isRegisterMode = false
    private var cfg: Bootstrap.Config? = null
    private var defaultTags = listOf("base", "ui", "character", "story", "audio")

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        tokenStore = TokenStore(this)
        downloader = AssetDownloader(this)
        setContentView(buildUI())

        // 先拉引导配置，应用后再进入登录态 —— 保证所有请求走最新服务端地址。
        tvStatus.text = "正在连接服务…"
        lifecycleScope.launch {
            val c = Bootstrap.load(this@LauncherActivity)
            applyConfig(c)
            showNotice(c)
            if (c.maintenance) {
                enterMaintenance(c)
                return@launch
            }
            if (c.forceUpdate && c.updateUrl.isNotBlank()) {
                tvNotice.text = "需要更新客户端版本"
                tvStatus.text = "当前版本过旧，请先更新"
                openUpdate(c.updateUrl)
                return@launch
            }
            tokenStore.token?.let { tok ->
                if (ApiClient.verifyToken(tok)) showLoggedIn() else showLoggedOut("会话已过期，请重新登录")
            } ?: showLoggedOut()
        }
    }

    private fun applyConfig(c: Bootstrap.Config) {
        cfg = c
        ApiClient.applyConfig(c)
        if (c.tags.isNotEmpty()) defaultTags = c.tags
    }

    private fun buildUI(): View {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setBackgroundColor(Color.parseColor("#FFF6EEE7"))
            setPadding(48, 96, 48, 48)
        }

        logo = ImageView(this).apply {
            setImageResource(R.mipmap.ic_launcher)
            layoutParams = LinearLayout.LayoutParams(240, 240).apply { bottomMargin = 24 }
            contentDescription = getString(R.string.app_name)
        }
        root.addView(logo)

        val title = TextView(this).apply {
            text = getString(R.string.app_name)
            textSize = 26f; setTextColor(Color.parseColor("#B84A10")); typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER; layoutParams = LinearLayout.LayoutParams(-1, -2).apply { bottomMargin = 32 }
        }
        root.addView(title)

        tvNotice = TextView(this).apply {
            textSize = 13f; setTextColor(Color.parseColor("#B84A10"))
            gravity = Gravity.CENTER; visibility = View.GONE
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { bottomMargin = 8 }
        }
        root.addView(tvNotice)

        etUser = editText(R.string.hint_username)
        etPass = editText(R.string.hint_password, true)
        etNick = editText(R.string.hint_nickname)
        etNick.visibility = View.GONE
        root.addView(etUser); root.addView(etPass); root.addView(etNick)

        btnSubmit = Button(this).apply {
            text = getString(R.string.btn_login)
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 16 }
        }
        btnSubmit.setOnClickListener { onSubmit() }
        root.addView(btnSubmit)

        btnToggle = Button(this).apply {
            text = getString(R.string.btn_to_register)
            setBackgroundColor(Color.TRANSPARENT)
            setTextColor(Color.parseColor("#B84A10"))
        }
        btnToggle.setOnClickListener { toggleMode() }
        root.addView(btnToggle)

        tvStatus = TextView(this).apply {
            text = getString(R.string.status_idle)
            textSize = 13f; setTextColor(Color.parseColor("#666666"))
            gravity = Gravity.CENTER; layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 24 }
        }
        root.addView(tvStatus)

        progressBar = ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal).apply {
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 12 }
            isIndeterminate = false; max = 100; progress = 0; visibility = View.GONE
        }
        root.addView(progressBar)

        btnUpdate = Button(this).apply {
            text = getString(R.string.btn_check_update); visibility = View.GONE
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 12 }
        }
        btnUpdate.setOnClickListener { startResourceUpdate() }
        root.addView(btnUpdate)

        // ---- 区服选择：登录后显示，选服后才能进入游戏 ----
        serverBox = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            visibility = View.GONE
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 20 }
        }
        val serverTitle = TextView(this).apply {
            text = getString(R.string.server_select_title)
            textSize = 15f; setTextColor(Color.parseColor("#B84A10")); typeface = Typeface.DEFAULT_BOLD
            gravity = Gravity.CENTER; layoutParams = LinearLayout.LayoutParams(-1, -2).apply { bottomMargin = 10 }
        }
        serverBox.addView(serverTitle)
        serverButtons = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        serverBox.addView(serverButtons)
        btnChangeServer = Button(this).apply {
            text = getString(R.string.server_change)
            visibility = View.GONE
            setBackgroundColor(Color.TRANSPARENT)
            setTextColor(Color.parseColor("#666666"))
            textSize = 12f
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 4 }
        }
        btnChangeServer.setOnClickListener { loadServers(force = true) }
        serverBox.addView(btnChangeServer)
        root.addView(serverBox)

        btnStart = Button(this).apply {
            text = getString(R.string.btn_start_game); visibility = View.GONE
            setBackgroundColor(Color.parseColor("#2E7D32"))
            setTextColor(Color.WHITE)
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 20 }
        }
        btnStart.setOnClickListener { startGame() }
        root.addView(btnStart)

        // 手动刷新引导配置：管理后台改完可即时生效，无需重装/重启。
        btnRefresh = Button(this).apply {
            text = getString(R.string.btn_refresh_config)
            setBackgroundColor(Color.TRANSPARENT)
            setTextColor(Color.parseColor("#666666"))
            textSize = 12f
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 8 }
        }
        btnRefresh.setOnClickListener { refreshConfig() }
        root.addView(btnRefresh)

        return ScrollView(this).apply { addView(root) }
    }

    private fun editText(hintRes: Int, password: Boolean = false): EditText =
        EditText(this).apply {
            hint = getString(hintRes)
            inputType = if (password)
                android.text.InputType.TYPE_CLASS_TEXT or android.text.InputType.TYPE_TEXT_VARIATION_PASSWORD
            else android.text.InputType.TYPE_CLASS_TEXT
            layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 8 }
        }

    private fun showNotice(c: Bootstrap.Config) {
        val text = c.notice.trim()
        if (text.isNotEmpty()) {
            tvNotice.text = text
            tvNotice.visibility = View.VISIBLE
        } else {
            tvNotice.visibility = View.GONE
        }
    }

    private fun enterMaintenance(c: Bootstrap.Config) {
        val msg = c.maintenanceNote.ifBlank { "服务器维护中，请稍后再试" }
        etUser.visibility = View.GONE
        etPass.visibility = View.GONE
        etNick.visibility = View.GONE
        btnSubmit.visibility = View.GONE
        btnToggle.visibility = View.GONE
        btnUpdate.visibility = View.GONE
        btnStart.visibility = View.GONE
        serverBox.visibility = View.GONE
        tvStatus.text = msg
    }

    private fun openUpdate(url: String) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
        } catch (e: Exception) {
            tvStatus.text = "请手动更新客户端"
        }
    }

    private fun refreshConfig() {
        tvStatus.text = "正在刷新配置…"
        btnRefresh.isEnabled = false
        lifecycleScope.launch {
            val c = Bootstrap.refresh(this@LauncherActivity)
            applyConfig(c)
            showNotice(c)
            btnRefresh.isEnabled = true
            tvStatus.text = "配置已更新\n服务端: ${ApiClient.serverBase}"
        }
    }

    private fun toggleMode() {
        isRegisterMode = !isRegisterMode
        etNick.visibility = if (isRegisterMode) View.VISIBLE else View.GONE
        btnSubmit.text = getString(if (isRegisterMode) R.string.btn_register else R.string.btn_login)
        btnToggle.text = getString(if (isRegisterMode) R.string.btn_to_login else R.string.btn_to_register)
        tvStatus.text = getString(R.string.status_idle)
    }

    private fun onSubmit() {
        val user = etUser.text.toString().trim()
        val pass = etPass.text.toString()
        if (user.isBlank() || pass.isBlank()) {
            tvStatus.text = "请输入账号和密码"; return
        }
        btnSubmit.isEnabled = false
        tvStatus.text = if (isRegisterMode) "注册中…" else "登录中…"
        lifecycleScope.launch {
            val result = if (isRegisterMode)
                ApiClient.register(user, pass, etNick.text.toString().trim())
            else ApiClient.login(user, pass)
            btnSubmit.isEnabled = true
            if (result.ok && result.token != null) {
                tokenStore.save(result.token, result.nickname)
                tvStatus.text = "${result.message}: ${result.nickname ?: user}"
                showLoggedIn()
            } else {
                tvStatus.text = "失败: ${result.message}"
            }
        }
    }

    private fun showLoggedOut(msg: String? = null) {
        etUser.visibility = View.VISIBLE
        etPass.visibility = View.VISIBLE
        btnSubmit.visibility = View.VISIBLE
        btnToggle.visibility = View.VISIBLE
        btnUpdate.visibility = View.GONE
        btnStart.visibility = View.GONE
        serverBox.visibility = View.GONE
        etNick.visibility = if (isRegisterMode) View.VISIBLE else View.GONE
        if (msg != null) tvStatus.text = msg
    }

    private fun showLoggedIn() {
        etUser.visibility = View.GONE
        etPass.visibility = View.GONE
        etNick.visibility = View.GONE
        btnSubmit.visibility = View.GONE
        btnToggle.visibility = View.GONE
        btnUpdate.visibility = View.VISIBLE
        serverBox.visibility = View.VISIBLE
        // 进入游戏按钮：选服成功才显示，避免未选服直接进默认服。
        btnStart.visibility = if (currentServer != null) View.VISIBLE else View.GONE
        val f = cfg?.features
        val flags = buildString {
            if (f?.allActivitiesOpen == true) append("全活动 ")
            if (f?.skipTutorial == true) append("跳过教程 ")
        }.trim()
        val serverLine = currentServer?.let { "区服: ${it.name}" } ?: "请先选择区服"
        tvStatus.text = "已登录: ${tokenStore.nickname ?: "玩家"}\n$serverLine\n$flags"
        // 拉取实时区服列表（人数/满员状态），失败则用 bootstrap 兜底种子渲染。
        loadServers(force = false)
    }

    /**
     * 拉取区服列表并渲染按钮。token 与商城互通（同一账号库）。
     * 已绑定区服高亮；满员区服禁用；换服走服务端人数校验。
     */
    private fun loadServers(force: Boolean) {
        val tok = tokenStore.token ?: return
        if (force) tvStatus.text = "正在刷新区服…"
        btnChangeServer.isEnabled = false
        lifecycleScope.launch {
            val list = ApiClient.fetchServers(tok)
            val seeds = if (list.servers.isNotEmpty()) {
                list.servers.map { Bootstrap.ServerSeed(it.id, it.name, it.capacity, it.status) }
            } else {
                cfg?.servers ?: emptyList()
            }
            // 恢复本地已绑定区服
            val boundId = list.current.ifBlank { tokenStore.serverId ?: "" }
            currentServer = seeds.firstOrNull { it.id == boundId }
            renderServerButtons(seeds, boundId, list.servers)
            btnChangeServer.isEnabled = true
            btnStart.visibility = if (currentServer != null) View.VISIBLE else View.GONE
            val serverLine = currentServer?.let { "区服: ${it.name}" } ?: "请先选择区服"
            val f = cfg?.features
            val flags = buildString {
                if (f?.allActivitiesOpen == true) append("全活动 ")
                if (f?.skipTutorial == true) append("跳过教程 ")
            }.trim()
            tvStatus.text = "已登录: ${tokenStore.nickname ?: "玩家"}\n$serverLine\n$flags"
        }
    }

    private fun renderServerButtons(
        seeds: List<Bootstrap.ServerSeed>,
        boundId: String,
        live: List<ApiClient.ServerInfo>
    ) {
        serverButtons.removeAllViews()
        for (seed in seeds) {
            val info = live.firstOrNull { it.id == seed.id }
            val players = info?.players ?: 0
            val full = seed.capacity > 0 && players >= seed.capacity || seed.status == "full"
            val maintenance = seed.status == "maintenance"
            val selected = seed.id == boundId
            val label = buildString {
                append(seed.name)
                append("\n")
                append(if (maintenance) "维护中" else if (full) "已满员" else "$players/${seed.capacity} 人")
                if (selected) append(" · 当前")
            }
            val btn = Button(this).apply {
                text = label
                isEnabled = !full && !maintenance
                if (selected) {
                    setBackgroundColor(Color.parseColor("#B84A10"))
                    setTextColor(Color.WHITE)
                } else {
                    setBackgroundColor(Color.parseColor("#2A2A2A"))
                    setTextColor(Color.parseColor("#E8D8B8"))
                }
                textSize = 13f
                layoutParams = LinearLayout.LayoutParams(-1, -2).apply { topMargin = 6 }
            }
            btn.setOnClickListener { enterServer(seed) }
            serverButtons.addView(btn)
        }
        btnChangeServer.visibility = if (boundId.isNotBlank()) View.VISIBLE else View.GONE
    }

    private fun enterServer(seed: Bootstrap.ServerSeed) {
        val tok = tokenStore.token ?: return
        tvStatus.text = "正在进入 ${seed.name}…"
        lifecycleScope.launch {
            val res = ApiClient.enterServer(tok, seed.id)
            if (res.ok) {
                tokenStore.saveServer(seed.id, res.name.ifBlank { seed.name })
                currentServer = seed.copy(name = res.name.ifBlank { seed.name })
                btnStart.visibility = View.VISIBLE
                loadServers(force = false)
            } else {
                tvStatus.text = "进入失败: ${res.message}"
            }
        }
    }

    /** 按 tag 依次下载分包（服务端 /asset/next 调度，这里消费），带进度与校验。 */
    private fun startResourceUpdate() {
        btnUpdate.isEnabled = false
        progressBar.visibility = View.VISIBLE
        lifecycleScope.launch {
            var totalOk = 0
            var totalFail = 0
            for (tag in defaultTags) {
                val done = downloader.doneHashes(tag)
                val (allDone, packages) = ApiClient.fetchPackages(tag, done)
                if (allDone || packages.isEmpty()) {
                    tvStatus.text = "[$tag] 已是最新\n$tvStatus".take(120)
                    continue
                }
                for (p in packages) {
                    tvStatus.text = "下载 [$tag] ${p.path.substringAfterLast('/')}"
                    val url = normalizeUrl(p.url)
                    val res = downloader.download(p.path, url, p.hash, p.size) { dl, total ->
                        val pct = if (total > 0) (dl * 100 / total).toInt() else 0
                        progressBar.progress = pct
                    }
                    if (res.ok) totalOk++ else {
                        totalFail++
                        tvStatus.text = "失败: ${p.path} -> ${res.message}"
                    }
                }
            }
            progressBar.visibility = View.GONE
            btnUpdate.isEnabled = true
            tvStatus.text = "资源更新完成: 成功 $totalOk, 失败 $totalFail\n目录: ${downloader.assetRoot.absolutePath}"
        }
    }

    /** 把签名 URL 规范化为可下载 http(s) 地址（CDN 基址来自运行时配置，可热改）。 */
    private fun normalizeUrl(raw: String): String {
        if (raw.startsWith("http://") || raw.startsWith("https://")) return raw
        val base = ApiClient.assetCdnBase
        if (raw.startsWith("asset://")) {
            return base.trimEnd('/') + "/" + raw.removePrefix("asset://")
        }
        return base.trimEnd('/') + "/" + raw.trimStart('/')
    }

    /**
     * 拉起官方游戏内核（独立安装包）。
     * 通过 intent extra 传递「全活动开启 / 跳过新手教程」开关——内核若识别则生效，
     * 不识别则安全忽略（符合"没有新手教程就算了"）。开关值来自后台下发配置。
     */
    private fun startGame() {
        val pkg = ApiClient.gamePackage
        val launch = packageManager.getLaunchIntentForPackage(pkg)
        if (launch == null) {
            tvStatus.text = "未检测到游戏内核 ($pkg)\n请先安装官方内核 APK"
            return
        }
        if (currentServer == null) {
            tvStatus.text = "请先选择区服"
            return
        }
        val f = cfg?.features
        launch.putExtra("all_activities_open", f?.allActivitiesOpen ?: true)
        launch.putExtra("skip_tutorial", f?.skipTutorial ?: true)
        launch.putExtra("offline_server_base", ApiClient.serverBase)
        // 区服信息传给内核（内核若识别则据此连对应逻辑服，不识别则安全忽略）。
        launch.putExtra("server_id", currentServer!!.id)
        launch.putExtra("server_name", currentServer!!.name)
        launch.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        startActivity(launch)
    }
}
