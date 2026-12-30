package com.fishsend

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.IBinder
import androidx.core.app.NotificationCompat
import com.fishsend.core.Engine
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Foreground service keeping discovery + receiver alive while the app is backgrounded,
 * and showing live transfer progress in a notification.
 */
class TransferService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val channelId = "fishsend_transfer"
    private val notifId = 1

    override fun onCreate() {
        super.onCreate()
        Engine.init(this)
        createChannel()
        startForeground(notifId, buildNotification("YYsend 运行中"))
        Engine.start()
        scope.launch {
            while (true) {
                delay(700)
                updateNotification()
            }
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            Engine.stop()
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
            return START_NOT_STICKY
        }
        return START_STICKY
    }

    override fun onDestroy() {
        scope.cancel()
        Engine.stop()
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    private fun createChannel() {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val ch = NotificationChannel(channelId, "文件传输", NotificationManager.IMPORTANCE_LOW)
        ch.setShowBadge(false)
        nm.createNotificationChannel(ch)
    }

    private fun currentText(): String {
        val recv = Engine.recv
        val activeJob = Engine.jobs.firstOrNull { it.state == com.fishsend.core.JobState.SENDING || it.state == com.fishsend.core.JobState.WALKING }
        return when {
            recv.active -> "接收 ${recv.doneFiles}/${recv.totalFiles} · ${Engine.fmtSpeed(recv.speedBps)}"
            activeJob != null -> "发送 ${activeJob.doneFiles}/${activeJob.fileCount} · ${Engine.fmtSpeed(activeJob.speedBps)}"
            else -> "YYsend 待命 · ${Engine.peers.size} 台设备在线"
        }
    }

    private fun buildNotification(text: String): Notification {
        val pi = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val stopPi = PendingIntent.getService(
            this, 1, Intent(this, TransferService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        return NotificationCompat.Builder(this, channelId)
            .setContentTitle("YYsend")
            .setContentText(text)
            .setSmallIcon(android.R.drawable.stat_sys_download)
            .setOngoing(true)
            .setContentIntent(pi)
            .addAction(android.R.drawable.ic_menu_close_clear_cancel, "停止", stopPi)
            .build()
    }

    private fun updateNotification() {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        nm.notify(notifId, buildNotification(currentText()))
    }

    companion object {
        const val ACTION_STOP = "com.fishsend.STOP"
        fun start(ctx: Context) {
            val i = Intent(ctx, TransferService::class.java)
            if (Build.VERSION.SDK_INT >= 26) ctx.startForegroundService(i) else ctx.startService(i)
        }
        fun stop(ctx: Context) {
            ctx.startService(Intent(ctx, TransferService::class.java).setAction(ACTION_STOP))
        }
    }
}
