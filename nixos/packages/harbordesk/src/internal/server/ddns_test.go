package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func boolPtr(v bool) *bool { return &v }
func strPtr(v string) *string { return &v }

func TestDDNSAuthAndProxyDraftValidation(t *testing.T) {
	app, host, cookies := liveTestServer(t)

	// Unauthenticated requests are rejected.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/harbordesk/network/ddns"},
		{http.MethodPost, "/api/harbordesk/network/ddns/run"},
		{http.MethodGet, "/api/harbordesk/network/proxy-config"},
	} {
		res := liveRequest(t, host, nil, tc.method, tc.path, nil)
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s expected 401, got %d", tc.method, tc.path, res.StatusCode)
		}
	}

	// Reject port 80/443 conflict in proxy draft.
	h := app.Handler()
	badReq := httptest.NewRequest(http.MethodPut, "http://nas.local/api/harbordesk/network/proxy-config", bytes.NewReader([]byte(`{"domain":"nas.example.com","harbordeskPort":80}`)))
	for _, c := range cookies {
		badReq.AddCookie(c)
	}
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for port 80 conflict, got %d (%s)", badRec.Code, badRec.Body.String())
	}

	// Save valid proxy draft and read back.
	okReq := httptest.NewRequest(http.MethodPut, "http://nas.local/api/harbordesk/network/proxy-config", bytes.NewReader([]byte(`{"domain":"nas.example.com","acmeEmail":"ops@example.com","internalTls":true,"openFirewall":false,"harbordeskPort":8080}`)))
	for _, c := range cookies {
		okReq.AddCookie(c)
	}
	okRec := httptest.NewRecorder()
	h.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid draft, got %d (%s)", okRec.Code, okRec.Body.String())
	}
	var view proxyConfigView
	if err := json.Unmarshal(okRec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Draft.Domain != "nas.example.com" || !view.Draft.InternalTLS || view.Draft.HarbordeskPort != 8080 {
		t.Fatalf("unexpected saved proxy draft: %+v", view.Draft)
	}
}

