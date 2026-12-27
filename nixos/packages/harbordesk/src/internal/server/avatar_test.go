package server

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"testing"
	"time"

	fsauth "harbordesk/internal/fileshelf/auth"
)

func TestWorkspaceAvatarUploadGetDelete(t *testing.T) {
	_, host, cookies := liveTestServer(t)

	// Unauthenticated must be 401.
	res := liveRequest(t, host, nil, "GET", "/api/harbordesk/avatar", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", res.StatusCode)
	}

	// Reject non-image (SVG/text).
	res = liveRequest(t, host, cookies, "POST", "/api/harbordesk/avatar", map[string]string{
		"dataUrl": "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte("<svg/>")),
	})
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for svg, got %d", res.StatusCode)
	}

	// Minimal valid 1x1 PNG.
	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=")
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "avatar.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(pngBytes); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()

	req, _ := http.NewRequest("POST", host.URL+"/api/harbordesk/avatar", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("upload failed: %d", res.StatusCode)
	}

	// Read avatar back.
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/avatar", nil)
	got, _ := io.ReadAll(res.Body)
	ct := res.Header.Get("Content-Type")
	res.Body.Close()
	if res.StatusCode != http.StatusOK || ct != "image/png" || !bytes.Equal(got, pngBytes) {
		t.Fatalf("unexpected avatar: status=%d ct=%q len=%d", res.StatusCode, ct, len(got))
	}

	// Delete avatar.
	res = liveRequest(t, host, cookies, "DELETE", "/api/harbordesk/avatar", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete failed: %d", res.StatusCode)
	}
	res = liveRequest(t, host, cookies, "GET", "/api/harbordesk/avatar", nil)
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", res.StatusCode)
	}
}

func TestWorkspaceAvatarAccessControl(t *testing.T) {
	app, host, adminCookies := liveTestServer(t)
	alice, err := app.fsDB.CreateUser("alice", "unused", "user")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := app.fsDB.CreateUser("bob", "unused", "user")
	if err != nil {
		t.Fatal(err)
	}
	aliceTok, err := app.fsServer.Auth.IssueToken(alice, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	aliceCookies := []*http.Cookie{{Name: fsauth.CookieName, Value: aliceTok}}

	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=")
	res := liveRequest(t, host, aliceCookies, "POST", "/api/harbordesk/avatar", map[string]string{
		"dataUrl": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	})
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("alice upload failed: %d", res.StatusCode)
	}

	// Self can read.
	res = liveRequest(t, host, aliceCookies, "GET", "/api/harbordesk/avatar/"+strconv.FormatInt(alice.ID, 10), nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("alice self read failed: %d", res.StatusCode)
	}
	// Admin can read.
	res = liveRequest(t, host, adminCookies, "GET", "/api/harbordesk/avatar/"+strconv.FormatInt(alice.ID, 10), nil)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("admin read alice avatar failed: %d", res.StatusCode)
	}
	// Another regular user (bob) must be forbidden.
	bobTok, err := app.fsServer.Auth.IssueToken(bob, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	bobCookies := []*http.Cookie{{Name: fsauth.CookieName, Value: bobTok}}
	res = liveRequest(t, host, bobCookies, "GET", "/api/harbordesk/avatar/"+strconv.FormatInt(alice.ID, 10), nil)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("bob reading alice avatar got %d, want 403", res.StatusCode)
	}
}
