package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"harbordesk/internal/syshelper"
)

func TestClassifyHostAuditRequests(t *testing.T) {
	cases := []struct {
		method   string
		path     string
		wantComp string
		wantRes  string
		wantAct  string
		wantSkip bool
	}{
		{"POST", "/api/host/smb/shares", "host", "smb", "save", false},
		{"POST", "/api/host/smb/sessions/disconnect", "host", "smb", "disconnect", false},
		{"POST", "/api/host/network/apply", "host", "network", "apply", false},
		{"POST", "/api/host/network/wifi/connect", "host", "network", "wifi_connect", false},
		{"POST", "/api/host/disks/init", "host", "disk", "init", false},
		{"POST", "/api/host/disks/mergerfs/save", "host", "mergerfs", "save", false},
	}
	for _, tc := range cases {
		comp, res, _, act, _, _, skip := classifyWorkspaceRequest(tc.method, tc.path)
		if skip != tc.wantSkip || comp != tc.wantComp || res != tc.wantRes || act != tc.wantAct {
			t.Errorf("%s %s => comp=%q res=%q act=%q skip=%v; want comp=%q res=%q act=%q skip=%v",
				tc.method, tc.path, comp, res, act, skip, tc.wantComp, tc.wantRes, tc.wantAct, tc.wantSkip)
		}
	}
}

func TestFlushAuditKeepsDirtyOnFailure(t *testing.T) {
	// Point auditPath at a directory so os.Rename fails and dirty must remain true.
	dir := t.TempDir()
	blocker := filepath.Join(dir, "audit.json")
	if err := os.Mkdir(blocker, 0o755); err != nil {
		t.Fatal(err)
	}
	wl := &workspaceLogs{auditPath: blocker}
	wl.recordAudit(workspaceAuditEvent{Component: "host", Resource: "disk", Action: "init"})
	wl.flushAudit()
	wl.mu.Lock()
	stillDirty := wl.dirty
	wl.mu.Unlock()
	if !stillDirty {
		t.Fatal("expected dirty=true to persist when flushAudit fails")
	}
}

func TestStatusAuthFilteringAndReadyzAndCacheHeaders(t *testing.T) {
	staticFS := fstest.MapFS{
		"index.html":      {Data: []byte("<html>HarborDesk</html>")},
		"assets/app-1.js": {Data: []byte("console.log('ok')")},
	}
	tmp := t.TempDir()
	srv, err := New(Config{
		DataDir:         tmp,
		StacksDir:       filepath.Join(tmp, "stacks"),
		Demo:            false,
		StartBackground: false,
	}, staticFS)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	defer srv.Close()
	h := srv.Handler()

	// /readyz returns 200 when DB is healthy.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/readyz expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// /api/harbordesk/status unauthenticated exposes only minimal fields.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/harbordesk/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status expected 200, got %d", rec.Code)
	}
	var pub map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &pub); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"dataDir", "stacksDir", "database", "hostname", "goVersion", "webHost", "webPort"} {
		if _, exists := pub[secret]; exists {
			t.Errorf("unauthenticated /api/harbordesk/status leaked %q: %v", secret, pub)
		}
	}
	if pub["app"] != "HarborDesk" || pub["mode"] != "integrated" {
		t.Fatalf("unexpected public status payload: %v", pub)
	}

	// SPA Cache-Control headers.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app-1.js", nil))
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("asset Cache-Control = %q", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stacks/demo", nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("SPA fallback Cache-Control = %q", got)
	}

	// Setup admin and verify full status fields are returned.
	req := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"admin","password":"password123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()

	adminReq := httptest.NewRequest(http.MethodGet, "/api/harbordesk/status", nil)
	for _, c := range cookies {
		adminReq.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, adminReq)
	var full SystemStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	if full.DataDir == "" || full.Hostname == "" || full.Database == "" || full.GoVer == "" {
		t.Fatalf("expected full status for admin, got %+v", full)
	}

	// /readyz returns 503 when shutting down / restarting.
	srv.managementMu.Lock()
	srv.restarting = true
	srv.managementMu.Unlock()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("/readyz expected 503 during shutdown, got %d", rec.Code)
	}
}

