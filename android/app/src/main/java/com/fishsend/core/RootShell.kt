package com.fishsend.core

import android.util.Log
import java.io.File
import java.util.concurrent.TimeUnit

/**
 * 用 root（su）访问分区存储不让普通 App 读的目录。
 *
 * ## 为什么需要
 * Android 11+ 把 `/sdcard/Android/data`、`/sdcard/Android/obb` 对所有 App 屏蔽，
 * 连 `MANAGE_EXTERNAL_STORAGE`（所有文件访问权限）也不豁免 —— 实测以 App 自己的 uid 执行
 * `ls /storage/emulated/0/Android/data/` 直接 Permission denied，而 root 能看到 79 个子目录。
 * 系统选择器（SAF）同样进不去这两个目录，所以「随便选文件」在无 root 设备上无解。
 *
 * ## 怎么做
 * - **列目录**：`su -c ls -la`，一次调用拿全名字/大小/时间/类型，比逐个 File 快。
 * - **读文件**：**不改原文件的任何东西**（不改属主、不改权限、不改内容）。
 *   而是让 root 把文件**复制**到我们自己的私有目录（`getExternalFilesDir/staging`），
 *   再照常发。为什么不用「root chmod 后直接读」：那条路要沿路径把每一级目录的 x 位
 *   都放开（Android/data 是 0771，其下 com.xxx 是 0770，都不给 other 通行），
 *   一次要改好几级元数据、中途崩溃还会留下烂权限；复制一份只在磁盘上多占一份空间，
 *   对原目录零副作用，更安全。
 * - 复制走 `cp`，大文件会慢，所以给 [copyToStaging] 配了进度回调。
 */
object RootShell {

    private const val TAG = "FishSend"

    /** root 是否可用。结果缓存，避免每次进目录都 fork 一个 su。 */
    @Volatile
    private var cached: Boolean? = null

    /** 找到的可用 su 路径（第一次探测后缓存）。 */
    @Volatile
    private var suPath: String? = null

    /**
     * 各 root 方案的 su 位置。PATH 里找不到时逐个试绝对路径 ——
     * Magisk 老版本在 /sbin/su、KernelSU 在 /system/bin/su、有些设备在 /system/xbin/su。
     * 注意：**未授权的 App 连这些路径都看不到**（管理器会把 su 藏起来），那是设计行为。
     */
    private val suCandidates = listOf("su", "/system/bin/su", "/system/xbin/su", "/sbin/su", "/debug_ramdisk/su")

    private fun findSu(): String? {
        suPath?.let { return it }
        for (c in suCandidates) {
            if (probeSu(c)) {
                suPath = c
                return c
            }
        }
        return null
    }

    /**
     * 探测一个 su 候选能不能用。
     *
     * 两个坑都必须绕开：
     * 1. 输出要在**独立线程**里读。主线程一上来就 `readText()` 会把整个探测卡死 ——
     *    su 没退出就永远读不到 EOF。
     * 2. 等待要用 100ms 轮询切片。libcore 的 `Process.waitFor(timeout)` 是
     *    「先睡满 timeout，再检查一次子进程」，子进程还活着时就实打实睡满整段超时。
     */
    private fun probeSu(c: String): Boolean = runCatching {
        val p = ProcessBuilder(c, "-c", "id").redirectErrorStream(true).start()
        runCatching { p.outputStream.close() }
        val out = StringBuilder()
        val reader = Thread {
            runCatching { p.inputStream.bufferedReader().use { out.append(it.readText()) } }
        }.apply { isDaemon = true; start() }
        var exited = false
        val deadline = System.nanoTime() + 3_000_000_000L
        while (System.nanoTime() < deadline) {
            if (p.waitFor(100, TimeUnit.MILLISECONDS)) {
                exited = true
                break
            }
        }
        if (!exited) {
            p.destroyForcibly()
            return@runCatching false
        }
        reader.join(300)
        out.contains("uid=0")
    }.getOrDefault(false)

    fun available(): Boolean {
        cached?.let { return it }
        val ok = findSu() != null
        cached = ok
        Log.i(TAG, "RootShell.available=$ok su=${suPath ?: "-"}")
        return ok
    }

    /** 让用户手动刷新一次（比如刚在 KernelSU 里授了权）。 */
    fun invalidate() {
        cached = null
        suPath = null
    }

