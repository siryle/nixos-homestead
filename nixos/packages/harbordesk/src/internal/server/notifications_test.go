package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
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
		{"ntfy": map[string]any{"enabled": true, "serverUrl": "https://ntfy.sh", "topic": ""}},
		{"ntfy": map[string]any{"enabled": true, "serverUrl": "https://ntfy.sh", "topic": "bad/topic"}},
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
		whSecret = "wh-super-secret"
		ntfyTok  = "ntfy-bearer-tok"
		tgTok    = "123456:TG-SECRET-TOKEN"
		smtpPass = "smtp-super-pass"
	)
	savePayload := map[string]any{
		"enabled":              true,
		"tempThresholdC":       70,
		"diskFreePctThreshold": 15,
		"cooldownMinutes":      120,
		"webhook":              map[string]any{"enabled": true, "url": "https://example.com/hook", "secret": whSecret},
		"ntfy":                 map[string]any{"enabled": true, "serverUrl": "https://ntfy.example.com", "topic": "alerts", "token": ntfyTok},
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
	for _, secret := range []string{whSecret, ntfyTok, tgTok, smtpPass} {
		if strings.Contains(rawStr, secret) {
			t.Fatalf("PUT response leaked secret %q: %s", secret, rawStr)
		}
	}
	var view notificationSettingsView
	if err := json.Unmarshal(rawBytes, &view); err != nil {
		t.Fatal(err)
	}
	if !view.Webhook.HasSecret || !view.Ntfy.HasToken || !view.Telegram.HasBotToken || !view.SMTP.HasPassword {
		t.Fatalf("expected all has* flags true, got %+v", view)
	}

	// Preserve existing secrets when omitted/empty
	res = liveRequest(t, host, cookies, http.MethodPut, route, map[string]any{
		"webhook":  map[string]any{"enabled": true, "url": "https://example.com/hook2", "secret": ""},
		"ntfy":     map[string]any{"enabled": true, "serverUrl": "https://ntfy.example.com", "topic": "alerts2", "token": ""},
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
	if !view.Webhook.HasSecret || !view.Ntfy.HasToken || !view.Telegram.HasBotToken || !view.SMTP.HasPassword {
		t.Fatalf("empty secrets should preserve existing secrets, got %+v", view)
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
	for _, secret := range []string{whSecret, ntfyTok, tgTok, smtpPass} {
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
		"ntfy":     map[string]any{"enabled": true, "serverUrl": "https://ntfy.example.com", "topic": "alerts2", "clearToken": true},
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
	if view.Webhook.HasSecret || view.Ntfy.HasToken || view.Telegram.HasBotToken || view.SMTP.HasPassword {
		t.Fatalf("clear* flags did not clear secrets: %+v", view)
	}
}

func TestNotificationChannelsTestCooldownAndAlertQueue(t *testing.T) {
	var (
		mu          sync.Mutex
		whHits      int
		whSigHeader string
		whBody      []byte
		ntfyPath    string
		ntfyAuth    string
		ntfyTitle   string
		ntfyPrio    string
		ntfyBody    string
		tgPath      string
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

	ntfySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		ntfyPath = r.URL.Path
		ntfyAuth = r.Header.Get("Authorization")
		ntfyTitle = r.Header.Get("Title")
		ntfyPrio = r.Header.Get("Priority")
		ntfyBody = string(body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer ntfySrv.Close()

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
		whSecret = "hmac-secret-123"
		ntfyTok  = "tk_ntfy_456"
		tgTok    = "987654:ABC-DEF-SENSITIVE"
	)

	// Start with enabled=false to verify zero traffic when disabled AND test endpoint still works.
	res := liveRequest(t, host, cookies, http.MethodPut, "/api/harbordesk/notifications/settings", map[string]any{
		"enabled":         false,
		"cooldownMinutes": 60,
		"webhook":         map[string]any{"enabled": true, "url": whSrv.URL + "/hook", "secret": whSecret},
		"ntfy":            map[string]any{"enabled": true, "serverUrl": ntfySrv.URL, "topic": "homelab", "token": ntfyTok},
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
	if ntfyPath != "/homelab" || ntfyAuth != "Bearer "+ntfyTok || ntfyPrio != "default" || ntfyTitle == "" || ntfyBody == "" {
		t.Fatalf("unexpected ntfy request: path=%q auth=%q prio=%q title=%q body=%q", ntfyPath, ntfyAuth, ntfyPrio, ntfyTitle, ntfyBody)
	}
	if tgPath != "/bot"+tgTok+"/sendMessage" || tgBody["chat_id"] != "-100123" || tgBody["text"] == "" {
		t.Fatalf("unexpected telegram request: path=%q body=%+v", tgPath, tgBody)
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
	if ntfyPrio != "urgent" {
		t.Fatalf("critical alert should use ntfy priority urgent, got %q", ntfyPrio)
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
