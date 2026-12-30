//go:build windows

package main

// 这套原生小工具两套界面都要用：老 GDI 界面和新的 WebView2 界面。
// 所以不能跟着 gui_*.go 一起被 fishsendgdi 标签隔离掉。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32share   = syscall.NewLazyDLL("user32.dll")
	kernel32share = syscall.NewLazyDLL("kernel32.dll")

	shpMessageBoxW    = user32share.NewProc("MessageBoxW")
	shpFindWindowW    = user32share.NewProc("FindWindowW")
	shpShowWindow     = user32share.NewProc("ShowWindow")
	shpSetForeground  = user32share.NewProc("SetForegroundWindow")
	shpIsIconic       = user32share.NewProc("IsIconic")
	shpOpenClipboard  = user32share.NewProc("OpenClipboard")
	shpCloseClipboard = user32share.NewProc("CloseClipboard")
	shpGetClipboard   = user32share.NewProc("GetClipboardData")
	shpIsClipFmt      = user32share.NewProc("IsClipboardFormatAvailable")
	shpDragQueryFileW = shell32share.NewProc("DragQueryFileW")
	shpFlashWindowEx  = user32share.NewProc("FlashWindowEx")

	shpCreateMutexW = kernel32share.NewProc("CreateMutexW")
	shpSetLastError = kernel32share.NewProc("SetLastError")
	shpCloseHandle  = kernel32share.NewProc("CloseHandle")
)

var shell32share = syscall.NewLazyDLL("shell32.dll")

const (
	shSwRestore       = 9
	shMbOK            = 0x00000000
	shMbIconError     = 0x00000010
	shMbIconWarning   = 0x00000030
	shMbIconInfo      = 0x00000040
	shMbTopMost       = 0x00040000
	shMbSetForeground = 0x00010000
	shErrAlreadyExist = 183
)

// msgBoxShared 弹一个原生消息框。GUI 子系统下没有控制台，这是唯一能让用户看到错误的手段。
func msgBoxShared(hwnd uintptr, text, caption string, style uint32) {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(caption)
	shpMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), uintptr(style))
}

// fatalBox 在 GUI 子系统下也要让用户看到错误，否则表现就是「点了没反应」。
func fatalBox(text string, icon uint32) {
	logFatal(text)
	msgBoxShared(0, text, "YYsend", icon|shMbOK|shMbTopMost|shMbSetForeground)
}

// logFatal 把致命错误追加到 exe 同目录的 fishsend-error.log。
func logFatal(text string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	p := filepath.Join(filepath.Dir(exe), "fishsend-error.log")
	line := time.Now().Format("2006-01-02 15:04:05") + "  " + strings.ReplaceAll(text, "\n", " | ") + "\n"
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

// claimSingleInstance 保证同时只有一个实例在跑。
// 已经在跑的话把已有窗口叫到前台并返回 false。
func claimSingleInstance() bool {
	shpSetLastError.Call(0)
	name, _ := syscall.UTF16PtrFromString("FishSend.SingleInstance.v1")
	h, _, err := shpCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		// 拿不到互斥体不该把用户堵在门外
		return true
	}
	// CreateMutexW 新建成功时不会清 last error，所以必须靠上面先 SetLastError(0)
	if errno, ok := err.(syscall.Errno); ok && errno == shErrAlreadyExist {
		focusExistingWindow()
		return false
	}
	keepMutexAlive = h
	return true
}

// keepMutexAlive 持有互斥体句柄，进程退出时自动释放。
var keepMutexAlive uintptr

// releaseSingleInstance 主动放掉单实例互斥体。
// 提权重启前必须先放：提权后的新实例启动时会去抢同一把锁，
// 抢不到就当成「已经有实例在跑」，把旧窗口叫到前台然后自己退出。
func releaseSingleInstance() {
	if keepMutexAlive == 0 {
		return
	}
	shpCloseHandle.Call(keepMutexAlive)
	keepMutexAlive = 0
}