    /**
     * 引导用户去 root 管理器里给本 App 授权。
     *
     * **为什么不能靠「调一次 su 弹授权框」**：实测 ReSukiSU（KernelSU 的 fork）对未授权 uid
     * 会**把 su 二进制整个藏起来** —— 以 App 的 uid 执行 `ls /system/bin/su` 直接
     * `No such file or directory`，`ProcessBuilder("su")` 抛 `error=2`。所以「第一次调用时弹窗」
     * 这套流程对未授权的 App 根本走不到，只能请用户去管理器里手动加白名单。
     *
     * 这里做三件事：①先试一次（万一已经授权了）②失败就把 root 管理器拉起来 ③toast 说明。
     */
    fun requestRoot(ctx: android.content.Context) {
        Thread {
            // findSu() 本身就是「逐个候选 su 试跑 id」，并且已经处理了超时；
            // 这里再手工跑一遍会重复踩 readText 阻塞的坑，直接复用它。
            invalidate()
            val ok = available()
            Log.i(TAG, "requestRoot 探测: available=$ok su=$suPath")

            (ctx as? android.app.Activity)?.runOnUiThread {
                if (ok) {
                    android.widget.Toast.makeText(ctx, "已获得 root，现在可以随便选文件了", android.widget.Toast.LENGTH_SHORT).show()
                } else {
                    android.widget.Toast.makeText(
                        ctx,
        "请在弹出的管理器里把 YYsend 加入超级用户列表",
                        android.widget.Toast.LENGTH_LONG,
                    ).show()
                    openRootManager(ctx)
                }
            }
        }.apply { isDaemon = true; start() }
    }

