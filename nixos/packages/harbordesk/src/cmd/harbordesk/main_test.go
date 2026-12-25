package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMainPackageBuilds(t *testing.T) {
	out := filepath.Join(t.TempDir(), "harbordesk-check")
	cmd := exec.Command("go", "build", "-o", out, ".")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(data))
	}
}
