//go:build windows && fishsendgdi

package main

// 原生窗口壳：窗口创建、消息循环、GDI 双缓冲、绘制原语、事件分发。
// 具体页面长什么样在 gui_pages.go，可复用的控件在 gui_widgets.go。

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"fishsend/core/usb"
)

var (
	user32              = syscall.NewLazyDLL("user32.dll")
	gdi32               = syscall.NewLazyDLL("gdi32.dll")
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	pRegisterClassExW   = user32.NewProc("RegisterClassExW")
	pCreateWindowExW    = user32.NewProc("CreateWindowExW")
	pDefWindowProcW     = user32.NewProc("DefWindowProcW")
	pShowWindow         = user32.NewProc("ShowWindow")
	pUpdateWindow       = user32.NewProc("UpdateWindow")
	pGetMessageW        = user32.NewProc("GetMessageW")
	pTranslateMessage   = user32.NewProc("TranslateMessage")
	pDispatchMessageW   = user32.NewProc("DispatchMessageW")
	pPostQuitMessage    = user32.NewProc("PostQuitMessage")
	pDestroyWindow      = user32.NewProc("DestroyWindow")
	pBeginPaint         = user32.NewProc("BeginPaint")
	pEndPaint           = user32.NewProc("EndPaint")
	pInvalidateRect     = user32.NewProc("InvalidateRect")
	pSetTimer           = user32.NewProc("SetTimer")
	pGetClientRect      = user32.NewProc("GetClientRect")
	pFillRect           = user32.NewProc("FillRect")
	pDrawTextW          = user32.NewProc("DrawTextW")
	pSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	pSetCursor          = user32.NewProc("SetCursor")
	pLoadCursorW        = user32.NewProc("LoadCursorW")
	pGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	pSetWindowTextW     = user32.NewProc("SetWindowTextW")
	pMessageBoxW        = user32.NewProc("MessageBoxW")
	pGetKeyState        = user32.NewProc("GetKeyState")
	pSetCapture         = user32.NewProc("SetCapture")
	pReleaseCapture     = user32.NewProc("ReleaseCapture")
	pSetFocusWin        = user32.NewProc("SetFocus")
	pSendMessageW       = user32.NewProc("SendMessageW")
	pPostMessageW       = user32.NewProc("PostMessageW")
	pScreenToClient     = user32.NewProc("ScreenToClient")
	pGetCursorPos       = user32.NewProc("GetCursorPos")
	pDragAcceptFiles    = shell32.NewProc("DragAcceptFiles")
	pDragQueryFileW     = shell32.NewProc("DragQueryFileW")
	pDragFinish         = shell32.NewProc("DragFinish")
	pDragQueryPoint     = shell32.NewProc("DragQueryPoint")

	pCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	pPolyline            = gdi32.NewProc("Polyline")
	pPolygon             = gdi32.NewProc("Polygon")
	pCreatePen           = gdi32.NewProc("CreatePen")
	pSelectObject        = gdi32.NewProc("SelectObject")
	pDeleteObject        = gdi32.NewProc("DeleteObject")
	pRoundRect           = gdi32.NewProc("RoundRect")
	pRectangle           = gdi32.NewProc("Rectangle")
	pSetBkMode           = gdi32.NewProc("SetBkMode")
	pSetTextColor        = gdi32.NewProc("SetTextColor")
	pCreateFontW         = gdi32.NewProc("CreateFontW")
	pCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBmp = gdi32.NewProc("CreateCompatibleBitmap")
	pBitBlt              = gdi32.NewProc("BitBlt")
	pDeleteDC            = gdi32.NewProc("DeleteDC")
	pEllipse             = gdi32.NewProc("Ellipse")
	pMoveToEx            = gdi32.NewProc("MoveToEx")
	pLineTo              = gdi32.NewProc("LineTo")
	pGetStockObject      = gdi32.NewProc("GetStockObject")
	pArc                 = gdi32.NewProc("Arc")
	pSetArcDirection     = gdi32.NewProc("SetArcDirection")
	pSetBkColor          = gdi32.NewProc("SetBkColor")
	pGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")

	dwmapi                 = syscall.NewLazyDLL("dwmapi.dll")
	pDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

// applyDarkTitleBar 让系统标题栏变深色，跟深海配色统一。
// Win10 1809 起用 20(DWMWA_USE_IMMERSIVE_DARK_MODE)，更早的版本用 19。
func applyDarkTitleBar(hwnd uintptr) {
	on := int32(1)
	for _, attr := range []uintptr{20, 19} {
		r, _, _ := pDwmSetWindowAttribute.Call(hwnd, attr,
			uintptr(unsafe.Pointer(&on)), unsafe.Sizeof(on))
		if r == 0 {
			break
		}
	}
}

type wRECT struct{ Left, Top, Right, Bottom int32 }

func (r wRECT) Pt(x, y int32) bool {
	return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom
}
func (r wRECT) W() int32 { return r.Right - r.Left }
func (r wRECT) H() int32 { return r.Bottom - r.Top }

// inset 收缩矩形，写布局时比手算四个边清楚。
func (r wRECT) inset(n int32) wRECT {
	return wRECT{r.Left + n, r.Top + n, r.Right - n, r.Bottom - n}
}

// cutTop 从顶部切掉 h 像素并返回那条，r 本身被推进（写纵向布局用）。
func (r *wRECT) cutTop(h int32) wRECT {
	out := wRECT{r.Left, r.Top, r.Right, r.Top + h}
	r.Top += h
	return out
}

// cutLeft 从左侧切掉 w 像素。
func (r *wRECT) cutLeft(w int32) wRECT {
	out := wRECT{r.Left, r.Top, r.Left + w, r.Bottom}
	r.Left += w
	return out
}

func (r *wRECT) cutRight(w int32) wRECT {
	out := wRECT{r.Right - w, r.Top, r.Right, r.Bottom}
	r.Right -= w
	return out
}

type wPOINT struct{ X, Y int32 }

type wMSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      wPOINT
}

