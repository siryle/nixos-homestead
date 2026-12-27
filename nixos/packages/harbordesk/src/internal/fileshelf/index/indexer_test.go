package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"harbordesk/internal/fileshelf/store"
)

func TestIncrementalReindexAndSearch(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "idx.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mountDir := filepath.Join(dir, "mount")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(mountDir, "keep_100%.txt")
	drop := filepath.Join(mountDir, "remove.txt")
	if err := os.WriteFile(keep, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(drop, []byte("bye"), 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := db.CreateMount("data", "data", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	idx := New(db, nil)
	defer idx.Close()
	if err := idx.ReindexMount(context.Background(), m, nil); err != nil {
		t.Fatal(err)
	}

	// Verify file_entries lives in disposable SearchDB, NOT in main store.DB.
	var mainCount int
	_ = db.SQL.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='file_entries'`).Scan(&mainCount)
	if mainCount != 0 {
		t.Fatalf("file_entries must not exist in main store.DB")
	}
	var autoVac int
	if err := idx.SearchDB().SQL.QueryRow(`PRAGMA auto_vacuum`).Scan(&autoVac); err != nil || autoVac != 2 {
		t.Fatalf("expected incremental auto_vacuum=2 on search DB, got %d (err=%v)", autoVac, err)
	}

	// Capture row ID of unchanged file to prove incremental sync avoids delete+reinsert.
	var firstID int64
	if err := idx.SearchDB().SQL.QueryRow(`SELECT id FROM file_entries WHERE mount_id = ? AND rel_path = ?`, m.ID, "keep_100%.txt").Scan(&firstID); err != nil {
		t.Fatal(err)
	}

	// Add noisy directories that should be skipped by default.
	for _, skipDir := range []string{"node_modules", "__pycache__", ".git"} {
		p := filepath.Join(mountDir, skipDir)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "noise.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Remove one file and add a new one, then reindex.
	if err := os.Remove(drop); err != nil {
		t.Fatal(err)
	}
	added := filepath.Join(mountDir, "notes.md")
	if err := os.WriteFile(added, []byte("# notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := idx.ReindexMount(context.Background(), m, nil); err != nil {
		t.Fatal(err)
	}

	var secondID int64
	if err := idx.SearchDB().SQL.QueryRow(`SELECT id FROM file_entries WHERE mount_id = ? AND rel_path = ?`, m.ID, "keep_100%.txt").Scan(&secondID); err != nil {
		t.Fatal(err)
	}
	if firstID != secondID {
		t.Fatalf("unchanged row was rewritten: id %d -> %d", firstID, secondID)
	}

	// Wildcards in LIKE query must be escaped literally.
	res, err := idx.Search(context.Background(), "100%", "all", m.ID, 10, nil)
	if err != nil || len(res) != 1 || res[0].Name != "keep_100%.txt" {
		t.Fatalf("escaped LIKE search failed: %+v %v", res, err)
	}
	gone, err := idx.Search(context.Background(), "remove", "all", m.ID, 10, nil)
	if err != nil || len(gone) != 0 {
		t.Fatalf("deleted file still present: %+v %v", gone, err)
	}
	noise, err := idx.Search(context.Background(), "noise", "all", m.ID, 10, nil)
	if err != nil || len(noise) != 0 {
		t.Fatalf("noisy subdir files should be skipped: %+v %v", noise, err)
	}

	// DeleteMount removes rows from search DB.
	idx.DeleteMount(m.ID)
	left, _ := idx.Search(context.Background(), "keep_100%", "all", m.ID, 10, nil)
	if len(left) != 0 {
		t.Fatalf("expected entries cleared after DeleteMount, got %+v", left)
	}
}

func TestCJKSearchAndDeleteSubtreeRange(t *testing.T) {
	if got := buildFTSQuery("年度报告 2026"); got != `"年度报告"* AND "2026"*` {
		t.Fatalf("buildFTSQuery CJK = %q", got)
	}
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "cjk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := db.CreateMount("docs", "docs", dir, false)
	if err != nil {
		t.Fatal(err)
	}
	idx := New(db, nil)
	defer idx.Close()
	idx.UpsertMeta(m.ID, "报告/2026年年度报告.pdf", "2026年年度报告.pdf", false, 100, 100)
	idx.UpsertMeta(m.ID, "dir/child.txt", "child.txt", false, 10, 100)
	idx.UpsertMeta(m.ID, "dir2/sibling.txt", "sibling.txt", false, 10, 100)

	res, err := idx.Search(context.Background(), "年度报告", "all", m.ID, 10, nil)
	if err != nil || len(res) != 1 || res[0].Name != "2026年年度报告.pdf" {
		t.Fatalf("CJK search failed: %+v %v", res, err)
	}
	shortRes, err := idx.Search(context.Background(), "报告", "all", m.ID, 10, nil)
	if err != nil || len(shortRes) != 1 {
		t.Fatalf("2-char CJK search failed: %+v %v", shortRes, err)
	}

	idx.DeleteSubtree(m.ID, "dir")
	leftDir, _ := idx.Search(context.Background(), "child.txt", "all", m.ID, 10, nil)
	leftSibling, _ := idx.Search(context.Background(), "sibling.txt", "all", m.ID, 10, nil)
	if len(leftDir) != 0 {
		t.Fatalf("expected dir/child.txt deleted, got %+v", leftDir)
	}
	if len(leftSibling) != 1 {
		t.Fatalf("sibling dir2/sibling.txt must not be deleted, got %+v", leftSibling)
	}
}

func TestSkipRulesAndOptimizeSkippedWhenUnchanged(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "skip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mountDir := filepath.Join(dir, "mount")
	dataDir := filepath.Join(mountDir, "custom-hd-data")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mountDir, "visible.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	skipDirs := []string{"appdata", "system", "cache", "backups", "lost+found", "@eaDir", "$RECYCLE.BIN", "syshelper", "custom-hd-data"}
	for _, sd := range skipDirs {
		full := filepath.Join(mountDir, sd)
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(full, "hidden_"+sd+".txt"), []byte("skip"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m, err := db.CreateMount("data", "data", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	idx := New(db, nil)
	defer idx.Close()
	idx.SetSkipPaths(dataDir)

	// First scan only adds 1 file (< optimizeChangeThreshold), so Optimize must be skipped.
	if err := idx.ReindexAll(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := idx.SearchDB().OptimizeCount(); got != 0 {
		t.Fatalf("expected Optimize skipped for 1 row change, got %d", got)
	}

	// Second scan with 0 changes must also skip Optimize.
	if err := idx.ReindexAll(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if got := idx.SearchDB().OptimizeCount(); got != 0 {
		t.Fatalf("expected Optimize skipped for 0 row changes, got %d", got)
	}

	// Only visible.txt should be indexed.
	var total int
	if err := idx.SearchDB().SQL.QueryRow(`SELECT COUNT(*) FROM file_entries WHERE mount_id = ?`, m.ID).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("expected exactly 1 indexed entry, got %d", total)
	}
	res, err := idx.Search(context.Background(), "visible", "all", m.ID, 10, nil)
	if err != nil || len(res) != 1 {
		t.Fatalf("expected visible.txt indexed, got %+v err=%v", res, err)
	}
	hidden, _ := idx.Search(context.Background(), "hidden_", "all", m.ID, 20, nil)
	if len(hidden) != 0 {
		t.Fatalf("expected skipped dirs excluded from index, got %+v", hidden)
	}
}
