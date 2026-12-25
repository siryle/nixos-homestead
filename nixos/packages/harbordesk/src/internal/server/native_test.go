package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestNativeInitializesAllEngines(t *testing.T) {
	dir := t.TempDir()
	stacks := filepath.Join(dir, "stacks")
	app, err := New(Config{DataDir: dir, StacksDir: stacks, Port: "8090"}, fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if app.fsServer == nil || app.spApp == nil {
		t.Fatal("native process must initialize FileShelf and StackPier")
	}
	for _, path := range []string{stacks, filepath.Join(dir, "cache"), filepath.Join(dir, "tasks"), filepath.Join(dir, "certificates"), filepath.Join(dir, "docker"), filepath.Join(dir, "backups")} {
		if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
			t.Fatalf("missing native data directory %s: %v", path, err)
		}
	}
	host := httptest.NewServer(app.Handler())
	defer host.Close()
	// Authenticate first because /api/harbordesk/status omits engine details for anonymous callers.
	setupRes := liveRequest(t, host, nil, "POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "password123"})
	cookies := setupRes.Cookies()
	setupRes.Body.Close()
	if setupRes.StatusCode != 200 {
		t.Fatalf("setup failed: %d", setupRes.StatusCode)
	}
	response := liveRequest(t, host, cookies, "GET", "/api/harbordesk/status", nil)
	var status SystemStatus
	if err := json.NewDecoder(response.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	for _, name := range []string{"fileshelf", "stackpier"} {
		engine := status.Services[name]
		if !engine.Configured || !engine.Healthy || engine.Mode != "integrated" || engine.Demo {
			t.Fatalf("native engine status %s: %+v", name, engine)
		}
	}
}
