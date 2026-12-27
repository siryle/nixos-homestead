package index

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"harbordesk/internal/fileshelf/store"
)

func TestAnalyzeStorageEmptyAndPermissions(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	idx := New(db, nil)
	defer idx.Close()

	// Empty DB produces non-nil empty slices in JSON.
	empty, err := idx.AnalyzeStorage(context.Background(), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"byKind", "topDirs", "largestFiles", "duplicateCandidates"} {
		arr, ok := obj[key].([]any)
		if !ok || len(arr) != 0 {
			t.Fatalf("expected empty JSON array for %s, got %#v (%s)", key, obj[key], string(raw))
		}
	}

	// Non-admin with empty allowedMounts gets empty result even when data exists.
	idx.UpsertMeta(1, "docs/a.pdf", "a.pdf", false, 5<<20, 100)
	restricted, err := idx.AnalyzeStorage(context.Background(), 0, []int64{})
	if err != nil {
		t.Fatal(err)
	}
	if restricted.IndexedFiles != 0 || restricted.TotalBytes != 0 {
		t.Fatalf("expected empty result for empty allowedMounts, got %+v", restricted)
	}
	disallowedMount, err := idx.AnalyzeStorage(context.Background(), 1, []int64{2})
	if err != nil {
		t.Fatal(err)
	}
	if disallowedMount.IndexedFiles != 0 || disallowedMount.TotalBytes != 0 {
		t.Fatalf("expected empty result for disallowed mountId, got %+v", disallowedMount)
	}
}

func TestAnalyzeStorageStatsDirsLargestAndDuplicates(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	idx := New(db, nil)
	defer idx.Close()

	const mib = int64(1 << 20)

	// Directories (should count toward indexedDirs, not indexedFiles/totalBytes).
	idx.UpsertMeta(1, "media", "media", true, 0, 100)
	idx.UpsertMeta(1, "media/movies", "movies", true, 0, 100)
	idx.UpsertMeta(1, "backups", "backups", true, 0, 100)

	// Mount 1 files.
	idx.UpsertMeta(1, "media/movies/alpha.mp4", "alpha.mp4", false, 10*mib, 101)
	idx.UpsertMeta(1, "media/movies/sub/beta.mp4", "beta.mp4", false, 10*mib, 102)
	idx.UpsertMeta(1, "media/photos/pic.jpg", "pic.jpg", false, 3*mib, 103)
	idx.UpsertMeta(1, "root.txt", "root.txt", false, 1024, 104)
	// Small duplicate (< 1 MiB) should NOT appear in duplicateCandidates.
	idx.UpsertMeta(1, "notes/tiny1.txt", "tiny1.txt", false, 512, 105)
	idx.UpsertMeta(1, "notes/tiny2.txt", "tiny2.txt", false, 512, 106)

	// 7 files of 2 MiB each to verify reclaimable ordering and 5-file sampling cap.
	for i := 0; i < 7; i++ {
		rel := fmt.Sprintf("backups/dup/copy-%d.bin", i)
		idx.UpsertMeta(1, rel, filepath.Base(rel), false, 2*mib, int64(200+i))
	}

	// Mount 2 files (excluded when mountID=1).
	idx.UpsertMeta(2, "other/huge.iso", "huge.iso", false, 50*mib, 300)

	// Filter to mount 1.
	got, err := idx.AnalyzeStorage(context.Background(), 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.MountID != 1 {
		t.Fatalf("mountId = %d, want 1", got.MountID)
	}
	if got.IndexedDirs != 3 {
		t.Fatalf("indexedDirs = %d, want 3", got.IndexedDirs)
	}
	if got.IndexedFiles != 13 {
		t.Fatalf("indexedFiles = %d, want 13", got.IndexedFiles)
	}
	wantBytes := 10*mib + 10*mib + 3*mib + 1024 + 512 + 512 + 7*2*mib
	if got.TotalBytes != wantBytes {
		t.Fatalf("totalBytes = %d, want %d", got.TotalBytes, wantBytes)
	}

	// byKind sorted desc by bytes; video (20 MiB) should be first.
	if len(got.ByKind) == 0 || got.ByKind[0].Kind != "video" || got.ByKind[0].Bytes != 20*mib || got.ByKind[0].Count != 2 {
		t.Fatalf("unexpected byKind: %+v", got.ByKind)
	}

	// topDirs aggregates top-level and 2nd-level segments.
	wantDirBytes := map[string]int64{
		"media":        23 * mib,
		"media/movies": 20 * mib,
		"backups":      14 * mib,
		"backups/dup":  14 * mib,
		"media/photos": 3 * mib,
	}
	if len(got.TopDirs) == 0 || got.TopDirs[0].RelPath != "media" || got.TopDirs[0].Bytes != 23*mib {
		t.Fatalf("expected top dir media=23MiB, got %+v", got.TopDirs)
	}
	for _, d := range got.TopDirs {
		if exp, ok := wantDirBytes[d.RelPath]; ok && d.Bytes != exp {
			t.Fatalf("dir %s bytes = %d, want %d", d.RelPath, d.Bytes, exp)
		}
	}

	// largestFiles excludes mount 2 and starts with 10 MiB files.
	if len(got.LargestFiles) != 13 || got.LargestFiles[0].Size != 10*mib || got.LargestFiles[0].MountID != 1 {
		t.Fatalf("unexpected largestFiles: len=%d first=%+v", len(got.LargestFiles), got.LargestFiles[0])
	}

	// duplicateCandidates:
	// Group 1: 2 MiB * 7 => reclaimable 12 MiB (capped to 5 sample files)
	// Group 2: 10 MiB * 2 => reclaimable 10 MiB
	if len(got.DuplicateCandidates) != 2 {
		t.Fatalf("duplicateCandidates len = %d, want 2: %+v", len(got.DuplicateCandidates), got.DuplicateCandidates)
	}
	g0 := got.DuplicateCandidates[0]
	if g0.Size != 2*mib || g0.Count != 7 || g0.ReclaimableBytes != 12*mib || len(g0.Files) != 5 {
		t.Fatalf("unexpected dup group 0: %+v", g0)
	}
	g1 := got.DuplicateCandidates[1]
	if g1.Size != 10*mib || g1.Count != 2 || g1.ReclaimableBytes != 10*mib || len(g1.Files) != 2 {
		t.Fatalf("unexpected dup group 1: %+v", g1)
	}

	// All mounts (admin) includes mount 2's 50 MiB file.
	all, err := idx.AnalyzeStorage(context.Background(), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if all.LargestFiles[0].Name != "huge.iso" || all.TotalBytes != wantBytes+50*mib {
		t.Fatalf("unexpected all-mount analysis: total=%d first=%+v", all.TotalBytes, all.LargestFiles[0])
	}
}
