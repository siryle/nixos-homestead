//go:build linux

package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Run only inside the disposable VMware mount namespace prepared by the test
// harness. All files live on its temporary loop filesystem.
func TestVMBackupMountAndSyncFailure(t *testing.T) {
	root := os.Getenv("HD_AUDIT_MOUNT")
	if root == "" {
		t.Skip("VMware loop filesystem required")
	}
	if root != "/mnt/hd-000000000000000000000144" {
		t.Fatal("unexpected test mount")
	}
	if _, err := exec.Command("mountpoint", "-q", root).Output(); err != nil {
		t.Fatal(err)
	}
	volume, err := probeBackupVolume(context.Background(), filepath.Join(root, "target"))
	if err != nil || volume.MountPoint != root || volume.Identity == "" {
		t.Fatalf("mount identity: %+v %v", volume, err)
	}
	mgr, err := newDataBackupManager(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	mgr.probeVolume = probeBackupVolume
	mgr.isMountPoint = defaultIsMountPoint
	mgr.lookPath = exec.LookPath
	mgr.runCmd = func(ctx context.Context, name string, args []string, env []string) (string, error) {
		if name == "sync" {
			return "injected sync failure", errors.New("I/O error")
		}
		return defaultDataBackupRunCmd(ctx, name, args, env)
	}
	calls := 0
	originalRunner := mgr.runCmd
	mgr.runCmd = func(ctx context.Context, name string, args []string, env []string) (string, error) {
		calls++
		return originalRunner(ctx, name, args, env)
	}
	var successNotice bool
	mgr.notifyFn = func(event, severity, key, title, body string) {
		if severity == "info" {
			successNotice = true
		}
	}
	// Source and target use independent loop filesystems.
	source := os.Getenv("HD_AUDIT_SOURCE")
	if source == "" {
		t.Fatal("source mount required")
	}
	if err := os.WriteFile(filepath.Join(source, "file.txt"), []byte("VM backup data"), 0600); err != nil {
		t.Fatal(err)
	}
	rec, err := mgr.runUSBBackup(context.Background(), USBBackupRequest{TargetMount: root, SubDir: "copy", SourcePaths: []string{source}, Engine: "rclone"})
	if err == nil || rec.Status != "error" || successNotice {
		t.Fatalf("false success after sync failure: %+v %v", rec, err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "copy", "file.txt")); err != nil || string(raw) != "VM backup data" {
		t.Fatal("copy phase did not complete")
	}
	roots := mgr.taskMounts(context.Background(), []string{source, filepath.Join(root, "copy")})
	if len(roots) != 2 {
		t.Fatalf("missing task mount registration: %v", roots)
	}
	mgr.jobs = []DataBackupJobStored{{ID: "scheduled", Name: "scheduled", Kind: "rclone", RcloneMode: "sync", SourcePaths: []string{source}, Target: filepath.Join(root, "scheduled")}}
	if _, err := mgr.runJob(context.Background(), "scheduled", "schedule", false); err != nil {
		t.Fatal(err)
	}
	before := calls
	if err := exec.Command("umount", source).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.runJob(context.Background(), "scheduled", "schedule", false); err == nil || calls != before {
		t.Fatal("command ran after source unmount")
	}
	replacement := os.Getenv("HD_AUDIT_REPLACEMENT_DEVICE")
	if replacement == "" {
		t.Fatal("replacement loop device required")
	}
	if err := exec.Command("mount", replacement, source).Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "replacement.txt"), []byte("different disk"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.runJob(context.Background(), "scheduled", "schedule", false); err == nil || calls != before {
		t.Fatal("command ran on replacement disk")
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "scheduled", "file.txt")); string(raw) != "VM backup data" {
		t.Fatal("sync removed backup after source disappeared")
	}
	mgr.runCmd = defaultDataBackupRunCmd
	mgr.runCmdSplit = defaultDataBackupRunCmdSplit
	repo := filepath.Join(root, "restic")
	mgr.jobs = nil
	for _, name := range []string{"photos", "documents"} {
		folder := filepath.Join(source, name)
		if err := os.MkdirAll(folder, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name+".txt"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		job := DataBackupJobStored{ID: name, Name: name, Kind: "restic", SourcePaths: []string{folder}, Target: repo, ResticPassword: "vm-test-passphrase"}
		mgr.jobs = append(mgr.jobs, job)
		if _, err := mgr.runJob(context.Background(), name, "manual", false); err != nil {
			t.Fatal(err)
		}
	}
	restore := filepath.Join(root, "restore")
	if _, err := mgr.restoreResticSnapshot(context.Background(), "photos", "latest", restore); err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(restore, source)
	if raw, err := os.ReadFile(filepath.Join(prefix, "photos", "photos.txt")); err != nil || string(raw) != "photos" {
		t.Fatal("latest restored wrong task")
	}
	if _, err := os.Stat(filepath.Join(prefix, "documents")); !os.IsNotExist(err) {
		t.Fatal("unrelated task was restored")
	}
}
