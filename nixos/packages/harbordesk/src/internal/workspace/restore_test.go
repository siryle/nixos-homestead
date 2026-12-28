package workspace

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func restoreFixture(t *testing.T) string {
	t.Helper()
	root, stacks := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "secret.key"), []byte("fixture-key"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stacks, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stacks, "app", "compose.yaml"), []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "harbordesk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE users(id INTEGER PRIMARY KEY); CREATE TABLE workspace_documents(name TEXT PRIMARY KEY, content BLOB)`); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "backup.zip")
	if err := CreateBackup(context.Background(), db, root, stacks, archive); err != nil {
		t.Fatal(err)
	}
	return archive
}

func checkRestore(t *testing.T, root, stacks, archive string) {
	t.Helper()
	if err := RestoreBackup(root, stacks, archive); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(stacks, "app", "compose.yaml"))
	if err != nil || string(data) != "services: {}\n" {
		t.Fatalf("restored stack: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "harbordesk.db")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, stacks} {
		matches, err := filepath.Glob(filepath.Join(dir, ".harbordesk-restore-*"))
		if err != nil || len(matches) != 0 {
			t.Fatalf("staging directories remain: %v %v", matches, err)
		}
	}
}

func TestRestoreHandlesNestedStacksAndCleansStaging(t *testing.T) {
	root := t.TempDir()
	checkRestore(t, root, filepath.Join(root, "stacks"), restoreFixture(t))
}

func TestRestoreFailureKeepsExistingStackFiles(t *testing.T) {
	root, stacks := t.TempDir(), t.TempDir()
	keep := filepath.Join(stacks, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(root, stacks, restoreFixture(t)); err == nil {
		t.Fatal("accepted occupied destination")
	}
	data, err := os.ReadFile(keep)
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing data changed: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "harbordesk.db")); !os.IsNotExist(err) {
		t.Fatalf("failed restore published a database: %v", err)
	}
}

func TestArchiveBudgetIncludesMetadata(t *testing.T) {
	var b archiveBudget
	for n := 0; n < 9998; n++ {
		if err := b.add(fmt.Sprintf("data/logs/%d", n), 0, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if b.add("manifest.json", 100, 0600) != nil || b.add(SyshelperBundleEntry, 200, 0600) != nil {
		t.Fatal("limit rejected")
	}
	if b.add("data/tasks/extra", 0, 0600) == nil {
		t.Fatal("accepted 10001 entries")
	}
	b = archiveBudget{}
	if b.add("data/harbordesk.db", uint64(archiveLimit)-300, 0600) != nil || b.add("manifest.json", 100, 0600) != nil || b.add(SyshelperBundleEntry, 200, 0600) != nil {
		t.Fatal("2 GiB boundary rejected")
	}
	if b.add("data/secret.key", 1, 0600) == nil {
		t.Fatal("accepted excess byte")
	}
	for _, name := range []string{"data/logs/../x", "data/logs/bad:name", "unknown"} {
		if (&archiveBudget{}).add(name, 1, 0600) == nil {
			t.Fatal(name)
		}
	}
}
