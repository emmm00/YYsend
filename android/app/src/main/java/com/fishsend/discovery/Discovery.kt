package com.fishsend.discovery

import android.content.Context
import android.net.wifi.WifiManager
import com.fishsend.proto.Proto
import org.json.JSONObject
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.Inet4Address
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.InterfaceAddress
import java.net.MulticastSocket
import java.net.NetworkInterface
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean

class Announce(
    val name: String,
    val type: String, // "win" | "android"
    val port: Int,
    val id: String,
    val ver: Int = Proto.VERSION,
    @Volatile var busy: Boolean = false,
) {
    fun toJson(): ByteArray = JSONObject().apply {
        put("name", name); put("type", type); put("port", port); put("id", id); put("ver", ver); put("busy", busy)
    }.toString().toByteArray(Charsets.UTF_8)

    companion object {
        fun fromJson(b: ByteArray, len: Int): Announce? {
            return try {
                val o = JSONObject(String(b, 0, len, Charsets.UTF_8))
                val id = o.optString("id"); val port = o.optInt("port")
                if (id.isEmpty() || port == 0) null
                else Announce(o.optString("name"), o.optString("type"), port, id, o.optInt("ver", Proto.VERSION), o.optBoolean("busy"))
            } catch (e: Exception) { null }
        }
    }
}

class Peer(
    val announce: Announce,
    val addr: String, // ip:port TCP
    val ip: String,
    val lastSeen: Long,
    // 同一台设备所有频段/网卡的 ip:port（2.4G、5G……）。之前 map 按 deviceId 只留
    // 最后一次 announce 的 addr，后到的频段会把另一个顶掉；多频段并行必须全留着。
    val addrs: List<String> = listOf(addr),
)

/**
 * LAN peer discovery.
 *
 * Uses three transports at once, because no single one survives every AP:
 *  - UDP multicast to 239.255.42.99:42991, sent per-interface so the egress
 *    never falls back to a cellular default route (the classic "phone hotspot
 *    sees the tablet but the tablet never sees the phone" bug)
 *  - directed broadcast (e.g. 192.168.43.255) per interface, plus
 *    255.255.255.255 — phone hotspots usually forward broadcast even when
 *    they swallow multicast
 *  - unicast probes to already-known peers so entries do not age out
 */
class Discovery(private val self: Announce, private val context: Context?) {
    private val peers = ConcurrentHashMap<String, Peer>()
    private val stopped = AtomicBoolean(false)
    private var listenSock: MulticastSocket? = null
    private var sendSock: DatagramSocket? = null
    private var multicastLock: WifiManager.MulticastLock? = null
    private val peerTtlMs = 7_000L

    @Volatile private var rounds = 0
    private val kick = Object()
    @Volatile private var kicked = false

    fun start() {
        val group = InetAddress.getByName(Proto.MCAST_GROUP)
        val ls = MulticastSocket(Proto.MCAST_PORT)
        ls.reuseAddress = true
        ls.timeToLive = 4
        val ifaces = NetworkInterface.getNetworkInterfaces()
        while (ifaces.hasMoreElements()) {
            val ni = ifaces.nextElement()
            try {
                if (ni.isUp && !ni.isLoopback && ni.supportsMulticast()) {
                    ls.joinGroup(InetSocketAddress(group, Proto.MCAST_PORT), ni)
                }
            } catch (_: Exception) {}
        }
        listenSock = ls

        // The send socket must allow broadcast: that is the fallback path that
        // actually works on phone hotspots.
        val ss = DatagramSocket()
        try { ss.broadcast = true } catch (_: Exception) {}
        sendSock = ss

        // Android: hold a multicast lock or the radio filters multicast.
        if (context != null) {
            try {
                val wm = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as WifiManager
                multicastLock = wm.createMulticastLock("fishsend").apply { setReferenceCounted(false); acquire() }
            } catch (_: Exception) {}
        }
        Thread { recvLoop(ls) }.apply { isDaemon = true; start() }
        Thread { sendLoop(ss, group) }.apply { isDaemon = true; start() }
    }

    fun stop() {
        stopped.set(true)
        try { listenSock?.close() } catch (_: Exception) {}
        try { sendSock?.close() } catch (_: Exception) {}
        try { multicastLock?.release() } catch (_: Exception) {}
    }

    fun setBusy(b: Boolean) { self.busy = b }

    /** Force an immediate announce + probe round (the "刷新" button). */
    fun refresh() {
        kicked = true
        synchronized(kick) { kick.notifyAll() }
    }

    fun rounds(): Int = rounds

    fun peers(): List<Peer> {
        val now = System.currentTimeMillis()
        val out = ArrayList<Peer>()
        val it = peers.entries.iterator()
        while (it.hasNext()) {
            val p = it.next().value
            if (now - p.lastSeen > peerTtlMs) { it.remove(); continue }
            out.add(p)
        }
        return out
    }

    private fun sendLoop(sock: DatagramSocket, group: InetAddress) {
        announceRound(sock, group)
        while (!stopped.get()) {
            // wait up to 2s, but wake immediately when refresh() is called
            synchronized(kick) {
                if (!kicked) {
                    try { kick.wait(2_000) } catch (_: InterruptedException) { return }
                }
                kicked = false
            }
            if (stopped.get()) return
            announceRound(sock, group)
        }
    }

