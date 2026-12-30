package pan115

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"

	"harbordesk/internal/httpx"
)

const (
	defaultUserAgent = "Mozilla/5.0 (compatible; FileShelf/1.0)"
	webAPIBase       = "https://webapi.115.com"
	proAPIBase       = "https://proapi.115.com"
	myAPIBase        = "https://my.115.com"
	maxDirCacheSize  = 1024
)

type AccountInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Total int64  `json:"total"`
	Used  int64  `json:"used"`
	Free  int64  `json:"free"`
}

type Entry struct {
	ID       string    `json:"id"`
	ParentID string    `json:"parentId"`
	Name     string    `json:"name"`
	IsDir    bool      `json:"isDir"`
	Size     int64     `json:"size"`
	PickCode string    `json:"pickCode"`
	SHA1     string    `json:"sha1"`
	ModTime  time.Time `json:"modTime"`
}

type DirectDownload struct {
	URL       string
	Cookie    string
	UserAgent string
}

type cachedURL struct {
	dl      DirectDownload
	expires time.Time
}

type cachedDir struct {
	entries []Entry
	expires time.Time
}

type Client struct {
	httpClient *http.Client
	webBase    string
	proBase    string
	myBase     string
	limiter    *rate.Limiter
	inFlight   chan struct{}

	urlMu     sync.Mutex
	urlCache  map[string]cachedURL
	urlFlight singleflight.Group

	dirMu    sync.Mutex
	dirCache map[string]cachedDir
}

func NewClient() *Client {
	tr := httpx.NewSafeTransport(35 * time.Second)
	return &Client{
		httpClient: &http.Client{
			Timeout:   35 * time.Second,
			Transport: tr,
			CheckRedirect: httpx.SafeRedirectCheck(5, func(req *http.Request) error {
				if prev := req.Response; prev != nil && prev.Request != nil && prev.Request.URL != nil {
					if !strings.EqualFold(req.URL.Scheme, prev.Request.URL.Scheme) || !strings.EqualFold(req.URL.Host, prev.Request.URL.Host) {
						req.Header.Del("Cookie")
					}
				}
				return nil
			}),
		},
		webBase:  webAPIBase,
		proBase:  proAPIBase,
		myBase:   myAPIBase,
		limiter:  rate.NewLimiter(rate.Every(250*time.Millisecond), 1),
		inFlight: make(chan struct{}, 2),
		urlCache: make(map[string]cachedURL),
		dirCache: make(map[string]cachedDir),
	}
}

// NewClientWithEndpoints is intended for tests against mock HTTP servers.
func NewClientWithEndpoints(webBase, proBase, myBase string) *Client {
	c := NewClient()
	c.webBase = strings.TrimRight(webBase, "/")
	c.proBase = strings.TrimRight(proBase, "/")
	c.myBase = strings.TrimRight(myBase, "/")
	c.limiter = rate.NewLimiter(rate.Inf, 10)
	return c
}

func IsCookieCredential(cred string) bool {
	for _, part := range strings.Split(cred, ";") {
		k, _, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "UID", "CID", "SEID", "KID":
			return true
		}
	}
	return false
}

