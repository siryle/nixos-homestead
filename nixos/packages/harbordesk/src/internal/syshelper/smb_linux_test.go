//go:build linux

package syshelper

import (
	"os"
	"path/filepath"
	"testing"
)

func TestActiveSMBConfPathFallback(t *testing.T) {
	stateDir := t.TempDir()
	netDir := t.TempDir()
	fallbackDir := t.TempDir()
	fallbackConf := filepath.Join(fallbackDir, "smb.conf")
	if err := os.WriteFile(fallbackConf, []byte("[global]\ninterfaces = lo eth0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	origNet := sysClassNetDir
	origFallback := fallbackSMBConfPath
	t.Cleanup(func() {
		sysClassNetDir = origNet
		fallbackSMBConfPath = origFallback
	})
	sysClassNetDir = netDir
	fallbackSMBConfPath = fallbackConf

	s := &Service{cfg: Config{StateDir: stateDir}}
	managed := s.managedSMBPath()
	if err := os.MkdirAll(filepath.Dir(managed), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(managed, []byte("[global]\ninterfaces = lo eno1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Interface eno1 does not exist -> fall back to /run/homelab/smb.conf.
	got, isManaged := s.activeSMBConfPath()
	if isManaged || got != fallbackConf {
		t.Fatalf("expected fallback %q (managed=false), got %q (managed=%v)", fallbackConf, got, isManaged)
	}

	// Once eno1 exists in sysClassNetDir -> use managed config.
	if err := os.Mkdir(filepath.Join(netDir, "eno1"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, isManaged = s.activeSMBConfPath()
	if !isManaged || got != managed {
		t.Fatalf("expected managed %q (managed=true), got %q (managed=%v)", managed, got, isManaged)
	}
}
