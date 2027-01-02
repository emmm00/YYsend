//go:build windows

package main

// WebView2 版 GUI：自己建无边框窗口，把 Chromium 嵌进去，页面用本地 HTTP 服务。
//
// 为什么不用 go-webview2 的 NewWithOptions：它内部固定用系统默认窗口样式，
// 而我们要无边框 + 圆角 + 真透明 + 自绘标题栏，必须自己 CreateWindowEx。
// 直接拿 edge.Chromium 就行，它的 DataPath 是公开字段，GetController 也导出了。

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var (
	wvUser32   = syscall.NewLazyDLL("user32.dll")
	wvGdi32    = syscall.NewLazyDLL("gdi32.dll")
	wvDwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	wvShcore   = syscall.NewLazyDLL("shcore.dll")
	wvKernel32 = syscall.NewLazyDLL("kernel32.dll")
	wvOle32    = syscall.NewLazyDLL("ole32.dll")
	wvShell32  = syscall.NewLazyDLL("shell32.dll")

	// gwlWndProc 是 GWLP_WNDPROC = -4。uintptr 装不下负常数，
	// 所以用 ^uintptr(3) 表达「全部位取反后等于 -4」。
	gwlWndProc = ^uintptr(3)

	wvpRegisterClassExW  = wvUser32.NewProc("RegisterClassExW")
	wvpCreateWindowExW   = wvUser32.NewProc("CreateWindowExW")
	wvpDefWindowProcW    = wvUser32.NewProc("DefWindowProcW")
	wvpDestroyWindow     = wvUser32.NewProc("DestroyWindow")
	wvpShowWindow        = wvUser32.NewProc("ShowWindow")
	wvpUpdateWindow      = wvUser32.NewProc("UpdateWindow")
	wvpGetMessageW       = wvUser32.NewProc("GetMessageW")
	wvpTranslateMessage  = wvUser32.NewProc("TranslateMessage")
	wvpDispatchMessageW  = wvUser32.NewProc("DispatchMessageW")
	wvpPostQuitMessage   = wvUser32.NewProc("PostQuitMessage")
	wvpSetWindowPos      = wvUser32.NewProc("SetWindowPos")
	wvpGetClientRect     = wvUser32.NewProc("GetClientRect")
	wvpGetWindowRect     = wvUser32.NewProc("GetWindowRect")
	wvpLoadCursorW       = wvUser32.NewProc("LoadCursorW")
	wvpLoadIconW         = wvUser32.NewProc("LoadIconW")
	wvpLoadImageW        = wvUser32.NewProc("LoadImageW")
	wvpSetTimer          = wvUser32.NewProc("SetTimer")
	wvpKillTimer         = wvUser32.NewProc("KillTimer")
	wvpSendMessageW      = wvUser32.NewProc("SendMessageW")
	wvpReleaseCapture    = wvUser32.NewProc("ReleaseCapture")
	wvpSetCapture        = wvUser32.NewProc("SetCapture")
	wvpGetCursorPos      = wvUser32.NewProc("GetCursorPos")
	wvpScreenToClient    = wvUser32.NewProc("ScreenToClient")
	wvpIsZoomed          = wvUser32.NewProc("IsZoomed")
	wvpMonitorFromWindow = wvUser32.NewProc("MonitorFromWindow")
	// 拖放：子窗口上注册 WM_DROPFILES，以及子类化子窗口所需的一整套。
	wvpGetWindow                = wvUser32.NewProc("GetWindow")
	wvpFindWindowExW            = wvUser32.NewProc("FindWindowExW")
	wvpGetClassNameW            = wvUser32.NewProc("GetClassNameW")
	wvpSetWindowLongPtrW        = wvUser32.NewProc("SetWindowLongPtrW")
	wvpCallWindowProcW          = wvUser32.NewProc("CallWindowProcW")
	wvpGetWindowThreadProcessId = wvUser32.NewProc("GetWindowThreadProcessId")
	wvpIsWindow                 = wvUser32.NewProc("IsWindow")
	wvpGetParent                = wvUser32.NewProc("GetParent")
	wvpSetCursor                = wvUser32.NewProc("SetCursor")
	wvpGetSystemMetrics         = wvUser32.NewProc("GetSystemMetrics")
	wvpGetMessagePos            = wvUser32.NewProc("GetMessagePos")
	wvpSetForegroundWindow      = wvUser32.NewProc("SetForegroundWindow")
	wvpPostMessageW             = wvUser32.NewProc("PostMessageW")
	wvpGetPropW                 = wvUser32.NewProc("GetPropW")
	wvpSetPropW                 = wvUser32.NewProc("SetPropW")
	wvpGetAsyncKeyState         = wvUser32.NewProc("GetAsyncKeyState")
	wvpRevokeDragDrop           = wvOle32.NewProc("RevokeDragDrop")
	wvpRegisterDragDrop         = wvOle32.NewProc("RegisterDragDrop")
	wvpOleInitialize            = wvOle32.NewProc("OleInitialize")
	wvpOleUninitialize          = wvOle32.NewProc("OleUninitialize")
	wvpReleaseStgMedium         = wvOle32.NewProc("ReleaseStgMedium")
	wvpGetDpiForWindow          = wvUser32.NewProc("GetDpiForWindow")
	wvpGetMonitorInfoW          = wvUser32.NewProc("GetMonitorInfoW")
	wvpTrackMouseEvent          = wvUser32.NewProc("TrackMouseEvent")
	wvpSetForegroundWnd         = wvUser32.NewProc("SetForegroundWindow")
	wvpBeginPaint               = wvUser32.NewProc("BeginPaint")
	wvpEndPaint                 = wvUser32.NewProc("EndPaint")
	wvpFillRect                 = wvUser32.NewProc("FillRect")
	wvpGetSysColorBrush         = wvUser32.NewProc("GetSysColorBrush")
	wvpSystemParameters         = wvUser32.NewProc("SystemParametersInfoW")

	wvpCreateSolidBrush = wvGdi32.NewProc("CreateSolidBrush")
	wvpDeleteObject     = wvGdi32.NewProc("DeleteObject")
	wvpCreateRoundRect  = wvGdi32.NewProc("CreateRoundRectRgn")
	wvpSetWindowRgn     = wvUser32.NewProc("SetWindowRgn")
	wvpGetStockObject   = wvGdi32.NewProc("GetStockObject")

	wvpDwmSetWindowAttr = wvDwmapi.NewProc("DwmSetWindowAttribute")
	wvpSetProcessDpi    = wvShcore.NewProc("SetProcessDpiAwareness")

	wvpGetModuleHandleW = wvKernel32.NewProc("GetModuleHandleW")
	wvpCoInitializeEx   = wvOle32.NewProc("CoInitializeEx")

	wvpDragAcceptFiles = wvShell32.NewProc("DragAcceptFiles")
	wvpDragQueryFileW  = wvShell32.NewProc("DragQueryFileW")
	wvpDragFinish      = wvShell32.NewProc("DragFinish")
)

