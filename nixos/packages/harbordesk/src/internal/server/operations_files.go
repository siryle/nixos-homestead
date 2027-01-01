package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
)

type stamp struct {
	Size, Time int64
	Hash       string
}
type checkResult struct {
	At      string
	Files   int
	Bytes   int64
	Changes map[string]string
	Scope   string
}

var errDigestMismatch = errors.New("副本与基准不一致")

func (s *Server) verifiedRestore(ctx context.Context, p personalInput) (any, error) {
	m, e := s.localRoot(p.Mount, false)
	if e != nil {
		return nil, e
	}
	dir, e := s.filePath(m, p.Path)
	if e != nil {
		return nil, e
	}
	if !fs.ValidPath(p.Name) || p.Name == "." {
		return nil, errors.New("文件名无效")
	}
	f, e := s.filePath(m, path.Join(p.Path, p.Name))
	if e != nil {
		return nil, e
	}
	vol, e := probeBackupVolume(ctx, dir)
	if e != nil {
		return nil, e
	}
	scope := fmt.Sprintf("%d:%s:%s", m.ID, vol.Identity, dir)
	var expected stamp
	if e = s.fsDB.Reader().QueryRowContext(ctx, "SELECT size,hash FROM ops_baseline WHERE scope=? AND name=?", scope, p.Name).Scan(&expected.Size, &expected.Hash); e != nil || !releaseHash.MatchString(expected.Hash) {
		return nil, errors.New("找不到对应基准")
	}
	req := personalInput{Action: "versions", Path: f, Job: p.Job, Target: p.Target}
	v, e := s.versionFile(ctx, nil, req)
	if e != nil {
		return nil, e
	}
	req.Action = "recover"
	req.Value = expected.Hash
	for _, r := range v.([]fileRevision) {
		if r.Size != expected.Size {
			continue
		}
		req.Snapshot = r.ID
		saved, e := s.versionFile(ctx, nil, req)
		if errors.Is(e, errDigestMismatch) {
			continue
		}
		return saved, e
	}
	return nil, errors.New("最近 30 个快照中未找到与基准一致的副本")
}

var errPostpone = errors.New("巡检暂缓")

