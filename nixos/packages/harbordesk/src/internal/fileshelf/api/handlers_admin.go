package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/config"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/smbclient"
	"harbordesk/internal/fileshelf/store"
)

type adminMountView struct {
	store.Mount
	Meta map[string]any `json:"meta"`
}

func (s *Server) handleAdminListMounts(w http.ResponseWriter, r *http.Request) {
	list, err := s.DB.ListMounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]adminMountView, 0, len(list))
	for _, m := range list {
		out = append(out, adminMountView{Mount: m, Meta: m.PublicMeta()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"mounts": out})
}

type mountPayload struct {
	Name      string                `json:"name"`
	Slug      string                `json:"slug"`
	Kind      string                `json:"kind"` // local | 115 | smb
	Path      string                `json:"path"`
	ReadOnly  bool                  `json:"readOnly"`
	Config115 *store.MountConfig115 `json:"config115,omitempty"`
	ConfigSMB *store.MountConfigSMB `json:"configSmb,omitempty"`
}

func (s *Server) handleAdminCreateMount(w http.ResponseWriter, r *http.Request) {
	var req mountPayload
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "挂载卷名称不能为空")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = store.MountKindLocal
	}
	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = config.SanitizeSlug(req.Name)
	} else {
		if config.SanitizeSlug(slug) != strings.ToLower(slug) {
			writeError(w, 400, "挂载别名仅支持英文字母、数字、下划线和连字符")
			return
		}
		slug = config.SanitizeSlug(slug)
	}

	var storedPath, configJSON string
	switch kind {
	case store.MountKindLocal:
		req.Path = strings.TrimSpace(req.Path)
		if req.Path == "" {
			writeError(w, http.StatusBadRequest, "本地目录路径不能为空")
			return
		}
		absPath, err := filepath.Abs(req.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, "无效路径")
			return
		}
		fi, err := os.Stat(absPath)
		if err != nil || !fi.IsDir() {
			writeError(w, http.StatusBadRequest, "路径不存在或不是目录: "+absPath)
			return
		}
		storedPath = absPath
		configJSON = "{}"

	case store.MountKind115:
		if req.Config115 == nil || strings.TrimSpace(req.Config115.Cookie) == "" {
			writeError(w, http.StatusBadRequest, "请先通过扫码登录或粘贴 115 Cookie")
			return
		}
		cfg := *req.Config115
		cfg.Cookie = strings.TrimSpace(cfg.Cookie)
		if cfg.RootCID == "" {
			cfg.RootCID = "0"
		}
		// Always verify 115 cookie server-side even if client supplied accountId.
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		acc, err := s.Storage.Pan115.Account(ctx, cfg.Cookie)
		cancel()
		if err != nil {
			writeError(w, http.StatusBadRequest, "115 Cookie 验证失败: "+err.Error())
			return
		}
		cfg.AccountID = acc.ID
		cfg.AccountName = acc.Name
		raw, _ := json.Marshal(cfg)
		configJSON = string(raw)
		storedPath = fmt.Sprintf("115://%s/%s", slug, cfg.RootCID)

	case store.MountKindSMB:
		if req.ConfigSMB == nil || strings.TrimSpace(req.ConfigSMB.Host) == "" || strings.TrimSpace(req.ConfigSMB.Share) == "" {
			writeError(w, http.StatusBadRequest, "请填写 SMB 服务器地址和共享名称")
			return
		}
		cfg := *req.ConfigSMB
		cfg.Host = strings.TrimSpace(cfg.Host)
		cfg.Share = strings.TrimSpace(cfg.Share)
		if cfg.Port <= 0 {
			cfg.Port = 445
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		conn, err := smbclient.Dial(ctx, cfg)
		defer cancel()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		conn.Close()
		raw, _ := json.Marshal(cfg)
		configJSON = string(raw)
		storedPath = fmt.Sprintf("smb://%s:%d/%s/%s", cfg.Host, cfg.Port, cfg.Share, strings.Trim(cfg.BasePath, "/"))

	default:
		writeError(w, http.StatusBadRequest, "不支持的挂载类型: "+kind)
		return
	}

	create := s.DB.CreateMountWithKind
	if strings.TrimSpace(req.Slug) == "" {
		create = s.DB.CreateAutoMount
	}
	m, err := create(req.Name, slug, kind, storedPath, configJSON, req.ReadOnly)
	if err != nil {
		writeError(w, http.StatusConflict, "挂载卷创建失败（别名或路径可能已存在）: "+err.Error())
		return
	}
	s.scheduleMountReindex(currentUser(r).ID, m)
	writeJSON(w, http.StatusOK, map[string]any{"mount": adminMountView{Mount: *m, Meta: m.PublicMeta()}})
}

