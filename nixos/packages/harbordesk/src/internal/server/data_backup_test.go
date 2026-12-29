package server

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Synthetic mounted volumes for command-runner unit tests. Real mount checks
// are exercised separately on Linux and in the VMware integration test.
func fakeBackupVolume(_ context.Context, p string) (backupVolume, error) {
	parts := strings.Split(strings.TrimPrefix(path.Clean(p), "/"), "/")
	root := "/" + strings.Join(parts[:min(2, len(parts))], "/")
	return backupVolume{Path: p, MountPoint: root, Identity: "uuid:test-volume"}, nil
}

func TestDataBackupValidation(t *testing.T) {
	if _, err := isAllowedBackupSourcePath("/etc/shadow"); err == nil {
		t.Fatal("expected /etc/shadow to be rejected")
	}
	if _, err := isAllowedBackupSourcePath("/srv/storage/../etc"); err == nil {
		t.Fatal("expected traversal source path to be rejected")
	}
	if got, err := isAllowedBackupSourcePath("/srv/storage/Photos/"); err != nil || got != "/srv/storage/Photos" {
		t.Fatalf("unexpected source normalization: %q %v", got, err)
	}
	if _, err := validateBackupTarget("restic", "/etc/restic"); err == nil {
		t.Fatal("expected /etc/restic target to be rejected")
	}
	if _, err := validateBackupTarget("restic", "s3:https://s3.example.com/bucket"); err != nil {
		t.Fatalf("expected s3 restic target to pass: %v", err)
	}
	if _, err := validateBackupTarget("rclone", "badtarget"); err == nil {
		t.Fatal("expected bare rclone target to be rejected")
	}
	if _, err := validateBackupTarget("rclone", "aliyun:nas/photos"); err != nil {
		t.Fatalf("expected valid rclone remote target: %v", err)
	}
	if _, err := validateRestoreTargetDir("/srv/storage/system/evil"); err == nil {
		t.Fatal("expected restore into system dir to be rejected")
	}
	if got, err := validateRestoreTargetDir("/srv/storage/Restored/2026"); err != nil || got != "/srv/storage/Restored/2026" {
		t.Fatalf("unexpected restore target: %q %v", got, err)
	}
	if _, err := validateBackupTargetWithDataDir("rclone", "/srv/storage/system/harbordesk", ""); err == nil {
		t.Fatal("expected backup target inside system dir to be rejected")
	}
	if _, err := validateBackupTargetWithDataDir("rclone", "/mnt/custom-data/sub", "/mnt/custom-data"); err == nil {
		t.Fatal("expected backup target inside custom dataDir to be rejected")
	}
	if _, err := validateRestoreTargetDirWithDataDir("/mnt/custom-data/sub", "/mnt/custom-data"); err == nil {
		t.Fatal("expected restore target inside custom dataDir to be rejected")
	}
	if got := redactTargetURL("rest:https://alice:secret123@backup.example.com/repo"); strings.Contains(got, "secret123") {
		t.Fatalf("expected URL password redacted, got %q", got)
	}
	// Duplicate basenames in multi-source rclone must be rejected.
	if _, err := applyDataBackupJobInput(DataBackupJobStored{}, DataBackupJobInput{
		Name:        "dup-base",
		Kind:        "rclone",
		SourcePaths: []string{"/mnt/disk1/Photos", "/mnt/disk2/Photos"},
		Target:      "s3:bucket/nas",
	}, true, "2026-12-29T12:00:00Z"); err == nil {
		t.Fatal("expected duplicate basename in rclone multi-source to be rejected")
	}
	// Dry-run must NOT call restic init.
	dryMgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dryMgr.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	initCalled := false
	dryMgr.runCmd = func(_ context.Context, _ string, args []string, _ []string) (string, error) {
		if len(args) > 0 && args[0] == "init" {
			initCalled = true
		}
		return "repository does not exist", errors.New("exit status 10")
	}
	_, _, dryErr := dryMgr.execResticBackup(context.Background(), DataBackupJobStored{
		ID:             "dry1",
		Kind:           "restic",
		SourcePaths:    []string{"/srv/storage/Docs"},
		Target:         "s3:https://s3.example.com/nas",
		ResticPassword: "pw",
	}, true)
	if dryErr == nil || initCalled {
		t.Fatalf("expected dry-run failure without init, err=%v initCalled=%v", dryErr, initCalled)
	}
}

