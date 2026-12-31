//go:build linux

package syshelper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const maxConcurrentConns = 16

type Config struct {
	SocketPath   string
	SocketGroup  string
	StateDir     string
	DataDir      string
	FlakeRoot    string
	FlakeAttr    string
	SystemAction string
	// ExtraProtect holds critical paths whose backing disks cannot be wiped.
	// When nil, NewService applies built-in defaults; pass a non-nil empty slice
	// ([]string{}) to explicitly disable extra path protection.
	ExtraProtect []string
}

type Service struct {
	cfg             Config
	allowedUIDs     map[uint32]bool
	smbMu           sync.Mutex
	netMu           sync.Mutex
	diskMu          sync.Mutex
	sysMu           sync.Mutex
	rbMu            sync.Mutex
	rollbackTimer   *time.Timer
	rollbackState   NetRollbackState
	mediaAttempts   map[string]int // disk instance -> automatic attempts or manually stopped
	mvDynamicRoutes map[string][]string
	mvAppliedRoutes map[string][]string
	disksCacheMu    sync.Mutex
	disksCacheAt    time.Time
	disksCacheGen   uint64
	disksCacheVal   DiskOverview
	disksCacheWait  chan struct{}
	disksCacheErr   error
}

func (s *Service) protectedSharePaths() []string {
	var out []string
	if strings.TrimSpace(s.cfg.DataDir) != "" {
		out = append(out, s.cfg.DataDir)
	}
	if strings.TrimSpace(s.cfg.StateDir) != "" {
		out = append(out, s.cfg.StateDir)
	}
	out = append(out, s.cfg.ExtraProtect...)
	return out
}

func (s *Service) validateSharePath(p string) error {
	return ValidateSharePathWithProtected(p, s.protectedSharePaths())
}

func NewService(cfg Config) (*Service, error) {
	if cfg.SocketPath == "" {
		cfg.SocketPath = DefaultSocketPath
	}
	if cfg.StateDir == "" {
		cfg.StateDir = DefaultStateDir
	}
	if cfg.ExtraProtect == nil {
		cfg.ExtraProtect = []string{
			"/srv/storage/system",
			"/srv/storage/system/harbordesk",
			"/srv/storage/appdata/harbordesk",
			"/srv/data-ssd/docker",
		}
	}
	allowedUIDs, err := parseAllowedUIDs(os.Getenv("HARBORDESK_ALLOWED_UIDS"), os.Getuid())
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{
		cfg.StateDir,
		filepath.Join(cfg.StateDir, "samba"),
		filepath.Join(cfg.StateDir, NetworkBackupRel),
	} {
		if err := os.MkdirAll(sub, 0o750); err != nil {
			return nil, fmt.Errorf("创建状态目录 %s 失败: %w", sub, err)
		}
	}
	return &Service{cfg: cfg, allowedUIDs: allowedUIDs}, nil
}

// The default directory belongs to this service. A custom directory may be shared
// (for example /tmp); never change its permissions or ownership if it already exists.
func prepareSocketDir(socket string) (bool, error) {
	dir := filepath.Dir(socket)
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil {
		return false, err
	}
	err := os.Mkdir(dir, 0o750)
	if err == nil {
		return true, nil
	}
	if !os.IsExist(err) {
		return false, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("socket 父路径必须是目录")
	}
	return dir == filepath.Dir(DefaultSocketPath), nil
}

