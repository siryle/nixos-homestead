package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalTerminalGuardAndOrigin(t *testing.T) {
	_, host, _ := liveTestServer(t)

	// Unauthenticated must be rejected with 401 before WebSocket upgrade.
	res := liveRequest(t, host, nil, "GET", "/api/harbordesk/terminal/ws", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", res.StatusCode)
	}

	sameReq := httptest.NewRequest("GET", "http://nas.local:8090/api/harbordesk/terminal/ws", nil)
	sameReq.Host = "nas.local:8090"
	sameReq.Header.Set("Origin", "http://nas.local:8090")
	if !terminalOriginOK(sameReq) {
		t.Fatalf("expected same origin to be allowed")
	}

	badReq := httptest.NewRequest("GET", "http://nas.local:8090/api/harbordesk/terminal/ws", nil)
	badReq.Host = "nas.local:8090"
	badReq.Header.Set("Origin", "https://evil.example.com")
	if terminalOriginOK(badReq) {
		t.Fatalf("expected cross-origin to be rejected")
	}
}
