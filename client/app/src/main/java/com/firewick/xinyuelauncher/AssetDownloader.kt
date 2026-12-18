package com.firewick.xinyuelauncher

import android.content.Context
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.io.RandomAccessFile
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import javax.crypto.Cipher
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.SecretKeySpec

/**
 * 资源分包下载器（App 内下载，类蛋仔/王者）。
 *
 * 严格遵守职责边界（用户组件表）：
 *  - 只做「单个已签名 URL 的下载 + 断点续传 + 校验 + 解密落盘」这一层执行器；
 *  - 「下什么、按什么顺序」由服务端 /asset/next 调度；这里不维护下载队列语义；
 *  - 资源落到应用私有目录 noBackupFilesDir（不进公共存储、不进相册）。
 *
 * 磁盘上保留密文，加载时由游戏内核在内存流中解密（Decryptor 职责）；
 * 本类提供 verifyAndDecryptTo() 供加载前解密到内存，密钥来自运行时鉴权接口，
 * 绝不硬编码在源码。
 */
class AssetDownloader(private val context: Context) {
    private val client = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .build()

    /** 资源根：应用私有、不参与备份的目录 */
    val assetRoot: File
        get() = File(context.noBackupFilesDir, "assets").apply { mkdirs() }

    data class DownloadResult(val ok: Boolean, val file: File?, val message: String)

    /**
     * 下载单个资源包，支持断点续传（HTTP Range）与 sha256 校验。
     * @param relPath 形如 bundles/base/xxx.ab
     * @param url 完整签名 URL
     * @param expectSha256 服务端下发的真实 sha256（http 下载用 sha256；官方 md5 兼容另见 verifyMd5）
     * @param onProgress 进度回调 (downloadedBytes, totalBytes)
     */
    suspend fun download(
        relPath: String,
        url: String,
        expectSha256: String,
        expectSize: Long,
        onProgress: ((Long, Long) -> Unit)? = null
    ): DownloadResult = withContext(Dispatchers.IO) {
        try {
            val target = File(assetRoot, relPath).apply { parentFile?.mkdirs() }
            val tmp = File(target.absolutePath + ".part")

            // 断点续传：已下载的部分字节数
            var downloaded = if (tmp.exists()) tmp.length() else 0L
            // 若临时文件已超过预期尺寸，视为损坏，重来
            if (expectSize > 0 && downloaded > expectSize) {
                tmp.delete(); downloaded = 0
            }

            val builder = Request.Builder().url(url)
            if (downloaded > 0) builder.header("Range", "bytes=$downloaded-")
            val resp = client.newCall(builder.build()).execute()
            resp.use { r ->
                if (!r.isSuccessful && r.code != 206) {
                    return@withContext DownloadResult(false, null, "HTTP ${r.code}")
                }
                val body = r.body ?: return@withContext DownloadResult(false, null, "空响应体")
                val append = r.code == 206
                val mode = if (append) "rws" else "rws"
                RandomAccessFile(tmp, mode).use { raf ->
                    if (append) raf.seek(downloaded) else { raf.setLength(0); downloaded = 0 }
                    val buf = ByteArray(64 * 1024)
                    var n: Int
                    while (body.byteStream().read(buf).also { n = it } != -1) {
                        raf.write(buf, 0, n)
                        downloaded += n
                        onProgress?.invoke(downloaded, expectSize)
                    }
                }
            }

            // 完整性校验：sha256
            val actual = sha256File(tmp)
            if (expectSha256.isNotBlank() && !actual.equals(expectSha256, ignoreCase = true)) {
                tmp.delete()
                return@withContext DownloadResult(false, null, "sha256 校验失败: $actual")
            }
            if (expectSize > 0 && tmp.length() != expectSize) {
                tmp.delete()
                return@withContext DownloadResult(false, null, "大小不符: ${tmp.length()} != $expectSize")
            }

            // 原子落盘
            if (target.exists()) target.delete()
            if (!tmp.renameTo(target)) {
                return@withContext DownloadResult(false, null, "落盘重命名失败")
            }
            DownloadResult(true, target, "完成 ${target.length()} 字节")
        } catch (e: Exception) {
            DownloadResult(false, null, "异常: ${e.message}")
        }
    }

    /** 本地已完成包的 hash 集合（供 /asset/next 的 done 参数） */
    fun doneHashes(tag: String): Set<String> {
        val dir = File(assetRoot, "bundles/$tag")
        if (!dir.exists()) return emptySet()
        return dir.listFiles()?.filter { it.isFile && !it.name.endsWith(".part") }
            ?.map { sha256File(it) }?.toSet() ?: emptySet()
    }

    /**
     * 解密到内存字节流：磁盘始终密文，加载时解密（Decryptor 职责）。
     * AES-256-GCM，前 12 字节为 IV，其后为密文+tag。
     * keyHex 来自运行时鉴权接口，不硬编码。
     */
    fun decryptToBytes(file: File, keyHex: String): ByteArray? {
        return try {
            val key = hexDecode(keyHex)
            val all = file.readBytes()
            if (all.size < 28) return null
            val iv = all.copyOfRange(0, 12)
            val cipherText = all.copyOfRange(12, all.size)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.DECRYPT_MODE, SecretKeySpec(key, "AES"), GCMParameterSpec(128, iv))
            cipher.doFinal(cipherText)
        } catch (e: Exception) { null }
    }

    private fun sha256File(f: File): String {
        val md = MessageDigest.getInstance("SHA-256")
        f.inputStream().use { input ->
            val buf = ByteArray(64 * 1024)
            var n: Int
            while (input.read(buf).also { n = it } != -1) md.update(buf, 0, n)
        }
        return md.digest().joinToString("") { "%02x".format(it) }
    }

    private fun hexDecode(s: String): ByteArray {
        val clean = s.removePrefix("0x")
        return ByteArray(clean.length / 2) { clean.substring(it * 2, it * 2 + 2).toInt(16).toByte() }
    }
}
