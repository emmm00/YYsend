package com.fishsend.core

import android.content.Context
import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.fishsend.discovery.Announce
import com.fishsend.discovery.Discovery
import com.fishsend.discovery.P2pShare
import com.fishsend.discovery.Peer
import com.fishsend.adb.UsbAdbHost
import com.fishsend.proto.Proto
import com.fishsend.transfer.ReceiveOptions
import com.fishsend.transfer.Receiver
import com.fishsend.transfer.SendItem
import com.fishsend.transfer.SenderOptions
import com.fishsend.transfer.SendResult
import com.fishsend.transfer.SendStats
import com.fishsend.transfer.Sender
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean

enum class JobState { WALKING, SENDING, DONE, ERROR, CANCELED }

/**
 * USB 反向通道在设备侧监听的固定端口。
 *
 * Android 自己跑不了 adb，所以「平板当发送端走 USB」必须 PC 配合：
 * PC 执行 adb reverse tcp:45001 tcp:<接收端口>，平板连自己的
 * 127.0.0.1:45001 就等于连到了 PC，全程走 USB 线。
 */
const val USB_DEV_PORT = 45001


class SendJob(
    val id: Long,
    val peerName: String,
    val addr: String,
) {
    var rootName by mutableStateOf("…")
    var fileCount by mutableStateOf(0)
    var totalBytes by mutableStateOf(0L)
    var state by mutableStateOf(JobState.WALKING)
    var sentBytes by mutableStateOf(0L)
    var doneFiles by mutableStateOf(0)
    var speedBps by mutableStateOf(0.0)
    var usbSpeedBps by mutableStateOf(0.0)
    var wifiSpeedBps by mutableStateOf(0.0)
    var wifi24SpeedBps by mutableStateOf(0.0)
    var wifi5SpeedBps by mutableStateOf(0.0)
    var elapsedMs by mutableStateOf(0L)
    var avgMBps by mutableStateOf(0.0)
    var error by mutableStateOf("")
    val cancelled = AtomicBoolean(false)
}

class RecvProgress {
    var active by mutableStateOf(false)
    var peer by mutableStateOf("")
    var totalBytes by mutableStateOf(0L)
    var recvBytes by mutableStateOf(0L)
    var totalFiles by mutableStateOf(0)
    var doneFiles by mutableStateOf(0)
    var speedBps by mutableStateOf(0.0)
    var usbSpeedBps by mutableStateOf(0.0)
    var wifiSpeedBps by mutableStateOf(0.0)
    var wifi24SpeedBps by mutableStateOf(0.0)
    var wifi5SpeedBps by mutableStateOf(0.0)
    var elapsedMs by mutableStateOf(0L)
    var summary by mutableStateOf("")
}

/** Central runtime: discovery + receiver + send jobs. Shared by UI and foreground service. */
object Engine {
    private var appCtx: Context? = null
    var deviceName by mutableStateOf("android")
    var deviceId = ""
    var lanes by mutableStateOf(8)
    var chunkKB by mutableStateOf(2048)
    var strictHash by mutableStateOf(false)
    // usbDual：平板当发送端时，除了选中的网络通道再拉一条 USB 反向隧道并发。
    // 实测单 WiFi 96 MB/s、单 USB 196 MB/s、双轨 300 MB/s，默认开。
    var usbDual by mutableStateOf(true)
    var receiveDirPath by mutableStateOf("")
    var recvPort by mutableStateOf(Proto.DEFAULT_PORT)
    // 当前主 WiFi 连接的频段（"24" / "5" / "6"）与频率 MHz，连接状态条显示用。
    var wifiBand by mutableStateOf("")
    var wifiFreqMhz by mutableStateOf(0)
    // 当前 WiFi 协商链路速率（Mbps）；慢速时界面会提醒开热点。
    var wifiLinkSpeedMbps by mutableStateOf(0)
    // 是否有一台对端设备正通过本机热点（ap0/swlan0 等）直连。
    // 此时电脑走的是手机热点，和主 WiFi 客户端（比如慢速校园网）无关，不能拿后者误报慢速。
    var hotspotDirect by mutableStateOf(false)
    // theme：界面配色 id，只影响显示，不影响传输
    var theme by mutableStateOf("ocean")

    val peers = mutableStateListOf<Peer>()
    // peers 内容变化（例如 USB 主机的远程 WiFi IP 查询回来）时递增，通知界面重新选中多轨目标。
    var peersVersion by mutableStateOf(0)
    val jobs = mutableStateListOf<SendJob>()
    val recv = RecvProgress()
    // speedHist：最近 60 拍（约 24 秒）的瞬时速度，单位 B/s，用来画速度曲线。
    // 用户最在意「传久了会不会掉速」，一条曲线比数字直观得多。
    val speedHist = mutableStateListOf<Double>()
    var speedPeak by mutableStateOf(0.0)
    var speedAvg by mutableStateOf(0.0)
    var localIPs by mutableStateOf(listOf<String>())
    var running by mutableStateOf(false)
    // usbPeer：PC 通过 adb reverse 给本机开了一条 USB 隧道时，这里是一台
    // 虚拟设备「USB 直连」，地址固定 127.0.0.1:45001。连它就走 USB 线。
    var usbPeer by mutableStateOf<Peer?>(null)
    private var usbProbeThread: Thread? = null
    private var speedThread: Thread? = null

