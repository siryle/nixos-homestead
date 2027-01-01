package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"harbordesk/internal/syshelper"
	"harbordesk/internal/workspace"
)

const (
	maxUSBCopyTasks       = 64
	maxUSBCopyHistory     = 100
	maxUSBCopyOutputBytes = 16 * 1024
	usbCopyRunTimeout     = 4 * time.Hour
	usbCopyToolCacheTTL   = 5 * time.Minute
	maxUSBCopyBrowseItems = 200
)

var (
	errUSBCopyBusy = errors.New("该 USB 拷贝任务正在执行中，请勿重复启动")
)

type USBCopyTaskStored struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	SourcePath     string   `json:"sourcePath"`
	TargetPath     string   `json:"targetPath"`
	SyncMode       string   `json:"syncMode"`                 // sync (镜像同步) | copy (单向更新)
	ConflictPolicy string   `json:"conflictPolicy,omitempty"` // overwrite | newer | skip (effective in copy mode)
	DeleteExcluded bool     `json:"deleteExcluded,omitempty"` // effective in sync mode
	Excludes       []string `json:"excludes,omitempty"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
	LastRunAt      string   `json:"lastRunAt,omitempty"`
	LastSuccessAt  string   `json:"lastSuccessAt,omitempty"`
	LastStatus     string   `json:"lastStatus,omitempty"` // ok | error | canceled
	LastSummary    string   `json:"lastSummary,omitempty"`
	LastError      string   `json:"lastError,omitempty"`
	LastDurationMs int64    `json:"lastDurationMs,omitempty"`
}

type USBCopyTaskView struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	SourcePath     string   `json:"sourcePath"`
	TargetPath     string   `json:"targetPath"`
	SyncMode       string   `json:"syncMode"`
	ConflictPolicy string   `json:"conflictPolicy"`
	DeleteExcluded bool     `json:"deleteExcluded"`
	Excludes       []string `json:"excludes"`
	Running        bool     `json:"running"`
	SourceReady    bool     `json:"sourceReady"`
	TargetReady    bool     `json:"targetReady"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
	LastRunAt      string   `json:"lastRunAt,omitempty"`
	LastSuccessAt  string   `json:"lastSuccessAt,omitempty"`
	LastStatus     string   `json:"lastStatus,omitempty"`
	LastSummary    string   `json:"lastSummary,omitempty"`
	LastError      string   `json:"lastError,omitempty"`
	LastDurationMs int64    `json:"lastDurationMs,omitempty"`
}

type USBCopyTaskInput struct {
	Name           string   `json:"name"`
	SourcePath     string   `json:"sourcePath"`
	TargetPath     string   `json:"targetPath"`
	SyncMode       string   `json:"syncMode"`
	ConflictPolicy string   `json:"conflictPolicy,omitempty"`
	DeleteExcluded bool     `json:"deleteExcluded,omitempty"`
	Excludes       []string `json:"excludes,omitempty"`
}

type USBCopyRunRecord struct {
	ID             string `json:"id"`
	TaskID         string `json:"taskId"`
	TaskName       string `json:"taskName"`
	SyncMode       string `json:"syncMode"`
	ConflictPolicy string `json:"conflictPolicy,omitempty"`
	DeleteExcluded bool   `json:"deleteExcluded,omitempty"`
	DryRun         bool   `json:"dryRun,omitempty"`
	SourcePath     string `json:"sourcePath"`
	TargetPath     string `json:"targetPath"`
	StartedAt      string `json:"startedAt"`
	FinishedAt     string `json:"finishedAt"`
	DurationMs     int64  `json:"durationMs"`
	Status         string `json:"status"` // ok | error | canceled
	Summary        string `json:"summary,omitempty"`
	Error          string `json:"error,omitempty"`
	Output         string `json:"output,omitempty"`
}

type USBCopyStatus struct {
	RcloneReady    bool     `json:"rcloneReady"`
	RcloneVersion  string   `json:"rcloneVersion,omitempty"`
	TaskCount      int      `json:"taskCount"`
	RunningTaskIDs []string `json:"runningTaskIds"`
}

type usbCopyBrowseEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Kind     string `json:"kind,omitempty"` // usb | nas | dir
	ReadOnly bool   `json:"readOnly,omitempty"`
}

