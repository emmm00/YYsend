//go:build windows

package main

import (
	"strings"
	"syscall"
	"unsafe"

	"github.com/sqweek/dialog"
)

var (
	comdlg32            = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFileName = comdlg32.NewProc("GetOpenFileNameW")
)

// openFileNameW 是 Win32 OPENFILENAMEW 的 x64 布局。
// 指针字段必须落在 8 字节边界，所以结构体里显式补了 padding。
type openFileNameW struct {
	StructSize        uint32
	_                 uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	_                 uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	_                 uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LcustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        uintptr
	DwReserved        uint32
	FlagsEx           uint32
}

const (
	ofnNoChangeDir   = 0x00000008
	ofnAllowMultiSel = 0x00000200
	ofnPathMustExist = 0x00000800
	ofnFileMustExist = 0x00001000
	ofnExplorer      = 0x00080000
)

// pickFiles 弹出系统「打开文件」对话框，支持多选，返回绝对路径列表。
// 用户点取消返回 (nil, nil)。
func pickFiles() ([]string, error) {
	buf := make([]uint16, 64*1024) // 多选结果是多段 NUL 分隔字符串，缓冲要给够
	title, _ := syscall.UTF16PtrFromString("选择要发送的文件")

	ofn := openFileNameW{
		LpstrFile:  &buf[0],
		NMaxFile:   uint32(len(buf)),
		LpstrTitle: title,
		Flags:      ofnExplorer | ofnAllowMultiSel | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir,
	}
	ofn.StructSize = uint32(unsafe.Sizeof(ofn))

	r, _, err := procGetOpenFileName.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		if errno, ok := err.(syscall.Errno); ok && errno != 0 {
			return nil, errno
		}
		return nil, nil // 用户取消
	}
	return parseOpenResult(buf), nil
}

// parseOpenResult 解析 GetOpenFileNameW 回填的缓冲：
//   - 单选：整个缓冲就是一个完整路径
//   - 多选：`目录\0文件名1\0文件名2\0\0`，需要把目录拼回去
func parseOpenResult(buf []uint16) []string {
	var parts []string
	start := 0
	for i, c := range buf {
		if c != 0 {
			continue
		}
		if i == start {
			break // 连续两个 NUL，列表结束
		}
		parts = append(parts, syscall.UTF16ToString(buf[start:i]))
		start = i + 1
	}
	if len(parts) <= 1 {
		return parts
	}
	dir := strings.TrimRight(parts[0], `\`)
	out := make([]string, 0, len(parts)-1)
	for _, name := range parts[1:] {
		out = append(out, dir+`\`+name)
	}
	return out
}

// pickDir 选文件夹：用成熟库（走现代 IFileOpenDialog），省得手写 COM。
func pickDir() (string, error) {
	dir, err := dialog.Directory().Title("选择要发送的文件夹").Browse()
	if err == dialog.ErrCancelled {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return dir, nil
}
