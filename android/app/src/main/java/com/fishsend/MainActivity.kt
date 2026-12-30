package com.fishsend

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.ContextCompat
import com.fishsend.core.Engine
import com.fishsend.core.BackupServer
import com.fishsend.core.JobState
import com.fishsend.ui.EmptyState
import com.fishsend.ui.FileBrowserPage
import com.fishsend.ui.FishButton
import com.fishsend.ui.FishCard
import com.fishsend.ui.FishIcon
import com.fishsend.ui.FishIconView
import com.fishsend.ui.FlowBody
import com.fishsend.ui.HairLine
import com.fishsend.ui.LocalFilePicker
import com.fishsend.ui.Pill
import com.fishsend.ui.SectionHeader
import com.fishsend.ui.SpeedChart
import com.fishsend.ui.StatusDot
import com.fishsend.ui.ToggleRow
class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Engine.init(this)
        Engine.start()
        TransferService.start(this)
        // 电脑备份能力是 YYsend 自己的原生模块：启动本机控制服务（127.0.0.1:42970）
        BackupServer.start(this)
        requestNotifPermission()
        ensureReceiveDirPermission()
        // 主题必须在 setContent 之前装好，否则首帧会闪一下默认配色
        FishColors.apply(Engine.theme)
        handleShareIntent(intent)
        handleTestSend(intent)
        setContent {
            MaterialTheme(colorScheme = fishColorScheme()) {
                FishSendApp(this)
            }
        }
    }

    /** 默认接收目录是公共的 Download/yysend；首次启动引导授予「所有文件访问」权限。 */
    private fun ensureReceiveDirPermission() {
        if (android.os.Build.VERSION.SDK_INT < 30) return
        if (android.os.Environment.isExternalStorageManager()) return
        val prefs = getSharedPreferences("fishsend", MODE_PRIVATE)
        if (prefs.getBoolean("askedAllFilesForRecv", false)) return
        prefs.edit().putBoolean("askedAllFilesForRecv", true).apply()
        try {
            android.widget.Toast.makeText(this, "请允许 YYsend 访问所有文件：接收的文件会保存到 Download/yysend", android.widget.Toast.LENGTH_LONG).show()
            startActivity(Intent(android.provider.Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION, android.net.Uri.parse("package:$packageName")))
        } catch (_: Throwable) {
            runCatching { startActivity(Intent(android.provider.Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION)) }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        // 热启动（App 已在前台时又收到分享/am start）走这里。
        // 之前 manifest 缺 launchMode="singleTop"，系统会新建一个实例走 onCreate，
        // 于是这条路径永远不执行 —— 表现就是「App 开着时分享文件进来没反应」。
        setIntent(intent)
        com.fishsend.core.DbgLog.i(this, "onNewIntent: action=${intent.action} hasFsPaths=${intent.hasExtra("fs_paths")}")
        handleShareIntent(intent)
        handleTestSend(intent)
    }

    /** Scripted/benchmark trigger: adb shell am start -n com.fishsend/.MainActivity
     *  --es fs_paths "/sdcard/FishSendBench/big.bin" --es fs_addr "192.168.1.100:42990" */
    private fun handleTestSend(intent: Intent?) {
        if (intent == null) return
        val pathsStr = intent.getStringExtra("fs_paths") ?: return
        com.fishsend.core.DbgLog.i(this, "handleTestSend: paths=$pathsStr addr=${intent.getStringExtra("fs_addr")}")
        val addr = intent.getStringExtra("fs_addr") ?: return
        val paths = pathsStr.split(",").map { it.trim() }.filter { it.isNotEmpty() }
        if (paths.isEmpty()) return
        intent.getStringExtra("fs_lanes")?.toIntOrNull()?.let { Engine.lanes = it.coerceIn(1, 16) }
        intent.getStringExtra("fs_chunk")?.toIntOrNull()?.let { Engine.chunkKB = it.coerceIn(64, 16384) }
        intent.getStringExtra("fs_nomtime")?.let { Engine.noMTime = it == "1" || it.equals("true", true) }
        Engine.sendPaths(paths, addr, addr)
    }

    private fun requestNotifPermission() {
        if (Build.VERSION.SDK_INT >= 33 &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 100)
        }
    }

    /** Receive ACTION_SEND / SEND_MULTIPLE from other apps: pick a peer then send. */
    private fun handleShareIntent(intent: Intent?) {
        if (intent == null) return
        val uris = ArrayList<Uri>()
        when (intent.action) {
            Intent.ACTION_SEND -> {
                val u = intent.getParcelableExtra<Uri>(Intent.EXTRA_STREAM)
                if (u != null) uris.add(u)
            }
            Intent.ACTION_SEND_MULTIPLE -> {
                val us = intent.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM)
                if (us != null) uris.addAll(us)
            }
        }
        if (uris.isEmpty()) return
        // Stash for the UI to pick a destination peer.
        pendingShare = uris
    }

    companion object {
        var pendingShare by mutableStateOf<List<Uri>?>(null)
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun FishSendApp(activity: ComponentActivity) {
    // Android 15 起强制 edge-to-edge：渐变背景要铺到状态栏/手势条后面，
    // 但内容必须按 safeDrawing 让开，否则标题会被状态栏压住。
    //
    // 旧版是「底部四页签」各占一屏；现在整屏交给「传输流水线」外壳：
    // 选设备 → 选文件 → 发送 同屏走完，接收/历史/设置收进顶栏抽屉，
    // 传输中整屏切成速度仪表盘。实现见 ui/Flow.kt。
    Scaffold(
        containerColor = Color.Transparent,
        contentWindowInsets = WindowInsets(0, 0, 0, 0),
    ) { pad ->
        Box(
            Modifier
                .fillMaxSize()
                .background(
                    Brush.verticalGradient(
                        listOf(FishColors.bgTop, FishColors.bgMid, FishColors.bgBottom)
                    )
                )
        ) {
            // 主题色柔光：只铺在顶部，内容层保持清晰对比度。
            Box(
                Modifier
                    .align(Alignment.TopCenter)
                    .fillMaxWidth()
                    .height(260.dp)
                    .background(
                        Brush.verticalGradient(
                            listOf(FishColors.ac.copy(alpha = 0.10f), Color.Transparent)
                        )
                    )
            )
            Box(
                Modifier
                    .fillMaxSize()
                    .padding(pad)
                    .windowInsetsPadding(WindowInsets.safeDrawing)
            ) {
                FlowBody(activity)
            }
        }
    }
}

/** 页面切换时给个平滑过渡，避免内容突然跳变。 */
@Composable
fun TransferStrip() {
    val sendActive = Engine.jobs.any { it.state == JobState.SENDING || it.state == JobState.WALKING }
    val recvActive = Engine.recv.active
    if (!sendActive && !recvActive) {
        Spacer(Modifier.height(0.dp))
        return
    }
    val frac = if (recvActive) {
        val r = Engine.recv
        if (r.totalBytes > 0) r.recvBytes.toFloat() / r.totalBytes else 0f
    } else {
        val j = Engine.jobs.lastOrNull { it.state == JobState.SENDING || it.state == JobState.WALKING }
        if (j != null && j.totalBytes > 0) j.sentBytes.toFloat() / j.totalBytes else 0f
    }
    LinearProgressIndicator(
        progress = { frac.coerceIn(0f, 1f) },
        modifier = Modifier.fillMaxWidth().height(2.dp),
        color = if (recvActive) FishColors.green else FishColors.ac,
        trackColor = Color.Transparent,
    )
}



// ---------- 接收页（顶栏抽屉内容） ----------

@Composable
fun RecvPage() {
    val r = Engine.recv
    val ctx = LocalContext.current
    var showFiles by remember { mutableStateOf(false) }
    var tick by remember { mutableStateOf(0) }
    var pageMsg by remember { mutableStateOf("") }
    val dir = Engine.receiveDirPath
    val files = remember(tick, dir, r.active) { com.fishsend.core.FileManager.list(dir) }
    val total = remember(tick, dir, r.active) { com.fishsend.core.FileManager.totalSize(dir) }

    Column(
        Modifier.fillMaxSize().padding(horizontal = 14.dp).verticalScroll(rememberScrollState())
    ) {
        // 状态卡
        FishCard(borderColor = if (r.active) FishColors.ac else FishColors.hairline) {
            Column {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    StatusDot(if (r.active) FishColors.ac else FishColors.green)
                    Spacer(Modifier.width(8.dp))
                    Text(
                        if (r.active) "正在接收" else "待命",
                        fontSize = 12.sp, color = if (r.active) FishColors.ac else FishColors.textMute,
                        modifier = Modifier.weight(1f),
                    )
                    Text(
                        "保存到 ${Engine.receiveDirPath.substringAfterLast('/')}",
                        fontSize = 10.5.sp, color = FishColors.textFaint, maxLines = 1,
                    )
                }
                Spacer(Modifier.height(9.dp))
                if (r.active) {
                    Text(
                        Engine.fmtSpeed(r.speedBps),
                        fontSize = 32.sp, fontWeight = FontWeight.Bold,
                        color = FishColors.ac,
                    )
                    Text(
                        "来自 ${r.peer} · ${r.doneFiles}/${r.totalFiles} 个文件 · ${Engine.fmtMB(r.recvBytes)} / ${Engine.fmtMB(r.totalBytes)}",
                        fontSize = 11.5.sp, color = FishColors.textMute,
                    )
                    val frac = if (r.totalBytes > 0) r.recvBytes.toFloat() / r.totalBytes else 0f
                    LinearProgressIndicator(
                        progress = { frac.coerceIn(0f, 1f) },
                        modifier = Modifier.fillMaxWidth().padding(top = 9.dp).height(5.dp),
                        color = FishColors.ac, trackColor = FishColors.surface0,
                    )
                    Spacer(Modifier.height(12.dp))
                    SpeedChart(Engine.speedHist, Engine.speedPeak, Engine.speedAvg)
                    val eta = Engine.etaText()
                    if (eta.isNotBlank()) {
                        Text(
                            eta, fontSize = 11.sp, color = FishColors.textFaint,
                            modifier = Modifier.padding(top = 4.dp),
                        )
                    }
                    // 主动停止：对方传到一半、传错了、或者只是不想现在收，都得有个出口。
                    // 走 Engine.stopReceiving()，已收到的部分和续传位图都保留。
                    Spacer(Modifier.height(10.dp))
                    FishButton(
                        "停止接收",
                        modifier = Modifier.fillMaxWidth(),
                        danger = true,
                        enabled = r.active,
                    ) { Engine.stopReceiving() }
                } else if (r.summary.isNotBlank()) {
                    Text(
                        r.summary, fontSize = 13.sp, color = FishColors.green,
                    )
                } else {
                    Text(
                        "还没收到文件", fontSize = 13.sp, color = FishColors.textMute,
                    )
                    Text(
                        "别人发给你之后会出现在下面",
                        fontSize = 11.sp, color = FishColors.textFaint,
                        modifier = Modifier.padding(top = 2.dp),
                    )
                }
            }
        }

        Spacer(Modifier.height(16.dp))
        SectionHeader(
            "接收目录",
            "${files.size} 项 · ${Engine.fmtMB(total)}",
            accent = FishColors.green,
            trailing = {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Row(
                        Modifier
                            .clip(RoundedCornerShape(9.dp))
                            .background(FishColors.surface2)
                            .clickable {
                                val err = com.fishsend.core.FileOpener.openInSystemFiles(ctx, java.io.File(dir))
                                pageMsg = err ?: "已调起系统文件管理器"
                            }
                            .padding(horizontal = 9.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text("打开目录", fontSize = 12.sp, color = FishColors.ac)
                    }
                    Spacer(Modifier.width(6.dp))
                    Row(
                        Modifier
                            .clip(RoundedCornerShape(9.dp))
                            .background(FishColors.surface2)
                            .clickable { showFiles = true }
                            .padding(horizontal = 10.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        FishIconView(FishIcon.Folder, FishColors.ac, 14.dp, 1.7.dp)
                        Spacer(Modifier.width(5.dp))
                        Text("浏览", fontSize = 12.sp, color = FishColors.ac)
                    }
                }
            },
        )

        if (pageMsg.isNotBlank()) {
            Text(
                pageMsg, fontSize = 12.sp, color = FishColors.green,
                modifier = Modifier.padding(bottom = 8.dp),
            )
        }
        if (files.isNotEmpty()) {
            Text(
                "点文件直接打开（APK 点安装），点「浏览」进入子目录管理 / 导出 / 删除",
                fontSize = 10.5.sp, color = FishColors.textFaint,
                modifier = Modifier.padding(bottom = 6.dp),
            )
        }

        if (files.isEmpty()) {
            FishCard(pad = 0.dp) {
                EmptyState(FishIcon.Folder, "接收目录是空的", "收到的文件会出现在这里")
            }
        } else {
            FishCard(pad = 10.dp) {
                Column {
                    files.take(12).forEachIndexed { i, f ->
                        if (i > 0) HairLine()
                        Row(
                            Modifier.fillMaxWidth().clickable {
                                if (f.isDir) {
                                    showFiles = true
                                } else {
                                    val m = com.fishsend.core.FileOpener.open(ctx, java.io.File(f.path))
                                    pageMsg = m ?: (if (com.fishsend.core.FileOpener.isApkLike(f.name)) "正在调起安装器…" else "正在打开…")
                                }
                            }.padding(vertical = 9.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            FishIconView(
                                if (f.isDir) FishIcon.Folder else FishIcon.File,
                                if (f.isDir) FishColors.ac else FishColors.textMute, 17.dp, 1.7.dp,
                            )
                            Spacer(Modifier.width(10.dp))
                            Column(Modifier.weight(1f)) {
                                Text(
                                    f.name, fontSize = 13.sp, color = FishColors.textBase, maxLines = 1,
                                )
                                Text(
                                    if (f.isDir) "${f.childCount} 个文件 · ${Engine.fmtMB(f.size)} · 点浏览进入"
                                    else Engine.fmtMB(f.size) + (if (com.fishsend.core.FileOpener.isApkLike(f.name)) " · 点安装" else " · 点打开"),
                                    fontSize = 10.5.sp, color = FishColors.textFaint,
                                )
                            }
                            if (!f.isDir) {
                                Text(
                                    if (com.fishsend.core.FileOpener.isApkLike(f.name)) "安装" else "打开",
                                    fontSize = 12.sp, color = FishColors.ac,
                                    modifier = Modifier.padding(horizontal = 6.dp),
                                )
                            }
                        }
                    }
                    if (files.size > 12) {
                        Text(
                            "还有 ${files.size - 12} 项，点右上角「管理」看全部",
                            fontSize = 11.sp, color = FishColors.textFaint,
                            modifier = Modifier.padding(top = 8.dp),
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(10.dp))
    }

    if (showFiles) FileManagerDialog(onDismiss = { showFiles = false; tick++ })
}

// ---------- 历史页 ----------

@Composable
fun HistPage() {
    var expanded by remember { mutableStateOf(false) }
    var keyword by remember { mutableStateOf("") }
    var filter by remember { mutableStateOf(0) } // 0 全部 1 发送 2 接收
    @Suppress("UNUSED_VARIABLE") val v = com.fishsend.core.History.version

    val all = com.fishsend.core.History.list()
    val list = all.filter { e ->
        val okKind = when (filter) {
            1 -> e.kind == "send"
            2 -> e.kind == "recv"
            else -> true
        }
        val okKey = keyword.isBlank() ||
            e.rootName.contains(keyword, true) || e.peer.contains(keyword, true)
        okKind && okKey
    }

    Column(
        Modifier.fillMaxSize().padding(horizontal = 14.dp).verticalScroll(rememberScrollState())
    ) {
        OutlinedTextField(
            value = keyword, onValueChange = { keyword = it },
            label = { Text("搜索文件名或设备名", fontSize = 12.sp) },
            singleLine = true, modifier = Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(12.dp),
        )
        Spacer(Modifier.height(10.dp))

        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            listOf("全部", "发送", "接收").forEachIndexed { i, label ->
                val on = filter == i
                Box(
                    Modifier
                        .padding(end = 8.dp)
                        .clip(RoundedCornerShape(9.dp))
                        .background(if (on) FishColors.ac else FishColors.surface2)
                        .clickable { filter = i }
                        .padding(horizontal = 13.dp, vertical = 6.dp)
                ) {
                    Text(
                        label, fontSize = 12.sp,
                        color = if (on) FishColors.onAccent else FishColors.textMute,
                        fontWeight = if (on) FontWeight.SemiBold else FontWeight.Normal,
                    )
                }
            }
            Spacer(Modifier.weight(1f))
            if (all.isNotEmpty()) {
                Text(
                    "清空",
                    fontSize = 12.sp, color = FishColors.textMute,
                    modifier = Modifier
                        .clip(RoundedCornerShape(9.dp))
                        .clickable { com.fishsend.core.History.clear() }
                        .padding(horizontal = 10.dp, vertical = 6.dp),
                )
            }
        }

        Spacer(Modifier.height(12.dp))
        if (list.isEmpty()) {
            FishCard(pad = 0.dp) {
                EmptyState(
                    FishIcon.Hist,
                    if (all.isEmpty()) "还没有传输记录" else "没有匹配的记录",
                    if (all.isEmpty()) "发送和接收完成后会自动记下来" else "换个关键词试试",
                )
            }
        } else {
            val shown = if (expanded) list else list.take(8)
            shown.forEach { e -> HistoryCard(e) }
            if (list.size > 8) {
                Text(
                    if (expanded) "收起" else "查看全部 ${list.size} 条",
                    fontSize = 12.sp, color = FishColors.ac,
                    modifier = Modifier
                        .fillMaxWidth()
                        .clickable { expanded = !expanded }
                        .padding(vertical = 10.dp),
                )
            }
        }
        Spacer(Modifier.height(10.dp))
    }
}

// ---------- 设置页 ----------

@Composable
fun SettingsPage(activity: ComponentActivity) {
    var name by remember { mutableStateOf(Engine.deviceName) }
    var lanes by remember { mutableStateOf(Engine.lanes) }
    var dirMsg by remember { mutableStateOf("") }
    var dirMsgOk by remember { mutableStateOf(true) }

    val dirPicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri ->
        if (uri != null) {
            val p = treeRealPath(activity, uri)
            if (p == null) {
                dirMsg = "这个目录拿不到真实路径（建议选 Download 或存储根目录）"
                dirMsgOk = false
            } else {
                val err = Engine.setReceiveDir(p)
                if (err == null) {
                    dirMsg = "已改为 $p"
                    dirMsgOk = true
                } else {
                    dirMsg = err
                    dirMsgOk = false
                }
            }
        }
    }

    Column(
        Modifier.fillMaxSize().padding(horizontal = 14.dp).verticalScroll(rememberScrollState())
    ) {
        SectionHeader("本机", "改完点保存立即生效")
        FishCard {
            Column {
                OutlinedTextField(
                    value = name, onValueChange = { name = it },
                    label = { Text("设备名称", fontSize = 12.sp) },
                    singleLine = true, modifier = Modifier.fillMaxWidth(),
                    shape = RoundedCornerShape(12.dp),
                )
                Spacer(Modifier.height(9.dp))
                Text(
                    "本机地址 " + Engine.localIPs.joinToString(" / ").ifBlank { "无网络" },
                    fontSize = 11.sp, color = FishColors.textFaint,
                )
            }
        }

        Spacer(Modifier.height(16.dp))
        SectionHeader("传输参数", "影响速度的关键开关")
        ToggleRow(
            "极速模式",
            "不保留文件时间戳，小文件快约 30%",
            Engine.noMTime,
        ) { Engine.noMTime = it }
        Spacer(Modifier.height(7.dp))
        ToggleRow(
            "严格校验",
            "整文件 xxhash64（默认只校验每块 CRC32C）",
            Engine.strictHash,
        ) { Engine.strictHash = it }

        Spacer(Modifier.height(9.dp))
        FishCard {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(
                        "并行通道数", fontSize = 13.5.sp,
                        fontWeight = FontWeight.Medium, color = FishColors.textHi,
                    )
                    Text(
                        "1–16，8 最优；越多不一定越快",
                        fontSize = 10.5.sp, color = FishColors.textFaint,
                    )
                }
                // 步进器
                Row(verticalAlignment = Alignment.CenterVertically) {
                    StepBtn("−") { lanes = (lanes - 1).coerceIn(1, 16) }
                    Text(
                        "$lanes",
                        fontSize = 19.sp, fontWeight = FontWeight.Bold,
                        color = FishColors.ac,
                        modifier = Modifier.padding(horizontal = 13.dp),
                    )
                    StepBtn("+") { lanes = (lanes + 1).coerceIn(1, 16) }
                }
            }
        }

        Spacer(Modifier.height(16.dp))
        SectionHeader("接收目录", accent = FishColors.green)
        FishCard {
            Column {
                Text(
                    Engine.receiveDirPath,
                    fontSize = 11.5.sp, color = FishColors.textBase, maxLines = 2,
                )
                Spacer(Modifier.height(10.dp))
                FishButton("更改目录…", icon = FishIcon.FolderOpen) { dirPicker.launch(null) }
                if (dirMsg.isNotBlank()) {
                    Text(
                        dirMsg, fontSize = 11.sp,
                        color = if (dirMsgOk) FishColors.green else FishColors.red,
                        modifier = Modifier.padding(top = 8.dp),
                    )
                }
            }
        }

        Spacer(Modifier.height(16.dp))
        SectionHeader("界面主题", "点击色卡立即切换，两端共用同一套配色")
        FishCard {
            Column {
                Row(
                    Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    FishThemes.all.forEach { t ->
                        ThemeSwatch(t, selected = FishColors.current.id == t.id) {
                            Engine.theme = t.id
                            FishColors.apply(t.id)
                            Engine.saveSettings()
                        }
                    }
                }
                Spacer(Modifier.height(10.dp))
                Text(
                    "当前：${FishColors.current.name} · 点一下立即生效，和 Windows 端选同一套就是统一风格",
                    fontSize = 11.sp, color = FishColors.textMute,
                )
            }
        }

        Spacer(Modifier.height(18.dp))
        FishButton(
            "保存设置", icon = FishIcon.Settings, primary = true,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Engine.deviceName = name.ifBlank { "android" }
            Engine.lanes = lanes.coerceIn(1, 16)
            Engine.saveSettings()
            dirMsg = "已保存"
            dirMsgOk = true
        }
        Spacer(Modifier.height(20.dp))
    }
}

/** 主题色卡：用该主题自己的背景/强调色画小样，点一下即可实时切换。 */
@Composable
private fun ThemeSwatch(t: FishPalette, selected: Boolean, onClick: () -> Unit) {
    Column(
        Modifier
            .width(118.dp)
            .clip(RoundedCornerShape(16.dp))
            .background(Brush.linearGradient(listOf(t.bgTop, t.bgBottom)))
            .border(if (selected) 1.5.dp else 1.dp, if (selected) t.ac else t.line, RoundedCornerShape(16.dp))
            .clickable { onClick() }
            .padding(11.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(
                Modifier.size(28.dp).clip(CircleShape).background(t.ac),
                contentAlignment = Alignment.Center,
            ) {
                Box(Modifier.size(9.dp).clip(CircleShape).background(t.onAccent.copy(alpha = 0.55f)))
            }
            Spacer(Modifier.width(7.dp))
            Column(Modifier.weight(1f)) {
                Box(Modifier.fillMaxWidth().height(6.dp).clip(CircleShape).background(t.textMute.copy(alpha = 0.55f)))
                Spacer(Modifier.height(5.dp))
                Box(Modifier.fillMaxWidth(0.66f).height(5.dp).clip(CircleShape).background(t.textFaint.copy(alpha = 0.5f)))
            }
        }
        Spacer(Modifier.height(11.dp))
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                t.name, fontSize = 12.5.sp, fontWeight = FontWeight.SemiBold,
                color = if (selected) t.textHi else t.textBase,
                modifier = Modifier.weight(1f),
            )
            if (selected) {
                Text("✓", fontSize = 13.sp, color = t.ac, fontWeight = FontWeight.Bold)
            }
        }
    }
}

