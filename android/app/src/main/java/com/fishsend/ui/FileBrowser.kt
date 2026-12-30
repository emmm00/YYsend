package com.fishsend.ui

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.storage.StorageManager
import android.provider.Settings
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.fishsend.FishColors
import com.fishsend.core.Files
import java.io.File
import java.io.FileInputStream
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * 文件管理器式选择器。
 *
 * 为什么不用 SAF（OpenDocumentTree）：
 *  - SAF 的 DocumentFile.length() 对大文件经常返回 0 或 -1，我们的 manifest 就算不出总字节数，
 *    接收端按帧头长度等数据会永远等不齐 —— 这正是「传几秒自己中断」的根因之一。
 *  - SAF 每个子项都要跨进程 IPC 一次，几千个文件的目录遍历非常慢。
 *  - SAF 给的是 content:// URI，发送热路径上每次 openFileDescriptor 都要过一次 binder。
 *
 * 改成直接遍历 /storage/emulated/0 这类真实路径后：
 *  - File.length() 是 stat 系统调用，准；
 *  - FileInputStream 直接拿 fd，可 seek，热路径零 IPC；
 *  - 用户看到的是熟悉的「手机存储 / 内部存储 / SD 卡」目录结构。
 *
 * 代价是需要 MANAGE_EXTERNAL_STORAGE（全盘访问）权限。Manifest 里早就声明了，
 * 只是之前代码一直走 SAF 没用上。这里补上申请入口。
 * 没有权限时退回 SAF，功能不至于完全不可用。
 */
object LocalFilePicker {

    /** 当前是否已经拿到「所有文件访问权限」。 */
    fun hasPermission(ctx: Context): Boolean =
        if (Build.VERSION.SDK_INT >= 30) Environment.isExternalStorageManager()
        else true // API < 30 只需要 READ_EXTERNAL_STORAGE，由运行时权限弹窗处理

