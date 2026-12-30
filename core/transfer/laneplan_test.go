package transfer

import "testing"

func TestPlanLaneTargets(t *testing.T) {
	const wifi, wifi2, usb = "10.0.0.2:42990", "10.0.0.3:42990", "127.0.0.1:12345"
	count := func(plan []string, target string) int {
		n := 0
		for _, x := range plan {
			if x == target {
				n++
			}
		}
		return n
	}
	// 两个端点、4 lane：2 USB + 2 WiFi（与旧轮转数量相同，但 USB 优先）。
	p := planLaneTargets([]string{wifi, usb}, 4, 64<<20)
	if count(p, usb) != 3 || count(p, wifi) != 1 {
		t.Fatalf("2 endpoints plan = %v", p)
	}
	// 三个端点、4 lane 时旧轮转只给 USB 1 条；新规划必须给 USB 2 条。
	p = planLaneTargets([]string{wifi, wifi2, usb}, 4, 64<<20)
	if count(p, usb) != 2 || count(p, wifi) != 1 || count(p, wifi2) != 1 {
		t.Fatalf("3 endpoints plan = %v", p)
	}
	// 大文件、8 lane：USB 4 条，其余 4 条 WiFi 均分。
	p = planLaneTargets([]string{wifi, wifi2, usb}, 8, 64<<20)
	if count(p, usb) != 6 || count(p, wifi) != 1 || count(p, wifi2) != 1 {
		t.Fatalf("8 lanes plan = %v", p)
	}
	// 小文件/没有 USB：保持普通轮转。
	p = planLaneTargets([]string{wifi, wifi2, usb}, 4, 1024)
	if p[0] != wifi || p[1] != wifi2 || p[2] != usb || p[3] != wifi {
		t.Fatalf("small file plan = %v", p)
	}
	p = planLaneTargets([]string{wifi, wifi2}, 4, 64<<20)
	if count(p, wifi) != 2 || count(p, wifi2) != 2 {
		t.Fatalf("wifi-only plan = %v", p)
	}
}
