// Package workspace owns HarborDesk's shared persistence. Engines receive a
// document in the same SQLite database that owns users, mounts and permissions.
package workspace

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
)

type Document struct {
	db         *sql.DB
	key        string
	legacy     string
	mu         sync.Mutex
	imported   bool
	legacyData []byte
}

func NewDocument(db *sql.DB, key, legacy string) (*Document, error) {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS workspace_documents (
		name TEXT PRIMARY KEY, content BLOB NOT NULL, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`)
	if err != nil {
		return nil, err
	}
	return &Document{db: db, key: key, legacy: legacy}, nil
}

func (d *Document) Load() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var data []byte
	err := d.db.QueryRow(`SELECT content FROM workspace_documents WHERE name = ?`, d.key).Scan(&data)
	if !errors.Is(err, sql.ErrNoRows) {
		return data, err
	}
	if d.legacy == "" {
		return nil, os.ErrNotExist
	}
	data, err = os.ReadFile(d.legacy)
	d.imported = err == nil
	if d.imported {
		d.legacyData = append([]byte(nil), data...)
	}
	return data, err
}

func (d *Document) Save(data []byte) error {
	if !json.Valid(data) || len(data) > 32<<20 {
		return errors.New("工作台配置必须为有效 JSON，且不能超过 32 MiB")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec(`INSERT INTO workspace_documents(name, content) VALUES (?, ?)
		ON CONFLICT(name) DO UPDATE SET content = excluded.content, updated_at = CURRENT_TIMESTAMP`, d.key, data)
	if err != nil {
		return err
	}
	if d.imported {
		// Preserve the legacy filename unchanged as a rollback snapshot: an old
		// binary must still find it if installation rolls back after migration.
		// Runtime reads and writes use the committed shared database exclusively.
		file, backupErr := os.OpenFile(d.legacy+".migrated", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if backupErr == nil {
			_, backupErr = file.Write(d.legacyData)
			if backupErr == nil {
				backupErr = file.Sync()
			}
			if closeErr := file.Close(); backupErr == nil {
				backupErr = closeErr
			}
		}
		if backupErr != nil && !errors.Is(backupErr, os.ErrExist) {
			log.Printf("[workspace] 已迁移 %s；旧配置保留在原路径，附加迁移快照失败：%v", d.key, backupErr)
		}
		d.imported = false
		d.legacyData = nil
	}
	return nil
}

// MigrateDatabase imports the legacy account/files database with SQLite's own
// consistent snapshot mechanism, including committed WAL contents. The legacy
// database is retained for operator rollback; it is no longer opened at runtime.
func MigrateDatabase(target, legacy string) error {
	if _, err := os.Stat(target); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(legacy); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".database-migration-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	if err := file.Close(); err != nil {
		os.Remove(temp)
		return err
	}
	defer os.Remove(temp)
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(legacy)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("VACUUM INTO ?", temp); err != nil {
		return fmt.Errorf("迁移工作台数据库：%w", err)
	}
	if err := os.Chmod(temp, 0600); err != nil {
		return err
	}
	return os.Rename(temp, target)
}
