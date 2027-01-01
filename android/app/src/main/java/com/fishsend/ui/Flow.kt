package com.fishsend.ui

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.net.wifi.p2p.WifiP2pDevice
import android.os.Build
import androidx.core.content.ContextCompat
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.MutableTransitionState
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.Popup
import androidx.compose.ui.window.PopupProperties
import com.fishsend.FishColors
import com.fishsend.HistPage
import com.fishsend.MainActivity
import com.fishsend.R
import com.fishsend.RecvPage
import com.fishsend.SettingsPage
import com.fishsend.core.Engine
import com.fishsend.core.BackupServer
import com.fishsend.core.JobState
import com.fishsend.core.SendJob
import com.fishsend.discovery.Peer
import com.fishsend.discovery.P2pShare
import com.fishsend.adb.UsbAdbHost
import com.fishsend.transfer.SendItem
import kotlinx.coroutines.delay
import org.json.JSONObject

// 与 Windows 端 ui_glass.go 同一套设计：顶栏（品牌 + 状态 + 图标入口）、
// 设备卡片、发送卡片（选内容 → 列表 → 发送）、传输中整屏视图、右上角三个侧栏。
//
// 与 Windows 端的两点差异：
//  1. 手机竖屏放不下左右两栏，所以设备卡片在上、发送卡片在下，整页滚动。
//  2. Windows 是「选文件 → 列表 → 点发送」；这里原本是选完立刻发。
//     改成和 Windows 一致：先攒在列表里，用户确认后再点发送。

private val Info = Color(0xFF60A5FA)
private val InfoDim = Color(0x2460A5FA)
private val AccHi = Color(0xFF5EEAD4)
private val AccLo = Color(0xFF14B8A6)

/** 发送面板的跨重组状态。抽出来是为了让下面几个卡片共用，不用一层层传十几个参数。 */
private class SendState {
    var targetAddr by mutableStateOf("")
    var targetName by mutableStateOf("")
    var manualAddr by mutableStateOf("")
    var msg by mutableStateOf("")
    var pendingRoot by mutableStateOf("")
    var pendingItems by mutableStateOf<List<SendItem>>(emptyList())
    var pendingTree by mutableStateOf<Uri?>(null)
    // P2P 目标不能再拼 USB 反向隧道（那条隧道通往电脑，不是 P2P 对端手机）。
    var targetIsP2p by mutableStateOf(false)
    // 目录遍历放到后台线程后，这里记「正在扫」，界面才不会看起来毫无反应。
    var scanning by mutableStateOf(false)

    val pendingCount: Int get() = pendingItems.size + (if (pendingTree != null) 1 else 0)

    // 实际发给对端的地址：只要探测到 USB 反向隧道就自动拼上（不再让用户选），
    // Engine 会按逗号拆成 WiFi + USB 两条链路并发。
    fun sendAddr(): String {
        if (targetIsP2p) return targetAddr
        val usb = Engine.usbPeer?.addr ?: return targetAddr
        if (targetAddr.isBlank()) return targetAddr
        if (targetAddr.split(',', '+').any { it.trim() == usb }) return targetAddr
        return "$targetAddr,$usb"
    }

    /** 选中一台设备：把它所有 WiFi 频段地址一起带上，USB 由 sendAddr 自动追加。 */
    fun selectPeer(p: Peer) {
        targetAddr = p.addrs.joinToString(",")
        targetName = p.announce.name
        targetIsP2p = p.announce.type == "p2p" || p.announce.type == "usbhost"
    }

    fun clearPending() {
        pendingItems = emptyList()
        pendingRoot = ""
        pendingTree = null
    }
}

/** 舞台入口：顶栏 + 发送面板/传输视图 + 侧栏。挂在 FishSendApp 的渐变背景里。 */
private fun backupTypeLabel(t: String): String = when (t) {
    "apk" -> "应用"; "user" -> "应用数据"; "user_de" -> "设备数据"
    "data" -> "额外文件"; "obb" -> "游戏资源包"; "media" -> "照片视频"; else -> t
}

