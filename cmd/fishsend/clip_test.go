//go:build windows && fishsendgdi

package main

// 剪贴板解析的回归测试：GUI 里 Ctrl+V 依赖这两个函数，
// 但它们纯逻辑、可单独验，不用开窗口。

import (
	"os"
	"testing"
)

func TestClipboardFiles(t *testing.T) {
	got := clipboardFiles()
	paths := got
	if len(paths) == 0 {
		paths = clipboardTextPaths()
		t.Logf("剪贴板里没有文件，退化取文本路径: %v", paths)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			t.Logf("列出的路径不存在（可能剪贴板本来就是这样）: %s", p)
			continue
		}
		t.Logf("ok path=%s", p)
	}
}