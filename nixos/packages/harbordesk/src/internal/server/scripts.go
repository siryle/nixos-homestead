package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"harbordesk/internal/cron"
	"harbordesk/internal/workspace"
)

const (
	maxScriptBytes       = 256 * 1024       // 256 KiB
	maxLogTailBytes      = 512 * 1024       // 512 KiB preview tail
	maxScriptLogBytes    = 20 * 1024 * 1024 // 20 MiB cap per script log file
	defaultScriptTimeout = 30 * time.Minute // max runtime per execution
)

// limitedLogWriter caps total bytes written to a script log file while returning
// len(p), nil so noisy scripts are truncated rather than killed by write errors.
type limitedLogWriter struct {
	mu        sync.Mutex
	file      *os.File
	written   int64
	limit     int64
	truncated bool
}

func newLimitedLogWriter(f *os.File, limit int64) *limitedLogWriter {
	return &limitedLogWriter{file: f, limit: limit}
}

func (lw *limitedLogWriter) Write(p []byte) (int, error) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if lw.file == nil {
		return len(p), nil
	}
	if lw.written >= lw.limit {
		if !lw.truncated {
			lw.truncated = true
			_, _ = lw.file.Write([]byte("\n[日志输出已达到 20 MiB 上限，后续输出已省略]\n"))
		}
		return len(p), nil
	}
	rem := lw.limit - lw.written
	if int64(len(p)) > rem {
		n, _ := lw.file.Write(p[:rem])
		lw.written += int64(n)
		if !lw.truncated {
			lw.truncated = true
			_, _ = lw.file.Write([]byte("\n[日志输出已达到 20 MiB 上限，后续输出已省略]\n"))
		}
		return len(p), nil
	}
	n, _ := lw.file.Write(p)
	lw.written += int64(n)
	return len(p), nil
}

