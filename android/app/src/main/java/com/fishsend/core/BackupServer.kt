package com.fishsend.core

import android.content.Context
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.drawable.BitmapDrawable
import android.util.Base64
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.io.InputStream
import java.io.InputStreamReader
import java.io.OutputStream
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URL
import java.util.concurrent.CopyOnWriteArrayList

/**
 * YYsend 原生「电脑备份」。
 *
 * 不依赖任何额外 App：本文件直接提供
 *  - 本机控制服务 127.0.0.1:42970（/yy 下的接口，电脑端经 adb forward 访问）
 *  - 备份/恢复引擎：root 下调用系统 tar，流式打包/解包，经 USB 反向隧道用 WebDAV
 *    写入/读取电脑上的仓库目录（<仓库>/nbackup/<包名>/<时间戳>/...）
 */
object BackupServer {
    private const val TAG = "FishSendBackup"
    private const val PORT = 42970
    private const val PREFIX = "nbackup"
    // 实测 App 的 root su 进程里 toybox tar 解包会段错误；优先用 KernelSU 自带的 busybox tar。

    private var appContext: Context? = null
    @Volatile private var server: ServerSocket? = null
    @Volatile private var started = false

    // 电脑端下发的仓库配置
    @Volatile private var endpoint = ""
    // 双通道：USB 反向隧道地址（平板 127.0.0.1:端口）与 WiFi 局域网地址，同时用于备份/恢复并发。
    @Volatile private var usbEndpoint = ""
    @Volatile private var wifiEndpoint = ""
    @Volatile private var user = ""
    @Volatile private var password = ""
    @Volatile private var cloudName = ""

    // ---------------- 作业模型 ----------------
    class BItem(val type: String) {
        @Volatile var state = "IDLE"
        @Volatile var progress = 0.0
        @Volatile var bytes = 0L
        @Volatile var content = ""
        @Volatile var log = ""
    }

    class BPkg(val packageName: String, val userId: Int, val label: String, val timestamp: Long = 0L, val meta: JSONObject? = null) {
        val items = listOf("apk", "user", "user_de", "data", "obb", "media").map { BItem(it) }
        @Volatile var state = "PENDING"
    }

    class BJob(val id: Long, val kind: String) {
        @Volatile var state = "running"
        @Volatile var stage = "准备中"
        @Volatile var error = ""
        val packages = CopyOnWriteArrayList<BPkg>()
        @Volatile var successCount = 0
        @Volatile var failureCount = 0
        val startedAt: Long = System.currentTimeMillis()
        @Volatile var recorded = false
    }

    @Volatile private var job: BJob? = null
    @Volatile private var jobSeq = 0L
    @Volatile private var cancel = false
    private val jobLock = Any()

    // ---------------- 启动 ----------------
    fun start(ctx: Context) {
        if (started) return
        appContext = ctx.applicationContext
        started = true
        Thread {
            try {
                val s = ServerSocket()
                s.reuseAddress = true
                s.bind(java.net.InetSocketAddress(InetAddress.getByName("127.0.0.1"), PORT), 16)
                server = s
                Log.i(TAG, "control server listening on 127.0.0.1:$PORT")
                while (true) {
                    val c = try { s.accept() } catch (_: Exception) { break }
                    Thread { handle(c) }.apply { isDaemon = true; start() }
                }
            } catch (t: Throwable) {
                Log.e(TAG, "control server failed", t)
            }
        }.apply { isDaemon = true; start() }
    }

    // ---------------- 极简 HTTP ----------------
    private fun handle(c: Socket) {
        try {
            c.soTimeout = 20000
            val inp = c.getInputStream().buffered()
            val out = c.getOutputStream()
            val reqLine = readLine(inp) ?: return
            val parts = reqLine.split(" ")
            if (parts.size < 2) return
            val method = parts[0]
            val path = parts[1].substringBefore('?')
            var contentLength = 0
            while (true) {
                val line = readLine(inp) ?: break
                if (line.isEmpty()) break
                val i = line.indexOf(':')
                if (i > 0 && line.substring(0, i).trim().equals("Content-Length", true)) {
                    contentLength = line.substring(i + 1).trim().toIntOrNull() ?: 0
                }
            }
            val body = if (contentLength > 0) {
                val b = ByteArray(contentLength)
                var off = 0
                while (off < contentLength) {
                    val n = inp.read(b, off, contentLength - off)
                    if (n < 0) break
                    off += n
                }
                String(b, 0, off, Charsets.UTF_8)
            } else ""
            val resp: JSONObject = try {
                route(method, path, body)
            } catch (t: Throwable) {
                JSONObject().put("ok", false).put("error", t.message ?: t.javaClass.simpleName)
            }
            val bytes = resp.toString().toByteArray(Charsets.UTF_8)
            val header = "HTTP/1.1 200 OK\r\nContent-Type: application/json; charset=utf-8\r\n" +
                "Content-Length: ${bytes.size}\r\nConnection: close\r\nAccess-Control-Allow-Origin: *\r\n\r\n"
            out.write(header.toByteArray(Charsets.UTF_8))
            out.write(bytes)
            out.flush()
        } catch (_: Throwable) {
        } finally {
            try { c.close() } catch (_: Exception) {}
        }
    }

    private fun readLine(inp: InputStream): String? {
        val sb = StringBuilder()
        while (true) {
            val b = inp.read()
            if (b < 0) return if (sb.isEmpty()) null else sb.toString()
            if (b == '\n'.code) return sb.toString().trimEnd('\r')
            sb.append(b.toChar())
        }
    }

    private fun route(method: String, path: String, body: String): JSONObject {
        val ctx = appContext ?: throw IllegalStateException("not started")
        return when (path) {
            "/yy/ping" -> JSONObject().put("ok", true).put("app", "yysend").put("native", true)
                .put("versionName", appVersion(ctx))
            "/yy/root" -> JSONObject().put("ok", true).put("root", rootOk())
            "/yy/cloud" -> {
                val j = JSONObject(body.ifBlank { "{}" })
                endpoint = j.optString("endpoint").trimEnd('/')
                usbEndpoint = j.optString("usbEndpoint").trimEnd('/')
                wifiEndpoint = j.optString("wifiEndpoint").trimEnd('/')
                if (wifiEndpoint.isEmpty()) wifiEndpoint = endpoint
                if (endpoint.isEmpty()) endpoint = usbEndpoint
                if (endpoint.isEmpty()) endpoint = wifiEndpoint
                user = j.optString("user")
                password = j.optString("password")
                cloudName = j.optString("name")
                if (endpoint.isNotEmpty()) {
                    try { mkcol(PREFIX); mkcol("$PREFIX/") } catch (_: Throwable) {}
                }
                JSONObject().put("ok", true).put("endpoint", endpoint).put("native", true)
            }
            "/yy/apps" -> appsJson(ctx)
            "/yy/backups" -> snapshotsJson()
            "/yy/history" -> historyJson(ctx)
            "/yy/backup" -> {
                val j = JSONObject(body.ifBlank { "{}" })
                val arr = j.optJSONArray("packages") ?: JSONArray()
                val pkgs = (0 until arr.length()).map { arr.getString(it) }
                startJob("backup", pkgs, emptyList(), ctx)
            }
            "/yy/restore" -> {
                val j = JSONObject(body.ifBlank { "{}" })
                val arr = j.optJSONArray("targets") ?: JSONArray()
                val targets = (0 until arr.length()).map { arr.getJSONObject(it) }
                startJob("restore", emptyList(), targets, ctx)
            }
            "/yy/job" -> jobJson(job)
            "/yy/cancel" -> {
                cancel = true
                JSONObject().put("ok", true)
            }
            else -> JSONObject().put("ok", false).put("error", "unknown endpoint $path")
        }
    }

    private fun appVersion(ctx: Context): String = try {
        val pi = ctx.packageManager.getPackageInfo(ctx.packageName, 0)
        @Suppress("DEPRECATION")
        pi.versionName ?: ""
    } catch (_: Throwable) { "" }

    private fun rootOk(): Boolean {
        RootShell.invalidate()
        val out = RootShell.exec("id", 10) ?: return false
        return out.any { it.contains("uid=0") }
    }