/** 小步进按钮。 */
@Composable
fun StepBtn(label: String, onClick: () -> Unit) {
    Box(
        Modifier
            .size(30.dp)
            .clip(RoundedCornerShape(9.dp))
            .background(FishColors.surface2)
            .clickable { onClick() },
        contentAlignment = Alignment.Center,
    ) {
        Text(label, fontSize = 16.sp, color = FishColors.textBase, fontWeight = FontWeight.Bold)
    }
}


/** 一套配色。字段名和 Windows 端 design.go 的 theme 结构一一对应。 */
data class FishPalette(
    val id: String,
    val name: String,
    val bgTop: Color,
    val bgMid: Color,
    val bgBottom: Color,
    val card: Color,
    val sel: Color,
    val line: Color,
    val ac: Color,
    val green: Color,
    val red: Color,
    val dim: Color,
    val surface0: Color,
    val surface1: Color,
    val surface2: Color,
    val hairline: Color,
    val stroke: Color,
    val accentDim: Color,
    val onAccent: Color,
    val warning: Color,
    val textHi: Color,
    val textBase: Color,
    val textMute: Color,
    val textFaint: Color,
)

/**
 * 内置主题，和 Windows 端完全一致的五套。
 * 结构上都是「暗底 + 一个强调色」，只换色相，所以布局和对比度不会失控。
 */
