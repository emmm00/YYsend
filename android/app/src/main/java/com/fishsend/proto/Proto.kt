package com.fishsend.proto

import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.io.DataInputStream
import java.io.EOFException
import java.io.InputStream
import java.io.OutputStream

/** FS1 wire protocol constants — must match Go core/proto/proto.go byte-for-byte. */
object Proto {
    const val VERSION = 1
    const val DEFAULT_PORT = 42990
    const val MCAST_GROUP = "239.255.42.99"
    const val MCAST_PORT = 42991
    const val DEFAULT_CHUNK = 2 shl 20
    const val DEFAULT_INLINE = 1 shl 20
    const val MAX_FRAME = 64 shl 20
    const val SOCK_BUF = 4 shl 20

    const val HANDSHAKE_SIZE = 32
    const val ACK_SIZE = 24
    const val FILE_DATA_HDR = 28
    const val FRAME_HDR = 8

    const val FLAG_CRC = 1
    const val FLAG_XXHASH = 2
    const val FLAG_RESUME = 4
    // 接收端是否保留源文件修改时间。setLastModified 要额外一次 open+utimes，
    // 2 万小文件实测吃掉 0.7~1.6 秒，追求极限速度时发送端可以不置这一位。
    const val FLAG_KEEP_MTIME = 8
    // 发送端声明：接收端可以定期回传真实的接收进度（T_PROGRESS），
    // 让发送端的实时速度/进度与接收端一致。旧接收端会忽略这个未知标志位。
    const val FLAG_PROGRESS = 16

    const val ACK_OK = 0
    const val ACK_BUSY = 1
    const val ACK_DENIED = 2

    const val T_MANIFEST: Byte = 1
    const val T_MANIFEST_ACK: Byte = 2
    const val T_FILE_DATA: Byte = 3
    const val T_FILE_HASH: Byte = 4
    const val T_FILE_ERR: Byte = 5
    const val T_SESSION_DONE: Byte = 6
    const val T_SESSION_ACK: Byte = 7
    const val T_ERROR: Byte = 8
    const val T_PING: Byte = 9
    const val T_PONG: Byte = 10
    const val T_CANCEL: Byte = 11
    const val T_PROGRESS: Byte = 12

    const val D_LAST = 1
}

/** CRC32C (Castagnoli), slice-by-8 for speed. Matches Go crc32.Castagnoli. */
object Crc32c {
    private const val POLY = 0x82F63B78.toInt()
    private val T = Array(8) { IntArray(256) }

    init {
        for (i in 0 until 256) {
            var c = i
            repeat(8) { c = if (c and 1 != 0) (c ushr 1) xor POLY else c ushr 1 }
            T[0][i] = c
        }
        for (i in 0 until 256) {
            var c = T[0][i]
            for (k in 1 until 8) {
                c = T[0][c and 0xFF] xor (c ushr 8)
                T[k][i] = c
            }
        }
    }

    // 原生 CRC32C（Android 自带，走 libcore 原生实现），比 Kotlin slice-by-8 快数倍。
    // 每个 lane 一个线程，ThreadLocal 复用实例，避免每帧分配。
    private val nativeCache = object : ThreadLocal<java.util.zip.CRC32C?>() {
        override fun initialValue(): java.util.zip.CRC32C? = try {
            java.util.zip.CRC32C()
        } catch (_: Throwable) {
            null // 老系统没有该类则退回纯 Kotlin 表驱动
        }
    }

    fun compute(b: ByteArray, off: Int = 0, len: Int = b.size - off): Int {
        val nat = nativeCache.get()
        if (nat != null) {
            nat.reset()
            nat.update(b, off, len)
            return nat.value.toInt()
        }
        return computeSoft(b, off, len)
    }

    fun computeSoft(b: ByteArray, off: Int = 0, len: Int = b.size - off): Int {
        var c = -1
        var i = off
        val end = off + len
        val bulk = end - 8
        while (i <= bulk) {
            val w0 = c xor ((b[i].toInt() and 0xFF) or
                ((b[i + 1].toInt() and 0xFF) shl 8) or
                ((b[i + 2].toInt() and 0xFF) shl 16) or
                ((b[i + 3].toInt() and 0xFF) shl 24))
            val w1 = (b[i + 4].toInt() and 0xFF) or
                ((b[i + 5].toInt() and 0xFF) shl 8) or
                ((b[i + 6].toInt() and 0xFF) shl 16) or
                ((b[i + 7].toInt() and 0xFF) shl 24)
            c = T[7][w0 and 0xFF] xor T[6][(w0 ushr 8) and 0xFF] xor
                T[5][(w0 ushr 16) and 0xFF] xor T[4][(w0 ushr 24) and 0xFF] xor
                T[3][w1 and 0xFF] xor T[2][(w1 ushr 8) and 0xFF] xor
                T[1][(w1 ushr 16) and 0xFF] xor T[0][(w1 ushr 24) and 0xFF]
            i += 8
        }
        while (i < end) {
            c = T[0][(c xor b[i].toInt()) and 0xFF] xor (c ushr 8)
            i++
        }
        return c.inv()
    }
}

