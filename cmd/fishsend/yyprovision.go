package main

import (
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// YYsend 原生电脑备份：电脑端不再内嵌、也不再安装任何额外的备份 App。
// 平板端只需安装 YYsend 本体（com.fishsend），备份/恢复能力内置在 APK 内。

const (
	yyApkVersionCode = 10300
	yyApkVersionName = "1.3.0"
)

// yyNeedRootError 表示平板端 YYsend 还没有 root 权限（首次需在 KernelSU / 超级用户里允许 YYsend）。
type yyNeedRootError struct{}

func (e *yyNeedRootError) Error() string {
	return "YYsend 还没有 root 权限：请在平板的 KernelSU / 超级用户管理里搜索 YYsend，打开「超级用户」开关（只需一次），然后重新点「一键准备平板」"
}

// yyADBStates 解析 adb devices 的详细状态：ready / unauthorized / offline。
func (a *app) yyADBStates() (adbPath string, ready, unauth, offline []string, raw string, err error) {
	adbPath, err = a.yyADB()
	if err != nil {
		return "", nil, nil, nil, "", fmt.Errorf("未找到 adb：%v", err)
	}
	cmd := exec.Command(adbPath, "devices")
	yyHideCmd(cmd)
	out, derr := cmd.CombinedOutput()
	raw = string(out)
	if derr != nil {
		return adbPath, nil, nil, nil, raw, fmt.Errorf("adb devices 失败：%v", derr)
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices") || strings.HasPrefix(line, "*") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[1] {
		case "device":
			ready = append(ready, f[0])
		case "unauthorized":
			unauth = append(unauth, f[0])
		default:
			offline = append(offline, f[0])
		}
	}
	return adbPath, ready, unauth, offline, raw, nil
}

// yyDeviceReady 返回第一台已授权（state=device）的平板；否则给出可操作的中文原因。
func (a *app) yyDeviceReady() (adbPath, serial string, err error) {
	adbPath, ready, unauth, offline, _, err := a.yyADBStates()
	if err != nil {
		return "", "", err
	}
	if len(ready) > 0 {
		return adbPath, ready[0], nil
	}
	if len(unauth) > 0 {
		return adbPath, "", fmt.Errorf("平板还没授权 USB 调试：请在平板弹出的「允许 USB 调试吗？」里勾选「始终允许」并点允许（刷机后仅一次）")
	}
	if len(offline) > 0 {
		return adbPath, "", fmt.Errorf("ADB 显示设备 offline：请重新插拔 USB 线，或在平板上重新开关一次 USB 调试后重试")
	}
	return adbPath, "", fmt.Errorf("没有检测到 USB 设备：请用能传数据的 USB 线连接平板，并在开发者选项里打开 USB 调试")
}

var yyVersionCodeRe = regexp.MustCompile(`versionCode=(\d+)`)

// yyAppVersionCode 返回平板已安装的 YYsend 版本号；未安装/无法解析返回 0。
func (a *app) yyAppVersionCode(adbPath, serial string) int {
	out, err := a.yyRunADB(adbPath, serial, "shell", "dumpsys", "package", yyAppPackage)
	if err != nil {
		return 0
	}
	txt := string(out)
	if !strings.Contains(txt, "versionCode=") {
		return 0
	}
	m := yyVersionCodeRe.FindStringSubmatch(txt)
	if len(m) < 2 {
		return 0
	}
	v, _ := strconv.Atoi(m[1])
	return v
}

// yyGrantPermissions 给 YYsend 补上通知等权限（单条失败不阻塞）。
func (a *app) yyGrantPermissions(adbPath, serial string) {
	cmds := [][]string{
		{"shell", "pm", "grant", yyAppPackage, "android.permission.POST_NOTIFICATIONS"},
		{"shell", "appops", "set", yyAppPackage, "MANAGE_EXTERNAL_STORAGE", "allow"},
		{"shell", "dumpsys", "deviceidle", "whitelist", "+" + yyAppPackage},
	}
	for _, args := range cmds {
		_, _ = a.yyRunADB(adbPath, serial, args...)
	}
}

// yyCheckInstalled 确认平板已安装 YYsend 本体（不安装、不内嵌任何额外 APK）。
func (a *app) yyCheckInstalled(adbPath, serial string, force bool) (installedNow bool, version int, err error) {
	version = a.yyAppVersionCode(adbPath, serial)
	if version <= 0 {
		return false, 0, fmt.Errorf("平板还没安装 YYsend：请先把 YYsend 安装到平板并打开一次（只需这一个 App）")
	}
	a.yyGrantPermissions(adbPath, serial)
	return false, version, nil
}

// yyRootStatus 通过 YYsend 的 /yy/root 探测 root 是否已授权。
func (a *app) yyRootStatus() (bool, error) {
	out, err := a.yyHTTP(http.MethodGet, "/yy/root", nil, 40*time.Second)
	if err != nil {
		return false, err
	}
	v, _ := out["root"].(bool)
	return v, nil
}

// yyWaitPing 等待平板端控制服务就绪。
func (a *app) yyWaitPing(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if a.yyPing() == nil {
			return true
		}
		time.Sleep(700 * time.Millisecond)
	}
	return false
}

// yyPrepareDevice：adb 就绪检查 → 建立转发 → 拉起 YYsend → 等待控制服务 → root 探测 → 下发仓库配置。
func (a *app) yyPrepareDevice(forceInstall bool) (serial string, installedNow bool, err error) {
	adbPath, serial, err := a.yyDeviceReady()
	if err != nil {
		return "", false, err
	}
	a.mu.Lock()
	localPort := a.cfg.BackupClient.LocalPort
	a.mu.Unlock()
	if _, err := a.yyRunADB(adbPath, serial, "forward", fmt.Sprintf("tcp:%d", localPort), fmt.Sprintf("tcp:%d", yyAppPort)); err != nil {
		return serial, false, fmt.Errorf("建立 adb 转发失败：%v", err)
	}
	_ = a.yyEnsureReverse(adbPath, serial)
	if ip := a.yyQueryTabletIP(adbPath, serial); ip != "" {
		a.mu.Lock()
		a.yyTabletIP = ip
		a.mu.Unlock()
	}
	installedNow, _, err = a.yyCheckInstalled(adbPath, serial, forceInstall)
	if err != nil {
		return serial, installedNow, err
	}
	_ = a.yyLaunchApp(adbPath, serial)
	if !a.yyWaitPing(25 * time.Second) {
		return serial, installedNow, fmt.Errorf("平板端 YYsend 已在运行，但备份控制服务还没就绪：请解锁平板并确认 YYsend 已启动过一次")
	}
	rootOK, rerr := a.yyRootStatus()
	if rerr != nil {
		return serial, installedNow, fmt.Errorf("探测 root 失败：%v", rerr)
	}
	if !rootOK {
		return serial, installedNow, &yyNeedRootError{}
	}
	if err := a.yySyncCloud(); err != nil {
		return serial, installedNow, fmt.Errorf("初始化电脑仓库失败：%v", err)
	}
	return serial, installedNow, nil
}

// writeYYError 把错误统一成 JSON；root 未授权时附带 needRoot=true 供界面提示。
func writeYYError(w http.ResponseWriter, err error) {
	resp := map[string]any{"ok": false, "error": err.Error()}
	var nr *yyNeedRootError
	if errors.As(err, &nr) {
		resp["needRoot"] = true
		resp["step"] = "root"
	}
	writeJSON(w, resp)
}
