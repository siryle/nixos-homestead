package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"harbordesk/internal/fileshelf/store"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type candidate struct {
	MountID int64
	RelPath string
}
type verifiedFile struct {
	Path, Status string
	Group        int
}

func (s *Server) verifyCandidates(ctx context.Context, files []candidate) (any, error) {
	if len(files) < 2 || len(files) > 100 {
		return nil, errors.New("每次校验 2 至 100 个文件")
	}
	groups := map[string]int{}
	seen := map[[2]uint64]bool{}
	rows := []verifiedFile{}
	buf := make([]byte, 256*1024)
	for _, c := range files {
		m, e := s.fsDB.GetMountByID(c.MountID)
		if e != nil || m == nil || m.Kind != store.MountKindLocal || !filepath.IsLocal(c.RelPath) || filepath.Clean(c.RelPath) != c.RelPath {
			return nil, errors.New("请选择本地文件")
		}
		p := m.Path
		for _, part := range strings.Split(c.RelPath, "/") {
			p = filepath.Join(p, part)
			if s.fsServer.Indexer.SkipLocal(p) {
				return nil, errors.New("不能校验受保护目录")
			}
		}
		root, e := os.OpenRoot(m.Path)
		if e != nil {
			return nil, e
		}
		if e = safeDir(root, filepath.Dir(c.RelPath), false); e != nil {
			root.Close()
			return nil, e
		}
		i, e := root.Lstat(c.RelPath)
		if e != nil || !i.Mode().IsRegular() {
			root.Close()
			return nil, errors.New("文件已变化，请重新索引")
		}
		st := i.Sys().(*syscall.Stat_t)
		key := [2]uint64{uint64(st.Dev), st.Ino}
		entry := verifiedFile{Path: m.Name + "/" + c.RelPath}
		if seen[key] {
			root.Close()
			entry.Status = "硬链接 · 不重复计入"
			rows = append(rows, entry)
			continue
		}
		seen[key] = true
		f, e := root.OpenFile(c.RelPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		root.Close()
		if e != nil {
			return nil, e
		}
		actual, e := f.Stat()
		if e != nil || !os.SameFile(i, actual) {
			f.Close()
			return nil, errors.New("校验时文件发生变化")
		}
		hash := sha256.New()
		for {
			if ctx.Err() != nil {
				f.Close()
				return nil, ctx.Err()
			}
			n, err := f.Read(buf)
			hash.Write(buf[:n])
			if err == io.EOF {
				break
			}
			if err != nil {
				f.Close()
				return nil, err
			}
		}
		end, err := f.Stat()
		f.Close()
		if err != nil || end.Size() != i.Size() || !end.ModTime().Equal(i.ModTime()) {
			return nil, errors.New("校验期间文件被修改")
		}
		digest := fmt.Sprintf("%x", hash.Sum(nil))
		if groups[digest] == 0 {
			groups[digest] = len(groups) + 1
		}
		entry.Group = groups[digest]
		entry.Status = fmt.Sprintf("内容组 %d", entry.Group)
		if st.Nlink > 1 {
			entry.Status += " · 存在硬链接"
		}
		rows = append(rows, entry)
	}
	return rows, nil
}

type scanReport struct {
	Old, Empty                       []string
	Trash, Unique, Links, Used, Free int64
	Days                             *int64
	Changes                          map[string]int64
	Elapsed                          int64
}

func (s *Server) storageInsights(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.Method == "POST" {
		var files []candidate
		if err := nasBody(w, r, &files); err != nil {
			return nil, err
		}
		return s.verifyCandidates(r.Context(), files)
	}
	id, e := strconv.ParseInt(r.URL.Query().Get("mountId"), 10, 64)
	if e != nil {
		return nil, e
	}
	m, e := s.fsDB.GetMountByID(id)
	if e != nil || m == nil || m.Kind != store.MountKindLocal {
		return nil, errors.New("请先选择一个本地挂载卷")
	}
	var stat syscall.Statfs_t
	if e = syscall.Statfs(m.Path, &stat); e != nil {
		return nil, e
	}
	out := scanReport{Used: int64(stat.Blocks-stat.Bfree) * stat.Bsize, Free: int64(stat.Bavail) * stat.Bsize, Changes: map[string]int64{}}
	root, e := os.OpenRoot(m.Path)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	fsys := root.FS()
	dirs := map[string]int64{}
	seen := map[[2]uint64]bool{}
	bin := os.Getenv("HD_RECYCLE_DIR")
	cutoff := time.Now().AddDate(0, 0, -180).Unix()
	nonempty := map[string]bool{}
	e = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsPermission(err) || os.IsNotExist(err) {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			return err
		}
		if r.Context().Err() != nil {
			return r.Context().Err()
		}
		if p == "." {
			return nil
		}
		nonempty[filepath.Dir(p)] = true
		trash := strings.Contains("/"+p+"/", "/.fileshelf_trash/") || bin != "" && strings.Contains("/"+p+"/", "/"+bin+"/")
		if !trash && s.fsServer.Indexer.SkipLocal(filepath.Join(m.Path, p)) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if !trash {
				nonempty[p] = false
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		i, e := d.Info()
		if e != nil {
			if os.IsPermission(e) || os.IsNotExist(e) {
				return nil
			}
			return e
		}
		st := i.Sys().(*syscall.Stat_t)
		if st.Nlink > 1 {
			key := [2]uint64{uint64(st.Dev), st.Ino}
			if seen[key] {
				out.Links++
				return nil
			}
			seen[key] = true
		}
		if trash {
			out.Trash += i.Size()
			return nil
		}
		out.Unique += i.Size()
		first, _, ok := strings.Cut(p, "/")
		if !ok {
			first = "/"
		}
		dirs[first] += i.Size()
		if st.Atim.Sec < cutoff && st.Mtim.Sec < cutoff && len(out.Old) < 100 {
			out.Old = append(out.Old, p)
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	for p, used := range nonempty {
		if !used && len(out.Empty) < 100 {
			out.Empty = append(out.Empty, p)
		}
	}
	db := s.fsDB.SQL
	today := time.Now().Unix() / 86400
	var day, used int64
	var raw string
	if db.QueryRow("SELECT day,used,dirs FROM volume_samples WHERE mount=? AND day>=? AND day<? ORDER BY day LIMIT 1", id, today-30, today).Scan(&day, &used, &raw) == nil {
		out.Elapsed = today - day
		prev := map[string]int64{}
		if json.Unmarshal([]byte(raw), &prev) == nil {
			for p, n := range prev {
				out.Changes[p] = -n
			}
			for p, n := range dirs {
				out.Changes[p] += n
			}
		}
		if out.Elapsed >= 3 && out.Used > used {
			v := out.Free * out.Elapsed / (out.Used - used)
			out.Days = &v
		}
	}
	b, e := json.Marshal(dirs)
	if e != nil {
		return nil, e
	}
	if _, e = db.Exec("INSERT OR REPLACE INTO volume_samples VALUES(?,?,?,?)", id, today, out.Used, string(b)); e != nil {
		return nil, e
	}
	_, _ = db.Exec("DELETE FROM volume_samples WHERE day<?", today-30)
	return out, nil
}
