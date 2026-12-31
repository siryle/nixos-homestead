package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUSBCopyValidationAndModes(t *testing.T) {
	now := "2026-12-31T10:00:00Z"

	// Valid mirror sync with deleteExcluded and excludes.
	task, err := applyUSBCopyTaskInput(USBCopyTaskStored{}, USBCopyTaskInput{
		Name:           "照片镜像",
		SourcePath:     "/srv/storage/Photos",
		TargetPath:     "/mnt/hd-001122334455/Photos",
		SyncMode:       "sync",
		ConflictPolicy: "skip", // ignored in sync mode
		DeleteExcluded: true,
		Excludes:       []string{".DS_Store", "@eaDir/**", ".DS_Store"},
	}, true, now, "/srv/storage/appdata/harbordesk")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if task.SyncMode != "sync" || task.ConflictPolicy != "overwrite" || !task.DeleteExcluded {
		t.Fatalf("unexpected sync task fields: %+v", task)
	}
	if len(task.Excludes) != 2 {
		t.Fatalf("expected deduped excludes, got %v", task.Excludes)
	}
	args := buildUSBCopyRcloneArgs(task, false, true)
	if args[0] != "sync" || !slices.Contains(args, "--delete-excluded") || !slices.Contains(args, "--modify-window") || !slices.Contains(args, "2s") {
		t.Fatalf("unexpected sync args: %v", args)
	}

	// Valid one-way copy with newer (--update) and skip (--ignore-existing); deleteExcluded forced false.
	copyNewer, err := applyUSBCopyTaskInput(USBCopyTaskStored{}, USBCopyTaskInput{
		Name:           "相机导入",
		SourcePath:     "/mnt/hd-aabbccddeeff/DCIM",
		TargetPath:     "/srv/data-ssd/Camera",
		SyncMode:       "copy",
		ConflictPolicy: "newer",
		DeleteExcluded: true, // must be forced false in copy mode
		Excludes:       []string{"*.LRV"},
	}, true, now, "/srv/storage/appdata/harbordesk")
	if err != nil {
		t.Fatalf("unexpected copy error: %v", err)
	}
	if copyNewer.DeleteExcluded || copyNewer.ConflictPolicy != "newer" {
		t.Fatalf("unexpected copy task fields: %+v", copyNewer)
	}
	newerArgs := buildUSBCopyRcloneArgs(copyNewer, true, false)
	if newerArgs[0] != "copy" || !slices.Contains(newerArgs, "--update") || !slices.Contains(newerArgs, "--dry-run") || !slices.Contains(newerArgs, "-v") || slices.Contains(newerArgs, "--delete-excluded") {
		t.Fatalf("unexpected copy newer args: %v", newerArgs)
	}

	copySkip := copyNewer
	copySkip.ConflictPolicy = "skip"
	skipArgs := buildUSBCopyRcloneArgs(copySkip, false, false)
	if skipArgs[0] != "copy" || !slices.Contains(skipArgs, "--ignore-existing") || slices.Contains(skipArgs, "--update") {
		t.Fatalf("unexpected copy skip args: %v", skipArgs)
	}

	// Invalid paths: bare /mnt, overlap, system path, traversal, outside allowed roots.
	badCases := []USBCopyTaskInput{
		{Name: "bad1", SourcePath: "/srv/storage/Photos", TargetPath: "/mnt", SyncMode: "sync"},
		{Name: "bad2", SourcePath: "/srv/storage/Photos", TargetPath: "/srv/storage/Photos/sub", SyncMode: "sync"},
		{Name: "bad3", SourcePath: "/etc", TargetPath: "/mnt/hd-001122334455/etc", SyncMode: "copy"},
		{Name: "bad4", SourcePath: "/srv/storage/Photos", TargetPath: "/srv/storage/appdata/harbordesk/out", SyncMode: "copy"},
		{Name: "bad5", SourcePath: "/srv/storage/../etc", TargetPath: "/mnt/hd-001122334455/x", SyncMode: "copy"},
		{Name: "bad6", SourcePath: "/srv/storage/Photos", TargetPath: "/mnt/hd-001122334455/x", SyncMode: "mirror"},
		{Name: "bad7", SourcePath: "/srv/storage/Photos", TargetPath: "/mnt/hd-001122334455/x", SyncMode: "copy", ConflictPolicy: "invalid"},
	}
	for _, tc := range badCases {
		if _, err := applyUSBCopyTaskInput(USBCopyTaskStored{}, tc, true, now, "/srv/storage/appdata/harbordesk"); err == nil {
			t.Errorf("expected error for %+v", tc)
		}
	}
}

