package com.fishsend.transfer

import com.fishsend.proto.*
import java.io.File
import java.io.RandomAccessFile
import java.net.ServerSocket
import java.net.Socket
import java.nio.ByteBuffer
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.min

class ReceiveOptions(
    var dir: String,
    var port: Int = Proto.DEFAULT_PORT,
    var deviceName: String = "android",
    var chunkSize: Int = Proto.DEFAULT_CHUNK,
    var maxInline: Long = Proto.DEFAULT_INLINE.toLong(),
    var onOffer: ((Manifest, String) -> Boolean)? = null,
    var onSessionDone: ((Manifest, Boolean, Int, Long, Long) -> Unit)? = null,
    var progress: ((SendStats) -> Unit)? = null,
) {
    fun fill() {
        if (chunkSize <= 0) chunkSize = Proto.DEFAULT_CHUNK
        if (maxInline <= 0) maxInline = Proto.DEFAULT_INLINE.toLong()
        if (deviceName.isEmpty()) deviceName = "android"
    }
}

private class RecvFile(val entry: FileEntry, val finalPath: String, val partPath: String, val metaPath: String) {
    val lock = Any()
    var raf: RandomAccessFile? = null
    var bitmap: ByteArray? = null
    var nChunks = 0
    var gotChunks = 0
    var chunksDone = false
    var hashGot = false
    var hashVal = 0L
    var finalized = false
    var failed = false
    var persistAt = 0
    // true 表示这个文件本次会话真正接收/写过；跳过已存在的文件保持 false，避免“不保留”时误删原文件。
    var touched = false
}

private class RecvSession(val idHex: String) {
    var man: Manifest? = null
    var dir: String = ""
    var flags = 0
    var chunk = Proto.DEFAULT_CHUNK
    var inline = Proto.DEFAULT_INLINE.toLong()
    var peerName = ""
    val files = HashMap<Long, RecvFile>()
    var expected = 0
    val recvBytes = AtomicLong(0)
    val usbBytes = AtomicLong(0)
    val wifiBytes = AtomicLong(0)
    val wifi24Bytes = AtomicLong(0)
    val wifi5Bytes = AtomicLong(0)
    val doneFiles = AtomicLong(0)
    val errCount = AtomicLong(0)
    val firstErr = AtomicReference<String?>(null)
    val start = System.nanoTime()
    val completeLatch = CountDownLatch(1)
    val doneLatch = CountDownLatch(1)
    val stopProgress = AtomicBoolean(false)
    val laneLock = Any()
    var lanes = 0
    // 每条 lane 的写函数与 socket：接收端用户点「停止接收」时要给发送端广播 T_ERROR 并立即断开，
    // 否则发送端会继续往已取消的会话写数据，只能等 45 秒停滞看门狗才发现。
    val laneWriters = ArrayList<(ByteArray) -> Unit>()
    val laneSockets = ArrayList<Socket>()

    // 最后一次收到任何帧的时刻，用来判断会话是否已经僵死。
    // 光靠 lanes == 0 不够：中间有转发/代理时（比如 adb forward），发送端进程被杀
    // 掉，设备侧 socket 也不会报错，lane 会一直挂着不退，续传就被挡成 busy。
    @Volatile var lastActive = System.currentTimeMillis()

    // 发送端主动取消（收到 T_CANCEL）或宽限期判死。compareAndSet 保证多 lane 只处理一次。
    val canceled = AtomicBoolean(false)

    fun touch() { lastActive = System.currentTimeMillis() }
    fun staleMs(): Long = System.currentTimeMillis() - lastActive
    fun isStale(): Boolean = staleMs() > 10_000L

    fun fail(msg: String) {
        firstErr.compareAndSet(null, msg)
        errCount.incrementAndGet()
    }
    fun checkComplete() {
        if (doneFiles.get() >= expected) completeLatch.countDown()
    }
    fun isComplete() = completeLatch.count == 0L
}

