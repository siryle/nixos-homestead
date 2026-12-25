package auth

import (
	"fmt"
	"net/http/httptest"
	"testing"
)

func TestFailureBudgetIsSeparateFromHealthyWebDAVAndOtherEndpoints(t *testing.T) {
	l := NewAttemptLimiter()
	r := httptest.NewRequest("PROPFIND", "/dav/", nil)
	for i := 0; i < 100; i++ {
		if !l.AllowFailure(r, "reader") {
			t.Fatal("healthy traffic spent failure budget")
		}
	}
	for i := 0; i < 5; i++ {
		l.Failed(r, "reader")
	}
	if l.AllowFailure(r, "READER") {
		t.Fatal("failed account was not limited")
	}
	if !l.Allow(r, "login", "reader") || !l.Allow(r, "share", "reader") {
		t.Fatal("failure budget leaked across endpoints")
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.1")
	if l.AllowFailure(r, "reader") {
		t.Fatal("untrusted forwarded header bypassed rate limit")
	}
	r.RemoteAddr = "203.0.113.2:1234"
	if !l.AllowFailure(r, "reader") {
		t.Fatal("one peer exhausted another peer's budget")
	}
}

func TestWebDAVRotatingAccountsStillConsumePeerBudget(t *testing.T) {
	l := NewAttemptLimiter()
	r := httptest.NewRequest("PROPFIND", "/dav/", nil)
	for i := 0; i < 25; i++ {
		l.Failed(r, fmt.Sprintf("account-%d", i))
	}
	if l.AllowFailure(r, "another-account") {
		t.Fatal("rotating accounts bypassed peer budget")
	}
}

func TestAllowFailureDoesNotInsertOrEvictBuckets(t *testing.T) {
	l := NewAttemptLimiter()
	loginReq := httptest.NewRequest("POST", "/api/auth/login", nil)
	loginReq.RemoteAddr = "198.51.100.1:1111"
	for i := 0; i < 5; i++ {
		l.Allow(loginReq, "login", "victim")
	}
	// Flood AllowFailure with > maxAuthBuckets distinct usernames.
	for i := 0; i < maxAuthBuckets+50; i++ {
		davReq := httptest.NewRequest("PROPFIND", "/dav/", nil)
		davReq.RemoteAddr = fmt.Sprintf("192.0.2.%d:2222", (i%250)+1)
		if !l.AllowFailure(davReq, fmt.Sprintf("ghost-%d", i)) {
			t.Fatal("unexpected denial on unknown user")
		}
	}
	// The exhausted login bucket must still be present and enforced.
	if l.Allow(loginReq, "login", "victim") {
		t.Fatal("AllowFailure evicted an active login rate-limit bucket")
	}
	l.mu.Lock()
	bucketCount := len(l.buckets)
	l.mu.Unlock()
	if bucketCount > 2 {
		t.Fatalf("AllowFailure inserted buckets: got %d, want <= 2", bucketCount)
	}
}
