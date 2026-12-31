package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/pan115"
	"harbordesk/internal/fileshelf/smbclient"
	"harbordesk/internal/fileshelf/store"
	"harbordesk/internal/httpx"
)

const (
	maxConcurrentProxyStreams = 16
	maxProxyFileBytes         = int64(4) << 30 // 4 GiB cap for proxied streams/files
)

// DownloadTarget represents how a file should be served to an HTTP client.
// Exactly one of RedirectURL, LocalPath, or Stream/ProxyURL is populated.
type DownloadTarget struct {
	SourceID    string // 115 file ID captured before streaming a move
	Name        string
	Size        int64
	ModTime     time.Time
	RedirectURL string // 302 redirect target (115 direct download)
	sourceInfo  os.FileInfo
	LocalPath   string            // local filesystem file path
	Stream      io.ReadSeekCloser // SMB seekable stream
	ProxyURL    string            // remote URL to proxy server-side (115 when 302 disabled or proxy=1)
	ProxyCookie string
	ProxyUA     string
}

type Manager struct {
	pagesMu      sync.Mutex
	pages        []dirSnapshot
	proxySem     chan struct{}
	Pan115       *pan115.Client
	Pan115QR     *pan115.QRManager
	ProxyHTTP    *http.Client
	UploadTmpDir string
}

type proxyReadCloser struct {
	io.Reader
	body    io.Closer
	release func()
	once    sync.Once
}

func (p *proxyReadCloser) Close() error {
	err := p.body.Close()
	if p.release != nil {
		p.once.Do(p.release)
	}
	return err
}

func (m *Manager) acquireProxySlot(ctx context.Context) (func(), error) {
	if m.proxySem == nil {
		return func() {}, nil
	}
	select {
	case m.proxySem <- struct{}{}:
		return func() { <-m.proxySem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *Manager) tryAcquireProxySlot() (func(), bool) {
	if m.proxySem == nil {
		return func() {}, true
	}
	select {
	case m.proxySem <- struct{}{}:
		return func() { <-m.proxySem }, true
	default:
		return nil, false
	}
}

func (m *Manager) newProxyRequest(ctx context.Context, method string, target *DownloadTarget) (*http.Request, error) {
	if target == nil || target.ProxyURL == "" {
		return nil, errors.New("缺少代理下载地址")
	}
	req, err := http.NewRequestWithContext(ctx, method, target.ProxyURL, nil)
	if err != nil {
		return nil, err
	}
	if target.ProxyUA != "" {
		req.Header.Set("User-Agent", target.ProxyUA)
	}
	if target.ProxyCookie != "" {
		req.Header.Set("Cookie", target.ProxyCookie)
	}
	return req, nil
}

// OpenDownloadStream opens a readable stream for any resolved DownloadTarget.
// Callers are responsible for closing the returned ReadCloser.
func (m *Manager) OpenDownloadStream(ctx context.Context, target *DownloadTarget) (io.ReadCloser, error) {
	if target == nil {
		return nil, errors.New("无效的下载目标")
	}
	switch {
	case target.Stream != nil:
		return target.Stream, nil
	case target.LocalPath != "":
		return os.Open(target.LocalPath)
	case target.ProxyURL != "":
		return m.openProxyFile(ctx, target)
	default:
		return nil, errors.New("无法读取目标文件流")
	}
}

// Full-file reads must never accept a partial response or an error document.
func (m *Manager) openProxyFile(ctx context.Context, target *DownloadTarget) (io.ReadCloser, error) {
	if target == nil || target.ProxyURL == "" {
		return nil, errors.New("缺少代理下载地址")
	}
	if target.Size > maxProxyFileBytes {
		return nil, fmt.Errorf("文件超过代理读取上限（%d GB）", maxProxyFileBytes>>30)
	}
	release, err := m.acquireProxySlot(ctx)
	if err != nil {
		return nil, err
	}
	req, err := m.newProxyRequest(ctx, http.MethodGet, target)
	if err != nil {
		release()
		return nil, err
	}
	resp, err := m.ProxyHTTP.Do(req)
	if err != nil {
		release()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Range") != "" {
		resp.Body.Close()
		release()
		return nil, fmt.Errorf("115 文件下载失败（HTTP %d）", resp.StatusCode)
	}
	if resp.ContentLength > maxProxyFileBytes {
		resp.Body.Close()
		release()
		return nil, fmt.Errorf("文件超过代理读取上限（%d GB）", maxProxyFileBytes>>30)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != target.Size {
		resp.Body.Close()
		release()
		return nil, errors.New("115 文件大小与目录记录不符，请刷新后重试")
	}
	limit := maxProxyFileBytes + 1
	if target.Size >= 0 && target.Size < maxProxyFileBytes {
		limit = target.Size + 1
	}
	return &proxyReadCloser{
		Reader:  io.LimitReader(resp.Body, limit),
		body:    resp.Body,
		release: release,
	}, nil
}

func NewManager() *Manager {
	tr := httpx.NewSafeTransport(30 * time.Second)
	return &Manager{
		proxySem: make(chan struct{}, maxConcurrentProxyStreams),
		Pan115:   pan115.NewClient(),
		Pan115QR: pan115.NewQRManager(),
		ProxyHTTP: &http.Client{
			Transport: tr,
			CheckRedirect: httpx.SafeRedirectCheck(5, func(req *http.Request) error {
				req.Header.Del("Cookie")
				req.Header.Del("Authorization")
				return nil
			}),
		},
	}
}

func (m *Manager) StatDisk(ctx context.Context, mount *store.Mount) (fsops.DiskStats, bool) {
	switch mount.Kind {
	case store.MountKind115:
		cfg := mount.Parse115Config()
		if cfg.Cookie == "" {
			return fsops.DiskStats{}, false
		}
		acc, err := m.Pan115.Account(ctx, cfg.Cookie)
		if err != nil {
			return fsops.DiskStats{}, false
		}
		identity := fmt.Sprintf("115:mount:%d", mount.ID)
		if acc.ID != "" {
			identity = fmt.Sprintf("115:%x", sha256.Sum256([]byte(acc.ID)))
		}
		return fsops.DiskStats{
			ID:    identity,
			Total: uint64(max(acc.Total, 0)),
			Used:  uint64(max(acc.Used, 0)),
			Free:  uint64(max(acc.Free, 0)),
		}, true
	case store.MountKindSMB:
		cfg := mount.ParseSMBConfig()
		conn, err := smbclient.Dial(ctx, cfg)
		if err != nil {
			return fsops.DiskStats{}, false
		}
		defer conn.Close()
		disk := conn.StatDisk()
		port := cfg.Port
		if port == 0 {
			port = 445
		}
		disk.ID = fmt.Sprintf("smb:%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d/%s", strings.ToLower(cfg.Host), port, strings.ToLower(cfg.Share)))))
		return disk, true
	default:
		if _, err := os.Stat(mount.Path); err != nil {
			return fsops.DiskStats{}, false
		}
		return fsops.StatDisk(mount.Path), true
	}
}

