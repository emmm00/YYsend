package com.fishsend.core

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.Settings
import android.webkit.MimeTypeMap
import androidx.core.content.FileProvider
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.util.Locale

/**
 * 接收目录里文件的「打开 / 安装 / 分享 / 导出 / 调起外部文件管理器」。
 *
 * 为什么需要它：
 *  - 默认接收目录在 Android/data/com.fishsend/files/received 下，Android 11+ 其他文件管理器/安装器
 *    进不去；若把 file:// 直接交给别的 App 也会触发 FileUriExposedException。
 *  - 统一走 FileProvider（content://，带 FLAG_GRANT_READ_URI_PERMISSION）就能被图片查看器、
 *    视频播放器、APK 安装器正常读取。
 *  - 微信收到的 APK 常被改名成 base.apk.1 / base.apk(2).1，安装器不认这种后缀；安装前自动复制
 *    一份标准 .apk 名字到私有目录再交给安装器，避免「文件损坏/解析失败」的假象。
 */
object FileOpener {

    fun isApkLike(name: String): Boolean {
        val n = name.lowercase(Locale.ROOT)
        return n.endsWith(".apk") || Regex(""".*\.apk(\(\d+\))?\.1$""").matches(n)
    }

    /** base.apk(2).1 -> base(2).apk；base.apk.1 -> base.apk；foo.apk -> foo.apk */
    fun cleanApkName(name: String): String {
        var n = name
        if (n.lowercase(Locale.ROOT).endsWith(".1")) n = n.dropLast(2)
        val m = Regex("""^(.*)\.apk\((\d+)\)$""", RegexOption.IGNORE_CASE).find(n)
        if (m != null) {
            n = "${m.groupValues[1]}(${m.groupValues[2]}).apk"
        }
        if (!n.lowercase(Locale.ROOT).endsWith(".apk")) n = "$n.apk"
        return n
    }

    private fun uriFor(ctx: Context, f: File): Uri =
        FileProvider.getUriForFile(ctx, ctx.packageName + ".fileprovider", f)

