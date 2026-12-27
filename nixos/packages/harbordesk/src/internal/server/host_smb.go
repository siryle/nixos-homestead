package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path"
	"strings"

	"harbordesk/internal/syshelper"
)

func (s *Server) handleHostSMB(w http.ResponseWriter, r *http.Request) {
	sub := strings.TrimPrefix(r.URL.Path, "/api/host/smb")
	sub = strings.TrimPrefix(sub, "/")
	hm := s.hostMgr()
	actor := s.hostActor(r)

	switch sub {
	case "", "status":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			out := hm.demoSMB
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var status syshelper.SMBStatus
		var helperErr error
		if hm.helper.SocketExists() {
			if err := hm.helper.Call(r.Context(), "smb.status", actor, nil, &status); err == nil {
				status.HostAddress = s.preferredHostIP(r)
				writeJSON(w, http.StatusOK, status)
				return
			} else {
				log.Printf("[host/smb] smb.status call failed: %v", err)
				helperErr = err
			}
		}
		// Read-only fallback directly from host smb.conf
		status = readOnlySMBStatus()
		if helperErr != nil {
			status.Notice = fmt.Sprintf("harbordesk-syshelper 调用失败：%v（当前仅展示只读 smb.conf 内容）", helperErr)
		}
		status.HostAddress = s.preferredHostIP(r)
		writeJSON(w, http.StatusOK, status)

	case "shares":
		if r.Method != http.MethodPost && r.Method != http.MethodPut {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST / PUT"})
			return
		}
		var sh syshelper.SMBShare
		if err := decodeBody(w, r, &sh); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateShareName(sh.Name); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateSharePathWithProtected(sh.Path, []string{s.cfg.DataDir}); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		sh.Path = path.Clean(strings.TrimSpace(sh.Path))
		if s.cfg.Demo {
			hm.mu.Lock()
			found := false
			for i := range hm.demoSMB.Config.Shares {
				if strings.EqualFold(hm.demoSMB.Config.Shares[i].Name, sh.Name) {
					hm.demoSMB.Config.Shares[i] = sh
					found = true
					break
				}
			}
			if !found {
				hm.demoSMB.Config.Shares = append(hm.demoSMB.Config.Shares, sh)
			}
			out := hm.demoSMB
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var status syshelper.SMBStatus
		if err := hm.helper.Call(r.Context(), "smb.share.save", actor, sh, &status); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "保存 SMB 共享", fmt.Sprintf("actor=%s share=%s path=%s", actor, sh.Name, sh.Path))
		writeJSON(w, http.StatusOK, status)

	case "shares/delete":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SMBShareDeleteRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateShareName(req.Name); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			next := make([]syshelper.SMBShare, 0, len(hm.demoSMB.Config.Shares))
			for _, sh := range hm.demoSMB.Config.Shares {
				if !strings.EqualFold(sh.Name, req.Name) {
					next = append(next, sh)
				}
			}
			hm.demoSMB.Config.Shares = next
			out := hm.demoSMB
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var status syshelper.SMBStatus
		if err := hm.helper.Call(r.Context(), "smb.share.delete", actor, req, &status); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "删除 SMB 共享", fmt.Sprintf("actor=%s share=%s", actor, req.Name))
		writeJSON(w, http.StatusOK, status)

	case "global":
		if r.Method != http.MethodPut && r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 PUT / POST"})
			return
		}
		var g syshelper.SMBGlobal
		if err := decodeBody(w, r, &g); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if _, err := syshelper.ValidateInterfaceList(g.Interfaces); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			hm.demoSMB.Config.Global.Workgroup = g.Workgroup
			hm.demoSMB.Config.Global.Interfaces = g.Interfaces
			hm.demoSMB.Config.Global.MinProto = "SMB3"
			hm.demoSMB.Config.Global.Encrypt = "required"
			out := hm.demoSMB
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		var status syshelper.SMBStatus
		if err := hm.helper.Call(r.Context(), "smb.global.save", actor, g, &status); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "更新 SMB 全局配置", fmt.Sprintf("actor=%s wg=%s ifaces=%v", actor, g.Workgroup, g.Interfaces))
		writeJSON(w, http.StatusOK, status)

	case "reload":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		if s.cfg.Demo {
			writeJSON(w, http.StatusOK, map[string]any{"reloaded": true, "demo": true})
			return
		}
		var out map[string]any
		if err := hm.helper.Call(r.Context(), "smb.reload", actor, nil, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)

	case "users":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SMBUserRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateSMBUsername(req.Username); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := syshelper.ValidateSMBPassword(req.Password); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			exists := false
			for _, u := range hm.demoSMB.Users {
				if u.Username == req.Username {
					exists = true
				}
			}
			if !exists {
				hm.demoSMB.Users = append(hm.demoSMB.Users, syshelper.SMBUser{Username: req.Username, Enabled: true})
			}
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"saved": true, "username": req.Username})
			return
		}
		var out map[string]any
		if err := hm.helper.Call(r.Context(), "smb.user.save", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "设置 SMB 用户", fmt.Sprintf("actor=%s username=%s", actor, req.Username))
		writeJSON(w, http.StatusOK, out)

	case "users/delete":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SMBUserRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidateSMBUsername(req.Username); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			next := make([]syshelper.SMBUser, 0, len(hm.demoSMB.Users))
			for _, u := range hm.demoSMB.Users {
				if u.Username != req.Username {
					next = append(next, u)
				}
			}
			hm.demoSMB.Users = next
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "username": req.Username})
			return
		}
		var out map[string]any
		if err := hm.helper.Call(r.Context(), "smb.user.delete", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		s.recordHostAudit("system", "INFO", "删除 SMB 用户", fmt.Sprintf("actor=%s username=%s", actor, req.Username))
		writeJSON(w, http.StatusOK, out)

	case "sessions/disconnect":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
			return
		}
		var req syshelper.SMBDisconnectRequest
		if err := decodeBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求参数格式错误"})
			return
		}
		if err := syshelper.ValidatePID(req.PID); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if s.cfg.Demo {
			hm.mu.Lock()
			next := make([]syshelper.SMBSession, 0, len(hm.demoSMB.Sessions))
			for _, sess := range hm.demoSMB.Sessions {
				if sess.PID != req.PID {
					next = append(next, sess)
				}
			}
			hm.demoSMB.Sessions = next
			hm.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"disconnected": true, "pid": req.PID})
			return
		}
		var out map[string]any
		if err := hm.helper.Call(r.Context(), "smb.session.disconnect", actor, req, &out); err != nil {
			formatHostErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)

	default:
		http.NotFound(w, r)
	}
}