    private var discovery: Discovery? = null
    private var receiver: Receiver? = null
    private val recvCancelled = AtomicBoolean(false)
    private var jobSeq = 0L
    private var pollThread: Thread? = null
    private val uiHandler = Handler(Looper.getMainLooper())

    fun init(ctx: Context) {
        if (appCtx != null) return
        appCtx = ctx.applicationContext
        val prefs = ctx.getSharedPreferences("fishsend", Context.MODE_PRIVATE)
        deviceId = prefs.getString("id", null) ?: UUID.randomUUID().toString().also {
            prefs.edit().putString("id", it).apply()
        }
        deviceName = prefs.getString("name", android.os.Build.MODEL ?: "android") ?: "android"
        lanes = prefs.getInt("lanes", 8)
        chunkKB = prefs.getInt("chunkKB", 2048)
        strictHash = prefs.getBoolean("strict", false)
        usbDual = prefs.getBoolean("usbDual", true)
        // 用户手动指定过自定义接收目录就用他自己的；否则默认固定为公共目录 Download/yysend。
        // 旧版本在缺权限时保存过 Android/data/.../received 兜底路径，这里会自动迁移回公共目录。
        val saved = prefs.getString("recvDir", null)
        val userCustom = prefs.getBoolean("recvDirUserSet", false)
        receiveDirPath = if (!saved.isNullOrBlank() && userCustom) {
            saved
        } else {
            Files.receiveDir(ctx).path
        }
        theme = prefs.getString("theme", "ocean") ?: "ocean"
        History.init(ctx)
        // 传输核心通过这个回调把「本地网卡 IP」映射到 2.4G / 5G 频段。
        com.fishsend.transfer.wifiBandResolver = { ip -> wifiBandForIp(ip) }
        refreshWifiInfo()
        // logcat 在 OPPO 上会被系统通知刷没，出事后回头查不到异常文本。
        // 这里把落盘日志的目录定下来（getExternalFilesDir，adb 能直接拉）。
        DbgLog.init(ctx)
        // WiFi Direct（Android↔Android 直连）管理器；收到广播后才能搜索/建组。
        P2pShare.init(ctx)
        // USB Host（C to C 直连）：监听 USB 插拔，对方开 USB 调试并授权后自动连 ADB。
        UsbAdbHost.init(ctx)
    }

    fun saveSettings() {
        val ctx = appCtx ?: return
        ctx.getSharedPreferences("fishsend", Context.MODE_PRIVATE).edit()
            .putString("name", deviceName).putInt("lanes", lanes).putInt("chunkKB", chunkKB)
            .putBoolean("strict", strictHash)
            .putBoolean("usbDual", usbDual)
            .putString("recvDir", receiveDirPath).putString("theme", theme).apply()
    }

    /**
     * 切换接收目录：先建好并试写一个探针文件，确认能写才生效。
     * 返回 null 表示成功，否则是错误说明。
     */
    fun setReceiveDir(path: String): String? {
        val p = path.trim()
        if (p.isEmpty()) return "目录不能为空"
        val d = java.io.File(p)
        try {
            if (!d.exists() && !d.mkdirs()) return "无法创建目录：$p"
            if (!d.isDirectory) return "不是目录：$p"
            val probe = java.io.File(d, ".fs-write-probe")
            probe.writeText("ok")
            probe.delete()
        } catch (e: Exception) {
            return "目录不可写：${e.message ?: p}"
        }
        val changed = receiveDirPath != d.absolutePath
        receiveDirPath = d.absolutePath
        saveSettings()
        appCtx?.getSharedPreferences("fishsend", Context.MODE_PRIVATE)
            ?.edit()?.putBoolean("recvDirUserSet", true)?.apply()
        // 接收端已经启动的话要重启才能换目录
        if (changed && running) {
            if (recv.active) return "正在接收，等这次收完再改"
            restartReceiver()
        }
        return null
    }

    /** 用新目录重启接收端（端口尽量沿用原来的）。 */
    private fun restartReceiver() {
        val ctx = appCtx ?: return
        receiver?.let { r -> try { r.stop() } catch (_: Exception) {} }
        receiver = null
        val r = Receiver(ReceiveOptions(
            dir = receiveDirPath, port = recvPort, deviceName = deviceName, chunkSize = chunkKB * 1024,
            progress = { st -> onRecvStats(st) },
            onSessionDone = { man, ok, files, bytes, elapsedMs -> onRecvDone(man.rootName, ok, files, bytes, elapsedMs) },
        ))
        try { r.listen(); recvPort = r.boundPort } catch (e: Exception) { recvPort = 0 }
        receiver = r
        Thread { try { r.serve(recvCancelled) } catch (_: Exception) {} }.apply { isDaemon = true; start() }
        Log.i("FishSend", "receiver restarted on dir=$receiveDirPath port=$recvPort")
    }

    private fun onRecvDone(rootName: String, ok: Boolean, files: Int, bytes: Long, elapsedMs: Long) {
        recv.summary = if (ok) "完成：$files 个文件，${fmtMB(bytes)}，${elapsedMs}ms" else "接收失败"
        recv.active = false
        val mbps = if (elapsedMs > 0) bytes / 1e6 / (elapsedMs / 1000.0) else 0.0
        // peer 记发送方设备名，rootName 记这次传的东西叫什么（可能是个文件名）。
        val who = recv.peer.ifBlank { "未知设备" }
        val what = rootName.ifBlank { who }
        History.add(HistEntry(
            kind = "recv", peer = who, rootName = what, files = files,
            bytes = bytes, elapsedMs = elapsedMs, avgMBps = mbps, ok = ok,
            dir = receiveDirPath,
        ))
    }

