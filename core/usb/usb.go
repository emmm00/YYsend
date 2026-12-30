// Package usb 提供通过 USB 线（adb 通道）传输文件的直连能力。
//
// 原理：Android 设备通过 USB 连着电脑时，adb 已经有一条加密的 USB 通道。
// 用 `adb forward tcp:本地端口 tcp:设备端口` 把 PC 的本地端口映射到设备的
// 42990 端口，于是 FishSend 的协议（完全不用改）跑在 USB 线上，绕开 WiFi。
//
// 实测（OnePlus 平板 + Windows，USB 3.x）：
//
//	单流 122~125 MB/s，4 并发 178 MB/s，8 并发 227 MB/s
//	对比手机热点 WiFi 双跳的 35 MB/s，快 3.5~6 倍。
package usb

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Bridge 表示一个已建立的 adb USB 转发通道。
type Bridge struct {
	Serial    string // adb 设备序列号
	LocalPort int    // PC 本地端口
	DevPort   int    // 设备侧端口（通常 42990）
	addr      string
}

// Addr 返回发送端应连接的地址（127.0.0.1:LocalPort）。
func (b *Bridge) Addr() string { return b.addr }

// Close 移除 adb 转发规则。
func (b *Bridge) Close() {
	if b.Serial != "" {
		_, _ = adb(b.Serial, "forward", "--remove", "tcp:"+strconv.Itoa(b.LocalPort))
	}
}

// ErrNoADB 表示找不到 adb 可执行文件。
var ErrNoADB = errors.New("usb: 未找到 adb，请安装 Android Platform Tools 或指定 ADB 路径")

// adbCmd 构造一个隐藏窗口的 adb 命令。
//
// adb.exe 是控制台程序：GUI 进程（-H=windowsgui 编译出的 FishSend）直接
// exec.Command 它时，Windows 会给它分配一个全新的控制台 —— 用户每次启动
// 都看到一个黑色 cmd 框（标题就是 adb 的路径），非常困扰。
// CREATE_NO_WINDOW(0x08000000) 让子进程不弹任何窗口，输出照常能被管道捕获。
func adbCmd(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	hideChildWindow(cmd)
	return cmd
}

// FindADB 依次在 PATH、环境变量、常见位置、FISHSEND_ADB 中查找 adb。
func FindADB() (string, error) {
	if p := os.Getenv("FISHSEND_ADB"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p, nil
	}
	var cands []string
	// Android Studio / 命令行工具装出来的 SDK，靠这两个环境变量定位最稳。
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if d := os.Getenv(env); d != "" {
			cands = append(cands, filepath.Join(d, "platform-tools", "adb.exe"))
			cands = append(cands, filepath.Join(d, "platform-tools", "adb"))
		}
	}
	if runtime.GOOS == "windows" {
		home, _ := os.UserHomeDir()
		local := os.Getenv("LOCALAPPDATA")
		// 便携版常常被解压到「exe 旁边」，也顺手找一下，省得用户配环境变量。
		if self, err := os.Executable(); err == nil {
			d := filepath.Dir(self)
			cands = append(cands,
				filepath.Join(d, "platform-tools", "adb.exe"),
				filepath.Join(d, "adb.exe"),
			)
			// 本项目自带的 SDK 放在 tools\android-sdk 下，exe 通常在 out\ 或 dist\，
			// 跟它隔着一层，所以要往上找两级再拼 tools\android-sdk。
			for _, up := range []string{"..", filepath.Join("..", "..")} {
				cands = append(cands,
					filepath.Join(d, up, "tools", "android-sdk", "platform-tools", "adb.exe"),
					filepath.Join(d, up, "android-sdk", "platform-tools", "adb.exe"),
				)
			}
		}
		cands = append(cands,
			filepath.Join(home, "AppData", "Local", "Android", "Sdk", "platform-tools", "adb.exe"),
			filepath.Join(local, "Android", "Sdk", "platform-tools", "adb.exe"),
			`C:\Android\platform-tools\adb.exe`,
			`C:\platform-tools\adb.exe`,
			`C:\adb\adb.exe`,
		)
	} else {
		cands = append(cands, "/usr/local/bin/adb", "/usr/bin/adb", "/opt/android-sdk/platform-tools/adb")
	}
	for _, c := range cands {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	return "", ErrNoADB
}

// Devices 返回当前通过 USB 在线（device 状态）的设备序列号列表。
func Devices(adbPath string) ([]string, error) {
	out, err := adbCmd(adbPath, "devices").Output()
	if err != nil {
		return nil, fmt.Errorf("usb: adb devices 失败: %w", err)
	}
	return parseDeviceList(out), nil
}

// DevicesTimeout 是带超时的 Devices，给后台 USB 状态轮询用：
// adb server 僵死时不能让状态轮询/界面卡住。
func DevicesTimeout(adbPath string, timeout time.Duration) ([]string, error) {
	if adbPath == "" {
		p, err := FindADB()
		if err != nil {
			return nil, err
		}
		adbPath = p
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, adbPath, "devices")
	hideChildWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("usb: adb devices 超时或失败: %w", err)
	}
	return parseDeviceList(out), nil
}

func parseDeviceList(out []byte) []string {
	var list []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices") {
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 && f[1] == "device" {
			list = append(list, f[0])
		}
	}
	return list
}

