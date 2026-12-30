//go:build windows && fishsendgdi

package main

// 设计系统：颜色、间距、字号、圆角都在这里定义，绘制代码只引用语义名。
// 重构时把「魔法数字」集中到一处，改风格不用翻遍 1200 行绘制代码。

import (
	"fmt"
	"math"
	"unsafe"
)

// ---------- 颜色 ----------

// theme 是一整套配色。切换主题就是换一个 theme 值，
// 下面的语义色变量全局指向当前主题，绘制代码一个字都不用改。
type theme struct {
	ID   string
	Name string

	Canvas0, Canvas1, Canvas2 uint32
	Surface0, Surface1        uint32
	Surface2, Surface3        uint32
	Hairline, Stroke, StrokeHi uint32

	Accent, AccentDim, OnAccent uint32

	Success, Warning, Danger, Busy uint32

	TextHi, TextBase, TextMute, TextFaint uint32
}

// themes 是内置配色。ID 存进配置，Name 显示在设置页。
// 每个主题都保持「暗色底 + 一个强调色」的结构，只换色相和冷暖，
// 这样布局和对比度不会因为换主题而失控。
var themes = []theme{
	{
		ID: "ocean", Name: "深海青",
		Canvas0: rgb(0x06, 0x0A, 0x11), Canvas1: rgb(0x0A, 0x12, 0x1D), Canvas2: rgb(0x05, 0x08, 0x0E),
		Surface0: rgb(0x0D, 0x14, 0x1E), Surface1: rgb(0x11, 0x1A, 0x26),
		Surface2: rgb(0x16, 0x20, 0x2D), Surface3: rgb(0x1B, 0x26, 0x35),
		Hairline: rgb(0x1E, 0x2A, 0x38), Stroke: rgb(0x25, 0x33, 0x44), StrokeHi: rgb(0x35, 0x4A, 0x62),
		Accent: rgb(0x38, 0xD0, 0xF8), AccentDim: rgb(0x1E, 0x7E, 0x9C), OnAccent: rgb(0x04, 0x21, 0x2B),
		Success: rgb(0x34, 0xD3, 0x99), Warning: rgb(0xF5, 0xB7, 0x4B),
		Danger: rgb(0xFB, 0x71, 0x85), Busy: rgb(0xF5, 0xB7, 0x4B),
		TextHi: rgb(0xF2, 0xF7, 0xFC), TextBase: rgb(0xD4, 0xDF, 0xEC),
		TextMute: rgb(0x8A, 0x9C, 0xB3), TextFaint: rgb(0x5A, 0x6B, 0x80),
	},
	{
		ID: "violet", Name: "暗夜紫",
		Canvas0: rgb(0x0A, 0x07, 0x12), Canvas1: rgb(0x11, 0x0C, 0x1E), Canvas2: rgb(0x07, 0x05, 0x0D),
		Surface0: rgb(0x14, 0x0F, 0x20), Surface1: rgb(0x1A, 0x13, 0x2A),
		Surface2: rgb(0x21, 0x19, 0x33), Surface3: rgb(0x2A, 0x20, 0x40),
		Hairline: rgb(0x2A, 0x20, 0x3C), Stroke: rgb(0x36, 0x2A, 0x4C), StrokeHi: rgb(0x4A, 0x3A, 0x66),
		Accent: rgb(0xB0, 0x8C, 0xFF), AccentDim: rgb(0x6B, 0x4E, 0xA8), OnAccent: rgb(0x18, 0x0E, 0x2E),
		Success: rgb(0x4A, 0xDE, 0xB0), Warning: rgb(0xF0, 0xB8, 0x5C),
		Danger: rgb(0xFB, 0x6E, 0x9C), Busy: rgb(0xF0, 0xB8, 0x5C),
		TextHi: rgb(0xF6, 0xF2, 0xFF), TextBase: rgb(0xDC, 0xD4, 0xF0),
		TextMute: rgb(0x9C, 0x92, 0xB8), TextFaint: rgb(0x6C, 0x62, 0x88),
	},
	{
		ID: "ember", Name: "暖阳橙",
		Canvas0: rgb(0x12, 0x09, 0x05), Canvas1: rgb(0x1C, 0x10, 0x09), Canvas2: rgb(0x0D, 0x06, 0x03),
		Surface0: rgb(0x1E, 0x13, 0x0C), Surface1: rgb(0x26, 0x18, 0x10),
		Surface2: rgb(0x2E, 0x1F, 0x15), Surface3: rgb(0x3A, 0x28, 0x1B),
		Hairline: rgb(0x36, 0x25, 0x1A), Stroke: rgb(0x45, 0x31, 0x22), StrokeHi: rgb(0x5E, 0x44, 0x2E),
		Accent: rgb(0xFF, 0xA8, 0x4B), AccentDim: rgb(0xA8, 0x63, 0x24), OnAccent: rgb(0x2A, 0x13, 0x02),
		Success: rgb(0x5E, 0xD3, 0x8A), Warning: rgb(0xFF, 0xD0, 0x66),
		Danger: rgb(0xF5, 0x6B, 0x6B), Busy: rgb(0xFF, 0xD0, 0x66),
		TextHi: rgb(0xFE, 0xF6, 0xEC), TextBase: rgb(0xEC, 0xDC, 0xCB),
		TextMute: rgb(0xB4, 0x9E, 0x8A), TextFaint: rgb(0x82, 0x6C, 0x5A),
	},
	{
		ID: "forest", Name: "墨林绿",
		Canvas0: rgb(0x05, 0x0D, 0x0A), Canvas1: rgb(0x08, 0x14, 0x10), Canvas2: rgb(0x03, 0x09, 0x06),
		Surface0: rgb(0x0B, 0x18, 0x14), Surface1: rgb(0x0F, 0x1F, 0x19),
		Surface2: rgb(0x14, 0x27, 0x20), Surface3: rgb(0x1A, 0x32, 0x29),
		Hairline: rgb(0x1C, 0x2F, 0x28), Stroke: rgb(0x25, 0x3D, 0x33), StrokeHi: rgb(0x33, 0x55, 0x47),
		Accent: rgb(0x4A, 0xE3, 0xA0), AccentDim: rgb(0x23, 0x8A, 0x5F), OnAccent: rgb(0x02, 0x21, 0x16),
		Success: rgb(0x4A, 0xE3, 0xA0), Warning: rgb(0xE8, 0xC2, 0x5A),
		Danger: rgb(0xF0, 0x6C, 0x78), Busy: rgb(0xE8, 0xC2, 0x5A),
		TextHi: rgb(0xEE, 0xFA, 0xF3), TextBase: rgb(0xCF, 0xE4, 0xD9),
		TextMute: rgb(0x84, 0xA3, 0x95), TextFaint: rgb(0x55, 0x71, 0x65),
	},
	{
		ID: "graphite", Name: "石墨灰",
		Canvas0: rgb(0x0B, 0x0C, 0x0E), Canvas1: rgb(0x12, 0x14, 0x18), Canvas2: rgb(0x07, 0x08, 0x0A),
		Surface0: rgb(0x15, 0x17, 0x1B), Surface1: rgb(0x1B, 0x1E, 0x23),
		Surface2: rgb(0x22, 0x26, 0x2C), Surface3: rgb(0x2B, 0x30, 0x37),
		Hairline: rgb(0x27, 0x2B, 0x32), Stroke: rgb(0x33, 0x38, 0x40), StrokeHi: rgb(0x48, 0x4F, 0x59),
		Accent: rgb(0x9A, 0xB4, 0xD0), AccentDim: rgb(0x5A, 0x6E, 0x86), OnAccent: rgb(0x0E, 0x14, 0x1C),
		Success: rgb(0x6B, 0xC9, 0x8E), Warning: rgb(0xD9, 0xB3, 0x66),
		Danger: rgb(0xE0, 0x6E, 0x7A), Busy: rgb(0xD9, 0xB3, 0x66),
		TextHi: rgb(0xF4, 0xF6, 0xF9), TextBase: rgb(0xD6, 0xDB, 0xE2),
		TextMute: rgb(0x90, 0x98, 0xA3), TextFaint: rgb(0x62, 0x69, 0x74),
	},
}

