package api

import (
	"crypto/rand"
	"fmt"
	"github.com/go-chi/chi/v5"
	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
	"harbordesk/internal/httpx"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
)

func (s *Server) reserveDownload(id int64) bool {
	res, e := s.DB.SQL.Exec("UPDATE shares SET downloads=downloads+1 WHERE id=? AND paused=0 AND collect=0 AND (max_downloads=0 OR downloads<max_downloads)", id)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}
func (s *Server) shareEvent(r *http.Request, id int64, action string) {
	ip := httpx.ClientIP(r)
	if ip == "" {
		ip, _, _ = net.SplitHostPort(r.RemoteAddr)
		if ip == "" {
			ip = r.RemoteAddr
		}
	}
	_, _ = s.DB.SQL.Exec("INSERT INTO share_events(share_id,ip,action) VALUES(?,?,?)", id, ip, action)
	_, _ = s.DB.SQL.Exec("DELETE FROM share_events WHERE share_id=? AND id < (SELECT id FROM share_events WHERE share_id=? ORDER BY id DESC LIMIT 1 OFFSET 99)", id, id)
}
func (s *Server) shareControls(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	sh, e := s.DB.GetShareByID(id)
	u := currentUser(r)
	if e != nil || sh == nil || u.Role != "admin" && u.ID != sh.UserID {
		http.NotFound(w, r)
		return
	}
	if r.Method == "POST" {
		var req struct{ Paused *bool }
		if readJSON(w, r, &req) != nil || req.Paused == nil {
			writeError(w, 400, "缺少暂停状态")
			return
		}
		if _, e = s.DB.SQL.Exec("UPDATE shares SET paused=? WHERE id=?", *req.Paused, id); e != nil {
			writeError(w, 500, "设置失败")
			return
		}
		writeJSON(w, 200, true)
		return
	}
	rows, e := s.DB.Reader().Query("SELECT datetime(at,'localtime'),ip,action FROM share_events WHERE share_id=? ORDER BY id DESC LIMIT 100", id)
	if e != nil {
		writeError(w, 500, "读取失败")
		return
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var t, ip, a string
		if rows.Scan(&t, &ip, &a) != nil {
			writeError(w, 500, "读取失败")
			return
		}
		out = append(out, map[string]string{"at": t, "ip": ip, "action": a})
	}
	if rows.Err() != nil {
		writeError(w, 500, "读取失败")
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) collectUpload(w http.ResponseWriter, r *http.Request) {
	sh, m, code, _ := s.loadActiveShare(chi.URLParam(r, "token"))
	if code != 0 || !sh.Collect || !sh.IsDir || !sh.HasPassword || !s.isShareUnlocked(r, sh) || m.Kind != store.MountKindLocal || m.ReadOnly {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" || len(name) > 180 || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\:\x00\r\n") || r.ContentLength <= 0 || r.ContentLength > 512<<20 || r.Header.Get("X-HarborDesk-Upload") != "1" {
		writeError(w, 400, "文件名无效或超出 512 MiB 限制")
		return
	}
	// Random prefix prevents collisions and makes uploaded names unguessable.
	name = rand.Text() + "-" + name
	rel := path.Join(sh.RelPath, name)
	if !auth.CanWrite(sh.access.Level(m, rel)) {
		http.NotFound(w, r)
		return
	}
	full, _, e := fsops.SafeJoin(m.Path, sh.RelPath)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	const collectReserveBytes uint64 = 256 << 20
	if ds := fsops.StatDisk(full); ds.Total > 0 {
		need := collectReserveBytes
		if r.ContentLength > 0 {
			need += uint64(r.ContentLength)
		}
		if ds.Free < need {
			writeError(w, http.StatusInsufficientStorage, "存储空间不足")
			return
		}
	}
	dir, e := os.OpenRoot(full)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer dir.Close()
	res, e := s.DB.SQL.Exec("UPDATE shares SET uploaded_bytes=uploaded_bytes+? WHERE id=? AND paused=0 AND uploaded_bytes+?<=?", r.ContentLength, sh.ID, r.ContentLength, 5<<30)
	if e != nil {
		writeError(w, 500, "无法分配额度")
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		writeError(w, 413, "收集额度已用完")
		return
	}
	done := false
	defer func() {
		if !done {
			_, _ = s.DB.SQL.Exec("UPDATE shares SET uploaded_bytes=uploaded_bytes-? WHERE id=?", r.ContentLength, sh.ID)
		}
	}()
	tmp := ".collect-" + rand.Text()
	f, e := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		writeError(w, 500, "无法创建文件")
		return
	}
	defer dir.Remove(tmp)
	copied, e := io.Copy(f, http.MaxBytesReader(w, r.Body, r.ContentLength))
	ce := f.Close()
	if e != nil || ce != nil || copied != r.ContentLength || fsops.PublishExclusive(dir, tmp, name) != nil {
		writeError(w, 400, "上传未完成")
		return
	}
	done = true
	s.shareEvent(r, sh.ID, fmt.Sprintf("收集 · %d 字节", copied))
	if info, e := dir.Stat(name); e == nil && s.Indexer != nil {
		s.Indexer.UpsertEntry(m.ID, rel, info)
	}
	writeJSON(w, 201, true)
}
