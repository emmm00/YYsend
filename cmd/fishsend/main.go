package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"fishsend/core/backuphub"
	"fishsend/core/discovery"
	"fishsend/core/proto"
	"fishsend/core/transfer"
	"fishsend/core/usb"
)

// version 由构建脚本用 -ldflags "-X main.version=<VERSION 文件内容>" 注入。
// 单一版本源是仓库根目录的 VERSION 文件，每次发版只改那一处。
var version = "1.1.3"

// ---------- state ----------

type sendJob struct {
	ID      int64            `json:"id"`
	Peer    string           `json:"peer"`
	Peers   []string         `json:"peers,omitempty"` // 多轨：全部通道地址；空则退回 Peer
	Paths   []string         `json:"paths"`
	State   string           `json:"state"` // walking / sending / done / error / canceled
	Stats   transfer.Stats   `json:"stats"`
	Error   string           `json:"error,omitempty"`
	Result  *transfer.Result `json:"result,omitempty"`
	StartAt int64            `json:"startAt"`
	cancel  context.CancelFunc
}

type app struct {
	mu       sync.Mutex
	cfg      config
	cfgPath  string
	rcv      *transfer.Receiver
	disc     *discovery.Service
	deviceID string
	jobSeq   atomic.Int64
	jobs     map[int64]*sendJob
	recvBusy atomic.Bool
	lastRecv map[string]any
	// recvPeer 记住本次接收的发送方名字，OnSessionDone 里拿不到 peer，只能在这儿存。
	recvPeer string
	logPath  string
	hist     *History
	// recvCancel 用于重启接收服务（切换接收目录时）
	recvCancel context.CancelFunc
	// recvStartErr 记录接收端最近一次启动失败的原因。
	// 接收端起不来不挡界面，但界面必须把原因显示出来，否则就成了「看不见的坏」。
	recvStartErr error
	// lastPing 是界面最后一次心跳的时间，用于「关窗即退出」判断。
	lastPing atomic.Int64
	// usbRev 是给 Android 端用的反向 USB 通道：PC 建 adb reverse，
	// 平板连自己的 127.0.0.1:<devPort> 就走 USB 线到 PC 的接收端。
	usbRev *usb.ReverseBridge
	// usbRevErr 记录反向通道建立失败的原因，界面/日志要能看见。
	usbRevErr error
	// usbDevs 是后台 USB 监视器最近一次看到的在线 adb 设备（每 2 秒刷新）。
	// 它不依赖 usbRev 是否建立成功：插线后即使反向隧道还没建好，
	// 连接状态也应显示「USB 已连接」，并自动触发隧道重建。
	usbDevs []string
	// pendingPaths 是资源管理器右键「用 YYsend 发送」/命令行传入、等待加入界面
	// 发送列表的路径。界面 poll /api/state 拿到后消费并调用 /api/open-paths/ack 清空。
	pendingPaths []string
	// offerCh 是「自动接受」关闭时等待界面点「接收/拒绝」的通道。
	// OnOffer 会阻塞在这里（最长 90 秒），/api/recv/offer 把结果送进来。
	offerCh chan bool
	// hub 是内置的电脑端备份仓库（WebDAV），平板直连备份/恢复用。
	hub *backuphub.Hub
	// yyMu 串行化对平板的 adb/控制接口调用，避免并发 forward / 任务启动互相干扰。
	yyMu sync.Mutex
	// yyTabletIP 最近一次从平板读到的 WiFi IP，用于给 WebDAV 地址挑同网段的电脑网卡。
	yyTabletIP string
	// yyUSBActive 为 true 时 WebDAV 数据面走 adb reverse（USB 线），速度远高于经 AP 转发的 WiFi。
	yyUSBActive bool
}

type config struct {
	Name       string `json:"name"`
	ReceiveDir string `json:"receiveDir"`
	Port       int    `json:"port"`
	Lanes      int    `json:"lanes"`
	// ChunkKB 是大文件分块大小（KB）。小块能缩短 WiFi 慢链路在混合传输中的
	// 收尾拖尾，但太小会增加帧/系统调用开销；默认 2MB。
	ChunkKB    int  `json:"chunkKB"`
	StrictHash bool `json:"strictHash"`
	AutoAccept bool `json:"autoAccept"`
	WebPort    int  `json:"webPort"`
	// Theme 是界面配色 ID（ocean/violet/ember/forest/graphite）。
	// 只影响显示，不影响传输。
	Theme string `json:"theme"`
	// UIScale 是界面缩放的百分比，100 表示「跟随窗口自动」：
	// 窗口越大字和控件一起等比放大。想在同尺寸窗口里再大一点就调到 110/120。
	UIScale int `json:"uiScale"`
	// ADBPath 手动指定 adb.exe 的路径。留空则自动找（PATH / ANDROID_HOME /
	// exe 同目录 platform-tools）。USB 传输和「USB 直连」都靠它。
	ADBPath string `json:"adbPath"`
	// USBChannel 是「同时走 USB」开关：插着数据线时除了网络通道再拉一条
	// adb 转发通道，两条链路并发。实测单 WiFi 96 MB/s、单 USB 201 MB/s、
	// 双轨 250~300 MB/s —— 关掉它等于把速度砍到三分之一，所以默认开。
	USBChannel bool `json:"usbChannel"`
	// BackupRepo 是内置 WebDAV 备份仓库配置；BackupClient 是驱动平板魔改版
	// DataBackup 的配对信息（仓库名/远程路径/restic 口令/adb 转发端口）。
	BackupRepo   backuphub.Config   `json:"backupRepo"`
	// BackupReposBase 是所有备份仓库所在的根文件夹；BackupRepo.Dir 是当前选中的仓库目录
	// （默认仓库 = 根文件夹本身，其它仓库 = 根文件夹下的子文件夹）。
	BackupReposBase string          `json:"backupReposBase,omitempty"`
	BackupClient backupClientConfig `json:"backupClient"`
}

func defaultConfig() config {
	home, _ := os.UserHomeDir()
	return config{
		Name:       hostname(),
		ReceiveDir: filepath.Join(home, "Downloads", "YYsend"),
		Port:       proto.DefaultPort,
		Lanes:      8,
		ChunkKB:    1024,
		StrictHash: false,
		AutoAccept: true,
		WebPort:    42980,
		Theme:      "ocean",
		UIScale:    100,
		USBChannel: true,
		BackupRepo: backuphub.Config{Enabled: true, Port: 42995, User: "yysend"},
		BackupClient: backupClientConfig{
			CloudName: "YYsend 电脑仓库",
			Remote:    "/yybackup/tablet",
			LocalPort: 42971,
		},
	}
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "YYsend-PC"
	}
	return h
}

func loadConfig(path string) config {
	cfg := defaultConfig()
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if cfg.Name == "" {
		cfg.Name = hostname()
	}
	if cfg.ReceiveDir == "" {
		home, _ := os.UserHomeDir()
		cfg.ReceiveDir = filepath.Join(home, "Downloads", "YYsend")
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		cfg.Port = proto.DefaultPort
	}
	if cfg.Lanes <= 0 || cfg.Lanes > 16 {
		cfg.Lanes = 4
	}
	if cfg.ChunkKB < 128 || cfg.ChunkKB > 16384 {
		cfg.ChunkKB = 1024
	}
	if cfg.WebPort <= 0 || cfg.WebPort > 65535 {
		cfg.WebPort = 42980
	}
	// Web 端口不能和传输端口撞车，否则两个监听互相打架
	if cfg.WebPort == cfg.Port {
		if cfg.Port == 42980 {
			cfg.Port = proto.DefaultPort
		} else {
			cfg.WebPort = 42980
		}
	}
	if cfg.Theme == "" {
		cfg.Theme = "ocean"
	}
	if cfg.UIScale < 80 || cfg.UIScale > 200 {
		cfg.UIScale = 100
	}
	ensureBackupDefaults(&cfg, path)
	return cfg
}

func (a *app) saveConfig() error {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(a.cfgPath, b, 0o644)
}

// ---------- receiver wiring ----------

