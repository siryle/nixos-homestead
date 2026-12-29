package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWecomHardeningTruncation40001InvalidUserAndURL(t *testing.T) {
	if _, err := validateWecomAPIBaseURL("https://qyapi.weixin.qq.com?foo=1"); err == nil {
		t.Fatal("expected query string in APIBaseURL to be rejected")
	}
	if _, err := validateWecomAPIBaseURL("https://qyapi.weixin.qq.com#frag"); err == nil {
		t.Fatal("expected fragment in APIBaseURL to be rejected")
	}

	// UTF-8 byte truncation must stay <= 2048 bytes and produce valid UTF-8.
	longBody := strings.Repeat("中文告警内容", 500)
	truncated := truncateUTF8Bytes(longBody, 2048)
	if len(truncated) > 2048 {
		t.Fatalf("expected <= 2048 bytes, got %d", len(truncated))
	}
	if !strings.HasSuffix(truncated, "…") {
		t.Fatalf("expected ellipsis suffix")
	}

	var tokenCalls atomic.Int32
	var sendCalls atomic.Int32
	var failInvalidUser atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			n := tokenCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errcode":      0,
				"access_token": "tok-" + string(rune('0'+n)),
				"expires_in":   7200,
			})
		case "/cgi-bin/message/send":
			n := sendCalls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if md, ok := body["markdown"].(map[string]any); ok {
				if content, ok := md["content"].(string); ok && len(content) > 2048 {
					t.Errorf("markdown content exceeded 2048 bytes: %d", len(content))
				}
			}
			if n == 1 {
				// Return 40001 on first attempt to verify token refresh retry.
				_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 40001, "errmsg": "invalid credential"})
				return
			}
			if failInvalidUser.Load() {
				_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "errmsg": "ok", "invaliduser": "ghost"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "errmsg": "ok"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	nm, err := newNotificationManager(nil, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := wecomStored{
		Enabled:    true,
		CorpID:     "ww123",
		AgentID:    1000002,
		Secret:     "sec123",
		ToUser:     "@all",
		MsgType:    "markdown",
		APIBaseURL: srv.URL,
	}
	payload := alertPayload{
		Event:    "ups",
		Severity: "critical",
		Title:    "UPS 告警",
		Body:     longBody + "\r\nline2",
		Host:     "homeserver",
		At:       "2026-12-29T12:00:00Z",
	}
	if err := nm.sendWecom(context.Background(), cfg, payload); err != nil {
		t.Fatalf("expected 40001 retry to succeed: %v", err)
	}
	if tokenCalls.Load() != 2 || sendCalls.Load() != 2 {
		t.Fatalf("expected 2 token calls and 2 send calls, got token=%d send=%d", tokenCalls.Load(), sendCalls.Load())
	}

	// Verify invaliduser is surfaced as an error.
	failInvalidUser.Store(true)
	if err := nm.sendWecom(context.Background(), cfg, payload); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("expected invaliduser error mentioning ghost, got: %v", err)
	}
}