    // ---------------- 应用列表 ----------------
    private fun appsJson(ctx: Context): JSONObject {
        val pm = ctx.packageManager
        val arr = JSONArray()
        val entries = ArrayList<Triple<ApplicationInfo, String, String>>()
        // 只列用户安装的应用：一条 root 命令同时给出 APK 路径与包名（也绕开部分 ROM 的“应用列表”权限限制）。
        val lines = suLines("pm list packages -3 -f", 30)
        for (line in lines) {
            val s = line.trim().removePrefix("package:")
            val i = s.lastIndexOf('=')
            if (i <= 0) continue
            val path = s.substring(0, i)
            val name = s.substring(i + 1)
            if (name == ctx.packageName) continue
            val pi = try { pm.getPackageArchiveInfo(path, 0) } catch (_: Throwable) { null } ?: continue
            val ai = pi.applicationInfo ?: continue
            ai.sourceDir = path
            ai.publicSourceDir = path
            val label = try { pm.getApplicationLabel(ai).toString() } catch (_: Throwable) { name }
            entries.add(Triple(ai, label, pi.versionName ?: ""))
        }
        // 一条 root 脚本批量计算：APK + 内部数据 + 设备数据 + Android/data + OBB（避免每应用多次启动 su）。
        val bb = bbPath()
        val statC = if (bb.isNotEmpty()) "$bb stat" else "stat"
        val duC = if (bb.isNotEmpty()) "$bb du" else "du"
        val names = entries.map { it.first.packageName }
        val sizes = HashMap<String, LongArray>()
        if (names.isNotEmpty()) {
            val tpl = """
for p in ${names.joinToString(" ") }; do
  apk=0
  for f in §(pm path §p 2>/dev/null | sed 's/^package://'); do
    s=§($statC -c %s "§f" 2>/dev/null)
    [ -z "§s" ] && s=0
    apk=§((apk + s))
  done
  d1=§($duC -sb "/proc/1/root/data/user/0/§p" 2>/dev/null | cut -f1)
  d2=§($duC -sb "/proc/1/root/data/user_de/0/§p" 2>/dev/null | cut -f1)
  d3=§($duC -sb "/storage/emulated/0/Android/data/§p" 2>/dev/null | cut -f1)
  d4=§($duC -sb "/storage/emulated/0/Android/obb/§p" 2>/dev/null | cut -f1)
  echo "§p|§apk|§d1|§d2|§d3|§d4"
done
""".trimIndent().replace("§", "$")
            val (_, out) = suRunFull(tpl, 240)
            for (line in out.lineSequence()) {
                val p = line.split('|')
                if (p.size < 6) continue
                val v = LongArray(5)
                for (k in 1..5) v[k - 1] = p[k].trim().toLongOrNull() ?: 0L
                sizes[p[0].trim()] = v
            }
        }
        for ((ai, label, vn) in entries) {
            val v = sizes[ai.packageName] ?: LongArray(5)
            val apkBytes = v[0]
            val dataBytes = v[1] + v[2]
            val extBytes = v[3] + v[4]
            val o = JSONObject()
                .put("packageName", ai.packageName)
                .put("userId", 0)
                .put("label", label)
                .put("versionName", vn)
                .put("versionCode", 0)
                .put("sizeBytes", apkBytes + dataBytes + extBytes)
                .put("appBytes", apkBytes)
                .put("dataBytes", dataBytes)
                .put("externalBytes", extBytes)
                .put("sizeSource", "root")
                .put("icon", iconDataUrl(ctx, ai))
            arr.put(o)
        }
        return JSONObject().put("ok", true).put("apps", arr)
    }

    private fun iconDataUrl(ctx: Context, ai: ApplicationInfo): String = try {
        val d = ai.loadIcon(ctx.packageManager)
        val bmp: Bitmap = if (d is BitmapDrawable && d.bitmap != null) d.bitmap else {
            val b = Bitmap.createBitmap(96, 96, Bitmap.Config.ARGB_8888)
            val c = Canvas(b)
            d.setBounds(0, 0, 96, 96)
            d.draw(c)
            b
        }
        val scaled = Bitmap.createScaledBitmap(bmp, 96, 96, true)
        val bos = ByteArrayOutputStream()
        scaled.compress(Bitmap.CompressFormat.PNG, 88, bos)
        "data:image/png;base64," + Base64.encodeToString(bos.toByteArray(), Base64.NO_WRAP)
    } catch (_: Throwable) { "" }

    // ---------------- WebDAV ----------------
    private fun dav(method: String, url: String, auth: Boolean = true): HttpURLConnection {
        val c = URL(url).openConnection() as HttpURLConnection
        c.requestMethod = method
        c.connectTimeout = 8000
        c.readTimeout = 60000
        if (auth) {
            val token = Base64.encodeToString("$user:$password".toByteArray(Charsets.UTF_8), Base64.NO_WRAP)
            c.setRequestProperty("Authorization", "Basic $token")
        }
        return c
    }

    private fun baseUrl(): String {
        if (endpoint.isBlank()) throw IllegalStateException("电脑仓库地址未配置，请点击「一键准备平板」或刷新状态")
        return endpoint.trimEnd('/') + "/" + PREFIX
    }

    /** 当前可用的全部数据通道（USB 优先、WiFi 次之）。 */
    private fun epList(): List<String> {
        val l = ArrayList<String>()
        if (usbEndpoint.isNotBlank()) l.add(usbEndpoint)
        if (wifiEndpoint.isNotBlank() && !l.contains(wifiEndpoint)) l.add(wifiEndpoint)
        if (endpoint.isNotBlank() && !l.contains(endpoint)) l.add(endpoint)
        if (l.isEmpty()) throw IllegalStateException("电脑备份地址未配置，请回到电脑点「连接手机」")
        return l
    }

    private fun epBase(ep: String) = ep.trimEnd('/') + "/" + PREFIX

    private fun epUrl(ep: String, rel: String) = ep.trimEnd('/') + "/" + rel.trimStart('/')

    private fun mkcol(rel: String) {
        // Java 的 HttpURLConnection 不允许非标准方法（MKCOL 会直接抛 ProtocolException），
        // 所以这里用原始 Socket 发一个最小的 HTTP/1.1 MKCOL 请求。
        val u = URL(endpoint)
        val port = if (u.port > 0) u.port else 80
        val path = "/" + rel.trimStart('/')
        val token = Base64.encodeToString("$user:$password".toByteArray(Charsets.UTF_8), Base64.NO_WRAP)
        java.net.Socket(u.host, port).use { s ->
            s.soTimeout = 8000
            val req = "MKCOL $path HTTP/1.1\r\nHost: ${u.host}:$port\r\nAuthorization: Basic $token\r\n" +
                "Content-Length: 0\r\nConnection: close\r\n\r\n"
            s.getOutputStream().apply { write(req.toByteArray(Charsets.UTF_8)); flush() }
            val line = s.getInputStream().bufferedReader().readLine() ?: ""
            val code = line.split(" ").getOrNull(1)?.toIntOrNull() ?: 0
            if (code !in 200..299 && code != 405) throw java.io.IOException("MKCOL $rel -> $line")
        }
    }