type wPAINTSTRUCT struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     wRECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type wWNDCLASSEX struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

// GDI 颜色是 0x00BBGGRR。
func rgb(r, g, b uint32) uint32 { return r | g<<8 | b<<16 }

// 系统级常量
const (
	wsOverlappedWindow = 0x00CF0000
	csHRedraw          = 0x0002
	csVRedraw          = 0x0001
	swShow             = 5
	wmDestroy          = 0x0002
	wmPaint            = 0x000F
	wmClose            = 0x0010
	wmEraseBkgnd       = 0x0014
	wmSize             = 0x0005
	wmTimer            = 0x0113
	wmMouseMove        = 0x0200
	wmLButtonDown      = 0x0201
	wmLButtonUp        = 0x0202
	wmChar             = 0x0102
	wmKeyDown          = 0x0100
	wmGetMinMaxInfo    = 0x0024
	wmMouseWheel       = 0x020A
	wmLButtonDblClk    = 0x0203
	wmDropFiles        = 0x0233
	wmSetCursor        = 0x0020
	vkBack             = 0x08
	vkReturn           = 0x0D
	vkTab              = 0x09
	vkEscape           = 0x1B
	vkControl          = 0x11
	vkO                = 0x4F
	vkV                = 0x56
	idcArrow           = 32512
	idcHand            = 32649
	dtLeft             = 0x0000
	dtCenter           = 0x0001
	dtRight            = 0x0002
	dtVCenter          = 0x0004
	dtSingleLine       = 0x0020
	dtEndEllipsis      = 0x8000
	dtNoPrefix         = 0x0800
	dtWordBreak        = 0x0010
	srccopy            = 0x00CC0020
	psSolid            = 0
	psNull             = 8
	transparent        = 1
	bsNull             = 1
)

// 页面
const (
	pageSend = iota
	pageRecv
	pageHist
	pageSettings
	pageCount
)

type navItem struct {
	page  int
	icon  iconKind
	label string
	hint  string
}

var navItems = []navItem{
	{pageSend, icoArrowUp, "发送", "选文件发出去"},
	{pageRecv, icoArrowDown, "接收", "收到的文件"},
	{pageHist, icoClock, "历史", "传输记录"},
	{pageSettings, icoGear, "设置", "设备与偏好"},
}

type peerRow struct {
	name string
	addr string
	typ  string
	busy bool
	// addrs 是这台设备全部可建连的 ip:port（多网卡 / 双 WLAN 时不止一个）。
	// len(addrs) > 1 就是多轨可用，界面上要给用户看出来。
	addrs []string
}

