package com.fishsend.discovery

import android.Manifest
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.net.wifi.WpsInfo
import android.net.wifi.p2p.WifiP2pConfig
import android.net.wifi.p2p.WifiP2pDevice
import android.net.wifi.p2p.WifiP2pManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.content.ContextCompat
import java.io.File
import java.net.InetSocketAddress
import java.net.Socket
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

class P2pDeviceInfo(val name: String, val address: String, val status: Int)

/**
 * Android-to-Android Wi-Fi Direct (P2P) fast path.
 *
 * 两台手机/平板都在慢 WiFi（如校园网）时绕过 AP，发起方连到 GO 的 192.168.49.1，
 * 然后复用 YYsend 现有 TCP 多轨传输。发起方把 groupOwnerIntent 设为 0（尽量让对方
 * 当 GO），自己当 client，连上后直接把 groupOwnerIp:42990 当作虚拟 Peer 发送。
 *
 * 低速自动：Engine 在 WiFi 速率 <400 Mbps 且不是热点直连时调用 considerAuto()。
 * 只有 P2P 发现的设备名能匹配到已知 YYsend 局域网设备名时才自动连接，避免误连附近
 * 的电视/打印机；并用本机 P2P 地址与对端地址做先后裁决，避免两端同时发起。
 */
object P2pShare {
    private var manager: WifiP2pManager? = null
    private var channel: WifiP2pManager.Channel? = null
    private var appCtx: Context? = null
    private var receiver: BroadcastReceiver? = null
    private val handler = Handler(Looper.getMainLooper())
    private var searchToken = 0

    private var ownAddress = ""
    private var ownName = ""
    private var autoPeers: List<String> = emptyList()
    private var autoMode = false
    private var autoSuppressed = false
    private var lastAutoAt = 0L
    private var lastAutoConnectAddr = ""
    private var lastAutoConnectAt = 0L
    private var scanning = false

    var supported by mutableStateOf(true)
    var searching by mutableStateOf(false)
    var connecting by mutableStateOf(false)
    var connected by mutableStateOf(false)
    var isGroupOwner by mutableStateOf(false)
    var groupOwnerIp by mutableStateOf("")
    // 真正用来发送的 P2P 对端 IP：client 端是 groupOwnerIp；GO 端通过扫描 192.168.49.x:42990 得到。
    var peerIp by mutableStateOf("")
    var connectedName by mutableStateOf("")
    var message by mutableStateOf("")
    val devices = mutableStateListOf<P2pDeviceInfo>()

    fun init(ctx: Context) {
        if (appCtx != null) return
        appCtx = ctx.applicationContext
        val c = appCtx ?: return
        supported = c.packageManager.hasSystemFeature(PackageManager.FEATURE_WIFI_DIRECT)
        if (!supported) {
            message = "这台设备不支持 WiFi Direct"
            return
        }
        val m = c.getSystemService(Context.WIFI_P2P_SERVICE) as? WifiP2pManager
        if (m == null) {
            supported = false
            message = "系统没有 WiFi Direct 服务"
            return
        }
        manager = m
        channel = m.initialize(c, Looper.getMainLooper()) { channel = null }
        val filter = IntentFilter().apply {
            addAction(WifiP2pManager.WIFI_P2P_STATE_CHANGED_ACTION)
            addAction(WifiP2pManager.WIFI_P2P_PEERS_CHANGED_ACTION)
            addAction(WifiP2pManager.WIFI_P2P_CONNECTION_CHANGED_ACTION)
            addAction(WifiP2pManager.WIFI_P2P_THIS_DEVICE_CHANGED_ACTION)
        }
        val r = object : BroadcastReceiver() {
            override fun onReceive(context: Context?, intent: Intent?) {
                when (intent?.action) {
                    WifiP2pManager.WIFI_P2P_STATE_CHANGED_ACTION -> {
                        val st = intent.getIntExtra(WifiP2pManager.EXTRA_WIFI_STATE, -1)
                        if (st != WifiP2pManager.WIFI_P2P_STATE_ENABLED) {
                            searching = false
                            connecting = false
                            message = "系统 WiFi Direct 未开启（请打开 WiFi）"
                        }
                    }
                    WifiP2pManager.WIFI_P2P_PEERS_CHANGED_ACTION -> requestPeers()
                    WifiP2pManager.WIFI_P2P_CONNECTION_CHANGED_ACTION -> requestConnectionInfo()
                    WifiP2pManager.WIFI_P2P_THIS_DEVICE_CHANGED_ACTION -> {
                        readOwnDevice(intent)?.let { d ->
                            ownAddress = d.deviceAddress ?: ""
                            ownName = d.deviceName ?: ""
                        }
                    }
                }
            }
        }
        try {
            if (Build.VERSION.SDK_INT >= 33) c.registerReceiver(r, filter, Context.RECEIVER_NOT_EXPORTED)
            else c.registerReceiver(r, filter)
            receiver = r
        } catch (_: Exception) {}
        refreshOwnDevice()
        // 应用重装/重启时 P2P 组可能已经存在，不会再有 CONNECTION_CHANGED 广播；主动查一次。
        requestConnectionInfo()
    }