func (s *Server) walkFiles(ctx context.Context, m *store.Mount, rel string, recursive bool, each func(string, string, os.FileInfo) error) error {
	root, e := s.filePath(m, rel)
	if e != nil {
		return e
	}
	if s.fsServer.Indexer.SkipLocal(root) {
		return errors.New("请选择普通资料目录")
	}
	di, e := os.Lstat(root)
	if e != nil || !di.IsDir() {
		return errors.New("目录不可用")
	}
	count := 0
	return filepath.WalkDir(root, func(f string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f == root {
			return nil
		}
		if s.fsServer.Indexer.SkipLocal(f) || pathUnder(f, s.cfg.DataDir) || d.IsDir() && !recursive {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		n, e := filepath.Rel(root, f)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		count++
		if count > 100000 {
			return errors.New("单次最多 10 万个文件，请缩小目录")
		}
		return each(filepath.ToSlash(n), f, info)
	})
}
func (s *Server) inspectFiles(ctx context.Context, p personalInput, auto bool) (any, error) {
	m, e := s.localRoot(p.Mount, false)
	if e != nil {
		return nil, e
	}
	dir, e := s.filePath(m, p.Path)
	if e != nil {
		return nil, e
	}
	vol, e := probeBackupVolume(ctx, dir)
	if e != nil {
		return nil, e
	}
	scope := fmt.Sprintf("%d:%s:%s", m.ID, vol.Identity, dir)
	if p.Action == "results" {
		var v checkResult
		if json.Unmarshal([]byte(s.pref("report:"+scope)), &v) != nil {
			return nil, errors.New("此目录尚无报告")
		}
		return v, nil
	}
	if !s.patrolBusy.TryLock() {
		return nil, errPostpone
	}
	defer s.patrolBusy.Unlock()
	items := map[string]stamp{}
	rows, e := s.fsDB.Reader().QueryContext(ctx, "SELECT name,size,mtime,hash FROM ops_baseline WHERE scope=?", scope)
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		var k string
		var st stamp
		if e = rows.Scan(&k, &st.Size, &st.Time, &st.Hash); e != nil {
			rows.Close()
			return nil, e
		}
		items[k] = st
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if p.Action == "manifest" {
		return items, nil
	}
	baseline := p.Action == "baseline"
	if baseline && len(items) > 0 && p.Value != "REPLACE" {
		return nil, errors.New("重建会替换旧基准，请先核对变化")
	}
	if !baseline && len(items) == 0 {
		return nil, errors.New("请先为此目录建立校验基准")
	}
	r := checkResult{At: time.Now().Format(time.DateTime), Scope: dir, Changes: map[string]string{}}
	if baseline {
		clear(items)
	}
	var next time.Time
	e = s.walkFiles(ctx, m, p.Path, true, func(n, f string, info os.FileInfo) error {
		if auto && time.Now().After(next) {
			if s.waitReason(s.plan(), time.Now()) != "" {
				return errPostpone
			}
			next = time.Now().Add(5 * time.Second)
		}
		sum, e := fileDigest(ctx, f)
		if e != nil {
			return e
		}
		after, e := os.Lstat(f)
		if e != nil || !os.SameFile(info, after) || info.Size() != after.Size() || info.ModTime() != after.ModTime() {
			return fmt.Errorf("巡检时文件发生变化：%s", n)
		}
		r.Files++
		r.Bytes += info.Size()
		st := stamp{info.Size(), info.ModTime().UnixNano(), sum}
		if baseline {
			items[n] = st
			return nil
		}
		old, ok := items[n]
		delete(items, n)
		switch {
		case !ok:
			r.Changes[n] = "新增"
		case old.Hash != sum && old.Time == st.Time:
			r.Changes[n] = "内容变化但时间未变，请复核"
		case old.Hash != sum:
			r.Changes[n] = "已修改"
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	end, e := probeBackupVolume(ctx, dir)
	if e != nil || end.Identity != vol.Identity {
		return nil, errors.New("磁盘身份已变化")
	}
	if baseline {
		if r.Files == 0 {
			return nil, errors.New("目录内没有可校验的文件")
		}
		tx, e := s.fsDB.SQL.BeginTx(ctx, nil)
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		if _, e = tx.Exec("DELETE FROM ops_baseline WHERE scope=?", scope); e != nil {
			return nil, e
		}
		stmt, e := tx.Prepare("INSERT INTO ops_baseline VALUES(?,?,?,?,?)")
		if e != nil {
			return nil, e
		}
		defer stmt.Close()

		for k, v := range items {
			if _, e = stmt.Exec(scope, k, v.Size, v.Time, v.Hash); e != nil {
				return nil, e
			}
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
		s.observe("完整性变化 · "+dir, "已重建基准", false)
	} else {
		for k := range items {
			r.Changes[k] = "缺失"
		}
		s.observe("完整性变化 · "+dir, fmt.Sprintf("%d 项变化，先比对再恢复", len(r.Changes)), len(r.Changes) > 0)
	}
	b, _ := json.Marshal(r)
	if e = s.setPref("report:"+scope, string(b)); e != nil {
		return nil, e
	}
	s.observe(fmt.Sprintf("巡检失败 · patrol:%d:%s", m.ID, p.Path), "", false)
	s.event("完整性", fmt.Sprintf("%s · %d 个文件，%d 项变化", dir, r.Files, len(r.Changes)))
	return r, nil
}

type moveHistory struct {
	From, To []string
	States   []stamp
	Root     string
}

func (s *Server) moveFiles(ctx context.Context, m *store.Mount, from, to []string, undo bool) (int, error) {
	s.fileChange.Lock()
	defer s.fileChange.Unlock()
	k := fmt.Sprint("undo:", m.ID)
	var prior moveHistory
	if undo {
		if json.Unmarshal([]byte(s.pref(k)), &prior) != nil || prior.Root != m.Path || len(prior.States) != len(prior.To) {
			return 0, errors.New("没有可撤销的操作")
		}
		from, to = prior.To, prior.From
	}
	if len(from) < 1 || len(from) > 500 || len(from) != len(to) {
		return 0, errors.New("请指定 1–500 个文件")
	}
	history := moveHistory{From: from, To: to, Root: m.Path}
	seen := map[string]bool{}
	for i, a := range from {
		b := to[i]
		f, e := s.filePath(m, a)
		if e != nil || seen[a] || seen[b] || a == b || !plainFile(f) {
			return 0, errors.New("源文件不可用或存在重复路径")
		}
		dst, e := s.filePath(m, b)
		if e != nil {
			return 0, e
		}
		if _, e = os.Lstat(dst); !errors.Is(e, os.ErrNotExist) {
			return 0, fmt.Errorf("目标已存在：%s", b)
		}
		fi, e := os.Lstat(f)
		if e != nil {
			return 0, e
		}
		state := stamp{Size: fi.Size(), Time: fi.ModTime().UnixNano()}
		if undo && state != prior.States[i] {
			return 0, fmt.Errorf("操作后文件已变化：%s", a)
		}
		history.States = append(history.States, state)
		seen[a] = true
		seen[b] = true
	}
	root, e := os.OpenRoot(m.Path)
	if e != nil {
		return 0, e
	}
	defer root.Close()
	reverse := func(n int, cause error) error {
		for j := n - 1; j >= 0; j-- {
			cause = errors.Join(cause, uniqueRename(root, to[j], from[j]))
		}
		return cause
	}
	for i, a := range from {
		if e = ctx.Err(); e == nil {
			e = root.MkdirAll(path.Dir(to[i]), 0750)
		}
		if e == nil {
			e = uniqueRename(root, a, to[i])
		}
		if e != nil {
			return 0, reverse(i, e)
		}
	}
	raw, _ := json.Marshal(history)
	if undo {
		raw = nil
	}
	if e = s.setPref(k, string(raw)); e != nil {
		return 0, reverse(len(from), e)
	}
	return len(from), nil
}
func (s *Server) treeCompare(ctx context.Context, p personalInput) (any, error) {
	s.fileChange.Lock()
	defer s.fileChange.Unlock()
	a, e := s.localRoot(p.Mount, len(p.Paths) > 0)
	if e != nil {
		return nil, e
	}
	b, e := s.localRoot(p.Destination, len(p.Paths) > 0)
	if e != nil {
		return nil, e
	}
	left, e := s.filePath(a, p.Path)
	if e != nil {
		return nil, e
	}
	right, e := s.filePath(b, p.Target)
	if e != nil {
		return nil, e
	}
	if pathUnder(left, right) || pathUnder(right, left) {
		return nil, errors.New("比较目录不能重叠")
	}
	index := func(m *store.Mount, d string) (map[string]string, error) {
		files := map[string]string{}
		e := s.walkFiles(ctx, m, d, p.Recursive, func(n, f string, _ os.FileInfo) error { files[n] = f; return nil })
		return files, e
	}
	l, e := index(a, p.Path)
	if e != nil {
		return nil, e
	}
	r, e := index(b, p.Target)
	if e != nil {
		return nil, e
	}
	res := map[string]string{}
	for n := range r {
		res[n] = "仅右侧"
	}
	for n, f := range l {
		if rf, ok := r[n]; ok {
			x, e := fileDigest(ctx, f)
			if e != nil {
				return nil, e
			}
			y, e := fileDigest(ctx, rf)
			if e != nil {
				return nil, e
			}
			if x == y {
				delete(res, n)
			} else {
				res[n] = "内容不同"
			}
		} else {
			res[n] = "仅左侧"
		}
	}
	if len(p.Paths) > 0 {
		if len(p.Paths) > 500 || len(p.Paths) != len(p.Names) {
			return nil, errors.New("请重新比较目录")
		}
		for i, n := range p.Paths {
			if (res[n] != "仅左侧" && res[n] != "仅右侧") || res[n] != p.Names[i] {
				return nil, errors.New("目录已变更，请重新比较")
			}
		}
		for _, n := range p.Paths {
			src, dst, base := l[n], b, p.Target
			if res[n] == "仅右侧" {
				src, dst, base = r[n], a, p.Path
			}
			to, e := s.filePath(dst, path.Join(base, n))
			if e != nil {
				return nil, e
			}
			root, e := os.OpenRoot(dst.Path)
			if e != nil {
				return nil, e
			}
			e = root.MkdirAll(path.Dir(path.Join(base, n)), 0750)
			root.Close()
			if e != nil {
				return nil, e
			}
			if e = fsops.CopyPath(ctx, src, to, 0, nil); e != nil {
				return nil, e
			}
			res[n] = "已补齐"
		}
	}
	return res, nil
}
func (s *Server) fileTools(ctx context.Context, p personalInput) (any, error) {
	switch p.Action {
	case "baseline", "manifest", "results", "patrol":
		return s.inspectFiles(ctx, p, false)
	case "metadata":
		if p.Name != "" {
			if len(p.Name) > 2048 || len(p.Value) > 65536 || !slices.ContainsFunc([]string{"hd:cover:", "hd:mark:", "hd:queries", "hd:tabs", "hd:smart:"}, func(k string) bool { return strings.HasPrefix(p.Name, k) }) {
				return nil, errors.New("标记无效")
			}
			if p.Value == "" {
				_, e := s.fsDB.SQL.ExecContext(ctx, "DELETE FROM ops_meta WHERE k=?", p.Name)
				return true, e
			}
			_, e := s.fsDB.SQL.ExecContext(ctx, "INSERT OR REPLACE INTO ops_meta VALUES(?,?)", p.Name, p.Value)
			return true, e
		}
		rows, e := s.fsDB.Reader().QueryContext(ctx, "SELECT k,v FROM ops_meta ORDER BY rowid DESC LIMIT 20000")
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var k, v string
			if e = rows.Scan(&k, &v); e != nil {
				return nil, e
			}
			out[k] = v
		}
		return out, rows.Err()
	case "mirror":
		return s.treeCompare(ctx, p)
	case "smart":
		m, e := s.localRoot(p.Mount, false)
		if e != nil {
			return nil, e
		}
		db := s.fsServer.Indexer.SearchDB()
		if db == nil {
			return nil, errors.New("文件索引未就绪")
		}
		rows, e := db.Reader().QueryContext(ctx, "SELECT rel_path,size,mtime FROM file_entries WHERE mount_id=? AND is_dir=0 AND instr(lower(rel_path),lower(?))>0 AND size>=? AND (?=0 OR size<=?) AND mtime>=? AND (?='' OR lower(ltrim(ext,'.'))=lower(?)) ORDER BY mtime DESC LIMIT 500", p.Mount, p.Query, p.Min, p.Max, p.Max, p.Since, p.Format, p.Format)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		list := []contentHit{}
		for rows.Next() {
			var h contentHit
			if rows.Scan(&h.Path, &h.Size, &h.Modified) != nil {
				continue
			}
			f, e := s.filePath(m, h.Path)
			if e == nil && plainFile(f) {
				list = append(list, h)
			}
		}
		return list, rows.Err()
	case "undoMove", "organize":
		m, e := s.localRoot(p.Mount, true)
		if e != nil {
			return nil, e
		}
		if p.Action == "undoMove" {
			return s.moveFiles(ctx, m, nil, nil, true)
		}
		if p.Format == "" || strings.ContainsAny(p.Format, "./\\") || !fs.ValidPath(p.Target) || strings.Contains(p.Target, "/") || strings.HasPrefix(p.Target, ".") {
			return nil, errors.New("请指定扩展名及子目录")
		}
		var names []string
		e = s.walkFiles(ctx, m, p.Path, false, func(n, f string, info os.FileInfo) error {
			if strings.EqualFold(path.Ext(n), "."+p.Format) && time.Since(info.ModTime()) > 15*time.Minute {
				names = append(names, path.Join(p.Path, n))
			}
			return nil
		})
		if e != nil {
			return nil, e
		}
		sort.Strings(names)
		if p.Value != "APPLY" {
			return names, nil
		}
		if !slices.Equal(names, p.Paths) {
			return nil, errors.New("列表已变化，请重新预演")
		}
		var to []string
		for _, f := range names {
			to = append(to, path.Join(p.Path, p.Target, path.Base(f)))
		}
		return s.moveFiles(ctx, m, names, to, false)
	}
	return nil, errors.New("未识别的文件工具")
}