    private fun upIfaces(): List<NetworkInterface> {
        val out = ArrayList<NetworkInterface>()
        try {
            val ifaces = NetworkInterface.getNetworkInterfaces()
            while (ifaces.hasMoreElements()) {
                val ni = ifaces.nextElement()
                if (ni.isUp && !ni.isLoopback) out.add(ni)
            }
        } catch (_: Exception) {}
        return out
    }

    private fun announceRound(sock: DatagramSocket, group: InetAddress) {
        val b = try { self.toJson() } catch (_: Exception) { return }
        rounds++
        val ifaces = upIfaces()

        // 1) multicast, pinned to each interface in turn
        for (ni in ifaces) {
            try {
                if (!ni.supportsMulticast()) continue
                val niSock = MulticastSocket()
                niSock.networkInterface = ni
                niSock.timeToLive = 4
                niSock.send(DatagramPacket(b, b.size, group, Proto.MCAST_PORT))
                niSock.close()
            } catch (_: Exception) {}
        }
        // If per-interface send did not work at all, fall back to the plain socket.
        try {
            sock.send(DatagramPacket(b, b.size, group, Proto.MCAST_PORT))
        } catch (_: Exception) {}

        // 2) broadcast: directed per interface + limited
        for (ni in ifaces) {
            try {
                for (ia: InterfaceAddress in ni.interfaceAddresses) {
                    val ba = ia.broadcast ?: continue
                    if (ba is Inet4Address) {
                        sock.send(DatagramPacket(b, b.size, ba, Proto.MCAST_PORT))
                    }
                }
            } catch (_: Exception) {}
        }
        try {
            sock.send(DatagramPacket(b, b.size, InetAddress.getByName("255.255.255.255"), Proto.MCAST_PORT))
        } catch (_: Exception) {}

        // 3) unicast probes keep known peers fresh（每个已知地址都探，别只探主地址）
        val probe = "{\"probe\":true}".toByteArray(Charsets.UTF_8)
        for (p in peers()) {
            for (ad in p.addrs) {
                try {
                    val host = ad.substringBeforeLast(':')
                    sock.send(DatagramPacket(probe, probe.size, InetAddress.getByName(host), Proto.MCAST_PORT))
                } catch (_: Exception) {}
            }
        }
    }

    private fun recvLoop(sock: MulticastSocket) {
        val buf = ByteArray(4096)
        // 反向单播兜底：收到陌生设备的 announce 就沿原路回一条单播。
        // 手机开热点时 AP 侧的组播常常发不出去（默认路由落在蜂窝上），
        // 但客户端→AP 方向是通的；AP 回一条，客户端立刻就能发现它。
        val replied = HashMap<String, Long>()
        while (!stopped.get()) {
            val pkt = DatagramPacket(buf, buf.size)
            try { sock.receive(pkt) } catch (e: Exception) { if (stopped.get()) return else continue }
            val a = Announce.fromJson(buf, pkt.length)
            if (a == null) {
                // probe? reply unicast with our announcement
                if (String(buf, 0, pkt.length, Charsets.UTF_8).contains("\"probe\"")) {
                    try {
                        val b = self.toJson()
                        // 必须回给对方的发现端口，不能回源端口 ——
                        // 对方是从临时端口的 send socket 发的，那里没人读。
                        val src = pkt.address.hostAddress
                        if (src != null) {
                            sock.send(DatagramPacket(b, b.size, InetAddress.getByName(src), Proto.MCAST_PORT))
                        }
                    } catch (_: Exception) {}
                }
                continue
            }
            if (a.id == self.id) continue
            val ip = pkt.address.hostAddress ?: continue
            val newAddr = "$ip:${a.port}"
            val oldPeer = peers[a.id]
            val isNewAddr = oldPeer == null || oldPeer.addrs.none { it == newAddr }

            // 陌生设备或同一设备的新频段地址：沿原路回一条，把该频段的单向链路补成双向
            if (isNewAddr) {
                val now = System.currentTimeMillis()
                val last = replied[ip] ?: 0L
                if (now - last > 1_000L) {
                    replied[ip] = now
                    try {
                        val b = self.toJson()
                        sock.send(DatagramPacket(b, b.size, InetAddress.getByName(ip), Proto.MCAST_PORT))
                    } catch (_: Exception) {}
                }
                if (replied.size > 256) {
                    val cutoff = now - 60_000L
                    replied.entries.removeAll { it.value < cutoff }
                }
            }
            val now = System.currentTimeMillis()
            val merged = if (oldPeer == null) {
                mutableListOf(newAddr)
            } else {
                oldPeer.addrs.toMutableList().also { if (it.none { x -> x == newAddr }) it.add(newAddr) }
            }
            // 保留首次发现的主地址避免界面跳动；完整地址列表交给发送端做多轨。
            peers[a.id] = if (oldPeer == null) {
                Peer(a, newAddr, ip, now, merged.toList())
            } else {
                Peer(a, oldPeer.addr, oldPeer.ip, now, merged.toList())
            }
        }
    }

    companion object {
        fun localIPv4s(): List<String> {
            val out = ArrayList<String>()
            try {
                val ifaces = NetworkInterface.getNetworkInterfaces()
                while (ifaces.hasMoreElements()) {
                    val ni = ifaces.nextElement()
                    if (!ni.isUp || ni.isLoopback) continue
                    val addrs = ni.inetAddresses
                    while (addrs.hasMoreElements()) {
                        val a = addrs.nextElement()
                        if (a is Inet4Address && !a.isLoopbackAddress) out.add(a.hostAddress ?: "")
                    }
                }
            } catch (_: Exception) {}
            return out
        }
    }
}
