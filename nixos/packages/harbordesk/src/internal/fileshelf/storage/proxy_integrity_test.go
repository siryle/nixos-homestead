package storage

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProxyIntegrity(t *testing.T) {
	for _, tc := range []struct {
		name, data, cr string
		want           int
	}{{"short", "abc", "", 0}, {"exact", "0123456789", "", 200}, {"partial", "abc", "bytes 0-2/10", 206}, {"shifted range", "abc", "bytes 1-3/10", 502}, {"bad range", "abc", "bytes 0-2/11", 502}} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.cr != "" {
					w.Header().Set("Content-Range", tc.cr)
					w.WriteHeader(206)
				}
				w.(http.Flusher).Flush()
				io.WriteString(w, tc.data)
			}))
			defer upstream.Close()
			m := NewManager()
			m.ProxyHTTP = upstream.Client()
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.cr != "" {
					r.Header.Set("Range", "bytes=0-2")
				}
				m.ServeDownload(w, r, &DownloadTarget{ProxyURL: upstream.URL, Size: 10, Name: "fixture"}, true)
			}))
			defer proxy.Close()
			res, err := proxy.Client().Get(proxy.URL)
			if err != nil {
				if tc.want == 0 {
					return
				}
				t.Fatal(err)
			}
			defer res.Body.Close()
			data, err := io.ReadAll(res.Body)
			if tc.want == 0 {
				if err == nil {
					t.Fatal("silent truncation")
				}
				return
			}
			if err != nil || res.StatusCode != tc.want || tc.want < 300 && string(data) != tc.data {
				t.Fatal(res.StatusCode, err)
			}
		})
	}

	// Open-ended Range capped by CDN and >4GiB proxy range capping.
	if !matchesProxyRange("Bytes=0-", 0, 1023, 5<<30) {
		t.Fatal("expected open-ended Range to allow CDN-capped partial chunk")
	}
	if matchesProxyRange("bytes=0-1, 2-3", 0, 1, 10) {
		t.Fatal("expected multi-range to be rejected")
	}
	if got := capOpenEndedProxyRange("bytes=0-", 5<<30); got != "bytes=0-33554431" {
		t.Fatalf("unexpected capped range for >4GiB file: %q", got)
	}

	// Strict inline allowlist blocks *+xml stored XSS.
	for _, ct := range []string{"application/rdf+xml", "application/xslt+xml", "image/svg+xml", "text/html"} {
		rec := httptest.NewRecorder()
		SetDownloadHeaders(rec, "doc.rdf", ct, false)
		if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("Content-Disposition") == "" {
			t.Fatalf("expected sandbox CSP and attachment disposition for %s", ct)
		}
	}
	recPDF := httptest.NewRecorder()
	SetDownloadHeaders(recPDF, "doc.pdf", "application/pdf", false)
	if recPDF.Header().Get("Content-Disposition") != "" {
		t.Fatalf("expected PDF to remain inline when download=false")
	}
}