type gui struct {
	app  *app
	hwnd uintptr
	w, h int32
	url  string

	page int

	// 设备
	peers   []peerRow
	selPeer int

	// 待发送
	paths      []string
	pathScroll int32
	dropHover  bool

	// 选项
	lanes  int
	fast   bool
	strict bool

	// 输入框
	manual  string
	focus   string // "" / "manual" / "histSearch" / "devName"
	caretOn bool

	// 历史页
	histSearch string
	histFilter int // 0 全部 1 发送 2 接收

	// 接收页
	recvFiles  []recvItem
	recvSel    map[string]bool
	recvTick   int
	recvScroll int32

	// 设置页
	devNameEdit string

	hover string
	press string

	jobID int64
	br    *usb.Bridge
	msg   string
	msgOK bool
	msgAt int64

	// wasBusy 记住上一拍是否在传输，用来捕捉「刚干完」这个瞬间做任务栏闪动。
	wasBusy bool

	// speedHist 是最近 60 拍（约 24 秒）的瞬时速度采样，用来画速度曲线。
	// 用户最初的痛点是「不能长时间高速」，一条平直的曲线比任何文字都直观。
	// 环形写入，speedPos 指向下一个写入位。
	speedHist [60]float64
	speedPos  int
	speedN    int

	// penW 是线段笔宽。画矢量图标时临时调粗，画完必须复原，
	// 否则后面所有分割线、卡片描边都会跟着变粗。
	penW int32

	fonts  map[string]uintptr
	brshes map[uint32]uintptr
	bands  []uintptr
	bandH  int32

	hdcMem uintptr
	hbm    uintptr
	bufW   int32
	bufH   int32

	// 界面缩放。布局和所有绘制都写「逻辑像素」，这里乘上 scale 才变成物理像素，
	// 窗口变大时字和控件一起等比放大，而不是只剩一片空白。
	// scale=0 表示还没算过。
	scale float64
	// userScale 是用户手动选的额外缩放（设置页里调），1 表示跟随窗口自动。
	userScale float64
	// lw/lh 是逻辑尺寸（g.w/g.h 除以 scale），布局只认这两个。
	lw int32
	lh int32

	// 热门区域（每帧绘制时登记，命中测试直接查）
	hits []hitZone
}

// hitZone 是「这块矩形点了干什么」，绘制时顺手登记，避免绘制和命中测试两处各写一套坐标。
// 注意这里存的是逻辑坐标（未经 scale 放大），命中测试时把鼠标物理坐标除回去再比。
type hitZone struct {
	id   string
	rect wRECT
}

var theGUI *gui

// 设计基准尺寸。布局全部按这个尺寸写死，窗口变大时靠 scale 整体放大。
//
// 高度取 800 而不是 900：设置页内容实际只用到约 700 逻辑像素，
// 900 会把 1080p 全屏（客户区约 1920x1017）的比例死死卡在 1.13 倍，
// 用户抱怨的「全屏字太小」就是被这个高度上限拖住的。800 在同样窗口下给到 1.27 倍。
const (
	designW float64 = 1200
	designH float64 = 800
)

// updateScale 根据物理客户区算出缩放比，并得出布局用的逻辑尺寸。
//
// 思路：设计稿是 1200x900，窗口一旦比它大就整体放大（字、控件、间距一起长），
// 而不是画布变大、字还那么大 —— 那样全屏之后满屏留白、字小得看不清。
// 取宽高两个方向里较小的比例，保证逻辑内容始终完整可见，不会撑出滚动条。
func (g *gui) updateScale() {
	if g.w <= 0 || g.h <= 0 {
		g.scale, g.lw, g.lh = 1, g.w, g.h
		return
	}
	s := float64(g.w) / designW
	if v := float64(g.h) / designH; v < s {
		s = v
	}
	// 手动缩放系数（设置页的「界面缩放」），想在同样窗口里再大一点就调它。
	s *= g.userScale
	// 下限 0.75 防止窗口被拖得极小时元素挤成一团；上限 3 防止 4K 全屏时大得离谱。
	if s < 0.75 {
		s = 0.75
	}
	if s > 3 {
		s = 3
	}
	// 留 4 位小数，避免浮点抖动导致每帧都判「缩放变了」。
	s = float64(int32(s*10000+0.5)) / 10000
	g.scale = s
	g.lw = int32(float64(g.w)/s + 0.5)
	g.lh = int32(float64(g.h)/s + 0.5)
}

// sc 把逻辑长度换算成物理像素。
func (g *gui) sc(v int32) int32 {
	if g.scale <= 0 {
		return v
	}
	return int32(float64(v)*g.scale + 0.5)
}

// scR 把逻辑矩形换算成物理矩形。
func (g *gui) scR(r wRECT) wRECT {
	if g.scale <= 0 || g.scale == 1 {
		return r
	}
	return wRECT{g.sc(r.Left), g.sc(r.Top), g.sc(r.Right), g.sc(r.Bottom)}
}

