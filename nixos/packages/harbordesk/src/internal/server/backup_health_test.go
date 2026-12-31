package server

import (
	"context"
	"harbordesk/internal/cron"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBackupAuditRegression(t *testing.T) {
	m, _ := newDataBackupManager(nil, nil, nil)
	now := time.Now().UTC().Truncate(time.Second)
	prev := now.Add(-23 * time.Hour).Format(time.RFC3339)
	m.nowFn = func() time.Time { return now }
	m.probeVolume = fakeBackupVolume
	m.isMountPoint = func(string) bool { return true }
	m.lookPath = func(name string) (string, error) { return name, nil }
	m.runCmd = func(context.Context, string, []string, []string) (string, error) { return "ok", nil }
	j := DataBackupJobStored{ID: "photos", Enabled: true, Schedule: "daily", Kind: "rclone", Target: "backup:photos", SourcePaths: []string{"/srv/storage/photos"}, LastRunAt: prev, LastStatus: "error", LastSuccessAt: prev}
	m.jobs = []DataBackupJobStored{j}
	if _, err := m.runJob(t.Context(), j.ID, "manual", true); err != nil {
		t.Fatal(err)
	}
	if !cron.Due("daily", m.jobs[0].LastRunAt, now.Add(time.Hour)) || m.jobs[0].LastStatus != "error" || !m.history[0].DryRun {
		t.Fatalf("dry run changed state: %+v", m.jobs[0])
	}
	if !backupOverdue(j, now.Add(3*time.Hour)) || backupOverdue(j, now) {
		t.Fatal("overdue boundary")
	}
	for _, name := range []string{"photos", "PHOTOS"} {
		_, _, _, _, _, err := m.validateUSBBackupRequest(USBBackupRequest{TargetMount: "/mnt/hd-0123456789abcdef01234567", SourcePaths: []string{"/srv/storage/photos", "/srv/data-ssd/" + name}})
		if err == nil || !strings.Contains(err.Error(), "同名") {
			t.Fatal(err)
		}
	}
	m.jobs[0].Kind = "restic"
	m.runCmdSplit = func(_ context.Context, _ string, args, _ []string) (string, string, error) {
		if args[0] == "snapshots" {
			return `[{"id":"abcdef123456","short_id":"abcdef12"}]`, "", nil
		}
		if strings.Join(args, " ") != "ls --json abcdef123456" {
			t.Fatal(args)
		}
		return "", "", nil
	}
	if _, err := m.listResticSnapshotFiles(t.Context(), j.ID, "latest"); err != nil {
		t.Fatal(err)
	}
}

func TestVMResticSample(t *testing.T) {
	repo := os.Getenv("HD_SAMPLE_REPO")
	if repo == "" {
		t.Skip("requires isolated Restic fixture")
	}
	m, _ := newDataBackupManager(nil, nil, nil)
	m.probeVolume = fakeBackupVolume
	m.jobs = []DataBackupJobStored{{ID: "sample", Kind: "restic", Target: repo, ResticPassword: os.Getenv("RESTIC_PASSWORD")}}
	out, err := m.verifyRestic(t.Context(), "sample", true)
	if err != nil || !strings.Contains(out, "fixture.txt") || m.jobs[0].VerifyFailed {
		t.Fatalf("sample %s: %v", out, err)
	}
	t.Log(out)
}

func TestBackupMigrationAlertsAndChecks(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-26 * time.Hour).Format(time.RFC3339)
	j := DataBackupJobStored{ID: "a", Kind: "restic", Enabled: true, Schedule: "daily", NotifyOnFailure: true, LastRunAt: now.Format(time.RFC3339)}
	migrateBackupHistory(&j, []DataBackupRunRecord{
		{JobID: "a", Kind: "restic", DryRun: true, FinishedAt: j.LastRunAt, Status: "ok"},
		{JobID: "a", Kind: "verify", FinishedAt: j.LastRunAt, Status: "ok"},
		{JobID: "a", Kind: "restic", FinishedAt: old, Status: "ok"},
	})
	if j.LastRunAt != old || j.LastSuccessAt != old {
		t.Fatal("preview incorrectly counted as backup")
	}
	count := 0
	m, _ := newDataBackupManager(nil, nil, func(_, _, key, _, _ string) {
		if key == "overdue:a" {
			count++
		}
	})
	m.jobs = []DataBackupJobStored{j}
	m.monitorBackups(t.Context(), now, nil)
	m.monitorBackups(t.Context(), now.Add(time.Minute), nil)
	if count != 1 {
		t.Fatal("duplicate or missing alert", count)
	}
	m.recordVerification(j, "", nil, false, now)
	m.recordVerification(j, "", os.ErrPermission, true, now)
	if len(m.history) != 2 || m.history[0].Kind != "verify" || m.history[0].Status != "error" || m.history[1].Status != "ok" || m.jobs[0].LastSuccessAt != old {
		t.Fatal(m.history)
	}

	// Regression: aged-out ok run retains LastSuccessAt on migration instead of falsely tripping overdue.
	aged := DataBackupJobStored{ID: "aged", Kind: "restic", Enabled: true, Schedule: "weekly", LastRunAt: old, LastStatus: "ok"}
	migrateBackupHistory(&aged, nil)
	if aged.LastSuccessAt != old {
		t.Fatalf("expected LastSuccessAt fallback %q, got %q", old, aged.LastSuccessAt)
	}

	// Regression: restic rclone: target rejects connection strings / local backend override.
	for _, bad := range []string{"rclone::local:/srv/storage/system/harbordesk", "rclone:any,type=local:/tmp"} {
		if _, err := validateBackupTarget("restic", bad); err == nil {
			t.Fatalf("expected restic rclone target %q to be rejected", bad)
		}
	}
	if got, err := validateBackupTarget("restic", "rclone:aliyun:nas-backup/restic"); err != nil || got != "rclone:aliyun:nas-backup/restic" {
		t.Fatalf("expected valid rclone restic target, got %q err=%v", got, err)
	}

	// Regression: media-only snapshot with no <=32MiB file passes verify instead of failing weekly checks.
	m2, _ := newDataBackupManager(nil, nil, nil)
	m2.lookPath = func(name string) (string, error) { return name, nil }
	m2.probeVolume = fakeBackupVolume
	m2.runCmd = func(context.Context, string, []string, []string) (string, error) { return "no errors were found", nil }
	m2.runCmdSplit = func(_ context.Context, _ string, args, _ []string) (string, string, error) {
		if args[0] == "snapshots" {
			return `[{"id":"abcdef123456","short_id":"abcdef12"}]`, "", nil
		}
		return `{"message_type":"node","name":"movie.mkv","type":"file","path":"/srv/storage/media/movie.mkv","size":5368709120}` + "\n", "", nil
	}
	m2.jobs = []DataBackupJobStored{{ID: "media", Kind: "restic", Target: "rclone:aliyun:media", ResticPassword: "pw"}}
	out, err := m2.verifyRestic(t.Context(), "media", true)
	if err != nil || m2.jobs[0].VerifyFailed || !strings.Contains(out, "已跳过单文件抽样") {
		t.Fatalf("expected non-fatal skip for large-file snapshot, got out=%q err=%v failed=%v", out, err, m2.jobs[0].VerifyFailed)
	}
}
