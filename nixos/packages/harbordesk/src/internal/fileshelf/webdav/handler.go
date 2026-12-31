package webdav

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	xwebdav "golang.org/x/net/webdav"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/smbclient"
	"harbordesk/internal/fileshelf/storage"
	"harbordesk/internal/fileshelf/store"
)

const (
	webdavAuthCacheTTL     = 60 * time.Second
	webdavAuthCacheMaxSize = 512
	webdavFreeCheckStep    = 16 << 20 // re-check free space every 16 MiB on chunked PUT
)

var minWebDAVFreeReserve uint64 = 256 << 20 // 256 MiB safety margin

func checkWebDAVFreeSpace(dir string, needed uint64) error {
	ds := fsops.StatDisk(dir)
	if ds.Total == 0 {
		return nil
	}
	if ds.Free < minWebDAVFreeReserve || ds.Free-minWebDAVFreeReserve < needed {
		return fsops.ErrInsufficientSpace
	}
	return nil
}

type cachedAuthEntry struct {
	userID  int64
	expires time.Time
}

// IndexHooks allows callers to keep the search index in sync with WebDAV mutations.
type IndexHooks struct {
	OnUpsert func(ctx context.Context, mount *store.Mount, relPath string, isDir bool, size, mtime int64)
	OnDelete func(mountID int64, relPath string)
	OnRename func(ctx context.Context, srcMount *store.Mount, srcRel string, dstMount *store.Mount, dstRel string)
}

type Server struct {
	db             *store.DB
	authSvc        *auth.Service
	storage        *storage.Manager
	lockSys        xwebdav.LockSystem
	attempts       *auth.AttemptLimiter
	Hooks          IndexHooks
	cacheMu        sync.Mutex
	authCache      map[string]cachedAuthEntry
	authGeneration map[int64]uint64
}

func New(db *store.DB, authSvc *auth.Service, st *storage.Manager, attempts *auth.AttemptLimiter) *Server {
	return &Server{
		db:             db,
		authSvc:        authSvc,
		storage:        st,
		lockSys:        xwebdav.NewMemLS(),
		attempts:       attempts,
		authCache:      make(map[string]cachedAuthEntry),
		authGeneration: make(map[int64]uint64),
	}
}

func (s *Server) authCacheKey(username, password string, tokenVersion int64) string {
	mac := hmac.New(sha256.New, s.authSvc.Secret)
	fmt.Fprintf(mac, "%d:%s\x00%d:%s\x00%d", len(username), username, len(password), password, tokenVersion)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) authenticateWebDAV(username, password string) (*store.User, error) {
	u, err := s.db.GetUserByUsername(username)
	if err != nil {
		return nil, err
	}
	if u == nil {
		// Delegate dummy bcrypt compare to avoid timing oracle on missing users.
		return s.authSvc.AuthenticateBasic(username, password)
	}
	key := s.authCacheKey(username, password, u.TokenVersion)
	now := time.Now()
	hit, generation := s.cacheCheck(key, u.ID, now)
	if !hit {
		ok := false
		if u.TOTPEnabled {
			// Enforce revocable WebDAV app passwords when TOTP 2FA is enabled.
			hashes, herr := s.db.ListWebDAVAppPasswordHashes(u.ID)
			if herr != nil {
				return nil, herr
			}
			cand := auth.HashWebDAVAppPassword(password)
			for _, row := range hashes {
				if hmac.Equal([]byte(row.Hash), []byte(cand)) {
					ok = true
					s.db.TouchWebDAVAppPassword(row.ID)
					break
				}
			}
		} else {
			ok = auth.CheckPassword(u.PasswordHash, password)
		}
		if !ok {
			return nil, nil
		}
		if !s.cacheStore(key, u.ID, now, generation) {
			return nil, nil
		}
	}
	return u, nil
}

func (s *Server) cacheCheck(key string, userID int64, now time.Time) (bool, uint64) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if entry, ok := s.authCache[key]; ok {
		if entry.userID == userID && now.Before(entry.expires) {
			return true, s.authGeneration[userID]
		}
		delete(s.authCache, key)
	}
	return false, s.authGeneration[userID]
}

