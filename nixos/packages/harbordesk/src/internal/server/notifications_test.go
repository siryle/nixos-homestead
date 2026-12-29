package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"harbordesk/internal/syshelper"
)

func TestNotificationAuthGuard(t *testing.T) {
	_, host, _ := liveTestServer(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/harbordesk/notifications/settings"},
		{http.MethodPut, "/api/harbordesk/notifications/settings"},
		{http.MethodPost, "/api/harbordesk/notifications/test"},
		{http.MethodGet, "/api/harbordesk/notifications/history"},
		{http.MethodDelete, "/api/harbordesk/notifications/history"},
	} {
		res := liveRequest(t, host, nil, tc.method, tc.path, nil)
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s unauthenticated: got %d, want 401", tc.method, tc.path, res.StatusCode)
		}
	}
}

func TestNotificationSettingsMaskPreserveClearAndValidation(t *testing.T) {
	app, host, cookies := liveTestServer(t)
	const route = "/api/harbordesk/notifications/settings"

	// Validation rejections
	badPayloads := []map[string]any{
		{"tempThresholdC": 29},
		{"tempThresholdC": 96},
		{"diskFreePctThreshold": 0},
		{"diskFreePctThreshold": 51},
		{"cooldownMinutes": -1},
		{"cooldownMinutes": 10081},
		{"webhook": map[string]any{"enabled": true, "url": ""}},
		{"webhook": map[string]any{"enabled": true, "url": "ftp://example.com/hook"}},
		{"webhook": map[string]any{"enabled": false, "url": "javascript:alert(1)"}},
		{"wecom": map[string]any{"enabled": true, "corpId": "", "agentId": 1000002, "secret": "s"}},
		{"wecom": map[string]any{"enabled": true, "corpId": "ww123", "agentId": 0, "secret": "s"}},
		{"wecom": map[string]any{"enabled": true, "corpId": "ww123", "agentId": 1000002, "secret": ""}},
		{"wecom": map[string]any{"enabled": true, "corpId": "ww123", "agentId": 1000002, "secret": "s", "msgType": "invalid"}},
		{"wecom": map[string]any{"enabled": true, "corpId": "ww123", "agentId": 1000002, "secret": "s", "apiBaseUrl": "ftp://example.com"}},
		{"wecom": map[string]any{"enabled": true, "corpId": "ww123", "agentId": 1000002, "secret": "s", "toUser": "@all\r\nbad"}},
		{"telegram": map[string]any{"enabled": true, "botToken": "", "chatId": "123"}},
		{"smtp": map[string]any{"enabled": true, "host": "smtp.example.com", "port": 587, "from": "a@example.com", "to": "b@example.com", "tlsMode": "invalid"}},
		{"smtp": map[string]any{"enabled": true, "host": "smtp.example.com", "port": 70000, "from": "a@example.com", "to": "b@example.com", "tlsMode": "starttls"}},
		{"smtp": map[string]any{"enabled": true, "host": "smtp.example.com", "port": 587, "from": "a@example.com\r\nBcc: evil@example.com", "to": "b@example.com", "tlsMode": "starttls"}},
		{"smtp": map[string]any{"enabled": true, "host": "smtp.example.com", "port": 587, "from": "a@example.com", "to": "b@example.com\nBcc: evil@example.com", "tlsMode": "starttls"}},
	}
	for i, body := range badPayloads {
		res := liveRequest(t, host, cookies, http.MethodPut, route, body)
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("badPayload[%d] expected 400, got %d (%+v)", i, res.StatusCode, body)
		}
	}

	// Save full settings with all secrets
	const (
		whSecret    = "wh-super-secret"
		wecomSecret = "wecom-app-super-secret"
		tgTok       = "123456:TG-SECRET-TOKEN"
		smtpPass    = "smtp-super-pass"
	)
	savePayload := map[string]any{
		"enabled":              true,
		"tempThresholdC":       70,
		"diskFreePctThreshold": 15,
		"cooldownMinutes":      120,
		"webhook":              map[string]any{"enabled": true, "url": "https://example.com/hook", "secret": whSecret},
		"wecom":                map[string]any{"enabled": true, "corpId": "ww123456", "agentId": 1000002, "secret": wecomSecret, "toUser": "@all", "msgType": "text", "apiBaseUrl": "https://qyapi.weixin.qq.com"},
		"telegram":             map[string]any{"enabled": true, "botToken": tgTok, "chatId": "999888"},
		"smtp":                 map[string]any{"enabled": true, "host": "smtp.example.com", "port": 465, "username": "u", "password": smtpPass, "from": "nas@example.com", "to": "admin@example.com", "tlsMode": "tls"},
	}
	res := liveRequest(t, host, cookies, http.MethodPut, route, savePayload)
	rawBytes, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("PUT settings failed: %d %s", res.StatusCode, string(rawBytes))
	}
	rawStr := string(rawBytes)
	for _, secret := range []string{whSecret, wecomSecret, tgTok, smtpPass} {
		if strings.Contains(rawStr, secret) {
			t.Fatalf("PUT response leaked secret %q: %s", secret, rawStr)
		}
	}
	var view notificationSettingsView
	if err := json.Unmarshal(rawBytes, &view); err != nil {
		t.Fatal(err)
	}
	if !view.Webhook.HasSecret || !view.Wecom.HasSecret || !view.Telegram.HasBotToken || !view.SMTP.HasPassword {
		t.Fatalf("expected all has* flags true, got %+v", view)
	}

	// Preserve existing secrets when omitted/empty
	res = liveRequest(t, host, cookies, http.MethodPut, route, map[string]any{
		"webhook":  map[string]any{"enabled": true, "url": "https://example.com/hook2", "secret": ""},
		"wecom":    map[string]any{"enabled": true, "corpId": "ww123456", "agentId": 1000003, "secret": "", "toUser": "zhangsan, lisi", "msgType": "markdown", "apiBaseUrl": "https://wecom-proxy.example.com/"},
		"telegram": map[string]any{"enabled": true, "botToken": "", "chatId": "999888"},
		"smtp":     map[string]any{"enabled": true, "host": "smtp.example.com", "port": 465, "username": "u", "password": "", "from": "nas@example.com", "to": "admin@example.com", "tlsMode": "tls"},
	})
	rawBytes, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("preserve PUT failed: %d %s", res.StatusCode, string(rawBytes))
	}
	if err := json.Unmarshal(rawBytes, &view); err != nil {
		t.Fatal(err)
	}
	if !view.Webhook.HasSecret || !view.Wecom.HasSecret || !view.Telegram.HasBotToken || !view.SMTP.HasPassword {
		t.Fatalf("empty secrets should preserve existing secrets, got %+v", view)
	}
	if view.Wecom.AgentID != 1000003 || view.Wecom.MsgType != "markdown" || view.Wecom.ToUser != "zhangsan|lisi" || view.Wecom.APIBaseURL != "https://wecom-proxy.example.com" {
		t.Fatalf("wecom fields did not update properly: %+v", view.Wecom)
	}

	// Verify persistence across server restart
	cfg := app.cfg
	host.Close()
	app.Close()
	reopened, err := New(cfg, fstest.MapFS{"index.html": {Data: []byte("HarborDesk")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	nextHost := httptest.NewServer(reopened.Handler())
	t.Cleanup(nextHost.Close)

	res = liveRequest(t, nextHost, cookies, http.MethodGet, route, nil)
	rawBytes, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET after restart failed: %d", res.StatusCode)
	}
	for _, secret := range []string{whSecret, wecomSecret, tgTok, smtpPass} {
		if strings.Contains(string(rawBytes), secret) {
			t.Fatalf("GET response leaked secret %q", secret)
		}
	}
	if err := json.Unmarshal(rawBytes, &view); err != nil {
		t.Fatal(err)
	}
	if view.TempThresholdC != 70 || view.DiskFreePctThreshold != 15 || view.CooldownMinutes != 120 || !view.Webhook.HasSecret {
		t.Fatalf("settings did not persist across restart: %+v", view)
	}

	// Clear secrets via clear*: true
	res = liveRequest(t, nextHost, cookies, http.MethodPut, route, map[string]any{
		"webhook":  map[string]any{"enabled": true, "url": "https://example.com/hook2", "clearSecret": true},
		"wecom":    map[string]any{"enabled": false, "corpId": "ww123456", "agentId": 1000003, "clearSecret": true, "toUser": "@all", "msgType": "text", "apiBaseUrl": ""},
		"telegram": map[string]any{"enabled": false, "clearBotToken": true, "chatId": "999888"},
		"smtp":     map[string]any{"enabled": true, "host": "smtp.example.com", "port": 465, "username": "u", "clearPassword": true, "from": "nas@example.com", "to": "admin@example.com", "tlsMode": "tls"},
	})
	rawBytes, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clear PUT failed: %d %s", res.StatusCode, string(rawBytes))
	}
	if err := json.Unmarshal(rawBytes, &view); err != nil {
		t.Fatal(err)
	}
	if view.Webhook.HasSecret || view.Wecom.HasSecret || view.Telegram.HasBotToken || view.SMTP.HasPassword {
		t.Fatalf("clear* flags did not clear secrets: %+v", view)
	}
}