/** FS1 receiver. Mirrors Go core/transfer/receiver.go. Writes to a concrete directory. */
class Receiver(private val opts: ReceiveOptions) {
    private var server: ServerSocket? = null
    private val sessions = HashMap<String, RecvSession>()
    private val sessLock = Any()
    @Volatile var boundPort: Int = 0
        private set

    init { opts.fill() }

    fun listen() {
        val s = ServerSocket(opts.port)
        s.reuseAddress = true
        server = s
        boundPort = s.localPort
    }

    fun serve(cancelled: AtomicBoolean) {
        if (server == null) listen()
        val srv = server!!
        // shutdown hook
        Thread {
            while (!cancelled.get()) { try { Thread.sleep(100) } catch (_: InterruptedException) { break } }
            try { srv.close() } catch (_: Exception) {}
            synchronized(sessLock) {
                for (s in sessions.values) { persistAll(s); closeFiles(s) }
            }
        }.apply { isDaemon = true; start() }
        while (!cancelled.get()) {
            val c = try { srv.accept() } catch (e: Exception) {
                if (cancelled.get()) return else throw e
            }
            Thread { handleLane(c, cancelled) }.apply { isDaemon = true; start() }
        }
    }

    fun stop() { try { server?.close() } catch (_: Exception) {} }

    // 用户主动点「停止接收」：把当前所有会话按「取消」收尾。
    //
    // 和 stop() 的区别很关键：stop() 是关监听套接字（App 退出/换目录用），
    // 它不会动已经在传的会话，那些会话要等 socket 超时才慢慢烂掉。
    // 这里走 onCancel 同一条路径 —— 立刻落盘续传位图、关文件句柄、摘会话、
    // 推 canceled 给 UI，所以用户下次还能接着传，已收的部分不白费。
    fun abortAll(keep: Boolean = true) {
        val cur = synchronized(sessLock) { sessions.values.toList() }
        for (s in cur) {
            val writers: List<(ByteArray) -> Unit>
            val socks: List<Socket>
            synchronized(s.laneLock) {
                writers = s.laneWriters.toList()
                socks = s.laneSockets.toList()
            }
            val board = frame(Proto.T_ERROR, errPayload(7, "receiver stopped"))
            for (w in writers) {
                try { w(board) } catch (_: Exception) {}
            }
            try { onCancel(s) } catch (_: Exception) {}
            for (sock in socks) {
                try { sock.close() } catch (_: Exception) {}
            }
            if (!keep) {
                val files = synchronized(s.laneLock) { s.files.values.toList() }
                for (f in files) {
                    if (!f.touched) continue
                    try { java.io.File(f.finalPath).delete() } catch (_: Exception) {}
                    try { java.io.File(f.partPath).delete() } catch (_: Exception) {}
                    try { java.io.File(f.metaPath).delete() } catch (_: Exception) {}
                }
            }
        }
    }

