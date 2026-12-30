package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"harbordesk/internal/fileshelf/store"
)

func TestClassifierVersionMigrationAndInMemoryDiff(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "search.db")

	sdb, err := OpenSearchDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var ver string
	if err := sdb.SQL.QueryRow(`SELECT value FROM meta WHERE key = ?`, metaKeyClassifierVersion).Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if ver != currentClassifierVersion {
		t.Fatalf("classifier_version = %q, want %q", ver, currentClassifierVersion)
	}

	// Simulate legacy DB rows classified as 'file' under classifier_version = "1".
	if _, err := sdb.SQL.Exec(`UPDATE meta SET value = '1' WHERE key = ?`, metaKeyClassifierVersion); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		rel, name, ext string
	}{
		{"a.docx", "a.docx", "DOCX"},
		{"b.xlsx", "b.xlsx", "XLSX"},
		{"c.pptx", "c.pptx", "PPTX"},
	} {
		if _, err := sdb.SQL.Exec(
			`INSERT INTO file_entries(mount_id, rel_path, name, ext, kind, size, is_dir, mtime, scan_epoch) VALUES(1, ?, ?, ?, 'file', 12, 0, 100, 1)`,
			row.rel, row.name, row.ext,
		); err != nil {
			t.Fatal(err)
		}
	}
	_ = sdb.Close()

	// Reopening must migrate existing rows and bump classifier_version to "2".
	sdb2, err := OpenSearchDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer sdb2.Close()

	if err := sdb2.SQL.QueryRow(`SELECT value FROM meta WHERE key = ?`, metaKeyClassifierVersion).Scan(&ver); err != nil || ver != "2" {
		t.Fatalf("migrated classifier_version = %q err=%v, want 2", ver, err)
	}
	for rel, wantKind := range map[string]string{
		"a.docx": "document",
		"b.xlsx": "spreadsheet",
		"c.pptx": "presentation",
	} {
		var got string
		if err := sdb2.SQL.QueryRow(`SELECT kind FROM file_entries WHERE mount_id = 1 AND rel_path = ?`, rel).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != wantKind {
			t.Fatalf("%s kind = %q, want %q", rel, got, wantKind)
		}
	}

	// Verify useInMemoryDiff detects stale kind/ext even when name/size/mtime are unchanged.
	mainDB, err := store.Open(filepath.Join(dir, "main.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer mainDB.Close()
	mountDir := filepath.Join(dir, "mount")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(mountDir, "report.docx")
	if err := os.WriteFile(filePath, []byte("doc"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatal(err)
	}
	m, err := mainDB.CreateMount("docs", "docs", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sdb2.SQL.Exec(
		`INSERT INTO file_entries(mount_id, rel_path, name, ext, kind, size, is_dir, mtime, scan_epoch) VALUES(?, 'report.docx', 'report.docx', 'OLD', 'file', ?, 0, ?, 1)`,
		m.ID, info.Size(), info.ModTime().Unix(),
	); err != nil {
		t.Fatal(err)
	}
	idx := NewWithSearchDB(mainDB, sdb2, nil)
	if err := idx.ReindexMount(context.Background(), m, nil); err != nil {
		t.Fatal(err)
	}
	var gotKind, gotExt string
	if err := sdb2.SQL.QueryRow(`SELECT kind, ext FROM file_entries WHERE mount_id = ? AND rel_path = 'report.docx'`, m.ID).Scan(&gotKind, &gotExt); err != nil {
		t.Fatal(err)
	}
	if gotKind != "document" || gotExt != "DOCX" {
		t.Fatalf("expected reindex diff to update kind/ext, got kind=%q ext=%q", gotKind, gotExt)
	}
}
