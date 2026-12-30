//go:build linux

package syshelper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const defaultSMBRecycleDir = ".smb_recycle"

var (
	sysClassNetDir      = "/sys/class/net"
	fallbackSMBConfPath = FallbackSMBConf
)

func smbRecycleLines(dirName string) []string {
	dir := strings.TrimSpace(dirName)
	if dir == "" || dir == "." || dir == ".." {
		dir = defaultSMBRecycleDir
	}
	return []string{
		"vfs objects = recycle",
		"recycle:repository = " + dir,
		"recycle:keeptree = yes",
		"recycle:versions = yes",
		"recycle:touch = yes",
		"recycle:exclude = *.tmp,*.temp,*.part,*.crdownload,~*",
		"recycle:exclude_dir = " + dir + ",.fileshelf_trash",
	}
}

// injectSMBRecycleConfig appends default vfs_recycle settings to each share
// stanza that does not already define custom vfs objects.
func injectSMBRecycleConfig(content, dirName string) string {
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	recycle := smbRecycleLines(dirName)
	var out []string
	currentSection := ""
	hasVFS := false

	flushShare := func() {
		if currentSection != "" && !strings.EqualFold(currentSection, "global") && !hasVFS {
			trailingBlanks := 0
			for i := len(out) - 1; i >= 0 && strings.TrimSpace(out[i]) == ""; i-- {
				trailingBlanks++
			}
			insertAt := len(out) - trailingBlanks
			tail := append([]string(nil), out[insertAt:]...)
			out = append(out[:insertAt], recycle...)
			out = append(out, tail...)
		}
		hasVFS = false
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			flushShare()
			currentSection = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			out = append(out, line)
			continue
		}
		if currentSection != "" && !strings.EqualFold(currentSection, "global") &&
			!strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, ";") {
			if k, _, ok := strings.Cut(trimmed, "="); ok {
				key := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(k)), " "))
				if key == "vfs objects" {
					hasVFS = true
				}
			}
		}
		out = append(out, line)
	}
	flushShare()
	return strings.Join(out, "\n") + "\n"
}

func (s *Service) managedSMBPath() string {
	return filepath.Join(s.cfg.StateDir, ManagedSMBConfRel)
}

func (s *Service) managedSMBBakPath() string {
	return filepath.Join(s.cfg.StateDir, ManagedSMBBakRel)
}

// smbInterfacesExist mirrors homelab-resolve-smb-config: return true only if
// every non-loopback interface listed in smb.conf exists under sysClassNetDir.
func smbInterfacesExist(content string) bool {
	cfg := ParseSMBConf(content)
	for _, raw := range cfg.Global.Interfaces {
		iface := strings.TrimSpace(raw)
		if iface == "" || iface == "lo" {
			continue
		}
		if _, err := os.Stat(filepath.Join(sysClassNetDir, iface)); err != nil {
			return false
		}
	}
	return true
}

func (s *Service) activeSMBConfPath() (string, bool) {
	managed := s.managedSMBPath()
	if data, err := os.ReadFile(managed); err == nil {
		if smbInterfacesExist(string(data)) {
			return managed, true
		}
	}
	if st, err := os.Stat(fallbackSMBConfPath); err == nil && !st.IsDir() {
		if f, err := os.Open(fallbackSMBConfPath); err == nil {
			_ = f.Close()
			return fallbackSMBConfPath, false
		}
	}
	return StaticSMBConf, false
}

func (s *Service) loadEffectiveSMBConfig() (SMBConfig, string, bool, error) {
	cfgPath, managed := s.activeSMBConfPath()
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return SMBConfig{}, cfgPath, managed, fmt.Errorf("读取 SMB 配置 %s 失败: %w", cfgPath, err)
	}
	return ParseSMBConf(string(data)), cfgPath, managed, nil
}

func (s *Service) smbStatus(ctx context.Context) (SMBStatus, error) {
	cfg, cfgPath, managed, err := s.loadEffectiveSMBConfig()
	status := SMBStatus{
		ServiceUnit: "samba-smbd.service",
		ConfigPath:  cfgPath,
		Managed:     managed,
		Config:      cfg,
		Users:       []SMBUser{},
		Sessions:    []SMBSession{},
	}
	if err != nil {
		status.Notice = err.Error()
	}
	if out, err := runTool(ctx, 5*time.Second, "systemctl", "is-active", "samba-smbd.service"); err == nil {
		status.ServiceActive = strings.TrimSpace(string(out)) == "active"
	}
	if findTool("testparm") != "" {
		if _, err := runTool(ctx, 5*time.Second, "testparm", "-s", cfgPath); err == nil {
			status.TestparmOK = true
		} else {
			status.TestparmError = err.Error()
		}
	}
	if users, err := s.listSMBUsers(ctx, cfgPath); err == nil {
		status.Users = users
	}
	if sessions, err := s.listSMBSessions(ctx, cfgPath); err == nil {
		status.Sessions = sessions
		countShareSessions(status.Config.Shares, sessions)
	} else {
		status.Notice = strings.TrimSpace(status.Notice + " 无法检查 SMB 会话：" + err.Error())
	}
	return status, nil
}