func (s *Service) Serve(ctx context.Context) error {
	sockDir := filepath.Dir(s.cfg.SocketPath)
	owned, err := prepareSocketDir(s.cfg.SocketPath)
	if err != nil {
		return fmt.Errorf("创建 socket 目录失败: %w", err)
	}
	if info, err := os.Lstat(s.cfg.SocketPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("拒绝覆盖已有的非 socket 文件")
		}
		if err := os.Remove(s.cfg.SocketPath); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	oldUmask := syscall.Umask(0o017)
	ln, err := net.Listen("unix", s.cfg.SocketPath)
	syscall.Umask(oldUmask)
	if err != nil {
		return fmt.Errorf("监听 Unix socket 失败: %w", err)
	}
	defer func() {
		_ = ln.Close()
		_ = os.Remove(s.cfg.SocketPath)
	}()

	if s.cfg.SocketGroup != "" {
		grp, err := user.LookupGroup(s.cfg.SocketGroup)
		if err != nil {
			return fmt.Errorf("找不到 socket 用户组 %q: %w", s.cfg.SocketGroup, err)
		}
		gid, err := strconv.Atoi(grp.Gid)
		if err != nil {
			return fmt.Errorf("解析 socket 用户组 %q GID 失败: %w", s.cfg.SocketGroup, err)
		}
		if owned {
			if err := os.Chown(sockDir, 0, gid); err != nil {
				return fmt.Errorf("设置 socket 目录属组失败: %w", err)
			}
		}
		if err := os.Chown(s.cfg.SocketPath, 0, gid); err != nil {
			return fmt.Errorf("设置 socket 属组失败: %w", err)
		}
	}
	if owned {
		if err := os.Chmod(sockDir, 0o750); err != nil {
			return fmt.Errorf("设置 socket 目录权限失败: %w", err)
		}
	}
	if err := os.Chmod(s.cfg.SocketPath, 0o660); err != nil {
		return fmt.Errorf("设置 socket 权限失败: %w", err)
	}

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	go s.recoverPendingRollback(ctx)
	go s.syncMacvlanOnStart(ctx)
	go s.watchDockerMacvlanEvents(ctx)
	go s.restoreSleep(ctx)
	sem := make(chan struct{}, maxConcurrentConns)
	log.Printf("[syshelper] listening on %s (state=%s)", s.cfg.SocketPath, s.cfg.StateDir)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			continue
		}
		select {
		case sem <- struct{}{}:
			go func(c net.Conn) {
				defer func() { <-sem }()
				s.handleConn(ctx, c)
			}(conn)
		default:
			log.Printf("[syshelper] warning: connection limit (%d) reached, rejecting client", maxConcurrentConns)
			writeResp(conn, Response{OK: false, Error: "助手当前并发请求过多，请稍后重试"})
			_ = conn.Close()
		}
	}
}

func getPeerCred(conn net.Conn) (*syscall.Ucred, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, errors.New("not a unix socket connection")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return nil, err
	}
	var cred *syscall.Ucred
	var ctlErr error
	if err := raw.Control(func(fd uintptr) {
		cred, ctlErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	if ctlErr != nil {
		return nil, ctlErr
	}
	if cred == nil {
		return nil, errors.New("empty peer credentials")
	}
	return cred, nil
}

func (s *Service) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(6 * time.Minute))
	cred, credErr := getPeerCred(conn)
	if credErr != nil || cred == nil {
		log.Printf("[syshelper] DENIED peer credential lookup failed: %v", credErr)
		writeResp(conn, Response{OK: false, Error: "无法验证调用方身份"})
		return
	}
	allowed := s.allowedUIDs
	if allowed == nil {
		allowed, _ = parseAllowedUIDs("", os.Getuid())
	}
	peer := fmt.Sprintf(" peerUid=%d peerPid=%d", cred.Uid, cred.Pid)
	if !isPeerUIDAllowed(cred.Uid, allowed) {
		log.Printf("[syshelper] DENIED unauthorized caller%s", peer)
		writeResp(conn, Response{OK: false, Error: "未授权的调用方 UID"})
		return
	}
	reader := bufio.NewReaderSize(io.LimitReader(conn, MaxRPCMessageBytes+1), 64*1024)
	line, err := reader.ReadBytes('\n')
	if len(line) > MaxRPCMessageBytes {
		writeResp(conn, Response{OK: false, Error: "请求体超过最大允许大小"})
		return
	}
	if err != nil {
		if errors.Is(err, io.EOF) && len(line) >= MaxRPCMessageBytes {
			writeResp(conn, Response{OK: false, Error: "请求体超过最大允许大小"})
		}
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeResp(conn, Response{OK: false, Error: "请求 JSON 无效"})
		return
	}
	data, err := s.dispatch(ctx, req, peer)
	if err != nil {
		log.Printf("[syshelper] action=%s actor=%s%s err=%v", req.Action, req.Actor, peer, err)
		writeResp(conn, Response{OK: false, Error: err.Error()})
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		writeResp(conn, Response{OK: false, Error: "序列化响应失败"})
		return
	}
	writeResp(conn, Response{OK: true, Data: raw})
}

