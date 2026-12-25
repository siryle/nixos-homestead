package stackpier

import (
	"net"
	"regexp"
	"strconv"
	"strings"
)

var portPattern = regexp.MustCompile(`^(?:(.+):)?(\d+(?:-\d+)?)(?:->|:)(\d+(?:-\d+)?)(?:/(tcp|udp|sctp))?$`)

func portMappings(ports string) []PortMapping {
	result := []PortMapping{}
	positions := map[string]int{}
	valid := func(s string) bool {
		parts := strings.Split(s, "-")
		first, _ := strconv.Atoi(parts[0])
		last := first
		if len(parts) > 1 {
			last, _ = strconv.Atoi(parts[1])
		}
		return first > 0 && first <= last && last <= 65535
	}
	for _, entry := range strings.Split(ports, ",") {
		m := portPattern.FindStringSubmatch(strings.TrimSpace(entry))
		if m == nil {
			continue
		}
		ip := strings.Trim(m[1], "[]")
		if ip != "" && net.ParseIP(ip) == nil {
			continue
		}
		if !valid(m[2]) || !valid(m[3]) {
			continue
		}
		protocol := m[4]
		if protocol == "" {
			protocol = "tcp"
		}
		local := net.ParseIP(ip).IsLoopback()
		key := m[2] + ":" + m[3] + "/" + protocol
		if pos, ok := positions[key]; ok {
			result[pos].LocalOnly = result[pos].LocalOnly && local
			noteBind(&result[pos], ip)
			continue
		}
		positions[key] = len(result)
		item := PortMapping{HostPort: m[2], ContainerPort: m[3], Protocol: protocol, LocalOnly: local}
		noteBind(&item, ip)
		result = append(result, item)
	}
	return result
}

// A wildcard bind keeps using the StackPier host. Two different addresses cannot share one link.
func noteBind(p *PortMapping, ip string) {
	if ip == "" || ip == "0.0.0.0" || ip == "::" || net.ParseIP(ip).IsLoopback() || p.Ambiguous {
		return
	}
	if p.HostIP == "" {
		p.HostIP = ip
		return
	}
	if p.HostIP != ip {
		p.HostIP = ""
		p.Ambiguous = true
	}
}
