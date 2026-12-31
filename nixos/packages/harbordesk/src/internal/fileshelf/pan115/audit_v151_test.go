package pan115

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeUACacheKeyAndSafeTransports(t *testing.T) {
	ua1 := normalizeUACacheKey("Mozilla/5.0 (Windows NT 10.0) Chrome/120.0.0.1")
	ua2 := normalizeUACacheKey("Mozilla/5.0 (Macintosh; Intel Mac OS X) Chrome/121.0.0.0")
	if ua1 == ua2 || len(ua1) != 16 || len(ua2) != 16 {
		t.Fatalf("expected distinct UAs to have distinct 16-hex cache keys (115 binds URLs to exact UA), got %q and %q", ua1, ua2)
	}
	if ua1 != normalizeUACacheKey("  Mozilla/5.0 (Windows NT 10.0) Chrome/120.0.0.1  ") {
		t.Fatal("expected identical UAs (trimmed) to share cache key")
	}
	if normalizeUACacheKey("") != normalizeUACacheKey(defaultUserAgent) {
		t.Fatal("expected empty UA to map to defaultUserAgent cache key")
	}

	metaRedirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer metaRedirect.Close()

	c := NewClient()
	if _, err := c.httpClient.Get(metaRedirect.URL); err == nil {
		t.Fatal("expected pan115 client to block loopback/private and metadata targets")
	}

	qr := NewQRManager()
	if _, err := qr.http.Get(metaRedirect.URL); err == nil {
		t.Fatal("expected pan115 QRManager to block redirect to 169.254.169.254")
	}
}