const (
	wsPopup      = 0x80000000
	wsThickFrame = 0x00040000
	wsSysMenu    = 0x00080000
	// 注意：0x20000000/0x01000000 是 WS_MINIMIZE/WS_MAXIMIZE（窗口状态，一创建就最小化），
	// 不是按钮样式。按钮样式是 WS_MINIMIZEBOX/WS_MAXIMIZEBOX。
	wsMinimizeBox = 0x00020000
	wsMaximizeBox = 0x00010000
	wsVisible     = 0x10000000
	wsClipChild   = 0x02000000
	wsClipSib     = 0x04000000

	wmDestroy     = 0x0002
	wmSize        = 0x0005
	wmPaint       = 0x000F
	wmClose       = 0x0010
	wmEraseBkgnd  = 0x0014
	wmTimer       = 0x0113
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmNCHitTest   = 0x0084
	wmGetMinMax   = 0x0024
	wmDpiChanged  = 0x02E0
	wmSysCommand  = 0x0112
	wmNCCalcSize  = 0x0083
	wmActivate    = 0x0006
	wmSetFocus    = 0x0007
	wmDropFiles   = 0x0233
	// wmAppSetupDrop 是自定义消息：WebView2 子窗口建好后，回 UI 线程给它
	// 注册 WM_DROPFILES 并子类化。用 PostMessage 而不是直接调，是因为
	// 窗口操作必须在建窗的那个线程做。
	wmAppSetupDrop = 0x0400 + 1

	// vkLButton 是 VK_LBUTTON，用来判断拖动过程中左键有没有松开。
	vkLButton = 0x01
	// timerDrag 是拖动窗口时的轮询定时器 id。
	timerDrag = 0x1001

	// dropeffectCopy 是 DROPEFFECT_COPY，拖动时回给 OLE 表示「可以放」。
	dropeffectCopy = 1

	htCaption = 2
	htLeft    = 10
	htRight   = 11
	htTop     = 12
	htTopLeft = 13
	htTopR    = 14
	htBottom  = 15
	htBotLeft = 16
	htBotR    = 17

	swShow     = 5
	swMaximize = 3
	swRestore  = 9

	swpNoZOrder    = 0x0004
	swpNoActivate  = 0x0010
	swpFrameChange = 0x0020
	swpShowWindow  = 0x0040
	swpNoSize      = 0x0001

	csHRedraw = 0x0002
	csVRedraw = 0x0001
	csDblClks = 0x0008

	idcArrow = 32512
	idiApp   = 32512

	timerResize = 1

	// DWMWA_WINDOW_CORNER_PREFERENCE = 33, DWMWCP_ROUND = 2
	dwmwaCornerPref = 33
	dwmcpRound      = 2
	// DWMWA_SYSTEMBACKDROP_TYPE = 38, DWMWA_USE_IMMERSIVE_DARK_MODE = 20
	dwmwaBackdrop   = 38
	dwmwaDarkMode   = 20
	dwmBackdropAcry = 3 // DWMSBT_TRANSIENTWINDOW = 亚克力
)

type wvRect struct{ Left, Top, Right, Bottom int32 }

func (r wvRect) w() int32 { return r.Right - r.Left }
func (r wvRect) h() int32 { return r.Bottom - r.Top }

type wvPoint struct{ X, Y int32 }

type wvMsg struct {
	Hwnd    uintptr
	Message uint32
	_       uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      wvPoint
	_       uint32
}

type wvMinMaxInfo struct {
	PtReserved     wvPoint
	PtMaxSize      wvPoint
	PtMaxPosition  wvPoint
	PtMinTrackSize wvPoint
	PtMaxTrackSize wvPoint
}

type wvMonitorInfo struct {
	CbSize    uint32
	RcMonitor wvRect
	RcWork    wvRect
	DwFlags   uint32
}

