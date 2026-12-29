package workspace

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"harbordesk/internal/syshelper"
)

var stackBackupFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml", ".env", ".stackpier.json", ".stackpier-images.json"}

const archiveLimit int64 = 2 << 30
const SyshelperBundleEntry = "syshelper-state.json"

type Manifest struct {
	Recovery          json.RawMessage `json:"recovery,omitempty"`
	Format            string          `json:"format"`
	SchemaVersion     int             `json:"schemaVersion"`
	SyshelperIncluded bool            `json:"syshelperIncluded"`
	CreatedAt         time.Time       `json:"createdAt"`
	DataDir           string          `json:"dataDir"`
	StacksDir         string          `json:"stacksDir"`
	Excluded          []string        `json:"excluded"`
}

// BackupOptions configures optional companion state bundled into a workspace backup.
type BackupOptions struct {
	Recovery        json.RawMessage
	SyshelperBundle []byte
}

type contextReader struct {
	context.Context
	io.Reader
}

func (r contextReader) Read(data []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(data)
}

type archiveBudget struct {
	seen  map[string]bool
	total uint64
}

func (b *archiveBudget) add(name string, size uint64, mode os.FileMode) error {
	if b.seen == nil {
		b.seen = map[string]bool{}
	}
	if b.seen[name] || name != path.Clean(name) || strings.ContainsAny(name, "\\:") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || !mode.IsRegular() {
		return fmt.Errorf("备份含有无效、重复或非普通文件路径：%s", name)
	}
	allowed := name == "manifest.json" || name == SyshelperBundleEntry || name == "data/harbordesk.db" || name == "data/secret.key"
	for _, prefix := range []string{"data/certificates/", "data/docker/", "data/tasks/", "data/logs/"} {
		if strings.HasPrefix(name, prefix) {
			allowed = true
		}
	}
	if strings.HasPrefix(name, "stacks/") {
		parts := strings.Split(name, "/")
		if len(parts) == 3 {
			for _, file := range stackBackupFiles {
				if parts[2] == file {
					allowed = true
				}
			}
		}
	}
	if !allowed {
		return fmt.Errorf("未知备份条目：%s", name)
	}
	if name == "manifest.json" && size > 1<<20 {
		return fmt.Errorf("备份清单超过 1 MiB")
	}
	if name == SyshelperBundleEntry && size > uint64(syshelper.MaxBackupBundleBytes) {
		return fmt.Errorf("syshelper 备份包超过 %d 字节", syshelper.MaxBackupBundleBytes)
	}
	if len(b.seen) >= 10000 || size > uint64(archiveLimit)-b.total {
		return fmt.Errorf("备份超过 2 GiB 或 10000 个文件")
	}
	b.total += size
	b.seen[name] = true
	return nil
}

// CreateBackup captures the shared SQLite database (including WAL commits),
// its matching key, certificates, Docker contexts, task logs and managed YAML.
// Historical archives, caches and business data are deliberately not recursive.
func CreateBackup(ctx context.Context, db *sql.DB, root, stacks, output string) error {
	return CreateBackupWithOptions(ctx, db, root, stacks, output, BackupOptions{})
}