func (s *Service) listSMBUsers(ctx context.Context, cfgPath string) ([]SMBUser, error) {
	out, err := runTool(ctx, 5*time.Second, "pdbedit", "-L", "-s", cfgPath)
	if err != nil {
		return nil, err
	}
	users := []SMBUser{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, _, ok := strings.Cut(line, ":")
		if !ok || name == "" {
			continue
		}
		users = append(users, SMBUser{Username: strings.TrimSpace(name), Enabled: true})
	}
	return users, nil
}

func (s *Service) listSMBSessions(ctx context.Context, cfgPath string) ([]SMBSession, error) {
	out, err := runTool(ctx, 5*time.Second, "smbstatus", "-j", "-s", cfgPath)
	if err != nil {
		return nil, err
	}
	return parseSMBSessions(out)
}

func countShareSessions(shares []SMBShare, sessions []SMBSession) {
	counts := map[string]int{}
	for _, session := range sessions {
		for _, name := range strings.Split(session.Share, ", ") {
			counts[strings.ToLower(name)]++
		}
	}
	for i := range shares {
		shares[i].Sessions = counts[strings.ToLower(shares[i].Name)]
	}
}

func parseSMBSessions(out []byte) ([]SMBSession, error) {
	type tree struct {
		Service   string      `json:"service"`
		SessionID json.Number `json:"session_id"`
	}
	var payload struct {
		Tcons    map[string]tree `json:"tcons"`
		Sessions map[string]struct {
			ServerID struct {
				PID string `json:"pid"`
			} `json:"server_id"`
			Username       string `json:"username"`
			Groupname      string `json:"groupname"`
			RemoteMachine  string `json:"remote_machine"`
			SessionDialect string `json:"session_dialect"`
			Encryption     struct {
				Cipher string `json:"cipher"`
			} `json:"encryption"`
			Tcons map[string]tree `json:"tcons"`
		} `json:"sessions"`
		OpenFiles map[string]struct {
			ServicePath string `json:"service_path"`
			ShareMode   any    `json:"share_mode"`
			Opens       map[string]struct {
				ServerID struct {
					PID string `json:"pid"`
				} `json:"server_id"`
			} `json:"opens"`
		} `json:"open_files"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, err
	}
	if payload.Sessions == nil {
		return nil, fmt.Errorf("SMB 会话数据不完整")
	}
	bySession := map[string][]string{}
	for _, tc := range payload.Tcons {
		if tc.Service == "IPC$" {
			continue
		}
		key := tc.SessionID.String()
		if _, ok := payload.Sessions[key]; !ok || tc.Service == "" {
			return nil, fmt.Errorf("无法匹配 SMB 共享连接")
		}
		bySession[key] = append(bySession[key], tc.Service)
	}
	lockByPID := map[string]int{}
	for _, f := range payload.OpenFiles {
		for _, op := range f.Opens {
			if op.ServerID.PID != "" {
				lockByPID[op.ServerID.PID]++
			}
		}
	}
	sessions := []SMBSession{}
	for key, sess := range payload.Sessions {
		pid := strings.TrimSpace(sess.ServerID.PID)
		if pid == "" || (sess.Tcons == nil && payload.Tcons == nil) {
			return nil, fmt.Errorf("SMB 会话缺少连接信息")
		}
		shares := bySession[key]
		for _, tc := range sess.Tcons {
			if tc.Service == "" {
				return nil, fmt.Errorf("SMB 共享名缺失")
			}
			if tc.Service != "IPC$" {
				shares = append(shares, tc.Service)
			}
		}
		slices.Sort(shares)
		shares = slices.Compact(shares)
		sessions = append(sessions, SMBSession{
			PID:      pid,
			Username: sess.Username,
			Group:    sess.Groupname,
			Machine:  sess.RemoteMachine,
			Share:    strings.Join(shares, ", "),
			Protocol: sess.SessionDialect,
			Encrypt:  sess.Encryption.Cipher,
			Locks:    lockByPID[pid],
		})
	}
	return sessions, nil
}

func (s *Service) writeAndApplySMBConfig(ctx context.Context, cfg SMBConfig) (SMBStatus, error) {
	for _, sh := range cfg.Shares {
		if err := s.validateSharePath(sh.Path); err != nil {
			return SMBStatus{}, err
		}
	}
	rendered, err := RenderSMBConf(cfg)
	if err != nil {
		return SMBStatus{}, err
	}
	if dir, ok := os.LookupEnv("HD_RECYCLE_DIR"); !ok || dir != "" {
		rendered = injectSMBRecycleConfig(rendered, dir)
	}
	// Validate via testparm BEFORE creating/chowning share directories or touching the managed file.
	if err := os.MkdirAll(filepath.Dir(s.managedSMBPath()), 0o750); err != nil {
		return SMBStatus{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.managedSMBPath()), ".smbcheck-*")
	if err != nil {
		return SMBStatus{}, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.WriteString(rendered); err != nil {
		_ = tmp.Close()
		return SMBStatus{}, err
	}
	if err := tmp.Close(); err != nil {
		return SMBStatus{}, err
	}
	if _, err := runTool(ctx, 5*time.Second, "testparm", "-s", tmpPath); err != nil {
		return SMBStatus{}, fmt.Errorf("testparm 校验失败: %w", err)
	}
	// Ensure share directories exist without recursively modifying existing trees.
	for _, sh := range cfg.Shares {
		cleanPath := filepath.Clean(sh.Path)
		if mediaRootPattern.MatchString(cleanPath) {
			continue
		}
		if _, err := os.Stat(cleanPath); os.IsNotExist(err) {
			if err := os.MkdirAll(cleanPath, 0o770); err != nil {
				return SMBStatus{}, fmt.Errorf("准备共享目录 %s 失败: %w", cleanPath, err)
			}
			owner := ""
			if len(sh.ValidUsers) > 0 {
				owner = strings.TrimSpace(sh.ValidUsers[0])
			}
			if owner == "" {
				owner = s.cfg.SocketGroup
			}
			if owner != "" {
				if u, err := user.Lookup(owner); err == nil {
					uid, uErr := strconv.Atoi(u.Uid)
					gid, gErr := strconv.Atoi(u.Gid)
					if uErr == nil && gErr == nil {
						_ = os.Chown(cleanPath, uid, gid)
					}
				}
			}
			_ = os.Chmod(cleanPath, 0o770)
		}
	}
	// Backup existing managed config if present.
	prev, prevErr := os.ReadFile(s.managedSMBPath())
	hadPrev := prevErr == nil
	if hadPrev {
		_ = atomicWriteFile(s.managedSMBBakPath(), prev, 0o640)
	}
	if err := atomicWriteFile(s.managedSMBPath(), []byte(rendered), 0o644); err != nil {
		return SMBStatus{}, fmt.Errorf("写入托管 smb.conf 失败: %w", err)
	}
	if _, err := s.smbReload(ctx); err != nil {
		if hadPrev {
			_ = atomicWriteFile(s.managedSMBPath(), prev, 0o644)
			_, _ = s.smbReload(ctx)
			return SMBStatus{}, fmt.Errorf("重载 SMB 服务失败，已回滚至上一份配置: %w", err)
		}
		_ = os.Remove(s.managedSMBPath())
		return SMBStatus{}, fmt.Errorf("重载 SMB 服务失败，已移除未生效的配置: %w", err)
	}
	return s.smbStatus(ctx)
}

func (s *Service) smbSaveShare(ctx context.Context, share SMBShare) (SMBStatus, error) {
	if err := ValidateShareName(share.Name); err != nil {
		return SMBStatus{}, err
	}
	if err := s.validateSharePath(share.Path); err != nil {
		return SMBStatus{}, err
	}
	cfg, _, _, err := s.loadEffectiveSMBConfig()
	if err != nil {
		return SMBStatus{}, err
	}
	found := false
	for i := range cfg.Shares {
		if strings.EqualFold(cfg.Shares[i].Name, share.Name) {
			cfg.Shares[i] = share
			found = true
			break
		}
	}
	if !found {
		cfg.Shares = append(cfg.Shares, share)
	}
	return s.writeAndApplySMBConfig(ctx, cfg)
}

func (s *Service) smbDeleteShare(ctx context.Context, name string) (SMBStatus, error) {
	if err := ValidateShareName(name); err != nil {
		return SMBStatus{}, err
	}
	cfg, _, _, err := s.loadEffectiveSMBConfig()
	if err != nil {
		return SMBStatus{}, err
	}
	next := make([]SMBShare, 0, len(cfg.Shares))
	removed := false
	for _, sh := range cfg.Shares {
		if strings.EqualFold(sh.Name, name) {
			removed = true
			continue
		}
		next = append(next, sh)
	}
	if !removed {
		return SMBStatus{}, fmt.Errorf("未找到共享 %q", name)
	}
	cfg.Shares = next
	return s.writeAndApplySMBConfig(ctx, cfg)
}

func (s *Service) smbSaveGlobal(ctx context.Context, global SMBGlobal) (SMBStatus, error) {
	cfg, _, _, err := s.loadEffectiveSMBConfig()
	if err != nil {
		return SMBStatus{}, err
	}
	cfg.Global.Workgroup = global.Workgroup
	cfg.Global.Interfaces = global.Interfaces
	return s.writeAndApplySMBConfig(ctx, cfg)
}

func (s *Service) smbReload(ctx context.Context) (map[string]any, error) {
	cfgPath, managed := s.activeSMBConfPath()
	// Verify samba-smbd is pointed at the managed config; restart if needed only on first transition.
	if managed {
		if out, err := runTool(ctx, 5*time.Second, "ps", "-C", "smbd", "-o", "args="); err == nil {
			if !strings.Contains(string(out), cfgPath) && strings.TrimSpace(string(out)) != "" {
				if _, err := runTool(ctx, 15*time.Second, "systemctl", "restart", "samba-smbd.service"); err != nil {
					return nil, err
				}
				return map[string]any{"restarted": true, "configPath": cfgPath}, nil
			}
		}
	}
	if _, err := runTool(ctx, 10*time.Second, "systemctl", "reload", "samba-smbd.service"); err != nil {
		if _, err2 := runTool(ctx, 15*time.Second, "systemctl", "restart", "samba-smbd.service"); err2 != nil {
			return nil, err2
		}
		return map[string]any{"restarted": true, "configPath": cfgPath}, nil
	}
	return map[string]any{"reloaded": true, "configPath": cfgPath}, nil
}

func (s *Service) smbSaveUser(ctx context.Context, req SMBUserRequest) (map[string]any, error) {
	if err := ValidateSMBUsername(req.Username); err != nil {
		return nil, err
	}
	if err := ValidateSMBPassword(req.Password); err != nil {
		return nil, err
	}
	cfgPath, _ := s.activeSMBConfPath()
	bin := findTool("smbpasswd")
	if bin == "" {
		return nil, fmt.Errorf("缺少系统工具: smbpasswd")
	}
	subCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(subCtx, bin, "-c", cfgPath, "-s", "-a", req.Username)
	cmd.Stdin = bytes.NewBufferString(req.Password + "\n" + req.Password + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("设置 SMB 用户失败: %s", strings.TrimSpace(string(out)))
	}
	return map[string]any{"username": req.Username, "saved": true}, nil
}

func (s *Service) smbDeleteUser(ctx context.Context, username string) (map[string]any, error) {
	if err := ValidateSMBUsername(username); err != nil {
		return nil, err
	}
	cfgPath, _ := s.activeSMBConfPath()
	if _, err := runTool(ctx, 10*time.Second, "smbpasswd", "-c", cfgPath, "-x", username); err != nil {
		return nil, err
	}
	return map[string]any{"username": username, "deleted": true}, nil
}

func (s *Service) smbDisconnectSession(ctx context.Context, pid string) (map[string]any, error) {
	if err := ValidatePID(pid); err != nil {
		return nil, err
	}
	pNum, err := strconv.Atoi(pid)
	if err != nil || pNum <= 1 {
		return nil, fmt.Errorf("拒绝断开系统进程 PID=%s", pid)
	}
	cfgPath, _ := s.activeSMBConfPath()
	sessions, err := s.listSMBSessions(ctx, cfgPath)
	if err != nil {
		return nil, fmt.Errorf("查询活跃 SMB 会话失败: %w", err)
	}
	found := false
	for _, sess := range sessions {
		if sess.PID == pid {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("未找到活跃的 SMB 会话 PID=%s", pid)
	}
	if _, err := runTool(ctx, 5*time.Second, "smbcontrol", pid, "close-share", "*"); err != nil {
		// Fall back to signaling the specific smbd child returned by smbstatus.
		if _, err2 := runTool(ctx, 5*time.Second, "smbcontrol", pid, "shutdown"); err2 != nil {
			return nil, err
		}
	}
	return map[string]any{"pid": pid, "disconnected": true}, nil
}