type usbCopyManager struct {
	afterSuccess  func(USBCopyTaskStored) func()
	guard         func() bool
	preflight     syncPreflight
	mu            sync.Mutex
	wg            sync.WaitGroup
	dataDir       string
	tasksDoc      *workspace.Document
	historyDoc    *workspace.Document
	tasks         []USBCopyTaskStored
	history       []USBCopyRunRecord
	running       map[string]bool
	pending       map[string]bool
	nowFn         func() time.Time
	runCmd        dataBackupCmdFunc
	lookPath      func(string) (string, error)
	isMountPoint  func(string) bool
	probeVolume   func(context.Context, string) (backupVolume, error)
	detectFSType  func(context.Context, string) string
	notifyFn      func(event, severity, dedupKey, title, body string)
	toolCacheAt   time.Time
	toolCacheRcl  bool
	toolCacheRclV string
}

func newUSBCopyID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "uc-" + hex.EncodeToString(b[:])
}

func defaultDetectFSType(ctx context.Context, target string) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	probe := target
	for probe != "" && probe != "/" {
		if _, err := os.Stat(probe); err == nil {
			break
		}
		probe = path.Dir(probe)
	}
	if probe == "" {
		return ""
	}
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(qCtx, "findmnt", "-rn", "-T", probe, "-o", "FSTYPE").Output()
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(string(out)))
}

func (s *Server) initUSBCopy() error {
	if s.fsDB == nil {
		return nil
	}
	tasksDoc, err := workspace.NewDocument(s.fsDB.SQL, "usb_copy_tasks", "")
	if err != nil {
		return err
	}
	historyDoc, err := workspace.NewDocument(s.fsDB.SQL, "usb_copy_history", "")
	if err != nil {
		return err
	}
	mgr := &usbCopyManager{
		dataDir:      s.cfg.DataDir,
		tasksDoc:     tasksDoc,
		historyDoc:   historyDoc,
		running:      map[string]bool{},
		pending:      map[string]bool{},
		nowFn:        time.Now,
		runCmd:       defaultDataBackupRunCmd,
		lookPath:     exec.LookPath,
		isMountPoint: defaultIsMountPoint,
		probeVolume:  probeBackupVolume,
		detectFSType: defaultDetectFSType,
		notifyFn:     s.handleEngineAlert,
	}
	if err := mgr.load(); err != nil {
		return err
	}
	s.usbCopy = mgr
	return nil
}

func (m *usbCopyManager) Close() {
	if m == nil {
		return
	}
	m.wg.Wait()
}

func (m *usbCopyManager) load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tasksDoc != nil {
		raw, err := m.tasksDoc.Load()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if len(raw) > 0 {
			var list []USBCopyTaskStored
			if err := json.Unmarshal(raw, &list); err == nil {
				m.tasks = list
			}
		}
	}
	if m.historyDoc != nil {
		raw, err := m.historyDoc.Load()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if len(raw) > 0 {
			var list []USBCopyRunRecord
			if err := json.Unmarshal(raw, &list); err == nil {
				m.history = list
			}
		}
	}
	return nil
}

func (m *usbCopyManager) saveTasksLocked() error {
	if m.tasksDoc == nil {
		return nil
	}
	data, err := json.Marshal(m.tasks)
	if err != nil {
		return err
	}
	return m.tasksDoc.Save(data)
}

func (m *usbCopyManager) appendHistory(rec USBCopyRunRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.history = append([]USBCopyRunRecord{rec}, m.history...)
	if len(m.history) > maxUSBCopyHistory {
		m.history = m.history[:maxUSBCopyHistory]
	}
	if m.historyDoc != nil {
		if data, err := json.Marshal(m.history); err == nil {
			if serr := m.historyDoc.Save(data); serr != nil {
				log.Printf("[usb-copy] warning: save history failed: %v", serr)
			}
		}
	}
}

func (m *usbCopyManager) isBusyLocked(id string) bool {
	return m.running[id] || m.pending[id]
}

func (m *usbCopyManager) usesMount(mountPoint string) bool {
	if m == nil {
		return false
	}
	mp := path.Clean(strings.TrimSpace(mountPoint))
	if mp == "" || mp == "/" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if !m.isBusyLocked(t.ID) {
			continue
		}
		if pathUnder(t.SourcePath, mp) || pathUnder(t.TargetPath, mp) || pathUnder(mp, t.SourcePath) || pathUnder(mp, t.TargetPath) {
			return true
		}
	}
	return false
}

func pathUnder(candidate, root string) bool {
	c := path.Clean(strings.TrimSpace(candidate))
	r := path.Clean(strings.TrimSpace(root))
	if c == "" || r == "" || r == "/" {
		return false
	}
	return c == r || strings.HasPrefix(c, r+"/")
}

