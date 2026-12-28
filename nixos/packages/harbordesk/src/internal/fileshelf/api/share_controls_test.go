package api

import (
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
