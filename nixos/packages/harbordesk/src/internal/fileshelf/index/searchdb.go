package index

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	_ "modernc.org/sqlite"
)

const (
	walCheckpointThresholdBytes = 4 << 20 // 4 MiB
	metaKeyClassifierVersion    = "classifier_version"
	currentClassifierVersion    = "2"
)

// SearchDB holds the disposable FTS5 search index in its own SQLite database
// (cache/search-index.db) so large directory trees never bloat harbordesk.db or
// configuration backups.
type SearchDB struct {
	SQL           *sql.DB
	ReadSQL       *sql.DB
	path          string
	optimizeCount atomic.Int64
}

func (s *SearchDB) Reader() *sql.DB {
	if s.ReadSQL != nil {
		return s.ReadSQL
	}
	return s.SQL
}

func isMemorySearchDB(path string) bool {
	trimmed := strings.TrimSpace(path)
	return trimmed == "" || trimmed == ":memory:" || strings.Contains(strings.ToLower(trimmed), "mode=memory")
}

func encodeSearchDBURI(path string) string {
	p := filepath.ToSlash(path)
	return strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(p)
}

func OpenSearchDB(path string) (*SearchDB, error) {
	isMem := isMemorySearchDB(path)
	uriPath := path
	if !isMem {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, err
		}
		uriPath = encodeSearchDBURI(path)
	} else {
		uriPath = ":memory:"
	}

	dsn := fmt.Sprintf("file:%s?_pragma=auto_vacuum(INCREMENTAL)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)", uriPath)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	sdb := &SearchDB{SQL: sqlDB, ReadSQL: sqlDB, path: path}
	if err := sdb.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if !isMem {
		readDSN := fmt.Sprintf("file:%s?mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)", uriPath)
		if readDB, err := sql.Open("sqlite", readDSN); err == nil {
			readDB.SetMaxOpenConns(4)
			readDB.SetMaxIdleConns(2)
			if pingErr := readDB.Ping(); pingErr == nil {
				sdb.ReadSQL = readDB
			} else {
				_ = readDB.Close()
			}
		}
		_ = os.Chmod(path, 0o600)
		_ = os.Chmod(path+"-wal", 0o600)
		_ = os.Chmod(path+"-shm", 0o600)
	}
	return sdb, nil
}

// OpenSearchDBRecover removes and recreates a corrupted disposable search index file.
func OpenSearchDBRecover(path string) (*SearchDB, error) {
	sdb, err := OpenSearchDB(path)
	if err == nil || isMemorySearchDB(path) {
		return sdb, err
	}
	_ = os.Remove(path)
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
	return OpenSearchDB(path)
}

func (s *SearchDB) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS file_entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	mount_id INTEGER NOT NULL,
	rel_path TEXT NOT NULL,
	name TEXT NOT NULL,
	ext TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT 'file',
	size INTEGER NOT NULL DEFAULT 0,
	is_dir INTEGER NOT NULL DEFAULT 0,
	mtime INTEGER NOT NULL DEFAULT 0,
	scan_epoch INTEGER NOT NULL DEFAULT 0,
	UNIQUE(mount_id, rel_path)
);

CREATE VIRTUAL TABLE IF NOT EXISTS file_entries_fts USING fts5(
	name,
	rel_path,
	ext,
	content='file_entries',
	content_rowid='id',
	tokenize='unicode61'
);

CREATE TRIGGER IF NOT EXISTS file_entries_ai AFTER INSERT ON file_entries BEGIN
	INSERT INTO file_entries_fts(rowid, name, rel_path, ext) VALUES (new.id, new.name, new.rel_path, new.ext);
END;

CREATE TRIGGER IF NOT EXISTS file_entries_ad AFTER DELETE ON file_entries BEGIN
	INSERT INTO file_entries_fts(file_entries_fts, rowid, name, rel_path, ext) VALUES('delete', old.id, old.name, old.rel_path, old.ext);
END;

