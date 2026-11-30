package com.qinshu.ime.smart

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AppUpdaterTest {

    @Test
    fun extractAndroidVersionFiltersDesktopTags() {
        assertEquals("1.1.12", AppUpdater.extractAndroidVersion("android-v1.1.12"))
        assertNull(AppUpdater.extractAndroidVersion("v2.0.7"))
        assertNull(AppUpdater.extractAndroidVersion("latest"))
    }

    @Test
    fun compareVersionsHandlesNumericSegments() {
        assertTrue(AppUpdater.compareVersions("1.1.12", "1.1.10") > 0)
        assertTrue(AppUpdater.compareVersions("1.1.12", "1.1.11") > 0)
        assertTrue(AppUpdater.compareVersions("1.1.9", "1.1.10") < 0)
        assertEquals(0, AppUpdater.compareVersions("android-v1.1.12", "1.1.12"))
    }

    @Test
    fun pickLatestReleaseSelectsHighestVersion() {
        val list = listOf(
            AppUpdater.ReleaseInfo("android-v1.1.9", "1.1.9", "", "", "", "a.apk", "u1", 1, ""),
            AppUpdater.ReleaseInfo("android-v1.1.12", "1.1.12", "", "", "", "b.apk", "u2", 1, ""),
            AppUpdater.ReleaseInfo("android-v1.1.10", "1.1.10", "", "", "", "c.apk", "u3", 1, ""),
        )
        assertEquals("android-v1.1.12", AppUpdater.pickLatestRelease(list)?.tagName)
    }
}