// ensureRecvDir 确保接收目录可用；首选目录不可写时逐级降级，
// 避免因为一个目录权限问题让整个程序起不来。
// ensureRecvDir 挑一个真正能写的接收目录。
//
// 为什么这么啰嗦：沙箱/受限账户下 %TEMP% 自己都可能拒绝建子目录，而
// os.MkdirAll 返回的 "Access is denied" 完全不会告诉用户是哪个路径出的问题。
// 所以这里逐个候选试，并把每个失败原因都收集起来，最后一起报给用户。
func ensureRecvDir(want string) (string, error) {
	var cands []string
	add := func(d string) {
		if d == "" {
			return
		}
		for _, c := range cands {
			if strings.EqualFold(c, d) {
				return
			}
		}
		cands = append(cands, d)
	}

	add(want)
	if home, _ := os.UserHomeDir(); home != "" {
		add(filepath.Join(home, "FishSend"))
		add(filepath.Join(home, "Downloads", "YYsend"))
		add(filepath.Join(home, "Documents", "FishSend"))
	}
	add(filepath.Join(os.TempDir(), "FishSend"))
	// 当前工作目录下的子目录，最后一道兜底
	if wd, err := os.Getwd(); err == nil {
		add(filepath.Join(wd, "FishSend-received"))
	}
	if exe, err := os.Executable(); err == nil {
		add(filepath.Join(filepath.Dir(exe), "FishSend-received"))
	}

	var fails []string
	for _, d := range cands {
		if err := os.MkdirAll(d, 0o755); err != nil {
			fails = append(fails, fmt.Sprintf("%s  (%v)", d, unwrapPathErr(err)))
			continue
		}
		// 目录存在不代表能写，探一个文件确认
		probe := filepath.Join(d, ".fs-write-probe")
		f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fails = append(fails, fmt.Sprintf("%s  (目录能建但写不进文件: %v)", d, unwrapPathErr(err)))
			continue
		}
		f.Close()
		os.Remove(probe)
		return d, nil
	}
	return "", fmt.Errorf("没有可写的接收目录，逐个都失败了：\n  %s", strings.Join(fails, "\n  "))
}

// describeRecvErr 按错误类型给出对应的提示。
// 原来的实现不管什么错误都说「端口被占用」，接收目录建不出来时这个提示完全误导人。
func describeRecvErr(err error, port int) string {
	if isDirErr(err) {
		return fmt.Sprintf("%v\n\n这是**接收目录**的问题，跟端口无关。\n点「更改接收目录…」选一个能写的目录（比如 D 盘）即可。", err)
	}
	return fmt.Sprintf("%v\n\n可能是端口 %d 被别的程序占用了。", err, port)
}

// isDirErr 判断这个错误是不是「接收目录不可用」，用来决定要不要弹目录选择框。
func isDirErr(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "receiv") || strings.Contains(s, "receive dir") ||
		strings.Contains(s, "可写的接收目录") || strings.Contains(s, "mkdir")
}

// unwrapPathErr 把 os 的 PathError 压成「原因」本身，避免同一个路径在消息里出现两次。
func unwrapPathErr(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func (a *app) startReceiver(parent context.Context) error {
	// 自己持有一层 cancel，切换接收目录时可以单独重启接收端
	ctx, cancel := context.WithCancel(parent)
	started := false
	defer func() {
		if !started {
			cancel() // 启动失败就别把 ctx 挂在那儿
		}
	}()
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	dir, err := ensureRecvDir(cfg.ReceiveDir)
	if err != nil {
		return fmt.Errorf("receive dir: %w", err)
	}
	if dir != cfg.ReceiveDir {
		a.mu.Lock()
		a.cfg.ReceiveDir = dir
		a.mu.Unlock()
		cfg.ReceiveDir = dir
		fmt.Printf("[recv] 原目录不可用，已退到: %s\n", dir)
	}
	r := transfer.NewReceiver(transfer.ReceiveOptions{
		Dir:        cfg.ReceiveDir,
		Port:       cfg.Port,
		DeviceName: cfg.Name,
		ChunkSize:  cfg.ChunkKB << 10,
		OnOffer: func(man *proto.Manifest, peer string) bool {
			a.mu.Lock()
			auto := a.cfg.AutoAccept
			a.lastRecv = map[string]any{
				"phase": "offer", "peer": peer, "rootName": man.RootName,
				"files": man.FileCount, "bytes": man.TotalSize, "at": time.Now().UnixMilli(),
			}
			a.recvPeer = peer
			if auto {
				a.recvBusy.Store(true)
				a.mu.Unlock()
				return true
			}
			// 手动确认：把等待通道挂到 app 上，界面通过 /api/recv/offer 回话。
			// 以前这里直接 return false —— 关掉「自动接受」就变成全部静默拒绝，
			// 发送端只会看到 "receiver declined: declined by user"。
			ch := make(chan bool, 1)
			a.offerCh = ch
			a.mu.Unlock()

			ok := false
			select {
			case ok = <-ch:
			case <-time.After(90 * time.Second):
			}

			a.mu.Lock()
			if a.offerCh == ch {
				a.offerCh = nil
			}
			if ok {
				a.recvBusy.Store(true)
			} else {
				// 拒绝或超时：会话不会走 OnSessionDone，这里自己收尾，
				// 别让界面一直停在「等待确认」。
				a.recvPeer = ""
				a.lastRecv = map[string]any{
					"phase": "declined", "peer": peer, "rootName": man.RootName,
					"files": man.FileCount, "bytes": man.TotalSize, "at": time.Now().UnixMilli(),
				}
			}
			a.mu.Unlock()
			return ok
		},
		OnSessionDone: func(man *proto.Manifest, ok bool, files int, bytes int64, elapsed time.Duration) {
			a.recvBusy.Store(false)
			a.mu.Lock()
			who := a.recvPeer
			what := man.RootName
			a.lastRecv = map[string]any{
				"phase": "done", "peer": who, "rootName": what, "ok": ok, "files": files,
				"bytes": bytes, "elapsedMs": elapsed.Milliseconds(), "at": time.Now().UnixMilli(),
			}
			a.mu.Unlock()
			if a.hist != nil {
				mbps := 0.0
				if secs := elapsed.Seconds(); secs > 0 {
					mbps = float64(bytes) / 1e6 / secs
				}
				if who == "" {
					who = "未知设备"
				}
				if what == "" {
					what = who
				}
				a.hist.Add(HistEntry{
					Kind: HistRecv, Peer: who, RootName: what,
					Files: files, Bytes: bytes, Elapsed: elapsed.Milliseconds(),
					AvgMBps: mbps, OK: ok, Dir: cfg.ReceiveDir,
				})
			}
			a.mu.Lock()
			a.recvPeer = ""
			a.mu.Unlock()
		},
		Progress: func(st transfer.Stats) {
			if st.Phase == "canceled" {
				// 发送端取消或硬断线：界面别再显示「接收中」。
				a.recvBusy.Store(false)
				a.mu.Lock()
				who := a.recvPeer
				if who == "" {
					who = st.Peer
				}
				a.lastRecv = map[string]any{
					"phase": "canceled", "peer": who, "stats": st, "at": time.Now().UnixMilli(),
				}
				a.mu.Unlock()
				a.mu.Lock()
				a.recvPeer = ""
				a.mu.Unlock()
				return
			}
			a.mu.Lock()
			// don't clobber the "done" summary with a trailing progress tick
			if lr := a.lastRecv; lr == nil || lr["phase"] != "done" || st.Phase != "done" {
				a.lastRecv = map[string]any{
					"phase": "receiving", "stats": st, "at": time.Now().UnixMilli(),
				}
			}
			a.mu.Unlock()
		},
	})
	if err := r.Listen(); err != nil {
		return err
	}
	a.rcv = r
	go func() { _ = r.Serve(ctx) }()
	a.mu.Lock()
	a.recvCancel = cancel
	a.mu.Unlock()
	started = true // ctx 交给 Serve 用，失败分支的 defer 不要再 cancel 它
	return nil
}

// startUSBTunnel 给 Android 端开一条反向 USB 通道。
//
// Android 端没法自己跑 adb，所以「平板当发送端走 USB」这件事必须由 PC 配合：
// PC 执行 `adb reverse tcp:45001 tcp:<接收端口>`，之后平板上任何连
// 127.0.0.1:45001 的 socket 都会被 adb 转到 PC 的接收端，全程走 USB 线。
// 平板界面里把这个地址显示成一台叫「USB 直连」的设备，用户点它就行。
//
// 没插线 / 没装 adb 时不算错误，记下原因就好——WiFi 路径照常能用。
func (a *app) startUSBTunnel() {
	const devPort = 45001
	a.mu.Lock()
	pcPort := a.cfg.Port
	adbPath := a.cfg.ADBPath
	a.mu.Unlock()
	if adbPath != "" {
		if _, err := os.Stat(adbPath); err == nil {
			os.Setenv("FISHSEND_ADB", adbPath)
		}
	}
	// 启动路径：完全后台化。adb server 僵死时 adb 命令会无限阻塞，
	// 绝不能让它拖慢窗口弹出。
	go a.usbTunnelInner(devPort, pcPort)
}

// usbTunnelInner 真正去建隧道。启动路径和「重连 USB」按钮共用：
// 启动时外面再包一层 goroutine（绝不阻塞窗口），按钮调用时同步等结果。
func (a *app) usbTunnelInner(devPort, pcPort int) (bool, error) {
	br, err := usb.Reverse("", devPort, pcPort)
	a.mu.Lock()
	if err != nil {
		a.usbRev = nil
		a.usbRevErr = err
	} else {
		a.usbRev = br
		a.usbRevErr = nil
	}
	a.mu.Unlock()
	if err != nil {
		fmt.Printf("[usb] 反向通道未建立: %v\n", err)
		return false, err
	}
	fmt.Printf("[usb] 反向通道就绪: 设备 127.0.0.1:%d -> PC 127.0.0.1:%d (serial=%s)\n", devPort, pcPort, br.Serial)
	return true, nil
}

// stopUSBTunnel 移除反向转发规则。
func (a *app) stopUSBTunnel() {
	a.mu.Lock()
	br := a.usbRev
	a.usbRev = nil
	a.mu.Unlock()
	if br != nil {
		br.Close()
	}
}

// restartDiscovery 用当前配置里的设备名重新起一个发现服务。
// 改名字之后必须重新广播，否则对方列表里还是旧名。
func (a *app) restartDiscovery() {
	a.mu.Lock()
	old := a.disc
	name := a.cfg.Name
	port := a.cfg.Port
	id := a.deviceID
	a.mu.Unlock()

	if old != nil {
		old.Stop()
	}

	svc := discovery.New(discovery.Announce{
		Name: name, Type: "win", Port: port, ID: id, Ver: 1,
	})
	if err := svc.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "discovery restart: %v\n", err)
		return
	}

	a.mu.Lock()
	a.disc = svc
	a.mu.Unlock()
}

