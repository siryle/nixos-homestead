package api

import (
	"archive/zip"
	"bytes"
	"fmt"
	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/store"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSharePolicyAndUploadIsolation(t *testing.T) {
	s := fileTestServer(t)
	u, e := s.DB.CreateUser("owner", "unused", "admin")
	if e != nil {
		t.Fatal(e)
	}
	root := t.TempDir()
	if mp := os.Getenv("HD_TEST_MEDIA_DIR"); mp != "" {
		var err error
		root, err = os.MkdirTemp(mp, "collection-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(root)
	}
	m, e := s.DB.CreateMount("test", "test", root, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(root+"/original", []byte("preserve"), 0600); e != nil {
		t.Fatal(e)
	}
	token, e := s.Auth.IssueToken(u, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	call := func(method, path, body string, c *http.Cookie, admin bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-HarborDesk-Upload", "1")
		if c != nil {
			r.AddCookie(c)
		}
		if admin {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.Router().ServeHTTP(w, r)
		return w
	}
	sh, e := s.DB.CreateShare(&store.Share{UserID: u.ID, MountID: m.ID, Name: "cap", Token: "quota", AllowDownload: true, MaxDownloads: 2, RelPath: "original"})
	if e != nil {
		t.Fatal(e)
	}
	policy := fmt.Sprintf("/api/shares/%d/pause", sh.ID)
	if w := call("POST", policy, fmt.Sprintf(`{"starts":%d,"preview":"image"}`, time.Now().Unix()+3600), nil, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/api/public/shares/quota/raw", "", nil, false); w.Code != 403 {
		t.Fatal("premature access", w.Code)
	}
	if w := call("POST", policy, `{"starts":0,"preview":"image"}`, nil, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := call("GET", "/api/public/shares/quota/raw", "", nil, false); w.Code != 403 {
		t.Fatal("preview restriction", w.Code)
	}
	if w := call("POST", policy, `{"starts":0,"preview":"all"}`, nil, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	var wg sync.WaitGroup
	var count atomic.Int32
	for range 12 {
		wg.Go(func() {
			if s.reserveDownload(sh.ID) {
				count.Add(1)
			}
		})
	}
	wg.Wait()
	if count.Load() != 2 {
		t.Fatalf("quota: %v", count.Load())
	}
	if w := call("GET", "/api/public/shares/quota/raw", "", nil, false); w.Code != 429 {
		t.Fatalf("quota bypass %d %s", w.Code, w.Body.String())
	}
	hash, e := auth.HashPassword("sample-code")
	if e != nil {
		t.Fatal(e)
	}
	d, e := s.DB.CreateShare(&store.Share{UserID: u.ID, MountID: m.ID, Name: "collect", IsDir: true, Token: "drop", Collect: true, PasswordHash: hash})
	if e != nil {
		t.Fatal(e)
	}
	signed, e := s.Auth.IssueShareToken(d)
	if e != nil {
		t.Fatal(e)
	}
	c := &http.Cookie{Name: shareUnlockCookie("drop"), Value: signed}
	base := "/api/public/shares/drop"
	for _, p := range []string{"/raw?sub=original", "/list", "/thumb?sub=original"} {
		if w := call("GET", base+p, "", c, false); w.Code < 400 {
			t.Fatalf("collection leaked %s", p)
		}
	}
	for _, p := range []string{"../bad", ".env", "x%2Fy"} {
		if w := call("POST", base+"/collect?name="+p, "x", c, false); w.Code < 400 {
			t.Fatal("invalid name accepted")
		}
	}
	if w := call("POST", base+"/collect?name=original", "new", nil, false); w.Code < 400 {
		t.Fatal("no code accepted")
	}
	if w := call("POST", base+"/collect?name=original", "new", c, false); w.Code != 201 {
		t.Fatalf("upload %d %s", w.Code, w.Body.String())
	}
	b, _ := os.ReadFile(root + "/original")
	entries, _ := os.ReadDir(root)
	if string(b) != "preserve" || len(entries) != 2 {
		t.Fatal("upload collision")
	}
	route := fmt.Sprintf("/api/shares/%d", d.ID)
	s.Cfg.ConfigDir = t.TempDir()
	check := func(method, route, body string, c *http.Cookie, admin bool, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := call(method, route, body, c, admin)
		if w.Code != status {
			t.Fatalf("%s %s: %d %q", method, route, w.Code, w.Body.String())
		}
		return w
	}
	check("POST", route+"/pause", `{"starts":0,"preview":"all","limits":{"Review":true}}`, nil, true, 200)
	check("POST", base+"/collect?name=pending.txt", "review", c, false, 201)
	pending := func() string {
		t.Helper()
		files, err := os.ReadDir(s.inbox(d.ID))
		if err != nil || len(files) != 1 {
			t.Fatal(err, files)
		}
		return files[0].Name()
	}
	name := pending()
	if _, e := os.Stat(root + "/" + name); !os.IsNotExist(e) {
		t.Fatal("not isolated")
	}
	check("DELETE", route, "", nil, true, 409)
	check("POST", route+"/pause", fmt.Sprintf(`{"file":%q,"decision":"accept"}`, name), nil, true, 200)
	if content, e := os.ReadFile(root + "/" + name); e != nil || string(content) != "review" {
		t.Fatal(e, string(content))
	}
	check("POST", base+"/collect?name=reject.txt", "discard", c, false, 201)
	check("POST", route+"/pause", fmt.Sprintf(`{"file":%q,"decision":"reject"}`, pending()), nil, true, 200)
	if files, e := os.ReadDir(s.inbox(d.ID)); e != nil || len(files) > 0 {
		t.Fatal(e, files)
	}
	shared, e := s.DB.CreateShare(&store.Share{UserID: u.ID, MountID: m.ID, Name: "group", Token: "batch", IsDir: true, AllowDownload: true})
	if e != nil {
		t.Fatal(e)
	}
	url := "/api/public/shares/batch/"
	w := check("GET", url+"zip?file=original&file="+name, "", nil, false, 200)
	z, e := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if e != nil || len(z.File) != 2 {
		t.Fatal(e)
	}
	check("GET", url+"zip?file=../secret", "", nil, false, 404)
	check("POST", fmt.Sprintf("/api/shares/%d/pause", shared.ID), `{"starts":0,"preview":"all","limits":{"Budget":8,"Label":"test"}}`, nil, true, 200)
	check("GET", url+"zip?file=original", "", nil, false, 403)
	check("GET", url+"raw?sub=original&download=1", "", nil, false, 200)
	check("GET", url+"raw?sub=original&download=1", "", nil, false, 429)
	if w := call("GET", route+"/events", "", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "收集") {
		t.Fatalf("missing audit: %s", w.Body.String())
	}
	if w := call("POST", route+"/pause", `{"paused":true}`, nil, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := call("POST", base+"/collect?name=file", "new", c, false); w.Code < 400 {
		t.Fatal("paused share accepted upload")
	}
}

func TestShareRangeDownloadQuotaNoDoubleCount(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"", false},
		{"bytes=0-1023", false},
		{"bytes=0-", false},
		{"bytes=-500", false},
		{"bytes=1-10", true},
		{"bytes=1024-2047", true},
		{"bytes=1024-", true},
		{"BYTES=512-1023", true},
		{"items=10-20", false},
	} {
		if got := isContinuationRange(tc.raw); got != tc.want {
			t.Errorf("isContinuationRange(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	s := fileTestServer(t)
	u, err := s.DB.CreateUser("range-owner", "unused", "admin")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	m, err := s.DB.CreateMount("range", "range", root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/video.bin", []byte("0123456789ABCDEF"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh, err := s.DB.CreateShare(&store.Share{
		UserID: u.ID, MountID: m.ID, Name: "video", Token: "rngtok",
		AllowDownload: true, MaxDownloads: 1, RelPath: "video.bin",
	})
	if err != nil {
		t.Fatal(err)
	}

	doGet := func(rng string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/public/shares/rngtok/raw?download=1", nil)
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		w := httptest.NewRecorder()
		s.Router().ServeHTTP(w, r)
		return w
	}

	// Initial chunk (start=0) consumes the single allowed download.
	if w := doGet("bytes=0-3"); w.Code != http.StatusPartialContent {
		t.Fatalf("initial range status = %d, body = %s", w.Code, w.Body.String())
	}
	// Continuation chunk (start>0) must not fail with 429 or double-count.
	if w := doGet("bytes=4-7"); w.Code != http.StatusPartialContent {
		t.Fatalf("continuation range status = %d, body = %s", w.Code, w.Body.String())
	}
	got, err := s.DB.GetShareByID(sh.ID)
	if err != nil || got.Downloads != 1 {
		t.Fatalf("expected Downloads=1 after initial+continuation range, got %+v err=%v", got, err)
	}
	// A new initial request (start=0) must now be rejected with 429.
	if w := doGet("bytes=0-3"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second initial range status = %d, want 429", w.Code)
	}
	// Multi-range bypass (bytes=1-15, 0-0) must be rejected with 429.
	if w := doGet("bytes=1-15, 0-0"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("multi-range bypass status = %d, want 429", w.Code)
	}
	// A different client attempting Range: bytes=1- without a lease must be rejected with 429.
	rOther := httptest.NewRequest(http.MethodGet, "/api/public/shares/rngtok/raw?download=1", nil)
	rOther.RemoteAddr = "192.0.2.99:55555"
	rOther.Header.Set("Range", "bytes=1-15")
	wOther := httptest.NewRecorder()
	s.Router().ServeHTTP(wOther, rOther)
	if wOther.Code != http.StatusTooManyRequests {
		t.Fatalf("unleased other-client continuation range status = %d, want 429", wOther.Code)
	}
}