object FishThemes {
    // 数值与 Windows 端 ui_glass.go 的 [data-theme] CSS 变量一一对应：
    //   --bg:#090c11 --panel:#0e131a --raise:#151c26 --hover:#1c2430
    //   --line:rgba(255,255,255,.07) --line2:rgba(255,255,255,.13)
    //   --ink:#edf2f8 --ink2:#b4bfce --ink3:#7c8898 --ink4:#566172
    //   --acc:#2dd4bf --accInk:#032a27 --warn:#fbbf24 --bad:#fb7185
    // 五套都是「暗底 + 一个主强调色」，只换色相与冷暖，不改变布局与对比度层级。
    val ocean = FishPalette(
        id = "ocean", name = "深海青",
        bgTop = Color(0xFF0E131A), bgMid = Color(0xFF090C11), bgBottom = Color(0xFF090C11),
        card = Color(0xFF0E131A), sel = Color(0xFF1C2430), line = Color(0x12FFFFFF),
        ac = Color(0xFF2DD4BF), green = Color(0xFF2DD4BF), red = Color(0xFFFB7185),
        dim = Color(0xFF7C8898),
        surface0 = Color(0xFF090C11), surface1 = Color(0xFF0E131A), surface2 = Color(0xFF151C26),
        hairline = Color(0x12FFFFFF), stroke = Color(0x21FFFFFF),
        accentDim = Color(0xFF14B8A6), onAccent = Color(0xFF032A27),
        warning = Color(0xFFFBBF24),
        textHi = Color(0xFFEDF2F8), textBase = Color(0xFFB4BFCE),
        textMute = Color(0xFF7C8898), textFaint = Color(0xFF566172),
    )