func adb(serial string, args ...string) ([]byte, error) {
	p, err := FindADB()
	if err != nil {
		return nil, err
	}
	full := args
	if serial != "" {
		full = append([]string{"-s", serial}, args...)
	}
	cmd := adbCmd(p, full...)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

// pickFreePort 让内核挑一个空闲端口。
func pickFreePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	p := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return p, nil
}

// Connect 建立一条到设备 DevPort 的 USB 转发通道。
// serial 为空时自动选择唯一一台在线设备（多台会报错并列出）。
func Connect(serial string, devPort int) (*Bridge, error) {
	adbPath, err := FindADB()
	if err != nil {
		return nil, err
	}
	if serial == "" {
		devs, err := Devices(adbPath)
		if err != nil {
			return nil, err
		}
		switch len(devs) {
		case 0:
			return nil, errors.New("usb: 没有通过 USB 连接的 Android 设备（请插线并开启 USB 调试）")
		case 1:
			serial = devs[0]
		default:
			return nil, fmt.Errorf("usb: 有多台设备在线 %v，请用 -serial 指定", devs)
		}
	}
	localPort, err := pickFreePort()
	if err != nil {
		return nil, err
	}
	if _, err := adb(serial, "forward", fmt.Sprintf("tcp:%d", localPort), fmt.Sprintf("tcp:%d", devPort)); err != nil {
		return nil, fmt.Errorf("usb: adb forward 失败: %w", err)
	}
	b := &Bridge{
		Serial:    serial,
		LocalPort: localPort,
		DevPort:   devPort,
		addr:      net.JoinHostPort("127.0.0.1", strconv.Itoa(localPort)),
	}
	// 验证通道真的通了（设备侧接收端必须在听 DevPort）
	conn, err := net.DialTimeout("tcp", b.addr, 3*time.Second)
	if err != nil {
		b.Close()
		return nil, fmt.Errorf("usb: 转发已建但连不上设备端 %d 端口（设备上 FishSend 是否在运行/监听？）: %w", devPort, err)
	}
	_ = conn.Close()
	return b, nil
}

// Available 报告是否存在可用的 USB 设备（不建立转发）。
func Available(adbPath string) bool {
	if adbPath == "" {
		p, err := FindADB()
		if err != nil {
			return false
		}
		adbPath = p
	}
	devs, err := Devices(adbPath)
	return err == nil && len(devs) > 0
}

// ReverseBridge 是「设备主动发起」方向的 USB 通道。
//
// forward 是 PC 连设备（PC 当发送端），reverse 是设备连 PC（设备当发送端）。
// Android 端没法自己跑 adb，所以由 PC 建好反向隧道，把 PC 的 127.0.0.1:RDevPort
// 映射到设备侧的 127.0.0.1:DevPort。设备上的 FishSend 连自己的 127.0.0.1:DevPort
// 就等于连到了 PC，全程走 USB 线。
type ReverseBridge struct {
	Serial string
	// SerialList 是全部建好反向转发的设备（多台一起插着时全建，避免猜错）。
	SerialList []string
	DevPort    int // 设备侧端口（设备连这个）
	RDevPort   int // PC 侧端口（adb reverse 在设备上监听的端口）
	PCPort     int // PC 本地接收端实际监听的端口
}

// Reverse 建立反向隧道：设备 127.0.0.1:devPort → PC 127.0.0.1:pcPort。
//
// 注意 adb reverse 的语义：`adb reverse tcp:<设备端口> tcp:<主机端口>`，
// 设备连自己的 127.0.0.1:<设备端口> 会被转到 PC 的 <主机端口>。
//
// 多台设备在线时**给每台都建**：多建一条规则没有任何代价，而猜错设备
// （比如手机和平板一起插着，规则落到手机上）会让平板上的「USB 直连」永远
// 连不上。宁可全建。
func Reverse(serial string, devPort, pcPort int) (*ReverseBridge, error) {
	adbPath, err := FindADB()
	if err != nil {
		return nil, err
	}
	targets := []string{serial}
	if serial == "" {
		devs, err := Devices(adbPath)
		if err != nil {
			return nil, err
		}
		if len(devs) == 0 {
			return nil, errors.New("usb: 没有通过 USB 连接的 Android 设备（请插线并开启 USB 调试）")
		}
		targets = devs
	}
	var ok []string
	var lastErr error
	for _, t := range targets {
		if _, err := adb(t, "reverse", fmt.Sprintf("tcp:%d", devPort), fmt.Sprintf("tcp:%d", pcPort)); err != nil {
			lastErr = err
			continue
		}
		ok = append(ok, t)
	}
	if len(ok) == 0 {
		return nil, fmt.Errorf("usb: adb reverse 失败: %w", lastErr)
	}
	return &ReverseBridge{Serial: ok[0], SerialList: ok, DevPort: devPort, RDevPort: devPort, PCPort: pcPort}, nil
}

// Close 移除反向转发规则（所有建过的设备都清）。
func (b *ReverseBridge) Close() {
	if b == nil {
		return
	}
	list := b.SerialList
	if len(list) == 0 && b.Serial != "" {
		list = []string{b.Serial}
	}
	for _, s := range list {
		_, _ = adb(s, "reverse", "--remove", "tcp:"+strconv.Itoa(b.RDevPort))
	}
}
