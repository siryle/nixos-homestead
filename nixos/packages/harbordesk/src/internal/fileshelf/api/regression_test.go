package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/config"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/fileshelf/store"
)

func fileTestServer(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "files.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(&config.Config{Secret: []byte(strings.Repeat("x", 64)), CacheDir: filepath.Join(root, "thumbs"), UploadTmpDir: filepath.Join(root, "uploads")}, db, nil)
	t.Cleanup(func() { s.Tasks.Close(); _ = s.Close(); db.Close() })
	return s
}

func TestWebDAVLimitsFailedAuthenticationWithoutLimitingHealthyReads(t *testing.T) {
	s := fileTestServer(t)
	hash, err := auth.HashPassword("dav-test-only")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.CreateUser("reader", hash, "user"); err != nil {
		t.Fatal(err)
	}
	request := func(credential string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PROPFIND", "/dav/", nil)
		r.Header.Set("Depth", "0")
		r.SetBasicAuth("reader", credential)
		w := httptest.NewRecorder()
		s.Router().ServeHTTP(w, r)
		return w
	}
	for i := 0; i < 12; i++ {
		if w := request("dav-test-only"); w.Code != 207 {
			t.Fatalf("healthy request %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	for i := 0; i < 5; i++ {
		s.authLimiter.Failed(httptest.NewRequest("PROPFIND", "/dav/", nil), "reader")
	}
	w := request("wrong")
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("failed budget not enforced: %d %v", w.Code, w.Header())
	}
	if !s.allowAuthAttempt(httptest.NewRequest("POST", "/api/auth/login", nil), "login", "reader") {
		t.Fatal("WebDAV exhausted the separate web login budget")
	}
}

func TestSearchAppliesPermissionFilterBeforeResultLimit(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("reader", "unused", "user")
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.DB.CreateMount("data", "data", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.SetPermission(u.ID, m.ID, "visible", "ro"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 90; i++ {
		p := fmt.Sprintf("private/report-%03d.txt", i)
		s.Indexer.UpsertMeta(m.ID, p, filepath.Base(p), false, 1, 2000)
	}
	for i := 0; i < 85; i++ {
		p := fmt.Sprintf("visible/report-%03d.txt", i)
		s.Indexer.UpsertMeta(m.ID, p, filepath.Base(p), false, 1, 1000)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/search?q=report", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, r)
	var result struct {
		Items []fsops.FileItem `json:"items"`
	}
	if w.Code != 200 {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 80 {
		t.Fatalf("got %d visible results, want 80", len(result.Items))
	}
	seen := map[string]bool{}
	for _, item := range result.Items {
		if !strings.HasPrefix(item.RelPath, "visible/") || seen[item.RelPath] {
			t.Fatalf("invalid result: %+v", item)
		}
		seen[item.RelPath] = true
	}
}

func TestUploadRequiresExplicitConflictDecision(t *testing.T) {
	for _, choice := range []string{"rename", "overwrite"} {
		t.Run(choice, func(t *testing.T) {
			s := fileTestServer(t)
			u, err := s.DB.CreateUser("admin", "unused", "admin")
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			m, err := s.DB.CreateMount("data", "data", root, false)
			if err != nil {
				t.Fatal(err)
			}
			sess, _, err := s.Uploads.Init(u.ID, m.ID, root, "file.txt", 3, 3)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Uploads.WriteChunk(sess.ID, u.ID, 0, strings.NewReader("new")); err != nil {
				t.Fatal(err)
			}
			token, err := s.Auth.IssueToken(u, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(root, "file.txt")
			if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			finish := func(action string, want int) {
				req := httptest.NewRequest("POST", "/api/upload/complete", strings.NewReader(fmt.Sprintf(`{"uploadId":%q,"mountId":%d,"conflict":%q}`, sess.ID, m.ID, action)))
				req.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				s.Router().ServeHTTP(w, req)
				if w.Code != want {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
			}
			finish("", 409)
			if raw, _ := os.ReadFile(dst); string(raw) != "old" {
				t.Fatal("conflict lost original")
			}
			finish(choice, 200)
			if choice == "rename" {
				if raw, _ := os.ReadFile(dst); string(raw) != "old" {
					t.Fatal("rename lost original")
				}
				dst = filepath.Join(root, "file (1).txt")
			}
			if raw, _ := os.ReadFile(dst); string(raw) != "new" {
				t.Fatalf("bad upload %q", raw)
			}
		})
	}
}

func TestFailedSMBUploadCanRetrySameSession(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("admin", "unused", "admin")
	if err != nil {
		t.Fatal(err)
	}
	// Empty host fails locally without depending on any external SMB server.
	m, err := s.DB.CreateMountWithKind("offline", "offline", store.MountKindSMB, "smb://offline", `{}`, false)
	if err != nil {
		t.Fatal(err)
	}
	sess, _, err := s.Uploads.Init(u.ID, m.ID, s.Cfg.UploadTmpDir, "file.txt", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Uploads.WriteChunk(sess.ID, u.ID, 0, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		r := httptest.NewRequest("POST", "/api/upload/complete", strings.NewReader(fmt.Sprintf(`{"uploadId":%q,"mountId":%d}`, sess.ID, m.ID)))
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		s.Router().ServeHTTP(w, r)
		if w.Code != 500 || !strings.Contains(w.Body.String(), "SMB") {
			t.Fatalf("attempt %d lost session: %d %s", attempt, w.Code, w.Body.String())
		}
		if _, err := s.Uploads.Session(sess.ID, u.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRemoteDeleteRequiresExplicitPermanentConfirmation(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("admin", "unused", "admin")
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{store.MountKindSMB, store.MountKind115} {
		m, err := s.DB.CreateMountWithKind(kind, kind, kind, kind+":offline", `{}`, false)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/files/delete", strings.NewReader(fmt.Sprintf(`{"mountId":%d,"paths":["precious.txt"]}`, m.ID)))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.Router().ServeHTTP(w, r)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "永久删除") {
			t.Fatalf("%s: %d %s", kind, w.Code, w.Body.String())
		}
	}
}
