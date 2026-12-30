//go:build windows && fishsendgdi

package main

// 可复用控件：按钮、开关、分段控件、卡片、输入框、空状态、滚动条。
// 每个控件都自己登记命中区域，页面代码只管摆放。

import (
	"fmt"
	"syscall"
	"unsafe"
)

// btnStyle 决定按钮视觉层级。
type btnStyle int

const (
	btnPrimary btnStyle = iota // 实心强调，一屏最多一个
	btnGhost                   // 描边，次要动作
	btnQuiet                   // 无边框，行内动作
	btnDanger                  // 危险动作
)

// button 画一个按钮并登记命中。
func (g *gui) button(hdc uintptr, id string, r wRECT, label string, style btnStyle, icon iconKind) {
	hovered := g.hover == id
	pressed := g.press == id
	if pressed {
		r.Top += 1
		r.Bottom += 1
	}

	var bg, fg, border uint32
	switch style {
	case btnPrimary:
		bg = cAccent
		if hovered {
			bg = lerpColor(cAccent, 0xFFFFFF, 0.14)
		}
		fg = cOnAccent
	case btnGhost:
		bg = cSurface2
		if hovered {
			bg = cSurface3
		}
		fg = cTextHi
		border = cStroke
		if hovered {
			border = cStrokeHi
		}
	case btnDanger:
		bg = cSurface2
		if hovered {
			bg = lerpColor(cSurface2, cDanger, 0.22)
		}
		fg = cDanger
		border = lerpColor(cStroke, cDanger, 0.35)
	case btnQuiet:
		bg = 0
		if hovered {
			bg = cSurface2
		}
		fg = cTextMute
		if hovered {
			fg = cTextHi
		}
	}

	if bg != 0 {
		g.roundFill(hdc, r, radSm, bg, border)
	}

	iconW := int32(0)
	if icon != icoNone {
		iconW = 18
		if label != "" {
			iconW += 6
		}
	}
	total := iconW + g.textWidth(label, fsBody, false, false)
	cx := r.Left + (r.W()-total)/2
	cy := r.Top + r.H()/2
	if icon != icoNone {
		g.drawIcon(hdc, icon, cx+9, cy, 12, fg)
		cx += iconW
	}
	if label != "" {
		g.text(hdc, label, wRECT{cx, r.Top, r.Right, r.Bottom}, fsBody, false, false, fg,
			dtLeft|dtVCenter|dtSingleLine)
	}
	g.addHit(id, r)
}

// toggle 画一个开关（药丸形），label 在左侧。
func (g *gui) toggle(hdc uintptr, id string, r wRECT, label, sub string, on bool) {
	hovered := g.hover == id
	if hovered {
		g.roundFill(hdc, r, radMd, cSurface2, cStroke)
	}

	trackW, trackH := int32(38), int32(20)
	track := wRECT{r.Right - trackW - 2, r.Top + (r.H()-trackH)/2,
		r.Right - 2, r.Top + (r.H()-trackH)/2 + trackH}
	if on {
		g.roundFill(hdc, track, trackH/2, cAccent, 0)
	} else {
		g.roundFill(hdc, track, trackH/2, cSurface3, cStroke)
	}
	knobR := int32(8)
	kx := track.Left + knobR + 2
	if on {
		kx = track.Right - knobR - 2
	}
	knobC := cTextMute
	if on {
		knobC = cOnAccent
	}
	g.circle(hdc, kx, track.Top+trackH/2, knobR, knobC)

	txtR := wRECT{r.Left + sp2, r.Top, track.Left - sp3, r.Bottom}
	if sub == "" {
		g.text(hdc, label, txtR, fsBody, false, false, cTextBase, dtLeft|dtVCenter|dtSingleLine)
	} else {
		g.text(hdc, label, wRECT{txtR.Left, txtR.Top + 4, txtR.Right, txtR.Top + 24},
			fsBody, false, false, cTextBase, dtLeft|dtSingleLine)
		g.text(hdc, sub, wRECT{txtR.Left, txtR.Top + 24, txtR.Right, txtR.Bottom - 2},
			fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine|dtEndEllipsis)
	}
	g.addHit(id, r)
}

