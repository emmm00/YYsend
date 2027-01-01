package com.fishsend.transfer

import android.util.Log
import com.fishsend.proto.*
import java.io.EOFException
import java.net.InetSocketAddress
import java.net.Socket
import java.nio.ByteBuffer
import java.nio.channels.FileChannel
import java.util.concurrent.CountDownLatch
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.min

/** A file to send. [openChannel] must return a readable, seekable channel; caller closes it. */
class SendItem(
    val relPath: String,
    val size: Long,
    val mtime: Long,
    val isDir: Boolean,
    // 这个文件最后一块写完之后调一次（每文件恰好一次，无论多少 lane 参与）。
    // 给「root 复制到 staging 再发」用：发完立刻删掉副本，
    // 否则传 34GB 的 Android/data 目录就要先占满 34GB 的 staging。
    // 注意：必须排在 openChannel 之前 —— Kotlin 的尾随 lambda 绑定最后一个参数，
    // 放最后会让所有 `SendItem(...) { ... }` 调用点静默变成给 onDone 传值。
    val onDone: (() -> Unit)? = null,
    // 发送前体检是否要 openChannel 验证。root 树文件的 size 由 root stat 给出、
    // 权威可信，而且 openChannel 会触发整份 cp 到 staging —— 体检逐个 open
    // 等于发送前先把整个目录 cp 一遍（34GB 目录卡在 0KB/s 的根因）。
    // 这类文件设 false：跳过体检，真正发送时再按需懒复制。
    // 位置很讲究：必须排在 openChannel 之前，且 openChannel 给默认值 ——
    // Kotlin 尾随 lambda 绑定最后一个参数，这样 `SendItem(...) { ... }` 仍绑到 openChannel。
    val precheck: Boolean = true,
    val openChannel: () -> FileChannel = { throw IllegalStateException("openChannel 未设置") },
)

class SenderOptions(
    var lanes: Int = 4,
    var chunkSize: Int = Proto.DEFAULT_CHUNK,
    var maxInline: Long = Proto.DEFAULT_INLINE.toLong(),
    var strictHash: Boolean = false,
    // noMTime = true 时告诉接收端别保留修改时间：省掉每文件一次 utimes 系统调用，
    // 2 万小文件实测能省 0.7~1.6 秒。默认保留，行为符合直觉。
    var noMTime: Boolean = false,
    // noCRC = true 时不置 FLAG_CRC，接收端跳过逐块 CRC32C 校验。
    // Android 侧 CRC32C 是纯软件实现，对端（PC）同样要逐块算一遍；
    // 追求极限速度时关掉，TCP 本身有校验和。
    var noCRC: Boolean = false,
    var deviceName: String = "android",
    var timeoutMs: Long = 10_000,
) {
    fun fill() {
        if (lanes <= 0) lanes = 4
        if (lanes > 16) lanes = 16
        if (chunkSize <= 0) chunkSize = Proto.DEFAULT_CHUNK
        if (maxInline <= 0) maxInline = Proto.DEFAULT_INLINE.toLong()
        if (timeoutMs <= 0) timeoutMs = 10_000
        if (deviceName.isEmpty()) deviceName = "android"
    }
}

class SendStats(
    val phase: String,
    val totalBytes: Long,
    val sentBytes: Long,
    val totalFiles: Int,
    val doneFiles: Int,
    val speedBps: Double,
    val elapsedMs: Long,
    val peer: String,
    /** 按链路类型拆分的瞬时速度：回环（adb 隧道）算 USB，其余算 WiFi。 */
    val usbSpeedBps: Double = 0.0,
    val wifiSpeedBps: Double = 0.0,
    /** WiFi 总速度再按 2.4G / 5G 频段拆开。 */
    val wifi24SpeedBps: Double = 0.0,
    val wifi5SpeedBps: Double = 0.0,
)

class SendResult(
    val files: Int,
    val bytes: Long,
    // 本次真正发出去的字节。续传时远小于 bytes，
    // 用它算速度才不会出现「剩 1GB 传完报 288MB/s」这种虚高数字。
    val wireBytes: Long,
    val elapsedNs: Long,
    val avgMBps: Double,
    val skipped: Int,
)

private class BatchFile(val item: SendItem, val id: Long)

private sealed class Task {
    class Batch(val files: List<BatchFile>) : Task()
    class Chunk(val item: SendItem, val fileIdx: Int, val offset: Long, val length: Int, val last: Boolean) : Task()
    object End : Task()
}

/**
 * 预读线程产出的一块。要么是一个大文件 chunk（[length] 是含帧头的总长），
 * 要么是一批小文件打成的整包（[batchFiles] > 0）。[end] 表示流结束。
 */
private class Prefetch(
    val data: ByteArray,
    val length: Int,
    val crc: Int = 0,
    val dflags: Int = 0,
    val fileIdx: Int = -1,
    val offset: Long = 0L,
    val chunkLen: Int = 0,
    val batchBytes: Long = 0L,
    val batchFiles: Int = 0,
    // 批里每个文件，用来在写完之后逐个调 onDone（发完删 staging 副本）
    val batchItems: List<SendItem>? = null,
    val end: Boolean = false,
)

private val END_PREFETCH = Prefetch(ByteArray(0), 0, end = true)

/** 小于这个大小不值得拆流；含义见 planLaneEndpoints。 */
private const val USB_SPLIT_MIN_BYTES = 16L * 1024 * 1024
// 端点可达性探测的连接超时。只用来看「这条路通不通」，不传数据，
// 给 1.5 秒足够：同网段正常是毫秒级，校园网客户端隔离是立刻 No route to host。
private const val PROBE_TIMEOUT_MS = 1500

/**
 * USB 端点就是本机回环：PC 端 `adb forward` 给 127.0.0.1:&lt;port&gt;，
 * 设备端 `adb reverse` 出来的也是 127.0.0.1:&lt;port&gt;。
 * 其余（10.x / 192.168.x / 172.x）都是走空口的 WiFi 端点。
 */
internal fun isUsbHost(host: String): Boolean =
    host == "127.0.0.1" || host == "localhost" || host == "::1" || host == "[::1]"

private fun isUsbEndpoint(ep: Pair<String, Int>): Boolean = isUsbHost(ep.first)