func (c *Client) do(ctx context.Context, method, endpoint, cookie, ua string, form url.Values) ([]byte, *http.Response, error) {
	select {
	case c.inFlight <- struct{}{}:
		defer func() { <-c.inFlight }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, nil, err
	}

	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, nil, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if ua == "" {
		ua = defaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	if IsCookieCredential(cookie) {
		req.Header.Set("Cookie", cookie)
	} else if cookie != "" {
		req.Header.Set("Authorization", "Bearer "+cookie)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, resp, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, resp, errors.New("115 凭证已失效，请重新扫码或更新 Cookie")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp, fmt.Errorf("115 返回 HTTP %d", resp.StatusCode)
	}
	return raw, resp, nil
}

type apiStatus struct {
	State    json.RawMessage `json:"state"`
	Code     json.RawMessage `json:"code"`
	Errno    json.RawMessage `json:"errno"`
	ErrNo    json.RawMessage `json:"errNo"`
	Message  string          `json:"message"`
	Error    string          `json:"error"`
	ErrorMsg string          `json:"error_msg"`
	Msg      string          `json:"msg"`
}

func (s apiStatus) check() error {
	st := strings.Trim(strings.TrimSpace(string(s.State)), `"`)
	code := parseCode(s.Code)
	if code == 0 {
		code = parseCode(s.Errno)
	}
	if code == 0 {
		code = parseCode(s.ErrNo)
	}
	if (st != "true" && st != "1") || code != 0 {
		msg := firstNonEmpty(s.Message, s.Error, s.ErrorMsg, s.Msg)
		if msg == "" {
			msg = fmt.Sprintf("115 API 错误 (code=%d)", code)
		}
		return errors.New(msg)
	}
	return nil
}

func parseCode(raw json.RawMessage) int {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" || s == "null" {
		return 0
	}
	n, _ := strconv.Atoi(s)
	return n
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Account fetches 115 user profile and cloud disk quota.
func (c *Client) Account(ctx context.Context, cookie string) (*AccountInfo, error) {
	info := &AccountInfo{}
	// 1. Try webapi /user/info
	if raw, _, err := c.do(ctx, http.MethodGet, c.webBase+"/user/info", cookie, "", nil); err == nil {
		var wire struct {
			apiStatus
			Data struct {
				UserID   json.RawMessage `json:"user_id"`
				UserName string          `json:"user_name"`
				Space    struct {
					Total struct {
						Size json.Number `json:"size"`
					} `json:"all_total"`
					Used struct {
						Size json.Number `json:"size"`
					} `json:"all_use"`
					Remain struct {
						Size json.Number `json:"size"`
					} `json:"all_remain"`
				} `json:"rt_space_info"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &wire) == nil && wire.check() == nil {
			info.ID = strings.Trim(string(wire.Data.UserID), `"`)
			info.Name = wire.Data.UserName
			info.Total, _ = wire.Data.Space.Total.Size.Int64()
			info.Used, _ = wire.Data.Space.Used.Size.Int64()
			info.Free, _ = wire.Data.Space.Remain.Size.Int64()
		}
	}

	// 2. Fallback to my.115.com + /files/index_info for Cookie accounts
	if info.ID == "" {
		raw, _, err := c.do(ctx, http.MethodGet, c.myBase+"/?ct=ajax&ac=get_user_aq", cookie, "", nil)
		if err != nil {
			return nil, fmt.Errorf("验证 115 账号失败: %w", err)
		}
		var wire struct {
			apiStatus
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			return nil, err
		}
		if err := wire.check(); err != nil {
			return nil, err
		}
		if uid, ok := wire.Data["uid"].(string); ok {
			info.ID = strings.Split(uid, "_")[0]
		}
		if name, ok := wire.Data["uname"].(string); ok {
			info.Name = name
		}
		if info.ID == "" {
			info.ID = cookieValue(cookie, "UID")
			if i := strings.IndexByte(info.ID, '_'); i > 0 {
				info.ID = info.ID[:i]
			}
		}
	}

	if info.Total == 0 {
		if raw, _, err := c.do(ctx, http.MethodGet, c.webBase+"/files/index_info?count_space_nums=0", cookie, "", nil); err == nil {
			var wire struct {
				apiStatus
				Data struct {
					SpaceInfo struct {
						Total struct {
							Size json.Number `json:"size"`
						} `json:"all_total"`
						Used struct {
							Size json.Number `json:"size"`
						} `json:"all_use"`
						Remain struct {
							Size json.Number `json:"size"`
						} `json:"all_remain"`
					} `json:"space_info"`
				} `json:"data"`
			}
			if json.Unmarshal(raw, &wire) == nil && wire.check() == nil {
				info.Total, _ = wire.Data.SpaceInfo.Total.Size.Int64()
				info.Used, _ = wire.Data.SpaceInfo.Used.Size.Int64()
				info.Free, _ = wire.Data.SpaceInfo.Remain.Size.Int64()
			}
		}
	}

	if info.Name == "" {
		info.Name = "115 用户 " + info.ID
	}
	return info, nil
}

func cookieValue(cookie, key string) string {
	for _, part := range strings.Split(cookie, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && k == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ListCIDPage reads only the requested page. The offset counts hidden entries too.
func (c *Client) ListCIDPage(ctx context.Context, cookie, cid string, offset, limit int) ([]Entry, bool, error) {
	if cid == "" {
		cid = "0"
	}
	q := url.Values{
		"cid":      {cid},
		"offset":   {strconv.Itoa(offset)},
		"limit":    {strconv.Itoa(limit)},
		"show_dir": {"1"},
		"stdir":    {"1"},
		"cur":      {"1"},
		"o":        {"file_name"},
		"asc":      {"1"},
	}
	endpoint := c.webBase + "/files?" + q.Encode()
	if !IsCookieCredential(cookie) {
		endpoint = c.proBase + "/open/ufile/files?" + q.Encode()
	}
	raw, _, err := c.do(ctx, http.MethodGet, endpoint, cookie, "", nil)
	if err != nil {
		return nil, false, err
	}
	var wire struct {
		apiStatus
		Count json.Number `json:"count"`
		Data  []struct {
			FID  json.RawMessage `json:"fid"`
			CID  json.RawMessage `json:"cid"`
			PID  json.RawMessage `json:"pid"`
			FN   string          `json:"fn"`
			N    string          `json:"n"`
			FC   json.Number     `json:"fc"`
			FS   json.Number     `json:"fs"`
			S    json.Number     `json:"s"`
			PC   string          `json:"pc"`
			SHA1 string          `json:"sha1"`
			SHA  string          `json:"sha"`
			TE   json.RawMessage `json:"te"`
			TP   json.RawMessage `json:"tp"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, false, fmt.Errorf("解析 115 文件列表失败: %w", err)
	}
	if err := wire.check(); err != nil {
		return nil, false, err
	}
	var all []Entry
	seen := map[string]bool{}
	for _, d := range wire.Data {
		fid := rawID(d.FID)
		dcid := rawID(d.CID)
		pid := rawID(d.PID)
		isDir := d.FC.String() == "0" || (d.FC.String() == "" && fid == "")
		id := fid
		if id == "" {
			id = dcid
		}
		if pid == "" {
			pid = cid
		}
		name := firstNonEmpty(d.FN, d.N)
		sz, _ := d.FS.Int64()
		if sz == 0 {
			sz, _ = d.S.Int64()
		}
		ts := parseUnixTS(d.TE)
		if ts == 0 {
			ts = parseUnixTS(d.TP)
		}
		modTime := time.Time{}
		if ts > 0 {
			modTime = time.Unix(ts, 0)
		}
		if id == "" || seen[id] {
			return nil, false, fmt.Errorf("115 目录分页返回无效或重复的条目，偏移量 %d", offset)
		}
		seen[id] = true
		all = append(all, Entry{
			ID:       id,
			ParentID: pid,
			Name:     name,
			IsDir:    isDir,
			Size:     sz,
			PickCode: d.PC,
			SHA1:     firstNonEmpty(d.SHA1, d.SHA),
			ModTime:  modTime,
		})
	}

	total, err := wire.Count.Int64()
	if err == nil && len(all) == 0 && total > int64(offset) {
		return nil, false, errors.New("115 目录分页提前结束，请刷新后重试")
	}
	more := len(all) > 0 && (err != nil || int64(offset+len(all)) < total)
	return all, more, nil
}

// ListCID lists the full directory for path resolution and indexing.
func (c *Client) ListCID(ctx context.Context, cookie, cid string, bypassCache bool) ([]Entry, error) {
	if cid == "" {
		cid = "0"
	}
	cacheKey := accountCacheKey(cookie) + ":" + cid
	if !bypassCache {
		c.dirMu.Lock()
		if cd, ok := c.dirCache[cacheKey]; ok && time.Now().Before(cd.expires) {
			cp := append([]Entry(nil), cd.entries...)
			c.dirMu.Unlock()
			return cp, nil
		}
		c.dirMu.Unlock()
	}

	var all []Entry
	const limit = 200
	seen := make(map[string]bool)
	for offset := 0; ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, more, err := c.ListCIDPage(ctx, cookie, cid, offset, limit)
		if err != nil {
			return nil, err
		}
		for _, e := range page {
			if seen[e.ID] {
				return nil, fmt.Errorf("115 目录返回重复页，偏移量 %d", offset)
			}
			seen[e.ID] = true
		}
		all = append(all, page...)
		offset += len(page)
		if !more {
			break
		}
	}

	c.dirMu.Lock()
	now := time.Now()
	for key, cached := range c.dirCache {
		if now.After(cached.expires) {
			delete(c.dirCache, key)
		}
	}
	if _, exists := c.dirCache[cacheKey]; !exists && len(c.dirCache) >= maxDirCacheSize {
		var oldestKey string
		var oldest time.Time
		for key, cached := range c.dirCache {
			if oldestKey == "" || cached.expires.Before(oldest) {
				oldestKey, oldest = key, cached.expires
			}
		}
		if oldestKey != "" {
			delete(c.dirCache, oldestKey)
		}
	}
	c.dirCache[cacheKey] = cachedDir{entries: all, expires: now.Add(15 * time.Second)}
	c.dirMu.Unlock()
	return all, nil
}

func accountCacheKey(credential string) string {
	if uid := cookieValue(credential, "UID"); uid != "" {
		return uid
	}
	// OAuth credentials have no UID. Never share their directory or URL cache.
	return fmt.Sprintf("oauth-%x", sha256.Sum256([]byte(credential)))
}

func (c *Client) InvalidateCache(cookie string) {
	prefix := accountCacheKey(cookie) + ":"
	c.dirMu.Lock()
	for k := range c.dirCache {
		if strings.HasPrefix(k, prefix) {
			delete(c.dirCache, k)
		}
	}
	c.dirMu.Unlock()
}

// ResolvePath walks from rootCID along a relative path ("a/b/c") and returns the matching Entry.
func (c *Client) ResolvePath(ctx context.Context, cookie, rootCID, relPath string) (*Entry, error) {
	if rootCID == "" {
		rootCID = "0"
	}
	clean := strings.Trim(path.Clean("/"+strings.ReplaceAll(relPath, "\\", "/")), "/")
	if clean == "" || clean == "." {
		return &Entry{ID: rootCID, Name: "", IsDir: true, ModTime: time.Now()}, nil
	}
	segments := strings.Split(clean, "/")
	curCID := rootCID
	var matched *Entry
	for i, seg := range segments {
		entries, err := c.ListCID(ctx, cookie, curCID, false)
		if err != nil {
			return nil, err
		}
		found := false
		for idx := range entries {
			if entries[idx].Name == seg {
				e := entries[idx]
				matched = &e
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("115 路径不存在: %s: %w", relPath, os.ErrNotExist)
		}
		if i < len(segments)-1 {
			if !matched.IsDir {
				return nil, fmt.Errorf("不是目录: %s", seg)
			}
			curCID = matched.ID
		}
	}
	return matched, nil
}

// normalizeUACacheKey buckets User-Agent strings into a small fixed set of client
// families so callers cannot churn the 1024-entry urlCache with arbitrary UA noise.
func normalizeUACacheKey(ua string) string {
	lower := strings.ToLower(strings.TrimSpace(ua))
	switch {
	case lower == "", strings.Contains(lower, "fileshelf"):
		return "fileshelf"
	case strings.Contains(lower, "edg/"), strings.Contains(lower, "edge/"):
		return "edge"
	case strings.Contains(lower, "chrome/"), strings.Contains(lower, "crios/"):
		return "chrome"
	case strings.Contains(lower, "firefox/"), strings.Contains(lower, "fxios/"):
		return "firefox"
	case strings.Contains(lower, "safari/"):
		return "safari"
	case strings.Contains(lower, "vlc"):
		return "vlc"
	case strings.Contains(lower, "mpv"):
		return "mpv"
	case strings.Contains(lower, "iina"):
		return "iina"
	case strings.Contains(lower, "kodi"):
		return "kodi"
	case strings.Contains(lower, "curl/"):
		return "curl"
	case strings.Contains(lower, "wget/"):
		return "wget"
	case strings.Contains(lower, "android"):
		return "android"
	case strings.Contains(lower, "iphone"), strings.Contains(lower, "ipad"), strings.Contains(lower, "darwin"):
		return "ios"
	case strings.Contains(lower, "mozilla"):
		return "mozilla"
	default:
		return "other"
	}
}

// ResolveDirectDownload resolves a 115 download URL bound to the caller's User-Agent,
// matching JavStrm's encrypted Android download endpoint + singleflight TTL cache.
func (c *Client) ResolveDirectDownload(ctx context.Context, cookie, pickCode, userAgent string) (DirectDownload, error) {
	if pickCode == "" {
		return DirectDownload{}, errors.New("缺少 115 文件 pickcode")
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = defaultUserAgent
	}
	cacheKey := accountCacheKey(cookie) + "|" + pickCode + "|" + normalizeUACacheKey(userAgent)
	c.urlMu.Lock()
	if ce, ok := c.urlCache[cacheKey]; ok && time.Now().Before(ce.expires) {
		dl := ce.dl
		c.urlMu.Unlock()
		return dl, nil
	}
	c.urlMu.Unlock()

	val, err, _ := c.urlFlight.Do(cacheKey, func() (any, error) {
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		dl, err := c.fetchDownloadURL(flightCtx, cookie, pickCode, userAgent)
		if err != nil {
			return DirectDownload{}, err
		}
		exp := computeURLExpiry(dl.URL, time.Now())
		if time.Now().Before(exp) {
			c.urlMu.Lock()
			if len(c.urlCache) >= 1024 {
				// Evict oldest
				var oldestKey string
				var oldest time.Time
				for k, v := range c.urlCache {
					if oldestKey == "" || v.expires.Before(oldest) {
						oldestKey, oldest = k, v.expires
					}
				}
				delete(c.urlCache, oldestKey)
			}
			c.urlCache[cacheKey] = cachedURL{dl: dl, expires: exp}
			c.urlMu.Unlock()
		}
		return dl, nil
	})
	if err != nil {
		return DirectDownload{}, err
	}
	return val.(DirectDownload), nil
}

func (c *Client) fetchDownloadURL(ctx context.Context, cookie, pickCode, userAgent string) (DirectDownload, error) {
	endpoint := c.proBase + "/open/ufile/downurl"
	form := url.Values{"pick_code": {pickCode}}
	if IsCookieCredential(cookie) {
		payload, _ := json.Marshal(struct {
			PickCode string `json:"pick_code"`
		}{PickCode: pickCode})
		endpoint = c.proBase + "/android/2.0/ufile/download"
		form = url.Values{"data": {rsaEncrypt115(payload)}}
	}
	raw, resp, err := c.do(ctx, http.MethodPost, endpoint, cookie, userAgent, form)
	if err != nil {
		return DirectDownload{}, fmt.Errorf("获取 115 直链失败: %w", err)
	}
	var wire struct {
		apiStatus
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return DirectDownload{}, err
	}
	if err := wire.check(); err != nil {
		return DirectDownload{}, err
	}
	data := wire.Data
	var enc string
	if json.Unmarshal(data, &enc) == nil && enc != "" {
		dec, derr := rsaDecrypt115(enc)
		if derr != nil {
			return DirectDownload{}, fmt.Errorf("解密 115 下载地址失败: %w", derr)
		}
		data = dec
	}
	dlURL := findDownloadURL(data)
	if dlURL == "" {
		return DirectDownload{}, errors.New("115 未返回有效下载地址")
	}
	return DirectDownload{
		URL:       dlURL,
		Cookie:    mergeCookies(cookie, resp),
		UserAgent: userAgent,
	}, nil
}

// Write operations on 115

func (c *Client) Mkdir(ctx context.Context, cookie, parentCID, name string) (string, error) {
	endpoint := c.proBase + "/open/folder/add"
	form := url.Values{"pid": {parentCID}, "file_name": {name}}
	if IsCookieCredential(cookie) {
		endpoint = c.webBase + "/files/add"
		form = url.Values{"pid": {parentCID}, "cname": {name}}
	}
	raw, _, err := c.do(ctx, http.MethodPost, endpoint, cookie, "", form)
	if err != nil {
		return "", err
	}
	var wire struct {
		apiStatus
		CID  json.RawMessage `json:"cid"`
		Data struct {
			FileID json.RawMessage `json:"file_id"`
			CID    json.RawMessage `json:"cid"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return "", err
	}
	if err := wire.check(); err != nil {
		return "", err
	}
	c.InvalidateCache(cookie)
	return firstNonEmpty(rawID(wire.Data.FileID), rawID(wire.Data.CID), rawID(wire.CID)), nil
}

func (c *Client) Rename(ctx context.Context, cookie, fileID, newName string) error {
	endpoint := c.proBase + "/open/ufile/update"
	form := url.Values{"file_id": {fileID}, "file_name": {newName}}
	if IsCookieCredential(cookie) {
		endpoint = c.webBase + "/files/batch_rename"
		form = url.Values{"files_new_name[" + fileID + "]": {newName}}
	}
	raw, _, err := c.do(ctx, http.MethodPost, endpoint, cookie, "", form)
	if err != nil {
		return err
	}
	var wire apiStatus
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	if err := wire.check(); err != nil {
		return err
	}
	c.InvalidateCache(cookie)
	return nil
}

func (c *Client) Move(ctx context.Context, cookie, fileID, dstCID string) error {
	endpoint := c.proBase + "/open/ufile/move"
	form := url.Values{"file_ids": {fileID}, "to_cid": {dstCID}}
	if IsCookieCredential(cookie) {
		endpoint = c.webBase + "/files/move"
		form = url.Values{"fid": {fileID}, "pid": {dstCID}}
	}
	raw, _, err := c.do(ctx, http.MethodPost, endpoint, cookie, "", form)
	if err != nil {
		return err
	}
	var wire apiStatus
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	if err := wire.check(); err != nil {
		return err
	}
	c.InvalidateCache(cookie)
	return nil
}

func (c *Client) Copy(ctx context.Context, cookie, fileID, dstCID string) error {
	endpoint := c.proBase + "/open/ufile/copy"
	form := url.Values{"file_id": {fileID}, "pid": {dstCID}}
	if IsCookieCredential(cookie) {
		endpoint = c.webBase + "/files/copy"
		form = url.Values{"fid[0]": {fileID}, "pid": {dstCID}}
	}
	raw, _, err := c.do(ctx, http.MethodPost, endpoint, cookie, "", form)
	if err != nil {
		return err
	}
	var wire apiStatus
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	if err := wire.check(); err != nil {
		return err
	}
	c.InvalidateCache(cookie)
	return nil
}

func (c *Client) Remove(ctx context.Context, cookie, fileID string) error {
	endpoint := c.proBase + "/open/ufile/delete"
	form := url.Values{"file_ids": {fileID}}
	if IsCookieCredential(cookie) {
		endpoint = c.webBase + "/rb/delete"
		form = url.Values{"fid": {fileID}}
	}
	raw, _, err := c.do(ctx, http.MethodPost, endpoint, cookie, "", form)
	if err != nil {
		return err
	}
	var wire apiStatus
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	if err := wire.check(); err != nil {
		return err
	}
	c.InvalidateCache(cookie)
	return nil
}

// Helpers

func rawID(raw json.RawMessage) string {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "null" {
		return ""
	}
	return s
}

func parseUnixTS(raw json.RawMessage) int64 {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func computeURLExpiry(address string, now time.Time) time.Time {
	exp := now.Add(5 * time.Minute)
	u, err := url.Parse(address)
	if err != nil {
		return now
	}
	for _, k := range []string{"t", "expires", "expire"} {
		if v := u.Query().Get(k); v != "" {
			if ts, err := strconv.ParseInt(v, 10, 64); err == nil {
				upstream := time.Unix(ts, 0).Add(-time.Minute)
				if upstream.Before(exp) {
					exp = upstream
				}
			}
		}
	}
	return exp
}

func mergeCookies(base string, resp *http.Response) string {
	req := &http.Request{Header: make(http.Header)}
	if IsCookieCredential(base) {
		req.Header.Set("Cookie", base)
	}
	if resp == nil {
		return req.Header.Get("Cookie")
	}
	existing := req.Cookies()
	for _, inc := range resp.Cookies() {
		replaced := false
		for i, c := range existing {
			if c.Name == inc.Name {
				existing[i], replaced = inc, true
				break
			}
		}
		if !replaced {
			existing = append(existing, inc)
		}
	}
	req.Header.Del("Cookie")
	for _, c := range existing {
		req.AddCookie(c)
	}
	return req.Header.Get("Cookie")
}

func findDownloadURL(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var walk func(any) string
	walk = func(node any) string {
		switch m := node.(type) {
		case map[string]any:
			for _, k := range []string{"file_url", "file_url_302", "url"} {
				if s, ok := m[k].(string); ok {
					if u, err := url.Parse(s); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && !strings.ContainsAny(s, "\r\n") {
						return s
					}
				}
			}
			for _, child := range m {
				if u := walk(child); u != "" {
					return u
				}
			}
		case []any:
			for _, child := range m {
				if u := walk(child); u != "" {
					return u
				}
			}
		}
		return ""
	}
	return walk(v)
}
