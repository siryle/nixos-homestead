package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"

	"harbordesk/internal/httpx"
	"harbordesk/internal/workspace"
)

func (s *Server) initManagement() error {
	doc, err := workspace.NewDocument(s.fsDB.SQL, "management", "")
	if err != nil {
		return err
	}
	s.managementDoc = doc
	var savedPort int
	data, err := doc.Load()
	if err == nil {
		settings, decErr := workspace.DecodeManagement(data)
		if decErr != nil {
			if !s.cfg.HTTPPortOverride {
				return decErr
			}
		} else {
			savedPort = settings.HTTPPort
			if !s.cfg.HTTPPortOverride {
				s.cfg.Port = strconv.Itoa(settings.HTTPPort)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	port, err := strconv.Atoi(s.cfg.Port)
	if err != nil {
		return fmt.Errorf("HTTP 管理端口无效")
	}
	if err := workspace.ValidateHTTPPort(port); err != nil {
		return err
	}
	persistedPort := port
	if s.cfg.HTTPPortOverride && savedPort != 0 {
		persistedPort = savedPort
	}
	s.managementPort = persistedPort
	data, _ = json.Marshal(workspace.ManagementSettings{HTTPPort: persistedPort, RunningPort: port})
	return doc.Save(data)
}

func (s *Server) HTTPAddress() string { return net.JoinHostPort(s.cfg.Host, s.cfg.Port) }

func (s *Server) validateManagementPort(port int) error {
	return workspace.ValidateHTTPPort(port)
}

func (s *Server) managementSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && !managementOriginOK(r) {
		writeJSON(w, 403, map[string]string{"error": "不允许跨来源修改工作台设置"})
		return
	}
	s.managementMu.Lock()
	defer s.managementMu.Unlock()
	if s.managementDoc == nil {
		writeJSON(w, 503, map[string]string{"error": "管理端口配置尚未就绪"})
		return
	}
	if r.Method == http.MethodPut {
		if s.restarting {
			writeJSON(w, 409, map[string]string{"error": "工作台正在重启，请稍后再保存"})
			return
		}
		var settings workspace.ManagementSettings
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&settings); err != nil {
			writeJSON(w, 400, map[string]string{"error": "管理端口参数无效"})
			return
		}
		if err := s.validateManagementPort(settings.HTTPPort); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if strconv.Itoa(settings.HTTPPort) != s.cfg.Port {
			listener, err := net.Listen("tcp", net.JoinHostPort(s.cfg.Host, strconv.Itoa(settings.HTTPPort)))
			if err != nil {
				writeJSON(w, 409, map[string]string{"error": fmt.Sprintf("HTTP 管理端口 %d 无法使用：%v", settings.HTTPPort, err)})
				return
			}
			listener.Close()
		}
		settings.RunningPort, _ = strconv.Atoi(s.cfg.Port)
		data, _ := json.Marshal(settings)
		if err := s.managementDoc.Save(data); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.managementPort = settings.HTTPPort
	} else if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, 200, s.managementView())
}

// Caller holds managementMu.
func (s *Server) managementView() map[string]any {
	running, _ := strconv.Atoi(s.cfg.Port)
	return map[string]any{"httpPort": s.managementPort, "runningPort": running, "host": s.cfg.Host, "restartRequired": s.managementPort != running, "instanceId": s.instanceID}
}

func (s *Server) restartWorkbench(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !managementOriginOK(r) {
		writeJSON(w, 403, map[string]string{"error": "不允许跨来源重启工作台"})
		return
	}
	var payload struct {
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&payload); err != nil || payload.Confirm != "RESTART" {
		writeJSON(w, 400, map[string]string{"error": "请确认重启工作台"})
		return
	}
	s.managementMu.Lock()
	defer s.managementMu.Unlock()
	if s.restarting || s.managementDoc == nil {
		writeJSON(w, 409, map[string]string{"error": "工作台正在重启或尚未就绪"})
		return
	}
	if err := s.validateManagementPort(s.managementPort); err != nil {
		writeJSON(w, 409, map[string]string{"error": err.Error()})
		return
	}
	var listener net.Listener
	if strconv.Itoa(s.managementPort) != s.cfg.Port {
		var err error
		listener, err = net.Listen("tcp", net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.managementPort)))
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": fmt.Sprintf("新端口无法使用，已取消重启，当前工作台继续运行：%v", err)})
			return
		}
	}
	s.restarting = true
	writeJSON(w, http.StatusAccepted, s.managementView())
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	// Reserve the new listener before closing the old one. Run owns the handoff.
	s.restartRequests <- listener
}

func managementOriginOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	return httpx.SameOriginOK(origin, r.Host)
}
