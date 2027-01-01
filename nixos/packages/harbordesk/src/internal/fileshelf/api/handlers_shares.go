package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
	"harbordesk/internal/httpx"
)

func shareUnlockCookie(token string) string {
	return "fs_share_" + token
}

type shareResponse struct {
	*store.Share
	URL   string `json:"url"`
	Label string `json:"label,omitempty"`
}

func (s *Server) shareBaseURL(drop bool) (string, error) {
	if drop && s.DropBaseURL != nil {
		if base, e := s.DropBaseURL(); base != "" || e != nil {
			return base, e
		}
	}
	if s.ShareBaseURL == nil {
		return "", nil
	}
	return s.ShareBaseURL()
}

func (s *Server) handleListShares(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	list, err := s.DB.ListShares(u.ID, u.Role == "admin")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	baseURL, err := s.shareBaseURL(false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取分享地址失败: "+err.Error())
		return
	}
	dropURL, err := s.shareBaseURL(true)
	if err != nil {
		writeError(w, 500, "读取投递地址失败")
		return
	}
	shares := make([]shareResponse, len(list))
	labels := map[int64]string{}
	if rows, err := s.DB.Reader().QueryContext(r.Context(), "SELECT share_id,label FROM share_limits WHERE label<>''"); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			var label string
			if rows.Scan(&id, &label) == nil {
				labels[id] = label
			}
		}
	}
	for i := range list {
		addr := baseURL
		if list[i].Collect {
			addr = dropURL
		}
		shares[i] = shareResponse{Share: &list[i], Label: labels[list[i].ID], URL: addr + "/s/" + list[i].Token}
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": shares})
}

