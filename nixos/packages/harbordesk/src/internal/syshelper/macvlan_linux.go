//go:build linux

package syshelper

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	macvlanARPChain  = "hd-mv-arp"
	macvlanFWChain   = "homelab-macvlan-host"
	dockerSocketPath = "/var/run/docker.sock"
)

type ipAddrInfo struct {
	IfName    string `json:"ifname"`
	OperState string `json:"operstate"`
	Address   string `json:"address"`
	AddrInfo  []struct {
		Family    string `json:"family"`
		Local     string `json:"local"`
		PrefixLen int    `json:"prefixlen"`
	} `json:"addr_info"`
}

func newDockerUnixClient(timeout time.Duration) *http.Client {
	sock := strings.TrimPrefix(strings.TrimSpace(os.Getenv("DOCKER_HOST")), "unix://")
	if sock == "" || !strings.HasPrefix(sock, "/") {
		sock = dockerSocketPath
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
			DisableKeepAlives: timeout > 0,
		},
	}
}

func pickHostIPForSubnet(cidrs []string, subnet string) string {
	sub, subErr := ParseIPv4PrefixStrict(subnet)
	for _, c := range cidrs {
		ipStr := ParseIPv4AddressHost(c)
		if ipStr == "" {
			continue
		}
		if subErr == nil {
			if addr, err := netip.ParseAddr(ipStr); err == nil && sub.Contains(addr) {
				return ipStr
			}
		}
	}
	return ""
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

func (s *Service) readParentNeighbors(ctx context.Context, parent string) []NeighborEntry {
	out, err := runTool(ctx, 4*time.Second, "ip", "-j", "-4", "neigh", "show", "dev", parent)
	if err != nil {
		return nil
	}
	var raw []struct {
		Dst    string   `json:"dst"`
		LLAddr string   `json:"lladdr"`
		State  []string `json:"state"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil
	}
	res := make([]NeighborEntry, 0, len(raw))
	for _, item := range raw {
		state := ""
		if len(item.State) > 0 {
			state = item.State[0]
		}
		res = append(res, NeighborEntry{
			IP:    strings.TrimSpace(item.Dst),
			MAC:   strings.TrimSpace(item.LLAddr),
			State: state,
		})
	}
	return res
}

type dockerNetworkContainers struct {
	Name       string `json:"Name"`
	Driver     string `json:"Driver"`
	Containers map[string]struct {
		Name        string `json:"Name"`
		MacAddress  string `json:"MacAddress"`
		IPv4Address string `json:"IPv4Address"`
	} `json:"Containers"`
}

func (s *Service) inspectMacvlanRoutes(ctx context.Context, entry MacvlanEntry, hostIPs []string, rangeEntries []MacvlanEntry) ([]string, bool) {
	client := newDockerUnixClient(5 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/networks/"+url.PathEscape(entry.NetworkName), nil)
	if err != nil {
		log.Printf("[syshelper] macvlan dynamic net=%s request error: %v", entry.NetworkName, err)
		return nil, false
	}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[syshelper] macvlan dynamic net=%s docker api error: %v", entry.NetworkName, err)
		return nil, false
	}
	defer resp.Body.Close()
	// nil,true means confirmed removal. A live, empty network returns a non-nil slice.
	if resp.StatusCode == http.StatusNotFound {
		return nil, true
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		log.Printf("[syshelper] macvlan dynamic net=%s docker api status=%d body=%s", entry.NetworkName, resp.StatusCode, strings.TrimSpace(string(body)))
		return nil, false
	}
	var info dockerNetworkContainers
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&info); err != nil {
		log.Printf("[syshelper] macvlan dynamic net=%s decode error: %v", entry.NetworkName, err)
		return nil, false
	}
	if info.Driver == "" {
		return nil, false
	}
	if info.Driver != "macvlan" {
		return nil, true
	}
	if NormalizeMacvlanMode(entry.Mode, entry.RouteCIDR) == MacvlanModeRange || len(info.Containers) == 0 {
		return []string{}, true
	}
	neighs := s.readParentNeighbors(ctx, entry.Parent)
	out := make([]string, 0, len(info.Containers))
	for _, ct := range info.Containers {
		if strings.TrimSpace(ct.IPv4Address) == "" {
			continue
		}
		cidr, err := ValidateDynamicContainerIP(ct.IPv4Address, ct.MacAddress, entry.Subnet, entry.Gateway, hostIPs, neighs)
		if err != nil {
			log.Printf("[syshelper] macvlan dynamic skip net=%s container=%s: %v", entry.NetworkName, ct.Name, err)
			continue
		}
		candPfx, err := ParseIPv4PrefixStrict(cidr)
		if err != nil {
			continue
		}
		conflictRange := false
		for _, re := range rangeEntries {
			if !re.HostAccess || re.RouteCIDR == "" || re.Parent == entry.Parent {
				continue
			}
			if otherPfx, err := ParseIPv4PrefixStrict(re.RouteCIDR); err == nil && PrefixesOverlap(candPfx, otherPfx) {
				log.Printf("[syshelper] macvlan dynamic skip net=%s container=%s ip=%s: overlaps range network %s (%s)", entry.NetworkName, ct.Name, cidr, re.NetworkName, re.RouteCIDR)
				conflictRange = true
				break
			}
		}
		if conflictRange {
			continue
		}
		if !slices.Contains(out, cidr) {
			out = append(out, cidr)
		}
	}
	sort.Strings(out)
	return out, true
}

func (s *Service) computeDynamicRoutes(ctx context.Context, entries []MacvlanEntry) map[string][]string {
	if s.mvDynamicRoutes == nil {
		s.mvDynamicRoutes = map[string][]string{}
	}
	next := map[string][]string{}
	rangeEntries := []MacvlanEntry{}
	for _, e := range entries {
		if e.HostAccess && NormalizeMacvlanMode(e.Mode, e.RouteCIDR) == MacvlanModeRange {
			rangeEntries = append(rangeEntries, e)
		}
	}
	hostIPsByParent := map[string][]string{}
	for _, e := range entries {
		if !e.HostAccess || NormalizeMacvlanMode(e.Mode, e.RouteCIDR) != MacvlanModeDynamic {
			continue
		}
		hostIPs, cached := hostIPsByParent[e.Parent]
		if !cached {
			if cidrs, err := s.interfaceIPv4CIDRs(ctx, e.Parent); err == nil {
				for _, c := range cidrs {
					if ip := ParseIPv4AddressHost(c); ip != "" {
						hostIPs = append(hostIPs, ip)
					}
				}
			}
			hostIPsByParent[e.Parent] = hostIPs
		}
		if cidrs, ok := s.inspectMacvlanRoutes(ctx, e, hostIPs, rangeEntries); ok {
			if cidrs != nil {
				next[e.NetworkName] = cidrs
			}
		} else {
			// Preserve previously verified routes if Docker socket is transiently unavailable.
			next[e.NetworkName] = append([]string(nil), s.mvDynamicRoutes[e.NetworkName]...)
		}
	}
	return next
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
		if e.HostAccess && NormalizeMacvlanMode(e.Mode, e.RouteCIDR) == MacvlanModeRange && e.RouteCIDR != "" {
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
	s.netMu.Lock()
	for i := range st.Entries {
		e := &st.Entries[i]
		e.Mode = NormalizeMacvlanMode(e.Mode, e.RouteCIDR)
		if e.Mode == MacvlanModeDynamic && s.mvDynamicRoutes != nil {
			e.DynamicCIDRs = append([]string(nil), s.mvDynamicRoutes[e.NetworkName]...)
		}
	}
	s.netMu.Unlock()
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

func (s *Service) applyMacvlanARPFiltersMap(ctx context.Context, byShim map[string][]string) error {
	if findTool("arptables") == "" {
		return fmt.Errorf("缺少系统工具: arptables（防止 macvlan shim 对局域网其他主机产生 ARP 冲突）")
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
		if IsManagedMacvlanShim(shim) {
			shims = append(shims, shim)
		}
	}
	sort.Strings(shims)
	for _, shim := range shims {
		cidrs := append([]string(nil), byShim[shim]...)
		sort.Strings(cidrs)
		for _, cidr := range cidrs {
			if _, err := runTool(ctx, 5*time.Second, "arptables", "-A", macvlanARPChain, "-o", shim, "--opcode", "2", "-d", cidr, "-j", "ACCEPT"); err != nil {
				return err
			}
		}
		// Never let the shim answer ARP requests from external LAN hosts (or unassigned IPs).
		if _, err := runTool(ctx, 5*time.Second, "arptables", "-A", macvlanARPChain, "-o", shim, "--opcode", "2", "-j", "DROP"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) writeMacvlanRoutesMapFile(routesByShim map[string][]string) error {
	content := FormatMacvlanRoutesMap(routesByShim)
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

func (s *Service) applyMacvlanFirewallImmediateMap(ctx context.Context, prevRoutes, nextRoutes map[string][]string) {
	if _, err := runTool(ctx, 5*time.Second, "iptables", "-w", "-nL", "nixos-fw"); err != nil {
		return
	}
	_, _ = runTool(ctx, 5*time.Second, "iptables", "-w", "-N", macvlanFWChain)
	if _, err := runTool(ctx, 5*time.Second, "iptables", "-w", "-C", "nixos-fw", "-j", macvlanFWChain); err != nil {
		_, _ = runTool(ctx, 5*time.Second, "iptables", "-w", "-I", "nixos-fw", "1", "-j", macvlanFWChain)
	}
	ports := []string{}
	if raw, err := os.ReadFile(MacvlanPortsFile); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if fields := strings.Fields(line); len(fields) == 2 {
				ports = append(ports, fields[0])
			}
		}
	}
	if strings.TrimSpace(os.Getenv("HD_SAMBA_ENABLE")) == "1" {
		ports = append(ports, "445")
	}
	// Delete stale rules immediately for removed CIDRs (homelab-docker-host-fw also reconciles host-mode ports).
	for shim, oldCIDRs := range prevRoutes {
		curSet := map[string]bool{}
		for _, c := range nextRoutes[shim] {
			curSet[c] = true
		}
		for _, c := range oldCIDRs {
			if curSet[c] {
				continue
			}
			_, _ = runTool(ctx, 3*time.Second, "iptables", "-w", "-D", macvlanFWChain, "-s", c, "-i", shim, "-p", "icmp", "-j", "nixos-fw-accept")
			for _, p := range ports {
				_, _ = runTool(ctx, 3*time.Second, "iptables", "-w", "-D", macvlanFWChain, "-s", c, "-i", shim, "-p", "tcp", "-m", "tcp", "--dport", p, "-j", "nixos-fw-accept")
			}
		}
	}
	for shim, cidrs := range nextRoutes {
		if !IsManagedMacvlanShim(shim) {
			continue
		}
		if _, err := os.Stat(filepath.Join("/sys/class/net", shim)); err != nil {
			continue
		}
		for _, c := range cidrs {
			if _, err := ParseIPv4PrefixStrict(c); err != nil {
				continue
			}
			icmpSpec := []string{"-s", c, "-i", shim, "-p", "icmp", "-j", "nixos-fw-accept"}
			if _, err := runTool(ctx, 5*time.Second, "iptables", append([]string{"-w", "-C", macvlanFWChain}, icmpSpec...)...); err != nil {
				_, _ = runTool(ctx, 5*time.Second, "iptables", append([]string{"-w", "-A", macvlanFWChain}, icmpSpec...)...)
			}
			for _, p := range ports {
				spec := []string{"-s", c, "-i", shim, "-p", "tcp", "-m", "tcp", "--dport", p, "-j", "nixos-fw-accept"}
				if _, err := runTool(ctx, 5*time.Second, "iptables", append([]string{"-w", "-C", macvlanFWChain}, spec...)...); err != nil {
					_, _ = runTool(ctx, 5*time.Second, "iptables", append([]string{"-w", "-A", macvlanFWChain}, spec...)...)
				}
			}
		}
	}
}

// Tag our routes so a helper restart can distinguish them from unrelated routes.
// During an upgrade, also recognize entries recorded by the previous version.
const managedRouteProto = "242"

func shimRoutes(ctx context.Context, shim string, previous []string) ([]string, error) {
	raw, err := runTool(ctx, 5*time.Second, "ip", "-j", "-4", "route", "show", "dev", shim)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Dst      string
		Protocol any
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	var routes []string
	for _, row := range rows {
		dst := row.Dst
		if ip, err := netip.ParseAddr(dst); err == nil && ip.Is4() {
			dst += "/32"
		}
		prefix, err := ParseIPv4PrefixStrict(dst)
		if err != nil {
			continue
		}
		dst = prefix.String()
		if fmt.Sprint(row.Protocol) == managedRouteProto || slices.Contains(previous, dst) {
			routes = append(routes, dst)
		}
	}
	sort.Strings(routes)
	return routes, nil
}

func routesPresent(ctx context.Context, desired map[string][]string) bool {
	for shim, want := range desired {
		have, err := shimRoutes(ctx, shim, want)
		if err != nil || !slices.Equal(have, want) {
			return false
		}
	}
	return true
}

func routesMapsEqual(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !slices.Equal(va, vb) {
			return false
		}
	}
	return true
}

func (s *Service) reconcileMacvlanState(ctx context.Context, prev, next MacvlanState, nextDynamic map[string][]string) error {
	if nextDynamic == nil {
		nextDynamic = s.computeDynamicRoutes(ctx, next.Entries)
	}
	prevEffective := s.mvAppliedRoutes
	if prevEffective == nil {
		prevEffective = ResolveEffectiveMacvlanRoutes(prev.Entries, s.mvDynamicRoutes)
		if raw, err := os.ReadFile(MacvlanRoutesFile); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				fields := strings.Fields(line)
				if len(fields) == 2 && IsManagedMacvlanShim(fields[0]) {
					prevEffective[fields[0]] = append(prevEffective[fields[0]], fields[1])
				}
			}
		}
	}
	nextEffective := ResolveEffectiveMacvlanRoutes(next.Entries, nextDynamic)

	// 1. Update ARP filters before bringing any new shim address UP so LAN never sees stray replies.
	if err := s.applyMacvlanARPFiltersMap(ctx, nextEffective); err != nil {
		return err
	}

	desiredByShim := map[string][]MacvlanEntry{}
	for _, e := range next.Entries {
		if e.HostAccess {
			desiredByShim[e.ShimName] = append(desiredByShim[e.ShimName], e)
		}
	}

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
			if _, err := os.Stat(filepath.Join("/sys/class/net", shim)); !os.IsNotExist(err) {
				for _, old := range prev.Entries {
					if old.ShimName == shim {
						if err := s.verifyMacvlanLink(ctx, shim, old.Parent); err != nil {
							return err
						}
						break
					}
				}
				if _, err := runTool(ctx, 5*time.Second, "ip", "link", "del", shim); err != nil {
					return err
				}
			}
			continue
		}
		parent := entries[0].Parent
		wantAddrs := map[string]bool{}
		wantAddrList := make([]string, 0, len(entries))
		for _, e := range entries {
			if ip := strings.TrimSpace(e.HostIP); ip != "" {
				cidr := ip + "/32"
				if !wantAddrs[cidr] {
					wantAddrs[cidr] = true
					wantAddrList = append(wantAddrList, cidr)
				}
			}
		}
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

		// Sync all desired hostIP/32 addresses onto the shim, removing stale addresses if parent IP changed.
		if curCIDRs, err := s.interfaceIPv4CIDRs(ctx, shim); err == nil {
			haveAddrs := map[string]bool{}
			for _, c := range curCIDRs {
				if wantAddrs[c] {
					haveAddrs[c] = true
					continue
				}
				_, _ = runTool(ctx, 5*time.Second, "ip", "addr", "del", c, "dev", shim)
			}
			addrFailed := false
			for _, wantAddr := range wantAddrList {
				if haveAddrs[wantAddr] {
					continue
				}
				if _, err := runTool(ctx, 5*time.Second, "ip", "addr", "replace", wantAddr, "dev", shim); err != nil {
					if firstErr == nil {
						firstErr = err
					}
					addrFailed = true
				}
			}
			if addrFailed {
				continue
			}
		} else {
			addrFailed := false
			for _, wantAddr := range wantAddrList {
				if _, err := runTool(ctx, 5*time.Second, "ip", "addr", "replace", wantAddr, "dev", shim); err != nil {
					if firstErr == nil {
						firstErr = err
					}
					addrFailed = true
				}
			}
			if addrFailed {
				continue
			}
		}

		if _, err := runTool(ctx, 5*time.Second, "ip", "link", "set", shim, "up"); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		desiredCIDRs := nextEffective[shim]
		desiredSet := map[string]bool{}
		for _, c := range desiredCIDRs {
			desiredSet[c] = true
		}
		actual, err := shimRoutes(ctx, shim, prevEffective[shim])
		if err != nil {
			return err
		}
		for _, oldC := range actual {
			if !desiredSet[oldC] {
				if _, err := runTool(ctx, 5*time.Second, "ip", "route", "del", oldC, "dev", shim); err != nil {
					return err
				}
			}
		}
		for _, c := range desiredCIDRs {
			if _, err := runTool(ctx, 5*time.Second, "ip", "route", "replace", c, "dev", shim, "proto", managedRouteProto); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}

	if firstErr != nil {
		// Roll back ARP filter changes so kernel state stays aligned with mvAppliedRoutes.
		_ = s.applyMacvlanARPFiltersMap(ctx, prevEffective)
		return firstErr
	}
	if err := s.writeMacvlanRoutesMapFile(nextEffective); err != nil {
		return err
	}
	s.mvDynamicRoutes = nextDynamic
	s.mvAppliedRoutes = nextEffective
	s.applyMacvlanFirewallImmediateMap(ctx, prevEffective, nextEffective)
	return nil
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
	normMode, routeCIDR, err := ValidateMacvlanParamsWithMode(req.Mode, parent, req.Subnet, req.Gateway, req.IPRange, hostIPs)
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
		Mode:        normMode,
		Subnet:      strings.TrimSpace(req.Subnet),
		Gateway:     strings.TrimSpace(req.Gateway),
		IPRange:     strings.TrimSpace(req.IPRange),
		RouteCIDR:   routeCIDR,
		HostIP:      hostIP,
		HostAccess:  true,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	if normMode == MacvlanModeRange {
		entry.IPRange = routeCIDR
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
	prevDynamic := make(map[string][]string, len(s.mvDynamicRoutes))
	for k, v := range s.mvDynamicRoutes {
		prevDynamic[k] = append([]string(nil), v...)
	}
	nextDynamic := s.computeDynamicRoutes(ctx, next.Entries)
	if err := s.reconcileMacvlanState(ctx, prev, next, nextDynamic); err != nil {
		_ = saveMacvlanState(s.cfg.StateDir, prev)
		_ = s.reconcileMacvlanState(ctx, next, prev, prevDynamic)
		return MacvlanEntry{}, fmt.Errorf("配置 macvlan 宿主机互通失败: %w", err)
	}
	if entry.Mode == MacvlanModeDynamic {
		entry.DynamicCIDRs = append([]string(nil), s.mvDynamicRoutes[entry.NetworkName]...)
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
	nextDynamic := s.computeDynamicRoutes(ctx, next.Entries)
	if err := s.reconcileMacvlanState(ctx, prev, next, nextDynamic); err != nil {
		return removed, fmt.Errorf("清理 macvlan 宿主机互通路由时出错: %w", err)
	}
	return removed, saveMacvlanState(s.cfg.StateDir, next)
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
		s.mvDynamicRoutes = map[string][]string{}
		s.mvAppliedRoutes = map[string][]string{}
		_ = s.writeMacvlanRoutesMapFile(nil)
		return nil
	}
	next := MacvlanState{Version: 1, Entries: append([]MacvlanEntry(nil), st.Entries...)}
	updated := false
	for i := range next.Entries {
		e := &next.Entries[i]
		e.Mode = NormalizeMacvlanMode(e.Mode, e.RouteCIDR)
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
	return s.reconcileMacvlanState(ctx, st, next, nil)
}

func (s *Service) syncDynamicMacvlanIfChanged(ctx context.Context) {
	s.netMu.Lock()
	defer s.netMu.Unlock()
	st, err := loadMacvlanState(s.cfg.StateDir)
	if err != nil || len(st.Entries) == 0 {
		return
	}
	nextDynamic := s.computeDynamicRoutes(ctx, st.Entries)
	next := MacvlanState{Version: st.Version, Entries: make([]MacvlanEntry, 0, len(st.Entries))}
	for _, e := range st.Entries {
		if e.HostAccess {
			if NormalizeMacvlanMode(e.Mode, e.RouteCIDR) == MacvlanModeDynamic {
				if _, present := nextDynamic[e.NetworkName]; !present {
					continue
				}
			} else if routes, known := s.inspectMacvlanRoutes(ctx, e, nil, nil); known && routes == nil {
				// A fixed pool can also be deleted outside HarborDesk.
				continue
			}
		}
		next.Entries = append(next.Entries, e)
	}
	nextEffective := ResolveEffectiveMacvlanRoutes(next.Entries, nextDynamic)
	changed := len(next.Entries) != len(st.Entries)
	if !changed && routesMapsEqual(s.mvAppliedRoutes, nextEffective) && routesPresent(ctx, nextEffective) {
		s.mvDynamicRoutes = nextDynamic
		return
	}
	if err := s.reconcileMacvlanState(ctx, st, next, nextDynamic); err != nil {
		log.Printf("[syshelper] warning: dynamic macvlan reconcile failed: %v", err)
		return
	}
	if changed {
		if err := saveMacvlanState(s.cfg.StateDir, next); err != nil {
			log.Printf("[syshelper] macvlan cleanup: %v", err)
		}
	}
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
	if err := s.reconcileMacvlanState(ctx, st, next, nil); err != nil {
		log.Printf("[syshelper] warning: resync macvlan for %s failed: %v", parent, err)
	}
}

func (s *Service) syncMacvlanOnStart(ctx context.Context) {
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

func (s *Service) watchDockerMacvlanEvents(ctx context.Context) {
	// Periodic safety reconciliation in case Docker events stream drops or neighbor changes.
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.syncDynamicMacvlanIfChanged(ctx)
			}
		}
	}()

	filter := url.QueryEscape(`{"type":["network","container"],"event":["connect","disconnect","start","die","stop","destroy"]}`)
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		s.syncDynamicMacvlanIfChanged(ctx)
		err := s.streamDockerMacvlanEventsOnce(ctx, filter)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("[syshelper] warning: docker macvlan events stream ended: %v (retry in %s)", err, backoff)
			backoff = min(backoff*2, 15*time.Second)
		} else {
			backoff = time.Second
		}
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func (s *Service) streamDockerMacvlanEventsOnce(ctx context.Context, filter string) error {
	evCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	client := newDockerUnixClient(0)
	req, err := http.NewRequestWithContext(evCtx, http.MethodGet, "http://docker/events?filters="+filter, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker events status %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
	var timer *time.Timer
	var timerC <-chan time.Time
	debounce := make(chan struct{}, 1)
	go func() {
		defer func() {
			if timer != nil {
				timer.Stop()
			}
		}()
		for {
			select {
			case <-evCtx.Done():
				return
			case <-debounce:
				if timer == nil {
					timer = time.NewTimer(150 * time.Millisecond)
				} else {
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(150 * time.Millisecond)
				}
				timerC = timer.C
			case <-timerC:
				timerC = nil
				s.syncDynamicMacvlanIfChanged(ctx)
			}
		}
	}()
	for scanner.Scan() {
		select {
		case debounce <- struct{}{}:
		default:
		}
	}
	return scanner.Err()
}
