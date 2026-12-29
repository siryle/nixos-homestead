package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"harbordesk/internal/httpx"
	"harbordesk/internal/syshelper"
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
				if settings.RunningPort != settings.HTTPPort && workspace.ValidateHTTPPort(settings.RunningPort) == nil && os.Getenv("HD_MANAGED_FIREWALL") == "1" {
					s.previousManagementPort = settings.RunningPort
				}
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

// ManagementPortReady checks the root-owned acknowledgement for this server instance.
func ManagementPortReady(port, pid int, after time.Time) bool {
	if pid <= 0 {
		return false
	}
	file, err := os.Open(syshelper.MacvlanPortsFile)
	if err != nil {
		return false
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil || st.ModTime().Before(after) {
		return false
	}
	want := fmt.Sprintf("%d %d", port, pid)
	sc := bufio.NewScanner(file)
	for sc.Scan() {
		if sc.Text() == want {
			return true
		}
	}
	return false
}

func (s *Server) restoreRunningPort(port int) error {
	data, _ := json.Marshal(workspace.ManagementSettings{HTTPPort: port, RunningPort: port})
	if err := s.managementDoc.Save(data); err != nil {
		return fmt.Errorf("回退端口设置失败：%w", err)
	}
	s.managementPort = port
	return nil
}

// Keep the old listener alive until the trusted-interface firewall has
// acknowledged our reserved listener. A previous process cannot acknowledge it.
func waitManagementPort(ctx context.Context, port int, started time.Time) error {
	if os.Getenv("HD_MANAGED_FIREWALL") != "1" {
		return nil
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			if ManagementPortReady(port, os.Getpid(), started) {
				return nil
			}
		}
	}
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
	if s.restarting || s.managementDoc == nil {
		s.managementMu.Unlock()
		writeJSON(w, 409, map[string]string{"error": "工作台正在重启或尚未就绪"})
		return
	}
	targetPort := s.managementPort
	if err := s.validateManagementPort(targetPort); err != nil {
		s.managementMu.Unlock()
		writeJSON(w, 409, map[string]string{"error": err.Error()})
		return
	}
	s.restarting = true
	s.managementMu.Unlock()

	var listener net.Listener
	if strconv.Itoa(targetPort) != s.cfg.Port {
		started := time.Now()
		var err error
		listener, err = net.Listen("tcp", net.JoinHostPort(s.cfg.Host, strconv.Itoa(targetPort)))
		if err != nil {
			s.managementMu.Lock()
			s.restarting = false
			s.managementMu.Unlock()
			writeJSON(w, 409, map[string]string{"error": fmt.Sprintf("端口已被占用或无法监听，原端口保持运行，可稍后重试：%v", err)})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err = waitManagementPort(ctx, targetPort, started); err != nil {
			listener.Close()
			err = fmt.Errorf("未确认防火墙已放行新端口：%w", err)
			running, _ := strconv.Atoi(s.cfg.Port)
			s.managementMu.Lock()
			err = errors.Join(err, s.restoreRunningPort(running))
			s.restarting = false
			s.managementMu.Unlock()
			writeJSON(w, 409, map[string]string{"error": fmt.Sprintf("新端口无法使用，已取消重启，当前工作台继续运行：%v", err)})
			return
		}
	}
	s.managementMu.Lock()
	view := s.managementView()
	s.managementMu.Unlock()
	writeJSON(w, http.StatusAccepted, view)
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