// ---- little-endian helpers ----

fun ByteArray.leU16(off: Int): Int = (this[off].toInt() and 0xFF) or ((this[off + 1].toInt() and 0xFF) shl 8)
fun ByteArray.leU32(off: Int): Long =
    (this[off].toLong() and 0xFF) or ((this[off + 1].toLong() and 0xFF) shl 8) or
        ((this[off + 2].toLong() and 0xFF) shl 16) or ((this[off + 3].toLong() and 0xFF) shl 24)
fun ByteArray.leU64(off: Int): Long =
    (this[off].toLong() and 0xFF) or ((this[off + 1].toLong() and 0xFF) shl 8) or
        ((this[off + 2].toLong() and 0xFF) shl 16) or ((this[off + 3].toLong() and 0xFF) shl 24) or
        ((this[off + 4].toLong() and 0xFF) shl 32) or ((this[off + 5].toLong() and 0xFF) shl 40) or
        ((this[off + 6].toLong() and 0xFF) shl 48) or ((this[off + 7].toLong() and 0xFF) shl 56)

fun putLeU16(b: ByteArray, off: Int, v: Int) {
    b[off] = v.toByte(); b[off + 1] = (v ushr 8).toByte()
}
fun putLeU32(b: ByteArray, off: Int, v: Long) {
    b[off] = v.toByte(); b[off + 1] = (v ushr 8).toByte(); b[off + 2] = (v ushr 16).toByte(); b[off + 3] = (v ushr 24).toByte()
}
fun putLeU64(b: ByteArray, off: Int, v: Long) {
    for (k in 0 until 8) b[off + k] = (v ushr (8 * k)).toByte()
}

// ---- handshake ----

class Handshake(
    val laneIdx: Int, val laneCount: Int, val flags: Int,
    val sessionId: ByteArray, val name: String,
) {
    fun marshal(): ByteArray {
        val nb = name.toByteArray(Charsets.UTF_8)
        val b = ByteArray(Proto.HANDSHAKE_SIZE + nb.size)
        b[0] = 'F'.code.toByte(); b[1] = 'S'.code.toByte(); b[2] = 'H'.code.toByte(); b[3] = '1'.code.toByte()
        putLeU16(b, 4, Proto.VERSION)
        putLeU16(b, 6, laneIdx)
        putLeU16(b, 8, laneCount)
        putLeU32(b, 10, flags.toLong())
        System.arraycopy(sessionId, 0, b, 14, 16)
        putLeU16(b, 30, nb.size)
        System.arraycopy(nb, 0, b, 32, nb.size)
        return b
    }

    companion object {
        fun parse(b: ByteArray): Handshake {
            require(b.size >= Proto.HANDSHAKE_SIZE) { "short handshake" }
            require(b[0] == 'F'.code.toByte() && b[1] == 'S'.code.toByte() && b[2] == 'H'.code.toByte() && b[3] == '1'.code.toByte()) { "bad magic" }
            require(b.leU16(4) == Proto.VERSION) { "version mismatch" }
            val nameLen = b.leU16(30)
            require(nameLen == b.size - Proto.HANDSHAKE_SIZE) { "name length mismatch" }
            return Handshake(
                b.leU16(6), b.leU16(8), b.leU32(10).toInt(),
                b.copyOfRange(14, 30), String(b, Proto.HANDSHAKE_SIZE, nameLen, Charsets.UTF_8),
            )
        }
    }
}

class LaneAck(val status: Int, val flags: Int, val chunkSize: Long, val maxInline: Long, val recvLanes: Long) {
    fun marshal(): ByteArray {
        val b = ByteArray(Proto.ACK_SIZE)
        b[0] = 'F'.code.toByte(); b[1] = 'S'.code.toByte(); b[2] = 'A'.code.toByte(); b[3] = '1'.code.toByte()
        putLeU16(b, 4, Proto.VERSION)
        putLeU16(b, 6, status)
        putLeU32(b, 8, flags.toLong())
        putLeU32(b, 12, chunkSize)
        putLeU32(b, 16, maxInline)
        putLeU32(b, 20, recvLanes)
        return b
    }

