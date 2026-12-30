package com.fishsend.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.fishsend.FishColors

/** 底部导航的四个页签。 */
enum class FishTab(val label: String, val hint: String) {
    Send("发送", "选设备 → 选文件 → 发送"),
    Recv("接收", "收到的文件，可直接删除"),
    Hist("历史", "最近 200 条传输记录"),
    Settings("设置", "设备名称与传输参数"),
}

/** 矢量图标种类。用 Canvas 画而不是用 emoji，避免不同机型字形宽窄不一导致对齐错位。 */
enum class FishIcon { Send, Recv, Hist, Settings, Folder, File, Trash, Refresh, Monitor, Phone, Bolt, FolderOpen }

/**
 * 画一个矢量图标。
 * 全部用 drawLine / drawCircle / drawArc 拼，1.8dp 圆头描边，在 2x/3x 屏上都清晰。
 */
@Composable
fun FishIconView(
    icon: FishIcon,
    tint: Color,
    size: Dp = 20.dp,
    stroke: Dp = 1.8.dp,
) {
    Canvas(Modifier.size(size)) {
        val w = this.size.width
        val h = this.size.height
        val c = Offset(w / 2f, h / 2f)
        val r = minOf(w, h) / 2f
        val sw = stroke.toPx()
        val style = Stroke(width = sw, cap = StrokeCap.Round, join = StrokeJoin.Round)

        fun ln(x1: Float, y1: Float, x2: Float, y2: Float) =
            drawLine(tint, Offset(x1, y1), Offset(x2, y2), sw, StrokeCap.Round)

        when (icon) {
            FishIcon.Send -> {
                ln(c.x, c.y + r * 0.72f, c.x, c.y - r * 0.72f)
                ln(c.x, c.y - r * 0.72f, c.x - r * 0.42f, c.y - r * 0.22f)
                ln(c.x, c.y - r * 0.72f, c.x + r * 0.42f, c.y - r * 0.22f)
            }
            FishIcon.Recv -> {
                ln(c.x, c.y - r * 0.72f, c.x, c.y + r * 0.72f)
                ln(c.x, c.y + r * 0.72f, c.x - r * 0.42f, c.y + r * 0.22f)
                ln(c.x, c.y + r * 0.72f, c.x + r * 0.42f, c.y + r * 0.22f)
            }
            FishIcon.Hist -> {
                drawCircle(tint, r * 0.78f, c, style = style)
                ln(c.x, c.y, c.x, c.y - r * 0.40f)
                ln(c.x, c.y, c.x + r * 0.34f, c.y)
            }
            FishIcon.Settings -> {
                // 用「滑杆」造型代替齿轮：三条横线 + 错位滑块，小尺寸下比齿轮更好认
                val l = c.x - r * 0.80f
                val rr = c.x + r * 0.80f
                val ys = floatArrayOf(c.y - r * 0.56f, c.y, c.y + r * 0.56f)
                val knobs = floatArrayOf(0.62f, 0.34f, 0.72f)
                for (i in 0 until 3) {
                    ln(l, ys[i], rr, ys[i])
                    drawCircle(
                        tint, r * 0.24f,
                        Offset(l + (rr - l) * knobs[i], ys[i]),
                    )
                }
            }
            FishIcon.Folder, FishIcon.FolderOpen -> {
                val l = c.x - r * 0.82f
                val rr = c.x + r * 0.82f
                val top = c.y - r * 0.5f
                val bot = c.y + r * 0.62f
                // 页签 + 主体
                ln(l, top + r * 0.16f, l + r * 0.42f, top + r * 0.16f)
                ln(l + r * 0.42f, top + r * 0.16f, l + r * 0.58f, top + r * 0.42f)
                ln(l + r * 0.58f, top + r * 0.42f, rr, top + r * 0.42f)
                ln(rr, top + r * 0.42f, rr, bot)
                ln(rr, bot, l, bot)
                ln(l, bot, l, top + r * 0.16f)
            }
            FishIcon.File -> {
                val l = c.x - r * 0.60f
                val rr = c.x + r * 0.60f
                val top = c.y - r * 0.80f
                val bot = c.y + r * 0.80f
                ln(l, top, rr, top)
                ln(rr, top, rr, bot)
                ln(rr, bot, l, bot)
                ln(l, bot, l, top)
                ln(l + r * 0.24f, c.y - r * 0.28f, rr - r * 0.18f, c.y - r * 0.28f)
                ln(l + r * 0.24f, c.y, rr - r * 0.18f, c.y)
                ln(l + r * 0.24f, c.y + r * 0.28f, c.x, c.y + r * 0.28f)
            }
            FishIcon.Trash -> {
                ln(c.x - r * 0.55f, c.y - r * 0.52f, c.x + r * 0.55f, c.y - r * 0.52f)
                ln(c.x - r * 0.20f, c.y - r * 0.52f, c.x - r * 0.20f, c.y - r * 0.70f)
                ln(c.x + r * 0.20f, c.y - r * 0.52f, c.x + r * 0.20f, c.y - r * 0.70f)
                ln(c.x - r * 0.20f, c.y - r * 0.70f, c.x + r * 0.20f, c.y - r * 0.70f)
                ln(c.x - r * 0.42f, c.y - r * 0.52f, c.x - r * 0.30f, c.y + r * 0.72f)
                ln(c.x + r * 0.42f, c.y - r * 0.52f, c.x + r * 0.30f, c.y + r * 0.72f)
                ln(c.x - r * 0.30f, c.y + r * 0.72f, c.x + r * 0.30f, c.y + r * 0.72f)
            }
            FishIcon.Refresh -> {
                drawArc(
                    tint, startAngle = 40f, sweepAngle = 280f, useCenter = false,
                    topLeft = Offset(c.x - r * 0.72f, c.y - r * 0.72f),
                    size = Size(r * 1.44f, r * 1.44f),
                    style = style,
                )
                // 缺口处的箭头
                val ax = c.x + r * 0.66f
                val ay = c.y - r * 0.42f
                ln(ax, ay, ax - r * 0.34f, ay - r * 0.24f)
                ln(ax, ay, ax - r * 0.24f, ay + r * 0.30f)
            }
            FishIcon.Monitor -> {
                val l = c.x - r * 0.80f
                val rr = c.x + r * 0.80f
                val top = c.y - r * 0.62f
                val bot = c.y + r * 0.24f
                ln(l, top, rr, top); ln(rr, top, rr, bot); ln(rr, bot, l, bot); ln(l, bot, l, top)
                ln(c.x - r * 0.30f, c.y + r * 0.66f, c.x + r * 0.30f, c.y + r * 0.66f)
                ln(c.x, bot, c.x, c.y + r * 0.66f)
            }
            FishIcon.Phone -> {
                val l = c.x - r * 0.44f
                val rr = c.x + r * 0.44f
                val top = c.y - r * 0.86f
                val bot = c.y + r * 0.86f
                ln(l, top + r * 0.20f, l, top)
                ln(l, top, rr, top)
                ln(rr, top, rr, bot)
                ln(rr, bot, l, bot)
                ln(l, bot, l, top + r * 0.20f)
                ln(c.x - r * 0.16f, c.y + r * 0.56f, c.x + r * 0.16f, c.y + r * 0.56f)
            }
            FishIcon.Bolt -> {
                val p = Path().apply {
                    moveTo(c.x + r * 0.30f, c.y - r * 0.86f)
                    lineTo(c.x - r * 0.36f, c.y + r * 0.10f)
                    lineTo(c.x + r * 0.10f, c.y + r * 0.10f)
                    lineTo(c.x - r * 0.26f, c.y + r * 0.86f)
                }
                drawPath(p, tint, style = style)
            }
        }
    }
}

