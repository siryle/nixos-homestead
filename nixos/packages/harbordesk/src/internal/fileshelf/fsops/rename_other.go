//go:build !linux && !windows

package fsops

import (
	"os"
	"syscall"
)

const crossDevice = syscall.EXDEV

func RenameExclusive(src, dst string) error {
	if err := os.Link(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}
