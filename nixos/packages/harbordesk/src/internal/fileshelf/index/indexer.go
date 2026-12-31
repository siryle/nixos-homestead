package index

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/smbclient"
	"harbordesk/internal/fileshelf/storage"
	"harbordesk/internal/fileshelf/store"
)

const (
	reindexBatchSize        = 500
	optimizeChangeThreshold = 100
)

type scannedEntry struct {
	rel   string
	name  string
	isDir bool
	size  int64
	mtime int64
}

type Indexer struct {
	db        *store.DB
	searchDB  *SearchDB
	storage   *storage.Manager
	scan      chan struct{}
	skipMu    sync.RWMutex
	skipPaths []string
	epochSeq  atomic.Int64
}

func New(db *store.DB, st *storage.Manager) *Indexer {
	sdb, _ := OpenSearchDB(":memory:")
	return NewWithSearchDB(db, sdb, st)
}

func NewWithSearchDB(db *store.DB, searchDB *SearchDB, st *storage.Manager) *Indexer {
	if searchDB == nil {
		searchDB, _ = OpenSearchDB(":memory:")
	}
	idx := &Indexer{db: db, searchDB: searchDB, storage: st, scan: make(chan struct{}, 1)}
	idx.epochSeq.Store(time.Now().UnixNano())
	return idx
}

func (idx *Indexer) nextEpoch() int64 {
	for {
		cur := idx.epochSeq.Load()
		now := time.Now().UnixNano()
		next := cur + 1
		if now > next {
			next = now
		}
		if idx.epochSeq.CompareAndSwap(cur, next) {
			return next
		}
	}
}

// SetSkipPaths registers absolute directory paths (e.g. HarborDesk DataDir)
// that must never be crawled into the search index.
func (idx *Indexer) SetSkipPaths(paths ...string) {
	var clean []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			clean = append(clean, filepath.Clean(abs))
		} else {
			clean = append(clean, filepath.Clean(p))
		}
	}
	idx.skipMu.Lock()
	idx.skipPaths = clean
	idx.skipMu.Unlock()
}

func (idx *Indexer) isSkippedPath(absPath string) bool {
	if absPath == "" {
		return false
	}
	cleaned := filepath.Clean(absPath)
	idx.skipMu.RLock()
	defer idx.skipMu.RUnlock()
	for _, sp := range idx.skipPaths {
		if cleaned == sp || strings.HasPrefix(cleaned, sp+string(os.PathSeparator)) {
			return true
		}
	}
	return false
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

func (idx *Indexer) SkipLocal(path string) bool {
	return idx.isSkippedPath(path) || shouldSkipIndexedDir(filepath.Base(path))
}
func shouldSkipIndexedDir(name string) bool {
	if strings.EqualFold(name, fsops.TrashDirName) || strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "node_modules", "__pycache__", "appdata", "system", "cache", "backups", "lost+found", "@eadir", "$recycle.bin", "syshelper":
		return true
	default:
		return false
	}
}

