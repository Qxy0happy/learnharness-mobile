package platform

import (
	"os"
	"path/filepath"
)

// CleanupPicked removes the temporary picker cache copies returned by
// PickFiles and removes each now-empty per-pick directory under the Wails
// wails-picker cache. Missing paths are ignored; unrelated parent directories
// are never removed.
func CleanupPicked(paths []string) {
	dirs := make(map[string]bool, len(paths))
	for _, path := range paths {
		if path == "" {
			continue
		}
		_ = os.Remove(path)
		dir := filepath.Dir(path)
		if underPickerCache(dir) {
			dirs[dir] = true
		}
	}
	for dir := range dirs {
		_ = os.Remove(dir)
	}
}

func underPickerCache(dir string) bool {
	for current := dir; ; {
		if filepath.Base(current) == "wails-picker" {
			return true
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
}