func (m *Manager) ListDir(ctx context.Context, mount *store.Mount, relPath string, showHidden bool) ([]fsops.FileItem, error) {
	cleanRel := fsops.NormalizeRel(relPath)
	switch mount.Kind {
	case store.MountKind115:
		cfg := mount.Parse115Config()
		dirEntry, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, cleanRel)
		if err != nil {
			return nil, err
		}
		if !dirEntry.IsDir {
			return nil, errors.New("目标不是目录")
		}
		entries, err := m.Pan115.ListCID(ctx, cfg.Cookie, dirEntry.ID, false)
		if err != nil {
			return nil, err
		}
		return cloudItems(entries, mount, cleanRel, showHidden), nil

	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return conn.ListDir(mount.ID, mount.Name, cleanRel, showHidden)

	default:
		return fsops.ListDir(mount.ID, mount.Name, mount.Path, cleanRel, showHidden)
	}
}

func cloudItems(entries []pan115.Entry, mount *store.Mount, cleanRel string, showHidden bool) []fsops.FileItem {
	out := make([]fsops.FileItem, 0, len(entries))
	for _, e := range entries {
		if !showHidden && strings.HasPrefix(e.Name, ".") {
			continue
		}
		childRel := e.Name
		if cleanRel != "" {
			childRel = cleanRel + "/" + e.Name
		}
		kind, ext, mimeType, _ := fsops.ClassifyFile(e.Name, e.IsDir)
		out = append(out, fsops.FileItem{
			MountID:   mount.ID,
			MountName: mount.Name,
			Name:      e.Name,
			RelPath:   childRel,
			IsDir:     e.IsDir,
			Size:      e.Size,
			ModTime:   e.ModTime,
			Ext:       ext,
			Kind:      kind,
			Mime:      mimeType,
			Perm:      "115-cloud",
			HasThumb:  false,
		})
	}

	return out
}

type dirKey struct {
	config                [32]byte
	id                    int64
	kind, root, name, rel string
	hidden                bool
	modified              time.Time
}
type dirSnapshot struct {
	key     dirKey
	expires time.Time
	items   []fsops.FileItem
	local   *fsops.DirSnapshot
}

func (p dirSnapshot) size() int {
	if p.local != nil {
		return p.local.Len()
	}
	return len(p.items)
}

// First pages refresh the snapshot. Later pages reuse the sorted directory
// before user-specific permissions and favorites are applied.
func (m *Manager) ListDirPage(ctx context.Context, mount *store.Mount, relPath string, showHidden bool, offset, limit int) ([]fsops.FileItem, int, bool, error) {
	offset = max(0, offset)
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rel := fsops.NormalizeRel(relPath)
	if mount.Kind == store.MountKind115 {
		cfg := mount.Parse115Config()
		dir, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, rel)
		if err != nil {
			return nil, offset, false, err
		}
		if !dir.IsDir {
			return nil, offset, false, errors.New("目标不是目录")
		}
		page, more, err := m.Pan115.ListCIDPage(ctx, cfg.Cookie, dir.ID, offset, min(limit, 200))
		return cloudItems(page, mount, rel, showHidden), offset + len(page), more, err
	}
	key := dirKey{id: mount.ID, kind: mount.Kind, root: mount.Path, name: mount.Name, rel: rel, hidden: showHidden}
	if mount.Kind == store.MountKindSMB {
		key.config = sha256.Sum256([]byte(mount.ConfigJSON))
	} else {
		full, _, err := fsops.SafeJoin(mount.Path, rel)
		if err != nil {
			return nil, offset, false, err
		}
		fi, err := os.Stat(full)
		if err != nil {
			return nil, offset, false, err
		}
		key.modified = fi.ModTime()
	}
	var items []fsops.FileItem
	var local *fsops.DirSnapshot
	if offset > 0 {
		m.pagesMu.Lock()
		for _, p := range m.pages {
			if p.key == key && time.Now().Before(p.expires) {
				items = p.items
				local = p.local
				break
			}
		}
		m.pagesMu.Unlock()
	}
	if mount.Kind == store.MountKindLocal || mount.Kind == "" {
		if local == nil {
			var err error
			local, err = fsops.ReadDirSnapshot(ctx, mount.Path, rel, showHidden)
			if err != nil {
				return nil, offset, false, err
			}
			m.rememberPage(dirSnapshot{key: key, local: local}, limit)
		}
		return local.Page(ctx, mount.ID, mount.Name, offset, limit)
	}
	if items == nil {
		list, err := m.ListDir(ctx, mount, rel, showHidden)
		if err != nil {
			return nil, offset, false, err
		}
		items = list
		m.rememberPage(dirSnapshot{key: key, items: items}, limit)
	}
	if offset >= len(items) {
		return []fsops.FileItem{}, offset, false, nil
	}
	end := offset + min(limit, len(items)-offset)
	return items[offset:end], end, end < len(items), nil
}