func writeResp(conn net.Conn, resp Response) {
	b, _ := json.Marshal(resp)
	_, _ = conn.Write(append(b, '\n'))
}

func (s *Service) dispatch(ctx context.Context, req Request, peer string) (any, error) {
	switch req.Action {
	case "capabilities":
		return s.capabilities(), nil
	// SMB
	case "smb.status":
		return s.smbStatus(ctx)
	case "smb.share.save":
		var sh SMBShare
		if err := decodePayload(req.Payload, &sh); err != nil {
			return nil, err
		}
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s smb.share.save name=%s path=%s", req.Actor, peer, sh.Name, sh.Path)
		return s.smbSaveShare(ctx, sh)
	case "smb.share.delete":
		var p SMBShareDeleteRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s smb.share.delete name=%s", req.Actor, peer, p.Name)
		return s.smbDeleteShare(ctx, p.Name)
	case "smb.global.save":
		var g SMBGlobal
		if err := decodePayload(req.Payload, &g); err != nil {
			return nil, err
		}
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s smb.global.save wg=%s ifaces=%v", req.Actor, peer, g.Workgroup, g.Interfaces)
		return s.smbSaveGlobal(ctx, g)
	case "smb.reload":
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s smb.reload", req.Actor, peer)
		return s.smbReload(ctx)
	case "smb.user.save":
		var p SMBUserRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s smb.user.save user=%s", req.Actor, peer, p.Username)
		return s.smbSaveUser(ctx, p)
	case "smb.user.delete":
		var p SMBUserRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s smb.user.delete user=%s", req.Actor, peer, p.Username)
		return s.smbDeleteUser(ctx, p.Username)
	case "smb.session.disconnect":
		var p SMBDisconnectRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s smb.session.disconnect pid=%s", req.Actor, peer, p.PID)
		return s.smbDisconnectSession(ctx, p.PID)
	// Network
	case "net.overview":
		return s.netOverview(ctx)
	case "net.apply":
		var p NetApplyRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.netMu.Lock()
		defer s.netMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s net.apply con=%s iface=%s method=%s addr=%s", req.Actor, peer, p.Connection, p.Interface, p.IPv4Method, p.Address)
		return s.netApply(ctx, p)
	case "net.confirm":
		// Deliberately never waits on netMu/diskMu/smbMu so confirmation cannot be starved.
		log.Printf("[syshelper] audit actor=%s%s net.confirm", req.Actor, peer)
		return s.netConfirm()
	case "net.rollback":
		s.netMu.Lock()
		defer s.netMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s net.rollback", req.Actor, peer)
		return s.netRollback(ctx)
	case "net.device.action":
		var p NetDeviceActionRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.netMu.Lock()
		defer s.netMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s net.device.action iface=%s action=%s", req.Actor, peer, p.Interface, p.Action)
		return s.netDeviceAction(ctx, p)
	case "net.wifi.radio":
		var p WifiRadioRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.netMu.Lock()
		defer s.netMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s net.wifi.radio enabled=%v", req.Actor, peer, p.Enabled)
		return s.wifiSetRadio(ctx, p.Enabled)
	case "net.wifi.scan":
		var p struct {
			Interface string `json:"interface"`
		}
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		log.Printf("[syshelper] audit actor=%s%s net.wifi.scan iface=%s", req.Actor, peer, p.Interface)
		return s.wifiScan(ctx, p.Interface)
	case "net.wifi.connect":
		var p WifiConnectRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.netMu.Lock()
		defer s.netMu.Unlock()
		// Never log Wi-Fi password.
		log.Printf("[syshelper] audit actor=%s%s net.wifi.connect iface=%s ssid=%q", req.Actor, peer, p.Interface, p.SSID)
		return s.wifiConnect(ctx, p)
	case "net.wifi.disconnect":
		var p struct {
			Interface string `json:"interface"`
		}
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.netMu.Lock()
		defer s.netMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s net.wifi.disconnect iface=%s", req.Actor, peer, p.Interface)
		return s.wifiDisconnect(ctx, p.Interface)
	case "net.connection.delete":
		var p struct {
			Connection string `json:"connection"`
		}
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.netMu.Lock()
		defer s.netMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s net.connection.delete con=%s", req.Actor, peer, p.Connection)
		return s.netDeleteConnection(ctx, p.Connection)
	// Docker Macvlan Host-Access
	case "macvlan.status":
		return s.macvlanStatus(ctx)
	case "macvlan.parents":
		return s.macvlanParents(ctx)
	case "macvlan.sync":
		var p MacvlanSyncRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.netMu.Lock()
		defer s.netMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s macvlan.sync net=%s parent=%s range=%s hostAccess=%v", req.Actor, peer, p.NetworkName, p.Parent, p.IPRange, p.HostAccess)
		return s.macvlanSync(ctx, p)
	case "macvlan.remove":
		var p MacvlanRemoveRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.netMu.Lock()
		defer s.netMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s macvlan.remove net=%s", req.Actor, peer, p.NetworkName)
		return s.macvlanRemoveEntry(ctx, p.NetworkName)
	// Disks
	case "docker.rules":
		return dockerRules(ctx), nil
	case "docker.log-size":
		return dockerLogSize()
	case "disks.sleep":
		var p struct {
			Device, Serial string
			Minutes        int
		}
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		log.Printf("[syshelper] audit actor=%s disks.sleep dev=%q min=%d", req.Actor, p.Device, p.Minutes)
		return true, s.changeSleep(ctx, p.Device, p.Serial, p.Minutes)
	case "disks.media":
		var p MediaRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		// Match backup.export and backup.restore: always acquire SMB before disk.
		if p.Action == "unmount" || p.Action == "eject" {
			s.smbMu.Lock()
			defer s.smbMu.Unlock()
		}
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		return s.media(ctx, p)
	case "disks.overview":
		return s.disksOverviewCached(ctx)
	case "disks.smart":
		var p struct {
			Device string `json:"device"`
		}
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		return s.diskSMART(ctx, p.Device)
	case "disks.selftest":
		var p DiskSelfTestRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s disks.selftest dev=%s mode=%s", req.Actor, peer, p.Device, p.Mode)
		return s.diskSelfTest(ctx, p)
	case "disks.init":
		var p DiskInitRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		if !p.DryRun {
			log.Printf("[syshelper] audit actor=%s%s disks.init dev=%s fs=%s mp=%s", req.Actor, peer, p.Device, p.FSType, p.MountPoint)
		}
		return s.diskInit(ctx, p)
	case "disks.unmount":
		var p DiskUnmountRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		// Always acquire smbMu before diskMu to match disks.media and backup.export.
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s disks.unmount id=%s remove=%v", req.Actor, peer, p.ID, p.Remove)
		return s.diskUnmount(ctx, p)
	case "disks.mount":
		var p struct {
			ID string `json:"id"`
		}
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s disks.mount id=%s", req.Actor, peer, p.ID)
		return s.diskMountByID(ctx, p.ID)
	case "disks.mergerfs.save":
		var p MergerFSSaveRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		// Always acquire smbMu before diskMu since updating a mounted pool checks SMB sessions.
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s disks.mergerfs.save mp=%s branches=%v policy=%s", req.Actor, peer, p.MountPoint, p.Branches, p.CreatePolicy)
		return s.mergerfsSave(ctx, p)
	case "disks.mergerfs.mount":
		var p struct {
			ID string `json:"id"`
		}
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s disks.mergerfs.mount id=%s", req.Actor, peer, p.ID)
		return s.mergerfsMountByID(ctx, p.ID)
	case "disks.mergerfs.unmount":
		var p MergerFSUnmountRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		// Always acquire smbMu before diskMu since mergerfsUnmount checks SMB sessions.
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		s.diskMu.Lock()
		defer s.diskMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s disks.mergerfs.unmount id=%s remove=%v", req.Actor, peer, p.ID, p.Remove)
		return s.mergerfsUnmount(ctx, p)
	// NixOS System / Rollback / GC / Power
	case "system.overview":
		return s.systemOverview(ctx)
	case "system.job":
		return s.systemJobStatus(ctx), nil
	case "system.upgrade":
		var p SystemUpgradeRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.sysMu.Lock()
		defer s.sysMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s system.upgrade mode=%s", req.Actor, peer, p.Mode)
		return s.systemUpgrade(ctx, p)
	case "system.rollback":
		var p SystemRollbackRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.sysMu.Lock()
		defer s.sysMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s system.rollback gen=%d", req.Actor, peer, p.Generation)
		return s.systemRollback(ctx, p)
	case "system.diff":
		var p SystemDiffRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		return s.systemDiffGenerations(ctx, p)
	case "system.gc":
		var p SystemGCRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		s.sysMu.Lock()
		defer s.sysMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s system.gc days=%d", req.Actor, peer, p.OlderThanDays)
		return s.systemGC(ctx, p)
	case "system.power":
		var p SystemPowerRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return nil, err
		}
		if p.Force && (req.Actor != "ups-monitor" || strings.TrimSpace(p.Action) != "poweroff" || p.Confirm != "POWEROFF") {
			return nil, errors.New("仅受信任的 UPS 监控链路允许强制关机")
		}
		s.sysMu.Lock()
		defer s.sysMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s system.power action=%s force=%v", req.Actor, peer, p.Action, p.Force)
		return s.systemPower(ctx, p)
	// Companion backup export (restore is offline-only via CLI, never over live RPC)
	case "backup.export":
		s.smbMu.Lock()
		s.diskMu.Lock()
		s.netMu.Lock()
		defer s.netMu.Unlock()
		defer s.diskMu.Unlock()
		defer s.smbMu.Unlock()
		log.Printf("[syshelper] audit actor=%s%s backup.export", req.Actor, peer)
		bundle, _, err := ExportBackupBundle(s.cfg.StateDir)
		if err != nil {
			return nil, err
		}
		return bundle, nil
	default:
		return nil, fmt.Errorf("不支持的操作: %s", req.Action)
	}
}

