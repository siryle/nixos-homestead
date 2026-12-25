package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	fsauth "harbordesk/internal/fileshelf/auth"
	fsstore "harbordesk/internal/fileshelf/store"
)

func TestWorkspaceOwnsManagementAndIdentity(t *testing.T) {
	app, host, cookies := liveTestServer(t)
	for _, path := range []string{"/api/harbordesk/settings", "/api/harbordesk/settings/automation"} {
		response := liveRequest(t, host, nil, "GET", path, nil)
		response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unprotected %s: %d", path, response.StatusCode)
		}
		response = liveRequest(t, host, cookies, "GET", path, nil)
		var body map[string]any
		if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("settings %s: %d", path, response.StatusCode)
		}
		for _, legacy := range []string{"admin_port", "admin_username", "admin_password", "listen_host"} {
			if _, ok := body[legacy]; ok {
				t.Fatalf("standalone option still exposed: %s", legacy)
			}
		}
	}
	response := liveRequest(t, host, cookies, "GET", "/api/harbordesk/settings/gateway", nil)
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("removed gateway settings endpoint still available: status=%d", response.StatusCode)
	}
	for _, path := range []string{"/api/linky/login", "/api/linky/logout", "/api/gateway/proxy", "/api/stackpier/auth/setup", "/api/stackpier/auth/login", "/api/stackpier/auth/logout"} {
		response := liveRequest(t, host, cookies, "POST", path, map[string]string{"username": "another-admin", "password": "not-a-module-account"})
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound || len(response.Cookies()) != 0 {
			t.Fatalf("removed or standalone endpoint still available: %s status=%d", path, response.StatusCode)
		}
	}
	response = liveRequest(t, host, cookies, "GET", "/api/stackpier/auth", nil)
	var auth struct {
		Authenticated, SetupRequired bool
		ManagedBy                    string
	}
	if err := json.NewDecoder(response.Body).Decode(&auth); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if !auth.Authenticated || auth.SetupRequired || auth.ManagedBy != "HarborDesk" {
		t.Fatalf("separate setup required: %+v", auth)
	}
	if _, err := os.Stat(filepath.Join(app.cfg.DataDir, "stackpier", "auth.json")); !os.IsNotExist(err) {
		t.Fatalf("separate account file created: %v", err)
	}
}

