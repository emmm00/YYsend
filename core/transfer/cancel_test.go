package transfer

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestCancelNotifiesReceiver 验证 TCANCEL 端到端生效：
// 发送端取消后，接收端必须【立刻】收到 phase=canceled 的进度回调，
// 而不是干等 laneIdleTimeout(20s) 读超时。
//
// 回归背景: 协议里原本没有「我撤了」这一帧，发送端取消只是本地关 socket。
// 接收端 UI 的 recvBusy 只在 OnSessionDone 里复位 → 界面永远卡「接收中」。
func TestCancelNotifiesReceiver(t *testing.T) {
	dir := t.TempDir()
	// 512MB + 256KB 块：回环下也有 2048 个 chunk、每 chunk 一对 syscall，
	// 传完要一秒上下，留出稳定的取消窗口（64MB 实测 0.15s 就完事，测不到）。
	src := makeTree(t, dir, 0, 0, 512<<20)
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var lastRecvBytes int64
	canceledAt := time.Time{}
	var canceledStats Stats

	r, cancelRecv := startReceiver(t, dst, ReceiveOptions{
		ChunkSize: 256 << 10,
		Progress: func(st Stats) {
			mu.Lock()
			defer mu.Unlock()
			switch st.Phase {
			case "receiving":
				if st.SentBytes > lastRecvBytes {
					lastRecvBytes = st.SentBytes
				}
			case "canceled":
				if canceledAt.IsZero() {
					canceledAt = time.Now()
					canceledStats = st
				}
			}
		},
	})
	defer cancelRecv()

	ctx, cancel := context.WithCancel(context.Background())
	sendDone := make(chan error, 1)
	go func() {
		_, err := Send(ctx, r.Addr(), root, items, total, SendOptions{Lanes: 2}, nil)
		sendDone <- err
	}()

	// 等到确实收到了一些数据再取消（别在握手阶段就撤）
	deadline := time.Now().Add(15 * time.Second)
	for {
		mu.Lock()
		got := lastRecvBytes
		mu.Unlock()
		if got > 2<<20 {
			break
		}
		select {
		case err := <-sendDone:
			t.Skipf("send finished before cancel was possible: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("transfer never progressed (received %d bytes in 15s)", got)
		}
	}
	cancelStart := time.Now()
	cancel()
	if err := <-sendDone; err == nil {
		t.Fatal("send should return error after cancel")
	}

	// 接收端必须在远小于 20s 的时间内收到 canceled（给足 5s 余量防 CI 抖动）
	select {
	case <-time.After(5 * time.Second):
		mu.Lock()
		got := canceledAt
		mu.Unlock()
		if got.IsZero() {
			t.Fatalf("receiver never got canceled progress within 5s (TCANCEL broken?)")
		}
	}
	mu.Lock()
	got := canceledAt
	st := canceledStats
	mu.Unlock()
	latency := got.Sub(cancelStart)
	t.Logf("cancel -> receiver notified in %v (received %d bytes so far)", latency, st.SentBytes)
	if latency > 4*time.Second {
		t.Errorf("cancel notification too slow: %v", latency)
	}
	if st.SentBytes == 0 {
		t.Errorf("canceled stats lost progress info: %+v", st)
	}

	// 会话必须已被摘掉：立刻重发同一份不能被判 busy，且走续传只补缺的部分。
	ctx2, cc2 := context.WithCancel(context.Background())
	defer cc2()
	res, err := Send(ctx2, r.Addr(), root, items, total, SendOptions{Lanes: 2}, nil)
	if err != nil {
		t.Fatalf("resend after cancel rejected: %v (session not released?)", err)
	}
	if res.Wire >= total {
		t.Errorf("resume after cancel not honored: wire=%d total=%d (re-sent everything)", res.Wire, total)
	} else {
		t.Logf("resume after cancel honored: wire=%d of total=%d", res.Wire, total)
	}
	// 续传完成后最终文件必须完整
	if err := checkAllFinal(t, dst, root, items); err != nil {
		t.Fatalf("after resume: %v", err)
	}
}
