//go:build linux

package syshelper

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (s *Service) defaultRouteInterfaces(ctx context.Context) map[string]bool {
	outMap := map[string]bool{}
	out, err := runTool(ctx, 5*time.Second, "ip", "route", "show", "default")
	if err != nil {
		return outMap
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		for i := 0; i < len(fields)-1; i++ {
			if fields[i] == "dev" {
				outMap[fields[i+1]] = true
				break
			}
		}
	}
	return outMap
}

func (s *Service) wifiRadioEnabled(ctx context.Context) *bool {
	out, err := runTool(ctx, 5*time.Second, "nmcli", "radio", "wifi")
	if err != nil {
		return nil
	}
	val := strings.ToLower(strings.TrimSpace(string(out)))
	if val == "enabled" {
		v := true
		return &v
	}
	if val == "disabled" {
		v := false
		return &v
	}
	return nil
}

func (s *Service) savedConnectionsByIface(ctx context.Context) map[string]string {
	m := map[string]string{}
	out, err := runTool(ctx, 5*time.Second, "nmcli", "-t", "-f", "connection.id,connection.interface-name", "con", "show")
	if err != nil {
		return m
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		parts := ParseNmcliTerseLine(line)
		if len(parts) < 2 {
			continue
		}
		id, iface := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		if id != "" && iface != "" {
			if _, exists := m[iface]; !exists {
				m[iface] = id
			}
		}
	}
	return m
}

func (s *Service) netOverview(ctx context.Context) (NetOverview, error) {
	ov := NetOverview{
		Manager:         "NetworkManager",
		Interfaces:      []NetInterface{},
		DNSServers:      []string{},
		Routes:          []NetRoute{},
		ListeningPorts:  []NetPort{},
		HelperConnected: true,
	}
	if findTool("nmcli") == "" {
		ov.Manager = "unknown"
	} else {
		ov.WifiEnabled = s.wifiRadioEnabled(ctx)
	}
	countersRaw, _ := os.ReadFile("/proc/net/dev")
	counters := ParseProcNetDev(string(countersRaw))
	defaultIfaces := s.defaultRouteInterfaces(ctx)

	// NM device states & active connections
	nmStateByDev := map[string]string{}
	activeConByDev := map[string]string{}
	if out, err := runTool(ctx, 5*time.Second, "nmcli", "-t", "-f", "DEVICE,STATE,CONNECTION", "dev", "status"); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" {
				continue
			}
			parts := ParseNmcliTerseLine(line)
			if len(parts) < 3 {
				continue
			}
			dev := strings.TrimSpace(parts[0])
			if dev == "" {
				continue
			}
			nmStateByDev[dev] = strings.TrimSpace(parts[1])
			if conn := strings.TrimSpace(parts[2]); conn != "" && conn != "--" {
				activeConByDev[dev] = conn
			}
		}
	}
	savedByDev := s.savedConnectionsByIface(ctx)

	entries, _ := os.ReadDir("/sys/class/net")
	for _, e := range entries {
		name := e.Name()
		if name == "lo" || strings.HasPrefix(name, "veth") || IsManagedMacvlanShim(name) {
			continue
		}
		if strings.HasPrefix(name, "br-") || name == "docker0" {
			ov.BridgeCount++
			continue
		}
		dir := filepath.Join("/sys/class/net", name)
		kind := "ethernet"
		if _, err := os.Stat(filepath.Join(dir, "wireless")); err == nil {
			kind = "wireless"
		} else if _, err := os.Stat(filepath.Join(dir, "bridge")); err == nil {
			kind = "bridge"
		}
		state := strings.ToUpper(readSysfs(filepath.Join(dir, "operstate")))
		mac := readSysfs(filepath.Join(dir, "address"))
		mtu := parseIntOrZero(readSysfs(filepath.Join(dir, "mtu")))
		speed := parseIntOrZero(readSysfs(filepath.Join(dir, "speed")))
		if speed < 0 {
			speed = 0
		}
		var carrierPtr *bool
		if c := readSysfs(filepath.Join(dir, "carrier")); c == "0" || c == "1" {
			v := c == "1"
			carrierPtr = &v
		}
		driver := ""
		if target, err := os.Readlink(filepath.Join(dir, "device", "driver")); err == nil {
			driver = filepath.Base(target)
		}
		activeCon := activeConByDev[name]
		savedCon := savedByDev[name]
		if savedCon == "" {
			savedCon = activeCon
		}
		item := NetInterface{
			Name:            name,
			Kind:            kind,
			State:           state,
			MAC:             mac,
			MTU:             mtu,
			SpeedMbps:       speed,
			Driver:          driver,
			IPv4:            []string{},
			IPv6:            []string{},
			Connection:      activeCon,
			SavedConnection: savedCon,
			NMState:         nmStateByDev[name],
			Active:          activeCon != "",
			Carrier:         carrierPtr,
			Managed:         kind == "ethernet" || kind == "wireless",
			DefaultRoute:    defaultIfaces[name],
			Counters:        counters[name],
		}
		conToInspect := activeCon
		if conToInspect == "" {
			conToInspect = savedCon
		}
		if conToInspect != "" {
			if out, err := runTool(ctx, 5*time.Second, "nmcli", "-t", "-f", "ipv4.method,ipv4.gateway,ipv4.dns,ipv6.method", "con", "show", conToInspect); err == nil {
				kv := parseNmcliKV(string(out))
				item.IPv4Method = kv["ipv4.method"]
				item.Gateway = kv["ipv4.gateway"]
				if v := kv["ipv4.dns"]; v != "" {
					item.DNS = strings.Split(v, ",")
				}
				item.IPv6Method = kv["ipv6.method"]
			}
		}
		ov.Interfaces = append(ov.Interfaces, item)
	}

	if out, err := runTool(ctx, 5*time.Second, "ss", "-tulnpH"); err == nil {
		ov.ListeningPorts = ParseSSListeningPorts(string(out))
	}
	ov.Rollback = s.currentRollback()
	return ov, nil
}