func (g *gui) addHit(id string, r wRECT) {
	if id == "" || r.W() <= 0 || r.H() <= 0 {
		return
	}
	g.hits = append(g.hits, hitZone{id: id, rect: r})
}

func (g *gui) hitTest(x, y int32) string {
	// 鼠标给的是物理像素，热区是逻辑坐标，先换算再比。
	if g.scale > 0 && g.scale != 1 {
		x = int32(float64(x)/g.scale + 0.5)
		y = int32(float64(y)/g.scale + 0.5)
	}
	// 后登记的在上层，倒序命中。
	for i := len(g.hits) - 1; i >= 0; i-- {
		if g.hits[i].rect.Pt(x, y) {
			return g.hits[i].id
		}
	}
	return ""
}

// runGUI 启动原生窗口并阻塞到用户关闭它。返回 true 表示窗口正常跑过。
func runGDIGUI(a *app, url string) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	g := &gui{
		app:       a,
		url:       url,
		lanes:     8,
		fonts:     map[string]uintptr{},
		brshes:    map[uint32]uintptr{},
		recvSel:   map[string]bool{},
		page:      pageSend,
		selPeer:   -1,
		userScale: 1,
	}
	if a.cfg.Lanes > 0 {
		g.lanes = a.cfg.Lanes
	}
	// 界面缩放：配置里存的是百分比（100 表示跟随窗口自动放大）
	if a.cfg.UIScale > 0 {
		g.userScale = float64(a.cfg.UIScale) / 100
	}
	g.fast = a.cfg.FastMode
	g.devNameEdit = a.cfg.Name
	// 主题：配置里的，环境变量可覆盖（截图验证用）
	applyTheme(a.cfg.Theme)
	if th := os.Getenv("FISHSEND_THEME"); th != "" {
		applyTheme(th)
	}
	// 截图调试用：FISHSEND_PAGE=recv|hist|settings 直接定位到某一页
	switch os.Getenv("FISHSEND_PAGE") {
	case "recv":
		g.page = pageRecv
	case "hist":
		g.page = pageHist
	case "settings":
		g.page = pageSettings
	}
	theGUI = g

	pSetProcessDPIAware.Call()

	hInst, _, _ := pGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("FishSendNativeWindow")
	cursor, _, _ := pLoadCursorW.Call(0, idcArrow)
	hicon := loadAppIcon(false)
	hsmall := loadAppIcon(true)
	if hsmall == 0 {
		hsmall = hicon
	}

	wc := wWNDCLASSEX{
		Style:         csHRedraw | csVRedraw,
		LpfnWndProc:   syscall.NewCallback(g.wndProc),
		HInstance:     hInst,
		HIcon:         hicon,
		HIconSm:       hsmall,
		HCursor:       cursor,
		LpszClassName: clsName,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		fmt.Printf("[gui] 注册窗口类失败: %v\n", err)
		return false
	}

	title, _ := syscall.UTF16PtrFromString("YYsend · 局域网极速传输")
	hwnd, _, err := pCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(clsName)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow,
		100, 60, 1240, 860,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		fmt.Printf("[gui] 创建窗口失败: %v\n", err)
		return false
	}
	g.hwnd = hwnd
	applyDarkTitleBar(hwnd)
	// 接收拖进来的文件
	pDragAcceptFiles.Call(hwnd, 1)
	pShowWindow.Call(hwnd, swShow)
	pUpdateWindow.Call(hwnd)
	pSetTimer.Call(hwnd, 1, 250, 0)
	fmt.Printf("[gui] 窗口已显示，进入消息循环\n")

	// 截图/回归调试用：FISHSEND_CLICK=<热区 id> 直接走一遍真实的点击处理。
	// 走 handleHit 而不是自己拼坐标，才能保证测的就是用户点的那条路。
	if id := os.Getenv("FISHSEND_CLICK"); id != "" {
		go func() {
			time.Sleep(900 * time.Millisecond)
			fmt.Printf("[gui] 调试点击: %s\n", id)
			g.handleHit(id, 0, 0)
			pInvalidateRect.Call(hwnd, 0, 0)
		}()
	}

	var msg wMSG
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	g.freeGDI()
	return true
}

func (g *gui) freeGDI() {
	for _, f := range g.fonts {
		pDeleteObject.Call(f)
	}
	for _, b := range g.brshes {
		pDeleteObject.Call(b)
	}
	for _, b := range g.bands {
		pDeleteObject.Call(b)
	}
	if g.hbm != 0 {
		pDeleteObject.Call(g.hbm)
	}
	if g.hdcMem != 0 {
		pDeleteDC.Call(g.hdcMem)
	}
}