// setReceiveDir 切换接收目录并落盘；必要时重启接收服务让新目录生效，
// 以免正在传输的数据落到旧目录里。
// pathErrHint 在 unwrapPathErr 剥掉重复路径之后，再把最常见的几种失败翻成人话。
// 接收目录改动最常踩的就是权限（选了 C:\ 根、Program Files、别的用户的目录、
// 或者只读盘），原始错误只有一句 "Access is denied."，用户不知道该怎么办。
func pathErrHint(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, fs.ErrPermission) || os.IsPermission(err):
		return fmt.Errorf("没有权限。换个位置试试，比如「文档」或「下载」下面的子目录")
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("已存在同名文件，删掉它再试")
	case errors.Is(err, syscall.ENOSPC):
		return fmt.Errorf("磁盘空间不足")
	}
	return err
}

func (a *app) setReceiveDir(dir string) error {
	if dir == "" {
		return fmt.Errorf("目录不能为空")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	// 下面每个失败都必须把**完整路径**带进错误信息。
	// 原来直接 return err，用户只看到 "Access is denied."，完全不知道是哪个目录
	// 出的问题 —— 这个错误在 Windows 上几乎可以出现在任何一级。
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return fmt.Errorf("建不了目录 %s：%w", abs, pathErrHint(unwrapPathErr(err)))
	}
	// 探一个文件确认真的能写
	probe := filepath.Join(abs, ".fs-write-probe")
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("没有写入权限 %s：%w", abs, pathErrHint(unwrapPathErr(err)))
	}
	f.Close()
	if err := os.Remove(probe); err != nil {
		// 能建不能删也算不可用（比如只读挂载 + 已存在的同名文件）
		return fmt.Errorf("能写入但删不掉探测文件 %s：%w", probe, pathErrHint(unwrapPathErr(err)))
	}

	a.mu.Lock()
	old := a.cfg.ReceiveDir
	a.cfg.ReceiveDir = abs
	rcv := a.rcv
	cancel := a.recvCancel
	a.mu.Unlock()
	if err := a.saveConfig(); err != nil {
		return err
	}
	if old == abs || rcv == nil {
		return nil
	}
	// 有传输在跑就别动，等它传完下次启动/再改才生效
	if a.recvBusy.Load() {
		return fmt.Errorf("正在传输中，等这次传完再改接收目录")
	}
	if cancel != nil {
		cancel()
	}
	// 给旧监听一点时间释放端口
	time.Sleep(120 * time.Millisecond)
	a.mu.Lock()
	a.recvCancel = nil
	a.rcv = nil
	a.mu.Unlock()
	ctx, c2 := context.WithCancel(context.Background())
	a.mu.Lock()
	a.recvCancel = c2
	a.mu.Unlock()
	return a.startReceiver(ctx)
}

// ---------- send ----------

func (a *app) startSend(peerAddr string, paths []string, lanes int, strict, noMTime, noCRC bool) (*sendJob, error) {
	return a.startSendMulti([]string{peerAddr}, paths, lanes, strict, noMTime, noCRC, 0)
}

// startSendMulti 是多轨版本：peerAddrs 里的每个地址都是同一台接收端设备的
// 另一条链路（手机的 2.4G IP、5G IP、USB 经 adb forward 的 127.0.0.1:port）。
// lane 会在这些地址间轮转分摊，总吞吐约等于各链路之和。
// noCRC 关掉逐块 CRC32C：接收端每 MB 的 CPU 从 6.2ms 降到 2.1ms，
// 实测 USB 单轨 168.9→190.1 MB/s、双轨 198.2→216.5 MB/s（平板侧 CPU 104%→48%）。
func (a *app) startSendMulti(peerAddrs []string, paths []string, lanes int, strict, noMTime, noCRC bool, chunkKB int) (*sendJob, error) {
	if len(peerAddrs) == 0 {
		return nil, fmt.Errorf("no peer address")
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no paths")
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("path %q: %w", p, err)
		}
	}
	if lanes <= 0 || lanes > 16 {
		a.mu.Lock()
		lanes = a.cfg.Lanes
		a.mu.Unlock()
	}
	if chunkKB < 128 || chunkKB > 16384 {
		a.mu.Lock()
		chunkKB = a.cfg.ChunkKB
		a.mu.Unlock()
		if chunkKB < 128 || chunkKB > 16384 {
			chunkKB = 1024
		}
	}
	// 多地址时 lane 数不该比通道数还少，否则有一条链路一条 lane 都分不到。
	// 但不强行拔高：用户显式设小 lane 数是想要「少连接、低开销」，尊重它。
	ctx, cancel := context.WithCancel(context.Background())
	j := &sendJob{
		ID: a.jobSeq.Add(1), Peer: peerAddrs[0], Peers: peerAddrs, Paths: paths,
		State: "walking", StartAt: time.Now().UnixMilli(), cancel: cancel,
	}
	a.mu.Lock()
	a.jobs[j.ID] = j
	a.mu.Unlock()
	go a.runSend(ctx, j, lanes, strict, noMTime, noCRC, chunkKB)
	return j, nil
}

func (a *app) runSend(ctx context.Context, j *sendJob, lanes int, strict, noMTime, noCRC bool, chunkKB int) {
	set := func(state string) {
		a.mu.Lock()
		j.State = state
		a.mu.Unlock()
	}
	rootName, items, total, err := transfer.WalkPaths(j.Paths)
	if err != nil {
		set("error")
		a.mu.Lock()
		j.Error = err.Error()
		a.mu.Unlock()
		return
	}
	// 只发单个文件时 WalkPaths 给不出 rootName。这个值也会进 manifest，
	// 所以不能直接改 rootName（会让对端多建一层同名目录），只给历史记录用个显示名。
	histName := rootName
	if histName == "" && len(items) == 1 && !items[0].IsDir {
		histName = items[0].RelPath
	}
	set("sending")
	a.mu.Lock()
	name := a.cfg.Name
	a.mu.Unlock()
	if a.disc != nil {
		a.disc.SetBusy(true)
		defer a.disc.SetBusy(false)
	}
	addrs := j.Peers
	if len(addrs) == 0 {
		addrs = []string{j.Peer}
	}
	res, err := transfer.SendMulti(ctx, addrs, rootName, items, total, transfer.SendOptions{
		Lanes: lanes, ChunkSize: chunkKB << 10, StrictHash: strict, NoMTime: noMTime, NoCRC: noCRC, DeviceName: name,
	}, func(st transfer.Stats) {
		a.mu.Lock()
		j.Stats = st
		a.mu.Unlock()
	})
	a.mu.Lock()
	if err != nil {
		if ctx.Err() != nil {
			j.State = "canceled"
		} else {
			j.State = "error"
			j.Error = err.Error()
		}
		a.mu.Unlock()
		return
	}
	j.State = "done"
	j.Result = res
	peer := j.Stats.Peer
	if len(j.Peers) > 1 {
		peer = strings.Join(j.Peers, " + ")
	}
	a.mu.Unlock()

	if a.hist != nil {
		a.hist.Add(HistEntry{
			Kind: HistSend, Peer: peer, Addr: peer, RootName: histName,
			Files: res.Files, Bytes: res.Bytes, Elapsed: res.Elapsed.Milliseconds(),
			AvgMBps: res.AvgMBps, OK: true,
			Paths: append([]string(nil), j.Paths...),
		})
	}
}