    /** 暗夜紫：薰衣草紫主色 + 冷紫基底。 */
    val violet = FishPalette(
        id = "violet", name = "暗夜紫",
        bgTop = Color(0xFF1C1434), bgMid = Color(0xFF0E0A1D), bgBottom = Color(0xFF080612),
        card = Color(0xFF151025), sel = Color(0xFF2A2145), line = Color(0x14FFFFFF),
        ac = Color(0xFFB794F6), green = Color(0xFFB794F6), red = Color(0xFFFB7185),
        dim = Color(0xFF8B7BA8),
        surface0 = Color(0xFF080612), surface1 = Color(0xFF151025), surface2 = Color(0xFF1F1834),
        hairline = Color(0x14FFFFFF), stroke = Color(0x2AFFFFFF),
        accentDim = Color(0xFF7C3AED), onAccent = Color(0xFF1A0F35),
        warning = Color(0xFFFBBF24),
        textHi = Color(0xFFF3EEFF), textBase = Color(0xFFC4B5D9),
        textMute = Color(0xFF8B7BA8), textFaint = Color(0xFF62537E),
    )

    /** 暖阳橙：琥珀橙主色 + 暖棕黑基底。 */
    val ember = FishPalette(
        id = "ember", name = "暖阳橙",
        bgTop = Color(0xFF2A1610), bgMid = Color(0xFF150C0A), bgBottom = Color(0xFF0B0706),
        card = Color(0xFF20120E), sel = Color(0xFF3A2118), line = Color(0x16FFFFFF),
        ac = Color(0xFFFB923C), green = Color(0xFFFDBA74), red = Color(0xFFFB7185),
        dim = Color(0xFFA68A7A),
        surface0 = Color(0xFF100A08), surface1 = Color(0xFF20120E), surface2 = Color(0xFF2D1A14),
        hairline = Color(0x14FFFFFF), stroke = Color(0x2CFFFFFF),
        accentDim = Color(0xFFEA580C), onAccent = Color(0xFF2A1406),
        warning = Color(0xFFFCD34D),
        textHi = Color(0xFFFFF1E8), textBase = Color(0xFFE0C4B6),
        textMute = Color(0xFFA68A7A), textFaint = Color(0xFF70574A),
    )

