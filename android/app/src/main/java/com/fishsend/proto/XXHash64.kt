package com.fishsend.proto

/**
 * XXHash64 (seed 0), compatible with github.com/cespare/xxhash/v2.
 * Streaming: update() may be called with any chunk sizes; digest() finalizes.
 */
class XXHash64 {
    private var v1 = P1 + P2
    private var v2 = P2
    private var v3 = 0L
    private var v4 = -P1
    private var totalLen = 0L
    private val mem = ByteArray(32)
    private var memSize = 0

    fun update(b: ByteArray, off: Int = 0, len: Int = b.size - off) {
        var p = off
        val end = off + len
        totalLen += len
        if (memSize + len < 32) {
            System.arraycopy(b, p, mem, memSize, len)
            memSize += len
            return
        }
        if (memSize > 0) {
            val fill = 32 - memSize
            System.arraycopy(b, p, mem, memSize, fill)
            p += fill
            v1 = round(v1, mem.leU64(0))
            v2 = round(v2, mem.leU64(8))
            v3 = round(v3, mem.leU64(16))
            v4 = round(v4, mem.leU64(24))
            memSize = 0
        }
        val bulkEnd = end - 32
        while (p <= bulkEnd) {
            v1 = round(v1, b.leU64(p))
            v2 = round(v2, b.leU64(p + 8))
            v3 = round(v3, b.leU64(p + 16))
            v4 = round(v4, b.leU64(p + 24))
            p += 32
        }
        if (p < end) {
            System.arraycopy(b, p, mem, 0, end - p)
            memSize = end - p
        }
    }

    fun digest(): Long {
        var h: Long
        if (totalLen >= 32) {
            h = rotl(v1, 1) + rotl(v2, 7) + rotl(v3, 12) + rotl(v4, 18)
            h = mergeRound(h, v1)
            h = mergeRound(h, v2)
            h = mergeRound(h, v3)
            h = mergeRound(h, v4)
        } else {
            h = P5 // seed 0 + P5
        }
        h += totalLen
        var p = 0
        val end = memSize
        while (end - p >= 8) {
            h = h xor round(0, mem.leU64(p))
            h = rotl(h, 27) * P1 + P4
            p += 8
        }
        if (end - p >= 4) {
            h = h xor ((mem.leU32(p).toLong() and 0xFFFFFFFFL) * P1)
            h = rotl(h, 23) * P2 + P3
            p += 4
        }
        while (p < end) {
            h = h xor ((mem[p].toLong() and 0xFF) * P5)
            h = rotl(h, 11) * P1
            p++
        }
        h = h xor (h ushr 33)
        h *= P2
        h = h xor (h ushr 29)
        h *= P3
        h = h xor (h ushr 32)
        return h
    }

    companion object {
        private const val P1 = -7046029288634856825L
        private const val P2 = -4417276706812531889L
        private const val P3 = 1609587929392839161L
        private const val P4 = -8796714831421723037L
        private const val P5 = 2870177450012600261L

        private fun round(acc: Long, input: Long): Long {
            var a = acc + input * P2
            a = rotl(a, 31)
            return a * P1
        }

        private fun mergeRound(acc: Long, value: Long): Long {
            val v = round(0, value)
            return (acc xor v) * P1 + P4
        }

        private fun rotl(x: Long, r: Int): Long = (x shl r) or (x ushr (64 - r))

        fun hash(b: ByteArray): Long {
            val h = XXHash64()
            h.update(b)
            return h.digest()
        }
    }
}