// 当前生效的语义色。drawXxx 全部只用这些名字，换主题只改这几个变量。
var (
	cCanvas0, cCanvas1, cCanvas2            uint32
	cSurface0, cSurface1, cSurface2, cSurface3 uint32
	cHairline, cStroke, cStrokeHi           uint32
	cAccent, cAccentDim, cOnAccent          uint32
	cSuccess, cWarning, cDanger, cBusy      uint32
	cTextHi, cTextBase, cTextMute, cTextFaint uint32
)

// themeIndex 返回主题 ID 对应的下标，找不到返回 0。
func themeIndex(id string) int {
	for i, t := range themes {
		if t.ID == id {
			return i
		}
	}
	return 0
}

// activeThemeID 是当前真正生效的主题 ID。
// 不用 cfg.Theme 直接比较，因为命令行/环境变量可以临时覆盖它。
var activeThemeID = "ocean"

// applyTheme 把主题装载到语义色变量里。
func applyTheme(id string) {
	t := themes[themeIndex(id)]
	activeThemeID = t.ID
	cCanvas0, cCanvas1, cCanvas2 = t.Canvas0, t.Canvas1, t.Canvas2
	cSurface0, cSurface1, cSurface2, cSurface3 = t.Surface0, t.Surface1, t.Surface2, t.Surface3
	cHairline, cStroke, cStrokeHi = t.Hairline, t.Stroke, t.StrokeHi
	cAccent, cAccentDim, cOnAccent = t.Accent, t.AccentDim, t.OnAccent
	cSuccess, cWarning, cDanger, cBusy = t.Success, t.Warning, t.Danger, t.Busy
	cTextHi, cTextBase, cTextMute, cTextFaint = t.TextHi, t.TextBase, t.TextMute, t.TextFaint
}

