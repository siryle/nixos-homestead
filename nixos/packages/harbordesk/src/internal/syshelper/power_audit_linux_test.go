package syshelper

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPowerCancelFailurePreservesSchedule(t *testing.T) {
	dir := t.TempDir()
	s := &Service{cfg: Config{StateDir: dir}}
	p := s.systemPowerStatePath()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"pending":true,"action":"reboot"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\ncase $1 in show) echo active;; *) exit 1;; esac\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if _, err := s.systemPower(t.Context(), SystemPowerRequest{Action: "cancel"}); err == nil {
		t.Fatal("unexpected success")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}

func TestPowerTimerWithoutMetadata(t *testing.T) {
	dir := t.TempDir()
	s := &Service{cfg: Config{StateDir: dir}}
	fake := `#!/bin/sh
case "$1:$4" in
  show:*.timer) if [ -f "$PATH/stopped" ]; then echo inactive; else echo active; fi ;;
  show:*.service) echo "${HD_FAKE_SERVICE:-inactive}" ;;
  stop:*) : > "$PATH/stopped" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("HD_FAKE_SERVICE", "inactive")
	if state := s.systemPowerStatus(t.Context()); !state.Pending || state.Action != "unknown" {
		t.Fatal(state)
	}
	if err := s.stopPower(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state := s.systemPowerStatus(t.Context()); state.Pending {
		t.Fatal(state)
	}
	t.Setenv("HD_FAKE_SERVICE", "active")
	if err := s.stopPower(t.Context()); err == nil {
		t.Fatal("running service incorrectly canceled")
	}
}
