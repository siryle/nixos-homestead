package server

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"harbordesk/internal/httpx"
)

func sanitizeAuditClient(raw string) string {
	ip, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return ip.Unmap().String()
}

func sanitizeAuditPath(raw string) string {
	if idx := strings.IndexAny(raw, "?#"); idx >= 0 {
		raw = raw[:idx]
	}
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	var b strings.Builder
	b.Grow(min(len(raw), 128))
	for i := 0; i < len(raw) && b.Len() < 200; i++ {
		if c := raw[i]; c > 0x20 && c < 0x7f {
			b.WriteByte(c)
		}
	}
	cleaned := strings.TrimSpace(b.String())
	if !strings.HasPrefix(cleaned, "/") {
		return ""
	}
	return cleaned
}

func sanitizeAuditTarget(raw string) string {
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r > 0x20 && r < 0x7f && r != '\n' && r != '\r' {
			if b.Len() >= 120 {
				break
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sanitizeAuditTransferTarget(raw string) string {
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
			count++
		} else {
			b.WriteRune(r)
			count++
		}
		if count >= 512 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

type auditBodyPeek struct {
	io.Reader
	io.Closer
}

func normalizeAuditRel(raw string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	parts := make([]string, 0, 8)
	for _, p := range strings.Split(cleaned, "/") {
		p = strings.TrimSpace(p)
		if p == "" || p == "." {
			continue
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "/")
}

func (s *Server) formatAuditMountPath(mountID int64, rel string) string {
	name := ""
	if s.fsServer != nil && s.fsServer.DB != nil && mountID > 0 {
		if m, err := s.fsServer.DB.GetMountByID(mountID); err == nil && m != nil {
			name = strings.Trim(strings.TrimSpace(m.Name), "/")
		}
	}
	if name == "" && mountID > 0 {
		name = fmt.Sprintf("mount-%d", mountID)
	}
	clean := normalizeAuditRel(rel)
	if name == "" {
		if clean == "" {
			return "/"
		}
		return "/" + clean
	}
	if clean == "" {
		return "/" + name
	}
	return "/" + name + "/" + clean
}

func (s *Server) extractTransferAuditTarget(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var req struct {
		SrcMountID int64    `json:"srcMountId"`
		Paths      []string `json:"paths"`
		DstMountID int64    `json:"dstMountId"`
		DstPath    string   `json:"dstPath"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.Paths) == 0 {
		return ""
	}
	const maxShown = 3
	srcList := make([]string, 0, min(len(req.Paths), maxShown))
	for i, p := range req.Paths {
		if i >= maxShown {
			break
		}
		srcList = append(srcList, s.formatAuditMountPath(req.SrcMountID, p))
	}
	srcText := strings.Join(srcList, "、")
	if len(req.Paths) > maxShown {
		srcText += fmt.Sprintf(" 等 %d 项", len(req.Paths))
	}
	dstText := s.formatAuditMountPath(req.DstMountID, req.DstPath)
	return sanitizeAuditTransferTarget(fmt.Sprintf("源：%s → 目的：%s", srcText, dstText))
}

const (
	workspaceAuditCapacity       = 1000
	workspaceWebDAVAuditCapacity = 200
	workspaceLogCapacity         = 500
)

var componentLabels = map[string]string{
	"files":      "文件",
	"containers": "容器",
	"scripts":    "脚本",
	"host":       "主机管理",
	"auth":       "账号与权限",
	"system":     "工作台",
}

type workspaceAuditEvent struct {
	ID            string `json:"id"`
	Time          string `json:"time"`
	Client        string `json:"client"`
	User          string `json:"user,omitempty"`
	Component     string `json:"component"`
	ComponentName string `json:"component_label"`
	Resource      string `json:"resource"`
	ResourceLabel string `json:"resource_label"`
	Action        string `json:"action"`
	ActionLabel   string `json:"action_label"`
	Target        string `json:"target,omitempty"`
	Method        string `json:"method"`
	Path          string `json:"path"`
	Status        int    `json:"status"`
	OK            bool   `json:"ok"`
	DurationMS    int64  `json:"duration_ms"`
}

type workspaceLogEntry struct {
	ID            string `json:"id"`
	Timestamp     string `json:"timestamp"`
	Component     string `json:"component"`
	ComponentName string `json:"component_label"`
	Level         string `json:"level"` // INFO | SUCCESS | WARN | ERROR
	Tag           string `json:"tag"`
	Message       string `json:"message"`
	Detail        string `json:"detail,omitempty"`
}

type workspaceLogs struct {
	mu                      sync.Mutex
	flushMu                 sync.Mutex
	db                      *sql.DB
	auditPath               string
	auditSeq                uint64
	flushedSeq              uint64
	clearSeq                uint64
	audits                  []workspaceAuditEvent
	pendingClearAll         bool
	pendingDeleteComponents map[string]bool
	logSeq                  uint64
	logs                    []workspaceLogEntry
	logsClearedAt           time.Time
	dirty                   bool
	demo                    bool
	stopCh                  chan struct{}
	wg                      sync.WaitGroup
}

func newWorkspaceLogs(dataDir string, demo bool) *workspaceLogs {
	return newWorkspaceLogsSQL(nil, dataDir, demo)
}

func newWorkspaceLogsSQL(db *sql.DB, dataDir string, demo bool) *workspaceLogs {
	wl := &workspaceLogs{
		db:     db,
		demo:   demo,
		audits: []workspaceAuditEvent{},
		logs:   []workspaceLogEntry{},
		stopCh: make(chan struct{}),
	}
	if dataDir != "" && !demo {
		dir := filepath.Join(dataDir, "logs")
		_ = os.MkdirAll(dir, 0o700)
		wl.auditPath = filepath.Join(dir, "workspace-audit.json")
	}
	if db != nil && !demo {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS workspace_audit_events (
			id TEXT PRIMARY KEY,
			seq INTEGER NOT NULL,
			time TEXT NOT NULL,
			client TEXT NOT NULL,
			user_name TEXT NOT NULL DEFAULT '',
			component TEXT NOT NULL,
			component_label TEXT NOT NULL,
			resource TEXT NOT NULL,
			resource_label TEXT NOT NULL,
			action TEXT NOT NULL,
			action_label TEXT NOT NULL,
			target TEXT NOT NULL DEFAULT '',
			method TEXT NOT NULL,
			path TEXT NOT NULL,
			status INTEGER NOT NULL,
			ok INTEGER NOT NULL,
			duration_ms INTEGER NOT NULL
		)`)
		_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_workspace_audit_events_seq ON workspace_audit_events(seq)`)
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS workspace_log_state (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`)
		var clearedRaw string
		if err := db.QueryRow(`SELECT value FROM workspace_log_state WHERE key = 'logs_cleared_at'`).Scan(&clearedRaw); err == nil {
			if t, ok := parseLogTime(clearedRaw); ok {
				wl.logsClearedAt = t
			}
		}
		wl.loadAuditFromSQL()
		if len(wl.audits) == 0 && wl.auditPath != "" {
			wl.mu.Lock()
			wl.loadAuditLocked()
			if len(wl.audits) > 0 {
				wl.dirty = true
			}
			wl.mu.Unlock()
			wl.flushAudit()
		}
		wl.wg.Add(1)
		go wl.flushLoop()
	} else if wl.auditPath != "" {
		wl.loadAuditLocked()
		wl.wg.Add(1)
		go wl.flushLoop()
	}
	return wl
}

func (wl *workspaceLogs) loadAuditFromSQL() {
	if wl.db == nil {
		return
	}
	rows, err := wl.db.Query(`
		SELECT id, seq, time, client, user_name, component, component_label, resource, resource_label, action, action_label, target, method, path, status, ok, duration_ms
		FROM (
			SELECT * FROM workspace_audit_events WHERE resource != 'webdav' ORDER BY seq DESC LIMIT ?
		)
		UNION ALL
		SELECT id, seq, time, client, user_name, component, component_label, resource, resource_label, action, action_label, target, method, path, status, ok, duration_ms
		FROM (
			SELECT * FROM workspace_audit_events WHERE resource = 'webdav' ORDER BY seq DESC LIMIT ?
		)
		ORDER BY seq ASC`, workspaceAuditCapacity, workspaceWebDAVAuditCapacity)
	if err != nil {
		return
	}
	defer rows.Close()
	var items []workspaceAuditEvent
	var maxSeq uint64
	for rows.Next() {
		var ev workspaceAuditEvent
		var seq uint64
		var okInt int
		if err := rows.Scan(&ev.ID, &seq, &ev.Time, &ev.Client, &ev.User, &ev.Component, &ev.ComponentName, &ev.Resource, &ev.ResourceLabel, &ev.Action, &ev.ActionLabel, &ev.Target, &ev.Method, &ev.Path, &ev.Status, &okInt, &ev.DurationMS); err != nil {
			return
		}
		ev.OK = okInt != 0
		if seq > maxSeq {
			maxSeq = seq
		}
		items = append(items, ev)
	}
	wl.mu.Lock()
	wl.audits = items
	wl.auditSeq = maxSeq
	wl.flushedSeq = maxSeq
	wl.mu.Unlock()
}

func (wl *workspaceLogs) Close() {
	if wl == nil {
		return
	}
	select {
	case <-wl.stopCh:
	default:
		close(wl.stopCh)
	}
	wl.wg.Wait()
	wl.flushAudit()
}

func (wl *workspaceLogs) flushLoop() {
	defer wl.wg.Done()
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-wl.stopCh:
			return
		case <-t.C:
			wl.flushAudit()
		}
	}
}

