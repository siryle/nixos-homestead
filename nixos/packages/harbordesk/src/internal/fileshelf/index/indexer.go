package index

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/smbclient"
	"harbordesk/internal/fileshelf/storage"
	"harbordesk/internal/fileshelf/store"
)

type scannedEntry struct {
	rel   string
	name  string
	isDir bool
	size  int64
	mtime int64
}

type Indexer struct {
	db       *store.DB
	searchDB *SearchDB
	storage  *storage.Manager
	scan     chan struct{}
}

func New(db *store.DB, st *storage.Manager) *Indexer {
	sdb, _ := OpenSearchDB(":memory:")
	return NewWithSearchDB(db, sdb, st)
}

func NewWithSearchDB(db *store.DB, searchDB *SearchDB, st *storage.Manager) *Indexer {
	if searchDB == nil {
		searchDB, _ = OpenSearchDB(":memory:")
	}
	return &Indexer{db: db, searchDB: searchDB, storage: st, scan: make(chan struct{}, 1)}
}

func (idx *Indexer) SearchDB() *SearchDB {
	return idx.searchDB
}

func (idx *Indexer) Close() error {
	if idx == nil || idx.searchDB == nil {
		return nil
	}
	return idx.searchDB.Close()
}

func shouldSkipIndexedDir(name string) bool {
	if strings.EqualFold(name, fsops.TrashDirName) || strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "node_modules", "__pycache__":
		return true
	default:
		return false
	}
}

func (idx *Indexer) ReindexAll(ctx context.Context, progress func(done, total int64)) error {
	mounts, err := idx.db.ListMounts()
	if err != nil {
		return err
	}
	activeIDs := make(map[int64]bool, len(mounts))
	var count int64
	var failures []error
	for _, m := range mounts {
		activeIDs[m.ID] = true
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := idx.ReindexMount(ctx, &m, func(n int64) {
			count += n
			if progress != nil {
				progress(count, count+10)
			}
		}); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures = append(failures, fmt.Errorf("%s: %w", m.Name, err))
		}
	}
	idx.pruneOrphanMounts(ctx, activeIDs)
	idx.searchDB.Optimize()
	if progress != nil {
		progress(count, count)
	}
	return errors.Join(failures...)
}

func (idx *Indexer) pruneOrphanMounts(ctx context.Context, activeIDs map[int64]bool) {
	rows, err := idx.searchDB.Reader().QueryContext(ctx, `SELECT DISTINCT mount_id FROM file_entries`)
	if err != nil {
		return
	}
	var stale []int64
	for rows.Next() {
		var id int64
		if scanErr := rows.Scan(&id); scanErr == nil && !activeIDs[id] {
			stale = append(stale, id)
		}
	}
	_ = rows.Close()
	for _, id := range stale {
		idx.DeleteMount(id)
	}
}

func (idx *Indexer) DeleteMount(mountID int64) {
	if idx == nil || idx.searchDB == nil || mountID <= 0 {
		return
	}
	_, _ = idx.searchDB.SQL.Exec(`DELETE FROM file_entries WHERE mount_id = ?`, mountID)
}