// focusWindowNow 试着把已运行实例的窗口叫到前台，立即返回是否找到。
// WebView2 界面的窗口类是 FishSendWebView2（gui_webview2_windows.go 的 wvClass），
// 老 GDI 界面才是 guiClassName；两套都找一遍，否则正常（WebView2）安装永远找不到。
func focusWindowNow() bool {
	for _, name := range []string{"FishSendWebView2", guiClassName} {
		cls, _ := syscall.UTF16PtrFromString(name)
		h, _, _ := shpFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
		if h != 0 {
			if r, _, _ := shpIsIconic.Call(h); r != 0 {
				shpShowWindow.Call(h, shSwRestore)
			}
			shpSetForeground.Call(h)
			return true
		}
	}
	return false
}

// focusExistingWindow 把已经运行的那个实例的窗口叫到前台。
func focusExistingWindow() {
	for i := 0; i < 20; i++ {
		if focusWindowNow() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	fatalBox("YYsend 已经在运行中，但没有找到它的窗口。\n\n请打开任务管理器，结束 fishsend.exe 后重新双击。", shMbIconWarning)
}

// clipboardFiles 读剪贴板里的文件列表。
// 在资源管理器里 Ctrl+C 一组文件后，剪贴板里是 CF_HDROP，正好可以直接拿路径。
func clipboardFiles() []string {
	const cfHDrop = 15
	if r, _, _ := shpOpenClipboard.Call(0); r == 0 {
		return nil
	}
	defer shpCloseClipboard.Call()

	h, _, _ := shpGetClipboard.Call(cfHDrop)
	if h == 0 {
		return nil
	}
	n, _, _ := shpDragQueryFileW.Call(h, 0xFFFFFFFF, 0, 0)
	if n == 0 || n > 10000 {
		return nil
	}
	out := make([]string, 0, n)
	buf := make([]uint16, 4096)
	for i := uintptr(0); i < n; i++ {
		ln, _, _ := shpDragQueryFileW.Call(h, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if ln == 0 || ln >= uintptr(len(buf)) {
			continue
		}
		out = append(out, syscall.UTF16ToString(buf[:ln]))
	}
	return out
}

// clipboardTextPaths 把剪贴板里的纯文本按行拆成路径（一行一个）。
func clipboardTextPaths() []string {
	const cfUnicodeText = 13
	if r, _, _ := shpOpenClipboard.Call(0); r == 0 {
		return nil
	}
	defer shpCloseClipboard.Call()

	h, _, _ := shpGetClipboard.Call(cfUnicodeText)
	if h == 0 {
		return nil
	}
	ptr, _, _ := kernel32share.NewProc("GlobalLock").Call(h)
	if ptr == 0 {
		return nil
	}
	defer kernel32share.NewProc("GlobalUnlock").Call(h)

	// 注意这里不能写 unsafe.Pointer(ptr)：ptr 是 Call 返回的 uintptr，
	// go vet 会报 possible misuse of unsafe.Pointer。
	raw := *(*unsafe.Pointer)(unsafe.Pointer(&ptr))
	view := unsafe.Slice((*uint16)(raw), 65536)
	s := syscall.UTF16ToString(view)

	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.Trim(strings.TrimSpace(line), `"`))
		if line != "" && filepath.IsAbs(line) {
			out = append(out, line)
		}
	}
	return out
}

// flashTaskbar 让任务栏图标闪一下，提醒用户传输结束。
func flashTaskbar(hwnd uintptr) {
	type flashInfo struct {
		CbSize    uint32
		Hwnd      uintptr
		DwFlags   uint32
		UCount    uint32
		DwTimeout uint32
	}
	const flashwTray = 0x00000002
	const flashwTimer = 0x00000004
	fi := flashInfo{CbSize: uint32(unsafe.Sizeof(flashInfo{})), Hwnd: hwnd, DwFlags: flashwTray | flashwTimer, UCount: 3, DwTimeout: 0}
	shpFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
}

var _ = atomic.Bool{}
var _ = fmt.Sprintf

// guiClassName 是窗口类名，单实例聚焦和 FindWindow 都靠它。
const guiClassName = "FishSendNativeWindow"

// 老代码用的是 mbIconXxx 这套名字，这里给个别名，省得 main.go 到处改。
const (
	mbIconError     = shMbIconError
	mbIconWarning   = shMbIconWarning
	mbIconInfo      = shMbIconInfo
	mbOK            = shMbOK
	mbTopMost       = shMbTopMost
	mbSetForeground = shMbSetForeground
)