    fun start() {
        if (running) return
        val ctx = appCtx ?: return
        running = true
        recvCancelled.set(false)
        // receiver
        val r = Receiver(ReceiveOptions(
            dir = receiveDirPath, port = recvPort, deviceName = deviceName, chunkSize = chunkKB * 1024,
            progress = { st -> onRecvStats(st) },
            onSessionDone = { man, ok, files, bytes, elapsedMs -> onRecvDone(man.rootName, ok, files, bytes, elapsedMs) },
        ))
        try { r.listen(); recvPort = r.boundPort } catch (e: Exception) { recvPort = 0 }
        receiver = r
        Thread { try { r.serve(recvCancelled) } catch (_: Exception) {} }.apply { isDaemon = true; start() }
        // discovery
        val d = Discovery(Announce(deviceName, "android", recvPort, deviceId), ctx)
        try { d.start() } catch (_: Exception) {}
        discovery = d
        localIPs = Discovery.localIPv4s()
        // peer poll
        pollThread = Thread {
            while (running) {
                try { Thread.sleep(1000) } catch (_: InterruptedException) { return@Thread }
                peers.clear(); peers.addAll(mergedPeers())
                peersVersion++
                refreshWifiInfo()
            }
        }.apply { isDaemon = true; start() }
        // 速度采样：每 400ms 记一拍当前速度，喂给速度曲线。传输中记真实速度，
        // 空闲记 0，曲线会自己掉下来——「速度是不是稳」一眼就能看出来。
        speedThread = Thread {
            while (running) {
                try { Thread.sleep(400) } catch (_: InterruptedException) { return@Thread }
                sampleSpeed()
            }
        }.apply { isDaemon = true; start() }
        // USB 反向隧道探测：PC 端会 adb reverse 出 127.0.0.1:45001，
        // 这里每隔 2 秒试连一次，通了就记为 usbPeer，发送时自动追加为一条
        // 加速链路（不再在设备列表里单独展示成一个可选设备）。
        usbProbeThread = Thread {
            while (running) {
                val ok = probeUsbTunnel()
                val cur = usbPeer
                if (ok && cur == null) {
                    usbPeer = Peer(
                        Announce("USB 直连", "win", USB_DEV_PORT, "usb-reverse"),
                        "127.0.0.1:$USB_DEV_PORT", "127.0.0.1", System.currentTimeMillis(),
                    )
                } else if (!ok && cur != null) {
                    usbPeer = null
                }
                try { Thread.sleep(2000) } catch (_: InterruptedException) { return@Thread }
            }
        }.apply { isDaemon = true; start() }
    }

    /** 频率 MHz -> "24" / "5" / "6" / ""。 */
    private fun wifiBandOfFreq(freq: Int): String = when {
        freq in 2400..2500 -> "24"
        freq in 4900..5900 -> "5"
        freq >= 5925 -> "6"
        else -> ""
    }

    /** 刷新当前主 WiFi 连接的频段（用于连接状态条）。 */
    private fun refreshWifiInfo() {
        val ctx = appCtx ?: return
        try {
            var f = 0
            var ls = 0
            val cm = ctx.getSystemService(Context.CONNECTIVITY_SERVICE) as? android.net.ConnectivityManager
            if (android.os.Build.VERSION.SDK_INT >= 29 && cm != null) {
                val caps = cm.getNetworkCapabilities(cm.activeNetwork)
                if (caps != null && caps.hasTransport(android.net.NetworkCapabilities.TRANSPORT_WIFI)) {
                    val wi = caps.transportInfo as? android.net.wifi.WifiInfo
                    f = wi?.frequency ?: 0
                    ls = wi?.linkSpeed ?: 0
                }
                // 主活动网络可能是蜂窝（手机同时开热点/双 WiFi 时）；再扫一遍所有 WiFi 网络。
                if (f == 0) {
                    for (n in cm.allNetworks) {
                        val c2 = cm.getNetworkCapabilities(n) ?: continue
                        if (!c2.hasTransport(android.net.NetworkCapabilities.TRANSPORT_WIFI)) continue
                        val wi2 = c2.transportInfo as? android.net.wifi.WifiInfo ?: continue
                        if (wi2.frequency > 0) { f = wi2.frequency; ls = wi2.linkSpeed; break }
                    }
                }
            }
            if (f == 0) {
                val wm = ctx.getSystemService(Context.WIFI_SERVICE) as? android.net.wifi.WifiManager
                if (wm != null && wm.isWifiEnabled) {
                    f = wm.connectionInfo?.frequency ?: 0
                    ls = wm.connectionInfo?.linkSpeed ?: 0
                }
            }
            wifiFreqMhz = f
            wifiBand = wifiBandOfFreq(f)
            wifiLinkSpeedMbps = if (ls > 0) ls else 0
            // 对端（电脑）如果是连在本机热点上：按实际路由到对端的源 IP 判断，
            // 它落在热点网卡上就说明传输走的是热点直连，而不是主 WiFi 客户端。
            var hd = false
            try {
                val apIps = hotspotIPv4s()
                if (apIps.isNotEmpty()) {
                    for (p in peers) {
                        val src = routeSourceIp(p.ip)
                        if (src.isNotEmpty() && apIps.contains(src)) { hd = true; break }
                    }
                }
            } catch (_: Exception) {}
            hotspotDirect = hd
            // 低速 WiFi（<400 Mbps）且不是热点直连时，自动尝试 WiFi Direct 直连：
            // 只匹配已知 YYsend 设备名，并用 P2P 地址做先后裁决，避免误连和两端同时抢。
            if (!hotspotDirect && !P2pShare.connected && !P2pShare.connecting &&
                wifiBand.isNotBlank() && wifiLinkSpeedMbps in 1..399
            ) {
                P2pShare.considerAuto(
                    peers.filter { it.announce.type != "p2p" }.map { it.announce.name }
                )
            }
        } catch (_: Exception) {}
    }

