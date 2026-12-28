package syshelper

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reMacvlanNetName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	reMacvlanShim    = regexp.MustCompile(`^(shim-|hdmv-)[A-Za-z0-9_.:-]{1,10}$`)
)

// MacvlanShimName derives a deterministic Linux interface name (<= 15 bytes)
// for a parent NIC's host-access macvlan shim.
func MacvlanShimName(parent string) string {
	parent = strings.TrimSpace(parent)
	candidate := "shim-" + parent
	if len(candidate) <= 15 && reMacvlanShim.MatchString(candidate) {
		return candidate
	}
	sum := sha256.Sum256([]byte(parent))
	return "hdmv-" + hex.EncodeToString(sum[:])[:10]
}

// IsManagedMacvlanShim reports whether name matches HarborDesk's macvlan shim naming convention.
func IsManagedMacvlanShim(name string) bool {
	return reMacvlanShim.MatchString(strings.TrimSpace(name))
}

func ParseIPv4PrefixStrict(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("无效的 IPv4 CIDR: %q", s)
	}
	return p.Masked(), nil
}

func PrefixesOverlap(a, b netip.Prefix) bool {
	return a.Overlaps(b)
}

func PrefixContainsPrefix(outer, inner netip.Prefix) bool {
	return outer.Bits() <= inner.Bits() && outer.Contains(inner.Addr()) && outer.Contains(lastAddrInPrefix(inner))
}

func lastAddrInPrefix(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	hostBits := 32 - p.Bits()
	val := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	if hostBits > 0 {
		mask := (uint32(1) << hostBits) - 1
		val |= mask
	}
	return netip.AddrFrom4([4]byte{byte(val >> 24), byte(val >> 16), byte(val >> 8), byte(val)})
}

// ValidateMacvlanParams verifies macvlan subnet, gateway, ip-range, and host IPs,
// returning the exact IPv4 CIDR to route via the host-access shim interface.
func ValidateMacvlanParams(parent, subnet, gateway, ipRange string, hostIPs []string) (string, error) {
	if err := ValidateInterfaceName(parent); err != nil {
		return "", err
	}
	if IsManagedMacvlanShim(parent) || parent == "lo" || parent == "docker0" || strings.HasPrefix(parent, "br-") || strings.HasPrefix(parent, "veth") {
		return "", fmt.Errorf("父网卡 %q 不能用于创建 macvlan 网络", parent)
	}
	sub, err := ParseIPv4PrefixStrict(subnet)
	if err != nil {
		return "", fmt.Errorf("子网%w", err)
	}
	if sub.Bits() < 8 || sub.Bits() > 30 {
		return "", fmt.Errorf("子网掩码长度须在 /8 到 /30 之间")
	}
	if strings.TrimSpace(gateway) != "" {
		gw, err := netip.ParseAddr(strings.TrimSpace(gateway))
		if err != nil || !gw.Is4() {
			return "", fmt.Errorf("网关地址 %q 不是有效的 IPv4 地址", gateway)
		}
		if !sub.Contains(gw) {
			return "", fmt.Errorf("网关 %s 不在子网 %s 内", gw, sub)
		}
	}
	rawRange := strings.TrimSpace(ipRange)
	if rawRange == "" {
		return "", fmt.Errorf("启用宿主机互通时必须指定不与 DHCP、网关和宿主机冲突的容器 IP 范围（ipRange CIDR）")
	}
	rng, err := ParseIPv4PrefixStrict(rawRange)
	if err != nil {
		return "", fmt.Errorf("容器 IP 范围%w", err)
	}
	if rng == sub {
		return "", fmt.Errorf("启用宿主机互通时，容器 IP 范围不能等于整个宿主机子网 %s（否则会劫持局域网与网关流量）", sub)
	}
	if !PrefixContainsPrefix(sub, rng) {
		return "", fmt.Errorf("容器 IP 范围 %s 必须完全位于子网 %s 内", rng, sub)
	}
	if rng.Bits() > 31 {
		return "", fmt.Errorf("容器 IP 范围掩码不能大于 /31")
	}
	if strings.TrimSpace(gateway) != "" {
		gw, _ := netip.ParseAddr(strings.TrimSpace(gateway))
		if rng.Contains(gw) {
			return "", fmt.Errorf("容器 IP 范围 %s 不能包含网关 %s（否则会劫持宿主机访问网关的流量）", rng, gw)
		}
	}
	for _, rawHost := range hostIPs {
		h := strings.TrimSpace(rawHost)
		if h == "" {
			continue
		}
		addr, err := netip.ParseAddr(h)
		if err != nil {
			if p, perr := netip.ParsePrefix(h); perr == nil {
				addr = p.Addr()
			} else {
				continue
			}
		}
		if addr.Is4() && rng.Contains(addr) {
			return "", fmt.Errorf("容器 IP 范围 %s 不能包含宿主机 IP %s", rng, addr)
		}
	}
	return rng.String(), nil
}