func (m *Manager) InvalidateMount(id int64) {
	m.invalidatePages(id)
}

func (m *Manager) invalidatePages(id int64) {
	m.pagesMu.Lock()
	defer m.pagesMu.Unlock()
	kept := m.pages[:0]
	for _, p := range m.pages {
		if p.key.id != id {
			kept = append(kept, p)
		}
	}
	clear(m.pages[len(kept):])
	m.pages = kept
}

func (m *Manager) rememberPage(snapshot dirSnapshot, limit int) {
	m.pagesMu.Lock()
	defer m.pagesMu.Unlock()
	now := time.Now()
	const itemBudget = 100000
	pages := make([]dirSnapshot, 0, 16)
	count := 0
	if snapshot.size() > limit && snapshot.size() <= itemBudget {
		snapshot.expires = now.Add(30 * time.Second)
		pages = append(pages, snapshot)
		count = snapshot.size()
	}
	for _, p := range m.pages {
		if len(pages) >= 16 {
			break
		}
		if p.key == snapshot.key || now.After(p.expires) || count+p.size() > itemBudget {
			continue
		}
		pages = append(pages, p)
		count += p.size()
	}
	m.pages = pages
}

func (m *Manager) Stat(ctx context.Context, mount *store.Mount, relPath string) (*fsops.FileItem, error) {
	cleanRel := fsops.NormalizeRel(relPath)
	switch mount.Kind {
	case store.MountKind115:
		cfg := mount.Parse115Config()
		e, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, cleanRel)
		if err != nil {
			return nil, err
		}
		name := e.Name
		if name == "" {
			name = mount.Name
		}
		kind, ext, mimeType, _ := fsops.ClassifyFile(name, e.IsDir)
		return &fsops.FileItem{
			MountID:   mount.ID,
			MountName: mount.Name,
			Name:      name,
			RelPath:   cleanRel,
			IsDir:     e.IsDir,
			Size:      e.Size,
			ModTime:   e.ModTime,
			Ext:       ext,
			Kind:      kind,
			Mime:      mimeType,
			Perm:      "115-cloud",
		}, nil

	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		fi, err := conn.Stat(cleanRel)
		if err != nil {
			return nil, err
		}
		it := fsops.BuildFileItem(mount.ID, mount.Name, cleanRel, fi)
		if cleanRel == "" {
			it.Name = mount.Name
		}
		return &it, nil

	default:
		full, norm, err := fsops.SafeJoin(mount.Path, cleanRel)
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		it := fsops.BuildFileItemWithPath(mount.ID, mount.Name, norm, full, fi)
		if norm == "" {
			it.Name = mount.Name
		}
		return &it, nil
	}
}

func (m *Manager) ResolveDownload(ctx context.Context, mount *store.Mount, relPath, userAgent string, forceProxy bool) (*DownloadTarget, error) {
	cleanRel := fsops.NormalizeRel(relPath)
	switch mount.Kind {
	case store.MountKind115:
		cfg := mount.Parse115Config()
		e, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, cleanRel)
		if err != nil {
			return nil, err
		}
		if e.IsDir {
			return nil, errors.New("不支持直接下载目录")
		}
		dl, err := m.Pan115.ResolveDirectDownload(ctx, cfg.Cookie, e.PickCode, userAgent)
		if err != nil {
			return nil, err
		}
		if !forceProxy && cfg.Redirect302 {
			return &DownloadTarget{
				Name:        e.Name,
				Size:        e.Size,
				ModTime:     e.ModTime,
				RedirectURL: dl.URL,
			}, nil
		}
		return &DownloadTarget{
			SourceID:    e.ID,
			Name:        e.Name,
			Size:        e.Size,
			ModTime:     e.ModTime,
			ProxyURL:    dl.URL,
			ProxyCookie: dl.Cookie,
			ProxyUA:     dl.UserAgent,
		}, nil

	case store.MountKindSMB:
		f, fi, err := smbclient.OpenReadStream(ctx, mount.ParseSMBConfig(), cleanRel)
		if err != nil {
			return nil, err
		}
		if fi.IsDir() {
			_ = f.Close()
			return nil, errors.New("不支持直接下载目录")
		}
		return &DownloadTarget{
			Name:    fi.Name(),
			Size:    fi.Size(),
			ModTime: fi.ModTime(),
			Stream:  f,
		}, nil

	default:
		full, _, err := fsops.SafeJoin(mount.Path, cleanRel)
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		if fi.IsDir() {
			return nil, errors.New("不支持直接下载目录")
		}
		return &DownloadTarget{
			Name:      fi.Name(),
			Size:      fi.Size(),
			ModTime:   fi.ModTime(),
			LocalPath: full, sourceInfo: fi,
		}, nil
	}
}