type wndClassExW struct {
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

type paintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     wvRect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

// wvGUI 是 WebView2 窗口的全部状态。所有字段只在 UI 线程访问。
type wvGUI struct {
	hwnd     uintptr
	chromium *edge.Chromium

	url     string
	dataDir string
	ready   bool // 页面是否已加载完，加载完才显示窗口，避免白闪

	// 手动拖动窗口用。dragDX/dragDY 是「按下瞬间 窗口左上角 - 鼠标屏幕坐标」，
	// 之后每次 dragmove 都把它加回鼠标当前位置，窗口就跟着鼠标走。
	dragging bool
	dragDX   int32
	dragDY   int32
}

var (
	wvInst  *wvGUI
	wvMu    sync.Mutex
	wvClass = "FishSendWebView2"

	// wvDebugSize 打开后每次 resize 都把实际尺寸打进日志，排查 DPI 缩放用。
	wvDebugSize = os.Getenv("FISHSEND_WV_DEBUG") == "1"
	wvProcCB    = syscall.NewCallback(wvWndProc)
)

// runWebViewGUI 建窗口 + 嵌 WebView2，阻塞直到窗口关闭。
// url 是本地 HTTP 服务地址（复用已有的 /api/* 接口和页面）。
func runWebViewGUI(a *app, url string, dataDir string) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	openLog("runWebViewGUI 开始 dataDir=%s url=%s", dataDir, url)

	// go-webview2 在包的 init() 里做了 CoInitializeEx，而 init() 跑在主 goroutine
	// 的线程上。我们这个窗口是在另一个 goroutine 里起的，那个线程没初始化过 COM，
	// WebView2 的 COM 回调会被错误编组（EnvironmentCompleted 收到的 env 是 0，
	// res 却是个指针），表现为空指针崩溃。所以这里自己再初始化一次。
	// COINIT_APARTMENTTHREADED = 2。返回 S_FALSE(1) 表示本线程已初始化过，也算成功。
	if r, _, _ := wvpCoInitializeEx.Call(0, 2); int32(r) < 0 && int32(r) != 1 {
		log.Printf("[wv2] CoInitializeEx 失败: 0x%X", uint32(r))
	}

	// DPI 感知：必须在建窗口之前，否则窗口尺寸会被系统虚拟化
	if r, _, _ := wvpSetProcessDpi.Call(2); r != 0 {
		// PER_MONITOR_AWARE_V2 失败就退回旧的
		wvUser32.NewProc("SetProcessDPIAware").Call()
	}

	hInst, _, _ := wvpGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString(wvClass)
	title, _ := syscall.UTF16PtrFromString("YYsend")

	cursor, _, _ := wvpLoadCursorW.Call(0, idcArrow)
	icon := loadAppIcon(false)
	if icon == 0 {
		icon, _, _ = wvpLoadIconW.Call(0, idiApp)
	}
	smallIcon := loadAppIcon(true)
	if smallIcon == 0 {
		smallIcon = icon
	}

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		Style:         csHRedraw | csVRedraw | csDblClks,
		LpfnWndProc:   wvProcCB,
		HInstance:     hInst,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: 0,
		LpszClassName: className,
		HIconSm:       smallIcon,
	}
	if r, _, err := wvpRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		log.Printf("[wv2] RegisterClassExW 失败: %v", err)
		openLog("runWebViewGUI RegisterClassExW 失败: %v", err)
		return false
	}

	// 无边框 + 可缩放 + 圆角靠 DWM
	style := uintptr(wsPopup | wsThickFrame | wsClipSib | wsClipChild | wsMinimizeBox | wsMaximizeBox | wsSysMenu)

	g := &wvGUI{url: url, dataDir: dataDir}

	hwnd, _, err := wvpCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		style,
		140, 90, 1280, 860,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		log.Printf("[wv2] CreateWindowExW 失败: %v", err)
		openLog("runWebViewGUI CreateWindowExW 失败: %v", err)
		return false
	}
	g.hwnd = hwnd
	openLog("runWebViewGUI 窗口已创建 hwnd=%d", hwnd)
	logRect("创建后", hwnd)
	wvMu.Lock()
	wvInst = g
	wvMu.Unlock()

	// 圆角 + 亚克力背景（Win11 22H2+ 支持；失败不影响功能）
	applyWindowChrome(hwnd)
	// 初始尺寸按显示器 DPI 缩放：1280×860 是逻辑像素（DIP），在 150%/200% 缩放下
	// 直接 CreateWindowEx 会被压成很小的 CSS 视口，直接把页面挤进单栏/裁切。
	g.applyInitialSize()

	// 接受拖放。注意光在这里注册不够：鼠标悬停命中的是盖住整个客户区的
	// WebView2 子窗口，拖放会被它自己的 OLE drop target 吞掉。真正起作用的是
	// embedWebView() 之后对子窗口做的 RevokeDragDrop + DragAcceptFiles + 子类化
	// （见 setupChildDrop）。父窗口这一份留着当双保险。
	wvpDragAcceptFiles.Call(hwnd, 1)

	// 先把窗口显示出来再嵌 WebView2：Embed 内部会跑一个消息循环等初始化完成，
	// 初始化失败的话它会一直转，窗口要是在那之后才显示，用户就只看到进程活着没界面。
	wvpShowWindow.Call(hwnd, swShow)
	wvpUpdateWindow.Call(hwnd)

	log.Printf("[wv2] 窗口已显示 hwnd=%d，开始嵌 WebView2", hwnd)
	openLog("runWebViewGUI 开始嵌 WebView2 hwnd=%d", hwnd)
	if !g.embedWebView() {
		log.Printf("[wv2] WebView2 初始化失败")
		openLog("runWebViewGUI embedWebView 失败（ch.Embed 返回 false）")
		return false
	}
	log.Printf("[wv2] WebView2 已就绪")
	openLog("runWebViewGUI WebView2 已就绪")

	// 消息循环
	var msg wvMsg
	for {
		r, _, _ := wvpGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		wvpTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		wvpDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	return true
}

// wvLog 把诊断信息追加到 exe 同目录的 fishsend-wv2.log。
// windowsgui 子系统下 log 包的输出没有控制台可去，排查拖放/拖动这类
// 只发生在运行期的问题时必须有落盘的地方。
func wvLog(format string, args ...any) {
	if os.Getenv("FISHSEND_WV_LOG") == "" {
		return
	}
	logToFile("fishsend-wv2.log", format, args...)
}

// openLog 无条件落盘的「打开目录」诊断日志（fishsend-open.log）。
// 这个功能反复翻车了几轮，用户每次复现后我们都两眼一抹黑 —— 不能再依赖
// 环境变量开关，点了「打开」就必须留下证据：用了哪条策略、API 返回了什么。
func openLog(format string, args ...any) {
	logToFile("fishsend-open.log", format, args...)
}

// logToFile 追加一行到 exe 同目录的日志文件。失败静默（日志不能反过来影响功能）。
func logToFile(name, format string, args ...any) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	p := filepath.Join(filepath.Dir(exe), name)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, time.Now().Format("15:04:05.000 ")+format+"\n", args...)
}

// applyWindowChrome 让窗口有圆角和系统级模糊背景。
// 这些属性失败也不致命，只是没那么好看，所以不返回错误。
func applyWindowChrome(hwnd uintptr) {
	corner := int32(dwmcpRound)
	wvpDwmSetWindowAttr.Call(hwnd, dwmwaCornerPref, uintptr(unsafe.Pointer(&corner)), 4)

	dark := int32(1)
	wvpDwmSetWindowAttr.Call(hwnd, dwmwaDarkMode, uintptr(unsafe.Pointer(&dark)), 4)

	// 不用系统亚克力/Mica 材质：那种材质底色是中性灰，跟深海配色打架，
	// 而且拉伸窗口时材质重采样会整片竖条撕裂（用户实拍翻车过）。
	// 背景由页面自己画不透明渐变，窗口只保留圆角和暗色标题栏。
	backdrop := int32(1) // DWMSBT_NONE
	wvpDwmSetWindowAttr.Call(hwnd, dwmwaBackdrop, uintptr(unsafe.Pointer(&backdrop)), 4)
}

