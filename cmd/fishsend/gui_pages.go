//go:build windows && fishsendgdi

package main

// 页面：侧栏、顶栏、发送页、接收页、历史页、设置页。
// 每个页面只负责摆放控件和处理自己的命中 id，通用视觉在 gui_widgets.go。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fishsend/core/transfer"

	"fishsend/core/usb"
)

// recvItem 是接收页里一行文件。
type recvItem struct {
	name  string
	path  string
	size  int64
	isDir bool
	mtime int64
	count int
}

// ---------- 侧栏 ----------

func (g *gui) drawSidebar(hdc uintptr) {
	r := rectSidebar
	g.fill(hdc, r, cSurface0)
	// 右边缘发丝线
	g.line(hdc, r.Right-1, 0, r.Right-1, r.Bottom, cHairline)

	// 品牌区
	brand := wRECT{r.Left + 22, 18, r.Right - 16, 70}
	g.circle(hdc, brand.Left+15, brand.Top+21, 15, cAccent)
	g.text(hdc, "FS", wRECT{brand.Left, brand.Top + 6, brand.Left + 30, brand.Top + 36},
		fsBodyLg, true, true, cOnAccent, dtCenter|dtVCenter|dtSingleLine)
	g.text(hdc, "YYsend", wRECT{brand.Left + 38, brand.Top + 6, brand.Right, brand.Top + 26},
		fsCard, true, false, cTextHi, dtLeft|dtSingleLine)
	g.text(hdc, "局域网极速传输", wRECT{brand.Left + 38, brand.Top + 25, brand.Right, brand.Top + 43},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)

	for i, it := range navItems {
		nr := rectNav[i]
		active := g.page == it.page
		hovered := g.hover == fmt.Sprintf("nav%d", i)

		if active {
			g.roundFill(hdc, nr, radMd, cSurface2, cHairline)
			bar := wRECT{nr.Left, nr.Top + 11, nr.Left + 3, nr.Bottom - 11}
			g.roundFill(hdc, bar, 2, cAccent, 0)
		} else if hovered {
			g.roundFill(hdc, nr, radMd, cSurface1, 0)
		}

		ic := cTextMute
		tc := cTextMute
		sc := cTextFaint
		if active {
			ic = cAccent
			tc = cTextHi
			sc = cTextMute
		} else if hovered {
			tc = cTextBase
		}
		g.drawIcon(hdc, it.icon, nr.Left+27, nr.Top+nr.H()/2, 14, ic)
		g.text(hdc, it.label, wRECT{nr.Left + 48, nr.Top + 7, nr.Right - 8, nr.Top + 27},
			fsBodyLg, active, false, tc, dtLeft|dtSingleLine)
		g.text(hdc, it.hint, wRECT{nr.Left + 48, nr.Top + 25, nr.Right - 8, nr.Top + 42},
			fsTiny, false, false, sc, dtLeft|dtSingleLine|dtEndEllipsis)

		g.addHit(fmt.Sprintf("nav%d", i), nr)
	}

	// 底部状态：接收服务 + 本机地址
	box := wRECT{r.Left + 14, r.Bottom - 96, r.Right - 14, r.Bottom - 14}
	g.roundFill(hdc, box, radMd, cSurface1, cHairline)

	g.app.mu.Lock()
	recvErr := g.app.recvStartErr
	port := g.app.cfg.Port
	g.app.mu.Unlock()

	dotC := cSuccess
	line1 := fmt.Sprintf("接收端口 %d", port)
	if recvErr != nil {
		dotC = cDanger
		line1 = "接收未启动"
	}
	g.circle(hdc, box.Left+14, box.Top+18, 4, dotC)
	g.text(hdc, line1, wRECT{box.Left + 24, box.Top + 8, box.Right - 8, box.Top + 30},
		fsSmall, false, false, cTextBase, dtLeft|dtSingleLine)

	addr := ""
	for _, ip := range localIPv4s() {
		addr = ip
		break
	}
	if addr == "" {
		addr = "未连接网络"
	}
	g.text(hdc, addr, wRECT{box.Left + 10, box.Top + 32, box.Right - 8, box.Top + 52},
		fsSmall, false, true, cTextMute, dtLeft|dtSingleLine|dtEndEllipsis)

	// 小提示
	hint := "拖文件到窗口即可发送"
	g.text(hdc, hint, wRECT{box.Left + 10, box.Bottom - 26, box.Right - 8, box.Bottom - 8},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine|dtEndEllipsis)
}

// ---------- 顶栏 ----------

func (g *gui) drawTopBar(hdc uintptr) {
	r := rectTopBar
	titles := []string{"发送文件", "接收文件", "历史记录", "设置"}
	subs := []string{
		"选设备 → 选文件 → 回车发送",
		"接收目录里的内容，可直接删除",
		"最近 200 条传输记录",
		"设备名称、接收目录与传输参数",
	}

	g.text(hdc, titles[g.page], wRECT{r.Left, 14, r.Right - 300, 44},
		fsHero, true, false, cTextHi, dtLeft|dtVCenter|dtSingleLine)
	g.text(hdc, subs[g.page], wRECT{r.Left, 44, r.Right - 300, 62},
		fsSmall, false, false, cTextFaint, dtLeft|dtSingleLine)

	// 右侧速度胶囊
	sp, phase := g.currentSpeed()
	pillW := int32(150)
	pill := wRECT{r.Right - pillW - 24, 20, r.Right - 24, 54}
	g.roundFill(hdc, pill, 17, cSurface1, cHairline)

	active := sp > 0
	dotC := cTextFaint
	label := "空闲"
	if active {
		dotC = cAccent
		label = phase
		g.circle(hdc, pill.Left+16, pill.Top+17, 3, dotC)
	} else {
		g.circle(hdc, pill.Left+16, pill.Top+17, 3, dotC)
	}

	if active {
		g.text(hdc, fmtSpeed(sp), wRECT{pill.Left + 26, pill.Top + 5, pill.Left + 100, pill.Top + 30},
			fsCard, true, true, cAccent, dtLeft|dtVCenter|dtSingleLine)
		g.text(hdc, "MB/s", wRECT{pill.Left + 26, pill.Top + 22, pill.Left + 100, pill.Top + 34},
			fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)
	} else {
		g.text(hdc, label, wRECT{pill.Left + 26, pill.Top + 5, pill.Right - 6, pill.Top + 30},
			fsSmall, false, false, cTextMute, dtLeft|dtVCenter|dtSingleLine)
	}
}

// etaText 算「还剩多久」。传大文件时这是用户最想知道的数字，
// 但速度会抖，所以直接用最近几拍的平均值而不是瞬时值，免得 ETA 乱跳。
func (g *gui) etaText() string {
	g.app.mu.Lock()
	var remain int64
	var done, total int64
	for _, j := range g.app.jobs {
		if j.State == "sending" || j.State == "walking" {
			remain = j.Stats.TotalBytes - j.Stats.SentBytes
			done, total = j.Stats.SentBytes, j.Stats.TotalBytes
		}
	}
	if remain <= 0 {
		if lr := g.app.lastRecv; lr != nil {
			if p, ok := lr["phase"].(string); ok && p == "receiving" {
				if st, ok := lr["stats"].(transfer.Stats); ok {
					remain = st.TotalBytes - st.SentBytes
					done, total = st.SentBytes, st.TotalBytes
				}
			}
		}
	}
	g.app.mu.Unlock()

	if remain <= 0 || done <= 0 || total <= 0 {
		return ""
	}
	// 用曲线里非零采样的均值估速，比瞬时值稳
	sum, n := 0.0, 0
	for i := 0; i < g.speedN; i++ {
		v := g.speedHist[i]
		if v > 0 {
			sum += v
			n++
		}
	}
	if n == 0 {
		return ""
	}
	avg := sum / float64(n)
	if avg <= 1 {
		return ""
	}
	sec := float64(remain) / avg
	if sec < 1 {
		return "马上完成"
	}
	if sec < 60 {
		return fmt.Sprintf("约剩 %d 秒", int(sec+0.5))
	}
	if sec < 3600 {
		return fmt.Sprintf("约剩 %d 分 %d 秒", int(sec)/60, int(sec)%60)
	}
	return fmt.Sprintf("约剩 %d 小时 %d 分", int(sec)/3600, (int(sec)%3600)/60)
}

