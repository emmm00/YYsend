package main

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
)

func readRand(b []byte) (int, error) { return rand.Read(b) }

// genBenchData creates n small files of size bytes and one big file of bigMB.
func genBenchData(dir string, n, size int, bigMB int) error {
	smallDir := filepath.Join(dir, "small")
	if err := os.MkdirAll(smallDir, 0o755); err != nil {
		return err
	}
	buf := make([]byte, size)
	for i := range buf {
		buf[i] = byte(i*31 + 7)
	}
	for i := 0; i < n; i++ {
		sub := filepath.Join(smallDir, fmt.Sprintf("d%02d", i%64))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return err
		}
		p := filepath.Join(sub, fmt.Sprintf("f%06d.bin", i))
		if err := os.WriteFile(p, buf, 0o644); err != nil {
			return err
		}
	}
	if bigMB > 0 {
		f, err := os.Create(filepath.Join(dir, "big.bin"))
		if err != nil {
			return err
		}
		chunk := make([]byte, 1<<20)
		for i := range chunk {
			chunk[i] = byte(i * 13)
		}
		for i := 0; i < bigMB; i++ {
			if _, err := f.Write(chunk); err != nil {
				f.Close()
				return err
			}
		}
		return f.Close()
	}
	return nil
}
