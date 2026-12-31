package stackpier

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"harbordesk/internal/httpx"
)

const manifestAcceptHeader = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

type cachedManifest struct {
	etag   string
	digest string
}

type localImageInfo struct {
	ID                        string   `json:"Id"`
	RepoTags                  []string `json:"RepoTags"`
	RepoDigests               []string `json:"RepoDigests"`
	Architecture, Os, Variant string
	Config                    struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

func isBareDockerHubImage(image string) bool {
	if image == "" || strings.Contains(image, "/") || strings.Contains(image, "@") {
		return false
	}
	registry, repo, _, ok := parseImageReference(image)
	return ok && registry == "registry-1.docker.io" && strings.HasPrefix(repo, "library/")
}

func isBareImageTagLocal(image string) bool {
	if !isBareDockerHubImage(image) {
		return false
	}
	_, _, tag, ok := parseImageReference(image)
	return ok && strings.EqualFold(tag, "local")
}

func isRegistryMissingOrDenied(errText string) bool {
	lower := strings.ToLower(errText)
	return strings.Contains(lower, "requested access to the resource is denied") ||
		strings.Contains(lower, "manifest unknown") ||
		strings.Contains(lower, "name unknown") ||
		strings.Contains(lower, "repository name not known") ||
		strings.Contains(lower, "unexpected registry status 401") ||
		strings.Contains(lower, "unexpected registry status 403") ||
		strings.Contains(lower, "unexpected registry status 404") ||
		(strings.Contains(lower, "denied") && strings.Contains(lower, "unauthorized"))
}

func (l localImageInfo) matchesDigest(digest string) bool {
	if digest == "" {
		return false
	}
	if l.ID == digest {
		return true
	}
	for _, repo := range l.RepoDigests {
		if i := strings.LastIndex(repo, "@"); i >= 0 && repo[i+1:] == digest {
			return true
		}
	}
	return false
}

func platformCacheKey(remoteDigest string, local localImageInfo) string {
	return remoteDigest + "|" + local.Architecture + "|" + local.Os + "|" + local.Variant
}

func parseImageReference(image string) (registry, repo, tag string, ok bool) {
	if image == "" || strings.Contains(image, "@") {
		return "", "", "", false
	}
	lastColon := strings.LastIndex(image, ":")
	lastSlash := strings.LastIndex(image, "/")
	repoPart, tag := image, "latest"
	if lastColon > lastSlash {
		repoPart, tag = image[:lastColon], image[lastColon+1:]
	}
	if repoPart == "" || tag == "" {
		return "", "", "", false
	}
	registry, repo = "registry-1.docker.io", repoPart
	if firstSlash := strings.Index(repoPart, "/"); firstSlash > 0 {
		candidate := repoPart[:firstSlash]
		if strings.ContainsAny(candidate, ".:") || candidate == "localhost" {
			registry = candidate
			repo = repoPart[firstSlash+1:]
		}
	}
	if registry == "docker.io" || registry == "index.docker.io" || registry == "registry-1.docker.io" {
		registry = "registry-1.docker.io"
		if !strings.Contains(repo, "/") {
			repo = "library/" + repo
		}
	}
	if repo == "" {
		return "", "", "", false
	}
	return registry, repo, tag, true
}

func registryAuthKeys(registry string) []string {
	if registry == "registry-1.docker.io" {
		return []string{dockerHubServer, "https://index.docker.io/v1", "index.docker.io", "docker.io", "registry-1.docker.io", "https://registry-1.docker.io"}
	}
	return []string{registry, "https://" + registry, "http://" + registry}
}

func loadRegistryCredentials(dockerConfigDir, registry string) (username, password string, useFallback bool) {
	if dockerConfigDir == "" {
		return "", "", false
	}
	data, err := os.ReadFile(filepath.Join(dockerConfigDir, "config.json"))
	if err != nil {
		return "", "", false
	}
	var cfg struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
		CredsStore  string            `json:"credsStore"`
		CredHelpers map[string]string `json:"credHelpers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", "", false
	}
	for _, key := range registryAuthKeys(registry) {
		if helper := cfg.CredHelpers[key]; helper != "" {
			return "", "", true
		}
		if entry, ok := cfg.Auths[key]; ok && entry.Auth != "" {
			raw, err := base64.StdEncoding.DecodeString(entry.Auth)
			if err != nil {
				continue
			}
			if u, p, ok := strings.Cut(string(raw), ":"); ok {
				return u, p, false
			}
		}
	}
	if cfg.CredsStore != "" {
		return "", "", true
	}
	return "", "", false
}

func parseBearerChallenge(header string) (realm, service, scope string, ok bool) {
	trimmed := strings.TrimSpace(header)
	if len(trimmed) < 7 || !strings.EqualFold(trimmed[:7], "Bearer ") {
		return "", "", "", false
	}
	rest := trimmed[7:]
	for rest != "" {
		rest = strings.TrimLeft(rest, " \t,")
		if rest == "" {
			break
		}
		eq := strings.IndexByte(rest, '=')
		if eq <= 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(rest[:eq]))
		rest = strings.TrimSpace(rest[eq+1:])
		var val string
		if strings.HasPrefix(rest, `"`) {
			rest = rest[1:]
			end := strings.IndexByte(rest, '"')
			if end < 0 {
				break
			}
			val = rest[:end]
			rest = rest[end+1:]
		} else {
			comma := strings.IndexByte(rest, ',')
			if comma < 0 {
				val = strings.TrimSpace(rest)
				rest = ""
			} else {
				val = strings.TrimSpace(rest[:comma])
				rest = rest[comma+1:]
			}
		}
		switch key {
		case "realm":
			realm = val
		case "service":
			service = val
		case "scope":
			scope = val
		}
	}
	return realm, service, scope, realm != ""
}

func newRegistryHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       15 * time.Second,
		Transport:     httpx.NewSafeTransport(15 * time.Second),
		CheckRedirect: httpx.SafeRedirectCheck(5, nil),
	}
}

func isMetadataOrLinkLocalIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	return httpx.IsBlockedOutboundIP(ip)
}

func isPrivateOrLocalIP(ip net.IP) bool {
	return httpx.IsPrivateOrLocalIP(ip)
}

func hostResolvesPrivateOrLocal(ctx context.Context, host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLoopback()
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(resolveCtx, host)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if a.IP.IsPrivate() || a.IP.IsLoopback() {
			return true
		}
	}
	return false
}

func validateTokenRealmURL(ctx context.Context, target *url.URL, scheme string, allowPrivate bool) error {
	if target == nil || target.Hostname() == "" {
		return errors.New("invalid token realm URL")
	}
	if target.Scheme != "https" && !(scheme == "http" && target.Scheme == "http") {
		return errors.New("insecure token realm")
	}
	host := target.Hostname()
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		addrs, err := net.DefaultResolver.LookupIPAddr(resolveCtx, host)
		if err != nil {
			return fmt.Errorf("resolve token realm host %q failed: %w", host, err)
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	for _, ip := range ips {
		if isMetadataOrLinkLocalIP(ip) {
			return fmt.Errorf("blocked token realm IP %s", ip)
		}
		if !allowPrivate && isPrivateOrLocalIP(ip) {
			return fmt.Errorf("blocked private token realm IP %s", ip)
		}
	}
	return nil
}

func (e *Engine) fetchBearerToken(ctx context.Context, client *http.Client, scheme, challenge, username, password string, registryHost ...string) (string, error) {
	realm, service, scope, ok := parseBearerChallenge(challenge)
	if !ok {
		return "", errors.New("unsupported auth challenge")
	}
	parsed, err := url.Parse(realm)
	if err != nil {
		return "", err
	}
	allowPrivate := false
	if len(registryHost) > 0 && registryHost[0] != "" {
		allowPrivate = hostResolvesPrivateOrLocal(ctx, registryHost[0])
	}
	if err := validateTokenRealmURL(ctx, parsed, scheme, allowPrivate); err != nil {
		return "", err
	}
	q := parsed.Query()
	if service != "" && !q.Has("service") {
		q.Set("service", service)
	}
	if scope != "" && !q.Has("scope") {
		q.Set("scope", scope)
	}
	parsed.RawQuery = q.Encode()

	tokenClient := *client
	if !allowPrivate {
		if baseTr, ok := tokenClient.Transport.(*http.Transport); ok && baseTr != nil {
			tr := baseTr.Clone()
			tr.DialContext = httpx.SafeDialContext(15*time.Second, httpx.IsPrivateOrLocalIP)
			tokenClient.Transport = tr
		} else if tokenClient.Transport == nil {
			tr := httpx.NewSafeTransport(15 * time.Second)
			tr.DialContext = httpx.SafeDialContext(15*time.Second, httpx.IsPrivateOrLocalIP)
			tokenClient.Transport = tr
		}
	} else if tokenClient.Transport == nil {
		tokenClient.Transport = httpx.NewSafeTransport(15 * time.Second)
	}
	origCheckRedirect := client.CheckRedirect
	safeRedirect := httpx.SafeRedirectCheck(5, func(req *http.Request) error {
		return validateTokenRealmURL(req.Context(), req.URL, scheme, allowPrivate)
	})
	tokenClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := safeRedirect(req, via); err != nil {
			return err
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	if username != "" || password != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := tokenClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", errors.New("toomanyrequests: HTTP 429 镜像仓库拉取频率受限")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	var payload struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", err
	}
	token := payload.Token
	if token == "" {
		token = payload.AccessToken
	}
	if token == "" {
		return "", errors.New("empty bearer token")
	}
	return token, nil
}

func isLocalRegistryHost(registry string) bool {
	host := registry
	if h, _, err := net.SplitHostPort(registry); err == nil {
		host = h
	}
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// headManifestDigest performs a lightweight Registry v2 HEAD request using ETag
// conditional caching. Returns (digest, etag, cacheHit304, err).
func (e *Engine) headManifestDigest(ctx context.Context, image string) (string, string, bool, error) {
	if e.httpClient == nil {
		return "", "", false, errors.New("http client disabled")
	}
	registry, repo, tag, ok := parseImageReference(image)
	if !ok {
		return "", "", false, errors.New("invalid image reference")
	}
	username, password, useFallback := loadRegistryCredentials(e.DockerConfig, registry)
	if useFallback {
		return "", "", false, errors.New("credential helper configured")
	}
	scheme := "https"
	if e.registryScheme != "" {
		scheme = e.registryScheme
	}
	e.mu.Lock()
	cached := e.digestCache[image]
	e.mu.Unlock()

	doHead := func(targetScheme, authHeader string, useBasic bool) (*http.Response, error) {
		target := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", targetScheme, registry, repo, url.PathEscape(tag))
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", manifestAcceptHeader)
		if cached.etag != "" {
			req.Header.Set("If-None-Match", cached.etag)
		}
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		} else if useBasic && (username != "" || password != "") {
			req.SetBasicAuth(username, password)
		}
		return e.httpClient.Do(req)
	}

	resp, err := doHead(scheme, "", false)
	if err != nil && scheme == "https" && e.registryScheme == "" && isLocalRegistryHost(registry) {
		scheme = "http"
		resp, err = doHead(scheme, "", false)
	}
	if err != nil {
		return "", "", false, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		_ = resp.Body.Close()
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(challenge)), "bearer ") {
			token, tokenErr := e.fetchBearerToken(ctx, e.httpClient, scheme, challenge, username, password, registry)
			if tokenErr != nil {
				return "", "", false, tokenErr
			}
			resp, err = doHead(scheme, "Bearer "+token, false)
			if err != nil {
				return "", "", false, err
			}
		} else if username != "" || password != "" {
			resp, err = doHead(scheme, "", true)
			if err != nil {
				return "", "", false, err
			}
		} else {
			return "", "", false, errors.New("unauthorized")
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", "", false, errors.New("toomanyrequests: HTTP 429 镜像仓库拉取频率受限")
	}
	if resp.StatusCode == http.StatusNotModified && cached.digest != "" {
		return cached.digest, cached.etag, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", false, fmt.Errorf("unexpected registry status %d", resp.StatusCode)
	}
	digest := strings.TrimSpace(resp.Header.Get("Docker-Content-Digest"))
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	if digest == "" {
		candidate := strings.Trim(etag, `"`)
		if strings.HasPrefix(candidate, "sha256:") {
			digest = candidate
		}
	}
	if digest == "" {
		return "", "", false, errors.New("missing Docker-Content-Digest")
	}
	return digest, etag, false, nil
}