    @Suppress("DEPRECATION")
    private fun readOwnDevice(intent: Intent): WifiP2pDevice? {
        return if (Build.VERSION.SDK_INT >= 33) {
            intent.getParcelableExtra(WifiP2pManager.EXTRA_WIFI_P2P_DEVICE, WifiP2pDevice::class.java)
        } else {
            intent.getParcelableExtra(WifiP2pManager.EXTRA_WIFI_P2P_DEVICE)
        }
    }

    private fun refreshOwnDevice() {
        val m = manager ?: return
        val ch = channel ?: return
        if (Build.VERSION.SDK_INT < 29) return
        try {
            m.requestDeviceInfo(ch) { d ->
                if (d != null) {
                    ownAddress = d.deviceAddress ?: ""
                    ownName = d.deviceName ?: ""
                }
            }
        } catch (_: Exception) {}
    }

    fun hasPermission(): Boolean {
        val c = appCtx ?: return false
        if (Build.VERSION.SDK_INT >= 33) {
            return ContextCompat.checkSelfPermission(c, Manifest.permission.NEARBY_WIFI_DEVICES) == PackageManager.PERMISSION_GRANTED ||
                ContextCompat.checkSelfPermission(c, Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED
        }
        return ContextCompat.checkSelfPermission(c, Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED
    }

    /**
     * 低速网络自动入口：只在有已知 YYsend 对端名字、且权限已授予时尝试。
     * 20 秒最多触发一次，避免频繁扫描耗电。
     */
    fun considerAuto(peerNames: List<String>) {
        if (!supported || connected || connecting || searching || autoSuppressed) return
        if (!hasPermission()) return
        val names = peerNames.map { it.trim() }.filter { it.isNotEmpty() }.distinct()
        if (names.isEmpty()) return
        val now = System.currentTimeMillis()
        if (now - lastAutoAt < 20_000L) return
        lastAutoAt = now
        autoPeers = names
        autoMode = true
        discoverInternal(true)
    }

    /** 手动搜索按钮：清除自动连接抑制，并关闭自动匹配（用户自己选择设备）。 */
    fun discover() {
        autoMode = false
        autoSuppressed = false
        discoverInternal(false)
    }

    private fun discoverInternal(auto: Boolean) {
        val m = manager
        val ch = channel
        if (m == null || ch == null) {
            message = "WiFi Direct 还没准备好（请先打开 WiFi，稍后再点一次搜索）"
            searching = false
            return
        }
        if (!supported) return
        searching = true
        connecting = false
        message = if (auto) "检测到 WiFi 较慢，正在自动搜索附近设备…" else "正在搜索附近设备…"
        devices.clear()
        val token = ++searchToken
        handler.postDelayed({
            if (token == searchToken && searching && !connected) {
                searching = false
                if (devices.isEmpty()) {
                    message = if (autoMode) "低速网络自动 P2P：没有发现设备（对方也要打开 YYsend 并点一下「搜索」）"
                    else "没有发现 WiFi Direct 设备：让对方也打开 YYsend 并点一下「搜索」"
                } else if (!connecting) {
                    message = "发现 ${devices.size} 台 WiFi Direct 设备；发送方在列表里点「连接」"
                }
            }
        }, 15_000L)
        try {
            @Suppress("DEPRECATION")
            m.discoverPeers(ch, object : WifiP2pManager.ActionListener {
                override fun onSuccess() {
                    val prefix = if (autoMode) "低速网络自动 P2P：正在搜索" else "正在搜索"
                    message = "$prefix…让对方也打开 YYsend 并点一下「搜索」"
                }

                override fun onFailure(reason: Int) {
                    if (reason == WifiP2pManager.BUSY) {
                        message = if (autoMode) "低速网络自动 P2P：系统正在搜索附近设备…" else "正在搜索附近设备…"
                    } else {
                        searching = false
                        message = failureText(reason)
                    }
                }
            })
        } catch (_: SecurityException) {
            searching = false
            message = "缺少「附近设备 / 位置」权限，无法搜索 WiFi Direct 设备"
        }
    }

    /** 发起方点「连接」：本机尽量当 client，对方成为 Group Owner。 */
    fun connect(dev: P2pDeviceInfo) {
        autoMode = false
        autoSuppressed = false
        connectInternal(dev)
    }

    private fun connectInternal(dev: P2pDeviceInfo) {
        val m = manager
        val ch = channel
        if (m == null || ch == null) return
        if (connected) {
            message = "已经连着一台设备，先断开再换"
            return
        }
        connecting = true
        connectedName = dev.name
        message = "正在邀请 ${dev.name} 建立 WiFi Direct 直连…（对方点接受）"
        try {
            val cfg = WifiP2pConfig().apply {
                deviceAddress = dev.address
                wps.setup = WpsInfo.PBC
                groupOwnerIntent = 0 // 0 = 尽量让对方当 GO；本机当 client 连上后可直接发送
            }
            @Suppress("DEPRECATION")
            m.connect(ch, cfg, object : WifiP2pManager.ActionListener {
                override fun onSuccess() {
                    message = "已发送连接邀请，等待对方接受…"
                }

                override fun onFailure(reason: Int) {
                    connecting = false
                    message = if (reason == WifiP2pManager.BUSY) "WiFi Direct 正忙，请稍后再试"
                    else failureText(reason)
                }
            })
        } catch (_: SecurityException) {
            connecting = false
            message = "缺少「附近设备 / 位置」权限，无法建立 WiFi Direct 连接"
        }
    }

    fun disconnect() {
        autoMode = false
        autoSuppressed = true
        val m = manager
        val ch = channel
        if (m == null || ch == null) {
            resetLink("已断开 WiFi Direct")
            return
        }
        try {
            @Suppress("DEPRECATION")
            m.removeGroup(ch, object : WifiP2pManager.ActionListener {
                override fun onSuccess() = resetLink("已断开 WiFi Direct")
                override fun onFailure(reason: Int) = resetLink("已断开 WiFi Direct")
            })
        } catch (_: Exception) {
            resetLink("已断开 WiFi Direct")
        }
    }

    /**
     * 给 Engine 的虚拟 Peer：连上 P2P 且已知道对端 IP 时返回。
     * client 端用 groupOwnerIp；GO 端用扫描到的 client IP（Receiver 监听所有接口）。
     */
    fun virtualPeer(port: Int): Peer? {
        if (!connected || peerIp.isBlank()) return null
        val name = connectedName.ifBlank { "对方" }
        val announce = Announce("$name（P2P 直连）", "p2p", port, "p2p-$peerIp")
        return Peer(announce, "$peerIp:$port", peerIp, System.currentTimeMillis())
    }

    private fun requestPeers() {
        val m = manager ?: return
        val ch = channel ?: return
        try {
            @Suppress("DEPRECATION")
            m.requestPeers(ch) { peerList ->
                val list = peerList?.deviceList ?: emptyList()
                devices.clear()
                for (d in list) {
                    if (d.deviceAddress.isBlank()) continue
                    val nm = d.deviceName?.takeIf { it.isNotBlank() } ?: d.deviceAddress
                    devices.add(P2pDeviceInfo(nm, d.deviceAddress, d.status))
                }
                if (devices.isNotEmpty()) {
                    searching = false
                    if (!connecting && !connected) {
                        message = if (autoMode) "发现 ${devices.size} 台 WiFi Direct 设备（自动连接只匹配已知 YYsend 设备）"
                        else "发现 ${devices.size} 台 WiFi Direct 设备；发送方在列表里点「连接」"
                    }
                }
                if (autoMode) maybeAutoConnect()
            }
        } catch (_: SecurityException) {
            message = "缺少「附近设备 / 位置」权限，无法读取 WiFi Direct 设备列表"
        }
    }

    private fun maybeAutoConnect() {
        if (!autoMode || connected || connecting) return
        val cands = devices.filter { d ->
            d.status == WifiP2pDevice.AVAILABLE &&
                autoPeers.any { pn -> namesMatch(pn, d.name) }
        }
        if (cands.isEmpty()) return
        val d = cands.minByOrNull { it.address } ?: return
        // 先按系统设备名（WiFi Direct 广播名）做先后裁决，ownAddress 为空也能自动选一端发起；
        // 名字相同再用 P2P 地址兜底。地址/名字大的那台发起邀请，另一台等待，避免两端同时抢连接。
        val myName = ownName.ifBlank { android.os.Build.MODEL }.lowercase()
        val peerName = d.name.lowercase()
        if (myName.isNotEmpty() && peerName.isNotEmpty() && myName != peerName) {
            if (myName < peerName) return
        } else {
            val my = ownAddress.lowercase()
            if (my.isEmpty()) {
                refreshOwnDevice()
                return
            }
            if (d.address.isNotBlank() && my <= d.address.lowercase()) return
        }
        val now = System.currentTimeMillis()
        if (d.address == lastAutoConnectAddr && now - lastAutoConnectAt < 30_000L) return
        lastAutoConnectAddr = d.address
        lastAutoConnectAt = now
        message = "检测到 WiFi 较慢，自动 P2P 连接 ${d.name}…"
        connectInternal(d)
    }

    private fun namesMatch(peerName: String, p2pName: String): Boolean {
        val a = peerName.trim().lowercase()
        val b = p2pName.trim().lowercase()
        if (a.isEmpty() || b.isEmpty()) return false
        return a == b || a.contains(b) || b.contains(a)
    }

    private fun requestConnectionInfo() {
        val m = manager ?: return
        val ch = channel ?: return
        try {
            @Suppress("DEPRECATION")
            m.requestConnectionInfo(ch) { info -> applyInfo(info) }
        } catch (_: Exception) {}
    }

    private fun applyInfo(info: android.net.wifi.p2p.WifiP2pInfo?) {
        if (info == null || !info.groupFormed) {
            if (connected) message = "WiFi Direct 直连已断开"
            connected = false
            connecting = false
            isGroupOwner = false
            groupOwnerIp = ""
            peerIp = ""
            return
        }
        connected = true
        connecting = false
        searching = false
        autoMode = false
        isGroupOwner = info.isGroupOwner
        groupOwnerIp = info.groupOwnerAddress?.hostAddress ?: "192.168.49.1"
        val who = connectedName.ifBlank { "对方" }
        if (isGroupOwner) {
            peerIp = ""
            message = "已建立 WiFi Direct 直连（本机为 Group Owner），正在查找对端 YYsend…"
            scanP2pClient()
        } else {
            peerIp = groupOwnerIp
            message = "已连接 $who：已自动选中「$who（P2P 直连）」，选好内容点发送即可。"
        }
    }

    /** GO 端找 client 的 IP：先读 arp 表，读不到就并行探 192.168.49.2-254:42990。 */
    /** GO 端找不到对端时手动重新扫描。 */
    fun rescanPeer() {
        if (connected && isGroupOwner && peerIp.isBlank()) scanP2pClient()
    }

    private fun scanP2pClient() {
        if (scanning) return
        scanning = true
        Thread {
            var found = ""
            val base = groupOwnerIp.substringBeforeLast('.', "192.168.49")
            val port = 42990
            var attempt = 0
            while (attempt < 12 && found.isEmpty() && connected && isGroupOwner && peerIp.isEmpty()) {
                attempt++
                try {
                    val arp = File("/proc/net/arp")
                    if (arp.canRead()) {
                        for (line in arp.readLines()) {
                            val p = line.trim().split(Regex("\\s+"))
                            if (p.size >= 4 && p[0].startsWith(base + ".") && p[0] != groupOwnerIp && p[3] != "00:00:00:00:00:00") {
                                if (probePort(p[0], port)) { found = p[0]; break }
                            }
                        }
                    }
                } catch (_: Exception) {}
                if (found.isEmpty()) {
                    try {
                        val pool = Executors.newFixedThreadPool(16)
                        val latch = CountDownLatch(253)
                        val hit = AtomicReference("")
                        for (i in 2..254) {
                            val ip = "$base.$i"
                            pool.execute {
                                try {
                                    if (hit.get().isEmpty() && !Thread.currentThread().isInterrupted && probePort(ip, port)) {
                                        hit.compareAndSet("", ip)
                                    }
                                } finally {
                                    latch.countDown()
                                }
                            }
                        }
                        latch.await(4, TimeUnit.SECONDS)
                        pool.shutdownNow()
                        if (hit.get().isNotEmpty()) found = hit.get()
                    } catch (_: Exception) {}
                }
                if (found.isEmpty() && attempt < 12) {
                    try {
                        Thread.sleep(1500L)
                    } catch (_: InterruptedException) {
                        break
                    }
                }
            }
            val ip = found
            handler.post {
                scanning = false
                if (connected && isGroupOwner) {
                    if (ip.isNotEmpty()) {
                        peerIp = ip
                        message = "已连接到 P2P 对端（$ip）：已自动选中「对方（P2P 直连）」，选内容点发送即可。"
                    } else if (peerIp.isEmpty()) {
                        message = "已建立 WiFi Direct 直连，但没找到对方的 YYsend（对方需打开 YYsend 并保持前台）。可点「重新查找」。"
                    }
                }
            }
        }.apply { isDaemon = true; start() }
    }

    private fun probePort(ip: String, port: Int): Boolean {
        return try {
            Socket().use { s ->
                s.connect(InetSocketAddress(ip, port), 120)
                true
            }
        } catch (_: Exception) {
            false
        }
    }

    private fun resetLink(msg: String) {
        connected = false
        isGroupOwner = false
        groupOwnerIp = ""
        peerIp = ""
        connecting = false
        searching = false
        autoMode = false
        devices.clear()
        message = msg
    }

    private fun failureText(reason: Int): String = when (reason) {
        WifiP2pManager.P2P_UNSUPPORTED -> "当前设备不支持 WiFi Direct"
        WifiP2pManager.BUSY -> "系统 WiFi Direct 正忙，请稍后再试"
        WifiP2pManager.ERROR -> "操作失败（错误码 0）：请确认已开启 WiFi/定位，并授予「附近设备 / 位置」权限"
        else -> "操作失败（错误码 $reason）：请检查 WiFi/定位开关与附近设备权限"
    }
}
