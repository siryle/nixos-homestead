package server

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/nwaples/rardecode/v2"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func (s *Server) localRoot(id int64, write bool) (*store.Mount, error) {
	m, e := s.fsDB.GetMountByID(id)
	if e != nil || m == nil || m.Kind != "local" || write && m.ReadOnly {
		return nil, errors.New("请选择有相应权限的本地挂载")
	}
	if write {
		if _, e := probeBackupVolume(context.Background(), m.Path); e != nil {
			return nil, e
		}
	}
	return m, nil
}
func (s *Server) filePath(m *store.Mount, rel string) (string, error) {
	if rel != "" && (!fs.ValidPath(rel) || rel == "." || strings.ContainsAny(rel, "\\\x00\r\n")) {
		return "", errors.New("文件路径无效")
	}
	full, clean, e := fsops.SafeJoin(m.Path, rel)
	if e != nil || clean != rel || pathUnder(full, s.cfg.DataDir) || rel != "" && pathUnder(s.cfg.DataDir, full) {
		return "", errors.New("禁止访问此目录")
	}
	return full, nil
}
func fileDigest(ctx context.Context, f string) (string, error) {
	in, e := os.Open(f)
	if e != nil {
		return "", e
	}
	defer in.Close()
	h := sha256.New()
	for ctx.Err() == nil {
		_, e = io.CopyN(h, in, 4<<20)
		if e == io.EOF {
			return fmt.Sprintf("%x", h.Sum(nil)), nil
		}
		if e != nil {
			return "", e
		}
	}
	return "", ctx.Err()
}
func plainFile(f string) bool { info, e := os.Lstat(f); return e == nil && info.Mode().IsRegular() }
func uniqueRename(root *os.Root, old, next string) error {
	if e := root.Link(old, next); e != nil {
		return e
	}
	if e := root.Remove(old); e != nil {
		_ = root.Remove(next)
		return e
	}
	return nil
}
func (s *Server) personalFiles(ctx context.Context, w http.ResponseWriter, p personalInput) (any, error) {
	write := slices.Contains([]string{"rename", "pack", "classify", "unpack", "extractSelected"}, p.Action)
	m, e := s.localRoot(p.Mount, write)
	if e != nil {
		return nil, e
	}
	full, e := s.filePath(m, p.Path)
	if e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(m.Path)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	switch p.Action {
	case "digest":
		if !plainFile(full) {
			return nil, errors.New("请选择普通文件")
		}
		return fileDigest(ctx, full)
	case "folderSummary":
		db := s.fsServer.Indexer.SearchDB()
		if db == nil {
			return nil, errors.New("文件索引未就绪")
		}
		prefix := p.Path
		if prefix != "" {
			prefix += "/"
		}
		var total, count int64
		if e := db.Reader().QueryRowContext(ctx, "SELECT coalesce(sum(size),0),count(*) FROM file_entries WHERE mount_id=? AND is_dir=0 AND substr(rel_path,1,length(?))=?", m.ID, prefix, prefix).Scan(&total, &count); e != nil {
			return nil, e
		}
		var cover string
		_ = db.Reader().QueryRowContext(ctx, "SELECT name FROM file_entries WHERE mount_id=? AND is_dir=0 AND rel_path=?||name AND lower(ext) IN ('jpg','png','jpeg','webp','.jpg','.jpeg','.png','.webp') ORDER BY lower(name) NOT IN ('cover.jpg','folder.jpg'),name LIMIT 1", m.ID, prefix).Scan(&cover)
		return map[string]any{"bytes": total, "count": count, "cover": cover}, nil
	case "extractSelected":
		if !plainFile(full) || len(p.Paths) == 0 || len(p.Paths) > 50 || strings.ContainsAny(p.Password, "\r\n\x00") {
			return nil, errors.New("请选择 1 至 50 个普通文件")
		}
		for _, name := range p.Paths {
			if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00\r\n") {
				return nil, errors.New("成员路径无效")
			}
		}
		base := path.Join(path.Dir(p.Path), "提取-"+newDataBackupID())
		if e := root.Mkdir(base, 0700); e != nil {
			return nil, e
		}
		complete := false
		defer func() {
			if !complete {
				_ = root.RemoveAll(base)
			}
		}()
		var remaining int64 = 512 << 20
		for _, name := range p.Paths {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			dest := path.Join(base, name)
			if e := root.MkdirAll(path.Dir(dest), 0700); e != nil {
				return nil, e
			}
			file, e := root.OpenFile(dest, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
			if e != nil {
				return nil, e
			}
			err := readMember(ctx, full, name, p.Password, file, remaining)
			st, statErr := file.Stat()
			if errors.Join(err, statErr, file.Close()) != nil {
				return nil, errors.New("提取失败，请检查口令、成员及 512 MiB 总量限制")
			}
			remaining -= st.Size()
		}
		complete = true
		return base, nil
	case "size":
		var n int64
		e := filepath.WalkDir(full, func(f string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() && pathUnder(f, s.cfg.DataDir) {
				return fs.SkipDir
			}
			if d.Type().IsRegular() {
				info, e := d.Info()
				if e != nil {
					return e
				}
				n += info.Size()
			}
			return nil
		})
		return n, e
	case "diff", "sync":
		dest, e := s.localRoot(p.Destination, p.Action == "sync")
		if e != nil {
			return nil, e
		}
		other, e := s.filePath(dest, p.Target)
		if e != nil {
			return nil, e
		}
		if pathUnder(full, other) || pathUnder(other, full) {
			return nil, errors.New("比较目录不能重叠")
		}
		a, e := os.ReadDir(full)
		if e != nil {
			return nil, e
		}
		b, e := os.ReadDir(other)
		if e != nil {
			return nil, e
		}
		result := map[string]string{}
		for _, v := range b {
			if v.Type().IsRegular() {
				result[v.Name()] = "仅右侧"
			}
		}
		for _, v := range a {
			if !v.Type().IsRegular() {
				continue
			}
			n := v.Name()
			src := filepath.Join(full, n)
			dst := filepath.Join(other, n)
			if _, e = os.Lstat(dst); errors.Is(e, os.ErrNotExist) {
				result[n] = "仅左侧"
				if p.Action == "sync" && slices.Contains(p.Paths, n) {
					if e = fsops.CopyPath(ctx, src, dst, 0, nil); e != nil {
						return nil, e
					}
					result[n] = "已复制"
				}
			} else if plainFile(dst) {
				x, e := fileDigest(ctx, src)
				if e != nil {
					return nil, e
				}
				y, e := fileDigest(ctx, dst)
				if e != nil {
					return nil, e
				}
				if x == y {
					delete(result, n)
				} else {
					result[n] = "内容不同"
				}
			} else {
				result[n] = "目标冲突"
			}
		}
		return result, nil
	case "classify":
		if len(p.Paths) > 0 || len(p.Names) > 0 || p.Path != "Downloads" {
			return nil, errors.New("只允许整理 Downloads")
		}
		entries, e := os.ReadDir(full)
		if e != nil {
			return nil, e
		}
		for _, v := range entries {
			if !v.Type().IsRegular() || strings.HasPrefix(v.Name(), ".") {
				continue
			}
			info, e := v.Info()
			if e != nil || time.Since(info.ModTime()) < 15*time.Minute {
				continue
			}
			var dir string
			switch strings.ToLower(path.Ext(v.Name())) {
			case ".pdf", ".txt", ".docx", ".xlsx", ".pptx":
				dir = "文档"
			case ".jpg", ".png", ".webp":
				dir = "图片"
			case ".mp4", ".mkv":
				dir = "视频"
			case ".rar", ".zip", ".7z":
				dir = "压缩包"
			default:
				continue
			}
			p.Paths = append(p.Paths, path.Join(p.Path, v.Name()))
			p.Names = append(p.Names, path.Join(p.Path, dir, v.Name()))
		}
		if len(p.Paths) == 0 {
			return 0, nil
		}
		return s.moveFiles(ctx, m, p.Paths, p.Names, false)
	case "rename":
		for i, old := range p.Paths {
			if i >= len(p.Names) || path.Dir(old) != path.Dir(p.Names[i]) {
				return nil, errors.New("请在同目录改名")
			}
		}
		return s.moveFiles(ctx, m, p.Paths, p.Names, false)
	case "pack":
		if len(p.Paths) == 0 || len(p.Paths) > 500 || !slices.Contains([]string{".7z", ".zip"}, path.Ext(full)) {
			return nil, errors.New("请指定 ZIP 或 7z 文件名")
		}
		for _, rel := range p.Paths {
			f, e := s.filePath(m, rel)
			if e != nil || rel == "" || pathUnder(full, f) || pathUnder(s.cfg.DataDir, f) {
				return nil, errors.New("压缩目标不能位于源内")
			}
		}
		tmp, e := os.MkdirTemp(filepath.Dir(full), ".hd-archive-")
		if e != nil {
			return nil, e
		}
		defer os.Remove(tmp)
		out := filepath.Join(tmp, "data"+path.Ext(full))
		defer os.Remove(out)
		if path.Ext(full) == ".zip" {
			f, e := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return nil, e
			}
			e = fsops.StreamZip(f, m.Path, p.Paths)
			ce := f.Close()
			if e != nil {
				return nil, e
			}
			if ce != nil {
				return nil, ce
			}
		} else {
			args := []string{"a", "-t7z", "-mmt=1", "-snl", "-spd", out, "--"}
			for _, r := range p.Paths {
				args = append(args, "./"+r)
			}
			cmd := exec.CommandContext(ctx, "7zz", args...)
			cmd.Dir = m.Path
			if e := cmd.Run(); e != nil {
				return nil, errors.New("7z 压缩失败")
			}
		}
		return p.Path, os.Link(out, full)
	case "member", "unpack":
		if !plainFile(full) || !fs.ValidPath(p.Name) || strings.ContainsAny(p.Name, "\\\x00\r\n") || strings.ContainsAny(p.Password, "\r\n\x00") {
			return nil, errors.New("成员路径或口令无效")
		}
		if p.Action == "unpack" {
			dst, e := s.filePath(m, path.Join(path.Dir(p.Path), path.Base(p.Name)))
			if e != nil {
				return nil, e
			}
			f, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return nil, e
			}
			e = readMember(ctx, full, p.Name, p.Password, f, 512<<20)
			ce := f.Close()
			if e != nil || ce != nil {
				_ = os.Remove(dst)
				return nil, errors.New("解压失败，请检查口令及 512 MiB 限制")
			}
			return path.Base(dst), nil
		}
		var b strings.Builder
		if e = readMember(ctx, full, p.Name, p.Password, &b, 2<<20); e != nil {
			return nil, errors.New("预览失败，请检查口令及 2 MiB 限制")
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, b.String())
		return nil, nil
	}
	return nil, errors.New("未知操作")
}
func readMember(ctx context.Context, full, name, pw string, w io.Writer, maxSize int64) error {
	copyOne := func(src io.Reader) error {
		n, e := io.Copy(w, io.LimitReader(src, maxSize+1))
		if n > maxSize {
			return errors.New("成员过大")
		}
		return e
	}
	switch strings.ToLower(path.Ext(full)) {
	case ".rar":
		f, e := os.Open(full)
		if e != nil {
			return e
		}
		defer f.Close()
		rr, e := rardecode.NewReader(f, rardecode.Password(pw), rardecode.MaxDictionarySize(64<<20))
		if e != nil {
			return e
		}
		var skipped int64
		for ctx.Err() == nil && skipped <= 512<<20 {
			h, e := rr.Next()
			if e != nil || h.UnPackedSize < 0 {
				break
			}
			if h.Name == name && h.LinkType == rardecode.LinkTypeNone && h.Mode().IsRegular() {
				return copyOne(rr)
			}
			skipped += h.UnPackedSize
		}
	case ".zip", ".7z":
		if strings.EqualFold(path.Ext(full), ".zip") && pw == "" {
			z, e := zip.OpenReader(full)
			if e != nil {
				return e
			}
			defer z.Close()
			for _, v := range z.File {
				if v.Name == name && v.Mode().IsRegular() {
					r, e := v.Open()
					if e != nil {
						return e
					}
					defer r.Close()
					return copyOne(r)
				}
			}
			return os.ErrNotExist
		}
		if strings.HasPrefix(name, "@") {
			return os.ErrInvalid
		}
		cmd := exec.CommandContext(ctx, "7zz", "x", "-so", "-spd", "-mmt=1", "--", full, name)
		cmd.Stdin = strings.NewReader(pw + "\n")
		pipe, e := cmd.StdoutPipe()
		if e != nil {
			return e
		}
		if e = cmd.Start(); e != nil {
			return e
		}
		out := &io.LimitedReader{R: pipe, N: maxSize + 1}
		n, copyErr := io.Copy(w, out)
		if copyErr != nil {
			e = copyErr
		} else if n == 0 || n > maxSize {
			e = errors.New("未找到非空成员或成员过大")
		}
		pipe.Close()
		we := cmd.Wait()
		if e != nil {
			return e
		}
		return we
	}
	return os.ErrNotExist
}
