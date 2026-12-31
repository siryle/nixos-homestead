package storage

import (
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

// SetDownloadHeaders keeps user-controlled documents from becoming application
// pages. Only an explicit allowlist of safe raster/media/PDF/plain-text types
// may render inline; all other types (including HTML, SVG, and *+xml) are
// forced to attachment download with a sandbox CSP.
func SetDownloadHeaders(w http.ResponseWriter, name, contentType string, download bool) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if contentType == "" {
		contentType = mime.TypeByExtension(filepath.Ext(name))
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	inlineSafe := false
	switch {
	case mt == "application/pdf",
		mt == "text/plain",
		mt == "image/jpeg",
		mt == "image/png",
		mt == "image/gif",
		mt == "image/webp",
		mt == "image/bmp",
		mt == "image/avif",
		mt == "image/x-icon",
		mt == "image/vnd.microsoft.icon":
		inlineSafe = true
	case strings.HasPrefix(mt, "video/"), strings.HasPrefix(mt, "audio/"):
		inlineSafe = !strings.Contains(mt, "xml") && !strings.Contains(mt, "html")
	}
	if !inlineSafe {
		download = true
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; base-uri 'none'; form-action 'none'")
	}
	if download {
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	}
}
