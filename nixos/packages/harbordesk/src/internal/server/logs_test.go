package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestUnifiedLogsAndAudit(t *testing.T) {
	_, host, cookies := liveTestServer(t)

	// Unauthenticated must be 401.
	for _, path := range []string{"/api/harbordesk/logs", "/api/harbordesk/audit"} {
		res := liveRequest(t, host, nil, "GET", path, nil)
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s expected 401, got %d", path, res.StatusCode)
		}
	}

	// Trigger a script creation mutation so workspace audit records component=scripts.
	res := liveRequest(t, host, cookies, "POST", "/api/harbordesk/scripts", map[string]string{
		"name":   "审计测试脚本",
		"script": "#!/usr/bin/env bash\necho ok\n",
	})
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create script failed: %d", res.StatusCode)
	}

	// Unified runtime logs should contain startup entry.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/logs", nil)
	var logResp struct {
		Entries []workspaceLogEntry `json:"entries"`
	}
	if err := json.NewDecoder(res.Body).Decode(&logResp); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || len(logResp.Entries) == 0 {
		t.Fatalf("expected runtime logs, got %d %+v", res.StatusCode, logResp)
	}

	// Unified audit should contain the scripts mutation.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/audit?component=scripts", nil)
	var auditResp struct {
		Events []workspaceAuditEvent `json:"events"`
		Total  int                   `json:"total"`
	}
	if err := json.NewDecoder(res.Body).Decode(&auditResp); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || auditResp.Total == 0 || auditResp.Events[0].Component != "scripts" {
		t.Fatalf("expected scripts audit event, got %d %+v", res.StatusCode, auditResp)
	}

	// CSV export must succeed with attachment header.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/audit/export?component=scripts", nil)
	body, _ := io.ReadAll(res.Body)
	cd := res.Header.Get("Content-Disposition")
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(cd, "attachment") || !strings.Contains(string(body), "脚本") {
		t.Fatalf("unexpected export: status=%d cd=%q body=%q", res.StatusCode, cd, string(body))
	}

	// Clear runtime logs should clear entries from every log source.
	res = liveRequest(t, host, cookies, "DELETE", "/api/harbordesk/logs", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clear logs failed: %d", res.StatusCode)
	}
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/logs", nil)
	var clearedResp struct {
		Entries []workspaceLogEntry `json:"entries"`
	}
	if err := json.NewDecoder(res.Body).Decode(&clearedResp); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || len(clearedResp.Entries) != 0 {
		t.Fatalf("expected all runtime logs cleared, got %d %+v", res.StatusCode, clearedResp)
	}
}

func TestTransferAuditClassificationAndTarget(t *testing.T) {
	srv, _, _ := liveTestServer(t)
	comp, resource, resLabel, action, actionLabel, _, skip := classifyWorkspaceRequest(http.MethodPost, "/api/files/move")
	if skip || comp != "files" || resource != "file" || resLabel != "文件操作" || action != "move" || actionLabel != "移动" {
		t.Fatalf("unexpected move classification: skip=%v comp=%q res=%q label=%q action=%q actionLabel=%q", skip, comp, resource, resLabel, action, actionLabel)
	}
	_, _, _, action, actionLabel, _, skip = classifyWorkspaceRequest(http.MethodPost, "/api/files/copy")
	if skip || action != "copy" || actionLabel != "复制" {
		t.Fatalf("unexpected copy classification: skip=%v action=%q actionLabel=%q", skip, action, actionLabel)
	}

	raw := []byte(`{"srcMountId":1,"paths":["downloads/吃食","downloads/风物"],"dstMountId":1,"dstPath":"data/photos"}`)
	got := srv.extractTransferAuditTarget(raw)
	if !strings.Contains(got, "吃食") || !strings.Contains(got, "风物") || !strings.Contains(got, "data/photos") || !strings.Contains(got, "源：") || !strings.Contains(got, "目的：") {
		t.Fatalf("unexpected transfer audit target: %q", got)
	}
}

