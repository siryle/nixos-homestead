package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	fsauth "harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/workspace"
)

func freeManagementPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}

func TestNewDeploymentDefaultsToPort80AndPreservesSavedPort(t *testing.T) {
	t.Setenv("PORT", "")
	if cfg := LoadConfig(); cfg.Port != "80" {
		t.Fatalf("new deployment default port: %q", cfg.Port)
	}
	dir := t.TempDir()
	cfg := Config{DataDir: dir, StacksDir: filepath.Join(dir, "stacks")}
	staticFS := fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}}
	app, err := New(cfg, staticFS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	if app.HTTPAddress() != "127.0.0.1:80" {
		t.Fatalf("fresh instance address: %q", app.HTTPAddress())
	}
	port, err := workspace.ReadManagementPort(dir, 8090)
	if err != nil || port != 80 {
		t.Fatalf("persisted default port: %d %v", port, err)
	}
	data, _ := json.Marshal(workspace.ManagementSettings{HTTPPort: 8090, RunningPort: 80})
	if err := app.managementDoc.Save(data); err != nil {
		t.Fatal(err)
	}
	app.Close()
	reopened, err := New(cfg, staticFS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if reopened.HTTPAddress() != "127.0.0.1:8090" {
		t.Fatalf("saved port overridden by new default: %q", reopened.HTTPAddress())
	}
	t.Setenv("PORT", "18080")
	if got := LoadConfig().Port; got != "18080" {
		t.Fatalf("explicit PORT was ignored: %q", got)
	}
}

func TestManagementSettingsGuardsAndPendingHealthcheckPort(t *testing.T) {
	app, host, cookies := liveTestServer(t)
	for _, route := range []string{"/api/harbordesk/settings/management", "/api/harbordesk/restart"} {
		res := liveRequest(t, host, nil, "POST", route, map[string]string{"confirm": "RESTART"})
		res.Body.Close()
		if res.StatusCode != 401 {
			t.Fatalf("unauthenticated %s: %d", route, res.StatusCode)
		}
	}
	guest, err := app.fsDB.CreateUser("guest", "unused", "user")
	if err != nil {
		t.Fatal(err)
	}
	token, err := app.fsServer.Auth.IssueToken(guest, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/api/harbordesk/settings/management", "/api/harbordesk/restart"} {
		res := liveRequest(t, host, []*http.Cookie{{Name: fsauth.CookieName, Value: token}}, "POST", route, map[string]string{"confirm": "RESTART"})
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatalf("non-admin %s: %d", route, res.StatusCode)
		}
	}
	for _, port := range []int{0, -1, 65536} {
		res := liveRequest(t, host, cookies, "PUT", "/api/harbordesk/settings/management", map[string]int{"httpPort": port})
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Fatalf("invalid port %d: %d", port, res.StatusCode)
		}
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	res := liveRequest(t, host, cookies, "PUT", "/api/harbordesk/settings/management", map[string]int{"httpPort": busy.Addr().(*net.TCPAddr).Port})
	res.Body.Close()
	if res.StatusCode != 409 {
		t.Fatalf("occupied port accepted: %d", res.StatusCode)
	}
	port := freeManagementPort(t)
	res = liveRequest(t, host, cookies, "PUT", "/api/harbordesk/settings/management", map[string]int{"httpPort": port})
	var settings struct {
		HTTPPort, RunningPort int
		RestartRequired       bool
	}
	if err := json.NewDecoder(res.Body).Decode(&settings); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || settings.HTTPPort != port || settings.RunningPort != 8090 || !settings.RestartRequired {
		t.Fatalf("pending settings: %+v status=%d", settings, res.StatusCode)
	}
	active, err := workspace.ReadManagementPort(app.cfg.DataDir, 8090)
	if err != nil || active != 8090 {
		t.Fatalf("healthcheck must still use running port: %d %v", active, err)
	}
	r := httptest.NewRequest("POST", "/api/harbordesk/restart", strings.NewReader(`{"confirm":"RESTART"}`))
	for _, c := range cookies {
		r.AddCookie(c)
	}
	r.Header.Set("Origin", "http://untrusted.test")
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("cross-origin restart: %d", w.Code)
	}
	res = liveRequest(t, host, cookies, "POST", "/api/harbordesk/restart", map[string]string{"confirm": "WRONG"})
	res.Body.Close()
	if res.StatusCode != 400 {
		t.Fatalf("unconfirmed restart: %d", res.StatusCode)
	}
}

func TestFirewallFailureRestoresPreviousPort(t *testing.T) {
	app, _, _ := liveTestServer(t)
	t.Setenv("HD_MANAGED_FIREWALL", "1")
	app.managementPort = freeManagementPort(t)
	req := httptest.NewRequest("POST", "/api/harbordesk/restart", strings.NewReader(`{"confirm":"RESTART"}`))
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	w := httptest.NewRecorder()
	app.restartWorkbench(w, req.WithContext(ctx))
	if w.Code != 409 || app.restarting || strconv.Itoa(app.managementPort) != app.cfg.Port {
		t.Fatalf("failed handoff: %d %s", w.Code, w.Body.String())
	}
	data, err := app.managementDoc.Load()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := workspace.DecodeManagement(data)
	if err != nil || saved.HTTPPort != app.managementPort {
		t.Fatalf("rollback: %+v %v", saved, err)
	}
}

