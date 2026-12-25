package fsops

import (
	"golang.org/x/sys/unix"
)

const crossDevice = unix.EXDEV

func RenameExclusive(src, dst string) error {
	return unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
}
