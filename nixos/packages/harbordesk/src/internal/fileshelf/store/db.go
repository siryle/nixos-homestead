package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type User struct {
	ID                 int64     `json:"id"`
	Username           string    `json:"username"`
	PasswordHash       string    `json:"-"`
	Role               string    `json:"role"` // "admin" | "user"
	TokenVersion       int64     `json:"-"`
	TOTPEnabled        bool      `json:"totpEnabled"`
	TOTPSecret         string    `json:"-"`
	TOTPRecoveryHashes string    `json:"-"`
	TOTPLastStep       int64     `json:"-"`
	TOTPPendingSecret  string    `json:"-"`
	TOTPPendingExpires int64     `json:"-"`
	CreatedAt          time.Time `json:"createdAt"`
}

// WebDAVAppPassword represents a revocable app-specific password for /dav/*.
type WebDAVAppPassword struct {
	ID         int64     `json:"id"`
	UserID     int64     `json:"userId"`
	Label      string    `json:"label"`
	Hash       string    `json:"-"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt string    `json:"lastUsedAt,omitempty"`
}

const (
	MountKindLocal = "local"
	MountKind115   = "115"
	MountKindSMB   = "smb"
)

type MountConfig115 struct {
	Cookie      string `json:"cookie,omitempty"`
	RootCID     string `json:"rootCid,omitempty"`
	Redirect302 bool   `json:"redirect302"`
	AccountID   string `json:"accountId,omitempty"`
	AccountName string `json:"accountName,omitempty"`
}

type MountConfigSMB struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Share    string `json:"share"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Domain   string `json:"domain,omitempty"`
	BasePath string `json:"basePath,omitempty"`
}

type Mount struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	Kind       string    `json:"kind"` // "local" | "115" | "smb"
	Path       string    `json:"path"`
	ConfigJSON string    `json:"-"`
	ReadOnly   bool      `json:"readOnly"`
	CreatedAt  time.Time `json:"createdAt"`
}

type Permission struct {
	ID      int64  `json:"id"`
	UserID  int64  `json:"userId"`
	MountID int64  `json:"mountId"`
	SubPath string `json:"subPath"` // normalized unix-style relative path, "" for root
	Level   string `json:"level"`   // "none" | "ro" | "rw"
}

type Share struct {
	Paused       bool  `json:"paused"`
	Collect      bool  `json:"collect"`
	Downloads    int64 `json:"downloads"`
	MaxDownloads int64 `json:"maxDownloads"`

	ID            int64      `json:"id"`
	Token         string     `json:"token"`
	UserID        int64      `json:"userId"`
	MountID       int64      `json:"mountId"`
	RelPath       string     `json:"relPath"`
	Name          string     `json:"name"`
	IsDir         bool       `json:"isDir"`
	HasPassword   bool       `json:"hasPassword"`
	PasswordHash  string     `json:"-"`
	AllowDownload bool       `json:"allowDownload"`
	ExpiresAt     *time.Time `json:"expiresAt,omitempty"`
	Views         int64      `json:"views"`
	CreatedAt     time.Time  `json:"createdAt"`
}

type TrashItem struct {
	ID           int64     `json:"id"`
	MountID      int64     `json:"mountId"`
	MountName    string    `json:"mountName,omitempty"`
	OriginalPath string    `json:"originalPath"`
	TrashRelPath string    `json:"trashRelPath"`
	Name         string    `json:"name"`
	IsDir        bool      `json:"isDir"`
	Size         int64     `json:"size"`
	DeletedBy    int64     `json:"deletedBy"`
	DeletedAt    time.Time `json:"deletedAt"`
}

type Favorite struct {
	MountID   int64     `json:"mountId"`
	RelPath   string    `json:"relPath"`
	CreatedAt time.Time `json:"createdAt"`
}

type RecentItem struct {
	MountID    int64     `json:"mountId"`
	RelPath    string    `json:"relPath"`
	AccessedAt time.Time `json:"accessedAt"`
}