func TestNotificationChannelsTestCooldownAndAlertQueue(t *testing.T) {
	var (
		mu          sync.Mutex
		whHits      int
		whSigHeader string
		whBody      []byte
		wecomTokHits int
		wecomTokSeq  int
		wecomSendTok string
		wecomPath    string
		wecomBody    map[string]any
		wecomErrCod  int
		tgPath       string
		tgBody      map[string]string
		tgStatus    = http.StatusOK
	)

	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		whHits++
		whSigHeader = r.Header.Get("X-HarborDesk-Signature")
		whBody = body
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/cgi-bin/gettoken" {
			mu.Lock()
			wecomTokHits++
			wecomTokSeq++
			tok := fmt.Sprintf("wx-token-%d", wecomTokSeq)
			mu.Unlock()
			_, _ = fmt.Fprintf(w, `{"errcode":0,"errmsg":"ok","access_token":"%s","expires_in":7200}`, tok)
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		wecomPath = r.URL.Path
		wecomSendTok = r.URL.Query().Get("access_token")
		wecomBody = payload
		errCode := wecomErrCod
		wecomErrCod = 0
		mu.Unlock()
		if errCode == 0 {
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		} else {
			_, _ = fmt.Fprintf(w, `{"errcode":%d,"errmsg":"token error"}`, errCode)
		}
	}))
	defer wecomSrv.Close()

	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]string
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		tgPath = r.URL.Path
		tgBody = payload
		status := tgStatus
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"ok":true}`))
		} else {
			_, _ = w.Write([]byte(`{"ok":false}`))
		}
	}))
	defer tgSrv.Close()

	origTG := telegramAPIBaseURL
	telegramAPIBaseURL = tgSrv.URL
	defer func() { telegramAPIBaseURL = origTG }()

	app, host, cookies := liveTestServer(t)
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	app.notifications.nowFn = func() time.Time { return now }

	const (
		whSecret    = "hmac-secret-123"
		wecomSecret = "wecom-app-secret-456"
		tgTok       = "987654:ABC-DEF-SENSITIVE"
	)

	// Start with enabled=false to verify zero traffic when disabled AND test endpoint still works.
	res := liveRequest(t, host, cookies, http.MethodPut, "/api/harbordesk/notifications/settings", map[string]any{
		"enabled":         false,
		"cooldownMinutes": 60,
		"webhook":         map[string]any{"enabled": true, "url": whSrv.URL + "/hook", "secret": whSecret},
		"wecom":           map[string]any{"enabled": true, "corpId": "ww999", "agentId": 1000008, "secret": wecomSecret, "toUser": "@all", "msgType": "text", "apiBaseUrl": wecomSrv.URL},
		"telegram":        map[string]any{"enabled": true, "botToken": tgTok, "chatId": "-100123"},
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("save settings: %d", res.StatusCode)
	}

	// Disabled dispatcher sends zero traffic
	if sent := app.notifications.dispatchAlert(context.Background(), "temp", "warning", "cpu", "CPU 高温", "80C", ""); sent {
		t.Fatal("expected dispatchAlert to return false when disabled")
	}
	mu.Lock()
	if whHits != 0 {
		t.Fatalf("expected 0 webhook hits while disabled, got %d", whHits)
	}
	mu.Unlock()

	// POST /test bypasses enabled=false and cooldown
	res = liveRequest(t, host, cookies, http.MethodPost, "/api/harbordesk/notifications/test", map[string]any{})
	var testResp struct {
		OK      bool                        `json:"ok"`
		Results []NotificationChannelResult `json:"results"`
	}
	if err := json.NewDecoder(res.Body).Decode(&testResp); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if !testResp.OK || len(testResp.Results) != 3 {
		t.Fatalf("test response unexpected: %+v", testResp)
	}

	mu.Lock()
	mac := hmac.New(sha256.New, []byte(whSecret))
	mac.Write(whBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if whSigHeader != wantSig {
		t.Fatalf("webhook signature mismatch: got %q want %q", whSigHeader, wantSig)
	}
	if wecomPath != "/cgi-bin/message/send" || wecomSendTok != "wx-token-1" || wecomBody["msgtype"] != "text" || wecomBody["touser"] != "@all" || int(wecomBody["agentid"].(float64)) != 1000008 {
		t.Fatalf("unexpected wecom request: path=%q tok=%q body=%+v", wecomPath, wecomSendTok, wecomBody)
	}
	if wecomTokHits != 1 {
		t.Fatalf("expected 1 gettoken call, got %d", wecomTokHits)
	}
	if tgPath != "/bot"+tgTok+"/sendMessage" || tgBody["chat_id"] != "-100123" || tgBody["text"] == "" {
		t.Fatalf("unexpected telegram request: path=%q body=%+v", tgPath, tgBody)
	}
	mu.Unlock()

	// Expired token (42001) refreshes once and retries seamlessly
	mu.Lock()
	wecomErrCod = 42001
	mu.Unlock()
	res = liveRequest(t, host, cookies, http.MethodPost, "/api/harbordesk/notifications/test", map[string]any{"channel": "wecom"})
	wxRetryBody, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(wxRetryBody), `"ok":true`) {
		t.Fatalf("expected wecom token refresh retry to succeed, got: %s", string(wxRetryBody))
	}
	mu.Lock()
	if wecomTokHits != 2 || wecomSendTok != "wx-token-2" {
		t.Fatalf("expected token refresh to wx-token-2 (hits=2), got hits=%d tok=%q", wecomTokHits, wecomSendTok)
	}
	mu.Unlock()

	// Telegram failure must NOT leak botToken or URL
	mu.Lock()
	tgStatus = http.StatusBadGateway
	mu.Unlock()
	res = liveRequest(t, host, cookies, http.MethodPost, "/api/harbordesk/notifications/test", map[string]any{"channel": "telegram"})
	errBody, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if strings.Contains(string(errBody), tgTok) || strings.Contains(string(errBody), "/bot") {
		t.Fatalf("telegram error response leaked bot token/url: %s", string(errBody))
	}
	mu.Lock()
	tgStatus = http.StatusOK
	mu.Unlock()

	// Enable alerts and verify cooldown suppression
	res = liveRequest(t, host, cookies, http.MethodPut, "/api/harbordesk/notifications/settings", map[string]any{"enabled": true})
	res.Body.Close()

	beforeHits := whHits
	if !app.notifications.dispatchAlert(context.Background(), "smart", "critical", "/dev/sda", "SMART 异常", "FAILED", "") {
		t.Fatal("first SMART alert should dispatch")
	}
	if app.notifications.dispatchAlert(context.Background(), "smart", "critical", "/dev/sda", "SMART 异常", "FAILED", "") {
		t.Fatal("duplicate SMART alert within cooldown should be suppressed")
	}
	mu.Lock()
	if whHits != beforeHits+1 {
		t.Fatalf("expected exactly 1 webhook hit after cooldown dedup, got %d", whHits-beforeHits)
	}
	if wecomTokHits != 2 {
		t.Fatalf("expected cached token reused across alerts (hits=2), got %d", wecomTokHits)
	}
	mu.Unlock()

	// WeCom markdown mode uses color="warning" for critical alerts and normalizes toUser
	res = liveRequest(t, host, cookies, http.MethodPut, "/api/harbordesk/notifications/settings", map[string]any{
		"wecom": map[string]any{"enabled": true, "corpId": "ww999", "agentId": 1000008, "toUser": "alice, bob", "msgType": "markdown", "apiBaseUrl": wecomSrv.URL},
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("switch wecom to markdown failed: %d", res.StatusCode)
	}
	res = liveRequest(t, host, cookies, http.MethodPost, "/api/harbordesk/notifications/test", map[string]any{"channel": "wecom"})
	res.Body.Close()
	mu.Lock()
	if wecomBody["msgtype"] != "markdown" || wecomBody["touser"] != "alice|bob" {
		t.Fatalf("expected wecom markdown msgtype and touser=alice|bob, got %+v", wecomBody)
	}
	if md, ok := wecomBody["markdown"].(map[string]any); !ok || !strings.Contains(fmt.Sprint(md["content"]), `color="info"`) {
		t.Fatalf("unexpected wecom markdown body: %+v", wecomBody)
	}
	mu.Unlock()

	// Advance past cooldown -> dispatches again
	now = now.Add(61 * time.Minute)
	if !app.notifications.dispatchAlert(context.Background(), "smart", "critical", "/dev/sda", "SMART 异常", "FAILED", "") {
		t.Fatal("SMART alert after cooldown should dispatch")
	}

	// Event toggle: disable "temp" and verify it does not dispatch while "smart" still does
	res = liveRequest(t, host, cookies, http.MethodPut, "/api/harbordesk/notifications/settings", map[string]any{
		"events": map[string]bool{
			"smart":        true,
			"temp":         false,
			"diskSpace":    true,
			"container":    true,
			"backup":       true,
			"imageUpdate":  true,
			"nixosUpgrade": true,
		},
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update events toggle failed: %d", res.StatusCode)
	}
	mu.Lock()
	hitsBeforeToggle := whHits
	mu.Unlock()
	if app.notifications.dispatchAlert(context.Background(), "temp", "warning", "cpu-toggle", "CPU 高温", "78C", "") {
		t.Fatal("disabled temp event should not dispatch")
	}
	mu.Lock()
	if whHits != hitsBeforeToggle {
		t.Fatalf("expected 0 webhook hits for disabled event, got %d", whHits-hitsBeforeToggle)
	}
	mu.Unlock()
	// Re-enable temp for subsequent DiskOverview test
	res = liveRequest(t, host, cookies, http.MethodPut, "/api/harbordesk/notifications/settings", map[string]any{
		"events": map[string]bool{
			"smart":        true,
			"temp":         true,
			"diskSpace":    true,
			"container":    true,
			"backup":       true,
			"imageUpdate":  true,
			"nixosUpgrade": true,
		},
	})
	res.Body.Close()

	// Alert queue ingestion (valid + malformed)
	queueDir := filepath.Join(app.cfg.DataDir, "runtime", "alert-queue")
	if err := os.MkdirAll(queueDir, 0o700); err != nil {
		t.Fatal(err)
	}
	validPath := filepath.Join(queueDir, "001-nixos.json")
	badPath := filepath.Join(queueDir, "002-corrupt.json")
	if err := os.WriteFile(validPath, []byte(`{"event":"nixos","severity":"warning","title":"NixOS 升级完成","body":"世代 43","at":"2026-12-27T11:02:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, []byte(`{not valid json`), 0o600); err != nil {
		t.Fatal(err)
	}
	app.processAlertQueue(context.Background())

	if _, err := os.Stat(validPath); !os.IsNotExist(err) {
		t.Fatalf("processed alert queue file should be deleted, err=%v", err)
	}
	if _, err := os.Stat(badPath + ".bad"); err != nil {
		t.Fatalf("malformed alert queue file should be quarantined as .bad, err=%v", err)
	}

	// Check DiskOverview alert helper
	hot := 82.0
	app.checkDiskOverviewAlerts(context.Background(), app.notifications.snapshotSettings(), syshelper.DiskOverview{
		Disks: []syshelper.DiskDevice{
			{Path: "/dev/nvme0n1", Model: "NVMe", Health: "PASSED", TempC: &hot},
		},
		ManagedMounts: []syshelper.ManagedMount{
			{MountPoint: "/srv/data", Mounted: true, TotalBytes: 1000, UsedBytes: 950},
		},
	})

	// Check history newest first and bounded to 200
	res = liveRequest(t, host, cookies, http.MethodGet, "/api/harbordesk/notifications/history", nil)
	var histResp struct {
		Items []NotificationHistoryEntry `json:"items"`
	}
	if err := json.NewDecoder(res.Body).Decode(&histResp); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if len(histResp.Items) < 5 {
		t.Fatalf("expected at least 5 history items, got %d", len(histResp.Items))
	}
	if histResp.Items[0].Event != "diskSpace" {
		t.Fatalf("expected newest history item to be diskSpace, got %q", histResp.Items[0].Event)
	}

	// SMTP header-injection defense at send time
	if err := app.notifications.sendSMTP(context.Background(), smtpStored{
		Host: "127.0.0.1", Port: 25, From: "a@example.com", To: "b@example.com", TLSMode: "none",
	}, alertPayload{Title: "Bad\r\nSubject: injected"}); err == nil {
		t.Fatal("expected CRLF subject to be rejected")
	}

	// History cap at 200
	for i := 0; i < 210; i++ {
		app.notifications.appendHistory(NotificationHistoryEntry{ID: "cap", Event: "test", Title: "cap"})
	}
	app.notifications.mu.Lock()
	gotLen := len(app.notifications.history)
	app.notifications.mu.Unlock()
	if gotLen != maxNotificationHistory {
		t.Fatalf("expected history capped at %d, got %d", maxNotificationHistory, gotLen)
	}
}

