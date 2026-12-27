package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"harbordesk/internal/fileshelf/index"
)

func TestAnalyzeStorageEndpoint(t *testing.T) {
	s := fileTestServer(t)

	admin, err := s.DB.CreateUser("admin", "unused", "admin")
	if err != nil {
		t.Fatal(err)
	}
	reader, err := s.DB.CreateUser("reader", "unused", "user")
	if err != nil {
		t.Fatal(err)
	}

	m1, err := s.DB.CreateMount("media", "media", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := s.DB.CreateMount("secret", "secret", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.SetPermission(reader.ID, m1.ID, "", "ro"); err != nil {
		t.Fatal(err)
	}

	const mib = int64(1 << 20)
	s.Indexer.UpsertMeta(m1.ID, "movies/a.mp4", "a.mp4", false, 4*mib, 100)
	s.Indexer.UpsertMeta(m1.ID, "movies/b.mp4", "b.mp4", false, 4*mib, 101)
	s.Indexer.UpsertMeta(m2.ID, "private/dump.bin", "dump.bin", false, 20*mib, 102)

	adminTok, err := s.Auth.IssueToken(admin, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	readerTok, err := s.Auth.IssueToken(reader, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Unauthenticated -> 401
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/files/storage/analyze", nil)
	unauthRec := httptest.NewRecorder()
	s.Router().ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", unauthRec.Code)
	}

	// 2. Non-admin requesting unreadable mount -> 403
	forbidReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/files/storage/analyze?mountId=%d", m2.ID), nil)
	forbidReq.Header.Set("Authorization", "Bearer "+readerTok)
	forbidRec := httptest.NewRecorder()
	s.Router().ServeHTTP(forbidRec, forbidReq)
	if forbidRec.Code != http.StatusForbidden {
		t.Fatalf("reader mount2 status = %d, want 403 (%s)", forbidRec.Code, forbidRec.Body.String())
	}

	// 3. Non-admin requesting all mounts -> only sees m1
	readerAllReq := httptest.NewRequest(http.MethodGet, "/api/files/storage/analyze", nil)
	readerAllReq.Header.Set("Authorization", "Bearer "+readerTok)
	readerAllRec := httptest.NewRecorder()
	s.Router().ServeHTTP(readerAllRec, readerAllReq)
	if readerAllRec.Code != http.StatusOK {
		t.Fatalf("reader all status = %d (%s)", readerAllRec.Code, readerAllRec.Body.String())
	}
	var readerRes index.StorageAnalysis
	if err := json.Unmarshal(readerAllRec.Body.Bytes(), &readerRes); err != nil {
		t.Fatal(err)
	}
	if readerRes.IndexedFiles != 2 || readerRes.TotalBytes != 8*mib || len(readerRes.DuplicateCandidates) != 1 {
		t.Fatalf("unexpected reader analysis: %+v", readerRes)
	}

	// 4. Admin sees all mounts
	adminAllReq := httptest.NewRequest(http.MethodGet, "/api/files/storage/analyze", nil)
	adminAllReq.Header.Set("Authorization", "Bearer "+adminTok)
	adminAllRec := httptest.NewRecorder()
	s.Router().ServeHTTP(adminAllRec, adminAllReq)
	if adminAllRec.Code != http.StatusOK {
		t.Fatalf("admin all status = %d (%s)", adminAllRec.Code, adminAllRec.Body.String())
	}
	var adminRes index.StorageAnalysis
	if err := json.Unmarshal(adminAllRec.Body.Bytes(), &adminRes); err != nil {
		t.Fatal(err)
	}
	if adminRes.IndexedFiles != 3 || adminRes.TotalBytes != 28*mib {
		t.Fatalf("unexpected admin all analysis: %+v", adminRes)
	}

	// 5. Admin filtered by mountId
	adminM2Req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/files/storage/analyze?mountId=%d", m2.ID), nil)
	adminM2Req.Header.Set("Authorization", "Bearer "+adminTok)
	adminM2Rec := httptest.NewRecorder()
	s.Router().ServeHTTP(adminM2Rec, adminM2Req)
	if adminM2Rec.Code != http.StatusOK {
		t.Fatalf("admin m2 status = %d (%s)", adminM2Rec.Code, adminM2Rec.Body.String())
	}
	var adminM2 index.StorageAnalysis
	if err := json.Unmarshal(adminM2Rec.Body.Bytes(), &adminM2); err != nil {
		t.Fatal(err)
	}
	if adminM2.MountID != m2.ID || adminM2.IndexedFiles != 1 || adminM2.TotalBytes != 20*mib {
		t.Fatalf("unexpected admin m2 analysis: %+v", adminM2)
	}

	// 6. Invalid mountId -> 400
	badReq := httptest.NewRequest(http.MethodGet, "/api/files/storage/analyze?mountId=-5", nil)
	badReq.Header.Set("Authorization", "Bearer "+adminTok)
	badRec := httptest.NewRecorder()
	s.Router().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("bad mountId status = %d, want 400", badRec.Code)
	}
}