    /** 墨林绿：翡翠绿主色 + 深林基底。 */
    val forest = FishPalette(
        id = "forest", name = "墨林绿",
        bgTop = Color(0xFF0D211B), bgMid = Color(0xFF07140F), bgBottom = Color(0xFF040C09),
        card = Color(0xFF0D1D18), sel = Color(0xFF1D3A30), line = Color(0x12FFFFFF),
        ac = Color(0xFF6EE7B7), green = Color(0xFF6EE7B7), red = Color(0xFFFB7185),
        dim = Color(0xFF78998A),
        surface0 = Color(0xFF07120F), surface1 = Color(0xFF0D1D18), surface2 = Color(0xFF152D24),
        hairline = Color(0x12FFFFFF), stroke = Color(0x24FFFFFF),
        accentDim = Color(0xFF10B981), onAccent = Color(0xFF03251A),
        warning = Color(0xFFFBBF24),
        textHi = Color(0xFFECFDF5), textBase = Color(0xFFB7D6C9),
        textMute = Color(0xFF78998A), textFaint = Color(0xFF4F6B5F),
    )

    /** 石墨灰：蓝灰石墨基底 + 长春花蓝主色。 */
    val graphite = FishPalette(
        id = "graphite", name = "石墨灰",
        bgTop = Color(0xFF171E2B), bgMid = Color(0xFF0B0F17), bgBottom = Color(0xFF07090E),
        card = Color(0xFF121824), sel = Color(0xFF273144), line = Color(0x12FFFFFF),
        ac = Color(0xFFA5B4FC), green = Color(0xFFA5B4FC), red = Color(0xFFFB7185),
        dim = Color(0xFF8794A7),
        surface0 = Color(0xFF0B0F17), surface1 = Color(0xFF121824), surface2 = Color(0xFF1B2230),
        hairline = Color(0x12FFFFFF), stroke = Color(0x22FFFFFF),
        accentDim = Color(0xFF6366F1), onAccent = Color(0xFF10152A),
        warning = Color(0xFFFBBF24),
        textHi = Color(0xFFF1F5F9), textBase = Color(0xFFC1CCDA),
        textMute = Color(0xFF8794A7), textFaint = Color(0xFF586578),
    )

    val all = listOf(ocean, violet, ember, forest, graphite)

    fun byId(id: String?): FishPalette = all.firstOrNull { it.id == id } ?: ocean
}

/**
 * 当前主题。用 mutableStateOf 存，切换时所有读 FishColors 的组件自动重组，
 * 不用重启 App。所有颜色都写成 get() 读当前 palette，调用处一行都不用改。
 */
object FishColors {
    var current by mutableStateOf(FishThemes.ocean)
        private set

    fun apply(id: String) {
        current = FishThemes.byId(id)
    }

    val bgTop: Color get() = current.bgTop
    val bgMid: Color get() = current.bgMid
    val bgBottom: Color get() = current.bgBottom
    val card: Color get() = current.card
    val sel: Color get() = current.sel
    val line: Color get() = current.line
    val ac: Color get() = current.ac
    val green: Color get() = current.green
    val red: Color get() = current.red
    val dim: Color get() = current.dim

    // 语义色板，和 Windows 端 design.go 对齐
    val surface0: Color get() = current.surface0
    val surface1: Color get() = current.surface1
    val surface2: Color get() = current.surface2
    val hairline: Color get() = current.hairline
    val stroke: Color get() = current.stroke
    val accentDim: Color get() = current.accentDim
    val onAccent: Color get() = current.onAccent
    val warning: Color get() = current.warning
    val textHi: Color get() = current.textHi
    val textBase: Color get() = current.textBase
    val textMute: Color get() = current.textMute
    val textFaint: Color get() = current.textFaint
}

/** 把 Material3 默认的紫色主题换成当前主题的强调色。 */
@Composable
fun fishColorScheme() = darkColorScheme(
    primary = FishColors.ac,
    onPrimary = FishColors.onAccent,
    primaryContainer = FishColors.accentDim,
    onPrimaryContainer = FishColors.ac,
    secondary = FishColors.green,
    onSecondary = FishColors.onAccent,
    background = FishColors.bgMid,
    onBackground = FishColors.textHi,
    surface = FishColors.card,
    onSurface = FishColors.textHi,
    surfaceVariant = FishColors.sel,
    onSurfaceVariant = FishColors.dim,
    outline = FishColors.line,
    error = FishColors.red,
    onError = Color(0xFF2A0A10),
)

@Composable
fun SectionTitle(t: String, modifier: Modifier = Modifier) {
    Text(
        t.uppercase(),
        fontWeight = FontWeight.Bold, fontSize = 12.sp,
        color = FishColors.ac,
        modifier = modifier.padding(bottom = 7.dp),
    )
}

/** 历史记录列表：最新在上，默认只显示 6 条，点开看全部。 */
@Composable
fun HistoryPanel() {
    var expanded by remember { mutableStateOf(false) }
    // 读 version 让新传完的记录能立刻刷新出来
    @Suppress("UNUSED_VARIABLE") val v = com.fishsend.core.History.version
    val list = com.fishsend.core.History.list()
    if (list.isEmpty()) return

    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
        SectionTitle("历史记录", Modifier.weight(1f))
        TextButton(onClick = { com.fishsend.core.History.clear() }) {
            Text("清空", color = FishColors.dim, fontSize = 12.sp)
        }
    }
    val shown = if (expanded) list else list.take(6)
    shown.forEach { e -> HistoryCard(e) }
    if (list.size > 6) {
        TextButton(onClick = { expanded = !expanded }, modifier = Modifier.fillMaxWidth()) {
            Text(
                if (expanded) "收起" else "查看全部 ${list.size} 条",
                color = FishColors.ac, fontSize = 12.sp,
            )
        }
    }
}

