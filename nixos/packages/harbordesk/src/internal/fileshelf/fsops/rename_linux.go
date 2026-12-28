package fsops

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const crossDevice = unix.EXDEV

func RenameExclusive(src, dst string) error {
	return unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
}

// Publish within an os.Root without replacing a concurrent writer. FAT and
// exFAT do not support hard links. Resolve both parents inside the root and
// pass only single filenames to renameat2.
func PublishExclusive(root *os.Root, src, dst string) error {
	if !filepath.IsLocal(src) || !filepath.IsLocal(dst) || filepath.Base(src) == ".." || filepath.Base(dst) == ".." {
		return os.ErrInvalid
	}
	from, err := root.Open(filepath.Dir(src))
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := root.Open(filepath.Dir(dst))
	if err != nil {
		return err
	}
	defer to.Close()
	return unix.Renameat2(int(from.Fd()), filepath.Base(src), int(to.Fd()), filepath.Base(dst), unix.RENAME_NOREPLACE)
}
