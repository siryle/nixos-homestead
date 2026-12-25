package httpx

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
)

// WriteJSON encodes payload as UTF-8 JSON with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("httpx: write JSON response failed: %v", err)
	}
}

// WriteError encodes an error message as {"error": msg}.
func WriteError(w http.ResponseWriter, status int, msg string) {
	WriteJSON(w, status, map[string]string{"error": msg})
}

// SameOriginOK verifies that an Origin header matches the request Host
// with an http/https scheme and no userinfo component.
func SameOriginOK(origin, host string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" || host == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.User != nil {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

// CSVSafe neutralizes spreadsheet formula injection in CSV cell values.
func CSVSafe(s string) string {
	if s == "" {
		return ""
	}
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if trimmed != "" {
		switch trimmed[0] {
		case '=', '+', '-', '@':
			return "'" + s
		}
	}
	switch s[0] {
	case '\t', '\r', '\n':
		return "'" + s
	}
	return s
}
