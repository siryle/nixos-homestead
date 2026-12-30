package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
	"harbordesk/internal/fileshelf/tasks"
)

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	kind := r.URL.Query().Get("kind")
	mountID := parseMountID(r.URL.Query().Get("mountId"))
	mountMap := make(map[int64]*store.Mount)
	mounts, err := s.DB.ListMounts()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	for i := range mounts {
		mountMap[mounts[i].ID] = &mounts[i]
	}

	access := currentAccess(r)
	entries, err := s.Indexer.Search(r.Context(), q, kind, mountID, 80, func(e store.IndexedEntry) bool {
		m := mountMap[e.MountID]
		return m != nil && auth.CanRead(access.Level(m, e.RelPath))
	})
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	results := make([]fsops.FileItem, 0, len(entries))
	for _, e := range entries {
		m := mountMap[e.MountID]
		_, _, mimeType, hasThumb := fsops.ClassifyFile(e.Name, e.IsDir)
		if m.Kind == store.MountKind115 {
			hasThumb = false
		}
		results = append(results, fsops.FileItem{
			MountID:   e.MountID,
			MountName: m.Name,
			Name:      e.Name,
			RelPath:   e.RelPath,
			IsDir:     e.IsDir,
			Size:      e.Size,
			ModTime:   time.Unix(e.Mtime, 0),
			Ext:       e.Ext,
			Kind:      e.Kind,
			Mime:      mimeType,
			HasThumb:  hasThumb,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": results})
}

func (s *Server) handleReindex(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u.Role != "admin" {
		writeError(w, http.StatusForbidden, "仅管理员可触发全量索引")
		return
	}
	task := s.Tasks.Start(u.ID, "index", "重建 FTS5 全文搜索索引", "所有挂载卷", func(ctx context.Context, update func(done, total int64)) error {
		fresh, err := s.DB.GetUserByID(u.ID)
		if err != nil || fresh == nil || fresh.Role != "admin" || fresh.TokenVersion != u.TokenVersion {
			return os.ErrPermission
		}
		return s.Indexer.ReindexAll(ctx, update)
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
}

func (s *Server) handleListFavorites(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	favs, err := s.DB.ListFavorites(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := s.hydrateRefItems(r.Context(), currentAccess(r), favsToRefs(favs), true)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleToggleFavorite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID int64  `json:"mountId"`
		Path    string `json:"path"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	if _, _, _, code, msg := s.resolveMountAccess(r, req.MountID, req.Path, false); code != 0 {
		writeError(w, code, msg)
		return
	}
	starred, err := s.DB.ToggleFavorite(currentUser(r).ID, req.MountID, fsops.NormalizeRel(req.Path))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"starred": starred})
}

func (s *Server) handleListRecent(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	rec, err := s.DB.ListRecent(u.ID, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	refs := make([]mountRef, 0, len(rec))
	for _, it := range rec {
		refs = append(refs, mountRef{it.MountID, it.RelPath})
	}
	items := s.hydrateRefItems(r.Context(), currentAccess(r), refs, false)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type mountRef struct {
	mountID int64
	relPath string
}

func favsToRefs(favs []store.Favorite) []mountRef {
	out := make([]mountRef, 0, len(favs))
	for _, f := range favs {
		out = append(out, mountRef{f.MountID, f.RelPath})
	}
	return out
}

func (s *Server) hydrateRefItems(ctx context.Context, access auth.Access, refs []mountRef, markStarred bool) []fsops.FileItem {
	mounts, _ := s.DB.ListMounts()
	mountMap := make(map[int64]*store.Mount, len(mounts))
	for i := range mounts {
		mountMap[mounts[i].ID] = &mounts[i]
	}
	out := make([]fsops.FileItem, 0, len(refs))
	for _, ref := range refs {
		m := mountMap[ref.mountID]
		if m == nil || !auth.CanRead(access.Level(m, ref.relPath)) {
			continue
		}
		it, err := s.Storage.Stat(ctx, m, ref.relPath)
		if err != nil {
			continue
		}
		it.Starred = markStarred
		out = append(out, *it)
	}
	return out
}

func (s *Server) handleListTrash(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	all, err := s.DB.ListTrashItems()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]store.TrashItem, 0, len(all))
	mounts := make(map[int64]*store.Mount)
	if u.Role != "admin" {
		list, err := s.DB.ListMounts()
		if err != nil {
			writeError(w, 500, err.Error())
			return
		}
		for i := range list {
			mounts[list[i].ID] = &list[i]
		}
	}
	for _, it := range all {
		if u.Role != "admin" {
			if it.DeletedBy != u.ID {
				continue
			}
			if !auth.CanRead(currentAccess(r).Level(mounts[it.MountID], it.OriginalPath)) {
				continue
			}
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleRestoreTrash(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	item, err := s.DB.GetTrashItem(id)
	if err != nil || item == nil {
		writeError(w, http.StatusNotFound, "回收站记录不存在")
		return
	}
	u := currentUser(r)
	if u.Role != "admin" && item.DeletedBy != u.ID {
		writeError(w, http.StatusForbidden, "无权操作此回收站记录")
		return
	}
	dest := item.OriginalPath
	if dir := r.URL.Query().Get("dir"); dir != "" {
		if u.Role != "admin" {
			writeError(w, 403, "仅管理员可指定目录")
			return
		}
		dest = path.Join(dir, path.Base(item.OriginalPath))
	}
	m, dstFull, cleanRel, code, msg := s.resolveMountAccess(r, item.MountID, dest, true)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	srcFull, err := fsops.SafeTrashPath(m.Path, item.TrashRelPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "非法回收站路径")
		return
	}
	a := currentAccess(r)
	if !a.AllowTree(m, cleanRel, true) {
		writeError(w, 403, "无权恢复该目录")
		return
	}
	dstFull, err = fsops.WithUniqueDest(dstFull, func(candidate string) error {
		if !a.AllowTree(m, path.Join(path.Dir(cleanRel), filepath.Base(candidate)), true) {
			return os.ErrPermission
		}
		return fsops.MovePath(r.Context(), srcFull, candidate, 0, nil)
	})
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	cleanRel = path.Join(path.Dir(cleanRel), filepath.Base(dstFull))
	if fi, serr := os.Stat(dstFull); serr == nil {
		if fi.IsDir() {
			if err := s.Indexer.UpsertLocalTree(r.Context(), m.ID, m.Path, cleanRel); err != nil {
				s.scheduleMountReindex(u.ID, m)
			}
		} else {
			s.Indexer.UpsertEntry(m.ID, cleanRel, fi)
		}
	}
	if err = s.DB.DeleteTrashRecord(item.ID); err != nil {
		writeError(w, 500, "已恢复文件，回收站记录删除失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type trashPurgeError struct {
	code int
	msg  string
}

func (e *trashPurgeError) Error() string { return e.msg }

func (s *Server) handlePurgeTrashItem(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	item, err := s.DB.GetTrashItem(id)
	if err != nil || item == nil {
		writeError(w, http.StatusNotFound, "记录不存在")
		return
	}
	u := currentUser(r)
	if u.Role != "admin" && item.DeletedBy != u.ID {
		writeError(w, http.StatusForbidden, "无权操作此回收站记录")
		return
	}
	if err := s.purge(r, item); err != nil {
		var pe *trashPurgeError
		if errors.As(err, &pe) {
			writeError(w, pe.code, pe.msg)
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) purge(r *http.Request, item *store.TrashItem) error {
	m, err := s.DB.GetMountByID(item.MountID)
	if err != nil {
		return err
	}
	if m == nil {
		return &trashPurgeError{code: http.StatusNotFound, msg: "挂载卷不存在，无法清理该记录"}
	}
	if m.ReadOnly {
		return &trashPurgeError{code: http.StatusForbidden, msg: "挂载卷为只读，无法清理回收站"}
	}
	if !currentAccess(r).AllowTree(m, item.OriginalPath, true) {
		return &trashPurgeError{code: http.StatusForbidden, msg: "无权清理该记录"}
	}
	full, err := fsops.SafeTrashPath(m.Path, item.TrashRelPath)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(m.Path); err != nil || !fi.IsDir() {
		return &trashPurgeError{code: http.StatusBadRequest, msg: "挂载卷不可用"}
	}
	if err = os.RemoveAll(full); err != nil {
		if errors.Is(err, os.ErrPermission) {
			reason := err.Error()
			target := path.Join(fsops.TrashDirName, item.TrashRelPath)
			if u := currentUser(r); u != nil && u.Role == "admin" {
				target = full
			} else {
				var pathErr *os.PathError
				if errors.As(err, &pathErr) && pathErr.Err != nil {
					reason = pathErr.Err.Error()
				}
			}
			return &trashPurgeError{
				code: http.StatusForbidden,
				msg:  fmt.Sprintf("系统文件权限不足，无法删除 %s：%s", target, reason),
			}
		}
		return err
	}
	return s.DB.DeleteTrashRecord(item.ID)
}

func (s *Server) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	all, err := s.DB.ListTrashItems()
	if err != nil {
		writeError(w, 500, err.Error())
		return
	}
	var failures []error
	statusCode := 0
	allPurgeErr := true
	for i := range all {
		it := &all[i]
		if u.Role != "admin" && it.DeletedBy != u.ID {
			continue
		}
		if e := s.purge(r, it); e != nil {
			var pe *trashPurgeError
			if errors.As(e, &pe) {
				if statusCode == 0 {
					statusCode = pe.code
				}
			} else {
				allPurgeErr = false
			}
			failures = append(failures, fmt.Errorf("%s: %w", it.Name, e))
		}
	}
	if err = errors.Join(failures...); err != nil {
		if allPurgeErr && statusCode >= 400 && statusCode < 500 {
			writeError(w, statusCode, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	writeJSON(w, http.StatusOK, map[string]any{"tasks": s.Tasks.ListForUser(u.ID, u.Role == "admin")})
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	ok := s.Tasks.Cancel(chi.URLParam(r, "id"), u.ID, u.Role == "admin")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": ok})
}

func (s *Server) handleClearFinishedTasks(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	s.Tasks.ClearFinished(u.ID, u.Role == "admin")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTasksSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	send := func(list any) {
		raw, _ := json.Marshal(list)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
		flusher.Flush()
	}

	u := currentUser(r)
	isAdmin := u != nil && u.Role == "admin"
	send(s.Tasks.ListForUser(u.ID, isAdmin))
	ch, unsub := s.Tasks.Subscribe()
	defer unsub()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case list, ok := <-ch:
			if !ok {
				return
			}
			if isAdmin {
				send(list)
			} else {
				filtered := make([]tasks.Task, 0, len(list))
				for _, task := range list {
					if task.UserID == u.ID {
						filtered = append(filtered, task)
					}
				}
				send(filtered)
			}
		case <-ticker.C:
			fresh, err := s.Auth.AuthenticateRequest(r)
			if err != nil || fresh == nil || fresh.ID != u.ID || fresh.TokenVersion != u.TokenVersion || fresh.Role != u.Role {
				return
			}
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}