    private fun handleLane(c: Socket, cancelled: AtomicBoolean) {
        try {
            c.tcpNoDelay = true
            c.sendBufferSize = Proto.SOCK_BUF
            c.receiveBufferSize = Proto.SOCK_BUF
            c.soTimeout = 15_000
            // 关键热路径：原始 SocketInputStream 每帧要发 2 次 read() syscall，
            // 2 万小文件 = 4 万次系统调用。BufferedInputStream 把连续小帧合并成少量大读；
            // 而 len >= 缓冲区的大读（大文件块）会直接透传给底层流，不多一次拷贝。
            val inp = java.io.BufferedInputStream(c.getInputStream(), 256 * 1024)
            val hb = ByteArray(Proto.HANDSHAKE_SIZE)
            readFully(inp, hb, 0, hb.size)
            val nameLen = hb.leU16(30)
            if (nameLen < 0 || nameLen > 256) return
            val full = ByteArray(Proto.HANDSHAKE_SIZE + nameLen)
            System.arraycopy(hb, 0, full, 0, hb.size)
            if (nameLen > 0) readFully(inp, full, Proto.HANDSHAKE_SIZE, nameLen)
            val hs = Handshake.parse(full)
            c.soTimeout = 0
            val idHex = hex(hs.sessionId)

            var s: RecvSession?
            synchronized(sessLock) {
                s = sessions[idHex]
                if (s == null) {
                    // 可以丢的旧会话：已完成的，或者一条 lane 都不剩的（发送端崩了/
                    // 网断了）。续传进度存在磁盘 .part.json 上，丢掉内存会话不会损失
                    // 任何进度；留着反倒会把刚重连的续传者挡成 busy。
                    val it = sessions.entries.iterator()
                    while (it.hasNext()) {
                        val old = it.next().value
                        val dead = synchronized(old.laneLock) { old.lanes == 0 }
                        if (old.isComplete() || dead || old.isStale()) {
                            if (old.isComplete()) closeFiles(old)
                            it.remove()
                        }
                    }
                    if (sessions.size >= 1) {
                        val ack = LaneAck(Proto.ACK_BUSY, 0, opts.chunkSize.toLong(), opts.maxInline, 0)
                        c.getOutputStream().write(ack.marshal()); c.getOutputStream().flush()
                        return
                    }
                    val ns = RecvSession(idHex)
                    ns.flags = hs.flags and (Proto.FLAG_CRC or Proto.FLAG_XXHASH or Proto.FLAG_RESUME or
                        Proto.FLAG_KEEP_MTIME or Proto.FLAG_PROGRESS)
                    ns.chunk = opts.chunkSize
                    ns.inline = opts.maxInline
                    ns.peerName = hs.name
                    sessions[idHex] = ns
                    s = ns
                    if (opts.progress != null) Thread { progressLoop(ns) }.apply { isDaemon = true; start() }
                }
            }
            val sess = s!!
            synchronized(sess.laneLock) { sess.lanes++ }

            val ack = LaneAck(Proto.ACK_OK, sess.flags, sess.chunk.toLong(), sess.inline, hs.laneCount.toLong())
            c.getOutputStream().write(ack.marshal()); c.getOutputStream().flush()

            val out = c.getOutputStream()
            val wlock = Any()
            fun write(b: ByteArray) { synchronized(wlock) { out.write(b); out.flush() } }
            synchronized(sess.laneLock) {
                sess.laneWriters.add { b -> write(b) }
                sess.laneSockets.add(c)
            }
            fun sendErr(code: Int, msg: String) { try { write(frame(Proto.T_ERROR, errPayload(code, msg))) } catch (_: Exception) {} }
            fun sendFileErr(fid: Long, code: Int, msg: String) { try { write(frame(Proto.T_FILE_ERR, fileErrPayload(fid, code, msg))) } catch (_: Exception) {} }
            // 来源地址是本机回环 = 走 adb 隧道（USB），否则是 WiFi。
            val isUSB = isUsbHost(c.inetAddress?.hostAddress ?: "")
            val band = if (isUSB) "usb" else wifiBandForLocal(c.localAddress?.hostAddress)

            val fr = FrameReader(inp)
            while (!cancelled.get()) {
                if (!fr.next()) break
                sess.touch()
                when (fr.typ) {
                    Proto.T_MANIFEST -> onManifest(sess, fr.buf, fr.len, ::write, ::sendErr)
                    Proto.T_FILE_DATA -> onFileData(sess, fr.buf, fr.len, ::sendFileErr, band)
                    Proto.T_FILE_HASH -> if (fr.len >= 16) onFileHash(sess, fr.buf.leU64(0), fr.buf.leU64(8), ::sendFileErr)
                    Proto.T_SESSION_DONE -> onSessionDone(sess, ::write)
                    Proto.T_CANCEL -> {
                        onCancel(sess)
                        break
                    }
                    Proto.T_PING -> write(frame(Proto.T_PONG, ByteArray(0)))
                }
            }
            // lane drop bookkeeping
            val n: Int
            synchronized(sess.laneLock) { sess.lanes--; n = sess.lanes }
            if (n == 0) {
                persistAll(sess); closeFiles(sess)
                if (sess.isComplete()) {
                    synchronized(sessLock) { sessions.remove(sess.idHex) }
                } else {
                    Thread {
                        // 2 秒（原 30 秒）：发送端取消的看门狗会广播 T_CANCEL 后立刻关
                        // socket，FIN 到达走的就是这个等待；等 30 秒界面才变太久。
                        // 续传位图在 persistAll 已落盘，缩短不影响续传。
                        try { Thread.sleep(2_000) } catch (_: InterruptedException) {}
                        val dead = synchronized(sess.laneLock) { sess.lanes == 0 }
                        if (dead && synchronized(sessLock) { sessions[sess.idHex] } === sess) {
                            synchronized(sessLock) { sessions.remove(sess.idHex) }
                            // 宽限期到还没完成、也没收到 T_CANCEL（硬断线/进程被杀）：
                            // 同样按取消收尾，通知 UI 别再挂着「接收中」。
                            onCancel(sess)
                        }
                    }.apply { isDaemon = true; start() }
                }
            }
        } catch (e: Exception) {
            // lane read error; session cleanup handled by lane-drop path if reached
        } finally {
            try { c.close() } catch (_: Exception) {}
        }
    }

