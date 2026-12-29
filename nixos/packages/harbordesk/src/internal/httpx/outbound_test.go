package httpx

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestIsBlockedOutboundIP(t *testing.T) {
	for _, s := range []string{"0.0.0.0", "0.1.2.3", "169.254.169.254", "169.254.0.1", "fe80::1", "::", "224.0.0.1", "ff02::1"} {
		if !IsBlockedOutboundIP(net.ParseIP(s)) {
			t.Errorf("expected %s blocked", s)
		}
	}
	if !IsBlockedOutboundIP(nil) {
		t.Error("expected nil IP blocked")
	}
	for _, s := range []string{"127.0.0.1", "::1", "10.0.0.1", "172.16.0.5", "192.168.1.50", "8.8.8.8"} {
		if IsBlockedOutboundIP(net.ParseIP(s)) {
			t.Errorf("expected %s allowed", s)
		}
	}
}

func TestSafeDialContextBlocksMetadata(t *testing.T) {
	dial := DefaultSafeDialContext(2 * time.Second)
	if _, err := dial(context.Background(), "tcp", "169.254.169.254:80"); err == nil {
		t.Fatal("expected metadata dial to be blocked")
	}
	if _, err := dial(context.Background(), "tcp", "0.0.0.0:80"); err == nil {
		t.Fatal("expected unspecified dial to be blocked")
	}
}

func TestSafeRedirectCheck(t *testing.T) {
	check := SafeRedirectCheck(3, nil)
	mustURL := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}

	// Cross-host redirect strips Authorization.
	req := &http.Request{URL: mustURL("https://other.example/path"), Header: http.Header{"Authorization": {"Bearer secret"}}}
	via := []*http.Request{{URL: mustURL("https://origin.example/start")}}
	if err := check(req, via); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.Header.Get("Authorization") != "" {
		t.Fatal("expected Authorization stripped on cross-host redirect")
	}

	// Same-origin redirect keeps Authorization.
	reqSame := &http.Request{URL: mustURL("https://origin.example/next"), Header: http.Header{"Authorization": {"Bearer keep"}}}
	if err := check(reqSame, via); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if reqSame.Header.Get("Authorization") != "Bearer keep" {
		t.Fatal("expected Authorization preserved on same-origin redirect")
	}

	// HTTPS -> HTTP downgrade blocked.
	reqDown := &http.Request{URL: mustURL("http://origin.example/next"), Header: make(http.Header)}
	if err := check(reqDown, via); err == nil {
		t.Fatal("expected HTTPS->HTTP downgrade blocked")
	}

	// Metadata redirect blocked.
	reqMeta := &http.Request{URL: mustURL("https://169.254.169.254/latest"), Header: make(http.Header)}
	if err := check(reqMeta, via); err == nil {
		t.Fatal("expected redirect to metadata IP blocked")
	}

	// Non-http scheme blocked.
	reqFile := &http.Request{URL: mustURL("file:///etc/passwd"), Header: make(http.Header)}
	if err := check(reqFile, via); err == nil {
		t.Fatal("expected file:// redirect blocked")
	}

	// Max redirect cap enforced.
	if err := check(reqSame, []*http.Request{via[0], via[0], via[0]}); err == nil {
		t.Fatal("expected redirect cap error")
	}
}