// ReindexMount scans the target mount completely OUTSIDE any SQLite connection
// or transaction so slow disk/SMB/115 walks never stall the API (SQLite runs
// with SetMaxOpenConns(1)), then atomically replaces rows in a fast commit.
func (idx *Indexer) ReindexMount(ctx context.Context, m *store.Mount, onBatch func(n int64)) error {
	select {
	case idx.scan <- struct{}{}:
		defer func() { <-idx.scan }()
	case <-ctx.Done():
		return ctx.Err()
	}

	entries, err := idx.scanMount(ctx, m, onBatch)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// Skip cleanly if mount was removed while scanning
	curMount, err := idx.db.GetMountByID(m.ID)
	if err != nil {
		return err
	}
	if curMount == nil {
		idx.DeleteMount(m.ID)
		return nil
	}

	tx, err := idx.searchDB.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Incremental diff sync: load existing metadata, only insert/update changed rows and delete missing ones.
	type existingRow struct {
		id    int64
		name  string
		size  int64
		isDir int
		mtime int64
	}
	existing := make(map[string]existingRow)
	rows, err := tx.QueryContext(ctx, `SELECT id, rel_path, name, size, is_dir, mtime FROM file_entries WHERE mount_id = ?`, m.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var rel string
		var r existingRow
		if scanErr := rows.Scan(&r.id, &rel, &r.name, &r.size, &r.isDir, &r.mtime); scanErr != nil {
			_ = rows.Close()
			return scanErr
		}
		existing[rel] = r
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	insertStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO file_entries(mount_id, rel_path, name, ext, kind, size, is_dir, mtime)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insertStmt.Close()

	updateStmt, err := tx.PrepareContext(ctx, `
		UPDATE file_entries SET name=?, ext=?, kind=?, size=?, is_dir=?, mtime=? WHERE id=?`)
	if err != nil {
		return err
	}
	defer updateStmt.Close()

	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		d := 0
		if e.isDir {
			d = 1
		}
		if prev, ok := existing[e.rel]; ok {
			delete(existing, e.rel)
			if prev.name == e.name && prev.size == e.size && prev.isDir == d && prev.mtime == e.mtime {
				continue
			}
			kind, ext, _, _ := fsops.ClassifyFile(e.name, e.isDir)
			if _, err := updateStmt.ExecContext(ctx, e.name, ext, kind, e.size, d, e.mtime, prev.id); err != nil {
				return err
			}
			continue
		}
		kind, ext, _, _ := fsops.ClassifyFile(e.name, e.isDir)
		if _, err := insertStmt.ExecContext(ctx, m.ID, e.rel, e.name, ext, kind, e.size, d, e.mtime); err != nil {
			return err
		}
	}

	if len(existing) > 0 {
		delStmt, err := tx.PrepareContext(ctx, `DELETE FROM file_entries WHERE id = ?`)
		if err != nil {
			return err
		}
		defer delStmt.Close()
		for _, stale := range existing {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, err := delStmt.ExecContext(ctx, stale.id); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

func (idx *Indexer) scanMount(ctx context.Context, m *store.Mount, onBatch func(n int64)) ([]scannedEntry, error) {
	var entries []scannedEntry
	var batch int64
	collect := func(rel, name string, isDir bool, size, mtime int64) {
		entries = append(entries, scannedEntry{
			rel:   rel,
			name:  name,
			isDir: isDir,
			size:  size,
			mtime: mtime,
		})
		batch++
		if batch%200 == 0 && onBatch != nil {
			onBatch(200)
		}
	}

	switch m.Kind {
	case store.MountKindSMB:
		smbConn, err := smbclient.Dial(ctx, m.ParseSMBConfig())
		if err != nil {
			return nil, err
		}
		defer smbConn.Close()
		err = smbConn.Walk(ctx, "", func(childRel string, info os.FileInfo) error {
			collect(childRel, info.Name(), info.IsDir(), info.Size(), info.ModTime().Unix())
			return nil
		})
		if err != nil {
			return nil, err
		}

	case store.MountKind115:
		if idx.storage == nil || m.Parse115Config().Cookie == "" {
			return nil, errors.New("115 mount is offline or missing credentials")
		}
		cfg := m.Parse115Config()
		type dir struct{ cid, prefix string }
		if cfg.RootCID == "" {
			cfg.RootCID = "0"
		}
		stack := []dir{{cfg.RootCID, ""}}
		seen := make(map[string]bool)
		for len(stack) > 0 {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			d := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[d.cid] {
				continue
			}
			seen[d.cid] = true
			list, err := idx.storage.Pan115.ListCID(ctx, cfg.Cookie, d.cid, false)
			if err != nil {
				return nil, err
			}
			for _, e := range list {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				rel := d.prefix + e.Name
				collect(rel, e.Name, e.IsDir, e.Size, e.ModTime.Unix())
				if e.IsDir {
					stack = append(stack, dir{e.ID, rel + "/"})
				}
			}
		}

	default:
		if _, err := os.Stat(m.Path); err != nil {
			return nil, err
		}
		absRoot, _ := filepath.Abs(m.Path)
		err := filepath.WalkDir(absRoot, func(p string, d os.DirEntry, werr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if werr != nil {
				if p == absRoot {
					return werr
				}
				log.Printf("index: skipping unreadable path %q: %v", p, werr)
				return nil
			}
			if p == absRoot {
				return nil
			}
			name := d.Name()
			if shouldSkipIndexedDir(name) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			rel, rerr := filepath.Rel(absRoot, p)
			if rerr != nil {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil {
				log.Printf("index: skipping unreadable entry %q: %v", p, ierr)
				return nil
			}
			collect(filepath.ToSlash(rel), name, info.IsDir(), info.Size(), info.ModTime().Unix())
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	if onBatch != nil && batch%200 != 0 {
		onBatch(batch % 200)
	}
	return entries, nil
}

func (idx *Indexer) UpsertEntry(mountID int64, relPath string, info os.FileInfo) {
	if info == nil || relPath == "" {
		return
	}
	idx.UpsertMeta(mountID, relPath, info.Name(), info.IsDir(), info.Size(), info.ModTime().Unix())
}

func (idx *Indexer) UpsertMeta(mountID int64, relPath, name string, isDir bool, size, mtime int64) {
	if relPath == "" {
		return
	}
	kind, ext, _, _ := fsops.ClassifyFile(name, isDir)
	d := 0
	if isDir {
		d = 1
	}
	_, _ = idx.searchDB.SQL.Exec(`
		INSERT INTO file_entries(mount_id, rel_path, name, ext, kind, size, is_dir, mtime)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(mount_id, rel_path) DO UPDATE SET
			name=excluded.name, ext=excluded.ext, kind=excluded.kind,
			size=excluded.size, is_dir=excluded.is_dir, mtime=excluded.mtime`,
		mountID, relPath, name, ext, kind, size, d, mtime)
}

// UpsertLocalTree indexes a local file or directory subtree inside a single transaction.
func (idx *Indexer) UpsertLocalTree(ctx context.Context, mountID int64, mountRoot, relPath string) error {
	cleanRel := fsops.NormalizeRel(relPath)
	if cleanRel == "" {
		return nil
	}
	full, norm, err := fsops.SafeJoin(mountRoot, cleanRel)
	if err != nil {
		return err
	}
	absRoot, err := filepath.Abs(mountRoot)
	if err != nil {
		return err
	}
	var entries []scannedEntry
	err = filepath.WalkDir(full, func(p string, d os.DirEntry, werr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if werr != nil {
			if p == full {
				return werr
			}
			log.Printf("index: skipping unreadable path %q: %v", p, werr)
			return nil
		}
		name := d.Name()
		if p != full && shouldSkipIndexedDir(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			log.Printf("index: skipping unreadable entry %q: %v", p, ierr)
			return nil
		}
		rel := norm
		if p != full {
			r, rerr := filepath.Rel(absRoot, p)
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(r)
		}
		entries = append(entries, scannedEntry{
			rel:   rel,
			name:  info.Name(),
			isDir: info.IsDir(),
			size:  info.Size(),
			mtime: info.ModTime().Unix(),
		})
		return nil
	})
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	tx, err := idx.searchDB.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO file_entries(mount_id, rel_path, name, ext, kind, size, is_dir, mtime)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(mount_id, rel_path) DO UPDATE SET
			name=excluded.name, ext=excluded.ext, kind=excluded.kind,
			size=excluded.size, is_dir=excluded.is_dir, mtime=excluded.mtime`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range entries {
		kind, ext, _, _ := fsops.ClassifyFile(e.name, e.isDir)
		d := 0
		if e.isDir {
			d = 1
		}
		if _, err := stmt.ExecContext(ctx, mountID, e.rel, e.name, ext, kind, e.size, d, e.mtime); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (idx *Indexer) DeleteSubtree(mountID int64, relPath string) {
	relPath = fsops.NormalizeRel(relPath)
	if relPath == "" {
		return
	}
	prefix := relPath + "/"
	upper := relPath + "0" // ASCII '0' (48) == '/' (47) + 1
	_, _ = idx.searchDB.SQL.Exec(
		`DELETE FROM file_entries WHERE mount_id = ? AND (rel_path = ? OR (rel_path >= ? AND rel_path < ?))`,
		mountID, relPath, prefix, upper,
	)
}

func (idx *Indexer) Search(ctx context.Context, query, kind string, mountID int64, limit int, visible func(store.IndexedEntry) bool) ([]store.IndexedEntry, error) {
	query = strings.TrimSpace(query)
	if limit <= 0 || limit > 200 {
		limit = 60
	}

	var baseArgs []any
	var baseWhere []string

	if mountID > 0 {
		baseWhere = append(baseWhere, "e.mount_id = ?")
		baseArgs = append(baseArgs, mountID)
	}
	if kind != "" && kind != "all" {
		baseWhere = append(baseWhere, "e.kind = ?")
		baseArgs = append(baseArgs, kind)
	}

	if query != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
		likePattern := "%" + escaped + "%"
		ftsExpr := buildFTSQuery(query)
		if ftsExpr != "" {
			baseWhere = append(baseWhere, "(e.id IN (SELECT rowid FROM file_entries_fts WHERE file_entries_fts MATCH ?) OR e.name LIKE ? ESCAPE '\\' OR e.rel_path LIKE ? ESCAPE '\\')")
			baseArgs = append(baseArgs, ftsExpr, likePattern, likePattern)
		} else {
			baseWhere = append(baseWhere, "(e.name LIKE ? ESCAPE '\\' OR e.rel_path LIKE ? ESCAPE '\\')")
			baseArgs = append(baseArgs, likePattern, likePattern)
		}
	}

	batchSize := limit * 4
	if batchSize < 200 {
		batchSize = 200
	}
	if batchSize > 500 {
		batchSize = 500
	}

	var out []store.IndexedEntry
	hasCursor := false
	var lastIsDir int
	var lastMtime, lastID int64

	for len(out) < limit {
		where := append([]string(nil), baseWhere...)
		args := append([]any(nil), baseArgs...)
		if hasCursor {
			where = append(where, "(e.is_dir < ? OR (e.is_dir = ? AND (e.mtime < ? OR (e.mtime = ? AND e.id < ?))))")
			args = append(args, lastIsDir, lastIsDir, lastMtime, lastMtime, lastID)
		}
		sqlStr := `SELECT e.id, e.mount_id, e.rel_path, e.name, e.ext, e.kind, e.size, e.is_dir, e.mtime FROM file_entries e`
		if len(where) > 0 {
			sqlStr += " WHERE " + strings.Join(where, " AND ")
		}
		sqlStr += " ORDER BY e.is_dir DESC, e.mtime DESC, e.id DESC LIMIT ?"
		args = append(args, batchSize)

		rows, err := idx.searchDB.Reader().QueryContext(ctx, sqlStr, args...)
		if err != nil {
			return nil, err
		}
		fetched := 0
		for rows.Next() {
			var e store.IndexedEntry
			var isDir int
			if err := rows.Scan(&e.ID, &e.MountID, &e.RelPath, &e.Name, &e.Ext, &e.Kind, &e.Size, &isDir, &e.Mtime); err != nil {
				_ = rows.Close()
				return nil, err
			}
			fetched++
			lastIsDir = isDir
			lastMtime = e.Mtime
			lastID = e.ID
			hasCursor = true
			e.IsDir = isDir == 1
			if visible == nil || visible(e) {
				out = append(out, e)
				if len(out) == limit {
					break
				}
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		if fetched < batchSize || len(out) == limit {
			break
		}
	}
	return out, nil
}

func buildFTSQuery(raw string) string {
	tokens := strings.Fields(raw)
	if len(tokens) == 0 {
		return ""
	}
	var parts []string
	for _, t := range tokens {
		clean := strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
				return r
			}
			return -1
		}, t)
		if clean != "" {
			parts = append(parts, `"`+clean+`"*`)
		}
	}
	return strings.Join(parts, " AND ")
}