func (s *Server) cacheStore(key string, userID int64, now time.Time, generation uint64) bool {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.authGeneration[userID] != generation {
		return false
	}
	if len(s.authCache) >= webdavAuthCacheMaxSize {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range s.authCache {
			if !now.Before(v.expires) {
				delete(s.authCache, k)
				continue
			}
			if oldestKey == "" || v.expires.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expires
			}
		}
		if len(s.authCache) >= webdavAuthCacheMaxSize && oldestKey != "" {
			delete(s.authCache, oldestKey)
		}
	}
	s.authCache[key] = cachedAuthEntry{userID: userID, expires: now.Add(webdavAuthCacheTTL)}
	return true
}

// InvalidateUser removes all cached WebDAV credentials belonging to userID immediately.
func (s *Server) InvalidateUser(userID int64) {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	if s.authGeneration == nil {
		s.authGeneration = make(map[int64]uint64)
	}
	s.authGeneration[userID]++
	for k, v := range s.authCache {
		if v.userID == userID {
			delete(s.authCache, k)
		}
	}
	s.cacheMu.Unlock()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="FileShelf WebDAV"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.attempts.AllowFailure(r, user) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "认证失败次数过多，请稍后重试", http.StatusTooManyRequests)
		return
	}
	if allowed, _ := s.attempts.AllowAccount("webdav", user); !allowed {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "账号认证失败次数过多，请稍后重试", http.StatusTooManyRequests)
		return
	}
	u, err := s.authenticateWebDAV(user, pass)
	if err != nil {
		http.Error(w, "Authentication backend error", http.StatusInternalServerError)
		return
	}
	if u == nil {
		s.attempts.Failed(r, user)
		s.attempts.RecordAccountFailure("webdav", user)
		w.Header().Set("WWW-Authenticate", `Basic realm="FileShelf WebDAV"`)
		http.Error(w, "Invalid credentials", http.StatusUnauthorized)
		return
	}
	s.attempts.ResetAccountFailure("webdav", user)

	access := s.authSvc.AccessFor(u)
	v := &virtualFS{db: s.db, storage: s.storage, access: access, hooks: s.Hooks, metadataOnly: r.Method == "PROPFIND", copying: r.Method == "COPY"}
	if r.Method == http.MethodPut {
		v.put = true
		v.length = r.ContentLength
		// Let stagedPut.ReadFrom observe both read and write failures in io.Copy.
		r.Body = struct{ io.ReadCloser }{r.Body}
	}
	if r.Method == "COPY" || r.Method == "MOVE" {
		if code := v.checkDestination(r); code != 0 {
			http.Error(w, http.StatusText(code), code)
			return
		}
		// x/net/webdav otherwise removes the destination before attempting the operation.
		r.Header.Set("Overwrite", "F")
	}

	// Resolve 115 files before handing directory operations to xwebdav.
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		trimmed := strings.TrimPrefix(path.Clean(r.URL.Path), "/dav")
		trimmed = strings.TrimPrefix(trimmed, "/")
		if parts := strings.SplitN(trimmed, "/", 2); len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			if m, err := s.db.GetMountBySlug(parts[0]); err == nil && m != nil && m.Kind == store.MountKind115 {
				rel := fsops.NormalizeRel(parts[1])
				if !auth.CanRead(access.Level(m, rel)) {
					http.Error(w, "无权访问该文件", http.StatusForbidden)
					return
				}
				st, statErr := s.storage.Stat(r.Context(), m, rel)
				if errors.Is(statErr, os.ErrNotExist) {
					http.NotFound(w, r)
					return
				}
				if statErr != nil {
					http.Error(w, "无法获取 115 文件信息", http.StatusBadGateway)
					return
				}
				if !st.IsDir {
					target, resolveErr := s.storage.ResolveDownload(r.Context(), m, rel, r.UserAgent(), false)
					if resolveErr != nil {
						http.Error(w, "无法获取 115 下载地址", http.StatusBadGateway)
						return
					}
					storage.SetDownloadHeaders(w, path.Base(r.URL.Path), "", false)
					s.storage.ServeDownload(w, r, target, false)
					return
				}
			}
		}
		storage.SetDownloadHeaders(w, path.Base(r.URL.Path), "", false)
	}

	h := &xwebdav.Handler{
		Prefix:     "/dav",
		FileSystem: v,
		LockSystem: s.lockSys,
	}
	h.ServeHTTP(w, r)
}

