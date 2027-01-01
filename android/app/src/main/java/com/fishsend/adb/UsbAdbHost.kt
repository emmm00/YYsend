// YYsend USB-C host (Android↔Android) — uses the MIT-licensed ADB transport in this package.
package com.fishsend.adb

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.hardware.usb.UsbConstants
import android.hardware.usb.UsbDevice
import android.hardware.usb.UsbInterface
import android.hardware.usb.UsbManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.app.PendingIntent
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.fishsend.discovery.Announce
import com.fishsend.discovery.Peer
import com.fishsend.core.DbgLog
import com.fishsend.core.Engine
import com.fishsend.core.RootShell
import java.io.File
import java.net.InetAddress
import java.net.Inet4Address
import java.net.NetworkInterface
import java.net.ServerSocket
import java.net.Socket

/**
 * USB Host (C-to-C) direct transfer for Android↔Android.
 *
 * 一台手机当 USB Host，把另一台手机当 ADB 设备：对方打开 USB 调试并在弹窗里允许后，
 * 本机用纯 Kotlin 的 ADB 客户端（来自 scrcpy-android）连上，然后给 YYsend 发送端开一个
 * 127.0.0.1 本地代理；每个代理连接都打开 adb 服务 "tcp:42990"（adbd 连对方本机 42990），
 * 所以现有的 YYsend 协议/接收端进度/历史全都原样复用。
 */
object UsbAdbHost {
    private const val ACTION_PERMISSION = "com.fishsend.usb.ADB_PERMISSION"
    private const val ACTION_USB_STATE = "android.hardware.usb.action.USB_STATE"
    private const val ADB_CLASS = 0xFF
    private const val ADB_SUBCLASS = 0x42
    private const val ADB_PROTOCOL = 0x01
    private const val TARGET_PORT = 42990

    private var appCtx: Context? = null
    private var usbManager: UsbManager? = null
    private var registered = false
    private val handler = Handler(Looper.getMainLooper())
    private var requestingFor: String? = null
    private var activeDeviceName: String? = null

    private var connection: AdbConnection? = null
    private var server: ServerSocket? = null
    private var acceptThread: Thread? = null

    var supported by mutableStateOf(true)
    var attached by mutableStateOf(false)
    var adbDetected by mutableStateOf(false)
    var connecting by mutableStateOf(false)
    var connected by mutableStateOf(false)
    var proxyPort by mutableStateOf(0)
    var usbSpeedMbps by mutableStateOf(0)
    var usbSpeedText by mutableStateOf("")
    // 本机作为被连接方（设备端）时，系统 USB_STATE 广播会告诉我们当前是否连着主机且开启了 adb。
    var deviceUsbConnected by mutableStateOf(false)
    var deviceName by mutableStateOf("")
    // 通过 ADB shell 查到的对方 WiFi/P2P IPv4（192.168.49.100、10.x 等），
    // 与本机在同一网段的才加入，作为 USB 代理之外的 WiFi 多轨端点。
    var peerIps by mutableStateOf(listOf<String>())
    // 软件切换 USB 主/从机：借 root 写 /sys/class/usb_role/*/role。
    var usbRole by mutableStateOf("")
    // null=检测中；false=没有 root（不显示切换按钮，只显示当前连接角色）；true=可切换
    var roleSupported by mutableStateOf<Boolean?>(null)
    var roleBusy by mutableStateOf(false)
    var roleMessage by mutableStateOf("")
    var message by mutableStateOf("用支持数据的 C to C 线连接另一台安卓；对方需要打开「USB 调试」，连接后请在对方手机点「允许 USB 调试」。")

    private const val DEFAULT_MSG = "用支持数据的 C to C 线连接另一台安卓；对方需要打开「USB 调试」，连接后请在对方手机点「允许 USB 调试」。"