// CreateBackupWithOptions creates a workspace backup archive, optionally bundling
// companion syshelper state (syshelper-state.json) when opts.SyshelperBundle is non-empty.
func CreateBackupWithOptions(ctx context.Context, db *sql.DB, root, stacks, output string, opts BackupOptions) error {
	if len(opts.SyshelperBundle) > 0 {
		if len(opts.SyshelperBundle) > syshelper.MaxBackupBundleBytes {
			return fmt.Errorf("syshelper 备份包超过最大允许大小 (%d 字节)", syshelper.MaxBackupBundleBytes)
		}
		if !json.Valid(opts.SyshelperBundle) {
			return fmt.Errorf("syshelper 备份包不是有效 JSON")
		}
	}
	if _, err := os.Lstat(output); err == nil {
		return fmt.Errorf("备份文件已存在：%s", output)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(output), ".harbordesk-snapshot-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	snapshot := filepath.Join(stage, "harbordesk.db")
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", snapshot); err != nil {
		return err
	}
	if err := os.Chmod(snapshot, 0600); err != nil {
		return err
	}
	// Archive files themselves are excluded; do not restore dangling history.
	copyDB, err := sql.Open("sqlite", snapshot)
	if err != nil {
		return err
	}
	var document []byte
	if err := copyDB.QueryRow(`SELECT content FROM workspace_documents WHERE name='containers'`).Scan(&document); err == nil {
		var state map[string]json.RawMessage
		if err := json.Unmarshal(document, &state); err != nil {
			copyDB.Close()
			return err
		}
		state["backups"] = json.RawMessage(`[]`)
		data, err := json.Marshal(state)
		if err != nil {
			copyDB.Close()
			return err
		}
		if _, err := copyDB.Exec(`UPDATE workspace_documents SET content=? WHERE name='containers'`, data); err != nil {
			copyDB.Close()
			return err
		}
	}
	if err := copyDB.Close(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(output), ".backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	zw := zip.NewWriter(file)
	var budget archiveBudget
	add := func(name, filename string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		input, err := os.Open(filename)
		if err != nil {
			return err
		}
		defer input.Close()
		info, err := input.Stat()
		if err != nil {
			return err
		}
		if err := budget.add(name, uint64(info.Size()), info.Mode()); err != nil {
			return err
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0600)
		header.SetModTime(info.ModTime())
		writer, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = io.CopyN(writer, contextReader{ctx, input}, info.Size())
		return err
	}
	manifest := Manifest{
		Recovery:          opts.Recovery,
		Format:            "harbordesk/workspace-v1",
		SchemaVersion:     1,
		SyshelperIncluded: len(opts.SyshelperBundle) > 0,
		CreatedAt:         time.Now().UTC(),
		DataDir:           root,
		StacksDir:         stacks,
		Excluded:          []string{"缓存和上传分片", "搜索索引缓存", "历史备份", "迁移归档", "NAS 业务文件和 Docker 数据卷"},
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err == nil {
		err = budget.add("manifest.json", uint64(len(data)), 0600)
	}
	if err == nil && len(opts.SyshelperBundle) > 0 {
		err = budget.add(SyshelperBundleEntry, uint64(len(opts.SyshelperBundle)), 0600)
	}
	if err != nil {
		file.Close()
		return err
	}
	writer, err := zw.Create("manifest.json")
	if err == nil {
		_, err = writer.Write(data)
	}
	if err == nil && len(opts.SyshelperBundle) > 0 {
		header := &zip.FileHeader{Name: SyshelperBundleEntry, Method: zip.Deflate}
		header.SetMode(0600)
		header.SetModTime(manifest.CreatedAt)
		var sw io.Writer
		sw, err = zw.CreateHeader(header)
		if err == nil {
			_, err = sw.Write(opts.SyshelperBundle)
		}
	}
	if err == nil {
		err = add("data/harbordesk.db", snapshot)
	}
	if err == nil {
		sk := filepath.Join(root, "secret.key")
		if info, lerr := os.Lstat(sk); lerr == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				err = errors.New("secret.key 不能是符号链接或非常规文件")
			} else {
				err = add("data/secret.key", sk)
			}
		} else if !errors.Is(lerr, os.ErrNotExist) {
			err = lerr
		}
	}
	for _, dir := range []string{"certificates", "docker", "tasks", "logs"} {
		if err != nil {
			break
		}
		base := filepath.Join(root, dir)
		err = filepath.WalkDir(base, func(filename string, entry fs.DirEntry, walkErr error) error {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			if walkErr != nil {
				return walkErr
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("配置备份不跟随符号链接：%s", filename)
			}
			if entry.IsDir() {
				return nil
			}
			relative, relErr := filepath.Rel(root, filename)
			if relErr != nil {
				return relErr
			}
			return add("data/"+filepath.ToSlash(relative), filename)
		})
	}
	if err == nil {
		entries, readErr := os.ReadDir(stacks)
		if readErr != nil {
			err = readErr
		} else {
			for _, entry := range entries {
				if entry.Type()&os.ModeSymlink != 0 {
					err = fmt.Errorf("栈目录包含外部链接 %s，请先导入配置或单独备份", entry.Name())
					break
				}
				if !entry.IsDir() {
					continue
				}
				for _, name := range stackBackupFiles {
					filename := filepath.Join(stacks, entry.Name(), name)
					info, statErr := os.Lstat(filename)
					if errors.Is(statErr, os.ErrNotExist) {
						continue
					}
					if statErr != nil {
						err = statErr
						break
					}
					if info.Mode()&os.ModeSymlink != 0 {
						err = fmt.Errorf("栈配置不能是外部链接：%s", filename)
						break
					}
					if err = add("stacks/"+entry.Name()+"/"+name, filename); err != nil {
						break
					}
				}
				if err != nil {
					break
				}
			}
		}
	}
	closeErr := zw.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr = file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), output)
}

