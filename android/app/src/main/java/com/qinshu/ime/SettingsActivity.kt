package com.qinshu.ime

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.content.res.Configuration
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.text.InputType
import android.view.View
import android.view.Window
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.inputmethod.InputMethodManager
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.Switch
import android.widget.TextView
import android.widget.Toast
import com.qinshu.ime.config.OneHandedMode
import com.qinshu.ime.config.PrefsManager
import com.qinshu.ime.config.QinTheme
import com.qinshu.ime.engine.LayoutMode
import com.qinshu.ime.engine.UserDictStore
import com.qinshu.ime.smart.AppUpdater
import com.qinshu.ime.smart.LanSyncManager
import java.io.File
import java.util.Locale
import kotlin.concurrent.thread

/**
 * 极简独立设置页（v1.1 升级版：新增键盘高度、单手模式、按键气泡预览与局域网每日增量同步）。
 */
class SettingsActivity : Activity() {

    private lateinit var prefs: PrefsManager
    private lateinit var userStore: UserDictStore
    private var pendingUpdateApk: File? = null
    private var updateBusy: Boolean = false
    private var updateStatusText: TextView? = null
    private var updateBtn: Button? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        requestWindowFeature(Window.FEATURE_NO_TITLE)
        super.onCreate(savedInstanceState)
        actionBar?.hide()
        prefs = PrefsManager(this)
        userStore = UserDictStore(this)

        val verName = runCatching {
            packageManager.getPackageInfo(packageName, 0).versionName ?: "1.1.1"
        }.getOrDefault("1.1.1")