    private fun onManifest(s: RecvSession, buf: ByteArray, len: Int, write: (ByteArray) -> Unit, sendErr: (Int, String) -> Unit) {
        val man = try { Manifest.fromJsonBytes(buf, len) } catch (e: Exception) { sendErr(1, "bad manifest"); return }
        synchronized(s.laneLock) {
            s.man = man
            val root = sanitizeName(man.rootName)
            s.dir = if (root.isEmpty()) opts.dir else File(opts.dir, root).path
        }
        val accepted = opts.onOffer?.invoke(man, s.peerName) ?: true
        if (!accepted) {
            val ack = ManifestAck(false, "declined by user", 0, 0, emptyList(), emptyList())
            write(frame(Proto.T_MANIFEST_ACK, ack.toJsonBytes())); return
        }
        if (!File(s.dir).mkdirs() && !File(s.dir).isDirectory) { sendErr(2, "mkdir failed"); return }
        val done = ArrayList<Long>()
        val partial = ArrayList<PartialFile>()
        synchronized(s.laneLock) {
            val madeDirs = HashSet<String>()
            for (e in man.files) {
                if (!safeRel(e.path)) { sendErr(3, "unsafe path: ${e.path}"); return }
                val final = File(s.dir, e.path.replace('/', File.separatorChar)).path
                if (e.dir) { File(final).mkdirs(); continue }
                s.expected++
                val dirKey = final.substringBeforeLast(File.separatorChar, "")
                if (madeDirs.add(dirKey)) File(dirKey).mkdirs()
                val f = RecvFile(e, final, "$final.part", "$final.part.json")
                s.files[e.id] = f
                val ff = File(final)
                // 小文件（内联）极速模式不落 mtime，只能按大小跳过；大文件在 tryFinalize
                // 里总是写入源 mtime，所以大文件（APK 等）无论极速模式与否都要求大小+mtime
                // 一致才跳过 —— 防止重打包后同大小的新 APK 被旧文件顶替。
                val keepMTime = s.flags and Proto.FLAG_KEEP_MTIME != 0
                val mtimeOk = if (e.size <= s.inline) (!keepMTime || ff.lastModified() / 1000 == e.mtime)
                              else (ff.lastModified() / 1000 == e.mtime)
                val sameEnough = ff.exists() && ff.length() == e.size && mtimeOk
                if (sameEnough) {
                    done.add(e.id); f.finalized = true; s.doneFiles.incrementAndGet()
                    File(f.partPath).delete(); File(f.metaPath).delete(); continue
                }
                f.touched = true
                if (e.size > s.inline && s.flags and Proto.FLAG_RESUME != 0) {
                    val mf = File(f.metaPath)
                    if (mf.exists()) {
                        try {
                            val o = org.json.JSONObject(mf.readText())
                            if (o.getLong("size") == e.size && o.getLong("mtime") == e.mtime && o.getInt("chunkSize") == s.chunk) {
                                val bm = android.util.Base64.decode(o.getString("bitmap"), android.util.Base64.NO_WRAP)
                                f.bitmap = bm
                                f.nChunks = ((e.size + s.chunk - 1) / s.chunk).toInt()
                                f.gotChunks = countBits(bm)
                                f.persistAt = (f.gotChunks / 128 + 1) * 128
                                if (f.gotChunks >= f.nChunks) f.chunksDone = true
                                partial.add(PartialFile(e.id, bm))
                                tryFinalize(s, f) { fid, code, msg -> }
                                continue
                            }
                        } catch (_: Exception) {}
                    }
                }
            }
        }
        val ack = ManifestAck(true, "", s.chunk.toLong(), s.inline, done, partial)
        write(frame(Proto.T_MANIFEST_ACK, ack.toJsonBytes()))
        s.checkComplete()
    }

