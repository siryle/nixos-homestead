package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
)

func (s *Server) handleZipDownload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID int64    `json:"mountId"`
		Paths   []string `json:"paths"`
	}
	if err := readJSON(w, r, &req); err != nil || len(req.Paths) == 0 {
		writeError(w, http.StatusBadRequest, "请选择需要打包的文件")
		return
	}
	m, _, _, code, msg := s.resolveMountAccess(r, req.MountID, req.Paths[0], false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if m.Kind == store.MountKind115 {
		writeError(w, http.StatusBadRequest, "115 网盘请直接点击单文件进行 302 高速下载")
		return
	}
	for _, p := range req.Paths {
		_, _, rel, c, em := s.resolveMountAccess(r, req.MountID, p, false)
		if c != 0 {
			writeError(w, c, em)
			return
		}
		if !currentAccess(r).AllowTree(m, rel, false) {
			writeError(w, 403, "包含无权打包的文件")
			return
		}
		if _, err := s.Storage.Stat(r.Context(), m, rel); err != nil {
			writeError(w, 400, err.Error())
			return
		}
	}
	if s.zipSem != nil {
		select {
		case s.zipSem <- struct{}{}:
			defer func() { <-s.zipSem }()
		case <-r.Context().Done():
			return
		default:
			writeError(w, http.StatusTooManyRequests, "当前打包下载并发已满，请稍后再试")
			return
		}
	}
	zipName := fmt.Sprintf("fileshelf_%s.zip", time.Now().Format("20060102_150405"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", zipName))
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	id := s.Tasks.BeginDownload(currentUser(r).ID, zipName, 0, cancel)
	stream := &downloadProgress{ResponseWriter: w, ctx: ctx, wait: s.Tasks.WaitRate, update: func(n int64) { s.Tasks.DownloadProgress(id, n) }}
	err := s.Storage.StreamZip(ctx, stream, m, req.Paths)
	s.Tasks.FinishStream(id, err)
	if err != nil {
		log.Printf("打包下载失败: %v", err)
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) handleExtract(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID int64  `json:"mountId"`
		Path    string `json:"path"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数不完整")
		return
	}
	m, full, cleanRel, code, msg := s.resolveMountAccess(r, req.MountID, req.Path, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if m.Kind == store.MountKind115 {
		writeError(w, http.StatusBadRequest, "115 网盘暂不支持在线解压写回，请先下载到本地挂载卷")
		return
	}
	if m.Kind != store.MountKindLocal && m.Kind != "" && m.Kind != store.MountKindSMB {
		writeError(w, http.StatusBadRequest, "该挂载类型暂不支持在线解压")
		return
	}
	archiveName := filepath.Base(full)
	if full == "" {
		archiveName = path.Base(cleanRel)
	}
	stem := strings.TrimSuffix(archiveName, filepath.Ext(archiveName))
	stem = strings.TrimSuffix(stem, ".tar")
	if stem == "" || stem == "." || stem == ".." || strings.EqualFold(stem, fsops.TrashDirName) {
		stem = "解压文件"
	}
	dstRel := path.Join(path.Dir(cleanRel), stem)
	if !currentAccess(r).AllowTree(m, dstRel, true) {
		writeError(w, 403, "无权写入解压目录")
		return
	}
	u := currentUser(r)

	task := s.Tasks.StartOnMounts(u.ID, "extract", "解压 "+archiveName, cleanRel, []string{m.Path}, func(ctx context.Context, update func(done, total int64)) error {
		a, err := s.taskAccess(u, m)
		if err != nil || !auth.CanRead(a.Level(m, cleanRel)) || !a.AllowTree(m, dstRel, true) {
			return os.ErrPermission
		}
		if m.Kind == store.MountKindLocal || m.Kind == "" {
			if _, _, err := fsops.SafeJoin(m.Path, cleanRel); err != nil {
				return err
			}
			destDir, err := fsops.WithUniqueDest(filepath.Join(filepath.Dir(full), stem), func(candidate string) error {
				if !a.AllowTree(m, path.Join(path.Dir(cleanRel), filepath.Base(candidate)), true) {
					return os.ErrPermission
				}
				return os.Mkdir(candidate, 0755)
			})
			if err != nil {
				return err
			}
			if err := fsops.ExtractArchive(ctx, full, destDir, update); err != nil {
				_ = os.RemoveAll(destDir)
				return err
			}
		} else {
			tmp := ".fileshelf-extract-" + uuid.NewString()
			remoteDest, err := s.Storage.Mkdir(ctx, m, path.Dir(dstRel), tmp)
			if err != nil {
				return err
			}
			published := false
			defer func() {
				if !published {
					cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
					defer cancel()
					if err := s.Storage.DeleteRemote(cleanCtx, m, remoteDest); err != nil {
						log.Printf("清理解压临时目录 %s 失败：%v", tmp, err)
					}
				}
			}()
			if err := s.Storage.ExtractRemote(ctx, m, cleanRel, remoteDest, update); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, err = s.publishRemoteExtractDir(ctx, m, remoteDest, stem, a); err == nil {
				published = true
			} else {
				return err
			}
		}
		if err := s.Indexer.ReindexMount(ctx, m, nil); err != nil {
			// The extraction was already published. Repeating it would create a duplicate.
			s.scheduleMountReindex(u.ID, m)
		}
		return nil
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
}

func (s *Server) publishRemoteExtractDir(ctx context.Context, mount *store.Mount, staging, stem string, access auth.Access) (string, error) {
	parent := path.Dir(staging)
	for i := 0; i < 1000; i++ {
		name := stem
		if i > 0 {
			name = fmt.Sprintf("%s (%d)", stem, i)
		}
		candidate := path.Join(parent, name)
		if !access.AllowTree(mount, candidate, true) {
			return "", os.ErrPermission
		}
		if _, err := s.Storage.Rename(ctx, mount, staging, name); err == nil {
			return candidate, nil
		} else if !os.IsExist(err) && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("无法分配不重名的解压目录")
}

// ---------- Chunked Upload Handlers (Local & SMB) ----------

func (s *Server) handleUploadInit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID   int64  `json:"mountId"`
		Path      string `json:"path"`
		TotalSize int64  `json:"totalSize"`
		ChunkSize int64  `json:"chunkSize"`
		ResumeID  string `json:"resumeId"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	m, _, cleanRel, code, msg := s.resolveMountAccess(r, req.MountID, req.Path, true)
	if code != 0 || cleanRel == "" {
		writeError(w, max(code, http.StatusBadRequest), msg)
		return
	}
	if m.Kind == store.MountKind115 {
		writeError(w, http.StatusBadRequest, "115 网盘暂不支持网页直传，请通过 115 客户端上传")
		return
	}
	root := m.Path
	if m.Kind == store.MountKindSMB {
		root = s.Cfg.UploadTmpDir
	}
	var sess *fsops.UploadSession
	var uploaded []int
	var err error
	if req.ResumeID != "" {
		sess, uploaded, err = s.Uploads.Resume(req.ResumeID, currentUser(r).ID, m.ID, cleanRel, req.TotalSize, req.ChunkSize)
	}
	if sess == nil || err != nil {
		sess, uploaded, err = s.Uploads.Init(currentUser(r).ID, m.ID, root, cleanRel, req.TotalSize, req.ChunkSize)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Tasks.BeginUpload(sess.ID, sess.UserID, sess.RelPath, sess.TotalSize, sess.ChunkSize, uploaded)
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "uploadedChunks": uploaded})
}

// A client can retry a chunk or finalization without sending another init request.
func (s *Server) resumeUploadTask(sess *fsops.UploadSession) {
	if s.Tasks.UploadRunning(sess.ID) {
		return
	}
	_, chunks, err := s.Uploads.Resume(sess.ID, sess.UserID, sess.MountID, sess.RelPath, sess.TotalSize, sess.ChunkSize)
	if err == nil {
		s.Tasks.BeginUpload(sess.ID, sess.UserID, sess.RelPath, sess.TotalSize, sess.ChunkSize, chunks)
	}
}

func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request) {
	uploadID := chi.URLParam(r, "uploadId")
	idx, err := strconv.Atoi(chi.URLParam(r, "index"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "分片序号无效")
		return
	}
	sess, err := s.Uploads.Session(uploadID, currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if _, _, _, code, msg := s.resolveMountAccess(r, sess.MountID, sess.RelPath, true); code != 0 {
		writeError(w, code, msg)
		return
	}
	s.resumeUploadTask(sess)
	if err := s.Uploads.WriteChunk(uploadID, currentUser(r).ID, idx, s.Tasks.LimitReader(r.Context(), r.Body)); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.Tasks.UploadChunk(uploadID, idx)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUploadComplete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UploadID string `json:"uploadId"`
		Conflict string `json:"conflict"`
		MountID  int64  `json:"mountId"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	sess, err := s.Uploads.Session(req.UploadID, currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if sess.MountID != req.MountID {
		writeError(w, http.StatusForbidden, "上传会话与挂载卷不匹配")
		return
	}
	m, err := s.DB.GetMountByID(req.MountID)
	if err != nil || m == nil {
		writeError(w, http.StatusNotFound, "挂载卷不存在")
		return
	}
	if m.Kind == store.MountKind115 {
		writeError(w, http.StatusBadRequest, "115 网盘不支持网页上传")
		return
	}
	if req.Conflict != "" && req.Conflict != "rename" && req.Conflict != "overwrite" {
		writeError(w, 400, "无效的同名文件处理方式")
		return
	}
	s.resumeUploadTask(sess)
	overwrite := req.Conflict == "overwrite"
	root := m.Path
	var publish func(string, string) error
	if m.Kind == store.MountKindSMB {
		root, err = os.MkdirTemp(s.Cfg.UploadTmpDir, "smb_stage-*")
		if err != nil {
			writeError(w, 500, err.Error())
			return
		}
		defer os.RemoveAll(root)
		publish = func(localTmp, rel string) error {
			file, err := os.Open(localTmp)
			if err != nil {
				return err
			}
			defer file.Close()
			return s.Storage.UploadFromReader(r.Context(), m, rel, file, overwrite)
		}
	}
	ext := path.Ext(sess.RelPath)
	stem := strings.TrimSuffix(sess.RelPath, ext)
	for attempt := 0; attempt < 10000; attempt++ {
		rel := sess.RelPath
		if attempt > 0 {
			rel = fmt.Sprintf("%s (%d)%s", stem, attempt, ext)
		}
		if _, _, _, code, msg := s.resolveMountAccess(r, req.MountID, rel, true); code != 0 {
			s.Tasks.FinishStream(req.UploadID, errors.New(msg))
			writeError(w, code, msg)
			return
		}
		if r.Context().Err() != nil {
			s.Tasks.FinishStream(req.UploadID, r.Context().Err())
			return
		}
		// Probe SMB before assembling a potentially large file for every occupied suffix.
		// UploadExclusive still enforces non-replacement if another writer wins the race.
		if publish != nil && !overwrite {
			if _, e := s.Storage.Stat(r.Context(), m, rel); e == nil {
				if req.Conflict == "rename" {
					continue
				}
				writeError(w, http.StatusConflict, "同名文件已存在")
				return
			} else if !errors.Is(e, os.ErrNotExist) {
				s.Tasks.FinishStream(req.UploadID, e)
				writeError(w, http.StatusInternalServerError, e.Error())
				return
			}
		}
		full, cleanRel, err := s.Uploads.CompleteUpload(req.UploadID, currentUser(r).ID, root, rel, overwrite, publish)
		if errors.Is(err, os.ErrExist) {
			if req.Conflict == "rename" {
				continue
			}
			writeError(w, http.StatusConflict, "同名文件已存在")
			return
		}
		if err != nil {
			s.Tasks.FinishStream(req.UploadID, err)
			status := http.StatusBadRequest
			if publish != nil {
				status = http.StatusInternalServerError
			}
			writeError(w, status, err.Error())
			return
		}
		if publish != nil {
			s.Indexer.UpsertMeta(m.ID, cleanRel, path.Base(cleanRel), false, sess.TotalSize, time.Now().Unix())
		} else if fi, err := os.Stat(full); err == nil {
			s.Indexer.UpsertEntry(m.ID, cleanRel, fi)
		}
		s.Tasks.FinishStream(req.UploadID, nil)
		writeJSON(w, 200, map[string]any{"ok": true, "relPath": cleanRel})
		return
	}
	s.Tasks.FinishStream(req.UploadID, errors.New("无法分配不重名的目标路径"))
	writeError(w, 400, "无法分配不重名的目标路径")
}

func (s *Server) handleUploadAbort(w http.ResponseWriter, r *http.Request) {
	ok := s.Uploads.Abort(chi.URLParam(r, "uploadId"), currentUser(r).ID)
	if ok {
		s.Tasks.FinishStream(chi.URLParam(r, "uploadId"), context.Canceled)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": ok})
}

// ---------- Search / Favorites / Recent / Trash / Tasks ----------