func (s *Server) handleAdminUpdateMount(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	existing, err := s.DB.GetMountByID(id)
	if err != nil || existing == nil {
		writeError(w, http.StatusNotFound, "挂载卷不存在")
		return
	}
	var req mountPayload
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = existing.Name
	}
	slug := existing.Slug
	if rawSlug := strings.TrimSpace(req.Slug); rawSlug != "" {
		if config.SanitizeSlug(rawSlug) != strings.ToLower(rawSlug) {
			writeError(w, http.StatusBadRequest, "挂载别名仅支持英文字母、数字、下划线和连字符")
			return
		}
		slug = config.SanitizeSlug(rawSlug)
	}
	storedPath := existing.Path
	configJSON := existing.ConfigJSON

	switch existing.Kind {
	case store.MountKind115:
		cfg := existing.Parse115Config()
		oldCookie := cfg.Cookie
		if req.Config115 != nil {
			if newCookie := strings.TrimSpace(req.Config115.Cookie); newCookie != "" && newCookie != cfg.Cookie {
				ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
				acc, verr := s.Storage.Pan115.Account(ctx, newCookie)
				cancel()
				if verr != nil {
					writeError(w, http.StatusBadRequest, "115 Cookie 验证失败: "+verr.Error())
					return
				}
				cfg.Cookie = newCookie
				cfg.AccountID = acc.ID
				cfg.AccountName = acc.Name
			}
			if req.Config115.RootCID != "" {
				cfg.RootCID = req.Config115.RootCID
			}
			cfg.Redirect302 = req.Config115.Redirect302
		}
		if oldCookie != "" {
			s.Storage.Pan115.InvalidateCache(oldCookie)
		}
		raw, _ := json.Marshal(cfg)
		configJSON = string(raw)
		storedPath = fmt.Sprintf("115://%s/%s", slug, cfg.RootCID)

	case store.MountKindSMB:
		cfg := existing.ParseSMBConfig()
		previous := cfg
		passwordProvided := false
		if req.ConfigSMB != nil {
			if req.ConfigSMB.Host != "" {
				cfg.Host = strings.TrimSpace(req.ConfigSMB.Host)
			}
			if req.ConfigSMB.Port > 0 {
				cfg.Port = req.ConfigSMB.Port
			}
			if req.ConfigSMB.Share != "" {
				cfg.Share = strings.TrimSpace(req.ConfigSMB.Share)
			}
			cfg.Username = req.ConfigSMB.Username
			cfg.Domain = req.ConfigSMB.Domain
			cfg.BasePath = req.ConfigSMB.BasePath
			if req.ConfigSMB.Password != "" {
				cfg.Password = req.ConfigSMB.Password
				passwordProvided = true
			} else if cfg.Host != previous.Host || cfg.Port != previous.Port || cfg.Username != previous.Username || cfg.Domain != previous.Domain {
				cfg.Password = ""
			}
		}
		if cfg.Port <= 0 {
			cfg.Port = 445
		}
		connChanged := cfg.Host != previous.Host ||
			cfg.Port != previous.Port ||
			cfg.Share != previous.Share ||
			cfg.Username != previous.Username ||
			cfg.Domain != previous.Domain ||
			cfg.BasePath != previous.BasePath ||
			passwordProvided
		if connChanged {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			conn, derr := smbclient.Dial(ctx, cfg)
			cancel()
			if derr != nil {
				writeError(w, http.StatusBadRequest, derr.Error())
				return
			}
			conn.Close()
		}
		raw, _ := json.Marshal(cfg)
		configJSON = string(raw)
		storedPath = fmt.Sprintf("smb://%s:%d/%s/%s", cfg.Host, cfg.Port, cfg.Share, strings.Trim(cfg.BasePath, "/"))

	default:
		if strings.TrimSpace(req.Path) != "" {
			absPath, err := filepath.Abs(strings.TrimSpace(req.Path))
			if err != nil {
				writeError(w, http.StatusBadRequest, "无效路径")
				return
			}
			if fi, err := os.Stat(absPath); err != nil || !fi.IsDir() {
				writeError(w, http.StatusBadRequest, "路径不存在或不是目录")
				return
			}
			storedPath = absPath
		}
	}

	m, err := s.DB.UpdateMountWithKind(id, name, slug, existing.Kind, storedPath, configJSON, req.ReadOnly)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Storage.InvalidateMount(id)
	if s.Indexer != nil {
		s.Indexer.DeleteMount(id)
	}
	if m.Kind == store.MountKind115 {
		if cookie := m.Parse115Config().Cookie; cookie != "" {
			s.Storage.Pan115.InvalidateCache(cookie)
		}
	}
	s.scheduleMountReindex(currentUser(r).ID, m)
	writeJSON(w, http.StatusOK, map[string]any{"mount": adminMountView{Mount: *m, Meta: m.PublicMeta()}})
}