@Composable
fun HistoryCard(e: com.fishsend.core.HistEntry) {
    val send = e.kind == "send"
    Card(
        Modifier.fillMaxWidth().padding(vertical = 3.dp),
        shape = RoundedCornerShape(12.dp),
        colors = CardDefaults.cardColors(containerColor = FishColors.card),
        border = BorderStroke(1.dp, FishColors.line),
    ) {
        Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(
                Modifier.size(26.dp).clip(CircleShape)
                    .background(if (send) FishColors.ac else FishColors.green),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    if (send) "↑" else "↓",
                    fontSize = 13.sp, fontWeight = FontWeight.Bold,
                    color = Color(0xFF04212B),
                )
            }
            Spacer(Modifier.width(11.dp))
            Column(Modifier.weight(1f)) {
                Text(
                    e.rootName.ifBlank { e.peer.ifBlank { "(未知)" } },
                    fontWeight = FontWeight.Medium, fontSize = 13.5.sp,
                    maxLines = 1,
                )
                Text(
                    if (!e.ok) "${e.files} 个文件 · 失败"
                    else "${e.files} 个文件 · ${Engine.fmtMB(e.bytes)} · ${"%.1f".format(e.avgMBps)} MB/s",
                    fontSize = 11.5.sp, color = FishColors.dim, maxLines = 1,
                )
            }
            Text(
                if (send) "发出" else "收到",
                fontSize = 11.sp, color = if (send) FishColors.ac else FishColors.green,
            )
        }
    }
}

@Composable
fun RecvCard() {
    val r = Engine.recv
    var showFiles by remember { mutableStateOf(false) }
    Card(
        Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(14.dp),
        colors = CardDefaults.cardColors(containerColor = FishColors.card),
        border = BorderStroke(1.dp, if (r.active) FishColors.ac else FishColors.line),
    ) {
        Column(Modifier.padding(13.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("接收", fontWeight = FontWeight.SemiBold, fontSize = 14.sp, modifier = Modifier.weight(1f))
                if (r.active) Text("↓ 接收中", fontSize = 11.5.sp, color = FishColors.ac)
                // Android/data 下的文件第三方文件管理器进不去，只能在这儿删。
                Text(
                    "管理文件",
                    fontSize = 12.sp,
                    color = FishColors.ac,
                    modifier = Modifier
                        .clip(RoundedCornerShape(8.dp))
                        .clickable { showFiles = true }
                        .padding(horizontal = 8.dp, vertical = 4.dp),
                )
            }
            if (r.active) {
                Text(
                    "${Engine.fmtSpeed(r.speedBps)}",
                    fontSize = 30.sp, fontWeight = FontWeight.Bold,
                    color = FishColors.ac, modifier = Modifier.padding(top = 2.dp),
                )
                Text(
                    "来自 ${r.peer} · ${r.doneFiles}/${r.totalFiles} 个文件",
                    fontSize = 12.sp, color = FishColors.dim,
                )
                val frac = if (r.totalBytes > 0) r.recvBytes.toFloat() / r.totalBytes else 0f
                LinearProgressIndicator(
                    progress = { frac.coerceIn(0f, 1f) },
                    modifier = Modifier.fillMaxWidth().padding(top = 8.dp).height(5.dp),
                    color = FishColors.ac,
                    trackColor = FishColors.line,
                )
                Text(
                    "${Engine.fmtMB(r.recvBytes)} / ${Engine.fmtMB(r.totalBytes)}",
                    fontSize = 12.sp, color = FishColors.dim,
                    modifier = Modifier.padding(top = 5.dp),
                )
            } else if (r.summary.isNotBlank()) {
                Text(r.summary, fontSize = 13.sp, color = FishColors.green)
            } else {
                Text("待命 · 保存到 ${Engine.receiveDirPath}", fontSize = 12.sp, color = FishColors.dim)
            }
        }
    }
    if (showFiles) FileManagerDialog(onDismiss = { showFiles = false })
}

/**
 * 接收目录的文件管理 / 浏览弹窗：
 *  - 点文件夹进入、点「上一级」返回；点文件直接打开（图片/视频/文档用系统查看器）；
 *  - APK 及微信改名包（base.apk.1 / base.apk(2).1）点「安装」自动转成标准 .apk 交给系统安装器；
 *  - 支持导出到公共 Download/YYsend（方便在任意文件管理器里找到 Android/data 里的文件）；
 *  - 多选删除 / 清空保留，顶部可调用外部文件管理器打开当前目录。
 *
 * 用 AlertDialog + LazyColumn 而不是塞进主页，是因为主页外层已经是
 * verticalScroll，再套一层无限高度的 LazyColumn 会崩。
 */