    private fun onFileData(s: RecvSession, buf: ByteArray, len: Int, sendFileErr: (Long, Int, String) -> Unit, band: String) {
        if (len < Proto.FILE_DATA_HDR) return
        val h = parseFileDataHdr(buf, 0)
        val dataOff = Proto.FILE_DATA_HDR
        val dataLen = len - dataOff
        if (h.dataLen != dataLen) { sendFileErr(h.fileId, 4, "data length mismatch"); s.fail("length mismatch file ${h.fileId}"); return }
        val f = synchronized(s.laneLock) { s.files[h.fileId] } ?: run { sendFileErr(h.fileId, 5, "unknown file id"); return }
        if (s.flags and Proto.FLAG_CRC != 0 && Crc32c.compute(buf, dataOff, dataLen) != h.crc) {
            sendFileErr(h.fileId, 6, "crc mismatch"); s.fail("crc mismatch file ${h.fileId} off ${h.offset}"); return
        }
        if (h.offset == 0L && h.dflags and Proto.D_LAST != 0 && f.entry.size <= s.inline) {
            try {
                // 热路径：直接写 buf 的切片，避免每文件 copyOfRange 分配（2万小文件=2万次分配）。
                // 注意：曾试过在 fos.fd 上用反射调 Os.futimens 省掉一次 open，实测反而从 58.6 掉到 53 MB/s
                //（反射查找本身比 setLastModified 的一次 open 更贵），已回滚，不要重试。
                java.io.FileOutputStream(f.finalPath).use { fos ->
                    fos.write(buf, dataOff, dataLen)
                }
                if (s.flags and Proto.FLAG_KEEP_MTIME != 0) {
                    File(f.finalPath).setLastModified(f.entry.mtime * 1000)
                }
            } catch (e: Exception) { sendFileErr(h.fileId, 7, e.message ?: "write"); s.fail(e.message ?: "write"); return }
            s.recvBytes.addAndGet(dataLen.toLong())
            addBandBytes(band, dataLen.toLong(), s.usbBytes, s.wifiBytes, s.wifi24Bytes, s.wifi5Bytes)
            synchronized(f.lock) { f.finalized = true }
            s.doneFiles.incrementAndGet(); s.checkComplete(); return
        }
        // large chunk
        val raf: RandomAccessFile
        synchronized(f.lock) {
            if (f.failed || f.finalized) return
            if (f.raf == null) {
                try {
                    f.raf = RandomAccessFile(f.partPath, "rw")
                } catch (e: Exception) {
                    f.failed = true; sendFileErr(h.fileId, 8, e.message ?: "open"); s.fail(e.message ?: "open"); return
                }
                if (f.nChunks == 0) {
                    f.nChunks = ((f.entry.size + s.chunk - 1) / s.chunk).toInt()
                    f.bitmap = ByteArray((f.nChunks + 7) / 8)
                    f.persistAt = 128
                }
            }
            raf = f.raf!!
        }
        try {
            // 必须用带 position 的 FileChannel.write，不能用 raf.seek + raf.write：
            // 后者共用同一个文件指针，"seek 后 write"不是原子操作，多条 lane 并发
            // 时 A 的 seek 会被 B 的 seek 顶掉，A 的数据就写到了 B 的偏移上 ——
            // 表现为文件大小/内容错乱（曾用全字节填充的测试文件掩盖了这个 bug，
            // 换成随机内容才暴露）。FileChannel 的位置写自带偏移，无共享状态，
            // 并发安全，语义等同 Go 侧的 WriteAt。
            val bb = ByteBuffer.wrap(buf, dataOff, dataLen)
            var pos = h.offset
            while (bb.hasRemaining()) {
                val n = raf.channel.write(bb, pos)
                if (n <= 0) throw java.io.IOException("short write at $pos")
                pos += n
            }
        } catch (e: Exception) { sendFileErr(h.fileId, 9, e.message ?: "writeAt"); s.fail(e.message ?: "writeAt"); return }
        s.recvBytes.addAndGet(dataLen.toLong())
        addBandBytes(band, dataLen.toLong(), s.usbBytes, s.wifiBytes, s.wifi24Bytes, s.wifi5Bytes)
        val ci = (h.offset / s.chunk).toInt()
        synchronized(f.lock) {
            val bm = f.bitmap!!
            if (ci / 8 < bm.size && (bm[ci / 8].toInt() and (1 shl (ci % 8))) == 0) {
                bm[ci / 8] = (bm[ci / 8].toInt() or (1 shl (ci % 8))).toByte()
                f.gotChunks++
                if (f.gotChunks >= f.nChunks) f.chunksDone = true
                if (f.gotChunks >= f.persistAt) {
                    f.persistAt += 128
                    persistMeta(s, f)
                }
            }
        }
        tryFinalize(s, f, sendFileErr)
    }