DROP TRIGGER IF EXISTS file_entries_au;
CREATE TRIGGER file_entries_au AFTER UPDATE OF name, rel_path, ext ON file_entries
WHEN old.name != new.name OR old.rel_path != new.rel_path OR old.ext != new.ext
BEGIN
	INSERT INTO file_entries_fts(file_entries_fts, rowid, name, rel_path, ext) VALUES('delete', old.id, old.name, old.rel_path, old.ext);
	INSERT INTO file_entries_fts(rowid, name, rel_path, ext) VALUES (new.id, new.name, new.rel_path, new.ext);
END;

CREATE INDEX IF NOT EXISTS idx_file_entries_dir_mtime_id ON file_entries(is_dir DESC, mtime DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_file_entries_mount_kind_dir_mtime_id ON file_entries(mount_id, kind, is_dir DESC, mtime DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_file_entries_mount_dir_size ON file_entries(mount_id, is_dir, size DESC);
CREATE TABLE IF NOT EXISTS meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`
	if _, err := s.SQL.Exec(schema); err != nil {
		return err
	}
	if !s.hasColumn("file_entries", "scan_epoch") {
		if _, err := s.SQL.Exec(`ALTER TABLE file_entries ADD COLUMN scan_epoch INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return s.migrateClassifierVersion()
}

func (s *SearchDB) migrateClassifierVersion() error {
	var cur string
	err := s.SQL.QueryRow(`SELECT value FROM meta WHERE key = ?`, metaKeyClassifierVersion).Scan(&cur)
	if err == nil && cur == currentClassifierVersion {
		return nil
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	tx, err := s.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		`UPDATE file_entries SET kind = 'document' WHERE is_dir = 0 AND lower(ext) = 'docx' AND kind != 'document'`,
		`UPDATE file_entries SET kind = 'spreadsheet' WHERE is_dir = 0 AND lower(ext) = 'xlsx' AND kind != 'spreadsheet'`,
		`UPDATE file_entries SET kind = 'presentation' WHERE is_dir = 0 AND lower(ext) = 'pptx' AND kind != 'presentation'`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, metaKeyClassifierVersion, currentClassifierVersion); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SearchDB) hasColumn(table, col string) bool {
	rows, err := s.SQL.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err == nil && name == col {
			return true
		}
	}
	return false
}

func (s *SearchDB) OptimizeCount() int64 {
	if s == nil {
		return 0
	}
	return s.optimizeCount.Load()
}

func (s *SearchDB) Optimize() {
	if s == nil || s.SQL == nil {
		return
	}
	s.optimizeCount.Add(1)
	_, _ = s.SQL.Exec(`INSERT INTO file_entries_fts(file_entries_fts) VALUES('optimize')`)
	// Only run incremental_vacuum when the DB was actually created with auto_vacuum=INCREMENTAL (2).
	// Existing DBs with auto_vacuum=0 are left alone to avoid a blocking full VACUUM on startup.
	var mode int
	if err := s.SQL.QueryRow(`PRAGMA auto_vacuum`).Scan(&mode); err == nil && mode == 2 {
		_, _ = s.SQL.Exec(`PRAGMA incremental_vacuum`)
	}
	_, _ = s.SQL.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
}

// MaybeCheckpointWAL runs a non-blocking PASSIVE WAL checkpoint when the WAL file exceeds threshold.
func (s *SearchDB) MaybeCheckpointWAL() {
	if s == nil || s.SQL == nil || isMemorySearchDB(s.path) {
		return
	}
	if st, err := os.Stat(s.path + "-wal"); err == nil && st.Size() >= walCheckpointThresholdBytes {
		_, _ = s.SQL.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
	}
}

func (s *SearchDB) Close() error {
	if s == nil || s.SQL == nil {
		return nil
	}
	var readErr error
	if s.ReadSQL != nil && s.ReadSQL != s.SQL {
		readErr = s.ReadSQL.Close()
	}
	_, _ = s.SQL.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	writeErr := s.SQL.Close()
	if writeErr != nil {
		return writeErr
	}
	return readErr
}