// currentSpeed 从当前活跃任务里取瞬时速度。
func (g *gui) currentSpeed() (float64, string) {
	g.app.mu.Lock()
	defer g.app.mu.Unlock()

	best := 0.0
	phase := ""
	for _, j := range g.app.jobs {
		if j.State == "sending" || j.State == "walking" {
			if j.Stats.SpeedBps > best {
				best = j.Stats.SpeedBps
				phase = "发送中"
			}
		}
	}
	if lr := g.app.lastRecv; lr != nil {
		if p, ok := lr["phase"].(string); ok {
			if p == "receiving" {
				if st, ok := lr["stats"].(transfer.Stats); ok && st.SpeedBps > best {
					best = st.SpeedBps
					phase = "接收中"
				}
			}
		}
	}
	return best, phase
}

// activeJobID 返回当前正在跑的任务 id（没有则 0）。界面据此把「发送」换成「取消」。
func (g *gui) activeJobID() int64 {
	if g.jobID != 0 {
		return g.jobID
	}
	g.app.mu.Lock()
	defer g.app.mu.Unlock()
	var best int64
	for id, j := range g.app.jobs {
		if (j.State == "sending" || j.State == "walking") && id > best {
			best = id
		}
	}
	return best
}

// ---------- 页面分发 ----------

func (g *gui) drawPage(hdc uintptr) {
	switch g.page {
	case pageSend:
		g.drawSendPage(hdc)
	case pageRecv:
		g.drawRecvPage(hdc)
	case pageHist:
		g.drawHistPage(hdc)
	case pageSettings:
		g.drawSettingsPage(hdc)
	}
	g.drawDropOverlay(hdc)
}

// ---------- 发送页 ----------

var (
	rectDevList   wRECT
	rectSendPanel wRECT
	rectPick      wRECT
	rectPickDir   wRECT
	rectClrPaths  wRECT
	rectSendBtn   wRECT
	rectUSBBtn    wRECT
	rectManualI   wRECT
	rectLanesBox  wRECT
	rectFastTog   wRECT
	rectStrictTog wRECT
)

func (g *gui) drawSendPage(hdc uintptr) {
	area := rectContent
	// 左侧设备列（窄），右侧发送面板（宽）
	listW := int32(320)
	if area.W() < 900 {
		listW = area.W() * 38 / 100
	}
	left := wRECT{area.Left, area.Top, area.Left + listW, area.Bottom}
	right := wRECT{area.Left + listW + sp4, area.Top, area.Right, area.Bottom}

	rectDevList = left
	rectSendPanel = right

	g.drawDeviceList(hdc, left)
	g.drawComposePanel(hdc, right)
}

func (g *gui) drawDeviceList(hdc uintptr, r wRECT) {
	inner := g.card(hdc, r, sp4)
	y := g.sectionTitle(hdc, inner, "附近设备", fmt.Sprintf("%d 台在线", len(g.peers)), cAccent)

	// 刷新按钮
	rb := wRECT{inner.Right - 62, y - 22, inner.Right, y + 2}
	g.button(hdc, "refresh", rb, "刷新", btnQuiet, icoRefresh)

	listR := wRECT{inner.Left, y + 6, inner.Right, inner.Bottom - 104}

	if len(g.peers) == 0 {
		g.emptyState(hdc, listR, icoMonitor, "正在搜索…", "对方打开 YYsend 就会出现")
	} else {
		rowH := int32(52)
		for i := range g.peers {
			pr := wRECT{listR.Left, listR.Top + int32(i)*(rowH+6), listR.Right,
				listR.Top + int32(i)*(rowH+6) + rowH}
			if pr.Bottom > listR.Bottom {
				more := len(g.peers) - i
				g.text(hdc, fmt.Sprintf("还有 %d 台…", more),
					wRECT{listR.Left, pr.Top, listR.Right, pr.Top + 22},
					fsSmall, false, false, cTextFaint, dtCenter|dtSingleLine)
				break
			}
			g.drawPeerCard(hdc, i, pr)
		}
	}

	// 手动地址
	g.text(hdc, "或手动输入地址", wRECT{inner.Left, inner.Bottom - 92, inner.Right, inner.Bottom - 74},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)
	rectManualI = wRECT{inner.Left, inner.Bottom - 70, inner.Right, inner.Bottom - 34}
	g.input(hdc, "manual", rectManualI, "", g.manual, "192.168.1.5:42990")
}

func (g *gui) drawPeerCard(hdc uintptr, i int, r wRECT) {
	p := g.peers[i]
	id := fmt.Sprintf("peer%d", i)
	sel := g.selPeer == i
	hov := g.hover == id

	bg := cSurface2
	border := uint32(0)
	if sel {
		bg = lerpColor(cSurface2, cAccent, 0.13)
		border = cAccent
	} else if hov {
		bg = cSurface3
		border = cStroke
	}
	g.roundFill(hdc, r, radMd, bg, border)

	// 设备图标
	ic := icoMonitor
	if p.typ == "android" {
		ic = icoPhone
	}
	icoBg := cSurface3
	if sel {
		icoBg = lerpColor(cSurface3, cAccent, 0.25)
	}
	g.roundFill(hdc, wRECT{r.Left + 10, r.Top + 11, r.Left + 40, r.Top + 41}, radSm, icoBg, 0)
	g.drawIcon(hdc, ic, r.Left+25, r.Top+26, 9, func() uint32 {
		if sel {
			return cAccent
		}
		return cTextMute
	}())

	nameC := cTextBase
	if sel {
		nameC = cTextHi
	}
	g.text(hdc, p.name, wRECT{r.Left + 50, r.Top + 9, r.Right - 60, r.Top + 27},
		fsBodyLg, sel, false, nameC, dtLeft|dtSingleLine|dtEndEllipsis)
	// 多轨：一台设备有多个 IP 时，把「N 条通道」直接标出来，让用户知道
	// 选中它就能同时走几条链路，不用自己去数 IP。
	addrTxt := p.addr
	if n := len(p.addrs); n > 1 {
		addrTxt = fmt.Sprintf("%s · %d 条通道", p.addr, n)
	}
	g.text(hdc, addrTxt, wRECT{r.Left + 50, r.Top + 26, r.Right - 60, r.Top + 42},
		fsTiny, false, true, cTextFaint, dtLeft|dtSingleLine|dtEndEllipsis)

	// 右侧状态点
	dotC := cSuccess
	if p.busy {
		dotC = cWarning
	}
	g.circle(hdc, r.Right-18, r.Top+18, 4, dotC)

	if sel {
		g.drawIcon(hdc, icoCheck, r.Right-18, r.Top+36, 7, cAccent)
	}
	g.addHit(id, r)
}