    // ---------------- 作业 ----------------
    private fun startJob(kind: String, pkgs: List<String>, targets: List<JSONObject>, ctx: Context): JSONObject {
        synchronized(jobLock) {
            val cur = job
            if (cur != null && cur.state == "running") {
                return JSONObject().put("ok", false).put("error", "已有任务在进行中")
            }
            val j = BJob(++jobSeq, kind)
            cancel = false
            if (kind == "backup") {
                for (p in pkgs) {
                    val label = try {
                        ctx.packageManager.getApplicationLabel(ctx.packageManager.getApplicationInfo(p, 0)).toString()
                    } catch (_: Throwable) { p }
                    j.packages.add(BPkg(p, 0, label))
                }
            } else {
                for (t in targets) {
                    val p = t.optString("packageName")
                    val u = t.optInt("userId", 0)
                    val ts = t.optLong("timestamp")
                    val meta = try { fetchMeta(p, ts) } catch (_: Throwable) { JSONObject() }
                    val label = meta.optString("label", p)
                    val bp = BPkg(p, u, label, ts, meta)
                    j.packages.add(bp)
                }
            }
            job = j
            Thread {
                try {
                    if (kind == "backup") runBackup(j, ctx) else runRestore(j, ctx)
                } catch (t: Throwable) {
                    j.state = if (cancel) "canceled" else "error"
                    j.error = if (cancel) "已取消" else (t.message ?: t.javaClass.simpleName)
                    if (j.error.contains("cancelled", true) || (t is InterruptedException)) { j.state = "canceled"; j.error = "已取消" }
                    j.stage = if (j.state == "canceled") "已取消" else "失败"
                    Log.e(TAG, "job ${j.id} failed", t)
                } finally {
                    try { recordHistory(ctx, j) } catch (_: Throwable) {}
                }
            }.apply { isDaemon = true; start() }
            return JSONObject().put("ok", true).put("job", jobJson(j))
        }
    }

    private fun jobJson(j: BJob?): JSONObject {
        val o = JSONObject()
        o.put("ok", true)
        o.put("active", j != null && j.state == "running")
        if (j == null) return o
        o.put("id", j.id).put("kind", j.kind).put("state", j.state).put("stage", j.stage).put("error", j.error)
        o.put("task", JSONObject().put("totalCount", j.packages.size).put("successCount", j.successCount).put("failureCount", j.failureCount))
        val pa = JSONArray()
        for (p in j.packages) {
            val po = JSONObject().put("packageName", p.packageName).put("userId", p.userId).put("label", p.label).put("state", p.state)
            val ia = JSONArray()
            for (it in p.items) {
                ia.put(JSONObject().put("type", it.type).put("state", it.state).put("progress", it.progress)
                    .put("bytes", it.bytes).put("content", it.content).put("log", it.log))
            }
            po.put("items", ia)
            pa.put(po)
        }
        o.put("packages", pa)
        o.put("stages", JSONArray())
        return o
    }

    /** 供手机端界面轮询显示备份/恢复进度。 */
    fun uiSnapshot(): JSONObject? = try { job?.let { jobJson(it) } } catch (_: Throwable) { null }

    /** 供手机端界面上的「取消」按钮调用。 */
    fun cancelFromUi() { cancel = true }

    private fun item(p: BPkg, type: String): BItem = p.items.first { it.type == type }

    private fun fmtBytes(b: Long): String = when {
        b >= 1L shl 30 -> "%.2f GB".format(b / 1073741824.0)
        b >= 1L shl 20 -> "%.1f MB".format(b / 1048576.0)
        b >= 1L shl 10 -> "%.0f KB".format(b / 1024.0)
        else -> "$b B"
    }

    // ---------------- root 命令 ----------------
    private fun suLines(cmd: String, timeoutSec: Long = 60): List<String> = RootShell.exec(cmd, timeoutSec) ?: emptyList()

    private fun suOut(cmd: String, timeoutSec: Long = 60): String = suLines(cmd, timeoutSec).joinToString("\n").trim()

    /** 读取路径当前的 SELinux 上下文（如 u:object_r:app_data_file:s0:c224,c256,c512,c768）；失败返回空串。 */
    private fun selinuxContext(path: String): String {
        val out = suOut("ls -dZ ${q(path)} 2>/dev/null")
        return Regex("u:object_r:[^\\s]+").find(out)?.value ?: ""
    }

    /**
     * 恢复后修正属主 / 权限 / SELinux 上下文。
     * 关键：内部数据必须使用 app_data_file + 当前应用 uid 的 MCS 类别（如 s0:c224,c256,c512,c768），
     * 否则文件会落在 system_data_file 上下文里，应用打开自己的数据库/文件报 EACCES 直接闪退。
     * 之前在 /proc/1/root/... 路径上调用 restorecon 实际不生效，这里改用 chcon -R 显式设置。
     */
    private fun fixRestoreOwnership(target: String, uid: String, ctx: String) {
        suOut("chown -R $uid:$uid ${q(target)} 2>/dev/null; " +
            "if [ -d ${q(target)} ]; then chmod 771 ${q(target)} 2>/dev/null; fi", 180)
        val candidates = ArrayList<String>()
        if (ctx.isNotBlank() && !ctx.contains("system_data_file") && !ctx.contains("unlabeled")) candidates.add(ctx)
        val cat = (uid.toIntOrNull() ?: 10000) - 10000
        candidates.add("u:object_r:app_data_file:s0:c$cat,c256,c512,c768")
        candidates.add("u:object_r:app_data_file:s0")
        for (c in candidates) {
            val (rc, _) = suRunFull("chcon -R ${q(c)} ${q(target)} 2>/dev/null", 180)
            if (rc == 0) {
                Log.i(TAG, "restore context applied to $target: $c")
                break
            }
        }
    }

    private fun suStream(cmd: String): Process = ProcessBuilder("su", "-c", cmd).redirectErrorStream(false).start()

    @Volatile private var bbResolved = false
    @Volatile private var bbBin = ""

    /** 选定可用的 busybox：优先内核 root 自带（toybox 在 App 的 root 进程里解包会段错误）。 */
    private fun bbPath(): String {
        if (bbResolved) return bbBin
        val (_, out) = suRunFull("test -x /data/adb/ksu/bin/busybox && echo K; test -x /data/adb/magisk/busybox && echo M", 10)
        bbBin = when {
            out.contains("K") -> "/data/adb/ksu/bin/busybox"
            out.contains("M") -> "/data/adb/magisk/busybox"
            else -> ""
        }
        bbResolved = true
        return bbBin
    }

    private fun tarPfx(): String {
        val b = bbPath()
        return if (b.isNotEmpty()) "$b tar" else "tar"
    }
    /** 带退出码和完整输出的 root 命令（失败时也能看到原因）。 */
    private fun suRunFull(cmd: String, timeoutSec: Long): Pair<Int, String> {
        val p = ProcessBuilder("su", "-c", cmd).redirectErrorStream(true).start()
        val sb = StringBuilder()
        val t = Thread {
            try { p.inputStream.bufferedReader().forEachLine { sb.append(it).append('\n') } } catch (_: Throwable) {}
        }.apply { isDaemon = true; start() }
        val done = p.waitFor(timeoutSec, java.util.concurrent.TimeUnit.SECONDS)
        if (!done) { p.destroyForcibly(); return Pair(-1, sb.toString()) }
        t.join(800)
        return Pair(p.exitValue(), sb.toString())
    }

    private fun drainErr(p: Process): Pair<Thread, StringBuilder> {
        val sb = StringBuilder()
        val t = Thread {
            try { p.errorStream.bufferedReader().forEachLine { sb.append(it).append('\n') } } catch (_: Throwable) {}
        }.apply { isDaemon = true; start() }
        return Pair(t, sb)
    }

    private fun q(s: String): String = "'" + s.replace("'", "'\\''") + "'"

