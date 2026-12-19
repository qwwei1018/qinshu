package com.qinshu.ime.engine

import android.content.ContentValues
import android.content.Context
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import android.util.LruCache
import org.json.JSONArray
import org.json.JSONObject
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale

/**
 * 低内存用户动态词频与自定义短语存储（SQLite WAL + 有界 LRU 缓存）。
 * - 继承桌面版分档提权（首页首位 +600，首页非首位 +1500，第 2 页及以上 +2500，上限 15,000）
 * - 新增 7 天近期活跃加权，确保近期常用词稳居首屏
 * - 支持与桌面版 user_dict.json / phrases.txt 双向导入导出
 */
class UserDictStore(context: Context) : SQLiteOpenHelper(context, DB_NAME, null, DB_VERSION) {

    data class FreqItem(
        val word: String,
        val bonus: Int,
        val lastUsedMs: Long,
        val pinned: Boolean,
    )

    data class T9FreqItem(
        val code: String,
        val item: FreqItem,
    )

    // 有界 LRU 缓存（最多缓存 512 个高频 code 桶，约 < 300 KB RAM），支持 onTrimMemory 一键清空
    private val cache = LruCache<String, List<FreqItem>>(512)
    private val wordPinyinCache = LruCache<String, String>(256)
    private val phraseMap = LinkedHashMap<String, MutableList<String>>()
    @Volatile
    private var t9UserIndex: Map<String, List<T9FreqItem>>? = null
    private val zhWeekdays = arrayOf("星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六")

