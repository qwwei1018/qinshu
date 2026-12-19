package com.qinshu.ime

import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.content.res.Configuration
import android.inputmethodservice.InputMethodService
import android.os.Build
import android.os.SystemClock
import android.text.InputType
import android.view.KeyCharacterMap
import android.view.KeyEvent
import android.view.View
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.inputmethod.EditorInfo
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.Toast
import com.qinshu.ime.config.OneHandedMode
import com.qinshu.ime.config.PrefsManager
import com.qinshu.ime.engine.Candidate
import com.qinshu.ime.engine.CapsuleType
import com.qinshu.ime.engine.InputFieldPolicy
import com.qinshu.ime.engine.LanguageMode
import com.qinshu.ime.engine.LayoutMode
import com.qinshu.ime.engine.PinyinEngine
import com.qinshu.ime.engine.QDictReader
import com.qinshu.ime.engine.SmartCapsule
import com.qinshu.ime.engine.SmartRecognizer
import com.qinshu.ime.engine.UserDictStore
import com.qinshu.ime.smart.ClipboardStore
import com.qinshu.ime.smart.LanSyncManager
import com.qinshu.ime.smart.SmartCapsuleBus
import com.qinshu.ime.ui.CandidateBarView
import com.qinshu.ime.ui.ClipboardPanelView
import com.qinshu.ime.ui.EmojiPanelView
import com.qinshu.ime.ui.KeyboardCanvasView
import com.qinshu.ime.ui.KeyboardPage
import com.qinshu.ime.ui.SymbolPanelView

class QinShuImeService : InputMethodService() {

    private lateinit var prefs: PrefsManager
    private lateinit var dictReader: QDictReader
    private lateinit var userStore: UserDictStore
    private lateinit var clipboardStore: ClipboardStore
    private lateinit var engine: PinyinEngine

    private var rootLayout: LinearLayout? = null
    private var candidateBar: CandidateBarView? = null
    private var panelContainer: FrameLayout? = null
    private var keyboardView: KeyboardCanvasView? = null
    private var emojiPanel: EmojiPanelView? = null
    private var clipboardPanel: ClipboardPanelView? = null
    private var symbolPanel: SymbolPanelView? = null

    private var activePanel: String = "keyboard" // "keyboard" | "emoji" | "clipboard" | "symbol"
    private var lastClipSignature: String = ""
    private val activeCapsules = ArrayList<SmartCapsule>(4)
    private var isPasswordField = false
    private var isNumericField = false
    private var isNoSuggestionsField = false
    private var lastFieldPackage: String? = null
    private var lastFieldInputType: Int = 0
    private var lastDirectNumCommitMs: Long = 0L
    private var lastWasNumPage: Boolean = false

    /** 成对符号上屏后自动把光标移入中间 */
    private val pairedSymbols = setOf(
        "“”", "‘’", "（）", "【】", "《》", "「」", "『』", "〈〉",
        "()", "[]", "{}", "<>", "''", "\"\"",
    )

    /** 设置页修改模糊音总开关/细项后立即热更新引擎，无需重新聚焦输入框或重启输入法 */
    private val spListener = SharedPreferences.OnSharedPreferenceChangeListener { _, key ->
        if (key == "fuzzy_enabled" || key?.startsWith("fuzzy_") == true) {
            engine.fuzzyEnabled = prefs.fuzzyEnabled
            engine.fuzzyRules = prefs.getFuzzyRules()
            if (engine.hasBuffer()) updateCandidatesFromEngine()
        }
        if (key == "user_dict_revision") {
            userStore.trimCache()
            if (engine.hasBuffer()) updateCandidatesFromEngine()
        }
    }

    override fun onCreate() {
        super.onCreate()
        prefs = PrefsManager(this)
        dictReader = QDictReader.openFromAssets(this)
        userStore = UserDictStore(this)
        clipboardStore = ClipboardStore(this)
        engine = PinyinEngine(dictReader, userStore).apply {
            layoutMode = prefs.layoutMode
            fuzzyEnabled = prefs.fuzzyEnabled
            fuzzyRules = prefs.getFuzzyRules()
            emojiSuggestionEnabled = prefs.emojiSuggestionEnabled
        }
        SmartCapsuleBus.setListener { capsule ->
            rootLayout?.post {
                activeCapsules.removeAll { it.type == capsule.type || it.isExpired() }
                activeCapsules.add(0, capsule)
                refreshIdleBarIfNeeded()
            }
        }
        prefs.registerOnChangeListener(spListener)
    }

