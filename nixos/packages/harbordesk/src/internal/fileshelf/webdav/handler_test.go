package webdav

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/store"
)

func TestWebDAVRequiresAuthAndRateLimitsFailures(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "dav.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	authSvc := auth.New(db, []byte("test-secret"))
	limiter := auth.NewAttemptLimiter()
	srv := New(db, authSvc, nil, limiter)

	// Missing BasicAuth -> 401
	req := httptest.NewRequest(http.MethodOptions, "/dav/", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}

	// Repeated invalid credentials eventually trigger 429
	got429 := false
	for i := 0; i < 20; i++ {
		r := httptest.NewRequest(http.MethodOptions, "/dav/", nil)
		r.RemoteAddr = "198.51.100.10:12345"
		r.SetBasicAuth("nobody", "wrongpass")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code == http.StatusTooManyRequests {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("expected WebDAV auth rate limiter to return 429 after repeated failures")
	}
}

func TestWebDAVAuthCacheAndTokenVersionInvalidation(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "dav-cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	hash, err := auth.HashPassword("pw123456")
	if err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser("bob", hash, "user")
	if err != nil {
		t.Fatal(err)
	}
	authSvc := auth.New(db, []byte("test-secret-key-for-webdav-cache"))
	srv := New(db, authSvc, nil, auth.NewAttemptLimiter())

	got, err := srv.authenticateWebDAV("bob", "pw123456")
	if err != nil || got == nil || got.ID != u.ID {
		t.Fatalf("first auth failed: %+v %v", got, err)
	}
	srv.cacheMu.Lock()
	cacheLen := len(srv.authCache)
	srv.cacheMu.Unlock()
	if cacheLen != 1 {
		t.Fatalf("expected 1 cached credential, got %d", cacheLen)
	}
	// Second call hits cache.
	got2, err := srv.authenticateWebDAV("bob", "pw123456")
	if err != nil || got2 == nil || got2.ID != u.ID {
		t.Fatalf("cached auth failed: %+v %v", got2, err)
	}
	// Password update increments token_version -> old password must fail immediately.
	newHash, _ := auth.HashPassword("newpw789")
	if err := db.UpdateUserPassword(u.ID, newHash); err != nil {
		t.Fatal(err)
	}
	got3, err := srv.authenticateWebDAV("bob", "pw123456")
	if err != nil || got3 != nil {
		t.Fatalf("stale cached password must be rejected after password change, got %+v %v", got3, err)
	}
}