    /** 跳系统设置页去授权「所有文件访问权限」。 */
    fun requestPermission(ctx: Context) {
        if (Build.VERSION.SDK_INT >= 30) {
            runCatching {
                ctx.startActivity(
                    Intent(
                        Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                        Uri.fromParts("package", ctx.packageName, null),
                    ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                )
            }.onFailure {
                // 个别机型没有这个页面，退到应用详情
                runCatching {
                    ctx.startActivity(
                        Intent(
                            Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                            Uri.fromParts("package", ctx.packageName, null),
                        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    )
                }
            }
        }
    }

    /**
     * 列出可浏览的根（「手机存储」+ 各外置卷）。
     * 用 StorageManager.getStorageVolumes() 拿描述，比硬编码路径可靠。
     */
    fun volumes(ctx: Context): List<Volume> {
        val out = ArrayList<Volume>()
        val seen = HashSet<String>()
        fun add(dir: File?, label: String) {
            if (dir == null) return
            val real = runCatching { dir.canonicalPath }.getOrNull() ?: return
            if (!seen.add(real)) return
            if (!dir.exists() || !dir.canRead()) return
            out.add(Volume(dir, label))
        }
        // 「已接收」放最前面。
        // 这个目录在 Android/data/com.fishsend/files/received 下，对**别的** App 是屏蔽的，
        // 但我们自己写出来的文件自己当然读得到（fishsend.log 就在同一个父目录里）。
        // 用户最常见的操作是「把刚收到的文件再发给别人」，所以给它一个直达入口，
        // 不用去翻那个连系统选择器都进不去的 Android/data。
        add(runCatching { Files.receiveDir(ctx) }.getOrNull(), "已接收")
        // 主存储
        add(Environment.getExternalStorageDirectory(), "手机存储")
        // 外置 SD 卡 / U 盘
        runCatching {
            val sm = ctx.getSystemService(Context.STORAGE_SERVICE) as StorageManager
            for (v in sm.storageVolumes) {
                if (v.state == Environment.MEDIA_MOUNTED) {
                    add(runCatching { v.directory }.getOrNull(), runCatching { v.getDescription(ctx) }.getOrNull() ?: "存储卡")
                }
            }
        }
        // 兜底：/storage 下所有可读目录
        runCatching {
            File("/storage").listFiles()?.forEach { f ->
                if (f.isDirectory && f.canRead() && f.name != "self") add(f, f.name)
            }
        }
        return out
    }

    /**
     * 列目录内容：文件夹在前，然后按名字排序（和常见文件管理器一致）。
     *
     * 返回 null 表示**读不了**（权限不足），和「空目录」是两回事 —— 必须区分：
     * Android 11+ 的分区存储把 `Android/data`、`Android/obb` 对所有 App 隐藏，
     * 连 `MANAGE_EXTERNAL_STORAGE` 全盘权限也不豁免，`File.listFiles()` 直接返回 null。
     *
     * 普通 File API 读不了时**自动退回 root**（设备有 root 才有戏），这样
     * `Android/data` 里也能随便翻、随便选，不再需要用户去折腾系统选择器。
     */
    fun list(dir: File, filter: Filter = Filter.All): List<Entry>? {
        val children = dir.listFiles()
        if (children != null) {
            val out = ArrayList<Entry>(children.size)
            for (f in children) {
                val name = f.name
                if (name.startsWith(".")) continue
                val isDir = f.isDirectory
                if (filter == Filter.Files && isDir) continue
                if (filter == Filter.Folders && !isDir) continue
                val size = if (isDir) 0L else runCatching { f.length() }.getOrDefault(0L)
                val mtime = runCatching { f.lastModified() }.getOrDefault(0L)
                out.add(Entry(f, isDir, size, mtime))
            }
            out.sortWith(compareByDescending<Entry> { it.isDir }.thenBy { it.name.lowercase(Locale.ROOT) })
            return out
        }
        // File API 被分区存储挡住 → 试 root
        val root = com.fishsend.core.RootShell.list(dir) ?: return null
        val out = ArrayList<Entry>(root.size)
        for (e in root) {
            if (filter == Filter.Files && e.isDir) continue
            if (filter == Filter.Folders && !e.isDir) continue
            out.add(Entry(File(dir, e.name), e.isDir, e.size, e.mtimeSec, viaRoot = true))
        }
        out.sortWith(compareByDescending<Entry> { it.isDir }.thenBy { it.name.lowercase(Locale.ROOT) })
        return out
    }

    /** 目录里各有多少文件/文件夹；读不了时返回 null。 */
    fun counts(dir: File): Pair<Int, Int>? {
        val children = dir.listFiles()
        if (children != null) {
            var files = 0
            var dirs = 0
            for (f in children) {
                if (f.name.startsWith(".")) continue
                if (f.isDirectory) dirs++ else files++
            }
            return files to dirs
        }
        val root = com.fishsend.core.RootShell.list(dir) ?: return null
        var files = 0
        var dirs = 0
        for (e in root) if (e.isDir) dirs++ else files++
        return files to dirs
    }

    /**
     * 这个目录是不是被 Android 11+ 分区存储挡住的「应用私有数据目录」。
     *
     * `/sdcard/Android/data` 和 `/sdcard/Android/obb` 从 Android 11 起对所有 App 不可读，
     * 只有系统文件管理器能进。用户想从里面选文件（比如我们自己的 received 目录），
     * 只能走 SAF 让用户手动授权，没法用 File API 直接列。
     */
    fun isRestricted(ctx: Context, dir: File): Boolean {
        val p = runCatching { dir.canonicalPath }.getOrNull() ?: return false
        // 我们自己的应用私有目录是例外：App 对自己的 external files dir 有完全读写权限。
        // 这是「把刚收到的文件再发出去」的主要入口，不能误报成受限。
        val own = runCatching { ctx.getExternalFilesDir(null)?.canonicalPath }.getOrNull()
        if (own != null && (p == own || p.startsWith("$own/"))) return false
        val sd = runCatching { Environment.getExternalStorageDirectory().canonicalPath }.getOrNull()
            ?: Environment.getExternalStorageDirectory().absolutePath
        return p == "$sd/Android/data" || p.startsWith("$sd/Android/data/") ||
            p == "$sd/Android/obb" || p.startsWith("$sd/Android/obb/")
    }

    /** 列表筛选：全部 / 只看文件 / 只看文件夹。 */
    enum class Filter(val label: String) {
        All("全部"),
        Files("文件"),
        Folders("文件夹"),
    }

    /**
     * 把选中的真实路径交给 Files.fromPaths 生成发送项。
     * 多一层越界检查：确保路径确实在某个可读卷里，防止通过 ../ 或符号链接跑到别处
     * （小鱼快传用 toRealPath 做同样的事）。
     *
     * root 读取由 [Files.fromPaths] 自己兜底（分区存储屏蔽的目录自动走 su），这里不用管。
     */
    fun buildItems(ctx: Context, paths: List<String>): Pair<String, List<com.fishsend.transfer.SendItem>> {
        val roots = volumes(ctx).mapNotNull { runCatching { it.dir.canonicalPath }.getOrNull() }
        for (p in paths) {
            val real = runCatching { File(p).canonicalPath }.getOrNull()
                ?: throw IllegalArgumentException("路径无效：$p")
            if (roots.none { real == it || real.startsWith(it + File.separator) }) {
                throw IllegalArgumentException("不在可访问的存储里：$p")
            }
        }
        return Files.fromPaths(paths, ctx)
    }

    class Volume(val dir: File, val label: String)
    class Entry(
        val file: File,
        val isDir: Boolean,
        val size: Long,
        val mtime: Long,
        /** 这一项是靠 root 才看到的（普通 App 权限读不到）。发送时要先经 root 复制出来。 */
        val viaRoot: Boolean = false,
    ) {
        val name: String get() = file.name
    }
}

private val sizeFmt = SimpleDateFormat("yyyy-MM-dd HH:mm", Locale.US)

private fun humanSize(bytes: Long): String = when {
    bytes >= 1L shl 30 -> String.format(Locale.US, "%.2f GB", bytes / 1073741824.0)
    bytes >= 1L shl 20 -> String.format(Locale.US, "%.1f MB", bytes / 1048576.0)
    bytes >= 1L shl 10 -> String.format(Locale.US, "%.0f KB", bytes / 1024.0)
    else -> "$bytes B"
}

/**
 * 文件管理器式选择界面。
 *
 * @param onPick 用户确认选择时回调，参数是绝对路径列表（目录原样传，Files.fromPaths 会递归）。
 */
@Composable
fun FileBrowserPage(
    ctx: Context,
    onPick: (List<String>) -> Unit,
    onCancel: () -> Unit,
    onRequestSaf: (File?) -> Unit,
) {
    val volumes = remember { LocalFilePicker.volumes(ctx) }
    var cur by remember { mutableStateOf(volumes.firstOrNull()?.dir) }
    var filter by remember { mutableStateOf(LocalFilePicker.Filter.All) }
    // entries == null 表示这个目录读不了（权限不足），而不是空的。
    var entries by remember { mutableStateOf(if (cur != null) LocalFilePicker.list(cur!!, LocalFilePicker.Filter.All) else emptyList()) }
    var counts by remember { mutableStateOf(if (cur != null) LocalFilePicker.counts(cur!!) else (0 to 0)) }
    // 已勾选的路径。多选是为了能一次发多个不连续的文件/文件夹。
    var picked by remember { mutableStateOf(LinkedHashSet<String>()) }

    fun go(dir: File?) {
        if (dir == null) return
        cur = dir
        entries = LocalFilePicker.list(dir, filter)
        counts = LocalFilePicker.counts(dir)
    }

    fun reload() {
        val d = cur ?: return
        entries = LocalFilePicker.list(d, filter)
        counts = LocalFilePicker.counts(d)
    }

    Column(Modifier.fillMaxSize().background(FishColors.bgMid).padding(horizontal = 12.dp)) {
        // 顶栏：当前路径 + 取消
        Row(
            Modifier.fillMaxWidth().padding(top = 10.dp, bottom = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f)) {
                Text(
                    cur?.name?.takeIf { it.isNotBlank() } ?: "存储",
                    fontSize = 15.sp, fontWeight = FontWeight.SemiBold, color = FishColors.textHi,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
                Text(
                    cur?.absolutePath ?: "",
                    fontSize = 10.sp, color = FishColors.textFaint,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
            }
            FishButton("取消") { onCancel() }
        }

        // 卷切换
        if (volumes.size > 1) {
            Row(Modifier.fillMaxWidth().padding(bottom = 6.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                for (v in volumes) {
                    val on = cur?.canonicalPath == v.dir.canonicalPath
                    Box(
                        Modifier
                            .clip(RoundedCornerShape(8.dp))
                            .background(if (on) FishColors.accentDim else FishColors.card)
                            .clickable { go(v.dir) }
                            .padding(horizontal = 10.dp, vertical = 6.dp)
                    ) {
                        Text(v.label, fontSize = 11.sp, color = if (on) FishColors.ac else FishColors.textMute)
                    }
                }
            }
        }

        // 筛选条 + 数量统计。读不了时数字显示「?」，不要显示 0（0 会让人以为目录真是空的）。
        Row(
            Modifier.fillMaxWidth().padding(bottom = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            for (f in LocalFilePicker.Filter.values()) {
                val on = filter == f
                Box(
                    Modifier
                        .clip(RoundedCornerShape(8.dp))
                        .background(if (on) FishColors.accentDim else FishColors.card)
                        .clickable {
                            filter = f
                            reload()
                        }
                        .padding(horizontal = 10.dp, vertical = 6.dp)
                ) {
                    val c = counts
                    val n: String = if (c == null) "?" else when (f) {
                        LocalFilePicker.Filter.All -> (c.first + c.second).toString()
                        LocalFilePicker.Filter.Files -> c.first.toString()
                        LocalFilePicker.Filter.Folders -> c.second.toString()
                    }
                    Text(
                        "${f.label} $n",
                        fontSize = 11.sp,
                        color = if (on) FishColors.ac else FishColors.textMute,
                    )
                }
            }
        }

        // 返回上一级
        val parent = cur?.parentFile
        if (parent != null && volumes.none { it.dir.canonicalPath == cur?.canonicalPath }) {
            BrowserRow(name = "..", subtitle = "返回上一级", isDir = true, picked = false) { go(parent) }
        }

        val curDir = cur
        val restricted = curDir != null && LocalFilePicker.isRestricted(ctx, curDir)
        LazyColumn(Modifier.weight(1f)) {
            if (entries == null) {
                item {
                    // 读不了 ≠ 空目录。Android 11+ 把 Android/data、Android/obb 对普通 App 全屏蔽了，
                    // 全盘访问权限也不管用。两条出路：
                    //   1. root（KernelSU/ReSukiSU 里给本 App 授权）→ 能像普通目录一样随便翻随便选
                    //   2. 系统选择器 → 只能选一个子目录，不能浏览
                    Column(Modifier.fillMaxWidth().padding(vertical = 28.dp, horizontal = 4.dp)) {
                        Text(
                            if (restricted) "Android 从 11 起就不让 App 读这里了" else "没有权限读这个目录",
                            fontSize = 13.sp, color = FishColors.textHi,
                        )
                        Spacer(Modifier.height(6.dp))
                        Text(
                            if (restricted)
                                "Android/data 和 Android/obb 属于应用私有数据，连「所有文件访问权限」也进不去。\n" +
                                    "给本 App 授予 root 权限后就能像普通目录一样随便翻、随便选；\n" +
                                    "不想给 root 的话，也可以用系统选择器授权某一个子目录。"
                            else
                                "这个目录需要额外授权才能读取。",
                            fontSize = 11.sp, color = FishColors.textMute,
                        )
                        Spacer(Modifier.height(12.dp))
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            if (restricted) {
                                FishButton("去授权 root", primary = true) {
                                    com.fishsend.core.RootShell.requestRoot(ctx)
                                }
                                FishButton("用系统选择器选这里") { onRequestSaf(curDir) }
                            } else {
                                FishButton("用系统选择器选这里", primary = true) { onRequestSaf(curDir) }
                            }
                        }
                    }
                }
            } else if (entries!!.isEmpty()) {
                item {
                    Box(Modifier.fillMaxWidth().padding(vertical = 40.dp), contentAlignment = Alignment.Center) {
                        Text(
                            when (filter) {
                                LocalFilePicker.Filter.Files -> "这个目录里没有文件，切到「文件夹」看看"
                                LocalFilePicker.Filter.Folders -> "这个目录里没有子文件夹"
                                LocalFilePicker.Filter.All -> "这个目录是空的"
                            },
                            fontSize = 12.sp, color = FishColors.textFaint,
                        )
                    }
                }
            }
            items(entries ?: emptyList()) { e ->
                val path = e.file.absolutePath
                BrowserRow(
                    name = e.name,
                    subtitle = if (e.isDir) "文件夹" else "${humanSize(e.size)} · ${sizeFmt.format(Date(e.mtime))}",
                    isDir = e.isDir,
                    picked = picked.contains(path),
                ) {
                    if (e.isDir) {
                        // 目录：点进去浏览；长按式的「选中整个目录」用右侧勾选框，
                        // 这里为了简单，点目录 = 进入，勾选 = 整目录发送。
                        go(e.file)
                    } else {
                        if (!picked.remove(path)) picked.add(path)
                        picked = LinkedHashSet(picked)
                    }
                }
            }
        }

        // 底部操作栏
        Row(
            Modifier.fillMaxWidth().padding(vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                if (picked.isEmpty()) "点文件名选中，点文件夹进入"
                else "已选 ${picked.size} 项",
                fontSize = 11.sp, color = FishColors.textMute, modifier = Modifier.weight(1f),
            )
            if (cur != null && picked.isEmpty()) {
                FishButton("发送此文件夹") { onPick(listOf(cur!!.absolutePath)) }
                Spacer(Modifier.width(8.dp))
            }
            FishButton("发送", primary = true, enabled = picked.isNotEmpty()) {
                onPick(picked.toList())
            }
        }
    }
}

@Composable
private fun BrowserRow(
    name: String,
    subtitle: String,
    isDir: Boolean,
    picked: Boolean,
    onClick: () -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(if (picked) FishColors.accentDim else Color.Transparent)
            .clickable(onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 9.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            Modifier.clip(RoundedCornerShape(8.dp)).size(30.dp)
                .background(if (isDir) Color(0xFF2A3550) else Color(0xFF23283A)),
            contentAlignment = Alignment.Center,
        ) {
            Text(if (isDir) "📁" else "📄", fontSize = 14.sp)
        }
        Spacer(Modifier.width(10.dp))
        Column(Modifier.weight(1f)) {
            Text(
                name, fontSize = 13.sp,
                color = if (picked) FishColors.ac else FishColors.textHi,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            Text(subtitle, fontSize = 10.sp, color = FishColors.textFaint, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (isDir) {
            Text("›", fontSize = 16.sp, color = FishColors.textFaint)
        } else if (picked) {
            Text("✓", fontSize = 14.sp, color = FishColors.ac)
        }
    }
}