func TestSanitizeSubprocessEnvAndLimitedLogWriter(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"HARBORDESK_ADMIN_PASS=s3cr3t",
		"FILESHELF_JWT_SECRET=tok",
		"HOME=/root",
	}
	out := sanitizeSubprocessEnv(in)
	joined := strings.Join(out, "\n")
	if strings.Contains(joined, "s3cr3t") || strings.Contains(joined, "FILESHELF_JWT_SECRET") {
		t.Fatalf("secret leaked in sanitized env: %v", out)
	}
	if !strings.Contains(joined, "PATH=/usr/bin") || !strings.Contains(joined, "HOME=/root") {
		t.Fatalf("non-secret env dropped: %v", out)
	}

	f, err := os.CreateTemp(t.TempDir(), "log-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	lw := newLimitedLogWriter(f, 10)
	if n, err := lw.Write([]byte("123456789012345")); err != nil || n != 15 {
		t.Fatalf("unexpected write result: n=%d err=%v", n, err)
	}
	_, _ = lw.Write([]byte("more"))
	raw, _ := os.ReadFile(f.Name())
	if !strings.HasPrefix(string(raw), "1234567890") || !strings.Contains(string(raw), "已达到") {
		t.Fatalf("unexpected limited log content: %q", string(raw))
	}
}

func TestDeleteLastUTF8Rune(t *testing.T) {
	if got := deleteLastUTF8Rune("你好世界"); got != "你好世" {
		t.Fatalf("got %q, want 你好世", got)
	}
	if got := deleteLastUTF8Rune("abc"); got != "ab" {
		t.Fatalf("got %q, want ab", got)
	}
	if got := deleteLastUTF8Rune(""); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestNetworkDiagRejectsUnknownKindAndRateLimit(t *testing.T) {
	res := runNetworkDiag(context.Background(), syshelper.NetDiagRequest{Kind: "bogus", Target: "127.0.0.1"})
	if res.OK || !strings.Contains(res.Output, "不支持") {
		t.Fatalf("expected unknown diag kind rejected, got %+v", res)
	}

	h := newDemoHostTestServer(t).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/network/diag", strings.NewReader(`{"kind":"bogus","target":"127.0.0.1"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown diag kind, got %d: %s", rec.Code, rec.Body.String())
	}

	rl := newSimpleRateLimiter(2, time.Minute)
	if !rl.allow("k") || !rl.allow("k") || rl.allow("k") {
		t.Fatal("rate limiter did not enforce limit=2")
	}
}

func TestManagementOriginCaseInsensitive(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://nas.local:8090/api/harbordesk/restart", nil)
	req.Host = "NAS.local:8090"
	req.Header.Set("Origin", "http://nas.local:8090")
	if !managementOriginOK(req) {
		t.Fatal("expected case-insensitive same origin allowed")
	}
}

func TestTasksAndBackupsNilSpAppGuard(t *testing.T) {
	s := &Server{cfg: Config{Demo: true, DisableEngines: true, DataDir: t.TempDir()}}
	// Without fsServer, workspaceUser returns 503. Let's check nil spApp directly in tasks/backups via live server with spApp cleared.
	app, host, cookies := liveTestServer(t)
	origSP := app.spApp
	app.spApp = nil
	t.Cleanup(func() { app.spApp = origSP })

	res := liveRequest(t, host, cookies, "POST", "/api/harbordesk/tasks/container:abc/cancel", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("cancel container task with nil spApp expected 503, got %d", res.StatusCode)
	}

	res = liveRequest(t, host, cookies, "POST", "/api/harbordesk/backups", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("create backup with nil spApp expected 503, got %d", res.StatusCode)
	}
	_ = s
}
