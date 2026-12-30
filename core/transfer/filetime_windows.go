//go:build windows

package transfer

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// setFileTimeOn 直接在已打开的句柄上设置 mtime，避免 os.Chtimes 为了改时间
// 再 open/close 一次文件（在海量小文件下是 ~75µs/文件的纯浪费）。
func setFileTimeOn(f *os.File, t time.Time) error {
	if f == nil {
		return os.ErrInvalid
	}
	ft := windows.NsecToFiletime(t.UnixNano())
	return windows.SetFileTime(windows.Handle(f.Fd()), nil, nil, &ft)
}
