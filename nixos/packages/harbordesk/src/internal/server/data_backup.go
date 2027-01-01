package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"harbordesk/internal/cron"
	fsstore "harbordesk/internal/fileshelf/store"
	"harbordesk/internal/fsutil"
	"harbordesk/internal/syshelper"
	"harbordesk/internal/workspace"
)

const (
	maxDataBackupJobs        = 64
	maxDataBackupHistory     = 100
	maxDataBackupOutputBytes = 16 * 1024
	maxSnapshotJSONBytes     = 8 << 20 // 8 MiB
	dataBackupRunTimeout     = 4 * time.Hour
	dataBackupQuickTimeout   = 45 * time.Second
	dataBackupToolCacheTTL   = 5 * time.Minute
)

var (
	reBackupSnapshotID = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)
	reUSBSubDir        = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	reRcloneRemote     = regexp.MustCompile(`^[A-Za-z0-9._-]+:`)
	reRcloneSecretKey  = regexp.MustCompile(`(?i)(secret|token|pass|key|cookie|credential|sasl)`)
	reURLUserInfo      = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/@\s]+):([^/@\s]+)@`)
	errBackupBusy      = errors.New("该备份任务正在执行中，请勿重复启动")
)

type DataBackupJobStored struct {
	BackupHealth
	OverdueAlert      string              `json:"overdueAlert,omitempty"`
	ID                string              `json:"id"`
	Name              string              `json:"name"`
	Kind              string              `json:"kind"` // restic | rclone
	Enabled           bool                `json:"enabled"`
	SourcePaths       []string            `json:"sourcePaths"`
	Target            string              `json:"target"`
	TargetConfig      *BackupTargetConfig `json:"targetConfig,omitempty"`
	Schedule          string              `json:"schedule"` // off | daily | weekly | 5-field cron
	Excludes          []string            `json:"excludes,omitempty"`
	ResticPassword    string              `json:"resticPassword,omitempty"`
	ResticKeepDaily   int                 `json:"resticKeepDaily,omitempty"`
	ResticKeepWeekly  int                 `json:"resticKeepWeekly,omitempty"`
	ResticKeepMonthly int                 `json:"resticKeepMonthly,omitempty"`
	RcloneMode        string              `json:"rcloneMode,omitempty"` // copy | sync
	RcloneConfig      string              `json:"rcloneConfig,omitempty"`
	NotifyOnSuccess   bool                `json:"notifyOnSuccess,omitempty"`
	NotifyOnFailure   bool                `json:"notifyOnFailure"`
	CreatedAt         string              `json:"createdAt"`
	UpdatedAt         string              `json:"updatedAt"`
	LastRunAt         string              `json:"lastRunAt,omitempty"`
	LastStatus        string              `json:"lastStatus,omitempty"` // ok | error | running
	LastSummary       string              `json:"lastSummary,omitempty"`
	LastError         string              `json:"lastError,omitempty"`
	LastDurationMs    int64               `json:"lastDurationMs,omitempty"`
	Volumes           []backupVolume      `json:"volumes,omitempty"`
	resticCredErr     string
	rcloneCredErr     string
	targetCredErr     string
}

func (j DataBackupJobStored) credentialError() string {
	var parts []string
	if j.resticCredErr != "" {
		parts = append(parts, j.resticCredErr)
	}
	if j.rcloneCredErr != "" {
		parts = append(parts, j.rcloneCredErr)
	}
	if j.targetCredErr != "" {
		parts = append(parts, j.targetCredErr)
	}
	return strings.Join(parts, "；")
}

type DataBackupJobView struct {
	BackupHealth
	Overdue           bool                    `json:"overdue"`
	ID                string                  `json:"id"`
	Name              string                  `json:"name"`
	Kind              string                  `json:"kind"`
	Enabled           bool                    `json:"enabled"`
	SourcePaths       []string                `json:"sourcePaths"`
	Target            string                  `json:"target"`
	TargetConfig      *BackupTargetConfigView `json:"targetConfig,omitempty"`
	Schedule          string                  `json:"schedule"`
	NextRunAt         string                  `json:"nextRunAt,omitempty"`
	Excludes          []string                `json:"excludes"`
	HasPassword       bool                    `json:"hasPassword"`
	ResticKeepDaily   int                     `json:"resticKeepDaily"`
	ResticKeepWeekly  int                     `json:"resticKeepWeekly"`
	ResticKeepMonthly int                     `json:"resticKeepMonthly"`
	RcloneMode        string                  `json:"rcloneMode"`
	HasRcloneConfig   bool                    `json:"hasRcloneConfig"`
	NotifyOnSuccess   bool                    `json:"notifyOnSuccess"`
	NotifyOnFailure   bool                    `json:"notifyOnFailure"`
	Running           bool                    `json:"running"`
	CredentialError   string                  `json:"credentialError,omitempty"`
	CreatedAt         string                  `json:"createdAt"`
	UpdatedAt         string                  `json:"updatedAt"`
	LastRunAt         string                  `json:"lastRunAt,omitempty"`
	LastStatus        string                  `json:"lastStatus,omitempty"`
	LastSummary       string                  `json:"lastSummary,omitempty"`
	LastError         string                  `json:"lastError,omitempty"`
	LastDurationMs    int64                   `json:"lastDurationMs,omitempty"`
}

type DataBackupJobInput struct {
	WeeklyVerify      *bool               `json:"weeklyVerify,omitempty"`
	Name              string              `json:"name"`
	Kind              string              `json:"kind"`
	Enabled           *bool               `json:"enabled,omitempty"`
	SourcePaths       []string            `json:"sourcePaths"`
	Target            string              `json:"target"`
	TargetConfig      *BackupTargetConfig `json:"targetConfig,omitempty"`
	ClearTargetSecret bool                `json:"clearTargetSecret,omitempty"`
	Schedule          string              `json:"schedule"`
	Excludes          []string            `json:"excludes,omitempty"`
	ResticPassword    string              `json:"resticPassword,omitempty"`
	ClearPassword     bool                `json:"clearPassword,omitempty"`
	ResticKeepDaily   int                 `json:"resticKeepDaily,omitempty"`
	ResticKeepWeekly  int                 `json:"resticKeepWeekly,omitempty"`
	ResticKeepMonthly int                 `json:"resticKeepMonthly,omitempty"`
	RcloneMode        string              `json:"rcloneMode,omitempty"`
	RcloneConfig      string              `json:"rcloneConfig,omitempty"`
	ClearRcloneConfig bool                `json:"clearRcloneConfig,omitempty"`
	NotifyOnSuccess   *bool               `json:"notifyOnSuccess,omitempty"`
	NotifyOnFailure   *bool               `json:"notifyOnFailure,omitempty"`
}

type DataBackupRunRecord struct {
	ID         string   `json:"id"`
	JobID      string   `json:"jobId"`
	JobName    string   `json:"jobName"`
	Kind       string   `json:"kind"`    // restic | rclone | usb
	Trigger    string   `json:"trigger"` // manual | schedule | usb
	DryRun     bool     `json:"dryRun,omitempty"`
	StartedAt  string   `json:"startedAt"`
	FinishedAt string   `json:"finishedAt"`
	DurationMs int64    `json:"durationMs"`
	Status     string   `json:"status"` // ok | error
	Summary    string   `json:"summary,omitempty"`
	Error      string   `json:"error,omitempty"`
	Output     string   `json:"output,omitempty"`
	Sources    []string `json:"sources,omitempty"`
	Target     string   `json:"target,omitempty"`
}

type DataBackupStatus struct {
	ResticReady   bool     `json:"resticReady"`
	ResticVersion string   `json:"resticVersion,omitempty"`
	RcloneReady   bool     `json:"rcloneReady"`
	RcloneVersion string   `json:"rcloneVersion,omitempty"`
	JobCount      int      `json:"jobCount"`
	EnabledCount  int      `json:"enabledCount"`
	RunningJobIDs []string `json:"runningJobIds"`
}

type ResticSnapshot struct {
	ID       string   `json:"id"`
	ShortID  string   `json:"short_id"`
	Time     string   `json:"time"`
	Hostname string   `json:"hostname"`
	Paths    []string `json:"paths"`
	Tags     []string `json:"tags,omitempty"`
}

type USBBackupRequest struct {
	TargetMount    string   `json:"targetMount"`
	SubDir         string   `json:"subDir,omitempty"`
	SourcePaths    []string `json:"sourcePaths"`
	Engine         string   `json:"engine,omitempty"` // rclone | restic
	ResticPassword string   `json:"resticPassword,omitempty"`
	Excludes       []string `json:"excludes,omitempty"`
	DryRun         bool     `json:"dryRun,omitempty"`
}

type dataBackupCmdFunc func(ctx context.Context, name string, args []string, extraEnv []string) (string, error)
type dataBackupSplitCmdFunc func(ctx context.Context, name string, args []string, extraEnv []string) (stdout string, stderr string, err error)

type dataBackupManager struct {
	guard          func() bool
	protected      func(string) bool
	throttle       func() int
	preflight      syncPreflight
	mu             sync.Mutex
	wg             sync.WaitGroup
	dataDir        string
	jobsDoc        *workspace.Document
	historyDoc     *workspace.Document
	jobs           []DataBackupJobStored
	history        []DataBackupRunRecord
	running        map[string]bool
	restoreTargets map[string]string
	pending        map[string]bool
	nowFn          func() time.Time
	runCmd         dataBackupCmdFunc
	runCmdSplit    dataBackupSplitCmdFunc
	lookPath       func(string) (string, error)
	isMountPoint   func(string) bool
	probeVolume    func(context.Context, string) (backupVolume, error)
	notifyFn       func(event, severity, dedupKey, title, body string)
	toolCacheAt    time.Time
	toolCacheRst   bool
	toolCacheRstV  string
	toolCacheRcl   bool
	toolCacheRclV  string
}

func defaultDataBackupRunCmd(ctx context.Context, name string, args []string, extraEnv []string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(currentSanitizedEnv(), extraEnv...)
	tb := &tailBuffer{max: maxDataBackupOutputBytes}
	cmd.Stdout = tb
	cmd.Stderr = tb
	err := cmd.Run()
	return strings.TrimSpace(tb.String()), err
}

func defaultDataBackupRunCmdSplit(ctx context.Context, name string, args []string, extraEnv []string) (string, string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(currentSanitizedEnv(), extraEnv...)
	var outBuf bytes.Buffer
	outLB := &limitedBuffer{buf: &outBuf, max: maxSnapshotJSONBytes}
	errTB := &tailBuffer{max: maxDataBackupOutputBytes}
	cmd.Stdout = outLB
	cmd.Stderr = errTB
	err := cmd.Run()
	outLB.mu.Lock()
	outStr := strings.TrimSpace(outBuf.String())
	outTrunc := outLB.truncated
	outLB.mu.Unlock()
	errStr := strings.TrimSpace(errTB.String())
	if err == nil && outTrunc {
		return outStr, errStr, fmt.Errorf("输出超过最大限制（%d 字节）", maxSnapshotJSONBytes)
	}
	return outStr, errStr, err
}

type tailBuffer struct {
	mu        sync.Mutex
	buf       []byte
	max       int
	truncated bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	origLen := len(p)
	if t.max <= 0 {
		if origLen > 0 {
			t.truncated = true
		}
		return origLen, nil
	}
	if len(p) >= t.max {
		t.buf = append(t.buf[:0], p[len(p)-t.max:]...)
		t.truncated = true
		return origLen, nil
	}
	if len(t.buf)+len(p) > t.max {
		drop := len(t.buf) + len(p) - t.max
		copy(t.buf, t.buf[drop:])
		t.buf = t.buf[:len(t.buf)-drop]
		t.truncated = true
	}
	t.buf = append(t.buf, p...)
	return origLen, nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := trimLeadingInvalidUTF8(t.buf)
	if t.truncated {
		return "...(已截断前面日志)\n" + s
	}
	return s
}

func trimLeadingInvalidUTF8(b []byte) string {
	i := 0
	for i < len(b) && (b[i]&0xC0) == 0x80 {
		i++
	}
	return string(b[i:])
}

func trimTailUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return "...(已截断前面日志)\n" + trimLeadingInvalidUTF8([]byte(s[len(s)-maxBytes:]))
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       *bytes.Buffer
	max       int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	origLen := len(p)
	remain := l.max - l.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			p = p[:remain]
			l.truncated = true
		}
		_, _ = l.buf.Write(p)
	} else if len(p) > 0 {
		l.truncated = true
	}
	return origLen, nil
}

var mountInfoUnescaper = strings.NewReplacer(
	`\040`, " ",
	`\011`, "\t",
	`\012`, "\n",
	`\134`, `\`,
)

func unescapeMountInfoPath(s string) string {
	return mountInfoUnescaper.Replace(s)
}

func defaultIsMountPoint(target string) bool {
	if runtime.GOOS != "linux" {
		st, err := os.Stat(target)
		return err == nil && st.IsDir()
	}
	clean := path.Clean(strings.TrimSpace(target))
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 {
			mp := unescapeMountInfoPath(fields[4])
			if path.Clean(mp) == clean {
				return true
			}
		}
	}
	return false
}

func newDataBackupManager(jobsDoc, historyDoc *workspace.Document, notifyFn func(event, severity, dedupKey, title, body string)) (*dataBackupManager, error) {
	return newDataBackupManagerWithDataDir(jobsDoc, historyDoc, "", notifyFn)
}

func newDataBackupManagerWithDataDir(jobsDoc, historyDoc *workspace.Document, dataDir string, notifyFn func(event, severity, dedupKey, title, body string)) (*dataBackupManager, error) {
	m := &dataBackupManager{
		dataDir:        dataDir,
		jobsDoc:        jobsDoc,
		historyDoc:     historyDoc,
		jobs:           []DataBackupJobStored{},
		history:        []DataBackupRunRecord{},
		running:        map[string]bool{},
		restoreTargets: map[string]string{},
		pending:        map[string]bool{},
		nowFn:          time.Now,
		runCmd:         defaultDataBackupRunCmd,
		runCmdSplit:    defaultDataBackupRunCmdSplit,
		lookPath:       exec.LookPath,
		isMountPoint:   defaultIsMountPoint,
		probeVolume:    defaultBackupProbe(),
		notifyFn:       notifyFn,
	}
	if jobsDoc != nil {
		if raw, err := jobsDoc.Load(); err == nil && len(raw) > 0 {
			var list []DataBackupJobStored
			if err := json.Unmarshal(raw, &list); err != nil {
				return nil, fmt.Errorf("解析数据备份任务失败：%w", err)
			}
			for i := range list {
				if list[i].ResticPassword != "" {
					if plain, err := fsstore.UnprotectConfigJSON(list[i].ResticPassword); err == nil {
						list[i].ResticPassword = plain
					} else {
						log.Printf("[data-backup] warning: decrypt resticPassword for job %s failed: %v", list[i].ID, err)
						list[i].ResticPassword = ""
						list[i].resticCredErr = "Restic 仓库密码解密失败，请重新填写"
					}
				}
				if list[i].RcloneConfig != "" {
					if plain, err := fsstore.UnprotectConfigJSON(list[i].RcloneConfig); err == nil {
						list[i].RcloneConfig = plain
					} else {
						log.Printf("[data-backup] warning: decrypt rcloneConfig for job %s failed: %v", list[i].ID, err)
						list[i].RcloneConfig = ""
						list[i].rcloneCredErr = "rclone 配置解密失败，请重新填写"
					}
				}
				if list[i].TargetConfig != nil {
					if terr := unprotectBackupTargetConfig(list[i].TargetConfig); terr != "" {
						log.Printf("[data-backup] warning: decrypt targetConfig for job %s failed: %s", list[i].ID, terr)
						list[i].targetCredErr = terr
					}
				}
				if list[i].LastStatus == "running" {
					list[i].LastStatus = "error"
					list[i].LastError = "服务重启导致上次备份中断"
				}
			}
			m.jobs = list
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if historyDoc != nil {
		if raw, err := historyDoc.Load(); err == nil && len(raw) > 0 {
			var list []DataBackupRunRecord
			if err := json.Unmarshal(raw, &list); err == nil {
				if len(list) > maxDataBackupHistory {
					list = list[:maxDataBackupHistory]
				}
				m.history = list
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	for i := range m.jobs {
		migrateBackupHistory(&m.jobs[i], m.history)
	}
	if m.dataDir != "" {
		tmpDir := filepath.Join(m.dataDir, "runtime", "tmp")
		if entries, err := os.ReadDir(tmpDir); err == nil {
			for _, e := range entries {
				name := e.Name()
				if strings.HasPrefix(name, "hd-rclone-") && strings.HasSuffix(name, ".conf") {
					_ = os.Remove(filepath.Join(tmpDir, name))
				} else if strings.HasPrefix(name, "hd-verify-") {
					removeAllWritable(filepath.Join(tmpDir, name))
				}
			}
		}
	}
	return m, nil
}

func (s *Server) initDataBackups() error {
	jobsDoc, err := workspace.NewDocument(s.fsDB.SQL, "data_backup_jobs", "")
	if err != nil {
		return err
	}
	historyDoc, err := workspace.NewDocument(s.fsDB.SQL, "data_backup_history", "")
	if err != nil {
		return err
	}
	notifyFn := func(event, severity, dedupKey, title, body string) {
		if s.notifications != nil {
			s.handleEngineAlert(event, severity, dedupKey, title, body)
		}
	}
	mgr, err := newDataBackupManagerWithDataDir(jobsDoc, historyDoc, s.cfg.DataDir, notifyFn)
	if err != nil {
		return err
	}
	s.dataBackups = mgr
	return nil
}

func (m *dataBackupManager) Close() {
	if m == nil {
		return
	}
	m.wg.Wait()
}

func newDataBackupID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "bk-" + hex.EncodeToString(b[:])
}

func resolveBackupPathWithAncestor(cleaned string) (string, error) {
	return fsutil.ResolveExistingAncestor(cleaned, fsutil.EvalPOSIXSymlinks)
}

func isProtectedSystemPath(target, extraDataDir string) bool {
	blocked := []string{
		"/srv/storage/system",
		"/srv/storage/appdata/harbordesk",
		"/srv/storage/syshelper",
	}
	if d := strings.TrimSpace(extraDataDir); d != "" && strings.HasPrefix(d, "/") {
		blocked = append(blocked, path.Clean(d))
		if res, err := resolveBackupPathWithAncestor(path.Clean(d)); err == nil {
			blocked = append(blocked, res)
		}
	}
	for _, b := range blocked {
		if target == b || strings.HasPrefix(target, b+"/") || strings.HasPrefix(b, target+"/") {
			return true
		}
	}
	return false
}

func isAllowedBackupSourcePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\x00\r\n") {
		return "", fmt.Errorf("源路径 %q 必须是合法的绝对路径", raw)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("源路径 %q 不能包含 '..'", raw)
		}
	}
	cleaned := path.Clean(p)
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
	if okClean && okResolved {
		return cleaned, nil
	}
	return "", fmt.Errorf("源路径 %q 必须位于 /srv/storage、/srv/pools、/mnt 或 /srv/data-ssd 下（不得通过符号链接越界）", cleaned)
}

func validateBackupTarget(kind, raw string) (string, error) {
	return validateBackupTargetWithDataDir(kind, raw, "")
}

func validateBackupTargetWithDataDir(kind, raw, extraDataDir string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" || len(t) > 1024 || strings.ContainsAny(t, "\x00\r\n") {
		return "", errors.New("备份目标地址不能为空且不能包含换行符")
	}
	if strings.HasPrefix(t, "-") {
		return "", errors.New("备份目标地址不能以 '-' 开头")
	}
	if strings.HasPrefix(t, "/") {
		for _, seg := range strings.Split(t, "/") {
			if seg == ".." {
				return "", errors.New("本地备份目标不能包含 '..'")
			}
		}
		cleaned := path.Clean(t)
		resolved, err := resolveBackupPathWithAncestor(cleaned)
		if err != nil {
			return "", err
		}
		if isProtectedSystemPath(cleaned, extraDataDir) || isProtectedSystemPath(resolved, extraDataDir) {
			return "", errors.New("禁止将备份目标指向 HarborDesk 系统或数据库目录")
		}
		okClean, okResolved := false, false
		for _, prefix := range []string{"/mnt/", "/srv/pools/", "/srv/storage/"} {
			if strings.HasPrefix(cleaned, prefix) {
				okClean = true
			}
			if strings.HasPrefix(resolved, prefix) {
				okResolved = true
			}
		}
		if okClean && okResolved {
			return cleaned, nil
		}
		return "", errors.New("本地备份目标必须位于 /mnt/、/srv/pools/ 或 /srv/storage/ 子目录下（不得通过符号链接越界）")
	}
	if kind == "restic" {
		if strings.HasPrefix(t, "rclone:") {
			rest := strings.TrimPrefix(t, "rclone:")
			if !reRcloneRemote.MatchString(rest) {
				return "", errors.New("Restic 的 rclone: 目标必须使用 remote:路径 格式（禁止连接串参数或本地后端覆盖）")
			}
			return t, nil
		}
		for _, scheme := range []string{"sftp:", "s3:", "b2:", "azure:", "gs:", "rest:"} {
			if strings.HasPrefix(t, scheme) && len(t) > len(scheme) {
				return t, nil
			}
		}
		return "", errors.New("Restic 仓库地址必须是受允许的本地路径或 sftp:/s3:/rest:/rclone:/b2:/azure:/gs: 远端仓库")
	}
	// rclone remote:path
	if !reRcloneRemote.MatchString(t) {
		return "", errors.New("Rclone 目标必须是本地路径或 remote:路径 格式（例如 aliyun:nas-backup）")
	}
	return t, nil
}

func validateRestoreTargetDir(raw string) (string, error) {
	return validateRestoreTargetDirWithDataDir(raw, "")
}

func validateRestoreTargetDirWithDataDir(raw, extraDataDir string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\x00\r\n") {
		return "", errors.New("恢复目标目录必须是合法的绝对路径")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", errors.New("恢复目标目录不能包含 '..'")
		}
	}
	cleaned := path.Clean(p)
	resolved, err := resolveBackupPathWithAncestor(cleaned)
	if err != nil {
		return "", err
	}
	if isProtectedSystemPath(cleaned, extraDataDir) || isProtectedSystemPath(resolved, extraDataDir) {
		return "", errors.New("禁止直接恢复到 HarborDesk 系统或数据库目录")
	}
	okClean, okResolved := false, false
	for _, prefix := range []string{"/srv/storage/", "/srv/pools/", "/mnt/"} {
		if strings.HasPrefix(cleaned, prefix) {
			okClean = true
		}
		if strings.HasPrefix(resolved, prefix) {
			okResolved = true
		}
	}
	if okClean && okResolved {
		return cleaned, nil
	}
	return "", errors.New("恢复目标目录必须位于 /srv/storage/、/srv/pools/ 或 /mnt/ 子目录下（不得通过符号链接越界）")
}

func normalizeBackupPaths(paths []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(paths))
	for _, raw := range paths {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		cleaned, err := isAllowedBackupSourcePath(raw)
		if err != nil {
			return nil, err
		}
		if !seen[cleaned] {
			seen[cleaned] = true
			out = append(out, cleaned)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("请至少选择一个备份源目录")
	}
	return out, nil
}

func normalizeExcludes(excludes []string) ([]string, error) {
	out := make([]string, 0, len(excludes))
	seen := map[string]bool{}
	for _, raw := range excludes {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.ContainsAny(s, "\x00\r\n") || len(s) > 256 {
			return nil, fmt.Errorf("排除规则 %q 无效", s)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

func redactTargetURL(raw string) string {
	redacted := reURLUserInfo.ReplaceAllString(raw, "${1}${2}:***@")
	if strings.HasPrefix(redacted, "rest:") {
		if u, err := url.Parse(strings.TrimPrefix(redacted, "rest:")); err == nil && u.User != nil {
			if _, hasPass := u.User.Password(); hasPass {
				u.User = url.UserPassword(u.User.Username(), "***")
				return "rest:" + u.String()
			}
		}
	}
	return redacted
}

func extractRcloneSecrets(conf string) []string {
	var out []string
	for _, line := range strings.Split(conf, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "[") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		if reRcloneSecretKey.MatchString(strings.TrimSpace(k)) {
			val := strings.TrimSpace(v)
			if val != "" {
				out = append(out, val)
			}
		}
	}
	return out
}

func scrubBackupOutput(out string, secrets ...string) string {
	out = reURLUserInfo.ReplaceAllString(out, "${1}${2}:***@")
	for _, sec := range secrets {
		if sec != "" && len(sec) >= 2 {
			out = strings.ReplaceAll(out, sec, "***")
		}
	}
	return out
}

func scrubJobOutput(out string, job DataBackupJobStored) string {
	secrets := append([]string{job.ResticPassword}, extractRcloneSecrets(job.RcloneConfig)...)
	secrets = append(secrets, job.TargetConfig.secrets()...)
	return scrubBackupOutput(out, secrets...)
}

func (m *dataBackupManager) saveJobsLocked() error {
	if m.jobsDoc == nil {
		return nil
	}
	enc := make([]DataBackupJobStored, len(m.jobs))
	for i, j := range m.jobs {
		cp := j
		var err error
		if cp.ResticPassword != "" {
			if cp.ResticPassword, err = fsstore.ProtectConfigJSON(cp.ResticPassword); err != nil {
				return err
			}
		}
		if cp.RcloneConfig != "" {
			if cp.RcloneConfig, err = fsstore.ProtectConfigJSON(cp.RcloneConfig); err != nil {
				return err
			}
		}
		if cp.TargetConfig != nil {
			if cp.TargetConfig, err = protectBackupTargetConfig(cp.TargetConfig); err != nil {
				return err
			}
		}
		enc[i] = cp
	}
	data, err := json.Marshal(enc)
	if err != nil {
		return err
	}
	return m.jobsDoc.Save(data)
}

func (m *dataBackupManager) appendHistory(rec DataBackupRunRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.history = append([]DataBackupRunRecord{rec}, m.history...)
	if len(m.history) > maxDataBackupHistory {
		m.history = m.history[:maxDataBackupHistory]
	}
	if m.historyDoc != nil {
		if data, err := json.Marshal(m.history); err == nil {
			if serr := m.historyDoc.Save(data); serr != nil {
				log.Printf("[data-backup] warning: save history failed: %v", serr)
			}
		}
	}
}

func (m *dataBackupManager) isBusyLocked(key string) bool {
	return m.running[key] || m.pending[key]
}

func (m *dataBackupManager) jobViewLocked(j DataBackupJobStored) DataBackupJobView {
	nextRun := ""
	if j.Enabled && j.Schedule != "" && j.Schedule != "off" {
		switch j.Schedule {
		case "daily", "weekly":
			nextRun = "等待首次调度"
			if t, err := time.Parse(time.RFC3339, j.LastRunAt); err == nil {
				nextRun = t.Add(backupInterval(j.Schedule)).Local().Format("2006-01-02 15:04 MST")
			}
		default:
			if nr, err := cron.NextRun(j.Schedule, m.nowFn()); err == nil {
				nextRun = nr
			}
		}
	}
	ex := make([]string, len(j.Excludes))
	copy(ex, j.Excludes)
	sources := make([]string, len(j.SourcePaths))
	copy(sources, j.SourcePaths)
	rcMode := j.RcloneMode
	if rcMode == "" {
		rcMode = "copy"
	}
	return DataBackupJobView{
		BackupHealth: j.BackupHealth, Overdue: backupOverdue(j, m.nowFn()),
		ID:                j.ID,
		Name:              j.Name,
		Kind:              j.Kind,
		Enabled:           j.Enabled,
		SourcePaths:       sources,
		Target:            redactTargetURL(j.Target),
		TargetConfig:      j.TargetConfig.view(),
		Schedule:          j.Schedule,
		NextRunAt:         nextRun,
		Excludes:          ex,
		HasPassword:       j.ResticPassword != "",
		ResticKeepDaily:   j.ResticKeepDaily,
		ResticKeepWeekly:  j.ResticKeepWeekly,
		ResticKeepMonthly: j.ResticKeepMonthly,
		RcloneMode:        rcMode,
		HasRcloneConfig:   j.RcloneConfig != "",
		NotifyOnSuccess:   j.NotifyOnSuccess,
		NotifyOnFailure:   j.NotifyOnFailure,
		Running:           m.isBusyLocked(j.ID),
		CredentialError:   j.credentialError(),
		CreatedAt:         j.CreatedAt,
		UpdatedAt:         j.UpdatedAt,
		LastRunAt:         j.LastRunAt,
		LastStatus:        j.LastStatus,
		LastSummary:       j.LastSummary,
		LastError:         j.LastError,
		LastDurationMs:    j.LastDurationMs,
	}
}

func (m *dataBackupManager) status(ctx context.Context) DataBackupStatus {
	st := DataBackupStatus{RunningJobIDs: []string{}}
	now := m.nowFn()
	m.mu.Lock()
	cacheValid := !m.toolCacheAt.IsZero() && now.Sub(m.toolCacheAt) < dataBackupToolCacheTTL
	rstReady, rstVer := m.toolCacheRst, m.toolCacheRstV
	rclReady, rclVer := m.toolCacheRcl, m.toolCacheRclV
	m.mu.Unlock()

	if !cacheValid {
		interrupted := false
		rstReady, rstVer = false, ""
		if _, err := m.lookPath("restic"); err == nil {
			rstReady = true
			qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if out, err := m.runCmd(qCtx, "restic", []string{"version"}, nil); err == nil {
				if line, _, _ := strings.Cut(out, "\n"); line != "" {
					rstVer = strings.TrimSpace(line)
				}
			} else if ctx.Err() != nil {
				interrupted = true
			}
			cancel()
		}
		rclReady, rclVer = false, ""
		if _, err := m.lookPath("rclone"); err == nil {
			rclReady = true
			qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if out, err := m.runCmd(qCtx, "rclone", []string{"version"}, nil); err == nil {
				if line, _, _ := strings.Cut(out, "\n"); line != "" {
					rclVer = strings.TrimSpace(line)
				}
			} else if ctx.Err() != nil {
				interrupted = true
			}
			cancel()
		}
		if !interrupted {
			m.mu.Lock()
			m.toolCacheAt = now
			m.toolCacheRst, m.toolCacheRstV = rstReady, rstVer
			m.toolCacheRcl, m.toolCacheRclV = rclReady, rclVer
			m.mu.Unlock()
		}
	}

	st.ResticReady = rstReady
	st.ResticVersion = rstVer
	st.RcloneReady = rclReady
	st.RcloneVersion = rclVer

	m.mu.Lock()
	st.JobCount = len(m.jobs)
	for _, j := range m.jobs {
		if j.Enabled {
			st.EnabledCount++
		}
	}
	seenBusy := map[string]bool{}
	for id, busy := range m.running {
		if busy && !seenBusy[id] {
			seenBusy[id] = true
			st.RunningJobIDs = append(st.RunningJobIDs, id)
		}
	}
	for id, pend := range m.pending {
		if pend && !seenBusy[id] {
			seenBusy[id] = true
			st.RunningJobIDs = append(st.RunningJobIDs, id)
		}
	}
	m.mu.Unlock()
	return st
}

func isRcloneRemoteRef(target string) bool {
	if strings.HasPrefix(target, ":") {
		return false
	}
	return reRcloneRemote.MatchString(target) && (strings.IndexByte(target, '/') < 0 || strings.IndexByte(target, ':') < strings.IndexByte(target, '/'))
}

func validateRcloneLocalRef(section, field, target, dataDir string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("rclone 配置 [%s] 的 %s 不能为空", section, field)
	}
	if strings.HasPrefix(target, ":") {
		return fmt.Errorf("rclone 配置 [%s] 的 %s 禁止使用连接串语法", section, field)
	}
	if isRcloneRemoteRef(target) {
		return nil
	}
	if strings.ContainsAny(target, "\x00\r\n") {
		return fmt.Errorf("rclone 配置 [%s] 的 %s 路径无效", section, field)
	}
	if !strings.HasPrefix(target, "/") {
		return fmt.Errorf("rclone 配置 [%s] 的 %s 本地路径必须为绝对路径", section, field)
	}
	for _, seg := range strings.Split(target, "/") {
		if seg == ".." {
			return fmt.Errorf("rclone 配置 [%s] 的 %s 路径不能包含 '..'", section, field)
		}
	}
	cleaned := path.Clean(target)
	resolved, err := resolveBackupPathWithAncestor(cleaned)
	if err != nil {
		return fmt.Errorf("rclone 配置 [%s] 的 %s 路径解析失败：%w", section, field, err)
	}
	if isProtectedSystemPath(cleaned, dataDir) || isProtectedSystemPath(resolved, dataDir) {
		return fmt.Errorf("rclone 配置 [%s] 的 %s 禁止指向 HarborDesk 系统或数据库目录", section, field)
	}
	okClean, okResolved := false, false
	for _, prefix := range []string{"/srv/storage/", "/srv/pools/", "/mnt/"} {
		if strings.HasPrefix(cleaned, prefix) {
			okClean = true
		}
		if strings.HasPrefix(resolved, prefix) {
			okResolved = true
		}
	}
	if !okClean || !okResolved {
		return fmt.Errorf("rclone 配置 [%s] 的 %s 本地路径必须位于 /srv/storage/、/srv/pools/ 或 /mnt/ 子目录下", section, field)
	}
	return nil
}

func splitRcloneUpstreams(raw string) []string {
	var tokens []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == ' ' || c == '\t' {
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func stripUnionUpstreamMode(tok string) string {
	for _, suffix := range []string{":ro", ":nc", ":ff"} {
		if strings.HasSuffix(tok, suffix) {
			return strings.TrimSuffix(tok, suffix)
		}
	}
	return tok
}

// validateRcloneConfig is a misconfiguration guard (blocking type = local,
// connection-string backends, and out-of-bounds local paths in alias or
// composite/wrapper backends such as crypt, compress, chunker, cache, hasher,
// union, and combine).
func validateRcloneConfig(conf, dataDir string) error {
	if strings.TrimSpace(conf) == "" {
		return nil
	}
	section := ""
	rType := ""
	remoteVal := ""
	upstreamsVal := ""
	checkSection := func() error {
		if section == "" {
			return nil
		}
		typ := strings.ToLower(strings.TrimSpace(rType))
		if typ == "local" {
			return fmt.Errorf("rclone 配置 [%s] 禁止使用 type = local（请直接使用本地路径作为源或目标）", section)
		}
		switch typ {
		case "alias", "crypt", "compress", "chunker", "cache", "hasher", "symlink":
			if typ == "alias" || strings.TrimSpace(remoteVal) != "" {
				if err := validateRcloneLocalRef(section, typ+" remote", remoteVal, dataDir); err != nil {
					return err
				}
			}
		case "union":
			for _, tok := range splitRcloneUpstreams(upstreamsVal) {
				target := stripUnionUpstreamMode(tok)
				if err := validateRcloneLocalRef(section, "union upstreams", target, dataDir); err != nil {
					return err
				}
			}
		case "combine":
			for _, tok := range splitRcloneUpstreams(upstreamsVal) {
				target := tok
				if _, rhs, ok := strings.Cut(tok, "="); ok {
					target = rhs
				}
				if err := validateRcloneLocalRef(section, "combine upstreams", target, dataDir); err != nil {
					return err
				}
			}
		}
		if strings.HasPrefix(strings.TrimSpace(remoteVal), ":") {
			return fmt.Errorf("rclone 配置 [%s] 的 remote 禁止使用连接串语法", section)
		}
		if strings.HasPrefix(strings.TrimSpace(upstreamsVal), ":") {
			return fmt.Errorf("rclone 配置 [%s] 的 upstreams 禁止使用连接串语法", section)
		}
		return nil
	}
	for _, line := range strings.Split(conf, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if err := checkSection(); err != nil {
				return err
			}
			section = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			rType = ""
			remoteVal = ""
			upstreamsVal = ""
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "type":
			rType = strings.TrimSpace(v)
		case "remote":
			remoteVal = strings.TrimSpace(v)
		case "upstreams":
			upstreamsVal = strings.TrimSpace(v)
		}
	}
	return checkSection()
}

func checkNoSourceTargetOverlap(sources []string, target string) error {
	if !strings.HasPrefix(target, "/") {
		return nil
	}
	cleanT := path.Clean(target)
	resT, err := resolveBackupPathWithAncestor(cleanT)
	if err != nil {
		resT = cleanT
	}
	for _, src := range sources {
		cleanS := path.Clean(src)
		resS, serr := resolveBackupPathWithAncestor(cleanS)
		if serr != nil {
			resS = cleanS
		}
		if cleanT == cleanS || strings.HasPrefix(cleanT, cleanS+"/") || strings.HasPrefix(cleanS, cleanT+"/") ||
			resT == resS || strings.HasPrefix(resT, resS+"/") || strings.HasPrefix(resS, resT+"/") {
			return fmt.Errorf("备份目标 %q 与源目录 %q 存在重叠或包含关系，请使用独立目录或外接盘", target, src)
		}
	}
	return nil
}

func applyDataBackupJobInput(base DataBackupJobStored, in DataBackupJobInput, isNew bool, now string) (DataBackupJobStored, error) {
	return applyDataBackupJobInputWithDataDir(base, in, isNew, now, "")
}

func applyDataBackupJobInputWithDataDir(base DataBackupJobStored, in DataBackupJobInput, isNew bool, now, dataDir string) (DataBackupJobStored, error) {
	j := base
	prevKind := base.Kind
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 80 || strings.ContainsAny(name, "\x00\r\n") {
		return base, errors.New("任务名称不能为空（最多 80 字符）")
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "restic" && kind != "rclone" {
		return base, errors.New("备份引擎仅支持 restic 或 rclone")
	}
	sources, err := normalizeBackupPaths(in.SourcePaths)
	if err != nil {
		return base, err
	}
	if err := validateBackupNames(kind, sources); err != nil {
		return base, err
	}
	targetInput := in.Target
	var targetCfg *BackupTargetConfig
	if in.TargetConfig != nil {
		typ := strings.ToLower(strings.TrimSpace(in.TargetConfig.Type))
		if typ != "" && typ != "local" {
			built, cfg, berr := buildTargetFromConfig(kind, base.TargetConfig, in.TargetConfig, in.ClearTargetSecret)
			if berr != nil {
				return base, berr
			}
			targetInput = built
			targetCfg = cfg
		}
	} else if !isNew && base.TargetConfig != nil && !in.ClearTargetSecret && kind == prevKind &&
		(strings.TrimSpace(in.Target) == "" || strings.TrimSpace(in.Target) == base.Target) {
		cp := *base.TargetConfig
		targetCfg = &cp
		targetInput = base.Target
	}
	target, err := validateBackupTargetWithDataDir(kind, targetInput, dataDir)
	if err != nil {
		return base, err
	}
	if err := checkNoSourceTargetOverlap(sources, target); err != nil {
		return base, err
	}
	schedRaw := strings.TrimSpace(in.Schedule)
	if schedRaw == "" {
		schedRaw = "off"
	}
	sched, err := cron.NormalizeSchedule(schedRaw)
	if err != nil {
		return base, fmt.Errorf("定时计划无效：%w", err)
	}
	excludes, err := normalizeExcludes(in.Excludes)
	if err != nil {
		return base, err
	}
	if in.ResticKeepDaily < 0 || in.ResticKeepDaily > 365 ||
		in.ResticKeepWeekly < 0 || in.ResticKeepWeekly > 104 ||
		in.ResticKeepMonthly < 0 || in.ResticKeepMonthly > 120 {
		return base, errors.New("版本保留份数超出合理范围")
	}
	rcloneMode := strings.ToLower(strings.TrimSpace(in.RcloneMode))
	if rcloneMode == "" {
		rcloneMode = "copy"
	}
	if rcloneMode != "copy" && rcloneMode != "sync" {
		return base, errors.New("Rclone 模式仅支持 copy 或 sync")
	}

	j.Name = name
	j.Kind = kind
	j.SourcePaths = sources
	j.Target = target
	j.TargetConfig = targetCfg
	j.targetCredErr = ""
	j.Schedule = sched
	j.Excludes = excludes
	j.ResticKeepDaily = in.ResticKeepDaily
	j.ResticKeepWeekly = in.ResticKeepWeekly
	j.ResticKeepMonthly = in.ResticKeepMonthly
	j.RcloneMode = rcloneMode

	if in.Enabled != nil {
		j.Enabled = *in.Enabled
	} else if isNew {
		j.Enabled = true
	}
	if in.NotifyOnSuccess != nil {
		j.NotifyOnSuccess = *in.NotifyOnSuccess
	}
	if in.WeeklyVerify != nil {
		j.WeeklyVerify = *in.WeeklyVerify
	}
	if kind != "restic" {
		j.WeeklyVerify = false
	}
	if in.NotifyOnFailure != nil {
		j.NotifyOnFailure = *in.NotifyOnFailure
	} else if isNew {
		j.NotifyOnFailure = true
	}

	if !isNew && prevKind != "" && prevKind != kind {
		if kind == "rclone" {
			j.ResticPassword = ""
			j.resticCredErr = ""
		}
	}
	if in.ClearPassword {
		j.ResticPassword = ""
		j.resticCredErr = ""
	} else if in.ResticPassword != "" {
		if strings.ContainsAny(in.ResticPassword, "\x00\r\n") {
			return base, errors.New("仓库密码不能包含换行符")
		}
		j.ResticPassword = in.ResticPassword
		j.resticCredErr = ""
	}
	if kind == "restic" && j.ResticPassword == "" {
		return base, errors.New("Restic 加密仓库必须设置仓库密码")
	}

	if in.ClearRcloneConfig {
		j.RcloneConfig = ""
		j.rcloneCredErr = ""
	} else if strings.TrimSpace(in.RcloneConfig) != "" {
		if len(in.RcloneConfig) > 128*1024 || strings.ContainsRune(in.RcloneConfig, '\x00') {
			return base, errors.New("rclone.conf 内容无效或过大")
		}
		if err := validateRcloneConfig(in.RcloneConfig, dataDir); err != nil {
			return base, err
		}
		j.RcloneConfig = in.RcloneConfig
		j.rcloneCredErr = ""
	}

	if isNew {
		j.ID = newDataBackupID()
		j.CreatedAt = now
	}
	j.UpdatedAt = now
	return j, nil
}

func (m *dataBackupManager) writeTempRcloneConfig(content string) (string, func(), error) {
	return writeTempRcloneConfigIn(m.dataDir, content)
}

func writeTempRcloneConfig(content string) (string, func(), error) {
	return writeTempRcloneConfigIn("", content)
}

func writeTempRcloneConfigIn(dataDir, content string) (string, func(), error) {
	if strings.TrimSpace(content) == "" {
		return "", func() {}, nil
	}
	if err := validateRcloneConfig(content, dataDir); err != nil {
		return "", func() {}, err
	}
	dir := ""
	if strings.TrimSpace(dataDir) != "" {
		dir = filepath.Join(dataDir, "runtime", "tmp")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", func() {}, fmt.Errorf("创建临时 rclone 配置目录失败：%w", err)
		}
	}
	f, err := os.CreateTemp(dir, "hd-rclone-*.conf")
	if err != nil {
		return "", func() {}, fmt.Errorf("创建临时 rclone 配置失败：%w", err)
	}
	name := f.Name()
	_ = f.Chmod(0o600)
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", func() {}, err
	}
	return name, func() { _ = os.Remove(name) }, nil
}

func (m *dataBackupManager) runJob(ctx context.Context, id, trigger string, dryRun bool) (DataBackupRunRecord, error) {
	return m.runJobWithReservation(ctx, id, trigger, dryRun, false)
}

func (m *dataBackupManager) runJobWithReservation(ctx context.Context, id, trigger string, dryRun, fromPending bool) (DataBackupRunRecord, error) {
	m.wg.Add(1)
	defer m.wg.Done()
	m.mu.Lock()
	idx := -1
	for i := range m.jobs {
		if m.jobs[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return DataBackupRunRecord{}, os.ErrNotExist
	}
	if fromPending {
		if m.running[id] {
			m.mu.Unlock()
			return DataBackupRunRecord{}, errBackupBusy
		}
		delete(m.pending, id)
	} else if m.isBusyLocked(id) {
		m.mu.Unlock()
		return DataBackupRunRecord{}, errBackupBusy
	}
	job := m.jobs[idx]
	m.running[id] = true
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		delete(m.running, id)
		m.mu.Unlock()
	}()

	started := m.nowFn().UTC()
	runCtx, cancel := context.WithTimeout(ctx, dataBackupRunTimeout)
	defer cancel()

	var output string
	var runErr error
	var summary string

	switch job.Kind {
	case "restic":
		output, summary, runErr = m.execResticBackup(runCtx, job, dryRun)
	case "rclone":
		output, summary, runErr = m.execRcloneBackup(runCtx, job, dryRun)
	default:
		runErr = fmt.Errorf("不支持的备份类型：%s", job.Kind)
	}

	finished := m.nowFn().UTC()
	rec := DataBackupRunRecord{
		ID:         newDataBackupID(),
		JobID:      job.ID,
		JobName:    job.Name,
		Kind:       job.Kind,
		Trigger:    trigger,
		DryRun:     dryRun,
		StartedAt:  started.Format(time.RFC3339),
		FinishedAt: finished.Format(time.RFC3339),
		DurationMs: finished.Sub(started).Milliseconds(),
		Status:     "ok",
		Summary:    summary,
		Output:     scrubJobOutput(output, job),
		Sources:    append([]string(nil), job.SourcePaths...),
		Target:     redactTargetURL(job.Target),
	}
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			rec.Status = "canceled"
			rec.Error = "任务已手动取消"
		} else {
			rec.Status = "error"
			rec.Error = scrubJobOutput(runErr.Error(), job)
		}
	}

	m.mu.Lock()
	for i := range m.jobs {
		if !dryRun && m.jobs[i].ID == id {
			if rec.Status == "ok" {
				m.jobs[i].LastSuccessAt = rec.FinishedAt
				m.jobs[i].OverdueAlert = ""
			}
			m.jobs[i].LastRunAt = finished.Format(time.RFC3339)
			m.jobs[i].LastStatus = rec.Status
			m.jobs[i].LastSummary = rec.Summary
			m.jobs[i].LastError = rec.Error
			m.jobs[i].LastDurationMs = rec.DurationMs
			if err := m.saveJobsLocked(); err != nil {
				log.Printf("[data-backup] saveJobs failed after run %s: %v", id, err)
			}
			break
		}
	}
	m.mu.Unlock()
	m.appendHistory(rec)

	if m.notifyFn != nil && !dryRun && rec.Status != "canceled" {
		safeTarget := redactTargetURL(job.Target)
		if runErr != nil && job.NotifyOnFailure {
			m.notifyFn("backup", "critical", "data-backup:"+job.ID,
				fmt.Sprintf("数据备份失败：%s", job.Name),
				fmt.Sprintf("引擎：%s\n目标：%s\n错误：%s", job.Kind, safeTarget, rec.Error))
		} else if runErr == nil && job.NotifyOnSuccess {
			m.notifyFn("backup", "info", "data-backup-ok:"+job.ID,
				fmt.Sprintf("数据备份完成：%s", job.Name),
				fmt.Sprintf("引擎：%s\n目标：%s\n%s", job.Kind, safeTarget, rec.Summary))
		}
	}

	return rec, runErr
}

func isResticRepoMissing(out string, err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(out + " " + err.Error())
	return strings.Contains(msg, "is there a repository at the following location") ||
		strings.Contains(msg, "repository does not exist") ||
		strings.Contains(msg, "config file does not exist") ||
		strings.Contains(msg, "unable to open config file")
}

func (m *dataBackupManager) execResticBackup(ctx context.Context, job DataBackupJobStored, dryRun bool) (string, string, error) {
	if err := m.ensureBackupVolumes(ctx, job); err != nil {
		return "", "", err
	}
	if _, err := m.lookPath("restic"); err != nil {
		return "", "", errors.New("宿主机未安装 restic（请确认 homestead.dataBackup.enable = true）")
	}
	env, extraArgs, cleanupCfg, err := m.buildResticEnvAndArgs(ctx, job)
	if err != nil {
		return "", "", err
	}
	defer cleanupCfg()
	if !dryRun && strings.HasPrefix(job.Target, "/") {
		if err := os.MkdirAll(job.Target, 0o750); err != nil {
			return "", "", fmt.Errorf("创建本地 Restic 仓库目录失败：%w", err)
		}
	}

	var logs []string
	// Probe repository; only initialize when the repo genuinely does not exist and not in dry-run.
	if probeOut, err := m.runCmd(ctx, "restic", prependResticExtraArgs(extraArgs, []string{"cat", "config"}), env); err != nil {
		if dryRun {
			return probeOut, "", fmt.Errorf("演练失败：无法读取 Restic 仓库配置（请确认仓库已初始化且密码正确）：%s", scrubJobOutput(probeOut+" "+err.Error(), job))
		}
		if !isResticRepoMissing(probeOut, err) {
			return probeOut, "", fmt.Errorf("读取 Restic 仓库失败（请检查密码、网络或锁状态）：%s", scrubJobOutput(probeOut+" "+err.Error(), job))
		}
		initOut, initErr := m.runCmd(ctx, "restic", prependResticExtraArgs(extraArgs, []string{"init"}), env)
		if initOut != "" {
			logs = append(logs, initOut)
		}
		if initErr != nil {
			return strings.Join(logs, "\n"), "", fmt.Errorf("初始化 Restic 仓库失败：%w", initErr)
		}
	}

	args := []string{"backup", "--tag", "harbordesk", "--tag", job.ID}
	if m.throttle != nil {
		if n := m.throttle(); n > 0 {
			args = append(args, "--limit-upload", fmt.Sprint(n*1024))
		}
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	for _, ex := range job.Excludes {
		args = append(args, "--exclude", ex)
	}
	args = append(args, "--")
	args = append(args, job.SourcePaths...)

	out, err := m.runCmd(ctx, "restic", prependResticExtraArgs(extraArgs, args), env)
	if out != "" {
		logs = append(logs, out)
	}
	if err != nil {
		return strings.Join(logs, "\n"), "", fmt.Errorf("Restic 备份失败：%w", err)
	}

	// Optional retention policy forget --prune.
	if !dryRun && (m.protected == nil || !m.protected(job.ID)) && (m.guard == nil || !m.guard()) && (job.ResticKeepDaily > 0 || job.ResticKeepWeekly > 0 || job.ResticKeepMonthly > 0) {
		forgetArgs := []string{"forget", "--tag", job.ID, "--prune"}
		if job.ResticKeepDaily > 0 {
			forgetArgs = append(forgetArgs, "--keep-daily", fmt.Sprintf("%d", job.ResticKeepDaily))
		}
		if job.ResticKeepWeekly > 0 {
			forgetArgs = append(forgetArgs, "--keep-weekly", fmt.Sprintf("%d", job.ResticKeepWeekly))
		}
		if job.ResticKeepMonthly > 0 {
			forgetArgs = append(forgetArgs, "--keep-monthly", fmt.Sprintf("%d", job.ResticKeepMonthly))
		}
		fOut, fErr := m.runCmd(ctx, "restic", prependResticExtraArgs(extraArgs, forgetArgs), env)
		if fOut != "" {
			logs = append(logs, fOut)
		}
		if fErr != nil {
			return strings.Join(logs, "\n"), "", fmt.Errorf("备份已生成但清理旧快照失败：%w", fErr)
		}
	}

	summary := fmt.Sprintf("已完成 %d 个目录的加密版本快照", len(job.SourcePaths))
	if dryRun {
		summary = "演练完成（Dry-Run，未写入仓库）"
	}
	return strings.Join(logs, "\n"), summary, nil
}

func (m *dataBackupManager) execRcloneBackup(ctx context.Context, job DataBackupJobStored, dryRun bool) (string, string, error) {
	if err := validateBackupNames("rclone", job.SourcePaths); err != nil {
		return "", "", err
	}
	if err := m.ensureBackupVolumes(ctx, job); err != nil {
		return "", "", err
	}
	if _, err := m.lookPath("rclone"); err != nil {
		return "", "", errors.New("宿主机未安装 rclone（请确认 homestead.dataBackup.enable = true）")
	}
	effConf, err := m.buildEffectiveRcloneConfig(ctx, job)
	if err != nil {
		return "", "", err
	}
	cfgPath, cleanupCfg, err := m.writeTempRcloneConfig(effConf)
	if err != nil {
		return "", "", err
	}
	defer cleanupCfg()

	mode := job.RcloneMode
	if mode != "sync" {
		mode = "copy"
	}
	var env []string
	if cfgPath != "" {
		env = append(env, "RCLONE_CONFIG="+cfgPath)
	}

	var logs []string
	multi := len(job.SourcePaths) > 1
	for _, src := range job.SourcePaths {
		if !dryRun && mode == "sync" && m.guard != nil && m.guard() {
			return "", "", errors.New("异常活动保护中，镜像同步已暂停")
		}
		dst := job.Target
		if multi {
			sub := path.Base(src)
			if strings.HasPrefix(dst, "/") {
				dst = path.Join(dst, sub)
			} else {
				dst = strings.TrimRight(dst, "/") + "/" + sub
			}
		}
		if !dryRun && strings.HasPrefix(dst, "/") {
			if err := os.MkdirAll(dst, 0o750); err != nil {
				return strings.Join(logs, "\n"), "", fmt.Errorf("创建目标目录 %s 失败：%w", dst, err)
			}
		}
		args := []string{mode, src, dst, "--stats-one-line", "--stats=0"}
		if m.throttle != nil {
			if n := m.throttle(); n > 0 {
				args = append(args, "--bwlimit", fmt.Sprintf("%dM", n))
			}
		}
		if dryRun {
			args = append(args, "--dry-run")
		}
		for _, ex := range job.Excludes {
			args = append(args, "--exclude", ex)
		}
		if !dryRun && mode == "sync" && m.preflight != nil {
			if err := m.preflight(ctx, args, env); err != nil {
				return strings.Join(logs, "\n"), "", err
			}
		}
		out, err := m.runCmd(ctx, "rclone", args, env)
		if out != "" {
			logs = append(logs, fmt.Sprintf("[%s -> %s]\n%s", src, dst, out))
		}
		if err != nil {
			return strings.Join(logs, "\n"), "", fmt.Errorf("Rclone %s %s 失败：%w", mode, src, err)
		}
	}

	summary := fmt.Sprintf("已通过 rclone %s 同步 %d 个目录", mode, len(job.SourcePaths))
	if dryRun {
		summary = fmt.Sprintf("演练完成（rclone %s --dry-run，未写入目标）", mode)
	}
	return strings.Join(logs, "\n"), summary, nil
}

// Resolve latest within the task, then restore a fixed ID even if another task
// creates a newer snapshot in the same repository while the restore is queued.
func (m *dataBackupManager) resolveJobSnapshot(ctx context.Context, job DataBackupJobStored, id string) (string, error) {
	snapshots, err := m.listResticSnapshots(ctx, job.ID)
	if err != nil {
		return "", err
	}
	if id == "latest" {
		if len(snapshots) == 0 {
			return "", errors.New("当前备份任务暂无可恢复快照")
		}
		latest := snapshots[0]
		for _, snapshot := range snapshots[1:] {
			stamp, e := time.Parse(time.RFC3339Nano, snapshot.Time)
			latestStamp, _ := time.Parse(time.RFC3339Nano, latest.Time)
			if e == nil && stamp.After(latestStamp) {
				latest = snapshot
			}
		}
		return latest.ID, nil
	}
	match := ""
	for _, snapshot := range snapshots {
		if snapshot.ID == id || snapshot.ShortID == id || len(id) >= 4 && strings.HasPrefix(snapshot.ID, id) {
			if match != "" && match != snapshot.ID {
				return "", errors.New("快照 ID 不唯一，请使用完整 ID")
			}
			match = snapshot.ID
		}
	}
	if match == "" {
		return "", fmt.Errorf("快照 %s 不属于当前备份任务（%s）", id, job.Name)
	}
	return match, nil
}

func (m *dataBackupManager) verifySnapshotBelongsToJob(ctx context.Context, job DataBackupJobStored, snapshotID string) error {
	_, err := m.resolveJobSnapshot(ctx, job, snapshotID)
	return err
}

func (m *dataBackupManager) listResticSnapshots(ctx context.Context, id string) ([]ResticSnapshot, error) {
	m.mu.Lock()
	var job *DataBackupJobStored
	for i := range m.jobs {
		if m.jobs[i].ID == id {
			cp := m.jobs[i]
			job = &cp
			break
		}
	}
	m.mu.Unlock()
	if job == nil {
		return nil, os.ErrNotExist
	}
	if job.Kind != "restic" {
		return nil, errors.New("仅 Restic 任务支持快照列表")
	}
	if strings.HasPrefix(job.Target, "/") {
		current, err := m.captureVolumes(ctx, []string{job.Target})
		if err != nil {
			return nil, err
		}
		if err := checkBackupVolumeIdentities(job.Volumes, current); err != nil {
			return nil, err
		}
	}
	if _, err := m.lookPath("restic"); err != nil {
		return nil, errors.New("宿主机未安装 restic")
	}
	env, extraArgs, cleanupCfg, err := m.buildResticEnvAndArgs(ctx, *job)
	if err != nil {
		return nil, errors.New(scrubJobOutput(err.Error(), *job))
	}
	defer cleanupCfg()
	qCtx, cancel := context.WithTimeout(ctx, dataBackupQuickTimeout)
	defer cancel()
	snapArgs := prependResticExtraArgs(extraArgs, []string{"snapshots", "--tag", job.ID, "--json"})
	var stdout, stderr string
	if m.runCmdSplit != nil {
		stdout, stderr, err = m.runCmdSplit(qCtx, "restic", snapArgs, env)
	} else {
		stdout, err = m.runCmd(qCtx, "restic", snapArgs, env)
	}
	if err != nil {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = err.Error()
		}
		return nil, fmt.Errorf("读取 Restic 快照失败：%s", scrubJobOutput(detail, *job))
	}
	if strings.TrimSpace(stdout) == "" || strings.TrimSpace(stdout) == "null" {
		return []ResticSnapshot{}, nil
	}
	var snaps []ResticSnapshot
	if err := json.Unmarshal([]byte(stdout), &snaps); err != nil {
		return nil, fmt.Errorf("解析 Restic 快照列表失败：%w", err)
	}
	return snaps, nil
}

func (m *dataBackupManager) unlockResticRepo(ctx context.Context, id string) (string, error) {
	if m.protected != nil && m.protected(id) {
		return "", errors.New("仅追加任务请在独立维护端解锁")
	}
	m.wg.Add(1)
	defer m.wg.Done()
	m.mu.Lock()
	var job *DataBackupJobStored
	for i := range m.jobs {
		if m.jobs[i].ID == id {
			if m.isBusyLocked(id) {
				m.mu.Unlock()
				return "", errBackupBusy
			}
			cp := m.jobs[i]
			job = &cp
			m.running[id] = true
			break
		}
	}
	m.mu.Unlock()
	if job == nil {
		return "", os.ErrNotExist
	}
	defer func() {
		m.mu.Lock()
		delete(m.running, id)
		m.mu.Unlock()
	}()
	if job.Kind != "restic" {
		return "", errors.New("仅 Restic 任务支持解除仓库锁")
	}
	if _, err := m.lookPath("restic"); err != nil {
		return "", errors.New("宿主机未安装 restic")
	}
	if strings.HasPrefix(job.Target, "/") {
		current, err := m.captureVolumes(ctx, []string{job.Target})
		if err != nil {
			return "", err
		}
		if err := checkBackupVolumeIdentities(job.Volumes, current); err != nil {
			return "", err
		}
	}
	env, extraArgs, cleanupCfg, err := m.buildResticEnvAndArgs(ctx, *job)
	if err != nil {
		return "", errors.New(scrubJobOutput(err.Error(), *job))
	}
	defer cleanupCfg()
	qCtx, cancel := context.WithTimeout(ctx, dataBackupQuickTimeout)
	defer cancel()
	out, err := m.runCmd(qCtx, "restic", prependResticExtraArgs(extraArgs, []string{"unlock"}), env)
	out = scrubJobOutput(out, *job)
	if err != nil {
		return out, fmt.Errorf("解除 Restic 仓库锁失败：%s", scrubJobOutput(out+" "+err.Error(), *job))
	}
	return out, nil
}

func (m *dataBackupManager) restoreResticSnapshot(ctx context.Context, id, snapshotID, targetDir string) (string, error) {
	return m.restoreResticSnapshotWithReservation(ctx, id, snapshotID, targetDir, false)
}

func (m *dataBackupManager) restoreResticSnapshotWithReservation(ctx context.Context, id, snapshotID, targetDir string, fromPending bool) (string, error) {
	m.wg.Add(1)
	defer m.wg.Done()
	snapshotID = strings.TrimSpace(snapshotID)
	if snapshotID != "latest" && !reBackupSnapshotID.MatchString(snapshotID) {
		return "", errors.New("快照 ID 格式无效")
	}
	cleanTarget, err := validateRestoreTargetDirWithDataDir(targetDir, m.dataDir)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	var job *DataBackupJobStored
	for i := range m.jobs {
		if m.jobs[i].ID == id {
			if fromPending {
				if m.running[id] {
					m.mu.Unlock()
					return "", errBackupBusy
				}
				delete(m.pending, id)
			} else if m.isBusyLocked(id) {
				m.mu.Unlock()
				return "", errBackupBusy
			}
			cp := m.jobs[i]
			job = &cp
			m.running[id] = true
			m.restoreTargets[id] = cleanTarget
			break
		}
	}
	m.mu.Unlock()
	if job == nil {
		return "", os.ErrNotExist
	}
	defer func() {
		m.mu.Lock()
		delete(m.running, id)
		delete(m.restoreTargets, id)
		m.mu.Unlock()
	}()
	if job.Kind != "restic" {
		return "", errors.New("仅 Restic 任务支持快照恢复")
	}
	if _, err := m.lookPath("restic"); err != nil {
		return "", errors.New("宿主机未安装 restic")
	}
	snapshotID, err = m.resolveJobSnapshot(ctx, *job, snapshotID)
	if err != nil {
		return "", err
	}
	if err := m.checkRestoreVolumes(ctx, *job, cleanTarget); err != nil {
		return "", err
	}
	if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
		return "", fmt.Errorf("创建恢复目录失败：%w", err)
	}
	env, extraArgs, cleanupCfg, err := m.buildResticEnvAndArgs(ctx, *job)
	if err != nil {
		return "", errors.New(scrubJobOutput(err.Error(), *job))
	}
	defer cleanupCfg()
	started := m.nowFn().UTC()
	rCtx, cancel := context.WithTimeout(ctx, dataBackupRunTimeout)
	defer cancel()
	out, err := m.runCmd(rCtx, "restic", prependResticExtraArgs(extraArgs, []string{"restore", snapshotID, "--target", cleanTarget}), env)
	out = scrubJobOutput(out, *job)
	finished := m.nowFn().UTC()
	rec := DataBackupRunRecord{
		ID:         newDataBackupID(),
		JobID:      job.ID,
		JobName:    job.Name + "（快照恢复 " + snapshotID + "）",
		Kind:       "restore",
		Trigger:    "manual",
		StartedAt:  started.Format(time.RFC3339),
		FinishedAt: finished.Format(time.RFC3339),
		DurationMs: finished.Sub(started).Milliseconds(),
		Status:     "ok",
		Summary:    fmt.Sprintf("已将快照 %s 恢复至 %s", snapshotID, cleanTarget),
		Output:     out,
		Sources:    []string{redactTargetURL(job.Target)},
		Target:     cleanTarget,
	}
	if err != nil {
		rec.Status = "error"
		rec.Error = scrubJobOutput(err.Error(), *job)
		m.appendHistory(rec)
		return out, fmt.Errorf("恢复 Restic 快照失败：%w", err)
	}
	m.appendHistory(rec)
	return out, nil
}

func (m *dataBackupManager) validateUSBBackupRequest(req USBBackupRequest) (mount, target, engine string, sources, excludes []string, err error) {
	mount = path.Clean(strings.TrimSpace(req.TargetMount))
	if syshelper.MediaRoot(mount) != mount {
		return "", "", "", nil, nil, errors.New("USB 目标必须是已挂载的外接卷根目录（/mnt/hd-* 或 /srv/pools/hd-*）")
	}
	if m.isMountPoint != nil && !m.isMountPoint(mount) {
		return "", "", "", nil, nil, fmt.Errorf("目标外接盘 %s 当前未挂载（拒绝写入根分区）", mount)
	}
	sources, err = normalizeBackupPaths(req.SourcePaths)
	if err != nil {
		return "", "", "", nil, nil, err
	}
	excludes, err = normalizeExcludes(req.Excludes)
	if err != nil {
		return "", "", "", nil, nil, err
	}
	subDir := strings.TrimSpace(req.SubDir)
	if subDir == "" {
		subDir = "harbordesk-usb-backup"
	}
	if !reUSBSubDir.MatchString(subDir) || subDir == "." || subDir == ".." {
		return "", "", "", nil, nil, errors.New("USB 备份子目录名仅支持字母、数字、点、下划线和连字符")
	}
	engine = strings.ToLower(strings.TrimSpace(req.Engine))
	if engine == "" {
		engine = "rclone"
	}
	if engine != "rclone" && engine != "restic" {
		return "", "", "", nil, nil, errors.New("USB 备份引擎仅支持 rclone 或 restic")
	}
	if engine == "restic" && strings.TrimSpace(req.ResticPassword) == "" {
		return "", "", "", nil, nil, errors.New("使用 Restic 加密备份到 USB 时请填写仓库密码")
	}
	if err = validateBackupNames(engine, sources); err != nil {
		return
	}
	target = path.Join(mount, subDir)
	if err := checkNoSourceTargetOverlap(sources, target); err != nil {
		return "", "", "", nil, nil, err
	}
	return mount, target, engine, sources, excludes, nil
}

func (m *dataBackupManager) runUSBBackup(ctx context.Context, req USBBackupRequest) (DataBackupRunRecord, error) {
	return m.runUSBBackupWithReservation(ctx, req, false)
}

func (m *dataBackupManager) runUSBBackupWithReservation(ctx context.Context, req USBBackupRequest, fromPending bool) (DataBackupRunRecord, error) {
	m.wg.Add(1)
	defer m.wg.Done()
	mount, target, engine, sources, excludes, err := m.validateUSBBackupRequest(req)
	if err != nil {
		return DataBackupRunRecord{}, err
	}

	usbLockKey := "usb:" + mount
	m.mu.Lock()
	if fromPending {
		if m.running[usbLockKey] {
			m.mu.Unlock()
			return DataBackupRunRecord{}, errBackupBusy
		}
		delete(m.pending, usbLockKey)
	} else if m.isBusyLocked(usbLockKey) {
		m.mu.Unlock()
		return DataBackupRunRecord{}, errBackupBusy
	}
	m.running[usbLockKey] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.running, usbLockKey)
		m.mu.Unlock()
	}()

	started := m.nowFn().UTC()
	runCtx, cancel := context.WithTimeout(ctx, dataBackupRunTimeout)
	defer cancel()

	tempJob := DataBackupJobStored{
		ID:             "usb-oneshot",
		Name:           "USB 一键备份",
		Kind:           engine,
		SourcePaths:    sources,
		Target:         target,
		Excludes:       excludes,
		ResticPassword: req.ResticPassword,
		RcloneMode:     "copy",
	}
	var output, summary string
	var runErr error
	if engine == "restic" {
		output, summary, runErr = m.execResticBackup(runCtx, tempJob, req.DryRun)
	} else {
		output, summary, runErr = m.execRcloneBackup(runCtx, tempJob, req.DryRun)
	}
	if runErr == nil && !req.DryRun && runtime.GOOS == "linux" {
		syncCtx, syncCancel := context.WithTimeout(context.Background(), 120*time.Second)
		out, err := m.runCmd(syncCtx, "sync", []string{"-f", mount}, nil)
		if err != nil {
			runErr = fmt.Errorf("文件已复制，但磁盘缓存落盘失败，请勿拔盘：%s", scrubBackupOutput(out+" "+err.Error(), req.ResticPassword))
		}
		syncCancel()
	}

	finished := m.nowFn().UTC()
	rec := DataBackupRunRecord{
		ID:         newDataBackupID(),
		JobID:      usbLockKey,
		JobName:    "USB 一键备份 (" + filepath.Base(mount) + ")",
		Kind:       "usb",
		Trigger:    "usb",
		DryRun:     req.DryRun,
		StartedAt:  started.Format(time.RFC3339),
		FinishedAt: finished.Format(time.RFC3339),
		DurationMs: finished.Sub(started).Milliseconds(),
		Status:     "ok",
		Summary:    summary,
		Output:     scrubBackupOutput(output, req.ResticPassword),
		Sources:    sources,
		Target:     target,
	}
	if runErr != nil {
		if errors.Is(runErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			rec.Status = "canceled"
			rec.Error = "任务已手动取消"
		} else {
			rec.Status = "error"
			rec.Error = scrubBackupOutput(runErr.Error(), req.ResticPassword)
		}
	}
	m.appendHistory(rec)

	if m.notifyFn != nil && !req.DryRun && rec.Status != "canceled" {
		if runErr != nil {
			m.notifyFn("backup", "critical", usbLockKey, "USB 一键备份失败", fmt.Sprintf("目标：%s\n错误：%s", target, rec.Error))
		} else {
			m.notifyFn("backup", "info", usbLockKey+":ok", "USB 一键备份完成", fmt.Sprintf("目标：%s\n%s（磁盘缓存已落盘，可安全弹出）", target, rec.Summary))
		}
	}
	return rec, runErr
}

func (s *Server) runDataBackupScheduler(ctx context.Context) {
	if s.dataBackups == nil || s.cfg.Demo {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			m := s.dataBackups
			m.mu.Lock()
			var due []string
			for _, j := range m.jobs {
				if !j.Enabled || j.Schedule == "" || j.Schedule == "off" || m.isBusyLocked(j.ID) {
					continue
				}
				if cron.Due(j.Schedule, j.LastRunAt, now) {
					due = append(due, j.ID)
				}
			}
			m.mu.Unlock()
			m.monitorBackups(ctx, now, due)
			for _, id := range due {
				m.wg.Add(1)
				go func(jobID string) {
					defer m.wg.Done()
					if _, err := m.runJob(ctx, jobID, "schedule", false); err != nil {
						log.Printf("[data-backup] scheduled job %s failed: %v", jobID, err)
					}
				}(id)
			}
		}
	}
}

func (s *Server) handleDataBackups(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.Demo {
		s.handleDataBackupsDemo(w, r)
		return
	}
	if s.dataBackups == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "数据备份服务尚未就绪"})
		return
	}
	m := s.dataBackups
	sub := strings.TrimPrefix(r.URL.Path, "/api/harbordesk/data-backups")
	sub = strings.Trim(sub, "/")

	switch {
	case sub == "status":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		writeJSON(w, http.StatusOK, m.status(r.Context()))
		return

	case sub == "history":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		m.mu.Lock()
		items := make([]DataBackupRunRecord, len(m.history))
		copy(items, m.history)
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return

	case sub == "usb-backup":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		if !managementOriginOK(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源执行备份"})
			return
		}
		var req USBBackupRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式无效"})
			return
		}
		if r.URL.Query().Get("async") == "1" && s.fsServer != nil {
			user, ok := s.workspaceUser(w, r)
			if !ok {
				return
			}
			mount, _, _, _, _, err := m.validateUSBBackupRequest(req)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			usbLockKey := "usb:" + mount
			m.mu.Lock()
			busy := m.isBusyLocked(usbLockKey)
			if !busy {
				m.pending[usbLockKey] = true
			}
			m.mu.Unlock()
			if busy {
				writeJSON(w, http.StatusConflict, map[string]string{"error": errBackupBusy.Error()})
				return
			}
			var releaseOnce sync.Once
			release := func() {
				releaseOnce.Do(func() {
					m.mu.Lock()
					delete(m.pending, usbLockKey)
					m.mu.Unlock()
					m.wg.Done()
				})
			}
			m.wg.Add(1)
			roots := m.taskMounts(r.Context(), append(append([]string(nil), req.SourcePaths...), mount))
			task := s.fsServer.Tasks.StartOnMountsWithDrop(user.ID, "data-backup", "USB 一键备份 ("+path.Base(mount)+")", mount, roots, release, func(ctx context.Context, _ func(int64, int64)) error {
				defer release()
				_, err := m.runUSBBackupWithReservation(ctx, req, true)
				return err
			})
			writeJSON(w, http.StatusAccepted, map[string]any{"task": map[string]any{"id": "task:" + task.ID, "status": task.Status}})
			return
		}
		rec, err := m.runUSBBackup(r.Context(), req)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errBackupBusy) {
				status = http.StatusConflict
			} else if rec.ID != "" {
				status = http.StatusInternalServerError
			}
			writeJSON(w, status, map[string]any{"error": err.Error(), "record": rec})
			return
		}
		writeJSON(w, http.StatusOK, rec)
		return

	case sub == "jobs" || sub == "":
		switch r.Method {
		case http.MethodGet:
			m.mu.Lock()
			views := make([]DataBackupJobView, 0, len(m.jobs))
			for _, j := range m.jobs {
				views = append(views, m.jobViewLocked(j))
			}
			m.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"items": views})
		case http.MethodPost:
			if !managementOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源创建备份任务"})
				return
			}
			var in DataBackupJobInput
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "任务参数格式无效"})
				return
			}
			m.mu.Lock()
			full := len(m.jobs) >= maxDataBackupJobs
			dataDir := m.dataDir
			nowStr := m.nowFn().UTC().Format(time.RFC3339)
			m.mu.Unlock()
			if full {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "备份任务数量已达上限"})
				return
			}
			// Run path validation / EvalSymlinks outside m.mu to avoid blocking concurrent requests.
			job, err := applyDataBackupJobInputWithDataDir(DataBackupJobStored{}, in, true, nowStr, dataDir)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			job.Volumes, err = m.captureVolumes(r.Context(), localBackupPaths(job))
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			m.mu.Lock()
			if len(m.jobs) >= maxDataBackupJobs {
				m.mu.Unlock()
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "备份任务数量已达上限"})
				return
			}
			m.jobs = append(m.jobs, job)
			if err := m.saveJobsLocked(); err != nil {
				m.jobs = m.jobs[:len(m.jobs)-1]
				m.mu.Unlock()
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存备份任务失败：" + err.Error()})
				return
			}
			view := m.jobViewLocked(job)
			m.mu.Unlock()
			writeJSON(w, http.StatusCreated, view)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET 和 POST"})
		}
		return
	}

	// Routes under jobs/{id}[/{action}]
	if strings.HasPrefix(sub, "jobs/") {
		rest := strings.TrimPrefix(sub, "jobs/")
		id, action, _ := strings.Cut(rest, "/")
		id = strings.TrimSpace(id)
		if id == "" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
			return
		}
		switch action {
		case "":
			switch r.Method {
			case http.MethodPut:
				if !managementOriginOK(r) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源修改备份任务"})
					return
				}
				var in DataBackupJobInput
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&in); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "任务参数格式无效"})
					return
				}
				m.mu.Lock()
				if m.isBusyLocked(id) {
					m.mu.Unlock()
					writeJSON(w, http.StatusConflict, map[string]string{"error": "任务正在执行中，无法修改"})
					return
				}
				idx := -1
				for i := range m.jobs {
					if m.jobs[i].ID == id {
						idx = i
						break
					}
				}
				if idx < 0 {
					m.mu.Unlock()
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				prev := m.jobs[idx]
				dataDir := m.dataDir
				nowStr := m.nowFn().UTC().Format(time.RFC3339)
				m.mu.Unlock()
				// Validate paths and symlinks outside m.mu.
				updated, err := applyDataBackupJobInputWithDataDir(prev, in, false, nowStr, dataDir)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				if !slices.Equal(prev.SourcePaths, updated.SourcePaths) || prev.Target != updated.Target {
					updated.Volumes, err = m.captureVolumes(r.Context(), localBackupPaths(updated))
					if err != nil {
						writeJSON(w, 400, map[string]string{"error": err.Error()})
						return
					}
				}
				m.mu.Lock()
				if m.isBusyLocked(id) {
					m.mu.Unlock()
					writeJSON(w, http.StatusConflict, map[string]string{"error": "任务正在执行中，无法修改"})
					return
				}
				idx = -1
				for i := range m.jobs {
					if m.jobs[i].ID == id {
						idx = i
						break
					}
				}
				if idx < 0 {
					m.mu.Unlock()
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				live := m.jobs[idx]
				verify := updated.WeeklyVerify
				updated.BackupHealth, updated.OverdueAlert = live.BackupHealth, live.OverdueAlert
				updated.WeeklyVerify = verify
				updated.LastRunAt = live.LastRunAt
				updated.LastStatus = live.LastStatus
				updated.LastSummary = live.LastSummary
				updated.LastError = live.LastError
				updated.LastDurationMs = live.LastDurationMs
				if live.Kind != updated.Kind || live.Target != updated.Target || !slices.Equal(live.SourcePaths, updated.SourcePaths) {
					updated.BackupHealth = BackupHealth{WeeklyVerify: verify}
					updated.LastRunAt, updated.LastStatus, updated.LastSummary, updated.LastError, updated.OverdueAlert, updated.LastDurationMs = "", "", "", "", "", 0
				}
				m.jobs[idx] = updated
				if err := m.saveJobsLocked(); err != nil {
					m.jobs[idx] = live
					m.mu.Unlock()
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存备份任务失败：" + err.Error()})
					return
				}
				view := m.jobViewLocked(updated)
				m.mu.Unlock()
				writeJSON(w, http.StatusOK, view)
			case http.MethodDelete:
				if !managementOriginOK(r) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源删除备份任务"})
					return
				}
				m.mu.Lock()
				if m.isBusyLocked(id) {
					m.mu.Unlock()
					writeJSON(w, http.StatusConflict, map[string]string{"error": "任务正在执行中，无法删除"})
					return
				}
				idx := -1
				for i := range m.jobs {
					if m.jobs[i].ID == id {
						idx = i
						break
					}
				}
				if idx < 0 {
					m.mu.Unlock()
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				prev := append([]DataBackupJobStored(nil), m.jobs...)
				m.jobs = append(m.jobs[:idx], m.jobs[idx+1:]...)
				if err := m.saveJobsLocked(); err != nil {
					m.jobs = prev
					m.mu.Unlock()
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "删除备份任务失败：" + err.Error()})
					return
				}
				m.mu.Unlock()
				writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			default:
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 PUT 和 DELETE"})
			}
			return

		case "run":
			if r.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
				return
			}
			if !managementOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源触发备份"})
				return
			}
			var req struct {
				DryRun bool `json:"dryRun"`
			}
			if r.Body != nil {
				dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
				if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数 JSON 格式无效"})
					return
				}
			}
			if s.fsServer != nil && r.URL.Query().Get("async") == "1" {
				user, ok := s.workspaceUser(w, r)
				if !ok {
					return
				}
				m.mu.Lock()
				var jobName string
				var mountPaths []string
				var found, busy bool
				for _, j := range m.jobs {
					if j.ID == id {
						found = true
						jobName = j.Name
						mountPaths = localBackupPaths(j)
						busy = m.isBusyLocked(id)
						if !busy {
							m.pending[id] = true
						}
						break
					}
				}
				m.mu.Unlock()
				if !found {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				if busy {
					writeJSON(w, http.StatusConflict, map[string]string{"error": errBackupBusy.Error()})
					return
				}
				title := "数据备份：" + jobName
				if req.DryRun {
					title += "（演练）"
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
				roots := m.taskMounts(r.Context(), mountPaths)
				task := s.fsServer.Tasks.StartOnMountsWithDrop(user.ID, "data-backup", title, jobName, roots, release, func(ctx context.Context, _ func(int64, int64)) error {
					defer release()
					_, err := m.runJobWithReservation(ctx, id, "manual", req.DryRun, true)
					return err
				})
				writeJSON(w, http.StatusAccepted, map[string]any{"task": map[string]any{"id": "task:" + task.ID, "status": task.Status}})
				return
			}
			rec, err := m.runJob(r.Context(), id, "manual", req.DryRun)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				if errors.Is(err, errBackupBusy) {
					writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
					return
				}
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "record": rec})
				return
			}
			writeJSON(w, http.StatusOK, rec)
			return

		case "unlock":
			if r.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
				return
			}
			if !managementOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源解除仓库锁"})
				return
			}
			out, err := m.unlockResticRepo(r.Context(), id)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				if errors.Is(err, errBackupBusy) {
					writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "output": out})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
			return

		case "check":
			if r.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
				return
			}
			if !managementOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源校验仓库"})
				return
			}
			sample := r.URL.Query().Get("sample") == "1"
			if s.fsServer != nil && r.URL.Query().Get("async") == "1" {
				user, ok := s.workspaceUser(w, r)
				if !ok {
					return
				}
				m.mu.Lock()
				var jobName string
				var mountPaths []string
				var found, busy, isRestic bool
				for _, j := range m.jobs {
					if j.ID == id {
						found = true
						isRestic = j.Kind == "restic"
						jobName = j.Name
						mountPaths = localBackupPaths(j)
						busy = m.isBusyLocked(id)
						if isRestic && !busy {
							m.pending[id] = true
						}
						break
					}
				}
				m.mu.Unlock()
				if !found {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				if !isRestic {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅 Restic 任务支持仓库完整性校验"})
					return
				}
				if busy {
					writeJSON(w, http.StatusConflict, map[string]string{"error": errBackupBusy.Error()})
					return
				}
				title := "仓库验证：" + jobName
				if sample {
					title = "恢复验证：" + jobName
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
				roots := m.taskMounts(r.Context(), mountPaths)
				task := s.fsServer.Tasks.StartOnMountsWithDrop(user.ID, "data-backup", title, jobName, roots, release, func(ctx context.Context, _ func(int64, int64)) error {
					defer release()
					_, err := m.verifyResticWithReservation(ctx, id, sample, true)
					return err
				})
				writeJSON(w, http.StatusAccepted, map[string]any{"task": map[string]any{"id": "task:" + task.ID, "status": task.Status}})
				return
			}
			out, err := m.verifyRestic(r.Context(), id, sample)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				if errors.Is(err, errBackupBusy) {
					writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "output": out})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
			return

		case "snapshots":
			if r.Method != http.MethodGet {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
				return
			}
			snaps, err := m.listResticSnapshots(r.Context(), id)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": snaps})
			return

		case "snapshot-files":
			if r.Method != http.MethodGet {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
				return
			}
			snapID := strings.TrimSpace(r.URL.Query().Get("snapshotId"))
			files, err := m.listResticSnapshotFiles(r.Context(), id, snapID)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": files})
			return

		case "restore":
			if r.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
				return
			}
			if !managementOriginOK(r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源执行恢复"})
				return
			}
			var req struct {
				SnapshotID string `json:"snapshotId"`
				TargetDir  string `json:"targetDir"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "恢复参数格式无效"})
				return
			}
			if s.fsServer != nil && r.URL.Query().Get("async") == "1" {
				user, ok := s.workspaceUser(w, r)
				if !ok {
					return
				}
				snapID := strings.TrimSpace(req.SnapshotID)
				if snapID != "latest" && !reBackupSnapshotID.MatchString(snapID) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "快照 ID 格式无效"})
					return
				}
				if _, err := validateRestoreTargetDirWithDataDir(req.TargetDir, m.dataDir); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				m.mu.Lock()
				var found, busy bool
				var isRestic bool
				var repository string
				for _, j := range m.jobs {
					if j.ID == id {
						found = true
						isRestic = j.Kind == "restic"
						repository = j.Target
						busy = m.isBusyLocked(id)
						if !busy && isRestic {
							m.pending[id] = true
						}
						break
					}
				}
				m.mu.Unlock()
				if !found {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				if !isRestic {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅 Restic 任务支持快照恢复"})
					return
				}
				if busy {
					writeJSON(w, http.StatusConflict, map[string]string{"error": errBackupBusy.Error()})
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
				roots := m.taskMounts(r.Context(), []string{req.TargetDir, repository})
				task := s.fsServer.Tasks.StartOnMountsWithDrop(user.ID, "data-backup", "恢复 Restic 快照："+snapID, req.TargetDir, roots, release, func(ctx context.Context, _ func(int64, int64)) error {
					defer release()
					_, err := m.restoreResticSnapshotWithReservation(ctx, id, snapID, req.TargetDir, true)
					return err
				})
				writeJSON(w, http.StatusAccepted, map[string]any{"task": map[string]any{"id": "task:" + task.ID, "status": task.Status}})
				return
			}
			out, err := m.restoreResticSnapshot(r.Context(), id, req.SnapshotID, req.TargetDir)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "备份任务不存在"})
					return
				}
				if errors.Is(err, errBackupBusy) {
					writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "output": out})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
			return
		}
	}

	writeJSON(w, http.StatusNotFound, map[string]string{"error": "未知的数据备份接口"})
}