    fun init(ctx: Context) {
        if (appCtx != null) return
        appCtx = ctx.applicationContext
        val c = appCtx ?: return
        supported = c.packageManager.hasSystemFeature(android.content.pm.PackageManager.FEATURE_USB_HOST)
        if (!supported) {
            message = "这台设备不支持 USB Host，无法 C to C 直连"
            return
        }
        usbManager = c.getSystemService(Context.USB_SERVICE) as? UsbManager
        if (usbManager == null) {
            supported = false
            message = "系统没有 USB 服务"
            return
        }
        val filter = IntentFilter().apply {
            addAction(UsbManager.ACTION_USB_DEVICE_ATTACHED)
            addAction(UsbManager.ACTION_USB_DEVICE_DETACHED)
            addAction(ACTION_USB_STATE)
            addAction(ACTION_PERMISSION)
        }
        val r = object : BroadcastReceiver() {
            override fun onReceive(context: Context?, intent: Intent?) {
                when (intent?.action) {
                    UsbManager.ACTION_USB_DEVICE_ATTACHED -> {
                        requestingFor = null
                        scan()
                    }
                    UsbManager.ACTION_USB_DEVICE_DETACHED -> {
                        requestingFor = null
                        disconnect()
                        scan()
                    }
                    ACTION_USB_STATE -> handleUsbState(intent)
                    ACTION_PERMISSION -> {
                        val dev: UsbDevice? = if (Build.VERSION.SDK_INT >= 33) {
                            intent.getParcelableExtra(UsbManager.EXTRA_DEVICE, UsbDevice::class.java)
                        } else {
                            @Suppress("DEPRECATION")
                            intent.getParcelableExtra(UsbManager.EXTRA_DEVICE)
                        }
                        if (intent.getBooleanExtra(UsbManager.EXTRA_PERMISSION_GRANTED, false)) {
                            requestingFor = null
                            if (dev != null) connect(dev) else scan()
                        } else {
                            // 保留 requestingFor，避免后台轮询每 1.5 秒重复弹权限框；手动「重新检测」会重置。
                            message = "USB 访问权限被拒绝：重新插拔数据线后可再授权一次"
                        }
                    }
                }
            }
        }
        try {
            val sticky = if (Build.VERSION.SDK_INT >= 33) c.registerReceiver(r, filter, Context.RECEIVER_EXPORTED)
            else c.registerReceiver(r, filter)
            if (sticky != null) handleUsbState(sticky)
            registered = true
        } catch (_: Exception) {}
        scan()
        // 对方后来才打开 USB 调试时不会有新的 USB 插拔广播，后台轮询自动检测。
        Thread {
            while (true) {
                try { Thread.sleep(1500L) } catch (_: InterruptedException) { break }
                if (!connected && !connecting) scan()
            }
        }.apply { isDaemon = true; start() }
        // 启动时后台识别当前 USB 角色和是否有 root：只读，不会改动正在使用的连接。
        Thread {
            val ok = RootShell.available()
            handler.post { if (roleSupported == null) roleSupported = ok }
            if (ok) {
                val r = RootShell.exec(ROLE_READ_CMD, 8)?.let { parseRole(it) } ?: ""
                if (r == "host" || r == "device") handler.post { usbRole = r }
            }
        }.apply { isDaemon = true; start() }
    }

    private fun handleUsbState(intent: Intent?) {
        if (intent == null) return
        val connectedNow = intent.getBooleanExtra("connected", false)
        val adbOn = try { intent.getBooleanExtra("adb", false) } catch (_: Exception) { false }
        handler.post {
            deviceUsbConnected = connectedNow && adbOn
            // 本机作为 USB 设备连着主机且开启了 adb：角色是从机。
            if (connectedNow && adbOn && !connected && !roleBusy) usbRole = "device"
        }
    }

    /** 手动「重新检测」：允许重新弹一次 USB 权限框。 */
    fun manualScan() {
        requestingFor = null
        scan()
    }

