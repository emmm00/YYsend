//go:build !windows

package main

import (
	"fmt"
	"os/exec"
	"runtime"
)

// openURLInBrowser 用系统默认浏览器打开一个 URL（独立窗口展示备份管理页）。
func openURLInBrowser(url string) error {
	bin := "xdg-open"
	if runtime.GOOS == "darwin" {
		bin = "open"
	}
	if err := exec.Command(bin, url).Start(); err != nil {
		return fmt.Errorf("打开浏览器失败：%w", err)
	}
	return nil
}
