package fsops

import "golang.org/x/sys/windows"

const crossDevice = windows.ERROR_NOT_SAME_DEVICE

func RenameExclusive(src, dst string) error {
	from, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}
