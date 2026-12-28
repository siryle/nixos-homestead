//go:build linux

package syshelper

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	macvlanARPChain = "hd-mv-arp"
	macvlanFWChain  = "homelab-macvlan-host"
)

type ipAddrInfo struct {
	IfName   string `json:"ifname"`
	OperState string `json:"operstate"`
	Address  string `json:"address"`
	AddrInfo []struct {
		Family    string `json:"family"`
		Local     string `json:"local"`
		PrefixLen int    `json:"prefixlen"`
	} `json:"addr_info"`
}

func pickHostIPForSubnet(cidrs []string, subnet string) string {
	sub, subErr := ParseIPv4PrefixStrict(subnet)
	first := ""
	for _, c := range cidrs {
		ipStr := ParseIPv4AddressHost(c)
		if ipStr == "" {
			continue
		}
		if first == "" {
			first = ipStr
		}
		if subErr == nil {
			if addr, err := netip.ParseAddr(ipStr); err == nil && sub.Contains(addr) {
				return ipStr
			}
		}
	}
	return first
}

func (s *Service) interfaceIPv4CIDRs(ctx context.Context, iface string) ([]string, error) {
	out, err := runTool(ctx, 5*time.Second, "ip", "-j", "-4", "addr", "show", "dev", iface)
	if err != nil {
		return nil, err
	}
	var infos []ipAddrInfo
	if err := json.Unmarshal(out, &infos); err != nil {
		return nil, fmt.Errorf("解析网卡 %s IP 信息失败: %w", iface, err)
	}
	var cidrs []string
	for _, info := range infos {
		for _, a := range info.AddrInfo {
			if a.Family == "inet" && a.Local != "" {
				cidrs = append(cidrs, fmt.Sprintf("%s/%d", a.Local, a.PrefixLen))
			}
		}
	}
	return cidrs, nil
}

func (s *Service) defaultGatewayByIface(ctx context.Context) map[string]string {
	outMap := map[string]string{}
	out, err := runTool(ctx, 5*time.Second, "ip", "route", "show", "default")
	if err != nil {
		return outMap
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		var gw, dev string
		for i := 0; i < len(fields)-1; i++ {
			switch fields[i] {
			case "via":
				gw = fields[i+1]
			case "dev":
				dev = fields[i+1]
			}
		}
		if dev != "" && gw != "" {
			if _, exists := outMap[dev]; !exists {
				outMap[dev] = gw
			}
		}
	}
	return outMap
}

func (s *Service) isValidMacvlanParent(name string) error {
	if err := ValidateInterfaceName(name); err != nil {
		return err
	}
	if IsManagedMacvlanShim(name) || name == "lo" || name == "docker0" || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") {
		return fmt.Errorf("网卡 %q 不能作为 macvlan 父网卡", name)
	}
	dir := filepath.Join("/sys/class/net", name)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("父网卡 %q 不存在", name)
	}
	if _, err := os.Stat(filepath.Join(dir, "wireless")); err == nil {
		return fmt.Errorf("无线网卡 %q 不支持 macvlan", name)
	}
	if _, err := os.Stat(filepath.Join(dir, "phy80211")); err == nil {
		return fmt.Errorf("无线网卡 %q 不支持 macvlan", name)
	}
	return nil
}

