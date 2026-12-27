package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/store"
)

func TestShareTokenEntropyAndPreUnlockRedaction(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("owner", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	mountDir := t.TempDir()
	filePath := filepath.Join(mountDir, "secret.pdf")
	if err := os.WriteFile(filePath, []byte("top-secret-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := s.DB.CreateMount("docs", "docs", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// Create password-protected share.
	body := `{"mountId":` + itoa64(m.ID) + `,"path":"secret.pdf","password":"pw123","expireHours":24}`
	r := httptest.NewRequest(http.MethodPost, "/api/shares", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("create share: %d %s", w.Code, w.Body.String())
	}
	var created struct {
		Share store.Share `json:"share"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Share.Token) != 32 {
		t.Fatalf("share token len = %d, want 32 (16 bytes hex)", len(created.Share.Token))
	}

	// Unauthenticated pre-unlock info must redact internal fields.
	infoReq := httptest.NewRequest(http.MethodGet, "/api/public/shares/"+created.Share.Token+"/", nil)
	infoW := httptest.NewRecorder()
	s.Router().ServeHTTP(infoW, infoReq)
	if infoW.Code != http.StatusOK {
		t.Fatalf("share info: %d %s", infoW.Code, infoW.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(infoW.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if unlocked, _ := raw["unlocked"].(bool); unlocked {
		t.Fatal("expected unlocked=false")
	}
	for _, forbidden := range []string{"size", "kind", "ext", "mountKind", "redirect302"} {
		if _, exists := raw[forbidden]; exists {
			t.Fatalf("pre-unlock response leaked top-level field %q: %v", forbidden, raw)
		}
	}
	shareMap, ok := raw["share"].(map[string]any)
	if !ok {
		t.Fatalf("missing share map: %v", raw)
	}
	for _, forbidden := range []string{"relPath", "mountId", "userId", "id", "views"} {
		if _, exists := shareMap[forbidden]; exists {
			t.Fatalf("pre-unlock response leaked share field %q: %v", forbidden, shareMap)
		}
	}
	if shareMap["hasPassword"] != true || shareMap["name"] != "secret.pdf" {
		t.Fatalf("missing expected minimal metadata: %v", shareMap)
	}

	// Unlock cookie Path must be scoped to /api/public/shares/<token>.
	unlockReq := httptest.NewRequest(http.MethodPost, "/api/public/shares/"+created.Share.Token+"/unlock", strings.NewReader(`{"password":"pw123"}`))
	unlockW := httptest.NewRecorder()
	s.Router().ServeHTTP(unlockW, unlockReq)
	if unlockW.Code != http.StatusOK {
		t.Fatalf("unlock share: %d %s", unlockW.Code, unlockW.Body.String())
	}
	wantPath := "/api/public/shares/" + created.Share.Token
	foundScoped := false
	for _, c := range unlockW.Result().Cookies() {
		if c.Name == shareUnlockCookie(created.Share.Token) {
			if c.Path != wantPath {
				t.Fatalf("share cookie Path = %q, want %q", c.Path, wantPath)
			}
			foundScoped = true
		}
	}
	if !foundScoped {
		t.Fatal("missing share unlock cookie")
	}
}

func TestEmptyTrashReturnsProperHTTPStatus(t *testing.T) {
	s := fileTestServer(t)
	admin, err := s.DB.CreateUser("admin", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	roMount, err := s.DB.CreateMount("ro", "ro", t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.AddTrashItem(&store.TrashItem{
		MountID:      roMount.ID,
		OriginalPath: "a.txt",
		TrashRelPath: "uuid-ro",
		Name:         "a.txt",
		DeletedBy:    admin.ID,
	}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodDelete, "/api/trash", nil)
	ctx := context.WithValue(r.Context(), ctxUserKey, admin)
	ctx = context.WithValue(ctx, ctxAccessKey, s.Auth.AccessFor(admin))
	w := httptest.NewRecorder()
	s.handleEmptyTrash(w, r.WithContext(ctx))
	if w.Code != http.StatusForbidden {
		t.Fatalf("handleEmptyTrash got %d, want 403: %s", w.Code, w.Body.String())
	}
}

func TestUploadChunkReverifiesWritePermission(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("user", "hash", "user")
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.DB.CreateMount("data", "data", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.SetPermission(u.ID, m.ID, "", auth.LevelRW); err != nil {
		t.Fatal(err)
	}
	sess, _, err := s.Uploads.Init(u.ID, m.ID, m.Path, "test.bin", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	// Revoke write permission after session creation.
	if err := s.DB.SetPermission(u.ID, m.ID, "", auth.LevelRO); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPut, "/api/upload/chunk/"+sess.ID+"/0", strings.NewReader("abc"))
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	s.Router().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after write revocation, got %d: %s", w.Code, w.Body.String())
	}
}

func itoa64(v int64) string {
	var b [20]byte
	i := len(b)
	if v == 0 {
		return "0"
	}
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}