func TestNotificationSecretsEncryptedAtRestAndLegacyMigration(t *testing.T) {
	app, host, cookies := liveTestServer(t)
	const route = "/api/harbordesk/notifications/settings"

	// Write legacy plaintext directly into notifications_settings doc.
	legacy := `{
		"enabled": true,
		"tempThresholdC": 55,
		"diskFreePctThreshold": 10,
		"cooldownMinutes": 60,
		"webhook": {"enabled": true, "url": "https://example.com/hook", "secret": "legacy-wh-plain"},
		"wecom": {"enabled": true, "corpId": "ww1", "agentId": 1000002, "secret": "legacy-wecom-plain", "toUser": "@all", "msgType": "text", "apiBaseUrl": "https://qyapi.weixin.qq.com"},
		"telegram": {"enabled": true, "botToken": "legacy-tg-plain", "chatId": "1"},
		"smtp": {"enabled": true, "host": "smtp.example.com", "port": 587, "username": "u", "password": "legacy-smtp-plain", "from": "a@example.com", "to": "b@example.com", "tlsMode": "starttls"}
	}`
	if err := app.notifications.settingsDoc.Save([]byte(legacy)); err != nil {
		t.Fatal(err)
	}
	reloaded, err := newNotificationManagerWithCooldowns(app.notifications.settingsDoc, app.notifications.historyDoc, app.notifications.cooldownsDoc, app.cfg.DataDir)
	if err != nil {
		t.Fatalf("failed to load legacy plaintext settings: %v", err)
	}
	if reloaded.settings.Webhook.Secret != "legacy-wh-plain" ||
		reloaded.settings.Wecom.Secret != "legacy-wecom-plain" ||
		reloaded.settings.Telegram.BotToken != "legacy-tg-plain" ||
		reloaded.settings.SMTP.Password != "legacy-smtp-plain" {
		t.Fatalf("legacy plaintext secrets not read back properly: %+v", reloaded.settings)
	}
	app.notifications.mu.Lock()
	app.notifications.settings = reloaded.settings
	app.notifications.mu.Unlock()

	// Trigger a save (preserving secrets) -> must migrate secrets to v1: encrypted at rest.
	res := liveRequest(t, host, cookies, http.MethodPut, route, map[string]any{"tempThresholdC": 60})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("PUT settings failed: %d", res.StatusCode)
	}
	raw, err := app.notifications.settingsDoc.Load()
	if err != nil {
		t.Fatal(err)
	}
	rawStr := string(raw)
	for _, plain := range []string{"legacy-wh-plain", "legacy-wecom-plain", "legacy-tg-plain", "legacy-smtp-plain"} {
		if strings.Contains(rawStr, plain) {
			t.Fatalf("persisted settings leaked plaintext secret %q: %s", plain, rawStr)
		}
	}
	var disk notificationSettingsStored
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	for name, val := range map[string]string{
		"webhook.secret":    disk.Webhook.Secret,
		"wecom.secret":      disk.Wecom.Secret,
		"telegram.botToken": disk.Telegram.BotToken,
		"smtp.password":     disk.SMTP.Password,
	} {
		if !strings.HasPrefix(val, "v1:") {
			t.Fatalf("expected %s encrypted with v1: prefix, got %q", name, val)
		}
	}
}