func (g *gui) wndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	case wmClose:
		pDestroyWindow.Call(hwnd)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		g.w = int32(lp & 0xFFFF)
		g.h = int32((lp >> 16) & 0xFFFF)
		pInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmTimer:
		g.refresh()
		g.caretOn = !g.caretOn
		pInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmPaint:
		g.onPaint()
		return 0
	case wmMouseMove:
		g.onMouseMove(int32(int16(lp&0xFFFF)), int32(int16((lp>>16)&0xFFFF)))
		return 0
	case wmLButtonDown:
		g.onClick(int32(int16(lp&0xFFFF)), int32(int16((lp>>16)&0xFFFF)))
		return 0
	case wmLButtonDblClk:
		g.onDblClick(int32(int16(lp&0xFFFF)), int32(int16((lp>>16)&0xFFFF)))
		return 0
	case wmMouseWheel:
		delta := int32(int16((wp >> 16) & 0xFFFF))
		g.onWheel(delta)
		return 0
	case wmChar:
		g.onChar(uint16(wp))
		return 0
	case wmKeyDown:
		if keylogEnabled {
			keylog(fmt.Sprintf("KEYDOWN vk=0x%02X ctrl=%v", wp, ctrlDown()))
		}
		g.onKey(uint32(wp))
		return 0
	case wmDropFiles:
		g.onDrop(wp)
		return 0
	case wmSetCursor:
		cur, _, _ := pLoadCursorW.Call(0, idcArrow)
		r, _, _ := pSetCursor.Call(cur)
		return r
	case wmGetMinMaxInfo:
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

// ---------- 字体与基础图元 ----------

func (g *gui) font(size int32, bold, mono bool) uintptr {
	name := "Microsoft YaHei UI"
	if mono {
		name = "Consolas"
	}
	// 字号是逻辑值，按缩放换算成物理高度再建字体，这样放大后是重新栅格化的清晰字形，
	// 不是把旧位图拉大糊掉。
	px := g.sc(size)
	if px < 1 {
		px = 1
	}
	key := fmt.Sprintf("%d-%v-%s", px, bold, name)
	if f, ok := g.fonts[key]; ok {
		return f
	}
	weight := int32(400)
	if bold {
		weight = 700
	}
	face, _ := syscall.UTF16PtrFromString(name)
	f, _, _ := pCreateFontW.Call(
		uintptr(-px), 0, 0, 0, uintptr(weight),
		0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)),
	)
	g.fonts[key] = f
	return f
}

func (g *gui) brush(c uint32) uintptr {
	if b, ok := g.brshes[c]; ok {
		return b
	}
	b, _, _ := pCreateSolidBrush.Call(uintptr(c))
	g.brshes[c] = b
	return b
}

// clearBrushCache 扔掉所有缓存的画刷和渐变带。
// 换主题时旧的 GDI 对象都是按旧配色建的，留着只会画出旧颜色。
func (g *gui) clearBrushCache() {
	for _, b := range g.brshes {
		pDeleteObject.Call(b)
	}
	g.brshes = map[uint32]uintptr{}
	for _, b := range g.bands {
		pDeleteObject.Call(b)
	}
	g.bands = nil
	g.bandH = 0
}

// invalidate 让窗口重画一帧。
func (g *gui) invalidate() {
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

func (g *gui) fill(hdc uintptr, r wRECT, c uint32) {
	br := g.brush(c)
	p := g.scR(r)
	pFillRect.Call(hdc, uintptr(unsafe.Pointer(&p)), br)
}

func (g *gui) roundFill(hdc uintptr, r wRECT, rad int32, fillC, lineC uint32) {
	penC := fillC
	if lineC != 0 {
		penC = lineC
	}
	pen, _, _ := pCreatePen.Call(psSolid, 1, uintptr(penC))
	oldPen, _, _ := pSelectObject.Call(hdc, pen)
	br := g.brush(fillC)
	oldBr, _, _ := pSelectObject.Call(hdc, br)
	p := g.scR(r)
	pRoundRect.Call(hdc, uintptr(p.Left), uintptr(p.Top), uintptr(p.Right), uintptr(p.Bottom),
		uintptr(g.sc(rad)*2), uintptr(g.sc(rad)*2))
	pSelectObject.Call(hdc, oldBr)
	pSelectObject.Call(hdc, oldPen)
	pDeleteObject.Call(pen)
}

func (g *gui) text(hdc uintptr, s string, r wRECT, size int32, bold, mono bool, c uint32, flags uint32) {
	pSetBkMode.Call(hdc, transparent)
	pSetTextColor.Call(hdc, uintptr(c))
	f := g.font(size, bold, mono)
	old, _, _ := pSelectObject.Call(hdc, f)
	sp, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		sp, _ = syscall.UTF16PtrFromString("?")
	}
	rr := g.scR(r)
	pDrawTextW.Call(hdc, uintptr(unsafe.Pointer(sp)), ^uintptr(0),
		uintptr(unsafe.Pointer(&rr)), uintptr(flags|dtNoPrefix))
	pSelectObject.Call(hdc, old)
}

