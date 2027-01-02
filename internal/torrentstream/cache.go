package torrentstream

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

func cacheSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}

type cacheEntry struct {
	path  string
	mod   time.Time
	size  int64
	isDir bool
}

func enforceCacheLimit(root string, limit int64) {
	if root == "" || limit <= 0 {
		return
	}
	if cacheSize(root) <= limit {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	var items []cacheEntry
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		info, err := entry.Info()
		if err != nil {
			continue
		}
		size := info.Size()
		if entry.IsDir() {
			size = cacheSize(path)
		}
		items = append(items, cacheEntry{path: path, mod: info.ModTime(), size: size, isDir: entry.IsDir()})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	remaining := cacheSize(root)
	for _, item := range items {
		if remaining <= limit {
			return
		}
		_ = os.RemoveAll(item.path)
		remaining -= item.size
	}
}

func wipeDir(root string) {
	if root == "" {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(root, entry.Name()))
	}
}
