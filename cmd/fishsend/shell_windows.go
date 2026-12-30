//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	shell32            = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW  = shell32.NewProc("ShellExecuteW")
)

// openFolder 用系统默认方式打开一个文件夹（资源管理器）。
func openFolder(dir string) {
	verb, _ := syscall.UTF16PtrFromString("open")
	path, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return
	}
	procShellExecuteW.Call(0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(path)),
		0, 0, 1) // SW_SHOWNORMAL
}
