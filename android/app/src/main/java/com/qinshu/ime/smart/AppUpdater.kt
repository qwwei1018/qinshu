package com.qinshu.ime.smart

import android.content.Context
import android.content.Intent
import android.os.Build
import org.json.JSONArray
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest

/**
 * 安卓端在线检查更新与 APK 下载安装器（纯原生 HttpURLConnection，零第三方依赖）。
 * 仅在用户主动点击「检查更新」时请求 GitHub Releases，日常打字完全不联网。
 */
object AppUpdater {

    const val RELEASES_API_URL = "https://api.github.com/repos/qwwei1018/qinshu/releases?per_page=20"
    const val RELEASES_PAGE_URL = "https://github.com/qwwei1018/qinshu/releases"
    private const val MIN_APK_BYTES = 1_000_000L

    data class ReleaseInfo(
        val tagName: String,
        val version: String,
        val name: String,
        val body: String,
        val htmlUrl: String,
        val apkName: String,
        val apkUrl: String,
        val apkSize: Long,
        val sha256Url: String,
    )

    internal fun extractAndroidVersion(tag: String): String? {
        val t = tag.trim()
        return if (t.startsWith("android-v", ignoreCase = true)) {
            t.substring("android-v".length).trim().takeIf { it.isNotEmpty() }
        } else {
            null
        }
    }

    internal fun compareVersions(a: String, b: String): Int {
        val pa = parseParts(a)
        val pb = parseParts(b)
        val n = maxOf(pa.size, pb.size)
        for (i in 0 until n) {
            val va = pa.getOrElse(i) { 0 }
            val vb = pb.getOrElse(i) { 0 }
            if (va < vb) return -1
            if (va > vb) return 1
        }
        return 0
    }

    private fun parseParts(v: String): List<Int> {
        var s = v.trim()
        if (s.startsWith("android-v", ignoreCase = true)) {
            s = s.substring("android-v".length)
        } else if (s.startsWith("v", ignoreCase = true)) {
            s = s.substring(1)
        }
        val dash = s.indexOfAny(charArrayOf('-', '+'))
        if (dash >= 0) s = s.substring(0, dash)
        if (s.isEmpty()) return listOf(0)
        return s.split('.').map { it.trim().toIntOrNull() ?: 0 }
    }

    internal fun pickLatestRelease(releases: List<ReleaseInfo>): ReleaseInfo? {
        var best: ReleaseInfo? = null
        for (rel in releases) {
            if (best == null || compareVersions(rel.version, best.version) > 0) {
                best = rel
            }
        }
        return best
    }

