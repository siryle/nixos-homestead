//go:build linux

package syshelper

import (
	"os"
	"path/filepath"
	"testing"
)

func TestActiveMountsReturnsErrorWhenFindmntFails(t *testing.T) {
	binDir := t.TempDir()
	findmnt := filepath.Join(binDir, "findmnt")
	if err := os.WriteFile(findmnt, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	s := &Service{cfg: Config{StateDir: t.TempDir()}}
	if _, err := s.activeMounts(); err == nil {
		t.Fatal("expected activeMounts() to return an error when findmnt fails")
	}
}
