package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestNormalizeShareBaseURL(t *testing.T) {
	for input, want := range map[string]string{
		"": "", "  ": "", " https://share.example.com:8443/ ": "https://share.example.com:8443",
		"http://share.example.com:8080": "http://share.example.com:8080",
		"https://share.example.com":     "https://share.example.com",
		"http://[2001:db8::1]:8090/":    "http://[2001:db8::1]:8090",
	} {
		got, err := normalizeShareBaseURL(input)
		if err != nil || got != want {
			t.Errorf("normalize %q: got %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{
		"share.example.com:8443", "//share.example.com", "javascript:alert(1)", "ftp://share.example.com",
		"https://user:secret@share.example.com", "https://share.example.com/path", "https://share.example.com/?x=1",
		"https://share.example.com/#fragment", "https://share.example.com/#", "https://share.example.com/?",
		"https://share.example.com:0", "https://share.example.com:65536", "https://share.example.com:invalid",
		"https://share.example.com:", "https:///", "https://share.example.com\\evil", "https://share. example.com",
		"https://share.example.com/%2f", "https://share.example.com\n.evil",
	} {
		if value, err := normalizeShareBaseURL(input); err == nil {
			t.Errorf("accepted invalid address %q as %q", input, value)
		}
	}
}

func TestSharingAddressPersistenceAndGeneratedLinks(t *testing.T) {
	app, host, cookies := liveTestServer(t)
	const route = "/api/harbordesk/settings/sharing"
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		res := liveRequest(t, host, nil, method, route, map[string]string{"baseUrl": "https://share.example.com:8443"})
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", method, res.StatusCode)
		}
	}
	readJSON := func(res *http.Response, target any) {
		t.Helper()
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("response status: %d", res.StatusCode)
		}
		if err := json.NewDecoder(res.Body).Decode(target); err != nil {
			t.Fatal(err)
		}
	}
	var settings sharingSettings
	readJSON(liveRequest(t, host, cookies, "GET", route, nil), &settings)
	if settings.BaseURL != "" {
		t.Fatalf("default share address: %q", settings.BaseURL)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "shared.txt"), []byte("shared content"), 0600); err != nil {
		t.Fatal(err)
	}
	var mount struct {
		Mount struct{ ID int64 } `json:"mount"`
	}
	readJSON(liveRequest(t, host, cookies, "POST", "/api/admin/mounts", map[string]any{
		"name": "share-test", "slug": "share-test", "kind": "local", "path": root,
	}), &mount)
	createShare := func() (string, string) {
		t.Helper()
		var result struct {
			Share struct{ Token, URL string } `json:"share"`
		}
		readJSON(liveRequest(t, host, cookies, "POST", "/api/shares", map[string]any{
			"mountId": mount.Mount.ID, "path": "shared.txt",
		}), &result)
		return result.Share.Token, result.Share.URL
	}
	token, link := createShare()
	if token == "" || link != "/s/"+token {
		t.Fatalf("default created share URL: %q", link)
	}
	const external = "https://share.example.com:8443"
	readJSON(liveRequest(t, host, cookies, "PUT", route, map[string]string{"baseUrl": " " + external + "/ "}), &settings)
	if settings.BaseURL != external {
		t.Fatalf("saved share address: %q", settings.BaseURL)
	}
	listURL := func(server *httptest.Server, token string) string {
		t.Helper()
		var result struct {
			Shares []struct{ Token, URL string } `json:"shares"`
		}
		readJSON(liveRequest(t, server, cookies, "GET", "/api/shares", nil), &result)
		for _, share := range result.Shares {
			if share.Token == token {
				return share.URL
			}
		}
		t.Fatalf("share %q missing from list", token)
		return ""
	}
	if got := listURL(host, token); got != external+"/s/"+token {
		t.Fatalf("existing share was not updated: %q", got)
	}
	newToken, newURL := createShare()
	if newURL != external+"/s/"+newToken {
		t.Fatalf("new share uses wrong address: %q", newURL)
	}
	res := liveRequest(t, host, cookies, "PUT", route, map[string]string{"baseUrl": "javascript:alert(1)"})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest || listURL(host, token) != external+"/s/"+token {
		t.Fatal("invalid address replaced saved configuration")
	}
	req := httptest.NewRequest("PUT", route, nil)
	req.Header.Set("Origin", "https://other.example.com")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin update: %d", w.Code)
	}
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
	readJSON(liveRequest(t, nextHost, cookies, "GET", route, nil), &settings)
	if settings.BaseURL != external || listURL(nextHost, token) != external+"/s/"+token {
		t.Fatal("share address did not survive restart")
	}
	readJSON(liveRequest(t, nextHost, cookies, "PUT", route, map[string]string{"baseUrl": ""}), &settings)
	if settings.BaseURL != "" || listURL(nextHost, token) != "/s/"+token {
		t.Fatal("clearing share address did not restore relative links")
	}
	res = liveRequest(t, nextHost, nil, "GET", "/api/public/shares/"+token+"/raw", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("existing share access broken by address changes: %d", res.StatusCode)
	}
}