@Composable
fun FileManagerDialog(onDismiss: () -> Unit) {
    val ctx = LocalContext.current
    val rootDir = remember { Engine.receiveDirPath }
    var curPath by remember { mutableStateOf(rootDir) }
    var tick by remember { mutableStateOf(0) }
    var sel by remember { mutableStateOf(setOf<String>()) }
    var msg by remember { mutableStateOf("") }
    var confirmClear by remember { mutableStateOf(false) }

    val files = remember(tick, curPath) { com.fishsend.core.FileManager.list(curPath) }
    val total = remember(tick, curPath) {
        files.sumOf { if (it.isDir) it.size else it.size }
    }
    val rootTotal = remember(tick, rootDir) { com.fishsend.core.FileManager.totalSize(rootDir) }
    val relPath = remember(curPath, rootDir) {
        if (curPath == rootDir) "" else curPath.removePrefix(rootDir).trimStart('/', '\\')
    }

    fun refresh() {
        tick++
        sel = emptySet()
    }

    fun act(msgText: String?) {
        if (msgText != null) msg = msgText
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = FishColors.card,
        titleContentColor = Color(0xFFE6EDF5),
        textContentColor = FishColors.dim,
        shape = RoundedCornerShape(16.dp),
        title = {
            Column {
                Text("接收的文件", fontWeight = FontWeight.SemiBold, fontSize = 16.sp)
                Text(
                    if (relPath.isEmpty()) "全部 ${files.size} 项 · ${Engine.fmtMB(rootTotal)}（点文件夹进入，点文件打开）"
                    else "当前子目录：$relPath · ${files.size} 项 · ${Engine.fmtMB(total)}",
                    fontSize = 11.sp, color = FishColors.dim,
                    modifier = Modifier.padding(top = 3.dp), maxLines = 2,
                )
            }
        },
        text = {
            Column {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    if (relPath.isNotEmpty()) {
                        TextButton(onClick = {
                            val parent = java.io.File(curPath).parent
                            curPath = if (parent != null && parent.startsWith(rootDir)) parent else rootDir
                            sel = emptySet(); msg = ""
                        }) { Text("↑ 上一级", color = FishColors.ac, fontSize = 12.sp) }
                    }
                    TextButton(onClick = {
                        curPath = rootDir; sel = emptySet(); msg = ""
                    }) { Text("根目录", color = if (relPath.isEmpty()) FishColors.dim else FishColors.ac, fontSize = 12.sp) }
                    TextButton(onClick = { refresh() }) { Text("刷新", color = FishColors.ac, fontSize = 12.sp) }
                }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    TextButton(onClick = {
                        act(com.fishsend.core.FileOpener.openInSystemFiles(ctx, java.io.File(curPath)))
                    }) { Text("文件管理器打开", color = FishColors.ac, fontSize = 12.sp) }
                    if (files.isNotEmpty()) {
                        TextButton(onClick = { sel = files.map { it.path }.toSet() }) {
                            Text("全选", color = FishColors.ac, fontSize = 12.sp)
                        }
                    }
                }
                if (msg.isNotBlank()) {
                    Text(msg, fontSize = 12.sp, color = FishColors.green,
                        modifier = Modifier.padding(bottom = 6.dp))
                }
                if (files.isEmpty()) {
                    Text("这里没有可显示的文件", fontSize = 13.sp, color = FishColors.dim)
                } else {
                    LazyColumn(Modifier.fillMaxWidth().heightIn(max = 330.dp)) {
                        items(files, key = { it.path }) { f ->
                            val checked = sel.contains(f.path)
                            val apk = !f.isDir && com.fishsend.core.FileOpener.isApkLike(f.name)
                            Row(
                                Modifier.fillMaxWidth()
                                    .clip(RoundedCornerShape(9.dp))
                                    .padding(vertical = 1.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Checkbox(
                                    checked = checked,
                                    onCheckedChange = { on ->
                                        sel = if (on) sel + f.path else sel - f.path
                                    },
                                    colors = CheckboxDefaults.colors(
                                        checkedColor = FishColors.ac,
                                        uncheckedColor = FishColors.line,
                                        checkmarkColor = Color(0xFF04212B),
                                    ),
                                )
                                Column(
                                    Modifier.weight(1f).clickable {
                                        if (f.isDir) {
                                            curPath = f.path; sel = emptySet(); msg = ""
                                        } else {
                                            act(com.fishsend.core.FileOpener.open(ctx, java.io.File(f.path)))
                                        }
                                    }.padding(vertical = 8.dp),
                                ) {
                                    Text(
                                        if (f.isDir) "📁 ${f.name}" else f.name,
                                        fontSize = 13.sp, color = Color(0xFFE6EDF5),
                                        maxLines = 1,
                                    )
                                    Text(
                                        if (f.isDir) "${f.childCount} 个文件 · ${Engine.fmtMB(f.size)} · 点进入"
                                        else Engine.fmtMB(f.size) + (if (apk) " · 点安装" else " · 点打开"),
                                        fontSize = 11.sp, color = FishColors.dim,
                                        maxLines = 1,
                                    )
                                }
                                if (apk) {
                                    TextButton(onClick = {
                                        act(com.fishsend.core.FileOpener.installApk(ctx, java.io.File(f.path)))
                                    }) { Text("安装", color = FishColors.ac, fontSize = 12.sp) }
                                }
                                if (!f.isDir) {
                                    TextButton(onClick = {
                                        act(com.fishsend.core.FileOpener.exportToDownload(ctx, java.io.File(f.path)))
                                    }) { Text("导出", color = FishColors.dim, fontSize = 12.sp) }
                                }
                            }
                        }
                    }
                }
            }
        },
        confirmButton = {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (sel.isNotEmpty()) {
                    TextButton(onClick = {
                        val n = sel.size
                        val failed = com.fishsend.core.FileManager.deleteAll(sel.toList())
                        msg = if (failed == 0) "已删除 $n 项" else "删除完成，$failed 项失败"
                        refresh()
                    }) {
                        Text("删除 (${sel.size})", color = FishColors.red, fontSize = 13.sp)
                    }
                    TextButton(onClick = { sel = emptySet() }) {
                        Text("取消选择", color = FishColors.dim, fontSize = 13.sp)
                    }
                } else if (relPath.isEmpty() && files.isNotEmpty()) {
                    TextButton(onClick = { confirmClear = true }) {
                        Text("清空", color = FishColors.red, fontSize = 13.sp)
                    }
                }
                TextButton(onClick = onDismiss) {
                    Text("关闭", color = FishColors.dim, fontSize = 13.sp)
                }
            }
        },
    )

    if (confirmClear) {
        AlertDialog(
            onDismissRequest = { confirmClear = false },
            containerColor = FishColors.card,
            titleContentColor = Color(0xFFE6EDF5),
            textContentColor = FishColors.dim,
            shape = RoundedCornerShape(16.dp),
            title = { Text("清空接收目录？", fontSize = 16.sp) },
            text = {
                Text("会删掉 ${files.size} 项、共 ${Engine.fmtMB(rootTotal)}，删了就找不回来。", fontSize = 13.sp)
            },
            confirmButton = {
                TextButton(onClick = {
                    val err = com.fishsend.core.FileManager.clearAll(rootDir)
                    msg = err ?: "已清空"
                    confirmClear = false
                    refresh()
                }) { Text("确定清空", color = FishColors.red, fontSize = 13.sp) }
            },
            dismissButton = {
                TextButton(onClick = { confirmClear = false }) {
                    Text("取消", color = FishColors.dim, fontSize = 13.sp)
                }
            },
        )
    }
}

@Composable
fun JobCard(j: com.fishsend.core.SendJob) {
    val active = j.state == JobState.SENDING || j.state == JobState.WALKING
    Card(
        Modifier.fillMaxWidth().padding(vertical = 3.dp),
        shape = RoundedCornerShape(14.dp),
        colors = CardDefaults.cardColors(containerColor = FishColors.card),
        border = BorderStroke(1.dp, if (active) FishColors.ac else FishColors.line),
    ) {
        Column(Modifier.padding(13.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    "${j.rootName} → ${j.peerName}",
                    fontWeight = FontWeight.Medium, fontSize = 14.sp,
                    modifier = Modifier.weight(1f),
                )
                val (label, color) = when (j.state) {
                    JobState.WALKING -> "扫描中" to FishColors.dim
                    JobState.SENDING -> "发送中" to FishColors.ac
                    JobState.DONE -> "完成" to FishColors.green
                    JobState.ERROR -> "失败" to FishColors.red
                    JobState.CANCELED -> "已取消" to FishColors.dim
                }
                Text(label, color = color, fontSize = 12.5.sp)
            }
            Text("${j.fileCount} 个文件 · ${Engine.fmtMB(j.totalBytes)}", fontSize = 12.sp, color = FishColors.dim)
            if (active) {
                Text(
                    Engine.fmtSpeed(j.speedBps),
                    fontSize = 26.sp, fontWeight = FontWeight.Bold,
                    color = FishColors.ac, modifier = Modifier.padding(top = 4.dp),
                )
                val frac = if (j.totalBytes > 0) j.sentBytes.toFloat() / j.totalBytes else 0f
                LinearProgressIndicator(
                    progress = { frac.coerceIn(0f, 1f) },
                    modifier = Modifier.fillMaxWidth().padding(top = 6.dp).height(5.dp),
                    color = FishColors.ac,
                    trackColor = FishColors.line,
                )
                Row(Modifier.padding(top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text("${j.doneFiles}/${j.fileCount}", fontSize = 12.sp, color = FishColors.dim, modifier = Modifier.weight(1f))
                    TextButton(onClick = { Engine.cancelJob(j.id) }) { Text("取消", color = FishColors.red) }
                }
                // 发送中的速度曲线：传大文件时最想确认的就是「会不会掉速」
                Spacer(Modifier.height(8.dp))
                SpeedChart(Engine.speedHist, Engine.speedPeak, Engine.speedAvg, height = 60.dp)
                val eta = Engine.etaText()
                if (eta.isNotBlank()) {
                    Text(
                        eta, fontSize = 11.sp, color = FishColors.textFaint,
                        modifier = Modifier.padding(top = 4.dp),
                    )
                }
            } else if (j.state == JobState.DONE) {
                Text(
                    "平均 ${"%.1f".format(j.avgMBps)} MB/s · ${j.elapsedMs}ms",
                    fontSize = 12.sp, color = FishColors.green,
                    modifier = Modifier.padding(top = 3.dp),
                )
            } else if (j.state == JobState.ERROR) {
                Text(j.error, fontSize = 12.sp, color = FishColors.red, modifier = Modifier.padding(top = 3.dp))
            }
        }
    }
}