func validateUSBCopyPath(raw, role, extraDataDir string) (string, error) {
	label := "源目录"
	if role == "target" {
		label = "目标目录"
	}
	p := strings.TrimSpace(raw)
	if p == "" || !strings.HasPrefix(p, "/") || len(p) > 1024 || strings.ContainsAny(p, "\x00\r\n") {
		return "", fmt.Errorf("%s必须是合法的绝对路径", label)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%s不能包含 '..'", label)
		}
	}
	cleaned := path.Clean(p)
	if cleaned == "/mnt" || cleaned == "/srv/pools" {
		return "", fmt.Errorf("%s不能直接使用顶层挂载容器目录 %s，请选择具体卷或子目录", label, cleaned)
	}
	resolved, err := resolveBackupPathWithAncestor(cleaned)
	if err != nil {
		return "", err
	}
	allowedPrefixes := []string{"/srv/storage", "/srv/pools", "/mnt", "/srv/data-ssd"}
	okClean, okResolved := false, false
	for _, prefix := range allowedPrefixes {
		if cleaned == prefix || strings.HasPrefix(cleaned, prefix+"/") {
			okClean = true
		}
		if resolved == prefix || strings.HasPrefix(resolved, prefix+"/") {
			okResolved = true
		}
	}
	if !okClean || !okResolved {
		return "", fmt.Errorf("%s %q 必须位于 /mnt、/srv/storage、/srv/data-ssd 或 /srv/pools 下（不得通过符号链接越界）", label, cleaned)
	}
	if role == "target" {
		if isProtectedSystemPath(cleaned, extraDataDir) || isProtectedSystemPath(resolved, extraDataDir) {
			return "", errors.New("禁止将拷贝目标指向 HarborDesk 系统或数据库目录")
		}
	}
	return cleaned, nil
}

func applyUSBCopyTaskInput(base USBCopyTaskStored, in USBCopyTaskInput, isNew bool, now, dataDir string) (USBCopyTaskStored, error) {
	t := base
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 80 || strings.ContainsAny(name, "\x00\r\n") {
		return base, errors.New("任务名称不能为空（最多 80 字符）")
	}
	src, err := validateUSBCopyPath(in.SourcePath, "source", dataDir)
	if err != nil {
		return base, err
	}
	dst, err := validateUSBCopyPath(in.TargetPath, "target", dataDir)
	if err != nil {
		return base, err
	}
	if err := checkNoSourceTargetOverlap([]string{src}, dst); err != nil {
		return base, errors.New("源目录与目标目录不能相同或互相包含，请选择独立目录")
	}
	mode := strings.ToLower(strings.TrimSpace(in.SyncMode))
	if mode == "" {
		mode = "sync"
	}
	if mode != "sync" && mode != "copy" {
		return base, errors.New("同步模式仅支持 sync（镜像同步）或 copy（单向更新）")
	}
	conflict := strings.ToLower(strings.TrimSpace(in.ConflictPolicy))
	if conflict == "" {
		conflict = "overwrite"
	}
	if conflict != "overwrite" && conflict != "newer" && conflict != "skip" {
		return base, errors.New("同名文件策略仅支持 overwrite、newer 或 skip")
	}
	excludes, err := normalizeExcludes(in.Excludes)
	if err != nil {
		return base, err
	}

	t.Name = name
	t.SourcePath = src
	t.TargetPath = dst
	t.SyncMode = mode
	if mode == "sync" {
		t.ConflictPolicy = "overwrite"
		t.DeleteExcluded = in.DeleteExcluded
	} else {
		t.ConflictPolicy = conflict
		t.DeleteExcluded = false
	}
	t.Excludes = excludes
	if isNew {
		t.ID = newUSBCopyID()
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	return t, nil
}

func (m *usbCopyManager) pathReady(p string, mustExist bool) bool {
	if root := syshelper.MediaRoot(p); root != "" {
		if m.isMountPoint != nil && !m.isMountPoint(root) {
			return false
		}
	}
	if mustExist {
		fi, err := os.Stat(p)
		return err == nil && fi.IsDir()
	}
	return true
}

func (m *usbCopyManager) taskViewLocked(t USBCopyTaskStored) USBCopyTaskView {
	ex := make([]string, len(t.Excludes))
	copy(ex, t.Excludes)
	mode := t.SyncMode
	if mode != "copy" {
		mode = "sync"
	}
	conflict := t.ConflictPolicy
	if conflict == "" {
		conflict = "overwrite"
	}
	return USBCopyTaskView{
		ID:             t.ID,
		Name:           t.Name,
		SourcePath:     t.SourcePath,
		TargetPath:     t.TargetPath,
		SyncMode:       mode,
		ConflictPolicy: conflict,
		DeleteExcluded: mode == "sync" && t.DeleteExcluded,
		Excludes:       ex,
		Running:        m.isBusyLocked(t.ID),
		SourceReady:    m.pathReady(t.SourcePath, true),
		TargetReady:    m.pathReady(t.TargetPath, false),
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
		LastRunAt:      t.LastRunAt,
		LastSuccessAt:  t.LastSuccessAt,
		LastStatus:     t.LastStatus,
		LastSummary:    t.LastSummary,
		LastError:      t.LastError,
		LastDurationMs: t.LastDurationMs,
	}
}

func (m *usbCopyManager) status(ctx context.Context) USBCopyStatus {
	st := USBCopyStatus{RunningTaskIDs: []string{}}
	now := m.nowFn()
	m.mu.Lock()
	cacheValid := !m.toolCacheAt.IsZero() && now.Sub(m.toolCacheAt) < usbCopyToolCacheTTL
	rclReady, rclVer := m.toolCacheRcl, m.toolCacheRclV
	m.mu.Unlock()

	if !cacheValid {
		rclReady, rclVer = false, ""
		if _, err := m.lookPath("rclone"); err == nil {
			rclReady = true
			qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if out, err := m.runCmd(qCtx, "rclone", []string{"version"}, nil); err == nil {
				if line, _, _ := strings.Cut(out, "\n"); line != "" {
					rclVer = strings.TrimSpace(line)
				}
			}
			cancel()
		}
		if ctx.Err() == nil {
			m.mu.Lock()
			m.toolCacheAt = now
			m.toolCacheRcl = rclReady
			m.toolCacheRclV = rclVer
			m.mu.Unlock()
		}
	}

	st.RcloneReady = rclReady
	st.RcloneVersion = rclVer
	m.mu.Lock()
	st.TaskCount = len(m.tasks)
	for id := range m.running {
		st.RunningTaskIDs = append(st.RunningTaskIDs, id)
	}
	for id := range m.pending {
		if !m.running[id] {
			st.RunningTaskIDs = append(st.RunningTaskIDs, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(st.RunningTaskIDs)
	return st
}

func (m *usbCopyManager) listTasks() []USBCopyTaskView {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]USBCopyTaskView, 0, len(m.tasks))
	for _, t := range m.tasks {
		out = append(out, m.taskViewLocked(t))
	}
	return out
}

func (m *usbCopyManager) listHistory() []USBCopyRunRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]USBCopyRunRecord, len(m.history))
	copy(out, m.history)
	return out
}

