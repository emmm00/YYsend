package com.fishsend.transfer

import java.util.concurrent.atomic.AtomicLong

/**
 * 链路频段判定：由 core 层注入 WifiManager/ConnectivityManager 查询实现（见 Engine）。
 * 核心传输包不直接依赖 Android 的 WifiInfo；查不到时归为 "wifi" 未知，不影响聚合 WiFi 速度。
 */
@Volatile
var wifiBandResolver: ((String) -> String)? = null

internal fun wifiBandForLocal(localHost: String?): String {
    if (localHost.isNullOrBlank()) return "wifi"
    val b = try { wifiBandResolver?.invoke(localHost) } catch (_: Exception) { null }
    return if (b == "24" || b == "5") b else "wifi"
}

internal fun addBandBytes(
    band: String, n: Long,
    usb: AtomicLong, wifi: AtomicLong, wifi24: AtomicLong, wifi5: AtomicLong,
) {
    when (band) {
        "usb" -> usb.addAndGet(n)
        "24" -> { wifi.addAndGet(n); wifi24.addAndGet(n) }
        "5" -> { wifi.addAndGet(n); wifi5.addAndGet(n) }
        else -> wifi.addAndGet(n)
    }
}