    companion object {
        fun parse(b: ByteArray): LaneAck {
            require(b.size >= Proto.ACK_SIZE) { "short ack" }
            require(b[0] == 'F'.code.toByte() && b[1] == 'S'.code.toByte() && b[2] == 'A'.code.toByte() && b[3] == '1'.code.toByte()) { "bad ack magic" }
            require(b.leU16(4) == Proto.VERSION) { "version mismatch" }
            return LaneAck(b.leU16(6), b.leU32(8).toInt(), b.leU32(12), b.leU32(16), b.leU32(20))
        }
    }
}

// ---- frames ----

fun frame(typ: Byte, payload: ByteArray): ByteArray {
    val b = ByteArray(Proto.FRAME_HDR + payload.size)
    b[0] = typ
    putLeU32(b, 4, payload.size.toLong())
    System.arraycopy(payload, 0, b, Proto.FRAME_HDR, payload.size)
    return b
}

/** Write a frame header into b at off, payload follows at off+8. Returns total length. */
fun writeFrameHdr(b: ByteArray, off: Int, typ: Byte, payloadLen: Int) {
    b[off] = typ; b[off + 1] = 0; b[off + 2] = 0; b[off + 3] = 0
    putLeU32(b, off + 4, payloadLen.toLong())
}

fun writeFileDataHdr(b: ByteArray, off: Int, fileId: Long, offset: Long, dataLen: Int, crc: Int, dflags: Int) {
    putLeU64(b, off, fileId)
    putLeU64(b, off + 8, offset)
    putLeU32(b, off + 16, dataLen.toLong())
    putLeU32(b, off + 20, crc.toLong() and 0xFFFFFFFFL)
    putLeU32(b, off + 24, dflags.toLong())
}

class FileDataInfo(val fileId: Long, val offset: Long, val dataLen: Int, val crc: Int, val dflags: Int)

fun parseFileDataHdr(b: ByteArray, off: Int = 0): FileDataInfo =
    FileDataInfo(b.leU64(off), b.leU64(off + 8), b.leU32(off + 16).toInt(), b.leU32(off + 20).toInt(), b.leU32(off + 24).toInt())

class Frame(val typ: Byte, val flags: Byte, val payload: ByteArray)

/** Read one frame (allocates payload). For control paths; hot path uses FrameReader. */
fun readFrame(inp: InputStream): Frame {
    val din = if (inp is DataInputStream) inp else DataInputStream(inp)
    val hdr = ByteArray(Proto.FRAME_HDR)
    din.readFully(hdr)
    val n = hdr.leU32(4).toInt()
    if (n > Proto.MAX_FRAME) throw IllegalStateException("frame too large: $n")
    val payload = ByteArray(n)
    if (n > 0) din.readFully(payload)
    return Frame(hdr[0], hdr[1], payload)
}

/** Zero-copy frame reader for the hot path. Payload aliases buf[0 until len]. */
class FrameReader(inp: InputStream) {
    private val din = if (inp is DataInputStream) inp else DataInputStream(inp)
    private val hdr = ByteArray(Proto.FRAME_HDR)
    var buf = ByteArray(64 * 1024)
        private set
    var typ: Byte = 0
        private set
    var flags: Byte = 0
        private set
    var len: Int = 0
        private set

    /** Reads next frame; returns false on clean EOF. */
    fun next(): Boolean {
        try {
            din.readFully(hdr)
        } catch (e: EOFException) {
            return false
        }
        typ = hdr[0]; flags = hdr[1]
        len = hdr.leU32(4).toInt()
        if (len > Proto.MAX_FRAME) throw IllegalStateException("frame too large: $len")
        if (buf.size < len) buf = ByteArray(len)
        if (len > 0) din.readFully(buf, 0, len)
        return true
    }
}

// ---- JSON models (org.json, keys match Go encoding/json tags) ----

class FileEntry(val id: Long, val path: String, val size: Long, val mtime: Long, val dir: Boolean) {
    fun toJson(): JSONObject = JSONObject().apply {
        put("id", id); put("path", path); put("size", size); put("mtime", mtime)
        if (dir) put("dir", true)
    }

    companion object {
        fun fromJson(o: JSONObject) = FileEntry(
            o.getLong("id"), o.getString("path"), o.getLong("size"), o.optLong("mtime", 0), o.optBoolean("dir", false),
        )
    }
}

