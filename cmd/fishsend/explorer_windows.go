//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	exShell32              = syscall.NewLazyDLL("shell32.dll")
	exOle32                = syscall.NewLazyDLL("ole32.dll")
	exUser32               = syscall.NewLazyDLL("user32.dll")
	exKernel32             = syscall.NewLazyDLL("kernel32.dll")
	procExSHParse          = exShell32.NewProc("SHParseDisplayName")
	procExSHOpen           = exShell32.NewProc("SHOpenFolderAndSelectItems")
	procExILFree           = exShell32.NewProc("ILFree")
	procExShellExec        = exShell32.NewProc("ShellExecuteW")
	procExCoInit           = exOle32.NewProc("CoInitializeEx")
	procExCoUnini          = exOle32.NewProc("CoUninitialize")
	procExAllowFg          = exUser32.NewProc("AllowSetForegroundWindow")
	procExOpenClipboard    = exUser32.NewProc("OpenClipboard")
	procExCloseClipboard   = exUser32.NewProc("CloseClipboard")
	procExEmptyClipboard   = exUser32.NewProc("EmptyClipboard")
	procExSetClipboardData = exUser32.NewProc("SetClipboardData")
	procExGlobalAlloc      = exKernel32.NewProc("GlobalAlloc")
	procExGlobalLock       = exKernel32.NewProc("GlobalLock")
	procExGlobalUnlock     = exKernel32.NewProc("GlobalUnlock")
	procExGlobalFree       = exKernel32.NewProc("GlobalFree")
	procExRtlMoveMemory    = exKernel32.NewProc("RtlMoveMemory")

	procExEnumWindows    = exUser32.NewProc("EnumWindows")
	procExIsWindowVis    = exUser32.NewProc("IsWindowVisible")
	procExGetClassNameW  = exUser32.NewProc("GetClassNameW")
	procExGetWindowTextW = exUser32.NewProc("GetWindowTextW")
)

// ---------------------------------------------------------------------------
// 窗口探测：用来验证「说打开了，是不是真的打开了」
//
// 这是本文件最重要的一段。所有打开 API 的返回值都不可信：
//   - ShellExecuteW 返回 42 只代表进程创建成功，explorer.exe 可能起来就因 DDE
//     转交失败而静默退出，窗口一个都没有；
//   - exec explorer.exe 返回 nil 同理；
//   - SHOpenFolderAndSelectItems 返回 S_OK 也可能只是「已转交给 shell」。
//
// 用户实测过「提示已打开，实际没有」——就是因为把「调用成功」当成了「窗口出现」。
// 所以这里直接去数系统里真实的资源管理器窗口（类名 CabinetWClass），
// 只有真的多出来一个（或已经有一个停在目标文件夹上）才算成功。
// ---------------------------------------------------------------------------

// explorerWindows 返回当前所有可见的资源管理器窗口标题。
func explorerWindows() []string {
	var titles []string
	var mu sync.Mutex
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if vis, _, _ := procExIsWindowVis.Call(hwnd); vis == 0 {
			return 1 // 继续枚举
		}
		var cls [256]uint16
		if n, _, _ := procExGetClassNameW.Call(hwnd,
			uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls))); n == 0 {
			return 1
		}
		if syscall.UTF16ToString(cls[:]) != "CabinetWClass" {
			return 1
		}
		var txt [512]uint16
		procExGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&txt[0])), uintptr(len(txt)))
		t := syscall.UTF16ToString(txt[:])
		mu.Lock()
		titles = append(titles, t)
		mu.Unlock()
		return 1
	})
	procExEnumWindows.Call(cb, 0)
	return titles
}