    private fun guessMime(f: File): String {
        val ext = f.name.substringAfterLast('.', "").lowercase(Locale.ROOT)
        return MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) ?: "*/*"
    }

    /** 直接打开文件；如果是 APK（或 .apk.1）就走安装流程。返回非 null 表示需要给用户看的提示/错误。 */
    fun open(ctx: Context, f: File): String? {
        if (!f.exists() || f.isDirectory) return "文件不存在：${f.name}"
        if (isApkLike(f.name)) return installApk(ctx, f)
        val uri = runCatching { uriFor(ctx, f) }.getOrElse {
            return "无法生成文件访问 URI：${it.message}"
        }
        val mime = guessMime(f)
        return try {
            ctx.startActivity(
                Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime)
                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
            )
            null
        } catch (_: Exception) {
            try {
                ctx.startActivity(
                    Intent(Intent.ACTION_VIEW).setDataAndType(uri, "*/*")
                        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
                )
                null
            } catch (e: Exception) {
                "没有找到能打开 ${f.name} 的应用（${e.message ?: "无应用处理"}）"
            }
        }
    }

    /** 调起 APK 安装器。微信的 .apk.1 会先复制一份成标准 .apk 再交给安装器。 */
    fun installApk(ctx: Context, f: File): String? {
        if (!f.exists() || f.isDirectory) return "文件不存在：${f.name}"
        if (Build.VERSION.SDK_INT >= 26 && !ctx.packageManager.canRequestPackageInstalls()) {
            return try {
                ctx.startActivity(
                    Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${ctx.packageName}"))
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                )
                "请先在打开的页面允许 YYsend「安装未知应用」，返回后再点一次「安装」"
            } catch (e: Exception) {
                "系统不允许安装第三方 APK：${e.message}"
            }
        }
        val target: File = if (f.name.lowercase(Locale.ROOT).endsWith(".apk")) {
            f
        } else {
            val dir = ctx.getExternalFilesDir("install") ?: File(ctx.filesDir, "install")
            dir.mkdirs()
            val out = File(dir, cleanApkName(f.name))
            val tmp = File(out.absolutePath + ".tmp")
            try {
                FileInputStream(f).use { input ->
                    FileOutputStream(tmp).use { output ->
                        input.copyTo(output, 512 * 1024)
                        output.fd.sync()
                    }
                }
                if (!tmp.renameTo(out)) {
                    tmp.copyTo(out, overwrite = true)
                    tmp.delete()
                }
                out
            } catch (e: Exception) {
                tmp.delete()
                return "准备安装包失败（转换 .apk 后缀时）：${e.message}"
            }
        }
        val uri = runCatching { uriFor(ctx, target) }.getOrElse {
            return "无法生成安装包访问 URI：${it.message}"
        }
        return try {
            ctx.startActivity(
                Intent(Intent.ACTION_VIEW).setDataAndType(uri, "application/vnd.android.package-archive")
                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
            )
            null
        } catch (e: Exception) {
            "无法启动安装器：${e.message}"
        }
    }

    fun share(ctx: Context, f: File): String? {
        if (!f.exists() || f.isDirectory) return "文件不存在：${f.name}"
        val uri = runCatching { uriFor(ctx, f) }.getOrElse { return "无法分享：${it.message}" }
        return try {
            ctx.startActivity(
                Intent.createChooser(
                    Intent(Intent.ACTION_SEND).setType(guessMime(f))
                        .putExtra(Intent.EXTRA_STREAM, uri)
                        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION),
                    "分享 ${f.name}",
                ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            )
            null
        } catch (e: Exception) {
            "分享失败：${e.message}"
        }
    }

    /** 复制一份到公共 Download/YYsend 目录并触发媒体库扫描，方便在任何文件管理器里找到。 */
    fun exportToDownload(ctx: Context, f: File): String {
        if (!f.exists() || f.isDirectory) return "文件不存在：${f.name}"
        val dir = File(Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS), "YYsend")
        if (!dir.exists() && !dir.mkdirs()) return "创建 Download/YYsend 目录失败"
        val name = if (isApkLike(f.name) && !f.name.lowercase(Locale.ROOT).endsWith(".apk")) cleanApkName(f.name) else f.name
        var out = File(dir, name)
        if (out.exists()) {
            val stem = name.substringBeforeLast('.')
            val ext = if ('.' in name) "." + name.substringAfterLast('.') else ""
            var i = 1
            while (out.exists()) { out = File(dir, "${stem}($i)$ext"); i++ }
        }
        return try {
            FileInputStream(f).use { input -> FileOutputStream(out).use { input.copyTo(it, 512 * 1024) } }
            runCatching {
                ctx.sendBroadcast(Intent(Intent.ACTION_MEDIA_SCANNER_SCAN_FILE, Uri.fromFile(out)))
            }
            "已导出到 Download/YYsend/${out.name}"
        } catch (e: Exception) {
            "导出失败：${e.message}"
        }
    }

    /** 尝试用系统文档管理器 / 第三方文件管理器打开目录；返回非 null 表示没能打开（UI 给出提示）。 */
    fun openInSystemFiles(ctx: Context, dir: File): String? {
        val abs = dir.absolutePath
        val inAndroidData = abs.contains("/Android/data/")
        val rel = when {
            abs.startsWith("/storage/emulated/0/") -> abs.removePrefix("/storage/emulated/0/")
            abs == "/storage/emulated/0" -> ""
            else -> null
        }
        val tries = ArrayList<Intent>()
        if (rel != null) {
            val docUri = Uri.parse("content://com.android.externalstorage.documents/document/" + Uri.encode("primary:$rel", "/:"))
            // ColorOS 上直接 VIEW 目录会落到 ResolverActivity（弹「打开方式」）；显式指定系统
            // DocumentsUI 的 FilesActivity 才能直接打开到 Download/yysend。
            for (pkg in listOf("com.android.documentsui", "com.google.android.documentsui")) {
                try {
                    val explicit = Intent(Intent.ACTION_VIEW)
                        .setDataAndType(docUri, "vnd.android.document/directory")
                        .setPackage(pkg)
                    if (ctx.packageManager.resolveActivity(explicit, 0) != null) {
                        ctx.startActivity(explicit.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK))
                        return null
                    }
                } catch (_: Exception) {}
            }
            tries.add(Intent(Intent.ACTION_VIEW).setDataAndType(docUri, "vnd.android.document/directory"))
            tries.add(Intent(Intent.ACTION_VIEW).setData(docUri))
        }
        tries.add(Intent(Intent.ACTION_VIEW).setDataAndType(uriFor(ctx, dir), "resource/folder"))
        for (it in tries) {
            try {
                ctx.startActivity(it.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK))
                return null
            } catch (_: Exception) {}
        }
        return if (inAndroidData) {
            "该目录在 Android/data 下，外部文件管理器受系统限制打不开；请直接用本页的列表浏览/打开文件"
        } else {
            "没有找到能打开文件夹的外部文件管理器；请直接用本页的列表浏览"
        }
    }
}
