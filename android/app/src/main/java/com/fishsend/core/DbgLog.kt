package com.fishsend.core

import android.content.Context
import android.util.Log
import java.io.File
import java.io.PrintWriter
import java.io.StringWriter
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * 落盘日志。
 *
 * 为什么需要：OPPO 的 logcat 被系统通知和渲染日志刷得极快，
 * FishSend 自己的 tag 几分钟就被挤没了，出问题回头查永远查不到
 * （这次「传几秒自己中断」就是栽在这里——进程没死、没有 ANR、
 * 只是发送线程 abort 了，但异常文本早被刷掉）。
 *
 * 写到应用私有目录 fishsend.log，只保留最近 [MAX_BYTES] 字节：
 * 超过就把旧文件挪成 .1，继续写新的。这样既能长期开着，
 * 又不会把用户存储塞满。
 */
object DbgLog {
    private const val TAG = "FishSend"
    private const val MAX_BYTES = 512 * 1024L
    private const val FILE_NAME = "fishsend.log"

    private val fmt = SimpleDateFormat("MM-dd HH:mm:ss.SSS", Locale.US)
    private val lock = Any()

    @Volatile private var dir: File? = null

    fun init(ctx: Context) {
        if (dir == null) dir = ctx.getExternalFilesDir(null) ?: ctx.filesDir
    }

    /** 取日志文件（供「导出日志」按钮/调试用）。 */
    fun file(ctx: Context): File? {
        init(ctx)
        return dir?.let { File(it, FILE_NAME) }
    }

    fun i(ctx: Context?, msg: String) = write(ctx, "I", msg, null)
    fun e(ctx: Context?, msg: String, t: Throwable? = null) = write(ctx, "E", msg, t)

    private fun write(ctx: Context?, level: String, msg: String, t: Throwable?) {
        Log.println(if (level == "E") Log.ERROR else Log.INFO, TAG, msg)
        if (ctx != null) runCatching { init(ctx) }
        val d = dir ?: return
        val line = buildString {
            append(fmt.format(Date())).append(' ').append(level).append(' ').append(msg)
            if (t != null) {
                append('\n')
                val sw = StringWriter()
                t.printStackTrace(PrintWriter(sw))
                append(sw.toString())
            }
            append('\n')
        }
        synchronized(lock) {
            runCatching {
                val f = File(d, FILE_NAME)
                if (f.exists() && f.length() > MAX_BYTES) {
                    val old = File(d, "$FILE_NAME.1")
                    old.delete()
                    f.renameTo(old)
                }
                f.appendText(line)
            }
        }
    }
}
