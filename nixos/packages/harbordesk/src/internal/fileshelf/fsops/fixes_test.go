package fsops

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRejectSymlinkPathCatchesNestedSymlinkAncestor(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	realSub := filepath.Join(outside, "sub")
	if err := os.MkdirAll(realSub, 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "mount")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	// link/sub exists and is a regular directory (not a symlink itself),
	// so stopping at the first existing non-symlink would miss `link`.
	target := filepath.Join(link, "sub", "newfile.txt")
	if err := rejectSymlinkPath(target); err == nil {
		t.Fatal("expected rejectSymlinkPath to reject nested symlink ancestor")
	}
	if err := rejectSymlinkPathUnder(root, target); err == nil {
		t.Fatal("expected rejectSymlinkPathUnder to reject nested symlink ancestor")
	}
}

func TestExtractTarGzSupportsTypeRegAAndCompressedProgress(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "sample.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	payload := []byte("legacy-type-reg-a-content")
	if err := tw.WriteHeader(&tar.Header{
		Name:     "legacy.txt",
		Mode:     0o644,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeRegA,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(dir, "out")
	var lastDone, lastTotal int64
	if err := ExtractArchive(context.Background(), archive, dest, func(done, total int64) {
		lastDone, lastTotal = done, total
	}); err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "legacy.txt"))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("extracted content = %q, err = %v", got, err)
	}
	if lastTotal != fi.Size() || lastDone != fi.Size() {
		t.Fatalf("progress = (%d, %d), want (%d, %d)", lastDone, lastTotal, fi.Size(), fi.Size())
	}
}

func TestCleanupExpiredRemovesOrphanUUIDDirs(t *testing.T) {
	tmp := t.TempDir()
	mgr := NewUploadManager(tmp)
	orphanID := uuid.NewString()
	orphanDir := filepath.Join(tmp, orphanID)
	if err := os.MkdirAll(orphanDir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(orphanDir, old, old); err != nil {
		t.Fatal(err)
	}
	if err := mgr.CleanupExpired(time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("CleanupExpired: %v", err)
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("expected orphan UUID dir removed, stat err = %v", err)
	}
}
