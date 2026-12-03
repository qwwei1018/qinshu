package com.qinshu.ime.engine

data class Candidate(
    val text: String,
    val code: String,
    val source: String, // "pinyin" | "t9" | "english" | "emoji" | "calc" | "command" | "phrase"
    val score: Double,
    val hint: String = "",
    val composed: Boolean = false,
    val segments: List<String> = emptyList(),
)

enum class LayoutMode { QWERTY, T9 }
enum class LanguageMode { ZH, EN }

data class EngineResult(
    val candidates: List<Candidate>,
    val t9Syllables: List<String> = emptyList(),
    val composingDisplay: String = "",
)

/**
 * Qin书安卓端统一解码内核（v1.1 升级版）：
 * - 全键盘（26 键）与九宫格（T9）无缝切换
 * - 新增 26 键邻键容错纠错（解决手机拇指误触）与九宫格逐音节回删
 * - 强化常用词语与常用字置顶排序 + 16 音节 DP 整句
 * - 实时算式计算（11+12 -> 23 / 11+12=23 / 百分比 / =1280 人民币大写）
 * - 拼音实时联想纯 Emoji 微表情
 */
class PinyinEngine(
    private val dict: QDictReader,
    private val userStore: UserDictStore,
) {
    var layoutMode: LayoutMode = LayoutMode.QWERTY
    var languageMode: LanguageMode = LanguageMode.ZH
    var fuzzyEnabled: Boolean = true
    var fuzzyRules: Map<String, Boolean> = FuzzyPinyin.defaultFuzzyRules()
    var emojiSuggestionEnabled: Boolean = true
    var numMode: Boolean = false

    private val buffer = StringBuilder()
    private var lockedT9Syllable: String? = null
    private var lockedT9DigitLen: Int = 0
    private var smartMode: String = ""
    private var lastZhCode: String = ""
    private var lastZhText: String = ""
    private var lastZhTimeMs: Long = 0L

    fun getBuffer(): String = buffer.toString()
    fun hasBuffer(): Boolean = buffer.isNotEmpty()
    fun isSmartInputActive(): Boolean = smartMode.isNotEmpty()

    fun resetPhraseContext() {
        lastZhCode = ""
        lastZhText = ""
        lastZhTimeMs = 0L
    }

    fun clear() {
        buffer.setLength(0)
        lockedT9Syllable = null
        lockedT9DigitLen = 0
        smartMode = ""
    }

    fun lockT9Syllable(syl: String) {
        if (lockedT9Syllable == syl) {
            lockedT9Syllable = null
            lockedT9DigitLen = 0
        } else {
            lockedT9Syllable = syl
            lockedT9DigitLen = resolveT9LockedDigitLen(buffer.toString().replace("'", ""), syl)
        }
    }

    private fun resolveT9LockedDigitLen(digits: String, syl: String): Int {
        val exactT9 = FuzzyPinyin.stringToT9(syl)
        if (exactT9.isNotEmpty() && digits.startsWith(exactT9)) return exactT9.length
        val maxPrefix = minOf(6, digits.length)
        for (len in maxPrefix downTo 1) {
            val sub = digits.substring(0, len)
            val matched = FuzzyPinyin.t9ToSyllables[sub].orEmpty().any { base ->
                FuzzyPinyin.expandSyllable(base, fuzzyEnabled, fuzzyRules).any { it.fullKey == syl }
            }
            if (matched) return len
        }
        return syl.length
    }

    fun appendChar(ch: Char): EngineResult {
        if (ch == '@' && smartMode.isEmpty() && buffer.isNotEmpty()) {
            smartMode = "email"
        } else if (ch == ':' && smartMode.isEmpty()) {
            val low = buffer.toString().lowercase()
            if (low == "http" || low == "https" || low == "ftp") {
                smartMode = "url"
                buffer.append("://")
                return query()
            }
        } else if (ch == '.' && smartMode.isEmpty() && buffer.toString().equals("www", ignoreCase = true)) {
            smartMode = "url"
        }
        buffer.append(ch)
        return query()
    }

    /** 退格支持：九宫格下若已锁音节或含分词符，优先逐段回退而非整串清空 */
    fun backspace(): EngineResult {
        if (buffer.isEmpty()) return EngineResult(emptyList())
        if (layoutMode == LayoutMode.T9 && lockedT9Syllable != null) {
            val cur = buffer.toString()
            if (cur.length <= lockedT9DigitLen) {
                lockedT9Syllable = null
                lockedT9DigitLen = 0
                return query()
            }
        }
        buffer.deleteCharAt(buffer.length - 1)
        if (buffer.isEmpty()) {
            clear()
            return EngineResult(emptyList())
        }
        val cur = buffer.toString()
        if (smartMode == "email" && !cur.contains('@')) smartMode = ""
        if (smartMode == "url" && !cur.contains("://") && !cur.lowercase().startsWith("www.")) smartMode = ""
        if (lockedT9Syllable != null && cur.length < lockedT9DigitLen) {
            lockedT9Syllable = null
            lockedT9DigitLen = 0
        }
        return query()
    }

    fun onCandidateSelected(cand: Candidate, index: Int) {
        when (cand.source) {
            "pinyin", "t9" -> {
                if (cand.segments.size >= 2) {
                    userStore.recordBigrams(cand.segments)
                    if (cand.composed) {
                        userStore.boostSelection("pinyin", cand.code, cand.text, index, 5)
                    }
                    lastZhText = cand.segments.last()
                    lastZhCode = ""
                    lastZhTimeMs = System.currentTimeMillis()
                } else {
                    userStore.boostSelection("pinyin", cand.code, cand.text, index, 5)
                    tryLearnChinesePhrase(cand)
                }
            }
            "english" -> {
                resetPhraseContext()
                userStore.boostSelection("english", cand.code, cand.text, index, 5)
                val cleanEn = cand.text.trim()
                if (cleanEn.length in 2..32 && cleanEn.all { it in 'a'..'z' || it in 'A'..'Z' }) {
                    val lowEn = cleanEn.lowercase()
                    if (dict.lookupEnglishExact(lowEn) == null) {
                        userStore.learnEnglishWord(lowEn)
                    }
                }
            }
            "phrase", "command" -> {
                resetPhraseContext()
                userStore.boostSelection(cand.source, cand.code, cand.text, index, 5)
            }
            else -> resetPhraseContext()
        }
        clear()
    }

    private fun tryLearnChinesePhrase(cand: Candidate) {
        val now = System.currentTimeMillis()
        val text = cand.text
        val code = cand.code.lowercase().replace("'", "")
        if (text.isEmpty() || code.isEmpty()) {
            resetPhraseContext()
            return
        }
        if (
            !cand.composed &&
            lastZhText.isNotEmpty() &&
            now - lastZhTimeMs <= 15_000L &&
            userStore.isValidBigramWord(lastZhText) &&
            userStore.isValidBigramWord(text)
        ) {
            userStore.recordBigram(lastZhText, text)
        }
        val isAlphaCode = code.all { it in 'a'..'z' }
        if (
            isAlphaCode &&
            !cand.composed &&
            text.length in 1..3 &&
            lastZhText.isNotEmpty() &&
            lastZhCode.isNotEmpty() &&
            now - lastZhTimeMs <= 12_000L &&
            lastZhText.length + text.length in 2..4
        ) {
            val combinedText = lastZhText + text
            val combinedCode = lastZhCode + code
            userStore.boostSelection("pinyin", combinedCode, combinedText, 1, 5)
        }
        if (!cand.composed && userStore.isValidBigramWord(text)) {
            lastZhCode = if (isAlphaCode) code else ""
            lastZhText = text
            lastZhTimeMs = now
        } else {
            resetPhraseContext()
        }
    }

    fun query(): EngineResult {
        val raw = buffer.toString()
        if (raw.isEmpty()) return EngineResult(emptyList())

        // 0. 实时算式 / 百分比 / 人民币大写（如 11+12 -> [23, 11+12=23], =1280 -> 壹仟贰佰捌拾元整）
        val calcCands = SmartRecognizer.evaluateExpressionCandidates(raw)
        if (calcCands.isNotEmpty()) {
            return EngineResult(candidates = calcCands, composingDisplay = raw)
        }

        if (smartMode == "email") {
            return EngineResult(SmartRecognizer.querySmartEmail(raw), composingDisplay = raw)
        }
        if (smartMode == "url") {
            return EngineResult(SmartRecognizer.querySmartUrl(raw), composingDisplay = raw)
        }
        if (numMode) {
            return EngineResult(listOf(Candidate(raw, raw, "num", 99999.0, "数字")), composingDisplay = raw)
        }
        if (languageMode == LanguageMode.EN) {
            return queryEnglishMode(raw)
        }
        if (layoutMode == LayoutMode.T9 && raw.all { it in '2'..'9' || it == '\'' }) {
            return queryT9Mode(raw)
        }
        return queryQwertyPinyin(raw)
    }

    private fun queryEnglishMode(raw: String): EngineResult {
        val low = raw.lowercase()
        val allUpper = raw.length > 1 && raw == raw.uppercase()
        val firstUpper = raw.first().isUpperCase()
        val list = ArrayList<Candidate>()
        val seen = HashSet<String>()

        fun add(c: Candidate) {
            if (seen.add(c.text)) list.add(c)
        }

        add(Candidate(raw, low, "english", 99999.0, "En"))
        userStore.queryPhrases(low).forEach(::add)
        SmartRecognizer.queryQuickCommands(low).forEach(::add)

        val userFreqs = userStore.getUserFreqs("english", low).associateBy { it.word.lowercase() }
        val dictHits = dict.lookupEnglishPrefix(low, 14)
        dictHits.forEach { e ->
            val disp = formatEnglishCase(e.word, allUpper, firstUpper)
            val uBonus = userFreqs[e.word.lowercase()]?.let { userStore.effectiveBonus(it) } ?: 0.0
            val exactBonus = if (e.word.equals(low, ignoreCase = true)) 1200.0 else 0.0
            add(Candidate(disp, low, "english", e.weight + uBonus + exactBonus, "En"))
        }

        // 生词记忆回显（用户之前手打学习过的英文单词）
        for ((w, item) in userFreqs) {
            if (w.startsWith(low)) {
                val disp = formatEnglishCase(w, allUpper, firstUpper)
                add(Candidate(disp, low, "english", 3000.0 + userStore.effectiveBonus(item), "生词"))
            }
        }

        // 英文拼写容错：相邻字母换位（teh -> the）与 26 键邻键纠错（hellp -> hello）
        if (dictHits.size < 3 && low.length in 3..14 && low.all { it in 'a'..'z' }) {
            for (i in 0 until low.length - 1) {
                if (low[i] == low[i + 1]) continue
                val swapped = low.substring(0, i) + low[i + 1] + low[i] + low.substring(i + 2)
                dict.lookupEnglishExact(swapped)?.let { e ->
                    val disp = formatEnglishCase(e.word, allUpper, firstUpper)
                    add(Candidate(disp, low, "english", e.weight * 0.88 + 600.0, "纠错"))
                }
            }
            var checked = 0
            outer@ for (i in low.indices) {
                val adj = FuzzyPinyin.adjacentKeys[low[i]] ?: continue
                for (rep in adj) {
                    val alt = low.substring(0, i) + rep + low.substring(i + 1)
                    dict.lookupEnglishExact(alt)?.let { e ->
                        val disp = formatEnglishCase(e.word, allUpper, firstUpper)
                        add(Candidate(disp, low, "english", e.weight * 0.72, "纠错"))
                    }
                    if (++checked >= 24) break@outer
                }
            }
        }

        return EngineResult(candidates = list.sortedByDescending { it.score }.take(20), composingDisplay = raw)
    }

    private fun formatEnglishCase(word: String, allUpper: Boolean, firstUpper: Boolean): String =
        when {
            allUpper -> word.uppercase()
            firstUpper -> word.replaceFirstChar { it.uppercase() }
            else -> word
        }

    private fun queryQwertyPinyin(raw: String): EngineResult {
        val code = raw.lowercase()
        val cleanKey = code.replace("'", "")
        val resMap = LinkedHashMap<String, Candidate>(64)

        fun putBest(c: Candidate) {
            val prev = resMap[c.text]
            if (prev == null || c.score > prev.score) resMap[c.text] = c
        }

        userStore.queryPhrases(cleanKey).forEach(::putBest)
        SmartRecognizer.queryQuickCommands(cleanKey).forEach(::putBest)

        val variants = FuzzyPinyin.expandQuery(code, fuzzyEnabled, fuzzyRules, 20)
        for (v in variants) {
            val isExact = v.weight >= 0.99
            // 精确与模糊变体统一基准加分：不额外奖励精确匹配，
            // 否则生僻精确字会全面压制高频模糊词（输入 si 打不出「是」）。
            val userMap = userStore.getUserFreqs("pinyin", v.fullKey).associateBy { it.word }
            val entries = dict.lookupPinyin(v.fullKey, if (isExact) 30 else 16)
            for (e in entries) {
                val uBonus = userMap[e.word]?.let { userStore.effectiveBonus(it) } ?: 0.0
                val score = (e.weight + uBonus) * v.weight + PINYIN_BASE_BONUS
                putBest(Candidate(e.word, v.fullKey, "pinyin", score))
            }
            for ((w, item) in userMap) {
                val score = (8000.0 + userStore.effectiveBonus(item)) * v.weight
                putBest(Candidate(w, v.fullKey, "pinyin", score))
            }
        }

        // 26 键邻键误触容错（当精确匹配不足 3 条且长度 2..10 时触发）
        if (resMap.size < 3 && cleanKey.length in 2..10) {
            var checked = 0
            outer@ for (i in cleanKey.indices) {
                val adj = FuzzyPinyin.adjacentKeys[cleanKey[i]] ?: continue
                for (rep in adj) {
                    val alt = cleanKey.substring(0, i) + rep + cleanKey.substring(i + 1)
                    val hits = dict.lookupPinyin(alt, 4)
                    for (e in hits) {
                        putBest(Candidate(e.word, alt, "pinyin", e.weight * 0.72, "纠错"))
                    }
                    if (++checked >= 24) break@outer
                }
            }
        }

        val paths = FuzzyPinyin.segmentPinyin(code, 2)
        if (paths.isNotEmpty()) {
            val hadExact = resMap.isNotEmpty()
            val mergedMap = LinkedHashMap<String, ComposedSentence>()
            val minPathLen = paths.filter { it.size in 2..16 }.minOfOrNull { it.size } ?: 0
            for (p in paths) {
                if (p.size !in 2..16) continue
                val pathPenalty = (p.size - minPathLen) * 4000.0
                for (rawCs in composeSentences(p, 5)) {
                    val cs = if (pathPenalty > 0.0) rawCs.copy(score = rawCs.score - pathPenalty) else rawCs
                    val prev = mergedMap[cs.text]
                    if (prev == null || (cs.complete && !prev.complete) || (cs.complete == prev.complete && cs.score > prev.score)) {
                        mergedMap[cs.text] = cs
                    }
                }
            }
            if (mergedMap.isNotEmpty()) {
                fun sortScore(cs: ComposedSentence): Double {
                    var s = 14000.0 + cs.score * 0.08
                    if (cs.complete && !cs.hasBigram) s += 120.0
                    return s
                }
                val sortedComposed = mergedMap.values.sortedWith(
                    compareByDescending<ComposedSentence> { sortScore(it) }.thenBy { it.text },
                )
                var inserted = 0
                var nonBigramAdded = 0
                val maxInsert = if (hadExact) 3 else 5
                for (cs in sortedComposed) {
                    if (inserted >= maxInsert) break
                    if (hadExact && !cs.hasBigram && nonBigramAdded >= 1) continue
                    if (resMap.containsKey(cs.text)) continue
                    putBest(
                        Candidate(
                            text = cs.text,
                            code = cleanKey,
                            source = "pinyin",
                            score = sortScore(cs),
                            hint = if (cs.complete) "整句" else "联想",
                            composed = cs.complete,
                            segments = cs.segments,
                        ),
                    )
                    inserted++
                    if (!cs.hasBigram) nonBigramAdded++
                }
            }
        }

        if (cleanKey.length in 2..5) {
            // 简拼同样支持模糊音（l_n / f_h / r_l / k_g 等首字母不同的规则）
            val initVars = FuzzyPinyin.expandInitials(cleanKey, fuzzyEnabled, fuzzyRules, 8)
            for ((ik, iw) in initVars) {
                val jpUser = userStore.getUserFreqs("pinyin", ik).associateBy { it.word }
                dict.lookupInitials(ik, if (iw >= 0.99) 12 else 6).forEach { e ->
                    val uBonus = jpUser[e.word]?.let { userStore.effectiveBonus(it) } ?: 0.0
                    putBest(Candidate(e.word, ik, "pinyin", (e.weight * 0.62 + uBonus) * iw))
                }
            }
        }

        if (resMap.size < 8 && cleanKey.length >= 2) {
            dict.lookupPinyinPrefix(cleanKey, 6, 3).forEach { (fullK, e) ->
                putBest(Candidate(e.word, fullK, "pinyin", e.weight * 0.35))
            }
        }

        if (cleanKey.length >= 3) {
            dict.lookupEnglishPrefix(cleanKey, 2).forEach { e ->
                putBest(Candidate(e.word, cleanKey, "english", e.weight * 0.45, "En"))
            }
        }

        val sorted = resMap.values.sortedByDescending { it.score }.take(32).toMutableList()
        if (emojiSuggestionEnabled) {
            val emojis = dict.lookupEmoji(cleanKey, 2)
            if (emojis.isNotEmpty()) {
                val insertAt = minOf(3, sorted.size)
                emojis.forEachIndexed { idx, em ->
                    sorted.add(insertAt + idx, Candidate(em.word, cleanKey, "emoji", 1.0, "微表情"))
                }
            }
        }

        val composing = if (paths.isNotEmpty()) paths[0].joinToString("'") else raw
        return EngineResult(candidates = sorted, composingDisplay = composing)
    }

    private fun queryT9Mode(raw: String): EngineResult {
        val digits = raw.replace("'", "")
        if (digits.isEmpty()) return EngineResult(emptyList())

        val leftSyllables = LinkedHashSet<String>()
        val maxPrefix = minOf(6, digits.length)
        for (len in maxPrefix downTo 1) {
            val sub = digits.substring(0, len)
            val exactList = FuzzyPinyin.t9ToSyllables[sub].orEmpty()
            exactList.forEach { leftSyllables.add(it) }
            if (fuzzyEnabled && exactList.isNotEmpty()) {
                for (syl in exactList) {
                    FuzzyPinyin.expandSyllable(syl, true, fuzzyRules)
                        .filter { FuzzyPinyin.validSyllables.contains(it.fullKey) }
                        .forEach { leftSyllables.add(it.fullKey) }
                }
            }
            if (leftSyllables.size >= 12) break
        }
        val sylList = leftSyllables.toList()

        val locked = lockedT9Syllable
        val lockedLen = lockedT9DigitLen
        if (locked != null && lockedLen > 0 && digits.length >= lockedLen) {
            val restDigits = digits.substring(lockedLen)
            if (restDigits.isEmpty()) {
                val pyRes = queryQwertyPinyin(locked)
                return pyRes.copy(t9Syllables = sylList, composingDisplay = locked)
            }
            val lockedMap = LinkedHashMap<String, Candidate>(32)
            fun putLocked(c: Candidate) {
                val prev = lockedMap[c.text]
                if (prev == null || c.score > prev.score) lockedMap[c.text] = c
            }

            val restPinyins = FuzzyPinyin.expandT9ToPinyinCandidates(restDigits, fuzzyEnabled, fuzzyRules, 20)
            for ((restPy, rw) in restPinyins) {
                val fullPy = locked + restPy
                userStore.queryPhrases(fullPy).forEach(::putLocked)
                val uMap = userStore.getUserFreqs("pinyin", fullPy).associateBy { it.word }
                dict.lookupPinyin(fullPy, 12).forEach { e ->
                    val ub = uMap[e.word]?.let { userStore.effectiveBonus(it) } ?: 0.0
                    putLocked(Candidate(e.word, fullPy, "t9", (e.weight.toDouble() + ub) * rw + T9_BASE_BONUS + 2000.0))
                }
                for ((w, item) in uMap) {
                    putLocked(Candidate(w, fullPy, "t9", (8000.0 + userStore.effectiveBonus(item)) * rw + T9_BASE_BONUS + 2000.0))
                }
            }

            if (lockedMap.size < 6 && restPinyins.isNotEmpty()) {
                val prefKey = locked + restPinyins.first().first
                dict.lookupPinyinPrefix(prefKey, 4, 2).forEach { (fullK, e) ->
                    putLocked(Candidate(e.word, fullK, "t9", e.weight.toDouble() * 0.65 + T9_BASE_BONUS))
                }
            }

            val lockedUser = userStore.getUserFreqs("pinyin", locked).associateBy { it.word }
            dict.lookupPinyin(locked, 8).forEach { e ->
                val ub = lockedUser[e.word]?.let { userStore.effectiveBonus(it) } ?: 0.0
                putLocked(Candidate(e.word, locked, "t9", (e.weight.toDouble() + ub) * 0.5))
            }
            for ((w, item) in lockedUser) {
                putLocked(Candidate(w, locked, "t9", (8000.0 + userStore.effectiveBonus(item)) * 0.5))
            }

            return EngineResult(
                candidates = lockedMap.values.sortedByDescending { it.score }.take(24),
                t9Syllables = sylList,
                composingDisplay = "$locked'$restDigits",
            )
        }

        val resMap = LinkedHashMap<String, Candidate>(40)
        fun putBest(c: Candidate) {
            val prev = resMap[c.text]
            if (prev == null || c.score > prev.score) resMap[c.text] = c
        }

        // 九宫格 T9 模糊音展开（接入同步用户词频与自定义短语）：74 -> si/shi(744)，26986 -> anzuo/anzhuo(269486)
        val t9Variants = FuzzyPinyin.expandT9Digits(digits, fuzzyEnabled, fuzzyRules, 16)
        for ((t9Key, t9W) in t9Variants) {
            val isExact = t9W >= 0.99
            userStore.queryPhrasesByT9(t9Key).forEach(::putBest)
            val t9Users = userStore.getUserFreqsByT9(t9Key)
            val userMap = t9Users.associateBy { it.item.word }
            dict.lookupT9(t9Key, if (isExact) 18 else 10).forEach { e ->
                val u = userMap[e.word]
                val uBonus = u?.let { userStore.effectiveBonus(it.item) } ?: 0.0
                putBest(Candidate(e.word, u?.code ?: t9Key, "t9", (e.weight.toDouble() + uBonus) * t9W + T9_BASE_BONUS))
            }
            for (u in t9Users) {
                putBest(Candidate(u.item.word, u.code, "t9", (8000.0 + userStore.effectiveBonus(u.item)) * t9W + T9_BASE_BONUS))
            }
        }

        if (digits.length >= 4) {
            composeT9Sentence(digits)?.let { (sentence, segs, score) ->
                if (!resMap.containsKey(sentence)) {
                    putBest(
                        Candidate(
                            text = sentence,
                            code = digits,
                            source = "t9",
                            score = 12000.0 + score * 0.08,
                            hint = "整句",
                            composed = true,
                            segments = segs,
                        ),
                    )
                }
            }
        }

        if (resMap.size < 10) {
            dict.lookupT9Prefix(digits, 6, 3).forEach { (k, e) ->
                putBest(Candidate(e.word, k, "t9", e.weight * 0.45))
            }
        }

        // 左侧音节同步做模糊音展开并叠加用户词频
        sylList.take(8).forEach { syl ->
            FuzzyPinyin.expandSyllable(syl, fuzzyEnabled, fuzzyRules).take(4).forEach { fv ->
                val sylUser = userStore.getUserFreqs("pinyin", fv.fullKey).associateBy { it.word }
                dict.lookupPinyin(fv.fullKey, 4).forEach { e ->
                    val ub = sylUser[e.word]?.let { userStore.effectiveBonus(it) } ?: 0.0
                    putBest(Candidate(e.word, fv.fullKey, "t9", (e.weight + ub) * 0.5 * fv.weight))
                }
            }
        }

        val sorted = resMap.values.sortedByDescending { it.score }.take(30).toMutableList()
        if (emojiSuggestionEnabled && sylList.isNotEmpty()) {
            dict.lookupEmoji(sylList.first(), 2).forEachIndexed { idx, em ->
                val at = minOf(3, sorted.size)
                sorted.add(at + idx, Candidate(em.word, sylList.first(), "emoji", 1.0, "微表情"))
            }
        }
        return EngineResult(candidates = sorted, t9Syllables = sylList, composingDisplay = raw)
    }

    private data class WordScore(val word: String, val score: Double)

    private data class ComposedSentence(
        val text: String,
        val segments: List<String>,
        val score: Double,
        val complete: Boolean,
        val hasBigram: Boolean,
    )

    private data class DpNode(
        val text: String = "",
        val lastWord: String = "",
        val segments: List<String> = emptyList(),
        val score: Double = 0.0,
        val usedPrefix: Boolean = false,
        val hasBigram: Boolean = false,
    )

    private fun maxPrevBigramBonus(prevWords: Set<String>, nextWord: String): Double {
        var best = 0.0
        for (pw in prevWords) {
            val b = userStore.getBigramBonus(pw, nextWord)
            if (b > best) best = b
        }
        return best
    }

    private fun sortAndTakeTopWordScores(
        bestByWord: Map<String, Double>,
        prevWords: Set<String>,
        maxK: Int,
    ): List<WordScore> {
        if (bestByWord.isEmpty()) return emptyList()
        return bestByWord.entries
            .map { (w, sc) -> WordScore(w, sc) to (sc + maxPrevBigramBonus(prevWords, w)) }
            .sortedWith(compareByDescending<Pair<WordScore, Double>> { it.second }.thenBy { it.first.word })
            .take(maxK)
            .map { it.first }
    }

    private fun collectWordsForPinyinKey(
        key: String,
        span: Int,
        weightScale: Double,
        spanBonus: Double,
        prevWords: Set<String>,
        exactByWord: MutableMap<String, Double>,
    ) {
        val userMap = userStore.getUserFreqs("pinyin", key).associateBy { it.word }
        var picked = 0
        for (e in dict.lookupPinyin(key, 24)) {
            if (e.word.length != span) continue
            val uItem = userMap[e.word]
            val isBigramHit = maxPrevBigramBonus(prevWords, e.word) > 0.0
            if (picked >= 4 && uItem == null && !isBigramHit) continue
            if (picked < 4) picked++
            val ub = uItem?.let { userStore.effectiveBonus(it) } ?: 0.0
            val sc = (e.weight.toDouble() + ub) * weightScale + spanBonus
            val prev = exactByWord[e.word]
            if (prev == null || sc > prev) exactByWord[e.word] = sc
        }
        for ((w, item) in userMap) {
            if (w.length != span) continue
            val sc = (3000.0 + userStore.effectiveBonus(item)) * weightScale + spanBonus
            val prev = exactByWord[w]
            if (prev == null || sc > prev) exactByWord[w] = sc
        }
    }

    private fun isInitialToken(s: String): Boolean =
        s == "zh" || s == "ch" || s == "sh" || (s.length == 1 && s[0] in 'a'..'z' && s[0] !in "aeiouv")

    private fun isCompleteSyllable(s: String): Boolean =
        FuzzyPinyin.validSyllables.contains(s) || (s.endsWith("on") && FuzzyPinyin.validSyllables.contains("${s}g"))

    private fun topTrailingPrefixes(
        subSyls: List<String>,
        prevWords: Set<String>,
        maxK: Int,
    ): List<WordScore> {
        if (subSyls.isEmpty() || maxK <= 0) return emptyList()
        val bestByWord = HashMap<String, Double>()
        fun addCand(w: String, sc: Double) {
            val prev = bestByWord[w]
            if (prev == null || sc > prev) bestByWord[w] = sc
        }

        if (subSyls.size >= 2 && subSyls.all(::isInitialToken)) {
            val initKey = subSyls.joinToString("")
            for ((ik, iw) in FuzzyPinyin.expandInitials(initKey, fuzzyEnabled, fuzzyRules, 4)) {
                val uMap = userStore.getUserFreqs("pinyin", ik).associateBy { it.word }
                dict.lookupInitials(ik, 24).forEachIndexed { idx, e ->
                    if (idx >= 12 && maxPrevBigramBonus(prevWords, e.word) <= 0.0) return@forEachIndexed
                    if (e.word.length != subSyls.size) return@forEachIndexed
                    val ub = uMap[e.word]?.let { userStore.effectiveBonus(it) } ?: 0.0
                    addCand(e.word, (e.weight.toDouble() + ub) * iw * 0.80)
                }
            }
            if (bestByWord.isNotEmpty()) return sortAndTakeTopWordScores(bestByWord, prevWords, maxK)
        }

        if (subSyls.size == 2 && FuzzyPinyin.validSyllables.contains(subSyls[0])) {
            val lead = subSyls[0]
            val last = subSyls[1]
            val s2List = FuzzyPinyin.syllablesByPrefix[last].orEmpty()
            if (s2List.isEmpty()) return emptyList()
            val pvs = ArrayList<Pair<String, Double>>()
            pvs.add(lead to 1.0)
            if (fuzzyEnabled) {
                for (qv in FuzzyPinyin.expandQuery(lead, true, fuzzyRules, 4)) {
                    if (qv.fullKey != lead) pvs.add(qv.fullKey to qv.weight)
                }
            }
            for ((pk, pw) in pvs) {
                val scale = if (pw < 0.99) 0.75 else 0.85
                for (s2 in s2List) {
                    val fullK = pk + s2
                    val entries = dict.lookupPinyin(fullK, 24)
                    if (entries.isEmpty()) continue
                    val uMap = userStore.getUserFreqs("pinyin", fullK).associateBy { it.word }
                    entries.forEachIndexed { idx, e ->
                        if (idx >= 3 && maxPrevBigramBonus(prevWords, e.word) <= 0.0) return@forEachIndexed
                        if (e.word.length != 2) return@forEachIndexed
                        val ub = uMap[e.word]?.let { userStore.effectiveBonus(it) } ?: 0.0
                        addCand(e.word, (e.weight.toDouble() + ub) * pw * scale)
                    }
                }
            }
            return sortAndTakeTopWordScores(bestByWord, prevWords, maxK)
        }

        if (subSyls.size != 1) return emptyList()
        val sList = FuzzyPinyin.syllablesByPrefix[subSyls[0]].orEmpty()
        for (k in sList) {
            val entries = dict.lookupPinyin(k, 16)
            if (entries.isEmpty()) continue
            val uMap = userStore.getUserFreqs("pinyin", k).associateBy { it.word }
            entries.forEachIndexed { idx, e ->
                if (idx >= 2 && maxPrevBigramBonus(prevWords, e.word) <= 0.0) return@forEachIndexed
                if (e.word.length != 1) return@forEachIndexed
                val ub = uMap[e.word]?.let { userStore.effectiveBonus(it) } ?: 0.0
                addCand(e.word, (e.weight.toDouble() + ub) * 0.75)
            }
        }
        return sortAndTakeTopWordScores(bestByWord, prevWords, maxK)
    }

    private fun composeSentences(syls: List<String>, maxResults: Int = 5): List<ComposedSentence> {
        val n = syls.size
        if (n < 2 || n > 16 || maxResults <= 0) return emptyList()

        val beamK = 5
        val dp = Array(n + 1) { ArrayList<DpNode>() }
        dp[0].add(DpNode())

        fun pushNode(pos: Int, cand: DpNode) {
            val list = dp[pos]
            for (idx in list.indices) {
                val existing = list[idx]
                if (existing.text == cand.text) {
                    if (cand.score > existing.score || (!cand.usedPrefix && existing.usedPrefix && cand.score >= existing.score - 50.0)) {
                        list[idx] = cand
                    }
                    return
                }
            }
            list.add(cand)
        }

        fun pruneBeam(pos: Int, k: Int) {
            val list = dp[pos]
            if (list.size <= 1) return
            list.sortWith(compareByDescending<DpNode> { it.score }.thenBy { it.text })
            if (list.size > k) {
                list.subList(k, list.size).clear()
            }
        }

        for (i in 0 until n) {
            if (dp[i].isEmpty()) continue
            pruneBeam(i, beamK)
            val prevNodes = dp[i]
            val prevWords = HashSet<String>(prevNodes.size)
            for (pn in prevNodes) {
                if (pn.lastWord.isNotEmpty()) prevWords.add(pn.lastWord)
            }

            val maxSpan = minOf(4, n - i)
            for (span in maxSpan downTo 1) {
                val subSyls = syls.subList(i, i + span)
                val rawKey = subSyls.joinToString("")
                val spanBonus = when (span) {
                    2 -> 6000.0
                    3 -> 12000.0
                    4 -> 18000.0
                    else -> 0.0
                }
                val exactByWord = HashMap<String, Double>()
                if (subSyls.all(::isCompleteSyllable)) {
                    collectWordsForPinyinKey(rawKey, span, 1.0, spanBonus, prevWords, exactByWord)
                    // 整句 DP 同步接入模糊音变体与同步用户词频，否则「我是南方人」或高频单字会被压制
                    if (fuzzyEnabled) {
                        val fuzzyVars = FuzzyPinyin.expandQuery(subSyls.joinToString("'"), true, fuzzyRules, 6)
                        for (fv in fuzzyVars) {
                            if (fv.fullKey == rawKey) continue
                            collectWordsForPinyinKey(fv.fullKey, span, fv.weight, spanBonus, prevWords, exactByWord)
                        }
                    }
                }

                var usedPrefix = false
                val spanCands: List<WordScore> = if (exactByWord.isNotEmpty()) {
                    sortAndTakeTopWordScores(exactByWord, prevWords, 4)
                } else if (i > 0 && i + span == n && span <= 2) {
                    val prefSpanBonus = if (span >= 2) spanBonus * 0.72 else spanBonus
                    val hits = topTrailingPrefixes(subSyls, prevWords, 5)
                    usedPrefix = hits.isNotEmpty()
                    hits.map { WordScore(it.word, it.score + prefSpanBonus) }
                } else {
                    emptyList()
                }

                for (prev in prevNodes) {
                    for (w in spanCands) {
                        val bBonus = if (prev.lastWord.isNotEmpty()) userStore.getBigramBonus(prev.lastWord, w.word) else 0.0
                        pushNode(
                            i + span,
                            DpNode(
                                text = prev.text + w.word,
                                lastWord = w.word,
                                segments = prev.segments + w.word,
                                score = prev.score + w.score + bBonus,
                                usedPrefix = prev.usedPrefix || usedPrefix,
                                hasBigram = prev.hasBigram || bBonus > 0.0,
                            ),
                        )
                    }
                }
            }

            // 已学词对前缀直达捷径：当「前词 -> 后词」已被记录，仅打前词+后词前缀即可置顶预测
            if (i > 0 && n - i <= 2) {
                val trailingRaw = syls.subList(i, n).joinToString("")
                if (trailingRaw.isNotEmpty()) {
                    for (prev in prevNodes) {
                        if (prev.lastWord.isEmpty()) continue
                        for (item in userStore.getBigrams(prev.lastWord)) {
                            val nextPy = userStore.findUserPinyinCode(item.word) ?: continue
                            if (!(nextPy.startsWith(trailingRaw) && nextPy != trailingRaw)) continue
                            val bBonus = userStore.getBigramBonus(prev.lastWord, item.word)
                            pushNode(
                                n,
                                DpNode(
                                    text = prev.text + item.word,
                                    lastWord = item.word,
                                    segments = prev.segments + item.word,
                                    score = prev.score + 2600.0 + bBonus + 6000.0 * 0.72,
                                    usedPrefix = true,
                                    hasBigram = true,
                                ),
                            )
                        }
                    }
                }
            }
        }

        fun buildResult(nodes: List<DpNode>, scale: Double, allowComplete: Boolean): List<ComposedSentence> {
            return nodes
                .filter { it.text.isNotEmpty() }
                .sortedWith(compareByDescending<DpNode> { it.score }.thenBy { it.text })
                .take(maxResults)
                .map { nd ->
                    ComposedSentence(
                        text = nd.text,
                        segments = nd.segments,
                        score = nd.score * scale,
                        complete = allowComplete && !nd.usedPrefix,
                        hasBigram = nd.hasBigram,
                    )
                }
        }

        if (dp[n].isNotEmpty()) return buildResult(dp[n], 1.0, true)
        for (reach in n - 1 downTo 1) {
            if (dp[reach].isNotEmpty()) return buildResult(dp[reach], 0.7, false)
        }
        return emptyList()
    }

    private fun composeT9Sentence(digits: String): Triple<String, List<String>, Double>? {
        val n = minOf(digits.length, 24)
        val dpScore = DoubleArray(n + 1) { -1.0 }
        val dpText = arrayOfNulls<String>(n + 1)
        val dpLastWord = arrayOfNulls<String>(n + 1)
        val dpSegs = arrayOfNulls<List<String>>(n + 1)
        dpScore[0] = 0.0
        dpText[0] = ""
        dpSegs[0] = emptyList()

        for (i in 0 until n) {
            if (dpScore[i] < 0) continue
            val prevWord = dpLastWord[i].orEmpty()
            val maxLen = minOf(12, n - i)
            for (len in maxLen downTo 1) {
                val sub = digits.substring(i, i + len)
                val t9Vars = if (fuzzyEnabled) {
                    FuzzyPinyin.expandT9Digits(sub, true, fuzzyRules, 6)
                } else {
                    listOf(sub to 1.0)
                }
                var bestWord: String? = null
                var bestWeight = -1.0
                for ((vk, vw) in t9Vars) {
                    val userMap = userStore.getUserFreqsByT9(vk).associateBy { it.item.word }
                    for (e in dict.lookupT9(vk, 12)) {
                        val ub = userMap[e.word]?.let { userStore.effectiveBonus(it.item) } ?: 0.0
                        val bb = if (prevWord.isNotEmpty()) userStore.getBigramBonus(prevWord, e.word) else 0.0
                        val sc = (e.weight.toDouble() + ub) * vw + bb
                        if (sc > bestWeight) {
                            bestWeight = sc
                            bestWord = e.word
                        }
                    }
                    for (u in userMap.values) {
                        val bb = if (prevWord.isNotEmpty()) userStore.getBigramBonus(prevWord, u.item.word) else 0.0
                        val sc = (3000.0 + userStore.effectiveBonus(u.item)) * vw + bb
                        if (sc > bestWeight) {
                            bestWeight = sc
                            bestWord = u.item.word
                        }
                    }
                }
                if (bestWord == null && i > 0 && i + len == n) {
                    for ((vk, vw) in t9Vars) {
                        for ((fullK, e) in dict.lookupT9Prefix(vk, 12, 3)) {
                            val ub = userStore.getUserFreqsByT9(fullK).firstOrNull { it.item.word == e.word }
                                ?.let { userStore.effectiveBonus(it.item) } ?: 0.0
                            val bb = if (prevWord.isNotEmpty()) userStore.getBigramBonus(prevWord, e.word) else 0.0
                            val sc = (e.weight.toDouble() + ub) * vw * 0.75 + bb
                            if (sc > bestWeight) {
                                bestWeight = sc
                                bestWord = e.word
                            }
                        }
                    }
                }
                val word = bestWord ?: continue
                val nextScore = dpScore[i] + bestWeight + len * 900.0
                if (nextScore > dpScore[i + len]) {
                    dpScore[i + len] = nextScore
                    dpText[i + len] = dpText[i] + word
                    dpLastWord[i + len] = word
                    dpSegs[i + len] = (dpSegs[i].orEmpty()) + word
                }
            }
        }
        val finalStr = dpText[n]
        if (!finalStr.isNullOrEmpty()) return Triple(finalStr, dpSegs[n].orEmpty(), dpScore[n])
        for (reach in n - 1 downTo 1) {
            val part = dpText[reach]
            if (!part.isNullOrEmpty()) return Triple(part, dpSegs[reach].orEmpty(), dpScore[reach] * 0.7)
        }
        return null
    }

    private companion object {
        /** 拼音词条统一基准加分（对应桌面端 dict.pinyinBaseBonus），精确/模糊变体一视同仁。 */
        const val PINYIN_BASE_BONUS = 800.0

        /** 九宫格 T9 键基准加分：对所有模糊变体键统一生效，避免只有精确数字串才能出候选。 */
        const val T9_BASE_BONUS = 5000.0
    }
}