class Manifest(
    val session: String, val rootName: String, val files: List<FileEntry>,
    val totalSize: Long, val fileCount: Int,
) {
    fun toJsonBytes(): ByteArray {
        val arr = JSONArray()
        for (f in files) arr.put(f.toJson())
        return JSONObject().apply {
            put("session", session); put("rootName", rootName); put("files", arr)
            put("totalSize", totalSize); put("fileCount", fileCount)
        }.toString().toByteArray(Charsets.UTF_8)
    }

    companion object {
        fun fromJsonBytes(b: ByteArray, len: Int = b.size): Manifest {
            val o = JSONObject(String(b, 0, len, Charsets.UTF_8))
            val arr = o.getJSONArray("files")
            val files = ArrayList<FileEntry>(arr.length())
            for (i in 0 until arr.length()) files.add(FileEntry.fromJson(arr.getJSONObject(i)))
            return Manifest(o.getString("session"), o.optString("rootName", ""), files, o.getLong("totalSize"), o.getInt("fileCount"))
        }
    }
}

class PartialFile(val id: Long, val bitmap: ByteArray)

class ManifestAck(
    val accept: Boolean, val reason: String, val chunkSize: Long, val maxInline: Long,
    val done: List<Long>, val partial: List<PartialFile>,
) {
    fun toJsonBytes(): ByteArray {
        val o = JSONObject()
        o.put("accept", accept)
        if (reason.isNotEmpty()) o.put("reason", reason)
        o.put("chunkSize", chunkSize); o.put("maxInline", maxInline)
        if (done.isNotEmpty()) {
            val a = JSONArray(); for (d in done) a.put(d); o.put("done", a)
        }
        if (partial.isNotEmpty()) {
            val a = JSONArray()
            for (p in partial) a.put(JSONObject().put("id", p.id).put("bitmap", Base64.encodeToString(p.bitmap, Base64.NO_WRAP)))
            o.put("partial", a)
        }
        return o.toString().toByteArray(Charsets.UTF_8)
    }

    companion object {
        fun fromJsonBytes(b: ByteArray, len: Int = b.size): ManifestAck {
            val o = JSONObject(String(b, 0, len, Charsets.UTF_8))
            val done = ArrayList<Long>()
            o.optJSONArray("done")?.let { a -> for (i in 0 until a.length()) done.add(a.getLong(i)) }
            val partial = ArrayList<PartialFile>()
            o.optJSONArray("partial")?.let { a ->
                for (i in 0 until a.length()) {
                    val p = a.getJSONObject(i)
                    partial.add(PartialFile(p.getLong("id"), Base64.decode(p.getString("bitmap"), Base64.NO_WRAP)))
                }
            }
            return ManifestAck(
                o.getBoolean("accept"), o.optString("reason", ""),
                o.optLong("chunkSize", 0), o.optLong("maxInline", 0), done, partial,
            )
        }
    }
}

class SessionAck(val ok: Boolean, val files: Int, val bytes: Long, val errors: Int, val elapsedMs: Long, val reason: String) {
    fun toJsonBytes(): ByteArray = JSONObject().apply {
        put("ok", ok); put("files", files); put("bytes", bytes); put("errors", errors); put("elapsedMs", elapsedMs)
        if (reason.isNotEmpty()) put("reason", reason)
    }.toString().toByteArray(Charsets.UTF_8)

    companion object {
        fun fromJsonBytes(b: ByteArray, len: Int = b.size): SessionAck {
            val o = JSONObject(String(b, 0, len, Charsets.UTF_8))
            return SessionAck(
                o.getBoolean("ok"), o.optInt("files", 0), o.optLong("bytes", 0),
                o.optInt("errors", 0), o.optLong("elapsedMs", 0), o.optString("reason", ""),
            )
        }
    }
}

fun errPayload(code: Int, msg: String): ByteArray =
    JSONObject().put("code", code).put("msg", msg).toString().toByteArray(Charsets.UTF_8)

fun fileErrPayload(fileId: Long, code: Int, msg: String): ByteArray {
    val mb = msg.toByteArray(Charsets.UTF_8)
    val b = ByteArray(12 + mb.size)
    putLeU64(b, 0, fileId)
    putLeU32(b, 8, code.toLong())
    System.arraycopy(mb, 0, b, 12, mb.size)
    return b
}

fun countBits(b: ByteArray): Int {
    var n = 0
    for (x in b) {
        var v = x.toInt() and 0xFF
        while (v != 0) { v = v and (v - 1); n++ }
    }
    return n
}

fun hex(b: ByteArray): String = b.joinToString("") { "%02x".format(it) }
fun unhex(s: String): ByteArray = ByteArray(s.length / 2) { ((Character.digit(s[it * 2], 16) shl 4) + Character.digit(s[it * 2 + 1], 16)).toByte() }