// embedWebView 建 Chromium 并嵌到窗口里，然后把页面导航到本地服务。
func (g *wvGUI) embedWebView() bool {
	ch := edge.NewChromium()
	ch.DataPath = g.dataDir
	ch.MessageCallback = func(msg string) { g.onMessage(msg) }
	// 剪贴板读权限：Ctrl+V 粘贴文件需要
	ch.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)

	g.chromium = ch

	// Embed 会阻塞到 WebView2 初始化完成（内部自己跑消息循环）。
	// 失败时把环境错误落盘：数据目录被占用、运行时损坏、策略禁用都表现成
	// Embed 返回 false，不落盘就只能瞎猜。
	if !ch.Embed(g.hwnd) {
		openLog("embedWebView ch.Embed 失败（WebView2 环境创建失败：运行时缺失/数据目录被占/被策略禁用）")
		return false
	}

	// WebView2 默认背景设成画布深色（不透明）。留 A=0 的话，窗口拉伸时
	// 页面还没铺满的那块会露出 DWM 的灰色材质底，看着就是灰条撕裂。
	if ctrl := ch.GetController(); ctrl != nil {
		if c2 := ctrl.GetICoreWebView2Controller2(); c2 != nil {
			_ = c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: 7, G: 13, B: 22})
		}
	}

	// 让 WebView2 自己接住外部拖放：Chromium 的 drop target 在我们够不到的
	// 子进程里，抢不过来，只能反过来利用它 —— 它接住之后会派发标准 HTML5
	// drop 事件，页面就有机会把文件信息交给我们。
	if ctrl := ch.GetController(); ctrl != nil {
		enableExternalDrop(ctrl)
		// 页面拿不到 File.path，只能让 WebView2 把文件当附加对象随消息送过来，
		// 我们再调 ICoreWebView2File.get_Path 取真实路径。
		installDropMessageHandler(ctrl)
	}

	navURL := g.url
	if p := os.Getenv("FISHSEND_PAGE"); p != "" {
		navURL += "?page=" + p
	}
	ch.Navigate(navURL)
	g.ready = true
	logRect("嵌完后", g.hwnd)
	// 关键：窗口的 WM_SIZE 都发生在 chromium 还是 nil 的时候（CreateWindowEx、
	// ShowWindow 都比 Embed 早），所以嵌完必须自己铺一次，否则 WebView2 一直
	// 用创建时的默认尺寸，页面比窗口窄，右侧内容被裁掉。
	g.resizeWebView()
	return true
}

// onMessage 处理页面通过 window.chrome.webview.postMessage 发来的消息。
func (g *wvGUI) onMessage(msg string) {
	var m struct {
		Cmd string `json:"cmd"`
		Arg string `json:"arg"`
		X   int32  `json:"x"`
		Y   int32  `json:"y"`
	}
	if err := json.Unmarshal([]byte(msg), &m); err != nil {
		return
	}
	switch m.Cmd {
	case "minimize":
		wvpSendMessageW.Call(g.hwnd, 0x0112, 0xF020, 0) // WM_SYSCOMMAND, SC_MINIMIZE
	case "maximize":
		if g.isMaximized() {
			wvpSendMessageW.Call(g.hwnd, 0x0112, 0xF120, 0) // SC_RESTORE
		} else {
			wvpSendMessageW.Call(g.hwnd, 0x0112, 0xF030, 0) // SC_MAXIMIZE
		}
	case "close":
		wvpSendMessageW.Call(g.hwnd, wmClose, 0, 0)
	case "resize":
		// 无边框窗口 + WebView2 铺满：页面检测到鼠标在窗口边缘/四角按下时发来。
		// 不能用内缩子窗口留热区（会露出父窗口底色，出现白边），所以用系统原生缩放循环：
		// 先把鼠标捕获交回宿主窗口，再以当前光标位置发 WM_NCLBUTTONDOWN(HTxxx)。
		if g.isMaximized() {
			return
		}
		var code uintptr
		switch m.Arg {
		case "left":
			code = htLeft
		case "right":
			code = htRight
		case "top":
			code = htTop
		case "bottom":
			code = htBottom
		case "top-left":
			code = htTopLeft
		case "top-right":
			code = htTopR
		case "bottom-left":
			code = htBotLeft
		case "bottom-right":
			code = htBotR
		default:
			return
		}
		g.stopDrag()
		var pt wvPoint
		wvpGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		wvpReleaseCapture.Call()
		lp := (uintptr(uint32(pt.X)) & 0xFFFF) | ((uintptr(uint32(pt.Y)) & 0xFFFF) << 16)
		wvpSendMessageW.Call(g.hwnd, 0x00A1, code, lp) // WM_NCLBUTTONDOWN
	case "diag":
		// 页面回传的诊断。用 wvLog 而不是 log：windowsgui 子系统下没有控制台，
		// log 包的输出谁也看不到，只有 wvLog 会落到 exe 旁的 fishsend-wv2.log。
		wvLog("diag %s", msg)
	case "drag":
		// 老实现：发 SC_MOVE 让系统接管拖动。这条路走不通 —— 鼠标捕获
		// 由 Chromium 的 UI 线程持有，ReleaseCapture 只释放调用线程自己的
		// 捕获，系统拖动循环一起来就立刻退出，表现就是「窗口拖不动」。
		// 保留这个分支只为兼容旧页面，实际拖动走下面的 dragstart/dragmove。
		wvpReleaseCapture.Call()
		wvpSendMessageW.Call(g.hwnd, 0x0112, 0xF010, 0) // SC_MOVE
	case "dragstart":
		// 页面在标题栏按下左键时发来，记下窗口位置和鼠标位置的差。
		// 之后不靠页面的 mousemove —— 鼠标一旦移出窗口，页面就收不到事件了，
		// 窗口会卡住不动。改成 Go 侧定时器轮询光标位置（见 wmDragTick）。
		var pt wvPoint
		wvpGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		var wr wvRect
		wvpGetWindowRect.Call(g.hwnd, uintptr(unsafe.Pointer(&wr)))
		g.dragDX = wr.Left - pt.X
		g.dragDY = wr.Top - pt.Y
		g.dragging = true
		wvpSetForegroundWindow.Call(g.hwnd)
		// 16ms 一次，跟着屏幕刷新走。
		wvpSetTimer.Call(g.hwnd, timerDrag, 16, 0)
	case "dragend":
		g.stopDrag()
	case "dragmove":
		// 兼容：页面发来的 mousemove 只用来让窗口即时响应，
		// 真正持续跟随靠 wmDragTick。
		g.dragTick()
	}
}