/** 页面标题：大标题 + 一行说明。 */
@Composable
fun PageHeader(title: String, subtitle: String) {
    Column(Modifier.fillMaxWidth().padding(start = 18.dp, end = 18.dp, top = 6.dp, bottom = 12.dp)) {
        Text(
            title, fontSize = 23.sp, fontWeight = FontWeight.Bold, color = FishColors.textHi,
        )
        Spacer(Modifier.height(3.dp))
        Text(subtitle, fontSize = 11.5.sp, color = FishColors.dim)
    }
}

/** 底部导航栏。 */
@Composable
fun BottomNav(current: FishTab, onPick: (FishTab) -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .background(FishColors.surface0)
            .padding(horizontal = 6.dp, vertical = 7.dp),
        horizontalArrangement = Arrangement.SpaceEvenly,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        FishTab.entries.forEach { tab ->
            val on = tab == current
            val tint = if (on) FishColors.ac else FishColors.dim
            Column(
                Modifier
                    .weight(1f)
                    .clip(RoundedCornerShape(12.dp))
                    .background(if (on) FishColors.sel else Color.Transparent)
                    .clickable { onPick(tab) }
                    .padding(vertical = 7.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                val icon = when (tab) {
                    FishTab.Send -> FishIcon.Send
                    FishTab.Recv -> FishIcon.Recv
                    FishTab.Hist -> FishIcon.Hist
                    FishTab.Settings -> FishIcon.Settings
                }
                FishIconView(icon, tint, 21.dp, 1.9.dp)
                Spacer(Modifier.height(4.dp))
                Text(
                    tab.label,
                    fontSize = 10.5.sp,
                    color = if (on) FishColors.textHi else FishColors.dim,
                    fontWeight = if (on) FontWeight.SemiBold else FontWeight.Normal,
                )
            }
        }
    }
}

/** 顶部细分割线。 */
@Composable
fun HairLine(modifier: Modifier = Modifier) {
    Box(modifier.fillMaxWidth().height(1.dp).background(FishColors.hairline))
}
