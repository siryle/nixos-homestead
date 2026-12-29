package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	fsapi "harbordesk/internal/fileshelf/api"
	fsstore "harbordesk/internal/fileshelf/store"
	"harbordesk/internal/fileshelf/tasks"
)

func TestDataBackupQueuedCancelReleasesPendingAndNeverDeadlocks(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.jobs = []DataBackupJobStored{
		{
			ID:          "bk-q1",
			Name:        "queued-job",
			Kind:        "rclone",
			Enabled:     true,
			SourcePaths: []string{"/srv/storage/docs"},
			Target:      "remote:bucket/docs",
			Schedule:    "off",
		},
	}
	mgr.isMountPoint = func(string) bool { return true }
	mgr.probeVolume = fakeBackupVolume
	mgr.lookPath = func(string) (string, error) { return "/usr/bin/rclone", nil }
	mgr.runCmd = func(context.Context, string, []string, []string) (string, error) { return "ok", nil }

	tm := tasks.NewManager()
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	for range 4 {
		tm.Start(1, "copy", "blocker", "", func(ctx context.Context, _ func(int64, int64)) error {
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil
		})
	}
	for range 4 {
		<-started
	}

	s := &Server{
		dataBackups: mgr,
		fsServer:    &fsapi.Server{Tasks: tm},
	}

	// Simulate async enqueue of bk-q1 when task manager is full.
	mgr.mu.Lock()
	mgr.pending["bk-q1"] = true
	mgr.mu.Unlock()
	mgr.wg.Add(1)
	var releaseOnce bool
	drop := func() {
		if releaseOnce {
			return
		}
		releaseOnce = true
		mgr.mu.Lock()
		delete(mgr.pending, "bk-q1")
		mgr.mu.Unlock()
		mgr.wg.Done()
	}
	queuedTask := s.fsServer.Tasks.StartWithDrop(1, "data-backup", "backup", "bk-q1", drop, func(ctx context.Context, _ func(int64, int64)) error {
		defer drop()
		_, err := mgr.runJobWithReservation(ctx, "bk-q1", "manual", false, true)
		return err
	})
	if queuedTask.Status != tasks.StatusQueued {
		t.Fatalf("expected queued task, got %s", queuedTask.Status)
	}

	// While pending, PUT / DELETE / unlock / check / restore must report busy.
	if _, err := mgr.unlockResticRepo(context.Background(), "bk-q1"); !errors.Is(err, errBackupBusy) {
		t.Fatalf("expected unlock busy while pending, got %v", err)
	}
	if _, err := mgr.checkResticRepo(context.Background(), "bk-q1"); !errors.Is(err, errBackupBusy) {
		t.Fatalf("expected check busy while pending, got %v", err)
	}
	if _, err := mgr.restoreResticSnapshot(context.Background(), "bk-q1", "latest", "/srv/storage/restore"); !errors.Is(err, errBackupBusy) {
		t.Fatalf("expected restore busy while pending, got %v", err)
	}

	// Cancel queued task: pending must clear immediately without deadlock.
	if !tm.Cancel(queuedTask.ID, 1, true) {
		t.Fatal("expected Cancel to succeed")
	}
	mgr.mu.Lock()
	busy := mgr.isBusyLocked("bk-q1")
	mgr.mu.Unlock()
	if busy {
		t.Fatal("expected bk-q1 pending cleared immediately after queued Cancel")
	}

	// Close must return promptly.
	close(release)
	tm.Close()
	done := make(chan struct{})
	go func() {
		mgr.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("dataBackupManager.Close() deadlocked")
	}
}