// ServeDownload writes a DownloadTarget to w, handling 302 direct redirects, local ServeContent,
// SMB Seekable Range streaming, and 115 server-side proxy streaming cleanly.
// A valid Content-Range must also match the interval requested by the client.
func matchesProxyRange(header string, start, end, size int64) bool {
	trimmed := strings.TrimSpace(header)
	if len(trimmed) < 6 || !strings.EqualFold(trimmed[:6], "bytes=") {
		return false
	}
	value := strings.TrimSpace(trimmed[6:])
	if strings.Contains(value, ",") {
		return false
	}
	left, right, ok := strings.Cut(value, "-")
	if !ok || size <= 0 {
		return false
	}
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" {
		count, err := strconv.ParseInt(right, 10, 64)
		return err == nil && count > 0 && start == max(size-count, 0) && end == size-1
	}
	first, err := strconv.ParseInt(left, 10, 64)
	if err != nil || first != start {
		return false
	}
	if right == "" {
		// Compliant CDNs may cap a single 206 chunk for open-ended "bytes=N-" requests.
		return end >= start && end < size
	}
	last, err := strconv.ParseInt(right, 10, 64)
	return err == nil && end == min(last, size-1)
}

func capOpenEndedProxyRange(header string, size int64) string {
	const proxyMediaChunkBytes int64 = 32 << 20
	if size <= maxProxyFileBytes {
		return header
	}
	trimmed := strings.TrimSpace(header)
	if len(trimmed) < 6 || !strings.EqualFold(trimmed[:6], "bytes=") {
		return header
	}
	value := strings.TrimSpace(trimmed[6:])
	if strings.Contains(value, ",") {
		return header
	}
	left, right, ok := strings.Cut(value, "-")
	if !ok || strings.TrimSpace(right) != "" {
		return header
	}
	first, err := strconv.ParseInt(strings.TrimSpace(left), 10, 64)
	if err != nil || first < 0 || first >= size {
		return header
	}
	if size-first <= maxProxyFileBytes {
		return header
	}
	end := min(first+proxyMediaChunkBytes-1, size-1)
	return fmt.Sprintf("bytes=%d-%d", first, end)
}

