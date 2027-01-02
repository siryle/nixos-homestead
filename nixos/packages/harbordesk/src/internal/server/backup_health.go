package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"harbordesk/internal/cron"
	_ "modernc.org/sqlite"
)

type BackupHealth struct {
	LastSuccessAt string `json:"lastSuccessAt,omitempty"`
	WeeklyVerify  bool   `json:"weeklyVerify"`
	VerifiedAt    string `json:"verifiedAt,omitempty"`
	VerifyReport  string `json:"verifyReport,omitempty"`
	VerifyFailed  bool   `json:"verifyFailed,omitempty"`
	LastSampleAt  string `json:"lastSampleAt,omitempty"`
}

func validateBackupNames(engine string, sources []string) error {
	if engine != "rclone" || len(sources) < 2 {
		return nil
	}
	seen := map[string]string{}
	for _, src := range sources {
		key := strings.ToUpper(path.Base(src))
		if other, ok := seen[key]; ok {
			return fmt.Errorf("Rclone 多目录备份存在同名目录（%s 与 %s），请拆分为独立任务避免覆盖", other, src)
		}
		seen[key] = src
	}
	return nil
}

// Older releases used the same timestamp for previews and actual writes.
func migrateBackupHistory(j *DataBackupJobStored, history []DataBackupRunRecord) {
	if j.LastRunAt == "" || j.LastSuccessAt != "" {
		return
	}
	clearedDryRun := false
	for _, rec := range history {
		if rec.JobID != j.ID || rec.Kind != j.Kind {
			continue
		}
		if rec.DryRun {
			if rec.FinishedAt == j.LastRunAt {
				j.LastRunAt, j.LastStatus, j.LastSummary, j.LastError, j.LastDurationMs = "", "", "", "", 0
				clearedDryRun = true
			}
			continue
		}
		if j.LastRunAt == "" {
			j.LastRunAt, j.LastStatus, j.LastSummary, j.LastError, j.LastDurationMs = rec.FinishedAt, rec.Status, rec.Summary, rec.Error, rec.DurationMs
		}
		if rec.Status == "ok" {
			j.LastSuccessAt = rec.FinishedAt
			break
		}
	}
	// If the job's last ok run aged out of the bounded history ring, preserve it
	// so upgrading does not falsely mark a healthy schedule as overdue.
	if j.LastSuccessAt == "" && !clearedDryRun && j.LastStatus == "ok" && j.LastRunAt != "" {
		j.LastSuccessAt = j.LastRunAt
	}
}

func backupInterval(schedule string) time.Duration {
	if schedule == "weekly" {
		return 7 * 24 * time.Hour
	}
	return 24 * time.Hour
}

func backupOverdue(j DataBackupJobStored, now time.Time) bool {
	if !j.Enabled || j.Schedule == "" || j.Schedule == "off" {
		return false
	}
	anchor := j.LastSuccessAt
	if anchor == "" {
		anchor = j.CreatedAt
	}
	t, err := time.Parse(time.RFC3339, anchor)
	if err != nil {
		return false
	}
	deadline := t.Add(backupInterval(j.Schedule))
	if j.Schedule != "daily" && j.Schedule != "weekly" {
		deadline = cron.NextTime(j.Schedule, t)
	}
	return !deadline.IsZero() && now.After(deadline.Add(time.Hour))
}

func (m *dataBackupManager) monitorBackups(ctx context.Context, now time.Time, due []string) {
	var alerts []DataBackupJobStored
	var check string
	m.mu.Lock()
	for i := range m.jobs {
		j := &m.jobs[i]
		if !j.Enabled || m.isBusyLocked(j.ID) {
			continue
		}
		if j.NotifyOnFailure && m.notifyFn != nil && backupOverdue(*j, now) {
			key := j.Schedule + ":" + j.LastSuccessAt
			if j.OverdueAlert != key {
				j.OverdueAlert = key
				alerts = append(alerts, *j)
			}
		}
		last, _ := time.Parse(time.RFC3339, j.LastSampleAt)
		if check == "" && j.WeeklyVerify && j.Kind == "restic" && j.LastSuccessAt != "" && now.Sub(last) >= 7*24*time.Hour && !slices.Contains(due, j.ID) {
			check = j.ID
		}
	}
	if len(alerts) > 0 {
		if err := m.saveJobsLocked(); err != nil {
			log.Printf("备份告警状态保存失败: %v", err)
		}
	}
	m.mu.Unlock()
	for _, j := range alerts {
		m.notifyFn("backup", "warning", "overdue:"+j.ID, "备份超期："+j.Name, "超过计划时间一小时仍未成功，请检查备份记录。")
	}
	if check != "" {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			if _, err := m.verifyRestic(ctx, check, true); err != nil && !errors.Is(err, errBackupBusy) {
				log.Printf("备份演练 %s: %v", check, err)
			}
		}()
	}
}