    // ---------------- 备份 ----------------
    private fun runBackup(j: BJob, ctx: Context) {
        j.stage = "备份中"
        val ts = System.currentTimeMillis()
        for (p in j.packages) {
            var failed = false
            try {
                if (cancel) throw InterruptedException("cancelled")
                j.stage = "备份 ${p.label}"
                mkcol(PREFIX)
                mkcol("$PREFIX/${p.packageName}")
                val snapPath = "$PREFIX/${p.packageName}/$ts"
                mkcol(snapPath)

                val vn = try { ctx.packageManager.getPackageInfo(p.packageName, 0).versionName ?: "" } catch (_: Throwable) { "" }
                val ai = try { ctx.packageManager.getApplicationInfo(p.packageName, 0) } catch (_: Throwable) { null }
                val label = try { ctx.packageManager.getApplicationLabel(ai!!).toString() } catch (_: Throwable) { p.label }
                val icon = if (ai != null) iconDataUrl(ctx, ai) else ""
                var total = 0L
                val types = JSONArray()
                val shardCounts = JSONObject()
                val typeSizes = JSONObject()

                // 1) APK（base.apk + 各个 split）
                val apkPaths = suLines("pm path ${p.packageName}").map { it.removePrefix("package:").trim() }.filter { it.isNotEmpty() }
                val apkItem = item(p, "apk")
                if (apkPaths.isNotEmpty()) {
                    val cmd = tarPfx() + " -cf - -C / " + apkPaths.joinToString(" ") { q(it.removePrefix("/")) }
                    val est = apkPaths.sumOf { f -> (suOut("stat -c %s ${q(f)} 2>/dev/null") .toLongOrNull() ?: 0L) }
                    val n = backupStream(p, apkItem, snapPath, "apk", cmd, est)
                    total += n
                    types.put("apk")
                } else { apkItem.state = "SKIP" }

                // 2) 内部数据 /data/user/<u>/<pkg>
                val u = p.userId
                // App 自己的挂载命名空间里看不到别的应用的 /data/user/0，必须经 init 的根视图访问
                val dataPath = "/proc/1/root/data/user/$u/${p.packageName}"
                val dataItem = item(p, "user")
                if (suOut("test -d ${q(dataPath)} && echo yes").contains("yes")) {
                    val est = suOut("du -sb ${q(dataPath)} 2>/dev/null | cut -f1").trim().toLongOrNull() ?: 0L
                    val (n, sc) = backupDir(ctx, p, dataItem, snapPath, "user", dataPath, "/proc/1/root/data/user/$u", est)
                    if (sc > 0) { total += n; types.put("user"); typeSizes.put("user", n); if (sc > 1) shardCounts.put("user", sc) }
                } else { dataItem.state = "SKIP" }

                // 3) 设备数据 /data/user_de/<u>/<pkg>
                val dePath = "/proc/1/root/data/user_de/$u/${p.packageName}"
                val deItem = item(p, "user_de")
                if (suOut("test -d ${q(dePath)} && echo yes").contains("yes")) {
                    val est = suOut("du -sb ${q(dePath)} 2>/dev/null | cut -f1").trim().toLongOrNull() ?: 0L
                    val (n, sc) = backupDir(ctx, p, deItem, snapPath, "user_de", dePath, "/proc/1/root/data/user_de/$u", est)
                    if (sc > 0) { total += n; types.put("user_de"); typeSizes.put("user_de", n); if (sc > 1) shardCounts.put("user_de", sc) }
                } else { deItem.state = "SKIP" }

                // 4) 外部数据（Android/data）
                val extPath = "/storage/emulated/0/Android/data/${p.packageName}"
                val extItem = item(p, "data")
                if (suOut("test -d ${q(extPath)} && echo yes").contains("yes")) {
                    val est = suOut("du -sb ${q(extPath)} 2>/dev/null | cut -f1").trim().toLongOrNull() ?: 0L
                    val (n, sc) = backupDir(ctx, p, extItem, snapPath, "data", extPath, "/storage/emulated/0/Android/data", est)
                    if (sc > 0) { total += n; types.put("data"); typeSizes.put("data", n); if (sc > 1) shardCounts.put("data", sc) }
                } else { extItem.state = "SKIP" }

                // 5) OBB
                val obbItem = item(p, "obb")
                val obbPath = "/storage/emulated/0/Android/obb/${p.packageName}"
                if (suOut("test -d ${q(obbPath)} && echo yes").contains("yes")) {
                    val est = suOut("du -sb ${q(obbPath)} 2>/dev/null | cut -f1").trim().toLongOrNull() ?: 0L
                    val (n, sc) = backupDir(ctx, p, obbItem, snapPath, "obb", obbPath, "/storage/emulated/0/Android/obb", est)
                    if (sc > 0) { total += n; types.put("obb"); typeSizes.put("obb", n); if (sc > 1) shardCounts.put("obb", sc) }
                } else { obbItem.state = "SKIP" }
                item(p, "media").state = "SKIP"

                // 6) meta.json
                val meta = JSONObject()
                    .put("packageName", p.packageName).put("userId", u).put("timestamp", ts)
                    .put("label", label).put("appVersion", vn).put("versionName", vn)
                    .put("versionCode", 0).put("sizeBytes", total).put("types", types)
                    .put("shards", shardCounts).put("typeSizes", typeSizes)
                    .put("icon", icon).put("note", "YYsend 原生备份")
                putBytes("$snapPath/meta.json", meta.toString().toByteArray(Charsets.UTF_8))
                p.state = "DONE"
            } catch (t: Throwable) {
                failed = true
                p.state = "ERROR"
                j.error = t.message ?: t.javaClass.simpleName
                Log.e(TAG, "backup ${p.packageName} failed", t)
                // 失败时清理本次已上传到电脑的半成品分片，避免留下没有 meta.json 的孤立目录白占空间。
                try { deleteRemote("$PREFIX/${p.packageName}/$ts") } catch (_: Throwable) {}
            }
            if (failed) j.failureCount++ else j.successCount++
        }
        j.state = if (j.failureCount > 0) "error" else if (cancel) "canceled" else "done"
        j.stage = if (j.state == "done") "已完成" else if (j.state == "canceled") "已取消" else "失败"
    }

    /** tar 进程 stdout 流式上传到 WebDAV；返回写入的 tar 字节数。 */
    private fun backupStream(p: BPkg, it: BItem, snapPath: String, type: String, tarCmd: String, estTotal: Long): Long {
        val url = baseUrl() + "/${p.packageName}/${snapPath.substringAfterLast('/')}/$type.tar"
        val http = dav("PUT", url)
        http.doOutput = true
        http.setChunkedStreamingMode(256 * 1024)
        http.setRequestProperty("Content-Type", "application/x-tar")
        http.connect()
        val proc = suStream(tarCmd)
        val (errT, errSb) = drainErr(proc)
        it.state = "PROCESSING"; it.progress = 0.0; it.content = "0 B"
        var copied = 0L
        try {
            val buf = ByteArray(1 shl 20)
            proc.inputStream.use { ins ->
                http.outputStream.use { out ->
                    val t0 = System.nanoTime()
                    while (true) {
                        if (cancel) { proc.destroyForcibly(); throw java.io.InterruptedIOException("cancelled") }
                        val n = ins.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        copied += n
                        it.bytes = copied
                        if (estTotal > 0) it.progress = (copied.toDouble() / estTotal).coerceIn(0.0, 0.99)
                        val sec = (System.nanoTime() - t0) / 1e9
                        it.content = fmtBytes(copied) + if (sec > 0.2) " · ${fmtBytes((copied / sec).toLong())}/s" else ""
                    }
                }
            }
            val rc = proc.waitFor()
            errT.join(500)
            if (rc != 0) throw java.io.IOException("tar 失败(rc=$rc)：${errSb.toString().trim().take(160)}")
            val code = http.responseCode
            if (code !in 200..299) throw java.io.IOException("上传 $type 失败 HTTP $code")
            it.state = "DONE"; it.progress = 1.0; it.bytes = copied; it.content = fmtBytes(copied)
            return copied
        } catch (t: Throwable) {
            proc.destroyForcibly()
            it.state = if (cancel) "CANCELED" else "ERROR"
            it.log = t.message ?: t.javaClass.simpleName
            throw t
        } finally {
            try { http.disconnect() } catch (_: Throwable) {}
        }
    }

    private class Shard(val idx: Int, val listFile: File, val est: Long, val parent: String)

