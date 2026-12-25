package httpx

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteJSONAndError(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, 201, map[string]string{"ok": "yes"})
	if rec.Code != 201 {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("unexpected content-type: %q", ct)
	}
	if !strings.Contains(rec.Body.String(), `"ok":"yes"`) {
		t.Fatalf("unexpected body: %q", rec.Body.String())
	}

	errRec := httptest.NewRecorder()
	WriteError(errRec, 403, "denied")
	if errRec.Code != 403 || !strings.Contains(errRec.Body.String(), `"error":"denied"`) {
		t.Fatalf("unexpected error response: %d %q", errRec.Code, errRec.Body.String())
	}
}

func TestSameOriginOK(t *testing.T) {
	cases := []struct {
		origin, host string
		want         bool
	}{
		{"https://nas.local:8090", "nas.local:8090", true},
		{"HTTP://NAS.LOCAL:8090", "nas.local:8090", true},
		{"", "nas.local:8090", false},
		{"javascript://nas.local:8090", "nas.local:8090", false},
		{"https://user@nas.local:8090", "nas.local:8090", false},
		{"https://evil.example", "nas.local:8090", false},
		{"https://nas.local:8090", "", false},
	}
	for _, tc := range cases {
		if got := SameOriginOK(tc.origin, tc.host); got != tc.want {
			t.Errorf("SameOriginOK(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}
}

func TestCSVSafe(t *testing.T) {
	cases := map[string]string{
		"":         "",
		"normal":   "normal",
		"=SUM(A1)": "'=SUM(A1)",
		" +cmd":    "' +cmd",
		"-1+1":     "'-1+1",
		"@calc":    "'@calc",
		"\tcell":   "'\tcell",
		"\rcell":   "'\rcell",
		"\ncell":   "'\ncell",
	}
	for in, want := range cases {
		if got := CSVSafe(in); got != want {
			t.Errorf("CSVSafe(%q) = %q, want %q", in, got, want)
		}
	}
}