func (g *gui) drawComposePanel(hdc uintptr, r wRECT) {
	inner := g.card(hdc, r, sp4)
	y := g.sectionTitle(hdc, inner, "待发送", "", cAccent)

	// 右侧统计
	total, count := walkStats(g.paths)
	statTxt := fmt.Sprintf("%d 项 · %s", count, fmtMB(total))
	g.text(hdc, statTxt, wRECT{inner.Right - 200, y - 22, inner.Right, y + 2},
		fsSmall, false, false, cTextMute, dtRight|dtSingleLine)

	// 文件列表。发送中也给它留一条速度曲线——用户最关心的就是「传久了会不会掉速」。
	optTop := inner.Bottom - 196
	sending := g.activeJobID() != 0
	// 窗口太矮时（拖得很小）就别硬塞曲线了，否则列表高度会变成负数，
	// 后面的滚动计算和行绘制都会出错。
	showChart := sending && optTop-y-10 >= 92+80
	listBottom := optTop - 10
	if showChart {
		listBottom -= 92
	}
	if listBottom < y+40 {
		listBottom = y + 40
	}
	listR := wRECT{inner.Left, y + 6, inner.Right, listBottom}
	if len(g.paths) == 0 {
		// 空状态带虚线框
		box := wRECT{listR.Left, listR.Top, listR.Right, listR.Bottom - 40}
		g.roundFill(hdc, box, radLg, lerpColor(cSurface1, cAccent, 0.04), cStroke)
		cx := box.Left + box.W()/2
		cy := box.Top + box.H()/2
		g.drawIcon(hdc, icoArrowDown, cx, cy-38, 20, cAccentDim)
		g.text(hdc, "把文件拖进来", wRECT{box.Left, cy - 12, box.Right, cy + 14},
			fsCard, true, false, cTextBase, dtCenter|dtSingleLine)
		g.text(hdc, "或点下面的按钮选文件 / 文件夹", wRECT{box.Left + 20, cy + 14, box.Right - 20, cy + 34},
			fsSmall, false, false, cTextFaint, dtCenter|dtSingleLine)
	} else {
		rowH := int32(42)
		viewH := listR.H()
		totalH := int32(len(g.paths)) * rowH
		maxScroll := totalH - viewH
		if maxScroll < 0 {
			maxScroll = 0
		}
		if g.pathScroll > maxScroll {
			g.pathScroll = maxScroll
		}

		for i, p := range g.paths {
			ry := listR.Top + int32(i)*rowH - g.pathScroll
			if ry+rowH < listR.Top || ry > listR.Bottom {
				continue
			}
			if ry < listR.Top {
				continue
			}
			rr := wRECT{listR.Left, ry, listR.Right - 12, ry + rowH - 2}
			hov := g.hover == fmt.Sprintf("path%d", i)
			if hov {
				g.roundFill(hdc, rr, radSm, cSurface2, 0)
			}
			base := filepath.Base(p)
			isDir := false
			if fi, err := os.Stat(p); err == nil {
				isDir = fi.IsDir()
			}
			ic := icoDoc
			if isDir {
				ic = icoFolder
			}
			g.drawIcon(hdc, ic, rr.Left+14, rr.Top+rr.H()/2, 8, cTextFaint)
			g.text(hdc, base, wRECT{rr.Left + 30, rr.Top, rr.Right - 40, rr.Bottom},
				fsBody, false, false, cTextBase, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
			// 删除按钮
			delR := wRECT{rr.Right - 26, rr.Top + 9, rr.Right - 6, rr.Top + 29}
			if g.hover == fmt.Sprintf("delpath%d", i) {
				g.roundFill(hdc, delR, radSm, lerpColor(cSurface2, cDanger, 0.25), 0)
			}
			g.drawIcon(hdc, icoClose, rr.Right-16, rr.Top+rr.H()/2, 7, cTextFaint)
			g.addHit(fmt.Sprintf("delpath%d", i), delR)
			g.addHit(fmt.Sprintf("path%d", i), rr)
		}
		g.scrollBar(hdc, wRECT{listR.Right - 6, listR.Top, listR.Right - 2, listR.Bottom},
			totalH, viewH, g.pathScroll)
	}

	// 发送中的速度曲线（只在真在传、且窗口够高时出现）
	if showChart {
		chartR := wRECT{inner.Left, listR.Bottom + 6, inner.Right, optTop - 12}
		ci := g.card(hdc, chartR, sp2)
		g.drawSpeedChart(hdc, wRECT{ci.Left, ci.Top, ci.Right, ci.Bottom})
	}

	// 选项区
	g.horizontalRule(hdc, inner.Left, inner.Right, optTop-10, cHairline)

	// 通道数
	lr := wRECT{inner.Left, optTop + 4, inner.Left + 250, optTop + 32}
	g.text(hdc, "并行通道", wRECT{lr.Left, optTop, lr.Right, optTop + 20},
		fsSmall, false, false, cTextMute, dtLeft|dtSingleLine)
	stepBox := wRECT{lr.Left, optTop + 20, lr.Left + 108, optTop + 48}
	g.roundFill(hdc, stepBox, radSm, cSurface2, cStroke)
	mb := wRECT{stepBox.Left, stepBox.Top, stepBox.Left + 30, stepBox.Bottom}
	pb := wRECT{stepBox.Right - 30, stepBox.Top, stepBox.Right, stepBox.Bottom}
	g.text(hdc, "−", mb, fsBody, true, false,
		boolColor(g.hover == "lanesMinus", cTextHi, cTextMute), dtCenter|dtVCenter|dtSingleLine)
	g.text(hdc, fmt.Sprintf("%d", g.lanes), wRECT{stepBox.Left + 30, stepBox.Top, stepBox.Right - 30, stepBox.Bottom},
		fsBody, true, true, cAccent, dtCenter|dtVCenter|dtSingleLine)
	g.text(hdc, "+", pb, fsBody, true, false,
		boolColor(g.hover == "lanesPlus", cTextHi, cTextMute), dtCenter|dtVCenter|dtSingleLine)
	g.addHit("lanesMinus", mb)
	g.addHit("lanesPlus", pb)
	g.text(hdc, "8 最优", wRECT{lr.Left + 116, optTop + 22, lr.Right, optTop + 46},
		fsTiny, false, false, cTextFaint, dtLeft|dtVCenter|dtSingleLine)

	// 开关
	togR := wRECT{inner.Right - 300, optTop + 2, inner.Right, optTop + 50}
	g.toggle(hdc, "fast", togR, "极速模式", "不保留时间戳，快约 30%", g.fast)
	togR2 := wRECT{inner.Right - 300, optTop + 52, inner.Right, optTop + 100}
	g.toggle(hdc, "strict", togR2, "严格校验", "整文件 xxHash64，稍慢", g.strict)

	// 底部动作
	btnY := inner.Bottom - 46
	rectSendBtn = wRECT{inner.Right - 180, btnY, inner.Right, btnY + 38}
	rectUSBBtn = wRECT{inner.Right - 180 - 158, btnY, inner.Right - 180 - 12, btnY + 38}
	// 左侧三个小按钮的右边界。窗口窄时右边两个按钮会往左顶，必须给它让位，
	// 否则「清空」会和「USB 通道」叠在一起（1600 宽以内必现）。
	leftBtnRight := inner.Left + 286
	if rectUSBBtn.Left < leftBtnRight+12 {
		// 空间不够：把 USB 按钮收窄，仍保证不压左侧按钮
		rectUSBBtn = wRECT{leftBtnRight + 12, btnY, rectUSBBtn.Right, btnY + 38}
		if rectUSBBtn.Right > rectSendBtn.Left-8 {
			// 还是挤：直接把 USB 按钮藏掉，USB 也能从「发送」旁的菜单用，
			// 但至少主按钮完整可用。
			rectUSBBtn = wRECT{0, 0, 0, 0}
		}
	}
	// 有任务正在跑时，主按钮变成「取消」——否则用户只能等它传完，没法中途叫停。
	if g.activeJobID() != 0 {
		g.button(hdc, "cancel", rectSendBtn, "取 消", btnDanger, icoClose)
		// 提示放在按钮行上方靠右。原先放在 USB 按钮左侧，USB 按钮被让位后
		// 正好压在「清空」上，所以改到开关区下面的空白带里。
		hint := "正在发送，点取消可随时中断（已传部分会保留，下次续传）"
		if eta := g.etaText(); eta != "" {
			hint = eta + " · " + hint
		}
		g.text(hdc, hint,
			wRECT{inner.Left, btnY - 26, inner.Right, btnY - 6},
			fsTiny, false, false, cTextFaint, dtRight|dtSingleLine)
	} else {
		g.button(hdc, "send", rectSendBtn, "发 送", btnPrimary, icoArrowUp)
		if rectUSBBtn.Right > rectUSBBtn.Left {
			g.button(hdc, "usb", rectUSBBtn, "USB 通道", btnGhost, icoBolt)
		}
	}

	// 左侧小按钮
	rectPick = wRECT{inner.Left, btnY, inner.Left + 96, btnY + 38}
	rectPickDir = wRECT{inner.Left + 104, btnY, inner.Left + 204, btnY + 38}
	rectClrPaths = wRECT{inner.Left + 212, btnY, inner.Left + 286, btnY + 38}
	g.button(hdc, "pick", rectPick, "选文件", btnGhost, icoDoc)
	g.button(hdc, "pickdir", rectPickDir, "选文件夹", btnGhost, icoFolder)
	g.button(hdc, "clr", rectClrPaths, "清空", btnQuiet, icoClose)
}

// walkStats 快速统计条目数与总大小（目录递归算，但缓存在调用方）。
func walkStats(paths []string) (int64, int) {
	var total int64
	count := 0
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !fi.IsDir() {
			total += fi.Size()
			count++
			continue
		}
		_ = filepath.Walk(p, func(_ string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			total += info.Size()
			count++
			return nil
		})
	}
	return total, count
}

func boolColor(cond bool, t, f uint32) uint32 {
	if cond {
		return t
	}
	return f
}

// ---------- 接收页 ----------

var (
	rectRecvOpen wRECT
	rectRecvChg  wRECT
	rectRecvClr  wRECT
	rectRecvList wRECT
)

