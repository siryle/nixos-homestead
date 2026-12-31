package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
)

func liveTestServer(t *testing.T) (*Server, *httptest.Server, []*http.Cookie) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HARBORDESK_SYSHELPER_SOCKET", filepath.Join(dir, "test-helper.sock"))
	app, err := New(Config{DataDir: dir, StacksDir: filepath.Join(dir, "stacks"), Port: "8090"}, fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	host := httptest.NewServer(app.Handler())
	t.Cleanup(host.Close)
	response := liveRequest(t, host, nil, "POST", "/api/auth/setup", map[string]any{"username": "admin", "password": "integration-test-only"})
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("setup: %d", response.StatusCode)
	}
	return app, host, response.Cookies()
}

func liveRequest(t *testing.T, host *httptest.Server, cookies []*http.Cookie, method, path string, body any) *http.Response {
	t.Helper()
	var encoded []byte
	if body != nil {
		var err error
		encoded, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, method, host.URL+path, bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	response, err := host.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestUnifiedTaskStreamAndConsole(t *testing.T) {
	_, host, cookies := liveTestServer(t)
	for _, path := range []string{"/api/stackpier/tasks/stream", "/api/stackpier/containers/sample/console"} {
		response := liveRequest(t, host, nil, "GET", path, nil)
		response.Body.Close()
		if response.StatusCode != 401 {
			t.Fatalf("%s without session: %d", path, response.StatusCode)
		}
	}
	response := liveRequest(t, host, cookies, "GET", "/api/stackpier/tasks/stream", nil)
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("task SSE: %d", response.StatusCode)
	}
	reader := bufio.NewReader(response.Body)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "event: tasks") {
		t.Fatalf("initial SSE: %q %v", line, err)
	}
	for line != "\n" {
		line, err = reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
	}
	// The WebSocket must accept the unified FileShelf cookie without a StackPier login.
	header := http.Header{"Origin": []string{host.URL}}
	for _, c := range cookies {
		header.Add("Cookie", c.Name+"="+c.Value)
	}
	ws, handshake, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(host.URL, "http")+"/api/stackpier/containers/sample/console", header)
	if err != nil {
		t.Fatalf("unified console handshake: %v, response=%v", err, handshake)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := ws.WriteJSON(map[string]any{"type": "connect", "command": "", "cols": 80, "rows": 24}); err != nil {
		t.Fatal(err)
	}
	var frame map[string]any
	if err := ws.ReadJSON(&frame); err != nil {
		t.Fatal(err)
	}
	if frame["type"] != "error" || !strings.Contains(fmt.Sprint(frame["message"]), "Shell") {
		t.Fatalf("console validation frame: %v", frame)
	}
	logout := liveRequest(t, host, cookies, "PUT", "/api/admin/users/1/password", map[string]any{"password": "changed-integration-only"})
	logout.Body.Close()
	if logout.StatusCode != 200 {
		t.Fatalf("credential revocation: %d", logout.StatusCode)
	}
	_, err = io.ReadAll(reader)
	if err != nil {
		t.Fatalf("revoked task stream should close promptly: %v", err)
	}
}

func TestLiveNestedFilesAndShare(t *testing.T) {
	_, host, cookies := liveTestServer(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "父目录", "二级"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "父目录", "二级", "readme.md")
	if err := os.WriteFile(file, []byte("# 真实 Markdown\n"), 0600); err != nil {
		t.Fatal(err)
	}
	response := liveRequest(t, host, cookies, "POST", "/api/admin/mounts", map[string]any{"name": "测试目录", "slug": "test-files", "kind": "local", "path": root})
	var created struct {
		Mount struct {
			ID int64 `json:"id"`
		} `json:"mount"`
	}
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 || created.Mount.ID == 0 {
		t.Fatalf("mount create: %d %+v", response.StatusCode, created)
	}
	base := fmt.Sprintf("/api/files?mountId=%d&path=父目录/二级", created.Mount.ID)
	response = liveRequest(t, host, cookies, "GET", base, nil)
	var listed struct {
		Items []struct {
			RelPath string `json:"relPath"`
		} `json:"items"`
	}
	if err := json.NewDecoder(response.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(listed.Items) != 1 || listed.Items[0].RelPath != "父目录/二级/readme.md" {
		t.Fatalf("nested directory: %+v", listed)
	}
	response = liveRequest(t, host, cookies, "GET", fmt.Sprintf("/api/files/content?mountId=%d&path=父目录/二级/readme.md", created.Mount.ID), nil)
	var content struct {
		Content string `json:"content"`
	}
	json.NewDecoder(response.Body).Decode(&content)
	response.Body.Close()
	if content.Content != "# 真实 Markdown\n" {
		t.Fatalf("text read: %q", content.Content)
	}
	response = liveRequest(t, host, cookies, "PUT", "/api/files/content", map[string]any{"mountId": created.Mount.ID, "path": "父目录/二级/readme.md", "content": "# 修改后\n"})
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("save: %d", response.StatusCode)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "# 修改后\n" {
		t.Fatalf("saved data: %s %v", data, err)
	}
	response = liveRequest(t, host, cookies, "POST", "/api/shares", map[string]any{"mountId": created.Mount.ID, "path": "父目录/二级/readme.md", "password": "2468", "allowDownload": true})
	var shared struct {
		Share struct {
			Token string `json:"token"`
		} `json:"share"`
	}
	json.NewDecoder(response.Body).Decode(&shared)
	response.Body.Close()
	if shared.Share.Token == "" {
		t.Fatal("share creation failed")
	}
	public := "/api/public/shares/" + shared.Share.Token
	response = liveRequest(t, host, nil, "GET", public+"/raw", nil)
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatalf("locked share: %d", response.StatusCode)
	}
	response = liveRequest(t, host, nil, "POST", public+"/unlock", map[string]any{"password": "2468"})
	response.Body.Close()
	unlockCookies := response.Cookies()
	response = liveRequest(t, host, unlockCookies, "GET", public+"/raw", nil)
	data, err = io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || string(data) != "# 修改后\n" {
		t.Fatalf("shared raw: %q %v", data, err)
	}
}

