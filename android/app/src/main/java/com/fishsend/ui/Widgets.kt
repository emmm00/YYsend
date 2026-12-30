package com.fishsend.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.border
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
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.fishsend.FishColors

/** 一张圆角卡片，统一边框与内边距。 */
@Composable
fun FishCard(
    modifier: Modifier = Modifier,
    borderColor: Color = FishColors.hairline,
    fill: Color = FishColors.surface1,
    pad: Dp = 15.dp,
    content: @Composable () -> Unit,
) {
    Box(
        modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(18.dp))
            .background(Brush.verticalGradient(listOf(fill, FishColors.surface0)))
            .border(1.dp, borderColor, RoundedCornerShape(18.dp))
            .padding(pad)
    ) { content() }
}

/** 分区标题：左侧一根青色竖条 + 标题 + 可选副标题。 */
@Composable
fun SectionHeader(
    title: String,
    sub: String = "",
    accent: Color = FishColors.ac,
    trailing: @Composable (() -> Unit)? = null,
) {
    Row(
        Modifier.fillMaxWidth().padding(bottom = 9.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.width(4.dp).height(16.dp).clip(RoundedCornerShape(2.dp)).background(accent))
        Spacer(Modifier.width(9.dp))
        Column(Modifier.weight(1f)) {
            Text(title, fontSize = 14.sp, fontWeight = FontWeight.Bold, color = FishColors.textHi)
            if (sub.isNotBlank()) {
                Text(sub, fontSize = 10.5.sp, color = FishColors.textMute)
            }
        }
        trailing?.invoke()
    }
}

/** 主按钮 / 次要按钮 / 危险按钮。 */
@Composable
fun FishButton(
    label: String,
    modifier: Modifier = Modifier,
    icon: FishIcon? = null,
    primary: Boolean = false,
    danger: Boolean = false,
    enabled: Boolean = true,
    onClick: () -> Unit,
) {
    val bg = when {
        !enabled -> FishColors.surface2
        primary -> FishColors.ac
        danger -> Color(0xFF3A1A21)
        else -> FishColors.surface2
    }
    val fg = when {
        !enabled -> FishColors.textFaint
        primary -> FishColors.onAccent
        danger -> FishColors.red
        else -> FishColors.textBase
    }
    val shape = RoundedCornerShape(14.dp)
    val bgBrush = if (enabled && primary) {
        Brush.horizontalGradient(listOf(FishColors.ac, FishColors.ac.copy(alpha = 0.80f)))
    } else {
        Brush.horizontalGradient(listOf(bg, bg))
    }
    Row(
        modifier
            .height(46.dp)
            .clip(shape)
            .background(bgBrush)
            .border(1.dp, if (primary) Color.Transparent else FishColors.hairline, shape)
            .clickable(enabled = enabled) { onClick() }
            .padding(horizontal = 16.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.Center,
    ) {
        if (icon != null) {
            FishIconView(icon, fg, 17.dp, 1.8.dp)
            Spacer(Modifier.width(7.dp))
        }
        Text(label, fontSize = 14.sp, fontWeight = FontWeight.SemiBold, color = fg)
    }
}

/** 带说明的开关行。 */
@Composable
fun ToggleRow(
    title: String,
    sub: String,
    checked: Boolean,
    onChange: (Boolean) -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(FishColors.surface2)
            .padding(horizontal = 13.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(title, fontSize = 13.5.sp, fontWeight = FontWeight.Medium, color = FishColors.textHi)
            Text(sub, fontSize = 10.5.sp, color = FishColors.textFaint)
        }
        Switch(
            checked = checked, onCheckedChange = onChange,
            colors = SwitchDefaults.colors(
                checkedThumbColor = FishColors.onAccent,
                checkedTrackColor = FishColors.ac,
                uncheckedThumbColor = FishColors.textMute,
                uncheckedTrackColor = FishColors.surface0,
                uncheckedBorderColor = FishColors.stroke,
            ),
        )
    }
}

