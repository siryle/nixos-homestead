package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
	"harbordesk/internal/syshelper"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type recycleItem struct {
	Root    string    `json:"root"`
	Path    string    `json:"path"`
	ID      string    `json:"id"`
	Size    int64     `json:"size"`
	Deleted time.Time `json:"deleted"`
	Days    *int      `json:"days,omitempty"`
}

func recycled(root, p string, i os.FileInfo) recycleItem {
	st := i.Sys().(*syscall.Stat_t)
	dt := time.Unix(st.Ctim.Sec, st.Ctim.Nsec)
	return recycleItem{root, p, fmt.Sprintf("%d-%d-%d", st.Dev, st.Ino, dt.UnixNano()), i.Size(), dt, nil}
}

var copyPrefix = regexp.MustCompile("^Copy #[0-9]+ of ")

func safeDir(root *os.Root, p string, create bool) error {
	if p == "." {
		return nil
	}
	if !filepath.IsLocal(p) || filepath.Clean(p) != p {
		return errors.New("路径无效")
	}
	dir := "."
	for _, part := range strings.Split(p, "/") {
		dir = filepath.Join(dir, part)
		info, e := root.Lstat(dir)
		if create && os.IsNotExist(e) {
			if e = root.Mkdir(dir, 0770); e != nil {
				return e
			}
			continue
		}
		if e != nil {
			return e
		}
		if !info.IsDir() {
			return errors.New("目录不可用")
		}
	}
	return nil
}
func mutateRecycle(root *os.Root, bin string, it recycleItem, action, dir string) error {
	if !filepath.IsLocal(it.Path) || filepath.Clean(it.Path) != it.Path {
		return errors.New("无效路径")
	}
	src := filepath.Join(bin, it.Path)
	if err := safeDir(root, filepath.Dir(src), false); err != nil {
		return err
	}
	info, e := root.Lstat(src)
	if e != nil || !info.Mode().IsRegular() || recycled(it.Root, it.Path, info).ID != it.ID {
		return errors.New("文件已变化，请刷新")
	}
	if action == "purge" {
		return root.Remove(src)
	}
	if action != "restore" {
		return errors.New("未知操作")
	}
	if dir == "" {
		dir = filepath.Dir(it.Path)
	} else {
		dir = filepath.Clean(strings.TrimLeft(dir, "/"))
		if dir == "" {
			dir = "."
		}
	}
	if strings.Contains("/"+dir+"/", "/"+bin+"/") || strings.Contains("/"+dir+"/", "/.fileshelf_trash/") {
		return errors.New("不能恢复到回收站")
	}
	if err := safeDir(root, dir, true); err != nil {
		return err
	}
	name := copyPrefix.ReplaceAllString(filepath.Base(src), "")
	if name == "" || name == "." || name == ".." {
		return errors.New("文件名无效")
	}
	// Never overwrite a concurrent writer, including on FAT and exFAT.
	for n := 0; n < 1000; n++ {
		dest := filepath.Join(dir, name)
		if n > 0 {
			dest += fmt.Sprintf(".restored-%d", n)
		}
		if err := fsops.PublishExclusive(root, src, dest); err != nil {
			if os.IsExist(err) {
				continue
			}
			return err
		}
		return nil
	}
	return errors.New("同名文件过多")
}
func (s *Server) recycle(w http.ResponseWriter, r *http.Request) (any, error) {
	items := []recycleItem{}
	bin := os.Getenv("HD_RECYCLE_DIR")
	if bin == "" {
		return items, nil
	}
	if !filepath.IsLocal(bin) || filepath.Base(bin) != bin || bin == "." {
		return nil, errors.New("无效回收站目录")
	}
	var status syshelper.SMBStatus
	if e := s.hostMgr().helper.Call(r.Context(), "smb.status", s.hostActor(r), nil, &status); e != nil {
		return nil, e
	}
	return recycleShares(w, r, bin, status.Config.Shares)
}

