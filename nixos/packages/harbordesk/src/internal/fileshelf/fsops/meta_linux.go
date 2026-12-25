//go:build linux

package fsops

import (
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var (
	passwdCache = &idMapCache{path: "/etc/passwd"}
	groupCache  = &idMapCache{path: "/etc/group"}
)

func collectFileMeta(fullPath string, info os.FileInfo) FileMeta {
	var meta FileMeta

	var stx unix.Statx_t
	err := unix.Statx(
		unix.AT_FDCWD,
		fullPath,
		unix.AT_SYMLINK_NOFOLLOW,
		unix.STATX_BTIME|unix.STATX_ATIME|unix.STATX_UID|unix.STATX_GID,
		&stx,
	)
	if err == nil {
		if stx.Mask&unix.STATX_BTIME != 0 && (stx.Btime.Sec > 0 || stx.Btime.Nsec > 0) {
			t := time.Unix(stx.Btime.Sec, int64(stx.Btime.Nsec))
			meta.CreatedAt = &t
		}
		if stx.Mask&unix.STATX_ATIME != 0 && (stx.Atime.Sec > 0 || stx.Atime.Nsec > 0) {
			t := time.Unix(stx.Atime.Sec, int64(stx.Atime.Nsec))
			meta.AccessAt = &t
		}
		if stx.Mask&unix.STATX_UID != 0 {
			meta.Owner = passwdCache.lookup(stx.Uid)
		}
		if stx.Mask&unix.STATX_GID != 0 {
			meta.Group = groupCache.lookup(stx.Gid)
		}
		return meta
	}

	// Fallback for older kernels/filesystems without statx support.
	if info != nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
			if st.Atim.Sec > 0 || st.Atim.Nsec > 0 {
				t := time.Unix(int64(st.Atim.Sec), int64(st.Atim.Nsec))
				meta.AccessAt = &t
			}
			meta.Owner = passwdCache.lookup(st.Uid)
			meta.Group = groupCache.lookup(st.Gid)
		}
	}
	return meta
}