    private fun onFileHash(s: RecvSession, fileId: Long, hash: Long, sendFileErr: (Long, Int, String) -> Unit) {
        val f = synchronized(s.laneLock) { s.files[fileId] } ?: return
        synchronized(f.lock) { f.hashGot = true; f.hashVal = hash }
        tryFinalize(s, f, sendFileErr)
    }

    private fun tryFinalize(s: RecvSession, f: RecvFile, sendFileErr: (Long, Int, String) -> Unit) {
        synchronized(f.lock) {
            if (f.finalized || f.failed || !f.chunksDone) return
            if (s.flags and Proto.FLAG_XXHASH != 0 && !f.hashGot) return
        }
        if (s.flags and Proto.FLAG_XXHASH != 0) {
            val want: Long
            synchronized(f.lock) { want = f.hashVal }
            val got = try { hashPart(f.partPath) } catch (e: Exception) {
                synchronized(f.lock) { f.failed = true }
                sendFileErr(f.entry.id, 10, "hash read: ${e.message}"); s.fail(e.message ?: "hash"); return
            }
            if (got != want) {
                synchronized(f.lock) { f.failed = true }
                sendFileErr(f.entry.id, 11, "xxhash mismatch"); s.fail("xxhash mismatch file ${f.entry.id}"); return
            }
        }
        synchronized(f.lock) {
            if (f.finalized || f.failed) return
            try { f.raf?.close() } catch (_: Exception) {}
            f.raf = null
            val ok = File(f.partPath).renameTo(File(f.finalPath))
            if (!ok) { f.failed = true; sendFileErr(f.entry.id, 12, "rename failed"); s.fail("rename failed"); return }
            File(f.metaPath).delete()
            // 大文件总是写入源 mtime（每个大文件一次 syscall，几乎无开销），供重发精确判重。
            File(f.finalPath).setLastModified(f.entry.mtime * 1000)
            f.finalized = true
        }
        s.doneFiles.incrementAndGet(); s.checkComplete()
    }

