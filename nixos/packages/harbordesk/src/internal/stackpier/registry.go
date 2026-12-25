package stackpier

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/distribution/reference"
)

const dockerHubServer = "https://index.docker.io/v1/"

var (
	ociComponentPattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)
	ociRepoPathPattern  = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$`)
	ociTagPattern       = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
)

func resolveDockerConfigDir(opts Options, dataDir string) (string, bool) {
	if opts.DockerConfigDir != "" {
		return opts.DockerConfigDir, true
	}
	if envDir := strings.TrimSpace(os.Getenv("DOCKER_CONFIG")); envDir != "" {
		return envDir, false
	}
	if opts.Runner == nil {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			defaultDir := filepath.Join(home, ".docker")
			if info, statErr := os.Stat(filepath.Join(defaultDir, "config.json")); statErr == nil && !info.IsDir() {
				return defaultDir, false
			}
		}
	}
	return filepath.Join(dataDir, ".docker"), true
}

func stripRegistryScheme(server string) string {
	s := strings.TrimSpace(server)
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "https://") {
		s = s[len("https://"):]
	} else if strings.HasPrefix(lower, "http://") {
		s = s[len("http://"):]
	}
	return strings.TrimRight(s, "/")
}

func isDockerHubAlias(s string) bool {
	switch strings.ToLower(s) {
	case "", dockerHubServer, "https://index.docker.io/v1", "index.docker.io", "index.docker.io/v1", "registry-1.docker.io", "https://registry-1.docker.io", "hub.docker.com", "https://hub.docker.com", "docker.io", "https://docker.io":
		return true
	}
	return false
}

func displayRegistryServer(server string) string {
	trimmed := strings.TrimSpace(server)
	if isDockerHubAlias(trimmed) {
		return "docker.io"
	}
	stripped := strings.ToLower(stripRegistryScheme(trimmed))
	if isDockerHubAlias(stripped) {
		return "docker.io"
	}
	return stripped
}

func normalizeRegistryServer(server string) (string, error) {
	raw := strings.TrimSpace(server)
	if raw == "" {
		return "docker.io", nil
	}
	if strings.HasPrefix(raw, "-") || strings.ContainsAny(raw, " \t\r\n\x00?#") || textLen(raw) > 255 {
		return "", bad("镜像仓库地址格式不合法")
	}
	if isDockerHubAlias(raw) {
		return "docker.io", nil
	}
	s := stripRegistryScheme(raw)
	if isDockerHubAlias(s) {
		return "docker.io", nil
	}
	if s == "" || strings.HasPrefix(s, "-") || strings.ContainsAny(s, "/@") {
		return "", bad("镜像仓库地址格式不合法，请仅填写域名或 IP:端口")
	}
	u, err := url.Parse("https://" + s)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !strings.EqualFold(u.Host, s) || u.Hostname() == "" {
		return "", bad("镜像仓库地址格式不合法")
	}
	if port := u.Port(); port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return "", bad("镜像仓库端口号不合法")
		}
	}
	return strings.ToLower(s), nil
}

func buildPushTargetRef(server, namespace, repository, tag string) (string, error) {
	srv, err := normalizeRegistryServer(server)
	if err != nil {
		return "", err
	}
	if srv == "github.com" {
		return "", bad("GitHub 容器镜像仓库地址为 ghcr.io，不能推送到 github.com")
	}
	ns := strings.ToLower(strings.TrimSpace(namespace))
	if ns == "" {
		if srv == "docker.io" || srv == "ghcr.io" {
			return "", bad("请输入命名空间或用户名")
		}
	} else {
		if len(ns) > 128 {
			return "", bad("命名空间长度不能超过 128 个字符")
		}
		pattern := ociRepoPathPattern
		if srv == "docker.io" || srv == "ghcr.io" {
			pattern = ociComponentPattern
		}
		if !pattern.MatchString(ns) {
			return "", bad("命名空间只能包含小写字母、数字和 . _ - 分隔符")
		}
	}
	repo := strings.ToLower(strings.TrimSpace(repository))
	if repo == "" {
		return "", bad("请输入目标镜像名称")
	}
	if srv == "docker.io" {
		if !ociComponentPattern.MatchString(repo) {
			return "", bad("Docker Hub 目标镜像名称不能包含 /，且只能使用小写字母、数字和 . _ -")
		}
	} else if !ociRepoPathPattern.MatchString(repo) {
		return "", bad("目标镜像名称格式不合法")
	}
	t := strings.TrimSpace(tag)
	if t == "" || t == "<none>" || !ociTagPattern.MatchString(t) {
		return "", bad("请输入有效的目标镜像标签")
	}
	var ref string
	switch {
	case srv == "docker.io":
		ref = ns + "/" + repo + ":" + t
	case ns != "":
		ref = srv + "/" + ns + "/" + repo + ":" + t
	default:
		ref = srv + "/" + repo + ":" + t
	}
	if len(ref) > 255 || assertResource(ref) != nil {
		return "", bad("目标镜像引用过长或格式不合法")
	}
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil || reference.Domain(named) != srv {
		return "", bad("镜像名称解析出的仓库与目标不一致，请填写完整仓库域名或主机名和端口")
	}
	return ref, nil
}

func decodeDockerAuthUsername(encoded string) string {
	if encoded == "" {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return ""
	}
	user, _, ok := strings.Cut(string(raw), ":")
	if !ok {
		return ""
	}
	return strings.TrimSpace(user)
}

type roCacheEntry struct {
	dir       string
	readOnly  bool
	checkedAt time.Time
	cfgExists bool
	cfgMod    int64
	cfgMode   os.FileMode
}

var (
	dockerROCacheMu sync.Mutex
	dockerROCache   = map[string]roCacheEntry{}
)

func isDockerConfigReadOnly(dir string) bool {
	return checkDockerConfigReadOnly(dir, false)
}

func checkDockerConfigReadOnly(dir string, fresh bool) bool {
	if dir == "" {
		return false
	}
	configFile := filepath.Join(dir, "config.json")
	info, statErr := os.Stat(configFile)
	cfgExists := statErr == nil
	var cfgMod int64
	var cfgMode os.FileMode
	if cfgExists {
		cfgMod = info.ModTime().UnixNano()
		cfgMode = info.Mode().Perm()
	}
	if !fresh {
		dockerROCacheMu.Lock()
		if cached, ok := dockerROCache[dir]; ok && time.Since(cached.checkedAt) < 30*time.Second &&
			cached.cfgExists == cfgExists && cached.cfgMod == cfgMod && cached.cfgMode == cfgMode {
			ro := cached.readOnly
			dockerROCacheMu.Unlock()
			return ro
		}
		dockerROCacheMu.Unlock()
	}
	ro := false
	if cfgExists {
		f, openErr := os.OpenFile(configFile, os.O_WRONLY|os.O_APPEND, 0)
		if openErr != nil {
			ro = true
		} else {
			_ = f.Close()
			ro = cfgMode&0200 == 0
		}
	} else if dirInfo, err := os.Stat(dir); err == nil && dirInfo.IsDir() {
		probe, createErr := os.CreateTemp(dir, ".stackpier-write-check-*")
		if createErr != nil {
			ro = true
		} else {
			name := probe.Name()
			_ = probe.Close()
			_ = os.Remove(name)
		}
	}
	dockerROCacheMu.Lock()
	dockerROCache[dir] = roCacheEntry{
		dir:       dir,
		readOnly:  ro,
		checkedAt: time.Now(),
		cfgExists: cfgExists,
		cfgMod:    cfgMod,
		cfgMode:   cfgMode,
	}
	dockerROCacheMu.Unlock()
	return ro
}

func (a *App) registryStatus() RegistryStatus {
	status := RegistryStatus{
		Persisted: a.dockerConfigPersisted,
		Accounts:  []RegistryAccount{},
	}
	if a.opts.Demo || a.dockerConfig == "" {
		return status
	}
	status.ReadOnly = isDockerConfigReadOnly(a.dockerConfig)
	data, err := os.ReadFile(filepath.Join(a.dockerConfig, "config.json"))
	if err != nil {
		return status
	}
	var parsed struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
		CredHelpers map[string]string `json:"credHelpers"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return status
	}
	seen := map[string]RegistryAccount{}
	for server, entry := range parsed.Auths {
		display := displayRegistryServer(server)
		username := decodeDockerAuthUsername(entry.Auth)
		prev, exists := seen[display]
		if !exists || (prev.Username == "" && username != "") {
			seen[display] = RegistryAccount{Server: display, Username: username}
		}
	}
	for server, helper := range parsed.CredHelpers {
		if strings.TrimSpace(helper) == "" {
			continue
		}
		display := displayRegistryServer(server)
		if _, exists := seen[display]; !exists {
			seen[display] = RegistryAccount{Server: display}
		}
	}
	for _, account := range seen {
		status.Accounts = append(status.Accounts, account)
	}
	sort.Slice(status.Accounts, func(i, j int) bool {
		if status.Accounts[i].Server == "docker.io" {
			return true
		}
		if status.Accounts[j].Server == "docker.io" {
			return false
		}
		return status.Accounts[i].Server < status.Accounts[j].Server
	})
	status.Configured = len(status.Accounts) > 0
	return status
}