func (s *Service) guardDefaultRouteDown(ctx context.Context, iface string) error {
	defaults := s.defaultRouteInterfaces(ctx)
	if defaults[iface] && len(defaults) <= 1 {
		return fmt.Errorf("硬保护拦截：禁止停用当前唯一承载默认路由的网卡 %s，以免断网失联", iface)
	}
	return nil
}

func (s *Service) netDeviceAction(ctx context.Context, req NetDeviceActionRequest) (NetOverview, error) {
	if err := ValidateInterfaceName(req.Interface); err != nil {
		return NetOverview{}, err
	}
	dev := strings.TrimSpace(req.Interface)
	isWireless := false
	if _, err := os.Stat(filepath.Join("/sys/class/net", dev, "wireless")); err == nil {
		isWireless = true
	}

	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "up":
		if isWireless {
			_, _ = runTool(ctx, 5*time.Second, "nmcli", "radio", "wifi", "on")
			_, _ = runTool(ctx, 5*time.Second, "nmcli", "dev", "set", dev, "managed", "yes")
			_, _ = runTool(ctx, 15*time.Second, "nmcli", "dev", "connect", dev)
			return s.netOverview(ctx)
		}
		// Wired ethernet: bring interface up and ensure an NM profile exists.
		_, _ = runTool(ctx, 5*time.Second, "ip", "link", "set", dev, "up")
		_, _ = runTool(ctx, 5*time.Second, "nmcli", "dev", "set", dev, "managed", "yes")
		saved := s.savedConnectionsByIface(ctx)
		if conName := saved[dev]; conName != "" {
			if _, err := runTool(ctx, 15*time.Second, "nmcli", "con", "up", conName); err != nil {
				// Best-effort connect fallback if profile didn't activate (e.g. cable unplugged).
				_, _ = runTool(ctx, 10*time.Second, "nmcli", "dev", "connect", dev)
			}
			return s.netOverview(ctx)
		}
		if _, err := runTool(ctx, 15*time.Second, "nmcli", "dev", "connect", dev); err != nil {
			// Create a persistent DHCP profile so the interface stays managed once plugged in.
			newCon := "hd-" + dev
			if _, err2 := runTool(ctx, 10*time.Second, "nmcli", "con", "add",
				"type", "ethernet", "ifname", dev, "con-name", newCon,
				"connection.autoconnect", "yes",
				"ipv4.method", "auto", "ipv6.method", "auto"); err2 != nil {
				return NetOverview{}, err2
			}
			_, _ = runTool(ctx, 15*time.Second, "nmcli", "con", "up", newCon)
		}
		return s.netOverview(ctx)

	case "down":
		if err := s.guardDefaultRouteDown(ctx, dev); err != nil {
			return NetOverview{}, err
		}
		if _, err := runTool(ctx, 10*time.Second, "nmcli", "dev", "disconnect", dev); err != nil {
			return NetOverview{}, err
		}
		return s.netOverview(ctx)

	default:
		return NetOverview{}, fmt.Errorf("不支持的网卡操作: %s（仅支持 up / down）", req.Action)
	}
}