func (s *Server) handleDataBackupsDemo(w http.ResponseWriter, r *http.Request) {
	sub := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/harbordesk/data-backups"), "/")
	now := time.Now().UTC().Format(time.RFC3339)
	switch {
	case sub == "status":
		writeJSON(w, http.StatusOK, DataBackupStatus{
			ResticReady:   true,
			ResticVersion: "restic 0.17.3 (demo)",
			RcloneReady:   true,
			RcloneVersion: "rclone v1.68.2 (demo)",
			JobCount:      2,
			EnabledCount:  2,
			RunningJobIDs: []string{},
		})
	case sub == "jobs" || sub == "":
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{
				"items": []DataBackupJobView{
					{
						ID:                "demo-restic-1",
						Name:              "重要文档与照片加密快照",
						Kind:              "restic",
						Enabled:           true,
						SourcePaths:       []string{"/srv/storage/Documents", "/srv/storage/Photos"},
						Target:            "/mnt/hd-demo/restic-repo",
						Schedule:          "0 3 * * *",
						NextRunAt:         "次日 03:00",
						Excludes:          []string{".DS_Store", "@eaDir"},
						HasPassword:       true,
						ResticKeepDaily:   7,
						ResticKeepWeekly:  4,
						ResticKeepMonthly: 6,
						NotifyOnFailure:   true,
						CreatedAt:         now,
						UpdatedAt:         now,
						LastRunAt:         now,
						LastStatus:        "ok",
						LastSummary:       "已完成 2 个目录的加密版本快照",
						LastDurationMs:    4200,
					},
					{
						ID:              "demo-rclone-1",
						Name:            "对象存储异地同步",
						Kind:            "rclone",
						Enabled:         true,
						SourcePaths:     []string{"/srv/storage/Backups"},
						Target:          "s3:homelab-offsite/backups",
						Schedule:        "weekly",
						NextRunAt:       "每 7 天",
						Excludes:        []string{"*.tmp"},
						RcloneMode:      "copy",
						HasRcloneConfig: true,
						NotifyOnFailure: true,
						CreatedAt:       now,
						UpdatedAt:       now,
						LastRunAt:       now,
						LastStatus:      "ok",
						LastSummary:     "已通过 rclone copy 同步 1 个目录",
						LastDurationMs:  9800,
					},
				},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "demo": true})
	case sub == "history":
		writeJSON(w, http.StatusOK, map[string]any{
			"items": []DataBackupRunRecord{
				{
					ID:         "demo-run-1",
					JobID:      "demo-restic-1",
					JobName:    "重要文档与照片加密快照",
					Kind:       "restic",
					Trigger:    "schedule",
					StartedAt:  now,
					FinishedAt: now,
					DurationMs: 4200,
					Status:     "ok",
					Summary:    "已完成 2 个目录的加密版本快照",
					Target:     "/mnt/hd-demo/restic-repo",
				},
			},
		})
	case strings.HasSuffix(sub, "/snapshots"):
		writeJSON(w, http.StatusOK, map[string]any{
			"items": []ResticSnapshot{
				{
					ID:       "a1b2c3d4e5f60001",
					ShortID:  "a1b2c3d4",
					Time:     now,
					Hostname: "harbordesk-demo",
					Paths:    []string{"/srv/storage/Documents", "/srv/storage/Photos"},
					Tags:     []string{"harbordesk"},
				},
			},
		})
	case strings.HasSuffix(sub, "/snapshot-files"):
		writeJSON(w, http.StatusOK, map[string]any{
			"items": []ResticFileEntry{
				{Name: "Documents", Type: "dir", Path: "/srv/storage/Documents"},
				{Name: "family-budget.xlsx", Type: "file", Path: "/srv/storage/Documents/family-budget.xlsx", Size: 245760},
				{Name: "Photos", Type: "dir", Path: "/srv/storage/Photos"},
			},
		})
	case strings.HasSuffix(sub, "/check"):
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": "演示模式：仓库完整性校验通过（read-data-subset=5%）"})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "demo": true, "summary": "演示模式已模拟执行"})
	}
}

type ResticFileEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Path string `json:"path"`
	Size int64  `json:"size,omitempty"`
}

func (m *dataBackupManager) checkResticRepo(ctx context.Context, id string) (string, error) {
	return m.verifyRestic(ctx, id, false)
}
func (m *dataBackupManager) verifyRestic(ctx context.Context, id string, sample bool) (string, error) {
	return m.verifyResticWithReservation(ctx, id, sample, false)
}

func (m *dataBackupManager) verifyResticWithReservation(ctx context.Context, id string, sample, reserved bool) (report string, resultErr error) {
	m.wg.Add(1)
	defer m.wg.Done()
	m.mu.Lock()
	var job *DataBackupJobStored
	for i := range m.jobs {
		if m.jobs[i].ID == id {
			if m.running[id] || (!reserved && m.pending[id]) {
				m.mu.Unlock()
				return "", errBackupBusy
			}
			delete(m.pending, id)
			m.running[id] = true
			cp := m.jobs[i]
			job = &cp
			break
		}
	}
	m.mu.Unlock()
	if job == nil {
		return "", os.ErrNotExist
	}
	defer func() {
		m.mu.Lock()
		delete(m.running, id)
		m.mu.Unlock()
	}()
	if job.Kind != "restic" {
		return "", errors.New("仅 Restic 任务支持仓库完整性校验")
	}
	started := m.nowFn().UTC()
	defer func() { m.recordVerification(*job, report, resultErr, sample, started) }()
	if _, err := m.lookPath("restic"); err != nil {
		return "", errors.New("宿主机未安装 restic")
	}
	if strings.HasPrefix(job.Target, "/") {
		current, err := m.captureVolumes(ctx, []string{job.Target})
		if err != nil {
			return "", err
		}
		if err := checkBackupVolumeIdentities(job.Volumes, current); err != nil {
			return "", err
		}
	}
	env, extraArgs, cleanupCfg, err := m.buildResticEnvAndArgs(ctx, *job)
	if err != nil {
		return "", errors.New(scrubJobOutput(err.Error(), *job))
	}
	defer cleanupCfg()
	cCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out, err := m.runCmd(cCtx, "restic", prependResticExtraArgs(extraArgs, []string{"check", "--read-data-subset=5%"}), env)
	out = scrubJobOutput(out, *job)
	if err != nil {
		return out, fmt.Errorf("Restic 完整性校验失败：%w", err)
	}
	if sample {
		return m.sampleRestore(cCtx, *job, env, extraArgs)
	}
	return out, nil
}