// ValidateMacvlanNoOverlap ensures candidate does not overlap any existing host-access route CIDR.
func ValidateMacvlanNoOverlap(candidate MacvlanEntry, existing []MacvlanEntry) error {
	candPfx, err := ParseIPv4PrefixStrict(candidate.RouteCIDR)
	if err != nil {
		return err
	}
	for _, item := range existing {
		if item.NetworkName == candidate.NetworkName {
			continue
		}
		if !item.HostAccess || strings.TrimSpace(item.RouteCIDR) == "" {
			continue
		}
		otherPfx, err := ParseIPv4PrefixStrict(item.RouteCIDR)
		if err != nil {
			continue
		}
		if PrefixesOverlap(candPfx, otherPfx) {
			return fmt.Errorf("容器 IP 范围 %s 与已有 macvlan 网络 %q（%s）重叠", candPfx, item.NetworkName, otherPfx)
		}
	}
	return nil
}

// SuggestMacvlanIPRange picks a safe, non-overlapping IPv4 CIDR block inside subnet
// avoiding hostIP, gateway, and existing registered route CIDRs (prefers /27, then /28).
func SuggestMacvlanIPRange(subnet, hostIP, gateway string, used []string) string {
	sub, err := ParseIPv4PrefixStrict(subnet)
	if err != nil || sub.Bits() >= 30 {
		return ""
	}
	avoidAddrs := []netip.Addr{}
	for _, raw := range []string{hostIP, gateway} {
		if a, err := netip.ParseAddr(strings.TrimSpace(raw)); err == nil && a.Is4() {
			avoidAddrs = append(avoidAddrs, a)
		}
	}
	avoidPrefixes := []netip.Prefix{}
	for _, raw := range used {
		if p, err := ParseIPv4PrefixStrict(raw); err == nil {
			avoidPrefixes = append(avoidPrefixes, p)
		}
	}
	baseBytes := sub.Addr().As4()
	baseVal := uint64(baseBytes[0])<<24 | uint64(baseBytes[1])<<16 | uint64(baseBytes[2])<<8 | uint64(baseBytes[3])
	endBytes := lastAddrInPrefix(sub).As4()
	endVal := uint64(endBytes[0])<<24 | uint64(endBytes[1])<<16 | uint64(endBytes[2])<<8 | uint64(endBytes[3])

	for _, targetBits := range []int{27, 28, 29} {
		if targetBits <= sub.Bits() {
			continue
		}
		step := uint64(1) << (32 - targetBits)
		// Search from the upper half down (commonly outside home router DHCP pools).
		// Skip the highest block if it contains the gateway (e.g., .254 in /24).
		for v := endVal + 1; v >= baseVal+step; v -= step {
			start := v - step
			if start < baseVal {
				break
			}
			cand := netip.PrefixFrom(netip.AddrFrom4([4]byte{
				byte(start >> 24), byte(start >> 16), byte(start >> 8), byte(start),
			}), targetBits)
			if cand == sub {
				continue
			}
			conflict := false
			for _, a := range avoidAddrs {
				if cand.Contains(a) {
					conflict = true
					break
				}
			}
			if !conflict {
				for _, p := range avoidPrefixes {
					if cand.Overlaps(p) {
						conflict = true
						break
					}
				}
			}
			if !conflict {
				return cand.String()
			}
		}
	}
	return ""
}

func FormatMacvlanRoutesFile(entries []MacvlanEntry) string {
	var b strings.Builder
	for _, e := range entries {
		if !e.HostAccess {
			continue
		}
		shim := strings.TrimSpace(e.ShimName)
		cidr := strings.TrimSpace(e.RouteCIDR)
		if !IsManagedMacvlanShim(shim) {
			continue
		}
		if _, err := ParseIPv4PrefixStrict(cidr); err != nil {
			continue
		}
		fmt.Fprintf(&b, "%s %s\n", shim, cidr)
	}
	return b.String()
}

func ParseIPv4AddressHost(cidr string) string {
	ip, _, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil || ip.To4() == nil {
		return ""
	}
	return ip.String()
}

func loadMacvlanState(stateDir string) (MacvlanState, error) {
	path := filepath.Join(stateDir, MacvlanStateRel)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return MacvlanState{Version: 1, Entries: []MacvlanEntry{}}, nil
		}
		return MacvlanState{}, err
	}
	var st MacvlanState
	if err := json.Unmarshal(raw, &st); err != nil {
		return MacvlanState{}, fmt.Errorf("解析 macvlan.json 失败: %w", err)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Entries == nil {
		st.Entries = []MacvlanEntry{}
	}
	return st, nil
}

func saveMacvlanState(stateDir string, st MacvlanState) error {
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Entries == nil {
		st.Entries = []MacvlanEntry{}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeBundleFileAtomic(filepath.Join(stateDir, MacvlanStateRel), data, 0o600)
}
