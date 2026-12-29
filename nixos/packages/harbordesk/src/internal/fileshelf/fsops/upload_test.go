package fsops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCanceledTreeLeavesNoPartialDestination(t *testing.T) {
	for _, move := range []bool{false, true} {
		src, parent := t.TempDir(), t.TempDir()
		dst := filepath.Join(parent, "result")
		for _, file := range []string{"a", "b"} {
			if err := os.WriteFile(filepath.Join(src, file), []byte(file), 0600); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		op := CopyPath
		if move {
			op = moveAcrossDevices
		}
		err := op(ctx, src, dst, 2, func(int64, int64) { cancel() })
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if files, err := os.ReadDir(parent); err != nil || len(files) != 0 {
			t.Fatalf("partial destination: %v %v", files, err)
		}
		if err := op(context.Background(), src, dst, 2, nil); err != nil {
			t.Fatal(err)
		}
		if files, err := os.ReadDir(dst); err != nil || len(files) != 2 {
			t.Fatalf("retry: %v %v", files, err)
		}
	}
}

func TestUploadPublicationFailureRetainsChunksForRetry(t *testing.T) {
	m := NewUploadManager(t.TempDir())
	root := t.TempDir()
	s, _, err := m.Init(1, 2, root, "file.txt", 6, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i, data := range []string{"abc", "def"} {
		if err := m.WriteChunk(s.ID, 1, i, strings.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := m.CompleteTo(s.ID, 1, root, func(string, string) error { return errors.New("remote offline") }); err == nil {
		t.Fatal("expected publication failure")
	}
	if _, err := m.Session(s.ID, 1); err != nil {
		t.Fatalf("lost retry session: %v", err)
	}
	called := false
	_, _, err = m.CompleteTo(s.ID, 1, root, func(full, rel string) error {
		data, err := os.ReadFile(full)
		if err != nil || string(data) != "abcdef" || rel != "file.txt" {
			t.Fatalf("bad retry bytes: %q %v", data, err)
		}
		called = true
		return nil
	})
	if err != nil || !called {
		t.Fatalf("retry failed: %v", err)
	}
	if _, err := m.Session(s.ID, 1); err == nil {
		t.Fatal("successful session not cleaned")
	}
}

func TestUploadPreservesExistingModeAndMakesNewFilesReadable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file modes")
	}
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "overwrite"}[existing], func(t *testing.T) {
			root := t.TempDir()
			dest := filepath.Join(root, "file.txt")
			want := os.FileMode(0644)
			if existing {
				want = 0640
				if err := os.WriteFile(dest, []byte("old"), want); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dest, want); err != nil {
					t.Fatal(err)
				}
			}
			m := NewUploadManager(t.TempDir())
			s, _, err := m.Init(1, 2, root, "file.txt", 3, 3)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.WriteChunk(s.ID, 1, 0, strings.NewReader("new")); err != nil {
				t.Fatal(err)
			}
			if _, _, err := m.CompleteUpload(s.ID, 1, root, "", existing, nil); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != want {
				t.Fatalf("mode = %o, want %o", info.Mode().Perm(), want)
			}
		})
	}
}

func TestUploadSessionLimitsAndFreeSpaceCheck(t *testing.T) {
	m := NewUploadManager(t.TempDir())
	m.maxUserSessions = 2
	m.maxSessions = 3
	m.minFreeReserve = 0
	root := t.TempDir()

	s1, _, err := m.Init(1, 1, root, "a.bin", 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Init(1, 1, root, "b.bin", 10, 10); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Init(1, 1, root, "c.bin", 10, 10); !errors.Is(err, ErrTooManyUploads) {
		t.Fatalf("expected per-user limit ErrTooManyUploads, got %v", err)
	}
	// Another user can take the 3rd global slot.
	if _, _, err := m.Init(2, 1, root, "d.bin", 10, 10); err != nil {
		t.Fatalf("expected user 2 allowed within global limit, got %v", err)
	}
	if _, _, err := m.Init(3, 1, root, "e.bin", 10, 10); !errors.Is(err, ErrTooManyUploads) {
		t.Fatalf("expected global limit ErrTooManyUploads, got %v", err)
	}
	m.Abort(s1.ID, 1)

	// Force insufficient free space via absurd reserve.
	ds := StatDisk(m.tmpDir)
	if ds.Total > 0 {
		m.minFreeReserve = ds.Free + 1024
		if _, _, err := m.Init(1, 1, root, "big.bin", 10, 10); !errors.Is(err, ErrInsufficientSpace) {
			t.Fatalf("expected ErrInsufficientSpace, got %v", err)
		}
	}
}
