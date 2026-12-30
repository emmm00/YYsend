package transfer

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// localRateProxy 是一个带共享令牌桶的 TCP 代理，用来在没有真实手机时模拟
// 异速链路（例如 5G WiFi ≈100MB/s、USB ≈300MB/s）。它只在测试里用。
type localRateProxy struct {
	ln     net.Listener
	target string
	rate   float64 // bytes per second (decimal MB/s * 1e6)
	mu     sync.Mutex
	next   time.Time
}

func newLocalRateProxy(t *testing.T, listen, target string, rate float64) *localRateProxy {
	t.Helper()
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		t.Fatalf("proxy listen %s: %v", listen, err)
	}
	p := &localRateProxy{ln: ln, target: target, rate: rate}
	go p.acceptLoop()
	t.Cleanup(func() { ln.Close() })
	return p
}

func (p *localRateProxy) Addr() string { return p.ln.Addr().String() }

func (p *localRateProxy) acceptLoop() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		go p.handle(c)
	}
}

func (p *localRateProxy) handle(c net.Conn) {
	up, err := net.DialTimeout("tcp", p.target, 3*time.Second)
	if err != nil {
		c.Close()
		return
	}
	done := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(done) }) }
	go func() {
		select {
		case <-done:
		case <-time.After(60 * time.Second):
		}
		c.Close()
		up.Close()
	}()
	go func() {
		p.copyLimited(up, c)
		finish()
	}()
	io.Copy(c, up)
	finish()
}

func (p *localRateProxy) copyLimited(dst, src net.Conn) {
	buf := make([]byte, 64<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			p.credit(n)
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *localRateProxy) credit(n int) {
	d := time.Duration(float64(n) / p.rate * float64(time.Second))
	p.mu.Lock()
	now := time.Now()
	if p.next.Before(now) {
		p.next = now
	}
	at := p.next
	p.next = at.Add(d)
	p.mu.Unlock()
	if wait := time.Until(at); wait > 0 {
		time.Sleep(wait)
	}
}

type localBenchCase struct {
	name      string
	wifi, usb bool
	lanes     int
	chunkKB   int
}

// TestLocalThrottleBench 不依赖手机：
//
//	FS_LOCAL_BENCH=1 FS_WIFI_IP=192.168.1.100 go test ./core/transfer -run TestLocalThrottleBench -v
//
// 用 256MB 零文件（page cache 命中）只测协议/发送端/接收端的软件吞吐；
// WiFi 代理 100 MB/s、USB 代理 300 MB/s，两个代理都指向本机真实 Receiver。
func TestLocalThrottleBench(t *testing.T) {
	if os.Getenv("FS_LOCAL_BENCH") == "" {
		t.Skip("set FS_LOCAL_BENCH=1 to run local throttled benchmark")
	}
	wifiIP := os.Getenv("FS_WIFI_IP")
	if wifiIP == "" {
		t.Fatal("FS_WIFI_IP is required (a non-loopback local IPv4, e.g. 192.168.1.100)")
	}
	rateOf := func(name string, def float64) float64 {
		if s := os.Getenv(name); s != "" {
			if v, err := strconv.ParseFloat(s, 64); err == nil && v > 0 {
				return v * 1e6
			}
		}
		return def * 1e6
	}
	wifiRate := rateOf("FS_WIFI_MBPS", 100)
	usbRate := rateOf("FS_USB_MBPS", 300)

	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "localbench.bin")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	const fileSize = int64(256 << 20)
	if err := f.Truncate(fileSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}

	cases := []localBenchCase{
		{"wifi-l1-1M", true, false, 1, 1024},
		{"wifi-l2-1M", true, false, 2, 1024},
		{"wifi-l4-1M", true, false, 4, 1024},
		{"wifi-l8-1M", true, false, 8, 1024},
		{"usb-l1-1M", false, true, 1, 1024},
		{"usb-l2-1M", false, true, 2, 1024},
		{"usb-l4-1M", false, true, 4, 1024},
		{"usb-l8-1M", false, true, 8, 1024},
		{"mix-l4-1M", true, true, 4, 1024},
		{"mix-l6-1M", true, true, 6, 1024},
		{"mix-l8-1M", true, true, 8, 1024},
		{"mix-l12-1M", true, true, 12, 1024},
		{"mix-l8-2M", true, true, 8, 2048},
		{"mix-l8-512K", true, true, 8, 512},
	}
	reps := 2
	if s := os.Getenv("FS_BENCH_REPS"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			reps = v
		}
	}
	filter := os.Getenv("FS_CASE_FILTER")
	for _, c := range cases {
		if filter != "" && !strings.Contains(c.name, filter) {
			continue
		}
		for rep := 0; rep < reps; rep++ {
			dst := filepath.Join(t.TempDir(), "dst")
			if err := os.MkdirAll(dst, 0o755); err != nil {
				t.Fatal(err)
			}
			r, cancel := startReceiver(t, dst, ReceiveOptions{ChunkSize: c.chunkKB << 10, MaxInline: 1 << 20, DeviceName: "bench"})
			_, port, err := net.SplitHostPort(r.Addr())
			if err != nil {
				t.Fatal(err)
			}
			target := net.JoinHostPort("127.0.0.1", port)
			var addrs []string
			if c.wifi {
				p := newLocalRateProxy(t, net.JoinHostPort(wifiIP, "0"), target, wifiRate)
				addrs = append(addrs, p.Addr())
			}
			if c.usb {
				p := newLocalRateProxy(t, "127.0.0.1:0", target, usbRate)
				addrs = append(addrs, p.Addr())
			}
			ctx, cc := context.WithTimeout(context.Background(), 90*time.Second)
			start := time.Now()
			res, err := SendMulti(ctx, addrs, root, items, total, SendOptions{
				Lanes: c.lanes, ChunkSize: c.chunkKB << 10, NoCRC: true, NoMTime: true, Timeout: 3 * time.Second,
			}, nil)
			cc()
			cancel()
			if err != nil {
				t.Fatalf("%s rep%d addrs=%v: %v", c.name, rep, addrs, err)
			}
			t.Logf("BENCH %-12s rep%d lanes=%d chunk=%dKB avg=%.1f MB/s wall=%v channels=%v",
				c.name, rep, c.lanes, c.chunkKB, res.AvgMBps, time.Since(start).Round(time.Millisecond), addrs)
			fmt.Printf("BENCH %-12s rep%d lanes=%d chunk=%dKB avg=%.1f MB/s\n", c.name, rep, c.lanes, c.chunkKB, res.AvgMBps)
		}
	}
}

