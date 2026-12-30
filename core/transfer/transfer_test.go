package transfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"fishsend/core/proto"
)

// startReceiver spins a receiver on a random port in dir.
func startReceiver(t *testing.T, dir string, opts ReceiveOptions) (*Receiver, context.CancelFunc) {
	t.Helper()
	opts.Dir = dir
	opts.Port = 0
	r := NewReceiver(opts)
	if err := r.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go r.Serve(ctx)
	return r, cancel
}

func makeTree(t *testing.T, dir string, nSmall int, smallSize int, bigSize int64) string {
	t.Helper()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(filepath.Join(src, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, smallSize)
	for i := 0; i < nSmall; i++ {
		rand.Read(buf)
		sub := src
		if i%3 == 0 {
			sub = filepath.Join(src, "sub")
		} else if i%3 == 1 {
			sub = filepath.Join(src, "sub", "deep")
		}
		if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f%06d.bin", i)), buf, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if bigSize > 0 {
		f, err := os.Create(filepath.Join(src, "big.bin"))
		if err != nil {
			t.Fatal(err)
		}
		chunk := make([]byte, 1<<20)
		for written := int64(0); written < bigSize; written += int64(len(chunk)) {
			n := int64(len(chunk))
			if bigSize-written < n {
				n = bigSize - written
			}
			rand.Read(chunk[:n])
			if _, err := f.Write(chunk[:n]); err != nil {
				t.Fatal(err)
			}
		}
		f.Close()
	}
	return src
}

func verifyTree(t *testing.T, src, dstRoot, rootName string) {
	t.Helper()
	dst := filepath.Join(dstRoot, rootName)
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return nil
		}
		q := filepath.Join(dst, rel)
		if d.IsDir() {
			fi, err := os.Stat(q)
			if err != nil || !fi.IsDir() {
				t.Errorf("missing dir %s", rel)
			}
			return nil
		}
		a, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(q)
		if err != nil {
			t.Errorf("missing file %s: %v", rel, err)
			return nil
		}
		if !bytes.Equal(a, b) {
			t.Errorf("content mismatch %s (len %d vs %d)", rel, len(a), len(b))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSmallFiles(t *testing.T) {
	dir := t.TempDir()
	src := makeTree(t, dir, 10000, 3*1024, 0) // 10k x 3KB = 30MB
	dst := filepath.Join(dir, "dst")
	os.MkdirAll(dst, 0o755)
	r, cancel := startReceiver(t, dst, ReceiveOptions{})
	defer cancel()
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cc := context.WithTimeout(context.Background(), 120*time.Second)
	defer cc()
	res, err := Send(ctx, r.Addr(), root, items, total, SendOptions{Lanes: 4}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("10k small files: %.2fs, %.1f MB/s, %d files", res.Elapsed.Seconds(), res.AvgMBps, res.Files)
	verifyTree(t, src, dst, root)
}

func TestBigFile(t *testing.T) {
	dir := t.TempDir()
	src := makeTree(t, dir, 0, 0, 512<<20) // 512MB
	dst := filepath.Join(dir, "dst")
	os.MkdirAll(dst, 0o755)
	r, cancel := startReceiver(t, dst, ReceiveOptions{})
	defer cancel()
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cc := context.WithTimeout(context.Background(), 300*time.Second)
	defer cc()
	res, err := Send(ctx, r.Addr(), root, items, total, SendOptions{Lanes: 4, StrictHash: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("512MB big file (strict hash): %.2fs, %.1f MB/s", res.Elapsed.Seconds(), res.AvgMBps)
	verifyTree(t, src, dst, root)
}

func TestMixed(t *testing.T) {
	dir := t.TempDir()
	src := makeTree(t, dir, 2000, 512, 128<<20)
	dst := filepath.Join(dir, "dst")
	os.MkdirAll(dst, 0o755)
	r, cancel := startReceiver(t, dst, ReceiveOptions{})
	defer cancel()
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cc := context.WithTimeout(context.Background(), 180*time.Second)
	defer cc()
	res, err := Send(ctx, r.Addr(), root, items, total, SendOptions{Lanes: 8}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("mixed 2000 small + 128MB: %.2fs, %.1f MB/s", res.Elapsed.Seconds(), res.AvgMBps)
	verifyTree(t, src, dst, root)
}

// TestResume kills the receiver mid-transfer, restarts it, and re-sends.
func TestResume(t *testing.T) {
	dir := t.TempDir()
	src := makeTree(t, dir, 0, 0, 256<<20)
	dst := filepath.Join(dir, "dst")
	os.MkdirAll(dst, 0o755)

	var mu sync.Mutex
	var gotBytes int64
	r, cancel := startReceiver(t, dst, ReceiveOptions{
		Progress: func(s Stats) {
			mu.Lock()
			gotBytes = s.SentBytes
			mu.Unlock()
		},
	})
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	// first attempt: cancel once ~40MB arrived
	ctx1, cc1 := context.WithCancel(context.Background())
	go func() {
		for {
			mu.Lock()
			b := gotBytes
			mu.Unlock()
			if b > 40<<20 {
				cc1()
				return
			}
			select {
			case <-ctx1.Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	_, err = Send(ctx1, r.Addr(), root, items, total, SendOptions{Lanes: 4}, nil)
	if err == nil {
		t.Fatal("expected first send to be cancelled")
	}
	cancel()
	time.Sleep(300 * time.Millisecond)

	// second attempt against a fresh receiver on the same dst
	r2, cancel2 := startReceiver(t, dst, ReceiveOptions{})
	defer cancel2()
	ctx2, cc2 := context.WithTimeout(context.Background(), 180*time.Second)
	defer cc2()
	res, err := Send(ctx2, r2.Addr(), root, items, total, SendOptions{Lanes: 4}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("resume: skipped=%d files, total %.2fs", res.Skipped, res.Elapsed.Seconds())
	verifyTree(t, src, dst, root)
	// no leftover .part / meta files
	filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (filepath.Ext(p) == ".part" || filepath.Ext(p) == ".json") {
			t.Errorf("leftover partial file: %s", p)
		}
		return nil
	})
}

// TestIdempotentResend: sending the same tree twice skips everything.
func TestIdempotentResend(t *testing.T) {
	dir := t.TempDir()
	src := makeTree(t, dir, 500, 1024, 32<<20)
	dst := filepath.Join(dir, "dst")
	os.MkdirAll(dst, 0o755)
	r, cancel := startReceiver(t, dst, ReceiveOptions{})
	defer cancel()
	root, items, total, err := WalkPaths([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cc := context.WithTimeout(context.Background(), 120*time.Second)
	defer cc()
	if _, err := Send(ctx, r.Addr(), root, items, total, SendOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	res, err := Send(ctx, r.Addr(), root, items, total, SendOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != 501 {
		t.Errorf("expected 501 skipped, got %d", res.Skipped)
	}
	t.Logf("idempotent resend: %.3fs, skipped=%d", res.Elapsed.Seconds(), res.Skipped)
}

// TestDecline: OnOffer returning false must cleanly reject.
func TestDecline(t *testing.T) {
	dir := t.TempDir()
	src := makeTree(t, dir, 10, 100, 0)
	dst := filepath.Join(dir, "dst")
	os.MkdirAll(dst, 0o755)
	r, cancel := startReceiver(t, dst, ReceiveOptions{OnOffer: func(m *proto.Manifest, peer string) bool { return false }})
	defer cancel()
	root, items, total, _ := WalkPaths([]string{src})
	ctx, cc := context.WithTimeout(context.Background(), 30*time.Second)
	defer cc()
	_, err := Send(ctx, r.Addr(), root, items, total, SendOptions{}, nil)
	if err == nil {
		t.Fatal("expected decline error")
	}
	t.Logf("decline ok: %v", err)
}
