//go:build windows

package main

// 完整性级别（Mandatory Integrity Level）检测与「一键搬家」修复。
//
// ## 为什么需要这个文件
//
// 用户报过「点『打开接收目录』没反应」。排查结论：**不是打开逻辑写错了**，
// 而是进程跑在低完整性（Low）下，Windows 的 UIPI（用户界面特权隔离）禁止它
// 去驱动中等完整性（Medium）的资源管理器。于是所有「打开文件夹」的系统 API
// 一律被拒：
//
//	ShellExecuteW("explore", <目录>)          -> ret=5  SE_ERR_ACCESSDENIED
//	ShellExecuteW("open",    <目录>)          -> ret=5  SE_ERR_ACCESSDENIED
//	SHOpenFolderAndSelectItems                -> hr=0x80070005 E_ACCESSDENIED
//	Shell.Application.Explore()               -> 挂死 / 拒绝访问
//	explorer.exe 子进程                        -> 0xC0000142 STATUS_DLL_INIT_FAILED
//
// 为什么是 Low：进程完整性 = min(用户令牌 IL, exe 文件强制标签 IL)。
// 本程序的 exe 位于被 DSH 沙箱打上 `Mandatory Label\Low Mandatory Level`
// 标签的目录里（可用 `icacls fishsend.exe` 看到），所以无论谁来启动，
// 进程都是 Low。同目录下 `C:\Windows\explorer.exe` 没有标签 = Medium，
// 于是「Low 驱动 Medium」被 UIPI 挡住。
//
// ## 三层修复
//
//  1. 检测：启动时读自己的 IL（processIntegrity），暴露给界面。
//  2. 兜底：Low 时点「打开」不再假装成功，而是让界面打开**内嵌文件浏览器**
//     （/api/browse，纯 HTTP 读目录，完全不依赖 explorer），并把原因说清楚。
//  3. 根治：一键搬家 —— 用 runas 弹一次 UAC 拉起高完整性实例，把 exe 和
//     配置/历史一起拷到 %LOCALAPPDATA%\FishSend\（该目录没有 Low 标签），
//     并把开始菜单快捷方式改指向新位置。之后从快捷方式启动就是 Medium，
//     explorer API 全部恢复。
//
// 已实测：本机 Low 进程调用 ShellExecuteW("runas") 返回 42（成功），
// 提权后的进程是 High Mandatory Level 且 BUILTIN\Administrators 已启用，
// 所以第 3 步可行。

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"fishsend/core/usb"
)

// 注意 DLL 归属：GetCurrentProcess / CloseHandle 在 kernel32.dll，
// 而 OpenProcessToken / GetTokenInformation / GetSidSubAuthority* 全在 advapi32.dll。
// 挂错 DLL 的话 syscall.LazyProc.Call 会 panic
// （"Failed to find GetTokenInformation procedure in kernel32.dll"），
// 而这个 panic 发生在 HTTP handler 里 —— 表现为「/api/state 连上了却一个字节都不回」，
// 界面永远转圈。排查这个花了一轮，别再挂错。
var (
	kernel32il = syscall.NewLazyDLL("kernel32.dll")
	advapi32il = syscall.NewLazyDLL("advapi32.dll")

	procILGetCurrentProc = kernel32il.NewProc("GetCurrentProcess")
	procILCloseHandle    = kernel32il.NewProc("CloseHandle")
	// RtlMoveMemory 用来把 SID 整块拷到本地数组再按字节读，
	// 这样全程没有「uintptr -> unsafe.Pointer」的转换（go vet 会报警，
	// 而且那种写法在 Go 的移动栈/GC 规则下并不安全）。
	procILRtlMoveMemory = kernel32il.NewProc("RtlMoveMemory")

	procILOpenProcToken = advapi32il.NewProc("OpenProcessToken")
	procILGetTokenInfo  = advapi32il.NewProc("GetTokenInformation")
)

// Windows 完整性级别 RID（SECURITY_MANDATORY_*_RID）。
const (
	ilUntrusted uint32 = 0x0000
	ilLow       uint32 = 0x1000
	ilMedium    uint32 = 0x2000
	ilHigh      uint32 = 0x3000
	ilSystem    uint32 = 0x4000
)

