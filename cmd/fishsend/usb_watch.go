package main

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"fishsend/core/usb"
)

func sameUSBSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]bool{}
	for _, x := range a {
		m[x] = true
	}
	for _, y := range b {
		if !m[y] {
			return false
		}
	}
	return true
}

// watchUSB 后台每 2 秒看一次 ADB 设备列表：
//   - 设备列表变化会更新 /api/state.linkStatus（不再依赖启动时一次性的反向隧道）；
//   - 插线/授权后自动重建 adb reverse，让 Android 端立刻获得 USB 通道；
//   - 拔线后清掉旧的隧道状态，避免「明明拔了还显示已连接」。
//
// 所有 adb 调用都带 1.5 秒超时，不会阻塞状态接口或界面。
func (a *app) watchUSB(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	var trying atomic.Bool
	for {
		a.pollUSBOnce(&trying)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *app) pollUSBOnce(trying *atomic.Bool) {
	a.mu.Lock()
	adb := a.cfg.ADBPath
	port := a.cfg.Port
	a.mu.Unlock()
	if adb == "" {
		adb, _ = usb.FindADB()
	}
	if adb == "" {
		return
	}
	devs, err := usb.DevicesTimeout(adb, 1500*time.Millisecond)
	if err != nil {
		return // 临时超时：保留上次状态，不要忽明忽暗
	}
	a.mu.Lock()
	a.usbDevs = append([]string(nil), devs...)
	cur := a.usbRev
	a.mu.Unlock()

	if len(devs) == 0 {
		if cur != nil {
			a.stopUSBTunnel()
		}
		a.mu.Lock()
		a.usbRevErr = errors.New("没有通过 USB 连接的 Android 设备（请插线并开启 USB 调试）")
		a.mu.Unlock()
		return
	}
	if cur != nil {
		same := sameUSBSet(cur.SerialList, devs)
		if len(cur.SerialList) == 0 && cur.Serial != "" && len(devs) == 1 && cur.Serial == devs[0] {
			same = true
		}
		if same {
			return
		}
		// 设备集合变了：拆掉旧桥，稍后重建
		a.stopUSBTunnel()
	}
	if !trying.CompareAndSwap(false, true) {
		return
	}
	go func(p int) {
		defer trying.Store(false)
		if _, err := a.usbTunnelInner(45001, p); err == nil {
			// 反射式地刷新一次状态，让界面尽快从 USB 未连接切到已连接。
			a.mu.Lock()
			a.usbRevErr = nil
			a.mu.Unlock()
		}
	}(port)
}