func init() { applyTheme("ocean") }

// ---------- 尺寸 ----------

const (
	sp1  int32 = 4
	sp2  int32 = 8
	sp3  int32 = 12
	sp4  int32 = 16
	sp5  int32 = 20
	sp6  int32 = 24
	sp7  int32 = 32
	sp8  int32 = 40

	radSm int32 = 8
	radMd int32 = 12
	radLg int32 = 16
	radXl int32 = 20
)

// 字号：把 hierarchy 拉开，小字 10/11、正文 12/13、卡片标题 14、区块标题 17、数字 30+。
const (
	fsTiny   int32 = 10
	fsSmall  int32 = 11
	fsBody   int32 = 12
	fsBodyLg int32 = 13
	fsCard   int32 = 14
	fsTitle  int32 = 17
	fsHero   int32 = 21
	fsNum    int32 = 26
	fsNumLg  int32 = 34
)

// ---------- 图标 ----------
// GDI 没有矢量图标，用矢量绘制的小图形代替 emoji（emoji 在不同机器上宽窄不一，容易错位）。

type iconKind int

const (
	icoNone iconKind = iota
	icoMonitor
	icoPhone
	icoArrowUp
	icoArrowDown
	icoFolder
	icoDoc
	icoRefresh
	icoFolderOpen
	icoGear
	icoClock
	icoBolt
	icoShield
	icoBoltUSB
	icoClose
	icoCheck
	icoTrash
)

