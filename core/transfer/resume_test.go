package transfer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestResumeFastModeNoMTime 验证极速模式（不保留 mtime）下续传仍然有效。
//
// 回归背景: probeFiles 原来用 size+mtime 全等判断「已收过」。极速模式不落
// mtime，磁盘上的 mtime 永远是接收时刻，于是每个文件都被判成「没收到」，
// 续传退化成全量重传 —— 断一次网等于白传。改成 keepMTime 为 false 时只比
// 大小。
func TestResumeFastModeNoMTime(t *testing.T) {
	dir := t.TempDir()
	// 300 个 4KB 小文件 + 一个 8MB 大文件，覆盖内联与大文件两条路径
	src := makeTree(t, dir, 300, 4096, 8<<20)
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}

	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}

	// 第一次: 极速模式，只发大文件让小文件缺失太多不好控制，
	// 这里直接完整发一遍，模拟「上次已经传完了」。验收点是第二次必须跳过全部。
	r1, cancel1 := startReceiver(t, dst, ReceiveOptions{})
	ctx1, cc1 := context.WithTimeout(context.Background(), 120*time.Second)
	defer cc1()
	if _, err := Send(ctx1, r1.Addr(), root, items, total, SendOptions{Lanes: 8, NoMTime: true}, nil); err != nil {
		t.Fatalf("first send: %v", err)
	}
	cancel1()
	time.Sleep(300 * time.Millisecond)

	if err := checkAllFinal(t, dst, root, items); err != nil {
		t.Fatalf("after first send: %v", err)
	}

	// 第二次: 同一批文件再发一次，极速模式。必须全部跳过，几乎瞬时。
	r2, cancel2 := startReceiver(t, dst, ReceiveOptions{})
	defer cancel2()
	ctx2, cc2 := context.WithTimeout(context.Background(), 120*time.Second)
	defer cc2()
	start := time.Now()
	res, err := Send(ctx2, r2.Addr(), root, items, total, SendOptions{Lanes: 8, NoMTime: true}, nil)
	if err != nil {
		t.Fatalf("second send: %v", err)
	}
	elapsed := time.Since(start)
	t.Logf("fast-mode resend: skipped=%d/%d files, %.3fs", res.Skipped, res.Files, elapsed.Seconds())

	nonDir := 0
	for _, it := range items {
		if !it.IsDir {
			nonDir++
		}
	}
	if res.Skipped < nonDir {
		t.Fatalf("fast-mode resume broken: skipped=%d, want >= %d (everything should be skipped, "+
			"otherwise probeFiles is still comparing mtime that was never written)", res.Skipped, nonDir)
	}
	verifyTree(t, src, dst, root)
}

// checkAllFinal 确认每个文件的最终产物都在位（不是 .part）。
func checkAllFinal(t *testing.T, dstRoot, root string, items []Item) error {
	t.Helper()
	for _, it := range items {
		if it.IsDir {
			continue
		}
		p := filepath.Join(dstRoot, root, filepath.FromSlash(it.RelPath))
		fi, err := os.Stat(p)
		if err != nil {
			return err
		}
		if fi.Size() != it.Size {
			t.Errorf("%s: size %d, want %d", it.RelPath, fi.Size(), it.Size)
		}
	}
	return nil
}

// TestResumeSmallFilesAfterInterrupt 验证小文件批传输被打断后能续传。
//
// 验收点: 第一次只传了部分小文件就中断，第二次必须跳过已完成的、只补剩下的，
// 并且最终内容完整、没有残留 .part。
func TestResumeSmallFilesAfterInterrupt(t *testing.T) {
	dir := t.TempDir()
	// 2000 个 4KB 小文件，够长到能在中途打断
	src := makeTree(t, dir, 2000, 4096, 0)
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}

	var gotBytes int64
	r1, cancel1 := startReceiver(t, dst, ReceiveOptions{
		Progress: func(s Stats) {
			gotBytes = s.SentBytes
		},
	})
	ctx1, cc1 := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if gotBytes > total/3 {
				cc1()
				return
			}
			select {
			case <-ctx1.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	_, err = Send(ctx1, r1.Addr(), root, items, total, SendOptions{Lanes: 4}, nil)
	if err == nil {
		t.Fatal("expected first send to be cancelled")
	}
	<-done
	cancel1()
	time.Sleep(400 * time.Millisecond)

	// 第二次
	r2, cancel2 := startReceiver(t, dst, ReceiveOptions{})
	defer cancel2()
	ctx2, cc2 := context.WithTimeout(context.Background(), 180*time.Second)
	defer cc2()
	res, err := Send(ctx2, r2.Addr(), root, items, total, SendOptions{Lanes: 4}, nil)
	if err != nil {
		t.Fatalf("second send: %v", err)
	}
	t.Logf("interrupted resume: skipped=%d/%d files, %.2fs", res.Skipped, res.Files, res.Elapsed.Seconds())
	if res.Skipped == 0 {
		t.Errorf("resume skipped nothing — partial progress from the first attempt was lost")
	}
	verifyTree(t, src, dst, root)
}
