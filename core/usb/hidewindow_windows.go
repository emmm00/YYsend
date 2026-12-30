//go:build windows

package usb

import (
	"os/exec"
	"syscall"
)

// hideChildWindow 给子进程设置 CREATE_NO_WINDOW，控制台子程序（adb.exe 等）
// 不会再弹黑色 cmd 框。见 usb.go adbCmd 的注释。
func hideChildWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