type virtualFS struct {
	db           *store.DB
	access       auth.Access
	storage      *storage.Manager
	hooks        IndexHooks
	copying      bool
	put          bool
	length       int64
	metadataOnly bool
}

func (v *virtualFS) checkDestination(r *http.Request) int {
	dest, err := url.Parse(r.Header.Get("Destination"))
	if err != nil || !strings.HasPrefix(dest.Path, "/dav/") || (dest.Host != "" && !strings.EqualFold(dest.Host, r.Host)) {
		return http.StatusBadRequest
	}
	src, srel, sfull, _, err := v.resolve(strings.TrimPrefix(r.URL.Path, "/dav"))
	if err != nil || srel == "" || !v.access.AllowTree(src, srel, r.Method == "MOVE") {
		return http.StatusForbidden
	}
	dst, drel, dfull, _, err := v.resolve(strings.TrimPrefix(dest.Path, "/dav"))
	if err != nil || drel == "" || !v.access.AllowTree(dst, drel, true) {
		return http.StatusForbidden
	}
	if sfull != "" && dfull != "" {
		if err := fsops.CheckCopyDestination(sfull, dfull); err != nil {
			return http.StatusConflict
		}
		if _, err := os.Lstat(dfull); err == nil {
			return http.StatusPreconditionFailed
		} else if !os.IsNotExist(err) {
			return http.StatusConflict
		}
	} else if r.Method != "MOVE" || src.ID != dst.ID || path.Dir(srel) != path.Dir(drel) {
		return http.StatusMethodNotAllowed
	}
	return 0
}

func (v *virtualFS) resolve(name string) (mount *store.Mount, relPath string, fullPath string, isRoot bool, err error) {
	clean := path.Clean("/" + strings.TrimSpace(name))
	if clean == "/" {
		return nil, "", "", true, nil
	}
	trimmed := strings.TrimPrefix(clean, "/")
	parts := strings.SplitN(trimmed, "/", 2)
	slug := parts[0]
	if len(parts) == 2 {
		relPath = parts[1]
	}
	m, err := v.db.GetMountBySlug(slug)
	if err != nil || m == nil {
		return nil, "", "", false, os.ErrNotExist
	}
	if m.Kind == store.MountKindLocal || m.Kind == "" {
		full, normRel, err := fsops.SafeJoin(m.Path, relPath)
		if err != nil {
			return nil, "", "", false, os.ErrPermission
		}
		return m, normRel, full, false, nil
	}
	relPath = fsops.NormalizeRel(relPath)
	if strings.EqualFold(strings.SplitN(relPath, "/", 2)[0], fsops.TrashDirName) {
		return nil, "", "", false, os.ErrPermission
	}
	return m, relPath, "", false, nil
}

