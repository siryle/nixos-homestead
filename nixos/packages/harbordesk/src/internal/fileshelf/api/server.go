package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/config"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/index"
	"harbordesk/internal/fileshelf/preview"
	"harbordesk/internal/fileshelf/storage"
	"harbordesk/internal/fileshelf/store"
	"harbordesk/internal/fileshelf/tasks"
	"harbordesk/internal/fileshelf/webdav"
	"harbordesk/internal/httpx"
)

const Version = "1.6.6"

type ctxKey string

const ctxUserKey ctxKey = "user"
const ctxAccessKey ctxKey = "access"

type Server struct {
	Cfg          *config.Config
	DB           *store.DB
	Auth         *auth.Service
	Storage      *storage.Manager
	Uploads      *fsops.UploadManager
	Tasks        *tasks.Manager
	Indexer      *index.Indexer
	Preview      *preview.Service
	WebDAV       *webdav.Server
	WebFS        fs.FS
	ShareBaseURL func() (string, error)
	DropBaseURL  func() (string, error)
	ShareAlert   func(int64)
	setupMu      sync.Mutex
	authLimiter  *auth.AttemptLimiter
	shareLeaseMu sync.Mutex
	shareLeases  map[string]time.Time
	zipSem       chan struct{}
}

func NewServer(cfg *config.Config, db *store.DB, webFS fs.FS) *Server {
	db.SetConfigKey(cfg.Secret)
	authSvc := auth.New(db, cfg.Secret)
	st := storage.NewManager()
	st.UploadTmpDir = cfg.UploadTmpDir
	limiter := auth.NewAttemptLimiter()
	indexDBPath := cfg.SearchIndexDBPath
	if indexDBPath == "" {
		if cfg.CacheDir != "" {
			indexDBPath = filepath.Join(filepath.Dir(cfg.CacheDir), "search-index.db")
		} else {
			indexDBPath = ":memory:"
		}
	}
	searchDB, err := index.OpenSearchDBRecover(indexDBPath)
	if err != nil {
		log.Printf("[fileshelf] warning: failed to open search index DB %q (%v); falling back to in-memory index", indexDBPath, err)
		searchDB, _ = index.OpenSearchDB(":memory:")
	}
	indexer := index.NewWithSearchDB(db, searchDB, st)
	indexer.SetSkipPaths(cfg.ConfigDir, cfg.CacheDir, cfg.UploadTmpDir)
	wd := webdav.New(db, authSvc, st, limiter)
	wd.Hooks = webdav.IndexHooks{
		OnUpsert: func(_ context.Context, m *store.Mount, relPath string, isDir bool, size, mtime int64) {
			if m == nil || relPath == "" {
				return
			}
			indexer.UpsertMeta(m.ID, relPath, path.Base(relPath), isDir, size, mtime)
		},
		OnDelete: func(mountID int64, relPath string) {
			indexer.DeleteSubtree(mountID, relPath)
		},
		OnRename: func(ctx context.Context, srcMount *store.Mount, srcRel string, dstMount *store.Mount, dstRel string) {
			if srcMount != nil && srcRel != "" {
				indexer.DeleteSubtree(srcMount.ID, srcRel)
			}
			if dstMount == nil || dstRel == "" {
				return
			}
			if dstMount.Kind == store.MountKindLocal || dstMount.Kind == "" {
				if err := indexer.UpsertLocalTree(ctx, dstMount.ID, dstMount.Path, dstRel); err == nil {
					return
				}
			}
			if it, err := st.Stat(ctx, dstMount, dstRel); err == nil && it != nil {
				indexer.UpsertMeta(dstMount.ID, dstRel, it.Name, it.IsDir, it.Size, it.ModTime.Unix())
			}
		},
	}
	return &Server{
		Cfg:         cfg,
		DB:          db,
		Auth:        authSvc,
		Storage:     st,
		Uploads:     fsops.NewUploadManager(cfg.UploadTmpDir),
		Tasks:       tasks.NewManager(),
		Indexer:     indexer,
		Preview:     preview.New(cfg.CacheDir),
		WebDAV:      wd,
		WebFS:       webFS,
		authLimiter: limiter,
		zipSem:      make(chan struct{}, 3),
	}
}

func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	if s.Preview != nil {
		s.Preview.Close()
	}
	if s.Indexer == nil {
		return nil
	}
	return s.Indexer.Close()
}

