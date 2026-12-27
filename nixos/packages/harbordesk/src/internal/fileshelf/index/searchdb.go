package index

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// SearchDB holds the disposable FTS5 search index in its own SQLite database
// (cache/search-index.db) so large directory trees never bloat harbordesk.db or
// configuration backups.
type SearchDB struct {
	SQL     *sql.DB
	ReadSQL *sql.DB
	path    string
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

CREATE TRIGGER IF NOT EXISTS file_entries_au AFTER UPDATE ON file_entries BEGIN
	INSERT INTO file_entries_fts(file_entries_fts, rowid, name, rel_path, ext) VALUES('delete', old.id, old.name, old.rel_path, old.ext);
	INSERT INTO file_entries_fts(rowid, name, rel_path, ext) VALUES (new.id, new.name, new.rel_path, new.ext);
END;

CREATE INDEX IF NOT EXISTS idx_file_entries_dir_mtime_id ON file_entries(is_dir DESC, mtime DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_file_entries_mount_kind_dir_mtime_id ON file_entries(mount_id, kind, is_dir DESC, mtime DESC, id DESC);
`
	_, err := s.SQL.Exec(schema)
	return err
}

func (s *SearchDB) Optimize() {
	if s == nil || s.SQL == nil {
		return
	}
	_, _ = s.SQL.Exec(`INSERT INTO file_entries_fts(file_entries_fts) VALUES('optimize')`)
	_, _ = s.SQL.Exec(`PRAGMA incremental_vacuum`)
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
