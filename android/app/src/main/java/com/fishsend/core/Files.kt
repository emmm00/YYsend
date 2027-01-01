package com.fishsend.core

import android.content.Context
import android.net.Uri
import android.provider.DocumentsContract
import android.util.Log
import androidx.documentfile.provider.DocumentFile
import com.fishsend.transfer.SendItem
import java.io.File
import java.io.FileInputStream
import java.nio.channels.FileChannel

/**
 * Builds SendItems from either a SAF tree/document URI or a concrete file path.
 * Reading goes through FileChannel (ContentResolver.openFileDescriptor or FileInputStream),
 * so the hot transfer path stays seekable and zero-copy-ish.
 */
object Files {
    /** Walk a SAF tree (ACTION_OPEN_DOCUMENT_TREE result) into send items. */
    fun fromTreeUri(ctx: Context, treeUri: Uri): Pair<String, List<SendItem>> {
        val root = DocumentFile.fromTreeUri(ctx, treeUri) ?: throw IllegalArgumentException("cannot open tree")
        val rootName = root.name ?: "share"
        val items = ArrayList<SendItem>()
        walkDoc(ctx, root, "", items)
        return Pair(rootName, items)
    }

    private fun walkDoc(ctx: Context, doc: DocumentFile, prefix: String, out: ArrayList<SendItem>) {
        val name = doc.name ?: return
        val rel = if (prefix.isEmpty()) name else "$prefix/$name"
        if (doc.isDirectory) {
            out.add(SendItem(rel, 0, 0, true) { throw IllegalStateException("dir") })
            for (child in doc.listFiles()) walkDoc(ctx, child, rel, out)
        } else {
            val uri = doc.uri
            val size = doc.length()
            val mtime = doc.lastModified() / 1000
            out.add(SendItem(rel, size, mtime, false) {
                val pfd = ctx.contentResolver.openFileDescriptor(uri, "r")
                    ?: throw IllegalStateException("cannot open $uri")
                android.os.ParcelFileDescriptor.AutoCloseInputStream(pfd).channel
            })
        }
    }

    /**
     * Build items from concrete paths (app-specific dirs, or shared storage with permission).
     *
     * [ctx] 传了就有 root 回退能力：普通 File API 读不了的（`Android/data` 里那些，
     * Android 11+ 分区存储屏蔽）自动改走 `su` 列目录、`su cp` 复制到 staging 再发。
     * 不传就退化成纯 File API 行为（测试代码/无 UI 场景用）。
     */
    fun fromPaths(paths: List<String>, ctx: Context? = null): Pair<String, List<SendItem>> {
        val items = ArrayList<SendItem>()
        var rootName = ""
        val staging = ctx?.let { c -> File(c.getExternalFilesDir(null) ?: c.filesDir, "staging") }
        if (paths.size == 1) {
            val f = File(paths[0])
            rootName = f.name
            walkPath(f, f.name, items, staging)
        } else {
            rootName = "share"
            for (p in paths) {
                val f = File(p)
                walkPath(f, f.name, items, staging)
            }
        }
        return Pair(rootName, items)
    }