func TestDataBackupResticInitBackupForgetAndScrub(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.probeVolume = fakeBackupVolume
	mgr.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	var calls [][]string
	var sawPasswordInEnv bool
	mgr.runCmd = func(_ context.Context, name string, args []string, extraEnv []string) (string, error) {
		call := append([]string{name}, args...)
		calls = append(calls, call)
		for _, e := range extraEnv {
			if e == "RESTIC_PASSWORD=super-secret-pass" {
				sawPasswordInEnv = true
			}
		}
		if len(args) >= 2 && args[0] == "cat" && args[1] == "config" {
			return "", errors.New("repository does not exist")
		}
		return "output mentioning super-secret-pass done", nil
	}

	job, err := applyDataBackupJobInput(DataBackupJobStored{}, DataBackupJobInput{
		Name:              "重要文档",
		Kind:              "restic",
		SourcePaths:       []string{"/srv/storage/Docs"},
		Target:            "s3:https://s3.example.com/nas",
		Schedule:          "0 3 * * *",
		Excludes:          []string{"*.tmp"},
		ResticPassword:    "super-secret-pass",
		ResticKeepDaily:   7,
		ResticKeepWeekly:  4,
		ResticKeepMonthly: 6,
	}, true, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatalf("applyDataBackupJobInput: %v", err)
	}
	mgr.jobs = append(mgr.jobs, job)

	rec, err := mgr.runJob(context.Background(), job.ID, "manual", false)
	if err != nil {
		t.Fatalf("runJob failed: %v", err)
	}
	if !sawPasswordInEnv {
		t.Fatal("expected RESTIC_PASSWORD to be passed via env")
	}
	if strings.Contains(rec.Output, "super-secret-pass") {
		t.Fatalf("expected secret scrubbed from output, got: %q", rec.Output)
	}
	// cat config -> init -> backup -> forget --prune
	if len(calls) != 4 {
		t.Fatalf("expected 4 restic calls, got %d: %v", len(calls), calls)
	}
	if calls[1][1] != "init" || calls[2][1] != "backup" || calls[3][1] != "forget" {
		t.Fatalf("unexpected call sequence: %v", calls)
	}
}

func TestDataBackupUSBOneClickRejectsNonMediaAndRunsRclone(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.probeVolume = fakeBackupVolume
	mgr.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	mgr.isMountPoint = func(string) bool { return false }
	validUSB := "/mnt/hd-0123456789abcdef01234567"
	if _, err := mgr.runUSBBackup(context.Background(), USBBackupRequest{
		TargetMount: validUSB,
		SourcePaths: []string{"/srv/storage/Docs"},
	}); err == nil {
		t.Fatal("expected unmounted USB target to be rejected")
	}
	mgr.isMountPoint = func(string) bool { return true }
	var ran []string
	mgr.runCmd = func(_ context.Context, name string, args []string, _ []string) (string, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return "Transferred: 10 MiB", nil
	}

	if _, err := mgr.runUSBBackup(context.Background(), USBBackupRequest{
		TargetMount: "/srv/storage",
		SourcePaths: []string{"/srv/storage/Docs"},
	}); err == nil {
		t.Fatal("expected non-USB mount to be rejected")
	}

	rec, err := mgr.runUSBBackup(context.Background(), USBBackupRequest{
		TargetMount: validUSB,
		SubDir:      "nas-copy",
		SourcePaths: []string{"/srv/storage/Docs"},
		Engine:      "rclone",
		DryRun:      true,
	})
	if err != nil {
		t.Fatalf("runUSBBackup dry-run failed: %v", err)
	}
	if rec.Status != "ok" || rec.Target != filepath.ToSlash(validUSB+"/nas-copy") {
		t.Fatalf("unexpected USB record: %+v", rec)
	}
	if len(ran) == 0 || !strings.Contains(ran[0], "rclone copy /srv/storage/Docs") || !strings.Contains(ran[0], "--dry-run") {
		t.Fatalf("unexpected rclone command: %v", ran)
	}
}

func TestDataBackupOverlapAndSnapshotJobTagging(t *testing.T) {
	if err := checkNoSourceTargetOverlap([]string{"/srv/storage/data"}, "/srv/storage/data/backup"); err == nil {
		t.Fatal("expected target inside source to be rejected")
	}
	if err := checkNoSourceTargetOverlap([]string{"/srv/storage/data/sub"}, "/srv/storage/data"); err == nil {
		t.Fatal("expected source inside target to be rejected")
	}
	if err := checkNoSourceTargetOverlap([]string{"/srv/storage/data"}, "/srv/backup/restic"); err != nil {
		t.Fatalf("expected disjoint paths allowed, got %v", err)
	}

	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.dataDir = t.TempDir()
	job := DataBackupJobStored{
		ID:             "job-123",
		Name:           "重要文档",
		Kind:           "restic",
		SourcePaths:    []string{"/srv/storage/data"},
		Target:         "/srv/backup/repo",
		ResticPassword: "pw",
	}
	mgr.jobs = []DataBackupJobStored{job}
	mgr.probeVolume = fakeBackupVolume
	mgr.lookPath = func(string) (string, error) { return "/usr/bin/restic", nil }
	var captured []string
	mgr.runCmdSplit = func(_ context.Context, name string, args []string, _ []string) (string, string, error) {
		captured = append(captured, name+" "+strings.Join(args, " "))
		return `[{"id":"abcdef1234567890","short_id":"abcdef12","time":"2026-12-29T00:00:00Z","hostname":"nas","paths":["/srv/storage/data"],"tags":["job-123"]}]`, "", nil
	}

	snaps, err := mgr.listResticSnapshots(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("listResticSnapshots failed: %v", err)
	}
	if len(snaps) != 1 || snaps[0].ShortID != "abcdef12" {
		t.Fatalf("unexpected snapshots: %+v", snaps)
	}
	if len(captured) != 1 || !strings.Contains(captured[0], "--tag job-123") {
		t.Fatalf("expected --tag job-123 in restic snapshots args, got %v", captured)
	}
	if err := mgr.verifySnapshotBelongsToJob(context.Background(), job, "abcdef12"); err != nil {
		t.Fatalf("expected matching snapshot accepted, got %v", err)
	}
	if err := mgr.verifySnapshotBelongsToJob(context.Background(), job, "deadbeef"); err == nil {
		t.Fatal("expected foreign snapshot ID to be rejected")
	}
}