// drawIcon 用最少的图元拼出一个图标，尺寸 s，中心 (cx,cy)。
func (g *gui) drawIcon(hdc uintptr, k iconKind, cx, cy, s int32, c uint32) {
	if k == icoNone {
		return
	}
	// 图标线条按尺寸自适应加粗：1px 在高分屏上会糊成一团灰。
	w := s / 7
	if w < 1 {
		w = 1
	}
	if w > 2 {
		w = 2
	}
	defer g.pen(w)()

	h := s / 2
	switch k {
	case icoMonitor:
		// 显示器：矩形外框 + 底座
		g.strokeRect(hdc, cx-h, cy-h*3/4, cx+h, cy+h/3, c)
		g.line(hdc, cx-h/3, cy+h*3/4, cx+h/3, cy+h*3/4, c)
		g.line(hdc, cx, cy+h/3, cx, cy+h*3/4, c)
	case icoPhone:
		// 手机：细长圆角矩形
		g.strokeRound(hdc, wRECT{cx - h*3/5, cy - h, cx + h*3/5, cy + h}, 3, c)
		g.line(hdc, cx-h/5, cy+h*3/5, cx+h/5, cy+h*3/5, c)
	case icoArrowUp:
		g.line(hdc, cx, cy+h*3/4, cx, cy-h*3/4, c)
		g.line(hdc, cx, cy-h*3/4, cx-h/2, cy-h/4, c)
		g.line(hdc, cx, cy-h*3/4, cx+h/2, cy-h/4, c)
	case icoArrowDown:
		g.line(hdc, cx, cy-h*3/4, cx, cy+h*3/4, c)
		g.line(hdc, cx, cy+h*3/4, cx-h/2, cy+h/4, c)
		g.line(hdc, cx, cy+h*3/4, cx+h/2, cy+h/4, c)
	case icoFolder:
		// 文件夹：小tab + 主体
		g.strokeRound(hdc, wRECT{cx - h, cy - h*2/3, cx - h/4, cy - h/3}, 2, c)
		g.strokeRound(hdc, wRECT{cx - h, cy - h/2, cx + h, cy + h*2/3}, 2, c)
	case icoDoc:
		g.strokeRound(hdc, wRECT{cx - h*3/4, cy - h, cx + h*3/4, cy + h}, 2, c)
		g.line(hdc, cx-h/2, cy-h/3, cx+h/2, cy-h/3, c)
		g.line(hdc, cx-h/2, cy, cx+h/2, cy, c)
		g.line(hdc, cx-h/2, cy+h/3, cx+h/3, cy+h/3, c)
	case icoRefresh:
		// 圆弧 + 箭头。Arc 的起止点是 (cx1,cy1)-(cx2,cy2) 的包围盒，
		// 我们从 100° 画到 20°，留出右上角的缺口放箭头。
		g.arc(hdc, cx, cy, h, 40, 320, c)
		// 箭头尖在缺口的顺时针一端
		ax, ay := cx+h, cy-h/2
		g.line(hdc, ax, ay, ax-h/2, ay-h/3, c)
		g.line(hdc, ax, ay, ax-h/3, ay+h/2, c)
	case icoFolderOpen:
		g.line(hdc, cx-h, cy-h/2, cx+h, cy-h/2, c)
		g.line(hdc, cx-h, cy-h/2, cx-h/2, cy+h*2/3, c)
		g.line(hdc, cx-h/2, cy+h*2/3, cx+h+h/2, cy+h*2/3, c)
		g.line(hdc, cx+h, cy-h/2, cx+h+h/2, cy+h*2/3, c)
	case icoGear:
		g.strokeRound(hdc, wRECT{cx - h/2, cy - h/2, cx + h/2, cy + h/2}, 3, c)
		for _, d := range []struct{ dx, dy int32 }{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			g.line(hdc, cx+d.dx*h/2, cy+d.dy*h/2, cx+d.dx*h, cy+d.dy*h, c)
		}
	case icoClock:
		g.strokeRound(hdc, wRECT{cx - h, cy - h, cx + h, cy + h}, h, c)
		g.line(hdc, cx, cy, cx, cy-h/2, c)
		g.line(hdc, cx, cy, cx+h/2, cy, c)
	case icoBolt:
		// 闪电：折线
		g.line(hdc, cx+h/3, cy-h, cx-h/3, cy, c)
		g.line(hdc, cx-h/3, cy, cx+h/4, cy, c)
		g.line(hdc, cx+h/4, cy, cx-h/3, cy+h, c)
	case icoShield:
		g.line(hdc, cx-h*3/4, cy-h*3/4, cx+h*3/4, cy-h*3/4, c)
		g.line(hdc, cx-h*3/4, cy-h*3/4, cx-h*3/4, cy, c)
		g.line(hdc, cx+h*3/4, cy-h*3/4, cx+h*3/4, cy, c)
		g.line(hdc, cx-h*3/4, cy, cx, cy+h*3/4, c)
		g.line(hdc, cx+h*3/4, cy, cx, cy+h*3/4, c)
	case icoBoltUSB:
		// USB 插头示意：竖线 + 端头 + 两撇
		g.line(hdc, cx, cy-h, cx, cy+h/2, c)
		g.strokeRound(hdc, wRECT{cx - h/3, cy + h/2, cx + h/3, cy + h}, 2, c)
		g.line(hdc, cx, cy-h/4, cx-h/2, cy+h/4, c)
		g.line(hdc, cx, cy, cx+h/2, cy+h/2, c)
	case icoClose:
		g.line(hdc, cx-h/2, cy-h/2, cx+h/2, cy+h/2, c)
		g.line(hdc, cx+h/2, cy-h/2, cx-h/2, cy+h/2, c)
	case icoCheck:
		g.line(hdc, cx-h/2, cy, cx-h/6, cy+h/2, c)
		g.line(hdc, cx-h/6, cy+h/2, cx+h/2, cy-h/2, c)
	case icoTrash:
		g.line(hdc, cx-h, cy-h*3/4, cx+h, cy-h*3/4, c)
		g.line(hdc, cx-h*3/4, cy-h*3/4, cx-h*3/4, cy+h*3/4, c)
		g.line(hdc, cx+h*3/4, cy-h*3/4, cx+h*3/4, cy+h*3/4, c)
		g.line(hdc, cx-h*3/4, cy+h*3/4, cx+h*3/4, cy+h*3/4, c)
	}
}

