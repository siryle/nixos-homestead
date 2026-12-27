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
	if !isAdmin {
		mounts, err := s.DB.ListMounts()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		allowedMounts = make([]int64, 0, len(mounts))
		var requested *store.Mount
		for i := range mounts {
			m := &mounts[i]
			if m.ID == mountID {
				requested = m
			}
			if auth.CanRead(access.Level(m, "")) {
				allowedMounts = append(allowedMounts, m.ID)
			}
		}
		if mountID > 0 {
			if requested == nil {
				writeError(w, http.StatusNotFound, "挂载卷不存在")
				return
			}
			if !auth.CanRead(access.Level(requested, "")) {
				writeError(w, http.StatusForbidden, "无权访问该挂载卷")
				return
			}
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

	analysis, err := s.Indexer.AnalyzeStorage(r.Context(), mountID, allowedMounts)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, analysis)
}