func TestClearLogsClearsAllSourcesAndKeepsAudit(t *testing.T) {
	srv, host, cookies := liveTestServer(t)

	// Seed a workspace log entry, a finished task, and a script last-run entry.
	srv.logs.recordLog("system", "INFO", "test", "workspace entry", "")
	srv.fsServer.Tasks.Start(1, "copy", "复制测试", "源路径：/a\n目的路径：/b", func(_ context.Context, _ func(int64, int64)) error {
		return nil
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		list := srv.fsServer.Tasks.ListForUser(0, true)
		if len(list) > 0 && list[0].Status == "done" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	res := liveRequest(t, host, cookies, "POST", "/api/harbordesk/scripts", map[string]string{
		"name":   "清空日志测试脚本",
		"script": "#!/usr/bin/env bash\necho ok\n",
	})
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create script failed: %d", res.StatusCode)
	}
	scList := srv.scripts.list()
	if len(scList) == 0 {
		t.Fatal("expected created script")
	}
	srv.scripts.mu.Lock()
	srv.scripts.scripts[scList[0].ID].LastRun = time.Now().UTC().Format(time.RFC3339Nano)
	srv.scripts.scripts[scList[0].ID].LastStatus = "success"
	srv.scripts.mu.Unlock()

	// Ensure logs are non-empty before clearing.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/logs", nil)
	var before struct {
		Entries []workspaceLogEntry `json:"entries"`
	}
	_ = json.NewDecoder(res.Body).Decode(&before)
	res.Body.Close()
	if len(before.Entries) < 3 {
		t.Fatalf("expected logs from multiple sources before clear, got %d: %+v", len(before.Entries), before.Entries)
	}

	// Clear logs.
	res = liveRequest(t, host, cookies, "DELETE", "/api/harbordesk/logs", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clear logs failed: %d", res.StatusCode)
	}

	// All runtime logs must be gone.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/logs", nil)
	var after struct {
		Entries []workspaceLogEntry `json:"entries"`
	}
	_ = json.NewDecoder(res.Body).Decode(&after)
	res.Body.Close()
	if len(after.Entries) != 0 {
		t.Fatalf("expected 0 runtime logs after clear, got %d: %+v", len(after.Entries), after.Entries)
	}

	// Audit history must remain intact.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/audit?component=scripts", nil)
	var audit struct {
		Total int `json:"total"`
	}
	_ = json.NewDecoder(res.Body).Decode(&audit)
	res.Body.Close()
	if audit.Total == 0 {
		t.Fatal("expected audit history to be preserved when clearing runtime logs")
	}

	// New log entries recorded after clear must still appear.
	time.Sleep(5 * time.Millisecond)
	srv.logs.recordLog("system", "INFO", "test", "after clear", "")
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/logs", nil)
	var later struct {
		Entries []workspaceLogEntry `json:"entries"`
	}
	_ = json.NewDecoder(res.Body).Decode(&later)
	res.Body.Close()
	if len(later.Entries) != 1 || later.Entries[0].Message != "after clear" {
		t.Fatalf("expected new entry after clear, got %+v", later.Entries)
	}
}

func TestAuditDeleteAndClearPersistAcrossReopen(t *testing.T) {
	srv, host, cookies := liveTestServer(t)
	db := srv.fsDB.SQL

	srv.logs.mu.Lock()
	initialCount := len(srv.logs.audits)
	srv.logs.mu.Unlock()

	srv.logs.recordAudit(workspaceAuditEvent{Component: "auth", Resource: "auth", Action: "login", OK: true, Method: "POST", Path: "/api/auth/login", Status: 200})
	srv.logs.recordAudit(workspaceAuditEvent{Component: "scripts", Resource: "script", Action: "run", OK: true, Method: "POST", Path: "/api/harbordesk/scripts/a/run", Status: 200})
	srv.logs.recordAudit(workspaceAuditEvent{Component: "host", Resource: "smb", Action: "save", OK: true, Method: "POST", Path: "/api/host/smb/shares", Status: 200})
	srv.logs.flushAudit()

	// Delete only component=scripts and verify persistence on reopen.
	res := liveRequest(t, host, cookies, http.MethodDelete, "/api/harbordesk/audit?component=scripts", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete component audit failed: %d", res.StatusCode)
	}
	reloaded := newWorkspaceLogsSQL(db, "", false)
	defer reloaded.Close()
	reloaded.mu.Lock()
	foundHost := false
	for _, ev := range reloaded.audits {
		if ev.Component == "scripts" {
			reloaded.mu.Unlock()
			t.Fatal("deleted scripts audit event reappeared after reload from SQLite")
		}
		if ev.Component == "host" {
			foundHost = true
		}
	}
	if !foundHost {
		reloaded.mu.Unlock()
		t.Fatal("expected host audit event preserved after deleting scripts component")
	}
	if len(reloaded.audits) != initialCount+2 {
		n := len(reloaded.audits)
		reloaded.mu.Unlock()
		t.Fatalf("expected %d remaining audit events after component delete, got %d", initialCount+2, n)
	}
	reloaded.mu.Unlock()

	// Clear all audits and verify persistence on reopen.
	res = liveRequest(t, host, cookies, http.MethodDelete, "/api/harbordesk/audit", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clear all audit failed: %d", res.StatusCode)
	}
	reloaded2 := newWorkspaceLogsSQL(db, "", false)
	defer reloaded2.Close()
	reloaded2.mu.Lock()
	remaining := len(reloaded2.audits)
	reloaded2.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 0 audit events after clear-all reload, got %d", remaining)
	}
}