/**
 * 给每条 lane 分配一个端点下标。
 *
 * 默认平均摊（lane i → endpoints[i % n]）。但当端点里同时有 USB 和 WiFi 时，
 * 平均分并不划算：USB 2 lane 约 248MB/s、4 lane 约 295MB/s，需要足够 lane
 * 才能吃满；而 5G WiFi 单 lane 就能到 95MB/s 以上，1~2 条已经能跑满，
 * 分到 4 条以上反而会和 USB 抢接收端/CPU，整体变慢。
 * 本地限速代理实测（WiFi 100MB/s + USB 300MB/s）：8 lane 时 6 USB+2 WiFi
 * 约 392MB/s，旧的 4+4 分配只有约 337MB/s。
 * 规则与 Go 端 planLaneTargets 保持一致：4 lane 给 1 条 WiFi+3 条 USB，
 * 6 lane 以上给 2 条 WiFi，其余全给 USB。
 */
private fun planLaneEndpoints(
    endpoints: List<Pair<String, Int>>, lanes: Int, totalSize: Long,
): IntArray {
    val plan = IntArray(lanes) { it % endpoints.size }
    if (endpoints.size < 2 || lanes < 4 || totalSize < USB_SPLIT_MIN_BYTES) return plan
    val usbIdx = endpoints.indices.filter { isUsbEndpoint(endpoints[it]) }
    // 全是 USB 或全不是 USB 时加权没有意义，保持平均摊。
    if (usbIdx.isEmpty() || usbIdx.size == endpoints.size) return plan
    val others = endpoints.indices.filter { !isUsbEndpoint(endpoints[it]) }
    // 内嵌 C-to-C 主机按检测到的 USB 链路速率自适应分 lane：
    //   USB2.0（480）→ 2 条起（8 通道=2 USB+6 WiFi，实测最快）；
    //   USB3.0（5000）→ 对半分；USB3.1/3.2 继续多给 USB。
    // 读不到速率（0，常见于无 root）按 USB2.0 保守处理；可选 WiFi 端点多时先保证每个端点 1 条。
    val embeddedUsb = com.fishsend.adb.UsbAdbHost.connected
    val sp = com.fishsend.adb.UsbAdbHost.usbSpeedMbps
    var usbLanes = when {
        !embeddedUsb -> lanes / 2
        sp >= 20000 -> (lanes * 3) / 4
        sp >= 10000 -> (lanes * 5) / 8
        sp >= 5000 -> lanes / 2
        else -> maxOf(2, lanes / 4)
    }
    usbLanes = usbLanes.coerceIn(1, lanes - 1)
    var wifiLanes = lanes - usbLanes
    // 多个 WiFi 端点（双频）时每个端点至少 1 条，别让某个端点饿死。
    if (others.size > wifiLanes) wifiLanes = others.size
    if (wifiLanes > lanes - 1) wifiLanes = lanes - 1
    usbLanes = lanes - wifiLanes
    if (usbLanes < 1) return plan
    // USB 端点轮流铺满前 usbLanes 条，其余给 WiFi 端点。
    for (i in 0 until usbLanes) plan[i] = usbIdx[i % usbIdx.size]
    for (i in usbLanes until lanes) plan[i] = others[(i - usbLanes) % others.size]
    return plan
}

private class Lane(val socket: Socket, val index: Int, val isUSB: Boolean, val band: String = "usb") {
    val out = socket.getOutputStream()
    val inp = socket.getInputStream()
    val tasks = LinkedBlockingQueue<Task>(16)
    // 预读流水线：读线程把「已读好、CRC 也算完」的块放进 prefetch，写线程取一块直接写 socket。
    // 深度按链路类型给：USB 单条流 55 MB/s 以上，2 块在途很容易被写线程追平、读盘来不及跟上，
    // 给到 3 块；WiFi 单条流慢，2 块足够，再深只是白占内存。
    // （小鱼快传 2.2.9 也是按组给缓冲：usbStreams×2+2，思路一致。）
    private val prefetchDepth = if (isUSB) 3 else 2
    val prefetch = LinkedBlockingQueue<Prefetch>(prefetchDepth)
    val prefetchFree = LinkedBlockingQueue<ByteArray>(prefetchDepth + 2)
    private val wlock = Any()
    fun write(b: ByteArray, off: Int = 0, len: Int = b.size) {
        synchronized(wlock) { out.write(b, off, len); out.flush() }
    }
}

private class BigState(val remaining: AtomicInteger, val item: SendItem)

/**
 * FS1 sender. Mirrors Go core/transfer/sender.go: N lanes, small-file batching,
 * large-file striping, resume bitmaps, optional strict xxhash. Blocking IO + threads.
 */
object Sender {
    fun send(
        host: String, port: Int, rootName: String, items: List<SendItem>, totalSize: Long,
        opts: SenderOptions, cancelled: AtomicBoolean, progress: ((SendStats) -> Unit)?,
    ): SendResult = sendMulti(listOf(host to port), rootName, items, totalSize, opts, cancelled, progress)

