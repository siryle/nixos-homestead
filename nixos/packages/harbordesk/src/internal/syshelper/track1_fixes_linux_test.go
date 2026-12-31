//go:build linux

package syshelper

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUmountMergerFSDoesNotStopUnitWhenStillMounted(t *testing.T) {
	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "calls.log")
	writeStub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\nprintf '%s %s\\n' \""+name+"\" \"$*\" >> "+logFile+"\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeStub("findmnt", `echo "/dev/fuse /srv/pools/union fuse.mergerfs"`)
	writeStub("systemd-mount", "exit 1")
	writeStub("fusermount3", "exit 1")
	writeStub("systemctl", "exit 0")
	t.Setenv("PATH", binDir)

	s := &Service{cfg: Config{StateDir: t.TempDir()}}
	err := s.umountMergerFS(context.Background(), MergerFSPool{Name: "union", MountPoint: "/srv/pools/union"})
	if err == nil {
		t.Fatal("expected umountMergerFS error when still mounted")
	}
	raw, _ := os.ReadFile(logFile)
	if strings.Contains(string(raw), "systemctl stop") {
		t.Fatalf("must not stop mergerfs unit while still mounted, calls:\n%s", string(raw))
	}
}

func TestDiskUnmountRollbackUsesSystemdMount(t *testing.T) {
	stateDir := t.TempDir()
	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "calls.log")
	writeStub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\nprintf '%s %s\\n' \""+name+"\" \"$*\" >> "+logFile+"\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeStub("findmnt", "exit 0")
	writeStub("systemctl", "echo inactive; exit 0")
	writeStub("smbstatus", "exit 0")
	writeStub("fuser", "exit 1")
	writeStub("blkid", `echo "11111111-2222-3333-4444-555555555555"`)
	writeStub("systemd-mount", "exit 0")
	t.Setenv("PATH", binDir)

	s := &Service{cfg: Config{StateDir: stateDir}}
	mm := ManagedMount{
		ID:         "m1",
		Name:       "pool1",
		DeviceUUID: "11111111-2222-3333-4444-555555555555",
		PartPath:   "/dev/sdb1",
		FSType:     "ext4",
		MountPoint: "/srv/pools/pool1",
	}
	if err := s.saveStorageState(StorageState{Version: 1, Mounts: []ManagedMount{mm}}); err != nil {
		t.Fatal(err)
	}
	// Make storage state file unwritable so saveStorageState fails on removal.
	if err := os.Chmod(stateDir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(stateDir, 0o755)
	if os.Geteuid() == 0 {
		t.Skip("chmod 0555 does not block root writes")
	}
	if _, err := s.diskUnmount(context.Background(), DiskUnmountRequest{ID: "m1", Remove: true}); err == nil {
		t.Fatal("expected saveStorageState failure")
	} else {
		t.Logf("diskUnmount returned expected error: %v", err)
	}
	raw, _ := os.ReadFile(logFile)
	lines := string(raw)
	if !strings.Contains(lines, "systemd-mount --no-ask-password") {
		t.Fatalf("expected rollback remount via systemd-mount, calls:\n%s", lines)
	}
}

func TestWifiConnectDeletesNewlyCreatedProfileOnUpFailure(t *testing.T) {
	stateDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(stateDir, NetworkBackupRel), 0o700)
	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "nmcli.log")
	nmcli := filepath.Join(binDir, "nmcli")
	script := `#!/bin/sh
printf '%s\n' "$*" >> ` + logFile + `
case "$*" in
  *" con show "*) exit 1 ;;
  "con up "*) exit 10 ;;
  *) exit 0 ;;
esac
`
	if err := os.WriteFile(nmcli, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	s := &Service{cfg: Config{StateDir: stateDir}}
	if _, err := s.wifiConnect(context.Background(), WifiConnectRequest{
		Interface: "wlan0",
		SSID:      "TestNet",
		Password:  "supersecret123",
	}); err == nil {
		t.Fatal("expected wifiConnect error on nmcli con up failure")
	}
	raw, _ := os.ReadFile(logFile)
	if !strings.Contains(string(raw), "con delete id TestNet") {
		t.Fatalf("expected newly created wifi profile deleted on failure, calls:\n%s", string(raw))
	}
}

func TestAutoRollbackWithRetryExitsPendingWithError(t *testing.T) {
	stateDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(stateDir, NetworkBackupRel), 0o700)
	binDir := t.TempDir()
	nmcli := filepath.Join(binDir, "nmcli")
	if err := os.WriteFile(nmcli, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	s := &Service{cfg: Config{StateDir: stateDir}}
	s.rollbackState = NetRollbackState{
		Pending:      true,
		Connection:   "lan0",
		Interface:    "eth0",
		DeadlineUnix: time.Now().Add(-time.Second).Unix(),
	}
	s.autoRollbackWithRetry("lan0", "eth0", map[string]string{"ipv4.method": "auto"}, 2, time.Millisecond)

	st := s.currentRollback()
	if st.Pending {
		t.Fatalf("expected Pending=false after exhausting retries, got %+v", st)
	}
	if !strings.Contains(st.Error, "自动回滚失败") {
		t.Fatalf("expected explicit rollback error, got %+v", st)
	}
}

func TestSystemPowerForceDispatchAndBypass(t *testing.T) {
	stateDir := t.TempDir()
	binDir := t.TempDir()
	writeStub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Pretend harbordesk-nixos-job.service is active.
	writeStub("systemctl", `if [ "$1" = "is-active" ]; then echo active; exit 0; fi; if [ "$1" = "show" ]; then echo inactive; fi`)
	writeStub("systemd-run", "exit 0")
	t.Setenv("PATH", binDir)

	s := &Service{cfg: Config{StateDir: stateDir}}

	// Untrusted actor cannot pass Force=true.
	payload, _ := json.Marshal(SystemPowerRequest{Action: "poweroff", Confirm: "POWEROFF", Force: true})
	if _, err := s.dispatch(context.Background(), Request{Action: "system.power", Actor: "admin", Payload: payload}, ""); err == nil {
		t.Fatal("expected Force=true rejected for untrusted actor")
	}

	// Normal poweroff is blocked while maintenance job is active.
	if _, err := s.systemPower(context.Background(), SystemPowerRequest{Action: "poweroff", Confirm: "POWEROFF"}); err == nil {
		t.Fatal("expected normal poweroff blocked while SystemJobUnit is active")
	}

	// Trusted ups-monitor with Force=true bypasses maintenance job check.
	st, err := s.dispatch(context.Background(), Request{Action: "system.power", Actor: "ups-monitor", Payload: payload}, "")
	if err != nil {
		t.Fatalf("expected ups-monitor force poweroff allowed, got %v", err)
	}
	ps, ok := st.(SystemPowerState)
	if !ok || !ps.Pending || ps.Action != "poweroff" {
		t.Fatalf("unexpected power state: %+v", st)
	}
}
