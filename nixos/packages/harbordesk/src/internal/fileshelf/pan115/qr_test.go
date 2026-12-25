package pan115

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQRStartRejectsInvalidImageResponses(t *testing.T) {
	var valid bytes.Buffer
	if err := png.Encode(&valid, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		wantError bool
	}{
		{"upstream error", 502, "bad gateway", true},
		{"error page", 200, "<html>please retry</html>", true},
		{"oversized", 200, strings.Repeat("x", (1<<20)+1), true},
		{"PNG", 200, valid.String(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/token/") {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"state":true,"code":0,"data":{"uid":"test","time":123,"sign":"test-sign"}}`))
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			m := NewQRManager()
			m.qrURL = server.URL
			session, err := m.Start(context.Background(), "web")
			if (err != nil) != tc.wantError {
				t.Fatalf("error = %v, want error %v", err, tc.wantError)
			}
			if tc.wantError && len(m.sessions) != 0 {
				t.Fatal("invalid image created a login session")
			}
			if !tc.wantError && !strings.HasPrefix(session.QRBase64, "data:image/png;base64,") {
				t.Fatal("missing PNG data URL")
			}
		})
	}
}
