//go:build !windows

package main

// 非 Windows 平台没有完整性级别这回事：xdg-open 不受 UIPI 约束。
// 这里全部返回「一切正常」，让界面走跟 Medium 一样的路径。

import "fmt"

const relocateSubcmd = "__relocate"

const elevateSubcmd = "__elevated"

func relaunchElevated() bool { return false }

func tokenIntegrity() uint32 { return 0 }

func integrityName(rid uint32) string { return "不适用" }

func explorerBlocked() bool { return false }

func installDir() string { return "" }

func alreadyInstalled() bool { return true }

func requestRelocate() error {
	return fmt.Errorf("只有 Windows 版需要搬家修复")
}

func runRelocate(dst string) int { return 0 }