func (m *Manager) ServeDownload(w http.ResponseWriter, r *http.Request, target *DownloadTarget, download bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	if target.Stream != nil {
		defer target.Stream.Close()
	}

	if target.RedirectURL != "" {
		u, err := url.Parse(target.RedirectURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || strings.ContainsAny(target.RedirectURL, "\r\n") {
			http.Error(w, "无效的 302 重定向地址", http.StatusBadGateway)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", target.RedirectURL)
		w.WriteHeader(http.StatusFound)
		return
	}

	if target.LocalPath != "" {
		f, err := os.Open(target.LocalPath)
		if err != nil {
			http.Error(w, "文件不存在", http.StatusNotFound)
			return
		}
		defer f.Close()
		SetDownloadHeaders(w, target.Name, "", download)
		http.ServeContent(w, r, target.Name, target.ModTime, f)
		return
	}

	if target.Stream != nil {
		SetDownloadHeaders(w, target.Name, "", download)
		http.ServeContent(w, r, target.Name, target.ModTime, target.Stream)
		return
	}

	if target.ProxyURL != "" {
		u, err := url.Parse(target.ProxyURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || strings.ContainsAny(target.ProxyURL, "\r\n") {
			http.Error(w, "无效的上游代理地址", http.StatusBadGateway)
			return
		}
		req, err := m.newProxyRequest(r.Context(), r.Method, target)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		upstreamRange := ""
		for _, h := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
			if v := r.Header.Get(h); v != "" {
				if h == "Range" {
					v = capOpenEndedProxyRange(v, target.Size)
					upstreamRange = v
				}
				req.Header.Set(h, v)
			}
		}
		release, ok := m.tryAcquireProxySlot()
		if !ok {
			http.Error(w, "代理并发已达上限，请稍后重试", http.StatusServiceUnavailable)
			return
		}
		defer release()
		resp, err := m.ProxyHTTP.Do(req)
		if err != nil {
			http.Error(w, "上游代理连接失败: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		expected := resp.ContentLength
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			full := resp.StatusCode == http.StatusOK && resp.Header.Get("Content-Range") == "" &&
				(resp.ContentLength < 0 || resp.ContentLength == target.Size)
			partial := resp.StatusCode == http.StatusPartialContent && r.Header.Get("Range") != ""
			if full {
				expected = target.Size
			}
			if partial {
				var start, end, size int64
				cr := resp.Header.Get("Content-Range")
				n, err := fmt.Sscanf(cr, "bytes %d-%d/%d", &start, &end, &size)
				expected = end - start + 1
				checkRange := upstreamRange
				if checkRange == "" {
					checkRange = r.Header.Get("Range")
				}
				partial = err == nil && n == 3 && cr == fmt.Sprintf("bytes %d-%d/%d", start, end, size) && start >= 0 && end >= start && end < size && size == target.Size && matchesProxyRange(checkRange, start, end, size) && (resp.ContentLength < 0 || resp.ContentLength == expected)
			}
			if (!full && !partial) || expected < 0 {
				http.Error(w, "上游返回的文件信息异常", http.StatusBadGateway)
				return
			}
		}
		if expected > maxProxyFileBytes {
			http.Error(w, "文件超过代理传输上限", http.StatusBadGateway)
			return
		}
		for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		SetDownloadHeaders(w, target.Name, resp.Header.Get("Content-Type"), download)
		if expected >= 0 && (resp.StatusCode == 200 || resp.StatusCode == 206) {
			w.Header().Set("Content-Length", strconv.FormatInt(expected, 10))
		}
		w.WriteHeader(resp.StatusCode)
		if r.Method != http.MethodHead && resp.StatusCode != http.StatusNotModified {
			limit := maxProxyFileBytes
			if expected >= 0 {
				limit = expected
			}
			n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
			if err != nil || n > limit || (expected >= 0 && n != expected) {
				log.Printf("[fileshelf] 代理传输中断 expected=%d received=%d", expected, n)
				panic(http.ErrAbortHandler)
			}
		}
	}
}

func (m *Manager) ReadText(ctx context.Context, mount *store.Mount, relPath string, maxBytes int64) ([]byte, int64, time.Time, error) {
	cleanRel := fsops.NormalizeRel(relPath)
	switch mount.Kind {
	case store.MountKind115:
		target, err := m.ResolveDownload(ctx, mount, cleanRel, "", true)
		if err != nil {
			return nil, 0, time.Time{}, err
		}
		if target.Size > maxBytes {
			return nil, target.Size, target.ModTime, fmt.Errorf("文本超过 %d MB，请下载查看", maxBytes/(1024*1024))
		}
		body, err := m.openProxyFile(ctx, target)
		if err != nil {
			return nil, 0, time.Time{}, err
		}
		defer body.Close()
		raw, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
		if err != nil {
			return nil, 0, time.Time{}, err
		}
		if int64(len(raw)) != target.Size {
			return nil, 0, time.Time{}, errors.New("115 文件大小与目录记录不符")
		}
		return raw, target.Size, target.ModTime, nil

	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
		if err != nil {
			return nil, 0, time.Time{}, err
		}
		defer conn.Close()
		raw, fi, err := conn.ReadFile(cleanRel, maxBytes)
		if err != nil {
			return nil, 0, time.Time{}, err
		}
		return raw, fi.Size(), fi.ModTime(), nil

	default:
		full, _, err := fsops.SafeJoin(mount.Path, cleanRel)
		if err != nil {
			return nil, 0, time.Time{}, err
		}
		fi, err := os.Stat(full)
		if err != nil || fi.IsDir() {
			return nil, 0, time.Time{}, errors.New("文件不存在")
		}
		if fi.Size() > maxBytes {
			return nil, fi.Size(), fi.ModTime(), fmt.Errorf("文本超过 %d MB，请下载查看", maxBytes/(1024*1024))
		}
		f, err := os.Open(full)
		if err != nil {
			return nil, 0, time.Time{}, err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		if int64(len(raw)) > maxBytes {
			return nil, 0, time.Time{}, errors.New("文件超过读取限制")
		}
		return raw, fi.Size(), fi.ModTime(), err
	}
}

func (m *Manager) WriteText(ctx context.Context, mount *store.Mount, rel string, content []byte) error {
	return m.WriteFromReader(ctx, mount, rel, bytes.NewReader(content))
}

func (m *Manager) CreateText(ctx context.Context, mount *store.Mount, rel string, content []byte) error {
	return m.writeFile(ctx, mount, rel, bytes.NewReader(content), true)
}

func (m *Manager) UploadFromReader(ctx context.Context, mount *store.Mount, rel string, r io.Reader, overwrite bool) error {
	if overwrite {
		return m.WriteFromReader(ctx, mount, rel, r)
	}
	defer m.invalidatePages(mount.ID)
	conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.UploadExclusive(fsops.NormalizeRel(rel), r)
}

func (m *Manager) WriteFromReader(ctx context.Context, mount *store.Mount, rel string, r io.Reader) error {
	return m.writeFile(ctx, mount, rel, r, false)
}

const (
	maxRemoteExtractBytes  = int64(4) << 30  // 4 GiB staging limit
	minExtractFreeBytes    = uint64(256 << 20) // Keep >= 256 MiB free on staging disk
)

// CopyToTempFile streams a remote (or local) file directly to a temporary file under
// UploadTmpDir without buffering the whole file in RAM.
func (m *Manager) CopyToTempFile(ctx context.Context, mount *store.Mount, relPath string, maxBytes int64, prefix string) (string, func(), error) {
	tmpBase := m.UploadTmpDir
	if tmpBase != "" {
		if err := os.MkdirAll(tmpBase, 0o750); err != nil {
			return "", nil, err
		}
		if du := fsops.StatDisk(tmpBase); du.Total > 0 && du.Free < minExtractFreeBytes {
			return "", nil, errors.New("暂存目录剩余空间不足（低于 256 MiB）")
		}
	}
	target, err := m.ResolveDownload(ctx, mount, relPath, "", true)
	if err != nil {
		return "", nil, err
	}
	if maxBytes > 0 && target.Size > maxBytes {
		if target.Stream != nil {
			_ = target.Stream.Close()
		}
		return "", nil, fmt.Errorf("文件超过上限（%d MiB）", maxBytes>>20)
	}
	var reader io.ReadCloser
	switch {
	case target.Stream != nil:
		reader = target.Stream
	case target.LocalPath != "":
		reader, err = os.Open(target.LocalPath)
	case target.ProxyURL != "":
		reader, err = m.openProxyFile(ctx, target)
	default:
		err = errors.New("无法读取远程文件")
	}
	if err != nil {
		return "", nil, err
	}
	defer reader.Close()
	if prefix == "" {
		prefix = "hd-media-src-*"
	}
	tmp, err := os.CreateTemp(tmpBase, prefix)
	if err != nil {
		return "", nil, err
	}
	name := tmp.Name()
	limit := maxBytes
	if limit <= 0 {
		limit = maxRemoteExtractBytes
	}
	limited := &io.LimitedReader{R: reader, N: limit + 1}
	n, copyErr := io.Copy(tmp, limited)
	closeErr := tmp.Close()
	if err := errors.Join(copyErr, closeErr, ctx.Err()); err != nil {
		_ = os.Remove(name)
		return "", nil, err
	}
	if n > limit {
		_ = os.Remove(name)
		return "", nil, fmt.Errorf("文件超过上限（%d MiB）", limit>>20)
	}
	if target.Size > 0 && n != target.Size {
		_ = os.Remove(name)
		return "", nil, errors.New("远程文件传输不完整")
	}
	return name, func() { _ = os.Remove(name) }, nil
}

// ExtractRemote stages an archive on the server, extracts it with the same
// safety limits as local extraction, and publishes the result to SMB.
func (m *Manager) ExtractRemote(ctx context.Context, mount *store.Mount, archiveRel, destRel string, progress fsops.ProgressFn) error {
	if mount.Kind != store.MountKindSMB {
		return errors.New("该挂载类型暂不支持在线解压写回")
	}
	tmpBase := m.UploadTmpDir
	if tmpBase != "" {
		if err := os.MkdirAll(tmpBase, 0o750); err != nil {
			return err
		}
		if du := fsops.StatDisk(tmpBase); du.Total > 0 && du.Free < minExtractFreeBytes {
			return errors.New("暂存目录剩余空间不足（低于 256 MiB），已取消在线解压")
		}
	}
	tmpDir, err := os.MkdirTemp(tmpBase, "fileshelf-extract-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	target, err := m.ResolveDownload(ctx, mount, archiveRel, "", true)
	if err != nil {
		return err
	}
	if target.Size > maxRemoteExtractBytes {
		if target.Stream != nil {
			_ = target.Stream.Close()
		}
		return fmt.Errorf("压缩包超过远程解压暂存上限（%d GB）", maxRemoteExtractBytes>>30)
	}
	var reader io.ReadCloser
	switch {
	case target.Stream != nil:
		reader = target.Stream
	case target.LocalPath != "":
		reader, err = os.Open(target.LocalPath)
	case target.ProxyURL != "":
		reader, err = m.openProxyFile(ctx, target)
	default:
		err = errors.New("无法读取远程压缩包")
	}
	if err != nil {
		return err
	}
	defer reader.Close()
	ext := strings.ToLower(filepath.Ext(target.Name))
	if strings.HasSuffix(strings.ToLower(target.Name), ".tar.gz") {
		ext = ".tar.gz"
	}
	archivePath := filepath.Join(tmpDir, "archive"+ext)
	out, err := os.Create(archivePath)
	if err != nil {
		return err
	}
	limited := &io.LimitedReader{R: reader, N: target.Size + 1}
	_, copyErr := io.Copy(out, limited)
	closeErr := errors.Join(out.Sync(), out.Close())
	if err := errors.Join(copyErr, closeErr, ctx.Err()); err != nil {
		return err
	}
	if limited.N != 1 {
		return errors.New("压缩包下载不完整")
	}
	extractDir := filepath.Join(tmpDir, "out")
	if err := fsops.ExtractArchiveWithLimit(ctx, archivePath, extractDir, maxRemoteExtractBytes, progress); err != nil {
		return err
	}
	conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
	if err != nil {
		return err
	}
	defer conn.Close()
	defer m.invalidatePages(mount.ID)
	return m.publishExtractedSMB(ctx, conn, extractDir, destRel)
}

func (m *Manager) publishExtractedSMB(ctx context.Context, conn *smbclient.Conn, sourceDir, destRel string) error {
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		targetRel := path.Join(destRel, name)
		if entry.IsDir() {
			if parent := path.Dir(targetRel); parent != "." && parent != "" {
				if err := conn.MkdirAll(parent); err != nil {
					return err
				}
			}
			if err := conn.Mkdir(targetRel); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			if err := m.publishExtractedSMB(ctx, conn, filepath.Join(sourceDir, name), targetRel); err != nil {
				return err
			}
			continue
		}
		file, err := os.Open(filepath.Join(sourceDir, name))
		if err != nil {
			return err
		}
		err = conn.WriteFile(targetRel, file)
		closeErr := file.Close()
		if err = errors.Join(err, closeErr); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) writeFile(ctx context.Context, mount *store.Mount, rel string, r io.Reader, exclusive bool) error {
	defer m.invalidatePages(mount.ID)
	clean := fsops.NormalizeRel(rel)
	switch mount.Kind {
	case store.MountKind115:
		return errors.New("115 网盘不支持直接写入")
	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
		if err != nil {
			return err
		}
		defer conn.Close()
		if exclusive {
			return conn.CreateFile(clean, r)
		}
		return conn.WriteFile(clean, r)
	}
	full, _, err := fsops.SafeJoin(mount.Path, clean)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		return err
	}
	mode := os.FileMode(0644)
	if fi, e := os.Stat(full); e == nil {
		if exclusive || !fi.Mode().IsRegular() {
			return os.ErrExist
		}
		mode = fi.Mode().Perm()
	} else if !os.IsNotExist(e) {
		return e
	}
	out, err := os.CreateTemp(filepath.Dir(full), ".fileshelf-write-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	_, err = io.Copy(out, r)
	if err == nil {
		err = out.Chmod(mode)
	}
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close(), ctx.Err()); err != nil {
		return err
	}
	if exclusive {
		return fsops.RenameExclusive(out.Name(), full)
	}
	return os.Rename(out.Name(), full)
}

func (m *Manager) Mkdir(ctx context.Context, mount *store.Mount, parentRel, name string) (string, error) {
	defer m.invalidatePages(mount.ID)
	targetRel := name
	if p := fsops.NormalizeRel(parentRel); p != "" {
		targetRel = p + "/" + name
	}
	switch mount.Kind {
	case store.MountKind115:
		cfg := mount.Parse115Config()
		parent, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, fsops.NormalizeRel(parentRel))
		if err != nil {
			return "", err
		}
		if _, err := m.Pan115.Mkdir(ctx, cfg.Cookie, parent.ID, name); err != nil {
			return "", err
		}
		return targetRel, nil
	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
		if err != nil {
			return "", err
		}
		defer conn.Close()
		if parent := path.Dir(targetRel); parent != "." && parent != "" {
			if err := conn.MkdirAll(parent); err != nil {
				return "", err
			}
		}
		if err := conn.Mkdir(targetRel); err != nil {
			return "", err
		}
		return targetRel, nil
	default:
		full, cleanRel, err := fsops.SafeJoin(mount.Path, targetRel)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(full, 0o755); err != nil {
			return "", err
		}
		return cleanRel, nil
	}
}

func (m *Manager) Rename(ctx context.Context, mount *store.Mount, oldRel, newName string) (string, error) {
	defer m.invalidatePages(mount.ID)
	cleanOld := fsops.NormalizeRel(oldRel)
	if cleanOld == "" {
		return "", errors.New("不能重命名根目录")
	}
	dir := path.Dir(cleanOld)
	newRel := newName
	if dir != "." && dir != "/" {
		newRel = dir + "/" + newName
	}

	switch mount.Kind {
	case store.MountKind115:
		cfg := mount.Parse115Config()
		e, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, cleanOld)
		if err != nil {
			return "", err
		}
		if err := m.Pan115.Rename(ctx, cfg.Cookie, e.ID, newName); err != nil {
			return "", err
		}
		return newRel, nil
	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
		if err != nil {
			return "", err
		}
		defer conn.Close()
		if err := conn.Rename(cleanOld, newRel); err != nil {
			return "", err
		}
		return newRel, nil
	default:
		srcFull, _, err := fsops.SafeJoin(mount.Path, cleanOld)
		if err != nil {
			return "", err
		}
		dstFull, cleanDst, err := fsops.SafeJoin(mount.Path, newRel)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(dstFull); err == nil {
			return "", errors.New("目标名称已存在")
		}
		if err := fsops.RenameExclusive(srcFull, dstFull); err != nil {
			return "", err
		}
		return cleanDst, nil
	}
}

func (m *Manager) DeleteRemote(ctx context.Context, mount *store.Mount, relPath string) error {
	defer m.invalidatePages(mount.ID)
	cleanRel := fsops.NormalizeRel(relPath)
	switch mount.Kind {
	case store.MountKind115:
		cfg := mount.Parse115Config()
		e, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, cleanRel)
		if err != nil {
			return err
		}
		return m.Pan115.Remove(ctx, cfg.Cookie, e.ID)
	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
		if err != nil {
			return err
		}
		defer conn.Close()
		return conn.RemoveAll(cleanRel)
	default:
		full, _, err := fsops.SafeJoin(mount.Path, cleanRel)
		if err != nil {
			return err
		}
		return os.RemoveAll(full)
	}
}

// CheckRemoteDestination runs before queueing and before touching a remote share.
func CheckRemoteDestination(kind, src, dir string) error {
	src, dir = fsops.NormalizeRel(src), fsops.NormalizeRel(dir)
	if kind == store.MountKindSMB {
		src, dir = strings.ToLower(src), strings.ToLower(dir)
	}
	if path.Join(dir, path.Base(src)) == src {
		return errors.New("源文件和目标路径相同")
	}
	if src == "" || dir == src || strings.HasPrefix(dir, src+"/") {
		return errors.New("不能把目录复制或移动到自身或其子目录")
	}
	return nil
}

func (m *Manager) CopyOrMoveRemote(ctx context.Context, srcMount *store.Mount, srcRel string, dstMount *store.Mount, dstDirRel string, move bool, progress fsops.ProgressFn, allowDest ...func(string) bool) error {
	defer m.invalidatePages(dstMount.ID)
	if move && srcMount.ID != dstMount.ID {
		defer m.invalidatePages(srcMount.ID)
	}
	if srcMount.ID == dstMount.ID {
		if err := CheckRemoteDestination(srcMount.Kind, srcRel, dstDirRel); err != nil {
			return err
		}
	}
	base := path.Base(fsops.NormalizeRel(srcRel))
	dstRel := base
	if d := fsops.NormalizeRel(dstDirRel); d != "" {
		dstRel = d + "/" + base
	}

	// Same 115 mount fast server-side copy/move
	if srcMount.Kind == store.MountKind115 && dstMount.Kind == store.MountKind115 && srcMount.ID == dstMount.ID {
		cfg := srcMount.Parse115Config()
		srcE, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, srcRel)
		if err != nil {
			return err
		}
		dstDir, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, dstDirRel)
		if err != nil {
			return err
		}
		if move {
			return m.Pan115.Move(ctx, cfg.Cookie, srcE.ID, dstDir.ID)
		}
		return m.Pan115.Copy(ctx, cfg.Cookie, srcE.ID, dstDir.ID)
	}

	// Same SMB mount copy/move
	if srcMount.Kind == store.MountKindSMB && dstMount.Kind == store.MountKindSMB && srcMount.ID == dstMount.ID {
		conn, err := smbclient.Dial(ctx, srcMount.ParseSMBConfig())
		if err != nil {
			return err
		}
		defer conn.Close()
		if move {
			return conn.Rename(srcRel, dstRel)
		}
		return conn.CopyRecursive(ctx, srcRel, dstRel, progress)
	}

	// ResolveDownload rejects directories even if the source changed after preflight.
	target, err := m.ResolveDownload(ctx, srcMount, srcRel, "", true)
	if err != nil {
		return err
	}
	var reader io.ReadCloser
	switch {
	case target.LocalPath != "":
		file, openErr := os.Open(target.LocalPath)
		if openErr != nil {
			return openErr
		}
		info, statErr := file.Stat()
		if statErr != nil || !fsops.SameSource(target.sourceInfo, info) {
			file.Close()
			return errors.New("源文件已变化，请刷新后重试")
		}
		target.sourceInfo = info
		reader = file
	case target.Stream != nil:
		reader = target.Stream
	case target.ProxyURL != "":
		reader, err = m.openProxyFile(ctx, target)
	default:
		return errors.New("无法读取源文件流")
	}
	if err != nil {
		return err
	}
	var streamReader io.Reader = reader
	if progress != nil && target.Size > 0 {
		streamReader = &progressReader{r: reader, total: target.Size, fn: progress}
	}
	err = m.writeTransfer(ctx, dstMount, dstRel, streamReader, target.Size, allowDest)
	if err = errors.Join(err, reader.Close(), ctx.Err()); err != nil || !move {
		return err
	}
	if srcMount.Kind == store.MountKind115 {
		cfg := srcMount.Parse115Config()
		m.Pan115.InvalidateCache(cfg.Cookie)
		e, err := m.Pan115.ResolvePath(ctx, cfg.Cookie, cfg.RootCID, srcRel)
		if err != nil {
			return err
		}
		if e.IsDir || e.ID != target.SourceID || e.Size != target.Size || !e.ModTime.Equal(target.ModTime) {
			return errors.New("115 源文件已变化，保留源文件")
		}
		return m.Pan115.Remove(ctx, cfg.Cookie, target.SourceID)
	}
	// A replacement directory must never be recursively removed by a file move.
	if srcMount.Kind == store.MountKindSMB {
		conn, err := smbclient.Dial(ctx, srcMount.ParseSMBConfig())
		if err != nil {
			return err
		}
		defer conn.Close()
		fi, err := conn.Stat(srcRel)
		if err != nil {
			return err
		}
		if fi.IsDir() || fi.Size() != target.Size || !fi.ModTime().Equal(target.ModTime) {
			return errors.New("SMB 源文件已变化，保留源文件")
		}
		return conn.Remove(srcRel)
	}
	fi, err := os.Lstat(target.LocalPath)
	if err != nil {
		return err
	}
	if !fsops.SameSource(target.sourceInfo, fi) {
		return errors.New("源文件已变化，保留源文件")
	}
	return os.Remove(target.LocalPath)
}

