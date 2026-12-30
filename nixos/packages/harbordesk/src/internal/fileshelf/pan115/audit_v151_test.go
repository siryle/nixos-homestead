package pan115

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeUACacheKeyAndSafeTransports(t *testing.T) {
	ua1 := normalizeUACacheKey("Mozilla/5.0 (Windows NT 10.0) Chrome/120.0.0.1 noise-1")
	ua2 := normalizeUACacheKey("Mozilla/5.0 (Windows NT 10.0) Chrome/121.0.9999.0 noise-9999")
	if ua1 != ua2 || ua1 != "chrome" {
		t.Fatalf("expected noisy Chrome UAs to share bucket, got %q and %q", ua1, ua2)
	}
	if got := normalizeUACacheKey("RandomScanner/99999"); got != "other" {
		t.Fatalf("expected unknown UA bucket 'other', got %q", got)
	}
	if got := normalizeUACacheKey("ArbitraryJunk/12345"); got != "other" {
		t.Fatalf("expected unknown UA bucket 'other', got %q", got)
	}

	metaRedirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer metaRedirect.Close()

	c := NewClient()
	if _, err := c.httpClient.Get(metaRedirect.URL); err == nil {
		t.Fatal("expected pan115 client to block redirect to 169.254.169.254")
	}

	qr := NewQRManager()
	if _, err := qr.http.Get(metaRedirect.URL); err == nil {
		t.Fatal("expected pan115 QRManager to block redirect to 169.254.169.254")
	}
}
