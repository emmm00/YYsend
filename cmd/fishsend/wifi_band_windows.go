//go:build windows

package main

import (
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"fishsend/core/transfer"
)

// wifiLinkInfo 是界面上「连接状态」要展示的一条无线链路。
type wifiLinkInfo struct {
	Name    string `json:"name"`
	Band    string `json:"band"`    // "2.4G" / "5G" / ""
	Channel int    `json:"channel"` // 信道号，未知为 0
	IP      string `json:"ip"`
	SSID    string `json:"ssid,omitempty"`
	RateMbps int   `json:"rateMbps"` // 当前 WiFi 协商链路速率（Mbps），未知为 0
}

type wifiProbe struct {
	Name    string
	Channel int
	SSID    string
	RxRate  int
	TxRate  int
}

var wifiCache struct {
	mu  sync.Mutex
	at  time.Time
	raw map[string]wifiProbe // key = WLAN interface name
}

func init() {
	// 发送端/接收端每条 lane 建立时都会按本地网卡 IP 查频段；核心包不直接依赖 Windows API。
	transfer.ResolveWiFiBand = wifiBandForLocalIP
}

// queryWlanProbes 运行 netsh 读取每个无线适配器当前连接的信道/SSID。
// netsh 在低完整性（沙箱）进程里可能报「需要管理员权限」，此时返回空，
// 界面会退化成「WiFi 已连接 · 频段未知」，不影响传输。
func queryWlanProbes(aliases map[string]string) map[string]wifiProbe {
	out, err := func() ([]byte, error) {
		cmd := exec.Command("netsh", "wlan", "show", "interfaces")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Output()
	}()
	if err != nil && len(out) == 0 {
		return map[string]wifiProbe{}
	}
	return parseNetshWlan(string(out), aliases)
}

// parseNetshWlan 解析 `netsh wlan show interfaces`。为兼容中文系统，
// 除了英文/中文关键字，还会用 Go 侧的接口别名去匹配 Name 行的值，
// 并把 Name 所在段里唯一的纯数字值（信道，1..233）当作 channel。
func parseNetshWlan(out string, aliases map[string]string) map[string]wifiProbe {
	res := map[string]wifiProbe{}
	var cur *wifiProbe
	flush := func() {
		if cur != nil && cur.Name != "" {
			res[strings.ToLower(cur.Name)] = *cur
		}
	}
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if trimmed == "" {
			continue
		}
		parts := strings.SplitN(trimmed, ":", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(parts[0]))
		v := strings.TrimSpace(parts[1])
		switch k {
		case "name", "名称", "名稱":
			flush()
			cur = &wifiProbe{Name: v}
			continue
		case "ssid":
			if cur != nil {
				cur.SSID = v
			}
			continue
		case "channel", "信道", "頻道":
			if cur != nil {
				if n, err := strconv.Atoi(firstField(v)); err == nil {
					cur.Channel = n
				}
			}
			continue
		}
		if cur != nil {
			// 接收/发送速率（Mbps）；不同系统语言输出略有差异，用关键字包含判断。
			if strings.Contains(k, "receive rate") || strings.Contains(k, "接收速率") {
				if n, err := strconv.Atoi(firstField(v)); err == nil {
					cur.RxRate = n
				}
				continue
			}
			if strings.Contains(k, "transmit rate") || strings.Contains(k, "发送速率") {
				if n, err := strconv.Atoi(firstField(v)); err == nil {
					cur.TxRate = n
				}
				continue
			}
		}
		// 中文关键字可能是 GBK/其它编码：用接口别名兜底识别 Name 行。
		if _, ok := aliases[strings.ToLower(v)]; ok {
			flush()
			cur = &wifiProbe{Name: v}
			continue
		}
		if cur != nil && cur.Channel == 0 {
			if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 233 {
				cur.Channel = n
			}
		}
	}
	flush()
	return res
}

func firstField(s string) string {
	fs := strings.Fields(s)
	if len(fs) == 0 {
		return ""
	}
	return fs[0]
}

func channelBand(ch int) string {
	switch {
	case ch >= 1 && ch <= 14:
		return "24"
	case ch >= 32:
		return "5"
	}
	return ""
}

func bandLabel(short string) string {
	switch short {
	case "24":
		return "2.4G"
	case "5":
		return "5G"
	}
	return ""
}

func wifiProbesCached() map[string]wifiProbe {
	wifiCache.mu.Lock()
	defer wifiCache.mu.Unlock()
	if wifiCache.raw != nil && time.Since(wifiCache.at) < 5*time.Second {
		return wifiCache.raw
	}
	aliases := map[string]string{}
	if ifs, err := net.Interfaces(); err == nil {
		for _, ifc := range ifs {
			aliases[strings.ToLower(ifc.Name)] = ifc.Name
		}
	}
	wifiCache.raw = queryWlanProbes(aliases)
	wifiCache.at = time.Now()
	return wifiCache.raw
}

// wifiBandForLocalIP 把本地 WLAN 网卡的 IPv4 映射到 "24" / "5"。
func wifiBandForLocalIP(ip string) string {
	return bandForIPFromProbes(ip, wifiProbesCached())
}

func bandForIPFromProbes(ip string, probes map[string]wifiProbe) string {
	ifs, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifc := range ifs {
		p, ok := probes[strings.ToLower(ifc.Name)]
		if !ok {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			if ipn.IP.String() == ip {
				return channelBand(p.Channel)
			}
		}
	}
	return ""
}

// wifiLinkSnapshot 给 /api/state 的连接状态条用：返回所有当前连接的无线网卡及频段。
func wifiLinkSnapshot() []wifiLinkInfo {
	probes := wifiProbesCached()
	out := make([]wifiLinkInfo, 0, 2)
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		p, isProbe := probes[strings.ToLower(ifc.Name)]
		nameLower := strings.ToLower(ifc.Name)
		looksWifi := isProbe || strings.Contains(nameLower, "wlan") || strings.Contains(nameLower, "wi-fi") ||
			strings.Contains(nameLower, "wifi") || strings.Contains(nameLower, "wireless") || strings.Contains(ifc.Name, "无线")
		if !looksWifi {
			continue
		}
		addrs, _ := ifc.Addrs()
		ip := ""
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if ok && ipn.IP.To4() != nil && !ipn.IP.IsLoopback() {
				ip = ipn.IP.String()
				break
			}
		}
		if ip == "" && !isProbe {
			continue
		}
		rate := p.RxRate
		if p.TxRate > 0 && (rate == 0 || p.TxRate < rate) {
			rate = p.TxRate
		}
		out = append(out, wifiLinkInfo{
			Name: ifc.Name, Band: bandLabel(channelBand(p.Channel)), Channel: p.Channel, IP: ip, SSID: p.SSID, RateMbps: rate,
		})
	}
	return out
}