    init {
        setWriteAheadLoggingEnabled(true)
        loadPhrasesFromDb()
    }

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL(
            """
            CREATE TABLE IF NOT EXISTS user_freq (
                source TEXT NOT NULL,
                code TEXT NOT NULL,
                word TEXT NOT NULL,
                bonus INTEGER NOT NULL DEFAULT 0,
                last_used_ms INTEGER NOT NULL DEFAULT 0,
                pinned INTEGER NOT NULL DEFAULT 0,
                rev INTEGER NOT NULL DEFAULT 0,
                deleted INTEGER NOT NULL DEFAULT 0,
                PRIMARY KEY (source, code, word)
            )
            """.trimIndent(),
        )
        db.execSQL("CREATE INDEX IF NOT EXISTS idx_user_freq_lookup ON user_freq(source, code)")
        db.execSQL("CREATE INDEX IF NOT EXISTS idx_user_freq_rev ON user_freq(rev)")
        db.execSQL(
            """
            CREATE TABLE IF NOT EXISTS custom_phrases (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                abbr TEXT NOT NULL,
                content TEXT NOT NULL,
                rev INTEGER NOT NULL DEFAULT 0,
                updated_at_ms INTEGER NOT NULL DEFAULT 0,
                deleted INTEGER NOT NULL DEFAULT 0
            )
            """.trimIndent(),
        )
        db.execSQL(
            """
            CREATE TABLE IF NOT EXISTS sync_meta (
                k TEXT PRIMARY KEY,
                v INTEGER NOT NULL DEFAULT 0
            )
            """.trimIndent(),
        )
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
        if (oldVersion < 2) {
            runCatching { db.execSQL("ALTER TABLE user_freq ADD COLUMN rev INTEGER NOT NULL DEFAULT 0") }
            runCatching { db.execSQL("ALTER TABLE user_freq ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0") }
            runCatching { db.execSQL("CREATE INDEX IF NOT EXISTS idx_user_freq_rev ON user_freq(rev)") }
            runCatching { db.execSQL("ALTER TABLE custom_phrases ADD COLUMN rev INTEGER NOT NULL DEFAULT 0") }
            runCatching { db.execSQL("ALTER TABLE custom_phrases ADD COLUMN updated_at_ms INTEGER NOT NULL DEFAULT 0") }
            runCatching { db.execSQL("ALTER TABLE custom_phrases ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0") }
            db.execSQL(
                """
                CREATE TABLE IF NOT EXISTS sync_meta (
                    k TEXT PRIMARY KEY,
                    v INTEGER NOT NULL DEFAULT 0
                )
                """.trimIndent(),
            )
        }
    }

    private fun nextLocalSeq(db: SQLiteDatabase): Long {
        var cur = 0L
        db.rawQuery("SELECT v FROM sync_meta WHERE k='local_seq'", null).use { c ->
            if (c.moveToFirst()) cur = c.getLong(0)
        }
        val next = cur + 1L
        val cv = ContentValues().apply {
            put("k", "local_seq")
            put("v", next)
        }
        db.insertWithOnConflict("sync_meta", null, cv, SQLiteDatabase.CONFLICT_REPLACE)
        return next
    }

    fun getLocalSeq(): Long {
        var cur = 0L
        readableDatabase.rawQuery("SELECT v FROM sync_meta WHERE k='local_seq'", null).use { c ->
            if (c.moveToFirst()) cur = c.getLong(0)
        }
        return cur
    }

    fun trimCache() {
        cache.evictAll()
        wordPinyinCache.evictAll()
        t9UserIndex = null
    }

    /** 释放仅九宫格模式需要的全量倒排索引，避免闲置或全键盘模式下长期驻留堆内存。 */
    fun releaseT9Index() {
        t9UserIndex = null
    }

    /** 添加或更新一条个人拼音词条；连续全拼作为查询 key，写入应用私有 SQLite，覆盖安装不丢。 */
    fun addPinyinEntry(word: String, pinyin: String, weight: Int): Boolean {
        val w = word.trim()
        val code = pinyin.trim().lowercase(Locale.ROOT).replace("'", "").replace(" ", "")
        if (w.isEmpty() || code.isEmpty()) return false
        val bonus = weight.coerceIn(0, MAX_USER_BONUS)
        val db = writableDatabase
        val rev = nextLocalSeq(db)
        val cv = ContentValues().apply {
            put("source", "pinyin")
            put("code", code)
            put("word", w)
            put("bonus", bonus)
            put("last_used_ms", System.currentTimeMillis())
            put("pinned", 0)
            put("rev", rev)
            put("deleted", 0)
        }
        val ok = db.insertWithOnConflict("user_freq", null, cv, SQLiteDatabase.CONFLICT_REPLACE) >= 0
        if (ok) trimCache()
        return ok
    }

    fun countPinyinEntries(): Int {
        var count = 0
        readableDatabase.rawQuery(
            "SELECT COUNT(*) FROM user_freq WHERE source='pinyin' AND deleted=0",
            null,
        ).use { c -> if (c.moveToFirst()) count = c.getInt(0) }
        return count
    }

    @Synchronized
    private fun ensureT9UserIndex(): Map<String, List<T9FreqItem>> {
        t9UserIndex?.let { return it }
        val grouped = HashMap<String, HashMap<String, T9FreqItem>>()
        readableDatabase.rawQuery(
            "SELECT code, word, bonus, last_used_ms, pinned FROM user_freq WHERE source='pinyin' AND deleted=0",
            null,
        ).use { c ->
            while (c.moveToNext()) {
                val code = c.getString(0).lowercase().trim()
                val word = c.getString(1)
                if (code.isEmpty() || word.isEmpty()) continue
                val isDigits = code.all { it in '2'..'9' }
                val t9Key = if (isDigits) code else FuzzyPinyin.stringToT9(code)
                if (t9Key.isEmpty()) continue
                val item = FreqItem(
                    word = word,
                    bonus = c.getInt(2),
                    lastUsedMs = c.getLong(3),
                    pinned = c.getInt(4) != 0,
                )
                val bucket = grouped.getOrPut(t9Key) { HashMap() }
                val prev = bucket[word]
                val better = prev == null ||
                    item.bonus > prev.item.bonus ||
                    (item.bonus == prev.item.bonus && !isDigits && prev.code.all { it in '2'..'9' })
                if (better) {
                    bucket[word] = T9FreqItem(code = code, item = item)
                }
            }
        }
        if (grouped.isEmpty()) {
            t9UserIndex = emptyMap()
            return emptyMap()
        }
        val built = HashMap<String, List<T9FreqItem>>(grouped.size)
        for ((k, bucket) in grouped) {
            built[k] = bucket.values
                .sortedWith(compareByDescending<T9FreqItem> { it.item.pinned }.thenByDescending { it.item.bonus })
                .take(20)
        }
        t9UserIndex = built
        return built
    }

    fun getUserFreqsByT9(t9Key: String): List<T9FreqItem> =
        if (t9Key.isEmpty()) emptyList() else ensureT9UserIndex()[t9Key].orEmpty()

    fun queryPhrasesByT9(t9Key: String): List<Candidate> {
        if (t9Key.length < 2) return emptyList()
        val out = ArrayList<Candidate>()
        for ((abbr, list) in phraseMap) {
            if (FuzzyPinyin.stringToT9(abbr) == t9Key) {
                list.forEachIndexed { idx, tpl ->
                    out.add(
                        Candidate(
                            text = expandPhraseVars(tpl),
                            code = abbr,
                            source = "phrase",
                            score = 38000.0 - idx * 20,
                            hint = "短语",
                        ),
                    )
                }
            }
        }
        return out
    }

    fun getUserFreqs(source: String, code: String): List<FreqItem> {
        val ck = code.lowercase()
        val cacheKey = "$source:$ck"
        cache.get(cacheKey)?.let { return it }

        val list = ArrayList<FreqItem>()
        readableDatabase.rawQuery(
            "SELECT word, bonus, last_used_ms, pinned FROM user_freq WHERE source=? AND code=? AND deleted=0 ORDER BY pinned DESC, bonus DESC LIMIT 20",
            arrayOf(source, ck),
        ).use { c ->
            while (c.moveToNext()) {
                list.add(
                    FreqItem(
                        word = c.getString(0),
                        bonus = c.getInt(1),
                        lastUsedMs = c.getLong(2),
                        pinned = c.getInt(3) != 0,
                    ),
                )
            }
        }
        cache.put(cacheKey, list)
        return list
    }

    /** 计算带近期活跃加成的动态词频总分 */
    fun effectiveBonus(item: FreqItem, nowMs: Long = System.currentTimeMillis()): Double {
        var score = item.bonus.toDouble()
        if (item.pinned) score += 25000.0
        val ageDays = ((nowMs - item.lastUsedMs).coerceAtLeast(0L)) / 86_400_000.0
        if (ageDays <= 7.0) {
            // 7 天内刚用过的常用词额外加权（最高 +2400），快速稳固首屏排序
            score += (1.0 - ageDays / 7.0) * 2400.0
        }
        return score
    }

    fun boostSelection(source: String, code: String, word: String, absIndex: Int, pageSize: Int = 5) {
        val ck = code.lowercase().trim()
        if (ck.isEmpty() || word.isEmpty()) return
        val delta = when {
            absIndex >= pageSize -> 2500
            absIndex > 0 -> 1500
            else -> 600
        }
        upsertBonus(source, ck, word, delta)
    }

    fun isValidBigramWord(word: String): Boolean {
        val w = word.trim()
        if (w.length !in 1..4) return false
        return w.all { it in '\u4E00'..'\u9FFF' }
    }

    fun recordBigram(prevWord: String, nextWord: String, delta: Int = 1800) {
        val pw = prevWord.trim()
        val nw = nextWord.trim()
        if (!isValidBigramWord(pw) || !isValidBigramWord(nw)) return
        if (pw.length + nw.length < 3) return
        upsertBonus("bigram", pw, nw, delta)
    }

    fun recordBigrams(segments: List<String>) {
        for (i in 0 until segments.size - 1) {
            recordBigram(segments[i], segments[i + 1])
        }
    }

    fun getBigrams(prevWord: String): List<FreqItem> {
        val pw = prevWord.trim()
        return if (pw.isEmpty()) emptyList() else getUserFreqs("bigram", pw)
    }

    fun getBigramBonus(prevWord: String, nextWord: String): Double {
        val pw = prevWord.trim()
        val nw = nextWord.trim()
        if (pw.isEmpty() || nw.isEmpty()) return 0.0
        val item = getUserFreqs("bigram", pw).firstOrNull { it.word == nw } ?: return 0.0
        return 2200.0 + effectiveBonus(item) * 0.65
    }

    fun findUserPinyinCode(word: String): String? {
        val w = word.trim()
        if (w.isEmpty()) return null
        wordPinyinCache.get(w)?.let { cached ->
            return cached.ifEmpty { null }
        }
        var found: String? = null
        readableDatabase.rawQuery(
            "SELECT code FROM user_freq WHERE source='pinyin' AND word=? AND deleted=0 ORDER BY bonus DESC LIMIT 1",
            arrayOf(w),
        ).use { c ->
            if (c.moveToFirst()) {
                val code = c.getString(0)?.lowercase()?.trim().orEmpty()
                if (code.isNotEmpty() && code.all { it in 'a'..'z' }) {
                    found = code
                }
            }
        }
        wordPinyinCache.put(w, found.orEmpty())
        return found
    }

    /** 生词自动学习：把未入库的英文手打词按前 2-4 字母前缀与全词索引写入本地动态词频库 */
    fun learnEnglishWord(word: String) {
        val clean = word.trim().lowercase()
        if (clean.length !in 2..32 || !clean.all { it in 'a'..'z' }) return
        val maxPrefix = minOf(4, clean.length)
        for (len in 2..maxPrefix) {
            upsertBonus("english", clean.substring(0, len), clean, 700)
        }
        if (clean.length > 4) {
            upsertBonus("english", clean, clean, 900)
        }
    }

    fun pinWord(source: String, code: String, word: String, pinned: Boolean) {
        val ck = code.lowercase().trim()
        val db = writableDatabase
        val rev = nextLocalSeq(db)
        val cv = ContentValues().apply {
            put("source", source)
            put("code", ck)
            put("word", word)
            put("bonus", if (pinned) 8000 else 0)
            put("last_used_ms", System.currentTimeMillis())
            put("pinned", if (pinned) 1 else 0)
            put("rev", rev)
            put("deleted", 0)
        }
        db.insertWithOnConflict("user_freq", null, cv, SQLiteDatabase.CONFLICT_REPLACE)
        cache.remove("$source:$ck")
        if (source == "pinyin") wordPinyinCache.remove(word)
        t9UserIndex = null
    }

    fun deleteUserWord(source: String, code: String, word: String) {
        val ck = code.lowercase().trim()
        val db = writableDatabase
        val rev = nextLocalSeq(db)
        val cv = ContentValues().apply {
            put("source", source)
            put("code", ck)
            put("word", word)
            put("bonus", 0)
            put("last_used_ms", System.currentTimeMillis())
            put("pinned", 0)
            put("rev", rev)
            put("deleted", 1)
        }
        db.insertWithOnConflict("user_freq", null, cv, SQLiteDatabase.CONFLICT_REPLACE)
        cache.remove("$source:$ck")
        if (source == "pinyin") wordPinyinCache.remove(word)
        t9UserIndex = null
    }

    private fun upsertBonus(source: String, ck: String, word: String, delta: Int) {
        val now = System.currentTimeMillis()
        val db = writableDatabase
        var curBonus = 0
        var curPinned = 0
        db.rawQuery(
            "SELECT bonus, pinned FROM user_freq WHERE source=? AND code=? AND word=? AND deleted=0",
            arrayOf(source, ck, word),
        ).use { c ->
            if (c.moveToFirst()) {
                curBonus = c.getInt(0)
                curPinned = c.getInt(1)
            }
        }
        val next = (curBonus + delta).coerceAtMost(MAX_USER_BONUS)
        val rev = nextLocalSeq(db)
        val cv = ContentValues().apply {
            put("source", source)
            put("code", ck)
            put("word", word)
            put("bonus", next)
            put("last_used_ms", now)
            put("pinned", curPinned)
            put("rev", rev)
            put("deleted", 0)
        }
        db.insertWithOnConflict("user_freq", null, cv, SQLiteDatabase.CONFLICT_REPLACE)
        cache.remove("$source:$ck")
        if (source == "pinyin") wordPinyinCache.remove(word)
        t9UserIndex = null
    }

    // =========================================================================
    // 局域网双向增量导出与 CRDT 合并（与桌面端 internal/dict/sync_delta.go 对齐）
    // =========================================================================

    fun exportDeltaOps(sinceSeq: Long): JSONArray {
        val arr = JSONArray()
        readableDatabase.rawQuery(
            "SELECT source, code, word, bonus, last_used_ms, pinned, deleted, rev FROM user_freq WHERE rev > ? ORDER BY rev ASC",
            arrayOf(sinceSeq.toString()),
        ).use { c ->
            while (c.moveToNext()) {
                arr.put(
                    JSONObject().apply {
                        put("seq", c.getLong(7))
                        put("kind", "freq")
                        put("source", c.getString(0))
                        put("code", c.getString(1))
                        put("word", c.getString(2))
                        put("bonus", c.getInt(3))
                        put("updated_at_ms", c.getLong(4))
                        put("pinned", c.getInt(5) != 0)
                        put("deleted", c.getInt(6) != 0)
                    },
                )
            }
        }
        readableDatabase.rawQuery(
            "SELECT abbr, content, updated_at_ms, deleted, rev FROM custom_phrases WHERE rev > ? ORDER BY rev ASC",
            arrayOf(sinceSeq.toString()),
        ).use { c ->
            while (c.moveToNext()) {
                arr.put(
                    JSONObject().apply {
                        put("seq", c.getLong(4))
                        put("kind", "phrase")
                        put("code", c.getString(0))
                        put("word", c.getString(1))
                        put("updated_at_ms", c.getLong(2))
                        put("deleted", c.getInt(3) != 0)
                    },
                )
            }
        }
        return arr
    }

    fun exportFullSnapshotOps(): JSONArray {
        val arr = JSONArray()
        readableDatabase.rawQuery(
            "SELECT source, code, word, bonus, last_used_ms, pinned FROM user_freq WHERE deleted=0",
            null,
        ).use { c ->
            while (c.moveToNext()) {
                arr.put(
                    JSONObject().apply {
                        put("kind", "freq")
                        put("source", c.getString(0))
                        put("code", c.getString(1))
                        put("word", c.getString(2))
                        put("bonus", c.getInt(3))
                        put("updated_at_ms", c.getLong(4))
                        put("pinned", c.getInt(5) != 0)
                        put("deleted", false)
                    },
                )
            }
        }
        readableDatabase.rawQuery(
            "SELECT abbr, content, updated_at_ms FROM custom_phrases WHERE deleted=0",
            null,
        ).use { c ->
            while (c.moveToNext()) {
                arr.put(
                    JSONObject().apply {
                        put("kind", "phrase")
                        put("code", c.getString(0))
                        put("word", c.getString(1))
                        put("updated_at_ms", c.getLong(2))
                        put("deleted", false)
                    },
                )
            }
        }
        return arr
    }

    /**
     * 合并来自 Win11 桌面端的增量操作：
     * - 词频 bonus 取 max(local, remote) 并封顶 MAX_USER_BONUS（不递增本机 rev，避免回弹循环）
     * - 置顶与软删除按 updated_at_ms LWW 处理
     * - 自定义短语按 (abbr, content) 去重并集
     */
    fun mergeRemoteOps(ops: JSONArray): Int {
        if (ops.length() == 0) return 0
        val db = writableDatabase
        var applied = 0
        var phraseTouched = false
        val now = System.currentTimeMillis()
        db.beginTransaction()
        try {
            for (i in 0 until ops.length()) {
                val obj = ops.optJSONObject(i) ?: continue
                val kind = obj.optString("kind", "")
                val code = obj.optString("code", "").lowercase().trim()
                val word = obj.optString("word", "").trim()
                if (code.isEmpty() || word.isEmpty()) continue
                val remoteTs = obj.optLong("updated_at_ms", now).coerceAtLeast(1L)
                val deleted = obj.optBoolean("deleted", false)

                when (kind) {
                    "freq" -> {
                        val src = obj.optString("source", "")
                        if (src !in setOf("pinyin", "english", "phrase", "command", "bigram")) continue
                        val remoteBonus = obj.optInt("bonus", 0).coerceIn(0, MAX_USER_BONUS)
                        val remotePinned = if (obj.optBoolean("pinned", false)) 1 else 0

                        var exists = false
                        var curBonus = 0
                        var curTs = 0L
                        var curPinned = 0
                        var curRev = 0L
                        var curDel = 0
                        db.rawQuery(
                            "SELECT bonus, last_used_ms, pinned, rev, deleted FROM user_freq WHERE source=? AND code=? AND word=?",
                            arrayOf(src, code, word),
                        ).use { c ->
                            if (c.moveToFirst()) {
                                exists = true
                                curBonus = c.getInt(0)
                                curTs = c.getLong(1)
                                curPinned = c.getInt(2)
                                curRev = c.getLong(3)
                                curDel = c.getInt(4)
                            }
                        }

                        if (deleted) {
                            if (exists && curDel == 0 && remoteTs >= curTs) {
                                val cv = ContentValues().apply {
                                    put("source", src)
                                    put("code", code)
                                    put("word", word)
                                    put("bonus", 0)
                                    put("last_used_ms", remoteTs)
                                    put("pinned", 0)
                                    put("rev", curRev)
                                    put("deleted", 1)
                                }
                                db.insertWithOnConflict("user_freq", null, cv, SQLiteDatabase.CONFLICT_REPLACE)
                                applied++
                            }
                        } else {
                            val mergedBonus = maxOf(if (curDel == 0) curBonus else 0, remoteBonus)
                            val mergedPinned = if (remoteTs >= curTs) remotePinned else curPinned
                            val mergedTs = maxOf(curTs, remoteTs)
                            if (!exists || curDel == 1 || mergedBonus != curBonus || mergedPinned != curPinned) {
                                val cv = ContentValues().apply {
                                    put("source", src)
                                    put("code", code)
                                    put("word", word)
                                    put("bonus", mergedBonus)
                                    put("last_used_ms", mergedTs)
                                    put("pinned", mergedPinned)
                                    put("rev", curRev) // 保持本地 rev 不变，防止下次把电脑的词再回推
                                    put("deleted", 0)
                                }
                                db.insertWithOnConflict("user_freq", null, cv, SQLiteDatabase.CONFLICT_REPLACE)
                                applied++
                            }
                        }
                    }

                    "phrase" -> {
                        if (deleted) {
                            val n = db.delete("custom_phrases", "abbr=? AND content=?", arrayOf(code, word))
                            if (n > 0) {
                                phraseTouched = true
                                applied++
                            }
                        } else {
                            var found = false
                            db.rawQuery(
                                "SELECT 1 FROM custom_phrases WHERE abbr=? AND content=? AND deleted=0 LIMIT 1",
                                arrayOf(code, word),
                            ).use { c -> found = c.moveToFirst() }
                            if (!found) {
                                val cv = ContentValues().apply {
                                    put("abbr", code)
                                    put("content", word)
                                    put("rev", 0L)
                                    put("updated_at_ms", remoteTs)
                                    put("deleted", 0)
                                }
                                db.insert("custom_phrases", null, cv)
                                phraseTouched = true
                                applied++
                            }
                        }
                    }
                }
            }
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
        cache.evictAll()
        wordPinyinCache.evictAll()
        t9UserIndex = null
        if (phraseTouched) loadPhrasesFromDb()
        return applied
    }

    // =========================================================================
    // 自定义短语与桌面版 user_dict.json / phrases.txt 互通
    // =========================================================================

    fun queryPhrases(code: String): List<Candidate> {
        val list = phraseMap[code.lowercase()] ?: return emptyList()
        return list.mapIndexed { idx, tpl ->
            Candidate(
                text = expandPhraseVars(tpl),
                code = code.lowercase(),
                source = "phrase",
                score = 38000.0 - idx * 20,
                hint = "短语",
            )
        }
    }

    fun importDesktopUserDictJson(jsonText: String): Int {
        val root = JSONObject(jsonText)
        val now = System.currentTimeMillis()
        var imported = 0
        val db = writableDatabase
        db.beginTransaction()
        try {
            for (source in arrayOf("pinyin", "english", "phrase", "command", "bigram")) {
                val sec = root.optJSONObject(source) ?: continue
                val codes = sec.keys()
                while (codes.hasNext()) {
                    val code = codes.next().lowercase()
                    val wordsObj = sec.optJSONObject(code) ?: continue
                    val words = wordsObj.keys()
                    while (words.hasNext()) {
                        val word = words.next()
                        val bonus = wordsObj.optInt(word, 600).coerceIn(0, MAX_USER_BONUS)
                        val cv = ContentValues().apply {
                            put("source", source)
                            put("code", code)
                            put("word", word)
                            put("bonus", bonus)
                            put("last_used_ms", now)
                            put("pinned", 0)
                        }
                        db.insertWithOnConflict("user_freq", null, cv, SQLiteDatabase.CONFLICT_REPLACE)
                        imported++
                    }
                }
            }
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
        cache.evictAll()
        wordPinyinCache.evictAll()
        t9UserIndex = null
        return imported
    }

    fun exportDesktopUserDictJson(): String {
        val root = JSONObject()
        val sections = mapOf(
            "pinyin" to JSONObject(),
            "english" to JSONObject(),
            "phrase" to JSONObject(),
            "command" to JSONObject(),
            "bigram" to JSONObject(),
        )
        readableDatabase.rawQuery("SELECT source, code, word, bonus FROM user_freq", null).use { c ->
            while (c.moveToNext()) {
                val src = c.getString(0)
                val sec = sections[src] ?: continue
                val code = c.getString(1)
                val bucket = sec.optJSONObject(code) ?: JSONObject().also { sec.put(code, it) }
                bucket.put(c.getString(2), c.getInt(3))
            }
        }
        sections.forEach { (k, v) -> root.put(k, v) }
        return root.toString(2)
    }

    fun importPhrasesTxt(text: String): Int {
        val db = writableDatabase
        var count = 0
        db.beginTransaction()
        try {
            db.delete("custom_phrases", null, null)
            for (rawLine in text.lineSequence()) {
                val line = rawLine.removePrefix("\uFEFF").trim()
                if (line.isEmpty() || line.startsWith("#")) continue
                val eq = line.indexOf('=')
                val tab = line.indexOf('\t')
                val sep = if (eq > 0) eq else tab
                if (sep <= 0) continue
                val abbr = line.substring(0, sep).trim().lowercase()
                val content = line.substring(sep + 1).trim()
                if (abbr.isNotEmpty() && content.isNotEmpty()) {
                    val cv = ContentValues().apply {
                        put("abbr", abbr)
                        put("content", content)
                    }
                    db.insert("custom_phrases", null, cv)
                    count++
                }
            }
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
        loadPhrasesFromDb()
        return count
    }

    private fun loadPhrasesFromDb() {
        phraseMap.clear()
        readableDatabase.rawQuery("SELECT abbr, content FROM custom_phrases WHERE deleted=0 ORDER BY id ASC", null).use { c ->
            while (c.moveToNext()) {
                phraseMap.getOrPut(c.getString(0)) { ArrayList() }.add(c.getString(1))
            }
        }
        if (phraseMap.isEmpty()) {
            phraseMap["qs"] = mutableListOf("Qin书输入法", "QinShu IME")
            phraseMap["ok"] = mutableListOf("好的，没问题！", "收到，马上处理。")
            phraseMap["dt"] = mutableListOf("\$year-\$month-\$day \$hour:\$minute:\$second")
        }
    }

    private fun expandPhraseVars(tpl: String): String {
        if (!tpl.contains('$')) return tpl
        val now = Date()
        val cal = Calendar.getInstance()
        return tpl
            .replace("\$year", SimpleDateFormat("yyyy", Locale.US).format(now))
            .replace("\$month", SimpleDateFormat("MM", Locale.US).format(now))
            .replace("\$day", SimpleDateFormat("dd", Locale.US).format(now))
            .replace("\$hour", SimpleDateFormat("HH", Locale.US).format(now))
            .replace("\$minute", SimpleDateFormat("mm", Locale.US).format(now))
            .replace("\$second", SimpleDateFormat("ss", Locale.US).format(now))
            .replace("\$weekday", zhWeekdays[cal.get(Calendar.DAY_OF_WEEK) - 1])
    }

    companion object {
        private const val DB_NAME = "qinshu_user.db"
        private const val DB_VERSION = 2
        private const val MAX_USER_BONUS = 15000
    }
}