func (wl *workspaceLogs) loadAuditLocked() {
	if wl.auditPath == "" {
		return
	}
	raw, err := os.ReadFile(wl.auditPath)
	if err != nil || len(raw) == 0 {
		return
	}
	var items []workspaceAuditEvent
	if err := json.Unmarshal(raw, &items); err != nil {
		return
	}
	if len(items) > workspaceAuditCapacity {
		items = items[len(items)-workspaceAuditCapacity:]
	}
	wl.audits = items
	maxSeq := uint64(len(items))
	for _, it := range items {
		if idx := strings.LastIndexByte(it.ID, '-'); idx >= 0 && idx+1 < len(it.ID) {
			if n, err := strconv.ParseUint(it.ID[idx+1:], 10, 64); err == nil && n > maxSeq {
				maxSeq = n
			}
		}
	}
	wl.auditSeq = maxSeq
}

func parseLogTime(raw string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func compareTimestampsDesc(a, b string) bool {
	ta, oka := parseLogTime(a)
	tb, okb := parseLogTime(b)
	if oka && okb {
		return ta.After(tb)
	}
	if oka != okb {
		return oka
	}
	return a > b
}

func (wl *workspaceLogs) flushAudit() {
	if wl == nil {
		return
	}
	if wl.db == nil && wl.auditPath == "" {
		return
	}
	wl.flushMu.Lock()
	defer wl.flushMu.Unlock()
	wl.mu.Lock()
	if !wl.dirty && !wl.pendingClearAll && len(wl.pendingDeleteComponents) == 0 {
		wl.mu.Unlock()
		return
	}
	snap := make([]workspaceAuditEvent, len(wl.audits))
	copy(snap, wl.audits)
	snapLen := wl.auditSeq
	snapClearSeq := wl.clearSeq
	prevFlushed := wl.flushedSeq
	clearAll := wl.pendingClearAll
	var deleteComps []string
	if len(wl.pendingDeleteComponents) > 0 {
		deleteComps = make([]string, 0, len(wl.pendingDeleteComponents))
		for c := range wl.pendingDeleteComponents {
			deleteComps = append(deleteComps, c)
		}
	}
	wl.mu.Unlock()

	deleteCompSet := make(map[string]bool, len(deleteComps))
	for _, c := range deleteComps {
		deleteCompSet[c] = true
	}

	persisted := false
	maxFlushed := prevFlushed
	defer func() {
		if persisted {
			wl.mu.Lock()
			if maxFlushed > wl.flushedSeq {
				wl.flushedSeq = maxFlushed
			}
			if wl.clearSeq == snapClearSeq {
				if clearAll {
					wl.pendingClearAll = false
				}
				for _, c := range deleteComps {
					delete(wl.pendingDeleteComponents, c)
				}
			}
			if wl.auditSeq == snapLen && wl.clearSeq == snapClearSeq && !wl.pendingClearAll && len(wl.pendingDeleteComponents) == 0 {
				wl.dirty = false
			}
			wl.mu.Unlock()
		}
	}()

	if wl.db != nil {
		tx, err := wl.db.Begin()
		if err != nil {
			return
		}
		defer tx.Rollback()
		if clearAll {
			if _, err := tx.Exec(`DELETE FROM workspace_audit_events`); err != nil {
				return
			}
			prevFlushed = 0
		} else {
			for _, c := range deleteComps {
				if _, err := tx.Exec(`DELETE FROM workspace_audit_events WHERE component = ?`, c); err != nil {
					return
				}
			}
		}
		stmt, err := tx.Prepare(`INSERT INTO workspace_audit_events(
			id, seq, time, client, user_name, component, component_label,
			resource, resource_label, action, action_label, target,
			method, path, status, ok, duration_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			seq = excluded.seq,
			time = excluded.time,
			client = excluded.client,
			user_name = excluded.user_name,
			component = excluded.component,
			component_label = excluded.component_label,
			resource = excluded.resource,
			resource_label = excluded.resource_label,
			action = excluded.action,
			action_label = excluded.action_label,
			target = excluded.target,
			method = excluded.method,
			path = excluded.path,
			status = excluded.status,
			ok = excluded.ok,
			duration_ms = excluded.duration_ms`)
		if err != nil {
			return
		}
		defer stmt.Close()
		inserted := 0
		for i, ev := range snap {
			seq := uint64(i + 1)
			if idx := strings.LastIndexByte(ev.ID, '-'); idx >= 0 && idx+1 < len(ev.ID) {
				if parsed, err := strconv.ParseUint(ev.ID[idx+1:], 10, 64); err == nil && parsed > 0 {
					seq = parsed
				}
			}
			if !clearAll && !deleteCompSet[ev.Component] && prevFlushed > 0 && seq <= prevFlushed {
				continue
			}
			okInt := 0
			if ev.OK {
				okInt = 1
			}
			if _, err := stmt.Exec(ev.ID, seq, ev.Time, ev.Client, ev.User, ev.Component, ev.ComponentName, ev.Resource, ev.ResourceLabel, ev.Action, ev.ActionLabel, ev.Target, ev.Method, ev.Path, ev.Status, okInt, ev.DurationMS); err != nil {
				return
			}
			if seq > maxFlushed {
				maxFlushed = seq
			}
			inserted++
		}
		if inserted > 0 {
			if _, err := tx.Exec(`DELETE FROM workspace_audit_events WHERE resource != 'webdav' AND id NOT IN (SELECT id FROM workspace_audit_events WHERE resource != 'webdav' ORDER BY seq DESC LIMIT ?)`, workspaceAuditCapacity); err != nil {
				return
			}
			if _, err := tx.Exec(`DELETE FROM workspace_audit_events WHERE resource = 'webdav' AND id NOT IN (SELECT id FROM workspace_audit_events WHERE resource = 'webdav' ORDER BY seq DESC LIMIT ?)`, workspaceWebDAVAuditCapacity); err != nil {
				return
			}
		}
		if err := tx.Commit(); err == nil {
			persisted = true
		}
		return
	}

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return
	}
	tmp := wl.auditPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		if err := os.Rename(tmp, wl.auditPath); err == nil {
			persisted = true
		}
	}
}