func (idx *Indexer) ReindexAll(ctx context.Context, progress func(done, total int64)) error {
	return idx.ReindexActive(ctx, progress, nil)
}
func (idx *Indexer) ReindexActive(ctx context.Context, progress func(done, total int64), sleeping []string) error {
	mounts, err := idx.db.ListMounts()
	if err != nil {
		return err
	}
	activeIDs := make(map[int64]bool, len(mounts))
	var count int64
	var totalChanged int64
	var failures []error
	for _, m := range mounts {
		activeIDs[m.ID] = true
		skip := false
		for _, p := range sleeping {
			if m.Path == p || strings.HasPrefix(m.Path, p+"/") {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		changed, err := idx.reindexMountCount(ctx, &m, func(n int64) {
			count += n
			if progress != nil {
				progress(count, count+10)
			}
		})
		totalChanged += changed
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures = append(failures, fmt.Errorf("%s: %w", m.Name, err))
		}
	}
	totalChanged += idx.pruneOrphanMounts(ctx, activeIDs)
	if totalChanged >= optimizeChangeThreshold {
		idx.searchDB.Optimize()
	} else {
		idx.searchDB.MaybeCheckpointWAL()
	}
	if progress != nil {
		progress(count, count)
	}
	return errors.Join(failures...)
}

func (idx *Indexer) pruneOrphanMounts(ctx context.Context, activeIDs map[int64]bool) int64 {
	rows, err := idx.searchDB.Reader().QueryContext(ctx, `SELECT DISTINCT mount_id FROM file_entries`)
	if err != nil {
		return 0
	}
	var stale []int64
	for rows.Next() {
		var id int64
		if scanErr := rows.Scan(&id); scanErr == nil && !activeIDs[id] {
			stale = append(stale, id)
		}
	}
	_ = rows.Close()
	var removed int64
	for _, id := range stale {
		if res, err := idx.searchDB.SQL.Exec(`DELETE FROM file_entries WHERE mount_id = ?`, id); err == nil {
			if n, err := res.RowsAffected(); err == nil {
				removed += n
			}
		}
	}
	return removed
}

func (idx *Indexer) DeleteMount(mountID int64) {
	if idx == nil || idx.searchDB == nil || mountID <= 0 {
		return
	}
	_, _ = idx.searchDB.SQL.Exec(`DELETE FROM file_entries WHERE mount_id = ?`, mountID)
}

// ReindexMount streams entries in bounded batches with short SQLite transactions
// so slow disk/SMB/115 walks never stall the API and memory stays O(batchSize).
func (idx *Indexer) ReindexMount(ctx context.Context, m *store.Mount, onBatch func(n int64)) error {
	_, err := idx.reindexMountCount(ctx, m, onBatch)
	return err
}

func (idx *Indexer) reindexMountCount(ctx context.Context, m *store.Mount, onBatch func(n int64)) (int64, error) {
	select {
	case idx.scan <- struct{}{}:
		defer func() { <-idx.scan }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}

	epoch := idx.nextEpoch()

	// Snapshot existing indexed metadata into memory so unchanged files incur
	// zero SQLite writes during periodic scans.
	type existingMeta struct {
		name  string
		ext   string
		kind  string
		size  int64
		isDir bool
		mtime int64
	}
	const maxInMemoryScanRows = 250000
	existing := make(map[string]existingMeta)
	useInMemoryDiff := false
	if reader := idx.searchDB.Reader(); reader != nil {
		rows, err := reader.QueryContext(ctx, `SELECT rel_path, name, ext, kind, size, is_dir, mtime FROM file_entries WHERE mount_id = ?`, m.ID)
		if err != nil {
			return 0, err
		}
		overflow := false
		for rows.Next() {
			var relPath, name, ext, kind string
			var size, mtime int64
			var isDirInt int
			if err := rows.Scan(&relPath, &name, &ext, &kind, &size, &isDirInt, &mtime); err != nil {
				_ = rows.Close()
				return 0, err
			}
			if len(existing) >= maxInMemoryScanRows {
				overflow = true
				break
			}
			existing[relPath] = existingMeta{
				name:  name,
				ext:   ext,
				kind:  kind,
				size:  size,
				isDir: isDirInt == 1,
				mtime: mtime,
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return 0, err
		}
		_ = rows.Close()
		if overflow {
			// Fall back to bounded DB-side epoch tracking on very large mounts.
			existing = nil
		} else {
			useInMemoryDiff = true
		}
	}

	var batch []scannedEntry
	var totalChanged int64
	var seenCount int64
	var pendingProgress int64

	flushBatch := func() error {
		if len(batch) > 0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			changed, err := idx.applyScanBatch(ctx, m.ID, epoch, batch)
			if err != nil {
				return err
			}
			totalChanged += changed
			batch = batch[:0]
		}
		if pendingProgress > 0 && onBatch != nil {
			onBatch(pendingProgress)
			pendingProgress = 0
		}
		return nil
	}

	emit := func(rel, name string, isDir bool, size, mtime int64) error {
		seenCount++
		pendingProgress++
		if useInMemoryDiff {
			if ex, ok := existing[rel]; ok {
				delete(existing, rel)
				kind, ext, _, _ := fsops.ClassifyFile(name, isDir)
				if ex.name == name && ex.ext == ext && ex.kind == kind && ex.size == size && ex.isDir == isDir && ex.mtime == mtime {
					if pendingProgress >= reindexBatchSize && onBatch != nil {
						onBatch(pendingProgress)
						pendingProgress = 0
					}
					return nil
				}
			}
		}
		batch = append(batch, scannedEntry{
			rel:   rel,
			name:  name,
			isDir: isDir,
			size:  size,
			mtime: mtime,
		})
		if len(batch) >= reindexBatchSize {
			return flushBatch()
		}
		return nil
	}

	if err := idx.walkMount(ctx, m, emit); err != nil {
		return totalChanged, err
	}
	if err := flushBatch(); err != nil {
		return totalChanged, err
	}
	if ctx.Err() != nil {
		return totalChanged, ctx.Err()
	}

	// Skip cleanly if mount was removed while scanning
	curMount, err := idx.db.GetMountByID(m.ID)
	if err != nil {
		return totalChanged, err
	}
	if curMount == nil {
		idx.DeleteMount(m.ID)
		return totalChanged, nil
	}

	if useInMemoryDiff {
		// Delete only entries that disappeared since the scan started, preserving any
		// concurrent UpsertMeta/UpsertLocalTree writes that received a newer epoch.
		if len(existing) > 0 {
			stale := make([]string, 0, len(existing))
			for relPath := range existing {
				stale = append(stale, relPath)
			}
			for i := 0; i < len(stale); i += reindexBatchSize {
				end := i + reindexBatchSize
				if end > len(stale) {
					end = len(stale)
				}
				deleted, err := idx.deleteStaleBatch(ctx, m.ID, epoch, stale[i:end])
				if err != nil {
					return totalChanged, err
				}
				totalChanged += deleted
			}
		}
	} else {
		res, err := idx.searchDB.SQL.ExecContext(ctx, `DELETE FROM file_entries WHERE mount_id = ? AND scan_epoch < ?`, m.ID, epoch)
		if err != nil {
			return totalChanged, err
		}
		if n, err := res.RowsAffected(); err == nil {
			totalChanged += n
		}
	}
	return totalChanged, nil
}

func (idx *Indexer) deleteStaleBatch(ctx context.Context, mountID, epoch int64, paths []string) (int64, error) {
	tx, err := idx.searchDB.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	delStmt, err := tx.PrepareContext(ctx, `DELETE FROM file_entries WHERE mount_id = ? AND rel_path = ? AND scan_epoch < ?`)
	if err != nil {
		return 0, err
	}
	defer delStmt.Close()

	var deleted int64
	for _, relPath := range paths {
		if ctx.Err() != nil {
			return deleted, ctx.Err()
		}
		res, err := delStmt.ExecContext(ctx, mountID, relPath, epoch)
		if err != nil {
			return deleted, err
		}
		if n, err := res.RowsAffected(); err == nil {
			deleted += n
		}
	}
	if err := tx.Commit(); err != nil {
		return deleted, err
	}
	return deleted, nil
}

func (idx *Indexer) applyScanBatch(ctx context.Context, mountID, epoch int64, batch []scannedEntry) (int64, error) {
	tx, err := idx.searchDB.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	upsertStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO file_entries(mount_id, rel_path, name, ext, kind, size, is_dir, mtime, scan_epoch)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(mount_id, rel_path) DO UPDATE SET
			name=excluded.name, ext=excluded.ext, kind=excluded.kind,
			size=excluded.size, is_dir=excluded.is_dir, mtime=excluded.mtime,
			scan_epoch=MAX(file_entries.scan_epoch, excluded.scan_epoch)
		WHERE excluded.scan_epoch >= file_entries.scan_epoch`)
	if err != nil {
		return 0, err
	}
	defer upsertStmt.Close()

	var changed int64
	for _, e := range batch {
		if ctx.Err() != nil {
			return changed, ctx.Err()
		}
		d := 0
		if e.isDir {
			d = 1
		}
		kind, ext, _, _ := fsops.ClassifyFile(e.name, e.isDir)
		if _, err := upsertStmt.ExecContext(ctx, mountID, e.rel, e.name, ext, kind, e.size, d, e.mtime, epoch); err != nil {
			return changed, err
		}
		changed++
	}
	if err := tx.Commit(); err != nil {
		return changed, err
	}
	return changed, nil
}

func (idx *Indexer) walkMount(ctx context.Context, m *store.Mount, emit func(rel, name string, isDir bool, size, mtime int64) error) error {
	switch m.Kind {
	case store.MountKindSMB:
		smbConn, err := smbclient.Dial(ctx, m.ParseSMBConfig())
		if err != nil {
			return err
		}
		defer smbConn.Close()
		return smbConn.Walk(ctx, "", func(childRel string, info os.FileInfo) error {
			if info.IsDir() && shouldSkipIndexedDir(info.Name()) {
				return filepath.SkipDir
			}
			return emit(childRel, info.Name(), info.IsDir(), info.Size(), info.ModTime().Unix())
		})

	case store.MountKind115:
		if idx.storage == nil || m.Parse115Config().Cookie == "" {
			return errors.New("115 mount is offline or missing credentials")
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
				return ctx.Err()
			}
			d := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[d.cid] {
				continue
			}
			seen[d.cid] = true
			list, err := idx.storage.Pan115.ListCID(ctx, cfg.Cookie, d.cid, false)
			if err != nil {
				return err
			}
			for _, e := range list {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if e.IsDir && shouldSkipIndexedDir(e.Name) {
					continue
				}
				rel := d.prefix + e.Name
				if err := emit(rel, e.Name, e.IsDir, e.Size, e.ModTime.Unix()); err != nil {
					return err
				}
				if e.IsDir {
					stack = append(stack, dir{e.ID, rel + "/"})
				}
			}
		}
		return nil

	default:
		if _, err := os.Stat(m.Path); err != nil {
			return err
		}
		absRoot, _ := filepath.Abs(m.Path)
		return filepath.WalkDir(absRoot, func(p string, d os.DirEntry, werr error) error {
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
			if shouldSkipIndexedDir(name) || idx.isSkippedPath(p) {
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
			return emit(filepath.ToSlash(rel), name, info.IsDir(), info.Size(), info.ModTime().Unix())
		})
	}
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
	epoch := idx.nextEpoch()
	_, _ = idx.searchDB.SQL.Exec(`
		INSERT INTO file_entries(mount_id, rel_path, name, ext, kind, size, is_dir, mtime, scan_epoch)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(mount_id, rel_path) DO UPDATE SET
			name=excluded.name, ext=excluded.ext, kind=excluded.kind,
			size=excluded.size, is_dir=excluded.is_dir, mtime=excluded.mtime,
			scan_epoch=MAX(file_entries.scan_epoch, excluded.scan_epoch)`,
		mountID, relPath, name, ext, kind, size, d, mtime, epoch)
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
	epoch := idx.nextEpoch()
	const batchLimit = 500
	const syncEntryCap = 2000
	batch := make([]scannedEntry, 0, batchLimit)
	total := 0
	exceededCap := false

	flushBatch := func() error {
		if len(batch) == 0 {
			return nil
		}
		tx, err := idx.searchDB.SQL.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO file_entries(mount_id, rel_path, name, ext, kind, size, is_dir, mtime, scan_epoch)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(mount_id, rel_path) DO UPDATE SET
				name=excluded.name, ext=excluded.ext, kind=excluded.kind,
				size=excluded.size, is_dir=excluded.is_dir, mtime=excluded.mtime,
				scan_epoch=MAX(file_entries.scan_epoch, excluded.scan_epoch)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, e := range batch {
			kind, ext, _, _ := fsops.ClassifyFile(e.name, e.isDir)
			d := 0
			if e.isDir {
				d = 1
			}
			if _, err := stmt.ExecContext(ctx, mountID, e.rel, e.name, ext, kind, e.size, d, e.mtime, epoch); err != nil {
				return err
			}
		}
		batch = batch[:0]
		return tx.Commit()
	}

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
		if (p != full && shouldSkipIndexedDir(name)) || idx.isSkippedPath(p) {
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
		batch = append(batch, scannedEntry{
			rel:   rel,
			name:  info.Name(),
			isDir: info.IsDir(),
			size:  info.Size(),
			mtime: info.ModTime().Unix(),
		})
		total++
		if len(batch) >= batchLimit {
			if ferr := flushBatch(); ferr != nil {
				return ferr
			}
		}
		if total >= syncEntryCap {
			exceededCap = true
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := flushBatch(); err != nil {
		return err
	}
	if exceededCap && idx.db != nil {
		if m, merr := idx.db.GetMountByID(mountID); merr == nil && m != nil {
			go func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
				defer cancel()
				_ = idx.ReindexMount(bgCtx, m, nil)
			}()
		}
	}
	return nil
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

	var commonWhere []string
	var commonArgs []any
	if mountID > 0 {
		commonWhere = append(commonWhere, "e.mount_id = ?")
		commonArgs = append(commonArgs, mountID)
	}
	if kind != "" && kind != "all" {
		commonWhere = append(commonWhere, "e.kind = ?")
		commonArgs = append(commonArgs, kind)
	}

	runPass := func(extraWhere string, extraArgs []any, seen map[int64]bool, out []store.IndexedEntry) ([]store.IndexedEntry, error) {
		baseWhere := append([]string(nil), commonWhere...)
		baseArgs := append([]any(nil), commonArgs...)
		if extraWhere != "" {
			baseWhere = append(baseWhere, extraWhere)
			baseArgs = append(baseArgs, extraArgs...)
		}
		batchSize := limit * 4
		if batchSize < 200 {
			batchSize = 200
		}
		if batchSize > 500 {
			batchSize = 500
		}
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
				if seen[e.ID] {
					continue
				}
				e.IsDir = isDir == 1
				if visible == nil || visible(e) {
					seen[e.ID] = true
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

	seen := make(map[int64]bool, limit)
	var out []store.IndexedEntry
	if query == "" {
		return runPass("", nil, seen, out)
	}
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
	likePattern := "%" + escaped + "%"
	ftsExpr := buildFTSQuery(query)
	if ftsExpr != "" {
		var err error
		out, err = runPass(
			"e.id IN (SELECT rowid FROM file_entries_fts WHERE file_entries_fts MATCH ?)",
			[]any{ftsExpr},
			seen,
			out,
		)
		if err != nil {
			return nil, err
		}
		if len(out) >= limit {
			return out, nil
		}
	}
	return runPass(
		"(e.name LIKE ? ESCAPE '\\' OR e.rel_path LIKE ? ESCAPE '\\')",
		[]any{likePattern, likePattern},
		seen,
		out,
	)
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