    /** 列出手机热点网卡的 IPv4 地址（ap0 / swlan0 / softap0 等命名）。 */
    private fun hotspotIPv4s(): List<String> {
        val out = ArrayList<String>()
        try {
            val ifaces = java.net.NetworkInterface.getNetworkInterfaces() ?: return out
            while (ifaces.hasMoreElements()) {
                val ni = ifaces.nextElement()
                if (!ni.isUp || ni.isLoopback) continue
                val n = ni.name.lowercase()
                if (!(n.startsWith("ap") || n.startsWith("swlan") || n.startsWith("softap"))) continue
                val addrs = ni.inetAddresses
                while (addrs.hasMoreElements()) {
                    val a = addrs.nextElement()
                    if (a is java.net.Inet4Address && !a.isLoopbackAddress) out.add(a.hostAddress ?: "")
                }
            }
        } catch (_: Exception) {}
        return out
    }

    /** 不实际发包：对远端 IP 做一次 UDP connect，取内核选出的源 IP（即实际会用的本机网卡）。 */
    private fun routeSourceIp(remoteIp: String): String {
        return try {
            java.net.DatagramSocket().use { s ->
                s.connect(java.net.InetSocketAddress(remoteIp, 42990))
                s.localAddress?.hostAddress ?: ""
            }
        } catch (_: Exception) { "" }
    }

    /**
     * 给本地 socket 的源 IP 找它属于哪个 WiFi 频段。发送/接收热路径只会在
     * 建立 lane 时调用一次。遍历 ConnectivityManager 里的所有 WiFi 网络，
     * 用 LinkProperties 匹配本地 IP，再读 WifiInfo.frequency（Android 10+）。
     */
    private fun wifiBandForIp(ip: String): String {
        val ctx = appCtx ?: return ""
        try {
            val cm = ctx.getSystemService(Context.CONNECTIVITY_SERVICE) as? android.net.ConnectivityManager ?: return ""
            if (android.os.Build.VERSION.SDK_INT >= 29) {
                for (n in cm.allNetworks) {
                    val caps = cm.getNetworkCapabilities(n) ?: continue
                    if (!caps.hasTransport(android.net.NetworkCapabilities.TRANSPORT_WIFI)) continue
                    val lp = cm.getLinkProperties(n) ?: continue
                    var match = false
                    for (la in lp.linkAddresses) {
                        val h = la.address.hostAddress?.substringBefore('%') ?: continue
                        if (h == ip) { match = true; break }
                    }
                    if (!match) continue
                    val wi = caps.transportInfo as? android.net.wifi.WifiInfo ?: continue
                    val b = wifiBandOfFreq(wi.frequency)
                    if (b.isNotEmpty()) return b
                }
            }
        } catch (_: Exception) {}
        // 手机开热点（ap0）或厂商双 WLAN 时，ConnectivityManager 只列主客户端
        // WiFi（wlan0），热点接口的 IP 不在任何 Network 的 LinkProperties 里，
        // 所以匹配不到时用主 WiFi 的频段兜底（常见热点与客户端同频段，5G/5G）。
        // 至少不会让全部 WiFi 流量掉进「未知频段」导致分速全 0。
        if (wifiBand.isNotEmpty()) return wifiBand
        return ""
    }

    /** 试连本机 45001（PC 用 adb reverse 开出来的端口），通则说明 USB 通道可用。 */
    private fun probeUsbTunnel(): Boolean {
        return try {
            java.net.Socket().use { s ->
                s.connect(java.net.InetSocketAddress("127.0.0.1", USB_DEV_PORT), 400)
                true
            }
        } catch (_: Exception) {
            false
        }
    }

    /** 采一拍当前速度进曲线缓冲。发送优先，其次接收，都没有就记 0。 */
    private fun sampleSpeed() {
        var v = 0.0
        for (j in jobs) {
            if ((j.state == JobState.SENDING || j.state == JobState.WALKING) && j.speedBps > v) {
                v = j.speedBps
            }
        }
        if (v <= 0.0 && recv.active && recv.speedBps > v) {
            v = recv.speedBps
        }
        // UI 线程改 speedHist，避免后台采样线程与 Compose 绘制同时读写同一个
        // SnapshotStateList —— 之前传到一半闪退就是 IndexOutOfBounds(59,59)。
        uiHandler.post {
            if (!running) return@post
            if (speedHist.size >= 60) speedHist.removeAt(0)
            speedHist.add(v)
            var peak = 0.0
            var sum = 0.0
            var cnt = 0
            for (x in speedHist) {
                if (x > peak) peak = x
                // 平均只算有数据的采样，不把曲线里空闲/尚未起速的 0 采样算进去。
                if (x > 0.0) { sum += x; cnt++ }
            }
            speedPeak = peak
            speedAvg = if (cnt > 0) sum / cnt else 0.0
        }
    }