func decodePayload(raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		return fmt.Errorf("缺少请求参数")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("参数格式错误: %w", err)
	}
	return nil
}

func findTool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, dir := range []string{"/run/current-system/sw/bin", "/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
		candidate := filepath.Join(dir, name)
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate
		}
	}
	return ""
}

func (s *Service) capabilities() Capabilities {
	tools := map[string]bool{}
	for _, name := range []string{
		"smbd", "testparm", "pdbedit", "smbpasswd", "smbstatus", "smbcontrol",
		"nmcli", "ip", "ss", "arptables", "iptables", "smartctl", "lsblk", "findmnt", "blkid",
		"sgdisk", "sfdisk", "mkfs.ext4", "mkfs.xfs", "mount", "umount", "systemd-mount", "systemd-run", "mergerfs", "fusermount3",
		"nix", "nixos-rebuild", "nvd", "git", "systemctl", "nix-collect-garbage",
	} {
		tools[name] = findTool(name) != ""
	}
	return Capabilities{
		HelperConnected: true,
		SocketPath:      s.cfg.SocketPath,
		StateDir:        s.cfg.StateDir,
		Platform:        "linux",
		Tools:           tools,
	}
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

type toolError struct {
	msg string
	err error
}

func (e *toolError) Error() string { return e.msg }
func (e *toolError) Unwrap() error { return e.err }

func runTool(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	bin := findTool(name)
	if bin == "" {
		return nil, fmt.Errorf("缺少系统工具: %s", name)
	}
	subCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(subCtx, bin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if subCtx.Err() != nil {
			return out, fmt.Errorf("%s: %w", name, subCtx.Err())
		}
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return out, &toolError{msg: fmt.Sprintf("%s 失败: %s", name, msg), err: err}
		}
		return out, fmt.Errorf("%s 失败: %w", name, err)
	}
	return out, nil
}