func TestNotificationRedirectAndLinkLocalBlocked(t *testing.T) {
	// Blocked metadata / link-local / unspecified IPs; RFC1918 & loopback allowed.
	for _, blocked := range []string{"169.254.169.254", "169.254.0.1", "0.0.0.0", "fe80::1", "::"} {
		if !isBlockedNotificationIP(net.ParseIP(blocked)) {
			t.Errorf("expected IP %s to be blocked", blocked)
		}
	}
	for _, allowed := range []string{"127.0.0.1", "::1", "10.10.10.10", "192.168.1.50", "172.16.0.5", "8.8.8.8"} {
		if isBlockedNotificationIP(net.ParseIP(allowed)) {
			t.Errorf("expected IP %s to be allowed", allowed)
		}
	}

	var targetHits int
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/steal", http.StatusFound)
	}))
	defer redirSrv.Close()

	app, _, _ := liveTestServer(t)
	if err := app.notifications.sendWebhook(context.Background(), webhookStored{
		Enabled: true, URL: redirSrv.URL, Secret: "sec",
	}, alertPayload{Title: "t"}); err == nil {
		t.Fatal("expected webhook redirect to fail instead of following")
	}
	if err := app.notifications.sendWecom(context.Background(), wecomStored{
		Enabled: true, CorpID: "ww1", AgentID: 1000002, Secret: "sec", ToUser: "@all", MsgType: "text", APIBaseURL: redirSrv.URL,
	}, alertPayload{Title: "t"}); err == nil {
		t.Fatal("expected wecom redirect to fail instead of following")
	}
	if targetHits != 0 {
		t.Fatalf("redirect target received %d hits, expected 0", targetHits)
	}
}