func (v *virtualFS) accessibleMounts() ([]store.Mount, error) {
	mounts, err := v.db.ListMounts()
	if err != nil {
		return nil, err
	}
	var out []store.Mount
	for _, m := range mounts {
		if auth.CanRead(v.access.Level(&m, "")) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (v *virtualFS) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	m, rel, full, isRoot, err := v.resolve(name)
	if err != nil {
		return err
	}
	if isRoot || rel == "" {
		return os.ErrPermission
	}
	if !auth.CanWrite(v.access.Level(m, rel)) {
		return os.ErrPermission
	}
	if m.Kind == store.MountKindLocal || m.Kind == "" {
		if err := os.Mkdir(full, perm); err != nil {
			return err
		}
		if v.hooks.OnUpsert != nil {
			v.hooks.OnUpsert(ctx, m, rel, true, 0, time.Now().Unix())
		}
		return nil
	}
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	_, err = v.storage.Mkdir(ctx, m, parent, path.Base(rel))
	if err == nil && v.hooks.OnUpsert != nil {
		v.hooks.OnUpsert(ctx, m, rel, true, 0, time.Now().Unix())
	}
	return err
}

func (v *virtualFS) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (xwebdav.File, error) {
	m, rel, full, isRoot, err := v.resolve(name)
	if err != nil {
		return nil, err
	}
	if isRoot {
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC) != 0 {
			return nil, os.ErrPermission
		}
		mounts, err := v.accessibleMounts()
		if err != nil {
			return nil, err
		}
		infos := make([]os.FileInfo, 0, len(mounts))
		for _, mt := range mounts {
			infos = append(infos, virtualInfo{name: mt.Slug, isDir: true, modTime: mt.CreatedAt})
		}
		return &virtualDirFile{info: virtualInfo{name: "/", isDir: true}, children: infos}, nil
	}

	lvl := v.access.Level(m, rel)
	writing := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0
	if writing && !auth.CanWrite(lvl) {
		return nil, os.ErrPermission
	}
	if !auth.CanRead(lvl) {
		return nil, os.ErrPermission
	}

	if m.Kind == store.MountKindLocal || m.Kind == "" {
		if writing && (v.put || v.copying) {
			if rel == "" {
				return nil, os.ErrPermission
			}
			mode := os.FileMode(0644)
			existing, err := os.Lstat(full)
			if err == nil {
				if v.copying || existing.Mode()&os.ModeSymlink != 0 || !existing.Mode().IsRegular() {
					if v.copying {
						return nil, os.ErrExist
					}
					return nil, os.ErrPermission
				}
				mode = existing.Mode().Perm()
			} else if !os.IsNotExist(err) {
				return nil, err
			}
			needed := uint64(0)
			if v.length > 0 {
				needed = uint64(v.length)
			}
			if err := checkWebDAVFreeSpace(filepath.Dir(full), needed); err != nil {
				return nil, err
			}
			tmp, err := os.CreateTemp(filepath.Dir(full), ".fileshelf-dav-*")
			if err != nil {
				return nil, err
			}
			var onComplete func(size, mtime int64)
			if v.hooks.OnUpsert != nil {
				mc := *m
				relCopy := rel
				onComplete = func(size, mtime int64) {
					v.hooks.OnUpsert(ctx, &mc, relCopy, false, size, mtime)
				}
			}
			length := v.length
			if v.copying {
				length = -1
			}
			return &stagedPut{File: tmp, ctx: ctx, mountRoot: m.Path, rel: rel, dest: full, mode: mode, length: length, exclusive: existing == nil || v.copying, onComplete: onComplete}, nil
		}
		f, err := os.OpenFile(full, flag, perm)
		if err != nil {
			return nil, err
		}
		return &localFile{File: f, visible: func(info os.FileInfo) bool {
			return info.Mode()&os.ModeSymlink == 0 && !strings.EqualFold(info.Name(), fsops.TrashDirName) && auth.CanRead(v.access.Level(m, path.Join(rel, info.Name())))
		}}, nil
	}

	// Remote mounts (115 / SMB): directories & read streams
	if !writing {
		st, err := v.storage.Stat(ctx, m, rel)
		if err != nil {
			return nil, os.ErrNotExist
		}
		if st.IsDir {
			list, err := v.storage.ListDir(ctx, m, rel, false)
			if err != nil {
				return nil, err
			}
			infos := make([]os.FileInfo, 0, len(list))
			for _, it := range list {
				if !auth.CanRead(v.access.Level(m, it.RelPath)) {
					continue
				}
				infos = append(infos, virtualInfo{name: it.Name, size: it.Size, isDir: it.IsDir, modTime: it.ModTime})
			}
			dname := st.Name
			if rel == "" {
				dname = m.Slug
			}
			return &virtualDirFile{info: virtualInfo{name: dname, isDir: true, modTime: st.ModTime}, children: infos}, nil
		}
		// xwebdav opens each file to read PROPFIND properties. Only that
		// method can use a metadata-only file, never a GET or COPY.
		if v.metadataOnly {
			return &virtualDirFile{info: virtualInfo{name: st.Name, size: st.Size, modTime: st.ModTime}}, nil
		}
		if m.Kind == store.MountKindSMB {
			f, _, err := smbclient.OpenReadStream(ctx, m.ParseSMBConfig(), rel)
			if err != nil {
				return nil, err
			}
			return &smbWebDAVFile{OwnedFile: f}, nil
		}
		// 115 files must be served by the GET fast path above. Returning a
		// zero-byte virtual file makes WebDAV clients overwrite good copies.
		return nil, errors.New("115 文件请通过 GET 直链访问")
	}

	return nil, os.ErrPermission
}