/** 手机端只读进度条：电脑端发起的备份/恢复在平板界面上也能看到进度，并可在这里取消。 */
@Composable
private fun BackupProgressBanner() {
    var snap by remember { mutableStateOf<JSONObject?>(null) }
    var doneAt by remember { mutableStateOf(0L) }
    LaunchedEffect(Unit) {
        while (true) {
            val s = try { BackupServer.uiSnapshot() } catch (_: Throwable) { null }
            snap = s
            val st = s?.optString("state") ?: ""
            if (st == "running") {
                doneAt = 0L
            } else if (st.isNotEmpty() && doneAt == 0L) {
                doneAt = System.currentTimeMillis()
            }
            delay(400)
        }
    }
    val s = snap ?: return
    val st = s.optString("state")
    val running = st == "running"
    val showDone = !running && doneAt > 0L && (System.currentTimeMillis() - doneAt) < 3500L
    if (!running && !showDone) return
    val kind = s.optString("kind")
    var pct = 0.0
    var detail = ""
    var curItem = ""
    var doneApps = 0
    var totalApps = 0
    val pkgs = s.optJSONArray("packages")
    if (pkgs != null) {
        totalApps = pkgs.length()
        for (i in 0 until pkgs.length()) {
            val p = pkgs.optJSONObject(i) ?: continue
            val pstate = p.optString("state")
            if (pstate == "DONE" || pstate == "ERROR" || pstate == "CANCELED") doneApps++
            val items = p.optJSONArray("items") ?: continue
            for (j in 0 until items.length()) {
                val it = items.optJSONObject(j) ?: continue
                val ist = it.optString("state")
                if (ist == "PROCESSING" || ist == "DOWNLOADING") {
                    curItem = p.optString("label") + " · " + backupTypeLabel(it.optString("type"))
                    pct = it.optDouble("progress", 0.0)
                    detail = it.optString("content")
                }
            }
        }
    }
    val title = if (kind == "restore") "恢复到手机" else "备份到电脑"
    val stateTxt = when (st) {
        "done" -> "已完成"; "error" -> "失败"; "canceled" -> "已取消"
        else -> s.optString("stage").ifBlank { "进行中" }
    }
    Column(
        Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 4.dp)
            .clip(RoundedCornerShape(14.dp)).background(FishColors.card)
            .border(1.dp, FishColors.stroke, RoundedCornerShape(14.dp)).padding(12.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(8.dp).clip(CircleShape).background(if (st == "error") FishColors.red else if (st == "done") FishColors.ac else FishColors.green))
            Spacer(Modifier.width(8.dp))
            Text(title + " · " + stateTxt, color = FishColors.ac, fontSize = 13.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (running) {
                Text("取消", color = FishColors.red, fontSize = 12.sp, fontWeight = FontWeight.Medium,
                    modifier = Modifier.clip(RoundedCornerShape(8.dp)).clickable { BackupServer.cancelFromUi() }.padding(horizontal = 10.dp, vertical = 4.dp))
            }
        }
        if (running) {
            Spacer(Modifier.height(8.dp))
            Box(Modifier.fillMaxWidth().height(6.dp).clip(RoundedCornerShape(3.dp)).background(Color.White.copy(alpha = 0.08f))) {
                Box(Modifier.fillMaxWidth(pct.toFloat().coerceIn(0f, 1f)).height(6.dp).clip(RoundedCornerShape(3.dp)).background(FishColors.ac))
            }
            Spacer(Modifier.height(6.dp))
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(curItem.ifBlank { if (totalApps > 0) "已处理 $doneApps/$totalApps 个应用" else "准备中…" }, color = FishColors.dim, fontSize = 11.5.sp, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text("${(pct * 100).toInt()}%" + (if (detail.isNotBlank()) " · $detail" else ""), color = FishColors.dim, fontSize = 11.5.sp, maxLines = 1)
            }
        } else if (st == "error") {
            Spacer(Modifier.height(4.dp))
            Text(s.optString("error").ifBlank { "操作失败" }, color = FishColors.red, fontSize = 11.5.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
fun FlowBody(activity: ComponentActivity) {
    var sheet by remember { mutableStateOf("") }
    // 侧栏收起动画期间还要继续渲染内容，所以单独记一份「上一次打开的是哪个」
    var shown by remember { mutableStateOf("") }
    var xferKind by remember { mutableStateOf("") }
    // 用户按「返回」后记下这次传输的 key，避免立刻又被弹回传输视图
    var dismissed by remember { mutableStateOf("") }

    val activeJob = Engine.jobs.lastOrNull {
        it.state == JobState.SENDING || it.state == JobState.WALKING
    }
    val recvActive = Engine.recv.active
    val key2 = when {
        recvActive -> "recv"
        activeJob != null -> "send:${activeJob.id}"
        else -> ""
    }

    LaunchedEffect(key2) {
        when {
            key2.isEmpty() -> {
                // 一次传输结束后清掉“用户按过返回”的记录，否则下一次接收会一直不自动弹接收页。
                if (xferKind == "recv") xferKind = ""
                dismissed = ""
            }
            key2 != dismissed -> xferKind = if (key2 == "recv") "recv" else "send"
        }
    }
    LaunchedEffect(sheet) { if (sheet.isNotEmpty()) shown = sheet }

    Box(Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize()) {
            TopBar(
                recvActive = recvActive,
                recvPeer = Engine.recv.peer,
                onRecv = { sheet = "recv" },
                onHist = { sheet = "hist" },
                onSet = { sheet = "set" },
            )
            BackupProgressBanner()
            LiveBar(
                visible = activeJob != null && xferKind.isEmpty(),
                job = activeJob,
                onOpen = { dismissed = ""; xferKind = "send" },
            )
            ConnStatusStrip()
            Box(Modifier.weight(1f).fillMaxWidth()) {
                if (xferKind.isNotEmpty()) {
                    XferView(kind = xferKind, onBack = { dismissed = key2; xferKind = "" })
                } else {
                    SendPane(activity)
                }
            }
        }

        AnimatedVisibility(
            visible = sheet.isNotEmpty(),
            modifier = Modifier.fillMaxSize(),
            enter = fadeIn(tween(220)),
            exit = fadeOut(tween(180)),
        ) {
            Box(
                Modifier
                    .fillMaxSize()
                    .background(Color(0x99000000))
                    .clickable { sheet = "" }
            )
        }

        AnimatedVisibility(
            visible = sheet.isNotEmpty(),
            modifier = Modifier.align(Alignment.CenterEnd),
            enter = slideInHorizontally(tween(300, easing = FastOutSlowInEasing)) { it },
            exit = slideOutHorizontally(tween(240, easing = FastOutSlowInEasing)) { it },
        ) {
            Column(
                Modifier
                    .fillMaxHeight()
                    .fillMaxWidth(0.93f)
                    .clip(RoundedCornerShape(topStart = 22.dp))
                    .background(FishColors.bgMid)
                    .border(1.dp, FishColors.stroke, RoundedCornerShape(topStart = 22.dp))
            ) {
                SheetHead(
                    title = when (shown) {
                        "recv" -> "接收"
                        "hist" -> "历史"
                        else -> "设置"
                    },
                    onClose = { sheet = "" },
                )
                Box(Modifier.weight(1f)) {
                    when (shown) {
                        "recv" -> RecvPage()
                        "hist" -> HistPage()
                        else -> SettingsPage(activity)
                    }
                }
            }
        }
    }
}

// ---------- 顶栏 ----------

/** 申请「附近设备 / 位置」权限后触发 WiFi Direct 搜索，供慢速提示和 P2P 卡片共用。 */
@Composable
private fun rememberP2pStarter(): () -> Unit {
    val ctx = LocalContext.current
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { res ->
        val ok = if (Build.VERSION.SDK_INT >= 33) {
            res[Manifest.permission.NEARBY_WIFI_DEVICES] == true || res[Manifest.permission.ACCESS_FINE_LOCATION] == true
        } else {
            res[Manifest.permission.ACCESS_FINE_LOCATION] == true
        }
        if (ok) P2pShare.discover() else P2pShare.message = "需要授予「附近设备 / 位置」权限才能搜索 WiFi Direct 设备"
    }
    return {
        val missing = ArrayList<String>()
        if (ContextCompat.checkSelfPermission(ctx, Manifest.permission.ACCESS_FINE_LOCATION) != PackageManager.PERMISSION_GRANTED) {
            missing.add(Manifest.permission.ACCESS_FINE_LOCATION)
        }
        if (Build.VERSION.SDK_INT >= 33 &&
            ContextCompat.checkSelfPermission(ctx, Manifest.permission.NEARBY_WIFI_DEVICES) != PackageManager.PERMISSION_GRANTED
        ) {
            missing.add(Manifest.permission.NEARBY_WIFI_DEVICES)
        }
        if (missing.isEmpty()) P2pShare.discover() else launcher.launch(missing.toTypedArray())
    }
}

/** 全局连接状态条：USB 反向隧道是否已连接 + 当前 WiFi 频段/频率。 */
@Composable
private fun ConnStatusStrip() {
    val startP2p = rememberP2pStarter()
    val usb = Engine.usbPeer != null
    val usbDirectHost = UsbAdbHost.connected
    val usbDirectDevice = UsbAdbHost.deviceUsbConnected
    val usbLabel = when {
        usb -> "USB·电脑"
        usbDirectHost -> "USB 直连"
        usbDirectDevice -> "USB 直连·设备端"
        else -> "USB 未连接"
    }
    val usbOk = usb || usbDirectHost || usbDirectDevice
    val hotspot = Engine.hotspotDirect
    val p2p = P2pShare.connected
    val band = when (Engine.wifiBand) { "24" -> "2.4G"; "5" -> "5G"; "6" -> "6G"; else -> "" }
    val speedMbps = Engine.wifiLinkSpeedMbps
    val wifiText = when {
        p2p -> "WiFi Direct 直连"
        hotspot -> "热点直连 · 电脑已连接"
        band.isNotBlank() -> "WiFi $band" + (if (Engine.wifiFreqMhz > 0) " · ${Engine.wifiFreqMhz} MHz" else "") +
            (if (speedMbps > 0) " · $speedMbps Mbps" else "")
        else -> "WiFi 未检测到"
    }
    Column(Modifier.fillMaxWidth().padding(horizontal = 14.dp).padding(bottom = 7.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("连接状态", fontSize = 10.5.sp, color = FishColors.textFaint)
            Spacer(Modifier.width(8.dp))
            LinkChip(usbLabel, usbOk)
            Spacer(Modifier.width(7.dp))
            LinkChip(wifiText, p2p || hotspot || band.isNotBlank())
        }
        if (!p2p && !hotspot && band.isNotBlank() && speedMbps > 0 && speedMbps < 400) {
            Spacer(Modifier.height(5.dp))
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    "WiFi 较慢（$speedMbps Mbps）：可用 WiFi Direct 直连（两台安卓不经过校园网），或开热点直连；局域网互传不消耗流量。",
                    color = Color(0xFFFFC04A), fontSize = 10.5.sp, lineHeight = 15.sp,
                    modifier = Modifier.weight(1f),
                )
                Spacer(Modifier.width(8.dp))
                PillButton("P2P 直连", primary = true, enabled = P2pShare.supported) { startP2p() }
            }
        }
    }
}

@Composable
private fun LinkChip(text: String, ok: Boolean) {
    Row(
        Modifier
            .clip(CircleShape)
            .background(if (ok) FishColors.ac.copy(alpha = 0.11f) else FishColors.surface1)
            .border(1.dp, if (ok) FishColors.ac.copy(alpha = 0.34f) else FishColors.hairline, CircleShape)
            .padding(horizontal = 9.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(6.dp).clip(CircleShape).background(if (ok) FishColors.ac else FishColors.textFaint))
        Spacer(Modifier.width(6.dp))
        Text(text, fontSize = 11.sp, color = if (ok) FishColors.textBase else FishColors.textMute, maxLines = 1)
    }
}

