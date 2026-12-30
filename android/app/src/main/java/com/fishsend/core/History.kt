package com.fishsend.core

import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

/** 一条传输历史。kind: "send" 或 "recv"。 */
class HistEntry(
    var id: Long = 0,
    var kind: String = "send",
    var peer: String = "",
    var addr: String = "",
    var rootName: String = "",
    var files: Int = 0,
    var bytes: Long = 0,
    var elapsedMs: Long = 0,
    var avgMBps: Double = 0.0,
    var ok: Boolean = true,
    var dir: String = "",
    var at: Long = 0,
)

/**
 * 传输历史，最多 200 条，按时间倒序，落盘到私有目录的 history.json。
 * 写入用临时文件 + rename，避免写一半断电留下坏文件。
 */
object History {
    private const val MAX = 200
    private var file: File? = null
    private var seq = 0L
    private val entries = ArrayList<HistEntry>()

    /** 每次变更自增，Compose 读它就能在新增/清空后自动重组。 */
    var version by mutableStateOf(0)
        private set

    fun init(ctx: Context) {
        if (file != null) return
        val f = File(ctx.filesDir, "history.json")
        file = f
        if (!f.exists()) return
        try {
            val root = JSONObject(f.readText())
            seq = root.optLong("seq", 0)
            val arr = root.optJSONArray("entries") ?: JSONArray()
            entries.clear()
            for (i in 0 until arr.length()) {
                val o = arr.getJSONObject(i)
                entries.add(
                    HistEntry(
                        id = o.optLong("id"),
                        kind = o.optString("kind", "send"),
                        peer = o.optString("peer"),
                        addr = o.optString("addr"),
                        rootName = o.optString("rootName"),
                        files = o.optInt("files"),
                        bytes = o.optLong("bytes"),
                        elapsedMs = o.optLong("elapsedMs"),
                        avgMBps = o.optDouble("avgMBps", 0.0),
                        ok = o.optBoolean("ok", true),
                        dir = o.optString("dir"),
                        at = o.optLong("at"),
                    )
                )
            }
            if (seq == 0L) seq = entries.maxOfOrNull { it.id } ?: 0
        } catch (_: Exception) {
            entries.clear()
        }
    }

    /** 快照，最新在前。 */
    fun list(): List<HistEntry> = synchronized(entries) { entries.toList() }

    fun add(e: HistEntry) = synchronized(entries) {
        e.id = ++seq
        if (e.at == 0L) e.at = System.currentTimeMillis()
        entries.add(0, e)
        while (entries.size > MAX) entries.removeAt(entries.size - 1)
        saveLocked()
        version++
    }

    fun clear() = synchronized(entries) {
        entries.clear()
        saveLocked()
        version++
    }

    private fun saveLocked() {
        val f = file ?: return
        try {
            val arr = JSONArray()
            for (e in entries) {
                arr.put(
                    JSONObject()
                        .put("id", e.id).put("kind", e.kind).put("peer", e.peer)
                        .put("addr", e.addr).put("rootName", e.rootName)
                        .put("files", e.files).put("bytes", e.bytes)
                        .put("elapsedMs", e.elapsedMs).put("avgMBps", e.avgMBps)
                        .put("ok", e.ok).put("dir", e.dir).put("at", e.at)
                )
            }
            val root = JSONObject().put("seq", seq).put("entries", arr)
            val tmp = File(f.parentFile, f.name + ".tmp")
            tmp.writeText(root.toString())
            if (!tmp.renameTo(f)) {
                f.writeText(root.toString())
                tmp.delete()
            }
        } catch (_: Exception) {
        }
    }
}