// dropFiles 处理父窗口收到的 WM_DROPFILES，把路径交给页面。
// 这里拿到的都是真实文件系统路径，文件和文件夹都行，比页面侧
// dataTransfer.files 可靠得多（WebView2 不提供 File.path）。
func (g *wvGUI) dropFiles(hdrop uintptr) {
	defer wvpDragFinish.Call(hdrop)

	n, _, _ := wvpDragQueryFileW.Call(hdrop, 0xFFFFFFFF, 0, 0)
	if n == 0 || n > 10000 {
		return
	}
	paths := make([]string, 0, n)
	buf := make([]uint16, 4096)
	for i := uintptr(0); i < n; i++ {
		ln, _, _ := wvpDragQueryFileW.Call(hdrop, i,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if ln == 0 || ln >= uintptr(len(buf)) {
			continue
		}
		paths = append(paths, syscall.UTF16ToString(buf[:ln]))
	}
	if len(paths) == 0 {
		wvLog("dropFiles: 没解析出路径")
		return
	}
	wvLog("dropFiles: 收到 %d 项，首项=%s", len(paths), paths[0])

	// 用 JSON 编码后当字面量传给页面，避免路径里的引号/反斜杠把 JS 拆坏。
	raw, err := json.Marshal(paths)
	if err != nil {
		return
	}
	js := fmt.Sprintf("(function(){var a=%s;if(window.addPaths){addPaths(a);}"+
		"try{toast('拖进来 '+a.length+' 项','good');}catch(e){}return a.length;})()", string(raw))
	g.evalJS(js)
}

// ===== 拖放取真实路径：postMessageWithAdditionalObjects + ICoreWebView2File =====
//
// WebView2 的 File 对象没有 path 属性（那是 Electron 的私有扩展），所以页面
// 侧的 drop 事件永远拿不到真实路径。官方给的解法是
// window.chrome.webview.postMessageWithAdditionalObjects(msg, files)：文件会以
// Win32 对象 ICoreWebView2File 随消息一起送过来，宿主再调它的 get_Path 就能
// 拿到绝对路径（目录也支持，get_Path 返回的就是目录路径）。
//
// vendored 的 go-webview2 只定义了 ICoreWebView2 的基础部分，EventArgs2 /
// ObjectCollectionView / File 这三个接口都没有绑定，而且 Chromium.MessageCallback
// 只传字符串、把 AdditionalObjects 直接丢了。所以这里自己补 vtable 投影，并另挂
// 一个消息处理器专门处理带附加对象的消息（普通消息仍走原来的 onMessage）。
//
// vtbl 索引依据（WebView2 SDK v1.0.4022.49）：
//   ICoreWebView2.AddWebMessageReceived                    = 34
//   ICoreWebView2Controller.GetCoreWebView2                = 25
//   ICoreWebView2WebMessageReceivedEventArgs2.get_AdditionalObjects = 6
//   ICoreWebView2ObjectCollectionView.get_Count            = 3
//   ICoreWebView2ObjectCollectionView.GetValueAtIndex      = 4
//   ICoreWebView2File.get_Path                             = 3

// wmFile 是 ICoreWebView2File 的最小投影，只用 get_Path。
type wmFile struct{ vtbl *wmFileVtbl }

type wmFileVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	GetPath        uintptr // vtbl 3，返回 LPWSTR*，用完要 CoTaskMemFree
}

// wmObjColl 是 ICoreWebView2ObjectCollectionView 的最小投影。
type wmObjColl struct{ vtbl *wmObjCollVtbl }

type wmObjCollVtbl struct {
	QueryInterface  uintptr
	AddRef          uintptr
	Release         uintptr
	GetCount        uintptr // vtbl 3
	GetValueAtIndex uintptr // vtbl 4
}

// wmHandler 是 ICoreWebView2WebMessageReceivedEventHandler 的最小投影。
// AddWebMessageReceived 会把指针存起来长期持有，所以对象必须一直活着。
type wmHandler struct{ vtbl *wmHandlerVtbl }

type wmHandlerVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	Invoke         uintptr
}

var (
	wmHandlerObj *wmHandler
	wmHandlerRef int32
	wmHandlerFn  wmHandlerVtbl
	wmFileIID    = edge.NewGUID("{F2C19559-6BC1-4583-A757-90021BE9AFEC}")
	wmCollIID    = edge.NewGUID("{0F36FD87-4F69-4415-98DA-888F89FB9A33}")
)

func init() {
	wmHandlerFn = wmHandlerVtbl{
		QueryInterface: syscall.NewCallback(wmHandlerQueryInterface),
		AddRef:         syscall.NewCallback(wmHandlerAddRef),
		Release:        syscall.NewCallback(wmHandlerRelease),
		Invoke:         syscall.NewCallback(wmHandlerInvoke),
	}
}

func wmHandlerQueryInterface(this uintptr, riid, ppv unsafe.Pointer) uintptr {
	if ppv == nil {
		return 0x80004003 // E_POINTER
	}
	*(*uintptr)(ppv) = this
	atomic.AddInt32(&wmHandlerRef, 1)
	return 0 // S_OK
}

func wmHandlerAddRef(this uintptr) uintptr {
	return uintptr(atomic.AddInt32(&wmHandlerRef, 1))
}

func wmHandlerRelease(this uintptr) uintptr {
	return uintptr(atomic.AddInt32(&wmHandlerRef, -1))
}

// wmHandlerInvoke 只在消息带了附加对象时才干活；普通消息返回 S_OK 让别处处理。
func wmHandlerInvoke(this uintptr, sender unsafe.Pointer, args unsafe.Pointer) uintptr {
	if args == nil {
		return 0
	}
	vtbl := *(*unsafe.Pointer)(args)
	getAddl := *(*uintptr)(unsafe.Add(vtbl, 6*unsafe.Sizeof(uintptr(0))))
	var coll *wmObjColl
	hr, _, _ := syscall.SyscallN(getAddl, uintptr(args), uintptr(unsafe.Pointer(&coll)))
	if hr != 0 || coll == nil {
		return 0
	}
	defer func() {
		_, _, _ = syscall.SyscallN(coll.vtbl.Release, uintptr(unsafe.Pointer(coll)))
	}()

	var count uint32
	_, _, _ = syscall.SyscallN(coll.vtbl.GetCount,
		uintptr(unsafe.Pointer(coll)), uintptr(unsafe.Pointer(&count)))
	if count == 0 || count > 10000 {
		return 0
	}

	paths := make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		var unk unsafe.Pointer
		hr, _, _ := syscall.SyscallN(coll.vtbl.GetValueAtIndex,
			uintptr(unsafe.Pointer(coll)), uintptr(i), uintptr(unsafe.Pointer(&unk)))
		if hr != 0 || unk == nil {
			continue
		}
		p := wmFileToPath(unk)
		if p != "" {
			paths = append(paths, p)
		}
	}

	if len(paths) == 0 {
		wvLog("附加对象里没解析出路径（count=%d）", count)
		return 0
	}
	wvLog("附加对象解析出 %d 项，首项=%s", len(paths), paths[0])
	if wvInst != nil {
		wvInst.givePaths(paths)
	}
	return 0
}

