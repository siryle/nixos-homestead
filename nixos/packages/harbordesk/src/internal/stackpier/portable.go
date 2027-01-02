package stackpier

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type BundleRetention struct{ Count, Days, GiB int }

// Entries are inserted newest first. Always keep the recovery point just created.
func (r BundleRetention) expired(items []Backup, name string, at time.Time) []string {
	var remove []string
	var bytes int64
	count := 0
	for _, item := range items {
		if name == "" || item.AutomaticStack != name || item.Kind != "application" {
			continue
		}
		count++
		bytes += item.Size
		created, err := time.Parse(time.RFC3339, item.CreatedAt)
		tooOld := r.Days > 0 && err == nil && created.Before(at.AddDate(0, 0, -r.Days))
		if count > 1 && (tooOld || r.Count > 0 && count > r.Count || r.GiB > 0 && bytes > int64(r.GiB)<<30) {
			remove = append(remove, item.ID)
		}
	}
	return remove
}

var errScheduleBusy = errors.New("等待容器操作完成")

// A busy scheduler may be retried. Once the task starts, return its final outcome
// so a failed dump never looks like a successful recovery point.
func (a *App) ScheduleBundle(ctx context.Context, name string, sqlDump, images bool, keep BundleRetention) (started bool, err error) {
	return a.ScheduleBundleOpts(ctx, name, BundleOptions{SQLDump: sqlDump, Images: images, Automatic: true}, keep)
}

func (a *App) ScheduleBundleOpts(ctx context.Context, name string, opts BundleOptions, keep BundleRetention) (started bool, err error) {
	if err := assertName(name); err != nil {
		return false, err
	}
	opts.Automatic = true
	task, done, err := a.enqueueTaskDone("定时应用归档 · "+name, func(ctx context.Context, out func(string)) error {
		return a.autoBundleOpts(ctx, name, out, opts, keep)
	}, taskLane{key: "stack:" + name, priority: taskBackground, invalidate: true, skipIfBusy: true, parentCtx: ctx, busyErr: errScheduleBusy})
	if errors.Is(err, errScheduleBusy) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	<-done
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range a.db.Tasks {
		if t.ID == task.ID {
			if t.Status == "success" {
				return true, nil
			}
			return true, fmt.Errorf("请查看操作中心任务 %s，核对数据库导出、挂载占用和剩余空间", task.ID)
		}
	}
	return true, errors.New("未找到归档任务结果，请核对备份清单")
}
func (a *App) autoBundle(ctx context.Context, name string, out func(string), dumps, images bool, keep BundleRetention) error {
	return a.autoBundleOpts(ctx, name, out, BundleOptions{SQLDump: dumps, Images: images, Automatic: true}, keep)
}
func (a *App) autoBundleOpts(ctx context.Context, name string, out func(string), opts BundleOptions, keep BundleRetention) error {
	opts.Automatic = true
	if e := a.createBundleOpts(ctx, name, out, opts); e != nil {
		return e
	}
	if keep == (BundleRetention{}) {
		return nil
	}
	if !a.tryClaimKey("backup") {
		out("备份任务繁忙，保留策略延至下次归档执行。\n")
		return nil
	}
	defer a.releaseKey("backup")
	a.mu.Lock()
	ids := keep.expired(a.db.Backups, name, time.Now())
	a.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	result, err := a.removeBackupFiles(ids)
	if err != nil {
		return err
	}
	if len(result.Failed) > 0 {
		return fmt.Errorf("新归档已保存，%d 个旧自动包清理失败", len(result.Failed))
	}
	out(fmt.Sprintf("已清理 %d 个旧自动归档。\n", len(result.Deleted)))
	return nil
}
func (a *App) RestoreBundle(id, target string, plan *RecoveryPlan, recheck func(context.Context) error) error {
	return a.RestoreBundleWithPassphrase(id, "", target, plan, recheck)
}
func (a *App) RestoreBundleWithPassphrase(id, passphrase, target string, plan *RecoveryPlan, recheck func(context.Context) error) error {
	b, file, e := a.getBackup(id)
	if e != nil {
		return e
	}
	if b.Kind != "application" || target == "" || a.opts.Demo || plan == nil || plan.Digest != b.SHA256 {
		return errors.New("请选择应用迁移包和独立目标")
	}
	_, e = a.submitKeyedTask("backup", "隔离还原 · "+b.Name, func(ctx context.Context, out func(string)) error {
		sum, e := hashFile(file)
		if e != nil || sum != b.SHA256 {
			return errors.New("迁移包摘要不一致")
		}
		if e := recheck(ctx); e != nil {
			return e
		}
		resolved, e := filepath.EvalSymlinks(target)
		if e != nil || resolved != target {
			return errors.New("目标目录不可用")
		}
		if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
			return errors.New("目标目录已变化，请重新选择")
		}
		return unpackBundleWithPassphrase(ctx, file, passphrase, out, target, plan)
	}, false)
	return e
}
func dbExport(image string) string {
	repo := strings.Split(filepath.Base(image), "@")[0]
	switch strings.Split(repo, ":")[0] {
	case "postgres", "postgresql":
		return `export PGPASSWORD="${POSTGRES_PASSWORD:-}"; exec pg_dumpall -w -U "${POSTGRES_USER:-postgres}"`
	case "mariadb":
		return `export MYSQL_PWD="${MARIADB_ROOT_PASSWORD:-${MYSQL_ROOT_PASSWORD:-}}"; exec mariadb-dump -uroot --single-transaction --routines --events --all-databases`
	case "mysql":
		return `export MYSQL_PWD="${MYSQL_ROOT_PASSWORD:-}"; exec mysqldump -uroot --single-transaction --routines --events --all-databases`
	}
	return ""
}

