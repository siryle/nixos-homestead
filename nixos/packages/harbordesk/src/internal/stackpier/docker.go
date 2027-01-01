package stackpier

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

type RunOptions struct {
	Timeout       time.Duration
	OnOutput      func(string)
	Input         io.Reader
	Output        io.Writer
	FullOutput    bool
	DockerConfig  string
	DockerContext string
}
type Runner func(context.Context, []string, RunOptions) (string, error)

type archiveWriter struct {
	writer io.Writer
	cancel context.CancelFunc
	err    error
}

func (w *archiveWriter) Write(data []byte) (int, error) {
	n, err := w.writer.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.err = err
		w.cancel()
	}
	return n, err
}

type tailWriter struct {
	mu       sync.Mutex
	data     []byte
	limit    int
	onOutput func(string)
}

func (w *tailWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.data = append(w.data, b...)
	if w.limit > 0 && len(w.data) > w.limit {
		drop := len(w.data) - w.limit
		for drop < len(w.data) && !utf8.RuneStart(w.data[drop]) {
			drop++
		}
		kept := len(w.data) - drop
		if cap(w.data) > 2*w.limit {
			buf := make([]byte, kept, w.limit)
			copy(buf, w.data[drop:])
			w.data = buf
		} else {
			copy(w.data, w.data[drop:])
			w.data = w.data[:kept]
		}
	}
	if w.onOutput != nil {
		w.onOutput(string(b))
	}
	return len(b), nil
}
func (w *tailWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.ToValidUTF8(string(w.data), "�")
}

func runDocker(ctx context.Context, args []string, opts RunOptions) (string, error) {
	// stdout and stderr are copied concurrently by os/exec.
	if callback := opts.OnOutput; callback != nil {
		var outputMu sync.Mutex
		opts.OnOutput = func(chunk string) { outputMu.Lock(); defer outputMu.Unlock(); callback(chunk) }
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = sanitizedDockerEnv(os.Environ())
	if len(args) > 0 && args[0] == "compose" {
		// Server listen settings must not override the project's .env interpolation.
		cmd.Env = slices.DeleteFunc(cmd.Env, func(entry string) bool {
			return strings.HasPrefix(entry, "HOST=") || strings.HasPrefix(entry, "PORT=")
		})
	}
	if opts.DockerConfig != "" {
		cmd.Env = withEnvOverride(cmd.Env, "DOCKER_CONFIG", opts.DockerConfig)
	}
	if opts.DockerContext != "" {
		cmd.Env = withEnvOverride(cmd.Env, "DOCKER_CONTEXT", opts.DockerContext)
	}
	configureDockerProcess(cmd)
	cmd.WaitDelay = time.Second
	stdout := &tailWriter{limit: 4000000, onOutput: opts.OnOutput}
	if opts.FullOutput {
		stdout.limit = 0
	}
	stderr := &tailWriter{limit: 500000, onOutput: opts.OnOutput}
	cmd.Stdin = opts.Input
	cmd.Stderr = stderr
	var archive *archiveWriter
	if opts.Output != nil {
		archive = &archiveWriter{writer: opts.Output, cancel: cancel}
		cmd.Stdout = archive
	} else {
		cmd.Stdout = stdout
	}
	err := cmd.Run()
	if archive != nil && archive.err != nil {
		return "", dockerError("备份写入失败", archive.err)
	}
	if err == nil {
		return stdout.String(), nil
	}
	if ctx.Err() != nil {
		return "", errors.New("Docker 操作超时或已取消，请检查任务输出和主机状态")
	}
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("没有找到 Docker CLI，请在宿主机安装 Docker Engine、CLI 和 Compose v2，并确认服务的 PATH 包含 docker")
	}
	message := strings.TrimSpace(stderr.String())
	if message == "" {
		message = strings.TrimSpace(stdout.String())
	}
	if message == "" {
		message = err.Error()
	}
	return "", errors.New(friendlyDockerErrorMessage(message))
}

func sanitizedDockerEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch k {
		case "PATH", "HOME", "DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CONTEXT",
			"DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "DOCKER_BUILDKIT", "COMPOSE_DOCKER_CLI_BUILD",
			"TMPDIR", "TEMP", "TMP", "TZ", "LANG", "USER", "LOGNAME",
			"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
			"HOST", "PORT":
			out = append(out, entry)
		default:
			if strings.HasPrefix(k, "LC_") || strings.HasPrefix(k, "XDG_") {
				out = append(out, entry)
			}
		}
	}
	return out
}

