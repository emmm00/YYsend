//go:build windows

package main

import (
	"os"
	"syscall"
)

var (
	consoleKernel32       = syscall.NewLazyDLL("kernel32.dll")
	procAttachConsole     = consoleKernel32.NewProc("AttachConsole")
)

const attachParentProcess = ^uintptr(0) // (DWORD)-1

// attachParentConsole 把 GUI 子系统的 exe 接回启动它的控制台，
// 这样同一个 exe 既是双击即用的窗口程序，也能在命令行里正常输出。
func attachParentConsole() {
	r, _, _ := procAttachConsole.Call(attachParentProcess)
	if r == 0 {
		return
	}
	// 重新绑定 stdout / stderr，让 fmt.Printf 有地方可写。
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = f
		os.Stderr = f
	}
}

// detachConsole 保留给关窗退出路径；当前不主动断开，避免影响父控制台。
func detachConsole() {}