func TestDDNSSecretPersistenceAndProviders(t *testing.T) {
	app, _, _ := liveTestServer(t)
	m := app.ddns

	// Mock public IP probe server.
	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("203.0.113.88"))
	}))
	defer probeSrv.Close()

	// Mock Cloudflare API v4 server.
	var cfCalls []string
	var cfUpdatedIP string
	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfCalls = append(cfCalls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer cf-secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"unauthorized"}]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"0123456789abcdef0123456789abcdef","name":"example.com"}]}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/dns_records"):
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"rec1","content":"203.0.113.1","proxied":false}]}`))
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/dns_records/rec1"):
			var body struct {
				Content string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			cfUpdatedIP = body.Content
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"rec1"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cfSrv.Close()

	origCF := ddnsCloudflareAPIBase
	ddnsCloudflareAPIBase = cfSrv.URL
	defer func() { ddnsCloudflareAPIBase = origCF }()

	// Save Cloudflare config with secret; secret must be redacted in view and encrypted in DB.
	interval := 5
	view, err := m.updateSettings(ddnsSettingsPayload{
		Enabled:         boolPtr(true),
		Provider:        "cloudflare",
		Domain:          "nas.example.com",
		Secret:          strPtr("cf-secret-token"),
		IntervalMinutes: &interval,
		EnableIPv4:      boolPtr(true),
		EnableIPv6:      boolPtr(false),
		IPv4ProbeURL:    probeSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !view.Settings.HasSecret {
		t.Fatal("expected hasSecret=true")
	}
	rawDoc, _ := m.settingsDoc.Load()
	if strings.Contains(string(rawDoc), "cf-secret-token") {
		t.Fatal("plaintext DDNS secret leaked into SQLite document")
	}

	// Updating without sending secret must preserve existing secret.
	if _, err := m.updateSettings(ddnsSettingsPayload{
		Enabled:         boolPtr(true),
		Provider:        "cloudflare",
		Domain:          "nas.example.com",
		IntervalMinutes: &interval,
		EnableIPv4:      boolPtr(true),
		EnableIPv6:      boolPtr(false),
		IPv4ProbeURL:    probeSrv.URL,
	}); err != nil {
		t.Fatal(err)
	}

	st, err := m.runOnce(context.Background(), true)
	if err != nil {
		t.Fatalf("cloudflare sync failed: %v", err)
	}
	if st.LastStatus != "ok" || st.LastIPv4 != "203.0.113.88" || cfUpdatedIP != "203.0.113.88" {
		t.Fatalf("unexpected cloudflare status=%+v updatedIP=%q calls=%v", st, cfUpdatedIP, cfCalls)
	}

	// Second non-forced run with same IP skips remote update.
	cfCalls = nil
	st2, err := m.runOnce(context.Background(), false)
	if err != nil || st2.LastStatus != "unchanged" || len(cfCalls) != 0 {
		t.Fatalf("expected unchanged skip, got st=%+v err=%v calls=%v", st2, err, cfCalls)
	}

	// DuckDNS mock.
	var duckQuery string
	duckSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		duckQuery = r.URL.RawQuery
		_, _ = w.Write([]byte("OK"))
	}))
	defer duckSrv.Close()
	origDuck := ddnsDuckDNSUpdateURL
	ddnsDuckDNSUpdateURL = duckSrv.URL
	defer func() { ddnsDuckDNSUpdateURL = origDuck }()

	if _, err := m.updateSettings(ddnsSettingsPayload{
		Enabled:         boolPtr(true),
		Provider:        "duckdns",
		Domain:          "myhome.duckdns.org",
		Secret:          strPtr("duck-tok"),
		IntervalMinutes: &interval,
		EnableIPv4:      boolPtr(true),
		EnableIPv6:      boolPtr(false),
		IPv4ProbeURL:    probeSrv.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if st, err := m.runOnce(context.Background(), true); err != nil || st.LastStatus != "ok" {
		t.Fatalf("duckdns sync failed: st=%+v err=%v", st, err)
	}
	if !strings.Contains(duckQuery, "domains=myhome") || !strings.Contains(duckQuery, "ip=203.0.113.88") {
		t.Fatalf("unexpected duckdns query: %q", duckQuery)
	}

	// Custom URL template with Basic Auth.
	var customGot string
	var customUser, customPass string
	customSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		customGot = r.URL.RequestURI()
		customUser, customPass, _ = r.BasicAuth()
		w.WriteHeader(http.StatusOK)
	}))
	defer customSrv.Close()

	if _, err := m.updateSettings(ddnsSettingsPayload{
		Enabled:         boolPtr(true),
		Provider:        "custom",
		Domain:          "home.example.org",
		Username:        "alice",
		Secret:          strPtr("pw123"),
		CustomURL:       customSrv.URL + "/update?host={domain}&ip={ip}",
		IntervalMinutes: &interval,
		EnableIPv4:      boolPtr(true),
		EnableIPv6:      boolPtr(false),
		IPv4ProbeURL:    probeSrv.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if st, err := m.runOnce(context.Background(), true); err != nil || st.LastStatus != "ok" {
		t.Fatalf("custom sync failed: st=%+v err=%v", st, err)
	}
	if !strings.Contains(customGot, "host=home.example.org") || !strings.Contains(customGot, "ip=203.0.113.88") || customUser != "alice" || customPass != "pw123" {
		t.Fatalf("unexpected custom request: uri=%q user=%q pass=%q", customGot, customUser, customPass)
	}

	// ClearSecret removes stored secret (and fails validation while enabled with cloudflare).
	if _, err := m.updateSettings(ddnsSettingsPayload{
		Enabled:     boolPtr(true),
		Provider:    "cloudflare",
		Domain:      "nas.example.com",
		ClearSecret: true,
		EnableIPv4:  boolPtr(true),
	}); err == nil {
		t.Fatal("expected validation error when clearing secret while cloudflare DDNS is enabled")
	}
}
