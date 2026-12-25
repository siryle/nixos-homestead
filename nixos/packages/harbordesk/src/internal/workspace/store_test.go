package workspace

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMigrationIncludesCommittedWALAndRetainsLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	legacyPath, target := filepath.Join(dir, "fileshelf.db"), filepath.Join(dir, "harbordesk.db")
	legacy, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if _, err := legacy.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; CREATE TABLE users(id INTEGER PRIMARY KEY, name TEXT); INSERT INTO users(name) VALUES ('existing')`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacyPath + "-wal"); err != nil {
		t.Fatalf("test must have an active WAL: %v", err)
	}
	if err := MigrateDatabase(target, legacyPath); err != nil {
		t.Fatal(err)
	}
	shared, err := sql.Open("sqlite", target)
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Close()
	var name string
	if err := shared.QueryRow(`SELECT name FROM users WHERE id=1`).Scan(&name); err != nil || name != "existing" {
		t.Fatalf("WAL content was lost: %q %v", name, err)
	}
	if _, err := legacy.Exec(`INSERT INTO users(name) VALUES ('late legacy value')`); err != nil {
		t.Fatal(err)
	}
	if err := MigrateDatabase(target, legacyPath); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := shared.QueryRow(`SELECT count(*) FROM users`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("existing workspace replaced by stale legacy database: %d %v", count, err)
	}
}

func TestDocumentMigrationPreservesRollbackSnapshotsAndUsesSharedStore(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "harbordesk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := filepath.Join(dir, "config.json")
	if err := os.WriteFile(legacy, []byte(`{"old":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := NewDocument(db, "gateway", legacy)
	if err != nil {
		t.Fatal(err)
	}
	data, err := doc.Load()
	if err != nil || string(data) != `{"old":true}` {
		t.Fatalf("legacy load: %s, %v", data, err)
	}
	if err := doc.Save([]byte(`invalid JSON`)); err == nil {
		t.Fatal("invalid document accepted")
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatal("invalid save retired legacy config")
	}
	if err := doc.Save([]byte(`{"shared":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy + ".migrated"); err != nil {
		t.Fatal("committed migration backup missing")
	}
	if data, err := os.ReadFile(legacy); err != nil || string(data) != `{"old":true}` {
		t.Fatalf("rollback snapshot replaced: %s, %v", data, err)
	}
	if err := os.WriteFile(legacy, []byte(`{"old":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	data, err = doc.Load()
	if err != nil || string(data) != `{"shared":true}` {
		t.Fatalf("stale legacy overrides shared source: %s, %v", data, err)
	}
}

func TestSharedWorkspaceLockPreventsConcurrentInitialization(t *testing.T) {
	root := t.TempDir()
	first, err := AcquireLock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if second, err := AcquireLock(root); err == nil {
		second.Close()
		t.Fatal("concurrent workbench initialization allowed")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := AcquireLock(root)
	if err != nil {
		t.Fatalf("lock remained held after shutdown: %v", err)
	}
	reopened.Close()
}