func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MountID       int64  `json:"mountId"`
		Path          string `json:"path"`
		Password      string `json:"password"`
		ExpireHours   int    `json:"expireHours"` // 0 = never
		Name          string
		Collect       bool
		MaxDownloads  int64
		AllowDownload *bool `json:"allowDownload"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	m, _, cleanRel, code, msg := s.resolveMountAccess(r, req.MountID, req.Path, false)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	stat, err := s.Storage.Stat(r.Context(), m, cleanRel)
	if err != nil {
		writeError(w, http.StatusNotFound, "文件不存在: "+err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = stat.Name
	}
	if len(name) > 512 || req.MaxDownloads < 0 || req.ExpireHours < 0 || req.ExpireHours > 87600 {
		writeError(w, 400, "名称、有效期或下载次数无效")
		return
	}
	if req.Collect && (!stat.IsDir || m.Kind != store.MountKindLocal || m.ReadOnly || !auth.CanWrite(currentAccess(r).Level(m, cleanRel)) || len(strings.TrimSpace(req.Password)) < 6 || req.ExpireHours == 0) {
		writeError(w, 400, "收集需选择可写本地目录，设置有效期和至少 6 位提取码")
		return
	}
	rawTok := make([]byte, 16)
	if _, err := rand.Read(rawTok); err != nil {
		writeError(w, http.StatusInternalServerError, "无法生成分享令牌")
		return
	}
	token := hex.EncodeToString(rawTok)

	var pwHash string
	if strings.TrimSpace(req.Password) != "" {
		pwHash, err = auth.HashPassword(strings.TrimSpace(req.Password))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	var exp *time.Time
	if req.ExpireHours > 0 {
		t := time.Now().Add(time.Duration(req.ExpireHours) * time.Hour)
		exp = &t
	}
	allowDl := true
	if req.AllowDownload != nil {
		allowDl = *req.AllowDownload
	}

	baseURL, err := s.shareBaseURL(req.Collect)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取分享地址失败: "+err.Error())
		return
	}
	sh, err := s.DB.CreateShare(&store.Share{
		Token:   token,
		UserID:  currentUser(r).ID,
		MountID: m.ID,
		RelPath: cleanRel,
		Name:    name, Collect: req.Collect, MaxDownloads: req.MaxDownloads,
		IsDir:         stat.IsDir,
		PasswordHash:  pwHash,
		AllowDownload: allowDl && !req.Collect,
		ExpiresAt:     exp,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"share": shareResponse{Share: sh, URL: baseURL + "/s/" + sh.Token}})
}

func (s *Server) handleDeleteShare(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	sh, err := s.DB.GetShareByID(id)
	if err != nil || sh == nil {
		writeError(w, http.StatusNotFound, "分享不存在")
		return
	}
	u := currentUser(r)
	if u.Role != "admin" && sh.UserID != u.ID {
		writeError(w, http.StatusForbidden, "无权删除此分享")
		return
	}
	if sh.Collect && s.Cfg.ConfigDir != "" {
		if entries, err := os.ReadDir(s.inbox(id)); err == nil && len(entries) > 0 {
			writeError(w, 409, "请先处理待审核的投递文件")
			return
		}
	}
	if err := s.DB.DeleteShare(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- Public Share Access (Local, SMB, and 115 with 302 Direct Download!) ----------

type activeShare struct {
	*store.Share
	access auth.Access
}

func (s *Server) loadActiveShare(token string) (*activeShare, *store.Mount, int, string) {
	sh, err := s.DB.GetShareByToken(token)
	if err != nil || sh == nil {
		return nil, nil, http.StatusNotFound, "分享链接不存在或已失效"
	}
	var starts int64
	if err := s.DB.Reader().QueryRow("SELECT coalesce((SELECT starts FROM share_policy WHERE share_id=?),0)", sh.ID).Scan(&starts); err != nil || time.Now().Unix() < starts {
		return nil, nil, 403, "分享尚未开放"
	}
	if sh.Paused {
		return nil, nil, 410, "该分享已暂停"
	}
	if sh.ExpiresAt != nil && time.Now().After(*sh.ExpiresAt) {
		return nil, nil, http.StatusGone, "该分享链接已过期"
	}
	m, err := s.DB.GetMountByID(sh.MountID)
	if err != nil || m == nil {
		return nil, nil, http.StatusNotFound, "目标存储卷不可用"
	}
	owner, err := s.DB.GetUserByID(sh.UserID)
	if err != nil || owner == nil {
		return nil, nil, http.StatusNotFound, "分享不可用"
	}
	access := s.Auth.AccessFor(owner)
	if !auth.CanRead(access.Level(m, sh.RelPath)) {
		return nil, nil, http.StatusForbidden, "分享权限已失效"
	}
	return &activeShare{sh, access}, m, 0, ""
}

func (s *Server) recordShareLease(shareID int64, targetRel string, r *http.Request) {
	key := strconv.FormatInt(shareID, 10) + "|" + httpx.ClientIP(r) + "|" + fsops.NormalizeRel(targetRel)
	now := time.Now()
	s.shareLeaseMu.Lock()
	if s.shareLeases == nil {
		s.shareLeases = make(map[string]time.Time)
	}
	if len(s.shareLeases) >= 256 {
		for k, exp := range s.shareLeases {
			if now.After(exp) {
				delete(s.shareLeases, k)
			}
		}
	}
	s.shareLeases[key] = now.Add(15 * time.Minute)
	s.shareLeaseMu.Unlock()
}

func (s *Server) hasShareLease(shareID int64, targetRel string, r *http.Request) bool {
	key := strconv.FormatInt(shareID, 10) + "|" + httpx.ClientIP(r) + "|" + fsops.NormalizeRel(targetRel)
	now := time.Now()
	s.shareLeaseMu.Lock()
	exp, ok := s.shareLeases[key]
	if ok && now.After(exp) {
		delete(s.shareLeases, key)
		ok = false
	}
	s.shareLeaseMu.Unlock()
	return ok
}

func isTrashRelPath(rel string) bool {
	clean := fsops.NormalizeRel(rel)
	if clean == "" {
		return false
	}
	for _, seg := range strings.Split(clean, "/") {
		if strings.EqualFold(seg, fsops.TrashDirName) {
			return true
		}
	}
	return false
}

func (s *Server) shareTargetRel(sh *activeShare, sub string) string {
	base := fsops.NormalizeRel(sh.RelPath)
	if !sh.IsDir {
		return base
	}
	cleanSub := fsops.NormalizeRel(sub)
	if cleanSub == "" {
		return base
	}
	if base == "" {
		return cleanSub
	}
	return base + "/" + cleanSub
}

func (s *Server) isShareUnlocked(r *http.Request, sh *activeShare) bool {
	if !sh.HasPassword {
		return true
	}
	c, err := r.Cookie(shareUnlockCookie(sh.Token))
	if err != nil || c.Value == "" {
		return false
	}
	return s.Auth.ValidShareToken(c.Value, sh.Share)
}

func (s *Server) handlePublicShareInfo(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	sh, m, code, msg := s.loadActiveShare(token)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	unlocked := s.isShareUnlocked(r, sh)
	if !unlocked {
		writeJSON(w, http.StatusOK, map[string]any{
			"share": map[string]any{
				"token":         sh.Token,
				"name":          sh.Name,
				"isDir":         sh.IsDir,
				"hasPassword":   sh.HasPassword,
				"allowDownload": sh.AllowDownload,
				"expiresAt":     sh.ExpiresAt,
			},
			"unlocked": false,
		})
		return
	}
	lim, _ := s.limits(sh.ID)
	var size int64
	var kind, ext string
	if stat, err := s.Storage.Stat(r.Context(), m, sh.RelPath); err == nil {
		size = stat.Size
		kind = stat.Kind
		ext = stat.Ext
	}
	s.DB.IncrementShareViews(sh.ID)
	s.shareEvent(r, sh.ID, "访问")
	if sh.Collect {
		writeJSON(w, 200, map[string]any{"unlocked": true, "share": map[string]any{"name": sh.Name, "note": lim.Note, "collect": true, "isDir": true}})
		return
	}
	redirect302 := m.Kind == store.MountKind115 && m.Parse115Config().Redirect302
	publicShare := map[string]any{
		"note": lim.Note, "zip": m.Kind == store.MountKindLocal && lim.Budget == 0,
		"token":         sh.Token,
		"name":          sh.Name,
		"isDir":         sh.IsDir,
		"hasPassword":   sh.HasPassword,
		"allowDownload": sh.AllowDownload,
		"collect":       sh.Collect,
		"expiresAt":     sh.ExpiresAt,
		"views":         sh.Views,
		"downloads":     sh.Downloads,
		"maxDownloads":  sh.MaxDownloads,
		"createdAt":     sh.CreatedAt,
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"share":       publicShare,
		"unlocked":    unlocked,
		"size":        size,
		"kind":        kind,
		"ext":         ext,
		"mountKind":   m.Kind,
		"redirect302": redirect302,
	})
}

func (s *Server) handlePublicShareUnlock(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if !s.allowAuthAttempt(r, "share", token) {
		writeError(w, http.StatusTooManyRequests, "解锁请求过于频繁")
		return
	}
	if allowed, _ := s.authLimiter.AllowAccount("share", token); !allowed {
		writeError(w, http.StatusTooManyRequests, "提取码错误次数过多，请稍后再试")
		return
	}
	sh, _, code, msg := s.loadActiveShare(token)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "参数错误")
		return
	}
	if sh.HasPassword && !auth.CheckPassword(sh.PasswordHash, strings.TrimSpace(req.Password)) {
		s.authLimiter.RecordAccountFailure("share", token)
		s.shareEvent(r, sh.ID, "解锁失败")
		var n int
		if s.ShareAlert != nil && s.DB.Reader().QueryRow("SELECT count(*) FROM share_events WHERE share_id=? AND action LIKE '解锁失败%' AND at>datetime('now','-10 minutes')", sh.ID).Scan(&n) == nil && n == 3 {
			s.ShareAlert(sh.ID)
		}
		writeError(w, http.StatusUnauthorized, "提取码错误")
		return
	}
	s.authLimiter.ResetAccountFailure("share", token)
	signed, err := s.Auth.IssueShareToken(sh.Share)
	if err != nil {
		writeError(w, 500, "无法签发分享授权")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     shareUnlockCookie(sh.Token),
		Value:    signed,
		Path:     "/api/public/shares/" + sh.Token,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.Auth.CookieSecure || r.TLS != nil,
		MaxAge:   86400,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"unlocked": true})
}

func (s *Server) handlePublicShareList(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	sh, m, code, msg := s.loadActiveShare(token)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if sh.Collect || !s.isShareUnlocked(r, sh) {
		writeError(w, http.StatusUnauthorized, "请先输入提取码")
		return
	}
	if !sh.IsDir {
		writeError(w, http.StatusBadRequest, "该分享为单个文件")
		return
	}
	cleanSub := fsops.NormalizeRel(r.URL.Query().Get("sub"))
	targetRel := s.shareTargetRel(sh, cleanSub)
	if !auth.CanRead(sh.access.Level(m, targetRel)) {
		http.NotFound(w, r)
		return
	}
	items, err := s.Storage.ListDir(r.Context(), m, targetRel, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Strip the shared base prefix so public recipients only see paths relative to the share root
	basePrefix := fsops.NormalizeRel(sh.RelPath)
	visible := items[:0]
	for _, it := range items {
		if auth.CanRead(sh.access.Level(m, it.RelPath)) {
			visible = append(visible, it)
		}
	}
	items = visible
	for i := range items {
		if basePrefix != "" {
			items[i].RelPath = strings.TrimPrefix(items[i].RelPath, basePrefix+"/")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "sub": cleanSub})
}

// isContinuationRange reports whether an HTTP Range header requests a single
// byte offset strictly greater than 0 (e.g. "bytes=1024-2047" or "bytes=1024-").
// Multi-range requests (containing ',') are never treated as continuations.
func isContinuationRange(raw string) bool {
	s := strings.TrimSpace(raw)
	if len(s) < 6 || !strings.EqualFold(s[:6], "bytes=") {
		return false
	}
	spec := strings.TrimSpace(s[6:])
	if strings.Contains(spec, ",") {
		return false
	}
	startStr, _, ok := strings.Cut(spec, "-")
	if !ok || startStr == "" {
		return false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	return err == nil && start > 0
}

// handlePublicShareRaw streams or 302-redirects shared files (supports 115 302 direct download!).
func (s *Server) handlePublicShareRaw(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	sh, m, code, msg := s.loadActiveShare(token)
	if code != 0 {
		writeError(w, code, msg)
		return
	}
	if sh.Collect || !s.isShareUnlocked(r, sh) {
		writeError(w, http.StatusUnauthorized, "请先输入提取码")
		return
	}
	download := r.URL.Query().Get("download") == "1"
	forceProxy := r.URL.Query().Get("proxy") == "1"
	if download && !sh.AllowDownload {
		writeError(w, http.StatusForbidden, "此分享仅允许在线预览，禁止下载")
		return
	}

	targetRel := s.shareTargetRel(sh, r.URL.Query().Get("sub"))
	if isTrashRelPath(targetRel) || !auth.CanRead(sh.access.Level(m, targetRel)) {
		http.NotFound(w, r)
		return
	}
	if !download && !s.previewAllowed(sh.ID, targetRel) {
		writeError(w, 403, "此类型不允许预览")
		return
	}
	limits, e := s.limits(sh.ID)
	if e != nil {
		writeError(w, 500, "读取限额失败")
		return
	}
	if limits.Budget > 0 && limits.Used >= limits.Budget {
		writeError(w, 429, "分享流量已用完")
		return
	}
	if sh.MaxDownloads > 0 || limits.Rate > 0 || limits.Budget > 0 {
		forceProxy = true
	}
	target, err := s.Storage.ResolveDownload(r.Context(), m, targetRel, r.UserAgent(), forceProxy)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if limits.Budget > 0 && r.Method == "GET" && r.Header.Get("Range") == "" && target.Size > limits.Budget-limits.Used {
		if target.Stream != nil {
			target.Stream.Close()
		}
		writeError(w, 429, "剩余流量不足")
		return
	}
	// Count raw GETs too for capped links: omitting download=1 must not bypass a quota.
	// Skip incrementing on single non-initial Range requests (start > 0) ONLY when
	// the link is uncapped or the same client already reserved an active download lease.
	if r.Method == "GET" && (download || sh.MaxDownloads > 0) {
		if isContinuationRange(r.Header.Get("Range")) && (sh.MaxDownloads == 0 || s.hasShareLease(sh.ID, targetRel, r)) {
			// Continuation chunk for an already-reserved download.
		} else {
			if !s.reserveDownload(sh.ID) {
				if target.Stream != nil {
					target.Stream.Close()
				}
				writeError(w, 429, "下载次数已用完或分享已暂停")
				return
			}
			if sh.MaxDownloads > 0 {
				s.recordShareLease(sh.ID, targetRel, r)
			}
			s.shareEvent(r, sh.ID, "下载")
		}
	}
	if limits.Rate > 0 || limits.Budget > 0 {
		w = &budgetWriter{w, s, sh.ID, limits, time.Now(), r.Context(), 0}
	}
	s.Storage.ServeDownload(w, r, target, download)
}

func (s *Server) handlePublicShareThumb(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	sh, m, code, _ := s.loadActiveShare(token)
	if code != 0 || sh.Collect || !s.isShareUnlocked(r, sh) || !s.previewAllowed(sh.ID, s.shareTargetRel(sh, r.URL.Query().Get("sub"))) {
		http.NotFound(w, r)
		return
	}
	if m.Kind != store.MountKindLocal && m.Kind != "" {
		http.NotFound(w, r)
		return
	}
	targetRel := s.shareTargetRel(sh, r.URL.Query().Get("sub"))
	if !auth.CanRead(sh.access.Level(m, targetRel)) {
		http.NotFound(w, r)
		return
	}
	full, _, err := fsops.SafeJoin(m.Path, targetRel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	kind, _, _, _ := fsops.ClassifyFile(filepath.Base(full), false)
	tp, err := s.Preview.GetThumbnail(r.Context(), full, kind)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, tp)
}