func (v *virtualFS) RemoveAll(ctx context.Context, name string) error {
	m, rel, full, isRoot, err := v.resolve(name)
	if err != nil {
		return err
	}
	if isRoot || rel == "" {
		return os.ErrPermission
	}
	if !v.access.AllowTree(m, rel, true) {
		return os.ErrPermission
	}
	if m.Kind == store.MountKindLocal || m.Kind == "" {
		if err := os.RemoveAll(full); err != nil {
			return err
		}
		if v.hooks.OnDelete != nil {
			v.hooks.OnDelete(m.ID, rel)
		}
		return nil
	}
	if err := v.storage.DeleteRemote(ctx, m, rel); err != nil {
		return err
	}
	if v.hooks.OnDelete != nil {
		v.hooks.OnDelete(m.ID, rel)
	}
	return nil
}

func (v *virtualFS) Rename(ctx context.Context, oldName, newName string) error {
	m1, rel1, full1, r1, err := v.resolve(oldName)
	if err != nil {
		return err
	}
	m2, rel2, full2, r2, err := v.resolve(newName)
	if err != nil {
		return err
	}
	if r1 || r2 || rel1 == "" || rel2 == "" {
		return os.ErrPermission
	}
	if !v.access.AllowTree(m1, rel1, true) || !v.access.AllowTree(m2, rel2, true) {
		return os.ErrPermission
	}
	if (m1.Kind == store.MountKindLocal || m1.Kind == "") && (m2.Kind == store.MountKindLocal || m2.Kind == "") {
		if err := fsops.MovePath(ctx, full1, full2, 0, nil); err != nil {
			return err
		}
		if v.hooks.OnRename != nil {
			v.hooks.OnRename(ctx, m1, rel1, m2, rel2)
		}
		return nil
	}
	if m1.ID == m2.ID && path.Dir(rel1) == path.Dir(rel2) {
		_, err := v.storage.Rename(ctx, m1, rel1, path.Base(rel2))
		if err == nil && v.hooks.OnRename != nil {
			v.hooks.OnRename(ctx, m1, rel1, m2, rel2)
		}
		return err
	}
	return os.ErrPermission
}

func (v *virtualFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	m, rel, full, isRoot, err := v.resolve(name)
	if err != nil {
		return nil, err
	}
	if isRoot {
		return virtualInfo{name: "/", isDir: true}, nil
	}
	if !auth.CanRead(v.access.Level(m, rel)) {
		return nil, os.ErrPermission
	}
	if m.Kind == store.MountKindLocal || m.Kind == "" {
		info, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		if rel == "" {
			return virtualInfo{name: m.Slug, isDir: true, modTime: info.ModTime()}, nil
		}
		return info, nil
	}
	st, err := v.storage.Stat(ctx, m, rel)
	if err != nil {
		return nil, os.ErrNotExist
	}
	nm := st.Name
	if rel == "" {
		nm = m.Slug
	}
	return virtualInfo{name: nm, size: st.Size, isDir: st.IsDir, modTime: st.ModTime}, nil
}

// x/net/webdav always closes a PUT file, even when io.Copy fails.
type stagedPut struct {
	*os.File
	ctx                 context.Context
	mountRoot           string
	rel                 string
	dest                string
	mode                os.FileMode
	length              int64
	written             int64
	exclusive, complete bool
	onComplete          func(size, mtime int64)
}