func TestWorkspaceMigratesAndPersistsAllConfigurationInOneDatabase(t *testing.T) {
	dir := t.TempDir()
	fsDir := filepath.Join(dir, "fileshelf")
	spDir := filepath.Join(dir, "stackpier")
	lkDir := filepath.Join(dir, "linky")
	for _, path := range []string{fsDir, spDir, lkDir} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	secret := []byte(strings.Repeat("abcdef0123456789", 4))
	if err := os.WriteFile(filepath.Join(fsDir, "secret.key"), secret, 0600); err != nil {
		t.Fatal(err)
	}
	fsstore.SetConfigKey(secret)
	legacy, err := fsstore.Open(filepath.Join(fsDir, "fileshelf.db"))
	if err != nil {
		t.Fatal(err)
	}
	hash, err := fsauth.HashPassword("migration-test-only")
	if err != nil {
		t.Fatal(err)
	}
	user, err := legacy.CreateUser("existing-admin", hash, "admin")
	if err != nil {
		t.Fatal(err)
	}
	mount, err := legacy.CreateMountWithKind("existing SMB", "legacy-smb", "smb", "smb://nas/share", `{"host":"nas","share":"share","username":"operator","password":"mount-secret"}`, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.SetPermission(user.ID, mount.ID, "", "rw"); err != nil {
		t.Fatal(err)
	}
	legacyToken, err := fsauth.New(legacy, secret).IssueToken(user, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	oldState := []byte(`{"settings":{"hostLabel":"existing NAS","backupSchedule":"off","updateCheckSchedule":"off","autoUpdateSchedule":"off","autoUpdateBlacklist":["protected-stack"]},"events":[{"id":"kept-event","title":"old event"}]}`)
	oldGateway := []byte(`{"admin":{"port":16601,"username":"old-linky-admin","password":"old-linky-password"},"proxy":{"global_https_port":18443,"rules":[]},"ip_detect":{"ipv4_url":"https://example.test/ip"},"ddns":{"tasks":[]},"cert":{"certs":[]}}`)
	if err := os.WriteFile(filepath.Join(spDir, "state.json"), oldState, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lkDir, "config.json"), oldGateway, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{DataDir: dir, StacksDir: filepath.Join(dir, "stacks"), Port: "18090"}
	app, err := New(cfg, fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	host := httptest.NewServer(app.Handler())
	defer host.Close()
	legacySession := []*http.Cookie{{Name: "fileshelf_session", Value: legacyToken}}
	response := liveRequest(t, host, legacySession, "GET", "/api/harbordesk/settings/automation", nil)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("pre-migration workspace session was lost: %d", response.StatusCode)
	}
	response = liveRequest(t, host, nil, "POST", "/api/auth/login", map[string]string{"username": "existing-admin", "password": "migration-test-only"})
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("existing account was lost: %d", response.StatusCode)
	}
	cookies := response.Cookies()
	imported, err := app.fsDB.GetMountByID(mount.ID)
	if err != nil || imported == nil || !strings.Contains(imported.ConfigJSON, "mount-secret") {
		t.Fatalf("encrypted mount credentials lost: %+v, %v", imported, err)
	}
	sharedSecret, err := os.ReadFile(filepath.Join(dir, "secret.key"))
	if err != nil || !bytes.Equal(secret, sharedSecret) {
		t.Fatal("shared authentication/encryption key changed")
	}
	response = liveRequest(t, host, cookies, "GET", "/api/harbordesk/settings/automation", nil)
	var settings struct {
		HostLabel           string
		AutoUpdateBlacklist []string
	}
	if err := json.NewDecoder(response.Body).Decode(&settings); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if settings.HostLabel != "existing NAS" || len(settings.AutoUpdateBlacklist) != 1 {
		t.Fatalf("automation settings lost: %+v", settings)
	}
	response = liveRequest(t, host, cookies, "PUT", "/api/harbordesk/settings/automation", map[string]any{"hostLabel": "shared NAS", "backupSchedule": "off", "updateCheckSchedule": "off", "autoUpdateSchedule": "off", "autoUpdateBlacklist": []string{"protected-stack"}})
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("shared settings save failed: %d", response.StatusCode)
	}
	retired := filepath.Join(dir, "legacy", "stackpier", "state.json")
	data, err := os.ReadFile(retired)
	if err != nil {
		t.Fatalf("old binary rollback snapshot missing: %s", retired)
	}
	if !bytes.Equal(data, oldState) {
		t.Fatalf("legacy rollback snapshot was modified: %s", retired)
	}
	if _, err := os.Stat(retired + ".migrated"); err != nil {
		t.Fatalf("migration backup missing: %v", err)
	}
	host.Close()
	app.Close()
	// A restart must load the shared database, not re-import stale legacy files.
	if err := os.MkdirAll(spDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spDir, "state.json"), oldState, 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(cfg, fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var state []byte
	if err := reopened.fsDB.SQL.QueryRow(`SELECT content FROM workspace_documents WHERE name='containers'`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(state, []byte("shared NAS")) {
		t.Fatal("shared container settings were replaced by legacy state")
	}
}

func TestWorkspaceBackupsAndUnifiedTasks(t *testing.T) {
	_, host, cookies := liveTestServer(t)

	// Create a complete workspace backup through the HTTP API.
	response := liveRequest(t, host, cookies, "POST", "/api/harbordesk/backups", map[string]any{})
	var created struct {
		ID   string `json:"id"`
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil {
		response.Body.Close()
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusAccepted || created.ID == "" {
		t.Fatalf("backup create failed: status=%d id=%q", response.StatusCode, created.ID)
	}

	// Wait for backup task to complete and appear in unified tasks.
	deadline := time.Now().Add(10 * time.Second)
	var seenSystem bool
	for time.Now().Before(deadline) {
		res := liveRequest(t, host, cookies, "GET", "/api/harbordesk/tasks", nil)
		var tasks []workspaceTask
		if err := json.NewDecoder(res.Body).Decode(&tasks); err != nil {
			res.Body.Close()
			t.Fatal(err)
		}
		res.Body.Close()
		seenSystem = false
		for _, task := range tasks {
			if task.ID == created.Task.ID && task.Source == "system" && task.Status == "success" {
				seenSystem = true
			}
		}
		if seenSystem {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !seenSystem {
		t.Fatalf("unified tasks missing backup entry")
	}

	// List, download, reject unconfirmed delete, then delete backup.
	res := liveRequest(t, host, cookies, "GET", "/api/harbordesk/backups", nil)
	var list []struct {
		ID   string `json:"id"`
		Size int64  `json:"size"`
	}
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if len(list) != 1 || list[0].ID != created.ID || list[0].Size == 0 {
		t.Fatalf("unexpected backup list: %+v", list)
	}

	dl := liveRequest(t, host, cookies, "GET", "/api/harbordesk/backups/"+created.ID, nil)
	ct := dl.Header.Get("Content-Type")
	dl.Body.Close()
	if dl.StatusCode != http.StatusOK || ct != "application/zip" {
		t.Fatalf("backup download failed: status=%d type=%s", dl.StatusCode, ct)
	}

	badDel := liveRequest(t, host, cookies, "DELETE", "/api/harbordesk/backups/"+created.ID, map[string]string{"confirm": "NO"})
	badDel.Body.Close()
	if badDel.StatusCode != http.StatusBadRequest {
		t.Fatalf("unconfirmed delete should fail: %d", badDel.StatusCode)
	}

	del := liveRequest(t, host, cookies, "DELETE", "/api/harbordesk/backups/"+created.ID, map[string]string{"confirm": "DELETE"})
	del.Body.Close()
	if del.StatusCode != http.StatusOK {
		t.Fatalf("backup delete failed: %d", del.StatusCode)
	}
}
