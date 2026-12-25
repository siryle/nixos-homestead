package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalOriginOK(t *testing.T) {
	cases := []struct {
		name   string
		host   string
		origin string
		want   bool
	}{
		{"same origin http", "nas.local:8090", "http://nas.local:8090", true},
		{"same origin https", "nas.local:8443", "https://nas.local:8443", true},
		{"missing origin rejected", "nas.local:8090", "", false},
		{"evil scheme rejected", "nas.local:8090", "javascript://nas.local:8090", false},
		{"userinfo rejected", "nas.local:8090", "http://user@nas.local:8090", false},
		{"cross origin rejected", "nas.local:8090", "https://evil.example", false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/api/harbordesk/terminal/ws", nil)
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if got := terminalOriginOK(req); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSameOriginProtectionMiddleware(t *testing.T) {
	called := 0
	h := withSameOriginProtection(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))

	// Cross-origin POST blocked
	req := httptest.NewRequest(http.MethodPost, "http://nas.local:8090/api/scripts", nil)
	req.Host = "nas.local:8090"
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST got %d, want 403", rec.Code)
	}

	// Sec-Fetch-Site: cross-site without Origin blocked
	req = httptest.NewRequest(http.MethodDelete, "http://nas.local:8090/api/harbordesk/backups/1", nil)
	req.Host = "nas.local:8090"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site DELETE got %d, want 403", rec.Code)
	}

	// Same-origin POST allowed
	req = httptest.NewRequest(http.MethodPost, "http://nas.local:8090/api/scripts", nil)
	req.Host = "nas.local:8090"
	req.Header.Set("Origin", "http://nas.local:8090")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || called != 1 {
		t.Fatalf("same-origin POST got %d (called=%d)", rec.Code, called)
	}

	// Non-browser client without Origin/Sec-Fetch-Site allowed
	req = httptest.NewRequest(http.MethodPost, "http://nas.local:8090/api/scripts", nil)
	req.Host = "nas.local:8090"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || called != 2 {
		t.Fatalf("non-browser POST got %d (called=%d)", rec.Code, called)
	}
}

func TestValidContainerTaskID(t *testing.T) {
	if !validContainerTaskID("task_123-abc") {
		t.Fatal("expected valid task id")
	}
	for _, bad := range []string{"", "../other", "a/b", "a?b=1", strings.Repeat("x", 129)} {
		if validContainerTaskID(bad) {
			t.Errorf("expected invalid task id: %q", bad)
		}
	}
}

func TestCompareTimestampsDescAndAuditSeq(t *testing.T) {
	if !compareTimestampsDesc("2026-12-25T10:00:00Z", "2026-12-25T09:59:59Z") {
		t.Fatal("newer RFC3339 should sort before older")
	}
	if !compareTimestampsDesc("2026-12-25T02:00:00-08:00", "2026-12-25T09:30:00Z") {
		t.Fatal("timezone-aware comparison failed: 10:00Z > 09:30Z")
	}

	dir := t.TempDir()
	p := filepath.Join(dir, "audit.json")
	if err := os.WriteFile(p, []byte(`[{"id":"audit-1050","time":"2026-12-25T00:00:00Z"},{"id":"audit-1051","time":"2026-12-25T00:01:00Z"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	wl := &workspaceLogs{auditPath: p}
	wl.loadAuditLocked()
	if wl.auditSeq < 1051 {
		t.Fatalf("auditSeq = %d, want >= 1051", wl.auditSeq)
	}
}

func TestWorkspaceBackupsMissingDirReturnsEmptyList(t *testing.T) {
	s := &Server{cfg: Config{DataDir: t.TempDir()}}
	req := httptest.NewRequest(http.MethodGet, "/api/harbordesk/backups", nil)
	rec := httptest.NewRecorder()
	s.workspaceBackups(rec, req)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("got %d body=%q, want 200 []", rec.Code, rec.Body.String())
	}
}

func TestScriptManagerRemoveWorksWithoutDoc(t *testing.T) {
	m := &scriptManager{
		scripts: map[string]*UserScript{"s1": {ID: "s1", Name: "demo"}},
		active:  map[string]*activeScriptRun{},
	}
	if err := m.remove("s1"); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if _, ok := m.scripts["s1"]; ok {
		t.Fatal("expected script deleted")
	}
}