func (f *stagedPut) ReadFrom(src io.Reader) (int64, error) {
	buf := make([]byte, 32*1024)
	dir := filepath.Dir(f.dest)
	var total int64
	var nextCheck int64 = webdavFreeCheckStep
	for {
		nr, rerr := src.Read(buf)
		if nr > 0 {
			if total+int64(nr) >= nextCheck {
				if serr := checkWebDAVFreeSpace(dir, uint64(nr)); serr != nil {
					f.written = total
					return total, serr
				}
				nextCheck = total + int64(nr) + webdavFreeCheckStep
			}
			nw, werr := f.File.Write(buf[:nr])
			total += int64(nw)
			if werr != nil {
				f.written = total
				return total, werr
			}
			if nw != nr {
				f.written = total
				return total, io.ErrShortWrite
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.written = total
			return total, rerr
		}
	}
	f.written = total
	if f.length >= 0 && total != f.length {
		return total, io.ErrUnexpectedEOF
	}
	f.complete = true
	return total, nil
}

func (f *stagedPut) Close() error {
	defer os.Remove(f.Name())
	if !f.complete {
		return errors.Join(io.ErrUnexpectedEOF, f.File.Close())
	}
	if err := errors.Join(f.Chmod(f.mode), f.Sync(), f.File.Close(), f.ctx.Err()); err != nil {
		return err
	}
	if f.mountRoot != "" && f.rel != "" {
		checkedDest, _, jerr := fsops.SafeJoin(f.mountRoot, f.rel)
		if jerr != nil {
			return jerr
		}
		f.dest = checkedDest
	}
	var err error
	if f.exclusive {
		err = fsops.RenameExclusive(f.Name(), f.dest)
	} else {
		err = os.Rename(f.Name(), f.dest)
	}
	if err == nil && f.onComplete != nil {
		size := f.written
		mtime := time.Now().Unix()
		if fi, serr := os.Stat(f.dest); serr == nil {
			size = fi.Size()
			mtime = fi.ModTime().Unix()
		}
		f.onComplete(size, mtime)
	}
	return err
}

type localFile struct {
	*os.File
	visible func(os.FileInfo) bool
}

func (f *localFile) Readdir(n int) ([]os.FileInfo, error) {
	for {
		entries, err := f.File.Readdir(n)
		out := entries[:0]
		for _, e := range entries {
			if f.visible(e) {
				out = append(out, e)
			}
		}
		if n <= 0 || len(out) > 0 || err != nil {
			return out, err
		}
	}
}

type smbWebDAVFile struct {
	*smbclient.OwnedFile
}

func (f *smbWebDAVFile) Readdir(count int) ([]os.FileInfo, error) {
	return nil, os.ErrInvalid
}

type virtualDirFile struct {
	info     virtualInfo
	children []os.FileInfo
	pos      int
}

func (f *virtualDirFile) Close() error                   { return nil }
func (f *virtualDirFile) Read([]byte) (int, error)       { return 0, io.EOF }
func (f *virtualDirFile) Write([]byte) (int, error)      { return 0, errors.New("read only") }
func (f *virtualDirFile) Seek(int64, int) (int64, error) { return 0, nil }
func (f *virtualDirFile) Stat() (os.FileInfo, error)     { return f.info, nil }
func (f *virtualDirFile) Readdir(count int) ([]os.FileInfo, error) {
	if f.pos >= len(f.children) {
		if count > 0 {
			return nil, io.EOF
		}
		return nil, nil
	}
	end := len(f.children)
	if count > 0 && f.pos+count < end {
		end = f.pos + count
	}
	out := f.children[f.pos:end]
	f.pos = end
	return out, nil
}

type virtualInfo struct {
	name    string
	size    int64
	isDir   bool
	modTime time.Time
}

func (d virtualInfo) Name() string { return d.name }
func (d virtualInfo) ContentType(context.Context) (string, error) {
	_, _, mimeType, _ := fsops.ClassifyFile(d.name, d.isDir)
	return mimeType, nil
}
func (d virtualInfo) Size() int64 { return d.size }
func (d virtualInfo) Mode() fs.FileMode {
	if d.isDir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}
func (d virtualInfo) ModTime() time.Time { return d.modTime }
func (d virtualInfo) IsDir() bool        { return d.isDir }
func (d virtualInfo) Sys() any           { return nil }