    /** 重新检查当前 USB 设备（供「重新检测」按钮/插拔广播调用）。 */
    fun scan() {
        val m = usbManager ?: return
        if (connected || connecting) return
        val c = appCtx ?: return
        val devices = try { m.deviceList.values.toList() } catch (_: Exception) { emptyList() }
        if (devices.isEmpty()) {
            handler.post {
                attached = false
                adbDetected = false
                if (!connected) message = DEFAULT_MSG
            }
            return
        }
        // 优先选带 ADB interface 的设备；没有就选第一个非 root hub 的设备提示去开调试。
        var adbDev: UsbDevice? = null
        var anyDev: UsbDevice? = null
        for (d in devices) {
            if (findAdbInterface(d) != null) { adbDev = d; break }
            if (anyDev == null) anyDev = d
        }
        val dev = adbDev
        if (dev == null) {
            val nm = anyDev?.let { describe(it) } ?: "USB 设备"
            handler.post {
                attached = true
                adbDetected = false
                deviceName = nm
                message = "检测到 USB 设备（$nm），但还没有 ADB 接口：请在对方手机打开「设置 → 开发者选项 → USB 调试」，然后重新插拔数据线。"
            }
            return
        }
        val nm = describe(dev)
        handler.post {
            attached = true
            adbDetected = true
            deviceName = nm
        }
        if (!m.hasPermission(dev)) {
            if (requestingFor == dev.deviceName) return
            requestingFor = dev.deviceName
            handler.post { message = "检测到已开启 USB 调试的设备（$nm），请允许 YYsend 访问该 USB 设备…" }
            try {
                val pi = PendingIntent.getBroadcast(
                    c, 0, Intent(ACTION_PERMISSION).setPackage(c.packageName),
                    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
                )
                m.requestPermission(dev, pi)
            } catch (_: Exception) {
                requestingFor = null
                handler.post { message = "请求 USB 权限失败，请重新插拔数据线" }
            }
        } else {
            connect(dev)
        }
    }

    private fun connect(dev: UsbDevice) {
        val c = appCtx ?: return
        val m = usbManager ?: return
        if (connected || connecting) return
        connecting = true
        handler.post { message = "正在建立 ADB 连接，请在对方手机点「允许 USB 调试」…" }
        Thread {
            try {
                val conn = AdbConnection.connectUsb(c, dev, m)
                val srv = ServerSocket(0, 32, InetAddress.getByName("127.0.0.1"))
                connection = conn
                server = srv
                val nm = describe(dev)
                val sp = detectUsbSpeed(dev)
                usbSpeedMbps = sp
                usbSpeedText = when {
                    sp <= 0 -> "USB 链路速率：无法读取（系统限制）"
                    sp <= 480 -> "USB 链路：USB 2.0（$sp Mbps）— 实际约 30–45 MB/s，加 C-to-C 双轨提升有限"
                    sp >= 20000 -> "USB 链路：USB 3.2（$sp Mbps）"
                    sp >= 10000 -> "USB 链路：USB 3.1 Gen2（$sp Mbps）"
                    sp >= 5000 -> "USB 链路：USB 3.0（$sp Mbps）"
                    else -> "USB 链路：$sp Mbps"
                }
                proxyPort = srv.localPort
                deviceName = nm
                connected = true
                usbRole = "host"
                connecting = false
                handler.post {
                    message = "USB 直连已连接（$nm）：已自动选中「$nm（USB 直连）」，选好内容点发送即可。"
                }
                acceptThread = Thread {
                    while (connected) {
                        val s = try { srv.accept() } catch (_: Exception) { break }
                        Thread { bridge(s, conn) }.apply { isDaemon = true; start() }
                    }
                }.apply { isDaemon = true; start() }
                Thread { queryPeerIps(conn) }.apply { isDaemon = true; start() }
            } catch (e: Exception) {
                runCatching { connection?.close() }
                connection = null
                handler.post {
                    connecting = false
                    message = "USB 直连失败：${e.message ?: e.javaClass.simpleName}。请确认对方已打开 USB 调试并在弹窗点允许后，重新插拔数据线。"
                }
            }
        }.apply { isDaemon = true; start() }
    }