/** 空状态：大图标 + 标题 + 说明。 */
@Composable
fun EmptyState(
    icon: FishIcon,
    title: String,
    sub: String,
    modifier: Modifier = Modifier,
) {
    Column(
        modifier.fillMaxWidth().padding(vertical = 34.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Box(
            Modifier.size(64.dp).clip(RoundedCornerShape(21.dp))
                .background(FishColors.surface2)
                .border(1.dp, FishColors.hairline, RoundedCornerShape(21.dp)),
            contentAlignment = Alignment.Center,
        ) {
            FishIconView(icon, FishColors.ac.copy(alpha = 0.82f), 30.dp, 1.6.dp)
        }
        Spacer(Modifier.height(13.dp))
        Text(title, fontSize = 14.sp, fontWeight = FontWeight.Medium, color = FishColors.textBase)
        Spacer(Modifier.height(4.dp))
        Text(sub, fontSize = 11.sp, color = FishColors.textFaint)
    }
}

/** 小标签：圆底 + 文字。 */
@Composable
fun Pill(text: String, color: Color) {
    Box(
        Modifier
            .clip(RoundedCornerShape(6.dp))
            .background(color.copy(alpha = 0.14f))
            .padding(horizontal = 6.dp, vertical = 2.dp)
    ) {
        Text(text, fontSize = 9.5.sp, color = color, fontWeight = FontWeight.Medium)
    }
}

/** 状态圆点（带呼吸感的实心点）。 */
@Composable
fun StatusDot(color: Color, size: Dp = 8.dp) {
    Box(Modifier.size(size).clip(CircleShape).background(color))
}

/**
 * 速度曲线。参数是 B/s 的采样序列（最多 60 个），画成折线 + 底部面积。
 *
 * 用户最初痛点是「传久了会掉速」，所以这条线是有意义的：平直 = 稳定，
 * 往下掉 = 掉速。顶部标峰值和均值，中间一条虚线是均值参照。
 */
@Composable
fun SpeedChart(
    values: List<Double>,
    peak: Double,
    avg: Double,
    modifier: Modifier = Modifier,
    height: Dp = 76.dp,
    showHeader: Boolean = true,
) {
    // 先拍一份不可变快照再进 Canvas：绘制回调可能在下一帧才执行，而 values
    // 是后台线程会修改的 SnapshotStateList，直接按索引读会越界闪退。
    val data = values.toList()
    if (data.size < 2 || peak <= 0.0) {
        Box(modifier.fillMaxWidth().height(height), contentAlignment = Alignment.Center) {
            Text("还没有速度数据", fontSize = 10.5.sp, color = FishColors.textFaint)
        }
        return
    }
    val ac = FishColors.ac
    Column(modifier.fillMaxWidth()) {
        if (showHeader) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(
                    "峰值 ${String.format("%.1f", peak / 1e6)}",
                    fontSize = 10.sp, color = ac, fontWeight = FontWeight.Medium,
                    modifier = Modifier.weight(1f),
                )
                Text(
                    "均 ${String.format("%.1f", avg / 1e6)} MB/s",
                    fontSize = 10.sp, color = FishColors.textFaint,
                )
            }
            Spacer(Modifier.height(4.dp))
        }
        Canvas(Modifier.fillMaxWidth().height(height)) {
                val w = size.width
                val h = size.height
                val top = peak * 1.08
                val n = data.size
                val stepX = if (n > 1) w / (n - 1) else w

            // 三条水平网格
            for (i in 0..2) {
                val gy = h * i / 2f
                drawLine(
                    FishColors.hairline, androidx.compose.ui.geometry.Offset(0f, gy),
                    androidx.compose.ui.geometry.Offset(w, gy), strokeWidth = 1f,
                )
            }

            fun pt(i: Int, v: Double): androidx.compose.ui.geometry.Offset {
                val f = (v / top).coerceIn(0.0, 1.0).toFloat()
                return androidx.compose.ui.geometry.Offset(stepX * i, h - f * h)
            }

            // 面积
            val area = androidx.compose.ui.graphics.Path().apply {
                moveTo(0f, h)
                for (i in 0 until n) {
                    val p = pt(i, data[i])
                    lineTo(p.x, p.y)
                }
                lineTo(stepX * (n - 1), h)
                close()
            }
            drawPath(area, ac.copy(alpha = 0.14f))

            // 均值虚线
            val ay = h - (avg / top).coerceIn(0.0, 1.0).toFloat() * h
            drawLine(
                ac.copy(alpha = 0.45f),
                androidx.compose.ui.geometry.Offset(0f, ay),
                androidx.compose.ui.geometry.Offset(w, ay),
                strokeWidth = 1f,
                pathEffect = androidx.compose.ui.graphics.PathEffect.dashPathEffect(floatArrayOf(5f, 5f)),
            )

            // 折线
            val line = androidx.compose.ui.graphics.Path().apply {
                val p0 = pt(0, data[0])
                moveTo(p0.x, p0.y)
                for (i in 1 until n) {
                    val p = pt(i, data[i])
                    lineTo(p.x, p.y)
                }
            }
            drawPath(
                line, ac,
                style = androidx.compose.ui.graphics.drawscope.Stroke(
                    width = 2f,
                    cap = androidx.compose.ui.graphics.StrokeCap.Round,
                    join = androidx.compose.ui.graphics.StrokeJoin.Round,
                ),
            )
        }
    }
}
