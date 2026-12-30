//go:build windows && !fishsendgdi

package main

// 老 GDI 界面没编进来时（默认情况）给个桩，让 gui_entry_windows.go 的回退分支能编译。
// 想用老界面就带 -tags fishsendgdi 重新编译。

func runGDIGUI(a *app, url string) bool { return false }
