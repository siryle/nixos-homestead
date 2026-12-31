package fsops

import (
	"os"
	"strings"
	"testing"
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
}
