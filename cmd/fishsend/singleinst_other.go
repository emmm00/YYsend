//go:build !windows && fishsendgdi

package main

// 非 Windows 平台没有单实例锁和原生消息框，全部退化为「直接允许启动」。
func claimSingleInstance() bool { return true }

func focusExistingWindow() {}

func fatalBox(text string, icon uint32) {
	println("YYsend:", text)
}

const (
	mbIconError   = 0x10
	mbIconWarning = 0x30
	mbIconInfo    = 0x40
	mbOK          = 0
)
