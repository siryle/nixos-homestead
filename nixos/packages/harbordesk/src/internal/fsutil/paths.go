package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
)

// EvalPOSIXSymlinks leaves Linux configuration paths unchanged on other platforms.
func EvalPOSIXSymlinks(p string) (string, error) {
	if runtime.GOOS == "windows" {
		return p, nil
	}
	return filepath.EvalSymlinks(p)
}

// ResolveExistingAncestor resolves the deepest existing ancestor before
// appending missing path components. eval is injectable for filesystem tests.
func ResolveExistingAncestor(cleaned string, eval func(string) (string, error)) (string, error) {
	current := path.Clean(cleaned)
	var suffix []string
	for {
		resolved, err := eval(current)
		if err == nil {
			base := filepath.ToSlash(resolved)
			for j := len(suffix) - 1; j >= 0; j-- {
				base = path.Join(base, suffix[j])
			}
			return path.Clean(base), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("解析路径符号链接失败：%w", err)
		}
		parent := path.Dir(current)
		if parent == current {
			return path.Clean(cleaned), nil
		}
		suffix = append(suffix, path.Base(current))
		current = parent
	}
}