    fun checkLatest(currentVersion: String): Result<Pair<ReleaseInfo, Boolean>> = runCatching {
        val conn = (URL(RELEASES_API_URL).openConnection() as HttpURLConnection).apply {
            requestMethod = "GET"
            connectTimeout = 12_000
            readTimeout = 15_000
            setRequestProperty("Accept", "application/vnd.github+json")
            setRequestProperty("User-Agent", "QinShu-Android/$currentVersion")
        }
        try {
            val code = conn.responseCode
            if (code !in 200..299) {
                error("GitHub 返回 HTTP $code")
            }
            val text = conn.inputStream.bufferedReader().use { it.readText() }
            val arr = JSONArray(text)
            val list = ArrayList<ReleaseInfo>()
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                if (obj.optBoolean("draft", false) || obj.optBoolean("prerelease", false)) continue
                val tag = obj.optString("tag_name", "")
                val ver = extractAndroidVersion(tag) ?: continue
                val assets = obj.optJSONArray("assets") ?: continue
                var apkName = ""
                var apkUrl = ""
                var apkSize = 0L
                var shaUrl = ""
                for (j in 0 until assets.length()) {
                    val a = assets.optJSONObject(j) ?: continue
                    val n = a.optString("name", "")
                    val u = a.optString("browser_download_url", "")
                    if (n.endsWith(".apk", ignoreCase = true) && u.isNotEmpty()) {
                        apkName = n
                        apkUrl = u
                        apkSize = a.optLong("size", 0L)
                    } else if (n.endsWith(".apk.sha256", ignoreCase = true) && u.isNotEmpty()) {
                        shaUrl = u
                    }
                }
                if (apkUrl.isEmpty()) continue
                list.add(
                    ReleaseInfo(
                        tagName = tag,
                        version = ver,
                        name = obj.optString("name", tag),
                        body = obj.optString("body", ""),
                        htmlUrl = obj.optString("html_url", RELEASES_PAGE_URL),
                        apkName = apkName,
                        apkUrl = apkUrl,
                        apkSize = apkSize,
                        sha256Url = shaUrl,
                    ),
                )
            }
            val best = pickLatestRelease(list) ?: error("未找到可用的 Android 安装包")
            best to (compareVersions(best.version, currentVersion) > 0)
        } finally {
            conn.disconnect()
        }
    }

    private fun openFollowingRedirects(urlStr: String, userAgent: String, timeoutMs: Int): HttpURLConnection {
        var cur = urlStr
        repeat(5) {
            val conn = (URL(cur).openConnection() as HttpURLConnection).apply {
                instanceFollowRedirects = false
                connectTimeout = 15_000
                readTimeout = timeoutMs
                setRequestProperty("User-Agent", userAgent)
            }
            val code = conn.responseCode
            if (code in 300..399) {
                val loc = conn.getHeaderField("Location").orEmpty()
                conn.disconnect()
                if (loc.isEmpty()) error("重定向地址为空 (HTTP $code)")
                cur = URL(URL(cur), loc).toString()
            } else {
                return conn
            }
        }
        error("下载重定向次数过多")
    }

    fun downloadApk(
        context: Context,
        info: ReleaseInfo,
        onProgress: (downloadedBytes: Long, totalBytes: Long) -> Unit,
    ): Result<File> = runCatching {
        val updatesDir = File(context.cacheDir, ApkFileProvider.UPDATES_DIR).apply { mkdirs() }
        updatesDir.listFiles()?.forEach { old -> runCatching { old.delete() } }

        val safeName = File(info.apkName).name.ifBlank { "QinShu-IME-update.apk" }
        val dst = File(updatesDir, safeName)
        val part = File(updatesDir, "$safeName.part")

        val conn = openFollowingRedirects(info.apkUrl, "QinShu-Android/${info.version}", 60_000)
        try {
            val code = conn.responseCode
            if (code !in 200..299) {
                error("下载失败：HTTP $code")
            }
            val total = conn.contentLengthLong.takeIf { it > 0 } ?: info.apkSize
            var downloaded = 0L
            var lastNotify = 0L
            val buf = ByteArray(16 * 1024)
            conn.inputStream.use { input ->
                FileOutputStream(part).use { out ->
                    while (true) {
                        val n = input.read(buf)
                        if (n <= 0) break
                        out.write(buf, 0, n)
                        downloaded += n
                        val now = System.currentTimeMillis()
                        if (now - lastNotify >= 150L) {
                            lastNotify = now
                            onProgress(downloaded, total)
                        }
                    }
                }
            }
            onProgress(downloaded, total)
        } finally {
            conn.disconnect()
        }

        if (part.length() < MIN_APK_BYTES) {
            part.delete()
            error("安装包体积异常 (${part.length()} 字节)")
        }
        val hdr = ByteArray(2)
        val readHdr = FileInputStream(part).use { it.read(hdr) }
        if (readHdr != 2 || hdr[0] != 'P'.code.toByte() || hdr[1] != 'K'.code.toByte()) {
            part.delete()
            error("下载文件不是有效的 APK 安装包")
        }

        if (info.sha256Url.isNotBlank()) {
            val expectedHash = fetchExpectedSha256(info.sha256Url, info.version)
            if (expectedHash != null) {
                val actualHash = sha256Hex(part)
                if (!actualHash.equals(expectedHash, ignoreCase = true)) {
                    part.delete()
                    error("APK 校验失败（SHA-256 不匹配），请重试")
                }
            }
        }

        if (dst.exists()) dst.delete()
        if (!part.renameTo(dst)) {
            part.delete()
            error("保存更新文件失败")
        }
        dst
    }

    private fun fetchExpectedSha256(urlStr: String, version: String): String? = runCatching {
        val conn = openFollowingRedirects(urlStr, "QinShu-Android/$version", 15_000)
        try {
            if (conn.responseCode !in 200..299) return null
            val txt = conn.inputStream.bufferedReader().use { it.readText() }.trim()
            val token = txt.split(Regex("\\s+")).firstOrNull().orEmpty()
            if (token.length == 64 && token.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }) {
                token
            } else {
                null
            }
        } finally {
            conn.disconnect()
        }
    }.getOrNull()

    private fun sha256Hex(file: File): String {
        val md = MessageDigest.getInstance("SHA-256")
        val buf = ByteArray(16 * 1024)
        FileInputStream(file).use { input ->
            while (true) {
                val n = input.read(buf)
                if (n <= 0) break
                md.update(buf, 0, n)
            }
        }
        return md.digest().joinToString("") { "%02x".format(it) }
    }

    fun canInstallPackages(context: Context): Boolean =
        Build.VERSION.SDK_INT < Build.VERSION_CODES.O || context.packageManager.canRequestPackageInstalls()

    fun buildInstallIntent(apkFile: File): Intent = Intent(Intent.ACTION_VIEW).apply {
        setDataAndType(ApkFileProvider.uriFor(apkFile), "application/vnd.android.package-archive")
        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
    }
}