// tokenIntegrity 返回当前进程的完整性级别 RID。读不到时返回 0（未知）。
//
// 全程不 panic：拿不到就返回 0，让 explorerBlocked() 当成「未知 = 不拦」。
// 这个函数每 700ms 会被 /api/state 调一次，绝不能因为 API 缺失把连接掐掉。
func tokenIntegrity() uint32 {
	const tokenQuery = 0x0008
	const tokenIntegrityLevel = 25

	hProc, _, _ := procILGetCurrentProc.Call()
	var hToken uintptr
	if r, _, _ := procILOpenProcToken.Call(hProc, tokenQuery,
		uintptr(unsafe.Pointer(&hToken))); r == 0 {
		return 0
	}
	defer procILCloseHandle.Call(hToken)

	// TOKEN_MANDATORY_LABEL { SID_AND_ATTRIBUTES { SID* Sid; DWORD Attributes } }
	// 第一遍问需要多长，再按需分配 —— 完整性 SID 通常 20 字节，但别硬编码。
	var need uint32
	procILGetTokenInfo.Call(hToken, tokenIntegrityLevel, 0, 0,
		uintptr(unsafe.Pointer(&need)))
	if need < 8 || need > 4096 {
		return 0
	}
	buf := make([]byte, need)
	var retLen uint32
	if r, _, _ := procILGetTokenInfo.Call(hToken, tokenIntegrityLevel,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
		uintptr(unsafe.Pointer(&retLen))); r == 0 || retLen < 8 {
		return 0
	}

	// buf[0:8] 是 SID 指针。把 SID 整块拷到本地数组再按字节读，
	// 不做 uintptr -> unsafe.Pointer 的转换（go vet 会报 possible misuse，
	// 而且那种写法在 Go 的栈移动规则下并不安全）。
	raw := *(*uintptr)(unsafe.Pointer(&buf[0]))
	if raw == 0 {
		return 0
	}
	// SID 头：Revision(1) SubAuthorityCount(1) IdentifierAuthority(6)，
	// 后面跟 SubAuthorityCount 个 4 字节 RID。
	var head [8]byte
	procILRtlMoveMemory.Call(uintptr(unsafe.Pointer(&head[0])), raw, 8)
	count := int(head[1])
	if count == 0 || count > 15 {
		return 0
	}
	sidLen := 8 + count*4
	sid := make([]byte, sidLen)
	procILRtlMoveMemory.Call(uintptr(unsafe.Pointer(&sid[0])), raw, uintptr(sidLen))
	off := 8 + (count-1)*4 // 最后一个 SubAuthority 就是完整性 RID
	return uint32(sid[off]) | uint32(sid[off+1])<<8 |
		uint32(sid[off+2])<<16 | uint32(sid[off+3])<<24
}

// integrityName 把 RID 翻译成界面能直接显示的名字。
func integrityName(rid uint32) string {
	switch {
	case rid == 0:
		return "未知"
	case rid < ilLow:
		return "不受信任"
	case rid < ilMedium:
		return "低"
	case rid < ilHigh:
		return "中"
	case rid < ilSystem:
		return "高"
	default:
		return "系统"
	}
}

// explorerBlocked 判定当前进程是否注定打不开资源管理器。
// 只有 Low / 不受信任 会被 UIPI 挡住；Medium 及以上一切正常。
func explorerBlocked() bool {
	rid := tokenIntegrity()
	return rid != 0 && rid < ilMedium
}

// ---------------------------------------------------------------------------
// 搬家修复
// ---------------------------------------------------------------------------

// installDir 是搬家目标目录：%LOCALAPPDATA%\FishSend。
//
// 选这里的理由：`icacls` 实测该目录**没有**强制标签（= Medium），
// 所以拷进来的 exe 不带 Low 标签，从这里启动的进程就是 Medium。
func installDir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, "FishSend")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "AppData", "Local", "FishSend")
}

// relocateArgs 是提权后实例要执行的内部子命令。
const relocateSubcmd = "__relocate"

// elevateSubcmd 是「启动时自动提权」拉起的实例带的标记参数。
// 提权后的实例靠它知道自己已经是高完整性，不要再弹一次 UAC —— 否则会无限循环。
const elevateSubcmd = "__elevated"

