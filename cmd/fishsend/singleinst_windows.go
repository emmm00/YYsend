//go:build windows && fishsendgdi

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// 这个文件解决两个「点了没反应」的死胡同：
//  1. 已经有一个实例在跑，用户又双击一次 —— 原实现会去绑端口，失败直接 os.Exit(1)。
//     而 GUI 子系统没有控制台，用户什么都看不到。现在改成把已有窗口叫到前台。
//  2. 其他致命错误（端口被别的程序占用、配置坏了）—— 弹一个原生消息框，不能静默退出。
//
// 注意：pMessageBoxW 已在 gui_windows.go 里声明，这里复用 msgBox 和既有 proc。

var (
	user32si   = syscall.NewLazyDLL("user32.dll")
	kernel32si = syscall.NewLazyDLL("kernel32.dll")

	pFindWindowW      = user32si.NewProc("FindWindowW")
	pShowWindowSI     = user32si.NewProc("ShowWindow")
	pSetForegroundWnd = user32si.NewProc("SetForegroundWindow")
	pIsIconic         = user32si.NewProc("IsIconic")
	pCreateMutexW     = kernel32si.NewProc("CreateMutexW")
	pSetLastError     = kernel32si.NewProc("SetLastError")

	guiClassName = "FishSendNativeWindow"
)

const (
	swRestore       = 9
	mbIconError     = 0x00000010
	mbIconWarning   = 0x00000030
	mbIconInfo      = 0x00000040
	mbTopMost       = 0x00040000
	mbSetForeground = 0x00010000
	errAlreadyExist = 183 // ERROR_ALREADY_EXISTS
)

// guiMutex 持有到进程结束，防止被 GC 回收。
var guiMutex uintptr

// claimSingleInstance 尝试拿到单实例锁。
// 返回 true 表示这是第一个实例，可以继续启动；
// 返回 false 表示已有实例在跑，且已经尽力把它的窗口叫到前台了。
func claimSingleInstance() bool {
	// CreateMutexW 新建成功时不会把 last error 清零，拿到的是上一次残留的值。
	// 不先清零就会把「刚创建成功」误判成「已存在」——那样每次双击都把窗口弹一次却不启动服务。
	pSetLastError.Call(0)

	name, _ := syscall.UTF16PtrFromString("Local\\FishSend_SingleInstance_v1")
	h, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		// 连锁都建不出来（极端情况），放行，别把用户堵在门外。
		return true
	}
	guiMutex = h
	// 提权重启前要靠 shared_windows.go 的 releaseSingleInstance 放锁，
	// 所以这把句柄也得登记到那边去。
	keepMutexAlive = h
	if errCode, ok := err.(syscall.Errno); ok && errCode == errAlreadyExist {
		focusExistingWindow()
		return false
	}
	return true
}

// focusExistingWindow 找到已运行实例的窗口，还原并置顶。
func focusExistingWindow() {
	cls, _ := syscall.UTF16PtrFromString(guiClassName)
	hwnd, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	if hwnd == 0 {
		// 窗口还没建出来（正在启动中），稍等再试几次。
		for i := 0; i < 20; i++ {
			time.Sleep(100 * time.Millisecond)
			hwnd, _, _ = pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
			if hwnd != 0 {
				break
			}
		}
	}
	if hwnd == 0 {
		fatalBox("FishSend 已经在运行中，但没有找到它的窗口。\n\n请打开任务管理器，结束 fishsend.exe 后重新双击。", mbIconWarning)
		return
	}
	if iconic, _, _ := pIsIconic.Call(hwnd); iconic != 0 {
		pShowWindowSI.Call(hwnd, swRestore)
	}
	pSetForegroundWnd.Call(hwnd)
}

// fatalBox 在 GUI 子系统下也要让用户看到错误，否则表现就是「点了没反应」。
// 同时把错误写进日志文件 —— 弹框会随程序退出而消失，日志留下来才能事后查。
func fatalBox(text string, icon uint32) {
	logFatal(text)
	msgBox(0, text, "FishSend", icon|mbOK|mbTopMost|mbSetForeground)
}

// logFatal 把致命错误追加到 exe 同目录的 fishsend-error.log。
func logFatal(text string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	path := filepath.Join(filepath.Dir(exe), "fishsend-error.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s\n", time.Now().Format("2006-01-02 15:04:05"), strings.ReplaceAll(text, "\n", " | "))
}

const mbOK = 0 // MB_OK

// keepMutexAlive 只是让 guiMutex 被引用，避免编译器把它当成无用变量，
// 同时明确表达「这个句柄要活到进程结束」的意图。
func keepMutexAlive() uintptr { return guiMutex }