@Composable
private fun TopBar(
    recvActive: Boolean,
    recvPeer: String,
    onRecv: () -> Unit,
    onHist: () -> Unit,
    onSet: () -> Unit,
) {
    Row(
        Modifier.fillMaxWidth().padding(start = 14.dp, end = 8.dp, top = 11.dp, bottom = 11.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Image(
            painter = painterResource(R.drawable.ic_yy_brand),
            contentDescription = "YYsend",
            Modifier
                .size(32.dp)
                .clip(RoundedCornerShape(10.dp))
        )
        Spacer(Modifier.width(10.dp))
        Column {
            Text(
                "YYsend", fontSize = 16.sp, fontWeight = FontWeight.Bold,
                color = FishColors.textHi,
            )
            Text(
                "局域网极速互传", fontSize = 9.5.sp, color = FishColors.textFaint,
            )
        }
        Spacer(Modifier.weight(1f))
        // 状态胶囊本身就是「接收」入口，省掉一个图标按钮，窄屏才排得下
        Row(
            Modifier
                .clip(CircleShape)
                .background(if (recvActive) FishColors.ac.copy(alpha = 0.13f) else FishColors.surface2)
                .border(
                    1.dp,
                    if (recvActive) FishColors.ac.copy(alpha = 0.38f) else FishColors.hairline,
                    CircleShape,
                )
                .clickable { onRecv() }
                .padding(horizontal = 11.dp, vertical = 7.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (recvActive) PulseDot(FishColors.ac, 7.dp)
            else Box(Modifier.size(7.dp).clip(CircleShape).background(FishColors.textFaint))
            Spacer(Modifier.width(7.dp))
            Text(
                if (recvActive) "接收中 · ${recvPeer.ifBlank { "…" }}" else "接收 · 空闲",
                fontSize = 12.5.sp,
                color = if (recvActive) FishColors.ac else FishColors.textBase,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.widthIn(max = 132.dp),
            )
        }
        Spacer(Modifier.width(4.dp))
        IconBtn(FishIcon.Hist, "传输记录", onHist)
        IconBtn(FishIcon.Settings, "设置", onSet)
    }
}

@Composable
private fun IconBtn(icon: FishIcon, desc: String, onClick: () -> Unit) {
    Box(
        Modifier
            .size(36.dp)
            .clip(RoundedCornerShape(12.dp))
            .background(FishColors.surface1.copy(alpha = 0.85f))
            .border(1.dp, FishColors.hairline, RoundedCornerShape(12.dp))
            .clickable { onClick() }
            .semantics { contentDescription = desc },
        contentAlignment = Alignment.Center,
    ) {
        FishIconView(icon, FishColors.textMute, 19.dp, 1.8.dp)
    }
}

@Composable
private fun SheetHead(title: String, onClose: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().padding(start = 18.dp, end = 12.dp, top = 16.dp, bottom = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            title, fontSize = 18.sp, fontWeight = FontWeight.SemiBold,
            color = FishColors.textHi, modifier = Modifier.weight(1f),
        )
        Text(
            "关闭", fontSize = 13.5.sp, color = FishColors.textBase,
            modifier = Modifier
                .clip(RoundedCornerShape(11.dp))
                .background(FishColors.surface2)
                .clickable { onClose() }
                .padding(horizontal = 13.dp, vertical = 7.dp),
        )
    }
}

// ---------- 发送中但已退回列表时的提示条 ----------

@Composable
private fun LiveBar(visible: Boolean, job: SendJob?, onOpen: () -> Unit) {
    AnimatedVisibility(
        visible = visible,
        enter = fadeIn(tween(200)) + expandVertically(tween(240)),
        exit = fadeOut(tween(160)) + shrinkVertically(tween(200)),
    ) {
        val total = job?.totalBytes ?: 0L
        val frac = if (total > 0) ((job?.sentBytes ?: 0L).toFloat() / total).coerceIn(0f, 1f) else 0f
        Row(
            Modifier
                .fillMaxWidth()
                .background(FishColors.ac.copy(alpha = 0.07f))
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            PulseDot(FishColors.ac, 8.dp)
            Spacer(Modifier.width(10.dp))
            Text(
                "正在发送 · ${job?.peerName ?: ""} · ${(frac * 100).toInt()}%",
                fontSize = 13.sp, color = FishColors.textBase,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            Spacer(Modifier.width(12.dp))
            Box(
                Modifier
                    .weight(1f)
                    .height(5.dp)
                    .clip(CircleShape)
                    .background(FishColors.surface2)
            ) {
                Box(
                    Modifier
                        .fillMaxWidth(frac)
                        .fillMaxHeight()
                        .clip(CircleShape)
                        .background(FishColors.ac)
                )
            }
            Spacer(Modifier.width(12.dp))
            Text(
                "查看", fontSize = 13.sp, color = FishColors.onAccent,
                modifier = Modifier
                    .clip(RoundedCornerShape(11.dp))
                    .background(FishColors.ac)
                    .clickable { onOpen() }
                    .padding(horizontal = 12.dp, vertical = 6.dp),
            )
        }
    }
}

// ---------- 发送面板 ----------

private fun p2pStatusText(status: Int): String = when (status) {
    WifiP2pDevice.AVAILABLE -> "可连接"
    WifiP2pDevice.INVITED -> "已邀请"
    WifiP2pDevice.CONNECTED -> "已连接"
    WifiP2pDevice.FAILED -> "连接失败"
    WifiP2pDevice.UNAVAILABLE -> "不可用"
    else -> "未知"
}

@Composable
private fun P2pCard() {
    val startSearch = rememberP2pStarter()

    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(20.dp))
            .background(FishColors.surface1)
            .border(1.dp, FishColors.hairline, RoundedCornerShape(20.dp))
            .padding(16.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("WiFi Direct 直连", fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = FishColors.textHi)
            Spacer(Modifier.width(10.dp))
            Text(
                when {
                    !P2pShare.supported -> "设备不支持"
                    P2pShare.connected -> if (P2pShare.isGroupOwner) "已建立（本机接收）" else "已连接"
                    P2pShare.connecting -> "连接中…"
                    P2pShare.searching -> "搜索中…"
                    else -> "两台安卓绕过校园网直连"
                },
                fontSize = 12.5.sp,
                color = if (P2pShare.connected) FishColors.ac else FishColors.textMute,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Spacer(Modifier.width(8.dp))
            if (P2pShare.connected) {
                if (P2pShare.isGroupOwner && P2pShare.peerIp.isBlank()) {
                    PillButton("重新查找", primary = true) { P2pShare.rescanPeer() }
                    Spacer(Modifier.width(8.dp))
                }
                PillButton("断开") { P2pShare.disconnect() }
            } else {
                PillButton(if (P2pShare.searching) "搜索中…" else "搜索", primary = true,
                    enabled = P2pShare.supported && !P2pShare.searching) { startSearch() }
            }
        }
        Text(
            "两台安卓设备直连，不走校园网 / 路由器；低速 WiFi 下会自动搜索并邀请匹配的 YYsend 设备。两台也都可以点「搜索」手动连接；接收方保持 YYsend 打开（系统弹窗点接受）即可。",
            fontSize = 12.sp, color = FishColors.textMute, modifier = Modifier.padding(top = 4.dp),
        )
        Text(
            "USB 通道：电脑 ↔ 安卓用「USB·电脑」隧道；两台安卓 C to C 请用下方「USB 直连（C to C）」卡片（对方需打开 USB 调试并点允许）。",
            fontSize = 12.sp, color = FishColors.textMute, modifier = Modifier.padding(top = 2.dp),
        )
        if (P2pShare.message.isNotBlank()) {
            Text(
                P2pShare.message, fontSize = 12.sp,
                color = if (P2pShare.connected) FishColors.ac else FishColors.textMute,
                modifier = Modifier.padding(top = 6.dp),
            )
        }
        if (!P2pShare.connected && P2pShare.devices.isNotEmpty()) {
            Spacer(Modifier.height(4.dp))
            P2pShare.devices.forEach { d ->
                key(d.address) {
                    Row(
                        Modifier.fillMaxWidth().padding(top = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                d.name, fontSize = 14.sp, fontWeight = FontWeight.Medium,
                                color = FishColors.textHi, maxLines = 1, overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                "${d.address} · ${p2pStatusText(d.status)}", fontSize = 12.sp,
                                color = FishColors.textMute, maxLines = 1, overflow = TextOverflow.Ellipsis,
                            )
                        }
                        Spacer(Modifier.width(8.dp))
                        PillButton(if (P2pShare.connecting) "连接中…" else "连接", enabled = !P2pShare.connecting) {
                            P2pShare.connect(d)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun UsbHostCard() {
    var askRole by remember { mutableStateOf(false) }
    val role = UsbAdbHost.currentRole()
    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(20.dp))
            .background(FishColors.surface1)
            .border(1.dp, FishColors.hairline, RoundedCornerShape(20.dp))
            .padding(16.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("USB 直连（C to C）", fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = FishColors.textHi)
            Spacer(Modifier.width(10.dp))
            Text(
                when {
                    !UsbAdbHost.supported -> "设备不支持 USB Host"
                    UsbAdbHost.connecting -> "连接中…"
                    UsbAdbHost.connected -> "已连接"
                    UsbAdbHost.adbDetected -> "检测到 ADB 设备"
                    UsbAdbHost.attached -> "已插 USB，待开启调试"
                    UsbAdbHost.deviceUsbConnected -> "本机已作为 USB 设备连接"
                    else -> "一台当主机，另一台开 USB 调试"
                },
                fontSize = 12.5.sp,
                color = if (UsbAdbHost.connected) FishColors.ac else FishColors.textMute,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Spacer(Modifier.width(8.dp))
            if (UsbAdbHost.connected) {
                PillButton("断开") { UsbAdbHost.disconnect() }
            } else {
                PillButton(
                    if (UsbAdbHost.connecting) "连接中…" else "重新检测",
                    primary = true,
                    enabled = UsbAdbHost.supported && !UsbAdbHost.connecting,
                ) { UsbAdbHost.manualScan() }
            }
        }
        Text(
            "两台安卓用支持数据的 C to C 线连接：本机当 USB 主机，对方打开「开发者选项 → USB 调试」，连接后在对方手机弹窗点「允许 USB 调试」。USB 会作为一条高速通道；如果同时连着 WiFi Direct 或同一 WiFi，会自动把 USB + WiFi 组成多轨发送。",
            fontSize = 12.sp, color = FishColors.textMute, modifier = Modifier.padding(top = 4.dp),
        )
        if (Engine.usbPeer == null && !UsbAdbHost.connected && UsbAdbHost.deviceUsbConnected) {
            Text(
                "本机当前是 USB 从机（对方是主机）：USB 直连只能由主机端发起发送。若要从本机发送，可点下方「切为主机」（需 root），或在手机的 OTG/USB 设置里把 USB 控制切到本机（或换 OTG 转接头）后重新连接；否则本次只能走 WiFi / P2P。",
                fontSize = 12.sp, color = Color(0xFFFFC04A), modifier = Modifier.padding(top = 6.dp),
            )
        }
        if (UsbAdbHost.message.isNotBlank()) {
            Text(
                UsbAdbHost.message, fontSize = 12.sp,
                color = if (UsbAdbHost.connected) FishColors.ac else FishColors.textMute,
                modifier = Modifier.padding(top = 6.dp),
            )
        }
        if (UsbAdbHost.connected && UsbAdbHost.usbSpeedText.isNotBlank()) {
            Text(
                UsbAdbHost.usbSpeedText, fontSize = 12.sp,
                color = if (UsbAdbHost.usbSpeedMbps in 1..480) Color(0xFFFFC04A) else FishColors.textMute,
                modifier = Modifier.padding(top = 4.dp),
            )
        }
        // 软件切换 USB 主/从机（需 root；无 root 会给出明确提示）
        Row(
            Modifier.fillMaxWidth().padding(top = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                when (role) {
                    "host" -> "当前 USB 角色：主机"
                    "device" -> "当前 USB 角色：从机"
                    else -> "当前 USB 角色：未连接 / 未知"
                } + if (UsbAdbHost.roleSupported == false) "（切换需要 root）" else "",
                fontSize = 12.sp, color = FishColors.textMute,
                modifier = Modifier.weight(1f),
            )
            if (UsbAdbHost.roleSupported == true) {
                PillButton(
                    if (UsbAdbHost.roleBusy) "切换中…"
                    else if (role == "host") "切为从机" else "切为主机",
                    enabled = !UsbAdbHost.roleBusy,
                ) { askRole = true }
            }
        }
        if (UsbAdbHost.roleSupported == null) {
            Text(
                "正在检测 USB 主从切换能力…", fontSize = 11.5.sp, color = FishColors.textFaint,
                modifier = Modifier.padding(top = 4.dp),
            )
        } else if (UsbAdbHost.roleSupported == false) {
            Text(
                "当前设备未检测到 root，不能用软件按钮切换 USB 主从机；请继续使用系统 OTG/USB 设置或 OTG 转接头。",
                fontSize = 11.5.sp, color = FishColors.textFaint, modifier = Modifier.padding(top = 4.dp),
            )
        }
        if (UsbAdbHost.roleMessage.isNotBlank()) {
            Text(
                UsbAdbHost.roleMessage, fontSize = 12.sp, color = Color(0xFFFFC04A),
                modifier = Modifier.padding(top = 6.dp),
            )
        }
        Text(
            "切换说明：USB 主机负责发起发送；切换角色会短暂断开当前 USB 连接（约 1–2 秒）。若要把发送方向反过来，先在当前主机端点「切为从机」，再到另一台设备点「切为主机」。没有 root 的一端无法在 App 内切换。部分机型不支持软件切换，或切换后需要重新插拔数据线。",
            fontSize = 11.5.sp, color = FishColors.textFaint, modifier = Modifier.padding(top = 4.dp),
        )
    }
    if (askRole) {
        Dialog(onDismissRequest = { askRole = false }) {
            Column(
                Modifier.fillMaxWidth().clip(RoundedCornerShape(20.dp))
                    .background(FishColors.bgMid).border(1.dp, FishColors.stroke, RoundedCornerShape(20.dp))
                    .padding(18.dp)
            ) {
                Text(
                    if (role == "host") "切换为 USB 从机？" else "切换为 USB 主机？",
                    fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = FishColors.textHi,
                )
                Spacer(Modifier.height(8.dp))
                Text(
                    if (role == "host")
                        "本机现在负责发起 USB 直连，切换为从机后当前 USB 连接会断开约 1–2 秒。\n如果要把发送方向反过来：请在本机切换后，到对方设备点「切为主机」。"
                    else "本机现在是从机，切换为主机后会尝试连接对方并发起 USB 直连。\n如果对方当前也是主机，请先在对方设备点「切为从机」；对方没有 root 时无法在 App 内切换，只能使用系统 OTG 设置或继续由对方当主机。",
                    fontSize = 13.sp, color = FishColors.textMute, lineHeight = 19.sp,
                )
                Spacer(Modifier.height(14.dp))
                Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.End) {
                    PillButton(
                        if (role == "host") "切为从机" else "切为主机",
                        primary = true, enabled = !UsbAdbHost.roleBusy,
                    ) {
                        askRole = false
                        UsbAdbHost.switchUsbRole()
                    }
                    Spacer(Modifier.height(6.dp))
                    PillButton("取消") { askRole = false }
                }
            }
        }
    }
}

@Composable
private fun SendPane(activity: ComponentActivity) {
    val st = remember { SendState() }
    var showBrowser by remember { mutableStateOf(false) }
    var hasAll by remember { mutableStateOf(LocalFilePicker.hasPermission(activity)) }

    // 其他 App 分享进来时用户没机会先选设备，不自动挑一台「发送」就是灰的
    LaunchedEffect(MainActivity.pendingShare, Engine.usbPeer, Engine.peers.size) {
        if (MainActivity.pendingShare != null && st.targetAddr.isBlank()) {
            val auto = Engine.peers.firstOrNull() ?: Engine.usbPeer
            if (auto != null) {
                st.selectPeer(auto)
            }
        }
    }

    // P2P 一连上就强制切到 P2P 目标：client 直接用 groupOwnerIp；GO 等扫描出对端 IP 后自动选中。
    // GO 还没找到对端时先清空旧目标（很可能还是之前选中的电脑），绝不把文件误发到电脑。
    LaunchedEffect(P2pShare.connected, P2pShare.peerIp, P2pShare.connectedName, UsbAdbHost.connected) {
        if (P2pShare.connected && !UsbAdbHost.connected) {
            if (P2pShare.peerIp.isNotBlank()) {
                st.targetAddr = "${P2pShare.peerIp}:${com.fishsend.proto.Proto.DEFAULT_PORT}"
                st.targetName = P2pShare.connectedName.ifBlank { "对方（P2P）" }
                st.targetIsP2p = true
                st.msg = ""
            } else if (!st.targetIsP2p) {
                st.targetAddr = ""
                st.targetName = ""
                st.msg = "WiFi Direct 已连接，正在查找 P2P 对端…"
            }
        }
    }

    // 用户是被踢到系统设置里授权的，回来不触发重组，必须 ON_RESUME 重算
    // USB Host（C to C）连上后自动选中本地 ADB 代理 Peer；同样不拼电脑的 USB 隧道。
    LaunchedEffect(
        UsbAdbHost.connected, UsbAdbHost.proxyPort, UsbAdbHost.deviceName,
        UsbAdbHost.peerIps, Engine.peersVersion, P2pShare.peerIp,
    ) {
        if (UsbAdbHost.connected && UsbAdbHost.proxyPort > 0) {
            val p = Engine.peers.firstOrNull {
                it.announce.type == "usbhost" && it.addrs.any { a -> a.startsWith("127.0.0.1:${UsbAdbHost.proxyPort}") }
            }
            if (p != null) {
                st.selectPeer(p)
            } else {
                st.targetAddr = "127.0.0.1:${UsbAdbHost.proxyPort}"
                st.targetName = UsbAdbHost.deviceName.ifBlank { "对方" } + "（USB 直连）"
                st.targetIsP2p = true
            }
            st.msg = ""
        }
    }

    // 用户是被踢到系统设置里授权的，回来不触发重组，必须 ON_RESUME 重算
    val lifecycleOwner = androidx.compose.ui.platform.LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner) {
        val obs = androidx.lifecycle.LifecycleEventObserver { _, ev ->
            if (ev == androidx.lifecycle.Lifecycle.Event.ON_RESUME) {
                hasAll = LocalFilePicker.hasPermission(activity)
            }
        }
        lifecycleOwner.lifecycle.addObserver(obs)
        onDispose { lifecycleOwner.lifecycle.removeObserver(obs) }
    }

    val treePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri ->
        if (uri != null) {
            runCatching {
                activity.contentResolver.takePersistableUriPermission(
                    uri, Intent.FLAG_GRANT_READ_URI_PERMISSION,
                )
            }
            st.pendingTree = uri
            st.pendingItems = emptyList()
            st.pendingRoot = ""
        }
    }

    Column(
        Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(horizontal = 14.dp)
    ) {
        Spacer(Modifier.height(4.dp))
        SelfCard()
        Spacer(Modifier.height(12.dp))

        MainActivity.pendingShare?.let { uris ->
            ShareCard(
                count = uris.size,
                targetName = st.targetName,
                enabled = st.targetAddr.isNotBlank(),
                onSend = {
                    // 不再 realPath()：主线程 copy 几百 MB 会 ANR，
                    // sendContentUris 在后台线程用 fd 直读
                    Engine.sendContentUris(uris, st.sendAddr(), st.targetName.ifBlank { st.targetAddr })
                    MainActivity.pendingShare = null
                },
                onIgnore = { MainActivity.pendingShare = null },
            )
            Spacer(Modifier.height(12.dp))
        }

        DeviceCard(st)
        Spacer(Modifier.height(12.dp))
        P2pCard()
        Spacer(Modifier.height(12.dp))
        UsbHostCard()
        Spacer(Modifier.height(12.dp))
        SendCard(
            st = st,
            hasAll = hasAll,
            onPick = {
                if (LocalFilePicker.hasPermission(activity)) {
                    showBrowser = true
                } else {
                    LocalFilePicker.requestPermission(activity)
                    st.msg = "去系统设置里打开「所有文件访问权限」，回来后就能用文件管理器选内容"
                }
            },
            onSaf = { treePicker.launch(null) },
            onSend = {
                when {
                    st.targetAddr.isBlank() -> st.msg = "先选一台接收设备"
                    st.pendingTree != null -> {
                        Engine.sendTree(
                            st.pendingTree!!, st.sendAddr(),
                            st.targetName.ifBlank { st.targetAddr },
                        )
                        st.clearPending()
                    }
                    st.pendingItems.isNotEmpty() -> {
                        Engine.sendItems(
                            st.pendingItems, st.pendingRoot, st.sendAddr(),
                            st.targetName.ifBlank { st.targetAddr },
                        )
                        st.clearPending()
                    }
                    else -> st.msg = "先选要发的东西"
                }
            },
        )
        Spacer(Modifier.height(12.dp))
        Text(
            "GitHub 开源仓库：github.com/emmm00/YYsend",
            fontSize = 12.sp, color = FishColors.ac,
            textAlign = androidx.compose.ui.text.style.TextAlign.Center,
            modifier = Modifier
                .fillMaxWidth()
                .clickable {
                    runCatching {
                        activity.startActivity(
                            Intent(Intent.ACTION_VIEW, Uri.parse("https://github.com/emmm00/YYsend"))
                        )
                    }
                }
                .padding(vertical = 6.dp),
        )
        Spacer(Modifier.height(16.dp))
    }

    if (showBrowser) {
        Dialog(onDismissRequest = { showBrowser = false }) {
            Box(
                Modifier
                    .fillMaxWidth()
                    .fillMaxHeight(0.88f)
                    .clip(RoundedCornerShape(20.dp))
                    .background(FishColors.bgMid)
            ) {
                FileBrowserPage(
                    ctx = activity,
                    onPick = { paths ->
                        showBrowser = false
                        hasAll = LocalFilePicker.hasPermission(activity)
                        // 遍历要递归整个目录，分区存储挡住的子目录还得走 root（每层一次 su）。
                        // 几千个文件的备份目录在主线程上跑就是整界面冻死，必须挪到后台线程。
                        st.scanning = true
                        st.msg = ""
                        Thread {
                            val res = runCatching { LocalFilePicker.buildItems(activity, paths) }
                            activity.runOnUiThread {
                                st.scanning = false
                                res.onSuccess { (rootName, items) ->
                                    if (items.none { !it.isDir }) {
                                        st.msg = "这个目录里没有可发送的文件"
                                    } else {
                                        st.pendingRoot = rootName
                                        st.pendingItems = items
                                        st.pendingTree = null
                                        st.msg = ""
                                    }
                                }.onFailure { e ->
                                    st.msg = e.message ?: "选择失败"
                                }
                            }
                        }.apply { isDaemon = true; start() }
                    },
                    onCancel = { showBrowser = false },
                    // Android/data、Android/obb 被分区存储挡住时只能让用户用系统选择器授权
                    onRequestSaf = { _ ->
                        showBrowser = false
                        treePicker.launch(null)
                    },
                )
            }
        }
    }
}

@Composable
private fun SelfCard() {
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(18.dp))
            .background(FishColors.surface1)
            .border(1.dp, FishColors.hairline, RoundedCornerShape(18.dp))
            .padding(14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(9.dp).clip(CircleShape).background(FishColors.ac))
        Spacer(Modifier.width(11.dp))
        Column(Modifier.weight(1f)) {
            Text(
                Engine.deviceName, fontSize = 14.5.sp,
                fontWeight = FontWeight.SemiBold, color = FishColors.textHi,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            Text(
                Engine.localIPs.joinToString("  ").ifBlank { "无网络" },
                fontSize = 12.sp, color = FishColors.textFaint,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
        Text(
            "本机", fontSize = 12.sp, color = FishColors.ac, fontWeight = FontWeight.Medium,
            modifier = Modifier
                .clip(CircleShape)
                .background(FishColors.ac.copy(alpha = 0.14f))
                .padding(horizontal = 9.dp, vertical = 4.dp),
        )
    }
}

@Composable
private fun ShareCard(
    count: Int,
    targetName: String,
    enabled: Boolean,
    onSend: () -> Unit,
    onIgnore: () -> Unit,
) {
    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(18.dp))
            .background(FishColors.ac.copy(alpha = 0.10f))
            .border(1.dp, FishColors.ac.copy(alpha = 0.34f), RoundedCornerShape(18.dp))
            .padding(14.dp)
    ) {
        Text(
            "收到 $count 个分享文件", fontSize = 14.5.sp,
            fontWeight = FontWeight.Medium, color = FishColors.textHi,
        )
        Text(
            if (!enabled) "正在找可用的接收端…（也可以先去下面选一台）" else "将发送到 $targetName",
            fontSize = 12.5.sp, color = FishColors.textMute,
            modifier = Modifier.padding(top = 3.dp),
        )
        Row(Modifier.padding(top = 11.dp)) {
            PillButton("发送", primary = true, enabled = enabled, onClick = onSend)
            Spacer(Modifier.width(9.dp))
            PillButton("忽略", onClick = onIgnore)
        }
    }
}

// ---------- 设备 ----------

@Composable
private fun DeviceCard(st: SendState) {
    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(20.dp))
            .background(FishColors.surface1)
            .border(1.dp, FishColors.hairline, RoundedCornerShape(20.dp))
            .padding(16.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("设备", fontSize = 18.sp, fontWeight = FontWeight.SemiBold, color = FishColors.textHi)
            Spacer(Modifier.width(10.dp))
            Text(
                when {
                    st.targetAddr.isNotBlank() -> "已选 ${st.targetName}"
                    Engine.usbPeer != null -> "USB·电脑已连接"
                    Engine.peers.isEmpty() -> "正在搜索…"
                    else -> "${Engine.peers.size} 台在线"
                },
                fontSize = 13.5.sp, color = FishColors.textMute,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Box(
                Modifier
                    .size(32.dp)
                    .clip(RoundedCornerShape(11.dp))
                    .clickable {
                        Engine.refreshPeers()
                        Engine.refreshUsbPeer()
                        st.msg = "已发送发现广播"
                    },
                contentAlignment = Alignment.Center,
            ) {
                FishIconView(FishIcon.Refresh, FishColors.textMute, 17.dp, 1.8.dp)
            }
        }

        Spacer(Modifier.height(12.dp))

        if (Engine.peers.isEmpty()) {
            Box(
                Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(15.dp))
                    .background(FishColors.surface0)
                    .border(1.dp, FishColors.hairline, RoundedCornerShape(15.dp))
            ) {
                EmptyState(
                    FishIcon.Monitor, "附近没有设备",
                    if (st.msg.isNotEmpty()) "${st.msg} · 还是没找到，点右上角再试"
                    else "对方打开 YYsend 就会出现",
                )
            }
        } else {
            // USB 走自动加速，不在设备列表里单独占一行让用户选。
            Engine.peers.forEachIndexed { i, p ->
                key(p.addr) {
                    RiseIn(40 + i * 45) {
                        PeerRow(
                            name = p.announce.name,
                            sub = when (p.announce.type) {
                                "p2p" -> "${p.addr} · WiFi Direct 直连"
                                "usbhost" -> "${p.addr} · USB 直连（C to C）"
                                else -> "${p.addr} · ${p.announce.type}" +
                                    if (p.addrs.size > 1) " · ${p.addrs.size} 个 WiFi 地址（自动多轨）" else ""
                            },
                            icon = if (p.announce.type.contains("win")) FishIcon.Monitor else FishIcon.Phone,
                            selected = st.targetAddr.split(',', '+').any { it.trim() == p.addr },
                            accent = FishColors.ac,
                            onClick = { st.selectPeer(p) },
                        )
                    }
                }
                Spacer(Modifier.height(6.dp))
            }
        }

        Spacer(Modifier.height(10.dp))
        Row(verticalAlignment = Alignment.CenterVertically) {
            OutlinedTextField(
                value = st.manualAddr,
                onValueChange = { st.manualAddr = it },
                placeholder = { Text("手动填地址 192.168.1.20:42990", fontSize = 13.sp) },
                singleLine = true,
                shape = RoundedCornerShape(12.dp),
                colors = OutlinedTextFieldDefaults.colors(
                    focusedBorderColor = FishColors.ac.copy(alpha = 0.5f),
                    unfocusedBorderColor = FishColors.stroke,
                    focusedContainerColor = FishColors.surface0,
                    unfocusedContainerColor = FishColors.surface0,
                    cursorColor = FishColors.ac,
                    focusedTextColor = FishColors.textHi,
                    unfocusedTextColor = FishColors.textHi,
                    focusedPlaceholderColor = FishColors.textFaint,
                    unfocusedPlaceholderColor = FishColors.textFaint,
                ),
                modifier = Modifier.weight(1f),
            )
            Spacer(Modifier.width(9.dp))
            PillButton("用它", onClick = {
                val a = st.manualAddr.trim()
                if (a.isNotBlank()) {
                    st.targetAddr = if (a.contains(":")) a else "$a:42990"
                    st.targetName = a
                    st.targetIsP2p = false
                }
            })
        }
    }
}