func (g *gui) circle(hdc uintptr, cx, cy, rad int32, c uint32) {
	br := g.brush(c)
	pen, _, _ := pCreatePen.Call(psSolid, 1, uintptr(c))
	oldP, _, _ := pSelectObject.Call(hdc, pen)
	oldB, _, _ := pSelectObject.Call(hdc, br)
	x, y, d := g.sc(cx), g.sc(cy), g.sc(rad)
	pEllipse.Call(hdc, uintptr(x-d), uintptr(y-d), uintptr(x+d), uintptr(y+d))
	pSelectObject.Call(hdc, oldP)
	pSelectObject.Call(hdc, oldB)
	pDeleteObject.Call(pen)
}

// ---------- 数据刷新 ----------

func (g *gui) refresh() {
	var rows []peerRow
	if g.app.disc != nil {
		for _, p := range g.app.disc.Peers() {
			addrs := p.Addrs()
			if len(addrs) == 0 {
				addrs = []string{p.Addr}
			}
			rows = append(rows, peerRow{name: p.Name, addr: p.Addr, typ: p.Type, busy: p.Busy, addrs: addrs})
		}
	}
	g.peers = rows
	if g.selPeer >= len(g.peers) {
		g.selPeer = -1
	}

	// USB 发送完成后把通道关掉
	if g.br != nil && g.jobID > 0 {
		g.app.mu.Lock()
		j := g.app.jobs[g.jobID]
		done := j == nil || (j.State != "walking" && j.State != "sending")
		g.app.mu.Unlock()
		if done {
			g.br.Close()
			g.br = nil
		}
	}

	// 接收页开着才去扫目录，避免每 250ms 白扫一遍磁盘
	if g.page == pageRecv {
		if g.recvTick > 0 {
			g.recvTick--
		} else {
			g.reloadRecvFiles()
			g.recvTick = 8 // 约 2 秒重扫一次
		}
	}

	// 活干完了提醒一下：用户这会儿多半已经最小化窗口去干别的了。
	busy := g.anyActive()
	if g.wasBusy && !busy {
		flashTaskbar(g.hwnd)
	}
	g.wasBusy = busy

	// 采一拍速度。传输中记真实速度，空闲记 0——曲线会自己掉下来，
	// 这样「速度是不是稳」一眼就能看出来。
	sp, _ := g.currentSpeed()
	g.speedHist[g.speedPos] = sp
	g.speedPos = (g.speedPos + 1) % len(g.speedHist)
	if g.speedN < len(g.speedHist) {
		g.speedN++
	}
}

// anyActive 表示「此刻有活儿在跑」——发送中或在接收。
func (g *gui) anyActive() bool {
	g.app.mu.Lock()
	for _, j := range g.app.jobs {
		if j.State == "walking" || j.State == "sending" {
			g.app.mu.Unlock()
			return true
		}
	}
	g.app.mu.Unlock()
	if g.app.recvBusy.Load() {
		return true
	}
	// lastRecv 的 phase 有 offer/receiving/done 三种，前两种都算在收。
	if lr := g.app.lastRecv; lr != nil {
		if p, ok := lr["phase"].(string); ok && (p == "receiving" || p == "offer") {
			return true
		}
	}
	return false
}

// ---------- 绘制：双缓冲 ----------

