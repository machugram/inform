// Package localcache inspects and removes locally cached model weights
// (Hugging Face / MLX hub caches) without making any network calls.
package localcache

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Entry describes one downloaded model found on local disk.
type Entry struct {
	ModelID   string  `json:"model_id"`
	Runtime   string  `json:"runtime"` // hf/mlx
	SizeBytes int64   `json:"size_bytes"`
	SizeGB    float64 `json:"size_gb"`
	Path      string  `json:"path"`
}

// Scan inspects standard local HF/MLX cache roots plus an optional extraCacheDir.
func Scan(extraCacheDir string) ([]Entry, error) {
	roots := candidateHFRoots(extraCacheDir)
	seenPaths := make(map[string]bool)
	var entries []Entry

	for _, root := range roots {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		dentries, err := os.ReadDir(absRoot)
		if err != nil {
			continue
		}
		for _, d := range dentries {
			if !d.IsDir() || !strings.HasPrefix(d.Name(), "models--") {
				continue
			}
			full := filepath.Join(absRoot, d.Name())
			if seenPaths[full] {
				continue
			}
			seenPaths[full] = true

			modelID := parseHFModelDir(d.Name())
			sz := dirSizeFollowingSymlinks(full)
			entries = append(entries, Entry{
				ModelID:   modelID,
				Runtime:   "hf/mlx",
				SizeBytes: sz,
				SizeGB:    float64(sz) / (1024 * 1024 * 1024),
				Path:      full,
			})
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].SizeBytes != entries[j].SizeBytes {
			return entries[i].SizeBytes > entries[j].SizeBytes
		}
		return entries[i].ModelID < entries[j].ModelID
	})
	return entries, nil
}

// Remove deletes a scanned model cache directory after verifying it is a valid models--* entry.
func Remove(e Entry) error {
	base := filepath.Base(e.Path)
	if !strings.HasPrefix(base, "models--") {
		return fmt.Errorf("refusing to remove %q: not a Hugging Face models--* directory", e.Path)
	}
	return os.RemoveAll(e.Path)
}

func candidateHFRoots(extraCacheDir string) []string {
	var roots []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" {
			roots = append(roots, p)
		}
	}
	if extraCacheDir != "" {
		add(filepath.Join(extraCacheDir, "hub"))
		add(extraCacheDir)
	}
	if hf := os.Getenv("HF_HOME"); hf != "" {
		add(filepath.Join(hf, "hub"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".cache", "huggingface", "hub"))
	}
	return roots
}

func parseHFModelDir(name string) string {
	trimmed := strings.TrimPrefix(name, "models--")
	parts := strings.SplitN(trimmed, "--", 2)
	if len(parts) == 2 {
		return parts[0] + "/" + parts[1]
	}
	return trimmed
}

func dirSizeFollowingSymlinks(root string) int64 {
	visited := make(map[string]bool)
	var total int64

	var walk func(p string)
	walk = func(p string) {
		realPath, err := filepath.EvalSymlinks(p)
		if err != nil {
			realPath = p
		}
		if visited[realPath] {
			return
		}
		visited[realPath] = true

		info, err := os.Stat(realPath)
		if err != nil {
			return
		}
		if !info.IsDir() {
			total += info.Size()
			return
		}
		children, err := os.ReadDir(realPath)
		if err != nil {
			return
		}
		for _, c := range children {
			walk(filepath.Join(realPath, c.Name()))
		}
	}
	walk(root)
	return total
}