    // 发送端主动取消：立刻落盘续传位图、关句柄、摘会话、推 canceled 进度给 UI。
    // 不做的话接收端要等 socket 超时才反应过来，界面一直挂着「接收中」。
    private fun onCancel(s: RecvSession) {
        if (s.canceled.compareAndSet(false, true)) {
            persistAll(s)
            closeFiles(s)
            synchronized(sessLock) {
                val cur = sessions[s.idHex]
                if (cur === s) sessions.remove(s.idHex)
            }
            s.stopProgress.set(true)
            val man = synchronized(s.laneLock) { s.man }
            val elapsedMs = (System.nanoTime() - s.start) / 1_000_000
            opts.progress?.invoke(SendStats("canceled", man?.totalSize ?: 0, s.recvBytes.get(), man?.fileCount ?: 0, s.doneFiles.get().toInt(), 0.0, elapsedMs, s.peerName))
        }
    }

    private fun onSessionDone(s: RecvSession, write: (ByteArray) -> Unit) {
        s.doneLatch.countDown()
        s.completeLatch.await(300, TimeUnit.SECONDS)
        val ok = s.errCount.get() == 0L && s.doneFiles.get() >= s.expected
        val elapsedMs = (System.nanoTime() - s.start) / 1_000_000
        val cur = synchronized(s.laneLock) { s.man }
        // 只发单个文件时对端 WalkPaths 给不出 rootName，manifest 里是空串。
        // 用文件自己的名字顶上，历史记录才不会退化成设备名。
        val man = if (cur != null && cur.rootName.isNotBlank()) cur else {
            val picked = cur?.files?.firstOrNull { !it.dir }?.path?.substringAfterLast('/')
            if (!picked.isNullOrBlank()) {
                Manifest(cur?.session ?: "", picked, cur?.files ?: emptyList(),
                    cur?.totalSize ?: 0, cur?.fileCount ?: 0)
            } else cur
        }
        val reason = if (!ok) (s.firstErr.get() ?: "incomplete") else ""
        val ack = SessionAck(ok, s.doneFiles.get().toInt(), s.recvBytes.get(), s.errCount.get().toInt(), elapsedMs, reason)
        write(frame(Proto.T_SESSION_ACK, ack.toJsonBytes()))
        opts.onSessionDone?.invoke(man ?: Manifest("", "", emptyList(), 0, 0), ok, ack.files, ack.bytes, elapsedMs)
        opts.progress?.invoke(SendStats("done", man?.totalSize ?: 0, s.recvBytes.get(), man?.fileCount ?: 0, s.doneFiles.get().toInt(), 0.0, elapsedMs, s.peerName))
        s.stopProgress.set(true)
    }

