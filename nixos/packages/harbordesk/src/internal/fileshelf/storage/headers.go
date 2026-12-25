package storage

import (
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

// SetDownloadHeaders keeps user-controlled documents from becoming application
// pages. Media and PDF previews retain their normal inline responses.
func SetDownloadHeaders(w http.ResponseWriter, name, contentType string, download bool) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if contentType == "" {
		contentType = mime.TypeByExtension(filepath.Ext(name))
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch strings.ToLower(mediaType) {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml":
		download = true
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; base-uri 'none'; form-action 'none'")
	case "":
		// An extensionless stream may be sniffed as HTML by its server.
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; base-uri 'none'; form-action 'none'")
	}
	if download {
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	}
}
