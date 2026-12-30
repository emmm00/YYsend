//go:build windows

package main

// 窗口入口。默认走 WebView2（现代界面，可自由缩放、半透明、卡通插画风格）。
// 设 FISHSEND_GDI=1 可以切回老的 GDI 原生界面（需要 -tags fishsendgdi 编译）。

import (
	"log"
	"os"
)

// runGUI 起窗口，阻塞到用户关窗。返回 false 表示窗口没建起来。
func runGUI(a *app, url string) bool {
	if os.Getenv("FISHSEND_GDI") == "1" {
		return runGDIGUI(a, url)
	}
	dataDir := webViewDataDir()
	log.Printf("[wv2] 数据目录: %s", dataDir)
	openLog("runGUI 开始 dataDir=%s", dataDir)
	if runWebViewGUI(a, url, dataDir) {
		return true
	}
	// WebView2 起不来（运行时缺失/被策略禁用）时别让用户对着空屏发呆，
	// 退回原生界面至少能用。原生界面也不行的话，把失败写进 error 日志再弹框。
	log.Printf("[wv2] WebView2 不可用，回退到原生界面")
	openLog("runGUI WebView2 失败，回退 runGDIGUI")
	ok := runGDIGUI(a, url)
	if !ok {
		openLog("runGUI runGDIGUI 也失败")
		logFatal("窗口创建失败：WebView2 和原生界面都没能建出来。详见 fishsend-open.log。")
	}
	return ok
}
