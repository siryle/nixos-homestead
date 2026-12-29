package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"harbordesk/internal/fileshelf/auth"
)

func TestTOTPReenrollAndAdminSelfResetGuards(t *testing.T) {
	s := fileTestServer(t)
	hash, err := auth.HashPassword("admin-pass-123")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := s.DB.CreateUser("admin", hash, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.SetUserTOTP(admin.ID, true, "dummy-enc", "[]"); err != nil {
		t.Fatal(err)
	}
	adminFresh, err := s.DB.GetUserByID(admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(adminFresh, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: auth.CookieName, Value: tok}

	// Setup and Enable must reject re-enroll when TOTP is already enabled.
	for _, ep := range []struct {
		path string
		body map[string]string
	}{
		{"/api/auth/totp/setup", map[string]string{}},
		{"/api/auth/totp/enable", map[string]string{"password": "admin-pass-123", "code": "123456"}},
	} {
		raw, _ := json.Marshal(ep.body)
		req := httptest.NewRequest(http.MethodPost, ep.path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.Router().ServeHTTP(w, req)
		if w.Code != http.StatusConflict {
			t.Fatalf("%s status = %d, want 409 (%s)", ep.path, w.Code, w.Body.String())
		}
	}

	// Admin resetting own TOTP via admin endpoint must be rejected.
	selfReq := httptest.NewRequest(http.MethodPost, "/api/admin/users/"+strconv.FormatInt(admin.ID, 10)+"/totp/reset", bytes.NewReader([]byte("{}")))
	selfReq.Header.Set("Content-Type", "application/json")
	selfReq.AddCookie(cookie)
	selfW := httptest.NewRecorder()
	s.Router().ServeHTTP(selfW, selfReq)
	if selfW.Code != http.StatusBadRequest {
		t.Fatalf("self admin totp reset status = %d, want 400 (%s)", selfW.Code, selfW.Body.String())
	}

	// Admin resetting another user's TOTP succeeds.
	u2, err := s.DB.CreateUser("member", hash, "user")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.SetUserTOTP(u2.ID, true, "dummy-enc-2", "[]"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.CreateWebDAVAppPasswordLimited(u2.ID, "mac", "hash-mac", 10); err != nil {
		t.Fatal(err)
	}
	otherReq := httptest.NewRequest(http.MethodPost, "/api/admin/users/"+strconv.FormatInt(u2.ID, 10)+"/totp/reset", bytes.NewReader([]byte("{}")))
	otherReq.Header.Set("Content-Type", "application/json")
	otherReq.AddCookie(cookie)
	otherW := httptest.NewRecorder()
	s.Router().ServeHTTP(otherW, otherReq)
	if otherW.Code != http.StatusOK {
		t.Fatalf("other user admin totp reset status = %d, want 200 (%s)", otherW.Code, otherW.Body.String())
	}
	after, err := s.DB.GetUserByID(u2.ID)
	if err != nil || after == nil || after.TOTPEnabled {
		t.Fatalf("expected member TOTP disabled after admin reset, got %+v %v", after, err)
	}
	if pws, err := s.DB.ListWebDAVAppPasswords(u2.ID); err != nil || len(pws) != 0 {
		t.Fatalf("expected member WebDAV app passwords revoked on admin TOTP reset, got %+v %v", pws, err)
	}
}