func (m *dataBackupManager) listResticSnapshotFiles(ctx context.Context, id, snapshotID string) ([]ResticFileEntry, error) {
	return m.listResticSnapshotFilesLimit(ctx, id, snapshotID, 500)
}

func (m *dataBackupManager) listResticSnapshotFilesLimit(ctx context.Context, id, snapshotID string, maxFiles int) ([]ResticFileEntry, error) {
	if maxFiles <= 0 {
		maxFiles = 500
	}
	if !reBackupSnapshotID.MatchString(snapshotID) {
		return nil, errors.New("快照 ID 格式无效")
	}
	m.mu.Lock()
	var job *DataBackupJobStored
	for i := range m.jobs {
		if m.jobs[i].ID == id {
			cp := m.jobs[i]
			job = &cp
			break
		}
	}
	m.mu.Unlock()
	if job == nil {
		return nil, os.ErrNotExist
	}
	if job.Kind != "restic" {
		return nil, errors.New("仅 Restic 任务支持浏览快照文件")
	}
	if _, err := m.lookPath("restic"); err != nil {
		return nil, errors.New("宿主机未安装 restic")
	}
	resolved, err := m.resolveJobSnapshot(ctx, *job, snapshotID)
	if err != nil {
		return nil, err
	}
	env, extraArgs, cleanupCfg, err := m.buildResticEnvAndArgs(ctx, *job)
	if err != nil {
		return nil, errors.New(scrubJobOutput(err.Error(), *job))
	}
	defer cleanupCfg()
	snapshotID = resolved
	parseNodeLine := func(line []byte) (ResticFileEntry, bool) {
		var row struct {
			MessageType string `json:"message_type"`
			Name        string `json:"name"`
			Type        string `json:"type"`
			Path        string `json:"path"`
			Size        int64  `json:"size"`
		}
		if json.Unmarshal(line, &row) != nil || row.MessageType != "node" || row.Path == "" {
			return ResticFileEntry{}, false
		}
		return ResticFileEntry{Name: row.Name, Type: row.Type, Path: row.Path, Size: row.Size}, true
	}

	qCtx, cancel := context.WithTimeout(ctx, dataBackupQuickTimeout)
	defer cancel()
	// Stream restic ls output directly when using the default runner so large snapshots
	// never fail by exceeding the 8 MiB buffered output limit.
	items := make([]ResticFileEntry, 0, 64)
	if m.runCmdSplit == nil || fmt.Sprintf("%p", m.runCmdSplit) == fmt.Sprintf("%p", defaultDataBackupRunCmdSplit) {
		cmd := exec.CommandContext(qCtx, "restic", prependResticExtraArgs(extraArgs, []string{"ls", "--json", snapshotID})...)
		cmd.Env = append(currentSanitizedEnv(), env...)
		stdoutPipe, pipeErr := cmd.StdoutPipe()
		if pipeErr != nil {
			return nil, fmt.Errorf("浏览快照文件失败：%w", pipeErr)
		}
		var errBuf bytes.Buffer
		cmd.Stderr = &limitedBuffer{buf: &errBuf, max: maxDataBackupOutputBytes}
		if startErr := cmd.Start(); startErr != nil {
			return nil, fmt.Errorf("浏览快照文件失败：%s", scrubJobOutput(startErr.Error(), *job))
		}
		sc := bufio.NewScanner(stdoutPipe)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		hitLimit := false
		for sc.Scan() {
			if entry, ok := parseNodeLine(sc.Bytes()); ok {
				items = append(items, entry)
				if len(items) >= maxFiles {
					hitLimit = true
					break
				}
			}
		}
		if hitLimit {
			cancel()
		}
		scanErr := sc.Err()
		waitErr := cmd.Wait()
		if !hitLimit && scanErr != nil {
			return nil, fmt.Errorf("浏览快照文件读取失败：%w", scanErr)
		}
		if !hitLimit && waitErr != nil {
			detail := strings.TrimSpace(errBuf.String())
			if detail == "" {
				detail = waitErr.Error()
			}
			return nil, fmt.Errorf("浏览快照文件失败：%s", scrubJobOutput(detail, *job))
		}
		return items, nil
	}

	var stdout, stderr string
	stdout, stderr, err = m.runCmdSplit(qCtx, "restic", prependResticExtraArgs(extraArgs, []string{"ls", "--json", snapshotID}), env)
	if err != nil {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = err.Error()
		}
		return nil, fmt.Errorf("浏览快照文件失败：%s", scrubJobOutput(detail, *job))
	}
	sc := bufio.NewScanner(strings.NewReader(stdout))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() && len(items) < maxFiles {
		if entry, ok := parseNodeLine(sc.Bytes()); ok {
			items = append(items, entry)
		}
	}
	if len(items) < maxFiles {
		if scanErr := sc.Err(); scanErr != nil {
			return nil, fmt.Errorf("浏览快照文件读取失败：%w", scanErr)
		}
	}
	return items, nil
}