    /** 拉起 root 管理器（ReSukiSU / KernelSU / Magisk 都试一遍，能拉起哪个算哪个）。 */
    private fun openRootManager(ctx: android.content.Context) {
        // 显式组件优先：实测 ReSukiSU 有两个 LAUNCHER activity（MainActivity + MainActivityAlias），
        // getLaunchIntentForPackage 会返回 null，只能写死组件名。
        //
        // 注意：**不要用 getPackageInfo 判断是否安装** —— Android 11+ 有包可见性限制，
        // 没在 manifest 里声明 <queries> 的话 getPackageInfo 一律抛 NameNotFoundException，
        // 会误判成「没装」。直接 startActivity 然后接 ActivityNotFoundException 最可靠。
        val explicit = listOf(
            "com.resukisu.resukisu" to "org.bakasu.bakasu.ui.MainActivity", // ReSukiSU（本机装的）
            "me.weishu.kernelsu" to "me.weishu.kernelsu.ui.MainActivity",   // KernelSU
            "com.topjohnwu.magisk" to "com.topjohnwu.magisk.ui.MainActivity", // Magisk
        )
        for ((pkg, cls) in explicit) {
            try {
                val it = android.content.Intent().apply {
                    setClassName(pkg, cls)
                    addFlags(android.content.Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                ctx.startActivity(it)
                Log.i(TAG, "已拉起 root 管理器 $pkg/$cls")
                return
            } catch (e: Exception) {
                Log.w(TAG, "拉起 $pkg 失败: ${e.javaClass.simpleName} ${e.message}")
            }
        }
        Log.w(TAG, "没找到任何 root 管理器")
        runCatching {
            val it = android.content.Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS)
            it.data = android.net.Uri.fromParts("package", ctx.packageName, null)
            it.addFlags(android.content.Intent.FLAG_ACTIVITY_NEW_TASK)
            ctx.startActivity(it)
        }
    }

    /** 执行一条 shell 命令（root 身份），返回 stdout 行。失败/超时返回 null。 */
    fun exec(cmd: String, timeoutSec: Long = 20): List<String>? = runCatching {
        val su = findSu() ?: return@runCatching null
        val p = ProcessBuilder(su, "-c", cmd).redirectErrorStream(true).start()
        runCatching { p.outputStream.close() }
        val lines = java.util.Collections.synchronizedList(ArrayList<String>())
        // 读流放独立线程、等待用 100ms 轮询切片 —— 老实现先阻塞读到 EOF 再
        // waitFor(整段超时)，两者叠加的结果是「命令早就跑完了，线程还在睡」：
        // 实测 find 只要 0.17 秒，界面却卡满 300 秒。
        val reader = Thread {
            runCatching {
                p.inputStream.bufferedReader().use { br ->
                    var line = br.readLine()
                    while (line != null) {
                        lines.add(line)
                        line = br.readLine()
                    }
                }
            }
        }.apply { isDaemon = true; start() }
        var exited = false
        val deadline = System.nanoTime() + timeoutSec * 1_000_000_000L
        while (System.nanoTime() < deadline) {
            if (p.waitFor(100, TimeUnit.MILLISECONDS)) {
                exited = true
                break
            }
        }
        if (!exited) {
            p.destroyForcibly()
            return@runCatching null
        }
        reader.join(1000)
        if (p.exitValue() != 0) null else synchronized(lines) { ArrayList(lines) }
    }.getOrNull()

    /**
     * 目录项。size/mtime 一次调用拿全，不用逐个 stat。
     *
     * [name] 是条目名（`ls -la` 场景）；[path] 是完整路径（`tree()` 场景，
     * 因为 find 一次扫全树，需要绝对路径才能拼出相对路径）。
     */
    class RootEntry(
        val name: String,
        val isDir: Boolean,
        val size: Long,
        val mtimeSec: Long,
        val path: String = name,
    )

    /**
     * 列目录（root 身份）。
     *
     * `ls -la` 行格式（toybox/busybox 通用）：
     * ```
     * -rw-rw---- 1 u0_a281 ext_data_rw 537 2026-11-29 21:21 fishsend.log
     * drwxrws--- 2 u0_a281 ext_data_rw 3452 2026-11-29 20:12 received
     * ```
     * 文件名可能含空格，所以按字段从后往前取：最后一段是名字，倒数第 2/3 段是时间。
     */
    fun list(dir: File): List<RootEntry>? {
        if (!available()) return null
        val lines = exec("ls -la ${shellQuote(dir.absolutePath)}") ?: return null
        val out = ArrayList<RootEntry>(lines.size)
        for (raw in lines) {
            val line = raw.trim()
            if (line.isEmpty() || line.startsWith("total ")) continue
            val perm = line.substringBefore(' ')
            if (perm.length < 10) continue
            val isDir = perm.startsWith("d")
            val cols = line.split(Regex("\\s+"))
            if (cols.size < 8) continue
            val name = cols.last()
            if (name == "." || name == ".." || name.startsWith(".")) continue
            val size = cols.getOrNull(cols.size - 4)?.toLongOrNull() ?: 0L
            val dateStr = cols.getOrNull(cols.size - 3) ?: ""
            val timeStr = cols.getOrNull(cols.size - 2) ?: ""
            val mtime = runCatching {
                val fmt = java.text.SimpleDateFormat("yyyy-MM-dd HH:mm", java.util.Locale.US)
                (fmt.parse("$dateStr $timeStr")?.time ?: 0L) / 1000
            }.getOrDefault(0L)
            out.add(RootEntry(name, isDir, if (isDir) 0L else size, mtime))
        }
        return out
    }

    /**
     * 用 root 把 [src] 复制到 [stagingDir] 下，返回可读的副本。
     *
     * 只读原文件，不碰它的属主/权限/内容。目标名带前缀避免和已有文件撞车。
     * 复制失败（root 被拒、空间不足）返回 null，上层报错即可。
     */
    fun copyToStaging(src: File, stagingDir: File, onProgress: ((Long) -> Unit)? = null): File? {
        if (!available()) return null
        if (!stagingDir.exists()) stagingDir.mkdirs()
        // 目标名：保持原文件名，但前面加一段哈希，避免不同目录下同名文件互相覆盖
        val safeName = src.name.replace(Regex("[\\\\/:*?\"<>|]"), "_")
        val dst = File(stagingDir, "${src.absolutePath.hashCode().toUInt().toString(16)}_$safeName")
        // 原文件大小只能靠 root 问 —— 分区存储下 App 自己的 File.length() 返回 0，
        // 用它当基准会把「复制成功」误判成失败（got=10540741 vs total=0）。
        val total = sizeOf(src)
        if (dst.exists() && dst.length() > 0 && (total <= 0 || dst.length() == total)) {
            onProgress?.invoke(dst.length())
            return dst // 已经复制过
        }
        onProgress?.invoke(0L)
        val ok = exec("cp -f ${shellQuote(src.absolutePath)} ${shellQuote(dst.absolutePath)}", timeoutSec = 1800)
        if (ok == null) {
            Log.e(TAG, "copyToStaging 失败: ${src.absolutePath}")
            return null
        }
        val got = runCatching { dst.length() }.getOrDefault(-1L)
        onProgress?.invoke(got)
        Log.i(TAG, "copyToStaging ${src.name}: $total -> $got")
        // 拿不到原大小（total<=0）时只能信 cp 的退出码：非空副本即视为成功。
        if (got <= 0) return null
        return if (total <= 0 || got == total) dst else null
    }

    /** 用 root 问文件真实大小（分区存储下 App 自己的 length() 是 0）。 */
    fun sizeOf(f: File): Long {
        val lines = exec("stat -c %s ${shellQuote(f.absolutePath)}") ?: return 0L
        return lines.firstOrNull()?.trim()?.toLongOrNull() ?: 0L
    }

    /**
     * 用**一条** `find` 命令把整棵树扫成清单。
     *
     * ## 为什么不用逐目录 list()
     * `Android/data/com.miHoYo.Yuanshen` 有 1427 个子目录、2951 个文件。
     * 逐个 `ls -la` 就是 1427 次 fork（每次约 10ms，合计十几秒，用户以为卡死）；
     * 而 `find -exec stat {} +` 只 fork 一次、把成百上千个路径批量交给 stat，
     * 实测整棵树 4377 个条目只要 **862ms**。
     *
     * @return 目录 → 子条目清单（**不含** root 自身）；root 不是目录或命令失败 → null。
     */
    fun tree(root: File): List<RootEntry>? {
        if (!available()) return null
        // mindepth 0 让 root 自己也出现在输出第一行，用它判断「这是不是目录」，
        // 省掉额外一次 stat。%F 是类型（"directory" / "regular file" / ...）。
        val t0 = System.nanoTime()
        val lines = exec(
            "find ${shellQuote(root.absolutePath)} -mindepth 0 -exec stat -c '%F|%s|%Y|%n' {} +",
            timeoutSec = 30,
        )
        DbgLog.i(
            null,
            "root tree ${root.absolutePath}: ${if (lines == null) "失败" else "${lines.size} 行"} " +
                "耗时 ${(System.nanoTime() - t0) / 1_000_000}ms",
        )
        if (lines == null) return null
        if (lines.isEmpty()) return null
        val first = parseStatLine(lines[0]) ?: return null
        if (!first.isDir) return null
        val rootPath = root.absolutePath.trimEnd('/')
        val out = ArrayList<RootEntry>(lines.size)
        for (i in 1 until lines.size) {
            val e = parseStatLine(lines[i]) ?: continue
            // stat 的 %n 给的是绝对路径；转成相对 root 的路径供上层拼 relPath
            val rel = if (e.path.length > rootPath.length) e.path.substring(rootPath.length).trimStart('/') else ""
            if (rel.isEmpty()) continue
            out.add(RootEntry(rel, e.isDir, e.size, e.mtimeSec))
        }
        return out
    }

    private fun parseStatLine(line: String): RootEntry? {
        // 格式 "类型|大小|mtime|完整路径"。用 limit=4 从左侧切，
        // 这样文件名里出现 '|' 也不会把路径切坏。
        val parts = line.split("|", limit = 4)
        if (parts.size < 4) return null
        val isDir = parts[0].trim() == "directory"
        val size = parts[1].trim().toLongOrNull() ?: 0L
        val mtime = parts[2].trim().toLongOrNull() ?: 0L
        val path = parts[3]
        if (path.isBlank()) return null
        return RootEntry(path, isDir, size, mtime)
    }

    /**
     * 用 root 删一个文件（删 staging 里的临时副本）。
     *
     * 之所以要在 `openChannel()` 里「复制 → 打开 → 立刻删」：Linux 上 unlink 只解除
     * 目录项，已经打开的 fd 照样能读到 EOF，等 channel 关闭时空间才真正回收。
     * 这样 staging 只占「当前打开着的文件」，而不是整棵 34GB 的目录树。
     */
    fun deleteFile(f: File) {
        exec("rm -f ${shellQuote(f.absolutePath)}", timeoutSec = 60)
    }

    /** 清掉 staging 目录里的所有副本（发送完调用）。 */
    fun clearStaging(stagingDir: File) {
        runCatching {
            if (!stagingDir.exists()) return
            exec("rm -rf ${shellQuote(stagingDir.absolutePath)}")
        }
    }

    /** shell 单引号转义：把 ' 变成 '\''。 */
    private fun shellQuote(s: String): String = "'" + s.replace("'", "'\\''") + "'"
}