// drawSpeedChart 画最近 60 拍的速度曲线。
//
// 用户最初的痛点是「传久了会掉速」，所以这条曲线是有意义的：
// 平直 = 稳定，往下掉 = 掉速。峰值标出来，再画一条平均线做参照。
func (g *gui) drawSpeedChart(hdc uintptr, r wRECT) {
	if g.speedN < 2 || r.W() < 40 || r.H() < 40 {
		return
	}
	// 环形缓冲按时间顺序取出来。currentSpeed 给的是 B/s，这里统一换成 MB/s，
	// 否则标签会打出 241172480.0 这种天文数字。
	n := g.speedN
	vals := make([]float64, 0, n)
	for i := 0; i < n; i++ {
		idx := (g.speedPos - n + i + len(g.speedHist)) % len(g.speedHist)
		vals = append(vals, g.speedHist[idx]/1e6)
	}
	peak := 0.0
	sum := 0.0
	cnt := 0
	for _, v := range vals {
		if v > peak {
			peak = v
		}
		if v > 0 {
			sum += v
			cnt++
		}
	}
	if peak <= 0 {
		// 全 0 就别画了，留白比一条贴地线好看
		g.text(hdc, "还没有速度数据", wRECT{r.Left, r.Top, r.Right, r.Bottom},
			fsTiny, false, false, cTextFaint, dtCenter|dtVCenter|dtSingleLine)
		return
	}
	avg := 0.0
	if cnt > 0 {
		avg = sum / float64(cnt)
	}

	// 顶部留 18px 给标签，曲线本体往下让开
	plot := wRECT{r.Left, r.Top + 18, r.Right, r.Bottom}

	// 网格：3 条水平虚线
	for i := 0; i <= 2; i++ {
		gy := plot.Top + plot.H()*int32(i)/2
		g.line(hdc, plot.Left, gy, plot.Right, gy, cHairline)
	}

	stepX := float64(plot.W()) / float64(n-1)
	toY := func(v float64) int32 {
		// 留 8% 顶部余量，免得峰值顶到边框
		f := v / (peak * 1.08)
		if f > 1 {
			f = 1
		}
		return plot.Bottom - int32(f*float64(plot.H()))
	}

	line := make([]wPOINT, 0, n)
	for i, v := range vals {
		line = append(line, wPOINT{X: plot.Left + int32(float64(i)*stepX), Y: toY(v)})
	}
	// 曲线下的面积：多边形的首尾要落到基线上
	area := make([]wPOINT, 0, n+2)
	area = append(area, wPOINT{X: line[0].X, Y: plot.Bottom})
	area = append(area, line...)
	area = append(area, wPOINT{X: line[len(line)-1].X, Y: plot.Bottom})
	g.fillPoly(hdc, area, lerpColor(cSurface1, cAccent, 0.16))
	g.polyline(hdc, line, cAccent, 2)

	// 平均线
	ay := toY(avg)
	g.line(hdc, plot.Left, ay, plot.Right, ay, lerpColor(cAccent, cSurface1, 0.45))

	// 峰值与平均值标注（在顶部预留的那一行里）
	g.text(hdc, fmt.Sprintf("峰值 %.1f", peak), wRECT{r.Left, r.Top, r.Left + 120, r.Top + 16},
		fsTiny, false, true, cAccent, dtLeft|dtSingleLine)
	g.text(hdc, fmt.Sprintf("均 %.1f MB/s", avg), wRECT{r.Right - 130, r.Top, r.Right, r.Top + 16},
		fsTiny, false, false, cTextFaint, dtRight|dtSingleLine)
}

// drawRecvPage 接收页：状态卡 + 速度曲线 + 接收目录内容。
func (g *gui) drawRecvPage(hdc uintptr) {
	area := rectContent

	// 顶部指标条
	statH := int32(96)
	statR := wRECT{area.Left, area.Top, area.Right, area.Top + statH}
	inner := g.card(hdc, statR, sp4)

	g.app.mu.Lock()
	dir := g.app.cfg.ReceiveDir
	busy := g.app.recvBusy.Load()
	recvErr := g.app.recvStartErr
	lr := g.app.lastRecv
	g.app.mu.Unlock()

	// 三段：本次接收 / 速度 / 目录
	colW := inner.W() / 3

	var recvName, recvStat string
	recvBytes := int64(0)
	if lr != nil {
		if rn, ok := lr["rootName"].(string); ok {
			recvName = rn
		}
		if b, ok := lr["bytes"].(int64); ok {
			recvBytes = b
		}
		if p, ok := lr["phase"].(string); ok && p == "receiving" {
			if st, ok := lr["stats"].(transfer.Stats); ok {
				recvBytes = st.SentBytes
				recvStat = fmt.Sprintf("%d / %d 文件", st.DoneFiles, st.TotalFiles)
			}
		} else if p, ok := lr["phase"].(string); ok && p == "canceled" {
			recvName = "传输已中断"
			if st, ok := lr["stats"].(transfer.Stats); ok {
				recvBytes = st.SentBytes
			}
			if recvBytes > 0 {
				recvStat = "对方取消/断线，已收 " + fmtMB(recvBytes) + "（可续传）"
			} else {
				recvStat = "对方取消/断线，未收到数据"
			}
		}
	}
	if recvName == "" {
		recvName = "等待接收"
	}
	if recvStat == "" {
		if recvBytes > 0 {
			recvStat = fmtMB(recvBytes)
		} else {
			recvStat = "还没有收到文件"
		}
	}

	// 一：本次
	c1 := wRECT{inner.Left, inner.Top, inner.Left + colW, inner.Bottom}
	dotC := cSuccess
	if busy {
		dotC = cAccent
	}
	if recvErr != nil {
		dotC = cDanger
	}
	g.circle(hdc, c1.Left+5, c1.Top+11, 4, dotC)
	g.text(hdc, recvName, wRECT{c1.Left + 16, c1.Top + 2, c1.Right - 10, c1.Top + 24},
		fsBodyLg, false, false, cTextHi, dtLeft|dtSingleLine|dtEndEllipsis)
	g.text(hdc, recvStat, wRECT{c1.Left, c1.Top + 26, c1.Right - 10, c1.Top + 44},
		fsSmall, false, false, cTextMute, dtLeft|dtSingleLine|dtEndEllipsis)

	// 二：速度
	c2 := wRECT{inner.Left + colW, inner.Top, inner.Left + colW*2, inner.Bottom}
	g.line(hdc, c2.Left-2, c2.Top+4, c2.Left-2, c2.Bottom-4, cHairline)
	if busy {
		sp, _ := g.currentSpeed()
		g.statBlock(hdc, c2, fmtSpeed(sp), "MB/s", "当前速度", cAccent)
	} else {
		g.text(hdc, "空闲", wRECT{c2.Left, c2.Top, c2.Right, c2.Top + 34},
			fsNum, true, true, cTextMute, dtLeft|dtVCenter|dtSingleLine)
		g.text(hdc, "正在等待对方发送", wRECT{c2.Left, c2.Top + 38, c2.Right, c2.Top + 56},
			fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)
	}

	// 三：目录 + 动作
	c3 := wRECT{inner.Left + colW*2, inner.Top, inner.Right, inner.Bottom}
	g.line(hdc, c3.Left-2, c3.Top+4, c3.Left-2, c3.Bottom-4, cHairline)
	dirLabel := "接收目录"
	if recvErr != nil {
		dirLabel = "⚠ 接收未启动"
	}
	g.text(hdc, dirLabel, wRECT{c3.Left + 12, c3.Top, c3.Right, c3.Top + 18},
		fsTiny, false, false, boolColor(recvErr != nil, cDanger, cTextFaint), dtLeft|dtSingleLine)
	g.text(hdc, dir, wRECT{c3.Left + 12, c3.Top + 18, c3.Right, c3.Top + 40},
		fsSmall, false, true, cTextBase, dtLeft|dtSingleLine|dtEndEllipsis)

	btnY := inner.Bottom - 32
	rectRecvOpen = wRECT{c3.Left + 12, btnY, c3.Left + 110, btnY + 30}
	rectRecvChg = wRECT{c3.Left + 118, btnY, c3.Left + 232, btnY + 30}
	g.button(hdc, "openrecv", rectRecvOpen, "打开", btnGhost, icoFolderOpen)
	g.button(hdc, "chgrecv", rectRecvChg, "更换…", btnGhost, icoGear)

	// 文件列表（上面插一条速度曲线卡）
	chartCard := wRECT{area.Left, statR.Bottom + sp4, area.Right, statR.Bottom + sp4 + 124}
	ci := g.card(hdc, chartCard, sp3)
	g.text(hdc, "速度曲线", wRECT{ci.Left, ci.Top, ci.Left + 100, ci.Top + 16},
		fsTiny, false, true, cTextMute, dtLeft|dtSingleLine)
	chartR := wRECT{ci.Left, ci.Top + 18, ci.Right, ci.Bottom}
	g.drawSpeedChart(hdc, chartR)

	listCard := wRECT{area.Left, chartCard.Bottom + sp4, area.Right, area.Bottom}
	li := g.card(hdc, listCard, sp4)

	total, cnt := int64(0), 0
	for _, f := range g.recvFiles {
		total += f.size
		cnt++
	}
	y := g.sectionTitle(hdc, li, "接收目录内容",
		fmt.Sprintf("%d 项 · %s", cnt, fmtMB(total)), cSuccess)

	rectRecvClr = wRECT{li.Right - 70, y - 24, li.Right, y + 2}
	selN := 0
	for _, v := range g.recvSel {
		if v {
			selN++
		}
	}
	if selN > 0 {
		delR := wRECT{li.Right - 70 - 92, y - 24, li.Right - 78, y + 2}
		g.button(hdc, "recvdel", delR, fmt.Sprintf("删除 %d", selN), btnDanger, icoTrash)
		g.button(hdc, "recvselall", wRECT{li.Right - 70 - 92 - 66, y - 24, li.Right - 70 - 100, y + 2},
			"全选", btnQuiet, icoNone)
	} else {
		g.button(hdc, "recvselall", wRECT{li.Right - 70 - 66, y - 24, li.Right - 78, y + 2},
			"全选", btnQuiet, icoNone)
	}
	g.button(hdc, "recvclr", rectRecvClr, "清空", btnQuiet, icoTrash)

	listR := wRECT{li.Left, y + 6, li.Right, li.Bottom}
	rectRecvList = listR

	if len(g.recvFiles) == 0 {
		if recvErr != nil {
			g.emptyState(hdc, listR, icoClose, "接收没启动起来", firstLine(recvErr.Error()))
		} else {
			g.emptyState(hdc, listR, icoFolder, "接收目录是空的", "别人发给你之后会出现在这里")
		}
		return
	}

	rowH := int32(44)
	viewH := listR.H()
	totalH := int32(len(g.recvFiles)) * rowH
	maxScroll := totalH - viewH
	if maxScroll < 0 {
		maxScroll = 0
	}
	if g.recvScroll > maxScroll {
		g.recvScroll = maxScroll
	}

	for i, f := range g.recvFiles {
		ry := listR.Top + int32(i)*rowH - g.recvScroll
		if ry+rowH < listR.Top || ry > listR.Bottom {
			continue
		}
		rr := wRECT{listR.Left, ry, listR.Right - 12, ry + rowH - 2}
		checked := g.recvSel[f.path]
		if g.hover == fmt.Sprintf("recvrow%d", i) {
			g.roundFill(hdc, rr, radSm, cSurface2, 0)
		}

		// 复选框
		cb := wRECT{rr.Left + 4, rr.Top + (rowH-2-16)/2, rr.Left + 20, rr.Top + (rowH-2-16)/2 + 16}
		if checked {
			g.roundFill(hdc, cb, 4, cAccent, 0)
			g.drawIcon(hdc, icoCheck, cb.Left+8, cb.Top+8, 5, cOnAccent)
		} else {
			g.roundFill(hdc, cb, 4, cSurface2, cStroke)
		}

		// 图标
		ic := icoDoc
		if f.isDir {
			ic = icoFolder
		}
		g.drawIcon(hdc, ic, rr.Left+40, rr.Top+rr.H()/2, 8, cTextFaint)

		nameC := cTextBase
		if f.isDir {
			nameC = cTextHi
		}
		g.text(hdc, f.name, wRECT{rr.Left + 56, rr.Top + 4, rr.Right - 150, rr.Top + 22},
			fsBody, f.isDir, false, nameC, dtLeft|dtSingleLine|dtEndEllipsis)
		sub := fmtMB(f.size)
		if f.isDir {
			sub = fmt.Sprintf("%d 个文件 · %s", f.count, fmtMB(f.size))
		}
		g.text(hdc, sub, wRECT{rr.Left + 56, rr.Top + 20, rr.Right - 150, rr.Top + 38},
			fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine|dtEndEllipsis)

		// 时间
		if f.mtime > 0 {
			t := time.Unix(f.mtime, 0).Format("01-02 15:04")
			g.text(hdc, t, wRECT{rr.Right - 140, rr.Top, rr.Right - 8, rr.Bottom},
				fsTiny, false, true, cTextFaint, dtRight|dtVCenter|dtSingleLine)
		}

		g.addHit(fmt.Sprintf("recvrow%d", i), rr)
		g.addHit(fmt.Sprintf("recvcb%d", i), cb)
	}
	g.scrollBar(hdc, wRECT{listR.Right - 6, listR.Top, listR.Right - 2, listR.Bottom},
		totalH, viewH, g.recvScroll)
}