// relaunchElevated 在低完整性下用 runas 把自己提权重启一次。
//
// 为什么非提权不可：进程完整性 = min(用户令牌 IL, exe 文件强制标签 IL)，
// 而子进程只会继承父进程的完整性 —— 低完整性进程无论用什么 API 创建子进程，
// 拿到的仍然是低完整性，UIPI 照样挡住它驱动资源管理器。唯一的出口是 runas：
// UAC 授权后由系统的提权服务用管理员令牌新建进程，完整性才上得去。
//
// 返回 true 表示提权实例已经拉起，调用方必须立刻退出，把单实例锁和端口让出来。
// 用户点「否」或提权失败时返回 false，调用方照常以低完整性继续跑
// （界面会退回内置文件浏览器）。
func relaunchElevated() bool {
	if !explorerBlocked() {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	verb, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return false
	}
	file, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return false
	}
	params, err := syscall.UTF16PtrFromString(elevateSubcmd)
	if err != nil {
		return false
	}
	procExAllowFg.Call(uintptr(0xFFFFFFFF)) // ASFW_ANY
	r, _, e := procExShellExec.Call(0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		0, 1) // SW_SHOWNORMAL
	openLog("elevate: ShellExecuteW runas ret=%d err=%v", r, e)
	return r > 32
}

// alreadyInstalled 判断当前 exe 是否已经住在目标目录里。
func alreadyInstalled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	dst := installDir()
	if dst == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(filepath.Dir(exe)), filepath.Clean(dst))
}

// requestRelocate 弹一次 UAC 拉起高完整性实例执行搬家。
//
// 为什么要 UAC：Low 进程写不了 Medium 标签的 %LOCALAPPDATA%，
// 也无法给自己去掉 Low 标签（实测 icacls /setintegritylevel 返回拒绝访问）。
// 只有提权后的进程才能完成拷贝。
//
// 返回值含义：
//   - err != nil：UAC 被用户拒绝，或 ShellExecute 本身失败；
//   - nil：提权实例已启动，结果写在该实例自己的日志里（搬家是异步的）。
func requestRelocate() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("找不到自身路径：%v", err)
	}
	dst := installDir()
	if dst == "" {
		return fmt.Errorf("拿不到 LOCALAPPDATA，无法确定安装目录")
	}
	if alreadyInstalled() {
		return fmt.Errorf("程序已经在 %s 里了，不需要搬家", dst)
	}

	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	// 提权后实例会走 main() 的 relocate 分支：先弹消息框说明，再搬家。
	params, _ := syscall.UTF16PtrFromString(relocateSubcmd + " " + dst)
	procExAllowFg.Call(uintptr(0xFFFFFFFF))
	r, _, e := procExShellExec.Call(0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		0, 1)
	openLog("relocate: ShellExecuteW runas ret=%d err=%v", r, e)
	if r <= 32 {
		if r == 1223 { // ERROR_CANCELLED：用户点了「否」
			return fmt.Errorf("已取消授权，搬家没有进行")
		}
		return fmt.Errorf("提权失败（ShellExecute 返回 %d, %v）", r, e)
	}
	return nil
}

// relocateFilesToCopy 是搬家时要一并带走的文件。
// 配置和历史都在 exe 同目录（见 newApp），只拷 exe 会让用户的设置和历史全丢。
var relocateFilesToCopy = []string{
	"fishsend.json",
	"fishsend-history.json",
}

// runRelocate 是提权后实例执行的搬家本体。必须以 High 完整性运行才能成功。
func runRelocate(dst string) int {
	exe, err := os.Executable()
	if err != nil {
		msgBoxShared(0, "找不到自身路径：\n"+err.Error(), "YYsend 搬家修复", shMbIconError|shMbOK|shMbTopMost)
		return 1
	}
	srcDir := filepath.Dir(exe)
	if strings.EqualFold(filepath.Clean(srcDir), filepath.Clean(dst)) {
		msgBoxShared(0, "程序已经装在目标目录里了，无需搬家。", "YYsend 搬家修复", shMbIconInfo|shMbOK|shMbTopMost)
		return 0
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		msgBoxShared(0, "建不了目标目录 "+dst+"：\n"+err.Error(), "YYsend 搬家修复", shMbIconError|shMbOK|shMbTopMost)
		return 1
	}

	var failed []string
	copyOne := func(name string) {
		src := filepath.Join(srcDir, name)
		if _, err := os.Stat(src); err != nil {
			return // 没有这个文件就不算失败
		}
		if err := copyFileTo(src, filepath.Join(dst, name)); err != nil {
			failed = append(failed, name+"："+err.Error())
		}
	}
	copyOne(filepath.Base(exe))
	for _, n := range relocateFilesToCopy {
		copyOne(n)
	}

	// 目标目录里的 exe 不能带 Low 强制标签 —— 它是从 srcDir 拷过来的，
	// 标签不会跟着文件走（标签在目录上），所以这里天然是干净的。
	// 保险起见再显式清一次标签（失败不影响主流程：High 进程本来就有权写）。
	if dstExe := filepath.Join(dst, filepath.Base(exe)); true {
		clearLowLabelQuiet(dstExe)
	}

	fixShortcut(dst, filepath.Base(exe))
	carryADBPath(dst)

	var b strings.Builder
	b.WriteString("搬家完成。\n\n")
	b.WriteString("新位置：\n" + dst + "\n\n")
	if len(failed) > 0 {
		b.WriteString("以下文件没能拷过去（不影响使用，重新配置即可）：\n" + strings.Join(failed, "\n") + "\n\n")
	}
	b.WriteString("现在开始菜单里的 YYsend 快捷方式会指向新位置，\n")
	b.WriteString("请关闭当前窗口后从快捷方式重新启动 —— 之后「打开接收目录」就能正常弹出资源管理器了。\n\n")
	b.WriteString("原来位置的程序可以删除。")
	msgBoxShared(0, b.String(), "YYsend 搬家修复", shMbIconInfo|shMbOK|shMbTopMost)
	return 0
}