func TestOwnPasswordChangeRevokesOldSession(t *testing.T) {
	_, host, cookies := liveTestServer(t)
	response := liveRequest(t, host, cookies, "POST", "/api/auth/password", map[string]string{"oldPassword": "incorrect", "newPassword": "new-integration-only"})
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatalf("incorrect old password: %d", response.StatusCode)
	}
	response = liveRequest(t, host, cookies, "POST", "/api/auth/password", map[string]string{"oldPassword": "integration-test-only", "newPassword": "new-integration-only"})
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("password change: %d", response.StatusCode)
	}
	response = liveRequest(t, host, cookies, "GET", "/api/auth/me", nil)
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatalf("old session must be revoked: %d", response.StatusCode)
	}
	response = liveRequest(t, host, nil, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "new-integration-only"})
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("new password login: %d", response.StatusCode)
	}
}

func TestDirectoryPermissionsEnforcedForOrdinaryUser(t *testing.T) {
	_, host, cookies := liveTestServer(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "private"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"readme.txt", "private/secret.txt"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	response := liveRequest(t, host, cookies, "POST", "/api/admin/mounts", map[string]any{"name": "ACL test", "slug": "acl-test", "kind": "local", "path": root})
	var mount struct {
		Mount struct {
			ID int64 `json:"id"`
		} `json:"mount"`
	}
	if err := json.NewDecoder(response.Body).Decode(&mount); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("create mount: %d", response.StatusCode)
	}
	response = liveRequest(t, host, cookies, "POST", "/api/admin/users", map[string]any{"username": "reader", "password": "reader-test-only", "role": "user"})
	var created struct {
		User struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("create user: %d", response.StatusCode)
	}
	for _, rule := range []struct{ path, level string }{{"", "ro"}, {"private", "none"}} {
		response = liveRequest(t, host, cookies, "POST", "/api/admin/permissions", map[string]any{"userId": created.User.ID, "mountId": mount.Mount.ID, "subPath": rule.path, "level": rule.level})
		response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("save permission: %d", response.StatusCode)
		}
	}
	response = liveRequest(t, host, nil, "POST", "/api/auth/login", map[string]string{"username": "reader", "password": "reader-test-only"})
	response.Body.Close()
	readerCookies := response.Cookies()
	response = liveRequest(t, host, readerCookies, "GET", fmt.Sprintf("/api/files/content?mountId=%d&path=readme.txt", mount.Mount.ID), nil)
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("read granted file: %d", response.StatusCode)
	}
	response = liveRequest(t, host, readerCookies, "GET", fmt.Sprintf("/api/files/content?mountId=%d&path=private/secret.txt", mount.Mount.ID), nil)
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatalf("read excluded subtree: %d", response.StatusCode)
	}
	response = liveRequest(t, host, readerCookies, "PUT", "/api/files/content", map[string]any{"mountId": mount.Mount.ID, "path": "readme.txt", "content": "changed"})
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatalf("readonly write: %d", response.StatusCode)
	}
}

func TestSecureSessionCookieSetting(t *testing.T) {
	dir := t.TempDir()
	app, err := New(Config{DataDir: dir, StacksDir: filepath.Join(dir, "stacks"), CookieSecure: true}, fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/auth/setup", strings.NewReader(`{"username":"admin","password":"secure-cookie-test-only"}`))
	req.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("setup: %d", rec.Code)
	}
	var found bool
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "harbordesk_session" {
			found = true
			if !cookie.Secure {
				t.Error("secure cookie setting was ignored")
			}
		}
	}
	if !found {
		t.Fatal("missing session cookie")
	}
}