// reloadRecvFiles 扫接收目录。
func (g *gui) reloadRecvFiles() {
	g.app.mu.Lock()
	dir := g.app.cfg.ReceiveDir
	g.app.mu.Unlock()

	ents, err := os.ReadDir(dir)
	if err != nil {
		g.recvFiles = nil
		return
	}
	out := make([]recvItem, 0, len(ents))
	for _, e := range ents {
		full := filepath.Join(dir, e.Name())
		it := recvItem{name: e.Name(), path: full}
		if fi, err := e.Info(); err == nil {
			it.mtime = fi.ModTime().Unix()
			it.isDir = fi.IsDir()
			if !it.isDir {
				it.size = fi.Size()
			}
		}
		if it.isDir {
			it.size, it.count = dirStats(full)
		}
		out = append(out, it)
	}
	// 目录在前，再按修改时间倒序
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].isDir != out[j].isDir {
			return out[i].isDir
		}
		return out[i].mtime > out[j].mtime
	})
	g.recvFiles = out

	// 清掉已经不存在的选中项
	if len(g.recvSel) > 0 {
		alive := make(map[string]bool, len(out))
		for _, f := range out {
			alive[f.path] = true
		}
		for k := range g.recvSel {
			if !alive[k] {
				delete(g.recvSel, k)
			}
		}
	}
}

func dirStats(dir string) (int64, int) {
	var total int64
	n := 0
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		total += info.Size()
		n++
		return nil
	})
	return total, n
}

// ---------- 历史页 ----------

var (
	rectHistSearch wRECT
	rectHistSeg    wRECT
	rectHistList   wRECT
)

