package server

import (
	"net/http"
	"path/filepath"

	"harbordesk/internal/stackpier"
)

// Settings routes operate on the engines' live objects and shared database;
// there is no per-component connection, endpoint or login to configure.
func (s *Server) workspaceSettings(w http.ResponseWriter, r *http.Request) {
	section := r.PathValue("section")
	if section == "" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "请按设置分区保存"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"management": map[string]string{"host": s.cfg.Host, "port": s.cfg.Port, "source": "workspace"},
			"identity":   map[string]string{"provider": "HarborDesk", "users": "/api/admin/users"},
			"storage":    map[string]string{"database": filepath.Join(s.cfg.DataDir, "harbordesk.db"), "dataDir": s.cfg.DataDir, "stacksDir": s.cfg.StacksDir},
			"sections":   []string{"management", "sharing", "automation"},
		})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持读取和保存设置"})
		return
	}
	var target http.Handler
	switch section {
	case "sharing":
		s.sharingSettings(w, r)
		return
	case "management":
		s.managementSettings(w, r)
		return
	case "automation":
		if s.spApp != nil {
			target = s.spApp
		}
	default:
		http.NotFound(w, r)
		return
	}
	if target == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "工作台尚未就绪"})
		return
	}
	request := r.Clone(r.Context())
	request.URL.Path, request.URL.RawPath = "/api/settings", ""
	request.Header = r.Header.Clone()
	request.Header.Set("X-StackPier-Request", "1")
	request = stackpier.WithTrustedAuth(request)
	target.ServeHTTP(w, request)
}