    /**
     * 多轨版本：[endpoints] 里的每个 (host, port) 都是同一台接收端设备的另一条链路
     * （PC 的各网卡 IP、USB 经 adb reverse 的 127.0.0.1:port）。lane 轮转分摊到各端点，
     * 接收端按 sessionID 归并会话、不看源地址，所以不同链路来的连接天然并进同一会话。
     * 某条链路连不上时只要还剩一条就继续发。
     */
    fun sendMulti(
        endpoints: List<Pair<String, Int>>, rootName: String, items: List<SendItem>, totalSize: Long,
        opts: SenderOptions, cancelled: AtomicBoolean, progress: ((SendStats) -> Unit)?,
    ): SendResult {
        require(endpoints.isNotEmpty()) { "connect: no endpoint" }
        opts.fill()
        val start = System.nanoTime()
        val addrStr = endpoints.joinToString(" + ") { "${it.first}:${it.second}" }
        Log.i("FishSend", "Sender.send start: addr=$addrStr lanes=${opts.lanes} files=${items.size} bytes=$totalSize")
        val sessionId = ByteArray(16).also { java.security.SecureRandom().nextBytes(it) }
        var flags = Proto.FLAG_RESUME
        if (!opts.noCRC) flags = flags or Proto.FLAG_CRC
        if (!opts.noMTime) flags = flags or Proto.FLAG_KEEP_MTIME
        if (opts.strictHash) flags = flags or Proto.FLAG_XXHASH
        // 新接收端会定期回传真实接收进度；旧接收端忽略该标志，自动退回本地统计。
        flags = flags or Proto.FLAG_PROGRESS

        val firstErr = AtomicReference<Throwable?>(null)
        // aborted = 发送端自己出错（连接失败、对端拒绝、超时……）；
        // cancelled = 用户按了「取消」。两者以前共用 cancelled 一个标志，
        // 结果任何内部错误都被界面显示成「已取消」，用户看不到真正原因。
        // 现在分开：所有「该不该停」的判断用 stopped()，最终状态由 Engine 按
        // cancelled 是否被用户置位来区分 CANCELED / ERROR。
        val aborted = AtomicBoolean(false)
        fun stopped(): Boolean = cancelled.get() || aborted.get()
        val lanes = arrayOfNulls<Lane>(opts.lanes)
        val dialErrs = java.util.concurrent.ConcurrentHashMap<Pair<String, Int>, Throwable>()
        fun fail(t: Throwable?) {
            if (t != null && firstErr.compareAndSet(null, t)) {
                aborted.set(true)
                // 先广播再关：顺序反了 T_CANCEL 全打在已关闭的 socket 上，
                // 对端只能靠 FIN 定时器收尾，界面要挂十几秒。
                broadcastCancel(lanes)
                for (l in lanes) { try { l?.socket?.close() } catch (_: Exception) {} }
            }
        }

        // 等对端 ack 时不能死等。接收端一旦自己判定超时取消，这边没有任何东西会来
        // 唤醒这个队列，只能干耗到 poll 超时（manifest ack 120 秒、session ack 300 秒），
        // 表现就是「传输早就断了，界面还挂着发送中，按取消也没反应」。
        // 实测过一次：接收端 21 秒就 cancel 了，发送端在这儿白等满 300 秒。
        // 所以切片轮询，每片不超过 200ms，回来看一眼 stopped()。
        fun <T> awaitAck(ch: java.util.concurrent.LinkedBlockingQueue<T>, seconds: Long): T? {
            val deadline = System.nanoTime() + seconds * 1_000_000_000L
            while (true) {
                if (stopped()) return null
                val left = deadline - System.nanoTime()
                if (left <= 0) return null
                val slice = minOf(left / 1_000_000L, 200L).coerceAtLeast(1L)
                val v = ch.poll(slice, TimeUnit.MILLISECONDS)
                if (v != null) return v
            }
        }

        // ---- 先探测端点可达性，再分配 lane ----
        //
        // 为什么不直接按计划连、失败了再补：实测过补槽位的做法（第一轮按计划分配，
        // 把连不上端点空出的槽位在第二轮补到能连的端点上），结果是 8 条 lane 全落在
        // USB 回环上却只有 125~147 MB/s，而同样 8 条 lane 全走 USB 的原生分配能到
        // 204 MB/s。差别在于第一轮要等全部 lane 结束（连不上的那条要耗到 connect
        // 超时，实测约 2.3 秒），第二轮才建连；这段时间既拉长了总耗时，也让后续
        // lane 的建连节奏散掉。与其修补第二轮，不如一开始就把不可达的端点剔掉。
        //
        // 典型场景：平板和 PC 都在校园网同一个 /21 网段，但校园网开了客户端隔离，
        // WiFi 那条路 No route to host。探测一轮（每条 1.5 秒上限）就能认清现实。
        val aliveSet = java.util.Collections.synchronizedSet(LinkedHashSet<Pair<String, Int>>())
        if (endpoints.size > 1) {
            val probeLatch = CountDownLatch(endpoints.size)
            for (ep in endpoints) {
                Thread {
                    try {
                        Socket().use { it.connect(InetSocketAddress(ep.first, ep.second), PROBE_TIMEOUT_MS) }
                        aliveSet.add(ep)
                    } catch (_: Throwable) {
                        // 连不上就不进 aliveSet，下面会被剔除。
                    } finally {
                        probeLatch.countDown()
                    }
                }.apply { isDaemon = true; start() }
            }
            probeLatch.await()
            if (stopped()) throw RuntimeException("connect: cancelled")
        }
        // 按原顺序保留可达端点；全都不可达时保持原样，让下面真正的 dial 去报错
        // （探测失败不一定等于连不上，比如对端限流时可能只拒绝探测那一下）。
        val useEps = if (endpoints.size > 1 && aliveSet.isNotEmpty() && aliveSet.size < endpoints.size) {
            val kept = endpoints.filter { aliveSet.contains(it) }
            Log.w("FishSend", "Sender 端点探测: ${endpoints.size} 个里 ${kept.size} 个可达，剔除 " +
                endpoints.filter { !aliveSet.contains(it) }.joinToString(" ") { "${it.first}:${it.second}" })
            kept
        } else {
            endpoints
        }

        // ---- connect lanes in parallel，端点分配见 planLaneEndpoints ----
        val lanePlan = planLaneEndpoints(useEps, opts.lanes, totalSize)
        if (useEps.size > 1) {
            Log.i("FishSend", "Sender 端点分配: " + (0 until opts.lanes).joinToString(" ") { "L$it→${useEps[lanePlan[it]].first}" })
        }
        val acks = arrayOfNulls<LaneAck>(opts.lanes)

        // 连一条 lane：握手 + 读 ack，成功就写进 lanes[i]/acks[i]，失败只记到 dialErrs。
        fun dialOne(i: Int, ep: Pair<String, Int>) {
            try {
                val s = Socket()
                s.connect(InetSocketAddress(ep.first, ep.second), opts.timeoutMs.toInt())
                s.tcpNoDelay = true
                s.sendBufferSize = Proto.SOCK_BUF
                s.receiveBufferSize = Proto.SOCK_BUF
                val hs = Handshake(i, opts.lanes, flags, sessionId, opts.deviceName)
                s.getOutputStream().write(hs.marshal())
                s.getOutputStream().flush()
                s.soTimeout = opts.timeoutMs.toInt()
                val ab = ByteArray(Proto.ACK_SIZE)
                readFully(s.getInputStream(), ab, 0, ab.size)
                s.soTimeout = 0
                val ack = LaneAck.parse(ab)
                if (ack.status != Proto.ACK_OK) {
                    // 把状态码翻成人话：以前一律抛 "receiver rejected lane"，
                    // 界面又把它显示成「已取消」，用户完全看不出是对方正忙着。
                    throw IllegalStateException(
                        when (ack.status) {
                            Proto.ACK_BUSY -> "接收端正忙（上一个会话还没收尾），等几秒重试"
                            Proto.ACK_DENIED -> "接收端拒绝了这次发送"
                            else -> "接收端返回异常状态 ${ack.status}"
                        }
                    )
                }
                acks[i] = ack
                val usb = isUsbEndpoint(ep)
                val band = if (usb) "usb" else wifiBandForLocal(s.localAddress?.hostAddress)
                lanes[i] = Lane(s, i, usb, band)
            } catch (t: Throwable) {
                // 单条链路失败不拖垮整个会话：只要还剩一条能连就继续发。
                synchronized(dialErrs) { dialErrs[ep] = t }
            }
        }

        val dialLatch = CountDownLatch(opts.lanes)
        for (i in 0 until opts.lanes) {
            val ep = useEps[lanePlan[i]]
            Thread { dialOne(i, ep); dialLatch.countDown() }.apply { isDaemon = true; start() }
        }
        dialLatch.await()
        if (stopped()) {
            for (l in lanes) { try { l?.socket?.close() } catch (_: Exception) {} }
            throw RuntimeException("connect: cancelled")
        }
        // 收紧成成功的 lane
        var slot = 0
        val okLanes = ArrayList<Lane>(opts.lanes)
        val okAcks = ArrayList<LaneAck>(opts.lanes)
        for (i in 0 until opts.lanes) {
            val l = lanes[i]; val a = acks[i]
            if (l != null && a != null) {
                lanes[slot] = l; acks[slot] = a; slot++
                okLanes.add(l); okAcks.add(a)
            }
        }
        for (j in slot until opts.lanes) { lanes[j] = null; acks[j] = null }
        if (okLanes.isEmpty()) {
            val msg = synchronized(dialErrs) { dialErrs.entries.joinToString("; ") { "${it.key.first}:${it.key.second}: ${it.value.message}" } }
            Log.e("FishSend", "Sender connect failed: $msg")
            throw RuntimeException("connect: $msg")
        }
        if (okLanes.size < opts.lanes) {
            Log.w("FishSend", "Sender 只有 ${okLanes.size}/${opts.lanes} 条 lane 连上，继续发送")
        }
        Log.i("FishSend", "Sender ${okLanes.size} lanes connected")
        @Suppress("UNCHECKED_CAST")
        val ls = okLanes.toTypedArray()
        // merge negotiated params
        for (ack in okAcks) {
            val a = ack
            // 分块大小以接收端通告的为准（完全采用，不只取小）：接收端用 s.chunk 记账，
            // 发送端必须按同一个 chunk 切，否则收到一半块就误判收齐、产出带零洞的文件。
            if (a.chunkSize > 0) opts.chunkSize = a.chunkSize.toInt()
            if (a.maxInline > 0 && a.maxInline < opts.maxInline) opts.maxInline = a.maxInline
            flags = flags and a.flags
        }
        val chunkSize = opts.chunkSize
        val maxInline = opts.maxInline
        // 看门狗停止标志。必须在 try 之外声明：finally 里要置它，
        // 放 try 内的话 finally 看不见（Kotlin 局部作用域）。
        val watchdogDone = AtomicBoolean(false)
        // 发送停滞看门狗：某些设备/网络下第一轮会话会握手成功但之后再也收不到任何 ACK/进展，
        // 界面表现为「传了 1 秒就卡住」。45 秒没有任何字节进展就主动中止并给出可重试的错误，
        // 而不是让界面无限挂着、逼用户手动取消后重发。
        val stallDone = AtomicBoolean(false)

        try {
            // 取消看门狗：WiFi 拥塞时 worker 会卡在 socket write（TCP 缓冲满），
            // 主线程的 workerLatch.await 迟迟回不来，写在它后面的 broadcastCancel
            // 也就无从执行，对端只能干等十几秒。这个线程只做一件事：看到 cancelled
            // 被置位就立刻广播 T_CANCEL 并关掉所有 socket——关 socket 本身就是叫醒
            // 卡死 write 的手段（write 抛异常走 fail，firstErr 被 cancelled 挡住不覆盖）。
            Thread {
                while (!watchdogDone.get()) {
                    if (stopped()) {
                        // 直接关所有 socket：Java 没有 write deadline，卡死的 worker
                        // 攥着 lane 的 wlock，这里广播 T_CANCEL 会排在锁后面永久等。
                        // 关连接本身既叫醒 worker，FIN 又触发对端 2 秒宽限取消收尾。
                        for (l in ls) {
                            try { l.socket.close() } catch (_: Exception) {}
                        }
                        return@Thread
                    }
                    try {
                        Thread.sleep(120)
                    } catch (_: InterruptedException) {
                        return@Thread
                    }
                }
            }.apply { isDaemon = true; start() }
            // ---- 发送前体检 ----
            // 逐个文件确认「真能 seek」且「实际大小 == 元数据大小」。
            // 小鱼快传的 SeekableDocuments.sourceCanSeek() 做的是同一件事，
            // 我们以前完全没做，于是 provider 报错大小时只能等传到一半才炸：
            // 帧头声明 N 字节、实际只读得到 M<N，接收端等不齐，卡到 laneIdleTimeout(20s)，
            // 整个会话被拖死。在这里提前拦住，错误信息能直接指到是哪个文件。
            // 大小未知（<=0）或不可 seek 的文件退化成整份读进内存发（小文件才可能走这里）。
            val badFiles = ArrayList<String>()
            for (it in items) {
                if (it.isDir) continue
                // root 树文件：size 来自 root stat、权威，且 openChannel 会触发整份 cp。
                // 体检时绝不 open，否则发送前把整个目录 cp 一遍 → 卡在 0KB/s。
                if (!it.precheck) continue
                // size==0 是合法的空文件（如游戏资源里的 Analytics/config），不是
                // 「拿不到大小」。只有负数才代表 provider 没给出大小。之前用 <=0
                // 把空文件误判成错误，整个 4378 文件批次被拒（19:16 那次的真凶）。
                if (it.size < 0) {
                    badFiles.add("${it.relPath}（拿不到大小，可能是 provider 限制）")
                    continue
                }
                try {
                    val ch = it.openChannel()
                    try {
                        val real = ch.size()
                        if (real != it.size) {
                            badFiles.add("${it.relPath}（选中时 ${it.size} 字节，现在 $real 字节，文件被改过）")
                        }
                        // seek 探测：ESPIPE/EINVAL 说明这个 fd 不支持随机读，
                        // 后面按 offset 读会全部读错位置。
                        ch.position(0)
                    } finally {
                        try { ch.close() } catch (_: Exception) {}
                    }
                } catch (t: Throwable) {
                    badFiles.add("${it.relPath}（打不开：${t.message ?: t.javaClass.simpleName}）")
                }
            }
            if (badFiles.isNotEmpty()) {
                val head = badFiles.take(5).joinToString("\n  ")
                val more = if (badFiles.size > 5) "\n  …还有 ${badFiles.size - 5} 个" else ""
                throw java.io.IOException("这些文件现在不能发：\n  $head$more")
            }
            // ---- manifest ----
            val entries = ArrayList<FileEntry>(items.size)
            for (i in items.indices) {
                val it = items[i]
                entries.add(FileEntry((i + 1).toLong(), it.relPath, it.size, it.mtime, it.isDir))
            }
            val man = Manifest(hex(sessionId), rootName, entries, totalSize, entries.size)
            val mb = man.toJsonBytes()

            val ackCh = LinkedBlockingQueue<ManifestAck>(1)
            val sessAckCh = LinkedBlockingQueue<SessionAck>(1)
            // 接收端回传的真实进度（T_PROGRESS）；-1 表示从未收到，回退本地 sentBytes 统计。
            val peerBytes = AtomicLong(-1)
            val peerDoneFiles = AtomicLong(0)
            val peerUsb = AtomicLong(0)
            val peer24 = AtomicLong(0)
            val peer5 = AtomicLong(0)
            val peerProgressAt = AtomicLong(0)
            // control readers on every lane
            val controlThreads = ArrayList<Thread>()
            for (l in ls) {
                val t = Thread {
                    try {
                        while (!stopped()) {
                            val f = readFrame(l.inp)
                            when (f.typ) {
                                Proto.T_MANIFEST_ACK -> {
                                    val a = ManifestAck.fromJsonBytes(f.payload)
                                    ackCh.offer(a)
                                }
                                Proto.T_SESSION_ACK -> {
                                    val a = SessionAck.fromJsonBytes(f.payload)
                                    sessAckCh.offer(a)
                                }
                                Proto.T_FILE_ERR -> {
                                    if (f.payload.size >= 12) {
                                        val fid = f.payload.leU64(0)
                                        val code = f.payload.leU32(8)
                                        val msg = String(f.payload, 12, f.payload.size - 12, Charsets.UTF_8)
                                        fail(RuntimeException("receiver file error: file=$fid code=$code $msg"))
                                    }
                                }
                                Proto.T_ERROR -> {
                                    val o = org.json.JSONObject(String(f.payload, Charsets.UTF_8))
                                    fail(RuntimeException("receiver error ${o.optInt("code")}: ${o.optString("msg")}"))
                                }
                                Proto.T_PROGRESS -> {
                                    if (f.payload.size >= 40) {
                                        val bb = ByteBuffer.wrap(f.payload).order(java.nio.ByteOrder.LITTLE_ENDIAN)
                                        val total = bb.long
                                        val done = bb.long
                                        val usb = bb.long
                                        val b24 = bb.long
                                        val b5 = bb.long
                                        peerBytes.set(total)
                                        peerDoneFiles.set(done)
                                        peerUsb.set(usb)
                                        peer24.set(b24)
                                        peer5.set(b5)
                                        peerProgressAt.set(System.nanoTime())
                                    }
                                }
                            }
                        }
                    } catch (t: Throwable) {
                        if (!stopped()) fail(RuntimeException("lane${l.index} control: ${t.message}", t))
                    }
                }.apply { isDaemon = true }
                controlThreads.add(t); t.start()
            }

            ls[0].write(frame(Proto.T_MANIFEST, mb))
            val mack = awaitAck(ackCh, 120)
                ?: throw RuntimeException(if (stopped()) "cancelled" else "manifest ack timeout")
            if (!mack.accept) throw RuntimeException("receiver declined: ${mack.reason}")
            var effChunk = chunkSize
            var effInline = maxInline
            if (mack.chunkSize > 0) effChunk = mack.chunkSize.toInt()
            if (mack.maxInline > 0 && mack.maxInline < effInline) effInline = mack.maxInline
            val doneSet = HashSet<Long>().apply { addAll(mack.done) }
            val partial = HashMap<Long, ByteArray>()
            for (p in mack.partial) partial[p.id] = p.bitmap

            // ---- progress ----
            val sentBytes = AtomicLong(0)
            val usbBytes = AtomicLong(0)
            val wifiBytes = AtomicLong(0)
            val wifi24Bytes = AtomicLong(0)
            val wifi5Bytes = AtomicLong(0)
            val doneFiles = AtomicLong(0)
            var skipped = 0
            for (i in items.indices) {
                if (!items[i].isDir && doneSet.contains((i + 1).toLong())) {
                    // 跳过的文件算「已完成」，但不计入 sentBytes ——
                    // 那是本次真正发出去的字节数，续传吞吐靠它算。
                    skipped++; doneFiles.incrementAndGet()
                }
            }
            val stopProgress = AtomicBoolean(false)
            val progressThread = if (progress != null) Thread {
                // 与 Receiver 一致：约 1 秒滑动窗口。两套窗口：本地发送统计 + 接收端回传统计。
                val totalWin = RateWindow()
                val usbWin = RateWindow()
                val wifiWin = RateWindow()
                val win24 = RateWindow()
                val win5 = RateWindow()
                val pTotalWin = RateWindow()
                val pUsbWin = RateWindow()
                val pWin24 = RateWindow()
                val pWin5 = RateWindow()
                while (!stopProgress.get() && !stopped()) {
            try { Thread.sleep(150) } catch (_: InterruptedException) { return@Thread }
                    val now = System.nanoTime()
                    val sb = sentBytes.get()
                    val ub = usbBytes.get()
                    val wb = wifiBytes.get()
                    val b24 = wifi24Bytes.get()
                    val b5 = wifi5Bytes.get()
                    val speed = totalWin.rate(now, sb)
                    val usbSpeed = usbWin.rate(now, ub)
                    val wifiSpeed = wifiWin.rate(now, wb)
                    val speed24 = win24.rate(now, b24)
                    val speed5 = win5.rate(now, b5)
                    // 新接收端每 150ms 回传真实进度：超过 1.5 秒没回传就回退本地统计。
                    val hasPeer = peerBytes.get() >= 0 && (now - peerProgressAt.get()) < 1_500_000_000L
                    if (hasPeer) {
                        val pt = peerBytes.get()
                        val p24 = peer24.get()
                        val p5 = peer5.get()
                        val pSpeed = pTotalWin.rate(now, pt)
                        val pUsb = pUsbWin.rate(now, peerUsb.get())
                        val p24Speed = pWin24.rate(now, p24)
                        val p5Speed = pWin5.rate(now, p5)
                        progress(SendStats("sending", totalSize, pt, items.size, peerDoneFiles.get().toInt(),
                            pSpeed, (now - start) / 1_000_000, addrStr, pUsb, p24Speed + p5Speed, p24Speed, p5Speed))
                    } else {
                        progress(SendStats("sending", totalSize, sb, items.size, doneFiles.get().toInt(),
                            speed, (now - start) / 1_000_000, addrStr, usbSpeed, wifiSpeed, speed24, speed5))
                    }
                }
            }.apply { isDaemon = true; start() } else null

            // ---- big-file bookkeeping ----
            val bigStates = HashMap<Int, BigState>()
            val bigLock = Any()

            // ---- workers ----
            // 动态派发：worker 干完一件活就把自己登记进 ready，派发器只从 ready 取 lane，
            // 因此任务只会落到真正空闲的 lane 上。快链路（USB / 高带宽 WiFi）天然多干活，
            // 总耗时趋近「总字节 / 各链路带宽之和」而不是被最慢的一条拖住。
            // 早期用静态轮转（rr++）导致双轨比 USB 单轨慢 7.7 倍，已证伪。
            val ready = LinkedBlockingQueue<Lane>(ls.size)
            val workerLatch = CountDownLatch(ls.size)
            for (l in ls) {
                // 每条 lane 两个线程：
                //   reader —— 从 l.tasks 取任务，读盘 + 算 CRC + 写帧头，产出 Prefetch 放进 l.prefetch
                //   writer —— 从 l.prefetch 取块，直接写 socket
                // 两个缓冲让 reader 领先 writer 一块，读盘与写网卡重叠。
                // 以前读盘、CRC、写 socket 串在一个线程里，读盘时网卡空转，是 200MB/s 上不去的直接原因之一。
                val channels = HashMap<Int, FileChannel>()
                // reader 往 prefetch 里塞块时可能遇到 writer 已退出（取消/异常）而队列满，
                // 裸 put 会永久挂住。这里带超时轮询，顺便响应 stopped()。
                fun offerPrefetch(p: Prefetch): Boolean {
                    while (true) {
                        if (stopped()) return false
                        if (l.prefetch.offer(p, 200, java.util.concurrent.TimeUnit.MILLISECONDS)) return true
                    }
                }
                val reader = Thread {
                    val channelsR = channels
                    try {
                        while (true) {
                            val task = l.tasks.take()
                            if (task is Task.End || stopped()) {
                                offerPrefetch(END_PREFETCH)
                                break
                            }
                            when (task) {
                                is Task.Batch -> {
                                    var cap = 0
                                    for (bf in task.files) cap += Proto.FRAME_HDR + Proto.FILE_DATA_HDR + bf.item.size.toInt()
                                    val buf = ByteArray(cap)
                                    var pos = 0
                                    var nBytes = 0L
                                    for (bf in task.files) {
                                        val dataOff = pos + Proto.FRAME_HDR + Proto.FILE_DATA_HDR
                                        val n = readInto(bf.item, buf, dataOff)
                                        val crc = if (flags and Proto.FLAG_CRC != 0) Crc32c.compute(buf, dataOff, n) else 0
                                        writeFrameHdr(buf, pos, Proto.T_FILE_DATA, Proto.FILE_DATA_HDR + n)
                                        writeFileDataHdr(buf, pos + Proto.FRAME_HDR, bf.id, 0, n, crc, Proto.D_LAST)
                                        pos = dataOff + n
                                        nBytes += n
                                    }
                                    if (!offerPrefetch(Prefetch(buf, pos, batchBytes = nBytes, batchFiles = task.files.size,
                                            batchItems = task.files.map { it.item }))) break
                                }
                                is Task.Chunk -> {
                                    val it = task.item
                                    var ch = channelsR[task.fileIdx]
                                    if (ch == null) { ch = it.openChannel(); channelsR[task.fileIdx] = ch }
                                    val buf = l.prefetchFree.poll() ?: ByteArray(Proto.FRAME_HDR + Proto.FILE_DATA_HDR + effChunk)
                                    val dataOff = Proto.FRAME_HDR + Proto.FILE_DATA_HDR
                                    // 读缓冲必须落在 dataOff 之后：wrap(arr, off, len) 的初始 position 就是 off，
                                    // 若 position 被设回 0（数组开头），文件数据会读进帧头区，
                                    // 随后写帧头又反过来盖掉数据 —— 结果内容全错但 CRC 照样通过。
                                    val bb = ByteBuffer.wrap(buf, dataOff, task.length)
                                    readFullyAt(ch, task.offset, bb)
                                    val crc = if (flags and Proto.FLAG_CRC != 0) Crc32c.compute(buf, dataOff, task.length) else 0
                                    if (!offerPrefetch(Prefetch(buf, Proto.FRAME_HDR + Proto.FILE_DATA_HDR + task.length,
                                            crc = crc, dflags = if (task.last) Proto.D_LAST else 0,
                                            fileIdx = task.fileIdx, offset = task.offset, chunkLen = task.length))) break
                                }
                                else -> {}
                            }
                        }
                    } catch (t: Throwable) {
                        fail(t)
                        try { l.prefetch.put(END_PREFETCH) } catch (_: Exception) {}
                    }
                }.apply { isDaemon = true; start() }

                Thread {
                    try {
                        while (true) {
                            ready.put(l)          // 登记空闲：下一块可以派给我了
                            val p = l.prefetch.take()
                            if (p.end || stopped()) break
                            if (p.batchFiles > 0) {
                                l.write(p.data, 0, p.length)
                                sentBytes.addAndGet(p.batchBytes)
                                addBandBytes(l.band, p.batchBytes, usbBytes, wifiBytes, wifi24Bytes, wifi5Bytes)
                                doneFiles.addAndGet(p.batchFiles.toLong())
                                // 小文件已经整份写出去了，可以回收 staging 副本
                                p.batchItems?.forEach { it.onDone?.invoke() }
                            } else {
                                writeFrameHdr(p.data, 0, Proto.T_FILE_DATA, Proto.FILE_DATA_HDR + p.chunkLen)
                                writeFileDataHdr(p.data, Proto.FRAME_HDR, (p.fileIdx + 1).toLong(), p.offset, p.chunkLen, p.crc, p.dflags)
                                l.write(p.data, 0, p.length)
                                sentBytes.addAndGet(p.chunkLen.toLong())
                                addBandBytes(l.band, p.chunkLen.toLong(), usbBytes, wifiBytes, wifi24Bytes, wifi5Bytes)
                                val bs = synchronized(bigLock) { bigStates[p.fileIdx] }
                                if (bs != null && bs.remaining.decrementAndGet() == 0) {
                                    doneFiles.incrementAndGet()
                                    // 这个文件所有块都写完了 → 回收 staging 副本。
                                    // 放在这里而不是 openChannel 之后：多 lane 会各持一份 fd，
                                    // 提前删会让别的 lane 读到空文件；等最后一块落网才安全。
                                    bs.item.onDone?.invoke()
                                    if (flags and Proto.FLAG_XXHASH != 0) {
                                        val h = hashFile(bs.item)
                                        val hp = ByteArray(16)
                                        putLeU64(hp, 0, (p.fileIdx + 1).toLong())
                                        putLeU64(hp, 8, h)
                                        l.write(frame(Proto.T_FILE_HASH, hp))
                                    }
                                }
                                l.prefetchFree.offer(p.data)
                            }
                        }
                    } catch (t: Throwable) {
                        fail(t)
                    } finally {
                        reader.interrupt()
                        for (ch in channels.values) { try { ch.close() } catch (_: Exception) {} }
                        workerLatch.countDown()
                    }
                }.apply { isDaemon = true; start() }
            }

            // ---- dispatcher ----
            val dispatchThread = Thread {
                try {
                    // 从 ready 取一条空闲 lane 塞任务；返回 false 表示会话已取消/结束。
                    fun dispatch(t: Task): Boolean {
                        while (true) {
                            if (stopped()) return false
                            val l = ready.poll(50, java.util.concurrent.TimeUnit.MILLISECONDS) ?: continue
                            if (l.tasks.offer(t)) return true
                            // 理论上不会发生（worker 必须先登记空闲才可能被取到），
                            // 万一 offer 失败就换下一条，绝不阻塞在这里死等。
                        }
                    }
                    fun takeLane(): Lane? {
                        while (true) {
                            if (stopped()) return null
                            return ready.poll(50, java.util.concurrent.TimeUnit.MILLISECONDS)
                        }
                    }
                    var batch = ArrayList<BatchFile>()
                    var batchBytes = 0L
                    fun flush() {
                        if (batch.isEmpty()) return
                        if (!dispatch(Task.Batch(batch))) return
                        batch = ArrayList(); batchBytes = 0
                    }
                    // 待发的大文件块。小文件整包仍然「谁空闲给谁」；大文件块改成
                    // **USB 组从尾部取、WiFi 组从头部取，两组相向推进**。
                    // 这是小鱼快传 2.2.9 把 BlockCursor 换成 BlockClaims 的用意
                    // （它的 take(z) 用 z 决定从前往后还是从后往前）。
                    // 好处：两条链路各自在自己的 offset 区间里顺序读盘、顺序写盘，
                    // 不会两组交错跳着写同一个文件 —— 接收端落盘的局部性好很多，
                    // 尤其是机械盘/低速 UFS 上差别明显。
                    val pending = ArrayList<Task.Chunk>()
                    for (i in items.indices) {
                        if (stopped()) return@Thread
                        val it = items[i]
                        val id = (i + 1).toLong()
                        if (it.isDir || doneSet.contains(id)) continue
                        if (it.size <= effInline) {
                            batch.add(BatchFile(it, id)); batchBytes += it.size
                            if (batch.size >= 256 || batchBytes >= effInline) flush()
                            continue
                        }
                        flush()
                        val bm = partial[id]
                        val nChunks = ((it.size + effChunk - 1) / effChunk).toInt()
                        val refs = ArrayList<Pair<Long, Int>>()
                        for (c in 0 until nChunks) {
                            if (bm != null && c / 8 < bm.size && (bm[c / 8].toInt() and (1 shl (c % 8))) != 0) continue
                            val off = c.toLong() * effChunk
                            var n = effChunk
                            if (off + n > it.size) n = (it.size - off).toInt()
                            refs.add(Pair(off, n))
                        }
                        if (refs.isEmpty()) { doneFiles.incrementAndGet(); continue }
                        synchronized(bigLock) { bigStates[i] = BigState(AtomicInteger(refs.size), it) }
                        for (k in refs.indices) {
                            val (off, n) = refs[k]
                            pending.add(Task.Chunk(it, i, off, n, k == refs.size - 1))
                        }
                    }
                    flush()
                    // 顺序派发：块按文件顺序推进，谁空闲给谁。
                    //
                    // 曾经试过「USB 从尾部取、WiFi 从头部取」的相向派发（小鱼快传 2.2.9
                    // 把 BlockCursor 换成 BlockClaims 的做法），实测把 USB 单轨从
                    // 200 MB/s 打到 12 MB/s，接收端 20 秒等不到数据直接判定超时取消。
                    // 原因是倒着读 1GB 文件彻底废掉了块设备的顺序预读：8 条 lane 各自
                    // 在文件尾部随机寻道，读盘立刻成为瓶颈。「两条链路各自写自己那段、
                    // 落盘局部性好」那点收益远不够赔。已证伪，不要再试。
                    for (t in pending) {
                        if (stopped()) return@Thread
                        if (!dispatch(t)) return@Thread
                    }
                } catch (t: Throwable) {
                    fail(t)
                } finally {
                    for (l in ls) { try { l.tasks.offer(Task.End) } catch (_: Exception) {} }
                }
            }.apply { isDaemon = true; start() }

            // 停滞看门狗：只在数据阶段生效（所有 lane 已建连、manifest 已确认）。
            // 连续 45 秒 sentBytes 没有任何增长就 fail()——会广播取消并关闭 socket 叫醒 worker。
            val stallThread = Thread {
                var lastBytes = sentBytes.get()
                var lastT = System.nanoTime()
                while (!stallDone.get() && !stopped()) {
                    try { Thread.sleep(500) } catch (_: InterruptedException) { return@Thread }
                    val now = sentBytes.get()
                    if (now != lastBytes) {
                        lastBytes = now
                        lastT = System.nanoTime()
                    } else if (System.nanoTime() - lastT > 45_000_000_000L) {
                        fail(java.io.IOException("传输已停滞 45 秒，已自动中止，请重试"))
                        return@Thread
                    }
                }
            }.apply { isDaemon = true; start() }
            stallDone.set(false)

            workerLatch.await()
            dispatchThread.join()
            stallDone.set(true)
            stopProgress.set(true)
            progressThread?.join(300)
            if (firstErr.get() != null) {
                broadcastCancel(ls)
                throw RuntimeException(firstErr.get()!!.message, firstErr.get())
            }
            if (stopped()) {
                // 用户取消 或 发送端自己中止（firstErr 已在上面处理）：
                // 告诉对端一声，接收端立刻落盘续传位图并释放会话，
                // 不用等 socket 超时（否则对方界面会挂着「接收中」半天）。
                broadcastCancel(ls)
                throw RuntimeException(if (cancelled.get()) "cancelled" else "aborted")
            }

            // ---- session done ----
            val dp = ByteArray(16)
            putLeU64(dp, 0, items.size.toLong())
            putLeU64(dp, 8, totalSize)
            ls[0].write(frame(Proto.T_SESSION_DONE, dp))
            val sa = awaitAck(sessAckCh, 300)
                ?: throw RuntimeException(if (stopped()) "cancelled" else "session ack timeout")
            if (!sa.ok) throw RuntimeException("receiver reported failure: ${sa.reason}")

            val elapsed = System.nanoTime() - start
            val wire = sentBytes.get()
            val res = SendResult(items.size, totalSize, wire, elapsed, wire / (elapsed / 1e9) / 1e6, skipped)
            progress?.invoke(SendStats("done", totalSize, totalSize, items.size, items.size, 0.0, elapsed / 1_000_000, addrStr))
            return res
        } finally {
            watchdogDone.set(true)
            stallDone.set(true)
            for (l in ls) { try { l.socket.close() } catch (_: Exception) {} }
        }
    }