func (m *usbCopyManager) createTask(in USBCopyTaskInput) (USBCopyTaskView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.tasks) >= maxUSBCopyTasks {
		return USBCopyTaskView{}, fmt.Errorf("最多可创建 %d 个 USB 拷贝任务", maxUSBCopyTasks)
	}
	now := m.nowFn().UTC().Format(time.RFC3339)
	t, err := applyUSBCopyTaskInput(USBCopyTaskStored{}, in, true, now, m.dataDir)
	if err != nil {
		return USBCopyTaskView{}, err
	}
	m.tasks = append(m.tasks, t)
	if err := m.saveTasksLocked(); err != nil {
		m.tasks = m.tasks[:len(m.tasks)-1]
		return USBCopyTaskView{}, err
	}
	return m.taskViewLocked(t), nil
}

func (m *usbCopyManager) updateTask(id string, in USBCopyTaskInput) (USBCopyTaskView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i := range m.tasks {
		if m.tasks[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return USBCopyTaskView{}, os.ErrNotExist
	}
	if m.isBusyLocked(id) {
		return USBCopyTaskView{}, errUSBCopyBusy
	}
	prev := m.tasks[idx]
	now := m.nowFn().UTC().Format(time.RFC3339)
	updated, err := applyUSBCopyTaskInput(prev, in, false, now, m.dataDir)
	if err != nil {
		return USBCopyTaskView{}, err
	}
	m.tasks[idx] = updated
	if err := m.saveTasksLocked(); err != nil {
		m.tasks[idx] = prev
		return USBCopyTaskView{}, err
	}
	return m.taskViewLocked(updated), nil
}

func (m *usbCopyManager) deleteTask(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i := range m.tasks {
		if m.tasks[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return os.ErrNotExist
	}
	if m.isBusyLocked(id) {
		return errUSBCopyBusy
	}
	prev := append([]USBCopyTaskStored(nil), m.tasks...)
	m.tasks = append(m.tasks[:idx], m.tasks[idx+1:]...)
	if err := m.saveTasksLocked(); err != nil {
		m.tasks = prev
		return err
	}
	return nil
}

func buildUSBCopyRcloneArgs(task USBCopyTaskStored, dryRun, fatWindow bool) []string {
	mode := task.SyncMode
	if mode != "copy" {
		mode = "sync"
	}
	args := []string{mode, task.SourcePath, task.TargetPath, "--stats-one-line", "--stats=0"}
	if dryRun {
		args = append(args, "--dry-run", "-v")
	}
	if fatWindow {
		args = append(args, "--modify-window", "2s")
	}
	if mode == "sync" {
		if task.DeleteExcluded {
			args = append(args, "--delete-excluded")
		}
	} else {
		switch task.ConflictPolicy {
		case "newer":
			args = append(args, "--update")
		case "skip":
			args = append(args, "--ignore-existing")
		}
	}
	for _, ex := range task.Excludes {
		args = append(args, "--exclude", ex)
	}
	return args
}

func (m *usbCopyManager) verifyNonRootMount(ctx context.Context, p, role string) error {
	if runtime.GOOS != "linux" || m.probeVolume == nil {
		return nil
	}
	if _, err := m.probeVolume(ctx, p); err != nil {
		if role == "source" {
			return fmt.Errorf("源目录 %s 所在磁盘未挂载（拒绝同步根分区）：%w", p, err)
		}
		return fmt.Errorf("目标目录 %s 所在磁盘未挂载（拒绝写入根分区）：%w", p, err)
	}
	return nil
}

func (m *usbCopyManager) validateTaskPathsAtRuntime(ctx context.Context, task USBCopyTaskStored) error {
	if _, err := validateUSBCopyPath(task.SourcePath, "source", m.dataDir); err != nil {
		return err
	}
	if _, err := validateUSBCopyPath(task.TargetPath, "target", m.dataDir); err != nil {
		return err
	}
	if root := syshelper.MediaRoot(task.SourcePath); root != "" {
		if m.isMountPoint != nil && !m.isMountPoint(root) {
			return fmt.Errorf("源目录所在外接卷 %s 未挂载，请先插入 USB 设备", root)
		}
	} else if err := m.verifyNonRootMount(ctx, task.SourcePath, "source"); err != nil {
		return err
	}
	if root := syshelper.MediaRoot(task.TargetPath); root != "" {
		if m.isMountPoint != nil && !m.isMountPoint(root) {
			return fmt.Errorf("目标目录所在外接卷 %s 未挂载（拒绝写入系统分区），请先插入 USB 设备", root)
		}
	} else if err := m.verifyNonRootMount(ctx, task.TargetPath, "target"); err != nil {
		return err
	}
	fi, err := os.Stat(task.SourcePath)
	if err != nil {
		return fmt.Errorf("源目录 %s 不存在或无法访问：%w", task.SourcePath, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("源路径 %s 不是目录", task.SourcePath)
	}
	return nil
}

func (m *usbCopyManager) runTask(ctx context.Context, id string, dryRun bool) (USBCopyRunRecord, error) {
	return m.runTaskWithReservation(ctx, id, dryRun, false)
}

func (m *usbCopyManager) runTaskWithReservation(ctx context.Context, id string, dryRun, fromPending bool) (USBCopyRunRecord, error) {
	m.wg.Add(1)
	defer m.wg.Done()

	m.mu.Lock()
	idx := -1
	for i := range m.tasks {
		if m.tasks[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return USBCopyRunRecord{}, os.ErrNotExist
	}
	if fromPending {
		if m.running[id] {
			m.mu.Unlock()
			return USBCopyRunRecord{}, errUSBCopyBusy
		}
		delete(m.pending, id)
	} else if m.isBusyLocked(id) {
		m.mu.Unlock()
		return USBCopyRunRecord{}, errUSBCopyBusy
	}
	task := m.tasks[idx]
	m.running[id] = true
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		delete(m.running, id)
		m.mu.Unlock()
	}()

	var finish func()
	if !dryRun && m.afterSuccess != nil {
		finish = m.afterSuccess(task)
	}
	started := m.nowFn().UTC()
	var output, summary string
	var runErr error

	if !dryRun && task.SyncMode == "sync" && m.guard != nil && m.guard() {
		runErr = errors.New("异常活动保护中，USB 镜像同步已暂停")
	} else if err := m.validateTaskPathsAtRuntime(ctx, task); err != nil {
		runErr = err
	} else if _, err := m.lookPath("rclone"); err != nil {
		runErr = errors.New("宿主机未安装 rclone（请确认 homestead.dataBackup.enable = true）")
	} else {
		if !dryRun {
			if err := os.MkdirAll(task.TargetPath, 0o750); err != nil {
				runErr = fmt.Errorf("创建目标目录 %s 失败：%w", task.TargetPath, err)
			}
		}
		if runErr == nil {
			fatWindow := false
			if m.detectFSType != nil {
				srcFS := m.detectFSType(ctx, task.SourcePath)
				dstFS := m.detectFSType(ctx, task.TargetPath)
				fatWindow = srcFS == "vfat" || srcFS == "exfat" || dstFS == "vfat" || dstFS == "exfat"
			}
			args := buildUSBCopyRcloneArgs(task, dryRun, fatWindow)
			runCtx, cancel := context.WithTimeout(ctx, usbCopyRunTimeout)
			var out string
			var err error
			if !dryRun && task.SyncMode == "sync" && m.preflight != nil {
				err = m.preflight(runCtx, args, nil)
			}
			if err == nil {
				out, err = m.runCmd(runCtx, "rclone", args, nil)
			}
			cancel()
			output = trimTailUTF8(out, maxUSBCopyOutputBytes)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
					runErr = context.Canceled
				} else {
					runErr = fmt.Errorf("Rclone 拷贝失败：%w", err)
				}
			} else {
				if !dryRun && runtime.GOOS == "linux" {
					syncTarget := task.TargetPath
					if root := syshelper.MediaRoot(task.TargetPath); root != "" {
						syncTarget = root
					}
					syncCtx, syncCancel := context.WithTimeout(context.Background(), 120*time.Second)
					if sOut, sErr := m.runCmd(syncCtx, "sync", []string{"-f", syncTarget}, nil); sErr != nil {
						runErr = fmt.Errorf("文件已拷贝，但缓存落盘失败，请勿拔盘：%s", strings.TrimSpace(sOut+" "+sErr.Error()))
					}
					syncCancel()
				}
				if runErr == nil {
					if dryRun {
						if task.SyncMode == "copy" {
							summary = "演练完成（单向更新，未写入磁盘）"
						} else {
							summary = "演练完成（镜像同步，未写入磁盘）"
						}
					} else if task.SyncMode == "copy" {
						summary = "单向更新完成，已落盘 sync"
					} else {
						summary = "镜像同步完成（目标与源一致），已落盘 sync"
					}
				}
			}
		}
	}

	finished := m.nowFn().UTC()
	rec := USBCopyRunRecord{
		ID:             newUSBCopyID(),
		TaskID:         task.ID,
		TaskName:       task.Name,
		SyncMode:       task.SyncMode,
		ConflictPolicy: task.ConflictPolicy,
		DeleteExcluded: task.SyncMode == "sync" && task.DeleteExcluded,
		DryRun:         dryRun,
		SourcePath:     task.SourcePath,
		TargetPath:     task.TargetPath,
		StartedAt:      started.Format(time.RFC3339),
		FinishedAt:     finished.Format(time.RFC3339),
		DurationMs:     finished.Sub(started).Milliseconds(),
		Status:         "ok",
		Summary:        summary,
		Output:         output,
	}
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			rec.Status = "canceled"
			rec.Error = "任务已手动取消"
		} else {
			rec.Status = "error"
			rec.Error = runErr.Error()
		}
	}

	// Only real runs mutate task status/timestamps; dry-run keeps formal status untouched.
	if !dryRun {
		m.mu.Lock()
		for i := range m.tasks {
			if m.tasks[i].ID == id {
				m.tasks[i].LastRunAt = finished.Format(time.RFC3339)
				m.tasks[i].LastDurationMs = rec.DurationMs
				m.tasks[i].LastStatus = rec.Status
				if rec.Status == "ok" {
					m.tasks[i].LastSuccessAt = finished.Format(time.RFC3339)
					m.tasks[i].LastSummary = rec.Summary
					m.tasks[i].LastError = ""
				} else {
					m.tasks[i].LastError = rec.Error
				}
				if err := m.saveTasksLocked(); err != nil {
					log.Printf("[usb-copy] saveTasks failed after run %s: %v", id, err)
				}
				break
			}
		}
		m.mu.Unlock()
	}

	m.appendHistory(rec)
	if finish != nil && rec.Status == "ok" {
		finish()
	}

	if m.notifyFn != nil && !dryRun && rec.Status != "canceled" {
		if runErr != nil {
			m.notifyFn("backup", "critical", "usb-copy:"+task.ID, "USB 拷贝失败："+task.Name, fmt.Sprintf("源：%s\n目标：%s\n错误：%s", task.SourcePath, task.TargetPath, rec.Error))
		} else {
			m.notifyFn("backup", "info", "usb-copy-ok:"+task.ID, "USB 拷贝完成："+task.Name, fmt.Sprintf("源：%s\n目标：%s\n%s", task.SourcePath, task.TargetPath, rec.Summary))
		}
	}
	return rec, runErr
}

