package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/unix"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type activityCount struct{ Writes, Deletes, Renames, Extensions int }

func (a activityCount) abnormal() bool {
	return a.Writes >= 300 || a.Deletes >= 80 || a.Renames >= 120 || a.Extensions >= 40
}
func (s *Server) watchActivity(ctx context.Context) {
	for ctx.Err() == nil {
		s.activityWindow(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}
func (s *Server) activityWindow(ctx context.Context) {
	fd, e := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if e != nil {
		return
	}
	defer unix.Close(fd)
	dirs := map[int]string{}
	mounts, _ := s.fsDB.ListMounts()
	var shares []string
	_ = json.Unmarshal([]byte(os.Getenv("HD_SHARE_PATHS")), &shares)
	asleep := s.sleepingMounts(ctx)
	var add func(string)
	add = func(root string) {
		if len(dirs) >= 4096 {
			return
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
			if ctx.Err() != nil || len(dirs) >= 4096 {
				return fs.SkipAll
			}
			if e != nil || !d.IsDir() {
				return nil
			}
			if s.fsServer.Indexer.SkipLocal(p) {
				return fs.SkipDir
			}
			wd, e := unix.InotifyAddWatch(fd, p, unix.IN_ONLYDIR|unix.IN_DONT_FOLLOW|unix.IN_CLOSE_WRITE|unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO)
			if e != nil {
				return fs.SkipDir
			}
			dirs[wd] = p
			return nil
		})
	}
	for _, m := range mounts {
		if m.Kind == "local" && !slices.ContainsFunc(asleep, func(d string) bool { return pathUnder(m.Path, d) }) {
			add(m.Path)
		}
	}
	if len(dirs) >= 4096 && s.pref("limited") == "" {
		s.event("监测范围", "已达到 4096 个目录上限，部分目录未监测")
		_ = s.setPref("limited", "1")
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	buf := make([]byte, 64<<10)
	counts := map[string]*activityCount{}
	moves := map[uint32]string{}
	for second := 1; second <= 600; second++ {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		for batch := 0; batch < 32; batch++ {
			n, e := unix.Read(fd, buf)
			if e != nil || n == 0 {
				break
			}
			for i := 0; i+16 <= n; {
				b := buf[i:]
				wd := int(binary.NativeEndian.Uint32(b))
				mask := binary.NativeEndian.Uint32(b[4:])
				cookie := binary.NativeEndian.Uint32(b[8:])
				l := int(binary.NativeEndian.Uint32(b[12:]))
				i += 16 + l
				if i > n {
					break
				}
				if mask&unix.IN_Q_OVERFLOW != 0 {
					s.event("监测范围", "文件事件队列溢出，需核对近期写入")
					continue
				}
				dir := dirs[wd]
				if dir == "" {
					continue
				}
				name := strings.TrimRight(string(b[16:16+l]), "\x00")
				if mask&unix.IN_ISDIR != 0 {
					if mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
						add(filepath.Join(dir, name))
					}
					continue
				}
				scope := dir
				for _, m := range mounts {
					if pathUnder(dir, m.Path) {
						scope = m.Path
						break
					}
				}
				for _, share := range shares {
					if pathUnder(dir, share) {
						scope = "SMB 共享路径 " + share
						break
					}
				}
				if counts[scope] == nil {
					counts[scope] = &activityCount{}
				}
				a := counts[scope]
				switch {
				case mask&unix.IN_CLOSE_WRITE != 0:
					a.Writes++
				case mask&unix.IN_DELETE != 0:
					a.Deletes++
				case mask&unix.IN_MOVED_FROM != 0:
					if len(moves) < 8192 {
						moves[cookie] = filepath.Ext(name)
					}
					a.Renames++
				case mask&unix.IN_MOVED_TO != 0:
					if old, ok := moves[cookie]; ok && old != filepath.Ext(name) {
						a.Extensions++
					}
					delete(moves, cookie)
				}
			}
		}
		if second%60 == 0 {
			for dir, a := range counts {
				if a.abnormal() {
					detail := fmt.Sprintf("%s · 每分钟写入 %d、删除 %d、移出或改名 %d、扩展名改变 %d", dir, a.Writes, a.Deletes, a.Renames, a.Extensions)
					s.event("异常活动", detail)
					s.trigger(ctx, "activity", detail, nil)
					s.handleEngineAlert("backup", "warning", "activity-"+dir, "文件异常活动", detail)
				}
			}
			clear(counts)
			clear(moves)
		}
	}
}
