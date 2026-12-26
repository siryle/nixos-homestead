package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestClassifySystemAuditRequests(t *testing.T) {
	cases := []struct {
		method   string
		path     string
		wantRes  string
		wantAct  string
	}{
		{"POST", "/api/host/system/upgrade", "system", "upgrade"},
		{"POST", "/api/host/system/rollback", "system", "rollback"},
		{"POST", "/api/host/system/gc", "system", "gc"},
		{"POST", "/api/host/system/power", "system", "power"},
		{"POST", "/api/host/system/generations/diff", "system", "diff"},
	}
	for _, tc := range cases {
		comp, res, _, act, _, _, skip := classifyWorkspaceRequest(tc.method, tc.path)
		if skip || comp != "host" || res != tc.wantRes || act != tc.wantAct {
			t.Errorf("%s %s => comp=%q res=%q act=%q skip=%v; want host/%s/%s",
				tc.method, tc.path, comp, res, act, skip, tc.wantRes, tc.wantAct)
		}
	}
}

func TestHostSystemRoutesDemoMode(t *testing.T) {
	staticFS := fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}}
	tmp := t.TempDir()
	srv, err := New(Config{
		DataDir:         tmp,
		StacksDir:       filepath.Join(tmp, "stacks"),
		Demo:            true,
		StartBackground: false,
	}, staticFS)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	defer srv.Close()
	h := srv.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/host/system/overview", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("overview expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var ov map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if ov["hostname"] != "homeserver-demo" || ov["actionReady"] != true {
		t.Fatalf("unexpected demo overview: %v", ov)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/system/generations/diff", bytes.NewReader([]byte(`{"from":41}`))))
	if rec.Code != http.StatusOK {
		t.Fatalf("diff expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/host/system/power", bytes.NewReader([]byte(`{"action":"reboot","confirm":"REBOOT"}`))))
	if rec.Code != http.StatusOK {
		t.Fatalf("power expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var pw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &pw); err != nil {
		t.Fatal(err)
	}
	if pw["pending"] != true || pw["action"] != "reboot" {
		t.Fatalf("unexpected demo power state: %v", pw)
	}
}
