//go:build !windows

package fsops

import (
	"fmt"
	"syscall"
)

type DiskStats struct {
	ID    string `json:"id,omitempty"`
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
	Free  uint64 `json:"free"`
}

func StatDisk(path string) DiskStats {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskStats{}
	}
	total := st.Blocks * uint64(st.Bsize)
	free := st.Bavail * uint64(st.Bsize)
	used := uint64(0)
	if total > free {
		used = total - free
	}
	var file syscall.Stat_t
	id := ""
	if syscall.Stat(path, &file) == nil {
		id = fmt.Sprintf("local:%d", file.Dev)
	}
	return DiskStats{ID: id, Total: total, Used: used, Free: free}
}