func TestDataBackupUSBOverlapAndEmptyArrays(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.isMountPoint = func(string) bool { return true }

	const validMount = "/mnt/hd-0123456789abcdef01234567"
	_, err = mgr.runUSBBackup(context.Background(), USBBackupRequest{
		TargetMount: validMount,
		SubDir:      "backups",
		SourcePaths: []string{validMount + "/backups/sub"},
		Engine:      "rclone",
	})
	if err == nil || !strings.Contains(err.Error(), "重叠") {
		t.Fatalf("expected source/target overlap error, got %v", err)
	}
	if _, _, _, _, _, err := mgr.validateUSBBackupRequest(USBBackupRequest{
		TargetMount: validMount,
		SubDir:      "backups",
		SourcePaths: []string{validMount},
		Engine:      "rclone",
	}); err == nil || !strings.Contains(err.Error(), "重叠") {
		t.Fatalf("expected async preflight source/target overlap error, got %v", err)
	}

	// Empty excludes & empty history must serialize as [] rather than null.
	view := mgr.jobViewLocked(DataBackupJobStored{
		ID:            "bk-empty",
		Name:          "empty-ex",
		Kind:          "rclone",
		Target:        "remote:b",
		rcloneCredErr: "rclone 配置解密失败，请重新填写",
	})
	rawView, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawView), `"excludes":[]`) {
		t.Fatalf("expected excludes:[], got %s", rawView)
	}
	if !strings.Contains(string(rawView), `"sourcePaths":[]`) {
		t.Fatalf("expected sourcePaths:[], got %s", rawView)
	}
	if !strings.Contains(string(rawView), `"credentialError":"rclone 配置解密失败`) {
		t.Fatalf("expected credentialError exposed, got %s", rawView)
	}

	s := &Server{dataBackups: mgr}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/harbordesk/data-backups/history", nil)
	s.handleDataBackups(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("expected empty history items:[], got code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestValidateRcloneConfigAndMountInfoUnescape(t *testing.T) {
	if err := validateRcloneConfig("[myfs]\ntype = local\n", ""); err == nil {
		t.Fatal("expected type = local rejected")
	}
	if err := validateRcloneConfig("[bad]\ntype = alias\nremote = /etc\n", ""); err == nil {
		t.Fatal("expected alias to /etc rejected")
	}
	if err := validateRcloneConfig("[bad2]\ntype = alias\nremote = /srv/storage/appdata/harbordesk\n", ""); err == nil {
		t.Fatal("expected alias to protected harbordesk dir rejected")
	}
	if err := validateRcloneConfig("[oklocal]\ntype = alias\nremote = /srv/storage/photos\n", ""); err != nil {
		t.Fatalf("expected safe local alias allowed, got %v", err)
	}
	if err := validateRcloneConfig("[okremote]\ntype = alias\nremote = s3:my-bucket/prefix\n", ""); err != nil {
		t.Fatalf("expected remote alias allowed, got %v", err)
	}

	got := unescapeMountInfoPath(`/mnt/my\040disk\011a\012b\134c\134040d`)
	want := "/mnt/my disk\ta\nb\\c\\040d"
	if got != want {
		t.Fatalf("unescapeMountInfoPath = %q, want %q", got, want)
	}
}

func TestDataBackupListSnapshotFilesChecksScannerErr(t *testing.T) {
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.jobs = []DataBackupJobStored{
		{
			ID:             "bk-restic",
			Name:           "r",
			Kind:           "restic",
			Target:         "/mnt/hd-1/repo",
			ResticPassword: "pw",
		},
	}
	mgr.probeVolume = fakeBackupVolume
	mgr.lookPath = func(string) (string, error) { return "/usr/bin/restic", nil }
	mgr.runCmdSplit = func(_ context.Context, _ string, args []string, _ []string) (string, string, error) {
		if len(args) > 0 && args[0] == "snapshots" {
			return `[{"id":"abcd1234","short_id":"abcd1234"}]`, "", nil
		}
		// Exceed bufio.Scanner 1 MiB max token size.
		return strings.Repeat("x", (1<<20)+1024), "", nil
	}
	if _, err := mgr.listResticSnapshotFiles(context.Background(), "bk-restic", "abcd1234"); err == nil {
		t.Fatal("expected scanner ErrTooLong surfaced as error")
	}
}

func TestHandleSPAReturns404JSONForUnknownAPIRoutes(t *testing.T) {
	s := &Server{
		staticFS: fstest.MapFS{
			"index.html": {Data: []byte("<html>spa</html>")},
		},
	}
	for _, p := range []string{"/api/unknown", "/api/harbordesk/does-not-exist/", "/api"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, p, nil)
		s.handleSPA(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404, got %d (%s)", p, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s: expected JSON content-type, got %q", p, ct)
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/files", nil)
	s.handleSPA(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "spa") {
		t.Fatalf("expected SPA fallback for /files, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestUPSStatusViewExposesShutdownErrorAndWakesMonitor(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	um, err := newUPSManager(nil, nil, nil, func(context.Context) error {
		return errors.New("maintenance job active")
	})
	if err != nil {
		t.Fatal(err)
	}
	um.nowFn = func() time.Time { return now }
	um.lookPath = func(string) (string, error) { return "/usr/bin/upsc", nil }
	um.settings = UPSSettings{
		Enabled:            true,
		UPSName:            "ups",
		Host:               "127.0.0.1",
		Port:               3493,
		PollSeconds:        15,
		LowBatteryPct:      25,
		CriticalBatteryPct: 15,
		AutoShutdown:       true,
		ShutdownDelaySec:   10,
	}
	um.execUpsc = func(context.Context, string) (string, error) {
		return "ups.status: OB DISCHRG\nbattery.charge: 5\n", nil
	}
	um.pollOnce(context.Background())
	now = now.Add(15 * time.Second)
	um.pollOnce(context.Background())
	view := um.statusView(context.Background())
	if view.LastShutdownError != "maintenance job active" {
		t.Fatalf("expected LastShutdownError exposed, got %q", view.LastShutdownError)
	}

	// When monitorRunning=true, statusView wakes wakeCh without spawning a goroutine.
	um.mu.Lock()
	um.monitorRunning = true
	um.lastReading = UPSReading{}
	um.mu.Unlock()
	_ = um.statusView(context.Background())
	select {
	case <-um.wakeCh:
	default:
		t.Fatal("expected statusView to signal wakeCh when monitorRunning=true")
	}

	// Verify ups.go sends Force: true on poweroff and host_system.go clears req.Force.
	upsSrc, err := os.ReadFile("ups.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(upsSrc), "Force:   true") {
		t.Fatal("expected ups.go to pass Force: true for emergency UPS poweroff")
	}
	hostSysSrc, err := os.ReadFile("host_system.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hostSysSrc), "req.Force = false") {
		t.Fatal("expected host_system.go to clear req.Force on HTTP power endpoint")
	}

	// Ensure unused import guard doesn't trip if store is referenced via helper test.
	_ = fsstore.ProtectConfigJSON
}