@Composable
private fun PeerRow(
    name: String,
    sub: String,
    icon: FishIcon,
    selected: Boolean,
    accent: Color,
    onClick: () -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(15.dp))
            .background(if (selected) accent.copy(alpha = 0.13f) else Color.Transparent)
            .border(
                1.dp,
                if (selected) accent.copy(alpha = 0.38f) else Color.Transparent,
                RoundedCornerShape(15.dp),
            )
            .clickable { onClick() }
            .padding(13.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            Modifier
                .size(42.dp)
                .clip(RoundedCornerShape(14.dp))
                .background(if (selected) accent.copy(alpha = 0.20f) else FishColors.surface2),
            contentAlignment = Alignment.Center,
        ) {
            FishIconView(icon, if (selected) accent else FishColors.textMute, 21.dp, 1.8.dp)
        }
        Spacer(Modifier.width(13.dp))
        Column(Modifier.weight(1f)) {
            Text(
                name, fontSize = 15.sp, fontWeight = FontWeight.Medium,
                color = FishColors.textHi, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            Text(
                sub, fontSize = 12.5.sp, color = FishColors.textMute,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
        Spacer(Modifier.width(10.dp))
        Box(
            Modifier
                .size(20.dp)
                .clip(CircleShape)
                .background(if (selected) accent else Color.Transparent)
                .border(1.6.dp, if (selected) accent else FishColors.stroke, CircleShape),
            contentAlignment = Alignment.Center,
        ) {
            if (selected) {
                Box(Modifier.size(7.dp).clip(CircleShape).background(FishColors.onAccent))
            }
        }
    }
}

// ---------- 发送 ----------

@Composable
private fun SendCard(
    st: SendState,
    hasAll: Boolean,
    onPick: () -> Unit,
    onSaf: () -> Unit,
    onSend: () -> Unit,
) {
    var lanesOpen by remember { mutableStateOf(false) }

    Column(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(20.dp))
            .background(FishColors.surface1)
            .border(1.dp, FishColors.hairline, RoundedCornerShape(20.dp))
            .padding(16.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("发送", fontSize = 18.sp, fontWeight = FontWeight.SemiBold, color = FishColors.textHi)
            Spacer(Modifier.width(10.dp))
            Text(
                when {
                    st.scanning -> "正在扫描目录…"
                    st.pendingCount > 0 -> "${st.pendingCount} 项待发送"
                    else -> "还没选内容"
                },
                fontSize = 13.5.sp, color = FishColors.textMute,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (st.pendingCount > 0) {
                Text(
                    "清空", fontSize = 13.sp, color = FishColors.textBase,
                    modifier = Modifier
                        .clip(RoundedCornerShape(11.dp))
                        .clickable { st.clearPending() }
                        .padding(horizontal = 10.dp, vertical = 6.dp),
                )
            }
        }

        Spacer(Modifier.height(12.dp))

        if (st.pendingCount == 0) {
            // 空态：一个虚线框的大按钮区，和 Windows 端的拖放区同一个位置
            Column(
                Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(18.dp))
                    .border(1.5.dp, FishColors.stroke, RoundedCornerShape(18.dp))
                    .padding(vertical = 26.dp, horizontal = 16.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Box(
                    Modifier
                        .size(54.dp)
                        .clip(RoundedCornerShape(18.dp))
                        .background(FishColors.surface2),
                    contentAlignment = Alignment.Center,
                ) {
                    FishIconView(FishIcon.FolderOpen, FishColors.ac, 25.dp, 1.8.dp)
                }
                Spacer(Modifier.height(10.dp))
                Text("选要发的东西", fontSize = 17.sp, fontWeight = FontWeight.Medium, color = FishColors.textHi)
                Spacer(Modifier.height(3.dp))
                Text("文件或整个文件夹都行", fontSize = 13.5.sp, color = FishColors.textFaint)
                Spacer(Modifier.height(14.dp))
                PillButton("选择内容", primary = true, icon = FishIcon.Folder, onClick = onPick)
                if (!hasAll) {
                    Spacer(Modifier.height(8.dp))
                    PillButton("改用系统选择器", onClick = onSaf)
                }
            }
        } else {
            Column(
                Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(15.dp))
                    .background(FishColors.surface0)
                    .border(1.dp, FishColors.hairline, RoundedCornerShape(15.dp))
            ) {
                // 选文件夹后子文件可能有几千个：只显示一张摘要卡，别把发送按钮顶到屏幕外。
                val fileN = remember(st.pendingItems) { st.pendingItems.count { !it.isDir } }
                val totalB = remember(st.pendingItems) { st.pendingItems.sumOf { if (it.isDir) 0L else it.size } }
                if (st.pendingItems.size > 8) {
                    Column(Modifier.fillMaxWidth().padding(15.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Box(
                                Modifier.size(40.dp).clip(RoundedCornerShape(13.dp)).background(FishColors.surface2),
                                contentAlignment = Alignment.Center,
                            ) {
                                FishIconView(FishIcon.Folder, FishColors.ac, 20.dp, 1.8.dp)
                            }
                            Spacer(Modifier.width(12.dp))
                            Column(Modifier.weight(1f)) {
                                Text(
                                    st.pendingRoot.ifBlank { "已选文件夹" }, fontSize = 14.5.sp,
                                    fontWeight = FontWeight.Medium, color = FishColors.textHi,
                                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                                )
                                Text(
                                    "${if (fileN > 0) fileN else st.pendingItems.size} 个文件 · ${Engine.fmtMB(totalB)}",
                                    fontSize = 12.5.sp, color = FishColors.textMute,
                                )
                            }
                        }
                        Spacer(Modifier.height(9.dp))
                        Text(
                            "共 ${st.pendingItems.size} 项 · 子文件列表已收起，直接点下方「发送」即可",
                            fontSize = 11.5.sp, color = FishColors.textFaint,
                        )
                    }
                } else {
                    st.pendingItems.forEachIndexed { i, it2 ->
                        key("${it2.relPath}:$i") {
                            RiseIn(i * 30) { ItemRow(it2) }
                        }
                    }
                }
                if (st.pendingTree != null) {
                    Text(
                        "系统选择器选中的目录",
                        fontSize = 13.5.sp, color = FishColors.textBase,
                        modifier = Modifier.fillMaxWidth().padding(14.dp),
                    )
                }
            }
            Spacer(Modifier.height(10.dp))
            Row(verticalAlignment = Alignment.CenterVertically) {
                PillButton("继续添加", icon = FishIcon.Folder, onClick = onPick)
                if (!hasAll) {
                    Spacer(Modifier.width(8.dp))
                    PillButton("系统选择器", onClick = onSaf)
                }
            }
        }

        if (st.msg.isNotBlank()) {
            Text(
                st.msg, fontSize = 12.5.sp, color = FishColors.warning,
                modifier = Modifier.padding(top = 10.dp),
            )
        }

        Spacer(Modifier.height(14.dp))

        // 参数
        Row(verticalAlignment = Alignment.CenterVertically) {
            TogglePill("整文件校验", Engine.strictHash) {
                Engine.strictHash = it
                Engine.saveSettings()
            }
        }
        Spacer(Modifier.height(8.dp))
        Box {
            Row(
                Modifier
                    .clip(CircleShape)
                    .background(if (lanesOpen) FishColors.ac.copy(alpha = 0.13f) else Color.Transparent)
                    .border(
                        1.dp,
                        if (lanesOpen) FishColors.ac.copy(alpha = 0.38f) else FishColors.stroke,
                        CircleShape,
                    )
                    .clickable { lanesOpen = true }
                    .padding(horizontal = 14.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text("并行通道", fontSize = 13.5.sp, color = FishColors.textBase)
                Spacer(Modifier.width(7.dp))
                Text("${Engine.lanes} 条", fontSize = 13.5.sp, color = FishColors.ac, fontWeight = FontWeight.Medium)
            }
            if (lanesOpen) {
                // 自绘弹层：Material3 的 DropdownMenu 在这个版本里还改不了圆角和底色
                Popup(
                    alignment = Alignment.BottomStart,
                    offset = IntOffset(0, -10),
                    onDismissRequest = { lanesOpen = false },
                    properties = PopupProperties(focusable = true),
                ) {
                    var popShown by remember { mutableStateOf(false) }
                    LaunchedEffect(Unit) { popShown = true }
                    val popA by animateFloatAsState(
                        if (popShown) 1f else 0f, tween(160), label = "popA",
                    )
                    val popT by animateFloatAsState(
                        if (popShown) 0f else 10f,
                        tween(240, easing = FastOutSlowInEasing), label = "popT",
                    )
                    Column(
                        Modifier
                            .graphicsLayer { alpha = popA; translationY = popT }
                            .clip(RoundedCornerShape(17.dp))
                            .background(Color(0xFF161D28))
                            .border(1.dp, FishColors.stroke, RoundedCornerShape(17.dp))
                            .padding(7.dp)
                    ) {
                            listOf(4, 6, 8, 12, 16).forEach { v ->
                                val on = v == Engine.lanes
                                Row(
                                    Modifier
                                        .width(140.dp)
                                        .height(40.dp)
                                        .clip(RoundedCornerShape(11.dp))
                                        .background(
                                            if (on) FishColors.ac.copy(alpha = 0.13f)
                                            else Color.Transparent
                                        )
                                        .clickable {
                                            Engine.lanes = v
                                            Engine.saveSettings()
                                            lanesOpen = false
                                        }
                                        .padding(horizontal = 13.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(
                                        "$v 条", fontSize = 14.sp,
                                        color = if (on) FishColors.ac else FishColors.textBase,
                                        modifier = Modifier.weight(1f),
                                    )
                                    if (on) {
                                        Box(
                                            Modifier
                                                .size(6.dp)
                                                .clip(CircleShape)
                                                .background(FishColors.ac)
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        Spacer(Modifier.height(16.dp))
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                when {
                    st.scanning -> "正在扫描目录，大目录要等一会儿…"
                    st.targetAddr.isBlank() && st.pendingCount == 0 -> "先选设备和内容"
                    st.targetAddr.isBlank() -> "还差一台接收设备"
                    st.pendingCount == 0 -> "还差要发的东西"
                    else -> "发给 ${st.targetName.ifBlank { st.targetAddr }} · ${st.pendingCount} 项"
                },
                fontSize = 13.5.sp, color = FishColors.textMute,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Spacer(Modifier.width(12.dp))
            PillButton(
                "发送", primary = true, icon = FishIcon.Send,
                enabled = !st.scanning && st.targetAddr.isNotBlank() && st.pendingCount > 0,
                big = true, onClick = onSend,
            )
        }
    }
}

@Composable
private fun ItemRow(item: SendItem) {
    Row(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = 13.dp, vertical = 11.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            Modifier
                .size(30.dp)
                .clip(RoundedCornerShape(10.dp))
                .background(FishColors.surface2),
            contentAlignment = Alignment.Center,
        ) {
            FishIconView(
                if (item.isDir) FishIcon.Folder else FishIcon.File,
                FishColors.textMute, 16.dp, 1.8.dp,
            )
        }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(
                item.relPath.substringAfterLast('/').ifBlank { item.relPath },
                fontSize = 14.sp, color = FishColors.textHi,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            Text(
                if (item.isDir) "文件夹" else Engine.fmtMB(item.size),
                fontSize = 12.5.sp, color = FishColors.textFaint,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

// ---------- 传输视图 ----------

/** 分享内容先复制到本地缓存的阶段：不要伪装成传输进度显示 0 速度，也不要随后清零重播。 */
@Composable
private fun PrepareView(j: SendJob, onBack: () -> Unit) {
    val total = j.totalBytes
    val done = j.sentBytes
    val frac = if (total > 0) (done.toFloat() / total).coerceIn(0f, 1f) else 0f
    val shown by animateFloatAsState(frac, tween(180, easing = FastOutSlowInEasing), label = "prep")
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 14.dp)
    ) {
        Spacer(Modifier.height(4.dp))
        Column(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(26.dp))
                .background(Brush.verticalGradient(listOf(Color(0xFF121922), FishColors.surface1)))
                .border(1.dp, FishColors.stroke, RoundedCornerShape(26.dp))
                .padding(22.dp)
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Row(
                    Modifier.clip(CircleShape).background(InfoDim).padding(horizontal = 12.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    PulseDot(Info, 7.dp)
                    Spacer(Modifier.width(7.dp))
                    Text("准备中", fontSize = 13.5.sp, color = Info, fontWeight = FontWeight.Medium)
                }
                Spacer(Modifier.width(11.dp))
                Text(
                    j.rootName, fontSize = 15.sp, color = FishColors.textBase,
                    maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
                )
                Text(
                    "返回", fontSize = 13.5.sp, color = FishColors.textBase,
                    modifier = Modifier.clip(RoundedCornerShape(11.dp)).clickable { onBack() }
                        .padding(horizontal = 12.dp, vertical = 7.dp),
                )
            }
            Spacer(Modifier.height(18.dp))
            Text("正在准备分享文件…", fontSize = 24.sp, fontWeight = FontWeight.Bold, color = FishColors.textHi)
            Spacer(Modifier.height(6.dp))
            Text(
                "先把分享内容复制到本地缓存，完成后自动开始发送；这一步还不是网络传输，真正的速度会在发送页显示。",
                fontSize = 12.5.sp, color = FishColors.textMute, lineHeight = 18.sp,
            )
            Spacer(Modifier.height(14.dp))
            Box(Modifier.fillMaxWidth().height(8.dp).clip(CircleShape).background(FishColors.surface2)) {
                Box(
                    Modifier.fillMaxWidth(shown).fillMaxHeight().clip(CircleShape)
                        .background(Brush.horizontalGradient(listOf(Info, Color(0xFF93C5FD))))
                )
            }
            Spacer(Modifier.height(10.dp))
            Text(
                "${(shown * 100).toInt()}%  ·  ${Engine.fmtMB(done)} / ${Engine.fmtMB(total)}",
                fontSize = 13.5.sp, color = FishColors.textMute,
            )
        }
        Spacer(Modifier.height(24.dp))
    }
}

@Composable
private fun XferView(kind: String, onBack: () -> Unit) {
    var askStop by remember { mutableStateOf(false) }
    val send = kind != "recv"
    val r = Engine.recv
    val j = if (send) {
        Engine.jobs.lastOrNull { it.state == JobState.SENDING || it.state == JobState.WALKING }
            ?: Engine.jobs.lastOrNull()
    } else null

    if (send && j != null && j.state == JobState.WALKING) {
        PrepareView(j, onBack)
        return
    }

    val active = if (send) {
        j != null && (j.state == JobState.SENDING || j.state == JobState.WALKING)
    } else r.active

    val speedBps = if (send) (j?.speedBps ?: 0.0) else r.speedBps
    val usbSpeedBps = if (send) (j?.usbSpeedBps ?: 0.0) else r.usbSpeedBps
    val wifi24SpeedBps = if (send) (j?.wifi24SpeedBps ?: 0.0) else r.wifi24SpeedBps
    val wifi5SpeedBps = if (send) (j?.wifi5SpeedBps ?: 0.0) else r.wifi5SpeedBps
    val doneB = if (send) (j?.sentBytes ?: 0L) else r.recvBytes
    val totalB = if (send) (j?.totalBytes ?: 0L) else r.totalBytes
    val doneF = if (send) (j?.doneFiles ?: 0) else r.doneFiles
    val totalF = if (send) (j?.fileCount ?: 0) else r.totalFiles
    val peer = if (send) (j?.peerName ?: "--") else r.peer.ifBlank { "--" }
    val frac = if (totalB > 0) (doneB.toFloat() / totalB).coerceIn(0f, 1f) else 0f
    val accent = if (send) FishColors.ac else Info

    val speedMB by animateFloatAsState(
        (speedBps / 1e6).toFloat(), tween(180, easing = FastOutSlowInEasing), label = "speed",
    )
    val shownFrac by animateFloatAsState(frac, tween(180, easing = FastOutSlowInEasing), label = "frac")

    Column(
        Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(horizontal = 14.dp)
    ) {
        Spacer(Modifier.height(4.dp))
        Column(
            Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(26.dp))
                .background(
                    Brush.verticalGradient(listOf(Color(0xFF121922), FishColors.surface1))
                )
                .border(1.dp, FishColors.stroke, RoundedCornerShape(26.dp))
                .padding(22.dp)
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Row(
                    Modifier
                        .clip(CircleShape)
                        .background(if (send) FishColors.ac.copy(alpha = 0.13f) else InfoDim)
                        .padding(horizontal = 12.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (active) PulseDot(accent, 7.dp)
                    else Box(Modifier.size(7.dp).clip(CircleShape).background(accent))
                    Spacer(Modifier.width(7.dp))
                    Text(
                        when {
                            !active && send && j?.state == JobState.DONE -> "已完成"
                            !active && send && j?.state == JobState.ERROR -> "失败"
                            !active && send && j?.state == JobState.CANCELED -> "已取消"
                            send -> "发送中"
                            else -> "接收中"
                        },
                        fontSize = 13.5.sp, color = accent, fontWeight = FontWeight.Medium,
                    )
                }
                Spacer(Modifier.width(11.dp))
                Text(
                    peer, fontSize = 15.sp, color = FishColors.textBase,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Text(
                    "返回", fontSize = 13.5.sp, color = FishColors.textBase,
                    modifier = Modifier
                        .clip(RoundedCornerShape(11.dp))
                        .clickable { onBack() }
                        .padding(horizontal = 12.dp, vertical = 7.dp),
                )
            }

            Spacer(Modifier.height(18.dp))

            Row(verticalAlignment = Alignment.Bottom) {
                Text(
                    String.format("%.1f", speedMB),
                    fontSize = 58.sp, fontWeight = FontWeight.Bold, color = FishColors.textHi,
                    lineHeight = 58.sp,
                )
                Spacer(Modifier.width(8.dp))
                Text(
                    "MB/s", fontSize = 16.sp, color = FishColors.textMute,
                    modifier = Modifier.padding(bottom = 8.dp),
                )
            }

            Spacer(Modifier.height(14.dp))

            Box(
                Modifier
                    .fillMaxWidth()
                    .height(8.dp)
                    .clip(CircleShape)
                    .background(FishColors.surface2)
            ) {
                Box(
                    Modifier
                        .fillMaxWidth(shownFrac)
                        .fillMaxHeight()
                        .clip(CircleShape)
                        .background(Brush.horizontalGradient(listOf(accent, if (send) AccHi else Color(0xFF93C5FD))))
                )
            }

            Spacer(Modifier.height(10.dp))

            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Text(
                    "${(shownFrac * 100).toInt()}%", fontSize = 13.5.sp,
                    color = FishColors.textMute,
                )
                Text(
                    "剩余 ${Engine.etaText().ifBlank { "--" }}", fontSize = 13.5.sp,
                    color = FishColors.textMute,
                )
            }

            Spacer(Modifier.height(18.dp))

            Row(Modifier.fillMaxWidth()) {
                StatTile("已传", Engine.fmtMB(doneB), Modifier.weight(1f))
                Spacer(Modifier.width(10.dp))
                StatTile("文件", "$doneF / $totalF", Modifier.weight(1f))
                Spacer(Modifier.width(10.dp))
                StatTile("通道", "${Engine.lanes}", Modifier.weight(1f))
            }
            Spacer(Modifier.height(10.dp))
            Row(Modifier.fillMaxWidth()) {
                StatTile("USB MB/s", String.format("%.1f", usbSpeedBps / 1e6), Modifier.weight(1f))
                Spacer(Modifier.width(10.dp))
                StatTile("2.4G MB/s", String.format("%.1f", wifi24SpeedBps / 1e6), Modifier.weight(1f))
                Spacer(Modifier.width(10.dp))
                StatTile("5G MB/s", String.format("%.1f", wifi5SpeedBps / 1e6), Modifier.weight(1f))
            }
            Spacer(Modifier.height(10.dp))
            Row(Modifier.fillMaxWidth()) {
                StatTile("峰值 MB/s", String.format("%.1f", Engine.speedPeak / 1e6), Modifier.weight(1f))
                Spacer(Modifier.width(10.dp))
                StatTile("平均 MB/s", String.format("%.1f", Engine.speedAvg / 1e6), Modifier.weight(1f))
                Spacer(Modifier.width(10.dp))
                StatTile("大小", Engine.fmtMB(totalB), Modifier.weight(1f))
            }

            Spacer(Modifier.height(18.dp))

            SpeedChart(
                Engine.speedHist, Engine.speedPeak, Engine.speedAvg,
                height = 120.dp, showHeader = false,
            )

            Spacer(Modifier.height(18.dp))

            if (active) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .height(46.dp)
                        .clip(RoundedCornerShape(13.dp))
                        .background(Color(0xFF3A1A21))
                        .clickable {
                            if (send) {
                                val id = j?.id
                                if (id != null) Engine.cancelJob(id)
                                onBack()
                            } else {
                                askStop = true
                            }
                        },
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        if (send) "取消传输" else "停止接收",
                        fontSize = 14.5.sp, fontWeight = FontWeight.SemiBold, color = FishColors.red,
                    )
                }
                Text(
                    "已传的部分会保留，下次发同一批自动续传",
                    fontSize = 12.5.sp, color = FishColors.textFaint,
                    modifier = Modifier.fillMaxWidth().padding(top = 10.dp),
                    textAlign = androidx.compose.ui.text.style.TextAlign.Center,
                )
            } else {
                PillButton("返回", primary = true, onClick = onBack)
            }
        }
        Spacer(Modifier.height(24.dp))
    }
    if (!send && askStop) {
        Dialog(onDismissRequest = { askStop = false }) {
            Column(
                Modifier.fillMaxWidth().clip(RoundedCornerShape(20.dp))
                    .background(FishColors.bgMid).border(1.dp, FishColors.stroke, RoundedCornerShape(20.dp))
                    .padding(18.dp)
            ) {
                Text("停止接收？", fontSize = 17.sp, fontWeight = FontWeight.SemiBold, color = FishColors.textHi)
                Spacer(Modifier.height(8.dp))
                Text(
                    "是否保留已传输的文件？\n保留：已完成的文件留下，未完成的部分下次可以续传。\n不保留：删除本次接收的文件（包括已完成的）。",
                    fontSize = 13.sp, color = FishColors.textMute, lineHeight = 19.sp,
                )
                Spacer(Modifier.height(14.dp))
                Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.End) {
                    PillButton("保留并停止", primary = true) {
                        askStop = false
                        Engine.stopReceiving(true)
                    }
                    Spacer(Modifier.height(6.dp))
                    PillButton("不保留并停止") {
                        askStop = false
                        Engine.stopReceiving(false)
                    }
                    Spacer(Modifier.height(6.dp))
                    PillButton("继续接收") { askStop = false }
                }
            }
        }
    }
}

@Composable
private fun StatTile(label: String, value: String, modifier: Modifier = Modifier) {
    Column(
        modifier
            .clip(RoundedCornerShape(15.dp))
            .background(FishColors.surface2)
            .border(1.dp, FishColors.hairline, RoundedCornerShape(15.dp))
            .padding(horizontal = 13.dp, vertical = 11.dp)
    ) {
        Text(label, fontSize = 12.sp, color = FishColors.textFaint, maxLines = 1)
        Text(
            value, fontSize = 16.sp, fontWeight = FontWeight.SemiBold,
            color = FishColors.textHi, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(top = 3.dp),
        )
    }
}

// ---------- 通用小件 ----------

/** 入场：淡入 + 上浮。外面必须包 key()，否则列表刷新会反复重播。 */
@Composable
private fun RiseIn(delayMs: Int, content: @Composable () -> Unit) {
    var shown by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) {
        delay(delayMs.toLong())
        shown = true
    }
    val a by animateFloatAsState(
        if (shown) 1f else 0f, tween(320, easing = FastOutSlowInEasing), label = "a",
    )
    val t by animateFloatAsState(
        if (shown) 0f else 12f, tween(380, easing = FastOutSlowInEasing), label = "t",
    )
    Box(Modifier.graphicsLayer { alpha = a; translationY = t }) { content() }
}

@Composable
private fun PulseDot(color: Color, size: Dp) {
    val tr = rememberInfiniteTransition(label = "pulse")
    val a by tr.animateFloat(
        0.38f, 1f,
        infiniteRepeatable(tween(700, easing = FastOutSlowInEasing), RepeatMode.Reverse),
        label = "a",
    )
    Box(Modifier.size(size).clip(CircleShape).background(color.copy(alpha = a)))
}

@Composable
private fun TogglePill(label: String, on: Boolean, onChange: (Boolean) -> Unit) {
    Row(
        Modifier
            .clip(CircleShape)
            .background(if (on) FishColors.ac.copy(alpha = 0.13f) else Color.Transparent)
            .border(
                1.dp,
                if (on) FishColors.ac.copy(alpha = 0.38f) else FishColors.stroke,
                CircleShape,
            )
            .clickable { onChange(!on) }
            .padding(horizontal = 14.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            Modifier
                .size(7.dp)
                .clip(CircleShape)
                .background(if (on) FishColors.ac else FishColors.textFaint)
        )
        Spacer(Modifier.width(8.dp))
        Text(
            label, fontSize = 13.5.sp,
            color = if (on) FishColors.ac else FishColors.textBase,
        )
    }
}

@Composable
private fun PillButton(
    label: String,
    primary: Boolean = false,
    enabled: Boolean = true,
    big: Boolean = false,
    icon: FishIcon? = null,
    onClick: () -> Unit,
) {
    val h = if (big) 48.dp else 40.dp
    val bg = when {
        !enabled -> FishColors.surface2
        primary -> FishColors.ac
        else -> FishColors.surface2
    }
    val fg = when {
        !enabled -> FishColors.textFaint
        primary -> FishColors.onAccent
        else -> FishColors.textBase
    }
    Row(
        Modifier
            .height(h)
            .clip(RoundedCornerShape(if (big) 15.dp else 12.dp))
            .background(bg)
            .clickable(enabled = enabled) { onClick() }
            .padding(horizontal = if (big) 28.dp else 16.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.Center,
    ) {
        if (icon != null) {
            FishIconView(icon, fg, 16.dp, 1.9.dp)
            Spacer(Modifier.width(8.dp))
        }
        Text(
            label, fontSize = if (big) 15.sp else 14.sp,
            fontWeight = if (primary) FontWeight.SemiBold else FontWeight.Medium,
            color = fg,
        )
    }
}