// RestoreBackup installs a validated bundle into empty destinations only.
// It holds the instance lock, rejects traversal/symlinks/duplicate ZIP entries,
// and preserves any existing NAS files instead of overwriting an active site.
func RestoreBackup(root, stacks, archive string) error {
	return RestoreBackupWithCompanion(root, stacks, archive, false)
}

// RestoreBackupWithCompanion stages trusted host settings under the same
// rollback journal as the database. Never reopen a possibly replaced archive.
func RestoreBackupWithCompanion(root, stacks, archive string, companion bool) error {
	lock, err := AcquireLock(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	checkEmpty := func(dir string, allowLock bool) error {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if allowLock && entry.Name() == ".harbordesk.lock" {
				continue
			}
			return fmt.Errorf("恢复目标必须为空：%s；请使用新的数据和栈目录", dir)
		}
		return nil
	}
	if err := checkEmpty(root, true); err != nil {
		return err
	}
	if err := checkEmpty(stacks, false); err != nil {
		return err
	}
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	// Stage inside each destination, including when that directory is itself a
	// mount point. Every final rename and reverse move then stays on one device.
	stage, err := os.MkdirTemp(root, ".harbordesk-restore-*")
	if err != nil {
		return err
	}
	cleanStages := true
	defer func() {
		if cleanStages {
			_ = os.RemoveAll(stage)
		}
	}()
	if err := os.MkdirAll(stacks, 0700); err != nil {
		return err
	}
	stackStage, err := os.MkdirTemp(stacks, ".harbordesk-restore-*")
	if err != nil {
		return err
	}
	defer func() {
		if cleanStages {
			_ = os.RemoveAll(stackStage)
		}
	}()
	var budget archiveBudget
	var manifest Manifest
	for _, entry := range reader.File {
		name := entry.Name
		if err := budget.add(name, entry.UncompressedSize64, entry.Mode()); err != nil {
			return err
		}
		input, err := entry.Open()
		if err != nil {
			return err
		}
		filename := filepath.Join(stage, filepath.FromSlash(name))
		if strings.HasPrefix(name, "stacks/") {
			filename = filepath.Join(stackStage, filepath.FromSlash(strings.TrimPrefix(name, "stacks/")))
		}
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			input.Close()
			return err
		}
		out, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			input.Close()
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(input, int64(entry.UncompressedSize64)+1))
		closeInput := input.Close()
		closeOutput := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeInput != nil {
			return closeInput
		}
		if closeOutput != nil {
			return closeOutput
		}
		if uint64(n) != entry.UncompressedSize64 {
			return fmt.Errorf("备份条目 %s 大小校验失败", name)
		}
	}
	data, err := os.ReadFile(filepath.Join(stage, "manifest.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return err
	}
	if manifest.Format != "harbordesk/workspace-v1" || !budget.seen["data/harbordesk.db"] || !budget.seen["data/secret.key"] {
		return fmt.Errorf("不是完整工作台配置备份")
	}
	key, err := os.ReadFile(filepath.Join(stage, "data", "secret.key"))
	if err != nil || len(key) == 0 {
		return fmt.Errorf("备份缺少有效密钥")
	}
	db, err := sql.Open("sqlite", filepath.Join(stage, "data", "harbordesk.db"))
	if err != nil {
		return err
	}
	var integrity string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&integrity); err != nil || integrity != "ok" {
		db.Close()
		return fmt.Errorf("备份数据库完整性检查失败")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM users").Scan(&count); err != nil {
		db.Close()
		return fmt.Errorf("备份数据库缺少用户结构")
	}
	// Legacy Linky compatibility: rewrite certificate paths embedded in old
	// gateway documents when restoring historical backups into a new root.
	var gateway []byte
	if err := db.QueryRow(`SELECT content FROM workspace_documents WHERE name='gateway'`).Scan(&gateway); err == nil {
		var config map[string]json.RawMessage
		if err := json.Unmarshal(gateway, &config); err != nil {
			db.Close()
			return err
		}
		var certs struct {
			Certs []map[string]any `json:"certs"`
		}
		if err := json.Unmarshal(config["cert"], &certs); err != nil {
			db.Close()
			return err
		}
		for _, cert := range certs.Certs {
			for _, field := range []string{"cert_path", "key_path"} {
				if raw, ok := cert[field].(string); ok && raw != "" {
					relative, relErr := filepath.Rel(filepath.Join(manifest.DataDir, "certificates"), raw)
					if relErr != nil || !safeRelative(relative) {
						db.Close()
						return fmt.Errorf("证书不在备份实例目录内")
					}
					cert[field] = filepath.Join(root, "certificates", relative)
				}
			}
		}
		config["cert"], _ = json.Marshal(certs)
		gateway, _ = json.Marshal(config)
		if _, err := db.Exec(`UPDATE workspace_documents SET content=? WHERE name='gateway'`, gateway); err != nil {
			db.Close()
			return err
		}
	}
	if err := db.Close(); err != nil {
		return err
	}
	marker, _ := json.Marshal(&Layout{Version: 1, LegacyDirs: map[string]string{"fileshelf": "legacy/fileshelf", "stackpier": "legacy/stackpier", "linky": "legacy/linky"}})
	if err := AtomicWrite(filepath.Join(stage, "data", "runtime", "layout.json"), marker); err != nil {
		return err
	}
	dataStage := filepath.Join(stage, "data")
	if manifest.SyshelperIncluded && !budget.seen[SyshelperBundleEntry] {
		return fmt.Errorf("清单声明的宿主机配置缺失")
	}
	if companion {
		if !budget.seen[SyshelperBundleEntry] {
			return fmt.Errorf("备份不含宿主机配置，无法完整恢复")
		}
		raw, err := os.ReadFile(filepath.Join(stage, SyshelperBundleEntry))
		if err != nil {
			return err
		}
		if err := syshelper.ImportBackupBundle(filepath.Join(dataStage, "syshelper"), raw); err != nil {
			return err
		}
	}
	// No live state is touched until validation finishes. Commit top-level
	// entries with a reverse move journal so a failed commit can be undone.
	type move struct{ from, to string }
	var moves []move
	commit := func(from, to string) error {
		if _, err := os.Lstat(to); err == nil {
			return fmt.Errorf("恢复目标已存在：%s", to)
		}
		if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
		moves = append(moves, move{from, to})
		return nil
	}
	undo := func() error {
		var failures []error
		for i := len(moves) - 1; i >= 0; i-- {
			if err := os.Rename(moves[i].to, moves[i].from); err != nil {
				failures = append(failures, err)
			}
		}
		if err := errors.Join(failures...); err != nil {
			cleanStages = false
			return fmt.Errorf("恢复回滚失败，暂存数据保留在 %s 和 %s：%w", stage, stackStage, err)
		}
		return nil
	}
	entries, err := os.ReadDir(dataStage)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := commit(filepath.Join(dataStage, entry.Name()), filepath.Join(root, entry.Name())); err != nil {
			return errors.Join(err, undo())
		}
	}
	entries, err = os.ReadDir(stackStage)
	if err != nil {
		return errors.Join(err, undo())
	}
	for _, entry := range entries {
		if err := commit(filepath.Join(stackStage, entry.Name()), filepath.Join(stacks, entry.Name())); err != nil {
			return errors.Join(err, undo())
		}
	}
	return nil
}