func (s *Server) usbCopyRoots(ctx context.Context) []usbCopyBrowseEntry {
	seen := map[string]bool{}
	var roots []usbCopyBrowseEntry
	add := func(name, p, kind string, ro bool) {
		c := path.Clean(strings.TrimSpace(p))
		if c == "" || seen[c] {
			return
		}
		if fi, err := os.Stat(c); err != nil || !fi.IsDir() {
			return
		}
		seen[c] = true
		roots = append(roots, usbCopyBrowseEntry{Name: name, Path: c, Kind: kind, ReadOnly: ro})
	}
	// Mounted external USB volumes first
	if !s.cfg.Demo {
		if vols, err := s.refreshMedia(ctx, "system", syshelper.MediaRequest{Action: "list"}); err == nil {
			for _, v := range vols {
				if v.External && v.Mounted && v.Reason == "" {
					label := v.Name
					if label == "" {
						label = v.Label
					}
					if label == "" {
						label = filepath.Base(v.MountPoint)
					}
					add("USB · "+label, v.MountPoint, "usb", !v.Writable)
				}
			}
		}
	}
	// FileShelf local mounts
	if s.fsDB != nil {
		if mounts, err := s.fsDB.ListMounts(); err == nil {
			for _, m := range mounts {
				if m.Kind != "local" {
					continue
				}
				kind := "nas"
				if syshelper.MediaRoot(m.Path) != "" {
					kind = "usb"
				}
				add(m.Name, m.Path, kind, m.ReadOnly)
			}
		}
	}
	// Standard NAS storage directories
	for _, item := range []struct{ name, p string }{
		{"主存储 (/srv/storage)", "/srv/storage"},
		{"高速 SSD (/srv/data-ssd)", "/srv/data-ssd"},
	} {
		add(item.name, item.p, "nas", false)
	}
	if entries, err := os.ReadDir("/srv/pools"); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				add("存储池 · "+e.Name(), path.Join("/srv/pools", e.Name()), "nas", false)
			}
		}
	}
	return roots
}