    private fun walkPath(f: File, rel: String, out: ArrayList<SendItem>, staging: File?) {
        // 先走普通 File API。注意 listFiles() 对「普通文件」和「被分区存储挡住的目录」
        // 都返回 null，所以不能靠它区分这两者 —— 必须再问一次 root。
        val children = f.listFiles()
        if (children != null) {
            if (children.isNotEmpty() && staging != null && RootShell.available()) {
                // 有一类目录（实测 OPPO 上别的 App 建的 restic 备份库）：opendir 能过，
                // 但子条目的 stat 全被 SELinux/FUSE 挡住 —— isFile/isDirectory 都是 false。
                // 这时绝不能逐项往下试探：每个文件一次 su + find（~100ms），1700 个就是三分钟，
                // 用户看到的就是「点发送没反应」。子条目 stat 不了，就说明视图权限已经断了，
                // 直接对当前目录做一次 find 把整棵子树扫完（同样内容 0.3 秒）。
                val probe = children.first()
                if (!probe.isFile && !probe.isDirectory) {
                    val entries = RootShell.tree(f)
                    if (entries != null) {
                        DbgLog.i(null, "walk: $f 子条目 stat 被挡，改用一次 root 扫描（${entries.size} 条）")
                        addTreeFromRoot(f, rel, entries, out, staging)
                        return
                    }
                }
            }
            out.add(SendItem(rel, 0, 0, true) { throw IllegalStateException("dir") })
            children.sortBy { it.name }
            for (c in children) walkPath(c, "$rel/${c.name}", out, staging)
            return
        }
        // 普通文件：listFiles() 对文件同样返回 null。老实现这一支会先问一次 root
        // （tree() 里一个 su 进程，实测 ~100ms/文件），备份库这种上千文件的目录
        // 光问就三分钟。isFile 能直接判出来，不必打扰 root。
        if (f.isFile && runCatching { f.canRead() }.getOrDefault(false)) {
            out.add(SendItem(rel, f.length(), f.lastModified() / 1000, false) { FileInputStream(f).channel })
            return
        }
        // File API 读不了。可能是：①被分区存储挡住的目录 ②被挡住的单个文件。
        // **关键**：分区存储下连 `File.isDirectory` 都是 false（stat 被 SELinux 挡住），
        // 老实现据此把 `Android/data/com.miHoYo.Yuanshen` 这种目录当成文件发出去，
        // 界面显示「1 个文件 · 0.0 KB · 拿不到大小」。所以类型必须让 root 来判。
        if (staging != null && RootShell.available()) {
            val entries = RootShell.tree(f)
            if (entries != null) {
                // 是目录。用一条 find 扫出的清单直接铺成扁平列表 —— 不再递归、
                // 不再逐个 ls，也不把内容拷到 staging（原神那种目录 34GB，
                // 整树复制既慢又得先腾出等大空间）。
                Log.i("FishSend", "walkPath: root 扫出 ${entries.size} 个条目 @ $rel")
                addTreeFromRoot(f, rel, entries, out, staging)
                return
            }
        }
        // 不是目录（或没有 root）→ 当文件处理
        if (f.length() > 0 && runCatching { f.canRead() }.getOrDefault(false)) {
            out.add(SendItem(rel, f.length(), f.lastModified() / 1000, false) { FileInputStream(f).channel })
            return
        }
        // 读不了（分区存储屏蔽，length() 为 0）→ 让 root 复制一份到 staging 再发。
        // 注意：**不能**用 f.length() 判断成败 —— 分区存储下 App 视角的长度恒为 0，
        // 复制成功了也还是 0。copyToStaging 内部会自己用 root stat 出真实大小做校验。
        if (staging != null) {
            val staged = RootShell.copyToStaging(f, staging)
            if (staged != null) {
                out.add(
                    SendItem(rel, staged.length(), f.lastModified() / 1000, false) {
                        FileInputStream(staged).channel
                    }
                )
                return
            }
            Log.w("FishSend", "walkPath: root 复制失败 ${f.absolutePath}")
        } else {
            Log.w("FishSend", "walkPath: 无 staging（ctx 缺失），无法 root 读取 ${f.absolutePath}")
        }
        // 最后兜底：照旧生成，让发送端的「拿不到大小」检查报出人话错误
        out.add(SendItem(rel, f.length(), f.lastModified() / 1000, false) { FileInputStream(f).channel })
    }