type bundleWriter struct {
	io.Writer
	bytes int64
}

func (w *bundleWriter) Write(p []byte) (int, error) {
	n, e := w.Writer.Write(p)
	w.bytes += int64(n)
	return n, e
}
func (a *App) bundleExtras(ctx context.Context, z *zip.Writer, b *appBundle, containers []Container, dumps, images bool, out func(string)) error {
	write := func(name string, args []string) error {
		writer, e := z.Create(name)
		if e != nil {
			return e
		}
		w := &bundleWriter{Writer: writer}
		_, e = a.engine.exec(ctx, args, RunOptions{Timeout: 2 * time.Hour, Output: w})
		if e != nil || w.bytes == 0 {
			return fmt.Errorf("导出 %s 失败，请检查容器内备份工具、环境凭据与剩余空间", name)
		}
		b.Extras = append(b.Extras, name)
		out(fmt.Sprintf("归档 %s · %d 字节\n", name, w.bytes))
		return nil
	}
	var ids []string
	for i, c := range containers {
		if c.Stack != b.Name || c.OneOff {
			continue
		}
		if images {
			if !strings.HasPrefix(c.ImageID, "sha256:") {
				return errors.New("无法确认完整镜像 ID")
			}
			if !slices.Contains(ids, c.ImageID) {
				ids = append(ids, c.ImageID)
			}
		}
		if cmd := dbExport(c.Image); dumps && cmd != "" {
			if c.State != "running" {
				return errors.New("逻辑导出要求数据库处于运行状态")
			}
			if e := write(fmt.Sprintf("database-%03d.sql", i), []string{"exec", c.ID, "sh", "-ec", cmd}); e != nil {
				return e
			}
		}
	}
	if len(ids) > 0 {
		return write("images.tar", append([]string{"image", "save"}, ids...))
	}
	return nil
}
func extractExtras(ctx context.Context, z *zip.ReadCloser, root *os.Root, b appBundle) error {
	raw, e := json.MarshalIndent(b, "", "  ")
	if e != nil {
		return e
	}
	for name, body := range map[string]string{"manifest.json": string(raw), "compose.yaml": b.Compose, ".env": b.Env} {
		if e = root.WriteFile(name, []byte(body), 0600); e != nil {
			return e
		}
	}
	for _, name := range b.Extras {
		if !isAllowedExtraName(name) {
			return errors.New("归档附件名无效")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		src, e := z.Open(name)
		if e != nil {
			return e
		}
		dst, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			src.Close()
			return e
		}
		n, e := io.Copy(dst, src)
		e = errors.Join(e, dst.Close(), src.Close())
		if e != nil || n == 0 {
			return errors.New("附件校验失败")
		}
	}
	return nil
}

// Only inspect the private staged files. Never open a database from a live mount.
func checkStagedSQLite(ctx context.Context, dir string, out func(string)) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.Type().IsRegular() || !slices.Contains([]string{".db", ".sqlite", ".sqlite3"}, strings.ToLower(filepath.Ext(p))) {
			return nil
		}
		f, e := os.Open(p)
		if e != nil {
			return e
		}
		var header [16]byte
		_, e = io.ReadFull(f, header[:])
		f.Close()
		if e != nil || string(header[:]) != "SQLite format 3\x00" {
			return nil
		}
		dbPath := filepath.ToSlash(p)
		if filepath.VolumeName(p) != "" && !strings.HasPrefix(dbPath, "/") {
			dbPath = "/" + dbPath
		}
		u := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro&_pragma=trusted_schema(OFF)"}
		db, e := sql.Open("sqlite", u.String())
		if e != nil {
			return e
		}
		defer db.Close()
		var ok string
		if e = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&ok); e != nil || ok != "ok" {
			return errors.New("还原副本的 SQLite 完整性检查失败")
		}
		out("SQLite 副本校验通过 · " + d.Name() + "\n")
		return nil
	})
}