func (s *Service) wifiSetRadio(ctx context.Context, enabled bool) (NetOverview, error) {
	if !enabled {
		// Prevent disabling Wi-Fi if a wireless interface is the sole default route.
		entries, _ := os.ReadDir("/sys/class/net")
		for _, e := range entries {
			if _, err := os.Stat(filepath.Join("/sys/class/net", e.Name(), "wireless")); err == nil {
				if err := s.guardDefaultRouteDown(ctx, e.Name()); err != nil {
					return NetOverview{}, err
				}
			}
		}
		if _, err := runTool(ctx, 8*time.Second, "nmcli", "radio", "wifi", "off"); err != nil {
			return NetOverview{}, err
		}
	} else {
		if _, err := runTool(ctx, 8*time.Second, "nmcli", "radio", "wifi", "on"); err != nil {
			return NetOverview{}, err
		}
	}
	return s.netOverview(ctx)
}

func (s *Service) wifiScan(ctx context.Context, iface string) (WifiScanResult, error) {
	if err := ValidateInterfaceName(iface); err != nil {
		return WifiScanResult{}, err
	}
	dev := strings.TrimSpace(iface)
	if _, err := runTool(ctx, 5*time.Second, "nmcli", "radio", "wifi", "on"); err != nil {
		return WifiScanResult{}, err
	}
	_, _ = runTool(ctx, 5*time.Second, "nmcli", "dev", "set", dev, "managed", "yes")
	out, err := runTool(ctx, 20*time.Second, "nmcli", "-t", "-f", "IN-USE,SSID,SIGNAL,SECURITY", "dev", "wifi", "list", "ifname", dev, "--rescan", "yes")
	if err != nil {
		return WifiScanResult{}, err
	}
	return WifiScanResult{
		Interface: dev,
		Networks:  ParseWifiScanList(string(out)),
	}, nil
}

func (s *Service) wifiConnect(ctx context.Context, req WifiConnectRequest) (NetOverview, error) {
	if err := ValidateInterfaceName(req.Interface); err != nil {
		return NetOverview{}, err
	}
	if err := ValidateSSID(req.SSID); err != nil {
		return NetOverview{}, err
	}
	dev := strings.TrimSpace(req.Interface)
	_, _ = runTool(ctx, 5*time.Second, "nmcli", "radio", "wifi", "on")
	_, _ = runTool(ctx, 5*time.Second, "nmcli", "dev", "set", dev, "managed", "yes")
	if req.Password == "" {
		if _, err := runTool(ctx, 30*time.Second, "nmcli", "dev", "wifi", "connect", req.SSID, "ifname", dev); err != nil {
			return NetOverview{}, err
		}
		return s.netOverview(ctx)
	}
	if err := ValidateWifiPassword(req.Password); err != nil {
		return NetOverview{}, err
	}
	// Store PSK via a 0600 NetworkManager keyfile instead of passing password on CLI argv
	// (avoids exposing the secret in /proc/<pid>/cmdline).
	connName := req.SSID
	existingType := ""
	existingSSID := ""
	profileExists := false
	if out, err := runTool(ctx, 5*time.Second, "nmcli", "-t", "-f", "connection.type,802-11-wireless.ssid", "con", "show", "id", connName); err == nil {
		profileExists = true
		kv := parseNmcliKV(string(out))
		existingType = kv["connection.type"]
		existingSSID = kv["802-11-wireless.ssid"]
	}
	createdProfile := false
	cleanupProfile := func() {
		if !createdProfile {
			return
		}
		cCtx, cCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cCancel()
		if _, delErr := runTool(cCtx, 10*time.Second, "nmcli", "con", "delete", "id", connName); delErr != nil {
			log.Printf("[syshelper] warning: cleanup newly created wifi profile %q failed: %v", connName, delErr)
		}
	}
	if profileExists {
		if existingType != "802-11-wireless" || (existingSSID != "" && existingSSID != req.SSID) {
			return NetOverview{}, fmt.Errorf("已存在同名非匹配网络连接 %q（type=%s），拒绝覆盖", connName, existingType)
		}
	} else {
		if _, err := runTool(ctx, 10*time.Second, "nmcli", "con", "add",
			"type", "wifi", "ifname", dev, "con-name", connName, "ssid", req.SSID,
			"wifi-sec.key-mgmt", "wpa-psk"); err != nil {
			return NetOverview{}, err
		}
		createdProfile = true
	}
	pwFile, err := os.CreateTemp(filepath.Join(s.cfg.StateDir, NetworkBackupRel), ".wifi-psk-*")
	if err != nil {
		cleanupProfile()
		return NetOverview{}, fmt.Errorf("创建临时密钥文件失败: %w", err)
	}
	pwPath := pwFile.Name()
	defer os.Remove(pwPath)
	if err := pwFile.Chmod(0o600); err != nil {
		_ = pwFile.Close()
		cleanupProfile()
		return NetOverview{}, err
	}
	if _, err := pwFile.WriteString("802-11-wireless-security.psk:" + req.Password + "\n"); err != nil {
		_ = pwFile.Close()
		cleanupProfile()
		return NetOverview{}, err
	}
	if err := pwFile.Close(); err != nil {
		cleanupProfile()
		return NetOverview{}, err
	}
	if _, err := runTool(ctx, 30*time.Second, "nmcli", "con", "up", "id", connName, "ifname", dev, "passwd-file", pwPath); err != nil {
		cleanupProfile()
		return NetOverview{}, err
	}
	return s.netOverview(ctx)
}