    /**
     * 把 root 扫出的扁平清单铺成 SendItem 列表。
     *
     * ## 为什么文件内容要「懒复制」
     * 分区存储挡住 `Android/data` 时，App 拿不到这些文件的 fd，只能让 root 复制一份出来。
     * 但如果提前把整棵树都复制到 staging，34GB 的目录就要求设备先腾出 34GB、
     * 还要等几十分钟 —— 用户看到的就是「卡死」。
     *
     * 所以这里**只拿清单不拿内容**：`SendItem.size` 用 root `stat` 出的真实值，
     * 真正的 `cp` 推迟到 [SendItem.openChannel] 被调用时（发送端读到这个文件的那一刻），
     * 复制完立刻 unlink —— Linux 上已打开的 fd 照样能读到 EOF，空间在 channel 关闭时回收。
     * 于是 staging 只占「当前打开着的那几个文件」，与目录总大小无关。
     *
     * 失败时抛异常，由发送端统一报「拿不到大小」；但那时已经有真实 size，
     * 报错信息会指向真正的原因（复制失败）而不是误导性的 0 字节。
     */
    private fun addTreeFromRoot(
        root: File,
        rel: String,
        entries: List<RootShell.RootEntry>,
        out: ArrayList<SendItem>,
        staging: File,
    ) {
        out.add(SendItem(rel, 0, 0, true) { throw IllegalStateException("dir") })
        // 按路径深度+名字排序，让目录先于其子项出现，接收端建目录顺序更自然
        val sorted = entries.sortedWith(compareBy({ it.path.count { c -> c == '/' } }, { it.path }))
        for (e in sorted) {
            val childRel = "$rel/${e.path}"
            if (e.isDir) {
                out.add(SendItem(childRel, 0, 0, true) { throw IllegalStateException("dir") })
                continue
            }
            val src = File(root, e.path)
            // 多 lane 会各调一次 openChannel。用一把 per-file 锁 + 一个缓存位，
            // 保证「同一个文件只 cp 一次」：否则第二条 lane 看到复制中的半截文件，
            // 大小对不上会再 cp 一遍，同一个 40MB 的 .usm 被复制好几份。
            val lock = copyLocks.computeIfAbsent(src.absolutePath) { Any() }
            val cached = java.util.concurrent.atomic.AtomicReference<File?>(null)
            out.add(
                SendItem(
                    relPath = childRel,
                    size = e.size,
                    mtime = e.mtimeSec,
                    isDir = false,
                    onDone = {
                        // 这个文件所有块都写完了，删掉 staging 副本。
                        // 别的 lane 可能还开着 fd —— Linux 上 unlink 后 fd 仍能读到 EOF，
                        // 空间等最后一个 fd 关闭才回收，所以这里删是安全的。
                        synchronized(lock) {
                            cached.getAndSet(null)?.let { RootShell.deleteFile(it) }
                        }
                    },
                    openChannel = {
                        val ready = synchronized(lock) {
                            cached.get()?.takeIf { it.exists() }
                                ?: RootShell.copyToStaging(src, staging)?.also { cached.set(it) }
                        } ?: throw IllegalStateException("root 复制失败：${src.absolutePath}")
                        FileInputStream(ready).channel
                    },
                    // root stat 的大小已权威；体检 open 会触发整份 cp，
                    // 34GB 目录在 0KB/s 卡死就是这么来的。跳过体检，发送时懒复制。
                    precheck = false,
                )
            )
        }
    }

    /** 每个源文件一把复制锁，防止多 lane 并发 cp 同一个文件。 */
    private val copyLocks = java.util.concurrent.ConcurrentHashMap<String, Any>()