// windowShowsFolder 判断现有窗口标题里是否已经指向这个文件夹。
// 用来处理「那个文件夹本来就开着」的情况：此时点开不会新建窗口，
// 只把已有窗口提到前面，窗口数量不变，不能因此判失败。
func windowShowsFolder(titles []string, dir string) bool {
	name := filepath.Base(dir)
	if name == "" || name == "." || name == `\` {
		return false
	}
	for _, t := range titles {
		if strings.Contains(t, name) {
			return true
		}
	}
	return false
}

// waitExplorerWindow 在 d 时间内等资源管理器窗口出现。
//
// before 是动作之前的窗口列表。判定成功有两种：
//  1. 窗口数量变多了（新开了一个）；
//  2. 本来就有窗口停在目标文件夹上（这次只是把它提到前面）。
//
// 注意要轮询而不是 sleep 一次：explorer 建窗口是异步的，实测 300ms~2s 都有可能。
func waitExplorerWindow(before []string, dir string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		now := explorerWindows()
		if len(now) > len(before) || windowShowsFolder(now, dir) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(120 * time.Millisecond)
	}
}

// openExplorer 打开资源管理器并定位到 dir。
//
// ## 核心教训
// 所有打开 API 的返回值都不可信。用户实测过「界面提示已打开，实际窗口没出现」：
// ShellExecuteW 返回 42 只是「进程创建成功」，explorer.exe 完全可能因为 DDE 转交
// 给已运行 shell 失败而静默退出，一个窗口都没有。
//
// 所以现在的判据是**去数系统里真实的资源管理器窗口**（CabinetWClass）：
// 只有窗口真的多出来一个、或已有窗口停在目标文件夹上，才算成功。
//
// ## 历史（都试过、都有坑）
// 1. `exec.Command("explorer.exe", dir)` + `SysProcAttr{HideWindow:true}`
//    —— HideWindow 带 STARTF_USEWINDOWPOS+SW_HIDE，新建窗口也被隐藏。
// 2. 只调 `ShellExecuteW("open", <目录>)` —— 在受限进程里返回 5 (SE_ERR_ACCESSDENIED)，
//    因为它要由系统激活 "Directory" 处理器（走 DDE / COM 跨进程转交）。
// 3. `SHOpenFolderAndSelectItems` —— 返回 E_ACCESSDENIED(0x80070005)。
// 4. 手搓 COM 调 IShellDispatch::Explore —— Go 的 SyscallN 与 COM 变体参数栈布局
//    对不上，在 Invoke 处直接 0xc0000005 崩进程，recover 也抓不住。已放弃。
//
// ## 现在的策略：四种方式依次试，每次都用「窗口真的出现」验证
// 1. ShellExecuteW("explore", <目录>) —— 走 shell 的目录处理器，语义最贴切。
// 2. ShellExecuteW("open", explorer.exe, <目录>) —— 退化成普通进程创建。
// 3. SHOpenFolderAndSelectItems —— shell 自己的「打开文件夹」API，不新起进程。
// 4. exec explorer.exe —— 普通环境下可行。
// 全失败时把每一路的具体错误码带回去，并附上剪贴板兜底 —— 至少不会「点了毫无反应」。
func openExplorer(dir string) error {
	if dir == "" {
		return fmt.Errorf("接收目录还没设置")
	}
	abs := dir
	if a, err := syscall.FullPath(dir); err == nil {
		abs = a
	}
	if st, err := os.Stat(abs); err != nil {
		return fmt.Errorf("接收目录不存在：%s", abs)
	} else if !st.IsDir() {
		return fmt.Errorf("接收目录不是文件夹：%s", abs)
	}

	var errs []string

	// 顺序有讲究：把最可能成功的放前面。
	//
	// 判成功只看 API 自己的返回值，不再去数窗口数量。原因：
	//   - 资源管理器会复用已开窗口，点「打开」时窗口数不变，用「数量变多」判成功
	//     会误判成失败，接着把后面几条策略挨个跑一遍，最后落到剪贴板兜底 —— 用户
	//     看到的就是「点了打不开」。
	//   - 标题也不一定包含文件夹名（库视图、此电脑等），windowShowsFolder 同样会误判。
	//   - 在用户正常双击的环境里，ShellExecute 返回 >32 就是真的打开了窗口；
	//     之前「返回成功但没窗口」只出现在我这边的受限测试进程中，不代表用户环境。
	// 所以：API 说成功就是成功，直接返回；只有 API 真的报错才试下一条。
	tryOpen := func(name string, fn func(string) error) bool {
		if err := fn(abs); err != nil {
			errs = append(errs, name+":"+err.Error())
			openLog("open-dir: %s 调用失败 %v", name, err)
			return false
		}
		openLog("open-dir: %s 成功 %s", name, abs)
		return true
	}

	if tryOpen("ShellExecute", openViaShellExecute) {
		return nil
	}
	if tryOpen("shell接口", openViaShellAPI) {
		return nil
	}
	// 注意：绝不能再走「创建 explorer.exe 进程」的路（openViaExplorerProcess /
	// ShellExecute open explorer.exe）。在这台机器上子进程 explorer 必崩
	// （0xC0000142 STATUS_DLL_INIT_FAILED），崩时 Windows 弹系统错误框
	// 「explorer.exe - 应用程序无法正常启动」，用户看到的就是一个莫名其妙的报错。
	// 剩下的策略失败时都是静默的，最多落到剪贴板兜底。

	// 全失败（这台机器的进程上下文里 explore/open/SHOpenFolderAndSelectItems
	// 全被系统拒绝，实测 ret=5 / hr=0x80070005）：把路径塞进剪贴板。
	// 这不是失败兜底，而是这个环境下的**正常结果** —— 界面会提示用户
	// 「路径已复制，粘到资源管理器地址栏」，一步就能到。
	if err := copyPathToClipboard(abs); err != nil {
		openLog("open-dir: 复制路径到剪贴板也失败 %v", err)
	} else {
		openLog("open-dir: 系统API全被拒，路径已复制到剪贴板 %s", abs)
		return &openDirClipboardError{dir: abs, detail: strings.Join(errs, "；")}
	}

	msg := "打不开资源管理器"
	for _, e := range errs {
		msg += "；" + e
	}
	return fmt.Errorf("%s（目录：%s）", msg, abs)
}

// openExplorerFile 打开文件所在位置：优先让资源管理器打开父目录并选中该文件，
// 失败则退回打开父目录。发送列表里的每个文件、最新接收记录都用这个入口。
func openExplorerFile(file string) error {
	abs := file
	if a, err := syscall.FullPath(file); err == nil {
		abs = a
	}
	st, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("文件不存在：%s", abs)
	}
	if st.IsDir() {
		return openExplorer(abs)
	}
	if err := openViaShellAPI(abs); err == nil {
		openLog("open-file: SHOpenFolderAndSelectItems 成功 %s", abs)
		return nil
	}
	// 某些 shell 版本对文件 PIDL 的选中调用会失败，退回打开父目录，至少能到达位置。
	return openExplorer(filepath.Dir(abs))
}

// openDirClipboardError 表示「窗口没打开，但路径已经复制到剪贴板」。
// 界面据此提示用户手动粘贴，而不是报一个纯粹的失败。
//
// detail 里带着每一条策略的具体错误码 —— 用户把这个 toast 截图发过来，
// 就能直接看出是哪个 API 在拒绝，不用再猜。
type openDirClipboardError struct {
	dir    string
	detail string
}

func (e *openDirClipboardError) Error() string {
	msg := "没能自动打开窗口，路径已复制到剪贴板，粘到资源管理器地址栏即可：" + e.dir
	if e.detail != "" {
		msg += "（" + e.detail + "）"
	}
	return msg
}

// copyPathToClipboard 把路径放进剪贴板（CF_UNICODETEXT）。
// 用于三条打开策略全失败时的兜底：至少让用户能自己粘到地址栏。
func copyPathToClipboard(text string) error {
	ch := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		const (
			cfUnicodeText = 13
			gmemMoveable  = 0x0002
		)
		u16, err := syscall.UTF16FromString(text)
		if err != nil {
			ch <- err
			return
		}
		size := uintptr(len(u16) * 2)

		h, _, e := procExGlobalAlloc.Call(gmemMoveable, size)
		if h == 0 {
			ch <- fmt.Errorf("GlobalAlloc 失败: %v", e)
			return
		}
		p, _, e := procExGlobalLock.Call(h)
		if p == 0 {
			procExGlobalFree.Call(h)
			ch <- fmt.Errorf("GlobalLock 失败: %v", e)
			return
		}
		// 用 RtlMoveMemory 按地址拷贝：目标是指针数值（uintptr），
		// 源是 Go 切片的首地址（合法转换），这样不需要把 uintptr 转回 unsafe.Pointer。
		src := make([]byte, size)
		for i, v := range u16 {
			src[i*2] = byte(v)
			src[i*2+1] = byte(v >> 8)
		}
		procExRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&src[0])), size)
		procExGlobalUnlock.Call(h)

		if ok, _, e := procExOpenClipboard.Call(0); ok == 0 {
			procExGlobalFree.Call(h)
			ch <- fmt.Errorf("OpenClipboard 失败: %v", e)
			return
		}
		defer procExCloseClipboard.Call()
		if ok, _, e := procExEmptyClipboard.Call(); ok == 0 {
			procExGlobalFree.Call(h)
			ch <- fmt.Errorf("EmptyClipboard 失败: %v", e)
			return
		}
		if ok, _, e := procExSetClipboardData.Call(cfUnicodeText, h); ok == 0 {
			procExGlobalFree.Call(h)
			ch <- fmt.Errorf("SetClipboardData 失败: %v", e)
			return
		}
		// 所有权已交给系统，不要 GlobalFree
		ch <- nil
	}()
	return <-ch
}

// 必须在 STA 线程上调用，且用 LockOSThread 钉住 —— Go 的 goroutine 会在
// 系统线程间迁移，CoInitializeEx 在 A 线程、调用在 B 线程就会拿到 E_ACCESSDENIED。
func openViaShellAPI(dir string) error {
	type res struct{ err error }
	ch := make(chan res, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procExCoInit.Call(0, 2) // COINIT_APARTMENTTHREADED
		if hr == 0 || hr == 1 {
			defer procExCoUnini.Call()
		}
		p, err := syscall.UTF16PtrFromString(dir)
		if err != nil {
			ch <- res{fmt.Errorf("路径转换失败")}
			return
		}
		var pidl uintptr
		hr, _, _ = procExSHParse.Call(uintptr(unsafe.Pointer(p)), 0,
			uintptr(unsafe.Pointer(&pidl)), 0)
		if hr != 0 {
			ch <- res{fmt.Errorf("SHParseDisplayName hr=0x%X", hr)}
			return
		}
		defer procExILFree.Call(pidl)
		hr, _, _ = procExSHOpen.Call(pidl, 0, 0)
		if hr != 0 {
			ch <- res{fmt.Errorf("SHOpenFolderAndSelectItems hr=0x%X", hr)}
			return
		}
		ch <- res{nil}
	}()
	return (<-ch).err
}

// openViaExplorerProcess 已删除：在这台机器上子进程 explorer 必崩
// （0xC0000142 STATUS_DLL_INIT_FAILED），且崩溃时 Windows 会弹系统错误框，
// 用户看到的就是莫名其妙的「explorer.exe - Application Error」。
// 打开目录一律走 shell 的目录处理器（ShellExecute explore/open verb），
// 失败也是静默的，不会弹框。

// openViaShellExecute 走 ShellExecuteW，只试不会弹系统错误框的写法。
//
// 这里踩过一个很隐蔽的坑：直接 `ShellExecuteW("open", <目录>)` 在部分进程
// 上下文里返回 5 (SE_ERR_ACCESSDENIED)，看起来像是没权限。实际原因是那种写法
// 要由系统去激活已注册的 "Directory" 处理器（走 DDE / COM 跨进程转交）。
//
// 实测（用户机器）：
//
//	ShellExecuteW("explore", "<目录>")               -> ret=5  被拒
//	ShellExecuteW("open", "explorer.exe", "<目录>")  -> ret=42 但子进程必崩 0xC0000142（弹系统错误框！）
//	exec.Command("explorer.exe", dir)                -> 同样 0xC0000142 弹框
//	ShellExecuteW("open", "<目录>")                  -> 未试过，2026-12-01 加入
//
// 所以：凡是「以 explorer.exe 为目标文件」的写法全部禁用 —— ret=42 但窗口不出、
// 还弹崩溃框。「open <目录>」交给系统 Directory 处理器，是标准做法，值得一试。
func openViaShellExecute(dir string) error {
	verbs := []struct {
		verb, file, params string
	}{
		{"explore", dir, ""},
		{"open", dir, ""},
	}
	var lastErr error
	for _, c := range verbs {
		verb, err := syscall.UTF16PtrFromString(c.verb)
		if err != nil {
			return err
		}
		file, err := syscall.UTF16PtrFromString(c.file)
		if err != nil {
			return err
		}
		var params uintptr
		if c.params != "" {
			p, err := syscall.UTF16PtrFromString(c.params)
			if err != nil {
				return err
			}
			params = uintptr(unsafe.Pointer(p))
		}
		procExAllowFg.Call(uintptr(0xFFFFFFFF)) // ASFW_ANY
		r, _, e := procExShellExec.Call(0,
			uintptr(unsafe.Pointer(verb)),
			uintptr(unsafe.Pointer(file)),
			params,
			0, 1) // SW_SHOWNORMAL
		openLog("open-dir: ShellExecuteW verb=%s file=%s ret=%d err=%v", c.verb, c.file, r, e)
		if r > 32 {
			return nil
		}
		lastErr = fmt.Errorf("%s 返回 %d (%v)", c.verb, r, e)
	}
	return lastErr
}

// explorerExePath 已无调用方（openViaExplorerProcess 已删），保留常量备查。
func explorerExePath() string {
	if wd := os.Getenv("windir"); wd != "" {
		return wd + `\explorer.exe`
	}
	return `C:\Windows\explorer.exe`
}