// wmFileToPath 把 IUnknown* 当成 ICoreWebView2File 取出路径，并释放引用。
func wmFileToPath(unk unsafe.Pointer) string {
	vtbl := *(*unsafe.Pointer)(unk)
	queryInterface := *(*uintptr)(vtbl)
	var f *wmFile
	hr, _, _ := syscall.SyscallN(queryInterface,
		uintptr(unk),
		uintptr(unsafe.Pointer(wmFileIID)),
		uintptr(unsafe.Pointer(&f)))
	if hr != 0 || f == nil {
		// 不是文件对象（可能是别的 JS 对象），释放掉 GetValueAtIndex 给的引用
		release := *(*uintptr)(unsafe.Add(vtbl, 2*unsafe.Sizeof(uintptr(0))))
		_, _, _ = syscall.SyscallN(release, uintptr(unk))
		return ""
	}
	defer func() {
		_, _, _ = syscall.SyscallN(f.vtbl.Release, uintptr(unsafe.Pointer(f)))
	}()

	var p *uint16
	hr, _, _ = syscall.SyscallN(f.vtbl.GetPath,
		uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(&p)))
	if hr != 0 || p == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(p))
	return syscall.UTF16ToString((*[1 << 16]uint16)(unsafe.Pointer(p))[:])
}

// getCoreWebView2 从 Controller 取 ICoreWebView2（Controller 没导出这个方法）。
func getCoreWebView2(ctrl *edge.ICoreWebView2Controller) unsafe.Pointer {
	vtbl := *(*unsafe.Pointer)(unsafe.Pointer(ctrl))
	getCore := *(*uintptr)(unsafe.Add(vtbl, 25*unsafe.Sizeof(uintptr(0))))
	var wv unsafe.Pointer
	hr, _, _ := syscall.SyscallN(getCore,
		uintptr(unsafe.Pointer(ctrl)), uintptr(unsafe.Pointer(&wv)))
	if hr != 0 || wv == nil {
		wvLog("GetCoreWebView2 失败 hr=0x%X", uint32(hr))
		return nil
	}
	return wv
}

// installDropMessageHandler 挂一个专门收附加对象的消息处理器。
// 普通消息仍由 go-webview2 的 MessageCallback 交给 onMessage，两边互不干扰。
func installDropMessageHandler(ctrl *edge.ICoreWebView2Controller) {
	if ctrl == nil {
		return
	}
	wv := getCoreWebView2(ctrl)
	if wv == nil {
		return
	}
	if wmHandlerObj == nil {
		wmHandlerObj = &wmHandler{vtbl: &wmHandlerFn}
	}
	vtbl := *(*unsafe.Pointer)(wv)
	addRecv := *(*uintptr)(unsafe.Add(vtbl, 34*unsafe.Sizeof(uintptr(0))))
	var token int64
	hr, _, _ := syscall.SyscallN(addRecv,
		uintptr(wv),
		uintptr(unsafe.Pointer(wmHandlerObj)),
		uintptr(unsafe.Pointer(&token)))
	if hr != 0 {
		wvLog("AddWebMessageReceived 失败 hr=0x%X", uint32(hr))
		return
	}
	wvLog("已挂上带附加对象的消息处理器（token=%d）", token)
}

// givePaths 把一批真实路径交给页面（复用 addPaths），并提示条数。
func (g *wvGUI) givePaths(paths []string) {
	raw, err := json.Marshal(paths)
	if err != nil {
		return
	}
	js := fmt.Sprintf("(function(){var a=%s;if(window.addPaths){addPaths(a);}"+
		"try{toast('拖进来 '+a.length+' 项','good');}catch(e){}return a.length;})()", string(raw))
	g.evalJS(js)
}

// dropCtrl4 是 ICoreWebView2Controller4 的最小投影，只用到 AllowExternalDrop。
// 手写 vtable 偏移是没办法的事：vendored 的 go-webview2 只生成到 Controller2，
// 没有 Controller4 的绑定，而关掉 WebView2 自带拖放必须走这个接口。
type dropCtrl4 struct {
	vtbl *dropCtrl4Vtbl
}

type dropCtrl4Vtbl struct {
	// IUnknown
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	// ...ICoreWebView2Controller 到 Controller3 的方法（本文件不使用）...
	_ [33]uintptr
	// ICoreWebView2Controller4 自有方法，vtbl 索引 36 / 37
	GetAllowExternalDrop uintptr
	PutAllowExternalDrop uintptr
}