// copyFileTo 复制单个文件（覆盖目标）。
func copyFileTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// 先删旧的，避免目标正在被占用时写入截断成半个文件。
	_ = os.Remove(dst)
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// clearLowLabelQuiet 去掉文件的强制标签（低 -> 中）。失败静默。
func clearLowLabelQuiet(path string) {
	icacls, err := exec.LookPath("icacls.exe")
	if err != nil {
		return
	}
	cmd := exec.Command(icacls, path, "/setintegritylevel", "M")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
}

// carryADBPath 把 adb 的绝对路径写进新位置的配置。
//
// 搬家会把 exe 挪到 %LOCALAPPDATA%\FishSend，而 FindADB 只在 PATH、ANDROID_HOME
// 和「exe 旁边 / 上两级」找 adb —— 便携 SDK 在工作区的 tools\android-sdk 下，
// 搬完就再也找不到了。表现是 USB 通道静默失效、传输只剩 WiFi 的速度。
// 趁提权实例还在旧位置、还找得到 adb，先把它记下来。
func carryADBPath(dst string) {
	cfgPath := filepath.Join(dst, "fishsend.json")
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return
	}
	if s, _ := m["adbPath"].(string); s != "" {
		return // 用户已经指定过，别覆盖
	}
	p, err := usb.FindADB()
	if err != nil || p == "" {
		return
	}
	m["adbPath"] = p
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(cfgPath, out, 0o644)
	openLog("relocate: adb 路径已写入新配置 %s", p)
}

// fixShortcut 把开始菜单里的 YYsend 快捷方式改指向新位置。
// 失败不致命：用户也可以自己重新建一个。
func fixShortcut(dstDir, exeName string) {
	startMenu := filepath.Join(os.Getenv("APPDATA"),
		"Microsoft", "Windows", "Start Menu", "Programs")
	if startMenu == "" {
		return
	}
	lnk := filepath.Join(startMenu, "YYsend.lnk")
	oldLnk := filepath.Join(startMenu, "fishsend.lnk")
	target := filepath.Join(dstDir, exeName)

	// 用 PowerShell 的 WScript.Shell 改快捷方式。
	// 这里不直接碰 IShellLink COM：手搓 COM 在 Go 里踩过 0xc0000005 的坑
	// （见 explorer_windows.go 的历史注释）。
	ps := `$s=New-Object -ComObject WScript.Shell;` +
		`$f='` + strings.ReplaceAll(lnk, `'`, `''`) + `';` +
		`$k=$s.CreateShortcut($f);$k.TargetPath='` + strings.ReplaceAll(target, `'`, `''`) + `';` +
		`$k.WorkingDirectory='` + strings.ReplaceAll(dstDir, `'`, `''`) + `';` +
		`$k.IconLocation='` + strings.ReplaceAll(target, `'`, `''`) + `,0';` +
		`$k.Description='YYsend 局域网极速互传';$k.Save();` +
		`$o='` + strings.ReplaceAll(oldLnk, `'`, `''`) + `';if(Test-Path $o){Remove-Item $o -Force -ErrorAction SilentlyContinue}`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		openLog("relocate: 改快捷方式失败 %v", err)
		return
	}
	openLog("relocate: 快捷方式已指向 %s", target)
}