func TestAuditWebDAVIsolationPreventsEvictingSecurityEvents(t *testing.T) {
	srv, _, _ := liveTestServer(t)
	srv.logs.recordAudit(workspaceAuditEvent{Component: "auth", Resource: "auth", Action: "login", OK: false, Method: "POST", Path: "/api/auth/login", Status: 401})
	for i := 0; i < workspaceAuditCapacity+50; i++ {
		srv.logs.recordAudit(workspaceAuditEvent{Component: "files", Resource: "webdav", Action: "update", OK: true, Method: "PUT", Path: "/dav/data/file", Status: 201})
	}
	srv.logs.flushAudit()

	reloaded := newWorkspaceLogsSQL(srv.fsDB.SQL, "", false)
	defer reloaded.Close()
	reloaded.mu.Lock()
	defer reloaded.mu.Unlock()
	foundAuth := false
	davCount := 0
	for _, ev := range reloaded.audits {
		if ev.Resource == "auth" {
			foundAuth = true
		}
		if ev.Resource == "webdav" {
			davCount++
		}
	}
	if !foundAuth {
		t.Fatal("WebDAV audit flood evicted auth security audit event")
	}
	if davCount > workspaceWebDAVAuditCapacity {
		t.Fatalf("expected WebDAV audit events capped at %d, got %d", workspaceWebDAVAuditCapacity, davCount)
	}
}

func TestClassifyWorkspaceRequestCoversAdminRoutes(t *testing.T) {
	cases := []struct {
		method string
		path   string
		wantC  string
		wantR  string
		wantA  string
	}{
		{http.MethodPost, "/api/harbordesk/data-backups/jobs", "system", "data_backup", "create"},
		{http.MethodPost, "/api/harbordesk/data-backups/jobs/bk-1/run", "system", "data_backup", "run"},
		{http.MethodPost, "/api/harbordesk/data-backups/jobs/bk-1/restore", "system", "data_backup", "restore"},
		{http.MethodPost, "/api/harbordesk/data-backups/usb-backup", "system", "data_backup", "usb_backup"},
		{http.MethodPost, "/api/harbordesk/data-backups/jobs/bk-1/check", "system", "data_backup", "check"},
		{http.MethodPost, "/api/harbordesk/data-backups/jobs/bk-1/unlock", "system", "data_backup", "unlock"},
		{http.MethodPut, "/api/harbordesk/ups/settings", "system", "ups", "update"},
		{http.MethodPost, "/api/harbordesk/ups/test", "system", "ups", "test"},
		{http.MethodPost, "/api/harbordesk/restart", "system", "restart", "restart"},
		{http.MethodPut, "/api/harbordesk/settings/management", "system", "settings", "update"},
		{http.MethodPost, "/api/harbordesk/scripts", "scripts", "script", "create"},
		{http.MethodPost, "/api/harbordesk/backups", "system", "backup", "backup"},
		{http.MethodPut, "/api/harbordesk/notifications/settings", "system", "notifications", "update"},
		{http.MethodPost, "/api/harbordesk/tasks/t1/cancel", "system", "task", "cancel"},
	}
	for _, tc := range cases {
		comp, res, resLabel, action, actionLabel, _, skip := classifyWorkspaceRequest(tc.method, tc.path)
		if skip || comp != tc.wantC || res != tc.wantR || action != tc.wantA || resLabel == "" || actionLabel == "" {
			t.Errorf("%s %s => skip=%v comp=%q res=%q resLabel=%q action=%q actionLabel=%q (want %s/%s/%s)",
				tc.method, tc.path, skip, comp, res, resLabel, action, actionLabel, tc.wantC, tc.wantR, tc.wantA)
		}
	}
}
