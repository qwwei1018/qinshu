package com.qinshu.ime.smart

import android.content.ContentProvider
import android.content.ContentValues
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.provider.OpenableColumns
import java.io.File
import java.io.FileNotFoundException

/**
 * 零第三方依赖的只读更新包 FileProvider（替代 AndroidX FileProvider），
 * 仅允许系统包安装器只读访问 cache/updates 目录下的 .apk 文件。
 */
class ApkFileProvider : ContentProvider() {

    override fun onCreate(): Boolean = true

    private fun resolveSafeApk(uri: Uri): File {
        val ctx = context ?: throw FileNotFoundException("Context unavailable")
        val name = uri.lastPathSegment?.trim().orEmpty()
        if (name.isEmpty() || name.contains('/') || name.contains('\\') || !name.endsWith(".apk", ignoreCase = true)) {
            throw SecurityException("Invalid APK URI: $uri")
        }
        val baseDir = File(ctx.cacheDir, UPDATES_DIR).canonicalFile
        val target = File(baseDir, name).canonicalFile
        if (!target.path.startsWith(baseDir.path + File.separator)) {
            throw SecurityException("Path traversal blocked: $uri")
        }
        if (!target.isFile) {
            throw FileNotFoundException("APK not found: $uri")
        }
        return target
    }

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        if (mode != "r" && mode != "rt") {
            throw SecurityException("Read-only provider")
        }
        val file = resolveSafeApk(uri)
        return ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
    }

    override fun getType(uri: Uri): String = "application/vnd.android.package-archive"

    override fun query(
        uri: Uri,
        projection: Array<out String>?,
        selection: String?,
        selectionArgs: Array<out String>?,
        sortOrder: String?,
    ): Cursor {
        val file = resolveSafeApk(uri)
        val cols = projection ?: arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)
        val row = arrayOfNulls<Any>(cols.size)
        for (i in cols.indices) {
            when (cols[i]) {
                OpenableColumns.DISPLAY_NAME -> row[i] = file.name
                OpenableColumns.SIZE -> row[i] = file.length()
            }
        }
        return MatrixCursor(cols, 1).apply { addRow(row) }
    }

    override fun insert(uri: Uri, values: ContentValues?): Uri? =
        throw UnsupportedOperationException("Read-only")

    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int =
        throw UnsupportedOperationException("Read-only")

    override fun update(
        uri: Uri,
        values: ContentValues?,
        selection: String?,
        selectionArgs: Array<out String>?,
    ): Int = throw UnsupportedOperationException("Read-only")

    companion object {
        const val AUTHORITY = "com.qinshu.ime.apkprovider"
        const val UPDATES_DIR = "updates"

        fun uriFor(file: File): Uri = Uri.Builder()
            .scheme("content")
            .authority(AUTHORITY)
            .appendPath(file.name)
            .build()
    }
}

