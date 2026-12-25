package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// RollbackLayout runs only with the workbench stopped and its workspace lock
// held. New state is retained, never deleted, before old-version paths return.
func RollbackLayout(root string) error {
	data, err := os.ReadFile(filepath.Join(root, "runtime", "layout.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	l := &Layout{Root: root}
	if err := json.Unmarshal(data, l); err != nil {
		return err
	}
	if l.Version != 1 {
		return fmt.Errorf("无法回退未知布局版本")
	}
	hasLegacy := false
	for _, name := range []string{"fileshelf", "stackpier", "linky"} {
		if info, err := os.Stat(l.Legacy(name)); err == nil && info.IsDir() {
			hasLegacy = true
		}
	}
	if _, err := os.Stat(filepath.Join(root, "legacy", "pre-layout.db")); err == nil {
		hasLegacy = true
	}
	if !hasLegacy {
		return nil
	}
	failed := filepath.Join(root, "legacy", "failed-upgrade-"+time.Now().UTC().Format("20060102T150405.000000000"))
	if err := os.MkdirAll(failed, 0700); err != nil {
		return err
	}
	for _, name := range []string{"fileshelf", "stackpier", "linky"} {
		relative := l.LegacyDirs[name]
		if !safeRelative(relative) {
			return fmt.Errorf("旧目录迁移记录无效")
		}
		source := l.Legacy(name)
		target := filepath.Join(root, name)
		if filepath.Clean(source) == filepath.Clean(target) {
			continue
		}
		if _, err := os.Lstat(source); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("回退目标已存在：%s", target)
		}
		if err := os.Rename(source, target); err != nil {
			return err
		}
	}
	snapshot := filepath.Join(root, "legacy", "pre-layout.db")
	if _, err := os.Stat(snapshot); err == nil {
		if err := CopyExisting(snapshot, filepath.Join(failed, "restore.db")); err != nil {
			return err
		}
	}
	for _, name := range []string{"harbordesk.db", "harbordesk.db-wal", "harbordesk.db-shm"} {
		path := filepath.Join(root, name)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.Rename(path, filepath.Join(failed, name)); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(failed, "restore.db")); err == nil {
		if err := os.Rename(filepath.Join(failed, "restore.db"), filepath.Join(root, "harbordesk.db")); err != nil {
			return err
		}
	}
	for _, name := range []string{"cache", "certificates", "docker", "tasks", "backups", "logs", "runtime"} {
		path := filepath.Join(root, name)
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.Rename(path, filepath.Join(failed, name)); err != nil {
			return err
		}
	}
	return nil
}
