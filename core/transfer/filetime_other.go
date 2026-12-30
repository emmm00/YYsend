//go:build !windows

package transfer

import (
	"os"
	"time"
)

// setFileTimeOn 在非 Windows 平台上没有等价的高效路径，直接调用 os.Chtimes。
func setFileTimeOn(f *os.File, t time.Time) error {
	if f == nil {
		return os.ErrInvalid
	}
	return os.Chtimes(f.Name(), t, t)
}