@Composable
fun SettingsPanel(activity: ComponentActivity) {
    var name by remember { mutableStateOf(Engine.deviceName) }
    var lanes by remember { mutableStateOf(Engine.lanes.toString()) }
    var dirMsg by remember { mutableStateOf("") }
    var dirMsgOk by remember { mutableStateOf(true) }

    // 用系统目录选择器挑接收目录（需要 MANAGE_EXTERNAL_STORAGE，已声明）
    val dirPicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri ->
        if (uri != null) {
            val p = treeRealPath(activity, uri)
            if (p == null) {
                dirMsg = "这个目录拿不到真实路径，换一个再试（建议选 Download 或内部存储根）"
                dirMsgOk = false
            } else {
                val err = Engine.setReceiveDir(p)
                if (err == null) {
                    dirMsg = "接收目录已改为 $p"
                    dirMsgOk = true
                } else {
                    dirMsg = err
                    dirMsgOk = false
                }
            }
        }
    }

    Column(Modifier.fillMaxWidth()) {
        Text("设置", fontWeight = FontWeight.Bold, fontSize = 20.sp)
        Spacer(Modifier.height(14.dp))
        OutlinedTextField(
            value = name, onValueChange = { name = it }, label = { Text("设备名称") },
            singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp),
        )
        Spacer(Modifier.height(8.dp))
        OutlinedTextField(
            value = lanes, onValueChange = { lanes = it }, label = { Text("并行通道数 (1-16，8 最优)") },
            singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp),
        )

        Spacer(Modifier.height(10.dp))
        Card(
            Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(12.dp),
            colors = CardDefaults.cardColors(containerColor = FishColors.card),
            border = BorderStroke(1.dp, if (Engine.noMTime) FishColors.ac else FishColors.line),
        ) {
            Row(Modifier.padding(13.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("⚡ 极速模式", fontSize = 14.sp, fontWeight = FontWeight.Medium)
                    Text("不保留文件时间戳，小文件快约 30%", fontSize = 11.5.sp, color = FishColors.dim)
                }
                Switch(checked = Engine.noMTime, onCheckedChange = { Engine.noMTime = it })
            }
        }

        Spacer(Modifier.height(8.dp))
        Card(
            Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(12.dp),
            colors = CardDefaults.cardColors(containerColor = FishColors.card),
            border = BorderStroke(1.dp, FishColors.line),
        ) {
            Row(Modifier.padding(13.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("严格校验", fontSize = 14.sp, fontWeight = FontWeight.Medium)
                    Text("整文件 xxhash64（默认只校验每块 CRC32C）", fontSize = 11.5.sp, color = FishColors.dim)
                }
                Switch(checked = Engine.strictHash, onCheckedChange = { Engine.strictHash = it })
            }
        }

        Spacer(Modifier.height(12.dp))
        Card(
            Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(12.dp),
            colors = CardDefaults.cardColors(containerColor = FishColors.card),
            border = BorderStroke(1.dp, FishColors.line),
        ) {
            Column(Modifier.padding(13.dp)) {
                Text("接收目录", fontSize = 14.sp, fontWeight = FontWeight.Medium)
                Text(
                    Engine.receiveDirPath,
                    fontSize = 11.5.sp, color = FishColors.dim,
                    modifier = Modifier.padding(top = 2.dp),
                )
                Row(Modifier.padding(top = 8.dp)) {
                    OutlinedButton(onClick = { dirPicker.launch(null) }) { Text("更改目录…") }
                }
                if (dirMsg.isNotBlank()) {
                    Text(
                        dirMsg,
                        fontSize = 11.5.sp,
                        color = if (dirMsgOk) FishColors.green else FishColors.red,
                        modifier = Modifier.padding(top = 6.dp),
                    )
                }
            }
        }

        Spacer(Modifier.height(16.dp))
        Button(
            onClick = {
                Engine.deviceName = name.ifBlank { "android" }
                Engine.lanes = lanes.toIntOrNull()?.coerceIn(1, 16) ?: 8
                Engine.saveSettings()
            },
            modifier = Modifier.fillMaxWidth().height(50.dp),
            shape = RoundedCornerShape(13.dp),
        ) { Text("保存", fontSize = 15.sp, fontWeight = FontWeight.SemiBold) }
    }
}

/** 把 OpenDocumentTree 返回的 tree Uri 解成真实路径。
 *
 * 典型形态是 content://com.android.externalstorage.documents/tree/primary%3ADownload
 * —— 把 "primary:" 换成 /storage/emulated/0/ 就行。别的 provider 尽力而为。
 * 已经有 MANAGE_EXTERNAL_STORAGE，所以拿到路径后就能直接读写。
 */
private fun treeRealPath(activity: ComponentActivity, uri: Uri): String? {
    val docId = try {
        android.provider.DocumentsContract.getTreeDocumentId(uri)
    } catch (e: Exception) {
        uri.lastPathSegment?.substringAfterLast("tree/")
    } ?: return null
    // docId 形如 "primary:Download" 或 "home:" 或 "1A2B-3C4D:foo"
    val parts = docId.split(":", limit = 2)
    val vol = parts.getOrNull(0) ?: return null
    val rel = parts.getOrNull(1).orEmpty().trim('/')
    val base = when {
        vol.equals("primary", true) -> "/storage/emulated/0"
        vol.equals("home", true) -> "/storage/emulated/0"
        vol.length > 1 && !vol.contains("/") -> "/storage/$vol" // SD 卡卷号
        else -> return null
    }
    val path = if (rel.isEmpty()) base else "$base/$rel"
    // 目录得真能访问到才算数
    return if (java.io.File(path).let { it.isDirectory || it.mkdirs() }) path else null
}

/*
 * 这里原本有个 realPath(uri)，把 content:// 整份 copy 到 cacheDir 再返回路径。
 * 它是 ANR 的元凶：483MB 的分享文件在主线程 copyTo 会堵死 UI（实测 5 秒输入超时，
 * /data/anr/anr_*_00-50-38 的主线程栈就是 copyTo -> FileOutputStream.write）。
 * 现在分享直接走 Engine.sendContentUris -> Files.fromContentUris，
 * 用 openFileDescriptor 拿 FileChannel 零拷贝发送，不再需要这个函数。
 */
