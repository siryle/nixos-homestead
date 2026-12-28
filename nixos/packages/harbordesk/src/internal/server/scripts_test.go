package server

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"harbordesk/internal/workspace"
)

func TestDeletedLegacyScriptStaysDeleted(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	doc, err := workspace.NewDocument(db, "scripts", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Save([]byte(`[{"id":"old","name":"legacy","schedule":"* * * * *"}]`)); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	m, err := newScriptManagerSQL(db, doc, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.remove("old"); err != nil {
		t.Fatal(err)
	}
	m, err = newScriptManagerSQL(db, doc, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.scripts) != 0 {
		t.Fatal("legacy script imported twice")
	}
}

func TestUserScriptsCRUDAndRun(t *testing.T) {
	app, host, cookies := liveTestServer(t)

	// Unauthenticated must be 401.
	res := liveRequest(t, host, nil, "GET", "/api/harbordesk/scripts", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", res.StatusCode)
	}

	// Create script with CRLF; verify normalization and persistence.
	res = liveRequest(t, host, cookies, "POST", "/api/harbordesk/scripts", map[string]string{
		"name":        "测试脚本",
		"description": "验证用户脚本 CRUD",
		"script":      "#!/usr/bin/env bash\r\necho hello\r\n",
	})
	var created UserScriptView
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated || created.ID == "" {
		t.Fatalf("create failed: %d %+v", res.StatusCode, created)
	}
	if strings.Contains(created.Script, "\r") {
		t.Fatalf("CRLF should be normalized: %q", created.Script)
	}

	// Update script.
	res = liveRequest(t, host, cookies, "PUT", "/api/harbordesk/scripts/"+created.ID, map[string]string{
		"name":        "测试脚本已更新",
		"description": "更新描述",
		"script":      "#!/usr/bin/env bash\necho updated\n",
	})
	var updated UserScriptView
	if err := json.NewDecoder(res.Body).Decode(&updated); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || updated.Name != "测试脚本已更新" {
		t.Fatalf("update failed: %d %+v", res.StatusCode, updated)
	}

	// Run in background using demo mode simulation so test passes on Windows too.
	app.scripts.demo = true
	res = liveRequest(t, host, cookies, "POST", "/api/harbordesk/scripts/"+created.ID+"/run", map[string]any{})
	var runResp struct {
		OK     bool   `json:"ok"`
		TaskID string `json:"taskId"`
	}
	if err := json.NewDecoder(res.Body).Decode(&runResp); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusAccepted || !runResp.OK || runResp.TaskID == "" {
		t.Fatalf("run failed: %d %+v", res.StatusCode, runResp)
	}

	// Wait for completion.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r := liveRequest(t, host, cookies, "GET", "/api/harbordesk/scripts/"+created.ID, nil)
		var view UserScriptView
		_ = json.NewDecoder(r.Body).Decode(&view)
		r.Body.Close()
		if !view.Running && view.LastStatus == "success" && view.HasLog {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Read log JSON and download raw log.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/scripts/"+created.ID+"/log", nil)
	var logResp struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(res.Body).Decode(&logResp); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(logResp.Content, "开始执行") {
		t.Fatalf("unexpected log response: %d %q", res.StatusCode, logResp.Content)
	}

	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/scripts/"+created.ID+"/log?download=1", nil)
	dlBytes, _ := io.ReadAll(res.Body)
	cd := res.Header.Get("Content-Disposition")
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(cd, "attachment") || len(dlBytes) == 0 {
		t.Fatalf("log download failed: status=%d cd=%q size=%d", res.StatusCode, cd, len(dlBytes))
	}

	// Verify run appears in unified tasks under source=scripts.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/tasks", nil)
	var tasks []workspaceTask
	if err := json.NewDecoder(res.Body).Decode(&tasks); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	found := false
	for _, tk := range tasks {
		if tk.ID == runResp.TaskID && tk.Source == "scripts" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected script task %s in unified tasks, got %+v", runResp.TaskID, tasks)
	}

	// Delete script.
	res = liveRequest(t, host, cookies, "DELETE", "/api/harbordesk/scripts/"+created.ID, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete failed: %d", res.StatusCode)
	}
}

func TestUserScriptScheduleAndForegroundStreamCancel(t *testing.T) {
	app, host, cookies := liveTestServer(t)

	// Invalid cron must be rejected.
	res := liveRequest(t, host, cookies, "POST", "/api/harbordesk/scripts", map[string]string{
		"name":     "非法定时脚本",
		"script":   "#!/usr/bin/env bash\necho bad\n",
		"schedule": "not a cron",
	})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid cron, got %d", res.StatusCode)
	}

	// Create script with a valid cron schedule.
	res = liveRequest(t, host, cookies, "POST", "/api/harbordesk/scripts", map[string]string{
		"name":     "定时与前台脚本",
		"script":   "#!/usr/bin/env bash\necho hi\n",
		"schedule": "0 3 * * *",
	})
	var created UserScriptView
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated || created.Schedule != "0 3 * * *" || created.NextRun == "" {
		t.Fatalf("expected schedule + nextRun, got status=%d %+v", res.StatusCode, created)
	}

	// Update schedule via dedicated endpoint.
	res = liveRequest(t, host, cookies, "PUT", "/api/harbordesk/scripts/"+created.ID+"/schedule", map[string]string{
		"schedule": "daily",
	})
	var schedUpdated UserScriptView
	if err := json.NewDecoder(res.Body).Decode(&schedUpdated); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || schedUpdated.Schedule != "daily" {
		t.Fatalf("schedule update failed: %d %+v", res.StatusCode, schedUpdated)
	}

	// Foreground run stream in demo mode; cancel mid-flight by closing body.
	app.scripts.demo = true
	res = liveRequest(t, host, cookies, "POST", "/api/harbordesk/scripts/"+created.ID+"/run-stream", map[string]any{})
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Content-Type"), "text/event-stream") {
		res.Body.Close()
		t.Fatalf("unexpected run-stream response: %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	buf := make([]byte, 256)
	n, _ := res.Body.Read(buf)
	chunk := string(buf[:n])
	if !strings.Contains(chunk, "event: start") && !strings.Contains(chunk, "event: output") {
		res.Body.Close()
		t.Fatalf("expected SSE output, got %q", chunk)
	}
	// Closing the stream should abort the active script run.
	_ = res.Body.Close()

	deadline := time.Now().Add(3 * time.Second)
	var finalView UserScriptView
	for time.Now().Before(deadline) {
		r := liveRequest(t, host, cookies, "GET", "/api/harbordesk/scripts/"+created.ID, nil)
		_ = json.NewDecoder(r.Body).Decode(&finalView)
		r.Body.Close()
		if !finalView.Running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if finalView.Running {
		t.Fatalf("expected script to stop after stream closed")
	}
	if finalView.LastStatus != "canceled" && finalView.LastStatus != "success" {
		t.Fatalf("unexpected final status: %s", finalView.LastStatus)
	}

	// Scheduled trigger runs immediately when daily has never run.
	app.runDueScripts(time.Now())
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r := liveRequest(t, host, cookies, "GET", "/api/harbordesk/scripts/"+created.ID, nil)
		_ = json.NewDecoder(r.Body).Decode(&finalView)
		r.Body.Close()
		if !finalView.Running && finalView.LastScheduledAt != "" && finalView.LastStatus == "success" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if finalView.LastScheduledAt == "" {
		t.Fatalf("expected scheduler to set LastScheduledAt")
	}
}