func init() {
	// chi rejects unregistered methods before the WebDAV handler can list files.
	for _, method := range []string{"PROPFIND", "PROPPATCH", "MKCOL", "MOVE", "COPY", "LOCK", "UNLOCK"} {
		chi.RegisterMethod(method)
	}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(corsMiddleware(s.Cfg.CORSOrigins))

	// WebDAV endpoint (Basic Auth handled inside WebDAV handler)
	r.Handle("/dav", s.WebDAV)
	r.Handle("/dav/*", s.WebDAV)

	r.Route("/api", func(api chi.Router) {
		// Public endpoints
		api.Get("/system/info", s.handleSystemInfo)
		api.Post("/auth/setup", s.handleSetup)
		api.Post("/auth/login", s.handleLogin)
		api.Post("/auth/logout", s.handleLogout)

		// Public share endpoints (supports 302 direct download for 115!)
		api.Route("/public/shares/{token}", func(ps chi.Router) {
			ps.Get("/", s.handlePublicShareInfo)
			ps.Post("/unlock", s.handlePublicShareUnlock)
			ps.Post("/collect", s.collectUpload)
			ps.Get("/list", s.handlePublicShareList)
			ps.Get("/raw", s.handlePublicShareRaw)
			ps.Get("/zip", s.publicBatch)
			ps.Head("/raw", s.handlePublicShareRaw)
			ps.Get("/thumb", s.handlePublicShareThumb)
		})

		// Authenticated endpoints
		api.Group(func(pr chi.Router) {
			pr.Use(s.requireAuth)

			pr.Get("/auth/me", s.handleMe)
			pr.Post("/auth/password", s.handleChangePassword)
			pr.Get("/auth/totp/status", s.handleTOTPStatus)
			pr.Post("/auth/totp/setup", s.handleTOTPSetup)
			pr.Get("/auth/totp/qr", s.handleTOTPQR)
			pr.Post("/auth/totp/enable", s.handleTOTPEnable)
			pr.Post("/auth/totp/disable", s.handleTOTPDisable)
			pr.Post("/auth/totp/recovery/regenerate", s.handleTOTPRecoveryRegenerate)
			pr.Get("/auth/webdav-passwords", s.handleListWebDAVPasswords)
			pr.Post("/auth/webdav-passwords", s.handleCreateWebDAVPassword)
			pr.Delete("/auth/webdav-passwords/{id}", s.handleDeleteWebDAVPassword)
			pr.Get("/mounts", s.handleListMounts)

			// Files
			pr.Get("/files", s.handleListFiles)
			pr.Get("/files/storage/analyze", s.handleAnalyzeStorage)
			pr.Get("/files/content", s.handleReadText)
			pr.Put("/files/content", s.handleSaveText)
			pr.Get("/files/vsdx", s.handleParseVSDX)
			pr.Get("/files/archive/list", s.handleArchiveList)
			pr.Get("/files/raw", s.handleRawFile)
			pr.Head("/files/raw", s.handleRawFile)
			pr.Get("/files/audio", s.handlePlayableAudio)
			pr.Head("/files/audio", s.handlePlayableAudio)
			pr.Get("/files/video", s.handlePlayableVideo)
			pr.Head("/files/video", s.handlePlayableVideo)
			pr.Get("/files/thumb", s.handleThumb)
			pr.Post("/files/mkdir", s.handleMkdir)
			pr.Post("/files/touch", s.handleTouch)
			pr.Post("/files/rename", s.handleRename)
			pr.Post("/files/copy", s.handleCopy)
			pr.Post("/files/move", s.handleMove)
			pr.Post("/files/delete", s.handleDelete)
			pr.Post("/files/zip", s.handleZipDownload)
			pr.Post("/files/extract", s.handleExtract)

			// Chunked Uploads
			pr.Post("/upload/init", s.handleUploadInit)
			pr.Put("/upload/chunk/{uploadId}/{index}", s.handleUploadChunk)
			pr.Post("/upload/complete", s.handleUploadComplete)
			pr.Delete("/upload/{uploadId}", s.handleUploadAbort)

			// Search, Favorites, Recent
			pr.Get("/search", s.handleSearch)
			pr.Post("/search/reindex", s.handleReindex)
			pr.Get("/favorites", s.handleListFavorites)
			pr.Post("/favorites/toggle", s.handleToggleFavorite)
			pr.Get("/recent", s.handleListRecent)

			// Trash
			pr.Get("/trash", s.handleListTrash)
			pr.Post("/trash/{id}/restore", s.handleRestoreTrash)
			pr.Delete("/trash/{id}", s.handlePurgeTrashItem)
			pr.Delete("/trash", s.handleEmptyTrash)

			// Tasks
			pr.Get("/tasks", s.handleListTasks)
			pr.Get("/tasks/stream", s.handleTasksSSE)
			pr.Post("/tasks/{id}/cancel", s.handleCancelTask)
			pr.Delete("/tasks/finished", s.handleClearFinishedTasks)

			// Shares management
			pr.Get("/shares", s.handleListShares)
			pr.Post("/shares", s.handleCreateShare)
			pr.Get("/shares/{id}/events", s.shareControls)
			pr.Get("/shares/{id}/policy", s.shareControls)
			pr.Post("/shares/{id}/pause", s.shareControls)
			pr.Delete("/shares/{id}", s.handleDeleteShare)

			// Admin routes
			pr.Group(func(adm chi.Router) {
				adm.Use(s.requireAdmin)
				adm.Get("/admin/mounts", s.handleAdminListMounts)
				adm.Post("/admin/mounts", s.handleAdminCreateMount)
				adm.Put("/admin/mounts/{id}", s.handleAdminUpdateMount)
				adm.Delete("/admin/mounts/{id}", s.handleAdminDeleteMount)

				// 115 QR login, Cookie verify, folder picker
				adm.Post("/admin/115/qr/start", s.handleAdmin115QRStart)
				adm.Get("/admin/115/qr/{sessionId}/status", s.handleAdmin115QRStatus)
				adm.Post("/admin/115/verify", s.handleAdmin115Verify)
				adm.Post("/admin/115/dirs", s.handleAdmin115Dirs)

				// SMB connection test
				adm.Post("/admin/smb/test", s.handleAdminSMBTest)

				adm.Get("/admin/users", s.handleAdminListUsers)
				adm.Post("/admin/users", s.handleAdminCreateUser)
				adm.Put("/admin/users/{id}/password", s.handleAdminResetPassword)
				adm.Post("/admin/users/{id}/totp/reset", s.handleAdminResetTOTP)
				adm.Delete("/admin/users/{id}", s.handleAdminDeleteUser)

				adm.Get("/admin/permissions", s.handleAdminListPermissions)
				adm.Post("/admin/permissions", s.handleAdminSetPermission)
				adm.Delete("/admin/permissions/{id}", s.handleAdminDeletePermission)
			})
		})
	})

	if s.WebFS != nil {
		r.NotFound(s.serveSPA)
	}

	return r
}

