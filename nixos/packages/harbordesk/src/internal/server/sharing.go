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
	DropURL string   `json:"dropUrl,omitempty"`
	Domains []string `json:"domains,omitempty"`
	BaseURL string   `json:"baseUrl"`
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
	if err == nil {
		settings.DropURL, err = normalizeShareBaseURL(settings.DropURL)
	}
	return settings, err
}

func (s *Server) initSharing() error {
	doc, err := workspace.NewDocument(s.fsDB.SQL, "sharing", "")
	if err != nil {
		return err
	}
	s.sharingDoc = doc
	s.fsServer.ShareAlert = func(id int64) {
		s.event("分享", "10 分钟内多次解锁失败")
		s.handleEngineAlert("shareExpiry", "warning", fmt.Sprintf("share-unlock:%d", id), "外链分享异常", "10 分钟内有 3 次提取码错误，请检查分享访问记录")
	}
	s.fsServer.DropBaseURL = func() (string, error) {
		settings, err := loadSharingSettings(doc)
		return settings.DropURL, err
	}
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
		settings.DropURL, err = normalizeShareBaseURL(settings.DropURL)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "投递地址格式无效"})
			return
		}
		if len(settings.Domains) > 8 {
			http.Error(w, "最多 8 个备用地址", 400)
			return
		}
		for i, v := range settings.Domains {
			base, e := normalizeShareBaseURL(v)
			if e != nil || base == "" {
				http.Error(w, "备用地址无效", 400)
				return
			}
			settings.Domains[i] = base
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