    /** 清空曲线（开始新一次传输时调）。 */
    fun resetSpeedHist() {
        speedHist.clear()
        speedPeak = 0.0
        speedAvg = 0.0
    }

    /**
     * 预计剩余时间文案。传大文件时用户最想知道还要等多久；
     * 用非零采样均值估速，比瞬时值稳，ETA 不会乱跳。
     */
    fun etaText(): String {
        var remain = 0L
        var done = 0L
        for (j in jobs) {
            if (j.state == JobState.SENDING || j.state == JobState.WALKING) {
                remain = j.totalBytes - j.sentBytes
                done = j.sentBytes
            }
        }
        if (remain <= 0 && recv.active) {
            remain = recv.totalBytes - recv.recvBytes
            done = recv.recvBytes
        }
        if (remain <= 0 || done <= 0) return ""
        var sum = 0.0
        var n = 0
        for (v in speedHist) {
            if (v > 0) { sum += v; n++ }
        }
        if (n == 0) return ""
        val avg = sum / n
        if (avg <= 1.0) return ""
        val sec = remain / avg
        return when {
            sec < 1 -> "马上完成"
            sec < 60 -> "约剩 ${sec.toInt()} 秒"
            sec < 3600 -> "约剩 ${(sec / 60).toInt()} 分 ${(sec % 60).toInt()} 秒"
            else -> "约剩 ${(sec / 3600).toInt()} 小时 ${((sec % 3600) / 60).toInt()} 分"
        }
    }

    /** 手动重试 USB 隧道（刚插上线时点一下）。 */
    fun refreshUsbPeer() {        val ok = probeUsbTunnel()
        usbPeer = if (ok) Peer(
            Announce("USB 直连", "win", USB_DEV_PORT, "usb-reverse"),
            "127.0.0.1:$USB_DEV_PORT", "127.0.0.1", System.currentTimeMillis(),
        ) else null
    }

    fun stop() {
        running = false
        recvCancelled.set(true)
        discovery?.stop(); discovery = null
        receiver?.stop(); receiver = null
        pollThread?.interrupt(); pollThread = null
        speedThread?.interrupt(); speedThread = null
        usbProbeThread?.interrupt(); usbProbeThread = null
        peers.clear()
        usbPeer = null
    }

    /** 刷新：立刻发一轮组播 + 广播 + 单播探测，别等 2 秒节拍。 */
    fun refreshPeers() {
        discovery?.refresh()
        peers.clear(); peers.addAll(mergedPeers())
        peersVersion++
    }

    /**
     * 合并虚拟 Peer：USB 直连（C to C）连上时，把它的本地 ADB 代理地址和同一台手机的
     * P2P / 局域网地址合并到同一个 Peer 的 addrs 里，发送端就能同时走 USB 直连 + WiFi 多轨，
     * 统计也会分别计入 USB 和 5G/2.4G。
     */
    private fun mergedPeers(): List<Peer> {
        val base = discovery?.peers() ?: emptyList()
        val out = ArrayList<Peer>(base)
        val p2p = P2pShare.virtualPeer(recvPort)
        val usb = UsbAdbHost.virtualPeer()
        if (usb != null) {
            val addrs = ArrayList<String>()
            // usb.addrs 里除了本地 ADB 代理，还包含经 ADB shell 查到的对方 p2p/wlan 地址。
            addrs.addAll(usb.addrs)
            p2p?.let { addrs.addAll(it.addrs) }
            val nm = UsbAdbHost.deviceName.trim().lowercase()
            if (nm.isNotEmpty()) {
                for (p in base) {
                    val x = p.announce.name.trim().lowercase()
                    if (x.isNotEmpty() && (x == nm || x.contains(nm) || nm.contains(x))) addrs.addAll(p.addrs)
                }
            }
            // P2P 可用时不再同时带校园网/路由器 wlan 地址：两者共用同一颗 WiFi 芯片，
            // 实测 USB + P2P(192.168.49.x) + wlan(10.x) 平均 85 MB/s，反而低于纯 P2P 的 104–105 MB/s。
            // 保留 USB + P2P；只有没有 P2P 地址时才用 wlan 作为 WiFi 轨。
            val uniq = addrs.distinct()
            fun hostOf(a: String) = a.substringBefore(':')
            val hasP2p = uniq.any { hostOf(it).startsWith("192.168.49.") }
            val selected = if (hasP2p) {
                uniq.filter { val h = hostOf(it); h == "127.0.0.1" || h == "localhost" || h.startsWith("192.168.49.") }
            } else {
                uniq
            }
            val combined = Peer(
                Announce(usb.announce.name, usb.announce.type, usb.announce.port, usb.announce.id),
                usb.addr, usb.ip, usb.lastSeen, selected,
            )
            out.add(combined)
        } else {
            p2p?.let { out.add(it) }
        }
        return out
    }