    override fun onCreateInputView(): View {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setOnApplyWindowInsetsListener { v, insets ->
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    val nav = insets.getInsets(
                        WindowInsets.Type.navigationBars() or WindowInsets.Type.displayCutout(),
                    )
                    v.setPadding(nav.left, 0, nav.right, nav.bottom)
                }
                insets
            }
            addOnAttachStateChangeListener(object : View.OnAttachStateChangeListener {
                override fun onViewAttachedToWindow(v: View) {
                    v.requestApplyInsets()
                }
                override fun onViewDetachedFromWindow(v: View) = Unit
            })
        }
        val bar = CandidateBarView(this).apply {
            listener = object : CandidateBarView.Listener {
                override fun onCandidateClick(cand: Candidate, index: Int) = commitCandidate(cand, index)
                override fun onCandidateLongClick(cand: Candidate) {
                    if (cand.source == "pinyin" || cand.source == "t9" || cand.source == "english") {
                        val src = if (cand.source == "t9") "pinyin" else cand.source
                        userStore.pinWord(src, cand.code, cand.text, true)
                        Toast.makeText(this@QinShuImeService, "已置顶常用词：${cand.text}", Toast.LENGTH_SHORT).show()
                        updateCandidatesFromEngine()
                    }
                }
                override fun onCapsuleClick(capsule: SmartCapsule) {
                    currentInputConnection?.commitText(capsule.text, 1)
                    activeCapsules.remove(capsule)
                    if (capsule.type == CapsuleType.OTP) SmartCapsuleBus.clearOtp()
                    refreshIdleBarIfNeeded()
                }
                override fun onOpenEmoji() = toggleOverlayPanel("emoji")
                override fun onOpenSymbol() = toggleOverlayPanel("symbol")
                override fun onOpenClipboard() = toggleOverlayPanel("clipboard")
                override fun onToggleLayout() = toggleLayoutMode()
                override fun onOpenSettings() {
                    startActivity(
                        Intent(this@QinShuImeService, SettingsActivity::class.java).apply {
                            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                        },
                    )
                }
            }
        }
        val container = FrameLayout(this)
        val kb = KeyboardCanvasView(this).apply {
            hapticEnabled = prefs.hapticEnabled
            listener = object : KeyboardCanvasView.Listener {
                override fun onChar(ch: Char) = handleCharInput(ch)
                override fun onBackspace() = handleBackspace()
                override fun onClearBuffer() {
                    val hadBuffer = engine.hasBuffer()
                    engine.clear()
                    engine.resetPhraseContext()
                    if (hadBuffer) {
                        currentInputConnection?.setComposingText("", 1)
                        currentInputConnection?.finishComposingText()
                    }
                    updateCandidatesFromEngine()
                }
                override fun onEnter() = handleEnter()
                override fun onSpace() = handleSpace()
                override fun onMoveCursor(delta: Int) {
                    val key = if (delta > 0) KeyEvent.KEYCODE_DPAD_RIGHT else KeyEvent.KEYCODE_DPAD_LEFT
                    sendDownUpKeyEvents(key)
                }
                override fun onToggleLanguage() = toggleLanguageMode()
                override fun onToggleLayout() = toggleLayoutMode()
                override fun onToggleEmojiPanel() = toggleOverlayPanel("emoji")
                override fun onToggleSymbolPanel() = toggleOverlayPanel("symbol")
                override fun onSelectT9Syllable(syl: String) {
                    engine.lockT9Syllable(syl)
                    updateCandidatesFromEngine()
                }
                override fun onExitOneHanded() {
                    prefs.oneHandedMode = OneHandedMode.OFF
                    applyDisplayPrefs()
                }
                override fun onNumPageChanged(isNumPage: Boolean) {
                    if (engine.hasBuffer()) {
                        if (isNumPage) {
                            val top = engine.query().candidates.firstOrNull()
                            if (top != null) commitCandidate(top, 0) else commitRawBuffer()
                        } else {
                            commitRawBuffer()
                        }
                    }
                    engine.numMode = isNumPage
                    lastWasNumPage = isNumPage
                }
            }
        }
        container.addView(kb)
        root.addView(bar)
        root.addView(container)

        rootLayout = root
        candidateBar = bar
        panelContainer = container
        keyboardView = kb
        applyCurrentTheme()
        applyDisplayPrefs()
        kb.setState(engine.layoutMode, engine.languageMode)
        return root
    }

    override fun onStartInputView(info: EditorInfo?, restarting: Boolean) {
        super.onStartInputView(info, restarting)
        engine.layoutMode = prefs.layoutMode
        engine.fuzzyEnabled = prefs.fuzzyEnabled
        engine.fuzzyRules = prefs.getFuzzyRules()
        engine.emojiSuggestionEnabled = prefs.emojiSuggestionEnabled
        // 宿主打断/跳格触发 restartInput 时可能未先调用 onFinishInputView，先清空旧缓冲避免串字
        if (engine.hasBuffer()) {
            engine.clear()
            engine.resetPhraseContext()
        }
        keyboardView?.hapticEnabled = prefs.hapticEnabled
        LanSyncManager.tryDailyAutoSync(applicationContext, prefs, userStore)

        val inputType = info?.inputType ?: 0
        val inputClass = inputType and InputType.TYPE_MASK_CLASS
        val variation = inputType and InputType.TYPE_MASK_VARIATION
        isNumericField = inputClass == InputType.TYPE_CLASS_NUMBER ||
            inputClass == InputType.TYPE_CLASS_PHONE ||
            inputClass == InputType.TYPE_CLASS_DATETIME
        val isNumberPassword = inputClass == InputType.TYPE_CLASS_NUMBER &&
            variation == InputType.TYPE_NUMBER_VARIATION_PASSWORD
        val isTextPassword = inputClass == InputType.TYPE_CLASS_TEXT && (
            variation == InputType.TYPE_TEXT_VARIATION_PASSWORD ||
                variation == InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD ||
                variation == InputType.TYPE_TEXT_VARIATION_WEB_PASSWORD
            )
        isPasswordField = isTextPassword || isNumberPassword
        isNoSuggestionsField = inputClass == InputType.TYPE_CLASS_TEXT &&
            (inputType and InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS) != 0

        val pkg = info?.packageName
        val samePkgAndType = pkg != null && pkg == lastFieldPackage && inputType == lastFieldInputType
        val elapsedMs = if (lastDirectNumCommitMs > 0L) {
            SystemClock.uptimeMillis() - lastDirectNumCommitMs
        } else {
            Long.MAX_VALUE
        }
        val openNumPage = isNumericField || InputFieldPolicy.shouldKeepNumPageOnJump(
            wasNumPage = lastWasNumPage,
            restarting = restarting,
            samePackageAndType = samePkgAndType,
            elapsedMsSinceLastNumCommit = elapsedMs,
            initialSelStart = info?.initialSelStart ?: -1,
            initialSelEnd = info?.initialSelEnd ?: -1,
        )
        lastFieldPackage = pkg
        lastFieldInputType = inputType
        lastWasNumPage = openNumPage

        showKeyboardOnly()
        applyCurrentTheme()
        applyDisplayPrefs()
        keyboardView?.setUseHalfWidthNumPunct(isNumericField || isPasswordField)
        keyboardView?.setState(
            engine.layoutMode,
            engine.languageMode,
            if (openNumPage) KeyboardPage.NUM_SYM else null,
        )
        engine.numMode = openNumPage
        if (!engine.hasBuffer()) {
            keyboardView?.setT9Syllables(emptyList())
        }
        inspectSmartSources()
        refreshIdleBarIfNeeded()
    }

    override fun onFinishInputView(finishingInput: Boolean) {
        super.onFinishInputView(finishingInput)
        engine.clear()
        engine.resetPhraseContext()
        keyboardView?.setT9Syllables(emptyList())
        releaseOverlayPanels()
        userStore.releaseT9Index()
    }

    override fun onComputeInsets(outInsets: Insets) {
        super.onComputeInsets(outInsets)
        val root = rootLayout ?: return
        if (root.height > 0 && !isFullscreenMode) {
            val loc = IntArray(2)
            root.getLocationInWindow(loc)
            outInsets.contentTopInsets = loc[1]
            outInsets.visibleTopInsets = loc[1]
            outInsets.touchableInsets = Insets.TOUCHABLE_INSETS_CONTENT
        }
    }

    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        if (level >= TRIM_MEMORY_UI_HIDDEN) {
            releaseOverlayPanels()
            userStore.trimCache()
        }
    }

    override fun onLowMemory() {
        super.onLowMemory()
        releaseOverlayPanels()
        userStore.trimCache()
    }

    override fun onDestroy() {
        SmartCapsuleBus.setListener(null)
        if (::prefs.isInitialized) prefs.unregisterOnChangeListener(spListener)
        dictReader.close()
        userStore.close()
        super.onDestroy()
    }

    private fun inspectSmartSources() {
        activeCapsules.removeAll { it.isExpired() }
        if (isPasswordField) return

        SmartCapsuleBus.consumeActiveOtp()?.let { otpCap ->
            if (activeCapsules.none { it.text == otpCap.text }) activeCapsules.add(0, otpCap)
        }

        if (prefs.clipboardSmartEnabled) {
            val cm = getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
            val clipText = cm.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(this)?.toString().orEmpty()
            if (clipText.isNotBlank() && clipText != lastClipSignature) {
                lastClipSignature = clipText
                clipboardStore.add(clipText)
                SmartRecognizer.extractClipboardCapsules(clipText).forEach { cap ->
                    if (activeCapsules.none { it.text == cap.text }) activeCapsules.add(0, cap)
                }
                while (activeCapsules.size > 4) activeCapsules.removeAt(activeCapsules.lastIndex)
            }
        }
    }

    /**
     * 发送直出字符：数字与单 ASCII 字母走真实 KeyEvent（同时触发 keydown / input(isComposing=false) / keyup），
     * 兼容各类 H5 与原生分格验证码自动跳格；其余字符走 commitText。
     */
    private fun commitDirectChar(ch: Char) {
        val ic = currentInputConnection ?: return
        when (ch) {
            in '0'..'9' -> sendDownUpKeyEvents(KeyEvent.KEYCODE_0 + (ch - '0'))
            in 'a'..'z' -> sendDownUpKeyEvents(KeyEvent.KEYCODE_A + (ch - 'a'))
            in 'A'..'Z' -> {
                val now = SystemClock.uptimeMillis()
                val code = KeyEvent.KEYCODE_A + (ch - 'A')
                val meta = KeyEvent.META_SHIFT_ON or KeyEvent.META_SHIFT_LEFT_ON
                val flags = KeyEvent.FLAG_SOFT_KEYBOARD or KeyEvent.FLAG_KEEP_TOUCH_MODE
                ic.sendKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_DOWN, code, 0, meta, KeyCharacterMap.VIRTUAL_KEYBOARD, 0, flags))
                ic.sendKeyEvent(KeyEvent(now, now, KeyEvent.ACTION_UP, code, 0, meta, KeyCharacterMap.VIRTUAL_KEYBOARD, 0, flags))
            }
            else -> ic.commitText(ch.toString(), 1)
        }
    }

    private fun handleNumModeChar(ch: Char) {
        if (isNumericField) {
            if (InputFieldPolicy.isDigitChar(ch)) {
                lastDirectNumCommitMs = SystemClock.uptimeMillis()
                commitDirectChar(ch)
            } else {
                currentInputConnection?.commitText(ch.toString(), 1)
            }
            return
        }
        if (engine.hasBuffer()) {
            if (ch.isDigit() || ch in "+-*/%=.()") {
                val res = engine.appendChar(ch)
                currentInputConnection?.setComposingText(res.composingDisplay.ifEmpty { engine.getBuffer() }, 1)
                candidateBar?.showCandidates(res.candidates, res.composingDisplay)
                keyboardView?.setT9Syllables(res.t9Syllables)
                return
            }
            val top = engine.query().candidates.firstOrNull()
            if (top != null) commitCandidate(top, 0) else commitRawBuffer()
            engine.resetPhraseContext()
            currentInputConnection?.commitText(ch.toString(), 1)
            return
        }
        when {
            ch == '=' || ch == '(' -> {
                val res = engine.appendChar(ch)
                currentInputConnection?.setComposingText(res.composingDisplay.ifEmpty { engine.getBuffer() }, 1)
                candidateBar?.showCandidates(res.candidates, res.composingDisplay)
            }
            InputFieldPolicy.isCalcOperator(ch) -> handleCalcOperator(ch)
            InputFieldPolicy.isDigitChar(ch) -> {
                lastDirectNumCommitMs = SystemClock.uptimeMillis()
                commitDirectChar(ch)
            }
            else -> currentInputConnection?.commitText(ch.toString(), 1)
        }
    }

    /** 普通文本框里输入运算符时，若光标前是合法数值（非前导零编号/日期/电话），自动拉回算式缓冲 */
    private fun handleCalcOperator(op: Char) {
        val ic = currentInputConnection ?: return
        if (isNumericField || isPasswordField) {
            ic.commitText(op.toString(), 1)
            return
        }
        if (engine.hasBuffer()) {
            val res = engine.appendChar(op)
            ic.setComposingText(res.composingDisplay.ifEmpty { engine.getBuffer() }, 1)
            candidateBar?.showCandidates(res.candidates, res.composingDisplay)
            return
        }
        val before = ic.getTextBeforeCursor(24, 0)?.toString().orEmpty()
        val operand = InputFieldPolicy.extractCalcOperand(before)
        if (operand != null) {
            ic.deleteSurroundingText(operand.length, 0)
            for (c in operand) engine.appendChar(c)
            val res = engine.appendChar(op)
            ic.setComposingText(res.composingDisplay.ifEmpty { engine.getBuffer() }, 1)
            candidateBar?.showCandidates(res.candidates, res.composingDisplay)
        } else {
            ic.commitText(op.toString(), 1)
        }
    }

    private fun handleCharInput(ch: Char) {
        if (isPasswordField) {
            if (InputFieldPolicy.isDigitChar(ch)) {
                lastDirectNumCommitMs = SystemClock.uptimeMillis()
                sendDownUpKeyEvents(KeyEvent.KEYCODE_0 + (ch - '0'))
            } else {
                currentInputConnection?.commitText(ch.toString(), 1)
            }
            return
        }
        if (engine.numMode) {
            handleNumModeChar(ch)
            return
        }
        // 英文模式下遇到 NO_SUGGESTIONS（如验证码/口令/车牌/关闭联想输入框）时逐字直出
        if (engine.languageMode == LanguageMode.EN && isNoSuggestionsField && !engine.hasBuffer() && !engine.isSmartInputActive()) {
            if (InputFieldPolicy.isDigitChar(ch) || InputFieldPolicy.isAsciiLetter(ch)) {
                commitDirectChar(ch)
                return
            }
        }
        // 智能邮箱网址模式的地址字符、以及拼音分词符交给引擎
        val isSmartAddrChar = engine.isSmartInputActive() && (
            ch.isLetterOrDigit() || ch in ".:/@-_?=&%#~+"
            )
        val isCalcOrSmartChar = isSmartAddrChar ||
            isSmartAddrChar ||
            (ch == '.' && engine.getBuffer().equals("www", ignoreCase = true)) ||
            (ch == ':' && engine.getBuffer().lowercase() in setOf("http", "https", "ftp")) ||
            (ch == '@' && engine.hasBuffer()) ||
            ch == '\''
        val isLetterOrDigit = ch in 'a'..'z' || ch in 'A'..'Z' || ch in '0'..'9'
        // 放开全部非字母数字标点直出，避免 «÷ ≥ ％ 等标点被误塞进拼音缓冲
        val isDirectPunct = !isLetterOrDigit && !isCalcOrSmartChar
        if (isDirectPunct) {
            if (engine.hasBuffer()) {
                val top = engine.query().candidates.firstOrNull()
                if (top != null) commitCandidate(top, 0) else commitRawBuffer()
            }
            engine.resetPhraseContext()
            currentInputConnection?.commitText(ch.toString(), 1)
            return
        }
        if (ch == '@' && !engine.hasBuffer()) {
            engine.resetPhraseContext()
            currentInputConnection?.commitText("@", 1)
            return
        }
        val res = engine.appendChar(ch)
        currentInputConnection?.setComposingText(res.composingDisplay.ifEmpty { engine.getBuffer() }, 1)
        candidateBar?.showCandidates(res.candidates, res.composingDisplay)
        keyboardView?.setT9Syllables(res.t9Syllables)
    }

    /** 符号面板上屏：先把待选拼音词落屏，成对符号自动把光标移入中间 */
    private fun commitSymbol(symbol: String, autoClose: Boolean) {
        // 数字/算式页：普通文本框支持算式符号拉回或启动算式缓冲；数字/密码框直接上屏
        if (engine.numMode && !isNumericField && !isPasswordField) {
            val calc = InputFieldPolicy.normalizeCalcSymbol(symbol)
            if (calc != null) {
                when {
                    InputFieldPolicy.isCalcOperator(calc) -> handleCalcOperator(calc)
                    engine.hasBuffer() || calc == '=' || calc == '(' -> {
                        val res = engine.appendChar(calc)
                        currentInputConnection?.setComposingText(res.composingDisplay.ifEmpty { engine.getBuffer() }, 1)
                        candidateBar?.showCandidates(res.candidates, res.composingDisplay)
                    }
                    else -> currentInputConnection?.commitText(calc.toString(), 1)
                }
                if (autoClose) showKeyboardOnly()
                return
            }
        }
        if (engine.hasBuffer()) {
            val top = engine.query().candidates.firstOrNull()
            if (top != null) commitCandidate(top, 0) else commitRawBuffer()
        }
        engine.resetPhraseContext()
        currentInputConnection?.commitText(symbol, 1)
        if (symbol in pairedSymbols) {
            sendDownUpKeyEvents(KeyEvent.KEYCODE_DPAD_LEFT)
        }
        if (autoClose) showKeyboardOnly()
    }

    private fun handleBackspace() {
        if (engine.hasBuffer()) {
            val res = engine.backspace()
            if (engine.hasBuffer()) {
                currentInputConnection?.setComposingText(res.composingDisplay.ifEmpty { engine.getBuffer() }, 1)
                candidateBar?.showCandidates(res.candidates, res.composingDisplay)
                keyboardView?.setT9Syllables(res.t9Syllables)
            } else {
                currentInputConnection?.setComposingText("", 1)
                keyboardView?.setT9Syllables(emptyList())
                refreshIdleBarIfNeeded()
            }
        } else {
            // 发送真实 KEYCODE_DEL，使分格验证码/H5 监听 Backspace 时可自动退回上一格
            sendDownUpKeyEvents(KeyEvent.KEYCODE_DEL)
        }
    }

    private fun handleSpace() {
        if (engine.hasBuffer()) {
            val top = engine.query().candidates.firstOrNull()
            if (top != null) commitCandidate(top, 0) else commitRawBuffer()
        } else {
            currentInputConnection?.commitText(" ", 1)
        }
    }

    private fun handleEnter() {
        if (engine.hasBuffer()) commitRawBuffer() else sendDownUpKeyEvents(KeyEvent.KEYCODE_ENTER)
    }

    private fun commitRawBuffer() {
        val raw = engine.getBuffer()
        engine.clear()
        engine.resetPhraseContext()
        currentInputConnection?.commitText(raw, 1)
        keyboardView?.setT9Syllables(emptyList())
        refreshIdleBarIfNeeded()
    }

    private fun commitCandidate(cand: Candidate, index: Int) {
        val commit = if (cand.source == "english" && engine.languageMode == LanguageMode.EN) "${cand.text} " else cand.text
        currentInputConnection?.commitText(commit, 1)
        engine.onCandidateSelected(cand, index)
        keyboardView?.setT9Syllables(emptyList())
        refreshIdleBarIfNeeded()
    }

    private fun updateCandidatesFromEngine() {
        if (!engine.hasBuffer()) {
            keyboardView?.setT9Syllables(emptyList())
            refreshIdleBarIfNeeded()
            return
        }
        val res = engine.query()
        currentInputConnection?.setComposingText(res.composingDisplay.ifEmpty { engine.getBuffer() }, 1)
        candidateBar?.showCandidates(res.candidates, res.composingDisplay)
        keyboardView?.setT9Syllables(res.t9Syllables)
    }

    private fun toggleLanguageMode() {
        if (engine.hasBuffer()) commitRawBuffer()
        engine.resetPhraseContext()
        engine.languageMode = if (engine.languageMode == LanguageMode.ZH) LanguageMode.EN else LanguageMode.ZH
        keyboardView?.setState(engine.layoutMode, engine.languageMode)
    }

    private fun toggleLayoutMode() {
        if (engine.hasBuffer()) commitRawBuffer()
        engine.layoutMode = if (engine.layoutMode == LayoutMode.QWERTY) LayoutMode.T9 else LayoutMode.QWERTY
        if (engine.layoutMode == LayoutMode.QWERTY) {
            userStore.releaseT9Index()
        }
        prefs.layoutMode = engine.layoutMode
        keyboardView?.setState(engine.layoutMode, engine.languageMode)
    }

    private fun toggleOverlayPanel(target: String) {
        if (activePanel == target) {
            showKeyboardOnly()
            return
        }
        val container = panelContainer ?: return
        keyboardView?.visibility = View.GONE
        emojiPanel?.visibility = View.GONE
        clipboardPanel?.visibility = View.GONE
        symbolPanel?.visibility = View.GONE

        if (target == "emoji") {
            val panel = emojiPanel ?: EmojiPanelView(this, dictReader, prefs).apply {
                applyTheme(currentTheme())
                listener = object : EmojiPanelView.Listener {
                    override fun onEmojiSelected(emoji: String) {
                        currentInputConnection?.commitText(emoji, 1)
                    }
                    override fun onClose() = showKeyboardOnly()
                    override fun onBackspace() = handleBackspace()
                }
                emojiPanel = this
            }
            if (panel.parent == null) container.addView(panel)
            panel.visibility = View.VISIBLE
        } else if (target == "clipboard") {
            val panel = clipboardPanel ?: ClipboardPanelView(this).apply {
                applyTheme(currentTheme())
                listener = object : ClipboardPanelView.Listener {
                    override fun onPaste(text: String) {
                        currentInputConnection?.commitText(text, 1)
                        showKeyboardOnly()
                    }
                    override fun onTogglePin(text: String) {
                        clipboardStore.togglePin(text)
                        setItems(clipboardStore.getAll())
                    }
                    override fun onClearUnpinned() {
                        clipboardStore.clearUnpinned()
                        setItems(clipboardStore.getAll())
                    }
                    override fun onClose() = showKeyboardOnly()
                }
                clipboardPanel = this
            }
            panel.setItems(if (isPasswordField) emptyList() else clipboardStore.getAll())
            if (panel.parent == null) container.addView(panel)
            panel.visibility = View.VISIBLE
        } else if (target == "symbol") {
            val panel = symbolPanel ?: SymbolPanelView(this).apply {
                applyTheme(currentTheme())
                listener = object : SymbolPanelView.Listener {
                    override fun onSymbolSelected(symbol: String, autoClose: Boolean) = commitSymbol(symbol, autoClose)
                    override fun onClose() = showKeyboardOnly()
                    override fun onBackspace() = handleBackspace()
                }
                symbolPanel = this
            }
            if (panel.parent == null) container.addView(panel)
            panel.visibility = View.VISIBLE
        }
        activePanel = target
    }

    private fun showKeyboardOnly() {
        emojiPanel?.visibility = View.GONE
        clipboardPanel?.visibility = View.GONE
        symbolPanel?.visibility = View.GONE
        keyboardView?.visibility = View.VISIBLE
        activePanel = "keyboard"
    }

    private fun releaseOverlayPanels() {
        activePanel = "keyboard"
        emojiPanel?.let { (it.parent as? FrameLayout)?.removeView(it) }
        clipboardPanel?.let { (it.parent as? FrameLayout)?.removeView(it) }
        symbolPanel?.let { (it.parent as? FrameLayout)?.removeView(it) }
        emojiPanel = null
        clipboardPanel = null
        symbolPanel = null
        keyboardView?.visibility = View.VISIBLE
    }

    private fun refreshIdleBarIfNeeded() {
        if (!engine.hasBuffer()) {
            activeCapsules.removeAll { it.isExpired() }
            candidateBar?.showIdleBar(if (isPasswordField) emptyList() else activeCapsules)
        }
    }

    private fun currentTheme() = prefs.currentTheme(
        (resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES,
    )

    private fun applyCurrentTheme() {
        val t = currentTheme()
        rootLayout?.setBackgroundColor(t.keyboardBg)
        candidateBar?.applyTheme(t)
        keyboardView?.applyTheme(t)
        emojiPanel?.applyTheme(t)
        clipboardPanel?.applyTheme(t)
        symbolPanel?.applyTheme(t)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val lightNav = t != com.qinshu.ime.config.QinTheme.DARK_SLATE
            window?.window?.insetsController?.setSystemBarsAppearance(
                if (lightNav) WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS else 0,
                WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS,
            )
        }
    }

    private fun applyDisplayPrefs() {
        keyboardView?.applyDisplayPrefs(
            prefs.keyboardHeightPercent,
            prefs.oneHandedMode,
            prefs.keyPreviewEnabled,
        )
    }
}
