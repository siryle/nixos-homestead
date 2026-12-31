package fsops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResumeOnlyMatchingSession(t *testing.T) {
	tmp := t.TempDir()
	m := NewUploadManager(tmp)
	s, _, err := m.Init(1, 2, tmp, "test", 6, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.WriteChunk(s.ID, 1, 0, strings.NewReader("abcd")); err != nil {
		t.Fatal(err)
	}
	m = NewUploadManager(tmp)
	if _, _, err = m.Resume(s.ID, 2, 2, "test", 6, 4); err == nil {
		t.Fatal("wrong owner")
	}
	if _, _, err = m.Resume(s.ID, 1, 2, "other", 6, 4); err == nil {
		t.Fatal("wrong path")
	}
	_, parts, err := m.Resume(s.ID, 1, 2, "test", 6, 4)
	if err != nil || len(parts) != 1 || parts[0] != 0 {
		t.Fatal(parts, err)
	}
	if err = m.WriteChunk(s.ID, 1, 1, strings.NewReader("ef")); err != nil {
		t.Fatal(err)
	}
	file, _, err := m.Complete(s.ID, 1, tmp)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || string(got) != "abcdef" {
		t.Fatal(err, string(got))
	}

	// Regression: chunkSize == 0 defaults to 4 MiB on Resume too, and CleanupExpired prunes orphaned staging dirs.
	s0, _, err := m.Init(1, 2, tmp, "default-chunk.bin", 16, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Resume(s0.ID, 1, 2, "default-chunk.bin", 16, 0); err != nil {
		t.Fatalf("expected resume with chunkSize=0 to succeed: %v", err)
	}
	orphan := filepath.Join(tmp, "smb_stage-orphan")
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(orphan, oldTime, oldTime)
	if err := m.CleanupExpired(time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("expected orphaned smb_stage dir to be cleaned up")
	}
}
