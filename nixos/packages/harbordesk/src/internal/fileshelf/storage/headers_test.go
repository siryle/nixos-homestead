package storage

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type testReadSeekCloser struct{ *bytes.Reader }

func (testReadSeekCloser) Close() error { return nil }

func TestRawActiveDocumentsAreIsolatedAcrossStorageKinds(t *testing.T) {
	for _, name := range []string{"page.html", "image.svg", "page.xhtml", "extensionless"} {
		for _, source := range []string{"local", "smb", "proxy"} {
			t.Run(name+"/"+source, func(t *testing.T) {
				data := []byte("<!DOCTYPE html><title>untrusted document</title>")
				m := NewManager()
				target := &DownloadTarget{Name: name, Size: int64(len(data))}
				switch source {
				case "local":
					target.LocalPath = filepath.Join(t.TempDir(), name)
					if err := os.WriteFile(target.LocalPath, data, 0600); err != nil {
						t.Fatal(err)
					}
				case "smb":
					target.Stream = testReadSeekCloser{bytes.NewReader(data)}
				case "proxy":
					upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Content-Type", "text/html")
						w.Write(data)
					}))
					defer upstream.Close()
					target.ProxyURL = upstream.URL
				}
				w := httptest.NewRecorder()
				m.ServeDownload(w, httptest.NewRequest("GET", "/raw", nil), target, false)
				if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
					t.Fatalf("unsafe document response: %d %v", w.Code, w.Header())
				}
				if name != "extensionless" && !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") {
					t.Fatal("active document was not forced to download")
				}
			})
		}
	}
}

func TestPDFAndMediaKeepInlineRangeResponses(t *testing.T) {
	for _, name := range []string{"document.pdf", "image.png", "movie.mp4"} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/raw", nil)
			r.Header.Set("Range", "bytes=0-2")
			NewManager().ServeDownload(w, r, &DownloadTarget{Name: name, Stream: testReadSeekCloser{bytes.NewReader([]byte("preview"))}}, false)
			if w.Code != 206 || w.Body.String() != "pre" || w.Header().Get("Content-Disposition") != "" || w.Header().Get("Content-Security-Policy") != "" {
				t.Fatalf("preview changed: %d %v %q", w.Code, w.Header(), w.Body.String())
			}
		})
	}
}
