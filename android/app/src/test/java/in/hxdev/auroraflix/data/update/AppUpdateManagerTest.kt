package `in`.hxdev.auroraflix.data.update

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class AppUpdateManagerTest {
    @get:Rule
    val tempFolder = TemporaryFolder()

    @Test
    fun compareAppVersionsHandlesSemverAndPrefixes() {
        assertTrue(AppUpdateMath.compareAppVersions("1.0.8", "1.0.7") > 0)
        assertTrue(AppUpdateMath.compareAppVersions("v1.1.0", "1.0.99") > 0)
        assertTrue(AppUpdateMath.compareAppVersions("2.0.0", "1.9.9") > 0)
        assertEquals(0, AppUpdateMath.compareAppVersions("v1.0.7", "1.0.7"))
        assertEquals(0, AppUpdateMath.compareAppVersions("1.0.7-beta1", "1.0.7"))
        assertTrue(AppUpdateMath.compareAppVersions("1.0.6", "1.0.7") < 0)
        assertEquals(0, AppUpdateMath.compareAppVersions("", "1.0.7"))
        assertEquals(0, AppUpdateMath.compareAppVersions("latest", "1.0.7"))
    }

    @Test
    fun resolveApkDownloadUrlAlignsServerHostAndAddsVersionQuery() {
        assertEquals(
            "https://oracle.hxdev.in/download/auroraplay.apk?v=1.0.8",
            AppUpdateMath.resolveApkDownloadUrl("https://oracle.hxdev.in/", "", "1.0.8"),
        )
        assertEquals(
            "https://192.168.1.50:8080/download/auroraplay.apk?v=1.0.8",
            AppUpdateMath.resolveApkDownloadUrl(
                "https://192.168.1.50:8080/",
                "https://oracle.hxdev.in/download/auroraflix.apk",
                "1.0.8",
            ),
        )
        assertEquals(
            "https://github.com/hxdev/releases/download/v1.0.8/AuroraPlay.apk?v=1.0.8",
            AppUpdateMath.resolveApkDownloadUrl(
                "https://oracle.hxdev.in",
                "https://github.com/hxdev/releases/download/v1.0.8/AuroraPlay.apk",
                "1.0.8",
            ),
        )
    }

    @Test
    fun verifyFileIntegrityAndApkMagicChecksDigestAndSize() {
        val validApk: File = tempFolder.newFile("AuroraPlay-v1.0.8.apk")
        validApk.writeBytes(byteArrayOf('P'.code.toByte(), 'K'.code.toByte(), 3, 4, 10, 20, 30, 40))

        val expectedSha = AppUpdateMath.computeSha256Hex(validApk)
        assertEquals(64, expectedSha.length)
        assertTrue(AppUpdateMath.isApkArchive(validApk))
        assertTrue(AppUpdateMath.verifyFileIntegrity(validApk, expectedSha.uppercase(), validApk.length()))
        assertFalse(AppUpdateMath.verifyFileIntegrity(validApk, expectedSha, validApk.length() + 1L))
        assertFalse(AppUpdateMath.verifyFileIntegrity(validApk, "0".repeat(64), validApk.length()))

        val htmlErrorFile: File = tempFolder.newFile("bad.apk")
        htmlErrorFile.writeText("<html>502 Bad Gateway</html>")
        assertFalse(AppUpdateMath.isApkArchive(htmlErrorFile))
    }
}
