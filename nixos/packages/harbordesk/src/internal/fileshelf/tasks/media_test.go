package tasks

import "testing"

func TestUsesMountDuringTransfer(t *testing.T) {
	m := NewManager()
	m.tasks["a"] = &Task{Status: StatusQueued, mountPaths: []string{"/mnt/source", "/mnt/dest"}}
	if !m.UsesMount("/mnt/source") || !m.UsesMount("/mnt/dest") || m.UsesMount("/mnt/other") {
		t.Fatal("queued mount guard")
	}
	m.tasks["a"].Status = StatusRunning
	if !m.UsesMount("/mnt/source") {
		t.Fatal("active transfer not protected")
	}
	m.tasks["a"].Status = StatusCanceled
	if m.UsesMount("/mnt/source") {
		t.Fatal("inactive task blocks eject")
	}
}