func corsMiddleware(allowed []string) func(http.Handler) http.Handler {
	allow := make(map[string]struct{}, len(allowed))
	for _, origin := range allowed {
		allow[origin] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			_, permitted := allow[origin]
			if permitted {
				w.Header().Add("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			}
			if r.Method == http.MethodOptions && permitted {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (s *Server) allowAuthAttempt(r *http.Request, scope, subject string) bool {
	return s.authLimiter.Allow(r, scope, subject)
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.Auth.AuthenticateRequest(r)
		if err != nil || u == nil {
			writeError(w, http.StatusUnauthorized, "未登录或会话已失效")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUserKey, u)
		ctx = context.WithValue(ctx, ctxAccessKey, s.Auth.AccessFor(u))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u == nil || u.Role != "admin" {
			writeError(w, http.StatusForbidden, "需要管理员权限")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func currentAccess(r *http.Request) auth.Access {
	a, _ := r.Context().Value(ctxAccessKey).(auth.Access)
	return a
}

func currentUser(r *http.Request) *store.User {
	u, _ := r.Context().Value(ctxUserKey).(*store.User)
	return u
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	httpx.WriteJSON(w, status, v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	httpx.WriteError(w, status, msg)
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	return dec.Decode(dst)
}

func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	cnt, _ := s.DB.CountUsers()
	info := map[string]any{
		"name":       "FileShelf",
		"needsSetup": cnt == 0,
	}
	if u, err := s.Auth.AuthenticateRequest(r); err == nil && u != nil {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		info["version"] = Version
		info["ffmpegAvailable"] = s.Preview.FFmpegAvailable()
		info["webdavEnabled"] = true
		info["webdavPath"] = "/dav"
		info["memAllocMB"] = int(ms.Alloc / (1024 * 1024))
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAttempt(r, "setup", "") {
		writeError(w, http.StatusTooManyRequests, "初始化请求过于频繁")
		return
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	cnt, err := s.DB.CountUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cnt > 0 {
		writeError(w, http.StatusConflict, "系统已完成初始化")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 2 || len(req.Password) < 6 {
		writeError(w, http.StatusBadRequest, "用户名至少 2 位，密码至少 6 位")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, err := s.DB.CreateUser(req.Username, hash, "admin")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tok, err := s.Auth.IssueToken(u, 7*24*time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "签发会话令牌失败")
		return
	}
	s.Auth.SetSessionCookie(w, r, tok)
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "token": tok})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTPCode string `json:"totpCode"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	lowerUser := strings.ToLower(strings.TrimSpace(req.Username))
	if !s.allowAuthAttempt(r, "login", lowerUser) {
		writeError(w, http.StatusTooManyRequests, "登录请求过于频繁")
		return
	}
	if allowed, _ := s.authLimiter.AllowAccount("login", lowerUser); !allowed {
		writeError(w, http.StatusTooManyRequests, "登录失败次数过多，请稍后再试")
		return
	}
	u, err := s.Auth.AuthenticateBasic(strings.TrimSpace(req.Username), req.Password)
	if err != nil || u == nil {
		s.authLimiter.RecordAccountFailure("login", lowerUser)
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	s.authLimiter.ResetAccountFailure("login", lowerUser)
	if u.TOTPEnabled {
		if allowed, _ := s.authLimiter.AllowAccount("totp", u.Username); !allowed {
			writeError(w, http.StatusTooManyRequests, "两步验证失败次数过多，请稍后再试")
			return
		}
		if strings.TrimSpace(req.TOTPCode) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":        "请输入两步验证码（或 8 位恢复码）",
				"totpRequired": true,
			})
			return
		}
		ok, _, terr := s.verifyUserTOTPOrRecovery(u, req.TOTPCode)
		if terr != nil {
			writeError(w, http.StatusInternalServerError, "校验两步验证失败")
			return
		}
		if !ok {
			s.authLimiter.RecordAccountFailure("totp", u.Username)
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":        "两步验证码或恢复码无效",
				"totpRequired": true,
			})
			return
		}
		s.authLimiter.ResetAccountFailure("totp", u.Username)
	}
	tok, err := s.Auth.IssueToken(u, 7*24*time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "签发会话令牌失败")
		return
	}
	s.Auth.SetSessionCookie(w, r, tok)
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "token": tok})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.Auth.RevokeRequestSession(r); err != nil {
		writeError(w, http.StatusInternalServerError, "注销会话失败")
		return
	}
	s.Auth.ClearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": currentUser(r)})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := readJSON(w, r, &req); err != nil || len(req.NewPassword) < 6 {
		writeError(w, http.StatusBadRequest, "新密码至少 6 位")
		return
	}
	u := currentUser(r)
	if !s.allowAuthAttempt(r, "password", u.Username) {
		writeError(w, http.StatusTooManyRequests, "请求过于频繁")
		return
	}
	if allowed, _ := s.authLimiter.AllowAccount("password", u.Username); !allowed {
		writeError(w, http.StatusTooManyRequests, "密码验证失败次数过多，请稍后再试")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.OldPassword) {
		s.authLimiter.RecordAccountFailure("password", u.Username)
		writeError(w, http.StatusForbidden, "原密码错误")
		return
	}
	s.authLimiter.ResetAccountFailure("password", u.Username)
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, 500, "密码保存失败")
		return
	}
	if err := s.DB.UpdateUserPassword(u.ID, hash); err != nil {
		writeError(w, 500, "密码保存失败")
		return
	}
	if s.WebDAV != nil {
		s.WebDAV.InvalidateUser(u.ID)
	}
	s.Auth.ClearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	clean := strings.TrimPrefix(r.URL.Path, "/")
	if clean == "" {
		clean = "index.html"
	}
	if f, err := s.WebFS.Open(clean); err == nil {
		fi, ferr := f.Stat()
		f.Close()
		if ferr == nil && !fi.IsDir() {
			http.FileServer(http.FS(s.WebFS)).ServeHTTP(w, r)
			return
		}
	}
	idx, err := fs.ReadFile(s.WebFS, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(idx)
}
