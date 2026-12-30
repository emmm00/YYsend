//go:build !windows

package main

// 非 Windows 平台没有键盘日志。

func keylog(msg string) {}
