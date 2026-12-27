package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestTokenRejectsQueryParam(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/tasks/stream?token=secret-token", nil)
	if got := requestToken(r); got != "" {
		t.Fatalf("query token must be ignored, got %q", got)
	}

	rCookie := httptest.NewRequest(http.MethodGet, "/api/tasks/stream", nil)
	rCookie.AddCookie(&http.Cookie{Name: CookieName, Value: "cookie-tok"})
	if got := requestToken(rCookie); got != "cookie-tok" {
		t.Fatalf("cookie token = %q, want cookie-tok", got)
	}

	rBearer := httptest.NewRequest(http.MethodGet, "/api/tasks/stream", nil)
	rBearer.Header.Set("Authorization", "Bearer bearer-tok")
	if got := requestToken(rBearer); got != "bearer-tok" {
		t.Fatalf("bearer token = %q, want bearer-tok", got)
	}
}
