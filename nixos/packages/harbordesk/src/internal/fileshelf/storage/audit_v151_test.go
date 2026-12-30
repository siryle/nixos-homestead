package storage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProxyHTTPSecurityAndLimits(t *testing.T) {
	mgr := NewManager()

	// Semaphore must be initialized with bounded capacity.
	if cap(mgr.proxySem) != maxConcurrentProxyStreams {
		t.Fatalf("proxySem cap = %d, want %d", cap(mgr.proxySem), maxConcurrentProxyStreams)
	}

	// Redirect strips Cookie and Authorization and blocks link-local IPs.
	var gotCookie, gotAuth string
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer dest.Close()

	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL, http.StatusFound)
	}))
	defer src.Close()

	req, _ := http.NewRequest(http.MethodGet, src.URL, nil)
	req.Header.Set("Cookie", "UID=secret")
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := mgr.ProxyHTTP.Do(req)
	if err != nil {
		t.Fatalf("unexpected redirect error: %v", err)
	}
	resp.Body.Close()
	if gotCookie != "" {
		t.Fatalf("expected Cookie stripped on redirect, got %q", gotCookie)
	}
	if gotAuth != "" {
		t.Fatalf("expected Authorization stripped on redirect, got %q", gotAuth)
	}

	// Blocked outbound IP (metadata endpoint) must be rejected by SafeRedirectCheck.
	metaRedirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer metaRedirect.Close()
	if _, err := mgr.ProxyHTTP.Get(metaRedirect.URL); err == nil {
		t.Fatal("expected redirect to 169.254.169.254 to be blocked")
	}

	// openProxyFile enforces maxProxyFileBytes.
	if _, err := mgr.openProxyFile(context.Background(), &DownloadTarget{
		ProxyURL: dest.URL,
		Size:     maxProxyFileBytes + 1,
	}); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("expected size limit error, got %v", err)
	}

	// ServeDownload returns 503 when proxySem is saturated.
	for i := 0; i < maxConcurrentProxyStreams; i++ {
		mgr.proxySem <- struct{}{}
	}
	defer func() {
		for i := 0; i < maxConcurrentProxyStreams; i++ {
			<-mgr.proxySem
		}
	}()
	rec := httptest.NewRecorder()
	mgr.ServeDownload(rec, httptest.NewRequest(http.MethodGet, "/dl", nil), &DownloadTarget{
		Name:     "f.bin",
		Size:     2,
		ProxyURL: dest.URL,
	}, false)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when proxySem full, got %d", rec.Code)
	}
}
