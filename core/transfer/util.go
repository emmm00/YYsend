package transfer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Item is one manifest entry with its local source path.
type Item struct {
	AbsPath string
	RelPath string // slash-separated, relative to transfer root
	Size    int64
	MTime   int64 // unix seconds
	IsDir   bool
}

// WalkPaths expands files/dirs into items. A single directory becomes the
// transfer root (its name is RootName); multiple paths use base names.
func WalkPaths(paths []string) (rootName string, items []Item, totalSize int64, err error) {
	if len(paths) == 0 {
		return "", nil, 0, fmt.Errorf("no paths")
	}
	seen := map[string]bool{}
	add := func(it Item) {
		if seen[it.RelPath] {
			return
		}
		seen[it.RelPath] = true
		items = append(items, it)
		if !it.IsDir {
			totalSize += it.Size
		}
	}
	if len(paths) == 1 {
		p := paths[0]
		fi, e := os.Stat(p)
		if e != nil {
			return "", nil, 0, e
		}
		if fi.IsDir() {
			rootName = filepath.Base(filepath.Clean(p))
			e = filepath.WalkDir(p, func(cur string, d os.DirEntry, e error) error {
				if e != nil {
					return e
				}
				rel, _ := filepath.Rel(p, cur)
				rel = filepath.ToSlash(rel)
				if rel == "." {
					return nil
				}
				info, e := d.Info()
				if e != nil {
					return e
				}
				if d.IsDir() {
					add(Item{AbsPath: cur, RelPath: rel, IsDir: true})
					return nil
				}
				if !info.Mode().IsRegular() {
					return nil
				}
				add(Item{AbsPath: cur, RelPath: rel, Size: info.Size(), MTime: info.ModTime().Unix()})
				return nil
			})
			if e != nil {
				return "", nil, 0, e
			}
			sort.Slice(items, func(i, j int) bool { return items[i].RelPath < items[j].RelPath })
			return rootName, items, totalSize, nil
		}
	}
	for _, p := range paths {
		fi, e := os.Stat(p)
		if e != nil {
			return "", nil, 0, e
		}
		if fi.IsDir() {
			base := filepath.Base(filepath.Clean(p))
			e = filepath.WalkDir(p, func(cur string, d os.DirEntry, e error) error {
				if e != nil {
					return e
				}
				rel, _ := filepath.Rel(p, cur)
				rel = base + "/" + filepath.ToSlash(rel)
				if strings.HasSuffix(rel, "/.") {
					rel = base
				}
				info, e := d.Info()
				if e != nil {
					return e
				}
				if d.IsDir() {
					add(Item{AbsPath: cur, RelPath: rel, IsDir: true})
					return nil
				}
				if !info.Mode().IsRegular() {
					return nil
				}
				add(Item{AbsPath: cur, RelPath: rel, Size: info.Size(), MTime: info.ModTime().Unix()})
				return nil
			})
			if e != nil {
				return "", nil, 0, e
			}
		} else {
			add(Item{AbsPath: p, RelPath: filepath.Base(p), Size: fi.Size(), MTime: fi.ModTime().Unix()})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].RelPath < items[j].RelPath })
	return "", items, totalSize, nil
}

// SafeRel rejects path traversal and absolute paths.
func SafeRel(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") || strings.Contains(p, ":") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	return true
}

// SanitizeName replaces characters illegal on Windows (harmless elsewhere).
func SanitizeName(name string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '<', '>', ':', '"', '|', '?', '*':
			return '_'
		}
		if r < 32 {
			return '_'
		}
		return r
	}, name)
}
