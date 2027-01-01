package com.fishsend.transfer

/**
 * 滑动窗口速率统计。
 *
 * 传输层按块累加计数（一个 2–4MB chunk 写完才 +bytes），150ms 直接取相邻差值会得到
 * 111 MB/s、0、111 MB/s 这样的锯齿。用最近约 1 秒的累计字节差除以时间，既反映当前速度，
 * 又不会被块边界放大。窗口还没填满时用「从开始到现在的平均」，避免开头抖动。
 */
internal class RateWindow(private val windowNs: Long = 1_100_000_000L) {
    private val times = ArrayDeque<Long>()
    private val marks = ArrayDeque<Long>()

    fun rate(nowNs: Long, bytes: Long): Double {
        if (times.isEmpty()) {
            times.addLast(nowNs)
            marks.addLast(bytes)
            return 0.0
        }
        // 保留一个比窗口更老的锚点，窗口内至少还有两拍。
        while (times.size >= 2 && nowNs - times[1] >= windowNs) {
            times.removeFirst()
            marks.removeFirst()
        }
        val dt = (nowNs - times.first()) / 1e9
        val r = if (dt > 0) (bytes - marks.first()).coerceAtLeast(0L) / dt else 0.0
        times.addLast(nowNs)
        marks.addLast(bytes)
        return r
    }
}
