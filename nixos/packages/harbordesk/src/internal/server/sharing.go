package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"harbordesk/internal/workspace"
)

type sharingSettings struct {
	BaseURL string `json:"baseUrl"`
}

func normalizeShareBaseURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	invalid := fmt.Errorf("请填写完整的 HTTP 或 HTTPS 地址（可含端口），不含路径、账号、查询参数或片段")
	if len(value) > 2048 || strings.ContainsAny(value, "\\ \t\r\n") {
		return "", invalid
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(value, "#") || strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("外网分享端口必须在 1–65535 之间")
		}
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

func loadSharingSettings(doc *workspace.Document) (sharingSettings, error) {
	var settings sharingSettings
	data, err := doc.Load()
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return settings, err
	}
	settings.BaseURL, err = normalizeShareBaseURL(settings.BaseURL)
	return settings, err
}

func (s *Server) initSharing() error {
	doc, err := workspace.NewDocument(s.fsDB.SQL, "sharing", "")
	if err != nil {
		return err
	}
	s.sharingDoc = doc
	s.fsServer.ShareBaseURL = func() (string, error) {
		settings, err := loadSharingSettings(doc)
		return settings.BaseURL, err
	}
	return nil
}

func (s *Server) sharingSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPut && !managementOriginOK(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "不允许跨来源修改工作台设置"})
		return
	}
	if s.sharingDoc == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "分享地址配置尚未就绪"})
		return
	}
	var settings sharingSettings
	if r.Method == http.MethodPut {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&settings); err != nil || decoder.Decode(new(any)) != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "分享地址参数无效"})
			return
		}
		var err error
		settings.BaseURL, err = normalizeShareBaseURL(settings.BaseURL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		data, _ := json.Marshal(settings)
		if err := s.sharingDoc.Save(data); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	} else {
		var err error
		settings, err = loadSharingSettings(s.sharingDoc)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, settings)
}
