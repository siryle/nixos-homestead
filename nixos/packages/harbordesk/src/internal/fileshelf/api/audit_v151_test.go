package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"harbordesk/internal/fileshelf/pan115"
	"harbordesk/internal/fileshelf/store"
)

func TestAuditV151EmptySlicesAndExtractCleanup(t *testing.T) {
	s := fileTestServer(t)
	u, err := s.DB.CreateUser("admin", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	mountDir := t.TempDir()
	m, err := s.DB.CreateMount("local", "local", mountDir, false)
	if err != nil {
		t.Fatal(err)
	}
	router := s.Router()

	// handleListTrash must return [] instead of null when empty.
	req := httptest.NewRequest(http.MethodGet, "/api/trash", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("trash list got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"items":null`) || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("expected non-nil empty JSON array for trash items, got %s", w.Body.String())
	}

	// handleAdmin115Dirs must return [] instead of null when no subdirs exist.
	mock115 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":true,"count":1,"data":[{"fid":"1","pid":"0","n":"onlyfile.txt","fc":"1","fs":10,"pc":"pc1"}]}`))
	}))
	defer mock115.Close()
	s.Storage.Pan115 = pan115.NewClientWithEndpoints(mock115.URL, mock115.URL, mock115.URL)

	req = httptest.NewRequest(http.MethodPost, "/api/admin/115/dirs", strings.NewReader(`{"cookie":"UID=1_A1_1; CID=1; SEID=1","cid":"0"}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("115 dirs got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"dirs":null`) || !strings.Contains(w.Body.String(), `"dirs":[]`) {
		t.Fatalf("expected non-nil empty JSON array for 115 dirs, got %s", w.Body.String())
	}

	// handleExtract must remove newly created destDir on extraction error.
	badZip := filepath.Join(mountDir, "broken.zip")
	if err := os.WriteFile(badZip, []byte("not a valid zip file"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `{"mountId":` + itoa64(m.ID) + `,"path":"broken.zip"}`
	req = httptest.NewRequest(http.MethodPost, "/api/files/extract", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("extract got %d: %s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list := s.Tasks.ListForUser(u.ID, true)
		if len(list) > 0 && (list[0].Status == "failed" || list[0].Status == "error" || list[0].Status == "done") {
			if list[0].Status == "done" {
				t.Fatal("expected corrupt archive extraction to fail")
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(mountDir, "broken")); !os.IsNotExist(err) {
		t.Fatalf("expected failed extract destDir to be removed, stat err=%v", err)
	}
}

func TestRemoteArchiveListStreamsAndCleansTempFile(t *testing.T) {
	s := fileTestServer(t)
	tmpDir := t.TempDir()
	s.Cfg.UploadTmpDir = tmpDir

	u, err := s.DB.CreateUser("admin", "hash", "admin")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.Auth.IssueToken(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	f, _ := zw.Create("docs/hello.txt")
	_, _ = f.Write([]byte("hi"))
	_ = zw.Close()

	var tgzBuf bytes.Buffer
	gw := gzip.NewWriter(&tgzBuf)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{Name: "a/b.txt", Mode: 0o644, Size: 2})
	_, _ = tw.Write([]byte("ok"))
	_ = tw.Close()
	_ = gw.Close()

	var dlServer *httptest.Server
	dlServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open/ufile/files":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"state": true,
				"count": 2,
				"data": []map[string]any{
					{"fid": "10", "pid": "0", "n": "remote.zip", "fc": "1", "fs": zipBuf.Len(), "pc": "pczip"},
					{"fid": "11", "pid": "0", "n": "remote.tar.gz", "fc": "1", "fs": tgzBuf.Len(), "pc": "pctgz"},
				},
			})
		case "/open/ufile/downurl":
			_ = r.ParseForm()
			pc := r.FormValue("pick_code")
			target := dlServer.URL + "/dl/zip"
			if pc == "pctgz" {
				target = dlServer.URL + "/dl/tgz"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"state": true,
				"data":  map[string]any{"url": target},
			})
		case "/dl/zip":
			w.Header().Set("Content-Length", itoa64(int64(zipBuf.Len())))
			_, _ = w.Write(zipBuf.Bytes())
		case "/dl/tgz":
			w.Header().Set("Content-Length", itoa64(int64(tgzBuf.Len())))
			_, _ = w.Write(tgzBuf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer dlServer.Close()

	s.Storage.Pan115 = pan115.NewClientWithEndpoints(dlServer.URL, dlServer.URL, dlServer.URL)
	cfgJSON, _ := json.Marshal(store.MountConfig115{Cookie: "oauth-token-123", RootCID: "0"})
	m, err := s.DB.CreateMountWithKind("cloud", "cloud", store.MountKind115, "115://cloud/0", string(cfgJSON), true)
	if err != nil {
		t.Fatal(err)
	}
	router := s.Router()

	for _, tc := range []struct {
		name   string
		format string
		entry  string
	}{
		{"remote.zip", "zip", "docs/hello.txt"},
		{"remote.tar.gz", "tar.gz", "a/b.txt"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/files/archive/list?mountId="+itoa64(m.ID)+"&path="+tc.name, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s got %d: %s", tc.name, w.Code, w.Body.String())
		}
		var resp archiveListResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Format != tc.format || resp.TotalEntries != 1 || resp.Entries[0].Name != tc.entry {
			t.Fatalf("unexpected resp for %s: %+v", tc.name, resp)
		}
	}

	leftovers, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("expected temp archive files cleaned up, found %d", len(leftovers))
	}
}