type RegistryTestResult struct {
	OK            bool   `json:"ok"`
	Authenticated bool   `json:"authenticated"`
	Message       string `json:"message"`
}

func (e *Engine) testRegistryConnection(ctx context.Context, server string) (RegistryTestResult, error) {
	apiHost := server
	if apiHost == "docker.io" {
		apiHost = "registry-1.docker.io"
	}
	username, password, useFallback := loadRegistryCredentials(e.DockerConfig, apiHost)
	if e.httpClient == nil {
		return RegistryTestResult{}, errors.New("HTTP 客户端未启用")
	}
	scheme := "https"
	if e.registryScheme != "" {
		scheme = e.registryScheme
	}
	doPing := func(targetScheme, authHeader string, useBasic bool) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s://%s/v2/", targetScheme, apiHost), nil)
		if err != nil {
			return nil, err
		}
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		} else if useBasic && (username != "" || password != "") {
			req.SetBasicAuth(username, password)
		}
		return e.httpClient.Do(req)
	}
	resp, err := doPing(scheme, "", false)
	if err != nil && scheme == "https" && e.registryScheme == "" && isLocalRegistryHost(apiHost) {
		scheme = "http"
		resp, err = doPing(scheme, "", false)
	}
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "server gave http response to https client") {
			return RegistryTestResult{}, errors.New("目标仓库使用 HTTP 协议而非 HTTPS，请在宿主机 /etc/docker/daemon.json 中配置 insecure-registries，或为仓库配置 HTTPS 反向代理")
		}
		return RegistryTestResult{}, err
	}
	if useFallback {
		challenge := resp.Header.Get("WWW-Authenticate")
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			if realm, _, _, ok := parseBearerChallenge(challenge); ok {
				if parsed, parseErr := url.Parse(realm); parseErr == nil && parsed.Scheme != "https" && !(scheme == "http" && parsed.Scheme == "http") {
					return RegistryTestResult{}, errors.New("仓库返回的认证跳转地址（WWW-Authenticate realm）指向内网或 HTTP 地址，请检查 Gitea ROOT_URL / DOMAIN 与反向代理 Host / X-Forwarded-Proto 配置")
				}
			}
			return RegistryTestResult{
				OK:            true,
				Authenticated: false,
				Message:       "仓库连通正常，但凭据由 Docker 凭据助手管理，认证未验证；推送时将由 Docker CLI 自动认证。",
			}, nil
		}
		if resp.StatusCode == http.StatusOK {
			return RegistryTestResult{
				OK:            true,
				Authenticated: false,
				Message:       "仓库连通正常，但凭据由 Docker 凭据助手管理，认证未验证；推送时将由 Docker CLI 自动认证。",
			}, nil
		}
		return RegistryTestResult{}, fmt.Errorf("仓库返回异常状态：%d", resp.StatusCode)
	}
	credentialsVerified := false
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		_ = resp.Body.Close()
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(challenge)), "bearer ") {
			token, tokenErr := e.fetchBearerToken(ctx, e.httpClient, scheme, challenge, username, password, apiHost)
			if tokenErr != nil {
				tokenLower := strings.ToLower(tokenErr.Error())
				if strings.Contains(tokenLower, "server gave http response to https client") || strings.Contains(tokenLower, "insecure token realm") {
					return RegistryTestResult{}, fmt.Errorf("仓库返回的认证跳转地址（WWW-Authenticate realm）指向内网或 HTTP 地址，请检查 Gitea ROOT_URL / DOMAIN 与反向代理 Host / X-Forwarded-Proto 配置（%v）", tokenErr)
				}
				if username != "" || password != "" {
					return RegistryTestResult{}, fmt.Errorf("仓库认证失败，请检查用户名与访问令牌是否有效（%v）", tokenErr)
				}
				return RegistryTestResult{
					OK:            true,
					Authenticated: false,
					Message:       "仓库地址可访问，但当前未登录；推送前请先配置用户名与访问令牌。",
				}, nil
			}
			resp, err = doPing(scheme, "Bearer "+token, false)
			if err != nil {
				return RegistryTestResult{}, err
			}
			if username != "" || password != "" {
				credentialsVerified = true
			}
		} else if username != "" || password != "" {
			resp, err = doPing(scheme, "", true)
			if err != nil {
				return RegistryTestResult{}, err
			}
			credentialsVerified = true
		} else {
			return RegistryTestResult{
				OK:            true,
				Authenticated: false,
				Message:       "仓库连通正常，但当前未登录；推送前请先配置用户名与访问令牌。",
			}, nil
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return RegistryTestResult{}, errors.New("仓库认证失败，请检查用户名与访问令牌是否有效")
	}
	if resp.StatusCode != http.StatusOK {
		return RegistryTestResult{}, fmt.Errorf("仓库返回异常状态：%d", resp.StatusCode)
	}
	if credentialsVerified {
		return RegistryTestResult{
			OK:            true,
			Authenticated: true,
			Message:       "连接与认证正常（仅校验登录态，推送需确保令牌具备写入权限）。",
		}, nil
	}
	if username != "" || password != "" {
		return RegistryTestResult{
			OK:            true,
			Authenticated: false,
			Message:       "仓库连通正常，但服务端允许匿名访问 /v2/，已保存凭据的认证未验证；实际推送时将使用已保存凭据。",
		}, nil
	}
	return RegistryTestResult{
		OK:            true,
		Authenticated: false,
		Message:       "仓库连通正常（当前未登录，推送私有或受限仓库前请先登录）。",
	}, nil
}
