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
}