// segmented 画分段选择器，返回当前选中项（点击时已写回 *cur）。
func (g *gui) segmented(hdc uintptr, id string, r wRECT, labels []string, cur *int) {
	g.roundFill(hdc, r, radSm, cSurface2, cStroke)
	segW := r.W() / int32(len(labels))
	for i, lb := range labels {
		sr := wRECT{r.Left + int32(i)*segW, r.Top, r.Left + int32(i+1)*segW, r.Bottom}
		if i == len(labels)-1 {
			sr.Right = r.Right
		}
		sid := fmt.Sprintf("%s%d", id, i)
		if *cur == i {
			inner := sr.inset(2)
			g.roundFill(hdc, inner, radSm-2, cSurface3, cStrokeHi)
			g.text(hdc, lb, inner, fsBody, true, false, cTextHi, dtCenter|dtVCenter|dtSingleLine)
		} else {
			c := cTextMute
			if g.hover == sid {
				c = cTextBase
			}
			g.text(hdc, lb, sr, fsBody, false, false, c, dtCenter|dtVCenter|dtSingleLine)
		}
		g.addHit(sid, sr)
	}
	g.addHit(id, r)
}

// card 画一张卡片底，返回内部可用区域。
func (g *gui) card(hdc uintptr, r wRECT, pad int32) wRECT {
	g.roundFill(hdc, r, radLg, cSurface1, cHairline)
	return r.inset(pad)
}

// sectionTitle 卡片标题行：主标题 + 可选副标题 + 右侧动作。
func (g *gui) sectionTitle(hdc uintptr, r wRECT, title, sub string, accent uint32) int32 {
	h := int32(24)
	if accent != 0 {
		bar := wRECT{r.Left, r.Top + 3, r.Left + 3, r.Top + 19}
		g.roundFill(hdc, bar, 2, accent, 0)
	}
	g.text(hdc, title, wRECT{r.Left + 9, r.Top, r.Right, r.Top + h},
		fsTitle, true, false, cTextHi, dtLeft|dtVCenter|dtSingleLine)
	if sub != "" {
		w := g.textWidth(title, fsTitle, true, false)
		g.text(hdc, sub, wRECT{r.Left + 9 + w + sp2, r.Top, r.Right, r.Top + h},
			fsSmall, false, false, cTextFaint, dtLeft|dtVCenter|dtSingleLine)
	}
	return r.Top + h
}