// ---------- HTTP ----------

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	w.WriteHeader(code)
	writeJSON(w, map[string]string{"error": msg})
}

func (a *app) routes(mux *http.ServeMux) {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(indexGlassHTML))
	})
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		cfg := a.cfg
		jobs := make([]*sendJob, 0, len(a.jobs))
		for _, j := range a.jobs {
			jobs = append(jobs, j)
		}
		lastRecv := a.lastRecv
		a.mu.Unlock()
		var peers []discovery.Peer
		if a.disc != nil {
			peers = a.disc.Peers()
		}
		if peers == nil {
			peers = []discovery.Peer{}
		}
		addr := ""
		if a.rcv != nil {
			addr = a.rcv.Addr()
		}
		rounds := 0
		if a.disc != nil {
			rounds = a.disc.Rounds()
		}
		recvErr := ""
		if a.recvStartErr != nil {
			recvErr = a.recvStartErr.Error()
		}
		// 反向 USB 通道状态：Android 端靠这个把自己的 127.0.0.1:45001 显示成
		// 一台「USB 直连」设备。usbDevPort 是设备侧要连的端口。
		a.mu.Lock()
		usbOK := a.usbRev != nil
		usbSerials := []string{}
		if a.usbRev != nil {
			usbSerials = append(usbSerials, a.usbRev.SerialList...)
			if len(usbSerials) == 0 && a.usbRev.Serial != "" {
				usbSerials = append(usbSerials, a.usbRev.Serial)
			}
		}
		usbErr := ""
		if a.usbRevErr != nil {
			usbErr = a.usbRevErr.Error()
		}
		usbDevs := append([]string(nil), a.usbDevs...)
		pendingPaths := append([]string(nil), a.pendingPaths...)
		a.mu.Unlock()
		usbConnected := usbOK || len(usbDevs) > 0
		if len(usbSerials) == 0 && len(usbDevs) > 0 {
			usbSerials = usbDevs
		}
		backupStatus := map[string]any{}
		if a.hub != nil {
			a.mu.Lock()
			clientCfg := a.cfg.BackupClient
			usbData := a.yyUSBActive
			a.mu.Unlock()
			backupStatus = map[string]any{"hub": a.hub.Status(), "endpoint": a.yyEndpoint(), "client": clientCfg, "usbData": usbData}
		}
		writeJSON(w, map[string]any{
			"name": cfg.Name, "version": version, "config": cfg,
			"recvAddr": addr, "peers": peers, "jobs": jobs,
			"lastRecv": lastRecv, "busy": a.recvBusy.Load(),
			"localIPs": discovery.LocalIPv4s(), "discRounds": rounds,
			"recvError":  recvErr,
			"usbReverse": usbOK, "usbDevPort": 45001, "usbReverseError": usbErr,
			"pendingPaths": pendingPaths,
			// 连接状态条：USB 是否已连 + 无线网卡当前频段/信道/SSID。
			"linkStatus": map[string]any{
				"usbConnected": usbConnected, "usbSerials": usbSerials,
				"wifi": wifiLinkSnapshot(),
			},
			// 完整性级别：explorerBlocked 为 true 时「打开接收目录」注定打不开
			// （UIPI 挡住 Low 进程驱动 Medium 的资源管理器），界面要改走内嵌浏览器。
			"integrity":       integrityName(tokenIntegrity()),
			"explorerBlocked": explorerBlocked(),
			"installed":       alreadyInstalled(),
			"backup":          backupStatus,
		})
	})
	// /api/refresh forces an immediate discovery announce + probe round, so the
	// peer list updates without waiting for the 2s ticker.
	mux.HandleFunc("/api/refresh", func(w http.ResponseWriter, r *http.Request) {
		if a.disc != nil {
			a.disc.Refresh()
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	// /api/open-paths：资源管理器右键「用 YYsend 发送」（或命令行带路径启动）
	// 把路径交给正在运行的界面。路径暂存在 a.pendingPaths，界面 poll /api/state
	// 时拿到并 addPaths()，消费完调 /api/open-paths/ack 清空。
	mux.HandleFunc("/api/open-paths", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in struct {
			Paths []string `json:"paths"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		clean := make([]string, 0, len(in.Paths))
		for _, p := range in.Paths {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			abs, err := filepath.Abs(p)
			if err != nil {
				continue
			}
			if _, err := os.Stat(abs); err != nil {
				continue
			}
			clean = append(clean, abs)
		}
		if len(clean) == 0 {
			httpErr(w, 400, "no valid paths")
			return
		}
		a.mu.Lock()
		seen := make(map[string]bool, len(a.pendingPaths))
		for _, p := range a.pendingPaths {
			seen[p] = true
		}
		added := 0
		for _, p := range clean {
			if !seen[p] {
				a.pendingPaths = append(a.pendingPaths, p)
				seen[p] = true
				added++
			}
		}
		a.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true, "added": added})
	})
	mux.HandleFunc("/api/open-paths/ack", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		a.mu.Lock()
		a.pendingPaths = nil
		a.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true})
	})
	// /api/usb/reverse 重建反向 USB 通道（刚插上线 / 换了设备时点一下）。
	// 按钮调用时同步等结果，用户能看到成功/失败；启动路径走的是 goroutine 版。
	mux.HandleFunc("/api/usb/reverse", func(w http.ResponseWriter, r *http.Request) {
		a.stopUSBTunnel()
		a.mu.Lock()
		pcPort := a.cfg.Port
		a.mu.Unlock()
		ok, err := a.usbTunnelInner(45001, pcPort)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		writeJSON(w, map[string]any{"ok": ok, "error": msg, "devPort": 45001})
	})
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in config
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		a.mu.Lock()
		if in.Name != "" {
			a.cfg.Name = in.Name
		}
		if in.ReceiveDir != "" {
			a.cfg.ReceiveDir = in.ReceiveDir
		}
		if in.Lanes > 0 && in.Lanes <= 16 {
			a.cfg.Lanes = in.Lanes
		}
		if in.ChunkKB >= 128 && in.ChunkKB <= 16384 {
			a.cfg.ChunkKB = in.ChunkKB
		}
		a.cfg.StrictHash = in.StrictHash
		a.cfg.AutoAccept = in.AutoAccept
		a.cfg.USBChannel = in.USBChannel
		// 只接受内置主题 id，避免旧版/手改配置里出现无效值让界面回退不了。
		switch in.Theme {
		case "ocean", "violet", "ember", "forest", "graphite":
			a.cfg.Theme = in.Theme
		}
		a.mu.Unlock()
		if err := a.saveConfig(); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	})
	// 界面心跳：窗口关掉后服务自动退出，不留幽灵进程。
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		a.lastPing.Store(time.Now().UnixNano())
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/api/open-github", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		const repo = "https://github.com/emmm00/YYsend"
		if err := openURLInBrowser(repo); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true, "url": repo})
	})
	// 原生「选择文件」对话框。
	mux.HandleFunc("/api/pick-files", func(w http.ResponseWriter, r *http.Request) {
		paths, err := pickFiles()
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		if paths == nil {
			paths = []string{}
		}
		writeJSON(w, map[string]any{"ok": true, "paths": paths})
	})
	// 原生「选择文件夹」对话框。
	mux.HandleFunc("/api/pick-dir", func(w http.ResponseWriter, r *http.Request) {
		dir, err := pickDir()
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true, "path": dir})
	})
	// /api/history 返回传输历史；DELETE 清空
	mux.HandleFunc("/api/history", func(w http.ResponseWriter, r *http.Request) {
		if a.hist == nil {
			writeJSON(w, map[string]any{"entries": []HistEntry{}})
			return
		}
		switch r.Method {
		case http.MethodDelete:
			a.hist.Clear()
			writeJSON(w, map[string]any{"ok": true})
		default:
			writeJSON(w, map[string]any{"entries": a.hist.List()})
		}
	})
	// /api/pick-recvdir 弹原生目录选择框，选完立即切换接收目录
	mux.HandleFunc("/api/pick-recvdir", func(w http.ResponseWriter, r *http.Request) {
		dir, err := pickDir()
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if dir == "" {
			writeJSON(w, map[string]any{"ok": false, "canceled": true})
			return
		}
		if err := a.setReceiveDir(dir); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "dir": dir})
	})
	// /api/recvdir 直接设置接收目录（网页界面用，免弹框）
	mux.HandleFunc("/api/recvdir", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in struct {
			Dir string `json:"dir"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		if err := a.setReceiveDir(in.Dir); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true, "dir": in.Dir})
	})
	mux.HandleFunc("/api/send", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in struct {
			Addr    string   `json:"addr"`
			Addrs   []string `json:"addrs"` // 多轨：一次给多个地址（设备各网卡 + USB 转发口）
			Paths   []string `json:"paths"`
			Lanes   int      `json:"lanes"`
			ChunkKB int      `json:"chunkKB"`
			Strict  bool     `json:"strict"`
			NoMTime bool     `json:"noMTime"`
			NoCRC   bool     `json:"noCRC"`
			USB     bool     `json:"usb"`    // 是否额外拉一条 USB 通道
			Serial  string   `json:"serial"` // USB 通道指定的设备序列号（空=唯一设备）
			DevPort int      `json:"devPort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}

		// 收集全部通道：addrs（多网卡）+ addr（单地址兼容旧调用）+ 可选 USB。
		var addrs []string
		seen := map[string]bool{}
		add := func(s string) {
			s = strings.TrimSpace(s)
			if s == "" {
				return
			}
			if !strings.Contains(s, ":") {
				s = fmt.Sprintf("%s:%d", s, proto.DefaultPort)
			}
			if seen[s] {
				return
			}
			seen[s] = true
			addrs = append(addrs, s)
		}
		for _, s := range in.Addrs {
			add(s)
		}
		add(in.Addr)

		var usbBr *usb.Bridge
		// 「有 USB 就用」：不再让用户在 UI 上选 WiFi 还是 USB。
		// 插着数据线时自动拉一条 adb forward 通道并入多轨；
		// 失败且还有网络地址时不报错，照常走 WiFi。
		if true {
			devPort := in.DevPort
			if devPort <= 0 {
				devPort = proto.DefaultPort
			}
			if br, err := usb.Connect(in.Serial, devPort); err == nil {
				usbBr = br
				add(br.Addr())
			} else if len(addrs) == 0 {
				// 只剩 USB 一条路又建不起来，才真的失败
				httpErr(w, 400, err.Error())
				return
			}
			// 还有网络通道时不中止：能传多少传多少
		}

		if len(addrs) == 0 {
			httpErr(w, 400, "addr required")
			return
		}
		j, err := a.startSendMulti(addrs, in.Paths, in.Lanes, in.Strict, in.NoMTime, in.NoCRC, in.ChunkKB)
		if err != nil {
			if usbBr != nil {
				usbBr.Close()
			}
			httpErr(w, 400, err.Error())
			return
		}
		if usbBr != nil {
			// 任务结束后自动拆除 adb 转发
			go func() {
				for {
					time.Sleep(time.Second)
					a.mu.Lock()
					job := a.jobs[j.ID]
					done := job == nil || job.State != "sending"
					a.mu.Unlock()
					if done {
						break
					}
				}
				usbBr.Close()
			}()
		}
		writeJSON(w, map[string]any{"id": j.ID, "channels": addrs})
	})
	// /api/usb/devices 列出通过 USB 连接的 Android 设备
	mux.HandleFunc("/api/usb/devices", func(w http.ResponseWriter, r *http.Request) {
		adbPath, err := usb.FindADB()
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error(), "devices": []string{}})
			return
		}
		devs, err := usb.Devices(adbPath)
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error(), "adb": adbPath, "devices": []string{}})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "adb": adbPath, "devices": devs})
	})
	// /api/usb/send 通过 USB 通道发送（自动建 adb 转发，走线不走 WiFi）
	mux.HandleFunc("/api/usb/send", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in struct {
			Paths   []string `json:"paths"`
			Lanes   int      `json:"lanes"`
			Strict  bool     `json:"strict"`
			NoMTime bool     `json:"noMTime"`
			NoCRC   bool     `json:"noCRC"`
			Serial  string   `json:"serial"`
			DevPort int      `json:"devPort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		if in.DevPort <= 0 {
			in.DevPort = proto.DefaultPort
		}
		if in.Lanes <= 0 {
			in.Lanes = 8
		}
		br, err := usb.Connect(in.Serial, in.DevPort)
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		j, err := a.startSend(br.Addr(), in.Paths, in.Lanes, in.Strict, in.NoMTime, in.NoCRC)
		if err != nil {
			br.Close()
			httpErr(w, 400, err.Error())
			return
		}
		// 任务结束后自动拆除转发
		go func() {
			for {
				time.Sleep(time.Second)
				a.mu.Lock()
				job := a.jobs[j.ID]
				a.mu.Unlock()
				if job == nil {
					break
				}
				st := job.State
				if st != "walking" && st != "sending" {
					break
				}
			}
			br.Close()
		}()
		writeJSON(w, map[string]any{"id": j.ID, "usb": true, "addr": br.Addr(), "serial": br.Serial})
	})
	mux.HandleFunc("/api/cancel", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in struct {
			ID int64 `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		a.mu.Lock()
		j := a.jobs[in.ID]
		a.mu.Unlock()
		if j == nil {
			httpErr(w, 404, "job not found")
			return
		}
		j.cancel()
		writeJSON(w, map[string]bool{"ok": true})
	})
	// /api/recv/offer 是「自动接受」关闭时，界面点接收/拒绝的回话入口。
	mux.HandleFunc("/api/recv/offer", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in struct {
			Accept bool `json:"accept"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		a.mu.Lock()
		ch := a.offerCh
		a.offerCh = nil
		a.mu.Unlock()
		if ch == nil {
			writeJSON(w, map[string]any{"ok": false, "error": "没有等待确认的接收请求"})
			return
		}
		ch <- in.Accept
		writeJSON(w, map[string]any{"ok": true, "accept": in.Accept})
	})
	mux.HandleFunc("/api/open-dir", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		dir := a.cfg.ReceiveDir
		a.mu.Unlock()
		// 目录得先存在，否则 explorer 静默什么都不做
		if err := os.MkdirAll(dir, 0o755); err != nil {
			writeJSON(w, map[string]any{"ok": false,
				"error": fmt.Sprintf("建不了目录 %s：%v", dir, unwrapPathErr(err))})
			return
		}
		// 进程跑在低完整性（Low）时，UIPI 会挡掉所有「打开文件夹」的系统 API，
		// 继续往下试只是把同一件事失败三遍（实测 explore ret=5 / open ret=5 /
		// SHOpenFolderAndSelectItems hr=0x80070005），还会白白复制一次剪贴板。
		// 直接告诉界面「打不开，走内嵌浏览器」，并给出可点的修复入口。
		if explorerBlocked() {
			writeJSON(w, map[string]any{"ok": false, "blocked": true,
				"integrity": integrityName(tokenIntegrity()), "dir": dir,
				"error": "当前程序以「低」完整性运行，Windows 不允许它驱动资源管理器窗口。请改用下面的文件浏览器，或点「一键修复」。"})
			return
		}
		// 同步执行并把错误带回去 —— 老实现是 go func + 吞掉 error，
		// 打不开时界面永远显示成功，用户只能看到「没反应」。
		if err := execExplorer(dir); err != nil {
			// 路径已复制到剪贴板算「半成功」：窗口没开，但用户拿得到路径。
			var cbErr *openDirClipboardError
			if errors.As(err, &cbErr) {
				writeJSON(w, map[string]any{"ok": false, "copied": true,
					"error": err.Error(), "dir": dir})
				return
			}
			writeJSON(w, map[string]any{"ok": false, "error": err.Error(), "dir": dir})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "dir": dir})
	})
	// /api/open-file：在资源管理器中打开文件所在目录（能选中文件时尽量选中）。
	// 发送文件列表的「定位」按钮、最新接收记录的「打开所在位置」都用它。
	mux.HandleFunc("/api/open-file", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, http.StatusMethodNotAllowed, "只支持 POST")
			return
		}
		var in struct {
			Path        string `json:"path"`
			FallbackDir string `json:"fallbackDir"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		p := strings.TrimSpace(in.Path)
		abs, _ := filepath.Abs(p)
		st, err := os.Stat(abs)
		if err != nil || p == "" {
			// 最新接收记录可能因为改名/单文件落盘层级不同找不到精确路径，
			// 退回打开接收目录，不让按钮变成「点了没反应」。
			abs, _ = filepath.Abs(strings.TrimSpace(in.FallbackDir))
			st, err = os.Stat(abs)
		}
		if err != nil || abs == "" {
			writeJSON(w, map[string]any{"ok": false, "error": "找不到文件或所在目录"})
			return
		}
		if explorerBlocked() {
			writeJSON(w, map[string]any{"ok": false, "blocked": true, "dir": abs,
				"error": "当前程序以「低」完整性运行，Windows 不允许它驱动资源管理器窗口。请点「一键修复」。"})
			return
		}
		if st != nil && st.IsDir() {
			err = openExplorer(abs)
		} else {
			err = openExplorerFile(abs)
		}
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error(), "dir": abs})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "dir": abs})
	})
	// /api/relocate 触发「一键搬家」：弹一次 UAC 拉起高完整性实例，
	// 把 exe + 配置 + 历史拷到 %LOCALAPPDATA%\FishSend 并改快捷方式。
	// 之后从快捷方式启动就是中等完整性，资源管理器 API 全部恢复。
	mux.HandleFunc("/api/relocate", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, http.StatusMethodNotAllowed, "只支持 POST")
			return
		}
		if err := requestRelocate(); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, map[string]any{"ok": true,
			"note": "已弹出授权框，同意后请关闭当前窗口并从开始菜单的 YYsend 重新启动。"})
	})
}

func execExplorer(dir string) error {
	// implemented in explorer_windows.go / explorer_other.go
	return openExplorer(dir)
}

// ---------- main ----------

func usage() {
	fmt.Print(`YYsend ` + version + ` — 局域网极速传输 (Win/Android 通用协议)

用法:
  fishsend                     启动服务 + 本地 Web 界面 (默认 http://127.0.0.1:42980)
  fishsend send <addr> <paths...>   命令行发送 (addr 可省略端口, 默认 42990)
  fishsend usb <paths...>      通过 USB 线发送到已连接的 Android 设备（最快, 绕开 WiFi）
  fishsend recv [-dir DIR]     只启动接收服务 (前台)
  fishsend peers               列出局域网内发现的设备
  fishsend usbdev              列出通过 USB 连接的 Android 设备
  fishsend bench <addr> [-n N] [-size MB] [-lanes K]   基准测试

选项 (send/bench):
  -lanes N      并行连接数 (默认 4/8, 上限 16; 小文件多时 8 最快)
  -strict       整文件 xxhash64 严格校验 (默认只校验每块 CRC32C)
  -no-mtime     接收端不保留文件时间戳 (命令行调试用)
  -no-crc       关掉逐块 CRC32C 校验 (接收端 CPU 降 3 倍; TCP 本身有校验和)
  -usb          自动改用 USB 通道直连（等价于 fishsend usb）

  多轨: send 的第一个参数可以用逗号分隔多个地址，同一台设备的不同链路会
  并发传同一份数据，总速度接近各链路之和。例如同时走 WiFi 和 USB:
    fishsend send -lanes 12 -no-crc "10.0.0.5:42990,127.0.0.1:42991" big.bin

  注意: 多轨的 WiFi 轨最好是「一跳」(设备自己开热点、电脑直连它)。
  两端都连同一个第三方热点时每个字节要过两次空口，WiFi 轨会被砍到 ~34 MB/s;
  换成一跳能到 ~103 MB/s，双轨才有 305 MB/s 这种叠加效果。
  双频(2.4G+5G)并发由厂商双 WLAN 能力决定，需系统先给出两个 IP。

选项 (usb):
  -serial S     指定 adb 设备序列号 (默认取唯一在线设备)
  -port N       设备侧端口 (默认 42990)
  -lanes N      并行连接数 (默认 8, USB 上越多越快)
`)
}

func main() {
	args := os.Args[1:]
	// 「启动时自动提权」拉起的实例带着这个标记：它已经是高完整性，
	// 不能再弹一次 UAC —— 否则会无限循环。
	elevated := false
	if len(args) > 0 && args[0] == elevateSubcmd {
		elevated = true
		args = args[1:]
	}
	// 这个 exe 是 GUI 子系统编出来的（双击不弹黑框）。
	// 但只要是从命令行带参数启动，就把控制台接回来，让输出照常可见。
	if len(args) > 0 {
		attachParentConsole()
	}
	// 「一键搬家」的提权实例：requestRelocate 用 runas 拉起的就是这一条。
	// 必须放在单实例锁之前 —— 提权实例和原实例是两个不同完整性的进程，
	// 抢同一个互斥体会让搬家静默失败（其实原实例本来就没抢过锁也无所谓，
	// 但显式放在前面更保险）。
	if len(args) >= 1 && args[0] == relocateSubcmd {
		dst := ""
		if len(args) >= 2 {
			dst = args[1]
		}
		if dst == "" {
			dst = installDir()
		}
		os.Exit(runRelocate(dst))
	}
	if len(args) == 0 {
		// 双击启动：先抢单实例锁。已经有实例在跑就把它窗口叫到前台，
		// 不能再傻乎乎地去绑端口然后静默 os.Exit —— 用户会以为「点了没反应」。
		if !claimSingleInstance() {
			return
		}
		if !elevated && explorerBlocked() {
			// 低完整性下所有「打开资源管理器」的系统 API 都被 UIPI 挡死，
			// 而子进程只会继承低完整性 —— 只有 runas 提权能真正解决。
			// 必须先放锁再提权：提权实例一启动就会去抢同一把锁。
			releaseSingleInstance()
			if relaunchElevated() {
				return
			}
			// 用户拒绝了授权：把锁拿回来，照常以低完整性继续跑，
			// 界面会退回内置文件浏览器。
			if !claimSingleInstance() {
				return
			}
		}
		cmdServe(args)
		return
	}
	switch args[0] {
	case "send":
		cmdSend(args[1:])
	case "usb":
		cmdUSB(args[1:])
	case "usbdev":
		cmdUSBDev()
	case "recv":
		cmdRecv(args[1:])
	case "peers":
		cmdPeers()
	case "bench":
		cmdBench(args[1:])
	case "serve":
		cmdServe(args[1:])
	case "-h", "--help", "help":
		usage()
	default:
		// 资源管理器右键「用 YYsend 发送」直接把文件/文件夹路径当参数传进来
		// （YYsend.exe "C:\path\file.bin"）。也支持一次传多个路径。
		if files, ok := pathArgs(args); ok {
			cmdOpenPaths(files)
			return
		}
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		usage()
		os.Exit(2)
	}
}

// startupOpenPaths 是「带路径直接启动」时暂存的路径：此刻还没有 app 实例
// （也就没有 pendingPaths 可写），等 cmdServe 建好 app 后再塞进去。
var startupOpenPaths []string

// pathArgs 判断命令行参数是否全部是存在的本地路径（右键菜单会这样传）。
func pathArgs(args []string) ([]string, bool) {
	if len(args) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(args))
	for _, s := range args {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, err := os.Stat(s); err != nil {
			return nil, false
		}
		out = append(out, s)
	}
	return out, len(out) > 0
}

// postOpenPaths 把文件路径 POST 给已运行实例的 /api/open-paths。
func postOpenPaths(webPort int, paths []string) bool {
	body, err := json.Marshal(map[string]any{"paths": paths})
	if err != nil {
		return false
	}
	cl := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := cl.Post(fmt.Sprintf("http://127.0.0.1:%d/api/open-paths", webPort),
		"application/json", strings.NewReader(string(body)))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// cmdOpenPaths 处理「带文件路径启动」：
//  1. YYsend 已在运行 → 把路径转给那个实例，并把它的窗口带到前台；
//  2. 没有实例 → 带这批路径启动界面（进入发送列表）。
func cmdOpenPaths(paths []string) {
	a := newApp()
	if postOpenPaths(a.cfg.WebPort, paths) {
		for i := 0; i < 5; i++ {
			if focusWindowNow() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		return // headless 实例（-no-window serve）没有窗口：路径已送达即可
	}
	startupOpenPaths = append([]string(nil), paths...)
	if !claimSingleInstance() {
		// 没抢到锁：已有实例（可能刚启动还没开始监听）。稍等重试 POST。
		for i := 0; i < 15; i++ {
			time.Sleep(300 * time.Millisecond)
			if postOpenPaths(a.cfg.WebPort, paths) {
				focusWindowNow()
				return
			}
		}
		return
	}
	cmdServe(nil)
}

func newApp() *app {
	exe, err := os.Executable()
	dir := "."
	if err == nil {
		dir = filepath.Dir(exe)
	}
	cfgPath := filepath.Join(dir, "fishsend.json")
	cfg := loadConfig(cfgPath)
	hist := loadHistory(filepath.Join(dir, "fishsend-history.json"))
	a := &app{cfg: cfg, cfgPath: cfgPath, jobs: map[int64]*sendJob{}, deviceID: randID(), hist: hist, hub: backuphub.New()}
	// 首次启动/旧配置会补齐备份仓库目录、端口与随机口令，立刻落盘，避免每次启动都换口令。
	_ = a.saveConfig()
	return a
}

func randID() string {
	b := make([]byte, 8)
	_, _ = readRand(b)
	return fmt.Sprintf("%x", b)
}

func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	webPort := fs.Int("web", 0, "web ui port")
	name := fs.String("name", "", "device name")
	dir := fs.String("dir", "", "receive dir")
	port := fs.Int("port", 0, "transfer port")
	noWindow := fs.Bool("no-window", false, "不弹出应用窗口（纯服务模式）")
	save := fs.Bool("save", false, "把本次命令行参数写回配置（默认只临时生效）")
	_ = fs.Parse(args)
	a := newApp()
	if err := a.applyBackupHub(a.cfg.BackupRepo); err != nil {
		fmt.Fprintf(os.Stderr, "backup hub: %v\n", err)
	}
	// 启动后自动把 USB 数据通道（adb reverse）建好，备份页一打开就能显示并走 USB，不用等某个操作触发。
	if a.cfg.BackupRepo.Enabled && strings.TrimSpace(a.cfg.BackupRepo.Dir) != "" && !a.cfg.BackupClient.UseWiFi {
		go func() {
			time.Sleep(1500 * time.Millisecond)
			if _, _, err := a.yyForward(); err == nil {
				_ = a.saveConfig()
			}
		}()
	}
	defer a.hub.Stop()
	if len(startupOpenPaths) > 0 {
		a.pendingPaths = append(a.pendingPaths, startupOpenPaths...)
		startupOpenPaths = nil
	}
	if *webPort > 0 {
		a.cfg.WebPort = *webPort
	}
	if *name != "" {
		a.cfg.Name = *name
	}
	if *dir != "" {
		a.cfg.ReceiveDir = *dir
	}
	if *port > 0 {
		a.cfg.Port = *port
	}
	// 之前这里无条件回写，导致带临时端口的调试/截图一跑就把用户配置改坏
	// （下次双击启动还在用那个临时端口）。只有明确要保存才落盘。
	if *save {
		_ = a.saveConfig()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer a.stopUSBTunnel()

	// 接收端起不来不该让整个程序退出：界面照开，用户点「更改接收目录…」就能救回来。
	if err := a.startReceiver(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "receiver: %v\n", err)
		a.recvStartErr = err
		// 目录全建不出来（受限账户 / 受控文件夹访问 / 被沙箱拖进来的子进程）时，
		// 自动兜底已经没招了，直接弹个选择框让用户指一个能写的目录。
		if isDirErr(err) {
			if dir, perr := pickDir(); perr == nil && dir != "" {
				if serr := a.setReceiveDir(dir); serr == nil {
					a.recvStartErr = nil
					fmt.Printf("[recv] 已改用用户选择的目录: %s\n", dir)
				} else {
					a.recvStartErr = serr
				}
			}
		}
	} else {
		a.recvStartErr = nil
	}
	a.disc = discovery.New(discovery.Announce{
		Name: a.cfg.Name, Type: "win", Port: a.cfg.Port, ID: a.deviceID, Ver: 1,
	})
	if err := a.disc.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "discovery: %v (continuing without it)\n", err)
	} else {
		defer a.disc.Stop()
	}
	// 反向 USB 通道：让 Android 端也能「发到 127.0.0.1:45001 就走 USB 线」。
	// 设备端不需要任何 adb 能力，隧道由 PC 建。没有插线就静默跳过，
	// 插上后用户可以点界面的「重连 USB」再试（或重启 App）。
	a.startUSBTunnel()
	// 之后后台持续监视 ADB 设备：插线/授权后自动补建反向隧道并刷新状态，
	// 不再需要用户重启 App 或手动点「重连 USB」。
	go a.watchUSB(ctx)

	mux := http.NewServeMux()
	a.routes(mux)
	a.backupRoutes(mux)
	srv := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", a.cfg.WebPort), Handler: mux}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()

	// 先绑定端口再开窗口，避免窗口抢在服务前面加载出白页。
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "web: %v\n", err)
		fatalBox(fmt.Sprintf("无法启动界面服务：\n%v\n\n端口 %d 可能被别的程序占用。\n可以改配置里的 webPort 再试。", err, a.cfg.WebPort), mbIconError)
		os.Exit(1)
	}
	// 先让 HTTP 服务真正跑起来（Accept 请求），再创建 WebView 窗口，避免窗口偶尔抢在服务前加载出黑屏。
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "web: %v\n", err)
		}
	}()

	fmt.Printf("FishSend %s  name=%s\n", version, a.cfg.Name)
	fmt.Printf("  接收目录: %s\n", a.cfg.ReceiveDir)
	fmt.Printf("  传输端口: %d   Web 界面: http://127.0.0.1:%d\n", a.cfg.Port, a.cfg.WebPort)

	// 双击启动（无参数）时直接开原生窗口；-no-window 则只跑后台服务。
	if !*noWindow {
		url := fmt.Sprintf("http://127.0.0.1:%d/", a.cfg.WebPort)
		fmt.Printf("  正在打开界面窗口…\n")
		// 窗口在自己的线程里跑消息循环，服务继续在后台。
		done := make(chan struct{})
		// guiOK 用来判断窗口到底是「正常关掉了」还是「压根没建出来」。
		// 后者如果不管，进程会安静地留在后台，用户看到的就是「点了没反应」。
		guiOK := make(chan bool, 1)
		go func() {
			ok := runGUI(a, url)
			guiOK <- ok
			close(done)
		}()
		go func() {
			<-done
			if !<-guiOK {
				fatalBox(fmt.Sprintf("YYsend 窗口没能创建出来。\n\n后台服务仍在运行，可以用浏览器打开：\n%s\n\n如果一直打不开，请检查是否有其它 fishsend.exe 在运行。", url), mbIconWarning)
			}
			stop() // 关窗即退出
		}()
	}

	<-ctx.Done()
}

func cmdRecv(args []string) {
	fs := flag.NewFlagSet("recv", flag.ExitOnError)
	dir := fs.String("dir", "", "receive dir")
	port := fs.Int("port", 0, "transfer port")
	name := fs.String("name", "", "device name")
	_ = fs.Parse(args)
	a := newApp()
	if *dir != "" {
		a.cfg.ReceiveDir = *dir
	}
	if *port > 0 {
		a.cfg.Port = *port
	}
	if *name != "" {
		a.cfg.Name = *name
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := a.startReceiver(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "receiver: %v\n", err)
		fatalBox("无法启动接收服务：\n"+describeRecvErr(err, a.cfg.Port), mbIconError)
		os.Exit(1)
	}
	a.disc = discovery.New(discovery.Announce{
		Name: a.cfg.Name, Type: "win", Port: a.cfg.Port, ID: a.deviceID, Ver: 1,
	})
	if err := a.disc.Start(); err == nil {
		defer a.disc.Stop()
	}
	fmt.Printf("接收中: %s → %s (Ctrl+C 退出)\n", a.rcv.Addr(), a.cfg.ReceiveDir)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	last := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			a.mu.Lock()
			lr := a.lastRecv
			a.mu.Unlock()
			if lr == nil {
				continue
			}
			b, _ := json.Marshal(lr)
			if string(b) != last {
				last = string(b)
				fmt.Println(string(b))
			}
		}
	}
}

func cmdSend(args []string) {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	lanes := fs.Int("lanes", 4, "parallel lanes")
	strict := fs.Bool("strict", false, "full-file xxhash64 verify")
	noMTime := fs.Bool("no-mtime", false, "不保留源文件修改时间（小文件快 ~28%）")
	noCRC := fs.Bool("no-crc", false, "关闭逐块 CRC32C 校验（接收端 CPU 省一大截；TCP 本身有校验和）")
	name := fs.String("name", "", "device name")
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) < 2 {
		fmt.Fprintln(os.Stderr, "usage: fishsend send <addr[,addr2,...]> <paths...> [-lanes N] [-strict]")
		fmt.Fprintln(os.Stderr, "  多个 addr 用逗号分隔 = 多轨并发（同一台设备的多个网卡地址）")
		os.Exit(2)
	}
	// 逗号分隔的多个地址 = 多轨：手机 2.4G IP、5G IP、USB 的 127.0.0.1:port 一起发。
	var addrs []string
	for _, a := range strings.Split(rest[0], ",") {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if !strings.Contains(a, ":") {
			a = fmt.Sprintf("%s:%d", a, proto.DefaultPort)
		}
		addrs = append(addrs, a)
	}
	if len(addrs) == 0 {
		fmt.Fprintln(os.Stderr, "no address")
		os.Exit(2)
	}
	addr := strings.Join(addrs, " + ")
	rootName, items, total, err := transfer.WalkPaths(rest[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "walk: %v\n", err)
		os.Exit(1)
	}
	devName := *name
	if devName == "" {
		devName = hostname()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Printf("发送 %d 个文件 (%.1f MB) → %s, lanes=%d\n", len(items), float64(total)/1e6, addr, *lanes)
	var lastLine string
	res, err := transfer.SendMulti(ctx, addrs, rootName, items, total, transfer.SendOptions{
		Lanes: *lanes, StrictHash: *strict, NoMTime: *noMTime, NoCRC: *noCRC, DeviceName: devName,
	}, func(st transfer.Stats) {
		line := fmt.Sprintf("\r[%s] %.1f/%.1f MB  %.1f MB/s  %d/%d files   ",
			st.Phase, float64(st.SentBytes)/1e6, float64(st.TotalBytes)/1e6,
			st.SpeedBps/1e6, st.DoneFiles, st.TotalFiles)
		if line != lastLine {
			fmt.Print(line)
			lastLine = line
		}
	})
	fmt.Println()
	if err != nil {
		fmt.Fprintf(os.Stderr, "send failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("完成: %d files, %.1f MB, %s, 平均 %.1f MB/s (跳过 %d, 实发 %.1f MB)\n",
		res.Files, float64(res.Bytes)/1e6, res.Elapsed.Round(time.Millisecond), res.AvgMBps, res.Skipped, float64(res.Wire)/1e6)
}

// cmdUSBDev 列出通过 USB 连接的 Android 设备。
func cmdUSBDev() {
	adbPath, err := usb.FindADB()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("adb:", adbPath)
	devs, err := usb.Devices(adbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(devs) == 0 {
		fmt.Println("没有通过 USB 连接的设备（请插线并开启 USB 调试）")
		return
	}
	for _, d := range devs {
		fmt.Println("  " + d)
	}
}

// cmdUSB 通过 USB 线（adb 转发）发送文件，绕开 WiFi。
func cmdUSB(args []string) {
	fs := flag.NewFlagSet("usb", flag.ExitOnError)
	serial := fs.String("serial", "", "adb device serial")
	devPort := fs.Int("port", proto.DefaultPort, "device-side port")
	lanes := fs.Int("lanes", 8, "parallel lanes")
	strict := fs.Bool("strict", false, "full-file xxhash64 verify")
	noMTime := fs.Bool("no-mtime", false, "不保留源文件修改时间（小文件快 ~28%）")
	name := fs.String("name", "", "device name")
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) < 1 {
		fmt.Fprintln(os.Stderr, "usage: fishsend usb [flags] <paths...>")
		os.Exit(2)
	}
	br, err := usb.Connect(*serial, *devPort)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer br.Close()
	fmt.Printf("USB 通道就绪: 设备 %s  %s → 设备:%d\n", br.Serial, br.Addr(), br.DevPort)

	rootName, items, total, err := transfer.WalkPaths(rest)
	if err != nil {
		fmt.Fprintf(os.Stderr, "walk: %v\n", err)
		os.Exit(1)
	}
	devName := *name
	if devName == "" {
		devName = hostname()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Printf("发送 %d 个文件 (%.1f MB) → USB, lanes=%d\n", len(items), float64(total)/1e6, *lanes)
	var lastLine string
	res, err := transfer.Send(ctx, br.Addr(), rootName, items, total, transfer.SendOptions{
		Lanes: *lanes, StrictHash: *strict, NoMTime: *noMTime, DeviceName: devName,
	}, func(st transfer.Stats) {
		line := fmt.Sprintf("\r[%s] %.1f/%.1f MB  %.1f MB/s  %d/%d files   ",
			st.Phase, float64(st.SentBytes)/1e6, float64(st.TotalBytes)/1e6,
			st.SpeedBps/1e6, st.DoneFiles, st.TotalFiles)
		if line != lastLine {
			fmt.Print(line)
			lastLine = line
		}
	})
	fmt.Println()
	if err != nil {
		fmt.Fprintf(os.Stderr, "send failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("完成(USB): %d files, %.1f MB, %s, 平均 %.1f MB/s (跳过 %d, 实发 %.1f MB)\n",
		res.Files, float64(res.Bytes)/1e6, res.Elapsed.Round(time.Millisecond), res.AvgMBps, res.Skipped, float64(res.Wire)/1e6)
}

func cmdPeers() {
	svc := discovery.New(discovery.Announce{
		Name: hostname(), Type: "win", Port: proto.DefaultPort, ID: randID(), Ver: 1,
	})
	if err := svc.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "discovery: %v\n", err)
		os.Exit(1)
	}
	defer svc.Stop()
	time.Sleep(3 * time.Second)
	peers := svc.Peers()
	if len(peers) == 0 {
		fmt.Println("(3 秒内没发现设备; 确认对方 YYsend 已启动且在同一网段)")
		return
	}
	for _, p := range peers {
		fmt.Printf("%-24s %-8s %s\n", p.Name, p.Type, p.Addr)
	}
}

func cmdBench(args []string) {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	n := fs.Int("n", 20000, "number of small files")
	sizeKB := fs.Int("size", 4, "small file size in KB")
	bigMB := fs.Int("big", 1024, "big file size in MB (0 to skip)")
	lanes := fs.Int("lanes", 4, "parallel lanes")
	strict := fs.Bool("strict", false, "full-file xxhash64 verify")
	noMTime := fs.Bool("no-mtime", false, "不保留源文件修改时间")
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) < 1 {
		fmt.Fprintln(os.Stderr, "usage: fishsend bench <addr> [-n N] [-size KB] [-big MB] [-lanes K]")
		os.Exit(2)
	}
	addr := rest[0]
	if !strings.Contains(addr, ":") {
		addr = fmt.Sprintf("%s:%d", addr, proto.DefaultPort)
	}
	tmp, err := os.MkdirTemp("", "fishsend-bench-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "tmp: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmp)
	fmt.Printf("生成基准数据: %d × %dKB", *n, *sizeKB)
	if *bigMB > 0 {
		fmt.Printf(" + %dMB 大文件", *bigMB)
	}
	fmt.Println(" ...")
	if err := genBenchData(tmp, *n, *sizeKB*1024, *bigMB); err != nil {
		fmt.Fprintf(os.Stderr, "gen: %v\n", err)
		os.Exit(1)
	}
	rootName, items, total, err := transfer.WalkPaths([]string{tmp})
	if err != nil {
		fmt.Fprintf(os.Stderr, "walk: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Printf("开始: %d files, %.1f MB → %s (lanes=%d)\n", len(items), float64(total)/1e6, addr, *lanes)
	t0 := time.Now()
	var lastLine string
	res, err := transfer.Send(ctx, addr, rootName, items, total, transfer.SendOptions{
		Lanes: *lanes, StrictHash: *strict, NoMTime: *noMTime, DeviceName: "bench",
	}, func(st transfer.Stats) {
		line := fmt.Sprintf("\r%.1f/%.1f MB  %.1f MB/s  %d/%d files   ",
			float64(st.SentBytes)/1e6, float64(st.TotalBytes)/1e6,
			st.SpeedBps/1e6, st.DoneFiles, st.TotalFiles)
		if line != lastLine {
			fmt.Print(line)
			lastLine = line
		}
	})
	fmt.Println()
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench failed: %v\n", err)
		os.Exit(1)
	}
	wall := time.Since(t0)
	fmt.Printf("结果: %d files / %.1f MB / %s / 平均 %.1f MB/s / 每秒 %.0f 文件\n",
		res.Files, float64(res.Bytes)/1e6, res.Elapsed.Round(time.Millisecond),
		res.AvgMBps, float64(res.Files)/wall.Seconds())
}