    /** 把目录按文件拆成 1~6 个大小均衡的分片（tar --no-recursion + 文件清单）。 */
    private fun buildShards(ctx: Context, target: String, parent: String, tag: String): List<Shard> {
        val b = bbPath()
        val findC = if (b.isNotEmpty()) "$b find" else "find"
        val statC = if (b.isNotEmpty()) "$b stat" else "stat"
        val (_, out) = suRunFull("$findC ${q(target)} -mindepth 1 -exec $statC -c '%F|%s|%n' {} +", 240)
        val entries = ArrayList<Triple<String, Long, Boolean>>()
        for (line in out.lineSequence()) {
            val i1 = line.indexOf('|'); if (i1 < 0) continue
            val i2 = line.indexOf('|', i1 + 1); if (i2 < 0) continue
            val ft = line.substring(0, i1)
            val sz = line.substring(i1 + 1, i2).toLongOrNull() ?: 0L
            val pth = line.substring(i2 + 1).trim()
            if (!pth.startsWith(parent)) continue
            val rel = pth.removePrefix(parent).trimStart('/')
            if (rel.isEmpty()) continue
            // 跳过应用缓存目录（cache / code_cache）：可由应用重新生成，既省时间空间，
            // 也避免缓存里的临时文件在打包途中被应用删除导致 tar 报错。
            val sub = rel.substringAfter('/', rel)
            if (sub == "cache" || sub.startsWith("cache/") || sub == "code_cache" || sub.startsWith("code_cache/")) continue
            val isDir = ft.startsWith("dir", true)
            entries.add(Triple(rel, if (isDir || ft.contains("symbolic", true)) 0L else sz, isDir))
        }
        // 目录存在但里面是空的（例如空的 OBB 目录）：返回空分片列表，由调用方标记为「跳过」。
        if (entries.isEmpty()) return emptyList()
        val total = entries.sumOf { it.second }
        val fileCount = entries.count { !it.third }
        // 分片要足够细：WiFi 很慢（实测约 16MB/s，USB 约 150MB/s），只把约 5% 的分片交给 WiFi，
        // 其余走 USB，两边才能同时完成；分片过大时慢的 WiFi 分片会成为最后的长尾。
        val want = when {
            total < 8L * 1048576 -> 1
            total < 32L * 1048576 -> 2
            else -> minOf(128, maxOf(24, ((total + 64L * 1048576 - 1) / (64L * 1048576)).toInt()))
        }
        val k = want.coerceAtMost(fileCount.coerceAtLeast(1)).coerceAtLeast(1)
        val bins = Array(k) { ArrayList<String>() }
        val loads = LongArray(k)
        for (e in entries.sortedByDescending { it.second }) {
            var bi = 0
            for (i in 1 until k) if (loads[i] < loads[bi]) bi = i
            bins[bi].add(e.first)
            loads[bi] += e.second
        }
        val dir = File(ctx.cacheDir, "yy_shards").apply { mkdirs() }
        val outList = ArrayList<Shard>()
        for (i in 0 until k) {
            val f = File(dir, "shard_${tag}_$i.lst")
            f.writeText(bins[i].joinToString("\n"), Charsets.UTF_8)
            outList.add(Shard(i, f, loads[i], parent))
        }
        return outList
    }

    /** 目录项双通道并发上传：每个分片是一个独立 tar 文件，经 USB / WiFi 同时 PUT。 */
    private fun backupDir(ctx: Context, p: BPkg, it: BItem, snapPath: String, type: String, target: String, parent: String, est: Long): Pair<Long, Int> {
        val ts = snapPath.substringAfterLast('/')
        val shards = buildShards(ctx, target, parent, "${p.packageName}_${ts}_$type")
        if (shards.isEmpty()) {
            it.state = "SKIP"; it.bytes = 0; it.progress = 0.0; it.content = ""
            return Pair(0L, 0)
        }
        val eps = epList()
        val agg = java.util.concurrent.atomic.AtomicLong(0)
        val stop = java.util.concurrent.atomic.AtomicBoolean(false)
        val itemT0 = System.nanoTime()
        it.state = "PROCESSING"; it.bytes = 0; it.progress = 0.0; it.content = "0 B"
        val queue = java.util.concurrent.ConcurrentLinkedQueue<Shard>(shards)
        val picker = ChannelPicker(eps, usbEndpoint)
        val err = java.util.concurrent.atomic.AtomicReference<Throwable?>(null)
        try {
            val workers = ArrayList<Thread>()
            for (w in 0 until minOf(shards.size, 8).coerceAtLeast(1)) {
                workers.add(Thread {
                    try {
                        while (true) {
                            if (cancel) throw java.io.InterruptedIOException("cancelled")
                            if (stop.get()) break
                            val sh = queue.poll() ?: break
                            val name = if (shards.size == 1) "$type.tar" else "$type.${sh.idx}.tar"
                            val pick = picker.pick(queue.size + 1)
                            try {
                                val r = uploadShard(p, ts, name, sh, eps, agg, it, est, stop, pick, itemT0)
                                picker.done(pick, r.epIdx, r.bytes, r.elapsedNanos)
                            } catch (t: Throwable) {
                                picker.release(pick)
                                throw t
                            }
                        }
                    } catch (t: Throwable) {
                        if (err.compareAndSet(null, t)) stop.set(true)
                    }
                }.apply { isDaemon = true; start() })
            }
            for (t in workers) t.join()
            val e = err.get()
            if (e != null) throw e
            if (cancel) throw java.io.InterruptedIOException("cancelled")
            val copied = agg.get()
            it.state = "DONE"; it.progress = 1.0; it.bytes = copied; it.content = fmtBytes(copied)
            return Pair(copied, shards.size)
        } catch (t: Throwable) {
            stop.set(true)
            it.state = if (cancel) "CANCELED" else "ERROR"
            it.log = (t.message ?: t.javaClass.simpleName).take(240)
            throw t
        } finally {
            try { shards.forEach { it.listFile.delete() } } catch (_: Throwable) {}
        }
    }

    private class TransferOk(val epIdx: Int, val bytes: Long, val elapsedNanos: Long)

    /**
     * 通道自适应调度：每条通道先派一个分片探测速度，之后持续更新实测吞吐，
     * 按「(在途任务数+1)/速度」选预计最快完成的通道。
     * 校园网 WiFi 慢时几乎只分到一个探测分片；换到快的 5G WiFi 时会自动多分，两条通道一起跑满。
     */
    private class ChannelPicker(private val eps: List<String>, private val usbEp: String) {
        private val lock = Any()
        private val speed = DoubleArray(eps.size)
        private val samples = IntArray(eps.size)
        private val inflight = IntArray(eps.size)

        fun pick(remaining: Int): Int = synchronized(lock) {
            if (eps.size <= 1) { inflight[0]++; return 0 }
            val ui = eps.indexOf(usbEp).let { if (it >= 0) it else 0 }
            // 每条通道最多先派 1 个探测任务；在拿到实测速度之前，其余并行任务先走 USB（默认快通道）。
            var probe = -1
            for (i in eps.indices) if (samples[i] == 0 && inflight[i] == 0) { probe = i; break }
            var idx = probe
            if (idx < 0) {
                var maxSp = 0.0
                for (i in eps.indices) if (speed[i] > maxSp) maxSp = speed[i]
                var best = -1
                var bestScore = Double.MAX_VALUE
                for (i in eps.indices) {
                    if (speed[i] <= 0.0) continue
                    // 实测远慢于最快通道（<25%）的通道只保留最初那个探测分片，不再派新任务；
                    // 快 WiFi（速度接近/超过 USB）不受影响，会按比例分到更多任务。
                    if (i != ui && speed[i] < maxSp * 0.25) continue
                    if (remaining <= 4 && speed[i] < maxSp) continue
                    val score = (inflight[i] + 1) / speed[i]
                    if (score < bestScore) { bestScore = score; best = i }
                }
                if (best >= 0) idx = best
                else idx = ui
            }
            inflight[idx]++
            idx
        }

        fun done(pickedIdx: Int, actualIdx: Int, bytes: Long, elapsedNanos: Long) = synchronized(lock) {
            inflight[pickedIdx] = (inflight[pickedIdx] - 1).coerceAtLeast(0)
            if (elapsedNanos > 0 && bytes > 0) {
                val bps = bytes * 1_000_000_000.0 / elapsedNanos
                speed[actualIdx] = if (samples[actualIdx] == 0) bps else speed[actualIdx] * 0.6 + bps * 0.4
                samples[actualIdx]++
            }
        }

        fun release(pickedIdx: Int) = synchronized(lock) { inflight[pickedIdx] = (inflight[pickedIdx] - 1).coerceAtLeast(0) }
    }

