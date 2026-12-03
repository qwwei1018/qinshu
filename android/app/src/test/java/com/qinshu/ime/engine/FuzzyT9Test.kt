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

    @Test
    fun onShorthandSegmentsAndExpandsForContinuousWords() {
        val rules = FuzzyPinyin.defaultFuzzyRules()
        assertEquals(
            listOf("pan", "zhong", "jian", "kong"),
            FuzzyPinyin.segmentPinyin("panzhonjiankong", 2).first(),
        )
        assertEquals(
            listOf("pan", "zhong", "jian", "kon"),
            FuzzyPinyin.segmentPinyin("panzhonjiankon", 2).first(),
        )
        assertTrue(FuzzyPinyin.expandSyllable("kon", true, rules).any { it.fullKey == "kong" })

        val t9Panzhon = FuzzyPinyin.expandT9Digits("7269466", true, rules).map { it.first }
        assertTrue("expected 72694664 (panzhong) in $t9Panzhon", t9Panzhon.contains("72694664"))

        val t9Jiankon = FuzzyPinyin.expandT9Digits("5426566", true, rules).map { it.first }
        assertTrue("expected 54265664 (jiankong) in $t9Jiankon", t9Jiankon.contains("54265664"))
    }

    @Test
    fun syllablesByPrefixContainsExpectedSuffixes() {
        val kList = FuzzyPinyin.syllablesByPrefix["k"].orEmpty()
        assertTrue("expected kang in $kList", kList.contains("kang"))
        assertTrue("expected kong in $kList", kList.contains("kong"))

        assertEquals(
            listOf("kong", "kou"),
            FuzzyPinyin.syllablesByPrefix["ko"].orEmpty(),
        )
    }

    @Test
    fun t97426IncludesShaoAndFuzzySao() {
        val rules = FuzzyPinyin.defaultFuzzyRules()
        val exact = FuzzyPinyin.t9ToSyllables["7426"].orEmpty()
        assertTrue("expected shao in $exact", exact.contains("shao"))
        assertTrue("expected >5 syllables in $exact", exact.size >= 6)

        val fuzzy = FuzzyPinyin.expandSyllable("shao", true, rules).map { it.fullKey }
        assertTrue("expected sao in $fuzzy", fuzzy.contains("sao"))

        val t9Vars = FuzzyPinyin.expandT9Digits("7426", true, rules).map { it.first }
        assertTrue("expected 726 (sao) in $t9Vars", t9Vars.contains("726"))
    }
}

