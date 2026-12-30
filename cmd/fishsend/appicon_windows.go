//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

// 应用图标（方案 01「潮汐之 Y」）直接嵌进 exe，运行时释放到 %TEMP% 给
// LoadImageW 读取。这样无论是 WebView2 壳还是旧的 GDI 回退窗口，
// 任务栏/Alt+Tab 都显示 YYsend 图标，不依赖旁边的 .ico 文件还在不在。
//
//go:embed icon.ico
var appIconICO []byte

var (
	appIconOnce sync.Once
	appIconFile string
)

func appIconPath() string {
	appIconOnce.Do(func() {
		h := fnv.New32a()
		_, _ = h.Write(appIconICO)
		p := filepath.Join(os.TempDir(), fmt.Sprintf("YYsend-%08x.ico", h.Sum32()))
		if b, err := os.ReadFile(p); err != nil || len(b) != len(appIconICO) {
			_ = os.WriteFile(p, appIconICO, 0o644)
		}
		appIconFile = p
	})
	return appIconFile
}

// loadAppIcon returns an HICON loaded from the embedded ICO. small=true asks
// for the system small-icon size (title bar / Alt+Tab), otherwise the default
// large icon size (taskbar / window class).
func loadAppIcon(small bool) uintptr {
	p, err := syscall.UTF16PtrFromString(appIconPath())
	if err != nil {
		return 0
	}
	cx, cy := 0, 0
	const (
		imageIcon      = 1
		lrLoadFromFile = 0x10
		lrDefaultSize  = 0x40
	)
	fu := uintptr(lrLoadFromFile)
	if small {
		gsm := wvUser32.NewProc("GetSystemMetrics")
		a, _, _ := gsm.Call(49) // SM_CXSMICON
		b, _, _ := gsm.Call(50) // SM_CYSMICON
		cx, cy = int(a), int(b)
	} else {
		fu |= lrDefaultSize
	}
	h, _, _ := wvpLoadImageW.Call(0, uintptr(unsafe.Pointer(p)), imageIcon, uintptr(cx), uintptr(cy), fu)
	return h
}
