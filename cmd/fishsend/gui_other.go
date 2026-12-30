//go:build !windows

package main

// 原生窗口只在 Windows 下实现；其他平台退回到「只开服务 + 浏览器」。
func runGUI(a *app, url string) bool { return false }

// runGDIGUI 只在 Windows 下存在，非 Windows 平台给个空桩保持符号一致。
func runGDIGUI(a *app, url string) bool { return false }