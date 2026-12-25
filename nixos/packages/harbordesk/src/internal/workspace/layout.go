package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"harbordesk/internal/fsutil"
)

// Layout defines storage by purpose, not by the projects the engines came from.
type Layout struct {
	Root       string            `json:"-"`
	Version    int               `json:"version"`
	LegacyDirs map[string]string `json:"legacyDirs"`
}

func PrepareLayout(root string) (*Layout, error) {
	l := &Layout{Root: root, Version: 1, LegacyDirs: map[string]string{}}
	marker := filepath.Join(root, "runtime", "layout.json")
	data, err := os.ReadFile(marker)
	if err == nil {
		if err := json.Unmarshal(data, l); err != nil {
			return nil, err
		}
		if l.Version != 1 {
			return nil, fmt.Errorf("不支持的数据目录版本 %d", l.Version)
		}
		for _, relative := range l.LegacyDirs {
			if !safeRelative(relative) {
				return nil, fmt.Errorf("迁移记录中的路径无效")
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, name := range []string{"cache/thumbnails", "cache/uploads", "certificates", "docker", "tasks", "backups/containers", "backups/workspace", "logs", "runtime"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(name)), 0700); err != nil {
			return nil, err
		}
	}
	if data != nil {
		return l, nil
	}
	if _, err := os.Stat(filepath.Join(root, "harbordesk.db")); err == nil {
		if err := os.MkdirAll(filepath.Join(root, "legacy"), 0700); err != nil {
			return nil, err
		}
		if err := MigrateDatabase(filepath.Join(root, "legacy", "pre-layout.db"), filepath.Join(root, "harbordesk.db")); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"fileshelf", "stackpier", "linky"} {
		l.LegacyDirs[name] = name
	}
	for _, pair := range [][2]string{
		{"fileshelf/cache/thumbs", "cache/thumbnails"}, {"fileshelf/cache/uploads", "cache/uploads"},
		{"stackpier/backups", "backups/containers"}, {"stackpier/demo-backups", "backups/demo-containers"},
		{"stackpier/tasks", "tasks"}, {"stackpier/demo-tasks", "tasks/demo"},
		{"stackpier/.docker", "docker"}, {"stackpier/paused.json", "runtime/paused-containers.json"},
		{"linky/ssl", "certificates"}, {"linky/audit-state.json", "logs/audit.json"}, {"linky/conn-state.json", "logs/connections.json"},
	} {
		if err := CopyExisting(filepath.Join(root, filepath.FromSlash(pair[0])), filepath.Join(root, filepath.FromSlash(pair[1]))); err != nil {
			return nil, fmt.Errorf("迁移 %s：%w", pair[0], err)
		}
	}
	if err := l.save(); err != nil {
		return nil, err
	}
	return l, nil
}

func safeRelative(path string) bool {
	clean := filepath.Clean(path)
	return path != "" && !filepath.IsAbs(path) && clean != ".." && !strings.HasPrefix(clean, ".."+string(filepath.Separator))
}

func (l *Layout) Legacy(name string) string {
	if _, err := os.Lstat(filepath.Join(l.Root, name)); err == nil {
		return filepath.Join(l.Root, name)
	}
	recorded := filepath.Join(l.Root, l.LegacyDirs[name])
	if _, err := os.Stat(recorded); err == nil {
		return recorded
	}
	if _, err := os.Stat(filepath.Join(l.Root, "legacy", name)); err == nil {
		return filepath.Join(l.Root, "legacy", name)
	}
	return recorded
}

func (l *Layout) save() error {
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(filepath.Join(l.Root, "runtime", "layout.json"), data)
}

// Archive only moves directories inside this locked workspace. Assets have
// already been copied and the shared database committed before this is called.
func (l *Layout) Archive() error {
	for _, name := range []string{"fileshelf", "stackpier", "linky"} {
		source := filepath.Join(l.Root, name)
		info, err := os.Lstat(source)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("旧数据目录 %s 必须是普通目录", name)
		}
		relative := filepath.Join("legacy", name)
		target := filepath.Join(l.Root, relative)
		if _, err := os.Lstat(target); err == nil {
			relative = filepath.Join("legacy", name+"-"+time.Now().UTC().Format("20060102T150405.000000000"))
			target = filepath.Join(l.Root, relative)
		}
		if !safeRelative(relative) {
			return fmt.Errorf("旧数据归档路径无效")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err := os.Rename(source, target); err != nil {
			return err
		}
		l.LegacyDirs[name] = relative
		if err := l.save(); err != nil {
			return err
		}
	}
	return nil
}

// RebaseCertificate is retained for legacy Linky migration compatibility.
func (l *Layout) RebaseCertificate(path string) string {
	if path == "" {
		return path
	}
	for _, old := range []string{filepath.Join(l.Root, "linky", "ssl"), filepath.Join(l.Legacy("linky"), "ssl")} {
		rel, err := filepath.Rel(old, path)
		if err == nil && safeRelative(rel) {
			return filepath.Join(l.Root, "certificates", rel)
		}
	}
	return path
}

func AtomicWrite(path string, data []byte) error {
	return fsutil.AtomicWrite(path, data, 0o600)
}

// CopyExisting is repeatable, rejects symlinks, and refuses divergent targets.
// Existing NAS business data is never merged, replaced, or recursively chowned.
func CopyExisting(source, target string) error {
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("迁移不跟随符号链接：%s", source)
	}
	if !info.IsDir() {
		return copyFile(source, target)
	}
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, rel)
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("迁移不跟随符号链接：%s", path)
		}
		if entry.IsDir() {
			return os.MkdirAll(destination, 0700)
		}
		return copyFile(path, destination)
	})
}

func copyFile(source, target string) error {
	if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("目标不能是符号链接：%s", target)
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("不是普通文件：%s", source)
	}
	if existing, err := os.Open(target); err == nil {
		defer existing.Close()
		left, right := make([]byte, 64<<10), make([]byte, 64<<10)
		for {
			n1, e1 := io.ReadFull(input, left)
			n2, e2 := io.ReadFull(existing, right)
			if n1 != n2 || !bytes.Equal(left[:n1], right[:n2]) {
				return fmt.Errorf("目标已存在且内容不同：%s", target)
			}
			if e1 != nil || e2 != nil {
				if e1 == e2 {
					return nil
				}
				return fmt.Errorf("目标内容不同：%s", target)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	output, err := os.CreateTemp(filepath.Dir(target), ".migration-*")
	if err != nil {
		return err
	}
	defer os.Remove(output.Name())
	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		return err
	}
	if err := output.Sync(); err != nil {
		output.Close()
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	return os.Rename(output.Name(), target)
}
