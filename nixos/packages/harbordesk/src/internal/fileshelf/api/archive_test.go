package api

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func createTestZip(t *testing.T, dst string, entries []struct {
	name string
	body string
	dir  bool
}) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
		if e.dir {
			hdr.SetMode(os.ModeDir | 0o755)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if !e.dir && e.body != "" {
			if _, err := w.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func createTestTarGz(t *testing.T, dst string, entries []struct {
	name string
	body string
	dir  bool
}) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:    e.name,
			ModTime: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		}
		if e.dir {
			hdr.Typeflag = tar.TypeDir
			hdr.Mode = 0o755
		} else {
			hdr.Typeflag = tar.TypeReg
			hdr.Mode = 0o644
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if !e.dir && e.body != "" {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveListEndpoints(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("alice", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	mountDir := t.TempDir()
	m, err := s.DB.CreateMount("data", "data", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	router := s.Router()

	// Unauthenticated must be 401.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/files/archive/list?mountId="+itoa64(m.ID)+"&path=sample.zip", nil)
	unauthW := httptest.NewRecorder()
	router.ServeHTTP(unauthW, unauthReq)
	if unauthW.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated got %d, want 401", unauthW.Code)
	}

	// Build test archives.
	createTestZip(t, filepath.Join(mountDir, "sample.zip"), []struct {
		name string
		body string
		dir  bool
	}{
		{name: "docs/", dir: true},
		{name: "docs/readme.txt", body: "hello"},
		{name: "../evil.sh", body: "bad"},
		{name: "/abs/secret.txt", body: "nope"},
	})
	createTestTarGz(t, filepath.Join(mountDir, "backup.tar.gz"), []struct {
		name string
		body string
		dir  bool
	}{
		{name: "etc/", dir: true},
		{name: "etc/hosts", body: "127.0.0.1 localhost\n"},
		{name: "a/../../escape", body: "x"},
	})
	bigEntries := make([]struct {
		name string
		body string
		dir  bool
	}, 505)
	for i := range bigEntries {
		bigEntries[i] = struct {
			name string
			body string
			dir  bool
		}{name: fmt.Sprintf("f%04d.txt", i), body: "a"}
	}
	createTestZip(t, filepath.Join(mountDir, "many.zip"), bigEntries)
	if err := os.WriteFile(filepath.Join(mountDir, "notes.rar"), []byte("rar"), 0o644); err != nil {
		t.Fatal(err)
	}

	call := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/files/archive/list?"+query, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}

	// .zip with traversal & absolute path flags
	w := call("mountId=" + itoa64(m.ID) + "&path=sample.zip")
	if w.Code != http.StatusOK {
		t.Fatalf("sample.zip got %d: %s", w.Code, w.Body.String())
	}
	var zipResp archiveListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &zipResp); err != nil {
		t.Fatal(err)
	}
	if zipResp.Format != "zip" || zipResp.Name != "sample.zip" || zipResp.TotalEntries != 4 || zipResp.Truncated {
		t.Fatalf("unexpected zipResp: %+v", zipResp)
	}
	if zipResp.Entries[2].UnsafePath != true || zipResp.Entries[3].UnsafePath != true {
		t.Fatalf("expected unsafePath flags on traversal/absolute entries: %+v", zipResp.Entries)
	}
	if zipResp.Entries[3].Name != "abs/secret.txt" {
		t.Fatalf("expected leading slash stripped, got %q", zipResp.Entries[3].Name)
	}
	if zipResp.TotalSize != int64(len("hello")+len("bad")+len("nope")) {
		t.Fatalf("unexpected totalSize: %d", zipResp.TotalSize)
	}

	// .tar.gz using `mount` query alias
	w = call("mount=" + itoa64(m.ID) + "&path=backup.tar.gz")
	if w.Code != http.StatusOK {
		t.Fatalf("backup.tar.gz got %d: %s", w.Code, w.Body.String())
	}
	var tgzResp archiveListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &tgzResp); err != nil {
		t.Fatal(err)
	}
	if tgzResp.Format != "tar.gz" || tgzResp.TotalEntries != 3 || !tgzResp.Entries[2].UnsafePath {
		t.Fatalf("unexpected tgzResp: %+v", tgzResp)
	}

	// Truncation at 500 entries
	w = call("mountId=" + itoa64(m.ID) + "&path=many.zip")
	if w.Code != http.StatusOK {
		t.Fatalf("many.zip got %d: %s", w.Code, w.Body.String())
	}
	var manyResp archiveListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &manyResp); err != nil {
		t.Fatal(err)
	}
	if !manyResp.Truncated || len(manyResp.Entries) != maxArchiveListEntries || manyResp.TotalEntries != 505 {
		t.Fatalf("unexpected truncation response: truncated=%v len=%d total=%d", manyResp.Truncated, len(manyResp.Entries), manyResp.TotalEntries)
	}

	// Unsupported extension -> 400
	w = call("mountId=" + itoa64(m.ID) + "&path=notes.rar")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unsupported ext got %d, want 400 (%s)", w.Code, w.Body.String())
	}
}
