package transfer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fishsend/core/proto"
)

// TestDebugSmall: instrumented small-file transfer to locate hangs.
func TestDebugSmall(t *testing.T) {
	dir := t.TempDir()
	src := makeTree(t, dir, 1000, 3*1024, 0)
	dst := filepath.Join(dir, "dst")
	os.MkdirAll(dst, 0o755)
	r, cancel := startReceiver(t, dst, ReceiveOptions{
		OnOffer: func(m *proto.Manifest, peer string) bool {
			fmt.Printf("[recv] offer: %d files, %d bytes from %s\n", m.FileCount, m.TotalSize, peer)
			return true
		},
		OnSessionDone: func(m *proto.Manifest, ok bool, files int, bytes int64, el time.Duration) {
			fmt.Printf("[recv] session done: ok=%v files=%d bytes=%d in %v\n", ok, files, bytes, el)
		},
	})
	defer cancel()
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("walk: %d items, %d bytes, root=%q", len(items), total, root)
	ctx, cc := context.WithTimeout(context.Background(), 20*time.Second)
	defer cc()
	start := time.Now()
	res, err := Send(ctx, r.Addr(), root, items, total, SendOptions{Lanes: 4}, func(s Stats) {
		if s.Phase == "done" || s.SentBytes == s.TotalBytes {
			fmt.Printf("[prog] %s %d/%d bytes, %d/%d files\n", s.Phase, s.SentBytes, s.TotalBytes, s.DoneFiles, s.TotalFiles)
		}
	})
	t.Logf("send finished in %v: res=%+v err=%v", time.Since(start), res, err)
	if err != nil {
		t.Fatal(err)
	}
}