func recycleShares(w http.ResponseWriter, r *http.Request, bin string, shares []syshelper.SMBShare) (any, error) {
	items := []recycleItem{}
	var fixed []string
	_ = json.Unmarshal([]byte(os.Getenv("HD_SHARE_PATHS")), &fixed)
	days, _ := strconv.Atoi(os.Getenv("HD_RECYCLE_DAYS"))
	var req struct {
		Items       []recycleItem
		Item        recycleItem
		Action, Dir string
	}
	if r.Method == "POST" {
		if e := nasBody(w, r, &req); e != nil {
			return nil, e
		}
	}
	if r.Method == "POST" && req.Action == "purge" && len(req.Items) > 0 {
		allowed := map[string]bool{}
		for _, sh := range shares {
			base := filepath.Clean(sh.Path)
			if mp := syshelper.MediaRoot(base); mp == "" || store.MediaMounted(mp) {
				allowed[base] = true
			}
		}
		roots := map[string]*os.Root{}
		defer func() {
			for _, rt := range roots {
				_ = rt.Close()
			}
		}()
		for n, it := range req.Items {
			if r.Context().Err() != nil {
				return nil, r.Context().Err()
			}
			if !allowed[it.Root] || !filepath.IsAbs(it.Root) || it.Root == "/" {
				return nil, errors.New("原共享已变化")
			}
			root := roots[it.Root]
			if root == nil {
				real, e := filepath.EvalSymlinks(it.Root)
				if e != nil || real != it.Root {
					return nil, errors.New("原共享不可用")
				}
				root, e = os.OpenRoot(real)
				if e != nil {
					return nil, e
				}
				roots[real] = root
			}
			if e := mutateRecycle(root, bin, it, "purge", ""); e != nil {
				return map[string]any{"completed": n, "failure": e.Error()}, nil
			}
		}
		return map[string]int{"completed": len(req.Items)}, nil
	}
	processShare := func(base string) (handled bool, err error) {
		real, e := filepath.EvalSymlinks(base)
		if e != nil || real != base {
			return false, nil
		}
		root, e := os.OpenRoot(base)
		if e != nil {
			if r.Method == "GET" {
				log.Printf("无法打开共享回收站 %s: %v", base, e)
				return false, nil
			}
			return true, e
		}
		defer root.Close()
		if r.Method == "POST" {
			return true, mutateRecycle(root, bin, req.Item, req.Action, req.Dir)
		}
		info, e := root.Lstat(bin)
		if os.IsNotExist(e) {
			return false, nil
		}
		if e != nil {
			log.Printf("无法读取共享回收站 %s: %v", base, e)
			return false, nil
		}
		if !info.IsDir() {
			return false, nil
		}
		auto := false
		for _, p := range fixed {
			if p == base {
				auto = true
			}
		}
		e = fs.WalkDir(root.FS(), bin, func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if r.Context().Err() != nil {
				return r.Context().Err()
			}
			if !d.Type().IsRegular() {
				return nil
			}
			i, e := d.Info()
			if e != nil {
				return e
			}
			it := recycled(base, strings.TrimPrefix(p, bin+"/"), i)
			if auto {
				left := max(0, days-int(time.Since(it.Deleted).Hours()/24))
				it.Days = &left
			}
			items = append(items, it)
			return nil
		})
		if e != nil {
			if r.Context().Err() != nil {
				return true, r.Context().Err()
			}
			log.Printf("共享回收站扫描中断 %s: %v", base, e)
		}
		return false, nil
	}
	seen := map[string]bool{}
	for _, sh := range shares {
		base := filepath.Clean(sh.Path)
		if !filepath.IsAbs(base) || base == "/" || seen[base] {
			continue
		}
		seen[base] = true
		if mp := syshelper.MediaRoot(base); mp != "" && !store.MediaMounted(mp) {
			if r.Method == "GET" {
				log.Printf("共享所在磁盘已离线，跳过回收站 %s", base)
			}
			if r.Method == "POST" && req.Item.Root == base {
				return nil, errors.New("共享所在磁盘已离线")
			}
			continue
		}
		if r.Method == "POST" && req.Item.Root != base {
			continue
		}
		if handled, e := processShare(base); handled {
			if e != nil {
				return nil, e
			}
			return true, nil
		}
	}
	if r.Method == "POST" {
		return nil, errors.New("未找到原共享")
	}
	return items, nil
}
