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
