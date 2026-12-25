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

func TestRecoverPendingRollbackExpiredRestoresSnapshot(t *testing.T) {
	stateDir := t.TempDir()
	backupDir := filepath.Join(stateDir, NetworkBackupRel)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(backupDir, "homelab-lan.snap")
	if err := os.WriteFile(snapPath, []byte("ipv4.method:auto\nipv6.method:auto\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pending := NetRollbackState{
		Pending:      true,
		Connection:   "homelab-lan",
		DeadlineUnix: time.Now().Add(-5 * time.Second).Unix(),
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{cfg: Config{StateDir: stateDir}}
	if err := os.WriteFile(s.pendingRollbackPath(), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "nmcli.log")
	nmcli := filepath.Join(binDir, "nmcli")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + logFile + "\nexit 0\n"
	if err := os.WriteFile(nmcli, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	s.recoverPendingRollback(context.Background())

	out, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("expected nmcli to be invoked for expired rollback: %v", err)
	}
	if !strings.Contains(string(out), "con mod homelab-lan") || !strings.Contains(string(out), "con up homelab-lan") {
		t.Fatalf("unexpected nmcli calls: %s", string(out))
	}
	if _, err := os.Stat(s.pendingRollbackPath()); !os.IsNotExist(err) {
		t.Fatalf("expected pending.json to be removed after rollback, got err=%v", err)
	}
}