func TestNotificationCooldownOnlyOnSuccessAndPersistedAndQueueHardening(t *testing.T) {
	failStatus := http.StatusBadGateway
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(failStatus)
	}))
	defer srv.Close()

	app, host, cookies := liveTestServer(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	app.notifications.nowFn = func() time.Time { return now }

	res := liveRequest(t, host, cookies, http.MethodPut, "/api/harbordesk/notifications/settings", map[string]any{
		"enabled":         true,
		"cooldownMinutes": 60,
		"webhook":         map[string]any{"enabled": true, "url": srv.URL},
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("save settings: %d", res.StatusCode)
	}

	// Failure must NOT set cooldown.
	if app.notifications.dispatchAlert(context.Background(), "smart", "critical", "disk1", "FAIL", "body", "") {
		t.Fatal("expected dispatchAlert false when all channels fail")
	}
	app.notifications.mu.Lock()
	_, hasCooldown := app.notifications.cooldowns["smart:disk1"]
	app.notifications.mu.Unlock()
	if hasCooldown {
		t.Fatal("cooldown must NOT be recorded when all channel deliveries fail")
	}

	// Queue retry keeps failing file until maxAlertQueueRetries, then quarantines as .failed.
	queueDir := filepath.Join(app.cfg.DataDir, "runtime", "alert-queue")
	if err := os.MkdirAll(queueDir, 0o700); err != nil {
		t.Fatal(err)
	}
	retryPath := filepath.Join(queueDir, "retry.json")
	if err := os.WriteFile(retryPath, []byte(`{"event":"smart","severity":"critical","dedupKey":"q1","title":"Retry","body":"b"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Oversized file (>64 KiB) quarantined as .bad.
	bigPath := filepath.Join(queueDir, "big.json")
	if err := os.WriteFile(bigPath, make([]byte, maxAlertQueueFileBytes+10), 0o600); err != nil {
		t.Fatal(err)
	}

	app.processAlertQueue(context.Background())
	if _, err := os.Stat(bigPath + ".bad"); err != nil {
		t.Fatalf("oversized alert queue file should be quarantined as .bad, err=%v", err)
	}
	if _, err := os.Stat(retryPath); err != nil {
		t.Fatalf("failing alert queue file should be kept for retry on attempt 1, err=%v", err)
	}
	for i := 1; i < maxAlertQueueRetries; i++ {
		app.processAlertQueue(context.Background())
	}
	if _, err := os.Stat(retryPath + ".failed"); err != nil {
		t.Fatalf("failing alert queue file should be quarantined as .failed after %d attempts, err=%v", maxAlertQueueRetries, err)
	}

	// Now succeed -> cooldown recorded AND persisted across reload.
	failStatus = http.StatusOK
	if !app.notifications.dispatchAlert(context.Background(), "smart", "critical", "disk1", "OK", "body", "") {
		t.Fatal("expected dispatchAlert true when channel succeeds")
	}
	reloaded, err := newNotificationManagerWithCooldowns(app.notifications.settingsDoc, app.notifications.historyDoc, app.notifications.cooldownsDoc, app.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.nowFn = func() time.Time { return now.Add(5 * time.Minute) }
	if reloaded.dispatchAlert(context.Background(), "smart", "critical", "disk1", "OK", "body", "") {
		t.Fatal("expected persisted cooldown to suppress duplicate alert after reload")
	}
}

func TestNotificationRecoveryAlertsAndHistoryFilterAndClear(t *testing.T) {
	var (
		mu       sync.Mutex
		payloads []alertPayload
		whStatus = http.StatusOK
	)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p alertPayload
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		payloads = append(payloads, p)
		st := whStatus
		mu.Unlock()
		w.WriteHeader(st)
	}))
	defer whSrv.Close()

	app, host, cookies := liveTestServer(t)
	now := time.Date(2026, 12, 27, 13, 0, 0, 0, time.UTC)
	app.notifications.nowFn = func() time.Time { return now }

	res := liveRequest(t, host, cookies, http.MethodPut, "/api/harbordesk/notifications/settings", map[string]any{
		"enabled":              true,
		"tempThresholdC":       55,
		"diskFreePctThreshold": 10,
		"cooldownMinutes":      120,
		"webhook":              map[string]any{"enabled": true, "url": whSrv.URL},
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("save settings: %d", res.StatusCode)
	}

	// 1. Fire SMART, temp, and diskSpace alerts via DiskOverview patrol.
	hot := 62.0
	app.checkDiskOverviewAlerts(context.Background(), app.notifications.snapshotSettings(), syshelper.DiskOverview{
		Disks: []syshelper.DiskDevice{
			{Path: "/dev/sdb", Model: "WD", Health: "FAILED", TempC: &hot},
		},
		ManagedMounts: []syshelper.ManagedMount{
			{MountPoint: "/srv/pool", Mounted: true, TotalBytes: 1000, UsedBytes: 950},
		},
	})

	// Simulate reload preserving active alerts and original startedAt.
	reloaded, err := newNotificationManagerWithState(
		app.notifications.settingsDoc,
		app.notifications.historyDoc,
		app.notifications.cooldownsDoc,
		app.notifications.activeDoc,
		app.cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.nowFn = func() time.Time { return now.Add(12 * time.Minute) }
	app.notifications.mu.Lock()
	app.notifications.activeAlerts = reloaded.activeAlerts
	app.notifications.cooldowns = reloaded.cooldowns
	app.notifications.mu.Unlock()

	// Advance 12 minutes and return everything to healthy.
	now = now.Add(12 * time.Minute)
	cool := 38.0
	app.checkDiskOverviewAlerts(context.Background(), app.notifications.snapshotSettings(), syshelper.DiskOverview{
		Disks: []syshelper.DiskDevice{
			{Path: "/dev/sdb", Model: "WD", Health: "PASSED", TempC: &cool},
		},
		ManagedMounts: []syshelper.ManagedMount{
			{MountPoint: "/srv/pool", Mounted: true, TotalBytes: 1000, UsedBytes: 500},
		},
	})

	// Verify recovery notifications include severity=info, 已恢复 prefix, and 12 分钟 duration.
	mu.Lock()
	var recoveryCount int
	for _, p := range payloads {
		if strings.HasPrefix(p.Title, "已恢复：") && p.Severity == "info" && strings.Contains(p.Body, "12 分钟") {
			recoveryCount++
		}
	}
	mu.Unlock()
	if recoveryCount != 3 {
		t.Fatalf("expected 3 recovery payloads with '12 分钟', got %d (%+v)", recoveryCount, payloads)
	}

	// Verify active alerts and cooldowns cleared so re-firing immediately succeeds.
	app.notifications.mu.Lock()
	activeLen := len(app.notifications.activeAlerts)
	cooldownLen := len(app.notifications.cooldowns)
	app.notifications.mu.Unlock()
	if activeLen != 0 || cooldownLen != 0 {
		t.Fatalf("expected active/cooldowns cleared after recovery, got active=%d cooldown=%d", activeLen, cooldownLen)
	}

	// 2. Container alert recovery via handleEngineAlert.
	app.handleEngineAlert("container", "warning", "nginx:unhealthy", "容器健康检查失败：nginx", "unhealthy")
	app.handleEngineAlert("container", "info", "nginx:healthy", "", "healthy")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.notifications.mu.Lock()
		found := false
		for _, h := range app.notifications.history {
			if h.Event == "container" && h.Resolved {
				found = true
				break
			}
		}
		app.notifications.mu.Unlock()
		if found {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Seed a failed delivery and a no-channel entry for filter testing.
	app.notifications.appendHistory(NotificationHistoryEntry{
		ID: "fail-1", At: now.Format(time.RFC3339), Event: "backup", Severity: "error",
		Title: "备份失败任务", Body: "磁盘不可写",
		Results: []NotificationChannelResult{{Channel: "smtp", OK: false, Error: "dial timeout"}},
	})
	app.notifications.appendHistory(NotificationHistoryEntry{
		ID: "none-1", At: now.Format(time.RFC3339), Event: "nixos", Severity: "info",
		Title: "NixOS 维护完成", Body: "无渠道记录", Results: []NotificationChannelResult{},
	})

	getHist := func(query string) []NotificationHistoryEntry {
		t.Helper()
		r := liveRequest(t, host, cookies, http.MethodGet, "/api/harbordesk/notifications/history"+query, nil)
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET history%s: status %d", query, r.StatusCode)
		}
		var out struct {
			Items []NotificationHistoryEntry `json:"items"`
		}
		if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Items
	}

	if got := getHist("?event=backup"); len(got) != 1 || got[0].ID != "fail-1" {
		t.Fatalf("event=backup filter mismatch: %+v", got)
	}
	if got := getHist("?severity=error"); len(got) != 1 || got[0].ID != "fail-1" {
		t.Fatalf("severity=error filter mismatch: %+v", got)
	}
	if got := getHist("?channel=smtp"); len(got) != 1 || got[0].ID != "fail-1" {
		t.Fatalf("channel=smtp filter mismatch: %+v", got)
	}
	if got := getHist("?status=fail"); len(got) != 1 || got[0].ID != "fail-1" {
		t.Fatalf("status=fail filter mismatch: %+v", got)
	}
	if got := getHist("?status=none"); len(got) != 1 || got[0].ID != "none-1" {
		t.Fatalf("status=none filter mismatch: %+v", got)
	}
	if got := getHist("?status=ok"); len(got) == 0 {
		t.Fatal("status=ok filter expected non-empty results")
	}
	if got := getHist("?q=TIMEOUT"); len(got) != 1 || got[0].ID != "fail-1" {
		t.Fatalf("q=TIMEOUT (error substring) filter mismatch: %+v", got)
	}
	badRes := liveRequest(t, host, cookies, http.MethodGet, "/api/harbordesk/notifications/history?status=bogus", nil)
	badRes.Body.Close()
	if badRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid status filter, got %d", badRes.StatusCode)
	}

	// Verify filtered DELETE removes only matching entries and persists.
	delRes := liveRequest(t, host, cookies, http.MethodDelete, "/api/harbordesk/notifications/history?event=backup&status=fail", nil)
	delRes.Body.Close()
	if delRes.StatusCode != http.StatusOK {
		t.Fatalf("DELETE filtered history: %d", delRes.StatusCode)
	}
	if got := getHist("?event=backup"); len(got) != 0 {
		t.Fatalf("expected backup entry deleted, got %+v", got)
	}
	if got := getHist("?event=nixos"); len(got) != 1 {
		t.Fatalf("expected nixos entry preserved, got %+v", got)
	}

	// Verify clear-all DELETE persists across reload.
	delAll := liveRequest(t, host, cookies, http.MethodDelete, "/api/harbordesk/notifications/history", nil)
	delAll.Body.Close()
	if delAll.StatusCode != http.StatusOK {
		t.Fatalf("DELETE all history: %d", delAll.StatusCode)
	}
	reloadedAfterClear, err := newNotificationManagerWithState(
		app.notifications.settingsDoc,
		app.notifications.historyDoc,
		app.notifications.cooldownsDoc,
		app.notifications.activeDoc,
		app.cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloadedAfterClear.history) != 0 {
		t.Fatalf("expected cleared history persisted empty, got %d", len(reloadedAfterClear.history))
	}
}