func TestRuntimeRestartChangesPortAndPreservesSession(t *testing.T) {
	initial, next := freeManagementPort(t), freeManagementPort(t)
	for next == initial {
		next = freeManagementPort(t)
	}
	root := t.TempDir()
	cfg := Config{Host: "127.0.0.1", Port: strconv.Itoa(initial), DataDir: root, StacksDir: filepath.Join(root, "stacks")}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}}) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("runtime did not stop")
		}
	})
	client := &http.Client{Timeout: 2 * time.Second}
	address := func(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }
	waitFor := func(port int, oldID string, cookies []*http.Cookie) map[string]any {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			r, _ := http.NewRequest("GET", address(port)+"/api/harbordesk/settings/management", nil)
			for _, c := range cookies {
				r.AddCookie(c)
			}
			res, err := client.Do(r)
			if err == nil {
				var body map[string]any
				_ = json.NewDecoder(res.Body).Decode(&body)
				res.Body.Close()
				if len(cookies) == 0 || (res.StatusCode == 200 && body["instanceId"] != oldID) {
					return body
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("runtime did not become ready")
		return nil
	}
	waitFor(initial, "", nil)
	post := func(port int, method, path, body string, cookies []*http.Cookie) *http.Response {
		t.Helper()
		r, _ := http.NewRequest(method, address(port)+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := post(initial, "POST", "/api/auth/setup", `{"username":"admin","password":"runtime-test-only"}`, nil)
	cookies := res.Cookies()
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("setup: %d", res.StatusCode)
	}
	before := waitFor(initial, "", cookies)
	res = post(initial, "PUT", "/api/harbordesk/settings/management", fmt.Sprintf(`{"httpPort":%d}`, next), cookies)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("save: %d", res.StatusCode)
	}
	// A port can become occupied after saving. Restart must leave the old app alive.
	contender, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(next)))
	if err != nil {
		t.Fatal(err)
	}
	res = post(initial, "POST", "/api/harbordesk/restart", `{"confirm":"RESTART"}`, cookies)
	res.Body.Close()
	contender.Close()
	if res.StatusCode != 409 {
		t.Fatalf("occupied restart: %d", res.StatusCode)
	}
	still := waitFor(initial, "", cookies)
	if still["instanceId"] != before["instanceId"] {
		t.Fatal("failed restart replaced app")
	}
	res = post(initial, "POST", "/api/harbordesk/restart", `{"confirm":"RESTART"}`, cookies)
	res.Body.Close()
	if res.StatusCode != 202 {
		t.Fatalf("restart: %d", res.StatusCode)
	}
	after := waitFor(next, before["instanceId"].(string), cookies)
	if after["httpPort"] != float64(next) || after["runningPort"] != float64(next) || after["restartRequired"] != false {
		t.Fatalf("new listener: %v", after)
	}
	active, err := workspace.ReadManagementPort(root, initial)
	if err != nil || active != next {
		t.Fatalf("new healthcheck port: %d %v", active, err)
	}
	res = post(next, "POST", "/api/harbordesk/restart", `{"confirm":"RESTART"}`, cookies)
	res.Body.Close()
	if res.StatusCode != 202 {
		t.Fatalf("same-port restart: %d", res.StatusCode)
	}
	waitFor(next, after["instanceId"].(string), cookies)
}

func TestManagementRecoveryOverridePreservesSavedPort(t *testing.T) {
	root := t.TempDir()
	cfg := Config{Host: "127.0.0.1", Port: "8090", DataDir: root, StacksDir: filepath.Join(root, "stacks")}
	embedded := fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}}
	app, err := New(cfg, embedded)
	if err != nil {
		t.Fatal(err)
	}
	app.Close()
	cfg.Port, cfg.HTTPPortOverride = "8092", true
	app, err = New(cfg, embedded)
	if err != nil {
		t.Fatal(err)
	}
	if app.cfg.Port != "8092" {
		t.Fatal("recovery override ignored at runtime")
	}
	view := app.managementView()
	if view["httpPort"] != 8090 || view["runningPort"] != 8092 || view["restartRequired"] != true {
		t.Fatalf("unexpected recovery managementView: %+v", view)
	}
	active, err := workspace.ReadManagementPort(root, 8090)
	if err != nil || active != 8092 {
		t.Fatalf("healthcheck should read running override port 8092, got %d %v", active, err)
	}
	app.Close()
	cfg.Port, cfg.HTTPPortOverride = "8090", false
	app, err = New(cfg, embedded)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if app.cfg.Port != "8090" {
		t.Fatalf("saved DB port must be preserved after recovery override, got %q", app.cfg.Port)
	}
}