func (g *gui) drawHistPage(hdc uintptr) {
	area := rectContent

	// 工具条
	barH := int32(48)
	searchR := wRECT{area.Left, area.Top, area.Left + 340, area.Top + barH}
	rectHistSearch = searchR
	g.input(hdc, "histSearch", searchR, "", g.histSearch, "搜索文件名 / 设备")

	segR := wRECT{area.Left + 352, area.Top + 4, area.Left + 352 + 240, area.Top + 40}
	rectHistSeg = segR
	g.segmented(hdc, "hseg", segR, []string{"全部", "发送", "接收"}, &g.histFilter)

	// 清空
	clrR := wRECT{area.Right - 80, area.Top + 4, area.Right, area.Top + 40}
	g.button(hdc, "histclr", clrR, "清空", btnQuiet, icoTrash)

	// 列表
	listCard := wRECT{area.Left, area.Top + barH + sp3, area.Right, area.Bottom}
	li := g.card(hdc, listCard, sp4)

	var all []HistEntry
	if g.app.hist != nil {
		all = g.app.hist.List()
	}

	// 筛选
	filtered := make([]HistEntry, 0, len(all))
	q := strings.ToLower(strings.TrimSpace(g.histSearch))
	for _, e := range all {
		if g.histFilter == 1 && e.Kind != HistSend {
			continue
		}
		if g.histFilter == 2 && e.Kind != HistRecv {
			continue
		}
		if q != "" {
			hay := strings.ToLower(e.RootName + " " + e.Peer + " " + e.Addr)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, e)
	}

	y := g.sectionTitle(hdc, li, "记录",
		fmt.Sprintf("%d / %d 条", len(filtered), len(all)), cTextMute)

	listR := wRECT{li.Left, y + 6, li.Right, li.Bottom}
	rectHistList = listR

	if len(filtered) == 0 {
		if len(all) == 0 {
			g.emptyState(hdc, listR, icoClock, "还没有传输记录", "发送或接收一次就会记在这里")
		} else {
			g.emptyState(hdc, listR, icoClock, "没有符合条件的记录", "换个关键词或筛选试试")
		}
		return
	}

	rowH := int32(54)
	for i, e := range filtered {
		ry := listR.Top + int32(i)*rowH
		if ry > listR.Bottom {
			g.text(hdc, fmt.Sprintf("还有 %d 条…", len(filtered)-i),
				wRECT{listR.Left, listR.Bottom - 20, listR.Right, listR.Bottom},
				fsSmall, false, false, cTextFaint, dtCenter|dtSingleLine)
			break
		}
		rr := wRECT{listR.Left, ry, listR.Right, ry + rowH - 4}
		hov := g.hover == fmt.Sprintf("histrow%d", i)
		if hov {
			g.roundFill(hdc, rr, radSm, cSurface2, 0)
		}

		// 方向标记
		dirC := cAccent
		ic := icoArrowUp
		if e.Kind == HistRecv {
			dirC = cSuccess
			ic = icoArrowDown
		}
		badgeBox := wRECT{rr.Left + 4, rr.Top + (rowH-4-28)/2, rr.Left + 32, rr.Top + (rowH-4-28)/2 + 28}
		g.roundFill(hdc, badgeBox, radSm, lerpColor(cSurface2, dirC, 0.18), 0)
		g.drawIcon(hdc, ic, badgeBox.Left+14, badgeBox.Top+14, 7, dirC)

		name := e.RootName
		if name == "" {
			name = "(未知)"
		}
		if !e.OK {
			name = "✕ " + name
		}
		g.text(hdc, name, wRECT{rr.Left + 44, rr.Top + 6, rr.Right - 220, rr.Top + 26},
			fsBody, true, false, boolColor(e.OK, cTextHi, cDanger), dtLeft|dtSingleLine|dtEndEllipsis)

		sub := fmt.Sprintf("%s · %s · %d 个文件", e.Peer, fmtMB(e.Bytes), e.Files)
		if e.Peer == "" {
			sub = fmt.Sprintf("%s · %d 个文件", fmtMB(e.Bytes), e.Files)
		}
		g.text(hdc, sub, wRECT{rr.Left + 44, rr.Top + 26, rr.Right - 220, rr.Top + 44},
			fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine|dtEndEllipsis)

		// 速度
		if e.OK && e.AvgMBps > 0 {
			g.text(hdc, fmt.Sprintf("%.1f", e.AvgMBps),
				wRECT{rr.Right - 200, rr.Top + 8, rr.Right - 130, rr.Top + 30},
				fsBody, true, true, dirC, dtRight|dtSingleLine)
			g.text(hdc, "MB/s", wRECT{rr.Right - 128, rr.Top + 12, rr.Right - 96, rr.Top + 30},
				fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)
		}

		// 时间
		if e.At > 0 {
			g.text(hdc, time.UnixMilli(e.At).Format("01-02 15:04"),
				wRECT{rr.Right - 92, rr.Top, rr.Right - 4, rr.Bottom},
				fsTiny, false, true, cTextFaint, dtRight|dtVCenter|dtSingleLine)
		}
		g.addHit(fmt.Sprintf("histrow%d", i), rr)
	}
}

// ---------- 设置页 ----------

var (
	rectNameI     wRECT
	rectNameSave  wRECT
	rectSetOpen   wRECT
	rectSetChg    wRECT
	rectSetLanes  wRECT
	rectSetFast   wRECT
	rectSetStrict wRECT
)

func (g *gui) drawSettingsPage(hdc uintptr) {
	area := rectContent
	half := (area.W() - sp4) / 2
	leftR := wRECT{area.Left, area.Top, area.Left + half, area.Top + 210}
	rightR := wRECT{area.Left + half + sp4, area.Top, area.Right, area.Top + 210}
	botR := wRECT{area.Left, area.Top + 210 + sp4, area.Right, area.Bottom}

	// 左：设备
	li := g.card(hdc, leftR, sp4)
	y := g.sectionTitle(hdc, li, "本机", "", cAccent)
	g.text(hdc, "这个名字会显示在对方的设备列表里", wRECT{li.Left + 9, y, li.Right, y + 20},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)

	rectNameI = wRECT{li.Left, y + 26, li.Right - 76, y + 66}
	g.input(hdc, "devName", rectNameI, "", g.devNameEdit, "设备名称")
	rectNameSave = wRECT{li.Right - 66, y + 26, li.Right, y + 66}
	g.button(hdc, "namesave", rectNameSave, "保存", btnGhost, icoCheck)

	// 本机 IP
	ips := localIPv4s()
	ipTxt := "未连接网络"
	if len(ips) > 0 {
		ipTxt = strings.Join(ips, "   ")
	}
	g.text(hdc, "本机地址", wRECT{li.Left, li.Bottom - 44, li.Right, li.Bottom - 26},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)
	g.text(hdc, ipTxt, wRECT{li.Left, li.Bottom - 28, li.Right, li.Bottom - 6},
		fsSmall, false, true, cTextBase, dtLeft|dtSingleLine|dtEndEllipsis)

	// 右：接收目录
	ri := g.card(hdc, rightR, sp4)
	y2 := g.sectionTitle(hdc, ri, "接收目录", "", cSuccess)

	g.app.mu.Lock()
	dir := g.app.cfg.ReceiveDir
	recvErr := g.app.recvStartErr
	g.app.mu.Unlock()

	g.text(hdc, dir, wRECT{ri.Left + 9, y2 + 4, ri.Right, y2 + 44},
		fsSmall, false, true, cTextBase, dtLeft|dtWordBreak|dtEndEllipsis)

	if recvErr != nil {
		g.text(hdc, "⚠ "+firstLine(recvErr.Error()), wRECT{ri.Left + 9, y2 + 44, ri.Right, y2 + 64},
			fsTiny, false, false, cDanger, dtLeft|dtSingleLine|dtEndEllipsis)
	} else {
		g.text(hdc, "收到的文件都存在这里", wRECT{ri.Left + 9, y2 + 44, ri.Right, y2 + 64},
			fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)
	}

	btnY := ri.Bottom - 42
	rectSetOpen = wRECT{ri.Left, btnY, ri.Left + 96, btnY + 32}
	rectSetChg = wRECT{ri.Left + 104, btnY, ri.Left + 224, btnY + 32}
	g.button(hdc, "setopen", rectSetOpen, "打开", btnGhost, icoFolderOpen)
	g.button(hdc, "setchg", rectSetChg, "更换…", btnGhost, icoGear)

	// 下部：传输参数
	bi := g.card(hdc, botR, sp4)
	y3 := g.sectionTitle(hdc, bi, "传输参数", "", cAccent)

	rectSetFast = wRECT{bi.Left, y3 + 6, bi.Right, y3 + 58}
	g.toggle(hdc, "fast2", rectSetFast, "极速模式",
		"不保留时间戳，并跳过逐块 CRC 校验。实测接收端 CPU 从 104% 降到 39%，双轨 198→216 MB/s。", g.fast)

	rectSetStrict = wRECT{bi.Left, y3 + 62, bi.Right, y3 + 114}
	g.toggle(hdc, "strict2", rectSetStrict, "严格校验",
		"整文件 xxHash64 比对。能发现磁盘层面的静默损坏，但大文件要读完一遍，会慢一些。", g.strict)

	// 通道数
	laneR := wRECT{bi.Left, y3 + 122, bi.Right, y3 + 176}
	g.text(hdc, "并行通道数", wRECT{laneR.Left + sp2, laneR.Top + 4, laneR.Right, laneR.Top + 24},
		fsBody, false, false, cTextBase, dtLeft|dtSingleLine)
	g.text(hdc, "8 条最快；16 条反而更慢（实测），1 条最省电",
		wRECT{laneR.Left + sp2, laneR.Top + 24, laneR.Right, laneR.Top + 42},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)

	strpR := wRECT{laneR.Right - 140, laneR.Top + 4, laneR.Right, laneR.Top + 40}
	g.roundFill(hdc, strpR, radSm, cSurface2, cStroke)
	mb := wRECT{strpR.Left, strpR.Top, strpR.Left + 34, strpR.Bottom}
	pb := wRECT{strpR.Right - 34, strpR.Top, strpR.Right, strpR.Bottom}
	g.text(hdc, "−", mb, fsBody, true, false,
		boolColor(g.hover == "setLanesMinus", cTextHi, cTextMute), dtCenter|dtVCenter|dtSingleLine)
	g.text(hdc, fmt.Sprintf("%d", g.lanes),
		wRECT{strpR.Left + 34, strpR.Top, strpR.Right - 34, strpR.Bottom},
		fsBody, true, true, cAccent, dtCenter|dtVCenter|dtSingleLine)
	g.text(hdc, "+", pb, fsBody, true, false,
		boolColor(g.hover == "setLanesPlus", cTextHi, cTextMute), dtCenter|dtVCenter|dtSingleLine)
	g.addHit("setLanesMinus", mb)
	g.addHit("setLanesPlus", pb)

	// 主题：五个色块，点一下立即换，不用重启。
	thR := wRECT{bi.Left, y3 + 186, bi.Right, y3 + 246}
	g.text(hdc, "界面主题", wRECT{thR.Left + sp2, thR.Top, thR.Right, thR.Top + 20},
		fsBody, false, false, cTextBase, dtLeft|dtSingleLine)
	g.text(hdc, "只影响颜色，点一下立即生效",
		wRECT{thR.Left + sp2, thR.Top + 20, thR.Right, thR.Top + 38},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)

	swW := int32(52)
	swGap := int32(10)
	sx := thR.Left + sp2
	sy := thR.Top + 44
	for i, t := range themes {
		swR := wRECT{sx, sy, sx + swW, sy + 34}
		g.addHit("theme:"+t.ID, swR)
		// 选中态：底色用该主题的强调色，未选中的用中性面
		on := activeThemeID == t.ID
		bg := cSurface2
		fg := cTextMute
		if on {
			bg = t.Accent
			fg = t.OnAccent
		}
		hov := g.hover == "theme:"+t.ID
		if hov && !on {
			bg = cSurface3
			fg = cTextBase
		}
		g.roundFill(hdc, swR, radSm, bg, boolColor(on, t.Accent, cStroke))
		g.text(hdc, t.Name, swR, fsTiny, on, false, fg, dtCenter|dtVCenter|dtSingleLine)
		// 色块下方点一个小圆点示意该主题的强调色
		g.circle(hdc, swR.Left+swW/2, swR.Bottom+7, 3, t.Accent)
		sx += swW + swGap
		_ = i
	}

	// 界面缩放：窗口越大字自动越大，这里再给一个手动加码的档位。
	// 起始位置要躲开上面主题色块下方那排小圆点（约 y3+271），留够 12px 呼吸。
	scR := wRECT{bi.Left, y3 + 288, bi.Right, y3 + 342}
	g.text(hdc, "界面缩放", wRECT{scR.Left + sp2, scR.Top + 4, scR.Right, scR.Top + 24},
		fsBody, false, false, cTextBase, dtLeft|dtSingleLine)
	scHint := "跟随窗口自动放大，全屏时字也跟着变大"
	if g.userScale != 1 {
		scHint = fmt.Sprintf("在自动基础上再放大 %d%%", int32(g.userScale*100))
	}
	g.text(hdc, scHint, wRECT{scR.Left + sp2, scR.Top + 24, scR.Right, scR.Top + 42},
		fsTiny, false, false, cTextFaint, dtLeft|dtSingleLine)

	scStrip := wRECT{scR.Right - 260, scR.Top + 4, scR.Right, scR.Top + 40}
	g.roundFill(hdc, scStrip, radSm, cSurface2, cStroke)
	smb := wRECT{scStrip.Left, scStrip.Top, scStrip.Left + 34, scStrip.Bottom}
	spb := wRECT{scStrip.Right - 34, scStrip.Top, scStrip.Right, scStrip.Bottom}
	g.text(hdc, "−", smb, fsBody, true, false,
		boolColor(g.hover == "scaleMinus", cTextHi, cTextMute), dtCenter|dtVCenter|dtSingleLine)
	if g.userScale == 1 {
		g.text(hdc, "自动", wRECT{scStrip.Left + 34, scStrip.Top, scStrip.Right - 34, scStrip.Bottom},
			fsBody, true, false, cAccent, dtCenter|dtVCenter|dtSingleLine)
	} else {
		g.text(hdc, fmt.Sprintf("%d%%", int32(g.userScale*100)),
			wRECT{scStrip.Left + 34, scStrip.Top, scStrip.Right - 34, scStrip.Bottom},
			fsBody, true, true, cAccent, dtCenter|dtVCenter|dtSingleLine)
	}
	g.text(hdc, "+", spb, fsBody, true, false,
		boolColor(g.hover == "scalePlus", cTextHi, cTextMute), dtCenter|dtVCenter|dtSingleLine)
	g.addHit("scaleMinus", smb)
	g.addHit("scalePlus", spb)
}

