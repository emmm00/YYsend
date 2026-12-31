package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"fishsend/core/backuphub"
	"fishsend/core/discovery"
	"fishsend/core/usb"
)

// backupClientConfig 是电脑端驱动「YYsend 备份版 DataBackup」用的配置。
type backupClientConfig struct {
	CloudName      string `json:"cloudName"`      // 平板端 CloudEntity 名称（固定，便于幂等 upsert）
	Remote         string `json:"remote"`         // 仓库在电脑备份目录下的相对路径（WebDAV root）
	ResticPassword string `json:"resticPassword"` // restic 仓库加密口令（只在电脑/平板间传递）
	LocalPort      int    `json:"localPort"`      // PC 本地 adb forward 端口
	Endpoint       string `json:"endpoint"`       // 可选：覆盖自动探测的电脑地址，如 http://192.168.1.5:42995
	UseWiFi        bool   `json:"useWifi"`        // true = 数据面强制走 WiFi（默认 false：优先 USB 反向隧道）
	USBPort        int    `json:"usbPort"`        // 平板侧 adb reverse 端口（平板通过 127.0.0.1:该端口 访问电脑仓库）
}

const yyAppPackage = "com.fishsend"
const yyAppPort = 42970

func randPassword(n int) string {
	const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	for i := range b {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			b[i] = alphabet[i%len(alphabet)]
			continue
		}
		b[i] = alphabet[v.Int64()]
	}
	return string(b)
}

// ensureBackupDefaults 补齐/修正备份相关配置（旧版 fishsend.json 没有这些字段）。
func ensureBackupDefaults(cfg *config, cfgPath string) {
	dir := filepath.Dir(cfgPath)
	// 仓库目录（WebDAV 根）
	if strings.TrimSpace(cfg.BackupRepo.Dir) == "" {
		cfg.BackupRepo.Dir = filepath.Join(dir, "backups")
	}
	if strings.TrimSpace(cfg.BackupReposBase) == "" {
		cfg.BackupReposBase = cfg.BackupRepo.Dir
	}
	if cfg.BackupRepo.Port <= 0 || cfg.BackupRepo.Port > 65535 {
		cfg.BackupRepo.Port = 42995
	}
	if cfg.BackupRepo.Port == cfg.Port || cfg.BackupRepo.Port == cfg.WebPort || cfg.BackupRepo.Port == 42991 || cfg.BackupRepo.Port == yyAppPort {
		cfg.BackupRepo.Port = 42995
	}
	if strings.TrimSpace(cfg.BackupRepo.User) == "" {
		cfg.BackupRepo.User = "yysend"
	}
	if cfg.BackupRepo.Password == "" {
		cfg.BackupRepo.Password = randPassword(18)
	}
	// 平板侧仓库参数
	if strings.TrimSpace(cfg.BackupClient.CloudName) == "" {
		cfg.BackupClient.CloudName = "YYsend 电脑仓库"
	}
	if strings.TrimSpace(cfg.BackupClient.Remote) == "" {
		cfg.BackupClient.Remote = "/yybackup/tablet"
	}
	if cfg.BackupClient.ResticPassword == "" {
		cfg.BackupClient.ResticPassword = randPassword(24)
	}
	if cfg.BackupClient.LocalPort <= 0 || cfg.BackupClient.LocalPort > 65535 {
		cfg.BackupClient.LocalPort = 42971
	}
	if cfg.BackupClient.USBPort <= 0 || cfg.BackupClient.USBPort > 65535 || cfg.BackupClient.USBPort == cfg.BackupRepo.Port {
		cfg.BackupClient.USBPort = 42994
		if cfg.BackupClient.USBPort == cfg.BackupRepo.Port {
			cfg.BackupClient.USBPort = 42993
		}
	}
}