    private fun uploadShard(p: BPkg, ts: String, name: String, sh: Shard, eps: List<String>, agg: java.util.concurrent.atomic.AtomicLong, it: BItem, est: Long, stop: java.util.concurrent.atomic.AtomicBoolean, start: Int, itemT0: Long): TransferOk {
        var last: Throwable? = null
        for (attempt in eps.indices) {
            val idx = (start + attempt) % eps.size
            val ep = eps[idx]
            val t0 = System.nanoTime()
            try {
                val got = putShardOnce(ep, p.packageName, ts, name, sh, agg, it, est, stop, itemT0)
                val el = System.nanoTime() - t0
                Log.i(TAG, "shard uploaded $name via $ep bytes=$got ms=${el / 1_000_000}")
                return TransferOk(idx, got, el)
            } catch (t: Throwable) {
                if (cancel || stop.get() || t is java.io.InterruptedIOException) throw t
                last = t
                Log.w(TAG, "upload $name via $ep failed: ${t.message}; trying next channel")
            }
        }
        throw java.io.IOException("上传 $name 失败：${last?.message ?: "未知错误"}")
    }

    private fun putShardOnce(ep: String, pkg: String, ts: String, name: String, sh: Shard, agg: java.util.concurrent.atomic.AtomicLong, it: BItem, estTotal: Long, stop: java.util.concurrent.atomic.AtomicBoolean, itemT0: Long): Long {
        val url = epBase(ep) + "/$pkg/$ts/$name"
        val http = dav("PUT", url)
        http.doOutput = true
        http.setChunkedStreamingMode(1024 * 1024)
        http.setRequestProperty("Content-Type", "application/x-tar")
        http.connect()
        val tarCmd = tarPfx() + " -cf - --no-recursion -C " + q(sh.parent) + " -T " + q(sh.listFile.absolutePath)
        val proc = suStream(tarCmd)
        val (errT, errSb) = drainErr(proc)
        var copied = 0L
        try {
            val buf = ByteArray(1 shl 20)
            proc.inputStream.use { ins ->
                http.outputStream.use { out ->
                    while (true) {
                        if (cancel || stop.get() || Thread.currentThread().isInterrupted) { proc.destroyForcibly(); throw java.io.InterruptedIOException("cancelled") }
                        val n = ins.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        copied += n
                        val a = agg.addAndGet(n.toLong())
                        it.bytes = a
                        if (estTotal > 0) it.progress = (a.toDouble() / estTotal).coerceIn(0.0, 0.99)
                        // 平均速度按「这一项开始以来」计算，不能除以单个分片的耗时（多分片并行会虚高几十倍）。
                        val sec = (System.nanoTime() - itemT0) / 1e9
                        it.content = fmtBytes(a) + if (sec > 0.2) " · ${fmtBytes((a / sec).toLong())}/s" else ""
                    }
                }
            }
            val rc = proc.waitFor()
            errT.join(500)
            val tarMsg = errSb.toString().trim()
            // tar rc=1 表示“部分文件有问题但仍继续完成了归档”（例如应用运行中临时文件消失/被改名）。
            // 对目录分片这属于正常警告，不应当让整个应用备份失败；rc>=2 才是真正的致命错误。
            if (rc != 0 && rc != 1) throw java.io.IOException("tar 失败(rc=$rc)：${tarMsg.take(160)}")
            if (rc == 1) Log.w(TAG, "tar warning for $name (some files changed/disappeared, continue): ${tarMsg.take(220)}")
            val code = http.responseCode
            if (code !in 200..299) throw java.io.IOException("上传 $name 失败 HTTP $code")
            return copied
        } catch (t: Throwable) {
            proc.destroyForcibly()
            agg.addAndGet(-copied)
            throw t
        } finally {
            try { http.disconnect() } catch (_: Throwable) {}
        }
    }

    /** 尽力删除电脑上某个半成品备份目录（传输出错时清理用）。 */
    private fun deleteRemote(rel: String) {
        try {
            val c = dav("DELETE", epUrl(endpoint, rel))
            try { c.responseCode } catch (_: Throwable) {}
            try { c.disconnect() } catch (_: Throwable) {}
        } catch (_: Throwable) {}
    }

    private fun putBytes(rel: String, bytes: ByteArray) {
        val c = dav("PUT", epUrl(endpoint, rel))
        c.doOutput = true
        c.setFixedLengthStreamingMode(bytes.size)
        c.setRequestProperty("Content-Type", "application/json")
        c.connect()
        c.outputStream.use { it.write(bytes) }
        val code = c.responseCode
        c.disconnect()
        if (code !in 200..299) throw java.io.IOException("写入 $rel 失败 HTTP $code")
    }

    // ---------------- 恢复 ----------------
    private fun runRestore(j: BJob, ctx: Context) {
        j.stage = "恢复中"
        val cacheDir = File(ctx.cacheDir, "yy_restore").apply { mkdirs() }
        for (p in j.packages) {
            val ts = p.timestamp
            var failed = false
            try {
                if (cancel) throw InterruptedException("cancelled")
                j.stage = "恢复 ${p.label}"
                val snapPath = "$PREFIX/${p.packageName}/$ts"
                suOut("am force-stop ${p.packageName}", 20)

                // 先装 APK（若备份里包含），拿到当前 uid
                val apkItem = item(p, "apk")
                val tmp = File(cacheDir, "apk_${p.packageName}_$ts.tar")
                if (downloadToFile("$snapPath/apk.tar", tmp, apkItem)) {
                    apkItem.state = "PROCESSING"
                    val (rc, out) = suRunFull(
                        "rm -rf /data/local/tmp/yy_apk_restore && mkdir -p /data/local/tmp/yy_apk_restore && " +
                            tarPfx() + " -xf ${q(tmp.absolutePath)} -C /data/local/tmp/yy_apk_restore && " +
                            "find /data/local/tmp/yy_apk_restore -name '*.apk' > /data/local/tmp/yy_apk_list.txt && " +
                            "set -- $(cat /data/local/tmp/yy_apk_list.txt) && " +
                            "if [ $# -gt 1 ]; then pm install-multiple -r -g \"$@\"; else pm install -r -g \"$1\"; fi",
                        300,
                    )
                    tmp.delete()
                    if (rc != 0 || !out.contains("Success")) {
                        apkItem.state = "ERROR"; apkItem.log = out.take(200)
                        throw java.io.IOException("安装 APK 失败(rc=$rc)：${out.take(200)}")
                    }
                    apkItem.state = "DONE"
                } else {
                    apkItem.state = "SKIP"
                }

                val uid = suOut("stat -c %u /proc/1/root/data/user/0/${p.packageName}").trim().ifBlank { "0" }
                val internalCtx = "u:object_r:app_data_file:s0:c${(uid.toIntOrNull() ?: 10000) - 10000},c256,c512,c768"

                // 内部数据 / 设备数据 / 外部数据 / OBB
                val types = listOf(
                    Triple("user", "/proc/1/root/data/user/${p.userId}/${p.packageName}", "/proc/1/root/data/user/${p.userId}"),
                    Triple("user_de", "/proc/1/root/data/user_de/${p.userId}/${p.packageName}", "/proc/1/root/data/user_de/${p.userId}"),
                    Triple("data", "/storage/emulated/0/Android/data/${p.packageName}", "/storage/emulated/0/Android/data"),
                    Triple("obb", "/storage/emulated/0/Android/obb/${p.packageName}", "/storage/emulated/0/Android/obb"),
                )
                val shardsMeta = p.meta?.optJSONObject("shards")
                val typeSizes = p.meta?.optJSONObject("typeSizes")
                val extDataCtx = selinuxContext("/storage/emulated/0/Android/data/${p.packageName}")
                    .ifBlank { selinuxContext("/storage/emulated/0/Android/data") }.ifBlank { "u:object_r:fuse:s0" }
                val extObbCtx = selinuxContext("/storage/emulated/0/Android/obb/${p.packageName}")
                    .ifBlank { selinuxContext("/storage/emulated/0/Android/obb") }.ifBlank { "u:object_r:fuse:s0" }
                for ((type, target, parent) in types) {
                    val it = item(p, type)
                    // 清空旧数据之前先取一下原来正确的上下文（供 data/obb 等复用）；内部数据始终用当前应用 uid 对应的上下文。
                    val oldCtx = selinuxContext(target)
                    if (type == "user" || type == "user_de") {
                        // 目标目录先清空，避免旧数据残留
                        suOut("rm -rf ${q(target)}", 60)
                    }
                    val cnt = shardsMeta?.optInt(type, 1) ?: 1
                    val expect = typeSizes?.optLong(type, -1L) ?: -1L
                    val ok = restoreType(snapPath, type, parent, it, cacheDir, cnt, expect)
                    if (ok) {
                        it.state = "DONE"
                        val ctx = when (type) {
                            "user", "user_de" -> if (oldCtx.contains("app_data_file")) oldCtx else internalCtx
                            "data" -> extDataCtx
                            else -> extObbCtx
                        }
                        fixRestoreOwnership(target, uid, ctx)
                    } else {
                        it.state = "SKIP"
                    }
                }
                item(p, "media").state = "SKIP"
                p.state = "DONE"
            } catch (t: Throwable) {
                failed = true
                p.state = "ERROR"
                j.error = t.message ?: t.javaClass.simpleName
                Log.e(TAG, "restore ${p.packageName} failed", t)
            }
            if (failed) j.failureCount++ else j.successCount++
        }
        j.state = if (j.failureCount > 0) "error" else if (cancel) "canceled" else "done"
        j.stage = if (j.state == "done") "已完成" else if (j.state == "canceled") "已取消" else "失败"
    }