    /** 本地代理的每条连接 → 一条 ADB 流 tcp:42990 → 对方 YYsend Receiver。 */
    private fun bridge(client: Socket, conn: AdbConnection) {
        var stream: AdbStream? = null
        try {
            stream = conn.open("tcp:$TARGET_PORT")
            val s = stream
            val inThread = Thread {
                try {
                    val buf = ByteArray(64 * 1024)
                    while (true) {
                        val n = client.getInputStream().read(buf)
                        if (n < 0) break
                        s.outputStream.write(buf, 0, n)
                    }
                } catch (_: Exception) {
                } finally {
                    runCatching { s.close() }
                    runCatching { client.close() }
                }
            }.apply { isDaemon = true; start() }
            val out = client.getOutputStream()
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = s.inputStream.read(buf)
                if (n < 0) break
                out.write(buf, 0, n)
                out.flush()
            }
            runCatching { inThread.interrupt() }
            runCatching { s.close() }
        } catch (_: Exception) {
        } finally {
            runCatching { stream?.close() }
            runCatching { client.close() }
        }
    }

    fun disconnect() {
        connected = false
        connecting = false
        proxyPort = 0
        usbSpeedMbps = 0
        usbSpeedText = ""
        peerIps = emptyList()
        runCatching { server?.close() }
        server = null
        runCatching { connection?.close() }
        connection = null
        handler.post { message = DEFAULT_MSG }
    }

    /** 给 Engine 的虚拟 Peer：USB 直连的本地代理地址 127.0.0.1:proxyPort。 */
    fun virtualPeer(): Peer? {
        if (!connected || proxyPort <= 0) return null
        val nm = deviceName.ifBlank { "对方" }
        val announce = Announce("$nm（USB 直连）", "usbhost", proxyPort, "usbhost-$proxyPort")
        val addrs = ArrayList<String>()
        addrs.add("127.0.0.1:$proxyPort")
        for (ip in peerIps) addrs.add("$ip:$TARGET_PORT")
        return Peer(announce, "127.0.0.1:$proxyPort", "127.0.0.1", System.currentTimeMillis(), addrs.distinct())
    }

    /** 当前 USB 角色：host=主机 / device=从机 / 空=未知。 */
    fun currentRole(): String {
        if (usbRole == "host" || usbRole == "device") return usbRole
        if (connected) return "host"
        if (deviceUsbConnected) return "device"
        return ""
    }

    private const val ROLE_READ_CMD =
        "for f in /sys/class/usb_role/*/role; do cat \"\$f\" 2>/dev/null; done; " +
            "dumpsys usb 2>/dev/null | grep -m1 -o 'data_role=[a-z]*'; true"

    private fun parseRole(lines: List<String>): String {
        for (raw in lines) {
            val s = raw.trim()
            if (s == "host" || s == "device" || s == "none") return s
            if (s.startsWith("data_role=")) {
                val v = s.substringAfter("data_role=").trim()
                if (v == "host" || v == "device" || v == "none") return v
            }
        }
        return ""
    }

    /**
     * 用软件按钮切换本机 USB 角色（USB 主机 ⇄ USB 从机）。
     *
     * Android 没有向普通 App 开放角色切换接口（UsbManager.setUsbRole 是系统 API），
     * 所以这里在已授权 root 的机型上直接写 sysfs usb_role 节点；没有 root 会给出明确提示，
     * 仍需用系统 OTG 设置或 OTG 转接头。切换后本机 USB 连接会短暂断开，属正常现象。
     */
    fun switchUsbRole() {
        if (roleBusy) return
        roleBusy = true
        roleMessage = "正在读取当前 USB 角色…"
        Thread {
            var newRole = ""
            var updateMessage = ""
            var switched = false
            var toDevice = false
            try {
                val before = RootShell.exec(ROLE_READ_CMD, 8)
                if (before == null) {
                    updateMessage = "读取 USB 角色失败：需要给 YYsend 授予 root 权限；没有 root 时请在系统 OTG/USB 设置里切换，或使用 OTG 转接头。"
                    return@Thread
                }
                val cur = parseRole(before)
                usbRole = cur
                if (cur != "host" && cur != "device") {
                    updateMessage = "无法确定当前 USB 角色（未知）。设备可能不支持 sysfs usb_role 切换。"
                    return@Thread
                }
                val target = if (cur == "host") "device" else "host"
                toDevice = target == "device"
                val writeCmd = "for f in /sys/class/usb_role/*/role; do echo $target > \"\$f\" 2>/dev/null; done; true"
                RootShell.exec(writeCmd, 8)
                Thread.sleep(1200)
                val after = RootShell.exec(ROLE_READ_CMD, 8)
                newRole = parseRole(after ?: emptyList())
                if (newRole == target) {
                    switched = true
                    updateMessage = if (target == "host")
                        "已切换为 USB 主机：请确认对方是从机并已开启 USB 调试，等待自动连接。"
                    else
                        "已切换为 USB 从机：要让本机发送，请在对方设备点「切为主机」，连接后由对方发起发送。"
                    DbgLog.i(appCtx, "USB role switched $cur -> $newRole")
                } else {
                    updateMessage = "切换未生效（当前=${newRole.ifBlank { "未知" }}）。可能被系统/USB 控制器拒绝，或需要重新插线。"
                    DbgLog.i(appCtx, "USB role switch failed cur=$cur target=$target after=$newRole")
                }
            } catch (e: Exception) {
                updateMessage = "切换 USB 角色失败：${e.message ?: e.javaClass.simpleName}"
            } finally {
                handler.post {
                    usbRole = newRole
                    roleMessage = updateMessage
                    roleBusy = false
                    if (switched && toDevice) {
                        // 从主机切到从机后本地 ADB 主机通道已失效，清掉旧状态；对方切主机后会重新枚举。
                        runCatching { disconnect() }
                        message = "USB 已切换为从机：请在对方设备点「切为主机」，连接后由对方发起发送。"
                    } else if (switched) {
                        message = "USB 已切换为主机：请确认对方是从机并已开启 USB 调试，等待自动连接。"
                    }
                }
            }
        }.apply { isDaemon = true; start() }
    }

    /**
     * USB 主机通过 ADB shell 问对方有哪些 wlan/p2p 地址。
     * 这样 USB 连上时不必等 P2P GO 扫描完，也不依赖设备名匹配；
     * 只有当对方地址和本机某个上网接口在同一网段时才加入（校园网客户端隔离的地址会被发送端探测剔除）。
     */
    private fun queryPeerIps(conn: AdbConnection) {
        for (attempt in 0 until 3) {
            if (!connected) return
            val found = queryPeerIpsOnce(conn)
            if (found.isNotEmpty()) {
                DbgLog.i(appCtx, "USB remote wifi ips=${found.joinToString(",")}")
                handler.post {
                    if (connected) {
                        peerIps = found
                        // 立刻把新地址并入 USB 直连 Peer，不等 1 秒轮询。
                        Engine.refreshPeers()
                    }
                }
                return
            }
            try { Thread.sleep(1500) } catch (_: InterruptedException) { return }
        }
        DbgLog.i(appCtx, "USB remote wifi ips: none")
    }

    private fun queryPeerIpsOnce(conn: AdbConnection): List<String> {
        var stream: AdbStream? = null
        return try {
            stream = conn.open("shell:ip -4 -o addr show scope global 2>/dev/null")
            val sb = StringBuilder()
            val buf = ByteArray(4096)
            val deadline = System.currentTimeMillis() + 3000
            while (System.currentTimeMillis() < deadline) {
                val n = stream.inputStream.read(buf)
                if (n < 0) break
                sb.append(String(buf, 0, n))
            }
            val local = localIpv4Subnets()
            val lines = sb.toString().split('\n')
            val re = Regex("^\\s*\\d+:\\s+(\\S+)\\s+inet\\s+(\\d+\\.\\d+\\.\\d+\\.\\d+)/(\\d+)")
            val p2p = ArrayList<String>()
            val wifi = ArrayList<String>()
            for (line in lines) {
                val m = re.find(line.trimEnd('\r')) ?: continue
                val itf = m.groupValues[1]
                val ip = m.groupValues[2]
                val isWifiItf = itf.startsWith("p2p") || itf.startsWith("wlan") ||
                    itf.startsWith("swlan") || itf.startsWith("ap")
                if (!isWifiItf) continue
                if (ip.startsWith("127.") || ip.startsWith("169.254.")) continue
                if (!inLocalSubnet(ip, local)) continue
                if (itf.startsWith("p2p")) { if (ip !in p2p) p2p.add(ip) }
                else { if (ip !in wifi) wifi.add(ip) }
            }
            (p2p + wifi).take(3)
        } catch (_: Exception) {
            emptyList()
        } finally {
            runCatching { stream?.close() }
        }
    }

    private fun localIpv4Subnets(): List<Pair<Int, Int>> {
        val out = ArrayList<Pair<Int, Int>>()
        try {
            val all = NetworkInterface.getNetworkInterfaces() ?: return out
            while (all.hasMoreElements()) {
                val ni = all.nextElement()
                if (!ni.isUp || ni.isLoopback) continue
                for (ia in ni.interfaceAddresses) {
                    val a = ia.address
                    if (a is Inet4Address && !a.isLoopbackAddress && !a.isLinkLocalAddress) {
                        ipv4ToInt(a.hostAddress ?: continue)?.let { out.add(it to ia.networkPrefixLength.toInt()) }
                    }
                }
            }
        } catch (_: Exception) {}
        return out
    }

    private fun inLocalSubnet(ip: String, local: List<Pair<Int, Int>>): Boolean {
        val r = ipv4ToInt(ip) ?: return false
        for ((l, p) in local) {
            if (p <= 0) continue
            val mask = if (p >= 32) -1 else (-1 shl (32 - p))
            if ((l and mask) == (r and mask)) return true
        }
        return false
    }

    private fun ipv4ToInt(ip: String): Int? {
        val p = ip.split('.')
        if (p.size != 4) return null
        var v = 0
        for (s in p) {
            val n = s.toIntOrNull() ?: return null
            if (n !in 0..255) return null
            v = (v shl 8) or n
        }
        return v
    }

    private fun findAdbInterface(dev: UsbDevice): UsbInterface? {
        for (i in 0 until dev.interfaceCount) {
            val itf = dev.getInterface(i)
            if (itf.interfaceClass == ADB_CLASS && itf.interfaceSubclass == ADB_SUBCLASS && itf.interfaceProtocol == ADB_PROTOCOL) {
                return itf
            }
        }
        return null
    }

    private fun describe(d: UsbDevice): String {
        val prod = try { d.productName?.trim() } catch (_: Exception) { null }
        return if (!prod.isNullOrEmpty()) prod else d.deviceName.ifBlank { "Android 设备" }
    }

    /** 读 sysfs 估算 USB 链路速率（Mbps）：480=USB2.0，5000=USB3.0。读不到返回 0。 */
    private fun detectUsbSpeed(dev: UsbDevice): Int {
        val direct = detectUsbSpeedDirect(dev)
        if (direct > 0) return direct
        // 主机端 sysfs 常被 SELinux 挡住：如果 YYsend 已有 root，用 su 再读一次（仍失败则返回 0）。
        return try {
            val cmd = "for d in /sys/bus/usb/devices/*; do echo \"\$d \$(cat \$d/busnum 2>/dev/null) \$(cat \$d/devnum 2>/dev/null) \$(cat \$d/idVendor 2>/dev/null) \$(cat \$d/idProduct 2>/dev/null) \$(cat \$d/speed 2>/dev/null)\"; done"
            val lines = com.fishsend.core.RootShell.exec(cmd, 8) ?: return 0
            val parts = dev.deviceName.trim('/').split('/')
            val bus = parts.getOrNull(parts.size - 2)?.toIntOrNull()
            val devNum = parts.lastOrNull()?.toIntOrNull()
            val vid = String.format("%04x", dev.vendorId)
            val pid = String.format("%04x", dev.productId)
            for (line in lines) {
                val f = line.trim().split(Regex("\\s+"))
                if (f.size < 6) continue
                val speed = f[5].toDoubleOrNull()?.toInt() ?: 0
                if (speed <= 0) continue
                val b = f[1].toIntOrNull()
                val dn = f[2].toIntOrNull()
                val v = f[3].lowercase()
                val p = f[4].lowercase()
                if ((bus != null && devNum != null && b == bus && dn == devNum) || (v == vid && p == pid)) return speed
            }
            0
        } catch (_: Exception) {
            0
        }
    }

    private fun detectUsbSpeedDirect(dev: UsbDevice): Int {
        return try {
            val parts = dev.deviceName.trim('/').split('/')
            val bus = parts.getOrNull(parts.size - 2)?.toIntOrNull()
            val devNum = parts.lastOrNull()?.toIntOrNull()
            val dirs = File("/sys/bus/usb/devices").listFiles() ?: return 0
            fun rd(f: File): String? = try { f.readText().trim() } catch (_: Exception) { null }
            if (bus != null && devNum != null) {
                for (d in dirs) {
                    if (!d.isDirectory) continue
                    if (rd(File(d, "busnum"))?.toIntOrNull() == bus && rd(File(d, "devnum"))?.toIntOrNull() == devNum) {
                        val s = rd(File(d, "speed"))?.toDoubleOrNull()?.toInt() ?: 0
                        if (s > 0) return s
                    }
                }
            }
            val vid = String.format("%04x", dev.vendorId)
            val pid = String.format("%04x", dev.productId)
            for (d in dirs) {
                if (!d.isDirectory) continue
                if (rd(File(d, "idVendor"))?.lowercase() == vid && rd(File(d, "idProduct"))?.lowercase() == pid) {
                    val s = rd(File(d, "speed"))?.toDoubleOrNull()?.toInt() ?: 0
                    if (s > 0) return s
                }
            }
            0
        } catch (_: Exception) {
            0
        }
    }
}
