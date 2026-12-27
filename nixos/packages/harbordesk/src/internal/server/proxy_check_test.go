package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProxyCheckAuthGuard(t *testing.T) {
	_, host, _ := liveTestServer(t)
	res := liveRequest(t, host, nil, http.MethodGet, "/api/harbordesk/network/proxy-check", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", res.StatusCode)
	}
}

func TestProxyCheckScenarios(t *testing.T) {
	app, _, cookies := liveTestServer(t)
	h := app.Handler()

	call := func(remoteAddr string, headers map[string]string) proxyCheckResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://nas.local:8090/api/harbordesk/network/proxy-check", nil)
		req.RemoteAddr = remoteAddr
		for _, c := range cookies {
			req.AddCookie(c)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("proxy-check status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out proxyCheckResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. Direct LAN HTTP without trusted proxies or share URL
	t.Setenv("HARBORDESK_TRUSTED_PROXIES", "")
	got := call("192.168.1.50:54321", nil)
	if got.RemoteIP != "192.168.1.50" || got.ResolvedClientIP != "192.168.1.50" {
		t.Fatalf("unexpected LAN IPs: %+v", got)
	}
	if got.ForwardedHeadersPresent || got.RemoteIsTrustedProxy || got.RequestScheme != "http" || got.RecommendedMode != "share-only" {
		t.Fatalf("unexpected direct LAN check: %+v", got)
	}
	if len(got.Warnings) != 1 || got.ListenPort != 8090 {
		t.Fatalf("expected 1 warning (missing publicShareUrl) and listenPort 8090, got %+v", got)
	}

	// 2. Untrusted spoofed X-Forwarded-For & X-Forwarded-Proto
	got = call("192.168.1.99:43210", map[string]string{
		"X-Forwarded-For":   "203.0.113.10",
		"X-Forwarded-Proto": "https",
	})
	if !got.ForwardedHeadersPresent || got.RemoteIsTrustedProxy {
		t.Fatalf("expected forwardedHeadersPresent=true, remoteIsTrustedProxy=false: %+v", got)
	}
	if got.ResolvedClientIP != "192.168.1.99" || got.RequestScheme != "http" {
		t.Fatalf("untrusted proxy headers must be ignored: %+v", got)
	}
	if len(got.Warnings) < 2 {
		t.Fatalf("expected untrusted proxy warning, got %+v", got.Warnings)
	}

	// 3. Trusted proxy with HTTPS + HTTP publicShareUrl + cookieSecure=false
	t.Setenv("HARBORDESK_TRUSTED_PROXIES", "10.0.0.0/8,127.0.0.1/32")
	_ = app.sharingDoc.Save([]byte(`{"baseUrl":"http://share.example.com"}`))
	got = call("10.0.0.2:55555", map[string]string{
		"X-Forwarded-For":   "203.0.113.7, 10.0.0.3",
		"X-Forwarded-Proto": "https",
	})
	if !got.RemoteIsTrustedProxy || got.ResolvedClientIP != "203.0.113.7" || got.RequestScheme != "https" {
		t.Fatalf("trusted proxy HTTPS mismatch: %+v", got)
	}
	if len(got.Warnings) != 2 {
		t.Fatalf("expected 2 warnings (cookieSecure false + http share url), got %+v", got.Warnings)
	}

	// 4. Clean trusted HTTPS with cookieSecure=true and https:// publicShareUrl -> 0 warnings
	app.cfg.CookieSecure = true
	_ = app.sharingDoc.Save([]byte(`{"baseUrl":"https://share.example.com"}`))
	got = call("10.0.0.2:55555", map[string]string{
		"X-Forwarded-For":   "203.0.113.7",
		"X-Forwarded-Proto": "https",
	})
	if len(got.Warnings) != 0 {
		t.Fatalf("expected 0 warnings for clean trusted HTTPS setup, got %+v", got.Warnings)
	}

	// 5. cookieSecure=true on plain LAN HTTP -> warns
	got = call("192.168.1.50:54321", nil)
	if len(got.Warnings) != 1 {
		t.Fatalf("expected 1 warning for cookieSecure on plain HTTP, got %+v", got.Warnings)
	}
}
