package api

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
)

type shareLimits struct {
	Label, Note        string
	Rate, Budget, Used int64
	Review             bool
}

func (s *Server) limits(id int64) (shareLimits, error) {
	var v shareLimits
	e := s.DB.Reader().QueryRow("SELECT label,note,rate,budget,used,review FROM share_limits WHERE share_id=?", id).Scan(&v.Label, &v.Note, &v.Rate, &v.Budget, &v.Used, &v.Review)
	if errors.Is(e, sql.ErrNoRows) {
		e = nil
	}
	return v, e
}

type budgetWriter struct {
	http.ResponseWriter
	s      *Server
	id     int64
	policy shareLimits
	start  time.Time
	ctx    context.Context
	sent   int64
}

func (w *budgetWriter) Write(b []byte) (int, error) {
	if w.policy.Rate > 0 {
		wait := time.Until(w.start.Add(time.Duration(float64(w.sent) * float64(time.Second) / float64(w.policy.Rate))))
		if wait > 0 {
			select {
			case <-w.ctx.Done():
				return 0, w.ctx.Err()
			case <-time.After(wait):
			}
		}
	}
	if w.policy.Budget > 0 {
		res, e := w.s.DB.SQL.ExecContext(w.ctx, "UPDATE share_limits SET used=used+? WHERE share_id=? AND (budget=0 OR used+?<=budget)", len(b), w.id, len(b))
		if e != nil {
			return 0, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return 0, errors.New("流量已用完")
		}
	}
	n, e := w.ResponseWriter.Write(b)
	w.sent += int64(n)
	if n < len(b) && w.policy.Budget > 0 {
		_, _ = w.s.DB.SQL.Exec("UPDATE share_limits SET used=max(0,used-?) WHERE share_id=?", len(b)-n, w.id)
	}
	return n, e
}
func (s *Server) publicBatch(w http.ResponseWriter, r *http.Request) {
	sh, m, code, _ := s.loadActiveShare(chi.URLParam(r, "token"))
	if code != 0 || !sh.IsDir || sh.Collect || !sh.AllowDownload || m.Kind != store.MountKindLocal || !s.isShareUnlocked(r, sh) {
		http.NotFound(w, r)
		return
	}
	lim, e := s.limits(sh.ID)
	if e != nil || lim.Budget > 0 {
		writeError(w, 403, "限额分享请逐个下载")
		return
	}
	names := r.URL.Query()["file"]
	if len(names) == 0 || len(names) > 50 {
		writeError(w, 400, "请选择 1–50 个文件")
		return
	}
	select {
	case s.zipSem <- struct{}{}:
		defer func() { <-s.zipSem }()
	default:
		writeError(w, 429, "打包繁忙")
		return
	}
	root, e := os.OpenRoot(m.Path)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	var files []*os.File
	seen := map[string]bool{}
	for _, n := range names {
		rel := s.shareTargetRel(sh, n)
		if !fs.ValidPath(n) || n == "." || strings.ContainsAny(n, "\\:\r\n") || seen[strings.ToLower(path.Base(n))] || isTrashRelPath(rel) || !auth.CanRead(sh.access.Level(m, rel)) {
			http.NotFound(w, r)
			return
		}
		seen[strings.ToLower(path.Base(n))] = true
		if _, _, e = fsops.SafeJoin(m.Path, rel); e != nil {
			http.NotFound(w, r)
			return
		}
		st, e := root.Lstat(rel)
		if e != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		f, e := root.Open(rel)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		current, e := f.Stat()
		if e != nil || !os.SameFile(st, current) {
			http.NotFound(w, r)
			return
		}
		files = append(files, f)
	}
	if !s.reserveDownload(sh.ID) {
		writeError(w, 429, "已达下载上限")
		return
	}
	s.shareEvent(r, sh.ID, fmt.Sprintf("打包下载 %d 个文件", len(files)))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=files.zip")
	w.Header().Set("Cache-Control", "no-store")
	z := zip.NewWriter(&budgetWriter{w, s, sh.ID, lim, time.Now(), r.Context(), 0})
	for i, f := range files {
		dst, e := z.CreateHeader(&zip.FileHeader{Name: path.Base(names[i]), Method: zip.Store})
		if e != nil {
			panic(http.ErrAbortHandler)
		}
		if _, e = io.Copy(dst, f); e != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if z.Close() != nil {
		panic(http.ErrAbortHandler)
	}
}
func (s *Server) inbox(id int64) string {
	return filepath.Join(s.Cfg.ConfigDir, "incoming", fmt.Sprint(id))
}
func (s *Server) reviewUpload(r *http.Request, sh *store.Share, name, decision string) error {
	if !sh.Collect || !fs.ValidPath(name) || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, ".") || s.Cfg.ConfigDir == "" {
		return errors.New("请检查收件箱")
	}
	src := filepath.Join(s.inbox(sh.ID), name)
	if d, e := os.Lstat(src); e != nil || !d.Mode().IsRegular() {
		return errors.New("文件不存在")
	}
	switch decision {
	case "accept":
		m, _, _, status, _ := s.resolveMountAccess(r, sh.MountID, sh.RelPath, true)
		if status != 0 || m.Kind != store.MountKindLocal || m.ReadOnly {
			return errors.New("目录不可写")
		}
		dest, _, e := fsops.SafeJoin(m.Path, path.Join(sh.RelPath, name))
		if e != nil {
			return e
		}
		if e = fsops.CopyPath(r.Context(), src, dest, 0, nil); e != nil {
			return e
		}
	case "reject":
	default:
		return errors.New("无效操作")
	}
	return os.Remove(src)
}