func (a *App) registryRoutes() {
	a.handle("POST /api/registry/login", a.loginRegistry)
	a.handle("POST /api/registry/logout", a.logoutRegistry)
	a.handle("POST /api/registry/test", a.testRegistry)
}

func validateRegistryCredentials(username, password string) (string, string, error) {
	u := strings.TrimSpace(username)
	if u == "" || strings.HasPrefix(u, "-") || strings.ContainsAny(u, "\r\n\x00") || textLen(u) > 128 {
		return "", "", bad("请输入有效的仓库用户名")
	}
	if password == "" || strings.ContainsRune(password, '\x00') || len(password) > 4096 {
		return "", "", bad("请输入访问令牌或密码")
	}
	return u, password, nil
}

func (a *App) performRegistryLogin(ctx context.Context, server, username, password string) error {
	if a.opts.Demo {
		return bad("演示模式不支持登录真实镜像仓库")
	}
	if checkDockerConfigReadOnly(a.dockerConfig, true) {
		return bad("Docker 配置文件为只读挂载，请在宿主机执行 docker login")
	}
	if err := os.MkdirAll(a.dockerConfig, 0700); err != nil {
		return err
	}
	args := []string{"login", "--username", username, "--password-stdin"}
	if server != "docker.io" {
		args = append(args, server)
	}
	_, err := a.engine.exec(ctx, args, RunOptions{
		Input:   strings.NewReader(password),
		Timeout: 30 * time.Second,
	})
	return err
}