    private fun progressLoop(s: RecvSession) {
        // 约 1 秒滑动窗口，消除按大块计数造成的「111 MB/s → 0」锯齿。
        val totalWin = RateWindow()
        val usbWin = RateWindow()
        val wifiWin = RateWindow()
        val win24 = RateWindow()
        val win5 = RateWindow()
        while (!s.stopProgress.get()) {
            try { Thread.sleep(150) } catch (_: InterruptedException) { return }
            // sleep 之后再查一次：取消/完成正好发生在睡眠期间时，这条 receiving
            // 会晚于 canceled/done 推给 UI，把状态卡又打回「正在接收」。
            if (s.stopProgress.get()) return
            val now = System.nanoTime()
            val rb = s.recvBytes.get()
            val ub = s.usbBytes.get()
            val wb = s.wifiBytes.get()
            val b24 = s.wifi24Bytes.get()
            val b5 = s.wifi5Bytes.get()
            val speed = totalWin.rate(now, rb)
            val usbSpeed = usbWin.rate(now, ub)
            val wifiSpeed = wifiWin.rate(now, wb)
            val speed24 = win24.rate(now, b24)
            val speed5 = win5.rate(now, b5)
            val man = synchronized(s.laneLock) { s.man }
            // invoke 之前再确认一次：onCancel/onSessionDone 可能刚刚推完终态，
            // 这条迟到的 receiving 会把「已中断」覆盖回「正在接收」。
            if (s.stopProgress.get()) return
            if (s.flags and Proto.FLAG_PROGRESS != 0) {
                sendProgress(s, rb, s.doneFiles.get(), ub, b24, b5)
            }
            opts.progress?.invoke(SendStats("receiving", man?.totalSize ?: 0, rb, man?.fileCount ?: 0, s.doneFiles.get().toInt(), speed, (now - s.start) / 1_000_000, s.peerName, usbSpeed, wifiSpeed, speed24, speed5))
        }
    }

    /** 把接收端真实累计进度回传给发送端（仅当发送端声明了 FLAG_PROGRESS）。 */
    private fun sendProgress(s: RecvSession, total: Long, done: Long, usb: Long, b24: Long, b5: Long) {
        val bb = ByteBuffer.allocate(40).order(java.nio.ByteOrder.LITTLE_ENDIAN)
        bb.putLong(total); bb.putLong(done); bb.putLong(usb); bb.putLong(b24); bb.putLong(b5)
        val fr = frame(Proto.T_PROGRESS, bb.array())
        val writers = synchronized(s.laneLock) { s.laneWriters.toList() }
        for (w in writers) {
            try { w(fr); return } catch (_: Exception) {}
        }
    }

    private fun persistMeta(s: RecvSession, f: RecvFile) {
        try {
            val o = org.json.JSONObject()
            o.put("size", f.entry.size); o.put("mtime", f.entry.mtime); o.put("chunkSize", s.chunk)
            o.put("bitmap", android.util.Base64.encodeToString(f.bitmap, android.util.Base64.NO_WRAP))
            File(f.metaPath).writeText(o.toString())
        } catch (_: Exception) {}
    }

    private fun persistAll(s: RecvSession) {
        val files = synchronized(s.laneLock) { ArrayList(s.files.values) }
        for (f in files) synchronized(f.lock) {
            if (!f.finalized && !f.failed && f.bitmap != null && f.entry.size > s.inline) persistMeta(s, f)
        }
    }

    private fun closeFiles(s: RecvSession) {
        val files = synchronized(s.laneLock) { ArrayList(s.files.values) }
        for (f in files) synchronized(f.lock) {
            try { f.raf?.close() } catch (_: Exception) {}
            f.raf = null
        }
    }

    private fun hashPart(path: String): Long {
        val raf = RandomAccessFile(path, "r")
        try {
            val h = XXHash64()
            val buf = ByteArray(1 shl 20)
            while (true) {
                val n = raf.read(buf)
                if (n < 0) break
                h.update(buf, 0, n)
            }
            return h.digest()
        } finally { try { raf.close() } catch (_: Exception) {} }
    }
}

internal fun safeRel(p: String): Boolean {
    if (p.isEmpty() || p.startsWith("/") || p.startsWith("\\")) return false
    if (p.contains("..")) return false
    if (p.contains(":")) return false
    return true
}

internal fun sanitizeName(name: String): String {
    val bad = "\\/:*?\"<>|"
    val sb = StringBuilder()
    for (ch in name) sb.append(if (bad.contains(ch)) '_' else ch)
    return sb.toString().trim()
}