    /**
     * 用户主动停止当前接收（界面上「停止接收」按钮）。
     *
     * 只中断正在传的会话，监听还在 —— 别人想再发随时能连上。
     * 已收到的部分会保留续传位图，对端下次发同一个东西能接着传。
     */
    fun stopReceiving(keep: Boolean = true) {
        receiver?.abortAll(keep)
        recv.active = false
        recv.summary = if (keep) "已停止接收（已保留已传部分，未完成的可续传）"
        else "已停止接收（已删除本次接收的文件）"
        recv.speedBps = 0.0
        recv.usbSpeedBps = 0.0
        recv.wifiSpeedBps = 0.0
        recv.wifi24SpeedBps = 0.0
        recv.wifi5SpeedBps = 0.0
    }

    private fun onRecvStats(st: SendStats) {
        if (st.phase == "receiving") {
            recv.active = true
            recv.peer = st.peer
            recv.totalBytes = st.totalBytes
            recv.recvBytes = st.sentBytes
            recv.totalFiles = st.totalFiles
            recv.doneFiles = st.doneFiles
            recv.speedBps = st.speedBps
            recv.usbSpeedBps = st.usbSpeedBps
            recv.wifiSpeedBps = st.wifiSpeedBps
            recv.wifi24SpeedBps = st.wifi24SpeedBps
            recv.wifi5SpeedBps = st.wifi5SpeedBps
            recv.elapsedMs = st.elapsedMs
        } else if (st.phase == "done") {
            // 收完了要把 active 落下，否则卡片一直挂着「接收中」和最后那点速度。
            recv.recvBytes = st.sentBytes
            recv.doneFiles = st.doneFiles
            recv.speedBps = 0.0
            recv.usbSpeedBps = 0.0
            recv.wifiSpeedBps = 0.0
            recv.wifi24SpeedBps = 0.0
            recv.wifi5SpeedBps = 0.0
            recv.active = false
        } else if (st.phase == "canceled") {
            // 发送端取消/断线：立刻停表，已收部分保留（下次可续传）。
            recv.recvBytes = st.sentBytes
            recv.doneFiles = st.doneFiles
            recv.speedBps = 0.0
            recv.usbSpeedBps = 0.0
            recv.wifiSpeedBps = 0.0
            recv.wifi24SpeedBps = 0.0
            recv.wifi5SpeedBps = 0.0
            recv.active = false
            val who = st.peer.ifBlank { recv.peer }
            recv.summary = if (who.isBlank()) "对方已取消传输" else "$who 取消了传输，已收部分保留可续传"
        }
    }

    /** Send a SAF tree to a peer. Runs walking + transfer on a background thread. */
    fun sendTree(treeUri: android.net.Uri, addr: String, peerName: String) {
        val ctx = appCtx ?: run {
            Log.e("FishSend", "sendTree: appCtx 还没初始化，放弃")
            return
        }
        Log.i("FishSend", "sendTree trigger: uri=$treeUri addr=$addr")
        val job = newJob(peerName, addr)
        Thread {
            try {
                val (rootName, items) = Files.fromTreeUri(ctx, treeUri)
                val total = Files.totalSize(items)
                job.rootName = rootName; job.fileCount = items.size; job.totalBytes = total
                Log.i("FishSend", "sendTree walked: root=$rootName files=${items.size} bytes=$total")
                if (items.none { !it.isDir }) {
                    job.state = JobState.ERROR
                    job.error = "这个目录里没有可发送的文件"
                    return@Thread
                }
                runSend(job, addr, rootName, items, total)
            } catch (e: Exception) {
                Log.e("FishSend", "sendTree walk error", e)
                job.state = JobState.ERROR; job.error = e.message ?: e.javaClass.simpleName
            }
        }.apply { isDaemon = true; start() }
    }

    fun sendPaths(paths: List<String>, addr: String, peerName: String) {
        Log.i("FishSend", "sendPaths trigger: paths=$paths addr=$addr")
        val job = newJob(peerName, addr)
        Thread {
            try {
                val (rootName, items) = Files.fromPaths(paths, appCtx)
                val total = Files.totalSize(items)
                job.rootName = rootName; job.fileCount = items.size; job.totalBytes = total
                Log.i("FishSend", "sendPaths walked: root=$rootName files=${items.size} bytes=$total")
                runSend(job, addr, rootName, items, total)
            } catch (e: Exception) {
                Log.e("FishSend", "sendPaths walk error", e)
                job.state = JobState.ERROR; job.error = e.message ?: "error"
            } finally {
                clearStaging()
            }
        }.apply { isDaemon = true; start() }
    }

    /**
     * 发送已经构建好的 items（文件管理器式选择器走这条路）。
     *
     * 和 sendPaths 的区别：调用方已经把目录遍历完了（在 Compose 侧同步做，
     * 因为用户就在看那个目录，文件数不会失控），这里只负责开一个后台线程去发。
     */
    fun sendItems(items: List<SendItem>, rootName: String, addr: String, peerName: String) {
        Log.i("FishSend", "sendItems trigger: root=$rootName files=${items.size} addr=$addr")
        val job = newJob(peerName, addr)
        val total = Files.totalSize(items)
        job.rootName = rootName; job.fileCount = items.size; job.totalBytes = total
        Thread {
            try {
                runSend(job, addr, rootName, items, total)
            } catch (e: Exception) {
                Log.e("FishSend", "sendItems error", e)
                job.state = JobState.ERROR; job.error = e.message ?: "error"
            } finally {
                clearStaging()
            }
        }.apply { isDaemon = true; start() }
    }

