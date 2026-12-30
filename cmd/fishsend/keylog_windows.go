//go:build windows && fishsendgdi

package main

// 键盘输入的调试日志。默认关闭，设 FISHSEND_KEYLOG=1 才写文件，
// 用来确认按键消息到底有没有到达窗口——GUI 是 windowsgui 子系统，
// 没控制台可看，只能落文件。

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	keylogEnabled = os.Getenv("FISHSEND_KEYLOG") == "1"
	keylogMu      sync.Mutex
	keylogOnce    sync.Once
	keylogPath    string
)

func keylogSetup() {
	keylogOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		keylogPath = filepath.Join(filepath.Dir(exe), "fishsend-keys.log")
	})
}

func keylog(msg string) {
	if !keylogEnabled {
		return
	}
	keylogSetup()
	if keylogPath == "" {
		return
	}
	keylogMu.Lock()
	defer keylogMu.Unlock()
	f, err := os.OpenFile(keylogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("15:04:05.000"), msg)
	f.Close()
}