func withEnvOverride(environ []string, key, value string) []string {
	prefix := key + "="
	env := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if !strings.HasPrefix(entry, prefix) {
			env = append(env, entry)
		}
	}
	return append(env, prefix+value)
}

func isRegistryRateLimitError(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "toomanyrequests") ||
		strings.Contains(lower, "pull rate limit") ||
		strings.Contains(lower, "429 too many requests") ||
		strings.Contains(lower, "rate limit exceeded")
}

func friendlyDockerErrorMessage(message string) string {
	if isRegistryRateLimitError(message) {
		return message + "\n\n[原因与建议] Docker Hub 匿名拉取/清单请求配额已达上限：\n1. 前往「设置 → 镜像仓库认证」登录 Docker Hub 账号（建议使用 Access Token，可大幅提升拉取限额）；\n2. 在宿主机 Docker daemon.json 中配置 registry-mirrors 镜像加速源，或在 Compose 中改用其他镜像源；\n3. 若本地已有镜像但 Compose 配置了 pull_policy: always，可将其调整为 missing 后再启动。"
	}
	lower := strings.ToLower(message)
	if strings.Contains(lower, "server gave http response to https client") {
		if strings.Contains(lower, "/v2/token") || strings.Contains(lower, "service=container_registry") {
			return message + "\n\n[原因与建议] 仓库返回的 WWW-Authenticate 认证地址指向了内网或 HTTP 端口，导致 Docker 用 HTTPS 连接内网端口失败：\n1. 若为自建 Gitea，请检查 app.ini 中的 [server] DOMAIN 与 ROOT_URL（或环境变量 GITEA__server__ROOT_URL），将其设为外网完整 HTTPS 地址（如 https://域名:端口/）后重启 Gitea；\n2. 检查反向代理是否透传 Host $http_host（保留非标准端口）与 X-Forwarded-Proto $scheme，建议设置 client_max_body_size 0;；\n3. 可执行 curl -i https://<仓库地址>/v2/ 确认返回的 WWW-Authenticate realm 已指向外网 HTTPS /v2/token。"
		}
		return message + "\n\n[原因与建议] 目标镜像仓库仅提供 HTTP 访问而 Docker 默认要求 HTTPS：\n1. 若为自建 Gitea / 内网仓库，请在宿主机 /etc/docker/daemon.json 的 \"insecure-registries\" 中加入该仓库域名或 IP:端口并重启 Docker；\n2. 或为仓库配置 HTTPS 反向代理后再执行推送。"
	}
	if strings.Contains(lower, "requested access to the resource is denied") ||
		strings.Contains(lower, "authentication required") ||
		(strings.Contains(lower, "denied") && (strings.Contains(lower, "unauthorized") || strings.Contains(lower, "permission_denied") || strings.Contains(lower, "insufficient_scope"))) {
		return message + "\n\n[原因与建议] 镜像仓库拒绝访问或权限不足：\n1. 请前往「设置 → 镜像仓库」确认对应仓库已登录且凭证未过期；\n2. 确认访问令牌具备写入权限（GitHub PAT 需勾选 write:packages，Gitea 需勾选 write:package，Docker Hub 需使用 Read & Write 令牌）；\n3. 确认目标命名空间为全小写且与当前账号或组织权限匹配。"
	}
	return message
}

func parseCommand(source string) ([]string, error) {
	return parseCommandLine(source, true)
}