// ---------- Toast ----------

// stepUIScale 调整手动缩放档位，10% 一档，100% 表示跟随窗口自动。
//
// 改完之后字体缓存必须整个扔掉：缓存是按旧像素高度建的 GDI 字体对象，
// 留着的话字还是原来大小，只有框变大了。
func (g *gui) stepUIScale(delta int) {
	v := int(g.userScale*100+0.5) + delta
	if v < 90 {
		v = 90
	}
	if v > 200 {
		v = 200
	}
	g.userScale = float64(v) / 100
	if v == 100 {
		g.userScale = 1
	}
	// 字体和渐变带都按旧的物理尺寸算过，全部重建
	for _, f := range g.fonts {
		pDeleteObject.Call(f)
	}
	g.fonts = map[string]uintptr{}
	g.clearBrushCache()
	g.updateScale()
	g.invalidate()
	g.app.mu.Lock()
	g.app.cfg.UIScale = v
	g.app.mu.Unlock()
	_ = g.app.saveConfig()
	if v == 100 {
		g.flash("界面缩放：跟随窗口自动", true)
	} else {
		g.flash(fmt.Sprintf("界面缩放：%d%%", v), true)
	}
}

func (g *gui) flash(msg string, ok bool) {
	g.msg = msg
	g.msgOK = ok
	g.msgAt = time.Now().UnixMilli()
}

