package httpx

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
)

// WriteJSON encodes payload as UTF-8 JSON with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("httpx: write JSON response failed: %v", err)
	}
}

// WriteError encodes an error message as {"error": msg}.
func WriteError(w http.ResponseWriter, status int, msg string) {
	WriteJSON(w, status, map[string]string{"error": msg})
}

// SameOriginOK verifies that an Origin header matches the request Host
// with an http/https scheme and no userinfo component.
func SameOriginOK(origin, host string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" || host == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.User != nil {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

// CSVSafe neutralizes spreadsheet formula injection in CSV cell values.
func CSVSafe(s string) string {
	if s == "" {
		return ""
	}
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if trimmed != "" {
		switch trimmed[0] {
		case '=', '+', '-', '@':
			return "'" + s
		}
	}
	switch s[0] {
	case '\t', '\r', '\n':
		return "'" + s
	}
	return s
}

var (
	trustedProxyMu    sync.RWMutex
	trustedProxyEnv   string
	trustedProxyCIDRs []netip.Prefix
	trustedProxyReady bool
)

// ParseTrustedProxies parses a comma-separated list of IP addresses or CIDR ranges.
func ParseTrustedProxies(raw string) []netip.Prefix {
	var out []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		tok := strings.TrimSpace(part)
		if tok == "" {
			continue
		}
		if pfx, err := netip.ParsePrefix(tok); err == nil {
			out = append(out, pfx.Masked())
			continue
		}
		if addr, err := netip.ParseAddr(tok); err == nil {
			addr = addr.Unmap()
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	return out
}

func currentTrustedProxies() []netip.Prefix {
	raw := strings.TrimSpace(os.Getenv("HARBORDESK_TRUSTED_PROXIES"))
	trustedProxyMu.RLock()
	if trustedProxyReady && raw == trustedProxyEnv {
		out := trustedProxyCIDRs
		trustedProxyMu.RUnlock()
		return out
	}
	trustedProxyMu.RUnlock()

	parsed := ParseTrustedProxies(raw)
	trustedProxyMu.Lock()
	trustedProxyEnv = raw
	trustedProxyCIDRs = parsed
	trustedProxyReady = true
	trustedProxyMu.Unlock()
	return parsed
}

func isTrustedProxyAddr(addr netip.Addr, trusted []netip.Prefix) bool {
	if !addr.IsValid() || len(trusted) == 0 {
		return false
	}
	addr = addr.Unmap()
	for _, pfx := range trusted {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

// ClientIP returns the client IP for rate limiting and audit logging.
// X-Forwarded-For is parsed right-to-left ONLY when r.RemoteAddr matches
// a prefix in HARBORDESK_TRUSTED_PROXIES; otherwise r.RemoteAddr is returned.
func ClientIP(r *http.Request) string {
	return ClientIPWithProxies(r, currentTrustedProxies())
}

// ClientIPWithProxies resolves the effective client IP using an explicit trusted proxy list.
func ClientIPWithProxies(r *http.Request, trusted []netip.Prefix) string {
	if r == nil {
		return ""
	}
	remoteHost := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(remoteHost); err == nil {
		remoteHost = h
	}
	remoteAddr, err := netip.ParseAddr(remoteHost)
	if err != nil {
		return remoteHost
	}
	remoteAddr = remoteAddr.Unmap()
	if !isTrustedProxyAddr(remoteAddr, trusted) {
		return remoteAddr.String()
	}
	xff := r.Header.Get("X-Forwarded-For")
	if strings.TrimSpace(xff) == "" {
		return remoteAddr.String()
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		hopStr := strings.TrimSpace(parts[i])
		hop, parseErr := netip.ParseAddr(hopStr)
		if parseErr != nil {
			continue
		}
		hop = hop.Unmap()
		if !isTrustedProxyAddr(hop, trusted) {
			return hop.String()
		}
	}
	return remoteAddr.String()
}
