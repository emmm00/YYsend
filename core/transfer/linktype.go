package transfer

import (
	"net"
	"sync/atomic"
)

// ResolveWiFiBand 由平台侧注入：给本地网卡 IP，返回 "24" / "5"（无法判断返回空）。
// Windows 从 WLAN 信道推断；Android 从 WifiInfo.frequency 推断。核心包不直接依赖 OS API。
var ResolveWiFiBand func(localIP string) string

// isLoopbackHost 判断一个 host:port（或裸主机名/IP）是否走本机回环。
//
// USB 通道在两端都是 127.0.0.1：PC 端 usb.Connect 建的是
// `adb forward tcp:<本地端口> tcp:<设备端口>`，Android 端 usbPeer 是
// `adb reverse` 开的 127.0.0.1:45001。WiFi 通道则是 10.x / 192.168.x 等真实网卡地址。
func isLoopbackHost(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// wifiBandForLocal 把本地 socket 地址映射成统计桶："24" / "5" / "wifi"（未知频段）。
func wifiBandForLocal(localAddr string) string {
	host := localAddr
	if h, _, err := net.SplitHostPort(localAddr); err == nil {
		host = h
	}
	if ResolveWiFiBand != nil {
		switch ResolveWiFiBand(host) {
		case "24":
			return "24"
		case "5":
			return "5"
		}
	}
	return "wifi"
}

// addBandBytes 给对应链路桶加字节：usb 只进 usb；WiFi 同时进总计与频段桶。
// USB 隧道在物理上也是 USB 线，不占用 WiFi 频段。
func addBandBytes(band string, n int64, usb, wifi, wifi24, wifi5 *atomic.Int64) {
	switch band {
	case "usb":
		usb.Add(n)
	case "24":
		wifi.Add(n)
		wifi24.Add(n)
	case "5":
		wifi.Add(n)
		wifi5.Add(n)
	default:
		wifi.Add(n)
	}
}
