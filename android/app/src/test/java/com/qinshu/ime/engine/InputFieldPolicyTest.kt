package com.qinshu.ime.engine

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class InputFieldPolicyTest {

    @Test
    fun testExtractCalcOperandAcceptsValidNumbers() {
        assertEquals("11", InputFieldPolicy.extractCalcOperand("11"))
        assertEquals("128", InputFieldPolicy.extractCalcOperand("金额128"))
        assertEquals("12.5", InputFieldPolicy.extractCalcOperand("共 12.5"))
        assertEquals("0.5", InputFieldPolicy.extractCalcOperand("0.5"))
        assertEquals("0", InputFieldPolicy.extractCalcOperand("0"))
    }

    @Test
    fun testExtractCalcOperandRejectsPhoneDatesAndLeadingZeros() {
        assertNull(InputFieldPolicy.extractCalcOperand(""))
        assertNull(InputFieldPolicy.extractCalcOperand("020"))
        assertNull(InputFieldPolicy.extractCalcOperand("0012"))
        assertNull(InputFieldPolicy.extractCalcOperand("020-1234"))
        assertNull(InputFieldPolicy.extractCalcOperand("2026/12"))
        assertNull(InputFieldPolicy.extractCalcOperand("1.2.3"))
        assertNull(InputFieldPolicy.extractCalcOperand("12345678901234567"))
        assertNull(InputFieldPolicy.extractCalcOperand("abc"))
    }

    @Test
    fun testShouldKeepNumPageOnJump() {
        assertTrue(
            InputFieldPolicy.shouldKeepNumPageOnJump(
                wasNumPage = true,
                restarting = true,
                samePackageAndType = false,
                elapsedMsSinceLastNumCommit = 5000L,
                initialSelStart = 3,
                initialSelEnd = 3,
            ),
        )
        assertTrue(
            InputFieldPolicy.shouldKeepNumPageOnJump(
                wasNumPage = true,
                restarting = false,
                samePackageAndType = true,
                elapsedMsSinceLastNumCommit = 180L,
                initialSelStart = 0,
                initialSelEnd = 0,
            ),
        )
        assertTrue(
            InputFieldPolicy.shouldKeepNumPageOnJump(
                wasNumPage = true,
                restarting = false,
                samePackageAndType = true,
                elapsedMsSinceLastNumCommit = 180L,
                initialSelStart = -1,
                initialSelEnd = -1,
            ),
        )
        assertFalse(
            InputFieldPolicy.shouldKeepNumPageOnJump(
                wasNumPage = true,
                restarting = false,
                samePackageAndType = true,
                elapsedMsSinceLastNumCommit = 1200L,
                initialSelStart = 0,
                initialSelEnd = 0,
            ),
        )
        assertFalse(
            InputFieldPolicy.shouldKeepNumPageOnJump(
                wasNumPage = false,
                restarting = true,
                samePackageAndType = true,
                elapsedMsSinceLastNumCommit = 50L,
                initialSelStart = 0,
                initialSelEnd = 0,
            ),
        )
        assertFalse(
            InputFieldPolicy.shouldKeepNumPageOnJump(
                wasNumPage = true,
                restarting = false,
                samePackageAndType = false,
                elapsedMsSinceLastNumCommit = 50L,
                initialSelStart = 0,
                initialSelEnd = 0,
            ),
        )
    }

    @Test
    fun testNormalizeCalcSymbol() {
        assertEquals('*', InputFieldPolicy.normalizeCalcSymbol("×"))
        assertEquals('/', InputFieldPolicy.normalizeCalcSymbol("÷"))
        assertEquals('+', InputFieldPolicy.normalizeCalcSymbol("＋"))
        assertEquals('-', InputFieldPolicy.normalizeCalcSymbol("－"))
        assertEquals('=', InputFieldPolicy.normalizeCalcSymbol("＝"))
        assertEquals('%', InputFieldPolicy.normalizeCalcSymbol("％"))
        assertEquals('(', InputFieldPolicy.normalizeCalcSymbol("("))
        assertNull(InputFieldPolicy.normalizeCalcSymbol("€"))
        assertNull(InputFieldPolicy.normalizeCalcSymbol("「」"))
    }
}
