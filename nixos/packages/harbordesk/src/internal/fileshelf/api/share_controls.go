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
	"time"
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
	device := "其他设备"
	for _, ua := range []string{"iPhone", "iPad", "Android", "Windows", "Macintosh", "Linux"} {
		if strings.Contains(r.UserAgent(), ua) {
			device = ua
			break
		}
	}
	action += " · " + device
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
	if strings.HasSuffix(r.URL.Path, "/policy") {
		var starts int64
		var preview string
		if e := s.DB.Reader().QueryRow("SELECT coalesce(p.starts,0),coalesce(p.preview,'all') FROM shares s LEFT JOIN share_policy p ON s.id=p.share_id WHERE s.id=?", id).Scan(&starts, &preview); e != nil {
			writeError(w, 500, "读取失败")
			return
		}
		lim, e := s.limits(id)
		if e != nil {
			writeError(w, 500, "读取策略失败")
			return
		}
		var inbox []string
		if sh.Collect && s.Cfg.ConfigDir != "" {
			entries, _ := os.ReadDir(s.inbox(id))
			for _, d := range entries {
				if d.Type().IsRegular() && !strings.HasPrefix(d.Name(), ".") {
					inbox = append(inbox, d.Name())
				}
			}
		}
		writeJSON(w, 200, map[string]any{"starts": starts, "preview": preview, "limits": lim, "inbox": inbox})
		return
	}
	if r.Method == "POST" {
		var req struct {
			Limits         *shareLimits
			File, Decision string
			Paused         *bool
			Extend         int
			Starts         *int64
			Preview        string
			Once           bool
		}
		if readJSON(w, r, &req) != nil {
			writeError(w, 400, "设置无效")
			return
		}
		switch {
		case req.Decision != "":
			if e = s.reviewUpload(r, sh, req.File, req.Decision); e != nil {
				writeError(w, 409, e.Error())
				return
			}
			s.shareEvent(r, id, "投递审核 · "+req.Decision)
		case req.Extend == 7 && sh.ExpiresAt != nil:
			from := *sh.ExpiresAt
			if from.Before(time.Now()) {
				from = time.Now()
			}
			until := from.AddDate(0, 0, 7)
			_, e = s.DB.SQL.Exec("UPDATE shares SET expires_at=?,expiry_notified=0 WHERE id=?", until, id)
		case req.Starts != nil && *req.Starts >= 0 && (req.Preview == "all" || req.Preview == "image" || req.Preview == "media" || req.Preview == "none") && (!req.Once || !sh.Collect && sh.Downloads == 0) && !(req.Preview == "none" && !sh.AllowDownload):
			tx, err := s.DB.SQL.Begin()
			if err != nil {
				writeError(w, 500, "设置失败")
				return
			}
			defer tx.Rollback()
			_, e = tx.Exec("INSERT OR REPLACE INTO share_policy VALUES(?,?,?)", id, *req.Starts, req.Preview)
			if v := req.Limits; v != nil && e == nil {
				if len(v.Label) > 100 || len(v.Note) > 1000 || v.Rate < 0 || v.Rate > 1024<<20 || v.Budget < 0 || v.Budget > 1<<50 || v.Review && (!sh.Collect || s.Cfg.ConfigDir == "") {
					writeError(w, 400, "策略超出范围")
					return
				}
				_, e = tx.Exec("INSERT INTO share_limits(share_id,label,note,rate,budget,review) VALUES(?,?,?,?,?,?) ON CONFLICT(share_id) DO UPDATE SET label=excluded.label,note=excluded.note,rate=excluded.rate,budget=excluded.budget,review=excluded.review", id, v.Label, v.Note, v.Rate, v.Budget, v.Review)
			}
			if e == nil && req.Once {
				_, e = tx.Exec("UPDATE shares SET max_downloads=1 WHERE id=?", id)
			}
			if e == nil {
				e = tx.Commit()
			}
		case req.Paused != nil:
			_, e = s.DB.SQL.Exec("UPDATE shares SET paused=? WHERE id=?", *req.Paused, id)
		default:
			writeError(w, 400, "缺少暂停状态")
			return
		}
		if e != nil {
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
func (s *Server) previewAllowed(id int64, rel string) bool {
	var mode string
	if e := s.DB.Reader().QueryRow("SELECT coalesce((SELECT preview FROM share_policy WHERE share_id=?),'all')", id).Scan(&mode); e != nil {
		return false
	}
	if mode == "all" {
		return true
	}
	switch strings.ToLower(path.Ext(rel)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif":
		return mode == "image" || mode == "media"
	case ".mp4", ".webm", ".mp3", ".ogg", ".m4a":
		return mode == "media"
	}
	return false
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
	lim, e := s.limits(sh.ID)
	if e != nil {
		writeError(w, 500, "读取策略失败")
		return
	}
	if lim.Review {
		full = s.inbox(sh.ID)
		if s.Cfg.ConfigDir == "" || os.MkdirAll(full, 0700) != nil {
			writeError(w, 500, "隔离目录不可用")
			return
		}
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
	if info, e := dir.Stat(name); !lim.Review && e == nil && s.Indexer != nil {
		s.Indexer.UpsertEntry(m.ID, rel, info)
	}
	writeJSON(w, 201, true)
}
