package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestHealthAndStatus(t *testing.T) {
	staticFS := fstest.MapFS{
		"index.html": {Data: []byte("<html>HarborDesk</html>")},
	}
	srv, err := New(Config{Demo: true, DisableEngines: true}, staticFS)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/harbordesk/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status expected 200, got %d", rec.Code)
	}
	var st SystemStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.Demo || !st.Services["fileshelf"].Demo {
		t.Fatalf("expected demo mode status, got %+v", st)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stacks/immich", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("HarborDesk")) {
		t.Fatalf("SPA fallback failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestIntegratedEnginesBoot(t *testing.T) {
	tmp := t.TempDir()
	srv, err := New(Config{
		DataDir:         tmp,
		StacksDir:       tmp + "/stacks",
		Demo:            true,
		StartBackground: false,
	}, fstest.MapFS{"index.html": {Data: []byte("<html>OK</html>")}})
	if err != nil {
		t.Fatalf("boot integrated engines: %v", err)
	}
	defer srv.Close()

	h := srv.Handler()

	// FileShelf in-process system/info endpoint
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system/info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("fileshelf /api/system/info failed: %d %s", rec.Code, rec.Body.String())
	}

	// StackPier in-process state endpoint (demo mode)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stackpier/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("stackpier /api/stackpier/state failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestUnifiedAuthGuard(t *testing.T) {
	tmp := t.TempDir()
	srv, err := New(Config{
		DataDir:         tmp,
		StacksDir:       tmp + "/stacks",
		Demo:            false,
		StartBackground: false,
	}, fstest.MapFS{"index.html": {Data: []byte("<html>OK</html>")}})
	if err != nil {
		t.Fatalf("boot live engines: %v", err)
	}
	defer srv.Close()
	h := srv.Handler()

	// Unauthenticated admin routes must reject with 401
	for _, p := range []string{"/api/stackpier/state", "/api/stackpier/tasks/stream", "/api/stackpier/containers/test/console"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s unauthenticated expected 401, got %d", p, rec.Code)
		}
	}

	// Setup first admin via FileShelf unified auth
	setupBody := []byte(`{"username":"admin","password":"password123"}`)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/setup", bytes.NewReader(setupBody))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie after setup")
	}

	// Admin cookie unlocks FileShelf and StackPier
	for _, p := range []string{"/api/mounts", "/api/stackpier/auth"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("admin %s expected 200, got %d: %s", p, w.Code, w.Body.String())
		}
	}

	// Create non-admin user and verify 403 on StackPier
	userBody := []byte(`{"username":"guest","password":"password123","role":"user"}`)
	rUser := httptest.NewRequest(http.MethodPost, "/api/admin/users", bytes.NewReader(userBody))
	rUser.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		rUser.AddCookie(c)
	}
	wUser := httptest.NewRecorder()
	h.ServeHTTP(wUser, rUser)
	if wUser.Code != http.StatusOK && wUser.Code != http.StatusCreated {
		t.Fatalf("create user failed: %d %s", wUser.Code, wUser.Body.String())
	}

	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader([]byte(`{"username":"guest","password":"password123"}`)))
	loginReq.Header.Set("Content-Type", "application/json")
	wLogin := httptest.NewRecorder()
	h.ServeHTTP(wLogin, loginReq)
	if wLogin.Code != http.StatusOK {
		t.Fatalf("guest login failed: %d %s", wLogin.Code, wLogin.Body.String())
	}
	guestCookies := wLogin.Result().Cookies()

	// Guest can read /api/mounts
	gm := httptest.NewRequest(http.MethodGet, "/api/mounts", nil)
	for _, c := range guestCookies {
		gm.AddCookie(c)
	}
	wgm := httptest.NewRecorder()
	h.ServeHTTP(wgm, gm)
	if wgm.Code != http.StatusOK {
		t.Fatalf("guest /api/mounts expected 200, got %d", wgm.Code)
	}
	// Guest must get 403 on StackPier
	for _, p := range []string{"/api/stackpier/state", "/api/stackpier/tasks/stream", "/api/stackpier/containers/test/console"} {
		gr := httptest.NewRequest(http.MethodGet, p, nil)
		for _, c := range guestCookies {
			gr.AddCookie(c)
		}
		wg := httptest.NewRecorder()
		h.ServeHTTP(wg, gr)
		if wg.Code != http.StatusForbidden {
			t.Fatalf("guest %s expected 403, got %d", p, wg.Code)
		}
	}
}

func TestDemoActions(t *testing.T) {
	srv, err := New(Config{Demo: true, DisableEngines: true}, fstest.MapFS{"index.html": {Data: []byte("ok")}})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	h := srv.Handler()

	body, _ := json.Marshal(DemoAction{
		Type:    "stack.state",
		Payload: map[string]any{"name": "gitea", "status": "running"},
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/harbordesk/demo/action", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("action failed: %d %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		State DemoSnapshot `json:"state"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	found := false
	for _, s := range resp.State.Stacks {
		if s.Name == "gitea" && s.Status == "running" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected gitea to be running after action")
	}
}
