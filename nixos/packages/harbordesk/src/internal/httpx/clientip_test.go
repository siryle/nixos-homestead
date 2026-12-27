package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIPWithTrustedProxies(t *testing.T) {
	trusted := ParseTrustedProxies("127.0.0.1/32, 10.0.0.0/8")

	// Untrusted peer must ignore X-Forwarded-For completely.
	rUntrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	rUntrusted.RemoteAddr = "198.51.100.5:4321"
	rUntrusted.Header.Set("X-Forwarded-For", "203.0.113.99")
	if got := ClientIPWithProxies(rUntrusted, trusted); got != "198.51.100.5" {
		t.Fatalf("untrusted peer got %q, want 198.51.100.5", got)
	}

	// Trusted proxy parses right-to-left skipping trusted hops.
	rTrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	rTrusted.RemoteAddr = "127.0.0.1:5555"
	rTrusted.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.7, 10.1.2.3")
	if got := ClientIPWithProxies(rTrusted, trusted); got != "203.0.113.7" {
		t.Fatalf("trusted proxy got %q, want 203.0.113.7", got)
	}

	// Empty trusted list never trusts X-Forwarded-For.
	if got := ClientIPWithProxies(rTrusted, nil); got != "127.0.0.1" {
		t.Fatalf("empty trusted list got %q, want 127.0.0.1", got)
	}
}