    private fun downloadToFile(rel: String, dst: File, it: BItem): Boolean {
        val c = dav("GET", endpoint.trimEnd('/') + "/" + rel)
        val code = c.responseCode
        if (code == 404) { c.disconnect(); return false }
        if (code !in 200..299) { c.disconnect(); throw java.io.IOException("下载失败 HTTP $code") }
        val total = c.contentLengthLong
        it.state = "DOWNLOADING"; it.progress = 0.0
        var got = 0L
        val t0 = System.nanoTime()
        c.inputStream.use { ins ->
            FileOutputStream(dst).use { out ->
                val buf = ByteArray(1 shl 20)
                while (true) {
                    if (cancel) throw java.io.InterruptedIOException("cancelled")
                    val n = ins.read(buf)
                    if (n < 0) break
                    out.write(buf, 0, n)
                    got += n; it.bytes = got
                    if (total > 0) it.progress = (got.toDouble() / total).coerceIn(0.0, 1.0)
                    val sec = (System.nanoTime() - t0) / 1e9
                    it.content = fmtBytes(got) + if (sec > 0.2) " · ${fmtBytes((got / sec).toLong())}/s" else ""
                }
            }
        }
        c.disconnect()
        return true
    }

    /** 从 WebDAV 下载 tar 并直接喂给 root 的 tar 解包进程；返回 false 表示备份里没有该项（404）。 */
    private fun restoreStream(rel: String, extractCmd: String, it: BItem): Boolean {
        val c = dav("GET", endpoint.trimEnd('/') + "/" + rel)
        val code = c.responseCode
        if (code == 404) { c.disconnect(); return false }
        if (code !in 200..299) { c.disconnect(); throw java.io.IOException("下载 $rel 失败 HTTP $code") }
        val total = c.contentLengthLong
        val proc = suStream(extractCmd)
        val (errT, errSb) = drainErr(proc)
        it.state = "DOWNLOADING"; it.progress = 0.0
        var got = 0L
        val t0 = System.nanoTime()
        try {
            c.inputStream.use { ins ->
                proc.outputStream.use { out ->
                    val buf = ByteArray(1 shl 20)
                    while (true) {
                        if (cancel) { proc.destroyForcibly(); throw java.io.InterruptedIOException("cancelled") }
                        val n = ins.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        got += n; it.bytes = got
                        if (total > 0) it.progress = (got.toDouble() / total).coerceIn(0.0, 0.99)
                        val sec = (System.nanoTime() - t0) / 1e9
                        it.content = fmtBytes(got) + if (sec > 0.2) " · ${fmtBytes((got / sec).toLong())}/s" else ""
                    }
                }
            }
            val rc = proc.waitFor()
            errT.join(500)
            c.disconnect()
            if (rc != 0) throw java.io.IOException("解包失败(rc=$rc)：${errSb.toString().trim().take(160)}")
            it.progress = 1.0; it.bytes = got; it.content = fmtBytes(got)
            return true
        } catch (t: Throwable) {
            proc.destroyForcibly()
            try { errT.join(400) } catch (_: Throwable) {}
            val detail = ("解包 $rel 失败：${t.javaClass.simpleName}: ${t.message}；tar: ${errSb.toString().trim().take(240)}")
            it.log = detail.take(300)
            if (it.state != "ERROR") it.state = "ERROR"
            try { c.disconnect() } catch (_: Throwable) {}
            throw java.io.IOException(detail)
        }
    }

    // ---------------- 备份列表（供直接查询；电脑端主要直接扫描本地仓库） ----------------
    /**
     * 下载归档到 App 缓存文件后，再让 root 的 tar 从文件解包。
     * （实测 toybox tar 在 App 的 root su 进程里从 stdin 管道读取会段错误，从文件读取正常。）
     */
    private fun restoreFile(rel: String, parent: String, it: BItem, cacheDir: File): Boolean {
        val f = File(cacheDir, "restore_${it.type}_${System.nanoTime()}.tar")
        if (!downloadToFile(rel, f, it)) {
            f.delete()
            return false
        }
        it.state = "PROCESSING"; it.content = "正在解包…"
        val (rc, out) = suRunFull(tarPfx() + " -xf ${q(f.absolutePath)} -C ${q(parent)}", 900)
        f.delete()
        if (rc != 0) {
            it.log = out.take(240)
            it.state = "ERROR"
            throw java.io.IOException("解包 ${it.type} 失败(rc=$rc)：${out.trim().take(180)}")
        }
        it.progress = 1.0
        it.content = fmtBytes(it.bytes)
        return true
    }

    /** 恢复一个数据类型：单分片直接下；多分片经 USB / WiFi 并发下载后顺序解包。 */
    private fun restoreType(snapPath: String, type: String, parent: String, it: BItem, cacheDir: File, count: Int, expectTotal: Long): Boolean {
        val eps = epList()
        val files = ArrayList<File>()
        if (count <= 1) {
            val f = File(cacheDir, "restore_${type}_${System.nanoTime()}.tar")
            if (!downloadOne("$snapPath/$type.tar", f, it, eps, 0, expectTotal)) { f.delete(); return false }
            files.add(f)
        } else {
            val agg = java.util.concurrent.atomic.AtomicLong(0)
            val stop = java.util.concurrent.atomic.AtomicBoolean(false)
            it.state = "DOWNLOADING"; it.progress = 0.0; it.bytes = 0; it.content = "0 B"
            val allFiles = (0 until count).map { idx -> File(cacheDir, "restore_${type}_${idx}_${System.nanoTime()}.tar") }
            val itemT0 = System.nanoTime()
            val queue = java.util.concurrent.ConcurrentLinkedQueue<Int>((0 until count).toList())
            val picker = ChannelPicker(eps, usbEndpoint)
            val err = java.util.concurrent.atomic.AtomicReference<Throwable?>(null)
            try {
                val workers = ArrayList<Thread>()
                for (w in 0 until minOf(count, 8).coerceAtLeast(1)) {
                    workers.add(Thread {
                        try {
                            while (true) {
                                if (cancel || stop.get()) break
                                val idx = queue.poll() ?: break
                                val pick = picker.pick(queue.size + 1)
                                try {
                                    val r = downloadRetry("$snapPath/$type.$idx.tar", allFiles[idx], it, eps, pick, agg, expectTotal, stop, itemT0)
                                    picker.done(pick, r.epIdx, r.bytes, r.elapsedNanos)
                                } catch (t: Throwable) {
                                    picker.release(pick)
                                    throw t
                                }
                            }
                        } catch (t: Throwable) {
                            if (err.compareAndSet(null, t)) stop.set(true)
                        }
                    }.apply { isDaemon = true; start() })
                }
                for (t in workers) t.join()
                val e = err.get()
                if (e != null) throw e
                if (cancel) throw java.io.InterruptedIOException("cancelled")
                files.addAll(allFiles)
            } catch (t: Throwable) {
                stop.set(true)
                allFiles.forEach { try { it.delete() } catch (_: Throwable) {} }
                it.state = if (cancel) "CANCELED" else "ERROR"
                it.log = (t.message ?: t.javaClass.simpleName).take(240)
                throw t
            }
        }
        try {
            it.state = "PROCESSING"; it.content = "正在解包…"
            for (file in files) {
                val (rc, out) = suRunFull(tarPfx() + " -xf " + q(file.absolutePath) + " -C " + q(parent), 1200)
                try { file.delete() } catch (_: Throwable) {}
                if (rc != 0) {
                    it.log = out.take(240)
                    it.state = "ERROR"
                    throw java.io.IOException("解包 ${it.type} 失败(rc=$rc)：${out.trim().take(180)}")
                }
            }
            it.progress = 1.0; it.state = "DONE"; it.content = fmtBytes(it.bytes)
            return true
        } finally {
            files.forEach { try { it.delete() } catch (_: Throwable) {} }
        }
    }