func (s *Service) netDeleteConnection(ctx context.Context, connName string) (NetOverview, error) {
	if err := ValidateConnName(connName); err != nil {
		return NetOverview{}, err
	}
	// Prevent deleting the active connection on the sole default route interface.
	defaults := s.defaultRouteInterfaces(ctx)
	if len(defaults) <= 1 {
		if out, err := runTool(ctx, 5*time.Second, "nmcli", "-t", "-f", "NAME,DEVICE", "con", "show", "--active"); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				parts := ParseNmcliTerseLine(strings.TrimRight(line, "\r"))
				if len(parts) >= 2 && parts[0] == connName && defaults[parts[1]] {
					return NetOverview{}, fmt.Errorf("硬保护拦截：禁止删除当前唯一默认路由连接 %s", connName)
				}
			}
		}
	}
	if _, err := runTool(ctx, 10*time.Second, "nmcli", "con", "delete", "id", connName); err != nil {
		return NetOverview{}, err
	}
	return s.netOverview(ctx)
}

func (s *Service) wifiDisconnect(ctx context.Context, iface string) (NetOverview, error) {
	if err := ValidateInterfaceName(iface); err != nil {
		return NetOverview{}, err
	}
	dev := strings.TrimSpace(iface)
	if err := s.guardDefaultRouteDown(ctx, dev); err != nil {
		return NetOverview{}, err
	}
	if _, err := runTool(ctx, 10*time.Second, "nmcli", "dev", "disconnect", dev); err != nil {
		return NetOverview{}, err
	}
	return s.netOverview(ctx)
}

func (s *Service) currentRollback() NetRollbackState {
	s.rbMu.Lock()
	defer s.rbMu.Unlock()
	st := s.rollbackState
	if !st.Pending {
		return NetRollbackState{Pending: false, Error: st.Error}
	}
	rem := int(time.Until(time.Unix(st.DeadlineUnix, 0)).Seconds())
	if rem < 0 {
		rem = 0
	}
	st.RemainingSec = rem
	return st
}

func (s *Service) pendingRollbackPath() string {
	return filepath.Join(s.cfg.StateDir, NetworkBackupRel, "pending.json")
}

