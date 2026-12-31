package preview

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClearCacheRemovesTranscodedMediaAndTempFiles(t *testing.T) {
	dir := t.TempDir()
	svc := New(dir)
	defer svc.Close()

	oldTime := time.Now().Add(-48 * time.Hour)
	recentTime := time.Now().Add(-2 * time.Hour)
	staleTmpTime := time.Now().Add(-3 * time.Hour)

	files := map[string]time.Time{
		"thumb-old.jpg":            time.Now().Add(-40 * 24 * time.Hour),
		"thumb-fresh.jpg":          recentTime,
		"audio-old.flac":           oldTime,
		"video-old.mp4":            oldTime,
		"audio-fresh.flac":         recentTime,
		"video-123.mp4.tmp.999999": staleTmpTime,
	}
	for name, mt := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}

	svc.ClearCache(30 * 24 * time.Hour)

	for _, gone := range []string{"thumb-old.jpg", "audio-old.flac", "video-old.mp4", "video-123.mp4.tmp.999999"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("expected %s deleted by ClearCache, err=%v", gone, err)
		}
	}
	for _, kept := range []string{"thumb-fresh.jpg", "audio-fresh.flac"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Fatalf("expected %s preserved by ClearCache, err=%v", kept, err)
		}
	}
}

func TestEvictMediaCacheBudgetDropsOldestFirst(t *testing.T) {
	dir := t.TempDir()
	svc := New(dir)
	defer svc.Close()

	oldest := filepath.Join(dir, "video-oldest.mp4")
	newest := filepath.Join(dir, "audio-newest.flac")
	if err := os.WriteFile(oldest, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newest, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	t1 := time.Now().Add(-5 * time.Hour)
	t2 := time.Now().Add(-1 * time.Hour)
	_ = os.Chtimes(oldest, t1, t1)
	_ = os.Chtimes(newest, t2, t2)

	svc.evictMediaCacheBudget(1200)

	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Fatalf("expected oldest transcoded file evicted, err=%v", err)
	}
	if _, err := os.Stat(newest); err != nil {
		t.Fatalf("expected newest transcoded file kept, err=%v", err)
	}
}