func (m *dataBackupManager) recordVerification(job DataBackupJobStored, report string, resultErr error, sample bool, started time.Time) {
	finished := m.nowFn().UTC()
	stamp := finished.Format(time.RFC3339)
	rec := DataBackupRunRecord{
		ID: newDataBackupID(), JobID: job.ID, JobName: job.Name, Kind: "verify",
		Trigger: "check", StartedAt: started.Format(time.RFC3339), FinishedAt: stamp,
		DurationMs: finished.Sub(started).Milliseconds(), Status: "ok",
	}
	if sample {
		rec.Trigger = "sample"
	}
	if !sample {
		report = "仓库抽检通过（5%）"
	}
	if resultErr != nil {
		report = scrubJobOutput(resultErr.Error(), job)
		rec.Status, rec.Error = "error", report
	} else {
		rec.Summary = report
	}
	m.mu.Lock()
	for i := range m.jobs {
		j := &m.jobs[i]
		if j.ID != job.ID {
			continue
		}
		j.VerifiedAt, j.VerifyReport, j.VerifyFailed = stamp, report, resultErr != nil
		if sample {
			j.LastSampleAt = stamp
		}
		if err := m.saveJobsLocked(); err != nil {
			log.Printf("备份校验状态保存失败: %v", err)
		}
		break
	}
	m.mu.Unlock()
	m.appendHistory(rec)
	if resultErr != nil && job.NotifyOnFailure && m.notifyFn != nil {
		m.notifyFn("backup", "warning", "verify:"+job.ID, "备份验证失败："+job.Name, report)
	}
}

func removeAllWritable(dir string) {
	if dir == "" {
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o700)
		} else if d.Type().IsRegular() {
			_ = os.Chmod(p, 0o600)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

func isPrioritySampleFile(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	switch ext {
	case ".db", ".sqlite", ".sqlite3", ".json", ".yaml", ".yml", ".env", ".md", ".txt", ".conf", ".nix":
		return true
	}
	return false
}

func checkRestoredSQLite(ctx context.Context, p string) (bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	var hdr [16]byte
	_, herr := io.ReadFull(f, hdr[:])
	_ = f.Close()
	if herr != nil || string(hdr[:]) != "SQLite format 3\x00" {
		return false, nil
	}
	dbPath := filepath.ToSlash(p)
	if filepath.VolumeName(p) != "" && !strings.HasPrefix(dbPath, "/") {
		dbPath = "/" + dbPath
	}
	u := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro&_pragma=trusted_schema(OFF)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return true, err
	}
	defer db.Close()
	var ok string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&ok); err != nil || ok != "ok" {
		return true, errors.New("SQLite 完整性校验失败")
	}
	return true, nil
}

func hashRegularFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Only restore bounded regular files with literal absolute paths. Never restore into the source tree.
func (m *dataBackupManager) sampleRestore(ctx context.Context, job DataBackupJobStored, env, extraArgs []string) (string, error) {
	id, err := m.resolveJobSnapshot(ctx, job, "latest")
	if err != nil {
		return "", err
	}
	files, err := m.listResticSnapshotFilesLimit(ctx, job.ID, id, 5000)
	if err != nil {
		return "", err
	}
	var priority, regular []ResticFileEntry
	for _, f := range files {
		if f.Type != "file" || f.Size <= 0 || f.Size > 32<<20 || !path.IsAbs(f.Path) || path.Clean(f.Path) != f.Path || strings.ContainsAny(f.Path, "*?[]\\\r\n") {
			continue
		}
		if isPrioritySampleFile(f.Path) {
			priority = append(priority, f)
		} else {
			regular = append(regular, f)
		}
	}
	var picked []ResticFileEntry
	dayOffset := int(m.nowFn().UTC().Unix() / 86400)
	if len(priority) > 0 {
		for i := 0; i < min(2, len(priority)); i++ {
			picked = append(picked, priority[(dayOffset+i)%len(priority)])
		}
	}
	if len(regular) > 0 && len(picked) < 3 {
		picked = append(picked, regular[dayOffset%len(regular)])
	}
	if len(picked) == 0 {
		return fmt.Sprintf("仓库抽检 5%% 通过（快照 %.12s 前 5000 项无 32 MiB 以内普通文件，已跳过单文件抽样）", id), nil
	}
	base := ""
	if m.dataDir != "" {
		base = filepath.Join(m.dataDir, "runtime", "tmp")
		if err := os.MkdirAll(base, 0700); err != nil {
			return "", err
		}
	}
	dir, err := os.MkdirTemp(base, "hd-verify-")
	if err != nil {
		return "", err
	}
	defer removeAllWritable(dir)

	args := []string{"restore", id, "--target", dir, "--verify"}
	for _, f := range picked {
		args = append(args, "--include", f.Path)
	}
	if _, err = m.runCmd(ctx, "restic", prependResticExtraArgs(extraArgs, args), env); err != nil {
		return "", fmt.Errorf("恢复演练失败：%w", err)
	}
	var verifiedNames []string
	sqlChecked := 0
	for _, f := range picked {
		restored := filepath.Join(dir, filepath.FromSlash(f.Path))
		info, err := os.Lstat(restored)
		if err != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
			return "", fmt.Errorf("恢复演练的文件类型或大小不匹配：%s", f.Path)
		}
		digest, err := hashRegularFile(restored)
		if err != nil {
			return "", fmt.Errorf("恢复演练文件不可读：%s", f.Path)
		}
		if isSQLite, sqErr := checkRestoredSQLite(ctx, restored); sqErr != nil {
			return "", fmt.Errorf("恢复演练 SQLite 损坏：%s（%v）", f.Path, sqErr)
		} else if isSQLite {
			sqlChecked++
		}
		verifiedNames = append(verifiedNames, fmt.Sprintf("%s(%dB,sha256:%.8s)", path.Base(f.Path), f.Size, digest))
	}
	suffix := ""
	if sqlChecked > 0 {
		suffix = fmt.Sprintf("，含 %d 份 SQLite 完整性通过", sqlChecked)
	}
	return fmt.Sprintf("仓库抽检 5%% 通过，快照 %.12s 已抽样恢复校验 %d 项：%s%s", id, len(verifiedNames), strings.Join(verifiedNames, "、"), suffix), nil
}
