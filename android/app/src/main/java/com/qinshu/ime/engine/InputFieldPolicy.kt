package com.qinshu.ime.engine

/**
 * 纯 Kotlin 输入框直输与数字/算式页切换策略（零 Android 依赖，便于单元测试）：
 * - 分格验证码/尾号框跳格时保持数字键盘不弹回 26/9 键；
 * - 数字页默认直出字符，仅在 '=' / '(' 开头或普通文本框里紧跟运算符且光标前为合法数值时拉回算式缓冲。
 */
object InputFieldPolicy {

    private val CALC_OPERAND_REGEX = Regex("""(?:^|[^\d.\-/])((?:0|0\.\d+|[1-9]\d*(?:\.\d+)?))$""")

    fun isDigitChar(ch: Char): Boolean = ch in '0'..'9'

    fun isAsciiLetter(ch: Char): Boolean = ch in 'a'..'z' || ch in 'A'..'Z'

    fun isCalcOperator(ch: Char): Boolean = ch in "+-*/%"

    fun normalizeCalcSymbol(symbol: String): Char? {
        val mapped = when (symbol) {
            "×" -> "*"
            "÷" -> "/"
            "＋" -> "+"
            "－" -> "-"
            "＝" -> "="
            "％" -> "%"
            else -> symbol
        }
        return if (mapped.length == 1 && mapped[0] in "+-*/%=.()") mapped[0] else null
    }

    /**
     * 当从普通文本框（如 H5 `<input type="text" maxlength="1">`）切入下一格时，
     * 若刚直出过数字且短时间内聚焦到同类型空框（或宿主 restartInput），保持数字页不弹回。
     */
    fun shouldKeepNumPageOnJump(
        wasNumPage: Boolean,
        restarting: Boolean,
        samePackageAndType: Boolean,
        elapsedMsSinceLastNumCommit: Long,
        initialSelStart: Int,
        initialSelEnd: Int,
    ): Boolean {
        if (!wasNumPage) return false
        if (restarting) return true
        return samePackageAndType &&
            elapsedMsSinceLastNumCommit in 0L..600L &&
            initialSelStart <= 0 &&
            initialSelEnd <= 0
    }

    /**
     * 从光标前文本提取可拉回算式缓冲的尾部操作数。
     * 排除前导零编号（如 020）、日期/电话连字符片段（如 020-1234、2026/12）与超长串。
     */
    fun extractCalcOperand(textBeforeCursor: String): String? {
        if (textBeforeCursor.isEmpty()) return null
        val match = CALC_OPERAND_REGEX.find(textBeforeCursor)?.groupValues?.getOrNull(1) ?: return null
        return if (match.length in 1..16) match else null
    }
}