func TestUSBCopyDryRunDoesNotMutateFormalStatusAndChecksMount(t *testing.T) {
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	usbRoot := "/mnt/hd-00112233445566778899aabb"
	var calls [][]string
	mounted := false
	mgr := &usbCopyManager{
		running: map[string]bool{},
		pending: map[string]bool{},
		nowFn:   func() time.Time { return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC) },
		lookPath: func(name string) (string, error) {
			if name == "rclone" {
				return "/usr/bin/rclone", nil
			}
			return "", errors.New("not found")
		},
		isMountPoint: func(p string) bool {
			return mounted && p == usbRoot
		},
		detectFSType: func(context.Context, string) string { return "exfat" },
		runCmd: func(_ context.Context, name string, args []string, _ []string) (string, error) {
			calls = append(calls, append([]string{name}, args...))
			return "Transferred: 2 / 2", nil
		},
	}
	mgr.tasks = []USBCopyTaskStored{{
		ID:             "uc-1",
		Name:           "测试任务",
		SourcePath:     "/srv/storage/Photos",
		TargetPath:     usbRoot + "/Photos",
		SyncMode:       "sync",
		ConflictPolicy: "overwrite",
		Excludes:       []string{".DS_Store"},
	}}

	// Unmounted USB target must fail before invoking rclone.
	rec, err := mgr.runTask(t.Context(), "uc-1", false)
	if err == nil || !strings.Contains(err.Error(), "未挂载") || rec.Status != "error" {
		t.Fatalf("expected unmounted target error, got rec=%+v err=%v", rec, err)
	}
	if len(calls) != 0 {
		t.Fatalf("rclone must not run when USB is unmounted, got calls=%v", calls)
	}

	// usesMount returns true only while task is running/pending.
	if mgr.usesMount(usbRoot) {
		t.Fatal("expected usesMount=false when idle")
	}
	mgr.running["uc-1"] = true
	if !mgr.usesMount(usbRoot) {
		t.Fatal("expected usesMount=true when running")
	}
	delete(mgr.running, "uc-1")

	// Dry-run must not overwrite LastRunAt/LastStatus/LastSuccessAt.
	mgr.tasks[0].LastRunAt = "2026-12-30T10:00:00Z"
	mgr.tasks[0].LastSuccessAt = "2026-12-30T10:00:00Z"
	mgr.tasks[0].LastStatus = "ok"
	mgr.tasks[0].SourcePath = "/srv/storage/nonexistent-dryrun-test"
	// Test dry-run with real existing temp dir by validating directly via runTask error/success on dry-run
	recDry, _ := mgr.runTask(t.Context(), "uc-1", true)
	if !recDry.DryRun {
		t.Fatal("expected dryRun record")
	}
	if mgr.tasks[0].LastRunAt != "2026-12-30T10:00:00Z" || mgr.tasks[0].LastStatus != "ok" {
		t.Fatalf("dry-run mutated formal task status: %+v", mgr.tasks[0])
	}
}

func TestUSBCopyHTTPHandlers(t *testing.T) {
	mgr := &usbCopyManager{
		running:      map[string]bool{},
		pending:      map[string]bool{},
		nowFn:        func() time.Time { return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC) },
		lookPath:     func(string) (string, error) { return "/usr/bin/rclone", nil },
		runCmd:       func(context.Context, string, []string, []string) (string, error) { return "rclone v1.69.0", nil },
		isMountPoint: func(string) bool { return false },
		detectFSType: func(context.Context, string) string { return "exfat" },
	}
	srv := &Server{usbCopy: mgr}

	// Initial GET returns empty list and status.
	req := httptest.NewRequest(http.MethodGet, "/api/harbordesk/usb-copy", nil)
	rec := httptest.NewRecorder()
	srv.handleUSBCopy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/harbordesk/usb-copy = %d: %s", rec.Code, rec.Body.String())
	}

	// Create task
	body := `{"name":"资料同步","sourcePath":"/srv/storage/Docs","targetPath":"/mnt/hd-aabbccddeeff/Docs","syncMode":"copy","conflictPolicy":"newer","excludes":[".DS_Store","*.tmp"]}`
	req = httptest.NewRequest(http.MethodPost, "/api/harbordesk/usb-copy/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.handleUSBCopy(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST task = %d: %s", rec.Code, rec.Body.String())
	}
	var created USBCopyTaskView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.SyncMode != "copy" || created.ConflictPolicy != "newer" {
		t.Fatalf("unexpected created task: %+v", created)
	}

	// Update task to sync mode with deleteExcluded
	upd := `{"name":"资料镜像","sourcePath":"/srv/storage/Docs","targetPath":"/mnt/hd-aabbccddeeff/Docs","syncMode":"sync","deleteExcluded":true,"excludes":[".DS_Store"]}`
	req = httptest.NewRequest(http.MethodPut, "/api/harbordesk/usb-copy/tasks/"+created.ID, strings.NewReader(upd))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.handleUSBCopy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT task = %d: %s", rec.Code, rec.Body.String())
	}
	var updated USBCopyTaskView
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.SyncMode != "sync" || !updated.DeleteExcluded {
		t.Fatalf("unexpected updated task: %+v", updated)
	}

	// Delete task
	req = httptest.NewRequest(http.MethodDelete, "/api/harbordesk/usb-copy/tasks/"+created.ID, nil)
	rec = httptest.NewRecorder()
	srv.handleUSBCopy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE task = %d: %s", rec.Code, rec.Body.String())
	}
}