func (s *Server) preferredHostIP(r *http.Request) string {
	if s.cfg.HostIP != "" {
		return s.cfg.HostIP
	}
	host := r.Host
	if idx := strings.LastIndex(host, ":"); idx > 0 && !strings.HasSuffix(host, "]") {
		host = host[:idx]
	}
	return host
}

func readOnlySMBStatus() syshelper.SMBStatus {
	stateDir := strings.TrimSpace(os.Getenv("HARBORDESK_SYSHELPER_STATE_DIR"))
	if stateDir == "" {
		stateDir = syshelper.DefaultStateDir
	}
	st := syshelper.SMBStatus{
		ServiceUnit: "samba-smbd.service",
		ConfigPath:  syshelper.StaticSMBConf,
		Users:       []syshelper.SMBUser{},
		Sessions:    []syshelper.SMBSession{},
		Notice:      "未连接 harbordesk-syshelper，当前仅展示只读 smb.conf 内容。",
	}
	var permDeniedPath string
	for _, p := range []string{
		stateDir + "/" + syshelper.ManagedSMBConfRel,
		syshelper.FallbackSMBConf,
		syshelper.StaticSMBConf,
	} {
		raw, err := os.ReadFile(p)
		if err == nil {
			st.ConfigPath = p
			st.Config = syshelper.ParseSMBConf(string(raw))
			st.Managed = strings.HasPrefix(p, stateDir)
			break
		}
		if errors.Is(err, os.ErrPermission) && strings.HasPrefix(p, stateDir) {
			permDeniedPath = p
		}
	}
	if permDeniedPath != "" && !st.Managed {
		st.Notice = fmt.Sprintf("未连接 harbordesk-syshelper，且无权读取托管配置 %s，当前展示回退配置 %s。", permDeniedPath, st.ConfigPath)
	}
	return st
}
