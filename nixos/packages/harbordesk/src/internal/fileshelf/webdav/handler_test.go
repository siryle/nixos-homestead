package webdav

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/store"
)

func TestRevocationRejectsDelayedCachePublication(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u, err := db.CreateUser("audit", "unused", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetUserTOTP(u.ID, true, "test-placeholder", "[]"); err != nil {
		t.Fatal(err)
	}
	u, err = db.GetUserByID(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	plain, hash, err := auth.GenerateWebDAVAppPassword()
	if err != nil {
		t.Fatal(err)
	}
	item, err := db.CreateWebDAVAppPassword(u.ID, "device", hash)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(db, auth.New(db, []byte("test-key")), nil, auth.NewAttemptLimiter())
	key := srv.authCacheKey(u.Username, plain, u.TokenVersion)
	_, generation := srv.cacheCheck(key, u.ID, time.Now())
	// A has read and verified the credential before B revokes it.
	rows, err := db.ListWebDAVAppPasswordHashes(u.ID)
	if err != nil || len(rows) != 1 || rows[0].Hash != hash {
		t.Fatal("credential verification failed")
	}
	if _, err := db.DeleteWebDAVAppPassword(u.ID, item.ID); err != nil {
		t.Fatal(err)
	}
	srv.InvalidateUser(u.ID)
	if srv.cacheStore(key, u.ID, time.Now(), generation) {
		t.Fatal("revoked request repopulated cache")
	}
	if got, err := srv.authenticateWebDAV(u.Username, plain); err != nil || got != nil {
		t.Fatal("revoked credential accepted")
	}
}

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

func TestWebDAVInvalidateUserClearsCache(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "dav-inv.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	hash, err := auth.HashPassword("pw123456")
	if err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser("carol", hash, "user")
	if err != nil {
		t.Fatal(err)
	}
	plain, appHash, err := auth.GenerateWebDAVAppPassword()
	if err != nil {
		t.Fatal(err)
	}
	item, err := db.CreateWebDAVAppPasswordLimited(u.ID, "phone", appHash, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetUserTOTP(u.ID, true, "enc-secret", "[]"); err != nil {
		t.Fatal(err)
	}
	authSvc := auth.New(db, []byte("test-secret-key-for-webdav-inv"))
	srv := New(db, authSvc, nil, auth.NewAttemptLimiter())

	got, err := srv.authenticateWebDAV("carol", plain)
	if err != nil || got == nil || got.ID != u.ID {
		t.Fatalf("app password auth failed: %+v %v", got, err)
	}
	if deleted, err := db.DeleteWebDAVAppPassword(u.ID, item.ID); err != nil || !deleted {
		t.Fatalf("delete app password failed: %v %v", deleted, err)
	}
	srv.InvalidateUser(u.ID)
	gotAfter, err := srv.authenticateWebDAV("carol", plain)
	if err != nil || gotAfter != nil {
		t.Fatalf("revoked app password must fail immediately after InvalidateUser, got %+v %v", gotAfter, err)
	}
}