// TestLocalSmallFilesBench 测大量小文件的批处理/内联阈值，不依赖手机。
// FS_LOCAL_BENCH=1 FS_WIFI_IP=... go test ./core/transfer -run TestLocalSmallFilesBench -v
func TestLocalSmallFilesBench(t *testing.T) {
	if os.Getenv("FS_LOCAL_BENCH") == "" {
		t.Skip("set FS_LOCAL_BENCH=1 to run local benchmark")
	}
	wifiIP := os.Getenv("FS_WIFI_IP")
	if wifiIP == "" {
		t.Fatal("FS_WIFI_IP is required")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.MkdirAll(filepath.Join(src, "a", "b"), 0o755)
	buf := make([]byte, 6<<10)
	const nFiles = 2000
	for i := 0; i < nFiles; i++ {
		sub := src
		if i%2 == 0 {
			sub = filepath.Join(src, "a")
		} else if i%3 == 0 {
			sub = filepath.Join(src, "a", "b")
		}
		if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f%05d.txt", i)), buf, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	rate := 100e6
	if s := os.Getenv("FS_WIFI_MBPS"); s != "" {
		if v, perr := strconv.ParseFloat(s, 64); perr == nil && v > 0 {
			rate = v * 1e6
		}
	}
	for _, inline := range []int64{1 << 20, 4 << 20} {
		for rep := 0; rep < 2; rep++ {
			dst := filepath.Join(t.TempDir(), "dst")
			os.MkdirAll(dst, 0o755)
			r, cancel := startReceiver(t, dst, ReceiveOptions{MaxInline: inline, ChunkSize: 1 << 20})
			_, port, _ := net.SplitHostPort(r.Addr())
			p := newLocalRateProxy(t, net.JoinHostPort(wifiIP, "0"), net.JoinHostPort("127.0.0.1", port), rate)
			ctx, cc := context.WithTimeout(context.Background(), 90*time.Second)
			start := time.Now()
			res, err := SendMulti(ctx, []string{p.Addr()}, root, items, total, SendOptions{
				Lanes: 8, ChunkSize: 1 << 20, MaxInline: inline, NoCRC: true, NoMTime: true, Timeout: 3 * time.Second,
			}, nil)
			cc()
			cancel()
			if err != nil {
				t.Fatalf("smallfiles inline=%d rep=%d: %v", inline, rep, err)
			}
			fmt.Printf("BENCH small-files inline=%dKB rep%d files=%d bytes=%d avg=%.1f MB/s wall=%v\n",
				inline>>10, rep, nFiles, total, res.AvgMBps, time.Since(start).Round(time.Millisecond))
		}
	}
}

// TestLocalRawBench 无任何速率限制的本机回环极限，用来判断发送端/接收端
// 算法与 CPU 本身能跑多高（真实 USB/WiFi 达不到这个数，只是上限参照）。
func TestLocalRawBench(t *testing.T) {
	if os.Getenv("FS_LOCAL_BENCH") == "" {
		t.Skip("set FS_LOCAL_BENCH=1 to run local benchmark")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "raw.bin")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(256 << 20)
	f.Close()
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	for _, lanes := range []int{1, 2, 4, 8} {
		dst := filepath.Join(t.TempDir(), "dst")
		os.MkdirAll(dst, 0o755)
		r, cancel := startReceiver(t, dst, ReceiveOptions{ChunkSize: 1 << 20})
		_, port, _ := net.SplitHostPort(r.Addr())
		target := net.JoinHostPort("127.0.0.1", port)
		ctx, cc := context.WithTimeout(context.Background(), 60*time.Second)
		start := time.Now()
		res, err := SendMulti(ctx, []string{target}, root, items, total, SendOptions{
			Lanes: lanes, ChunkSize: 1 << 20, NoCRC: true, NoMTime: true, Timeout: 3 * time.Second,
		}, nil)
		cc()
		cancel()
		if err != nil {
			t.Fatalf("raw lanes=%d: %v", lanes, err)
		}
		fmt.Printf("BENCH raw-loopback lanes=%d avg=%.1f MB/s wall=%v\n", lanes, res.AvgMBps, time.Since(start).Round(time.Millisecond))
	}
}