// drawToast 在底部中间弹一条短提示，3.5 秒后自动消失。
func (g *gui) drawToast(hdc uintptr) {
	if g.msg == "" {
		return
	}
	if time.Now().UnixMilli()-g.msgAt > 3500 {
		g.msg = ""
		return
	}
	tw := g.textWidth(g.msg, fsBody, false, false) + 56
	if tw > g.lw-80 {
		tw = g.lw - 80
	}
	th := int32(40)
	r := wRECT{g.lw/2 - tw/2, g.lh - th - 26, g.lw/2 + tw/2, g.lh - 26}

	accent := cSuccess
	ic := icoCheck
	if !g.msgOK {
		accent = cDanger
		ic = icoClose
	}
	g.roundFill(hdc, r, radMd, lerpColor(cSurface3, accent, 0.10), accent)
	g.drawIcon(hdc, ic, r.Left+22, r.Top+th/2, 7, accent)
	g.text(hdc, g.msg, wRECT{r.Left + 38, r.Top, r.Right - 14, r.Bottom},
		fsBody, false, false, cTextHi, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
}

// ---------- 命中分发 ----------

func (g *gui) handleHit(id string, x, y int32) {
	if id == "" {
		g.focus = ""
		return
	}

	// 输入框获得焦点
	switch id {
	case "manual", "histSearch", "devName":
		g.focus = id
		return
	}
	prevFocus := g.focus
	g.focus = ""
	if prevFocus == "devName" {
		g.saveDevName()
	}

	switch {
	case strings.HasPrefix(id, "theme:"):
		tid := strings.TrimPrefix(id, "theme:")
		applyTheme(tid)
		// 画笔/字体缓存里存的是颜色生成的 GDI 对象，换主题必须清掉重来。
		g.clearBrushCache()
		g.app.mu.Lock()
		g.app.cfg.Theme = tid
		g.app.mu.Unlock()
		if err := g.app.saveConfig(); err != nil {
			g.flash("主题已切换，但保存失败："+err.Error(), false)
		} else {
			g.flash("主题已切换："+themes[themeIndex(tid)].Name, true)
		}
		g.invalidate()

	case strings.HasPrefix(id, "nav"):
		var i int
		_, _ = fmt.Sscanf(id, "nav%d", &i)
		if i >= 0 && i < len(navItems) {
			g.page = navItems[i].page
			if g.page == pageRecv {
				g.reloadRecvFiles()
			}
		}

	case strings.HasPrefix(id, "peer"):
		var i int
		_, _ = fmt.Sscanf(id, "peer%d", &i)
		if i >= 0 && i < len(g.peers) {
			g.selPeer = i
		}

	case strings.HasPrefix(id, "delpath"):
		var i int
		_, _ = fmt.Sscanf(id, "delpath%d", &i)
		if i >= 0 && i < len(g.paths) {
			g.paths = append(g.paths[:i], g.paths[i+1:]...)
		}

	case strings.HasPrefix(id, "recvcb"), strings.HasPrefix(id, "recvrow"):
		var i int
		if strings.HasPrefix(id, "recvcb") {
			_, _ = fmt.Sscanf(id, "recvcb%d", &i)
		} else {
			_, _ = fmt.Sscanf(id, "recvrow%d", &i)
		}
		if i >= 0 && i < len(g.recvFiles) {
			p := g.recvFiles[i].path
			g.recvSel[p] = !g.recvSel[p]
			if !g.recvSel[p] {
				delete(g.recvSel, p)
			}
		}

	case strings.HasPrefix(id, "hseg"):
		var i int
		_, _ = fmt.Sscanf(id, "hseg%d", &i)
		g.histFilter = i

	case id == "refresh":
		if g.app.disc != nil {
			g.app.disc.Refresh()
		}
		g.refresh()
		g.flash("已发送发现广播", true)

	case id == "pick":
		if paths, err := pickFiles(); err == nil && len(paths) > 0 {
			g.addPaths(paths)
			g.flash(fmt.Sprintf("已加入 %d 项", len(paths)), true)
		} else if err != nil {
			g.flash("选择失败："+err.Error(), false)
		}

	case id == "pickdir":
		if dir, err := pickDir(); err == nil && dir != "" {
			g.addPaths([]string{dir})
			g.flash("已加入文件夹", true)
		} else if err != nil {
			g.flash("选择失败："+err.Error(), false)
		}

	case id == "clr":
		g.paths = nil
		g.pathScroll = 0

	case id == "lanesMinus", id == "setLanesMinus":
		if g.lanes > 1 {
			g.lanes--
			g.saveLanes()
		}
	case id == "lanesPlus", id == "setLanesPlus":
		if g.lanes < 16 {
			g.lanes++
			g.saveLanes()
		}

	case id == "fast", id == "fast2":
		g.fast = !g.fast
		g.app.mu.Lock()
		g.app.cfg.FastMode = g.fast
		g.app.mu.Unlock()
		_ = g.app.saveConfig()
	case id == "strict", id == "strict2":
		g.strict = !g.strict

	case id == "scaleMinus":
		g.stepUIScale(-10)
	case id == "scalePlus":
		g.stepUIScale(+10)

	case id == "send":
		g.doSend(false)
	case id == "usb":
		g.doSend(true)

	case id == "cancel":
		if jobID := g.activeJobID(); jobID != 0 {
			g.app.mu.Lock()
			j := g.app.jobs[jobID]
			g.app.mu.Unlock()
			if j != nil && j.cancel != nil {
				j.cancel()
				g.jobID = 0
				g.flash("已取消，已传的部分会保留，下次续传", true)
			}
		}

	case id == "openrecv", id == "setopen":
		g.openRecvDir()

	case id == "chgrecv", id == "setchg":
		if dir, err := pickDir(); err == nil && dir != "" {
			if err := g.app.setReceiveDir(dir); err != nil {
				g.flash(err.Error(), false)
			} else {
				g.flash("接收目录已更改", true)
				g.reloadRecvFiles()
			}
		}

	case id == "namesave":
		g.saveDevName()

	case id == "histclr":
		if g.app.hist != nil {
			g.app.hist.Clear()
			g.flash("历史记录已清空", true)
		}

	case id == "recvselall":
		all := len(g.recvSel) == len(g.recvFiles) && len(g.recvFiles) > 0
		g.recvSel = map[string]bool{}
		if !all {
			for _, f := range g.recvFiles {
				g.recvSel[f.path] = true
			}
		}

	case id == "recvdel":
		var targets []string
		for p, v := range g.recvSel {
			if v {
				targets = append(targets, p)
			}
		}
		if len(targets) > 0 {
			fail := 0
			for _, p := range targets {
				if err := os.RemoveAll(p); err != nil {
					fail++
				}
			}
			g.recvSel = map[string]bool{}
			g.reloadRecvFiles()
			if fail > 0 {
				g.flash(fmt.Sprintf("%d 项删除失败", fail), false)
			} else {
				g.flash(fmt.Sprintf("已删除 %d 项", len(targets)), true)
			}
		}

	case id == "recvclr":
		n := len(g.recvFiles)
		if n == 0 {
			return
		}
		total, _ := walkStats(dirPaths(g.recvFiles))
		g.app.mu.Lock()
		dir := g.app.cfg.ReceiveDir
		g.app.mu.Unlock()
		ask := fmt.Sprintf("清空接收目录？\n\n会删掉 %d 项、共 %s，删了就找不回来。\n\n%s",
			n, fmtMB(total), dir)
		if msgBoxYesNo(g.hwnd, ask, "YYsend") {
			fail := 0
			for _, f := range g.recvFiles {
				if err := os.RemoveAll(f.path); err != nil {
					fail++
				}
			}
			g.recvSel = map[string]bool{}
			g.reloadRecvFiles()
			if fail > 0 {
				g.flash(fmt.Sprintf("%d 项删不掉（可能被占用）", fail), false)
			} else {
				g.flash("接收目录已清空", true)
			}
		}
	}
}

func dirPaths(items []recvItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.path
	}
	return out
}

func (g *gui) saveLanes() {
	g.app.mu.Lock()
	g.app.cfg.Lanes = g.lanes
	g.app.mu.Unlock()
	_ = g.app.saveConfig()
}

func (g *gui) saveDevName() {
	name := strings.TrimSpace(g.devNameEdit)
	if name == "" {
		return
	}
	g.app.mu.Lock()
	if name == g.app.cfg.Name {
		g.app.mu.Unlock()
		return
	}
	g.app.cfg.Name = name
	g.app.mu.Unlock()
	if err := g.app.saveConfig(); err != nil {
		g.flash("保存失败："+err.Error(), false)
		return
	}
	g.app.restartDiscovery()
	g.flash("设备名称已改为 "+name, true)
}

// doSend 目前选中的目标与文件发起发送。
//
// 多轨（multi-channel）：目标设备可能有多个可建连地址 —— 手机开双 WLAN 时
// 2.4G 与 5G 各一个 IP，USB 线经 adb forward 再多一个 127.0.0.1:port。以前这里
// 是 USB 与 WiFi 二选一（useUSB 决定走哪条），现在改成把所有可用通道都收集起
// 来一起发：lane 在它们之间轮转，总吞吐约等于各链路之和。
//
// useUSB 保留原语义：true 表示这次一定要走 USB（用户点了「USB 通道」按钮）；
// 此时若也能发现 WiFi 地址，仍然会一并叠加。
func (g *gui) doSend(useUSB bool) {
	if len(g.paths) == 0 {
		g.flash("先选要发送的文件", false)
		return
	}

	var addrs []string
	seen := map[string]bool{}
	add := func(a string) {
		if a == "" || seen[a] {
			return
		}
		seen[a] = true
		addrs = append(addrs, a)
	}

	usbWanted := useUSB
	// 选中了设备：它自己报告的所有 IP 都算通道。
	if g.selPeer >= 0 && g.selPeer < len(g.peers) {
		p := g.peers[g.selPeer]
		list := p.addrs
		if len(list) == 0 {
			list = []string{p.addr}
		}
		for _, a := range list {
			add(a)
		}
	}
	if g.manual != "" {
		m := g.manual
		if !hasPort(m) {
			m += ":42990"
		}
		add(m)
	}
	if len(addrs) == 0 && !usbWanted {
		g.flash("先选一台设备，或填个地址", false)
		return
	}

	// USB 通道：和 WiFi 并存而不是替代。插着线时它往往是三者里最快的一条。
	if usbWanted {
		if _, err := usb.FindADB(); err != nil {
			if len(addrs) == 0 {
				g.flash("找不到 adb，USB 通道需要 adb 在 PATH 里", false)
				return
			}
			g.flash("找不到 adb，这次只走网络通道", true)
		} else {
			br, err := usb.Connect("", 42990)
			if err != nil {
				if len(addrs) == 0 {
					g.flash("USB 连接失败："+err.Error(), false)
					return
				}
				g.flash("USB 连接失败，这次只走网络通道", true)
			} else {
				if g.br != nil {
					g.br.Close()
				}
				g.br = br
				add(br.Addr())
			}
		}
	}

	j, err := g.app.startSendMulti(addrs, g.paths, g.lanes, g.strict, g.fast, g.fast)
	if err != nil {
		g.flash("发送失败："+err.Error(), false)
		if g.br != nil {
			g.br.Close()
			g.br = nil
		}
		return
	}
	g.jobID = j.ID
	if len(addrs) > 1 {
		g.flash(fmt.Sprintf("已开始发送 → %d 条通道同时传", len(addrs)), true)
	} else {
		g.flash("已开始发送 → "+addrs[0], true)
	}
}