    /**
     * Build items straight from content:// URIs (other apps sharing files into us).
     *
     * 关键：**绝不把内容拷到缓存目录再发**。老实现 realPath() 用 copyTo 整份落盘，
     * 几百 MB 的文件会把调用线程堵上好几秒——如果那线程是 UI 主线程，就是 ANR
     * （实测 483MB 的分享文件必崩，见 /data/anr/anr_*_00-50-38）。这里改成
     * openFileDescriptor 直接拿 FileChannel，发送端本来就是 seekable 随机读，
     * 一个字节都不用额外搬。size/mtime 也都从 provider 元数据取，不做 IO。
     */
    fun fromContentUris(ctx: Context, uris: List<Uri>): Pair<String, List<SendItem>> {
        // 分享整个文件夹时拿到的是 tree URI，它没有文件 fd，只能走 SAF 目录遍历。
        if (uris.size == 1 && DocumentsContract.isTreeUri(uris[0])) {
            return fromTreeUri(ctx, uris[0])
        }
        val items = ArrayList<SendItem>()
        var rootName = ""
        for (uri in uris) {
            // 混进来的目录型 document（文件管理器分享文件夹常见）也交给 SAF 遍历。
            // 注意这里是 document URI 不是 tree URI，fromTreeUri 不适用，用 fromSingleUri。
            if (runCatching { ctx.contentResolver.getType(uri) }.getOrNull() ==
                DocumentsContract.Document.MIME_TYPE_DIR
            ) {
                val doc = DocumentFile.fromSingleUri(ctx, uri)
                if (doc != null) {
                    val n = doc.name ?: uri.lastPathSegment ?: "share"
                    if (rootName.isEmpty()) rootName = n
                    val sub = ArrayList<SendItem>()
                    walkDoc(ctx, doc, n, sub)
                    items.addAll(sub)
                    continue
                }
            }
            var name: String? = null
            var size = 0L
            var mtime = 0L
            try {
                ctx.contentResolver.query(uri, null, null, null, null)?.use { c ->
                    if (c.moveToFirst()) {
                        val ni = c.getColumnIndex(android.provider.OpenableColumns.DISPLAY_NAME)
                        if (ni >= 0) name = c.getString(ni)
                        val si = c.getColumnIndex(android.provider.OpenableColumns.SIZE)
                        if (si >= 0 && !c.isNull(si)) size = c.getLong(si)
                    }
                }
            } catch (_: Exception) {
            }
            // size / mtime 一次 fstat 拿齐（有些 provider 不给 SIZE 列）
            if (size <= 0 || mtime == 0L) {
                try {
                    ctx.contentResolver.openFileDescriptor(uri, "r")?.use { pfd ->
                        val st = android.system.Os.fstat(pfd.fileDescriptor)
                        if (size <= 0) size = st.st_size
                        mtime = st.st_mtime
                    }
                } catch (_: Exception) {
                }
            }
            val rel = name?.takeIf { it.isNotBlank() }
                ?: uri.lastPathSegment?.takeIf { it.isNotBlank() }
                ?: "share_${items.size}"
            if (rootName.isEmpty()) rootName = rel
            items.add(SendItem(rel, size, mtime, false) {
                val pfd = ctx.contentResolver.openFileDescriptor(uri, "r")
                    ?: throw IllegalStateException("cannot open $uri")
                // 必须用 AutoCloseInputStream 持有 pfd：只取 pfd.fileDescriptor 建 FileInputStream
                // 时 PFD 会被 GC finalize 提前关闭 fd，传大文件中途报 Bad file descriptor。
                android.os.ParcelFileDescriptor.AutoCloseInputStream(pfd).channel
            })
        }
        if (items.isEmpty()) throw IllegalArgumentException("没有可读的分享内容")
        return Pair(rootName, items)
    }

    /**
     * 默认接收目录：优先公共目录 Download/yysend（外部文件管理器直接可见，不用翻 Android/data）。
     * 若尚未授予「所有文件访问权限」（Android 11+）导致公共目录不可写，退回应用私有目录；
     * 权限授予后重新启动 App 会自动回到 Download/yysend（见 Engine.init）。
     */
    fun receiveDir(ctx: Context): File {
        val pub = android.os.Environment.getExternalStoragePublicDirectory(android.os.Environment.DIRECTORY_DOWNLOADS)
        val pubDir = File(pub, "yysend")
        // 默认接收目录固定为公共目录 Download/yysend（新系统里 Android/data 私有目录用户很难访问）。
        // 还没拿到「所有文件访问」权限时也先返回这个路径，权限授予后接收端会在这里创建目录并写入。
        try {
            if (!pubDir.exists()) pubDir.mkdirs()
        } catch (_: Exception) {}
        return pubDir
    }

    fun totalSize(items: List<SendItem>): Long = items.sumOf { if (it.isDir) 0 else it.size }
}