    /** 单文件下载（可从错误通道重试 / 无 WiFi 自动回退 USB）。返回 false 表示 404（备份里没有该项）。 */
    private fun downloadOne(rel: String, dst: File, it: BItem, eps: List<String>, idx: Int, expectTotal: Long): Boolean {
        var last: Throwable? = null
        val start = idx % eps.size
        for (attempt in eps.indices) {
            val ep = eps[(start + attempt) % eps.size]
            val c = try { dav("GET", epUrl(ep, rel)) } catch (t: Throwable) { last = t; continue }
            val code = try { c.responseCode } catch (t: Throwable) { c.disconnect(); last = t; continue }
            if (code == 404) { c.disconnect(); return false }
            if (code !in 200..299) { c.disconnect(); last = java.io.IOException("HTTP $code"); continue }
            val denom = if (expectTotal > 0) expectTotal else c.contentLengthLong
            it.state = "DOWNLOADING"; it.progress = 0.0; it.bytes = 0; it.content = "0 B"
            var got = 0L
            val t0 = System.nanoTime()
            try {
                c.inputStream.use { ins ->
                    FileOutputStream(dst).use { out ->
                        val buf = ByteArray(1 shl 20)
                        while (true) {
                            if (cancel) throw java.io.InterruptedIOException("cancelled")
                            val n = ins.read(buf)
                            if (n < 0) break
                            out.write(buf, 0, n)
                            got += n; it.bytes = got
                            if (denom > 0) it.progress = (got.toDouble() / denom).coerceIn(0.0, 0.99)
                            val sec = (System.nanoTime() - t0) / 1e9
                            it.content = fmtBytes(got) + if (sec > 0.2) " · ${fmtBytes((got / sec).toLong())}/s" else ""
                        }
                    }
                }
                Log.i(TAG, "downloaded $rel via $ep bytes=$got")
                return true
            } catch (t: Throwable) {
                if (cancel) throw t
                last = t
                try { dst.delete() } catch (_: Throwable) {}
                Log.w(TAG, "download $rel via $ep failed: ${t.message}; trying next channel")
            } finally {
                try { c.disconnect() } catch (_: Throwable) {}
            }
        }
        throw java.io.IOException("下载 $rel 失败：${last?.message ?: "未知错误"}")
    }

    /** 分片下载：从调度器选择的通道开始，失败自动换另一条通道重试；返回实际使用的通道与耗时供调度器学习。 */
    private fun downloadRetry(rel: String, dst: File, it: BItem, eps: List<String>, start: Int, agg: java.util.concurrent.atomic.AtomicLong, expectTotal: Long, stop: java.util.concurrent.atomic.AtomicBoolean, itemT0: Long): TransferOk {
        var last: Throwable? = null
        for (attempt in eps.indices) {
            val idx = (start + attempt) % eps.size
            val ep = eps[idx]
            val t0 = System.nanoTime()
            val c = try { dav("GET", epUrl(ep, rel)) } catch (t: Throwable) { last = t; continue }
            val code = try { c.responseCode } catch (t: Throwable) { c.disconnect(); last = t; continue }
            if (code !in 200..299) { c.disconnect(); last = java.io.IOException("HTTP $code"); continue }
            val denom = if (expectTotal > 0) expectTotal else c.contentLengthLong
            var gotThis = 0L
            try {
                c.inputStream.use { ins ->
                    FileOutputStream(dst).use { out ->
                        val buf = ByteArray(1 shl 20)
                        while (true) {
                            if (cancel || stop.get() || Thread.currentThread().isInterrupted) throw java.io.InterruptedIOException("cancelled")
                            val n = ins.read(buf)
                            if (n < 0) break
                            out.write(buf, 0, n)
                            gotThis += n
                            val a = agg.addAndGet(n.toLong())
                            it.bytes = a
                            if (denom > 0) it.progress = (a.toDouble() / denom).coerceIn(0.0, 0.99)
                            val sec = (System.nanoTime() - itemT0) / 1e9
                            it.content = fmtBytes(a) + if (sec > 0.2) " · ${fmtBytes((a / sec).toLong())}/s" else ""
                        }
                    }
                }
                if (dst.length() <= 0L) throw java.io.IOException("下载为空")
                val el = System.nanoTime() - t0
                Log.i(TAG, "shard downloaded $rel via $ep bytes=$gotThis ms=${el / 1_000_000}")
                return TransferOk(idx, gotThis, el)
            } catch (t: Throwable) {
                agg.addAndGet(-gotThis)
                if (cancel || stop.get() || t is java.io.InterruptedIOException) throw t
                last = t
                try { dst.delete() } catch (_: Throwable) {}
                Log.w(TAG, "download $rel via $ep failed: ${t.message}; trying next channel")
            } finally {
                try { c.disconnect() } catch (_: Throwable) {}
            }
        }
        throw java.io.IOException("下载 $rel 失败：${last?.message ?: "未知错误"}")
    }

    // ---------------- 备份/恢复历史（持久化在本机，最多保留 50 条） ----------------
    private val historyLock = Any()

    private fun historyJson(ctx: Context): JSONObject {
        synchronized(historyLock) {
            val prefs = ctx.getSharedPreferences("yy_backup_history", Context.MODE_PRIVATE)
            val arr = try { JSONArray(prefs.getString("items", "[]")) } catch (_: Throwable) { JSONArray() }
            return JSONObject().put("ok", true).put("items", arr)
        }
    }

    private fun recordHistory(ctx: Context, j: BJob) {
        if (j.recorded) return
        j.recorded = true
        synchronized(historyLock) {
            val prefs = ctx.getSharedPreferences("yy_backup_history", Context.MODE_PRIVATE)
            val items = try { JSONArray(prefs.getString("items", "[]")) } catch (_: Throwable) { JSONArray() }
            val rec = JSONObject().put("id", j.id).put("kind", j.kind).put("state", j.state).put("error", j.error)
                .put("startedAt", j.startedAt).put("finishedAt", System.currentTimeMillis())
            val pk = JSONArray()
            var total = 0L
            for (p in j.packages) {
                val po = JSONObject().put("packageName", p.packageName).put("label", p.label).put("state", p.state)
                for (it in p.items) total += it.bytes
                pk.put(po)
            }
            rec.put("packages", pk).put("totalBytes", total).put("totalCount", j.packages.size)
                .put("successCount", j.successCount).put("failureCount", j.failureCount)
            val out = JSONArray()
            out.put(rec)
            for (i in 0 until minOf(items.length(), 49)) out.put(items.get(i))
            prefs.edit().putString("items", out.toString()).apply()
        }
    }

    private fun snapshotsJson(): JSONObject {
        val groups = JSONArray()
        return JSONObject().put("ok", true).put("groups", groups)
    }

    private fun fetchMeta(pkg: String, ts: Long): JSONObject {
        val c = dav("GET", epUrl(endpoint, "$PREFIX/$pkg/$ts/meta.json"))
        try {
            if (c.responseCode !in 200..299) return JSONObject()
            val txt = c.inputStream.bufferedReader().use { it.readText() }
            return JSONObject(txt)
        } finally {
            c.disconnect()
        }
    }
}
