package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/preview"
	"harbordesk/internal/fileshelf/storage"
	"harbordesk/internal/fileshelf/store"
	"harbordesk/internal/fileshelf/tasks"
)

type MountView struct {
	store.Mount
	Access string          `json:"access"` // "ro" | "rw"
	Disk   fsops.DiskStats `json:"disk"`
	Online bool            `json:"online"`
	Meta   map[string]any  `json:"meta"`
}

func (s *Server) handleListMounts(w http.ResponseWriter, r *http.Request) {
	mounts, err := s.DB.ListMounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type result struct {
		idx  int
		view MountView
		ok   bool
	}
	results := make([]result, len(mounts))
	var wg sync.WaitGroup
	for i := range mounts {
		m := mounts[i]
		lvl := currentAccess(r).Level(&m, "")
		if !auth.CanRead(lvl) {
			continue
		}
		wg.Add(1)
		go func(i int, m store.Mount, lvl string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			disk, online := s.Storage.StatDisk(ctx, &m)
			cancel()
			publicMount := m
			publicMount.Path = ""
			results[i] = result{
				idx: i,
				ok:  true,
				view: MountView{
					Mount:  publicMount,
					Access: lvl,
					Disk:   disk,
					Online: online,
					Meta:   m.PublicMeta(),
				},
			}
		}(i, m, lvl)
	}
	wg.Wait()
	out := make([]MountView, 0, len(mounts))
	for _, res := range results {
		if res.ok {
			out = append(out, res.view)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"mounts": out})
}

func (s *Server) resolveMountAccess(r *http.Request, mountID int64, relPath string, needWrite bool) (*store.Mount, string, string, int, string) {
	m, err := s.DB.GetMountByID(mountID)
	if err != nil || m == nil {
		return nil, "", "", http.StatusNotFound, "挂载卷不存在"
	}

	var full, cleanRel string
	if m.Kind == store.MountKindLocal || m.Kind == "" {
		full, cleanRel, err = fsops.SafeJoin(m.Path, relPath)
		if err != nil {
			return nil, "", "", http.StatusBadRequest, "非法路径"
		}
	} else {
		cleanRel = fsops.NormalizeRel(relPath)
		if cleanRel == fsops.TrashDirName || strings.HasPrefix(cleanRel, fsops.TrashDirName+"/") {
			return nil, "", "", http.StatusBadRequest, "非法路径"
		}
	}

	lvl := currentAccess(r).Level(m, cleanRel)
	if needWrite && !auth.CanWrite(lvl) {
		return nil, "", "", http.StatusForbidden, "当前目录为只读或无写入权限"
	}
	if !auth.CanRead(lvl) {
		return nil, "", "", http.StatusForbidden, "无权访问该目录"
	}
	return m, full, cleanRel, 0, ""
}

func parseMountID(s string) int64 {
	id, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return id
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	mountID := parseMountID(r.URL.Query().Get("mountId"))
	relPath := r.URL.Query().Get("path")
	showHidden := r.URL.Query().Get("hidden") == "1"
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	m, _, cleanRel, code, msg := s.resolveMountAccess(r, mountID, relPath, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}

	listCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	items, nextOffset, hasMore, err := s.Storage.ListDirPage(listCtx, m, cleanRel, showHidden, offset, limit)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "挂载目录响应超时，请检查存储连接或稍后重试")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	u := currentUser(r)
	favs, _ := s.DB.ListFavoritesByMount(u.ID, m.ID)
	favMap := make(map[string]bool, len(favs))
	for _, f := range favs {
		favMap[f.RelPath] = true
	}
	filtered := make([]fsops.FileItem, 0, len(items))
	for _, it := range items {
		if !auth.CanRead(currentAccess(r).Level(m, it.RelPath)) {
			continue
		}
		it.Starred = favMap[it.RelPath]
		filtered = append(filtered, it)
	}

	access := currentAccess(r).Level(m, cleanRel)
	publicMount := *m
	publicMount.Path = ""
	writeJSON(w, http.StatusOK, map[string]any{
		"mount":      publicMount,
		"meta":       m.PublicMeta(),
		"path":       cleanRel,
		"access":     access,
		"items":      filtered,
		"hasMore":    hasMore,
		"nextOffset": nextOffset,
	})
}