func (s *Service) macvlanParents(ctx context.Context) ([]MacvlanParent, error) {
	st, _ := loadMacvlanState(s.cfg.StateDir)
	usedCIDRs := []string{}
	for _, e := range st.Entries {
		if e.HostAccess && e.RouteCIDR != "" {
			usedCIDRs = append(usedCIDRs, e.RouteCIDR)
		}
	}
	gwByIface := s.defaultGatewayByIface(ctx)
	defaultIfaces := s.defaultRouteInterfaces(ctx)
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return nil, err
	}
	out := []MacvlanParent{}
	for _, e := range entries {
		name := e.Name()
		if err := s.isValidMacvlanParent(name); err != nil {
			continue
		}
		dir := filepath.Join("/sys/class/net", name)
		driver := ""
		if target, err := os.Readlink(filepath.Join(dir, "device", "driver")); err == nil {
			driver = filepath.Base(target)
		}
		speed := parseIntOrZero(readSysfs(filepath.Join(dir, "speed")))
		if speed < 0 {
			speed = 0
		}
		p := MacvlanParent{
			Name:         name,
			Driver:       driver,
			MAC:          readSysfs(filepath.Join(dir, "address")),
			SpeedMbps:    speed,
			State:        strings.ToUpper(readSysfs(filepath.Join(dir, "operstate"))),
			Gateway:      gwByIface[name],
			DefaultRoute: defaultIfaces[name],
			ShimName:     MacvlanShimName(name),
		}
		if cidrs, err := s.interfaceIPv4CIDRs(ctx, name); err == nil && len(cidrs) > 0 {
			if pfx, err := netip.ParsePrefix(cidrs[0]); err == nil && pfx.Addr().Is4() {
				p.IPv4 = pfx.Addr().String()
				p.Subnet = pfx.Masked().String()
				p.SuggestedIPRange = SuggestMacvlanIPRange(p.Subnet, p.IPv4, p.Gateway, usedCIDRs)
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DefaultRoute != out[j].DefaultRoute {
			return out[i].DefaultRoute
		}
		if (out[i].IPv4 != "") != (out[j].IPv4 != "") {
			return out[i].IPv4 != ""
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func macvlanModuleReady() bool {
	if _, err := os.Stat("/sys/module/macvlan"); err == nil {
		return true
	}
	return false
}

func (s *Service) macvlanStatus(ctx context.Context) (MacvlanStatus, error) {
	st, err := loadMacvlanState(s.cfg.StateDir)
	if err != nil {
		return MacvlanStatus{}, err
	}
	parents, _ := s.macvlanParents(ctx)
	status := MacvlanStatus{
		Entries:        st.Entries,
		Parents:        parents,
		ArptablesReady: findTool("arptables") != "",
		ModuleReady:    macvlanModuleReady(),
	}
	if !status.ArptablesReady {
		status.Notice = "未检测到 arptables，宿主机互通接口可能产生 ARP 冲突"
	}
	return status, nil
}

func writeProcSysctl(path, value string) error {
	return os.WriteFile(path, []byte(value+"\n"), 0o644)
}

func (s *Service) verifyMacvlanLink(ctx context.Context, shim, parent string) error {
	out, err := runTool(ctx, 5*time.Second, "ip", "-j", "-d", "link", "show", "dev", shim)
	if err != nil {
		return err
	}
	var links []struct {
		Link     string `json:"link"`
		LinkInfo struct {
			InfoKind string `json:"info_kind"`
		} `json:"linkinfo"`
	}
	if err := json.Unmarshal(out, &links); err != nil || len(links) == 0 {
		return fmt.Errorf("无法校验接口 %s 类型", shim)
	}
	if links[0].LinkInfo.InfoKind != "macvlan" {
		return fmt.Errorf("已存在同名非 macvlan 接口 %s（类型: %s），拒绝修改", shim, links[0].LinkInfo.InfoKind)
	}
	if parent != "" && links[0].Link != "" && links[0].Link != parent {
		return fmt.Errorf("接口 %s 已绑定到 %s，与期望父网卡 %s 不一致", shim, links[0].Link, parent)
	}
	return nil
}

func (s *Service) applyMacvlanARPFilters(ctx context.Context, entries []MacvlanEntry) error {
	if findTool("arptables") == "" {
		return fmt.Errorf("缺少系统工具: arptables（防止 macvlan shim 对局域网其他主机产生 ARP 冲突）")
	}
	// Group active route CIDRs by shim interface.
	byShim := map[string][]string{}
	for _, e := range entries {
		if !e.HostAccess || !IsManagedMacvlanShim(e.ShimName) {
			continue
		}
		if _, err := ParseIPv4PrefixStrict(e.RouteCIDR); err != nil {
			continue
		}
		if !slices.Contains(byShim[e.ShimName], e.RouteCIDR) {
			byShim[e.ShimName] = append(byShim[e.ShimName], e.RouteCIDR)
		}
	}
	_, _ = runTool(ctx, 5*time.Second, "arptables", "-N", macvlanARPChain)
	if _, err := runTool(ctx, 5*time.Second, "arptables", "-C", "OUTPUT", "-j", macvlanARPChain); err != nil {
		if _, err2 := runTool(ctx, 5*time.Second, "arptables", "-I", "OUTPUT", "1", "-j", macvlanARPChain); err2 != nil {
			return err2
		}
	}
	if _, err := runTool(ctx, 5*time.Second, "arptables", "-F", macvlanARPChain); err != nil {
		return err
	}
	shims := make([]string, 0, len(byShim))
	for shim := range byShim {
		shims = append(shims, shim)
	}
	sort.Strings(shims)
	for _, shim := range shims {
		cidrs := byShim[shim]
		sort.Strings(cidrs)
		for _, cidr := range cidrs {
			if _, err := runTool(ctx, 5*time.Second, "arptables", "-A", macvlanARPChain, "-o", shim, "--opcode", "2", "-d", cidr, "-j", "ACCEPT"); err != nil {
				return err
			}
		}
		// Never let the shim answer ARP requests from external LAN hosts.
		if _, err := runTool(ctx, 5*time.Second, "arptables", "-A", macvlanARPChain, "-o", shim, "--opcode", "2", "-j", "DROP"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) writeMacvlanRoutesFile(entries []MacvlanEntry) error {
	content := FormatMacvlanRoutesFile(entries)
	dir := filepath.Dir(MacvlanRoutesFile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".routes-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.WriteString(content); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, MacvlanRoutesFile)
}

func (s *Service) applyMacvlanFirewallImmediate(ctx context.Context, entries []MacvlanEntry) {
	if _, err := runTool(ctx, 5*time.Second, "iptables", "-w", "-nL", "nixos-fw"); err != nil {
		return
	}
	_, _ = runTool(ctx, 5*time.Second, "iptables", "-w", "-N", macvlanFWChain)
	if _, err := runTool(ctx, 5*time.Second, "iptables", "-w", "-C", "nixos-fw", "-j", macvlanFWChain); err != nil {
		_, _ = runTool(ctx, 5*time.Second, "iptables", "-w", "-I", "nixos-fw", "1", "-j", macvlanFWChain)
	}
	ports := []string{}
	if p := strings.TrimSpace(os.Getenv("HD_HARBORDESK_PORT")); p != "" {
		ports = append(ports, p)
	}
	if strings.TrimSpace(os.Getenv("HD_SAMBA_ENABLE")) == "1" {
		ports = append(ports, "445")
	}
	for _, e := range entries {
		if !e.HostAccess || !IsManagedMacvlanShim(e.ShimName) {
			continue
		}
		if _, err := ParseIPv4PrefixStrict(e.RouteCIDR); err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join("/sys/class/net", e.ShimName)); err != nil {
			continue
		}
		icmpSpec := []string{"-s", e.RouteCIDR, "-i", e.ShimName, "-p", "icmp", "-j", "nixos-fw-accept"}
		if _, err := runTool(ctx, 5*time.Second, "iptables", append([]string{"-w", "-C", macvlanFWChain}, icmpSpec...)...); err != nil {
			_, _ = runTool(ctx, 5*time.Second, "iptables", append([]string{"-w", "-A", macvlanFWChain}, icmpSpec...)...)
		}
		for _, p := range ports {
			spec := []string{"-s", e.RouteCIDR, "-i", e.ShimName, "-p", "tcp", "-m", "tcp", "--dport", p, "-j", "nixos-fw-accept"}
			if _, err := runTool(ctx, 5*time.Second, "iptables", append([]string{"-w", "-C", macvlanFWChain}, spec...)...); err != nil {
				_, _ = runTool(ctx, 5*time.Second, "iptables", append([]string{"-w", "-A", macvlanFWChain}, spec...)...)
			}
		}
	}
}

func (s *Service) reconcileMacvlanState(ctx context.Context, prev, next MacvlanState) error {
	// 1. Update ARP filters before bringing any new shim address UP so LAN never sees stray replies.
	if err := s.applyMacvlanARPFilters(ctx, next.Entries); err != nil {
		return err
	}

	// Group desired entries by shim.
	desiredByShim := map[string][]MacvlanEntry{}
	for _, e := range next.Entries {
		if e.HostAccess {
			desiredByShim[e.ShimName] = append(desiredByShim[e.ShimName], e)
		}
	}

	// Track all shims from previous state as well so removed ones are torn down.
	allShims := map[string]bool{}
	for _, e := range prev.Entries {
		if e.HostAccess && IsManagedMacvlanShim(e.ShimName) {
			allShims[e.ShimName] = true
		}
	}
	for shim := range desiredByShim {
		allShims[shim] = true
	}

	var firstErr error
	for shim := range allShims {
		entries := desiredByShim[shim]
		if len(entries) == 0 {
			_, _ = runTool(ctx, 5*time.Second, "ip", "link", "del", shim)
			continue
		}
		parent := entries[0].Parent
		hostIP := entries[0].HostIP
		if err := s.isValidMacvlanParent(parent); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if _, err := os.Stat(filepath.Join("/sys/class/net", shim)); err != nil {
			if _, err2 := runTool(ctx, 5*time.Second, "ip", "link", "add", shim, "link", parent, "type", "macvlan", "mode", "bridge"); err2 != nil {
				if firstErr == nil {
					firstErr = err2
				}
				continue
			}
		} else if err := s.verifyMacvlanLink(ctx, shim, parent); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		// Configure strict ARP isolation on the shim BEFORE bringing it up.
		for k, v := range map[string]string{
			"arp_ignore":   "1",
			"arp_announce": "2",
			"arp_notify":   "0",
			"rp_filter":    "2",
		} {
			p := filepath.Join("/proc/sys/net/ipv4/conf", shim, k)
			if err := writeProcSysctl(p, v); err != nil {
				log.Printf("[syshelper] warning: sysctl %s=%s failed: %v", p, v, err)
			}
		}

		// Sync hostIP/32 onto the shim, removing stale addresses if parent IP changed.
		wantAddr := hostIP + "/32"
		if curCIDRs, err := s.interfaceIPv4CIDRs(ctx, shim); err == nil {
			hasWant := false
			for _, c := range curCIDRs {
				if c == wantAddr {
					hasWant = true
					continue
				}
				_, _ = runTool(ctx, 5*time.Second, "ip", "addr", "del", c, "dev", shim)
			}
			if !hasWant {
				if _, err := runTool(ctx, 5*time.Second, "ip", "addr", "replace", wantAddr, "dev", shim); err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
			}
		} else if _, err := runTool(ctx, 5*time.Second, "ip", "addr", "replace", wantAddr, "dev", shim); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		if _, err := runTool(ctx, 5*time.Second, "ip", "link", "set", shim, "up"); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		// Remove stale routes that belonged to previous state on this shim.
		desiredCIDRs := map[string]bool{}
		for _, e := range entries {
			desiredCIDRs[e.RouteCIDR] = true
		}
		for _, pe := range prev.Entries {
			if pe.ShimName == shim && pe.RouteCIDR != "" && !desiredCIDRs[pe.RouteCIDR] {
				_, _ = runTool(ctx, 5*time.Second, "ip", "route", "del", pe.RouteCIDR, "dev", shim)
			}
		}
		for _, e := range entries {
			if _, err := runTool(ctx, 5*time.Second, "ip", "route", "replace", e.RouteCIDR, "dev", shim); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}

	if err := s.writeMacvlanRoutesFile(next.Entries); err != nil {
		log.Printf("[syshelper] warning: write %s failed: %v", MacvlanRoutesFile, err)
	}
	s.applyMacvlanFirewallImmediate(ctx, next.Entries)
	return firstErr
}

func (s *Service) macvlanSync(ctx context.Context, req MacvlanSyncRequest) (MacvlanEntry, error) {
	name := strings.TrimSpace(req.NetworkName)
	if !reMacvlanNetName.MatchString(name) {
		return MacvlanEntry{}, fmt.Errorf("网络名称 %q 不合法", name)
	}
	if !req.HostAccess {
		return s.macvlanRemoveEntry(ctx, name)
	}
	parent := strings.TrimSpace(req.Parent)
	if err := s.isValidMacvlanParent(parent); err != nil {
		return MacvlanEntry{}, err
	}
	hostCIDRs, err := s.interfaceIPv4CIDRs(ctx, parent)
	if err != nil {
		return MacvlanEntry{}, err
	}
	if len(hostCIDRs) == 0 {
		return MacvlanEntry{}, fmt.Errorf("父网卡 %s 当前没有有效的 IPv4 地址，无法启用宿主机互通", parent)
	}
	hostIPs := make([]string, 0, len(hostCIDRs))
	for _, c := range hostCIDRs {
		if ip := ParseIPv4AddressHost(c); ip != "" {
			hostIPs = append(hostIPs, ip)
		}
	}
	if len(hostIPs) == 0 {
		return MacvlanEntry{}, fmt.Errorf("父网卡 %s 未获取到 IPv4 主机地址", parent)
	}
	routeCIDR, err := ValidateMacvlanParams(parent, req.Subnet, req.Gateway, req.IPRange, hostIPs)
	if err != nil {
		return MacvlanEntry{}, err
	}

	prev, err := loadMacvlanState(s.cfg.StateDir)
	if err != nil {
		return MacvlanEntry{}, err
	}
	hostIP := pickHostIPForSubnet(hostCIDRs, req.Subnet)
	if hostIP == "" {
		return MacvlanEntry{}, fmt.Errorf("父网卡 %s 未获取到 IPv4 主机地址", parent)
	}
	entry := MacvlanEntry{
		NetworkName: name,
		Parent:      parent,
		ShimName:    MacvlanShimName(parent),
		Subnet:      strings.TrimSpace(req.Subnet),
		Gateway:     strings.TrimSpace(req.Gateway),
		IPRange:     routeCIDR,
		RouteCIDR:   routeCIDR,
		HostIP:      hostIP,
		HostAccess:  true,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	if err := ValidateMacvlanNoOverlap(entry, prev.Entries); err != nil {
		return MacvlanEntry{}, err
	}
	next := MacvlanState{Version: 1, Entries: make([]MacvlanEntry, 0, len(prev.Entries)+1)}
	for _, item := range prev.Entries {
		if item.NetworkName == name {
			entry.CreatedAt = item.CreatedAt
			continue
		}
		next.Entries = append(next.Entries, item)
	}
	next.Entries = append(next.Entries, entry)
	if err := saveMacvlanState(s.cfg.StateDir, next); err != nil {
		return MacvlanEntry{}, err
	}
	if err := s.reconcileMacvlanState(ctx, prev, next); err != nil {
		// Roll back state and kernel changes on failure.
		_ = saveMacvlanState(s.cfg.StateDir, prev)
		_ = s.reconcileMacvlanState(ctx, next, prev)
		return MacvlanEntry{}, fmt.Errorf("配置 macvlan 宿主机互通失败: %w", err)
	}
	return entry, nil
}

func (s *Service) macvlanRemoveEntry(ctx context.Context, name string) (MacvlanEntry, error) {
	name = strings.TrimSpace(name)
	prev, err := loadMacvlanState(s.cfg.StateDir)
	if err != nil {
		return MacvlanEntry{}, err
	}
	var removed MacvlanEntry
	found := false
	next := MacvlanState{Version: 1, Entries: make([]MacvlanEntry, 0, len(prev.Entries))}
	for _, item := range prev.Entries {
		if item.NetworkName == name {
			removed = item
			found = true
			continue
		}
		next.Entries = append(next.Entries, item)
	}
	if !found {
		return MacvlanEntry{NetworkName: name}, nil
	}
	if err := saveMacvlanState(s.cfg.StateDir, next); err != nil {
		return MacvlanEntry{}, err
	}
	if err := s.reconcileMacvlanState(ctx, prev, next); err != nil {
		return removed, fmt.Errorf("清理 macvlan 宿主机互通路由时出错: %w", err)
	}
	return removed, nil
}

// SyncAllMacvlan restores all persisted macvlan host-access shims, ARP rules, and routes.
func (s *Service) SyncAllMacvlan(ctx context.Context) error {
	s.netMu.Lock()
	defer s.netMu.Unlock()
	st, err := loadMacvlanState(s.cfg.StateDir)
	if err != nil {
		return err
	}
	if len(st.Entries) == 0 {
		_ = s.writeMacvlanRoutesFile(nil)
		return nil
	}
	next := MacvlanState{Version: 1, Entries: append([]MacvlanEntry(nil), st.Entries...)}
	updated := false
	for i := range next.Entries {
		e := &next.Entries[i]
		if !e.HostAccess {
			continue
		}
		if cidrs, err := s.interfaceIPv4CIDRs(ctx, e.Parent); err == nil && len(cidrs) > 0 {
			if ip := pickHostIPForSubnet(cidrs, e.Subnet); ip != "" && ip != e.HostIP {
				e.HostIP = ip
				updated = true
			}
		}
	}
	if updated {
		if err := saveMacvlanState(s.cfg.StateDir, next); err != nil {
			return err
		}
	}
	return s.reconcileMacvlanState(ctx, st, next)
}

func (s *Service) resyncMacvlanForParent(ctx context.Context, parent string) {
	st, err := loadMacvlanState(s.cfg.StateDir)
	if err != nil || len(st.Entries) == 0 {
		return
	}
	relevant := false
	for _, e := range st.Entries {
		if e.HostAccess && e.Parent == parent {
			relevant = true
			break
		}
	}
	if !relevant {
		return
	}
	hostCIDRs, err := s.interfaceIPv4CIDRs(ctx, parent)
	if err != nil || len(hostCIDRs) == 0 {
		return
	}
	next := MacvlanState{Version: 1, Entries: append([]MacvlanEntry(nil), st.Entries...)}
	changed := false
	for i := range next.Entries {
		if next.Entries[i].HostAccess && next.Entries[i].Parent == parent {
			targetIP := pickHostIPForSubnet(hostCIDRs, next.Entries[i].Subnet)
			if targetIP != "" && next.Entries[i].HostIP != targetIP {
				next.Entries[i].HostIP = targetIP
				changed = true
			}
		}
	}
	if changed {
		if err := saveMacvlanState(s.cfg.StateDir, next); err != nil {
			log.Printf("[syshelper] warning: save macvlan.json after IP change failed: %v", err)
			return
		}
	}
	if err := s.reconcileMacvlanState(ctx, st, next); err != nil {
		log.Printf("[syshelper] warning: resync macvlan for %s failed: %v", parent, err)
	}
}

func (s *Service) syncMacvlanOnStart(ctx context.Context) {
	// Wait briefly at boot for NetworkManager to finish assigning parent IPv4 addresses.
	for attempt := 0; attempt < 12; attempt++ {
		if ctx.Err() != nil {
			return
		}
		err := s.SyncAllMacvlan(ctx)
		if err == nil {
			return
		}
		log.Printf("[syshelper] macvlan startup sync attempt %d failed: %v", attempt+1, err)
		t := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