func (wl *workspaceLogs) clearLogs() time.Time {
	if wl == nil {
		return time.Time{}
	}
	now := time.Now().UTC()
	wl.mu.Lock()
	wl.logs = []workspaceLogEntry{}
	wl.logsClearedAt = now
	db := wl.db
	wl.mu.Unlock()
	if db != nil {
		_, _ = db.Exec(`INSERT INTO workspace_log_state(key, value) VALUES ('logs_cleared_at', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, now.Format(time.RFC3339Nano))
	}
	return now
}

func (wl *workspaceLogs) clearedAt() time.Time {
	if wl == nil {
		return time.Time{}
	}
	wl.mu.Lock()
	defer wl.mu.Unlock()
	return wl.logsClearedAt
}

func (wl *workspaceLogs) recordLog(component, level, tag, message, detail string) {
	if wl == nil {
		return
	}
	if component == "" {
		component = "system"
	}
	level = strings.ToUpper(strings.TrimSpace(level))
	switch level {
	case "INFO", "SUCCESS", "WARN", "ERROR":
	default:
		level = "INFO"
	}
	wl.mu.Lock()
	defer wl.mu.Unlock()
	wl.logSeq++
	entry := workspaceLogEntry{
		ID:            fmt.Sprintf("wslog-%d", wl.logSeq),
		Timestamp:     time.Now().UTC().Format(time.RFC3339Nano),
		Component:     component,
		ComponentName: componentLabel(component),
		Level:         level,
		Tag:           tag,
		Message:       message,
		Detail:        detail,
	}
	wl.logs = append(wl.logs, entry)
	if len(wl.logs) > workspaceLogCapacity {
		wl.logs = wl.logs[len(wl.logs)-workspaceLogCapacity:]
	}
}

func (wl *workspaceLogs) recordAudit(ev workspaceAuditEvent) {
	if wl == nil {
		return
	}
	wl.mu.Lock()
	defer wl.mu.Unlock()
	wl.auditSeq++
	ev.ID = fmt.Sprintf("wsaudit-%d", wl.auditSeq)
	if ev.Time == "" {
		ev.Time = time.Now().UTC().Format(time.RFC3339Nano)
	}
	ev.ComponentName = componentLabel(ev.Component)
	wl.audits = append(wl.audits, ev)
	wl.pruneAuditsLocked()
	wl.dirty = true
}

func (wl *workspaceLogs) pruneAuditsLocked() {
	var nonDAV, dav int
	for _, a := range wl.audits {
		if a.Resource == "webdav" {
			dav++
		} else {
			nonDAV++
		}
	}
	dropNonDAV := max(0, nonDAV-workspaceAuditCapacity)
	dropDAV := max(0, dav-workspaceWebDAVAuditCapacity)
	if dropNonDAV == 0 && dropDAV == 0 {
		return
	}
	kept := make([]workspaceAuditEvent, 0, len(wl.audits)-dropNonDAV-dropDAV)
	for _, a := range wl.audits {
		if a.Resource == "webdav" {
			if dropDAV > 0 {
				dropDAV--
				continue
			}
		} else {
			if dropNonDAV > 0 {
				dropNonDAV--
				continue
			}
		}
		kept = append(kept, a)
	}
	wl.audits = kept
}

func componentLabel(c string) string {
	if label, ok := componentLabels[c]; ok {
		return label
	}
	return "工作台"
}

type auditRecorder struct {
	http.ResponseWriter
	status int
}

func (ar *auditRecorder) WriteHeader(code int) {
	if ar.status == 0 {
		ar.status = code
	}
	ar.ResponseWriter.WriteHeader(code)
}

func (ar *auditRecorder) Write(p []byte) (int, error) {
	if ar.status == 0 {
		ar.status = http.StatusOK
	}
	return ar.ResponseWriter.Write(p)
}

func (ar *auditRecorder) Flush() {
	if f, ok := ar.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (ar *auditRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := ar.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, fmt.Errorf("hijack not supported")
}

func (ar *auditRecorder) Unwrap() http.ResponseWriter {
	return ar.ResponseWriter
}

func (s *Server) auditMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.logs == nil || s.cfg.Demo {
			next.ServeHTTP(w, r)
			return
		}
		method := strings.ToUpper(r.Method)
		if method != http.MethodPost && method != http.MethodPut && method != http.MethodPatch && method != http.MethodDelete {
			next.ServeHTTP(w, r)
			return
		}
		cleanPath := sanitizeAuditPath(r.URL.Path)
		component, resource, resLabel, action, actionLabel, target, skip := classifyWorkspaceRequest(method, cleanPath)
		if skip {
			next.ServeHTTP(w, r)
			return
		}
		if method == http.MethodPost && (cleanPath == "/api/files/move" || cleanPath == "/api/files/copy") && r.Body != nil {
			origBody := r.Body
			peek, err := io.ReadAll(io.LimitReader(origBody, 1<<20))
			if err == nil {
				r.Body = auditBodyPeek{
					Reader: io.MultiReader(bytes.NewReader(peek), origBody),
					Closer: origBody,
				}
				if transferTarget := s.extractTransferAuditTarget(peek); transferTarget != "" {
					target = transferTarget
				}
			}
		}

		username := ""
		if s.fsServer != nil {
			u, nextReq, err := s.resolveUnifiedUser(r)
			r = nextReq
			if err == nil && u != nil {
				username = u.Username
			}
		}

		started := time.Now()
		rec := &auditRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		dur := time.Since(started)

		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		ok := status < 400
		clientIP := requestClientIP(r)

		s.logs.recordAudit(workspaceAuditEvent{
			Time:          time.Now().UTC().Format(time.RFC3339Nano),
			Client:        clientIP,
			User:          username,
			Component:     component,
			Resource:      resource,
			ResourceLabel: resLabel,
			Action:        action,
			ActionLabel:   actionLabel,
			Target:        target,
			Method:        method,
			Path:          cleanPath,
			Status:        status,
			OK:            ok,
			DurationMS:    dur.Milliseconds(),
		})
		if !ok {
			s.logs.recordLog(
				component,
				"WARN",
				resource,
				fmt.Sprintf("%s %s 失败（HTTP %d）", resLabel, actionLabel, status),
				strings.TrimSpace(fmt.Sprintf("%s %s · 来源 %s", method, cleanPath, clientIP)),
			)
		}
	})
}

func requestClientIP(r *http.Request) string {
	return sanitizeAuditClient(httpx.ClientIP(r))
}

func classifyWorkspaceRequest(method, cleanPath string) (component, resource, resLabel, action, actionLabel, target string, skip bool) {
	if cleanPath == "" {
		return "", "", "", "", "", "", true
	}
	// Skip audit/log self-calls and demo sandbox.
	if strings.HasPrefix(cleanPath, "/api/harbordesk/audit") ||
		strings.HasPrefix(cleanPath, "/api/harbordesk/logs") ||
		strings.HasPrefix(cleanPath, "/api/harbordesk/demo/") {
		return "", "", "", "", "", "", true
	}

	action = "update"
	actionLabel = "修改"
	switch method {
	case http.MethodPost:
		action, actionLabel = "create", "执行/新建"
	case http.MethodPut, http.MethodPatch:
		action, actionLabel = "update", "修改"
	case http.MethodDelete:
		action, actionLabel = "delete", "删除"
	}

	parts := strings.Split(strings.Trim(cleanPath, "/"), "/")
	switch {
	case strings.HasPrefix(cleanPath, "/api/auth/"):
		component, resource, resLabel = "auth", "auth", "账号与权限"
		if strings.Contains(cleanPath, "/login") {
			action, actionLabel = "login", "登录"
		} else if strings.Contains(cleanPath, "/logout") {
			action, actionLabel = "logout", "退出登录"
		} else if strings.Contains(cleanPath, "/setup") {
			action, actionLabel = "setup", "初始化管理员"
		} else if strings.Contains(cleanPath, "/password") {
			action, actionLabel = "password", "修改密码"
		} else if strings.Contains(cleanPath, "/totp/setup") {
			action, actionLabel = "totp_setup", "生成两步验证密钥"
		} else if strings.Contains(cleanPath, "/totp/enable") {
			action, actionLabel = "totp_enable", "启用两步验证"
		} else if strings.Contains(cleanPath, "/totp/disable") {
			action, actionLabel = "totp_disable", "停用两步验证"
		} else if strings.Contains(cleanPath, "/totp/recovery") {
			action, actionLabel = "totp_recovery", "重置恢复码"
		} else if strings.Contains(cleanPath, "/webdav-passwords") {
			action, actionLabel = "webdav_password", "管理 WebDAV 应用密码"
		}
	case strings.HasPrefix(cleanPath, "/api/harbordesk/avatar"):
		component, resource, resLabel = "auth", "avatar", "用户头像"
		if method == http.MethodPost {
			action, actionLabel = "upload", "上传头像"
		} else if method == http.MethodDelete {
			action, actionLabel = "delete", "删除头像"
		}
	case strings.HasPrefix(cleanPath, "/api/harbordesk/scripts"):
		component, resource, resLabel = "scripts", "script", "用户脚本"
		if len(parts) >= 4 {
			target = sanitizeAuditTarget(parts[3])
		}
		if len(parts) >= 5 {
			switch parts[4] {
			case "run":
				action, actionLabel = "run", "后台运行"
			case "run-stream":
				action, actionLabel = "run_fg", "立即运行"
			case "stop":
				action, actionLabel = "stop", "停止"
			case "schedule":
				action, actionLabel = "schedule", "定时计划"
			case "log":
				action, actionLabel = "clear_log", "清空日志"
			}
		} else if method == http.MethodPost {
			action, actionLabel = "create", "新建脚本"
		} else if method == http.MethodPut {
			action, actionLabel = "update", "编辑脚本"
		} else if method == http.MethodDelete {
			action, actionLabel = "delete", "删除脚本"
		}
	case strings.HasPrefix(cleanPath, "/api/harbordesk/settings"):
		component, resource, resLabel = "system", "settings", "工作台设置"
		if len(parts) >= 4 {
			target = sanitizeAuditTarget(parts[3])
		}
		action, actionLabel = "update", "保存设置"
	case strings.HasPrefix(cleanPath, "/api/harbordesk/notifications"):
		component, resource, resLabel = "system", "notifications", "告警通知"
		if len(parts) >= 4 {
			target = sanitizeAuditTarget(parts[3])
		}
		if strings.HasSuffix(cleanPath, "/test") {
			action, actionLabel = "test", "测试通知"
		} else {
			action, actionLabel = "update", "保存设置"
		}
	case strings.HasPrefix(cleanPath, "/api/harbordesk/backups"):
		component, resource, resLabel = "system", "backup", "工作台备份"
		if len(parts) >= 4 {
			target = sanitizeAuditTarget(parts[3])
		}
		if method == http.MethodPost {
			action, actionLabel = "backup", "备份/恢复"
		} else if method == http.MethodDelete {
			action, actionLabel = "delete", "删除备份"
		}
	case strings.HasPrefix(cleanPath, "/api/harbordesk/data-backups"):
		component, resource, resLabel = "system", "data_backup", "数据备份"
		if len(parts) >= 5 {
			target = sanitizeAuditTarget(parts[4])
		} else if len(parts) >= 4 {
			target = sanitizeAuditTarget(parts[3])
		}
		switch {
		case strings.HasSuffix(cleanPath, "/run"):
			action, actionLabel = "run", "执行备份"
		case strings.HasSuffix(cleanPath, "/restore"):
			action, actionLabel = "restore", "恢复快照"
		case strings.HasSuffix(cleanPath, "/usb-backup"):
			action, actionLabel = "usb_backup", "USB 备份"
		case strings.HasSuffix(cleanPath, "/check"):
			action, actionLabel = "check", "校验仓库"
		case strings.HasSuffix(cleanPath, "/unlock"):
			action, actionLabel = "unlock", "解除仓库锁"
		}
	case strings.HasPrefix(cleanPath, "/api/harbordesk/usb-copy"):
		component, resource, resLabel = "system", "usb_copy", "USB 拷贝"
		if len(parts) >= 5 {
			target = sanitizeAuditTarget(parts[4])
		} else if len(parts) >= 4 {
			target = sanitizeAuditTarget(parts[3])
		}
		if strings.HasSuffix(cleanPath, "/run") {
			action, actionLabel = "run", "执行 USB 拷贝"
		} else if strings.HasSuffix(cleanPath, "/mkdir") {
			action, actionLabel = "mkdir", "创建拷贝目录"
		}
	case strings.HasPrefix(cleanPath, "/api/harbordesk/ups"):
		component, resource, resLabel = "system", "ups", "UPS 电源"
		if len(parts) >= 4 {
			target = sanitizeAuditTarget(parts[3])
		}
		if strings.HasSuffix(cleanPath, "/test") {
			action, actionLabel = "test", "测试 UPS"
		}
	case strings.HasPrefix(cleanPath, "/api/harbordesk/restart"):
		component, resource, resLabel = "system", "restart", "工作台服务"
		action, actionLabel = "restart", "重启服务"
	case strings.HasPrefix(cleanPath, "/api/harbordesk/tasks"):
		component, resource, resLabel = "system", "task", "任务中心"
		if len(parts) >= 4 {
			target = sanitizeAuditTarget(parts[3])
		}
		if strings.HasSuffix(cleanPath, "/cancel") {
			action, actionLabel = "cancel", "取消任务"
		} else if method == http.MethodDelete {
			action, actionLabel = "clear", "清除已完成"
		}
	case strings.HasPrefix(cleanPath, "/api/stackpier/") || strings.HasPrefix(cleanPath, "/api/docker/"):
		component = "containers"
		if len(parts) >= 3 {
			resource = parts[2]
			target = sanitizeAuditTarget(strings.Join(parts[3:], ":"))
		} else {
			resource = "docker"
		}
		switch resource {
		case "stacks":
			resLabel = "应用栈"
		case "containers":
			resLabel = "容器"
		case "images":
			resLabel = "镜像"
		case "volumes":
			resLabel = "数据卷"
		case "networks":
			resLabel = "网络"
		case "backups":
			resLabel = "容器备份"
		case "registry":
			resLabel = "镜像仓库"
		case "settings":
			resLabel = "容器设置"
		case "cli":
			resLabel = "Docker CLI"
		default:
			resLabel = "容器引擎"
		}
	case strings.HasPrefix(cleanPath, "/api/host/"):
		component = "host"
		sub := strings.TrimPrefix(cleanPath, "/api/host/")
		switch {
		case strings.HasPrefix(sub, "smb"):
			resource, resLabel = "smb", "SMB 共享"
			if strings.Contains(sub, "shares/delete") {
				action, actionLabel = "delete", "删除共享"
			} else if strings.Contains(sub, "shares") {
				action, actionLabel = "save", "保存共享"
			} else if strings.Contains(sub, "global") {
				action, actionLabel = "update", "更新全局配置"
			} else if strings.Contains(sub, "reload") {
				action, actionLabel = "reload", "重载服务"
			} else if strings.Contains(sub, "users/delete") {
				action, actionLabel = "delete_user", "删除 SMB 用户"
			} else if strings.Contains(sub, "users") {
				action, actionLabel = "save_user", "设置 SMB 用户"
			} else if strings.Contains(sub, "sessions/disconnect") {
				action, actionLabel = "disconnect", "断开会话"
			}
		case strings.HasPrefix(sub, "network"):
			resource, resLabel = "network", "主机网络"
			if strings.Contains(sub, "apply") {
				action, actionLabel = "apply", "应用网络配置"
			} else if strings.Contains(sub, "confirm") {
				action, actionLabel = "confirm", "确认网络配置"
			} else if strings.Contains(sub, "rollback") {
				action, actionLabel = "rollback", "回滚网络配置"
			} else if strings.Contains(sub, "wifi/connect") {
				action, actionLabel = "wifi_connect", "连接 Wi-Fi"
			} else if strings.Contains(sub, "wifi/disconnect") {
				action, actionLabel = "wifi_disconnect", "断开 Wi-Fi"
			} else if strings.Contains(sub, "wifi/radio") {
				action, actionLabel = "wifi_radio", "切换 Wi-Fi"
			} else if strings.Contains(sub, "device") {
				action, actionLabel = "device", "切换网卡"
			} else if strings.Contains(sub, "connection/delete") {
				action, actionLabel = "delete", "删除网络连接"
			} else if strings.Contains(sub, "diag") {
				action, actionLabel = "diag", "网络诊断"
			}
		case strings.HasPrefix(sub, "system"):
			resource, resLabel = "system", "系统维护"
			switch {
			case strings.Contains(sub, "upgrade"):
				action, actionLabel = "upgrade", "升级 NixOS"
			case strings.Contains(sub, "rollback"):
				action, actionLabel = "rollback", "回滚 NixOS"
			case strings.Contains(sub, "gc"):
				action, actionLabel = "gc", "清理旧世代"
			case strings.Contains(sub, "power"):
				action, actionLabel = "power", "电源操作"
			case strings.Contains(sub, "diff"):
				action, actionLabel = "diff", "对比世代差异"
			}
		case strings.HasPrefix(sub, "disks"):
			if strings.Contains(sub, "mergerfs") {
				resource, resLabel = "mergerfs", "mergerfs 联合池"
			} else {
				resource, resLabel = "disk", "磁盘管理"
			}
			switch {
			case strings.HasSuffix(sub, "/init"):
				action, actionLabel = "init", "初始化磁盘"
			case strings.HasSuffix(sub, "/mount"):
				action, actionLabel = "mount", "挂载"
			case strings.HasSuffix(sub, "/unmount"):
				action, actionLabel = "unmount", "卸载"
			case strings.HasSuffix(sub, "/save"):
				action, actionLabel = "save", "保存联合池"
			case strings.HasSuffix(sub, "/selftest"):
				action, actionLabel = "selftest", "SMART 自检"
			}
		default:
			resource, resLabel = "host", "主机管理"
		}
		target = sanitizeAuditTarget(sub)
	case strings.HasPrefix(cleanPath, "/api/admin/"):
		component = "auth"
		if strings.Contains(cleanPath, "/mounts") {
			component, resource, resLabel = "files", "mount", "存储挂载"
		} else {
			resource, resLabel = "user", "用户管理"
		}
	case strings.HasPrefix(cleanPath, "/api/files"),
		strings.HasPrefix(cleanPath, "/api/upload/"),
		strings.HasPrefix(cleanPath, "/api/shares"),
		strings.HasPrefix(cleanPath, "/api/trash"),
		strings.HasPrefix(cleanPath, "/api/favorites"),
		strings.HasPrefix(cleanPath, "/api/mounts"),
		strings.HasPrefix(cleanPath, "/dav"):
		component = "files"
		switch {
		case strings.HasPrefix(cleanPath, "/api/shares"):
			resource, resLabel = "share", "外链分享"
		case strings.HasPrefix(cleanPath, "/api/trash"):
			resource, resLabel = "trash", "回收站"
		case strings.HasPrefix(cleanPath, "/api/favorites"):
			resource, resLabel = "favorite", "星标收藏"
		case strings.HasPrefix(cleanPath, "/api/upload/"):
			resource, resLabel = "upload", "文件上传"
		case strings.HasPrefix(cleanPath, "/api/mounts"):
			resource, resLabel = "mount", "存储挂载"
		case strings.HasPrefix(cleanPath, "/dav"):
			resource, resLabel = "webdav", "WebDAV"
		default:
			resource, resLabel = "file", "文件操作"
			if cleanPath == "/api/files/move" {
				action, actionLabel = "move", "移动"
			} else if cleanPath == "/api/files/copy" {
				action, actionLabel = "copy", "复制"
			}
		}
	default:
		return "", "", "", "", "", "", true
	}
	return component, resource, resLabel, action, actionLabel, target, false
}

func (s *Server) collectUnifiedLogs(componentFilter, levelFilter, query string, limit int) []workspaceLogEntry {
	if limit < 1 || limit > 500 {
		limit = 200
	}
	if s.cfg.Demo {
		return filterLogs(demoRuntimeLogs(), componentFilter, levelFilter, query, limit)
	}

	items := make([]workspaceLogEntry, 0, 256)

	// 1. Workspace & script lifecycle logs
	if s.logs != nil {
		s.logs.mu.Lock()
		items = append(items, s.logs.logs...)
		s.logs.mu.Unlock()
	}

	// 2. StackPier container & stack events
	if s.spApp != nil {
		for _, ev := range s.spApp.WorkspaceEvents() {
			lvl := "INFO"
			switch strings.ToLower(ev.Kind) {
			case "error", "danger", "fail":
				lvl = "ERROR"
			case "warn", "warning":
				lvl = "WARN"
			case "success", "ok":
				lvl = "SUCCESS"
			}
			items = append(items, workspaceLogEntry{
				ID:            "sp-" + ev.ID,
				Timestamp:     ev.At,
				Component:     "containers",
				ComponentName: componentLabel("containers"),
				Level:         lvl,
				Tag:           "docker",
				Message:       ev.Title,
				Detail:        ev.Detail,
			})
		}
	}

	// 3. Unified tasks (files, scripts, workspace backups)
	if s.fsServer != nil && s.fsServer.Tasks != nil {
		for _, tk := range s.fsServer.Tasks.ListForUser(0, true) {
			comp := "files"
			switch {
			case tk.Type == "script":
				comp = "scripts"
			case strings.HasPrefix(tk.Type, "workspace"):
				comp = "system"
			}
			lvl := "INFO"
			switch string(tk.Status) {
			case "done":
				lvl = "SUCCESS"
			case "error":
				lvl = "ERROR"
			case "canceled":
				lvl = "WARN"
			}
			detail := tk.Detail
			if tk.Error != "" {
				if detail != "" {
					detail += "\n"
				}
				detail += tk.Error
			}
			items = append(items, workspaceLogEntry{
				ID:            "task-" + tk.ID,
				Timestamp:     tk.UpdatedAt.UTC().Format(time.RFC3339Nano),
				Component:     comp,
				ComponentName: componentLabel(comp),
				Level:         lvl,
				Tag:           tk.Type,
				Message:       tk.Title,
				Detail:        detail,
			})
		}
	}

	// 4. User script latest run status
	if s.scripts != nil {
		for _, sc := range s.scripts.list() {
			if sc.LastRun == "" {
				continue
			}
			lvl := "INFO"
			stateText := sc.LastStatus
			switch sc.LastStatus {
			case "success":
				lvl, stateText = "SUCCESS", "执行成功"
			case "error":
				lvl, stateText = "ERROR", "执行失败"
			case "canceled":
				lvl, stateText = "WARN", "已中止"
			case "running":
				lvl, stateText = "INFO", "运行中"
			}
			detail := ""
			if sc.LastDurationMs > 0 {
				detail = fmt.Sprintf("耗时 %d ms", sc.LastDurationMs)
			}
			if sc.LastExitCode != nil {
				if detail != "" {
					detail += " · "
				}
				detail += fmt.Sprintf("退出码 %d", *sc.LastExitCode)
			}
			items = append(items, workspaceLogEntry{
				ID:            "script-last-" + sc.ID,
				Timestamp:     sc.LastRun,
				Component:     "scripts",
				ComponentName: componentLabel("scripts"),
				Level:         lvl,
				Tag:           "script",
				Message:       fmt.Sprintf("用户脚本「%s」%s", sc.Name, stateText),
				Detail:        detail,
			})
		}
	}

	var clearedAt time.Time
	if s.logs != nil {
		clearedAt = s.logs.clearedAt()
	}
	if !clearedAt.IsZero() {
		filtered := items[:0]
		for _, it := range items {
			if ts, ok := parseLogTime(it.Timestamp); ok && !ts.After(clearedAt) {
				continue
			}
			filtered = append(filtered, it)
		}
		items = filtered
	}

	sort.SliceStable(items, func(i, j int) bool {
		return compareTimestampsDesc(items[i].Timestamp, items[j].Timestamp)
	})
	return filterLogs(items, componentFilter, levelFilter, query, limit)
}

func filterLogs(items []workspaceLogEntry, component, level, query string, limit int) []workspaceLogEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	comp := strings.ToLower(strings.TrimSpace(component))
	lvl := strings.ToUpper(strings.TrimSpace(level))
	out := make([]workspaceLogEntry, 0, min(len(items), limit))
	for _, it := range items {
		if comp != "" && it.Component != comp {
			continue
		}
		if lvl != "" && it.Level != lvl {
			continue
		}
		if q != "" {
			hay := strings.ToLower(it.Message + " " + it.Detail + " " + it.Tag + " " + it.ComponentName)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, it)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *Server) collectUnifiedAudits(componentFilter, resultFilter, query string) []workspaceAuditEvent {
	if s.cfg.Demo {
		return filterAudits(demoAuditEvents(), componentFilter, resultFilter, query)
	}
	items := make([]workspaceAuditEvent, 0, 256)

	// 1. Unified workspace audit events (auth, files, containers, scripts, system)
	if s.logs != nil {
		s.logs.mu.Lock()
		items = append(items, s.logs.audits...)
		s.logs.mu.Unlock()
	}

	sort.SliceStable(items, func(i, j int) bool {
		return compareTimestampsDesc(items[i].Time, items[j].Time)
	})
	return filterAudits(items, componentFilter, resultFilter, query)
}

func filterAudits(items []workspaceAuditEvent, component, result, query string) []workspaceAuditEvent {
	comp := strings.ToLower(strings.TrimSpace(component))
	res := strings.ToLower(strings.TrimSpace(result))
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]workspaceAuditEvent, 0, len(items))
	for _, ev := range items {
		if comp != "" && ev.Component != comp {
			continue
		}
		if res == "ok" && !ev.OK {
			continue
		}
		if res == "fail" && ev.OK {
			continue
		}
		if q != "" {
			hay := strings.ToLower(ev.Client + " " + ev.User + " " + ev.Target + " " + ev.Path + " " + ev.ResourceLabel + " " + ev.ActionLabel + " " + ev.ComponentName)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, ev)
	}
	return out
}

func (s *Server) workspaceLogsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 500 {
			limit = 200
		}
		entries := s.collectUnifiedLogs(q.Get("component"), q.Get("level"), q.Get("q"), limit)
		writeJSON(w, http.StatusOK, map[string]any{
			"entries": entries,
			"total":   len(entries),
		})
	case http.MethodDelete:
		if s.logs != nil {
			s.logs.clearLogs()
		}
		if s.spApp != nil {
			if err := s.spApp.ClearWorkspaceEvents(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "清空容器事件日志失败：" + err.Error()})
				return
			}
		}
		if s.fsServer != nil && s.fsServer.Tasks != nil {
			s.fsServer.Tasks.ClearFinished(0, true)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		w.Header().Set("Allow", "GET, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
	}
}

func csvSafe(s string) string {
	return httpx.CSVSafe(s)
}

func (s *Server) workspaceAuditHandler(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	q := r.URL.Query()

	if action == "export" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
			return
		}
		items := s.collectUnifiedAudits(q.Get("component"), q.Get("result"), q.Get("q"))
		var buf bytes.Buffer
		buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel
		cw := csv.NewWriter(&buf)
		_ = cw.Write([]string{"时间", "组件", "来源IP", "用户", "资源", "操作", "目标", "方法", "路径", "状态码", "结果", "耗时(ms)"})
		for _, ev := range items {
			resText := "成功"
			if !ev.OK {
				resText = "失败"
			}
			_ = cw.Write([]string{
				ev.Time,
				ev.ComponentName,
				csvSafe(ev.Client),
				csvSafe(ev.User),
				csvSafe(ev.ResourceLabel),
				csvSafe(ev.ActionLabel),
				csvSafe(ev.Target),
				ev.Method,
				csvSafe(ev.Path),
				strconv.Itoa(ev.Status),
				resText,
				strconv.FormatInt(ev.DurationMS, 10),
			})
		}
		cw.Flush()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="harbordesk-audit.csv"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
		return
	}

	switch r.Method {
	case http.MethodGet:
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 200 {
			limit = 50
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		if offset < 0 {
			offset = 0
		}
		all := s.collectUnifiedAudits(q.Get("component"), q.Get("result"), q.Get("q"))
		total := len(all)
		if offset > total {
			offset = total
		}
		end := min(offset+limit, total)
		page := all[offset:end]
		writeJSON(w, http.StatusOK, map[string]any{
			"events":      page,
			"total":       total,
			"offset":      offset,
			"limit":       limit,
			"has_more":    end < total,
			"next_offset": end,
		})
	case http.MethodDelete:
		comp := strings.ToLower(strings.TrimSpace(q.Get("component")))
		if s.logs != nil {
			s.logs.mu.Lock()
			if comp == "" {
				s.logs.audits = []workspaceAuditEvent{}
				s.logs.pendingClearAll = true
				s.logs.pendingDeleteComponents = nil
				s.logs.clearSeq++
				s.logs.dirty = true
			} else {
				kept := make([]workspaceAuditEvent, 0, len(s.logs.audits))
				for _, ev := range s.logs.audits {
					if ev.Component != comp {
						kept = append(kept, ev)
					}
				}
				s.logs.audits = kept
				if !s.logs.pendingClearAll {
					if s.logs.pendingDeleteComponents == nil {
						s.logs.pendingDeleteComponents = map[string]bool{}
					}
					s.logs.pendingDeleteComponents[comp] = true
				}
				s.logs.clearSeq++
				s.logs.dirty = true
			}
			s.logs.mu.Unlock()
			s.logs.flushAudit()
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		w.Header().Set("Allow", "GET, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
	}
}

func demoRuntimeLogs() []workspaceLogEntry {
	now := time.Now().UTC()
	return []workspaceLogEntry{
		{ID: "d2", Timestamp: now.Add(-3 * time.Minute).Format(time.RFC3339), Component: "containers", ComponentName: "容器", Level: "INFO", Tag: "docker", Message: "应用栈 immich 状态检查正常（演示）"},
		{ID: "d3", Timestamp: now.Add(-6 * time.Minute).Format(time.RFC3339), Component: "scripts", ComponentName: "脚本", Level: "SUCCESS", Tag: "script", Message: "用户脚本「示例：清理临时缓存」执行成功", Detail: "耗时 420 ms · 退出码 0"},
		{ID: "d4", Timestamp: now.Add(-12 * time.Minute).Format(time.RFC3339), Component: "files", ComponentName: "文件", Level: "INFO", Tag: "index", Message: "文件索引增量扫描完成（演示）"},
		{ID: "d5", Timestamp: now.Add(-20 * time.Minute).Format(time.RFC3339), Component: "system", ComponentName: "工作台", Level: "INFO", Tag: "startup", Message: "HarborDesk 演示模式已启动"},
	}
}

func demoAuditEvents() []workspaceAuditEvent {
	now := time.Now().UTC()
	return []workspaceAuditEvent{
		{ID: "da2", Time: now.Add(-5 * time.Minute).Format(time.RFC3339), Client: "192.168.1.12", User: "admin", Component: "scripts", ComponentName: "脚本", Resource: "script", ResourceLabel: "用户脚本", Action: "run", ActionLabel: "后台运行", Target: "demo-clean", Method: "POST", Path: "/api/harbordesk/scripts/demo/run", Status: 202, OK: true, DurationMS: 8},
		{ID: "da3", Time: now.Add(-9 * time.Minute).Format(time.RFC3339), Client: "192.168.1.12", User: "admin", Component: "containers", ComponentName: "容器", Resource: "stacks", ResourceLabel: "应用栈", Action: "update", ActionLabel: "修改", Target: "immich", Method: "POST", Path: "/api/docker/stacks/immich/restart", Status: 200, OK: true, DurationMS: 1120},
		{ID: "da4", Time: now.Add(-15 * time.Minute).Format(time.RFC3339), Client: "192.168.1.12", User: "admin", Component: "files", ComponentName: "文件", Resource: "share", ResourceLabel: "外链分享", Action: "create", ActionLabel: "执行/新建", Method: "POST", Path: "/api/shares", Status: 201, OK: true, DurationMS: 14},
		{ID: "da5", Time: now.Add(-24 * time.Minute).Format(time.RFC3339), Client: "192.168.1.24", Component: "auth", ComponentName: "账号与权限", Resource: "auth", ResourceLabel: "账号与权限", Action: "login", ActionLabel: "登录", Method: "POST", Path: "/api/auth/login", Status: 401, OK: false, DurationMS: 32},
	}
}