// Container exec must keep a leading "docker" argument; the host CLI strips it.
func parseExecArgs(source string) ([]string, error) {
	return parseCommandLine(source, false)
}
func parseCommandLine(source string, stripDocker bool) ([]string, error) {
	if strings.TrimSpace(source) == "" || textLen(source) > 8192 || strings.ContainsAny(source, "\r\n\x00") {
		return nil, errors.New("请输入单行 Docker 命令，最多 8192 字符")
	}
	args := []string{}
	var value strings.Builder
	var quote rune
	escaped, started := false, false
	for _, c := range strings.TrimSpace(source) {
		if escaped {
			value.WriteRune(c)
			escaped = false
			started = true
			continue
		}
		if c == '\\' && quote != '\'' {
			escaped = true
			started = true
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				value.WriteRune(c)
			}
			started = true
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			started = true
			continue
		}
		if unicode.IsSpace(c) {
			if started {
				args = append(args, value.String())
				value.Reset()
				started = false
			}
			continue
		}
		if strings.ContainsRune("|;&<>`", c) {
			return nil, errors.New("命令控制台不支持 Shell 管道、重定向或脚本；请直接输入 Docker 参数")
		}
		value.WriteRune(c)
		started = true
	}
	if quote != 0 || escaped {
		return nil, errors.New("命令引号或转义未闭合")
	}
	if started {
		args = append(args, value.String())
	}
	if stripDocker && len(args) > 0 && args[0] == "docker" {
		args = args[1:]
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return nil, errors.New("请输入 docker 子命令，例如 docker ps -a")
	}
	return args, nil
}
func hasFollowFlag(args []string) bool {
	return slices.Contains(args, "-f") || slices.Contains(args, "--follow")
}

func hasInteractiveTTY(args []string) bool {
	hasI, hasT := false, false
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--interactive" {
			hasI = true
		} else if a == "--tty" {
			hasT = true
		} else if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
			if strings.ContainsRune(a[1:], 'i') {
				hasI = true
			}
			if strings.ContainsRune(a[1:], 't') {
				hasT = true
			}
		}
	}
	return hasI && hasT
}

func streamingCommand(args []string) error {
	name, rest := args[0], args[1:]
	if name == "container" && len(rest) > 0 {
		name, rest = rest[0], rest[1:]
	}
	switch name {
	case "stats":
		if !slices.Contains(rest, "--no-stream") {
			return bad("docker stats 会一直输出并占住任务队列，请加上 --no-stream")
		}
	case "events":
		return bad("docker events 会一直输出并占住任务队列")
	case "attach":
		return bad("docker attach 会一直占用任务队列，请使用交互终端")
	case "wait":
		return bad("docker wait 会一直阻塞任务队列")
	case "exec":
		if hasInteractiveTTY(rest) {
			return bad("docker exec -it 会一直占用任务队列，请使用容器终端")
		}
	case "logs":
		if hasFollowFlag(rest) {
			return bad("docker logs -f 会一直输出并占住任务队列，请去掉 -f")
		}
	case "compose", "service":
		// Find first non-flag subcommand token (skipping -f <file>, -p <project>, etc.)
		for i := 0; i < len(rest); i++ {
			tok := rest[i]
			if tok == "-f" || tok == "--file" || tok == "-p" || tok == "--project-name" || tok == "--project-directory" || tok == "--env-file" || tok == "--profile" {
				i++
				continue
			}
			if strings.HasPrefix(tok, "-") {
				continue
			}
			if tok == "logs" && hasFollowFlag(rest[i+1:]) {
				return bad("docker " + name + " logs -f 会一直输出并占住任务队列，请去掉 -f")
			}
			break
		}
	}
	return nil
}

var sizePattern = regexp.MustCompile(`(?i)([\d.]+)\s*([kmgt]?i?b)`)
var numberPattern = regexp.MustCompile(`^[+-]?(?:\d+\.?\d*|\.\d+)`)

func number(s string) float64 {
	n, _ := strconv.ParseFloat(numberPattern.FindString(strings.TrimSpace(s)), 64)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	return n
}

// DockerSizeBytes converts the human-readable sizes returned by docker system df.
func DockerSizeBytes(s string) int64 { return int64(bytes(s)) }

func bytes(s string) float64 {
	m := sizePattern.FindStringSubmatch(s)
	if m == nil {
		return number(s)
	}
	unit := strings.ToLower(m[2])
	power := strings.Index("bkmgt", unit[:1])
	if power < 0 {
		return 0
	}
	base := float64(1000)
	if strings.Contains(unit, "i") {
		base = 1024
	}
	return number(m[1]) * math.Pow(base, float64(power))
}
func trimTail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	s = s[len(s)-limit:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}
func dockerError(prefix string, err error) error { return fmt.Errorf("%s：%w", prefix, err) }