func (s *Server) handleUSBCopy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.Demo {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "演示环境不支持 USB 拷贝"})
		return
	}
	if s.usbCopy == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "USB 拷贝服务尚未就绪"})
		return
	}
	m := s.usbCopy
	sub := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/harbordesk/usb-copy"), "/")

	switch {
	case sub == "":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  m.status(r.Context()),
			"tasks":   m.listTasks(),
			"history": m.listHistory(),
		})
		return

	case sub == "browse":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
		if rawPath == "" {
			writeJSON(w, http.StatusOK, map[string]any{
				"path":    "",
				"parent":  "",
				"entries": s.usbCopyRoots(r.Context()),
			})
			return
		}
		cleaned, err := validateUSBCopyPath(rawPath, "source", m.dataDir)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if root := syshelper.MediaRoot(cleaned); root != "" && m.isMountPoint != nil && !m.isMountPoint(root) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "该外接卷当前未挂载"})
			return
		}
		dirEntries, err := os.ReadDir(cleaned)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无法读取目录：" + err.Error()})
			return
		}
		items := make([]usbCopyBrowseEntry, 0, len(dirEntries))
		for _, de := range dirEntries {
			if !de.IsDir() {
				continue
			}
			child := path.Join(cleaned, de.Name())
			if isProtectedSystemPath(child, m.dataDir) {
				continue
			}
			items = append(items, usbCopyBrowseEntry{
				Name: de.Name(),
				Path: child,
				Kind: "dir",
			})
		}
		sort.Slice(items, func(i, j int) bool { return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name) })
		truncated := false
		if len(items) > maxUSBCopyBrowseItems {
			items = items[:maxUSBCopyBrowseItems]
			truncated = true
		}
		parent := path.Dir(cleaned)
		if _, pErr := validateUSBCopyPath(parent, "source", m.dataDir); pErr != nil {
			parent = ""
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"path":      cleaned,
			"parent":    parent,
			"entries":   items,
			"truncated": truncated,
		})
		return

	case sub == "mkdir":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		if !managementOriginOK(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源操作"})
			return
		}
		var body struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式无效"})
			return
		}
		cleaned, err := validateUSBCopyPath(body.Path, "target", m.dataDir)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if root := syshelper.MediaRoot(cleaned); root != "" && m.isMountPoint != nil && !m.isMountPoint(root) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "目标外接卷未挂载，无法创建目录"})
			return
		} else if root == "" {
			if merr := m.verifyNonRootMount(r.Context(), cleaned, "target"); merr != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": merr.Error()})
				return
			}
		}
		if err := os.MkdirAll(cleaned, 0o750); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "创建目录失败：" + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"path": cleaned})
		return

	case sub == "tasks":
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{"tasks": m.listTasks()})
		case http.MethodPost:
			if !managementOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源修改任务"})
				return
			}
			var in USBCopyTaskInput
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式无效"})
				return
			}
			task, err := m.createTask(in)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusCreated, task)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET/POST"})
		}
		return

	case strings.HasPrefix(sub, "tasks/"):
		rest := strings.TrimPrefix(sub, "tasks/")
		parts := strings.Split(rest, "/")
		id := parts[0]
		if id == "" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "任务不存在"})
			return
		}
		if len(parts) == 1 {
			switch r.Method {
			case http.MethodPut:
				if !managementOriginOK(r) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源修改任务"})
					return
				}
				var in USBCopyTaskInput
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式无效"})
					return
				}
				task, err := m.updateTask(id, in)
				if err != nil {
					if errors.Is(err, os.ErrNotExist) {
						writeJSON(w, http.StatusNotFound, map[string]string{"error": "任务不存在"})
					} else if errors.Is(err, errUSBCopyBusy) {
						writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
					} else {
						writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					}
					return
				}
				writeJSON(w, http.StatusOK, task)
			case http.MethodDelete:
				if !managementOriginOK(r) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源删除任务"})
					return
				}
				if err := m.deleteTask(id); err != nil {
					if errors.Is(err, os.ErrNotExist) {
						writeJSON(w, http.StatusNotFound, map[string]string{"error": "任务不存在"})
					} else if errors.Is(err, errUSBCopyBusy) {
						writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
					} else {
						writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					}
					return
				}
				writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
			default:
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 PUT/DELETE"})
			}
			return
		}
		if len(parts) == 2 && parts[1] == "run" {
			if r.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
				return
			}
			if !managementOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源执行任务"})
				return
			}
			var body struct {
				DryRun bool `json:"dryRun"`
			}
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body)

			if r.URL.Query().Get("async") == "1" && s.fsServer != nil {
				user, ok := s.workspaceUser(w, r)
				if !ok {
					return
				}
				m.mu.Lock()
				var found *USBCopyTaskStored
				for i := range m.tasks {
					if m.tasks[i].ID == id {
						cp := m.tasks[i]
						found = &cp
						break
					}
				}
				busy := found != nil && m.isBusyLocked(id)
				if found != nil && !busy {
					m.pending[id] = true
				}
				m.mu.Unlock()
				if found == nil {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "任务不存在"})
					return
				}
				if busy {
					writeJSON(w, http.StatusConflict, map[string]string{"error": errUSBCopyBusy.Error()})
					return
				}
				if err := m.validateTaskPathsAtRuntime(r.Context(), *found); err != nil {
					m.mu.Lock()
					delete(m.pending, id)
					m.mu.Unlock()
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				var releaseOnce sync.Once
				release := func() {
					releaseOnce.Do(func() {
						m.mu.Lock()
						delete(m.pending, id)
						m.mu.Unlock()
						m.wg.Done()
					})
				}
				m.wg.Add(1)
				title := "USB 拷贝：" + found.Name
				if body.DryRun {
					title = "USB 拷贝演练：" + found.Name
				}
				roots := []string{}
				for _, p := range []string{found.SourcePath, found.TargetPath} {
					if mr := syshelper.MediaRoot(p); mr != "" {
						roots = append(roots, mr)
					}
				}
				task := s.fsServer.Tasks.StartOnMountsWithDrop(user.ID, "usb-copy", title, found.TargetPath, roots, release, func(ctx context.Context, _ func(int64, int64)) error {
					defer release()
					_, err := m.runTaskWithReservation(ctx, id, body.DryRun, true)
					return err
				})
				writeJSON(w, http.StatusAccepted, map[string]any{"taskId": "task:" + task.ID})
				return
			}

			rec, err := m.runTask(r.Context(), id, body.DryRun)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "任务不存在"})
				} else if errors.Is(err, errUSBCopyBusy) {
					writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
				} else {
					writeJSON(w, http.StatusOK, rec)
				}
				return
			}
			writeJSON(w, http.StatusOK, rec)
			return
		}
	}

	writeJSON(w, http.StatusNotFound, map[string]string{"error": "未找到 USB 拷贝接口"})
}
