package api

import (
	"net/http"
	"strconv"
	"strings"

	"harbordesk/internal/fileshelf/auth"
	"harbordesk/internal/fileshelf/store"
)

func (s *Server) handleAnalyzeStorage(w http.ResponseWriter, r *http.Request) {
	rawMountID := strings.TrimSpace(r.URL.Query().Get("mountId"))
	var mountID int64
	if rawMountID != "" {
		parsed, err := strconv.ParseInt(rawMountID, 10, 64)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "无效的 mountId 参数")
			return
		}
		mountID = parsed
	}

	u := currentUser(r)
	access := currentAccess(r)
	isAdmin := u != nil && u.Role == "admin"

	var allowedMounts []int64 // nil means unrestricted (admin)
	var visible func(mountID int64, relPath string) bool
	if !isAdmin {
		mounts, err := s.DB.ListMounts()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		allowedMounts = make([]int64, 0, len(mounts))
		mountsByID := make(map[int64]*store.Mount, len(mounts))
		var requested *store.Mount
		for i := range mounts {
			m := &mounts[i]
			mountsByID[m.ID] = m
			if m.ID == mountID {
				requested = m
			}
			if access.HasReadableSubtree(m) {
				allowedMounts = append(allowedMounts, m.ID)
			}
		}
		if mountID > 0 {
			if requested == nil {
				writeError(w, http.StatusNotFound, "挂载卷不存在")
				return
			}
			if !access.HasReadableSubtree(requested) {
				writeError(w, http.StatusForbidden, "无权访问该挂载卷")
				return
			}
		}
		visible = func(mID int64, relPath string) bool {
			m := mountsByID[mID]
			if m == nil {
				return false
			}
			return auth.CanRead(access.Level(m, relPath))
		}
	} else if mountID > 0 {
		m, err := s.DB.GetMountByID(mountID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if m == nil {
			writeError(w, http.StatusNotFound, "挂载卷不存在")
			return
		}
	}

	analysis, err := s.Indexer.AnalyzeStorageWithFilter(r.Context(), mountID, allowedMounts, visible)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, analysis)
}