type progressReader struct {
	r     io.Reader
	done  int64
	total int64
	last  time.Time
	fn    fsops.ProgressFn
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	if n > 0 {
		p.done += int64(n)
		now := time.Now()
		if now.Sub(p.last) >= 150*time.Millisecond || p.done >= p.total {
			p.last = now
			p.fn(p.done, p.total)
		}
	}
	return n, err
}

// Publish only a complete, flushed file. Staging beside the destination keeps
// the final rename on the same filesystem, including on SMB shares.
func (m *Manager) writeTransfer(ctx context.Context, dst *store.Mount, rel string, src io.Reader, size int64, allowDest []func(string) bool) error {
	limited := &io.LimitedReader{R: src, N: size + 1}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if limited.N != 1 {
			return errors.New("传输字节数与源文件大小不符")
		}
		return nil
	}
	switch dst.Kind {
	case store.MountKind115:
		return errors.New("不支持跨卷写入 115 网盘")
	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, dst.ParseSMBConfig())
		if err != nil {
			return err
		}
		defer conn.Close()
		tmp := path.Join(path.Dir(rel), ".fileshelf-"+uuid.NewString())
		if err = conn.CreateFile(tmp, limited); err != nil {
			return err
		}
		defer conn.Remove(tmp)
		if err = check(); err != nil {
			return err
		}
		dir := path.Dir(rel)
		base := path.Base(rel)
		ext := path.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		for i := 0; i < 10000; i++ {
			name := base
			if i > 0 {
				name = fmt.Sprintf("%s (%d)%s", stem, i, ext)
			}
			candidate := name
			if dir != "." && dir != "" {
				candidate = path.Join(dir, name)
			}
			if _, statErr := conn.Stat(candidate); statErr == nil {
				continue
			} else if !os.IsNotExist(statErr) && !errors.Is(statErr, os.ErrNotExist) {
				return statErr
			}
			for _, allowed := range allowDest {
				if !allowed(candidate) {
					return os.ErrPermission
				}
			}
			if err = conn.Rename(tmp, candidate); err == nil {
				return nil
			} else if !errors.Is(err, os.ErrExist) {
				return err
			}
		}
		return errors.New("无法分配不重名的目标路径")
	default:
		full, _, err := fsops.SafeJoin(dst.Path, rel)
		if err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			return err
		}
		if existing, statErr := os.Stat(full); statErr == nil && existing.IsDir() {
			return errors.New("目标路径已是目录")
		}
		out, err := os.CreateTemp(filepath.Dir(full), ".fileshelf-*")
		if err != nil {
			return err
		}
		defer os.Remove(out.Name())
		_, err = io.Copy(out, limited)
		if err == nil {
			err = check()
		}
		if err == nil {
			err = out.Chmod(0644)
		}
		if err == nil {
			err = out.Sync()
		}
		if err = errors.Join(err, out.Close()); err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		_, err = fsops.WithUniqueDest(full, func(candidate string) error {
			for _, allowed := range allowDest {
				if !allowed(path.Join(path.Dir(rel), filepath.Base(candidate))) {
					return os.ErrPermission
				}
			}
			return fsops.RenameExclusive(out.Name(), candidate)
		})
		return err
	}
}

func (m *Manager) StreamZip(ctx context.Context, w io.Writer, mount *store.Mount, relPaths []string) error {
	switch mount.Kind {
	case store.MountKindSMB:
		conn, err := smbclient.Dial(ctx, mount.ParseSMBConfig())
		if err != nil {
			return err
		}
		defer conn.Close()
		return conn.StreamZip(w, relPaths)
	case store.MountKind115:
		return errors.New("115 网盘请直接下载单文件（支持 302 高速直链）")
	default:
		return fsops.StreamZip(w, mount.Path, relPaths)
	}
}