func (s *Server) handleAdminDeleteMount(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	existing, _ := s.DB.GetMountByID(id)
	if err := s.DB.DeleteMount(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Storage.InvalidateMount(id)
	if s.Indexer != nil {
		s.Indexer.DeleteMount(id)
	}
	if existing != nil && existing.Kind == store.MountKind115 {
		if cookie := existing.Parse115Config().Cookie; cookie != "" {
			s.Storage.Pan115.InvalidateCache(cookie)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) scheduleMountReindex(userID int64, m *store.Mount) {
	if s.Indexer == nil || m == nil {
		return
	}
	mountCopy := *m
	if s.Tasks != nil {
		s.Tasks.Start(userID, "index", "重建索引 · "+mountCopy.Name, mountCopy.Slug, func(ctx context.Context, update func(done, total int64)) error {
			var seen int64
			return s.Indexer.ReindexMount(ctx, &mountCopy, func(n int64) {
				seen += n
				if update != nil {
					update(seen, seen+10)
				}
			})
		})
		return
	}
	_ = s.Indexer.ReindexMount(context.Background(), &mountCopy, nil)
}

// ---------- 115 QR Login, Cookie Verify & Directory Picker ----------

func (s *Server) handleAdmin115QRStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientType string `json:"clientType"`
	}
	_ = readJSON(w, r, &req)
	sess, err := s.Storage.Pan115QR.Start(r.Context(), req.ClientType)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleAdmin115QRStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	sessionID := chi.URLParam(r, "sessionId")
	status, cookie, err := s.Storage.Pan115QR.Poll(r.Context(), sessionID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	resp := map[string]any{"status": status}
	if status == "authorized" && cookie != "" {
		resp["cookie"] = cookie
		if acc, aerr := s.Storage.Pan115.Account(r.Context(), cookie); aerr == nil {
			resp["account"] = acc
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAdmin115Verify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cookie string `json:"cookie"`
	}
	if err := readJSON(w, r, &req); err != nil || strings.TrimSpace(req.Cookie) == "" {
		writeError(w, http.StatusBadRequest, "请提供 115 Cookie")
		return
	}
	acc, err := s.Storage.Pan115.Account(r.Context(), strings.TrimSpace(req.Cookie))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": acc})
}

func (s *Server) handleAdmin115Dirs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cookie string `json:"cookie"`
		CID    string `json:"cid"`
	}
	if err := readJSON(w, r, &req); err != nil || strings.TrimSpace(req.Cookie) == "" {
		writeError(w, http.StatusBadRequest, "缺少 115 Cookie")
		return
	}
	if req.CID == "" {
		req.CID = "0"
	}
	entries, err := s.Storage.Pan115.ListCID(r.Context(), strings.TrimSpace(req.Cookie), req.CID, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	dirs := make([]map[string]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir {
			dirs = append(dirs, map[string]string{"id": e.ID, "name": e.Name})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dirs": dirs})
}

// ---------- SMB Connection Test ----------

func (s *Server) handleAdminSMBTest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		store.MountConfigSMB
		MountID int64 `json:"mountId"`
	}
	if err := readJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	cfg := input.MountConfigSMB
	if cfg.Port <= 0 {
		cfg.Port = 445
	}
	if input.MountID > 0 && cfg.Password == "" {
		saved, err := s.DB.GetMountByID(input.MountID)
		if err != nil || saved == nil || saved.Kind != store.MountKindSMB {
			writeError(w, 400, "SMB 挂载卷不存在")
			return
		}
		previous := saved.ParseSMBConfig()
		if cfg.Host == previous.Host && cfg.Port == previous.Port && cfg.Username == previous.Username && cfg.Domain == previous.Domain {
			cfg.Password = previous.Password
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	conn, err := smbclient.Dial(ctx, cfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	defer conn.Close()
	if _, err := conn.Stat(""); err != nil {
		writeError(w, http.StatusBadRequest, "共享子目录不存在或无权访问: "+err.Error())
		return
	}
	disk := conn.StatDisk()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "disk": disk})
}

// ---------- Users & Permissions ----------

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.DB.ListUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 2 || len(req.Password) < 6 {
		writeError(w, http.StatusBadRequest, "用户名至少 2 位，密码至少 6 位")
		return
	}
	role := "user"
	if req.Role == "admin" {
		role = "admin"
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, err := s.DB.CreateUser(req.Username, hash, role)
	if err != nil {
		writeError(w, http.StatusConflict, "用户名已存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleAdminResetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "无效的用户 ID")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil || len(req.Password) < 6 {
		writeError(w, http.StatusBadRequest, "新密码至少 6 位")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.DB.UpdateUserPassword(id, hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "用户不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.WebDAV != nil {
		s.WebDAV.InvalidateUser(id)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if currentUser(r).ID == id {
		writeError(w, http.StatusBadRequest, "不能删除当前登录账号")
		return
	}
	if err := s.DB.DeleteUser(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminListPermissions(w http.ResponseWriter, r *http.Request) {
	perms, err := s.DB.ListAllPermissions()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"permissions": perms})
}

func (s *Server) handleAdminSetPermission(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID  int64  `json:"userId"`
		MountID int64  `json:"mountId"`
		SubPath string `json:"subPath"`
		Level   string `json:"level"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	if req.Level != auth.LevelNone && req.Level != auth.LevelRO && req.Level != auth.LevelRW {
		writeError(w, http.StatusBadRequest, "权限级别必须是 none / ro / rw")
		return
	}
	if err := s.DB.SetPermission(req.UserID, req.MountID, fsops.NormalizeRel(req.SubPath), req.Level); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminDeletePermission(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err := s.DB.DeletePermission(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
