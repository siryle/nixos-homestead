//go:build !windows

package syshelper

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveWithExistingAncestorRealSymlink(t *testing.T) {
	dir := t.TempDir()
	realTarget := filepath.Join(dir, "real-target")
	if err := os.MkdirAll(realTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "link")
	if err := os.Symlink(realTarget, linkPath); err != nil {
		t.Fatal(err)
	}
	got, err := resolveWithExistingAncestor(filepath.Join(linkPath, "nonexistent", "child"))
	if err != nil {
		t.Fatalf("resolveWithExistingAncestor failed: %v", err)
	}
	wantReal, err := filepath.EvalSymlinks(realTarget)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join(wantReal, "nonexistent", "child"))
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