// enableExternalDrop 让 WebView2 自己接外部拖放（AllowExternalDrop=true），
// 页面里就能收到标准的 HTML5 drop 事件。
//
// 为什么不再走「关掉它 + 自己在父窗口 RegisterDragDrop」那条路：
//   - Chromium 在 Chrome_WidgetWin_1（属于 msedgewebview2.exe 进程）注册了
//     自己的 IDropTarget，DoDragDrop 沿父链查找时**停在第一个注册者**上；
//   - 我们把 AllowExternalDrop 设成 false，它返回 DROPEFFECT_NONE，
//     于是光标变成禁止符号，OLE 也不会继续向上找我们的目标；
//   - 那个窗口在别的进程里，撤不掉也子类化不了（RevokeDragDrop 返回
//     DRAGDROP_E_NOTREGISTERED），HTTRANSPARENT 覆盖层同样不行 ——
//     WindowFromPoint 会跳过它，OLE 命中不到。
// 所以唯一稳的路是让 Chromium 自己接住拖放，我们只负责从页面拿路径。
func enableExternalDrop(ctrl *edge.ICoreWebView2Controller) {
	if ctrl == nil {
		wvLog("enableExternalDrop: controller 是 nil")
		return
	}
	iid := edge.NewGUID("{97D418D5-A426-4E49-A151-E1A10F327D9E}")

	// edge 把 vtbl 字段藏成了私有，这里从对象头取出 vtable 指针，
	// 第 0 项就是 IUnknown.QueryInterface。
	vtblPtr := *(*unsafe.Pointer)(unsafe.Pointer(ctrl))
	queryInterface := *(*uintptr)(vtblPtr)

	var c4 *dropCtrl4
	hr, _, _ := syscall.SyscallN(
		queryInterface,
		uintptr(unsafe.Pointer(ctrl)),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&c4)),
	)
	if int32(hr) < 0 || c4 == nil {
		// 老运行时没有 Controller4，静默跳过。
		wvLog("没有 ICoreWebView2Controller4（hr=0x%X），无法设置外部拖放", uint32(hr))
		return
	}
	defer syscall.SyscallN(c4.vtbl.Release, uintptr(unsafe.Pointer(c4)))
	// put_AllowExternalDrop(TRUE)
	hr2, _, _ := syscall.SyscallN(c4.vtbl.PutAllowExternalDrop, uintptr(unsafe.Pointer(c4)), 1)
	if int32(hr2) < 0 {
		wvLog("PutAllowExternalDrop(true) 失败 hr=0x%X", uint32(hr2))
		return
	}
	wvLog("已打开 WebView2 自带拖放（AllowExternalDrop=true）")
}

// dragTick 把窗口摆到「鼠标当前位置 + 按下时的偏移」上。
// 用定时器而不是等页面 mousemove：鼠标拖出窗口范围后页面收不到事件，
// 窗口会卡在半路。轮询光标位置则不受窗口边界影响。
func (g *wvGUI) dragTick() {
	if !g.dragging {
		return
	}
	// 最大化时先还原（和系统标题栏拖动的手感一致）。
	if g.isMaximized() {
		wvpSendMessageW.Call(g.hwnd, wmSysCommand, 0xF120, 0) // SC_RESTORE
	}
	var pt wvPoint
	wvpGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// 左键已经松开就停：页面可能因为鼠标移出窗口而收不到 mouseup。
	if state, _, _ := wvpGetAsyncKeyState.Call(vkLButton); state&0x8000 == 0 {
		g.stopDrag()
		return
	}
	x := pt.X + g.dragDX
	y := pt.Y + g.dragDY
	wvpSetWindowPos.Call(g.hwnd, 0,
		uintptr(int32(x)), uintptr(int32(y)), 0, 0,
		swpNoZOrder|swpNoActivate|swpNoSize)
}

// stopDrag 结束拖动并停掉轮询定时器。
func (g *wvGUI) stopDrag() {
	if !g.dragging {
		return
	}
	g.dragging = false
	wvpKillTimer.Call(g.hwnd, timerDrag)
}

func (g *wvGUI) isMaximized() bool {
	r, _, _ := wvpIsZoomed.Call(g.hwnd)
	return r != 0
}

// wvDpiFor 取窗口所在显示器的 DPI（96=100%，192=200%）。
func wvDpiFor(hwnd uintptr) int32 {
	if r, _, _ := wvpGetDpiForWindow.Call(hwnd); r != 0 {
		return int32(r)
	}
	return 96
}

func (g *wvGUI) dpi() int32 { return wvDpiFor(g.hwnd) }

// resizeBorder 是窗口边缘可拖动缩放的热区宽度（物理像素，随 DPI 缩放）。
func (g *wvGUI) resizeBorder() int32 {
	b := int32(6 * int64(g.dpi()) / 96)
	if b < 6 {
		b = 6
	}
	if b > 18 {
		b = 18
	}
	return b
}

