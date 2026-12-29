package httpx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// IsBlockedOutboundIP reports whether ip must be blocked for outbound homelab
// requests (webhooks, notifications, registry checks). It blocks unspecified,
// link-local/cloud metadata (169.254.0.0/16, fe80::/10), 0.0.0.0/8, and
// multicast addresses while allowing RFC1918 and loopback for self-hosted
// services.
func IsBlockedOutboundIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		// Block 0.0.0.0/8 ("this host"), 169.254.0.0/16 (link-local / cloud metadata), and multicast.
		return ip4[0] == 0 || (ip4[0] == 169 && ip4[1] == 254) || ip4.IsMulticast()
	}
	return ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast()
}

// IsPrivateOrLocalIP reports whether ip is private, loopback, or otherwise
// blocked by IsBlockedOutboundIP.
func IsPrivateOrLocalIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsPrivate() || ip.IsLoopback() || IsBlockedOutboundIP(ip)
}

// SafeDialContext resolves hostnames once, checks every resolved IP with blockIP
// (defaulting to IsBlockedOutboundIP when nil), and dials directly by the
// validated IP to prevent DNS rebinding.
func SafeDialContext(timeout time.Duration, blockIP func(net.IP) bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if blockIP == nil {
		blockIP = IsBlockedOutboundIP
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		var ips []net.IP
		if parsed := net.ParseIP(strings.Trim(host, "[]")); parsed != nil {
			ips = []net.IP{parsed}
		} else {
			resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, r := range resolved {
				ips = append(ips, r.IP)
			}
		}
		if len(ips) == 0 {
			return nil, errors.New("无法解析目标主机地址")
		}
		for _, ip := range ips {
			if blockIP(ip) {
				return nil, fmt.Errorf("拒绝连接受限地址 %s", ip.String())
			}
		}
		dialer := &net.Dialer{Timeout: timeout}
		var lastErr error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

// DefaultSafeDialContext returns a DNS-rebinding-safe DialContext using
// IsBlockedOutboundIP.
func DefaultSafeDialContext(timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return SafeDialContext(timeout, IsBlockedOutboundIP)
}

// NewSafeTransport constructs an *http.Transport wired with DefaultSafeDialContext.
func NewSafeTransport(timeout time.Duration) *http.Transport {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Transport{
		// DialContext must validate and pin the actual destination. Environment
		// proxies resolve destinations themselves and bypass this check.
		Proxy:                 nil,
		DialContext:           DefaultSafeDialContext(timeout),
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
	}
}

// SafeRedirectCheck returns an http.Client.CheckRedirect callback that caps
// redirects, enforces optional per-hop validation, and strips Authorization
// headers whenever the scheme or host changes relative to the initial request.
func SafeRedirectCheck(maxRedirects int, validate func(req *http.Request) error) func(req *http.Request, via []*http.Request) error {
	if maxRedirects <= 0 {
		maxRedirects = 5
	}
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if req.URL == nil || req.URL.Hostname() == "" {
			return errors.New("invalid redirect URL")
		}
		if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
			return fmt.Errorf("blocked redirect scheme %q", req.URL.Scheme)
		}
		if len(via) > 0 && via[0].URL != nil && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("blocked HTTPS to HTTP downgrade redirect")
		}
		if ip := net.ParseIP(req.URL.Hostname()); ip != nil && IsBlockedOutboundIP(ip) {
			return fmt.Errorf("blocked redirect IP %s", ip)
		}
		if validate != nil {
			if err := validate(req); err != nil {
				return err
			}
		}
		if len(via) > 0 && via[0].URL != nil {
			if !strings.EqualFold(req.URL.Scheme, via[0].URL.Scheme) || !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				req.Header.Del("Authorization")
			}
		}
		return nil
	}
}