func (a *App) loginRegistry(_ http.ResponseWriter, r *http.Request) (any, error) {
	if !a.tryClaimKey("registry-auth") {
		return nil, fail("镜像仓库认证正在更新，请稍后重试", 409)
	}
	defer a.releaseKey("registry-auth")
	if a.opts.Demo {
		return nil, bad("演示模式不支持登录真实镜像仓库")
	}
	var input struct {
		Server   string `json:"server"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	server, err := normalizeRegistryServer(input.Server)
	if err != nil {
		return nil, err
	}
	if server == "github.com" {
		return nil, bad("GitHub 容器镜像仓库地址为 ghcr.io，请填写 ghcr.io 而不是 github.com")
	}
	username, password, err := validateRegistryCredentials(input.Username, input.Password)
	if err != nil {
		return nil, err
	}
	if err := a.performRegistryLogin(r.Context(), server, username, password); err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.eventLocked("已登录镜像仓库", displayRegistryServer(server)+" ("+username+")", "info")
	_ = a.saveLocked()
	a.mu.Unlock()
	return a.registryStatus(), nil
}

func (a *App) testRegistry(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Server string `json:"server"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	server, err := normalizeRegistryServer(input.Server)
	if err != nil {
		return nil, err
	}
	if server == "github.com" {
		return nil, bad("GitHub 容器镜像仓库地址为 ghcr.io，请先退出 github.com 并登录 ghcr.io")
	}
	if a.opts.Demo {
		return RegistryTestResult{
			OK:            true,
			Authenticated: false,
			Message:       "演示模式：已模拟校验连接，未连接真实镜像仓库。",
		}, nil
	}
	return a.engine.testRegistryConnection(r.Context(), server)
}

func (a *App) logoutRegistry(_ http.ResponseWriter, r *http.Request) (any, error) {
	if !a.tryClaimKey("registry-auth") {
		return nil, fail("镜像仓库认证正在更新，请稍后重试", 409)
	}
	defer a.releaseKey("registry-auth")
	if a.opts.Demo {
		return nil, bad("演示模式不支持修改真实镜像仓库凭证")
	}
	var input struct {
		Server string `json:"server"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	server, err := normalizeRegistryServer(input.Server)
	if err != nil {
		return nil, err
	}
	if checkDockerConfigReadOnly(a.dockerConfig, true) {
		return nil, bad("Docker 配置文件为只读挂载，请在宿主机操作")
	}
	args := []string{"logout"}
	if server != "docker.io" {
		args = append(args, server)
	}
	if _, err := a.engine.exec(r.Context(), args, RunOptions{Timeout: 15 * time.Second}); err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.eventLocked("已退出镜像仓库", displayRegistryServer(server), "info")
	_ = a.saveLocked()
	a.mu.Unlock()
	return a.registryStatus(), nil
}