// ---------- 图元助手 ----------

func (g *gui) line(hdc uintptr, x1, y1, x2, y2 int32, c uint32) {
	w := g.penW
	if w <= 0 {
		w = 1
	}
	pen, _, _ := pCreatePen.Call(psSolid, uintptr(g.scPen(w)), uintptr(c))
	old, _, _ := pSelectObject.Call(hdc, pen)
	pMoveToEx.Call(hdc, uintptr(g.sc(x1)), uintptr(g.sc(y1)), 0)
	pLineTo.Call(hdc, uintptr(g.sc(x2)), uintptr(g.sc(y2)))
	pSelectObject.Call(hdc, old)
	pDeleteObject.Call(pen)
}

// scPen 换算线宽。放大后 1px 的细线会显得几乎看不见，所以按比例给到最少 1px。
func (g *gui) scPen(w int32) int32 {
	if g.scale <= 0 {
		return w
	}
	v := g.sc(w)
	if v < 1 {
		v = 1
	}
	return v
}

// pen 临时把笔宽调到 w，返回复原函数。图标线条太细会在大尺寸下糊掉。
func (g *gui) pen(w int32) func() {
	old := g.penW
	g.penW = w
	return func() { g.penW = old }
}

// polyline 用一条 GDI 折线把点串画出来（逻辑坐标，内部按 scale 换算）。
// 速度曲线要 60 个点，逐段调 line() 会创建 60 个画笔对象，太浪费。
func (g *gui) polyline(hdc uintptr, pts []wPOINT, c uint32, w int32) {
	if len(pts) < 2 {
		return
	}
	pen, _, _ := pCreatePen.Call(psSolid, uintptr(g.scPen(w)), uintptr(c))
	old, _, _ := pSelectObject.Call(hdc, pen)
	buf := make([]int32, 0, len(pts)*2)
	for _, p := range pts {
		buf = append(buf, g.sc(p.X), g.sc(p.Y))
	}
	pPolyline.Call(hdc, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(pts)))
	pSelectObject.Call(hdc, old)
	pDeleteObject.Call(pen)
}

// fillPoly 用多边形填充（做速度曲线下面的渐变面积）。
func (g *gui) fillPoly(hdc uintptr, pts []wPOINT, c uint32) {
	if len(pts) < 3 {
		return
	}
	brush, _, _ := pCreateSolidBrush.Call(uintptr(c))
	old, _, _ := pSelectObject.Call(hdc, brush)
	pen, _, _ := pCreatePen.Call(psNull, 0, 0)
	oldPen, _, _ := pSelectObject.Call(hdc, pen)
	buf := make([]int32, 0, len(pts)*2)
	for _, p := range pts {
		buf = append(buf, g.sc(p.X), g.sc(p.Y))
	}
	pPolygon.Call(hdc, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(pts)))
	pSelectObject.Call(hdc, oldPen)
	pSelectObject.Call(hdc, old)
	pDeleteObject.Call(pen)
	pDeleteObject.Call(brush)
}

// arc 画一段圆弧（无填充）。startDeg/endDeg 是角度，0° 在三点钟方向，逆时针增长。
func (g *gui) arc(hdc uintptr, cx, cy, r, startDeg, endDeg int32, c uint32) {
	pen, _, _ := pCreatePen.Call(psSolid, uintptr(g.scPen(1)), uintptr(c))
	oldPen, _, _ := pSelectObject.Call(hdc, pen)
	nullBrush, _, _ := pGetStockObject.Call(bsNull)
	oldBrush, _, _ := pSelectObject.Call(hdc, nullBrush)

	// GDI 的 Arc 用包围盒 + 起止点（点只定义方向，圆心由包围盒决定）
	pt := func(deg int32) (int32, int32) {
		rad := float64(deg) * math.Pi / 180
		return int32(float64(r) * math.Cos(rad)), int32(float64(r) * math.Sin(rad))
	}
	sx, sy := pt(startDeg)
	ex, ey := pt(endDeg)
	// 先换算到物理像素再算包围盒，避免两次取整把圆画歪
	pcx, pcy, pr := g.sc(cx), g.sc(cy), g.sc(r)
	// GDI 的 y 轴向下，所以点的 y 要取负才和数学角度一致
	pArc.Call(hdc,
		uintptr(pcx-pr), uintptr(pcy-pr), uintptr(pcx+pr), uintptr(pcy+pr),
		uintptr(pcx+g.sc(sx)), uintptr(pcy-g.sc(sy)),
		uintptr(pcx+g.sc(ex)), uintptr(pcy-g.sc(ey)))

	pSelectObject.Call(hdc, oldBrush)
	pSelectObject.Call(hdc, oldPen)
	pDeleteObject.Call(pen)
}

