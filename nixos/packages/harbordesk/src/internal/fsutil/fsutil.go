package fsutil

import (
	"os"
	"path/filepath"
)

// AtomicWrite writes data to path atomically via a synced temp file in the
// target directory followed by os.Rename.
func AtomicWrite(path string, data []byte, perm os.FileMode) error {
	return AtomicWriteSync(path, data, perm, false)
}

// AtomicWriteSync writes data atomically with explicit permissions and
// optionally fsyncs the parent directory after rename.
func AtomicWriteSync(path string, data []byte, perm os.FileMode, syncDir bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".atomic-*")
	if err != nil {
		return err
	}
	tmp := file.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := file.Chmod(perm); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	if syncDir {
		if directory, err := os.Open(dir); err == nil {
			_ = directory.Sync()
			_ = directory.Close()
		}
	}
	return nil
}
