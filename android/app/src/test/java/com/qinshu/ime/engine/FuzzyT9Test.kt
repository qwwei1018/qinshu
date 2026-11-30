package com.qinshu.ime.engine

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class FuzzyT9Test {

    @Test
    fun anzuoExpandsToAnzhuoInQwertyAndT9() {
        val rules = FuzzyPinyin.defaultFuzzyRules()
        val qwertyVars = FuzzyPinyin.expandQuery("anzuo", true, rules).map { it.fullKey }
        assertTrue("expected anzhuo in $qwertyVars", qwertyVars.contains("anzhuo"))

        assertEquals("269486", FuzzyPinyin.stringToT9("anzhuo"))
        val t9Vars = FuzzyPinyin.expandT9Digits("26986", true, rules).map { it.first }
        assertTrue("expected 269486 (anzhuo) in $t9Vars", t9Vars.contains("269486"))
    }

    @Test
    fun lockedT9RestDigitsExpandsToPinyin() {
        val rules = FuzzyPinyin.defaultFuzzyRules()
        assertEquals("4849468", FuzzyPinyin.stringToT9("huizhou"))
        val rest = FuzzyPinyin.expandT9ToPinyinCandidates("9468", true, rules).map { it.first }
        assertTrue("expected zhou in $rest", rest.contains("zhou"))
    }
}