func (g *gui) strokeRect(hdc uintptr, l, t, r, b int32, c uint32) {
	g.line(hdc, l, t, r, t, c)
	g.line(hdc, r, t, r, b, c)
	g.line(hdc, r, b, l, b, c)
	g.line(hdc, l, b, l, t, c)
}

// strokeRound 画圆角描边（无填充）。
func (g *gui) strokeRound(hdc uintptr, r wRECT, rad int32, c uint32) {
	w := g.penW
	if w <= 0 {
		w = 1
	}
	pen, _, _ := pCreatePen.Call(psSolid, uintptr(g.scPen(w)), uintptr(c))
	oldPen, _, _ := pSelectObject.Call(hdc, pen)
	nullBrush, _, _ := pGetStockObject.Call(bsNull)
	oldBrush, _, _ := pSelectObject.Call(hdc, nullBrush)
	p := g.scR(r)
	pRoundRect.Call(hdc, uintptr(p.Left), uintptr(p.Top), uintptr(p.Right), uintptr(p.Bottom),
		uintptr(g.sc(rad)*2), uintptr(g.sc(rad)*2))
	pSelectObject.Call(hdc, oldBrush)
	pSelectObject.Call(hdc, oldPen)
	pDeleteObject.Call(pen)
}

// horizontalRule 画一条 1px 分隔线。
func (g *gui) horizontalRule(hdc uintptr, l, r, y int32, c uint32) {
	g.line(hdc, l, y, r, y, c)
}

// badge 画一个小标签：圆角底 + 居中文字，返回宽度。
func (g *gui) badge(hdc uintptr, x, y int32, label string, fg, bg uint32, size int32) int32 {
	txtW := g.textWidth(label, size, false, false)
	w := txtW + sp3*2
	h := size + sp2 + 2
	r := wRECT{x, y, x + w, y + h}
	g.roundFill(hdc, r, h/2, bg, 0)
	g.text(hdc, label, r, size, false, false, fg, dtCenter|dtVCenter|dtSingleLine)
	return w
}

// textWidth 估算文字像素宽度（用 GetTextExtentPoint32W 才准，但这里避免额外 syscall 开销，
// 中文按 2 倍字号、ASCII 按 0.55 倍估算即可满足布局需要）。
func (g *gui) textWidth(s string, size int32, bold, mono bool) int32 {
	var w float64
	for _, r := range s {
		if r < 128 {
			if mono {
				w += 0.6
			} else {
				w += 0.52
			}
		} else {
			w += 1.0
		}
	}
	scale := float64(size)
	if bold {
		scale *= 1.04
	}
	return int32(w*scale) + 2
}

// fmtSpeed 把字节/秒格式化成 MB/s。
func fmtSpeed(bps float64) string {
	if bps <= 0 {
		return "—"
	}
	mb := bps / 1e6
	if mb >= 100 {
		return fmt.Sprintf("%.0f", mb)
	}
	if mb >= 10 {
		return fmt.Sprintf("%.1f", mb)
	}
	return fmt.Sprintf("%.2f", mb)
}

// fmtMB 格式化 MB 数值（不带单位）。
func fmtMB(bytes int64) string {
	mb := float64(bytes) / 1e6
	if mb >= 1000 {
		return fmt.Sprintf("%.2f GB", mb/1000)
	}
	if mb >= 100 {
		return fmt.Sprintf("%.0f MB", mb)
	}
	return fmt.Sprintf("%.1f MB", mb)
}

// fmtCount 大数字加千分位，20000 -> 20,000。
func fmtCount(n int) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	pre := len(s) % 3
	if pre > 0 {
		out = append(out, s[:pre]...)
		if len(s) > pre {
			out = append(out, ',')
		}
	}
	for i := pre; i < len(s); i += 3 {
		out = append(out, s[i:i+3]...)
		if i+3 < len(s) {
			out = append(out, ',')
		}
	}
	return string(out)
}
