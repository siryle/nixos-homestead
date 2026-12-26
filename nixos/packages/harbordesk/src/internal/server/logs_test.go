package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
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

	// Clear runtime logs.
	res = liveRequest(t, host, cookies, "DELETE", "/api/harbordesk/logs", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clear logs failed: %d", res.StatusCode)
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
