package server

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestBackupTargetCannotContainProtectedData(t *testing.T) {
	for _, target := range []string{"/mnt/private", "/mnt/private/harbordesk", "/mnt/private/harbordesk/db"} {
		if _, err := validateBackupTargetWithDataDir("rclone", target, "/mnt/private/harbordesk"); err == nil {
			t.Fatalf("unsafe target accepted: %s", target)
		}
	}
	if _, err := validateBackupTargetWithDataDir("rclone", "/mnt/private/exports", "/mnt/private/harbordesk"); err != nil {
		t.Fatal(err)
	}
}

func TestBackupRejectsMissingAndReplacedSourceBeforeSync(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.jobs = []DataBackupJobStored{{ID: "daily", Kind: "rclone", RcloneMode: "sync", SourcePaths: []string{"/srv/pools/photos"}, Target: "cloud:photos"}}
	mgr.lookPath = func(name string) (string, error) { return name, nil }
	calls := 0
	mgr.runCmd = func(context.Context, string, []string, []string) (string, error) { calls++; return "", nil }
	mgr.probeVolume = func(context.Context, string) (backupVolume, error) {
		return backupVolume{}, errors.New("source unmounted")
	}
	if _, err := mgr.runJob(context.Background(), "daily", "manual", false); err == nil || calls != 0 {
		t.Fatal("sync ran against an absent source")
	}
	mgr.probeVolume = fakeBackupVolume
	if _, err := mgr.runJob(context.Background(), "daily", "manual", false); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(mgr.jobs[0].Volumes) != 1 {
		t.Fatal("volume identity was not recorded")
	}
	mgr.probeVolume = func(ctx context.Context, p string) (backupVolume, error) {
		v, err := fakeBackupVolume(ctx, p)
		v.Identity = "uuid:replacement"
		return v, err
	}
	if _, err := mgr.runJob(context.Background(), "daily", "manual", false); err == nil || calls != 1 {
		t.Fatal("sync ran against a replacement disk")
	}
}

func TestRestoreCanTargetReplacementDisk(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.probeVolume = fakeBackupVolume
	job := DataBackupJobStored{Target: "cloud:repository", Volumes: []backupVolume{{Path: "/srv/pools/data", MountPoint: "/srv/pools", Identity: "uuid:lost-disk"}}}
	if err := mgr.checkRestoreVolumes(context.Background(), job, "/srv/pools/data"); err != nil {
		t.Fatal("replacement restore destination rejected:", err)
	}
	job.Target = "/srv/pools/repository"
	job.Volumes = append(job.Volumes, backupVolume{Path: job.Target, MountPoint: "/srv/pools", Identity: "uuid:wrong-repository"})
	if err := mgr.checkRestoreVolumes(context.Background(), job, "/srv/pools/data"); err == nil {
		t.Fatal("replacement repository accepted")
	}
}

func TestLatestSnapshotResolvesToTaskSpecificFullID(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	job := DataBackupJobStored{ID: "photos", Kind: "restic", Target: "s3:repo"}
	mgr.jobs = []DataBackupJobStored{job}
	mgr.lookPath = func(name string) (string, error) { return name, nil }
	mgr.runCmdSplit = func(_ context.Context, _ string, args []string, _ []string) (string, string, error) {
		if !strings.Contains(strings.Join(args, " "), "--tag photos") {
			t.Fatal("missing task filter")
		}
		// Lexical order differs from the actual instant because of offsets.
		return `[{"id":"aaaa1234","time":"2026-12-29T09:00:00+08:00"},{"id":"bbbb1234","time":"2026-12-29T02:00:00Z"}]`, "", nil
	}
	got, err := mgr.resolveJobSnapshot(context.Background(), job, "latest")
	if err != nil || got != "bbbb1234" {
		t.Fatalf("wrong latest snapshot: %s %v", got, err)
	}
	mgr.runCmdSplit = func(context.Context, string, []string, []string) (string, string, error) { return "[]", "", nil }
	if _, err := mgr.resolveJobSnapshot(context.Background(), job, "latest"); err == nil {
		t.Fatal("accepted latest without a task snapshot")
	}
}

func TestBackupOccupationCoversQueuedAndScheduledWork(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.jobs = []DataBackupJobStored{{ID: "daily", SourcePaths: []string{"/mnt/hd-source/docs"}, Target: "/mnt/hd-dest/backup"}}
	mgr.pending["daily"] = true
	for _, mount := range []string{"/mnt/hd-source", "/mnt/hd-dest"} {
		if !mgr.usesMount(mount) {
			t.Fatalf("queued job did not reserve %s", mount)
		}
	}
	delete(mgr.pending, "daily")
	mgr.running["daily"] = true
	if !mgr.usesMount("/mnt/hd-dest") {
		t.Fatal("scheduled backup is not tracked")
	}
	delete(mgr.running, "daily")
	if mgr.usesMount("/mnt/hd-dest") {
		t.Fatal("finished backup still reserves disk")
	}
	mgr.pending["usb:/mnt/hd-usb"] = true
	if !mgr.usesMount("/mnt/hd-usb") {
		t.Fatal("USB pending reservation not tracked")
	}
}