    /**
     * 清掉 root 复制出来的临时副本（`files/staging`）。
     *
     * 分区存储里的文件只能先让 root `cp` 一份到我们私有目录才读得到，那是最多几 GB 的
     * 实打实磁盘占用。发完就删，否则每发一次大文件就永久多吃一份空间。
     * 失败不报错 —— 删缓存失败不该影响「文件已发成功」这个结果。
     */
    private fun clearStaging() {
        val ctx = appCtx ?: return
        runCatching {
            val dir = java.io.File(ctx.getExternalFilesDir(null) ?: ctx.filesDir, "staging")
            RootShell.clearStaging(dir)
        }
    }

    /**
     * 从 content:// 分享 URI 直接发送（不落缓存副本）。
     *
     * 老路径是 MainActivity.realPath() 在主线程 copyTo 整个文件到 cacheDir 再发，
     * 几百 MB 必然 ANR。这里所有重活（query 元数据、开 fd、发送）都在后台线程。
     */
    fun sendContentUris(uris: List<android.net.Uri>, addr: String, peerName: String) {
        val ctx = appCtx ?: run {
            Log.e("FishSend", "sendContentUris: appCtx 还没初始化，放弃")
            return
        }
        Log.i("FishSend", "sendContentUris trigger: n=${uris.size} addr=$addr")
        val job = newJob(peerName, addr)
        Thread {
            val stageDir = java.io.File(ctx.cacheDir, "share_prep_${job.id}")
            val prepDone = AtomicBoolean(false)
            // 取消看门狗：若来源 App 的 provider 读取阻塞（网盘/云相册首次拉取等），关掉当前 channel
            // 把阻塞的 read 叫醒，避免「取消按了没反应」。
            var curChannel: java.nio.channels.FileChannel? = null
            val cancelWatch = Thread {
                while (!prepDone.get()) {
                    if (job.cancelled.get()) {
                        try { curChannel?.close() } catch (_: Exception) {}
                        return@Thread
                    }
                    try { Thread.sleep(100) } catch (_: InterruptedException) { return@Thread }
                }
            }.apply { isDaemon = true; start() }
            try {
                val (rootName, items0) = Files.fromContentUris(ctx, uris)
                val files = items0.filter { !it.isDir }
                val total = Files.totalSize(files)
                job.rootName = rootName; job.fileCount = files.size; job.totalBytes = total
                Log.i("FishSend", "sendContentUris walked: root=$rootName files=${files.size} bytes=$total")
                if (files.isEmpty()) {
                    job.state = JobState.ERROR
                    job.error = "没有可发送的文件"
                    return@Thread
                }
                // 关键修复：先把分享内容落到本地 cache 再发。
                // 来源 App 的 content:// 首次打开可能要等云端拉取/很慢，直接边传边读会让第一次发送
                // 传 1 秒左右就卡住；落到本地后发送不再依赖 provider，重试也立刻可用。
                if (stageDir.exists()) stageDir.deleteRecursively()
                stageDir.mkdirs()
                val staged = ArrayList<SendItem>(files.size)
                var copied = 0L
                files.forEachIndexed { idx, it ->
                    if (job.cancelled.get()) throw java.io.InterruptedIOException("cancelled")
                    job.rootName = "正在准备分享文件 ${idx + 1}/${files.size}"
                    val safeName = (idx + 1).toString() + "_" + (it.relPath.replace('/', '_').take(80))
                    val outFile = java.io.File(stageDir, safeName)
                    val src = it.openChannel()
                    curChannel = src
                    // 能随机读且大小对得上的来源直接发，不再复制一份缓存；
                    // 只有管道/不可 seek 的 content://（云相册、部分网盘）才需要先落到 cache。
                    var direct = false
                    try {
                        val fullSize = runCatching { src.size() }.getOrDefault(-1L)
                        if (it.size > 0 && fullSize == it.size) {
                            val probe = java.nio.ByteBuffer.allocate(1)
                            val n = runCatching { src.read(probe, 0) }.getOrDefault(-1)
                            if (n == 1 || (n == -1 && it.size == 0L)) direct = true
                        }
                    } catch (_: Exception) {}
                    if (direct) {
                        curChannel = null
                        runCatching { src.close() }
                        staged.add(it)
                        return@forEachIndexed
                    }
                    try {
                        java.io.FileOutputStream(outFile).channel.use { dst ->
                            val buf = java.nio.ByteBuffer.allocate(1 shl 20)
                            while (true) {
                                if (job.cancelled.get()) throw java.io.InterruptedIOException("cancelled")
                                buf.clear()
                                // content:// 的 provider 常返回管道 fd（不可 seek）：必须顺序 read(buf)，
                                // 带位置参数的 pread 在管道上会直接抛 ESPIPE/IOException（表现为分享后立刻失败）。
                                val n = src.read(buf)
                                if (n < 0) break
                                buf.flip()
                                while (buf.hasRemaining()) dst.write(buf)
                                copied += n
                                job.sentBytes = copied
                            }
                        }
                    } finally {
                        curChannel = null
                        runCatching { src.close() }
                    }
                    if (it.size > 0 && outFile.length() != it.size) {
                        throw java.io.IOException("分享内容读取不完整：${it.relPath} 期望 ${it.size} 字节，实际 ${outFile.length()} 字节")
                    }
                    staged.add(SendItem(it.relPath, outFile.length(), it.mtime, false) {
                        java.io.FileInputStream(outFile).channel
                    })
                }
                job.sentBytes = 0
                job.rootName = rootName
                DbgLog.i(appCtx, "sendContentUris prepared: ${staged.size} files (cache ${stageDir.path})")
                runSend(job, addr, rootName, staged, total)
            } catch (e: java.io.InterruptedIOException) {
                job.state = JobState.CANCELED
                job.error = "cancelled"
            } catch (e: java.nio.channels.ClosedChannelException) {
                job.state = if (job.cancelled.get()) JobState.CANCELED else JobState.ERROR
                job.error = if (job.cancelled.get()) "cancelled" else (e.message ?: "channel closed")
            } catch (e: Exception) {
                Log.e("FishSend", "sendContentUris walk error", e)
                DbgLog.e(appCtx, "sendContentUris error: ${e.javaClass.simpleName}: ${e.message}", e)
                job.state = if (job.cancelled.get()) JobState.CANCELED else JobState.ERROR
                job.error = e.message ?: e.javaClass.simpleName
            } finally {
                prepDone.set(true)
                runCatching { stageDir.deleteRecursively() }
            }
        }.apply { isDaemon = true; start() }
    }

