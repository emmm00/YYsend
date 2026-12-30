//go:build windows && fishsendgdi

package main

// GUI 专用的小工具：本机地址、确认对话框、体积格式化、剪贴板取文件、任务栏闪动。

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"fishsend/core/discovery"
)

var (
	pOpenClipboard    = user32.NewProc("OpenClipboard")
	pCloseClipboard   = user32.NewProc("CloseClipboard")
	pGetClipboardData = user32.NewProc("GetClipboardData")
	pIsClipboardFmt   = user32.NewProc("IsClipboardFormatAvailable")
	pFlashWindowEx    = user32.NewProc("FlashWindowEx")
)

// localIPv4s 是本机所有可用 IPv4，界面显示一行。
func localIPv4s() []string {
	return discovery.LocalIPv4s()
}

// clipboardFiles 读剪贴板里的文件列表。
//
// 在资源管理器里 Ctrl+C 一组文件后，剪贴板里是 CF_HDROP，正好可以直接拿路径，
// 比让用户再点一次「选文件」快得多。拿不到就返回 nil，不报错——剪贴板里是文字
// 或图片是很正常的事，不该弹框。
func clipboardFiles() []string {
	const cfHDrop = 15
	if ok, _, _ := pIsClipboardFmt.Call(cfHDrop); ok == 0 {
		return nil
	}
	if r, _, _ := pOpenClipboard.Call(0); r == 0 {
		return nil
	}
	defer pCloseClipboard.Call()

	h, _, _ := pGetClipboardData.Call(cfHDrop)
	if h == 0 {
		return nil
	}
	// DragQueryFileW(hDrop, 0xFFFFFFFF, nil, 0) 返回文件个数。
	n, _, _ := pDragQueryFileW.Call(h, 0xFFFFFFFF, 0, 0)
	count := int(n)
	if count <= 0 || count > 10000 {
		return nil
	}
	out := make([]string, 0, count)
	buf := make([]uint16, 1024)
	for i := 0; i < count; i++ {
		got, _, _ := pDragQueryFileW.Call(h, uintptr(i), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if got == 0 {
			continue
		}
		p := syscall.UTF16ToString(buf[:got])
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// clipboardTextPaths 把剪贴板里的纯文本按行拆成路径（一行一个）。
//
// 有些用户习惯直接把路径文本贴进来，这个兜底比什么都不做强。
func clipboardTextPaths() []string {
	const cfUnicodeText = 13
	if ok, _, _ := pIsClipboardFmt.Call(cfUnicodeText); ok == 0 {
		return nil
	}
	if r, _, _ := pOpenClipboard.Call(0); r == 0 {
		return nil
	}
	defer pCloseClipboard.Call()

	h, _, _ := pGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return nil
	}
	// 全局内存句柄要 GlobalLock 才能读。
	pGlobalLock := kernel32.NewProc("GlobalLock")
	pGlobalUnlock := kernel32.NewProc("GlobalUnlock")
	ptr, _, _ := pGlobalLock.Call(h)
	if ptr == 0 {
		return nil
	}
	defer pGlobalUnlock.Call(h)
	// 逐字符读，遇到 0 结束。上限 64K 字符，路径列表不可能更长。
	// GlobalLock 返回的是 uintptr，直接转 *T 会被 go vet 判为 misuse，
	// 所以先取回 unsafe.Pointer 再切切片。
	raw := *(*unsafe.Pointer)(unsafe.Pointer(&ptr))
	view := unsafe.Slice((*uint16)(raw), 65536)
	var sb strings.Builder
	for _, c := range view {
		if c == 0 {
			break
		}
		sb.WriteRune(rune(c))
	}
	var out []string
	for _, ln := range strings.Split(sb.String(), "\n") {
		ln = strings.TrimSpace(ln)
		ln = strings.Trim(ln, "\"")
		if ln == "" {
			continue
		}
		// 必须是绝对路径才算，避免把随手复制的普通文字当路径。
		if !filepath.IsAbs(ln) {
			continue
		}
		out = append(out, ln)
	}
	return out
}

// flashTaskbar 让任务栏图标闪一下，提醒用户传输结束。
//
// 用户可能已经把窗口最小化去干别的了，传完了得有个动静。
func flashTaskbar(hwnd uintptr) {
	const (
		flashwStop  = 0x00000000
		flashwTray  = 0x00000002
		flashwTimer = 0x0000000C
	)
	type flashInfo struct {
		CbSize    uint32
		Hwnd      uintptr
		DwFlags   uint32
		UCount    uint32
		DwTimeout uint32
	}
	fi := flashInfo{
		Hwnd:      hwnd,
		DwFlags:   flashwTray | flashwTimer,
		UCount:    3,
		DwTimeout: 0,
	}
	fi.CbSize = uint32(unsafe.Sizeof(fi))
	pFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
}

// msgBoxYesNo 弹一个「确定/取消」框，用户点确定返回 true。
func msgBoxYesNo(hwnd uintptr, text, caption string) bool {
	const (
		mbYesNo       = 0x00000004
		mbIconQuestion = 0x00000020
		mbTopMost     = 0x00040000
		idYes         = 6
	)
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(caption)
	r, _, _ := pMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)),
		uintptr(mbYesNo|mbIconQuestion|mbTopMost))
	return int32(r) == idYes
}