    // best-effort：向所有已建立的 lane 广播 T_CANCEL，链路断了就忽略。
    // out Lane? 同时接受 Array<Lane>（看门狗/收尾）和 Array<Lane?>（建连中途 fail）。
    private fun broadcastCancel(ls: Array<out Lane?>) {
        val fr = frame(Proto.T_CANCEL, ByteArray(0))
        for (l in ls) {
            try { l?.write(fr) } catch (_: Exception) {}
        }
    }

    private fun readAll(item: SendItem): ByteArray {
        val ch = item.openChannel()
        try {
            val size = item.size.toInt()
            val buf = ByteBuffer.allocate(size)
            var off = 0L
            while (buf.hasRemaining()) {
                val n = ch.read(buf, off)
                if (n < 0) break
                off += n
            }
            return if (buf.position() == size) buf.array() else buf.array().copyOf(buf.position())
        } finally {
            try { ch.close() } catch (_: Exception) {}
        }
    }

    /**
     * Reads the whole small file straight into dst at off, returning bytes read. No intermediate allocation.
     *
     * 读不满就抛错，绝不静默截断。
     * 以前这里遇到 EOF 只 break，返回实际读到的字节数，而调用方把返回值当 item.size 用，
     * 于是帧头里声明的长度比真实数据多 —— 接收端按帧头长度等数据，永远等不齐，
     * 卡到 laneIdleTimeout(20s) 才报错，整个会话一起完蛋。
     * 表现就是「传几秒自己中断」，而且进程没死、没有 ANR、日志里也没有明显异常。
     */
    private fun readInto(item: SendItem, dst: ByteArray, off: Int): Int {
        val ch = item.openChannel()
        try {
            val size = item.size.toInt()
            val bb = ByteBuffer.wrap(dst, off, size)
            var pos = 0L
            while (bb.hasRemaining()) {
                val n = ch.read(bb, pos)
                if (n < 0) break
                pos += n
            }
            val got = bb.position() - off
            if (got != size) {
                throw java.io.IOException(
                    "文件读不满：${item.relPath} 期望 $size 字节，实际 $got 字节" +
                        "（选中后文件被改过/被截断，或 provider 报的大小不准）"
                )
            }
            return got
        } finally {
            try { ch.close() } catch (_: Exception) {}
        }
    }

    private fun hashFile(item: SendItem): Long {
        val ch = item.openChannel()
        try {
            val h = XXHash64()
            val buf = ByteArray(1 shl 20)
            var off = 0L
            while (true) {
                val bb = ByteBuffer.wrap(buf)
                val n = ch.read(bb, off)
                if (n < 0) break
                h.update(buf, 0, n)
                off += n
            }
            return h.digest()
        } finally {
            try { ch.close() } catch (_: Exception) {}
        }
    }
}

internal fun readFully(inp: java.io.InputStream, b: ByteArray, off: Int, len: Int) {
    var got = 0
    while (got < len) {
        val n = inp.read(b, off + got, len - got)
        if (n < 0) throw EOFException("short read")
        got += n
    }
}

internal fun readFullyAt(ch: FileChannel, offset: Long, buf: ByteBuffer) {
    var off = offset
    while (buf.hasRemaining()) {
        val n = ch.read(buf, off)
        if (n < 0) throw EOFException("short read at $off")
        off += n
    }
}