// ReadSyshelperBundle extracts syshelper-state.json from a workspace backup archive.
// Returns (nil, nil) if the archive does not contain a companion syshelper bundle.
func ReadSyshelperBundle(archive string) ([]byte, error) {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	var match *zip.File
	for _, entry := range reader.File {
		if entry.Name != SyshelperBundleEntry {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("备份包含重复的 %s", SyshelperBundleEntry)
		}
		if entry.Mode()&os.ModeSymlink != 0 || entry.FileInfo().IsDir() {
			return nil, fmt.Errorf("备份中的 %s 不是普通文件", SyshelperBundleEntry)
		}
		if entry.UncompressedSize64 > uint64(syshelper.MaxBackupBundleBytes) {
			return nil, fmt.Errorf("syshelper 备份包超过 %d 字节", syshelper.MaxBackupBundleBytes)
		}
		match = entry
	}
	if match == nil {
		return nil, nil
	}
	rc, err := match.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, int64(syshelper.MaxBackupBundleBytes)+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > syshelper.MaxBackupBundleBytes {
		return nil, fmt.Errorf("syshelper 备份包超过 %d 字节", syshelper.MaxBackupBundleBytes)
	}
	if uint64(len(data)) != match.UncompressedSize64 {
		return nil, fmt.Errorf("备份条目 %s 大小校验失败", SyshelperBundleEntry)
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("备份条目 %s 不是有效 JSON", SyshelperBundleEntry)
	}
	return data, nil
}
