package server

import (
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"harbordesk/internal/httpx"
)

type proxyCheckResponse struct {
	RemoteAddr              string   `json:"remoteAddr"`
	RemoteIP                string   `json:"remoteIP"`
	ResolvedClientIP        string   `json:"resolvedClientIP"`
	ForwardedHeadersPresent bool     `json:"forwardedHeadersPresent"`
	XForwardedFor           string   `json:"xForwardedFor"`
	XForwardedProto         string   `json:"xForwardedProto"`
	Forwarded               string   `json:"forwarded"`
	TrustedProxies          string   `json:"trustedProxies"`
	RemoteIsTrustedProxy    bool     `json:"remoteIsTrustedProxy"`
	CookieSecure            bool     `json:"cookieSecure"`
	PublicShareURL          string   `json:"publicShareUrl"`
	RequestScheme           string   `json:"requestScheme"`
	RequestHost             string   `json:"requestHost"`
	ListenPort              int      `json:"listenPort"`
	RecommendedMode         string   `json:"recommendedMode"`
	Warnings                []string `json:"warnings"`
}

func (s *Server) runningPort() int {
	p, err := strconv.Atoi(strings.TrimSpace(s.cfg.Port))
	if err != nil {
		return 0
	}
	return p
}

func firstHeaderToken(val string) string {
	val = strings.TrimSpace(val)
	if idx := strings.IndexByte(val, ','); idx >= 0 {
		val = strings.TrimSpace(val[:idx])
	}
	return val
}

func forwardedProtoHTTPS(forwarded string) bool {
	for _, entry := range strings.Split(forwarded, ",") {
		for _, pair := range strings.Split(entry, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
			if !ok {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(k), "proto") {
				val := strings.Trim(strings.TrimSpace(v), `"`)
				if strings.EqualFold(val, "https") {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) handleProxyCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}

	remoteAddr := strings.TrimSpace(r.RemoteAddr)
	remoteHost := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		remoteHost = h
	}
	var parsedRemote netip.Addr
	remoteIP := remoteHost
	if addr, err := netip.ParseAddr(remoteHost); err == nil {
		parsedRemote = addr.Unmap()
		remoteIP = parsedRemote.String()
	}

	xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	xfp := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	fwd := strings.TrimSpace(r.Header.Get("Forwarded"))
	xri := strings.TrimSpace(r.Header.Get("X-Real-IP"))
	forwardedPresent := xff != "" || xfp != "" || xfh != "" || fwd != "" || xri != ""

	trustedRaw := strings.TrimSpace(os.Getenv("HARBORDESK_TRUSTED_PROXIES"))
	trustedPrefixes := httpx.ParseTrustedProxies(trustedRaw)
	remoteTrusted := false
	if parsedRemote.IsValid() {
		for _, pfx := range trustedPrefixes {
			if pfx.Contains(parsedRemote) {
				remoteTrusted = true
				break
			}
		}
	}

	resolvedClientIP := httpx.ClientIP(r)
	publicShareURL := ""
	if s.sharingDoc != nil {
		if st, err := loadSharingSettings(s.sharingDoc); err == nil {
			publicShareURL = st.BaseURL
		}
	}

	headerProtoHTTPS := strings.EqualFold(firstHeaderToken(xfp), "https") || forwardedProtoHTTPS(fwd)
	requestScheme := "http"
	if r.TLS != nil || (remoteTrusted && headerProtoHTTPS) {
		requestScheme = "https"
	}

	warnings := []string{}
	if forwardedPresent && !remoteTrusted {
		if trustedRaw == "" {
			warnings = append(warnings, "检测到反向代理转发头（如 X-Forwarded-For/Proto），但未配置 HARBORDESK_TRUSTED_PROXIES；转发头将被忽略，请将反代 IP/CIDR 加入受信任代理列表。")
		} else {
			warnings = append(warnings, "检测到反向代理转发头，但来源 IP "+remoteIP+" 不在 HARBORDESK_TRUSTED_PROXIES 中；该请求可能未经受信任代理或存在伪造风险，转发头已被忽略。")
		}
	}
	if requestScheme == "https" && !s.cfg.CookieSecure {
		warnings = append(warnings, "检测到 HTTPS 访问或 HTTPS 转发头，但 CookieSecure 未启用（HARBORDESK_COOKIE_SECURE=false）；建议在全站 HTTPS 反代场景下启用 Secure Cookie。")
	}
	if s.cfg.CookieSecure && requestScheme == "http" {
		warnings = append(warnings, "当前已启用 CookieSecure，但本次请求为明文 HTTP；局域网直连 HTTP 访问时浏览器可能拒绝保存登录 Cookie。")
	}
	if publicShareURL == "" {
		warnings = append(warnings, "尚未配置公网分享地址（publicShareUrl）；如需通过反代仅对外分享文件链接（推荐 share-only 模式），请在设置中填写 HTTPS 分享域名。")
	} else if strings.HasPrefix(strings.ToLower(publicShareURL), "http://") {
		warnings = append(warnings, "公网分享地址（publicShareUrl）当前使用明文 http://；建议改为 https:// 以防外链令牌在传输中泄露。")
	}

	writeJSON(w, http.StatusOK, proxyCheckResponse{
		RemoteAddr:              remoteAddr,
		RemoteIP:                remoteIP,
		ResolvedClientIP:        resolvedClientIP,
		ForwardedHeadersPresent: forwardedPresent,
		XForwardedFor:           xff,
		XForwardedProto:         xfp,
		Forwarded:               fwd,
		TrustedProxies:          trustedRaw,
		RemoteIsTrustedProxy:    remoteTrusted,
		CookieSecure:            s.cfg.CookieSecure,
		PublicShareURL:          publicShareURL,
		RequestScheme:           requestScheme,
		RequestHost:             r.Host,
		ListenPort:              s.runningPort(),
		RecommendedMode:         "share-only",
		Warnings:                warnings,
	})
}
