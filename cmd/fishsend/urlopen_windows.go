//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

// openURLInBrowser 用系统默认浏览器打开一个 URL（独立窗口展示备份管理页）。
func openURLInBrowser(url string) error {
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	u, err := syscall.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	ret, _, e := procExShellExec.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(u)), 0, 0, 1)
	if ret <= 32 {
		return fmt.Errorf("ShellExecuteW 返回 %d: %v", ret, e)
	}
	return nil
}
