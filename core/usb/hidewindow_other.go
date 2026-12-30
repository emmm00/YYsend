//go:build !windows

package usb

import "os/exec"

// hideChildWindow 非 Windows 平台没有控制台窗口问题，什么都不做。
func hideChildWindow(cmd *exec.Cmd) {}
