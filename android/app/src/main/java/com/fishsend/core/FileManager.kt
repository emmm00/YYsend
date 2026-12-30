package com.fishsend.core

import java.io.File

/**
 * 接收目录里的一个条目（文件或目录）。
 *
 * 为什么需要它：Android 11+ 把 Android/data/<pkg>/ 划成了「其他应用不可访问」，
 * 主流文件管理器点进去是空的，用户根本删不掉传过来的东西。
 * 所以删除必须在 App 内部自己做。
 */
data class RecvFile(
    val name: String,
    val path: String,
    val size: Long,
    val isDir: Boolean,
    val mtime: Long,
    /** 目录下的文件数（递归），文件恒为 0。 */
    val childCount: Int,
)

object FileManager {

    /** 列出接收目录下的直接子项，目录在前、其余按修改时间倒序。 */
    fun list(dirPath: String): List<RecvFile> {
        val dir = File(dirPath)
        if (!dir.isDirectory) return emptyList()
        val kids = dir.listFiles() ?: return emptyList()
        return kids.filter {
            // 隐藏未传完的临时文件与系统回收站文件，避免用户误点 .part 或删了回收站里的东西
            !it.name.endsWith(".part") && !it.name.endsWith(".part.json") && !it.name.startsWith(".trashed-")
        }.map { f ->
            if (f.isDirectory) {
                val n = countFiles(f)
                RecvFile(f.name, f.absolutePath, dirSize(f), true, f.lastModified(), n)
            } else {
                RecvFile(f.name, f.absolutePath, f.length(), false, f.lastModified(), 0)
            }
        }.sortedWith(compareByDescending<RecvFile> { it.isDir }.thenByDescending { it.mtime })
    }

    /** 递归统计条目数（只看文件，不算目录本身）。 */
    private fun countFiles(f: File): Int {
        var n = 0
        val kids = f.listFiles() ?: return 0
        for (k in kids) {
            n += if (k.isDirectory) countFiles(k) else 1
        }
        return n
    }

    /** 递归算目录占用。 */
    fun dirSize(f: File): Long {
        if (f.isFile) return f.length()
        var total = 0L
        val kids = f.listFiles() ?: return 0L
        for (k in kids) total += dirSize(k)
        return total
    }

    /**
     * 删除一个文件或目录（递归）。返回 null 表示成功，否则是错误说明。
     *
     * 注意：这里只能删 App 自己有权访问的路径。收到 Android/data 之外的
     * 共享目录（如 /storage/emulated/0/Download）时同样有效，因为已申请
     * MANAGE_EXTERNAL_STORAGE。
     */
    fun delete(path: String): String? {
        val f = File(path)
        if (!f.exists()) return "文件不存在：${f.name}"
        return try {
            if (f.deleteRecursively()) null else "删除失败：${f.name}"
        } catch (e: SecurityException) {
            "没有权限删除：${f.name}"
        } catch (e: Exception) {
            "删除 ${f.name} 时出错：${e.message ?: e.javaClass.simpleName}"
        }
    }

    /** 一次删多条，返回失败的条数。 */
    fun deleteAll(paths: List<String>): Int {
        var failed = 0
        for (p in paths) if (delete(p) != null) failed++
        return failed
    }

    /** 清空整个接收目录（保留目录本身）。返回 null 成功，否则错误说明。 */
    fun clearAll(dirPath: String): String? {
        val dir = File(dirPath)
        if (!dir.isDirectory) return "目录不存在：$dirPath"
        val kids = dir.listFiles() ?: return "读不了目录：$dirPath"
        var failed = 0
        for (k in kids) if (!k.deleteRecursively()) failed++
        return if (failed == 0) null else "有 $failed 项没删掉"
    }

    /** 接收目录当前占用（含递归子目录）。 */
    fun totalSize(dirPath: String): Long = dirSize(File(dirPath))

    /** 目录是不是空的——用来决定「清空」按钮要不要置灰。 */
    fun isEmpty(dirPath: String): Boolean {
        val f = File(dirPath)
        return !f.isDirectory || (f.listFiles()?.isEmpty() ?: true)
    }
}