    private fun runSend(job: SendJob, addr: String, rootName: String, items: List<SendItem>, total: Long) {
        job.state = JobState.SENDING
        // addr 支持多轨：逗号或 "+" 分隔的多个 host:port，都是同一台接收端 PC 的不同链路
        // （PC 的各网卡 IP、USB 经 adb reverse 的 127.0.0.1:port）。
        val endpoints = addr.split(',', '+')
            .map { it.trim() }
            .filter { it.isNotEmpty() }
            .map { tok ->
                val hp = tok.split(":")
                hp[0] to (if (hp.size > 1) hp[1].toInt() else Proto.DEFAULT_PORT)
            }
        Log.i("FishSend", "runSend start: addr=$addr endpoints=$endpoints lanes=$lanes files=${items.size}")
        DbgLog.i(appCtx, "runSend start addr=$addr endpoints=$endpoints lanes=$lanes files=${items.size} total=$total")
        discovery?.setBusy(true)
        try {
            val res: SendResult = Sender.sendMulti(endpoints, rootName, items, total,
                SenderOptions(lanes = lanes, strictHash = strictHash, deviceName = deviceName, chunkSize = chunkKB * 1024),
                job.cancelled,
                { st ->
                    job.sentBytes = st.sentBytes; job.doneFiles = st.doneFiles
                    job.speedBps = st.speedBps; job.elapsedMs = st.elapsedMs
                    job.usbSpeedBps = st.usbSpeedBps; job.wifiSpeedBps = st.wifiSpeedBps
                    job.wifi24SpeedBps = st.wifi24SpeedBps; job.wifi5SpeedBps = st.wifi5SpeedBps
                })
            job.avgMBps = res.avgMBps; job.elapsedMs = res.elapsedNs / 1_000_000
            // 显示收尾到 100%；实时进度由接收端回传，结束瞬间可能还差最后几百 ms 的消息。
            job.sentBytes = total
            job.doneFiles = res.files
            job.state = JobState.DONE
            History.add(HistEntry(
                kind = "send", peer = job.peerName, addr = addr, rootName = rootName,
                files = res.files, bytes = res.bytes, elapsedMs = job.elapsedMs,
                avgMBps = res.avgMBps, ok = true,
            ))
            Log.i("FishSend", "runSend DONE: files=${res.files} bytes=${res.bytes} avgMBps=${res.avgMBps} skipped=${res.skipped}")
            DbgLog.i(appCtx, "runSend DONE files=${res.files} bytes=${res.bytes} avgMBps=${res.avgMBps} skipped=${res.skipped}")
        } catch (e: Exception) {
            // 只有用户真的按了「取消」才算 CANCELED。Sender 内部错误以前会把
            // cancelled 置位，导致界面一律显示「已取消」，用户看不到失败原因。
            job.state = if (job.cancelled.get()) JobState.CANCELED else JobState.ERROR
            job.error = e.message ?: e.javaClass.simpleName
            Log.e("FishSend", "runSend ERROR: ${e.message}", e)
            // logcat 在 OPPO 上会被系统通知刷掉，出问题时早就滚没了。
            // 落一份到私有目录，出事后能直接 adb 拉出来看。
            DbgLog.e(appCtx, "runSend ERROR addr=$addr files=${items.size} total=$total", e)
        } finally {
            discovery?.setBusy(false)
        }
    }

    private fun newJob(peerName: String, addr: String): SendJob {
        val id = ++jobSeq
        val job = SendJob(id, peerName, addr)
        jobs.add(0, job)
        return job
    }

    fun cancelJob(id: Long) { jobs.find { it.id == id }?.cancelled?.set(true) }

    fun fmtMB(b: Long): String = if (b >= 1 shl 20) "%.1f MB".format(b / 1048576.0) else "%.1f KB".format(b / 1024.0)
    fun fmtSpeed(bps: Double): String = if (bps >= 1e6) "%.1f MB/s".format(bps / 1e6) else "%.0f KB/s".format(bps / 1e3)
}