        val d = resources.displayMetrics.density
        val pad = (20 * d).toInt()
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(pad, pad, pad, pad)
        }

        root.addView(TextView(this).apply {
            text = "Qin书输入法 v$verName"
            textSize = 22f
            setPadding(0, 0, 0, (12 * d).toInt())
        })

        // 1. 启用与权限引导
        root.addView(Button(this).apply {
            text = "1. 在系统设置中启用「Qin书输入法」"
            setOnClickListener { startActivity(Intent(Settings.ACTION_INPUT_METHOD_SETTINGS)) }
        })
        root.addView(Button(this).apply {
            text = "2. 切换当前输入法为「Qin书」"
            setOnClickListener {
                (getSystemService(INPUT_METHOD_SERVICE) as InputMethodManager).showInputMethodPicker()
            }
        })
        root.addView(Button(this).apply {
            text = "3. 开启「短信验证码」通知智能捕获（零短信权限）"
            setOnClickListener { startActivity(Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)) }
        })

        // 2. 核心功能开关
        root.addView(Switch(this).apply {
            text = "默认使用九宫格键盘（关闭则为 26 键全键盘）"
            isChecked = prefs.layoutMode == LayoutMode.T9
            setOnCheckedChangeListener { _, c -> prefs.layoutMode = if (c) LayoutMode.T9 else LayoutMode.QWERTY }
        })
        // 模糊音总开关 + 12 组细项开关（修改后输入法内实时生效，无需重新切换输入框）
        val fuzzyDetailBox = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            visibility = if (prefs.fuzzyEnabled) View.VISIBLE else View.GONE
            setPadding((16 * d).toInt(), 0, 0, (8 * d).toInt())
        }
        val fuzzyRuleLabels = listOf(
            "z_zh" to "z ↔ zh", "c_ch" to "c ↔ ch", "s_sh" to "s ↔ sh",
            "l_n" to "l ↔ n", "f_h" to "f ↔ h", "r_l" to "r ↔ l", "k_g" to "k ↔ g",
            "an_ang" to "an ↔ ang", "en_eng" to "en ↔ eng", "in_ing" to "in ↔ ing",
            "ian_iang" to "ian ↔ iang", "uan_uang" to "uan ↔ uang",
        )
        root.addView(Switch(this).apply {
            text = "开启拼音模糊音（平翘舌 / 前后鼻音 / l-n）"
            isChecked = prefs.fuzzyEnabled
            setOnCheckedChangeListener { _, c ->
                prefs.fuzzyEnabled = c
                fuzzyDetailBox.visibility = if (c) View.VISIBLE else View.GONE
            }
        })
        val currentRules = prefs.getFuzzyRules()
        fuzzyRuleLabels.forEach { (ruleKey, title) ->
            fuzzyDetailBox.addView(Switch(this).apply {
                text = "模糊音：$title"
                textSize = 13f
                isChecked = currentRules[ruleKey] == true
                setOnCheckedChangeListener { _, checked -> prefs.setFuzzyRule(ruleKey, checked) }
            })
        }
        root.addView(fuzzyDetailBox)
        root.addView(Switch(this).apply {
            text = "拼音候选栏智能联想微表情（Emoji）"
            isChecked = prefs.emojiSuggestionEnabled
            setOnCheckedChangeListener { _, c -> prefs.emojiSuggestionEnabled = c }
        })
        root.addView(Switch(this).apply {
            text = "剪贴板智能提取（验证码 / 网址 / Email / 手机 / 单号）"
            isChecked = prefs.clipboardSmartEnabled
            setOnCheckedChangeListener { _, c -> prefs.clipboardSmartEnabled = c }
        })
        root.addView(Switch(this).apply {
            text = "按键放大气泡预览"
            isChecked = prefs.keyPreviewEnabled
            setOnCheckedChangeListener { _, c -> prefs.keyPreviewEnabled = c }
        })
        root.addView(Switch(this).apply {
            text = "按键轻触震动反馈"
            isChecked = prefs.hapticEnabled
            setOnCheckedChangeListener { _, c -> prefs.hapticEnabled = c }
        })

        // 3. 键盘高度与单手模式
        root.addView(sectionTitle("键盘高度与单手模式", d))
        val heightRow = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        listOf("紧凑 88%" to 88, "标准 100%" to 100, "大键 115%" to 115).forEach { (lbl, pct) ->
            heightRow.addView(Button(this).apply {
                text = lbl
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
                setOnClickListener {
                    prefs.keyboardHeightPercent = pct
                    Toast.makeText(this@SettingsActivity, "键盘高度已设为 $lbl", Toast.LENGTH_SHORT).show()
                }
            })
        }
        root.addView(heightRow)

        val handRow = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        listOf("全宽" to OneHandedMode.OFF, "左手模式" to OneHandedMode.LEFT, "右手模式" to OneHandedMode.RIGHT).forEach { (lbl, mode) ->
            handRow.addView(Button(this).apply {
                text = lbl
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
                setOnClickListener {
                    prefs.oneHandedMode = mode
                    Toast.makeText(this@SettingsActivity, "已切换：$lbl", Toast.LENGTH_SHORT).show()
                }
            })
        }
        root.addView(handRow)

        // 4. 主题切换
        root.addView(sectionTitle("键盘主题（与桌面版三套配色同步）", d))
        for (theme in QinTheme.entries) {
            root.addView(Button(this).apply {
                text = "切换主题：${theme.displayName}"
                setOnClickListener {
                    prefs.themeId = theme.id
                    Toast.makeText(this@SettingsActivity, "已切换为 ${theme.displayName}", Toast.LENGTH_SHORT).show()
                }
            })
        }

        // 5. 局域网每日自动增量同步（零监听、零 WebDAV，1 电脑 + 多手机）
        root.addView(sectionTitle("局域网每日自动增量同步（与 Win11 桌面端互通）", d))
        root.addView(Switch(this).apply {
            text = "每天首次在 Wi-Fi 下打字时自动检查同步一次"
            isChecked = prefs.lanSyncEnabled
            setOnCheckedChangeListener { _, c -> prefs.lanSyncEnabled = c }
        })
        val pinInput = EditText(this).apply {
            hint = "电脑端 6 位配对码（见电脑端 config.json 的 lan_sync_pin）"
            inputType = InputType.TYPE_CLASS_NUMBER
            setText(prefs.lanSyncPin)
        }
        val ipInput = EditText(this).apply {
            hint = "电脑局域网 IP（留空则自动发现，如 192.168.2.10）"
            setText(prefs.lanPeerIp)
        }
        fun formatSyncStatus(): String {
            val today = LanSyncManager.todayString()
            val gateLabel = when {
                prefs.lanLastSuccessDate == today -> "今日已连上电脑完成检查（明天再自动检）"
                prefs.lanMissDate == today && prefs.lanMissCount > 0 ->
                    "今日暂未找到电脑（当前 Wi-Fi 已试 ${prefs.lanMissCount}/${LanSyncManager.MAX_MISSES_PER_NET} 次，切网或冷却后重试）"
                else -> "今日尚未同步"
            }
            return "状态：$gateLabel\n最近记录：${prefs.lanLastSyncSummary}"
        }
        val statusText = TextView(this).apply {
            text = formatSyncStatus()
            textSize = 12.5f
            setPadding(0, (4 * d).toInt(), 0, (8 * d).toInt())
        }
        root.addView(pinInput)
        root.addView(ipInput)
        root.addView(statusText)
        root.addView(Button(this).apply {
            text = "保存配对码并立即手动同步一次"
            setOnClickListener {
                prefs.lanSyncPin = pinInput.text.toString()
                prefs.lanPeerIp = ipInput.text.toString()
                Toast.makeText(this@SettingsActivity, "正在局域网增量同步…", Toast.LENGTH_SHORT).show()
                thread {
                    val res = LanSyncManager.syncNowManual(this@SettingsActivity, prefs, userStore)
                    runOnUiThread {
                        statusText.text = formatSyncStatus()
                        Toast.makeText(this@SettingsActivity, res.message, Toast.LENGTH_LONG).show()
                    }
                }
            }
        })

        // 6. 应用更新（在线检查新版）
        val curVer = currentAppVersionName()
        root.addView(sectionTitle("应用更新（在线检查新版）", d))
        val updStatus = TextView(this).apply {
            text = "当前版本：v$curVer（固定正式签名，可直接覆盖升级不丢词库）"
            textSize = 12.5f
            setPadding(0, (2 * d).toInt(), 0, (6 * d).toInt())
        }
        updateStatusText = updStatus
        val updBtn = Button(this).apply {
            text = "检查更新"
            setOnClickListener { startCheckUpdate(curVer) }
        }
        updateBtn = updBtn
        root.addView(updStatus)
        root.addView(updBtn)

        // 7. 本地文件手动导入桌面词频
        root.addView(Button(this).apply {
            text = "从本地文件手动导入桌面版 user_dict.json"
            setOnClickListener {
                val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                    addCategory(Intent.CATEGORY_OPENABLE)
                    type = "*/*"
                }
                startActivityForResult(intent, REQ_IMPORT_USER_DICT)
            }
        })

        // 8. 个人常用词库：直接输入词语+拼音，写入应用私有 SQLite，覆盖升级不丢
        root.addView(sectionTitle("个人常用词库（升级不丢）", d))
        val userWordInput = EditText(this).apply { hint = "词语，例如：锶 / 盘中监控" }
        val userPinyinInput = EditText(this).apply { hint = "拼音，例如：si / panzhongjiankong" }
        val userWeightInput = EditText(this).apply {
            hint = "权重（选填，默认 3000）"
            inputType = InputType.TYPE_CLASS_NUMBER
        }
        val userDictStatus = TextView(this).apply {
            text = "已添加 ${userStore.countPinyinEntries()} 条个人词条"
            textSize = 12.5f
            setPadding(0, (2 * d).toInt(), 0, (6 * d).toInt())
        }
        root.addView(userWordInput)
        root.addView(userPinyinInput)
        root.addView(userWeightInput)
        root.addView(userDictStatus)
        root.addView(Button(this).apply {
            text = "添加 / 更新个人词条"
            setOnClickListener {
                val word = userWordInput.text.toString().trim()
                val pinyin = userPinyinInput.text.toString().trim()
                val weight = userWeightInput.text.toString().trim().toIntOrNull() ?: 3000
                if (word.isEmpty() || pinyin.isEmpty()) {
                    Toast.makeText(this@SettingsActivity, "请填写词语和拼音", Toast.LENGTH_SHORT).show()
                    return@setOnClickListener
                }
                if (userStore.addPinyinEntry(word, pinyin, weight)) {
                    prefs.bumpUserDictRevision()
                    userStore.trimCache()
                    userDictStatus.text = "已添加 ${userStore.countPinyinEntries()} 条个人词条"
                    userWordInput.text.clear()
                    userPinyinInput.text.clear()
                    userWeightInput.text.clear()
                    Toast.makeText(this@SettingsActivity, "已添加，输入 $pinyin 即可选用", Toast.LENGTH_LONG).show()
                } else {
                    Toast.makeText(this@SettingsActivity, "添加失败", Toast.LENGTH_SHORT).show()
                }
            }
        })

        val scroll = ScrollView(this).apply {
            clipToPadding = false
            addView(root)
        }
        scroll.setOnApplyWindowInsetsListener { v, insets ->
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                val bars = insets.getInsets(
                    WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout(),
                )
                v.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            } else {
                @Suppress("DEPRECATION")
                v.setPadding(
                    insets.systemWindowInsetLeft,
                    insets.systemWindowInsetTop,
                    insets.systemWindowInsetRight,
                    insets.systemWindowInsetBottom,
                )
            }
            insets
        }
        setContentView(scroll)
        scroll.requestApplyInsets()

        val isNight = (resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            window.insetsController?.setSystemBarsAppearance(
                if (isNight) 0 else WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS,
                WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS,
            )
        } else {
            @Suppress("DEPRECATION")
            window.decorView.systemUiVisibility = if (isNight) {
                0
            } else {
                View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR
            }
        }
    }

    private fun currentAppVersionName(): String = runCatching {
        @Suppress("DEPRECATION")
        packageManager.getPackageInfo(packageName, 0).versionName
    }.getOrNull()?.takeIf { it.isNotBlank() } ?: "1.1.12"

    private fun setUpdateUiBusy(busy: Boolean, status: String? = null) {
        updateBusy = busy
        updateBtn?.isEnabled = !busy
        if (status != null) {
            updateStatusText?.text = status
        }
    }

    private fun startCheckUpdate(curVer: String) {
        if (updateBusy) return
        setUpdateUiBusy(true, "正在检查最新版本…")
        thread {
            val res = AppUpdater.checkLatest(curVer)
            runOnUiThread {
                if (isFinishing || isDestroyed) return@runOnUiThread
                res.onFailure { e ->
                    setUpdateUiBusy(false, "检查更新失败：${e.message}")
                    AlertDialog.Builder(this)
                        .setTitle("检查更新失败")
                        .setMessage("无法连接到 GitHub Releases：${e.message}\n\n是否打开下载页面手动查看？")
                        .setPositiveButton("打开 Releases 页面") { _, _ ->
                            runCatching {
                                startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(AppUpdater.RELEASES_PAGE_URL)))
                            }
                        }
                        .setNegativeButton("关闭", null)
                        .show()
                }.onSuccess { (info, hasUpdate) ->
                    setUpdateUiBusy(
                        false,
                        if (hasUpdate) "发现新版本：${info.tagName}（当前 v$curVer）" else "当前已是最新版本 (v$curVer)",
                    )
                    if (!hasUpdate) {
                        Toast.makeText(this, "当前已是最新版本 (v$curVer)", Toast.LENGTH_SHORT).show()
                        return@onSuccess
                    }
                    val notes = info.body.trim().let { if (it.length > 350) it.take(350) + "..." else it }
                    val msg = buildString {
                        append("当前版本：v").append(curVer).append('\n')
                        append("最新版本：").append(info.tagName).append('\n')
                        if (notes.isNotEmpty()) {
                            append('\n').append(notes).append('\n')
                        }
                        append("\n下载完成后可直接覆盖安装，个人词库与配对码完整保留。")
                    }
                    AlertDialog.Builder(this)
                        .setTitle("发现新版本 ${info.tagName}")
                        .setMessage(msg)
                        .setPositiveButton("立即下载并更新") { _, _ -> startDownloadAndInstall(info) }
                        .setNegativeButton("稍后", null)
                        .show()
                }
            }
        }
    }

    private fun startDownloadAndInstall(info: AppUpdater.ReleaseInfo) {
        if (updateBusy) return
        setUpdateUiBusy(true, "正在连接下载 ${info.tagName}…")
        thread {
            val res = AppUpdater.downloadApk(this, info) { downloaded, total ->
                val text = if (total > 0) {
                    val pct = ((downloaded * 100) / total).toInt().coerceIn(0, 100)
                    String.format(
                        Locale.US,
                        "正在下载更新… %d%% (%.1f / %.1f MB)",
                        pct,
                        downloaded / 1_048_576.0,
                        total / 1_048_576.0,
                    )
                } else {
                    String.format(Locale.US, "正在下载更新… %.1f MB", downloaded / 1_048_576.0)
                }
                runOnUiThread {
                    if (!isFinishing && !isDestroyed) {
                        updateStatusText?.text = text
                    }
                }
            }
            runOnUiThread {
                if (isFinishing || isDestroyed) return@runOnUiThread
                res.onFailure { e ->
                    setUpdateUiBusy(false, "下载失败：${e.message}")
                    Toast.makeText(this, "下载更新失败：${e.message}", Toast.LENGTH_LONG).show()
                }.onSuccess { apkFile ->
                    setUpdateUiBusy(false, "下载完成 (${info.tagName})，正在启动安装程序…")
                    launchApkInstall(apkFile)
                }
            }
        }
    }

    private fun launchApkInstall(apkFile: File) {
        if (!AppUpdater.canInstallPackages(this)) {
            pendingUpdateApk = apkFile
            Toast.makeText(this, "请先开启「允许来自此来源的应用」，开启后将自动继续安装", Toast.LENGTH_LONG).show()
            val intent = Intent(
                Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                Uri.parse("package:$packageName"),
            )
            @Suppress("DEPRECATION")
            startActivityForResult(intent, REQ_UNKNOWN_SOURCES)
            return
        }
        pendingUpdateApk = null
        runCatching {
            startActivity(AppUpdater.buildInstallIntent(apkFile))
        }.onFailure { e ->
            updateStatusText?.text = "拉起安装器失败：${e.message}"
            Toast.makeText(this, "拉起安装器失败：${e.message}", Toast.LENGTH_LONG).show()
        }
    }

    private fun sectionTitle(title: String, d: Float): TextView = TextView(this).apply {
        text = title
        textSize = 15f
        setPadding(0, (16 * d).toInt(), 0, (6 * d).toInt())
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == REQ_IMPORT_USER_DICT && resultCode == RESULT_OK) {
            val uri: Uri = data?.data ?: return
            runCatching {
                contentResolver.openInputStream(uri)?.bufferedReader()?.use { it.readText() } ?: ""
            }.onSuccess { text ->
                val count = userStore.importDesktopUserDictJson(text)
                Toast.makeText(this, "已成功导入 $count 条桌面高频词条！", Toast.LENGTH_LONG).show()
            }.onFailure { e ->
                Toast.makeText(this, "导入失败：${e.message}", Toast.LENGTH_LONG).show()
            }
        } else if (requestCode == REQ_UNKNOWN_SOURCES) {
            val apk = pendingUpdateApk
            if (apk != null && apk.isFile && AppUpdater.canInstallPackages(this)) {
                launchApkInstall(apk)
            }
        }
    }

    override fun onDestroy() {
        userStore.close()
        super.onDestroy()
    }

    companion object {
        private const val REQ_IMPORT_USER_DICT = 1001
        private const val REQ_UNKNOWN_SOURCES = 1002
    }
}