func (g *gui) onPaint() {
	var ps wPAINTSTRUCT
	hdc, _, _ := pBeginPaint.Call(g.hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer pEndPaint.Call(g.hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc wRECT
	pGetClientRect.Call(g.hwnd, uintptr(unsafe.Pointer(&rc)))
	g.w, g.h = rc.W(), rc.H()

	// 窗口尺寸变了就重算缩放比；缩放变了字体缓存里的字形全得重建。
	g.updateScale()

	if g.hdcMem == 0 || g.bufW != g.w || g.bufH != g.h {
		if g.hbm != 0 {
			pDeleteObject.Call(g.hbm)
		}
		if g.hdcMem != 0 {
			pDeleteDC.Call(g.hdcMem)
		}
		g.hdcMem, _, _ = pCreateCompatibleDC.Call(hdc)
		g.hbm, _, _ = pCreateCompatibleBmp.Call(hdc, uintptr(g.w), uintptr(g.h))
		pSelectObject.Call(g.hdcMem, g.hbm)
		g.bufW, g.bufH = g.w, g.h
	}

	m := g.hdcMem
	g.hits = g.hits[:0]
	g.drawBackground(m, rc)
	g.layout()
	g.drawSidebar(m)
	g.drawTopBar(m)
	g.drawPage(m)
	g.drawToast(m)

	pBitBlt.Call(hdc, 0, 0, uintptr(g.w), uintptr(g.h), m, 0, 0, srccopy)
}

// drawBackground 竖向渐变。用 4px 一条的色带缓存，比逐行填充快得多。
func (g *gui) drawBackground(hdc uintptr, rc wRECT) {
	const step int32 = 4
	if g.bandH != step || len(g.bands) == 0 {
		g.bands = nil
		g.bandH = step
	}
	need := int((rc.H()+step-1)/step) + 1
	if len(g.bands) < need {
		for _, b := range g.bands {
			pDeleteObject.Call(b)
		}
		g.bands = make([]uintptr, need)
		for i := range g.bands {
			t := float64(i) / float64(need-1)
			var c uint32
			if t < 0.5 {
				c = lerpColor(cCanvas1, cCanvas0, t*2)
			} else {
				c = lerpColor(cCanvas0, cCanvas2, (t-0.5)*2)
			}
			b, _, _ := pCreateSolidBrush.Call(uintptr(c))
			g.bands[i] = b
		}
	}
	for i := 0; i < need; i++ {
		y := int32(i) * step
		if y >= rc.Bottom {
			break
		}
		band := wRECT{0, y, rc.Right, y + step}
		pFillRect.Call(hdc, uintptr(unsafe.Pointer(&band)), g.bands[i])
	}
}

func lerpColor(a, b uint32, t float64) uint32 {
	ar, ag, ab := a&0xFF, (a>>8)&0xFF, (a>>16)&0xFF
	br, bg, bb := b&0xFF, (b>>8)&0xFF, (b>>16)&0xFF
	mix := func(x, y uint32) uint32 {
		return uint32(float64(x) + (float64(y)-float64(x))*t)
	}
	return mix(ar, br) | mix(ag, bg)<<8 | mix(ab, bb)<<16
}

// ---------- 布局 ----------

const (
	sidebarW   int32 = 214
	topBarH    int32 = 76
	contentPad int32 = 24
)

var (
	rectSidebar wRECT
	rectTopBar  wRECT
	rectContent wRECT
	rectNav     [pageCount]wRECT
)

func (g *gui) layout() {
	// 布局一律用逻辑尺寸（lw/lh），绘制时再乘 scale 换到物理像素。
	W, H := g.lw, g.lh
	if W <= 0 || H <= 0 {
		W, H = g.w, g.h
	}
	rectSidebar = wRECT{0, 0, sidebarW, H}
	rectTopBar = wRECT{sidebarW, 0, W, topBarH}
	rectContent = wRECT{sidebarW + contentPad, topBarH + 4, W - contentPad, H - contentPad + 8}

	v := wRECT{10, 92, sidebarW - 10, H - 12}
	for i := range navItems {
		rectNav[i] = v.cutTop(46)
		v.Top += 4
	}
}

// ---------- 交互 ----------

func (g *gui) onMouseMove(x, y int32) {
	h := g.hitTest(x, y)
	changed := h != g.hover
	g.hover = h
	// 手型光标提示可点
	if h != "" {
		cur, _, _ := pLoadCursorW.Call(0, idcHand)
		pSetCursor.Call(cur)
	}
	if changed {
		pInvalidateRect.Call(g.hwnd, 0, 0)
	}
}

func (g *gui) onClick(x, y int32) {
	g.press = g.hitTest(x, y)
	pSetFocusWin.Call(g.hwnd)
	g.handleHit(g.press, x, y)
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

func (g *gui) onDblClick(x, y int32) {
	h := g.hitTest(x, y)
	if h == "" {
		return
	}
	// 双击设备卡直接开始发送
	if len(h) > 4 && h[:4] == "peer" {
		var i int
		_, _ = fmt.Sscanf(h, "peer%d", &i)
		if i >= 0 && i < len(g.peers) {
			g.selPeer = i
			if len(g.paths) > 0 {
				g.doSend(false)
			}
		}
	}
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

func (g *gui) onWheel(delta int32) {
	// 只在内容区滚动，滚什么由当前页决定
	switch g.page {
	case pageSend:
		g.pathScroll -= delta / 4
		if g.pathScroll < 0 {
			g.pathScroll = 0
		}
	case pageRecv:
		g.recvScroll -= delta / 4
		if g.recvScroll < 0 {
			g.recvScroll = 0
		}
	}
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

// ctrlDown 读 Ctrl 是否按下。
func ctrlDown() bool {
	s, _, _ := pGetKeyState.Call(vkControl)
	return int16(s) < 0
}

func (g *gui) onKey(vk uint32) {
	// Ctrl 组合键先处理，别让输入框把它们吃掉。
	if ctrlDown() {
		switch vk {
		case vkO:
			g.pickFilesFromKey()
			return
		case vkV:
			g.pasteFromClipboard()
			return
		}
	}
	switch vk {
	case vkBack:
		g.onBackspace()
	case vkReturn:
		if g.focus != "" {
			g.commitFocus()
			return
		}
		if g.page == pageSend {
			if len(g.paths) > 0 {
				g.doSend(ctrlDown())
			}
		}
	case vkEscape:
		g.focus = ""
	case vkTab:
		// Tab 在输入框之间轮换
		switch g.focus {
		case "":
			g.focus = "manual"
		case "manual":
			g.focus = "histSearch"
		case "histSearch":
			g.focus = ""
		}
	}
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

// pickFilesFromKey 是 Ctrl+O：弹文件选择框并塞进待发送列表。
func (g *gui) pickFilesFromKey() {
	paths, err := pickFiles()
	if err != nil {
		g.flash("选择失败："+err.Error(), false)
		return
	}
	if len(paths) == 0 {
		return
	}
	g.addPaths(paths)
	g.page = pageSend
	g.flash(fmt.Sprintf("已加入 %d 项", len(paths)), true)
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

// pasteFromClipboard 是 Ctrl+V：优先取剪贴板里的文件，其次取路径文本。
func (g *gui) pasteFromClipboard() {
	paths := clipboardFiles()
	if len(paths) == 0 {
		paths = clipboardTextPaths()
	}
	if len(paths) == 0 {
		g.flash("剪贴板里没有文件或路径", false)
		return
	}
	g.addPaths(paths)
	g.page = pageSend
	g.flash(fmt.Sprintf("从剪贴板加入 %d 项", len(paths)), true)
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

func (g *gui) commitFocus() {
	if g.focus == "devName" {
		g.saveDevName()
	}
}

func (g *gui) onChar(ch uint16) {
	// Ctrl 组合键走 onKey，这里只收可打印字符
	if ctrlDown() {
		return
	}
	if ch < 32 || ch == 127 {
		return
	}
	switch g.focus {
	case "manual":
		if len(g.manual) < 64 {
			g.manual += string(rune(ch))
		}
	case "histSearch":
		if len(g.histSearch) < 40 {
			g.histSearch += string(rune(ch))
		}
	case "devName":
		if len(g.devNameEdit) < 24 {
			g.devNameEdit += string(rune(ch))
		}
	default:
		return
	}
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

func (g *gui) onBackspace() {
	var p *string
	switch g.focus {
	case "manual":
		p = &g.manual
	case "histSearch":
		p = &g.histSearch
	case "devName":
		p = &g.devNameEdit
	default:
		return
	}
	s := []rune(*p)
	if len(s) > 0 {
		*p = string(s[:len(s)-1])
	}
	pInvalidateRect.Call(g.hwnd, 0, 0)
}

func (g *gui) addPaths(ps []string) {
	for _, p := range ps {
		dup := false
		for _, q := range g.paths {
			if q == p {
				dup = true
				break
			}
		}
		if !dup {
			g.paths = append(g.paths, p)
		}
	}
}

func hasPort(s string) bool {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			return true
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return false
}

func (g *gui) openRecvDir() {
	g.app.mu.Lock()
	dir := g.app.cfg.ReceiveDir
	g.app.mu.Unlock()
	openFolder(dir)
}

func msgBox(hwnd uintptr, text, caption string, style uint32) {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(caption)
	pMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), uintptr(style))
}

func firstLine(s string) string {
	for i, r := range s {
		if r == '\r' || r == '\n' {
			return s[:i]
		}
	}
	return s
}