func (s *Service) savePendingRollback(st NetRollbackState) error {
	if !st.Pending && st.Error == "" {
		if err := os.Remove(s.pendingRollbackPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return atomicWriteFile(s.pendingRollbackPath(), b, 0o600)
}

func (s *Service) autoRollbackWithRetry(connName, iface string, prevCopy map[string]string, maxRetries int, retryDelay time.Duration) {
	if maxRetries <= 0 {
		maxRetries = 1
	}
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		// Lock order: netMu -> rbMu
		s.netMu.Lock()
		s.rbMu.Lock()
		pending := s.rollbackState.Pending && s.rollbackState.Connection == connName
		s.rbMu.Unlock()
		if !pending {
			s.netMu.Unlock()
			cancel()
			return
		}
		err := s.restoreNMFromSnap(bgCtx, connName, prevCopy)
		if err == nil {
			s.resyncMacvlanForParent(bgCtx, iface)
			s.rbMu.Lock()
			if s.rollbackState.Pending && s.rollbackState.Connection == connName {
				s.rollbackState = NetRollbackState{Pending: false}
				if serr := s.savePendingRollback(s.rollbackState); serr != nil {
					log.Printf("[syshelper] error: clear pending rollback failed for %s: %v", connName, serr)
				}
			}
			s.rbMu.Unlock()
			s.netMu.Unlock()
			cancel()
			return
		}
		lastErr = err
		s.netMu.Unlock()
		cancel()
		log.Printf("[syshelper] error: auto rollback attempt %d/%d failed for %s: %v", attempt, maxRetries, connName, err)
		if attempt < maxRetries && retryDelay > 0 {
			time.Sleep(retryDelay)
		}
	}
	// Exhausted retries: exit Pending state and surface an explicit error instead of hanging at Pending=true, RemainingSec=0.
	s.rbMu.Lock()
	if s.rollbackState.Pending && s.rollbackState.Connection == connName {
		s.rollbackState = NetRollbackState{
			Pending:    false,
			Connection: connName,
			Interface:  iface,
			Error:      fmt.Sprintf("自动回滚失败（已重试 %d 次）：%v", maxRetries, lastErr),
		}
		if serr := s.savePendingRollback(s.rollbackState); serr != nil {
			log.Printf("[syshelper] error: persist failed rollback state for %s: %v", connName, serr)
		}
	}
	s.rbMu.Unlock()
}

func (s *Service) recoverPendingRollback(ctx context.Context) {
	raw, err := os.ReadFile(s.pendingRollbackPath())
	if err != nil {
		return
	}
	var st NetRollbackState
	if err := json.Unmarshal(raw, &st); err != nil || !st.Pending || st.Connection == "" {
		_ = os.Remove(s.pendingRollbackPath())
		return
	}
	rem := time.Until(time.Unix(st.DeadlineUnix, 0))
	if rem <= 0 {
		log.Printf("[syshelper] recovering expired network rollback for %s", st.Connection)
		s.rbMu.Lock()
		s.rollbackState = st
		s.rbMu.Unlock()
		snapFile := filepath.Join(s.cfg.StateDir, NetworkBackupRel, st.Connection+".snap")
		rawSnap, readErr := os.ReadFile(snapFile)
		if readErr != nil {
			s.rbMu.Lock()
			s.rollbackState = NetRollbackState{
				Pending:    false,
				Connection: st.Connection,
				Interface:  st.Interface,
				Error:      fmt.Sprintf("自动回滚失败：未找到回滚快照（%v）", readErr),
			}
			_ = s.savePendingRollback(s.rollbackState)
			s.rbMu.Unlock()
			log.Printf("[syshelper] expired network rollback missing snapshot for %s: %v", st.Connection, readErr)
			return
		}
		prev := parseNmcliKV(string(rawSnap))
		s.autoRollbackWithRetry(st.Connection, st.Interface, prev, 3, 2*time.Second)
		return
	}
	s.rbMu.Lock()
	s.rollbackState = st
	connName := st.Connection
	iface := st.Interface
	s.rollbackTimer = time.AfterFunc(rem, func() {
		snapFile := filepath.Join(s.cfg.StateDir, NetworkBackupRel, connName+".snap")
		rawSnap, readErr := os.ReadFile(snapFile)
		if readErr != nil {
			s.rbMu.Lock()
			if s.rollbackState.Pending && s.rollbackState.Connection == connName {
				s.rollbackState = NetRollbackState{
					Pending:    false,
					Connection: connName,
					Interface:  iface,
					Error:      fmt.Sprintf("自动回滚失败：未找到回滚快照（%v）", readErr),
				}
				_ = s.savePendingRollback(s.rollbackState)
			}
			s.rbMu.Unlock()
			log.Printf("[syshelper] recovered network rollback missing snapshot for %s: %v", connName, readErr)
			return
		}
		prev := parseNmcliKV(string(rawSnap))
		s.autoRollbackWithRetry(connName, iface, prev, 3, 2*time.Second)
	})
	s.rbMu.Unlock()
	log.Printf("[syshelper] restored pending network rollback timer for %s (%.0fs left)", st.Connection, rem.Seconds())
}

func (s *Service) netApply(ctx context.Context, req NetApplyRequest) (NetRollbackState, error) {
	if err := ValidateInterfaceName(req.Interface); err != nil {
		return NetRollbackState{}, err
	}
	if req.IPv4Method != "manual" && req.IPv4Method != "auto" {
		return NetRollbackState{}, fmt.Errorf("IPv4 模式仅支持 manual 或 auto")
	}
	connName := strings.TrimSpace(req.Connection)
	createdNew := false
	if connName == "" {
		saved := s.savedConnectionsByIface(ctx)
		if existing := saved[req.Interface]; existing != "" {
			connName = existing
		} else {
			connName = "hd-" + req.Interface
			if _, err := runTool(ctx, 10*time.Second, "nmcli", "con", "add",
				"type", "ethernet", "ifname", req.Interface, "con-name", connName,
				"connection.autoconnect", "yes",
				"ipv4.method", "auto", "ipv6.method", "auto"); err != nil {
				return NetRollbackState{}, err
			}
			createdNew = true
		}
	}
	if err := ValidateConnName(connName); err != nil {
		return NetRollbackState{}, err
	}
	var dnsClean []string
	var err error
	if req.IPv4Method == "manual" {
		if err := ValidateIPv4CIDR(req.Address); err != nil {
			return NetRollbackState{}, err
		}
		if strings.TrimSpace(req.Gateway) != "" {
			if err := ValidateIPv4(req.Gateway); err != nil {
				return NetRollbackState{}, err
			}
		}
		dnsClean, err = ValidateDNSList(req.DNS)
		if err != nil {
			return NetRollbackState{}, err
		}
	}
	// Snapshot previous NM properties for automatic rollback.
	snapOut, err := runTool(ctx, 5*time.Second, "nmcli", "-t", "-f", "ipv4.method,ipv4.addresses,ipv4.gateway,ipv4.dns,ipv6.method", "con", "show", connName)
	if err != nil {
		return NetRollbackState{}, err
	}
	prev := parseNmcliKV(string(snapOut))
	backupFile := filepath.Join(s.cfg.StateDir, NetworkBackupRel, connName+".snap")
	if err := atomicWriteFile(backupFile, snapOut, 0o600); err != nil {
		if createdNew {
			_, _ = runTool(ctx, 10*time.Second, "nmcli", "con", "delete", connName)
		}
		return NetRollbackState{}, fmt.Errorf("写入网络回滚快照失败，已取消应用: %w", err)
	}

	args := []string{"con", "mod", connName, "ipv4.method", req.IPv4Method}
	if req.IPv4Method == "manual" {
		args = append(args, "ipv4.addresses", strings.TrimSpace(req.Address))
		if strings.TrimSpace(req.Gateway) != "" {
			args = append(args, "ipv4.gateway", strings.TrimSpace(req.Gateway))
		} else {
			args = append(args, "ipv4.gateway", "")
		}
		args = append(args, "ipv4.dns", strings.Join(dnsClean, ","))
	} else {
		args = append(args, "ipv4.addresses", "", "ipv4.gateway", "", "ipv4.dns", "")
	}
	if req.IPv6Method == "auto" || req.IPv6Method == "ignore" {
		args = append(args, "ipv6.method", req.IPv6Method)
	}
	if _, err := runTool(ctx, 10*time.Second, "nmcli", args...); err != nil {
		if createdNew {
			_, _ = runTool(ctx, 10*time.Second, "nmcli", "con", "delete", connName)
		}
		_ = os.Remove(backupFile)
		return NetRollbackState{}, err
	}
	if _, err := runTool(ctx, 15*time.Second, "nmcli", "con", "up", connName); err != nil {
		if createdNew {
			_, _ = runTool(ctx, 10*time.Second, "nmcli", "con", "delete", connName)
		} else {
			_ = s.restoreNMFromSnap(ctx, connName, prev)
		}
		return NetRollbackState{}, err
	}

	s.rbMu.Lock()
	if s.rollbackTimer != nil {
		s.rollbackTimer.Stop()
	}
	deadline := time.Now().Add(NetworkRollbackSec * time.Second)
	prevCopy := make(map[string]string, len(prev))
	for k, v := range prev {
		prevCopy[k] = v
	}
	s.rollbackState = NetRollbackState{
		Pending:       true,
		Connection:    connName,
		Interface:     req.Interface,
		DeadlineUnix:  deadline.Unix(),
		RemainingSec:  NetworkRollbackSec,
		PreviousLabel: prev["ipv4.addresses"],
	}
	if err := s.savePendingRollback(s.rollbackState); err != nil {
		log.Printf("[syshelper] error: savePendingRollback failed for %s: %v", connName, err)
		s.rollbackState = NetRollbackState{}
		s.rbMu.Unlock()
		if createdNew {
			_, _ = runTool(ctx, 10*time.Second, "nmcli", "con", "delete", connName)
		} else {
			_ = s.restoreNMFromSnap(ctx, connName, prevCopy)
		}
		s.resyncMacvlanForParent(ctx, req.Interface)
		return NetRollbackState{}, fmt.Errorf("持久化网络回滚状态失败，已回滚修改: %w", err)
	}
	s.rollbackTimer = time.AfterFunc(NetworkRollbackSec*time.Second, func() {
		s.autoRollbackWithRetry(connName, req.Interface, prevCopy, 3, 2*time.Second)
	})
	st := s.rollbackState
	s.rbMu.Unlock()
	s.resyncMacvlanForParent(ctx, req.Interface)
	return st, nil
}

func (s *Service) restoreNMFromSnap(ctx context.Context, connName string, prev map[string]string) error {
	method := prev["ipv4.method"]
	if method == "" {
		method = "auto"
	}
	args := []string{"con", "mod", connName, "ipv4.method", method}
	if method == "manual" {
		args = append(args,
			"ipv4.addresses", prev["ipv4.addresses"],
			"ipv4.gateway", prev["ipv4.gateway"],
			"ipv4.dns", prev["ipv4.dns"],
		)
	} else {
		args = append(args, "ipv4.addresses", "", "ipv4.gateway", "", "ipv4.dns", "")
	}
	if v6 := prev["ipv6.method"]; v6 != "" {
		args = append(args, "ipv6.method", v6)
	}
	if _, err := runTool(ctx, 10*time.Second, "nmcli", args...); err != nil {
		return err
	}
	_, err := runTool(ctx, 15*time.Second, "nmcli", "con", "up", connName)
	return err
}

func (s *Service) netConfirm() (NetRollbackState, error) {
	s.rbMu.Lock()
	defer s.rbMu.Unlock()
	if s.rollbackTimer != nil {
		s.rollbackTimer.Stop()
		s.rollbackTimer = nil
	}
	s.rollbackState = NetRollbackState{Pending: false}
	if err := s.savePendingRollback(s.rollbackState); err != nil {
		log.Printf("[syshelper] error: clear pending rollback on confirm failed: %v", err)
	}
	return s.rollbackState, nil
}

func (s *Service) netRollback(ctx context.Context) (NetRollbackState, error) {
	s.rbMu.Lock()
	if s.rollbackTimer != nil {
		s.rollbackTimer.Stop()
		s.rollbackTimer = nil
	}
	prevState := s.rollbackState
	connName := prevState.Connection
	s.rbMu.Unlock()
	if connName == "" {
		s.rbMu.Lock()
		s.rollbackState = NetRollbackState{Pending: false}
		err := s.savePendingRollback(s.rollbackState)
		s.rbMu.Unlock()
		if err != nil {
			log.Printf("[syshelper] error: clear empty pending rollback failed: %v", err)
			return NetRollbackState{Pending: false}, err
		}
		return NetRollbackState{Pending: false}, nil
	}
	backupFile := filepath.Join(s.cfg.StateDir, NetworkBackupRel, connName+".snap")
	raw, err := os.ReadFile(backupFile)
	if err != nil {
		return prevState, fmt.Errorf("未找到回滚快照: %w", err)
	}
	prev := parseNmcliKV(string(raw))
	if err := s.restoreNMFromSnap(ctx, connName, prev); err != nil {
		return prevState, err
	}
	s.rbMu.Lock()
	if s.rollbackState.Connection == connName {
		s.rollbackState = NetRollbackState{Pending: false}
	}
	st := s.rollbackState
	clearErr := s.savePendingRollback(NetRollbackState{Pending: false})
	s.rbMu.Unlock()
	if clearErr != nil {
		log.Printf("[syshelper] error: clear pending rollback on rollback failed: %v", clearErr)
		return st, clearErr
	}
	if prevState.Interface != "" {
		s.resyncMacvlanForParent(ctx, prevState.Interface)
	}
	return st, nil
}

func readSysfs(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func parseIntOrZero(s string) int {
	var n int
	_, _ = fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n
}