func (a *app) applyBackupHub(cfg backuphub.Config) error {
	if a.hub == nil {
		a.hub = backuphub.New()
	}
	err := a.hub.Apply(cfg)
	a.mu.Lock()
	a.cfg.BackupRepo = a.hub.Config()
	a.mu.Unlock()
	return err
}

// yyADB 找 adb：优先 cfg.ADBPath / FISHSEND_ADB / 常见安装路径。
func (a *app) yyADB() (string, error) {
	a.mu.Lock()
	p := a.cfg.ADBPath
	a.mu.Unlock()
	if p != "" {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return usb.FindADB()
}

// yyDevice 取第一台在线设备（USB 线连接即可，不需要网络 adb）。
func (a *app) yyDevice() (adbPath, serial string, err error) {
	return a.yyDeviceReady()
}

func (a *app) yyRunADB(adbPath, serial string, args ...string) ([]byte, error) {
	all := append([]string{"-s", serial}, args...)
	cmd := exec.Command(adbPath, all...)
		yyHideCmd(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("adb %s: %v (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// yyHTTP 调平板魔改版 DataBackup 的本地控制接口（经 adb forward）。
func (a *app) yyHTTP(method, path string, body any, timeout time.Duration) (map[string]any, error) {
	a.mu.Lock()
	localPort := a.cfg.BackupClient.LocalPort
	a.mu.Unlock()
	url := fmt.Sprintf("http://127.0.0.1:%d%s", localPort, path)
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	cl := &http.Client{Timeout: timeout}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("平板接口返回异常（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if ok, _ := out["ok"].(bool); !ok {
		msg, _ := out["error"].(string)
		if msg == "" {
			msg = "未知错误"
		}
		return out, fmt.Errorf("%s", msg)
	}
	return out, nil
}

func (a *app) yyPing() error {
	_, err := a.yyHTTP(http.MethodGet, "/yy/ping", nil, 8*time.Second)
	return err
}

// yyForward 建立/刷新 adb forward，返回 adbPath/serial。
func (a *app) yyForward() (adbPath, serial string, err error) {
	adbPath, serial, err = a.yyDevice()
	if err != nil {
		return "", "", err
	}
	a.mu.Lock()
	localPort := a.cfg.BackupClient.LocalPort
	a.mu.Unlock()
	if _, err := a.yyRunADB(adbPath, serial, "forward", fmt.Sprintf("tcp:%d", localPort), fmt.Sprintf("tcp:%d", yyAppPort)); err != nil {
		return "", "", fmt.Errorf("建立 adb 转发失败：%v", err)
	}
	// 数据面优先走 USB：adb reverse 让平板通过 127.0.0.1:<usbPort> 访问电脑上的 WebDAV 仓库。
	_ = a.yyEnsureReverse(adbPath, serial)
	// 记住平板 WiFi IP，供 yyEndpoint 选择同网段的电脑网卡（避开 VPN/虚拟网卡）。
	if ip := a.yyQueryTabletIP(adbPath, serial); ip != "" {
		a.mu.Lock()
		a.yyTabletIP = ip
		a.mu.Unlock()
	}
	return adbPath, serial, nil
}

// yyEnsureReverse 建立「平板本地端口 → 电脑 WebDAV 端口」的 adb reverse 隧道（走 USB 线）。
// 失败时不致命：yyUSBActive=false，yyEndpoint 会退回局域网 WiFi 地址。
func (a *app) yyEnsureReverse(adbPath, serial string) error {
	a.mu.Lock()
	useWiFi := a.cfg.BackupClient.UseWiFi
	usbPort := a.cfg.BackupClient.USBPort
	hubPort := a.cfg.BackupRepo.Port
	hubEnabled := a.cfg.BackupRepo.Enabled
	a.mu.Unlock()
	if useWiFi || !hubEnabled || usbPort <= 0 {
		a.mu.Lock()
		a.yyUSBActive = false
		a.mu.Unlock()
		return nil
	}
	if _, err := a.yyRunADB(adbPath, serial, "reverse", fmt.Sprintf("tcp:%d", usbPort), fmt.Sprintf("tcp:%d", hubPort)); err != nil {
		a.mu.Lock()
		a.yyUSBActive = false
		a.mu.Unlock()
		return fmt.Errorf("建立 USB 数据通道（adb reverse）失败：%v", err)
	}
	a.mu.Lock()
	a.yyUSBActive = true
	a.mu.Unlock()
	return nil
}

var yyTabletIPRe = regexp.MustCompile(`inet (\d{1,3}(?:\.\d{1,3}){3})/`)
var yyTabletSrcRe = regexp.MustCompile(`\bsrc (\d{1,3}(?:\.\d{1,3}){3})\b`)

func (a *app) yyQueryTabletIP(adbPath, serial string) string {
	// 优先 wlan0；部分机型 WiFi 网卡名不同，再兜底看默认路由源地址。
	for _, args := range [][]string{
		{"shell", "ip", "-4", "addr", "show", "wlan0"},
		{"shell", "ip", "-4", "route", "get", "8.8.8.8"},
	} {
		if b, err := a.yyRunADB(adbPath, serial, args...); err == nil {
			if m := yyTabletIPRe.FindStringSubmatch(string(b)); len(m) == 2 {
				return m[1]
			}
			if m := yyTabletSrcRe.FindStringSubmatch(string(b)); len(m) == 2 {
				return m[1]
			}
		}
	}
	return ""
}

// pickLocalIPFor 选出电脑上承载「到平板的局域网路由」的那块网卡地址。
// 虚拟网卡（VPN / 虚拟交换机 / 蓝牙）不参与默认兜底，避免把 172.x 之类 VPN 地址下发给平板。
func pickLocalIPFor(tabletIP string) string {
	t := net.ParseIP(tabletIP)
	var fallback string
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	skipName := func(name string) bool {
		n := strings.ToLower(name)
		for _, kw := range []string{"vethernet", "vmware", "virtual", "vgate", "tailscale", "wintun", "zerotier", "bluetooth", "蓝牙", "loopback", "tun", "tap", "wg"} {
			if strings.Contains(n, kw) {
				return true
			}
		}
		return false
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || skipName(ifc.Name) {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, ad := range addrs {
			ipnet, ok := ad.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil || ipnet.IP.IsLinkLocalUnicast() {
				continue
			}
			if t != nil && ipnet.Contains(t) {
				return ipnet.IP.String()
			}
			if fallback == "" && ipnet.IP.IsPrivate() {
				fallback = ipnet.IP.String()
			}
		}
	}
	return fallback
}

// yyLaunchApp 把魔改版 DataBackup 拉到前台（备份/恢复服务是前台服务，从后台启动会被 Android 12+ 拦截）。
func (a *app) yyLaunchApp(adbPath, serial string) error {
	// 桌面图标别名可能已被隐藏（用户只看到一个 YYsend APK），用显式 Activity 拉起最稳。
	_, err := a.yyRunADB(adbPath, serial, "shell", "am", "start", "-n", yyAppPackage+"/.MainActivity")
	if err != nil {
		return fmt.Errorf("启动平板端 YYsend 失败（是否已安装 %s？）：%v", yyAppPackage, err)
	}
	return nil
}

// yyEnsure 确保 forward 可用且 App 控制服务在线；launch=true 时若服务不在线会拉起 App。
func (a *app) yyEnsure(launch bool) (adbPath, serial string, err error) {
	adbPath, serial, err = a.yyForward()
	if err != nil {
		return "", "", err
	}
	if err := a.yyPing(); err == nil {
		return adbPath, serial, nil
	}
	if !launch {
		return "", "", fmt.Errorf("平板端备份服务未运行：请在平板上打开 YYsend 后重试")
	}
	// 只需要平板上的 YYsend 本体；备份能力已原生内置在 APK 里。
	if _, _, ierr := a.yyCheckInstalled(adbPath, serial, false); ierr != nil {
		return "", "", ierr
	}
	if err := a.yyLaunchApp(adbPath, serial); err != nil {
		return "", "", err
	}
	if a.yyWaitPing(25 * time.Second) {
		return adbPath, serial, nil
	}
	return "", "", fmt.Errorf("已尝试启动平板端备份 App，但控制服务仍未就绪：请解锁平板后重试")
}

// yyEndpoint 计算平板要访问的电脑 WebDAV 地址（优先配置覆盖）。
func (a *app) yyEndpoint() string {
	a.mu.Lock()
	override := strings.TrimSpace(a.cfg.BackupClient.Endpoint)
	port := a.cfg.BackupRepo.Port
	tabletIP := a.yyTabletIP
	usbActive := a.yyUSBActive
	usbPort := a.cfg.BackupClient.USBPort
	a.mu.Unlock()
	if override != "" {
		return strings.TrimRight(override, "/")
	}
	// 数据面走 USB 反向隧道（adb reverse）：平板访问自己的 127.0.0.1:<usbPort> 即到达电脑仓库。
	if usbActive && usbPort > 0 {
		return fmt.Sprintf("http://127.0.0.1:%d", usbPort)
	}
	if ip := pickLocalIPFor(tabletIP); ip != "" {
		return fmt.Sprintf("http://%s:%d", ip, port)
	}
	ips := discovery.LocalIPv4s()
	if len(ips) == 0 {
		return fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	return fmt.Sprintf("http://%s:%d", ips[0], port)
}

// yyWifiEndpoint 返回平板经局域网 WiFi 访问电脑仓库的地址（双通道之一）。
func (a *app) yyWifiEndpoint() string {
	a.mu.Lock()
	override := strings.TrimSpace(a.cfg.BackupClient.Endpoint)
	port := a.cfg.BackupRepo.Port
	tabletIP := a.yyTabletIP
	a.mu.Unlock()
	if override != "" {
		return strings.TrimRight(override, "/")
	}
	if ip := pickLocalIPFor(tabletIP); ip != "" {
		return fmt.Sprintf("http://%s:%d", ip, port)
	}
	ips := discovery.LocalIPv4s()
	if len(ips) == 0 {
		return ""
	}
	return fmt.Sprintf("http://%s:%d", ips[0], port)
}

// yyUsbEndpoint 返回平板经 USB 反向隧道访问电脑仓库的地址（双通道之一）；未建立时为空。
func (a *app) yyUsbEndpoint() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.yyUSBActive && a.cfg.BackupClient.USBPort > 0 && strings.TrimSpace(a.cfg.BackupClient.Endpoint) == "" {
		return fmt.Sprintf("http://127.0.0.1:%d", a.cfg.BackupClient.USBPort)
	}
	return ""
}

// yyCloudPayload 是下发给平板的仓库信息（WebDAV 仓库 + restic 口令）。
func (a *app) yyCloudPayload() map[string]any {
	a.mu.Lock()
	hub := a.cfg.BackupRepo
	cli := a.cfg.BackupClient
	a.mu.Unlock()
	return map[string]any{
		"name":           cli.CloudName,
		"endpoint":       a.yyEndpoint(),
		"usbEndpoint":    a.yyUsbEndpoint(),
		"wifiEndpoint":   a.yyWifiEndpoint(),
		"user":           hub.User,
		"password":       hub.Password,
		"remote":         cli.Remote,
		"resticPassword": cli.ResticPassword,
	}
}

// yySyncCloud 把电脑仓库地址/账号/口令下发到平板 App（幂等；仓库不存在时由 App 初始化）。
func (a *app) yySyncCloud() error {
	if st := a.hub.Status(); !st.Running {
		msg := "电脑备份仓库未启用"
		if st.Error != "" {
			msg = st.Error
		}
		return fmt.Errorf("%s", msg)
	}
	_, err := a.yyHTTP(http.MethodPost, "/yy/cloud", a.yyCloudPayload(), 3*time.Minute)
	return err
}

func (a *app) backupRoutes(mux *http.ServeMux) {
	a.repoRoutes(mux)
	// 备份管理页面：独立窗口页面（主界面点「电脑备份」时用系统浏览器另开一个窗口打开它）
	mux.HandleFunc("/backup", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, backupPageHTML)
	})
	// 单独开一个备份管理窗口（不再用主界面里的弹出式侧边抽屉）
	mux.HandleFunc("/api/backup/open-page", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		port := a.cfg.WebPort
		a.mu.Unlock()
		if port <= 0 {
			port = 42980
		}
		u := fmt.Sprintf("http://127.0.0.1:%d/backup", port)
		if err := openURLInBrowser(u); err != nil {
			// 兜底：直接让 cmd 走 start
			_ = exec.Command("cmd", "/c", "start", "", u).Start()
		}
		writeJSON(w, map[string]any{"ok": true, "url": u})
	})
	// ---- 仓库（WebDAV 服务）设置 ----
	mux.HandleFunc("/api/backup/hub", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, http.StatusMethodNotAllowed, "POST only")
			return
		}
		var in backuphub.Config
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		a.mu.Lock()
		cur := a.cfg.BackupRepo
		curBase := strings.TrimSpace(a.cfg.BackupReposBase)
		a.mu.Unlock()
		if curBase == "" {
			curBase = cur.Dir
		}
		reqDir := filepath.Clean(strings.TrimSpace(in.Dir))
		if strings.TrimSpace(in.Dir) == "" {
			reqDir = filepath.Clean(cur.Dir)
		}
		newBase := curBase
		newActive := cur.Dir
		if strings.EqualFold(reqDir, filepath.Clean(curBase)) {
			// 保存的是当前仓库根文件夹：保留当前选中的仓库（可能是根文件夹下的子仓库），只更新端口/账号等设置
		} else if strings.EqualFold(filepath.Dir(reqDir), filepath.Clean(curBase)) &&
			(repoMarkerExists(reqDir) || scanNativeRepo(reqDir).Backups > 0 || strings.EqualFold(reqDir, filepath.Clean(cur.Dir))) {
			// 兼容直接传入某个子仓库目录：视为选择该仓库
			newActive = reqDir
		} else if strings.TrimSpace(in.Dir) != "" {
			// 换了新的仓库根文件夹：默认仓库就是根文件夹本身
			newBase = reqDir
			newActive = reqDir
		}
		in.Dir = newActive
		if in.Port <= 0 || in.Port > 65535 {
			in.Port = cur.Port
		}
		if strings.TrimSpace(in.User) == "" {
			in.User = cur.User
		}
		if in.Password == "" {
			in.Password = cur.Password
		}
		applyErr := a.applyBackupHub(in)
		a.mu.Lock()
		a.cfg.BackupReposBase = newBase
		a.mu.Unlock()
		if err := a.saveConfig(); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		res := map[string]any{"ok": applyErr == nil, "status": a.hub.Status()}
		if applyErr != nil {
			res["error"] = applyErr.Error()
		}
		writeJSON(w, res)
	})

	mux.HandleFunc("/api/backup/hub/pick-dir", func(w http.ResponseWriter, r *http.Request) {
		dir, err := pickDir()
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "path": dir})
	})

	mux.HandleFunc("/api/backup/hub/open", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		dir := a.cfg.BackupRepo.Dir
		a.mu.Unlock()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("目录不可用：%v", err)})
			return
		}
		if explorerBlocked() {
			writeJSON(w, map[string]any{"ok": false, "error": "当前以低权限运行，无法打开资源管理器；目录：" + dir})
			return
		}
		if err := execExplorer(dir); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error(), "dir": dir})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "dir": dir})
	})

	// ---- 电脑端地址/仓库名覆盖 ----
	mux.HandleFunc("/api/backup/client", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			a.mu.Lock()
			cfg := a.cfg.BackupClient
			a.mu.Unlock()
			writeJSON(w, map[string]any{"ok": true, "client": cfg, "endpoint": a.yyEndpoint()})
			return
		}
		if r.Method != http.MethodPost {
			httpErr(w, http.StatusMethodNotAllowed, "GET/POST only")
			return
		}
		var in backupClientConfig
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		a.mu.Lock()
		cur := a.cfg.BackupClient
		a.mu.Unlock()
		if strings.TrimSpace(in.CloudName) == "" {
			in.CloudName = cur.CloudName
		}
		if strings.TrimSpace(in.Remote) == "" {
			in.Remote = cur.Remote
		}
		if !strings.HasPrefix(strings.TrimSpace(in.Remote), "/") {
			in.Remote = "/" + strings.TrimSpace(in.Remote)
		}
		if in.ResticPassword == "" {
			in.ResticPassword = cur.ResticPassword
		}
		if in.LocalPort <= 0 || in.LocalPort > 65535 {
			in.LocalPort = cur.LocalPort
		}
		if in.USBPort <= 0 || in.USBPort > 65535 {
			in.USBPort = cur.USBPort
		}
		a.mu.Lock()
		hubPort := a.cfg.BackupRepo.Port
		a.mu.Unlock()
		if in.USBPort == 0 || in.USBPort == hubPort {
			in.USBPort = 42994
		}
		in.Endpoint = strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")
		a.mu.Lock()
		a.cfg.BackupClient = in
		a.mu.Unlock()
		if err := a.saveConfig(); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true, "client": in, "endpoint": a.yyEndpoint()})
	})

	// ---- 设备连接 ----
	mux.HandleFunc("/api/backup/device", func(w http.ResponseWriter, r *http.Request) {
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		adbPath, serial, err := a.yyDeviceReady()
		if err != nil {
			_, ready, unauth, offline, _, _ := a.yyADBStates()
			state := "no_device"
			if len(ready) > 0 {
				state = "device"
			} else if len(unauth) > 0 {
				state = "unauthorized"
			} else if len(offline) > 0 {
				state = "offline"
			}
			writeJSON(w, map[string]any{"ok": false, "state": state, "error": err.Error()})
			return
		}
		// 刷新转发与平板 IP（不安装、不启动，保持状态查询轻量）
		if _, _, ferr := a.yyForward(); ferr != nil {
			writeJSON(w, map[string]any{"ok": false, "state": "forward_failed", "error": ferr.Error()})
			return
		}
		model := ""
		if b, err := a.yyRunADB(adbPath, serial, "shell", "getprop", "ro.product.model"); err == nil {
			model = strings.TrimSpace(string(b))
		}
		appVer := a.yyAppVersionCode(adbPath, serial)
		running := a.yyPing() == nil
		writeJSON(w, map[string]any{
			"ok": true, "serial": serial, "model": model, "package": yyAppPackage,
			"state": "device",
			"installed": appVer > 0, "appVersionCode": appVer,
			"apkVersionCode": yyApkVersionCode, "apkVersionName": yyApkVersionName,
			"needInstall": appVer < yyApkVersionCode,
			"running": running,
		})
	})

	// ---- 刷机后一条龙：安装/更新内置 APK → 预授权 → 拉起 → root 探测 → 下发并初始化仓库 ----
	mux.HandleFunc("/api/backup/provision", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		serial, installedNow, err := a.yyPrepareDevice(r.URL.Query().Get("force") == "1")
		if err != nil {
			writeYYError(w, err)
			return
		}
		ping, _ := a.yyHTTP(http.MethodGet, "/yy/ping", nil, 10*time.Second)
		appVer := ""
		if ping != nil {
			appVer, _ = ping["versionName"].(string)
		}
		writeJSON(w, map[string]any{
			"ok": true, "serial": serial, "installedNow": installedNow,
			"appVersion": appVer, "apkVersionCode": yyApkVersionCode,
			"root": true, "endpoint": a.yyEndpoint(),
		})
	})

	// ---- 应用列表 ----
	mux.HandleFunc("/api/backup/apps", func(w http.ResponseWriter, r *http.Request) {
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		adbPath, serial, err := a.yyEnsure(true)
		if err != nil {
			writeYYError(w, err)
			return
		}
		// 每次刷新列表都确保用量访问等授权生效：应用大小依赖 StorageStatsManager。
		a.yyGrantPermissions(adbPath, serial)
		refresh := "1"
		if r.URL.Query().Get("refresh") == "0" {
			refresh = "0"
		}
		if refresh == "1" {
			rootOK, rerr := a.yyRootStatus()
			if rerr != nil {
				writeJSON(w, map[string]any{"ok": false, "error": fmt.Sprintf("探测 root 失败：%v", rerr)})
				return
			}
			if !rootOK {
				writeYYError(w, &yyNeedRootError{})
				return
			}
		}
		out, err := a.yyHTTP(http.MethodGet, "/yy/apps?refresh="+refresh, nil, 15*time.Minute)
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, out)
	})

	// ---- 电脑仓库里的备份列表 ----
	mux.HandleFunc("/api/backup/snapshots", func(w http.ResponseWriter, r *http.Request) {
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		if _, _, err := a.yyPrepareDevice(false); err != nil {
			writeYYError(w, err)
			return
		}
		a.mu.Lock()
		dir := a.cfg.BackupRepo.Dir
		a.mu.Unlock()
		// 原生备份直接落在电脑仓库目录 <dir>/nbackup/<包名>/<时间戳>/meta.json，直接扫描即可。
		root := filepath.Join(dir, "nbackup")
		groups := make([]map[string]any, 0)
		if entries, err := os.ReadDir(root); err == nil {
			for _, pe := range entries {
				if !pe.IsDir() {
					continue
				}
				snaps, err := os.ReadDir(filepath.Join(root, pe.Name()))
				if err != nil {
					continue
				}
				for _, se := range snaps {
					if !se.IsDir() {
						continue
					}
					b, err := os.ReadFile(filepath.Join(root, pe.Name(), se.Name(), "meta.json"))
					if err != nil {
						continue
					}
					var m map[string]any
					if json.Unmarshal(b, &m) != nil {
						continue
					}
					groups = append(groups, m)
				}
			}
		}
		sort.Slice(groups, func(i, j int) bool {
			ti, _ := groups[i]["timestamp"].(float64)
			tj, _ := groups[j]["timestamp"].(float64)
			return ti > tj
		})
		writeJSON(w, map[string]any{"ok": true, "groups": groups})
	})

	// ---- 删除某个备份批次 ----
	mux.HandleFunc("/api/backup/snapshots/delete", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, http.StatusMethodNotAllowed, "POST only")
			return
		}
		var in struct {
			PackageName string `json:"packageName"`
			Timestamp   int64  `json:"timestamp"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		in.PackageName = strings.TrimSpace(in.PackageName)
		if in.PackageName == "" || in.Timestamp <= 0 {
			httpErr(w, 400, "缺少要删除的备份信息")
			return
		}
		if ok, _ := regexp.MatchString(`^[A-Za-z0-9_.]+$`, in.PackageName); !ok {
			httpErr(w, 400, "包名不合法")
			return
		}
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		// 有备份/恢复任务在跑时先拒绝，避免正在读写的分片被删掉。
		if _, _, err := a.yyEnsure(false); err == nil {
			if job, jerr := a.yyHTTP(http.MethodGet, "/yy/job", nil, 10*time.Second); jerr == nil {
				if st, _ := job["state"].(string); st == "running" {
					httpErr(w, 409, "备份/恢复任务进行中，请等任务结束后再删除")
					return
				}
			}
		}
		a.mu.Lock()
		dir := a.cfg.BackupRepo.Dir
		a.mu.Unlock()
		root := filepath.Join(dir, "nbackup")
		pkgDir := filepath.Join(root, in.PackageName)
		snapDir := filepath.Join(pkgDir, fmt.Sprintf("%d", in.Timestamp))
		rel, rerr := filepath.Rel(root, snapDir)
		if rerr != nil || strings.HasPrefix(rel, "..") || strings.Contains(rel, ".."+string(filepath.Separator)) {
			httpErr(w, 400, "备份路径不合法")
			return
		}
		if fi, serr := os.Stat(snapDir); serr != nil || !fi.IsDir() {
			httpErr(w, 404, "这个备份不存在，可能已经被删除了")
			return
		}
		if err := os.RemoveAll(snapDir); err != nil {
			httpErr(w, 500, "删除失败："+err.Error())
			return
		}
		// 如果该应用下已经没有任何备份，顺手清掉空的包名目录
		_ = os.Remove(pkgDir)
		writeJSON(w, map[string]any{"ok": true})
	})

	// ---- 开始备份 ----
	mux.HandleFunc("/api/backup/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in struct {
			Packages []string `json:"packages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		if len(in.Packages) == 0 {
			httpErr(w, 400, "未选择要备份的应用")
			return
		}
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		if _, _, err := a.yyPrepareDevice(false); err != nil {
			writeYYError(w, err)
			return
		}
		out, err := a.yyHTTP(http.MethodPost, "/yy/backup", map[string]any{
			"cloud":    a.yyCloudPayload(),
			"packages": in.Packages,
		}, 5*time.Minute)
		if err != nil {
			writeYYError(w, err)
			return
		}
		writeJSON(w, out)
	})

	// ---- 开始恢复 ----
	mux.HandleFunc("/api/backup/restore", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErr(w, 405, "POST only")
			return
		}
		var in struct {
			Targets []struct {
				PackageName string `json:"packageName"`
				UserID      int    `json:"userId"`
				Timestamp   int64  `json:"timestamp"`
			} `json:"targets"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		if len(in.Targets) == 0 {
			httpErr(w, 400, "未选择要恢复的备份")
			return
		}
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		if _, _, err := a.yyPrepareDevice(false); err != nil {
			writeYYError(w, err)
			return
		}
		out, err := a.yyHTTP(http.MethodPost, "/yy/restore", map[string]any{
			"cloud":   a.yyCloudPayload(),
			"targets": in.Targets,
		}, 5*time.Minute)
		if err != nil {
			writeYYError(w, err)
			return
		}
		writeJSON(w, out)
	})

	// ---- 任务状态 / 取消 ----
	mux.HandleFunc("/api/backup/history", func(w http.ResponseWriter, r *http.Request) {
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		if _, _, err := a.yyEnsure(false); err != nil {
			writeYYError(w, err)
			return
		}
		out, err := a.yyHTTP(http.MethodGet, "/yy/history", nil, 30*time.Second)
		if err != nil {
			writeYYError(w, err)
			return
		}
		writeJSON(w, out)
	})

	mux.HandleFunc("/api/backup/job", func(w http.ResponseWriter, r *http.Request) {
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		if _, _, err := a.yyEnsure(false); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		out, err := a.yyHTTP(http.MethodGet, "/yy/job", nil, 30*time.Second)
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, out)
	})

	mux.HandleFunc("/api/backup/cancel", func(w http.ResponseWriter, r *http.Request) {
		a.yyMu.Lock()
		defer a.yyMu.Unlock()
		if _, _, err := a.yyEnsure(false); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		out, err := a.yyHTTP(http.MethodPost, "/yy/cancel", map[string]any{}, 30*time.Second)
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, out)
	})
}