type UserScript struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Script          string `json:"script"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
	LastRun         string `json:"lastRun,omitempty"`
	LastStatus      string `json:"lastStatus,omitempty"` // running | success | error | canceled
	LastExitCode    *int   `json:"lastExitCode,omitempty"`
	LastDurationMs  int64  `json:"lastDurationMs,omitempty"`
	LastTaskID      string `json:"lastTaskId,omitempty"`
	Schedule        string `json:"schedule,omitempty"`        // "" | "off" | "daily" | "weekly" | 5-field cron
	LastScheduledAt string `json:"lastScheduledAt,omitempty"` // RFC3339 timestamp of last scheduled trigger
}

type UserScriptView struct {
	UserScript
	Running bool   `json:"running"`
	HasLog  bool   `json:"hasLog"`
	LogSize int64  `json:"logSize"`
	NextRun string `json:"nextRun,omitempty"`
}

type activeScriptRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	taskID string
}

type scriptManager struct {
	mu      sync.Mutex
	db      *sql.DB
	doc     *workspace.Document
	dataDir string
	demo    bool
	timeout time.Duration
	runRL   *simpleRateLimiter
	scripts map[string]*UserScript
	active  map[string]*activeScriptRun
	closed  bool
	wg      sync.WaitGroup
}

func newScriptManager(doc *workspace.Document, dataDir string, demo bool) (*scriptManager, error) {
	return newScriptManagerSQL(nil, doc, dataDir, demo)
}

func newScriptManagerSQL(db *sql.DB, doc *workspace.Document, dataDir string, demo bool) (*scriptManager, error) {
	m := &scriptManager{
		db:      db,
		doc:     doc,
		dataDir: dataDir,
		demo:    demo,
		timeout: defaultScriptTimeout,
		runRL:   newSimpleRateLimiter(20, time.Minute),
		scripts: map[string]*UserScript{},
		active:  map[string]*activeScriptRun{},
	}
	if err := os.MkdirAll(m.scriptDir(), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.logDir(), 0o700); err != nil {
		return nil, err
	}
	if db != nil {
		// Table creation and the legacy import are one transaction. An existing
		// empty table means the administrator deliberately removed every script.
		var exists bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='user_scripts')").Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			var list []*UserScript
			if doc != nil {
				raw, err := doc.Load()
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
				if len(raw) > 0 {
					if err := json.Unmarshal(raw, &list); err != nil {
						return nil, fmt.Errorf("解析用户脚本配置失败：%w", err)
					}
				}
			}
			tx, err := db.Begin()
			if err != nil {
				return nil, err
			}
			defer tx.Rollback()
			if _, err := tx.Exec(`CREATE TABLE user_scripts (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			script TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			last_run TEXT NOT NULL DEFAULT '',
			last_status TEXT NOT NULL DEFAULT '',
			last_exit_code INTEGER,
			last_duration_ms INTEGER NOT NULL DEFAULT 0,
			last_task_id TEXT NOT NULL DEFAULT '',
			schedule TEXT NOT NULL DEFAULT '',
			last_scheduled_at TEXT NOT NULL DEFAULT ''
		)`); err != nil {
				return nil, err
			}
			for _, item := range list {
				if item == nil || item.ID == "" {
					continue
				}
				if err := upsertScript(tx, item); err != nil {
					return nil, err
				}
			}
			if err := tx.Commit(); err != nil {
				return nil, err
			}
		}
		rows, err := db.Query(`SELECT id, name, description, script, created_at, updated_at, last_run, last_status, last_exit_code, last_duration_ms, last_task_id, schedule, last_scheduled_at FROM user_scripts ORDER BY created_at ASC`)
		if err != nil {
			return nil, err
		}
		dirty := false
		for rows.Next() {
			item := &UserScript{}
			var exitCode sql.NullInt64
			if err := rows.Scan(&item.ID, &item.Name, &item.Description, &item.Script, &item.CreatedAt, &item.UpdatedAt, &item.LastRun, &item.LastStatus, &exitCode, &item.LastDurationMs, &item.LastTaskID, &item.Schedule, &item.LastScheduledAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if exitCode.Valid {
				v := int(exitCode.Int64)
				item.LastExitCode = &v
			}
			if item.LastStatus == "running" {
				item.LastStatus = "error"
				dirty = true
			}
			m.scripts[item.ID] = item
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if dirty {
			if err := m.saveLocked(); err != nil {
				log.Printf("[scripts] failed to clear orphaned running markers: %v", err)
			}
		}
	} else if doc != nil {
		raw, err := doc.Load()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if len(raw) > 0 {
			var list []*UserScript
			if err := json.Unmarshal(raw, &list); err != nil {
				return nil, fmt.Errorf("解析用户脚本配置失败：%w", err)
			}
			dirty := false
			for _, item := range list {
				if item == nil || item.ID == "" {
					continue
				}
				// Reset any orphaned "running" marker after process restart.
				if item.LastStatus == "running" {
					item.LastStatus = "error"
					dirty = true
				}
				m.scripts[item.ID] = item
			}
			if dirty {
				if err := m.saveLocked(); err != nil {
					log.Printf("[scripts] failed to clear orphaned running markers: %v", err)
				}
			}
		}
	}
	if demo && len(m.scripts) == 0 {
		now := time.Now().UTC().Format(time.RFC3339)
		id := uuid.NewString()
		exitZero := 0
		m.scripts[id] = &UserScript{
			ID:             id,
			Name:           "示例：清理临时缓存",
			Description:    "打印系统日期、磁盘余量与模拟清理步骤",
			Script:         "#!/usr/bin/env bash\nset -e\necho \"当前时间: $(date)\"\ndf -h /\necho \"临时缓存清理完成（演示示例）\"\n",
			CreatedAt:      now,
			UpdatedAt:      now,
			LastRun:        now,
			LastStatus:     "success",
			LastExitCode:   &exitZero,
			LastDurationMs: 420,
		}
		_ = os.WriteFile(m.logPath(id), []byte("===== 示例运行日志 =====\n临时缓存清理完成（演示示例）\n"), 0o600)
	}
	return m, nil
}

func (m *scriptManager) scriptDir() string {
	return filepath.Join(m.dataDir, "runtime", "scripts")
}

func (m *scriptManager) logDir() string {
	return filepath.Join(m.dataDir, "logs", "scripts")
}

func (m *scriptManager) scriptPath(id string) string {
	return filepath.Join(m.scriptDir(), id+".sh")
}

func (m *scriptManager) logPath(id string) string {
	return filepath.Join(m.logDir(), id+".log")
}

const upsertUserScriptSQL = `INSERT INTO user_scripts(
	id, name, description, script, created_at, updated_at,
	last_run, last_status, last_exit_code, last_duration_ms, last_task_id,
	schedule, last_scheduled_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name = excluded.name,
	description = excluded.description,
	script = excluded.script,
	created_at = excluded.created_at,
	updated_at = excluded.updated_at,
	last_run = excluded.last_run,
	last_status = excluded.last_status,
	last_exit_code = excluded.last_exit_code,
	last_duration_ms = excluded.last_duration_ms,
	last_task_id = excluded.last_task_id,
	schedule = excluded.schedule,
	last_scheduled_at = excluded.last_scheduled_at`

func upsertScript(db interface {
	Exec(string, ...any) (sql.Result, error)
}, s *UserScript) error {
	_, err := db.Exec(upsertUserScriptSQL, s.ID, s.Name, s.Description, s.Script, s.CreatedAt, s.UpdatedAt, s.LastRun, s.LastStatus, s.LastExitCode, s.LastDurationMs, s.LastTaskID, s.Schedule, s.LastScheduledAt)
	return err
}

func (m *scriptManager) saveScriptLocked(s *UserScript) error {
	if s == nil {
		return nil
	}
	if m.db != nil {
		return upsertScript(m.db, s)
	}
	return m.saveLocked()
}

func (m *scriptManager) deleteScriptLocked(id string) error {
	if m.db != nil {
		_, err := m.db.Exec(`DELETE FROM user_scripts WHERE id = ?`, id)
		return err
	}
	return m.saveLocked()
}

func (m *scriptManager) saveLocked() error {
	if m.db != nil {
		tx, err := m.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, s := range m.scripts {
			if err := upsertScript(tx, s); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	if m.doc == nil {
		return nil
	}
	list := make([]*UserScript, 0, len(m.scripts))
	for _, s := range m.scripts {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return m.doc.Save(data)
}

func (m *scriptManager) viewLocked(s *UserScript) UserScriptView {
	_, running := m.active[s.ID]
	var logSize int64
	hasLog := false
	if info, err := os.Stat(m.logPath(s.ID)); err == nil && info.Mode().IsRegular() {
		logSize = info.Size()
		hasLog = true
	}
	copied := *s
	if s.LastExitCode != nil {
		v := *s.LastExitCode
		copied.LastExitCode = &v
	}
	return UserScriptView{
		UserScript: copied,
		Running:    running,
		HasLog:     hasLog,
		LogSize:    logSize,
		NextRun:    computeScriptNextRun(s.Schedule, s.LastScheduledAt, time.Now()),
	}
}

func computeScriptNextRun(schedule, last string, now time.Time) string {
	trimmed := strings.TrimSpace(schedule)
	if trimmed == "" || trimmed == "off" {
		return ""
	}
	if trimmed == "daily" || trimmed == "weekly" {
		interval := 24 * time.Hour
		label := "每日周期"
		if trimmed == "weekly" {
			interval = 7 * 24 * time.Hour
			label = "每周周期"
		}
		if prev, err := time.Parse(time.RFC3339, last); err == nil {
			next := prev.Add(interval).In(time.Local)
			if next.Before(now) {
				return "即将执行"
			}
			return next.Format("2006-01-02 15:04")
		}
		return label
	}
	next, err := cron.NextRun(trimmed, now)
	if err != nil {
		return ""
	}
	return next
}

func normalizeScriptSchedule(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "off" {
		return "", nil
	}
	return cron.NormalizeSchedule(trimmed)
}

func (m *scriptManager) list() []UserScriptView {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]UserScriptView, 0, len(m.scripts))
	for _, s := range m.scripts {
		out = append(out, m.viewLocked(s))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt == out[j].CreatedAt {
			return out[i].Name < out[j].Name
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func normalizeScriptContent(raw string) string {
	// Normalize CRLF -> LF so scripts edited on Windows execute cleanly under bash on Linux.
	return strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
}

func validateScriptInput(name, content string) (string, string, error) {
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return "", "", errors.New("脚本名称不能为空")
	}
	if len([]rune(trimmedName)) > 80 {
		return "", "", errors.New("脚本名称不能超过 80 个字符")
	}
	normalized := normalizeScriptContent(content)
	if strings.TrimSpace(normalized) == "" {
		return "", "", errors.New("脚本内容不能为空")
	}
	if len(normalized) > maxScriptBytes {
		return "", "", errors.New("脚本内容不能超过 256 KiB")
	}
	return trimmedName, normalized, nil
}

func (m *scriptManager) create(name, desc, content, schedule string) (UserScriptView, error) {
	cleanName, cleanContent, err := validateScriptInput(name, content)
	if err != nil {
		return UserScriptView{}, err
	}
	cleanSchedule, err := normalizeScriptSchedule(schedule)
	if err != nil {
		return UserScriptView{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	s := &UserScript{
		ID:          uuid.NewString(),
		Name:        cleanName,
		Description: strings.TrimSpace(desc),
		Script:      cleanContent,
		Schedule:    cleanSchedule,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := os.WriteFile(m.scriptPath(s.ID), []byte(cleanContent), 0o700); err != nil {
		return UserScriptView{}, err
	}
	m.scripts[s.ID] = s
	if err := m.saveScriptLocked(s); err != nil {
		delete(m.scripts, s.ID)
		_ = os.Remove(m.scriptPath(s.ID))
		return UserScriptView{}, err
	}
	return m.viewLocked(s), nil
}

func (m *scriptManager) update(id, name, desc, content, schedule string, hasSchedule bool) (UserScriptView, error) {
	cleanName, cleanContent, err := validateScriptInput(name, content)
	if err != nil {
		return UserScriptView{}, err
	}
	cleanSchedule := ""
	if hasSchedule {
		cleanSchedule, err = normalizeScriptSchedule(schedule)
		if err != nil {
			return UserScriptView{}, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scripts[id]
	if !ok {
		return UserScriptView{}, os.ErrNotExist
	}
	if _, running := m.active[id]; running {
		return UserScriptView{}, errors.New("脚本正在运行中，请先停止后再编辑")
	}
	old := *s
	s.Name = cleanName
	s.Description = strings.TrimSpace(desc)
	s.Script = cleanContent
	if hasSchedule {
		if s.Schedule != cleanSchedule {
			s.LastScheduledAt = ""
		}
		s.Schedule = cleanSchedule
	}
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := os.WriteFile(m.scriptPath(id), []byte(cleanContent), 0o700); err != nil {
		*s = old
		return UserScriptView{}, err
	}
	if err := m.saveScriptLocked(s); err != nil {
		*s = old
		return UserScriptView{}, err
	}
	return m.viewLocked(s), nil
}

func (m *scriptManager) setSchedule(id, schedule string) (UserScriptView, error) {
	cleanSchedule, err := normalizeScriptSchedule(schedule)
	if err != nil {
		return UserScriptView{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scripts[id]
	if !ok {
		return UserScriptView{}, os.ErrNotExist
	}
	oldSchedule := s.Schedule
	oldLast := s.LastScheduledAt
	if s.Schedule != cleanSchedule {
		s.LastScheduledAt = ""
	}
	s.Schedule = cleanSchedule
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := m.saveScriptLocked(s); err != nil {
		s.Schedule = oldSchedule
		s.LastScheduledAt = oldLast
		return UserScriptView{}, err
	}
	return m.viewLocked(s), nil
}

func (m *scriptManager) remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.scripts[id]; !ok {
		return os.ErrNotExist
	}
	if _, running := m.active[id]; running {
		return errors.New("脚本正在运行中，请先停止后再删除")
	}
	prev := m.scripts[id]
	delete(m.scripts, id)
	if err := m.deleteScriptLocked(id); err != nil {
		m.scripts[id] = prev
		return err
	}
	_ = os.Remove(m.scriptPath(id))
	_ = os.Remove(m.logPath(id))
	return nil
}

func (m *scriptManager) stop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.scripts[id]; !ok {
		return os.ErrNotExist
	}
	run, running := m.active[id]
	if !running {
		return errors.New("脚本当前未在运行")
	}
	run.cancel()
	return nil
}

func (m *scriptManager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, run := range m.active {
		run.cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func lookupInterpreter(name string) (string, bool) {
	if name == "" || strings.ContainsAny(name, `/\`) {
		return "", false
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	nixPath := "/run/current-system/sw/bin/" + name
	if info, err := os.Stat(nixPath); err == nil && !info.IsDir() {
		return nixPath, true
	}
	return "", false
}

func (m *scriptManager) resolveShell(script string) (string, []string, error) {
	firstLine := ""
	if idx := strings.IndexByte(script, '\n'); idx >= 0 {
		firstLine = strings.TrimSpace(script[:idx])
	} else {
		firstLine = strings.TrimSpace(script)
	}
	if strings.HasPrefix(firstLine, "#!") {
		shebang := strings.TrimSpace(strings.TrimPrefix(firstLine, "#!"))
		parts := strings.Fields(shebang)
		if len(parts) > 0 && runtime.GOOS != "windows" {
			interp := parts[0]
			args := parts[1:]
			if _, err := os.Stat(interp); err != nil {
				base := filepath.Base(interp)
				if base == "env" && len(args) > 0 {
					if resolved, ok := lookupInterpreter(args[0]); ok {
						return resolved, args[1:], nil
					}
				} else if resolved, ok := lookupInterpreter(base); ok {
					return resolved, args, nil
				}
			}
			return interp, args, nil
		}
	}
	if bash, ok := lookupInterpreter("bash"); ok {
		return bash, nil, nil
	}
	if sh, ok := lookupInterpreter("sh"); ok {
		return sh, nil, nil
	}
	return "", nil, errors.New("未在系统中找到 bash 或 sh 解释器")
}