// input 画输入框，返回内容区。focused 决定描边和光标。
func (g *gui) input(hdc uintptr, id string, r wRECT, label, value, placeholder string) wRECT {
	focused := g.focus == id
	border := cStroke
	if focused {
		border = cAccent
	} else if g.hover == id {
		border = cStrokeHi
	}
	g.roundFill(hdc, r, radSm, cSurface2, border)

	inner := r.inset(sp3)
	if label != "" {
		g.text(hdc, label, wRECT{inner.Left, inner.Top, inner.Right, inner.Top + 15},
			fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)
		inner.Top += 15
	}

	c := cTextHi
	shown := value
	if shown == "" {
		shown = placeholder
		c = cTextFaint
	}
	g.text(hdc, shown, inner, fsBody, false, false, c, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

	// 光标
	if focused && g.caretOn {
		cw := g.textWidth(value, fsBody, false, false)
		cx := inner.Left + cw
		if cx > inner.Right-2 {
			cx = inner.Right - 2
		}
		g.fill(hdc, wRECT{cx, inner.Top + 4, cx + 1, inner.Bottom - 4}, cAccent)
	}
	g.addHit(id, r)
	return inner
}

// emptyState 空状态：居中图标 + 主文案 + 副文案。
func (g *gui) emptyState(hdc uintptr, r wRECT, icon iconKind, title, sub string) {
	cy := r.Top + r.H()/2 - 18
	g.drawIcon(hdc, icon, r.Left+r.W()/2, cy, 22, cTextFaint)
	g.text(hdc, title, wRECT{r.Left, cy + 24, r.Right, cy + 46},
		fsBodyLg, false, false, cTextMute, dtCenter|dtSingleLine)
	if sub != "" {
		g.text(hdc, sub, wRECT{r.Left + 20, cy + 46, r.Right - 20, cy + 66},
			fsSmall, false, false, cTextFaint, dtCenter|dtSingleLine|dtEndEllipsis)
	}
}

// scrollBar 画一个细滚动条（只在内容超出时显示）。
func (g *gui) scrollBar(hdc uintptr, track wRECT, totalH, viewH, offset int32) {
	if totalH <= viewH || viewH <= 0 {
		return
	}
	g.roundFill(hdc, track, 2, cSurface2, 0)
	ratio := float64(viewH) / float64(totalH)
	thumbH := int32(float64(track.H()) * ratio)
	if thumbH < 24 {
		thumbH = 24
	}
	maxOff := totalH - viewH
	if maxOff <= 0 {
		return
	}
	pos := int32(float64(track.H()-thumbH) * (float64(offset) / float64(maxOff)))
	th := wRECT{track.Left, track.Top + pos, track.Right, track.Top + pos + thumbH}
	g.roundFill(hdc, th, 2, cStrokeHi, 0)
}

// progressBar 细进度条。
func (g *gui) progressBar(hdc uintptr, r wRECT, frac float64, c uint32) {
	g.roundFill(hdc, r, r.H()/2, cSurface3, 0)
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	if frac <= 0 {
		return
	}
	w := int32(float64(r.W()) * frac)
	if w < r.H() {
		w = r.H()
	}
	g.roundFill(hdc, wRECT{r.Left, r.Top, r.Left + w, r.Bottom}, r.H()/2, c, 0)
}

// statBlock 大数字 + 单位 + 标签，用于接收页/发送页的指标。
func (g *gui) statBlock(hdc uintptr, r wRECT, value, unit, label string, c uint32) {
	g.text(hdc, value, wRECT{r.Left, r.Top, r.Right, r.Top + 38},
		fsNum, true, true, c, dtLeft|dtVCenter|dtSingleLine)
	if unit != "" {
		vw := g.textWidth(value, fsNum, true, true)
		g.text(hdc, unit, wRECT{r.Left + vw + 4, r.Top + 12, r.Right, r.Top + 38},
			fsSmall, false, false, cTextMute, dtLeft|dtVCenter|dtSingleLine)
	}
	g.text(hdc, label, wRECT{r.Left, r.Top + 38, r.Right, r.Top + 56},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)
}


// dropHint 拖拽悬停时覆盖整窗的提示层。
func (g *gui) drawDropOverlay(hdc uintptr) {
	if !g.dropHover {
		return
	}
	full := wRECT{0, 0, g.lw, g.lh}
	g.fill(hdc, full, lerpColor(cCanvas0, cAccent, 0.10))
	inner := full.inset(10)
	g.strokeRound(hdc, inner, radXl, cAccent)
	cx := g.lw / 2
	cy := g.lh / 2
	g.drawIcon(hdc, icoArrowDown, cx, cy-46, 26, cAccent)
	g.text(hdc, "松手发送", wRECT{0, cy - 4, g.lw, cy + 34},
		fsHero, true, false, cTextHi, dtCenter|dtSingleLine)
	g.text(hdc, "文件会加进待发送列表", wRECT{0, cy + 34, g.lw, cy + 58},
		fsBody, false, false, cTextMute, dtCenter|dtSingleLine)
}

// onDrop 处理 WM_DROPFILES。
func (g *gui) onDrop(hdrop uintptr) {
	count, _, _ := pDragQueryFileW.Call(hdrop, 0xFFFFFFFF, 0, 0)
	var paths []string
	buf := make([]uint16, 1024)
	for i := uintptr(0); i < count; i++ {
		n, _, _ := pDragQueryFileW.Call(hdrop, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 {
			paths = append(paths, syscall.UTF16ToString(buf[:n]))
		}
	}
	pDragFinish.Call(hdrop)
	g.dropHover = false
	if len(paths) > 0 {
		g.addPaths(paths)
		g.page = pageSend
		g.flash(fmt.Sprintf("已加入 %d 项，共 %d 项待发送", len(paths), len(g.paths)), true)
	}
	pInvalidateRect.Call(g.hwnd, 0, 0)
}