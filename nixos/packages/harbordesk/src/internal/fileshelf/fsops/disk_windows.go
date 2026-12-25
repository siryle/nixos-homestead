//go:build windows

package fsops

import (
	"golang.org/x/sys/windows"
)

type DiskStats struct {
	ID    string `json:"id,omitempty"`
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
	Free  uint64 `json:"free"`
}

func StatDisk(path string) DiskStats {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return DiskStats{}
	}
	var freeAvail, total, freeTotal uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &total, &freeTotal); err != nil {
		return DiskStats{}
	}
	used := uint64(0)
	if total > freeAvail {
		used = total - freeAvail
	}
	id := ""
	var mount, volume [32768]uint16
	if windows.GetVolumePathName(p, &mount[0], uint32(len(mount))) == nil &&
		windows.GetVolumeNameForVolumeMountPoint(&mount[0], &volume[0], uint32(len(volume))) == nil {
		id = "local:" + windows.UTF16ToString(volume[:])
	}
	return DiskStats{ID: id, Total: total, Used: used, Free: freeAvail}
}
