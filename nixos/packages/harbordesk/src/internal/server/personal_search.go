package server

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"github.com/nwaples/rardecode/v2"
	"harbordesk/internal/fileshelf/fsops"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const textLimit = 256 << 10

type contentHit struct {
	Path, Snippet  string
	Page           int
	Size, Modified int64
}

func allowedText(rel, exclude string) bool {
	for _, part := range strings.Split(strings.ToLower(rel), "/") {
		if strings.HasPrefix(part, ".") || strings.Contains(part, "secret") || strings.Contains(part, "password") || strings.Contains(part, "credential") {
			return false
		}
		switch part {
		case "appdata", "backups", "cache", "docker", "system", "config", "private", "node_modules", "keys":
			return false
		}
	}
	for _, p := range strings.Split(exclude, "\n") {
		if p = strings.Trim(strings.TrimSpace(p), "/"); p != "" && (rel == p || strings.HasPrefix(rel, p+"/")) {
			return false
		}
	}
	return true
}
func extractBody(ctx context.Context, f *os.File, rel string, size int64) (string, error) {
	ext := strings.ToLower(path.Ext(rel))
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var b strings.Builder
	switch ext {
	case ".zip", ".docx", ".pptx", ".xlsx":
		z, e := zip.NewReader(f, size)
		if e != nil {
			return "", e
		}
		budget := int64(12 << 20)
		for i, ent := range z.File {
			if i >= 3000 || budget <= 0 || b.Len() >= textLimit || ctx.Err() != nil {
				break
			}
			n := ent.Name
			if ext == ".zip" {
				b.WriteString(n + "\n")
				continue
			}
			if !(ext == ".docx" && n == "word/document.xml" || ext == ".pptx" && strings.HasPrefix(n, "ppt/slides/slide") || ext == ".xlsx" && (n == "xl/sharedStrings.xml" || strings.HasPrefix(n, "xl/worksheets/sheet"))) {
				continue
			}
			if ent.UncompressedSize64 > uint64(budget) {
				continue
			}
			budget -= int64(ent.UncompressedSize64)
			r, e := ent.Open()
			if e != nil {
				continue
			}
			if b.Len() > 0 && ext == ".pptx" {
				b.WriteByte('\f')
			}
			dec := xml.NewDecoder(io.LimitReader(r, 12<<20))
			for b.Len() < textLimit {
				tok, e := dec.Token()
				if e != nil {
					break
				}
				if t, ok := tok.(xml.CharData); ok {
					b.Write(t)
					b.WriteByte(' ')
				}
			}
			r.Close()
		}
	case ".rar":
		rr, e := rardecode.NewReader(f, rardecode.MaxDictionarySize(64<<20))
		if e != nil {
			return "", e
		}
		var total int64
		for i := 0; i < 1000 && ctx.Err() == nil; i++ {
			h, e := rr.Next()
			if e != nil || h.UnPackedSize < 0 {
				break
			}
			b.WriteString(h.Name + "\n")
			total += h.UnPackedSize
			if total > 32<<20 || b.Len() > textLimit {
				break
			}
		}
	case ".pdf", ".png", ".jpg", ".jpeg", ".webp":
		binName := "pdftotext"
		binArgs := []string{"-l", "100", "-", "-"}
		if ext != ".pdf" {
			binName = "tesseract"
			binArgs = []string{"stdin", "stdout", "-l", "chi_sim+eng"}
		}
		wName, wArgs := wrapThrottledCommand(ThrottlePolicy{BgNice: true}, binName, binArgs)
		cmd := exec.CommandContext(ctx, wName, wArgs...)
		var out limitedBuf
		cmd.Stdin = f
		cmd.Stdout = &out
		cmd.Env = append(currentSanitizedEnv(), "OMP_THREAD_LIMIT=1")
		if e := cmd.Run(); e != nil {
			return "", e
		}
		if ext == ".pdf" && strings.TrimSpace(out.buf.String()) == "" {
			// Rasterize at most three scanned pages at a bounded resolution.
			for page := 1; page <= 3; page++ {
				if _, e := f.Seek(0, io.SeekStart); e != nil {
					return "", e
				}
				n := strconv.Itoa(page)
				rName, rArgs := wrapThrottledCommand(ThrottlePolicy{BgNice: true}, "pdftoppm", []string{"-f", n, "-l", n, "-scale-to", "1500", "-gray", "-singlefile", "-"})
				render := exec.CommandContext(ctx, rName, rArgs...)
				var pixels limitedBuf
				render.Stdin = f
				render.Stdout = &pixels
				if e := render.Run(); e != nil || pixels.buf.Len() == 0 {
					if page == 1 {
						return "", errors.New("扫描页转换失败")
					}
					break
				}
				oName, oArgs := wrapThrottledCommand(ThrottlePolicy{BgNice: true}, "tesseract", []string{"stdin", "stdout", "-l", "chi_sim+eng"})
				ocr := exec.CommandContext(ctx, oName, oArgs...)
				ocr.Env = append(currentSanitizedEnv(), "OMP_THREAD_LIMIT=1")
				ocr.Stdin = &pixels.buf
				ocr.Stdout = &out
				if page > 1 {
					out.buf.WriteByte('\f')
				}
				if e := ocr.Run(); e != nil {
					return "", e
				}
			}
		}
		b.Write(out.buf.Bytes())
	default:
		data, e := io.ReadAll(io.LimitReader(f, textLimit))
		if e != nil {
			return "", e
		}
		b.Write(data)
	}
	body := b.String()
	if len(body) > textLimit {
		body = body[:textLimit]
	}
	return strings.ToValidUTF8(body, " "), nil
}
func (s *Server) autoIndex(ctx context.Context) {
	if !s.patrolBusy.TryLock() {
		return
	}
	defer s.patrolBusy.Unlock()
	id, _ := strconv.ParseInt(s.pref("autoIndex"), 10, 64)
	if id <= 0 {
		return
	}
	m, e := s.fsDB.GetMountByID(id)
	if e != nil || m == nil {
		return
	}
	for _, sleep := range s.sleepingMounts(ctx) {
		if pathUnder(m.Path, sleep) {
			return
		}
	}
	raw, _ := os.ReadFile("/proc/loadavg")
	if fields := strings.Fields(string(raw)); len(fields) > 0 {
		if load, _ := strconv.ParseFloat(fields[0], 64); load > 1 {
			return
		}
	}
	_, _ = s.personalSearch(ctx, personalInput{Action: "index", Mount: id})
}
func (s *Server) personalSearch(ctx context.Context, p personalInput) (any, error) {
	if !s.indexBusy.TryLock() {
		return nil, errors.New("正文索引正在运行，请稍后再试")
	}
	defer s.indexBusy.Unlock()
	m, e := s.localRoot(p.Mount, false)
	if e != nil {
		return nil, e
	}
	db := s.fsServer.Indexer.SearchDB().SQL
	_, e = db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS personal_text(id INTEGER PRIMARY KEY,root TEXT,mtime INTEGER,size INTEGER,body TEXT,FOREIGN KEY(id) REFERENCES file_entries(id) ON DELETE CASCADE);CREATE VIRTUAL TABLE IF NOT EXISTS personal_fts USING fts5(body,content='personal_text',content_rowid='id',tokenize='trigram');CREATE TRIGGER IF NOT EXISTS pt_add AFTER INSERT ON personal_text BEGIN INSERT INTO personal_fts(rowid,body) VALUES(new.id,new.body);END;CREATE TRIGGER IF NOT EXISTS pt_del AFTER DELETE ON personal_text BEGIN INSERT INTO personal_fts(personal_fts,rowid,body) VALUES('delete',old.id,old.body);END;CREATE TRIGGER IF NOT EXISTS pt_mod AFTER UPDATE ON personal_text BEGIN INSERT INTO personal_fts(personal_fts,rowid,body) VALUES('delete',old.id,old.body);INSERT INTO personal_fts(rowid,body) VALUES(new.id,new.body);END;")
	if e != nil {
		return nil, e
	}
	key := fmt.Sprint("exclude:", p.Mount)
	if p.Action == "index" && p.Format == "settings" {
		if e = s.setPref(key, p.Value); e != nil {
			return nil, e
		}
		if _, e = db.ExecContext(ctx, "DELETE FROM personal_text WHERE root=?", m.Path); e != nil {
			return nil, e
		}
		id := ""
		if p.Name == "on" {
			id = fmt.Sprint(p.Mount)
		}
		return true, s.setPref("autoIndex", id)
	}
	exclude := s.pref(key)
	if p.Action == "index" {
		_, _ = db.ExecContext(ctx, "DELETE FROM personal_text WHERE id NOT IN (SELECT id FROM file_entries)")
		rows, e := db.QueryContext(ctx, "SELECT e.id,e.rel_path,e.size,e.mtime FROM file_entries e LEFT JOIN personal_text t ON t.id=e.id WHERE e.mount_id=? AND e.is_dir=0 AND e.size BETWEEN 1 AND 33554432 AND lower(ltrim(e.ext,'.')) IN ('txt','md','srt','vtt','ass','docx','pptx','xlsx','zip','rar','pdf','jpg','jpeg','png','webp') AND (t.id IS NULL OR t.root<>? OR t.mtime<>e.mtime OR t.size<>e.size) ORDER BY e.id LIMIT 32", p.Mount, m.Path)
		if e != nil {
			return nil, e
		}
		type item struct {
			id, size, mtime int64
			rel             string
		}
		var batch []item
		for rows.Next() {
			var v item
			if rows.Scan(&v.id, &v.rel, &v.size, &v.mtime) == nil {
				batch = append(batch, v)
			}
		}
		rows.Close()
		root, e := os.OpenRoot(m.Path)
		if e != nil {
			return nil, e
		}
		defer root.Close()
		done, failed := 0, 0
		for _, v := range batch {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			body := ""
			full, _, err := fsops.SafeJoin(m.Path, v.rel)
			if err == nil && allowedText(v.rel, exclude) && !s.fsServer.Indexer.SkipLocal(full) {
				if info, e := root.Stat(v.rel); e == nil && info.Mode().IsRegular() && info.Size() == v.size && info.ModTime().Unix() == v.mtime {
					if f, e := root.Open(v.rel); e == nil {
						body, err = extractBody(ctx, f, v.rel, v.size)
						f.Close()
						if err != nil {
							failed++
						} else {
							done++
						}
					}
				}
			}
			if _, e = db.ExecContext(ctx, "INSERT INTO personal_text VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET root=excluded.root,mtime=excluded.mtime,size=excluded.size,body=excluded.body", v.id, m.Path, v.mtime, v.size, body); e != nil {
				return nil, e
			}
		}
		return fmt.Sprintf("本批索引 %d，解析失败 %d，跳过 %d", done, failed, len(batch)-done-failed), nil
	}
	q := strings.TrimSpace(p.Query)
	if q == "" || len(q) > 256 {
		return nil, errors.New("请输入检索内容")
	}
	predicate := "instr(lower(t.body),lower(?))>0"
	match := q
	if utf8.RuneCountInString(q) >= 3 {
		predicate = "t.id IN (SELECT rowid FROM personal_fts WHERE personal_fts MATCH ?)"
		match = "\"" + strings.ReplaceAll(q, "\"", "\"\"") + "\""
	}
	rows, e := db.QueryContext(ctx, "SELECT e.rel_path,e.size,e.mtime,t.body FROM personal_text t JOIN file_entries e ON e.id=t.id AND t.size=e.size AND t.mtime=e.mtime WHERE e.mount_id=? AND t.root=? AND e.mtime>=? AND e.size>=? AND (?=0 OR e.size<=?) AND (?='' OR lower(ltrim(e.ext,'.'))=?) AND "+predicate+" LIMIT 100", p.Mount, m.Path, p.Since, p.Min, p.Max, p.Max, p.Format, strings.ToLower(p.Format), match)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	hits := []contentHit{}
	for rows.Next() {
		var hit contentHit
		var b string
		if rows.Scan(&hit.Path, &hit.Size, &hit.Modified, &b) != nil || !allowedText(hit.Path, exclude) {
			continue
		}
		full, _, err := fsops.SafeJoin(m.Path, hit.Path)
		if err != nil || s.fsServer.Indexer.SkipLocal(full) {
			continue
		}
		info, e := os.Stat(full)
		if e != nil || !info.Mode().IsRegular() || info.Size() != hit.Size || info.ModTime().Unix() != hit.Modified {
			continue
		}
		i := strings.Index(strings.ToLower(b), strings.ToLower(q))
		if i < 0 || i > len(b) {
			continue
		}
		hit.Page = 1 + strings.Count(b[:i], "\f")
		start, end := max(0, i-100), min(len(b), i+len(q)+160)
		for start < i && !utf8.RuneStart(b[start]) {
			start++
		}
		hit.Snippet = strings.ToValidUTF8(b[start:end], "")
		hits = append(hits, hit)
	}
	return hits, rows.Err()
}