// applyInitialSize 把 1280×860 DIP 换算成物理像素，并限制在当前显示器工作区内
// （裁到工作区时仍不低于 940×620 DIP 的最小可布局尺寸；屏幕本身更小时以工作区为准）。
func (g *wvGUI) applyInitialSize() {
	dpi := g.dpi()
	if dpi <= 0 {
		dpi = 96
	}
	var mi wvMonitorInfo
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	mon, _, _ := wvpMonitorFromWindow.Call(g.hwnd, 2) // MONITOR_DEFAULTTONEAREST
	if mon != 0 {
		wvpGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
	}
	workW, workH := mi.RcWork.w(), mi.RcWork.h()
	if workW <= 0 || workH <= 0 {
		return
	}
	scale := func(dip int32) int32 { return int32(int64(dip) * int64(dpi) / 96) }
	w, h := scale(1280), scale(860)
	margin := scale(20)
	if maxW := workW - margin*2; maxW > 0 && w > maxW {
		w = maxW
	}
	if maxH := workH - margin*2; maxH > 0 && h > maxH {
		h = maxH
	}
	if minW := scale(940); w < minW {
		w = minW
	}
	if minH := scale(620); h < minH {
		h = minH
	}
	if w > workW {
		w = workW
	}
	if h > workH {
		h = workH
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	x := mi.RcWork.Left + (workW-w)/2
	y := mi.RcWork.Top + (workH-h)/2
	wvpSetWindowPos.Call(g.hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNoZOrder|swpNoActivate)
	openLog("applyInitialSize dpi=%d work=%dx%d window=%dx%d", dpi, workW, workH, w, h)
}

func (g *wvGUI) evalJS(js string) {
	if g.chromium != nil {
		g.chromium.Eval(js)
	}
}

// resizeWebView 把 WebView2 铺满整个客户区（窗口不能有可见边距）。
// 边框缩放由页面边缘事件触发原生 WM_NCLBUTTONDOWN 缩放循环，见 onMessage 的 "resize"。
func (g *wvGUI) resizeWebView() {
	if g.chromium == nil {
		return
	}
	g.chromium.Resize()
	if wvDebugSize {
		// 让页面自己报视口尺寸：物理客户区和 CSS 视口对不上就是 DPI 缩放问题。
		g.chromium.Eval("(function(){var el=document.documentElement,b=document.body;var worst=null,mw=0;document.querySelectorAll('*').forEach(function(n){var r=n.getBoundingClientRect();if(r.right>mw){mw=r.right;worst=n.tagName+'.'+n.className;}});window.chrome.webview.postMessage(JSON.stringify({cmd:'diag',iw:window.innerWidth,sw:el.scrollWidth,bw:b.scrollWidth,worst:worst,mw:Math.round(mw)}));})()")
		var cr wvRect
		wvpGetClientRect.Call(g.hwnd, uintptr(unsafe.Pointer(&cr)))
		var wr wvRect
		wvpGetWindowRect.Call(g.hwnd, uintptr(unsafe.Pointer(&wr)))
		log.Printf("[wv2] size client=%dx%d window=%dx%d",
			cr.Right-cr.Left, cr.Bottom-cr.Top, wr.Right-wr.Left, wr.Bottom-wr.Top)
	}
}

func wvWndProc(hwnd uintptr, msg uint32, wp uintptr, lp unsafe.Pointer) uintptr {
	wvMu.Lock()
	g := wvInst
	wvMu.Unlock()

	switch msg {
	case wmEraseBkgnd:
		// 不擦背景，避免闪一下白
		return 1

	case wmNCCalcSize:
		// 整个窗口都当客户区：WS_THICKFRAME 只为保留贴边/缩放能力，
		// 不能再让系统画出 6px 宽的标题栏/缩放边框（否则顶部会露出一圈黑边）。
		// 非最大化时不动矩形直接返回 0；最大化时按显示器工作区修正，避免盖住任务栏。
		if wp != 0 {
			if g != nil && g.isMaximized() {
				var mi wvMonitorInfo
				mi.CbSize = uint32(unsafe.Sizeof(mi))
				mon, _, _ := wvpMonitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
				wvpGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
				// lp 指向 NCCALCSIZE_PARAMS，前 4 个 int32 是目标矩形
				rg := (*[4]int32)(lp)
				rg[0] = mi.RcWork.Left
				rg[1] = mi.RcWork.Top
				rg[2] = mi.RcWork.Right
				rg[3] = mi.RcWork.Bottom
			}
			return 0
		}
		return 0

	case wmGetMinMax:
		// 限制最小尺寸，太小了布局会挤坏
		if lp != nil {
			mmi := (*wvMinMaxInfo)(lp)
			dpi := wvDpiFor(hwnd)
			mmi.PtMinTrackSize.X = int32(int64(940) * int64(dpi) / 96)
			mmi.PtMinTrackSize.Y = int32(int64(620) * int64(dpi) / 96)
		}
		return 0

	case wmNCHitTest:
		// 无边框窗口要自己做命中测试：四边和四角留给系统缩放，其余当客户区
		if g == nil {
			break
		}
		if g.isMaximized() {
			return 1 // HTCLIENT
		}
		sx := int32(int16(uintptr(lp) & 0xFFFF))
		sy := int32(int16((uintptr(lp) >> 16) & 0xFFFF))
		var r wvRect
		wvpGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		b := g.resizeBorder()
		l := sx < r.Left+b
		rr := sx >= r.Right-b
		t := sy < r.Top+b
		bb := sy >= r.Bottom-b
		switch {
		case t && l:
			return htTopLeft
		case t && rr:
			return htTopR
		case bb && l:
			return htBotLeft
		case bb && rr:
			return htBotR
		case l:
			return htLeft
		case rr:
			return htRight
		case t:
			return htTop
		case bb:
			return htBottom
		}
		return 1

	case wmSize:
		// 窗口尺寸变化后让页面重新报一次视口，确认 WebView2 真的跟着变了。
		if g != nil {
			g.resizeWebView()
		}
		return 0

	case wmTimer:
		if g != nil && wp == timerResize {
			g.resizeWebView()
			wvpKillTimer.Call(hwnd, timerResize)
		}
		if g != nil && wp == timerDrag {
			g.dragTick()
		}
		return 0

	case wmDropFiles:
		if g != nil {
			g.dropFiles(wp)
		}
		return 0

	case wmClose:
		if g != nil && g.chromium != nil {
			g.chromium.Release()
			g.chromium = nil
		}
		wvpDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		wvMu.Lock()
		if wvInst == g {
			wvInst = nil
		}
		wvMu.Unlock()
		wvpPostQuitMessage.Call(0)
		return 0

	case wmSysCommand:
		// 拖动/缩放结束后补一次 resize，因为拖动期间窗口尺寸变化会滞后
		r, _, _ := wvpDefWindowProcW.Call(hwnd, uintptr(msg), wp, uintptr(lp))
		if g != nil {
			wvpSetTimer.Call(hwnd, timerResize, 30, 0)
		}
		return r

	case wmActivate, wmSetFocus:
		if g != nil && g.chromium != nil {
			g.chromium.Focus()
		}
	}

	r, _, _ := wvpDefWindowProcW.Call(hwnd, uintptr(msg), wp, uintptr(lp))
	return r
}

// webViewDataDir 返回 WebView2 的数据目录。
// 必须可写——默认的 %AppData% 在某些环境下写不了，会让 controller 返回 nil 并崩溃。
func webViewDataDir() string {
	// 优先 exe 同目录下的 wv2data（便携版行为，拷走 exe 也能用）
	exe, err := os.Executable()
	if err == nil {
		d := filepath.Join(filepath.Dir(exe), "fishsend-webview2")
		if err := os.MkdirAll(d, 0o755); err == nil {
			if probeWritable(d) {
				return d
			}
		}
	}
	if base, err := os.UserCacheDir(); err == nil {
		d := filepath.Join(base, "FishSend", "webview2")
		if err := os.MkdirAll(d, 0o755); err == nil {
			return d
		}
	}
	d := filepath.Join(os.TempDir(), "FishSend-webview2")
	_ = os.MkdirAll(d, 0o755)
	return d
}

func probeWritable(dir string) bool {
	f := filepath.Join(dir, ".fs-write-probe")
	if err := os.WriteFile(f, []byte("ok"), 0o644); err != nil {
		return false
	}
	_ = os.Remove(f)
	return true
}

// 让编译器别抱怨未使用的导入
var _ = fmt.Sprintf
var _ = http.StatusOK
var _ = windows.Handle(0)

// logRect 打印窗口与客户区尺寸，排查"窗口被缩成一条"这类问题。
func logRect(tag string, hwnd uintptr) {
	if !wvDebugSize {
		return
	}
	var cr, wr wvRect
	wvpGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	wvpGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	log.Printf("[wv2] %s window=%dx%d at %d,%d client=%dx%d",
		tag, wr.Right-wr.Left, wr.Bottom-wr.Top, wr.Left, wr.Top,
		cr.Right-cr.Left, cr.Bottom-cr.Top)
}
