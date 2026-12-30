package transfer

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
	"fishsend/core/proto"
)

// TestChunkSizeNegotiationMismatch 回归测试：
// 历史 bug：发送端 1MB 分块、接收端默认 2MB（LaneAck/ManifestAck 通告 2MB），
// 发送端只在接收端更小时才下调，结果按 1MB 切、接收按 2MB 算 ci/nChunks，
// 收到一半块就误判收齐，提前 rename 出带 1MB 零洞的文件还报成功。
func TestChunkSizeNegotiationMismatch(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "sample.bin")
	data := make([]byte, 25*1024*1024+12345)
	rand.New(rand.NewSource(42)).Read(data)
	// 避免整块恰好全零
	for i := 0; i < len(data); i += 4096 {
		data[i] = 0x7A
	}
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst")
	r, cancel := startReceiver(t, dst, ReceiveOptions{
		ChunkSize: 2 << 20, MaxInline: 1 << 20,
		OnSessionDone: func(m *proto.Manifest, ok bool, files int, b int64, el time.Duration) {
			t.Logf("receiver done: ok=%v files=%d bytes=%d elapsed=%v", ok, files, b, el)
		},
	})
	defer cancel()

	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Send(context.Background(), r.Addr(), root, items, total, SendOptions{
		Lanes: 4, ChunkSize: 1 << 20, NoCRC: true, NoMTime: true,
	}, nil)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, filepath.Base(src)))
	if err != nil {
		t.Fatalf("read received: %v", err)
	}
	if len(got) != len(data) {
		t.Fatalf("size mismatch: got %d want %d", len(got), len(data))
	}
	if !bytes.Equal(got, data) {
		bad := 0
		for i := 0; i < len(data); i++ {
			if got[i] != data[i] {
				bad++
			}
		}
		t.Fatalf("content corrupted: %d bytes differ from source", bad)
	}
}

// TestFastModeBigFileSameSizeNotSkipped 回归测试：
// 重打包的 APK 字节数与旧文件一模一样，但内容/mtime 不同；极速模式下也不得跳过。
func TestFastModeBigFileSameSizeNotSkipped(t *testing.T) {
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	os.MkdirAll(srcDir, 0o755)
	dst := filepath.Join(dir, "dst")
	const size = 3 << 20 // 3MB（大于 1MB inline 阈值）
	a := make([]byte, size)
	b := make([]byte, size)
	for i := range a { a[i] = 0x11; b[i] = 0x22 }
	pa := filepath.Join(srcDir, "app.apk")
	if err := os.WriteFile(pa, a, 0o644); err != nil { t.Fatal(err) }
	// 不同 mtime（重打包时间不同）
	if err := os.Chtimes(pa, time.Unix(100000, 0), time.Unix(100000, 0)); err != nil { t.Fatal(err) }
	root, items, total, err := WalkPaths([]string{pa})
	if err != nil { t.Fatal(err) }
	r1, c1 := startReceiver(t, dst, ReceiveOptions{})
	if _, err := Send(context.Background(), r1.Addr(), root, items, total, SendOptions{Lanes: 4, NoMTime: true}, nil); err != nil {
		t.Fatalf("send1: %v", err)
	}
	c1()
	time.Sleep(200 * time.Millisecond)
	// 换成同大小的新内容和新 mtime
	if err := os.WriteFile(pa, b, 0o644); err != nil { t.Fatal(err) }
	if err := os.Chtimes(pa, time.Unix(200000, 0), time.Unix(200000, 0)); err != nil { t.Fatal(err) }
	_, items2, _, err := WalkPaths([]string{pa})
	if err != nil { t.Fatal(err) }
	r2, c2 := startReceiver(t, dst, ReceiveOptions{})
	defer c2()
	if _, err := Send(context.Background(), r2.Addr(), root, items2, total, SendOptions{Lanes: 4, NoMTime: true}, nil); err != nil {
		t.Fatalf("send2: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "app.apk"))
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, b) { t.Fatal("same-size new APK was wrongly skipped (old content left on disk)") }
}