const textLimit = 4 << 20

func (s *Server) handleReadText(w http.ResponseWriter, r *http.Request) {
	mountID := parseMountID(r.URL.Query().Get("mountId"))
	relPath := r.URL.Query().Get("path")
	requestedEncoding := r.URL.Query().Get("encoding")
	m, _, cleanRel, code, msg := s.resolveMountAccess(r, mountID, relPath, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	raw, sz, modTime, err := s.Storage.ReadText(r.Context(), m, cleanRel, textLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	content, encID, encLabel, err := decodeTextBytes(raw, requestedEncoding)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.DB.RecordRecent(currentUser(r).ID, m.ID, cleanRel)
	writeJSON(w, http.StatusOK, map[string]any{
		"content":       content,
		"size":          sz,
		"modTime":       modTime,
		"encoding":      encID,
		"encodingLabel": encLabel,
	})
}

func (s *Server) handleParseVSDX(w http.ResponseWriter, r *http.Request) {
	mountID := parseMountID(r.URL.Query().Get("mountId"))
	relPath := r.URL.Query().Get("path")
	m, _, cleanRel, code, msg := s.resolveMountAccess(r, mountID, relPath, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	raw, _, _, err := s.Storage.ReadText(r.Context(), m, cleanRel, preview.MaxVSDXBytes)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	doc, err := preview.ParseVSDX(raw)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.DB.RecordRecent(currentUser(r).ID, m.ID, cleanRel)
	writeJSON(w, http.StatusOK, doc)
}

func (s *Server) handleSaveText(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID  int64  `json:"mountId"`
		Path     string `json:"path"`
		Content  string `json:"content"`
		Encoding string `json:"encoding,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*textLimit+(64<<10))).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if len(req.Content) > textLimit {
		writeError(w, http.StatusRequestEntityTooLarge, "文本不能超过 4 MiB")
		return
	}
	encoded, err := encodeTextBytes(req.Content, req.Encoding)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(encoded) > textLimit {
		writeError(w, http.StatusRequestEntityTooLarge, "编码后的文本不能超过 4 MiB")
		return
	}
	m, _, cleanRel, code, msg := s.resolveMountAccess(r, req.MountID, req.Path, true)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if err := s.Storage.WriteText(r.Context(), m, cleanRel, encoded); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.Indexer.UpsertMeta(m.ID, cleanRel, path.Base(cleanRel), false, int64(len(encoded)), time.Now().Unix())
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type downloadProgress struct {
	http.ResponseWriter
	ctx    context.Context
	done   int64
	status int
	wait   func(context.Context, int64) error
	update func(int64)
}

func (w *downloadProgress) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *downloadProgress) WriteHeader(code int)        { w.status = code; w.ResponseWriter.WriteHeader(code) }
func (w *downloadProgress) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if w.wait != nil && len(p) > 0 {
		if err := w.wait(w.ctx, int64(len(p))); err != nil {
			return 0, err
		}
	}
	n, err := w.ResponseWriter.Write(p)
	w.done += int64(n)
	w.update(w.done)
	return n, err
}

func (s *Server) handleRawFile(w http.ResponseWriter, r *http.Request) {
	mountID := parseMountID(r.URL.Query().Get("mountId"))
	relPath := r.URL.Query().Get("path")
	download := r.URL.Query().Get("download") == "1"
	forceProxy := r.URL.Query().Get("proxy") == "1"

	m, _, cleanRel, code, msg := s.resolveMountAccess(r, mountID, relPath, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	target, err := s.Storage.ResolveDownload(r.Context(), m, cleanRel, r.UserAgent(), forceProxy)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.DB.RecordRecent(currentUser(r).ID, m.ID, cleanRel)
	if download && r.Method == "GET" && target.RedirectURL == "" && r.Header.Get("Range") == "" {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		id := s.Tasks.BeginDownload(currentUser(r).ID, cleanRel, target.Size, cancel)
		stream := &downloadProgress{ResponseWriter: w, ctx: ctx, wait: s.Tasks.WaitRate, update: func(n int64) { s.Tasks.DownloadProgress(id, n) }}
		finished := false
		defer func() {
			err := ctx.Err()
			if err == nil && stream.status != http.StatusNotModified && (!finished || stream.status >= 400 || stream.done != target.Size) {
				err = errors.New("下载中断或文件大小不符")
			}
			s.Tasks.FinishStream(id, err)
		}()
		s.Storage.ServeDownload(stream, r.WithContext(ctx), target, download)
		finished = true
		return
	}
	s.Storage.ServeDownload(w, r, target, download)
}

const (
	maxRemoteTranscodeBytes = int64(512) << 20
	maxLocalForceVideoBytes = int64(4) << 30
)

func (s *Server) materializeRemoteMedia(ctx context.Context, m *store.Mount, cleanRel, prefix string) (string, func(), error) {
	return s.Storage.CopyToTempFile(ctx, m, cleanRel, maxRemoteTranscodeBytes, prefix)
}

func (s *Server) handlePlayableAudio(w http.ResponseWriter, r *http.Request) {
	mountID := parseMountID(r.URL.Query().Get("mountId"))
	relPath := r.URL.Query().Get("path")

	m, full, cleanRel, code, msg := s.resolveMountAccess(r, mountID, relPath, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if !preview.NeedsAudioTranscode(cleanRel) {
		target, err := s.Storage.ResolveDownload(r.Context(), m, cleanRel, r.UserAgent(), false)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.DB.RecordRecent(currentUser(r).ID, m.ID, cleanRel)
		s.Storage.ServeDownload(w, r, target, false)
		return
	}

	var flacPath string
	var err error
	isLocal := m.Kind == store.MountKindLocal || m.Kind == ""
	if isLocal {
		info, statErr := os.Stat(full)
		if statErr != nil {
			writeError(w, http.StatusNotFound, "文件不存在")
			return
		}
		if r.Method == http.MethodHead {
			if cached, ok := s.Preview.LookupCachedAudio(full, info.Size(), info.ModTime()); ok {
				w.Header().Set("Content-Type", "audio/flac")
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				http.ServeFile(w, r, cached)
				return
			}
			w.Header().Set("Content-Type", "audio/flac")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			return
		}
		flacPath, err = s.Preview.GetPlayableAudio(r.Context(), full)
	} else {
		info, statErr := s.Storage.Stat(r.Context(), m, cleanRel)
		if statErr != nil {
			writeError(w, http.StatusNotFound, statErr.Error())
			return
		}
		if info.Size > maxRemoteTranscodeBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "远程挂载的无损音频超过 512 MiB，请下载后播放")
			return
		}
		key := fmt.Sprintf("remote:%d:%s:%s", m.ID, m.Path, cleanRel)
		if r.Method == http.MethodHead {
			if cached, ok := s.Preview.LookupCachedAudio(key, info.Size, info.ModTime); ok {
				w.Header().Set("Content-Type", "audio/flac")
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				http.ServeFile(w, r, cached)
				return
			}
			w.Header().Set("Content-Type", "audio/flac")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			return
		}
		flacPath, err = s.Preview.GetPlayableAudioFromSource(r.Context(), key, info.Size, info.ModTime, func(workCtx context.Context) (string, func(), error) {
			return s.materializeRemoteMedia(workCtx, m, cleanRel, "hd-audio-src-*")
		})
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.DB.RecordRecent(currentUser(r).ID, m.ID, cleanRel)
	w.Header().Set("Content-Type", "audio/flac")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, flacPath)
}

func (s *Server) handlePlayableVideo(w http.ResponseWriter, r *http.Request) {
	mountID := parseMountID(r.URL.Query().Get("mountId"))
	relPath := r.URL.Query().Get("path")
	forceTranscode := r.URL.Query().Get("force") == "1"

	m, full, cleanRel, code, msg := s.resolveMountAccess(r, mountID, relPath, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if forceTranscode {
		kind, _, _, _ := fsops.ClassifyFile(filepath.Base(cleanRel), false)
		if kind != "video" {
			writeError(w, http.StatusBadRequest, "仅支持对视频文件进行转码播放")
			return
		}
	}
	if !forceTranscode && !preview.NeedsVideoTranscode(cleanRel) {
		target, err := s.Storage.ResolveDownload(r.Context(), m, cleanRel, r.UserAgent(), false)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.DB.RecordRecent(currentUser(r).ID, m.ID, cleanRel)
		s.Storage.ServeDownload(w, r, target, false)
		return
	}

	var mp4Path string
	var err error
	isLocal := m.Kind == store.MountKindLocal || m.Kind == ""
	if isLocal {
		info, statErr := os.Stat(full)
		if statErr != nil {
			writeError(w, http.StatusNotFound, "文件不存在")
			return
		}
		if forceTranscode && info.Size() > maxLocalForceVideoBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "该视频超过 4 GiB 在线强制转码上限，请下载后播放")
			return
		}
		if r.Method == http.MethodHead {
			if cached, ok := s.Preview.LookupCachedVideo(full, info.Size(), info.ModTime()); ok {
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				http.ServeFile(w, r, cached)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			return
		}
		mp4Path, err = s.Preview.GetPlayableVideo(r.Context(), full)
	} else {
		info, statErr := s.Storage.Stat(r.Context(), m, cleanRel)
		if statErr != nil {
			writeError(w, http.StatusNotFound, statErr.Error())
			return
		}
		if info.Size > maxRemoteTranscodeBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "远程挂载的视频超过 512 MiB，请下载后播放")
			return
		}
		key := fmt.Sprintf("remote:%d:%s:%s", m.ID, m.Path, cleanRel)
		if r.Method == http.MethodHead {
			if cached, ok := s.Preview.LookupCachedVideo(key, info.Size, info.ModTime); ok {
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				http.ServeFile(w, r, cached)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			return
		}
		mp4Path, err = s.Preview.GetPlayableVideoFromSource(r.Context(), key, info.Size, info.ModTime, func(workCtx context.Context) (string, func(), error) {
			return s.materializeRemoteMedia(workCtx, m, cleanRel, "hd-video-src-*")
		})
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.DB.RecordRecent(currentUser(r).ID, m.ID, cleanRel)
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, mp4Path)
}

func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	mountID := parseMountID(r.URL.Query().Get("mountId"))
	relPath := r.URL.Query().Get("path")

	m, full, cleanRel, code, msg := s.resolveMountAccess(r, mountID, relPath, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if m.Kind == store.MountKind115 {
		http.NotFound(w, r)
		return
	}
	if m.Kind == store.MountKindSMB {
		const maxImage = 12 << 20
		info, err := s.Storage.Stat(r.Context(), m, cleanRel)
		if err != nil || info.Kind != "image" || info.Size > maxImage {
			http.NotFound(w, r)
			return
		}
		key := fmt.Sprintf("smb:%d:%s:%s", m.ID, m.Path, cleanRel)
		tp, err := s.Preview.GetImageThumbnailWithContext(r.Context(), key, info.Size, info.ModTime, func(workCtx context.Context) ([]byte, error) {
			raw, size, modified, err := s.Storage.ReadText(workCtx, m, cleanRel, maxImage)
			if err != nil {
				return nil, err
			}
			if size != info.Size || int64(len(raw)) != size || !modified.Equal(info.ModTime) {
				return nil, fmt.Errorf("图片已更改，请刷新")
			}
			return raw, nil
		})
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Type", "image/jpeg")
		http.ServeFile(w, r, tp)
		return
	}

	kind, _, _, _ := fsops.ClassifyFile(filepath.Base(full), false)
	thumbPath, err := s.Preview.GetThumbnail(r.Context(), full, kind)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, thumbPath)
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID int64  `json:"mountId"`
		Path    string `json:"path"`
		Name    string `json:"name"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		writeError(w, http.StatusBadRequest, "文件夹名称无效")
		return
	}
	targetRel := name
	if p := fsops.NormalizeRel(req.Path); p != "" {
		targetRel = p + "/" + name
	}
	m, _, _, code, msg := s.resolveMountAccess(r, req.MountID, targetRel, true)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	cleanRel, err := s.Storage.Mkdir(r.Context(), m, req.Path, name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Indexer.UpsertMeta(m.ID, cleanRel, name, true, 0, time.Now().Unix())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "relPath": cleanRel})
}

func (s *Server) handleTouch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID int64  `json:"mountId"`
		Path    string `json:"path"`
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*textLimit+(64<<10))).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		writeError(w, http.StatusBadRequest, "文件名无效")
		return
	}
	targetRel := name
	if p := fsops.NormalizeRel(req.Path); p != "" {
		targetRel = p + "/" + name
	}
	if len(req.Content) > textLimit {
		writeError(w, http.StatusRequestEntityTooLarge, "文本不能超过 4 MiB")
		return
	}
	m, _, cleanRel, code, msg := s.resolveMountAccess(r, req.MountID, targetRel, true)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if err := s.Storage.CreateText(r.Context(), m, cleanRel, []byte(req.Content)); err != nil {
		if errors.Is(err, os.ErrExist) {
			writeError(w, http.StatusConflict, "文件已存在")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.Indexer.UpsertMeta(m.ID, cleanRel, name, false, int64(len(req.Content)), time.Now().Unix())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "relPath": cleanRel})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID int64  `json:"mountId"`
		Path    string `json:"path"`
		NewName string `json:"newName"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	newName := strings.TrimSpace(req.NewName)
	if newName == "" || newName == "." || newName == ".." || strings.ContainsAny(newName, `/\`) {
		writeError(w, http.StatusBadRequest, "新名称无效")
		return
	}
	m, _, srcRel, code, msg := s.resolveMountAccess(r, req.MountID, req.Path, true)
	if code != 0 || srcRel == "" {
		writeError(w, max(code, http.StatusBadRequest), msg)
		return
	}
	a := currentAccess(r)
	if !a.AllowTree(m, srcRel, true) || !a.AllowTree(m, path.Join(path.Dir(srcRel), newName), true) {
		writeError(w, 403, "无权重命名该目录或其子项")
		return
	}
	newRel, err := s.Storage.Rename(r.Context(), m, srcRel, newName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.Indexer.DeleteSubtree(m.ID, srcRel)
	if it, serr := s.Storage.Stat(r.Context(), m, newRel); serr == nil {
		if it.IsDir {
			if m.Kind == store.MountKindLocal || m.Kind == "" {
				if err := s.Indexer.UpsertLocalTree(r.Context(), m.ID, m.Path, newRel); err != nil {
					s.scheduleMountReindex(currentUser(r).ID, m)
				}
			} else {
				s.scheduleMountReindex(currentUser(r).ID, m)
			}
		} else {
			s.Indexer.UpsertMeta(m.ID, newRel, it.Name, false, it.Size, it.ModTime.Unix())
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "relPath": newRel})
}

type transferReq struct {
	SrcMountID int64    `json:"srcMountId"`
	Paths      []string `json:"paths"`
	DstMountID int64    `json:"dstMountId"`
	DstPath    string   `json:"dstPath"`
}

func (s *Server) handleCopy(w http.ResponseWriter, r *http.Request) {
	s.handleTransfer(w, r, false)
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	s.handleTransfer(w, r, true)
}

func (s *Server) taskAccess(u *store.User, mounts ...*store.Mount) (auth.Access, error) {
	fresh, err := s.DB.GetUserByID(u.ID)
	if err != nil || fresh == nil || fresh.TokenVersion != u.TokenVersion {
		return auth.Access{}, os.ErrPermission
	}
	for _, original := range mounts {
		m, err := s.DB.GetMountByID(original.ID)
		if err != nil || m == nil || m.Path != original.Path || m.Kind != original.Kind || m.ConfigJSON != original.ConfigJSON || m.ReadOnly != original.ReadOnly {
			return auth.Access{}, errors.New("挂载配置已改变，请刷新后重试")
		}
	}
	return s.Auth.AccessFor(fresh), nil
}

func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request, move bool) {
	var req transferReq
	if err := readJSON(w, r, &req); err != nil || len(req.Paths) == 0 {
		writeError(w, http.StatusBadRequest, "参数不完整")
		return
	}
	dstMount, dstDirFull, dstDirRel, code, msg := s.resolveMountAccess(r, req.DstMountID, req.DstPath, true)
	if code != 0 {
		writeError(w, code, msg)
		return
	}

	type pair struct {
		srcMount *store.Mount
		srcFull  string
		srcRel   string
	}
	var pairs []pair
	for _, p := range req.Paths {
		sm, sFull, sRel, c, em := s.resolveMountAccess(r, req.SrcMountID, p, move)
		if c != 0 {
			writeError(w, c, em)
			return
		}
		if sRel == "" {
			writeError(w, http.StatusBadRequest, "不能复制或移动挂载卷根目录")
			return
		}
		a := currentAccess(r)
		if !a.AllowTree(sm, sRel, move) || !a.AllowTree(dstMount, path.Join(dstDirRel, path.Base(sRel)), true) {
			writeError(w, 403, "源目录或目标目录包含无权操作的路径")
			return
		}
		if sFull != "" && dstDirFull != "" {
			if err := fsops.CheckCopyDestination(sFull, dstDirFull); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		} else if sm.ID == dstMount.ID {
			if err := storage.CheckRemoteDestination(sm.Kind, sRel, dstDirRel); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		} else {
			if dstMount.Kind == store.MountKind115 {
				writeError(w, http.StatusBadRequest, "不支持跨卷写入 115 网盘")
				return
			}
			info, err := s.Storage.Stat(r.Context(), sm, sRel)
			if err != nil {
				writeError(w, http.StatusBadRequest, "无法读取源文件信息，请刷新后重试")
				return
			}
			if info.IsDir {
				writeError(w, http.StatusBadRequest, "涉及远程挂载的跨卷传输仅支持文件，请选择目录中的文件")
				return
			}
		}
		pairs = append(pairs, pair{sm, sFull, sRel})
	}

	u := currentUser(r)
	typ := "copy"
	title := fmt.Sprintf("复制 %d 项到 %s", len(pairs), dstMount.Name)
	if move {
		typ = "move"
		title = fmt.Sprintf("移动 %d 项到 %s", len(pairs), dstMount.Name)
	}
	formatMountPath := func(m *store.Mount, rel string) string {
		name := strings.Trim(strings.TrimSpace(m.Name), "/")
		clean := fsops.NormalizeRel(rel)
		if name == "" {
			name = fmt.Sprintf("mount-%d", m.ID)
		}
		if clean == "" {
			return "/" + name
		}
		return "/" + name + "/" + clean
	}
	const maxDetailSources = 20
	srcLines := make([]string, 0, min(len(pairs), maxDetailSources))
	for i, pr := range pairs {
		if i >= maxDetailSources {
			break
		}
		srcLines = append(srcLines, formatMountPath(pr.srcMount, pr.srcRel))
	}
	var srcBlock string
	if len(pairs) == 1 {
		srcBlock = "源路径：" + srcLines[0]
	} else {
		srcBlock = "源路径：\n" + strings.Join(srcLines, "\n")
		if len(pairs) > maxDetailSources {
			srcBlock += fmt.Sprintf("\n…（共 %d 项）", len(pairs))
		}
	}
	detail := srcBlock + "\n目的路径：" + formatMountPath(dstMount, dstDirRel)
	roots := []string{dstMount.Path}
	seen := map[string]bool{dstMount.Path: true}
	for _, pair := range pairs {
		if !seen[pair.srcMount.Path] {
			roots = append(roots, pair.srcMount.Path)
			seen[pair.srcMount.Path] = true
		}
	}
	completed := 0
	task := s.Tasks.StartOnMounts(u.ID, typ, title, detail, roots, func(ctx context.Context, update func(done, total int64)) error {
		tasks.Items(ctx, completed, len(pairs))
		a, err := s.taskAccess(u, pairs[0].srcMount, dstMount)
		if err != nil {
			return err
		}
		allowed := func(rel string) bool { return a.AllowTree(dstMount, rel, true) }
		if !auth.CanWrite(a.Level(dstMount, dstDirRel)) {
			return os.ErrPermission
		}
		for _, pr := range pairs[completed:] {
			if pr.srcFull != "" {
				if _, _, err := fsops.SafeJoin(pr.srcMount.Path, pr.srcRel); err != nil {
					return err
				}
			}
			if !a.AllowTree(pr.srcMount, pr.srcRel, move) || !allowed(path.Join(dstDirRel, path.Base(pr.srcRel))) {
				return os.ErrPermission
			}
		}
		totalItems := int64(len(pairs))
		allLocal := true
		for _, pr := range pairs {
			isLocalBoth := (pr.srcMount.Kind == store.MountKindLocal || pr.srcMount.Kind == "") &&
				(dstMount.Kind == store.MountKindLocal || dstMount.Kind == "")
			if !isLocalBoth {
				allLocal = false
				break
			}
		}
		var itemSizes []int64
		var grandTotal int64
		if allLocal {
			itemSizes = make([]int64, len(pairs))
			for i, pr := range pairs {
				if i < completed {
					continue
				}
				sz, err := fsops.CalcSize(ctx, pr.srcFull)
				if err != nil {
					return fmt.Errorf("读取 %s 失败：%w", pr.srcRel, err)
				}
				itemSizes[i] = sz
				grandTotal += sz
			}
			if grandTotal > 0 {
				update(0, grandTotal)
			}
		}
		var completedBytes int64
		for idx, pr := range pairs {
			if idx < completed {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			isLocalBoth := (pr.srcMount.Kind == store.MountKindLocal || pr.srcMount.Kind == "") &&
				(dstMount.Kind == store.MountKindLocal || dstMount.Kind == "")

			if isLocalBoth {
				base := path.Base(pr.srcRel)
				var itemTotal int64
				if allLocal {
					itemTotal = itemSizes[idx]
				}
				itemBase := completedBytes
				itemUpdate := update
				if allLocal && grandTotal > 0 {
					itemUpdate = func(done, _ int64) {
						cur := itemBase + done
						tot := grandTotal
						if cur > tot {
							tot = cur
						}
						update(cur, tot)
					}
				}
				dFull, err := fsops.WithUniqueDest(filepath.Join(dstDirFull, base), func(candidate string) error {
					rel := path.Join(dstDirRel, filepath.Base(candidate))
					if _, _, err := fsops.SafeJoin(dstMount.Path, rel); err != nil {
						return err
					}
					if !allowed(rel) {
						return os.ErrPermission
					}
					if move {
						return fsops.MovePath(ctx, pr.srcFull, candidate, itemTotal, itemUpdate)
					}
					return fsops.CopyPath(ctx, pr.srcFull, candidate, itemTotal, itemUpdate)
				})
				if err != nil {
					return fmt.Errorf("%s → %s：%w", pr.srcRel, dstDirRel, err)
				}
				if allLocal && grandTotal > 0 {
					completedBytes += itemSizes[idx]
					update(completedBytes, grandTotal)
				} else {
					update(int64(idx+1), totalItems)
				}
				if move {
					s.Indexer.DeleteSubtree(pr.srcMount.ID, pr.srcRel)
				}
				dRel := path.Join(dstDirRel, filepath.Base(dFull))
				if fi, serr := os.Stat(dFull); serr == nil {
					if fi.IsDir() {
						if err := s.Indexer.UpsertLocalTree(ctx, dstMount.ID, dstMount.Path, dRel); err != nil {
							s.scheduleMountReindex(u.ID, dstMount)
						}
					} else {
						s.Indexer.UpsertEntry(dstMount.ID, dRel, fi)
					}
				}
			} else {
				if err := s.Storage.CopyOrMoveRemote(ctx, pr.srcMount, pr.srcRel, dstMount, dstDirRel, move, update, allowed); err != nil {
					return fmt.Errorf("%s → %s：%w", pr.srcRel, dstDirRel, err)
				}
				if move {
					s.Indexer.DeleteSubtree(pr.srcMount.ID, pr.srcRel)
				}
				dRel := path.Join(dstDirRel, path.Base(pr.srcRel))
				if it, serr := s.Storage.Stat(ctx, dstMount, dRel); serr == nil {
					if it.IsDir {
						if dstMount.Kind == store.MountKindLocal || dstMount.Kind == "" {
							if err := s.Indexer.UpsertLocalTree(ctx, dstMount.ID, dstMount.Path, dRel); err != nil {
								s.scheduleMountReindex(u.ID, dstMount)
							}
						} else {
							s.scheduleMountReindex(u.ID, dstMount)
						}
					} else {
						s.Indexer.UpsertMeta(dstMount.ID, dRel, it.Name, false, it.Size, it.ModTime.Unix())
					}
				}
				update(int64(idx+1), totalItems)
			}
			completed = idx + 1
			tasks.Items(ctx, completed, len(pairs))
		}
		return nil
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID   int64    `json:"mountId"`
		Paths     []string `json:"paths"`
		Permanent bool     `json:"permanent"`
	}
	if err := readJSON(w, r, &req); err != nil || len(req.Paths) == 0 {
		writeError(w, http.StatusBadRequest, "参数不完整")
		return
	}
	u := currentUser(r)
	type deletion struct {
		m         *store.Mount
		full, rel string
	}
	batch := make([]deletion, 0, len(req.Paths))
	for _, p := range req.Paths {
		m, full, cleanRel, code, msg := s.resolveMountAccess(r, req.MountID, p, true)
		if code != 0 || cleanRel == "" {
			writeError(w, max(code, http.StatusBadRequest), msg)
			return
		}
		if !currentAccess(r).AllowTree(m, cleanRel, true) {
			writeError(w, 403, "包含无权删除的子项")
			return
		}
		if (m.Kind == store.MountKind115 || m.Kind == store.MountKindSMB) && !req.Permanent {
			writeError(w, http.StatusBadRequest, "远程挂载不支持工作台回收站，请明确确认永久删除")
			return
		}
		batch = append(batch, deletion{m, full, cleanRel})
	}
	for _, item := range batch {
		m, full, cleanRel := item.m, item.full, item.rel
		if m.Kind == store.MountKind115 || m.Kind == store.MountKindSMB {
			if err := s.Storage.DeleteRemote(r.Context(), m, cleanRel); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			s.Indexer.DeleteSubtree(m.ID, cleanRel)
			continue
		}

		info, err := os.Stat(full)
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		if req.Permanent {
			if err := os.RemoveAll(full); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		} else {
			trashDir := filepath.Join(m.Path, fsops.TrashDirName)
			if err := os.MkdirAll(trashDir, 0o755); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			trashRel := uuid.NewString()
			trashFull, err := fsops.SafeTrashPath(m.Path, trashRel)
			if err != nil {
				writeError(w, 500, err.Error())
				return
			}
			sz, err := fsops.CalcSize(r.Context(), full)
			if err != nil {
				writeError(w, 500, err.Error())
				return
			}
			if err := fsops.MovePath(r.Context(), full, trashFull, 0, nil); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			_, err = s.DB.AddTrashItem(&store.TrashItem{
				MountID:      m.ID,
				OriginalPath: cleanRel,
				TrashRelPath: trashRel,
				Name:         info.Name(),
				IsDir:        info.IsDir(),
				Size:         sz,
				DeletedBy:    u.ID,
			})
			if err != nil {
				message := "回收站登记失败，文件已还原"
				if rollback := fsops.MovePath(context.Background(), trashFull, full, 0, nil); rollback != nil {
					message = fmt.Sprintf("回收站登记失败，文件保留在 %s/%s", fsops.TrashDirName, trashRel)
					log.Printf("回收站回滚失败: %v", rollback)
				}
				writeError(w, 500, message)
				return
			}
		}
		s.Indexer.DeleteSubtree(m.ID, cleanRel)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