type IndexedEntry struct {
	ID      int64  `json:"id"`
	MountID int64  `json:"mountId"`
	RelPath string `json:"relPath"`
	Name    string `json:"name"`
	Ext     string `json:"ext"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	IsDir   bool   `json:"isDir"`
	Mtime   int64  `json:"mtime"`
}

type DB struct {
	SQL       *sql.DB
	ReadSQL   *sql.DB
	keyMu     sync.RWMutex
	configKey []byte
}

func (db *DB) Reader() *sql.DB {
	if db.ReadSQL != nil {
		return db.ReadSQL
	}
	return db.SQL
}

func isMemorySQLite(path string) bool {
	trimmed := strings.TrimSpace(path)
	return trimmed == "" || trimmed == ":memory:" || strings.Contains(strings.ToLower(trimmed), "mode=memory")
}

func encodeSQLiteURIPath(path string) string {
	p := filepath.ToSlash(path)
	return strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(p)
}

func Open(path string) (*DB, error) {
	uriPath := path
	if !isMemorySQLite(path) {
		uriPath = encodeSQLiteURIPath(path)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)", uriPath)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1) // SQLite single-writer best practice with modernc
	sqlDB.SetMaxIdleConns(1)

	db := &DB{SQL: sqlDB, ReadSQL: sqlDB}
	if err := db.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if !isMemorySQLite(path) {
		readDSN := fmt.Sprintf("file:%s?mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)", uriPath)
		if readDB, err := sql.Open("sqlite", readDSN); err == nil {
			readDB.SetMaxOpenConns(4)
			readDB.SetMaxIdleConns(2)
			if pingErr := readDB.Ping(); pingErr == nil {
				db.ReadSQL = readDB
			} else {
				_ = readDB.Close()
			}
		}
	}
	if !isMemorySQLite(path) {
		_ = os.Chmod(path, 0o600)
		_ = os.Chmod(path+"-wal", 0o600)
		_ = os.Chmod(path+"-shm", 0o600)
	}
	return db, nil
}

func (db *DB) Close() error {
	var readErr error
	if db.ReadSQL != nil && db.ReadSQL != db.SQL {
		readErr = db.ReadSQL.Close()
	}
	_, _ = db.SQL.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	writeErr := db.SQL.Close()
	if writeErr != nil {
		return writeErr
	}
	return readErr
}

func (db *DB) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS revoked_sessions (token_hash TEXT PRIMARY KEY, expires_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT 'user',
	token_version INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS mounts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	slug TEXT NOT NULL UNIQUE,
	kind TEXT NOT NULL DEFAULT 'local',
	path TEXT NOT NULL UNIQUE,
	config_json TEXT NOT NULL DEFAULT '{}',
	read_only INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS permissions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	mount_id INTEGER NOT NULL REFERENCES mounts(id) ON DELETE CASCADE,
	sub_path TEXT NOT NULL DEFAULT '',
	level TEXT NOT NULL DEFAULT 'ro',
	UNIQUE(user_id, mount_id, sub_path)
);

CREATE TABLE IF NOT EXISTS shares (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	token TEXT NOT NULL UNIQUE,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	mount_id INTEGER NOT NULL REFERENCES mounts(id) ON DELETE CASCADE,
	rel_path TEXT NOT NULL,
	name TEXT NOT NULL,
	is_dir INTEGER NOT NULL DEFAULT 0,
	password_hash TEXT NOT NULL DEFAULT '',
	allow_download INTEGER NOT NULL DEFAULT 1,
	expires_at DATETIME,
	views INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS share_limits (
 share_id INTEGER PRIMARY KEY REFERENCES shares(id) ON DELETE CASCADE,
 label TEXT NOT NULL, note TEXT NOT NULL, rate INTEGER NOT NULL, budget INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0, review INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS share_policy (
 share_id INTEGER PRIMARY KEY REFERENCES shares(id) ON DELETE CASCADE,
 starts INTEGER NOT NULL, preview TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS share_events (
 id INTEGER PRIMARY KEY, share_id INTEGER NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
 at TEXT DEFAULT CURRENT_TIMESTAMP, ip TEXT, action TEXT
);
CREATE INDEX IF NOT EXISTS share_event_idx ON share_events(share_id,id);
CREATE TABLE IF NOT EXISTS trash_items (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	mount_id INTEGER NOT NULL REFERENCES mounts(id) ON DELETE CASCADE,
	original_path TEXT NOT NULL,
	trash_rel_path TEXT NOT NULL,
	name TEXT NOT NULL,
	is_dir INTEGER NOT NULL DEFAULT 0,
	size INTEGER NOT NULL DEFAULT 0,
	deleted_by INTEGER NOT NULL DEFAULT 0,
	deleted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS favorites (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	mount_id INTEGER NOT NULL REFERENCES mounts(id) ON DELETE CASCADE,
	rel_path TEXT NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY(user_id, mount_id, rel_path)
);

CREATE TABLE IF NOT EXISTS recent_access (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	mount_id INTEGER NOT NULL REFERENCES mounts(id) ON DELETE CASCADE,
	rel_path TEXT NOT NULL,
	accessed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY(user_id, mount_id, rel_path)
);

CREATE INDEX IF NOT EXISTS idx_trash_items_mount_id ON trash_items(mount_id);
CREATE INDEX IF NOT EXISTS idx_shares_user_id ON shares(user_id);
CREATE INDEX IF NOT EXISTS idx_recent_access_user_time ON recent_access(user_id, accessed_at DESC);
`
	if _, err := db.SQL.Exec(schema); err != nil {
		return err
	}
	for _, column := range []string{"paused", "collect", "downloads", "max_downloads", "uploaded_bytes", "expiry_notified"} {
		if _, err := db.SQL.Exec("ALTER TABLE shares ADD COLUMN " + column + " INTEGER NOT NULL DEFAULT 0"); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	// Idempotent column migrations for existing databases
	alterStmts := []string{
		`ALTER TABLE mounts ADD COLUMN kind TEXT NOT NULL DEFAULT 'local'`,
		`ALTER TABLE mounts ADD COLUMN config_json TEXT NOT NULL DEFAULT '{}'`,
		`ALTER TABLE users ADD COLUMN token_version INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN totp_secret TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN totp_recovery_hashes TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE users ADD COLUMN totp_pending_secret TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN totp_pending_expires INTEGER NOT NULL DEFAULT 0`,
	}
	for _, stmt := range alterStmts {
		if _, err := db.SQL.Exec(stmt); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	if _, err := db.SQL.Exec(`CREATE TABLE IF NOT EXISTS webdav_app_passwords (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		label TEXT NOT NULL,
		password_hash TEXT NOT NULL,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		last_used_at TEXT NOT NULL DEFAULT ''
	)`); err != nil {
		return err
	}
	if _, err := db.SQL.Exec(`CREATE INDEX IF NOT EXISTS idx_webdav_app_pw_user ON webdav_app_passwords(user_id)`); err != nil {
		return err
	}

	// Drop legacy search index tables moved to disposable cache/search-index.db.
	var legacyExists int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type IN ('table','trigger') AND name IN ('file_entries','file_entries_fts','file_entries_ai','file_entries_ad','file_entries_au')`).Scan(&legacyExists); err == nil && legacyExists > 0 {
		for _, stmt := range []string{
			`DROP TRIGGER IF EXISTS file_entries_ai`,
			`DROP TRIGGER IF EXISTS file_entries_ad`,
			`DROP TRIGGER IF EXISTS file_entries_au`,
			`DROP TABLE IF EXISTS file_entries_fts`,
			`DROP TABLE IF EXISTS file_entries`,
		} {
			if _, err := db.SQL.Exec(stmt); err != nil {
				return err
			}
		}
		_, _ = db.SQL.Exec(`VACUUM`)
	}
	return nil
}

// ---------- Users ----------

func (db *DB) CountUsers() (int, error) {
	var c int
	err := db.Reader().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&c)
	return c, err
}

func (db *DB) CreateUser(username, passwordHash, role string) (*User, error) {
	res, err := db.SQL.Exec(`INSERT INTO users(username, password_hash, role) VALUES(?, ?, ?)`, username, passwordHash, role)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return db.GetUserByID(id)
}

func (db *DB) GetUserByUsername(username string) (*User, error) {
	u := &User{}
	var totpInt int
	err := db.Reader().QueryRow(`SELECT id, username, password_hash, role, token_version, totp_enabled, totp_secret, totp_recovery_hashes, totp_last_step, totp_pending_secret, totp_pending_expires, created_at FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.TokenVersion, &totpInt, &u.TOTPSecret, &u.TOTPRecoveryHashes, &u.TOTPLastStep, &u.TOTPPendingSecret, &u.TOTPPendingExpires, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	u.TOTPEnabled = totpInt != 0
	return u, err
}

func (db *DB) GetUserByID(id int64) (*User, error) {
	u := &User{}
	var totpInt int
	err := db.Reader().QueryRow(`SELECT id, username, password_hash, role, token_version, totp_enabled, totp_secret, totp_recovery_hashes, totp_last_step, totp_pending_secret, totp_pending_expires, created_at FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.TokenVersion, &totpInt, &u.TOTPSecret, &u.TOTPRecoveryHashes, &u.TOTPLastStep, &u.TOTPPendingSecret, &u.TOTPPendingExpires, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	u.TOTPEnabled = totpInt != 0
	return u, err
}

func (db *DB) SetUserTOTPPending(id int64, secretEnc string, expiresUnix int64) error {
	_, err := db.SQL.Exec(`UPDATE users SET totp_pending_secret = ?, totp_pending_expires = ? WHERE id = ?`, secretEnc, expiresUnix, id)
	return err
}

func (db *DB) SetUserTOTP(id int64, enabled bool, secretEnc, recoveryHashesJSON string) error {
	return db.SetUserTOTPWithStep(id, enabled, secretEnc, recoveryHashesJSON, 0)
}

func (db *DB) SetUserTOTPWithStep(id int64, enabled bool, secretEnc, recoveryHashesJSON string, initialLastStep int64) error {
	flag := 0
	if enabled {
		flag = 1
	}
	_, err := db.SQL.Exec(`UPDATE users SET totp_enabled = ?, totp_secret = ?, totp_recovery_hashes = ?, totp_last_step = ?, totp_pending_secret = '', totp_pending_expires = 0, token_version = token_version + 1 WHERE id = ?`, flag, secretEnc, recoveryHashesJSON, initialLastStep, id)
	return err
}

func (db *DB) ConsumeUserTOTPStep(id, step int64) (bool, error) {
	res, err := db.SQL.Exec(`UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, id, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (db *DB) ConsumeUserTOTPRecovery(id int64, oldJSON, newJSON string) (bool, error) {
	res, err := db.SQL.Exec(`UPDATE users SET totp_recovery_hashes = ? WHERE id = ? AND totp_recovery_hashes = ?`, newJSON, id, oldJSON)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (db *DB) UpdateUserTOTPRecovery(id int64, recoveryHashesJSON string) error {
	_, err := db.SQL.Exec(`UPDATE users SET totp_recovery_hashes = ? WHERE id = ?`, recoveryHashesJSON, id)
	return err
}

var ErrWebDAVAppPasswordLimit = errors.New("WebDAV 应用密码数量已达上限（16 个）")

func (db *DB) CreateWebDAVAppPasswordLimited(userID int64, label, hash string, maxCount int) (*WebDAVAppPassword, error) {
	tx, err := db.SQL.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM webdav_app_passwords WHERE user_id = ?`, userID).Scan(&count); err != nil {
		return nil, err
	}
	if count >= maxCount {
		return nil, ErrWebDAVAppPasswordLimit
	}
	res, err := tx.Exec(`INSERT INTO webdav_app_passwords(user_id, label, password_hash) VALUES(?, ?, ?)`, userID, label, hash)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &WebDAVAppPassword{ID: id, UserID: userID, Label: label, CreatedAt: time.Now().UTC()}, nil
}

func (db *DB) CreateWebDAVAppPassword(userID int64, label, hash string) (*WebDAVAppPassword, error) {
	return db.CreateWebDAVAppPasswordLimited(userID, label, hash, 1000)
}

func (db *DB) DeleteAllWebDAVAppPasswords(userID int64) error {
	_, err := db.SQL.Exec(`DELETE FROM webdav_app_passwords WHERE user_id = ?`, userID)
	return err
}

func (db *DB) ListWebDAVAppPasswords(userID int64) ([]WebDAVAppPassword, error) {
	rows, err := db.Reader().Query(`SELECT id, user_id, label, created_at, last_used_at FROM webdav_app_passwords WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WebDAVAppPassword, 0)
	for rows.Next() {
		var p WebDAVAppPassword
		if err := rows.Scan(&p.ID, &p.UserID, &p.Label, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (db *DB) DeleteWebDAVAppPassword(userID, id int64) (bool, error) {
	res, err := db.SQL.Exec(`DELETE FROM webdav_app_passwords WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (db *DB) ListWebDAVAppPasswordHashes(userID int64) ([]struct {
	ID   int64
	Hash string
}, error) {
	rows, err := db.Reader().Query(`SELECT id, password_hash FROM webdav_app_passwords WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []struct {
		ID   int64
		Hash string
	}
	for rows.Next() {
		var row struct {
			ID   int64
			Hash string
		}
		if err := rows.Scan(&row.ID, &row.Hash); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (db *DB) TouchWebDAVAppPassword(id int64) {
	_, _ = db.SQL.Exec(`UPDATE webdav_app_passwords SET last_used_at = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339), id)
}

func (db *DB) ListUsers() ([]User, error) {
	rows, err := db.Reader().Query(`SELECT id, username, role, totp_enabled, created_at FROM users ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []User
	for rows.Next() {
		var u User
		var totpInt int
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &totpInt, &u.CreatedAt); err != nil {
			return nil, err
		}
		u.TOTPEnabled = totpInt != 0
		list = append(list, u)
	}
	return list, rows.Err()
}

func (db *DB) UpdateUserPassword(id int64, passwordHash string) error {
	tx, err := db.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE users SET password_hash = ?, token_version = token_version + 1 WHERE id = ?`, passwordHash, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	// Revoke WebDAV app passwords when the account password is changed or reset.
	if _, err := tx.Exec(`DELETE FROM webdav_app_passwords WHERE user_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) DeleteUser(id int64) error {
	_, err := db.SQL.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

// ---------- Mounts ----------

func (db *DB) CreateMount(name, slug, path string, readOnly bool) (*Mount, error) {
	return db.CreateMountWithKind(name, slug, MountKindLocal, path, "{}", readOnly)
}

// CreateAutoMount retries only collisions on generated aliases. The database
// unique constraint also protects concurrent mount requests.
func (db *DB) CreateAutoMount(name, base, kind, path, configJSON string, readOnly bool) (*Mount, error) {
	for n := 1; ; n++ {
		slug := base
		if n > 1 {
			slug = fmt.Sprintf("%s-%d", base, n)
		}
		candidate := path
		if kind == MountKind115 {
			candidate = strings.Replace(path, "115://"+base+"/", "115://"+slug+"/", 1)
		}
		m, err := db.CreateMountWithKind(name, slug, kind, candidate, configJSON, readOnly)
		if err == nil {
			return m, nil
		}
		if existing, e := db.GetMountBySlug(slug); e != nil || existing == nil {
			return nil, err
		}
	}
}

func (db *DB) CreateMountWithKind(name, slug, kind, path, configJSON string, readOnly bool) (*Mount, error) {
	if kind == "" {
		kind = MountKindLocal
	}
	if configJSON == "" {
		configJSON = "{}"
	}
	var err error
	configJSON, err = protectWithKey(configJSON, db.effectiveConfigKey())
	if err != nil {
		return nil, err
	}
	ro := 0
	if readOnly {
		ro = 1
	}
	res, err := db.SQL.Exec(`INSERT INTO mounts(name, slug, kind, path, config_json, read_only) VALUES(?, ?, ?, ?, ?, ?)`,
		name, slug, kind, path, configJSON, ro)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return db.GetMountByID(id)
}

func (db *DB) UpdateMountWithKind(id int64, name, slug, kind, path, configJSON string, readOnly bool) (*Mount, error) {
	if kind == "" {
		kind = MountKindLocal
	}
	if configJSON == "" {
		configJSON = "{}"
	}
	var err error
	configJSON, err = protectWithKey(configJSON, db.effectiveConfigKey())
	if err != nil {
		return nil, err
	}
	ro := 0
	if readOnly {
		ro = 1
	}
	_, err = db.SQL.Exec(`UPDATE mounts SET name = ?, slug = ?, kind = ?, path = ?, config_json = ?, read_only = ? WHERE id = ?`,
		name, slug, kind, path, configJSON, ro, id)
	if err != nil {
		return nil, err
	}
	return db.GetMountByID(id)
}

func (db *DB) DeleteMount(id int64) error {
	_, err := db.SQL.Exec(`DELETE FROM mounts WHERE id = ?`, id)
	return err
}

// Media roots are kept as inaccessible, empty directories when unplugged.
// Do not return a stale file/share handle to the underlying system disk.
func (m Mount) mediaOnline() bool {
	if !strings.HasPrefix(m.Slug, "media-") || !strings.HasPrefix(m.Path, "/mnt/hd-") && !strings.HasPrefix(m.Path, "/srv/pools/hd-") {
		return true
	}
	return MediaMounted(m.Path)
}

func MediaMounted(path string) bool {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) > 5 && f[4] == path {
			return true
		}
	}
	return false
}

func (db *DB) GetMountByID(id int64) (*Mount, error) {
	m := &Mount{}
	var ro int
	err := db.Reader().QueryRow(`SELECT id, name, slug, kind, path, config_json, read_only, created_at FROM mounts WHERE id = ?`, id).
		Scan(&m.ID, &m.Name, &m.Slug, &m.Kind, &m.Path, &m.ConfigJSON, &ro, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !m.mediaOnline() {
		return nil, nil
	}
	m.ReadOnly = ro == 1
	m.ConfigJSON, err = unprotectWithKey(m.ConfigJSON, db.effectiveConfigKey())
	if err != nil {
		return nil, err
	}
	return m, nil
}

func (db *DB) GetMountBySlug(slug string) (*Mount, error) {
	m := &Mount{}
	var ro int
	err := db.Reader().QueryRow(`SELECT id, name, slug, kind, path, config_json, read_only, created_at FROM mounts WHERE slug = ?`, slug).
		Scan(&m.ID, &m.Name, &m.Slug, &m.Kind, &m.Path, &m.ConfigJSON, &ro, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !m.mediaOnline() {
		return nil, nil
	}
	m.ReadOnly = ro == 1
	m.ConfigJSON, err = unprotectWithKey(m.ConfigJSON, db.effectiveConfigKey())
	if err != nil {
		return nil, err
	}
	return m, nil
}

func (db *DB) ListMounts() ([]Mount, error) {
	rows, err := db.Reader().Query(`SELECT id, name, slug, kind, path, config_json, read_only, created_at FROM mounts ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	key := db.effectiveConfigKey()
	var list []Mount
	for rows.Next() {
		var m Mount
		var ro int
		if err := rows.Scan(&m.ID, &m.Name, &m.Slug, &m.Kind, &m.Path, &m.ConfigJSON, &ro, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.ReadOnly = ro == 1
		m.ConfigJSON, err = unprotectWithKey(m.ConfigJSON, key)
		if err != nil {
			return nil, err
		}
		if m.mediaOnline() {
			list = append(list, m)
		}
	}
	return list, rows.Err()
}

// ---------- Permissions ----------

func (db *DB) SetPermission(userID, mountID int64, subPath, level string) error {
	_, err := db.SQL.Exec(`
		INSERT INTO permissions(user_id, mount_id, sub_path, level) VALUES(?, ?, ?, ?)
		ON CONFLICT(user_id, mount_id, sub_path) DO UPDATE SET level = excluded.level`,
		userID, mountID, subPath, level)
	return err
}

func (db *DB) DeletePermission(id int64) error {
	_, err := db.SQL.Exec(`DELETE FROM permissions WHERE id = ?`, id)
	return err
}

func (db *DB) ListPermissionsByUser(userID int64) ([]Permission, error) {
	rows, err := db.Reader().Query(`SELECT id, user_id, mount_id, sub_path, level FROM permissions WHERE user_id = ? ORDER BY mount_id, LENGTH(sub_path) DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Permission
	for rows.Next() {
		var p Permission
		if err := rows.Scan(&p.ID, &p.UserID, &p.MountID, &p.SubPath, &p.Level); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (db *DB) ListAllPermissions() ([]Permission, error) {
	rows, err := db.Reader().Query(`SELECT id, user_id, mount_id, sub_path, level FROM permissions ORDER BY user_id, mount_id, sub_path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Permission
	for rows.Next() {
		var p Permission
		if err := rows.Scan(&p.ID, &p.UserID, &p.MountID, &p.SubPath, &p.Level); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// ---------- Shares ----------

func (db *DB) CreateShare(s *Share) (*Share, error) {
	isDir, allowDl := 0, 0
	if s.IsDir {
		isDir = 1
	}
	if s.AllowDownload {
		allowDl = 1
	}
	res, err := db.SQL.Exec(`
		INSERT INTO shares(token, user_id, mount_id, rel_path, name, is_dir, password_hash, allow_download, expires_at, collect,max_downloads)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?,?,?)`,
		s.Token, s.UserID, s.MountID, s.RelPath, s.Name, isDir, s.PasswordHash, allowDl, s.ExpiresAt, s.Collect, s.MaxDownloads)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return db.GetShareByID(id)
}

func (db *DB) GetShareByID(id int64) (*Share, error) {
	return db.scanShare(db.Reader().QueryRow(`SELECT id, token, user_id, mount_id, rel_path, name, is_dir, password_hash, allow_download, expires_at, views, created_at,paused,collect,downloads,max_downloads FROM shares WHERE id = ?`, id))
}

func (db *DB) GetShareByToken(token string) (*Share, error) {
	return db.scanShare(db.Reader().QueryRow(`SELECT id, token, user_id, mount_id, rel_path, name, is_dir, password_hash, allow_download, expires_at, views, created_at,paused,collect,downloads,max_downloads FROM shares WHERE token = ?`, token))
}

func (db *DB) scanShare(row *sql.Row) (*Share, error) {
	var s Share
	var isDir, allowDl int
	var exp sql.NullTime
	err := row.Scan(&s.ID, &s.Token, &s.UserID, &s.MountID, &s.RelPath, &s.Name, &isDir, &s.PasswordHash, &allowDl, &exp, &s.Views, &s.CreatedAt, &s.Paused, &s.Collect, &s.Downloads, &s.MaxDownloads)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.IsDir = isDir == 1
	s.AllowDownload = allowDl == 1
	s.HasPassword = s.PasswordHash != ""
	if exp.Valid {
		t := exp.Time
		s.ExpiresAt = &t
	}
	return &s, nil
}

func (db *DB) ListShares(userID int64, isAdmin bool) ([]Share, error) {
	var rows *sql.Rows
	var err error
	if isAdmin {
		rows, err = db.Reader().Query(`SELECT id, token, user_id, mount_id, rel_path, name, is_dir, password_hash, allow_download, expires_at, views, created_at,paused,collect,downloads,max_downloads FROM shares ORDER BY created_at DESC`)
	} else {
		rows, err = db.Reader().Query(`SELECT id, token, user_id, mount_id, rel_path, name, is_dir, password_hash, allow_download, expires_at, views, created_at,paused,collect,downloads,max_downloads FROM shares WHERE user_id = ? ORDER BY created_at DESC`, userID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Share
	for rows.Next() {
		var s Share
		var isDir, allowDl int
		var exp sql.NullTime
		if err := rows.Scan(&s.ID, &s.Token, &s.UserID, &s.MountID, &s.RelPath, &s.Name, &isDir, &s.PasswordHash, &allowDl, &exp, &s.Views, &s.CreatedAt, &s.Paused, &s.Collect, &s.Downloads, &s.MaxDownloads); err != nil {
			return nil, err
		}
		s.IsDir = isDir == 1
		s.AllowDownload = allowDl == 1
		s.HasPassword = s.PasswordHash != ""
		if exp.Valid {
			t := exp.Time
			s.ExpiresAt = &t
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

func (db *DB) IncrementShareViews(id int64) {
	_, _ = db.SQL.Exec(`UPDATE shares SET views = views + 1 WHERE id = ?`, id)
}

func (db *DB) DeleteShare(id int64) error {
	_, err := db.SQL.Exec(`DELETE FROM shares WHERE id = ?`, id)
	return err
}

// ---------- Trash ----------

func (db *DB) AddTrashItem(item *TrashItem) (*TrashItem, error) {
	isDir := 0
	if item.IsDir {
		isDir = 1
	}
	res, err := db.SQL.Exec(`
		INSERT INTO trash_items(mount_id, original_path, trash_rel_path, name, is_dir, size, deleted_by)
		VALUES(?, ?, ?, ?, ?, ?, ?)`,
		item.MountID, item.OriginalPath, item.TrashRelPath, item.Name, isDir, item.Size, item.DeletedBy)
	if err != nil {
		return nil, err
	}
	item.ID, _ = res.LastInsertId()
	return item, nil
}

func (db *DB) GetTrashItem(id int64) (*TrashItem, error) {
	var t TrashItem
	var isDir int
	err := db.Reader().QueryRow(`
		SELECT t.id, t.mount_id, m.name, t.original_path, t.trash_rel_path, t.name, t.is_dir, t.size, t.deleted_by, t.deleted_at
		FROM trash_items t JOIN mounts m ON m.id = t.mount_id WHERE t.id = ?`, id).
		Scan(&t.ID, &t.MountID, &t.MountName, &t.OriginalPath, &t.TrashRelPath, &t.Name, &isDir, &t.Size, &t.DeletedBy, &t.DeletedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	t.IsDir = isDir == 1
	return &t, err
}

func (db *DB) ListTrashItems() ([]TrashItem, error) {
	rows, err := db.Reader().Query(`
		SELECT t.id, t.mount_id, m.name, t.original_path, t.trash_rel_path, t.name, t.is_dir, t.size, t.deleted_by, t.deleted_at
		FROM trash_items t JOIN mounts m ON m.id = t.mount_id ORDER BY t.deleted_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []TrashItem
	for rows.Next() {
		var t TrashItem
		var isDir int
		if err := rows.Scan(&t.ID, &t.MountID, &t.MountName, &t.OriginalPath, &t.TrashRelPath, &t.Name, &isDir, &t.Size, &t.DeletedBy, &t.DeletedAt); err != nil {
			return nil, err
		}
		t.IsDir = isDir == 1
		list = append(list, t)
	}
	return list, rows.Err()
}

func (db *DB) DeleteTrashRecord(id int64) error {
	_, err := db.SQL.Exec(`DELETE FROM trash_items WHERE id = ?`, id)
	return err
}

// ---------- Favorites & Recent ----------

const maxRecentPerUser = 100

func (db *DB) ToggleFavorite(userID, mountID int64, relPath string) (bool, error) {
	tx, err := db.SQL.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM favorites WHERE user_id=? AND mount_id=? AND rel_path=?`, userID, mountID, relPath).Scan(&exists); err != nil {
		return false, err
	}
	var starred bool
	if exists > 0 {
		_, err = tx.Exec(`DELETE FROM favorites WHERE user_id=? AND mount_id=? AND rel_path=?`, userID, mountID, relPath)
		starred = false
	} else {
		_, err = tx.Exec(`INSERT INTO favorites(user_id, mount_id, rel_path) VALUES(?, ?, ?)`, userID, mountID, relPath)
		starred = true
	}
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return starred, nil
}

func (db *DB) ListFavorites(userID int64) ([]Favorite, error) {
	rows, err := db.Reader().Query(`SELECT mount_id, rel_path, created_at FROM favorites WHERE user_id=? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Favorite
	for rows.Next() {
		var f Favorite
		if err := rows.Scan(&f.MountID, &f.RelPath, &f.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

func (db *DB) ListFavoritesByMount(userID, mountID int64) ([]Favorite, error) {
	rows, err := db.Reader().Query(`SELECT mount_id, rel_path, created_at FROM favorites WHERE user_id=? AND mount_id=? ORDER BY created_at DESC`, userID, mountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Favorite
	for rows.Next() {
		var f Favorite
		if err := rows.Scan(&f.MountID, &f.RelPath, &f.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, rows.Err()
}

func (db *DB) RecordRecent(userID, mountID int64, relPath string) {
	_, err := db.SQL.Exec(`
		INSERT INTO recent_access(user_id, mount_id, rel_path, accessed_at) VALUES(?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id, mount_id, rel_path) DO UPDATE SET accessed_at = CURRENT_TIMESTAMP`,
		userID, mountID, relPath)
	if err == nil {
		_, _ = db.SQL.Exec(`
			DELETE FROM recent_access WHERE user_id = ? AND rowid NOT IN (
				SELECT rowid FROM recent_access WHERE user_id = ? ORDER BY accessed_at DESC, rowid DESC LIMIT ?
			)`, userID, userID, maxRecentPerUser)
	}
}

func (db *DB) ListRecent(userID int64, limit int) ([]RecentItem, error) {
	if limit <= 0 {
		limit = 40
	}
	rows, err := db.Reader().Query(`SELECT mount_id, rel_path, accessed_at FROM recent_access WHERE user_id=? ORDER BY accessed_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []RecentItem
	for rows.Next() {
		var r RecentItem
		if err := rows.Scan(&r.MountID, &r.RelPath, &r.AccessedAt); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}
