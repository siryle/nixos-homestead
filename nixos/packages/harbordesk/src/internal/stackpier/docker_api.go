package stackpier

import (
	"bufio"
	bytebuf "bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type dockerAPIClient struct {
	eventsClient *http.Client
	client       *http.Client
	baseURL      string
	dialRaw      func(ctx context.Context) (net.Conn, error)
}

func (c *dockerAPIClient) close() {
	if c.client != nil {
		c.client.CloseIdleConnections()
	}
	if c.eventsClient != nil {
		c.eventsClient.CloseIdleConnections()
	}
}

func dockerClientFor(transport *http.Transport, baseURL string, dialRaw func(ctx context.Context) (net.Conn, error)) *dockerAPIClient {
	// Event streams have no overall deadline, but must still connect promptly.
	events := transport.Clone()
	events.ResponseHeaderTimeout = 5 * time.Second
	return &dockerAPIClient{
		client:       &http.Client{Transport: transport},
		eventsClient: &http.Client{Transport: events},
		baseURL:      baseURL,
		dialRaw:      dialRaw,
	}
}

func newDockerAPIClientFromHost(host string, tlsVerify bool, certPath string) (*dockerAPIClient, error) {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "unix://") {
		sock := strings.TrimPrefix(host, "unix://")
		info, err := os.Stat(sock)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("Docker socket 路径不是 socket 文件: %s", sock)
		}
		dialRaw := func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", sock)
		}
		transport := &http.Transport{
			DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return dialRaw(ctx) },
			MaxIdleConns:    16,
			IdleConnTimeout: 90 * time.Second,
		}
		return dockerClientFor(transport, "http://docker", dialRaw), nil
	}
	if strings.HasPrefix(host, "tcp://") {
		addr := strings.TrimPrefix(host, "tcp://")
		if tlsVerify || certPath != "" {
			tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
			if certPath != "" {
				caPEM, err := os.ReadFile(filepath.Join(certPath, "ca.pem"))
				if err != nil {
					return nil, fmt.Errorf("读取 Docker TLS CA 失败: %w", err)
				}
				pool := x509.NewCertPool()
				if !pool.AppendCertsFromPEM(caPEM) {
					return nil, errors.New("Docker TLS CA 证书无效")
				}
				tlsCfg.RootCAs = pool
				cert, err := tls.LoadX509KeyPair(filepath.Join(certPath, "cert.pem"), filepath.Join(certPath, "key.pem"))
				if err != nil {
					return nil, fmt.Errorf("读取 Docker TLS 客户端证书失败: %w", err)
				}
				tlsCfg.Certificates = []tls.Certificate{cert}
			}
			dialRaw := func(ctx context.Context) (net.Conn, error) {
				d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: tlsCfg}
				return d.DialContext(ctx, "tcp", addr)
			}
			transport := &http.Transport{
				DialTLSContext:  func(ctx context.Context, _, _ string) (net.Conn, error) { return dialRaw(ctx) },
				MaxIdleConns:    16,
				IdleConnTimeout: 90 * time.Second,
			}
			return dockerClientFor(transport, "https://"+addr, dialRaw), nil
		}
		dialRaw := func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr)
		}
		transport := &http.Transport{
			DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return dialRaw(ctx) },
			MaxIdleConns:    16,
			IdleConnTimeout: 90 * time.Second,
		}
		return dockerClientFor(transport, "http://"+addr, dialRaw), nil
	}
	return nil, fmt.Errorf("不支持的 Docker endpoint: %s", host)
}

func newDockerAPIClient(dockerContext string) *dockerAPIClient {
	if os.Getenv("DOCKER_CONTEXT") != "" || os.Getenv("DOCKER_TLS") != "" || strings.TrimSpace(os.Getenv("DOCKER_TLS_VERIFY")) != "" {
		return nil
	}
	if dockerContext != "" && dockerContext != "default" {
		return nil
	}
	host := strings.TrimSpace(os.Getenv("DOCKER_HOST"))
	if host == "" {
		if dockerContext == "" {
			return nil
		}
		host = "unix:///var/run/docker.sock"
	}
	api, err := newDockerAPIClientFromHost(host, false, "")
	if err != nil {
		return nil
	}
	return api
}

type dockerResponseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b dockerResponseBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func (c *dockerAPIClient) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	timeout := 3 * time.Minute
	if method == http.MethodGet {
		timeout = 5 * time.Second
	}
	return c.doWithTimeout(ctx, method, path, body, timeout)
}

func (c *dockerAPIClient) doWithTimeout(ctx context.Context, method, path string, body io.Reader, timeout time.Duration) (*http.Response, error) {
	cancel := context.CancelFunc(func() {})
	if !strings.HasPrefix(path, "/events?") && timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		cancel()
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := c.client
	if method == http.MethodGet && strings.HasPrefix(path, "/events?") && c.eventsClient != nil {
		client = c.eventsClient
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = dockerResponseBody{resp.Body, cancel}
	return resp, nil
}

func (c *dockerAPIClient) readError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	var msg struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &msg) == nil && strings.TrimSpace(msg.Message) != "" {
		return errors.New(friendlyDockerErrorMessage(strings.TrimSpace(msg.Message)))
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		text = fmt.Sprintf("Docker API status %d", resp.StatusCode)
	}
	return errors.New(friendlyDockerErrorMessage(text))
}

type dockerAPIStatusError struct {
	statusCode int
	err        error
}

func (e *dockerAPIStatusError) Error() string { return e.err.Error() }
func (e *dockerAPIStatusError) Unwrap() error { return e.err }

func isDockerNotFound(err error) bool {
	var se *dockerAPIStatusError
	return errors.As(err, &se) && se.statusCode == http.StatusNotFound
}

func (c *dockerAPIClient) getJSON(ctx context.Context, path string, target any) error {
	resp, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return fmt.Errorf("Docker API GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &dockerAPIStatusError{statusCode: resp.StatusCode, err: fmt.Errorf("Docker API GET %s: %w", path, c.readError(resp))}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(target); err != nil {
		return fmt.Errorf("Docker API GET %s: %w", path, err)
	}
	return nil
}

type dockerAPIInfo struct {
	Name            string  `json:"Name"`
	ServerVersion   string  `json:"ServerVersion"`
	OperatingSystem string  `json:"OperatingSystem"`
	Architecture    string  `json:"Architecture"`
	NCPU            int     `json:"NCPU"`
	MemTotal        float64 `json:"MemTotal"`
}

func (c *dockerAPIClient) info(ctx context.Context) (dockerAPIInfo, error) {
	var out dockerAPIInfo
	err := c.getJSON(ctx, "/info", &out)
	return out, err
}

type dockerAPIContainer struct {
	ID      string `json:"Id"`
	Names   []string
	Image   string
	ImageID string
	Created int64
	State   string
	Status  string
	Ports   []struct {
		IP          string
		PrivatePort int
		PublicPort  int
		Type        string
	}
	Labels map[string]string
	Mounts []Mount
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress   string
			IPPrefixLen int
			Gateway     string
		}
	}
}

func formatDockerAPIPorts(ports []struct {
	IP          string
	PrivatePort int
	PublicPort  int
	Type        string
}) string {
	if len(ports) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ports))
	for _, p := range ports {
		proto := p.Type
		if proto == "" {
			proto = "tcp"
		}
		if p.PublicPort > 0 {
			host := ""
			if p.IP != "" {
				if strings.Contains(p.IP, ":") {
					host = "[" + p.IP + "]:"
				} else {
					host = p.IP + ":"
				}
			}
			parts = append(parts, fmt.Sprintf("%s%d->%d/%s", host, p.PublicPort, p.PrivatePort, proto))
		} else if p.PrivatePort > 0 {
			parts = append(parts, fmt.Sprintf("%d/%s", p.PrivatePort, proto))
		}
	}
	return strings.Join(parts, ", ")
}

func (c *dockerAPIClient) containers(ctx context.Context) ([]dockerAPIContainer, error) {
	var out []dockerAPIContainer
	err := c.getJSON(ctx, "/containers/json?all=1", &out)
	return out, err
}

type dockerAPIImage struct {
	ID          string `json:"Id"`
	RepoTags    []string
	RepoDigests []string
	Size        int64
	Created     int64
}

func (c *dockerAPIClient) images(ctx context.Context) ([]dockerAPIImage, error) {
	var out []dockerAPIImage
	err := c.getJSON(ctx, "/images/json", &out)
	return out, err
}

func (c *dockerAPIClient) inspectImage(ctx context.Context, ref string) (localImageInfo, error) {
	var out localImageInfo
	err := c.getJSON(ctx, "/images/"+url.PathEscape(ref)+"/json", &out)
	return out, err
}

type dockerAPINetwork struct {
	ID      string `json:"Id"`
	Name    string
	Driver  string
	Scope   string
	Options map[string]string
	IPAM    struct {
		Config []struct {
			Subnet     string
			Gateway    string
			IPRange    string
			AuxAddress map[string]string
		}
	}
	Containers map[string]json.RawMessage
}

func (c *dockerAPIClient) networks(ctx context.Context) ([]dockerAPINetwork, error) {
	var out []dockerAPINetwork
	err := c.getJSON(ctx, "/networks", &out)
	if err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	limit := make(chan struct{}, 6)
	errs := make([]error, len(out))
	missing := make([]bool, len(out))
	for i := range out {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case limit <- struct{}{}:
				defer func() { <-limit }()
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			err := c.getJSON(ctx, "/networks/"+url.PathEscape(out[i].ID), &out[i])
			if isDockerNotFound(err) {
				missing[i] = true
				return
			}
			errs[i] = err
		}()
	}
	wg.Wait()
	filtered := out[:0]
	for i, n := range out {
		if !missing[i] {
			filtered = append(filtered, n)
		}
	}
	return filtered, errors.Join(errs...)
}

type dockerAPIVolume struct {
	Name   string
	Driver string
}

func (c *dockerAPIClient) volumes(ctx context.Context, danglingOnly bool) ([]dockerAPIVolume, error) {
	path := "/volumes"
	if danglingOnly {
		path += `?filters=` + url.QueryEscape(`{"dangling":["true"]}`)
	}
	var out struct {
		Volumes []dockerAPIVolume
	}
	err := c.getJSON(ctx, path, &out)
	return out.Volumes, err
}

type containerStat struct {
	ID       string
	CPU      float64
	HasCPU   bool
	MemMB    float64
	HasMemMB bool
}

func (c *dockerAPIClient) containerStats(ctx context.Context, ids []string) ([]containerStat, error) {
	if len(ids) == 0 {
		return []containerStat{}, nil
	}
	results := make([]containerStat, len(ids))
	present := make([]bool, len(ids))
	workers := min(6, len(ids))
	jobs := make(chan int)
	var wg sync.WaitGroup
	var firstErr error
	var errMu sync.Mutex
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				var payload struct {
					CPUStats struct {
						CPUUsage struct {
							TotalUsage  uint64   `json:"total_usage"`
							PercpuUsage []uint64 `json:"percpu_usage"`
						} `json:"cpu_usage"`
						SystemCPUUsage uint64 `json:"system_cpu_usage"`
						OnlineCPUs     uint64 `json:"online_cpus"`
					} `json:"cpu_stats"`
					PreCPUStats struct {
						CPUUsage struct {
							TotalUsage uint64 `json:"total_usage"`
						} `json:"cpu_usage"`
						SystemCPUUsage uint64 `json:"system_cpu_usage"`
					} `json:"precpu_stats"`
					MemoryStats struct {
						Usage uint64            `json:"usage"`
						Stats map[string]uint64 `json:"stats"`
					} `json:"memory_stats"`
				}
				callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
				err := c.getJSON(callCtx, "/containers/"+url.PathEscape(ids[idx])+"/stats?stream=false", &payload)
				cancel()
				if err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
					continue
				}
				cpuPct := calculateCPUPercent(
					payload.CPUStats.CPUUsage.TotalUsage,
					payload.PreCPUStats.CPUUsage.TotalUsage,
					payload.CPUStats.SystemCPUUsage,
					payload.PreCPUStats.SystemCPUUsage,
					payload.CPUStats.OnlineCPUs,
					len(payload.CPUStats.CPUUsage.PercpuUsage),
				)
				usedMem := payload.MemoryStats.Usage
				if inactive, ok := payload.MemoryStats.Stats["inactive_file"]; ok && usedMem > inactive {
					usedMem -= inactive
				} else if cache, ok := payload.MemoryStats.Stats["cache"]; ok && usedMem > cache {
					usedMem -= cache
				}
				results[idx] = containerStat{
					ID:       ids[idx],
					CPU:      cpuPct,
					HasCPU:   true,
					MemMB:    float64(usedMem) / (1024 * 1024),
					HasMemMB: true,
				}
				present[idx] = true
			}
		}()
	}
sendJobs:
	for i := range ids {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break sendJobs
		}
	}
	close(jobs)
	wg.Wait()
	out := make([]containerStat, 0, len(ids))
	for i, item := range results {
		if present[i] {
			out = append(out, item)
		}
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

type dockerContainerState struct {
	Running    bool `json:"Running"`
	Paused     bool `json:"Paused"`
	Restarting bool `json:"Restarting"`
}

func (c *dockerAPIClient) containerState(ctx context.Context, id string) (dockerContainerState, error) {
	var payload struct {
		State *dockerContainerState `json:"State"`
	}
	if err := c.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/json", &payload); err != nil {
		return dockerContainerState{}, err
	}
	if payload.State == nil {
		return dockerContainerState{}, errors.New("容器状态不可用")
	}
	return *payload.State, nil
}

type dockerExecCreateOptions struct {
	Cmd          []string `json:"Cmd"`
	User         string   `json:"User,omitempty"`
	AttachStdin  bool     `json:"AttachStdin"`
	AttachStdout bool     `json:"AttachStdout"`
	AttachStderr bool     `json:"AttachStderr"`
	Tty          bool     `json:"Tty"`
	Env          []string `json:"Env,omitempty"`
	ConsoleSize  [2]uint  `json:"ConsoleSize,omitempty"`
}

func (c *dockerAPIClient) execCreate(ctx context.Context, containerID string, opts dockerExecCreateOptions) (string, error) {
	body, err := json.Marshal(opts)
	if err != nil {
		return "", err
	}
	resp, err := c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerID)+"/exec", bytebuf.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", c.readError(resp)
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ID) == "" {
		return "", errors.New("Docker 未返回 exec ID")
	}
	return out.ID, nil
}

type dockerExecSession struct {
	Conn   net.Conn
	Reader *bufio.Reader
}

func (s *dockerExecSession) Close() error {
	if s.Conn != nil {
		return s.Conn.Close()
	}
	return nil
}

func (c *dockerAPIClient) execAttach(ctx context.Context, execID string, rows, cols uint) (*dockerExecSession, error) {
	if c.dialRaw == nil {
		return nil, errors.New("当前 Docker 连接不支持交互终端")
	}
	payload, err := json.Marshal(map[string]any{
		"Detach":      false,
		"Tty":         true,
		"ConsoleSize": [2]uint{rows, cols},
	})
	if err != nil {
		return nil, err
	}
	conn, err := c.dialRaw(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/exec/"+url.PathEscape(execID)+"/start", bytebuf.NewReader(payload))
	if err != nil {
		stop()
		_ = conn.Close()
		return nil, err
	}
	req.Host = "docker"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	req.ContentLength = int64(len(payload))
	if err := req.Write(conn); err != nil {
		stop()
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReaderSize(conn, 32768)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		stop()
		_ = conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		err := c.readError(resp)
		_ = resp.Body.Close()
		stop()
		_ = conn.Close()
		return nil, err
	}
	// Stop the setup canceler once hijacked; caller owns conn lifetime from here.
	stop()
	return &dockerExecSession{Conn: conn, Reader: br}, nil
}

func (c *dockerAPIClient) execResize(ctx context.Context, execID string, rows, cols uint) error {
	path := fmt.Sprintf("/exec/%s/resize?h=%d&w=%d", url.PathEscape(execID), rows, cols)
	resp, err := c.do(ctx, http.MethodPost, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return c.readError(resp)
	}
	return nil
}

func (c *dockerAPIClient) containerInspectPretty(ctx context.Context, id string) (string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", c.readError(resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	var buf bytebuf.Buffer
	if json.Indent(&buf, raw, "", "    ") == nil {
		return buf.String(), nil
	}
	return string(raw), nil
}

const maxDockerLogFrameBytes = 16 << 20 // 16 MiB

func calculateCPUPercent(total, preTotal, sys, preSys, onlineCPUs uint64, percpuLen int) float64 {
	if total <= preTotal || sys <= preSys {
		return 0
	}
	cpuDelta := float64(total - preTotal)
	sysDelta := float64(sys - preSys)
	cpus := float64(onlineCPUs)
	if cpus == 0 {
		cpus = float64(percpuLen)
	}
	if cpus == 0 {
		cpus = 1
	}
	return (cpuDelta / sysDelta) * cpus * 100.0
}

func (c *dockerAPIClient) containerLogs(ctx context.Context, id string, tail int) (string, error) {
	path := fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&tail=%d&timestamps=1", url.PathEscape(id), tail)
	resp, err := c.doWithTimeout(ctx, http.MethodGet, path, nil, 15*time.Second)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", c.readError(resp)
	}
	reader := bufio.NewReader(resp.Body)
	peek, _ := reader.Peek(8)
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	multiplexed := strings.Contains(ct, "multiplexed-stream") || (!strings.Contains(ct, "raw-stream") && len(peek) == 8 && peek[0] <= 2 && peek[1] == 0 && peek[2] == 0 && peek[3] == 0)
	const limit = 4000000
	out := &tailWriter{limit: limit}
	var total int64
	if multiplexed {
		var header [8]byte
		for {
			_, err := io.ReadFull(reader, header[:])
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", err
			}
			if header[0] > 2 || header[1] != 0 || header[2] != 0 || header[3] != 0 {
				return "", errors.New("Docker 日志流格式无效")
			}
			frameLen := int64(binary.BigEndian.Uint32(header[4:]))
			if frameLen > maxDockerLogFrameBytes {
				return "", errors.New("Docker 日志帧超过安全上限")
			}
			n, err := io.CopyN(out, reader, frameLen)
			if err != nil {
				return "", err
			}
			total += n
		}
	} else {
		total, err = io.Copy(out, reader)
		if err != nil {
			return "", err
		}
	}
	text := trimTail(out.String(), limit)
	if total > limit {
		text = "[日志已截断，仅显示最后 4 MB]\n" + text
	}
	return text, nil
}

func (c *dockerAPIClient) containerLifecycle(ctx context.Context, id, action string) error {
	method := http.MethodPost
	path := "/containers/" + url.PathEscape(id) + "/" + action
	if action == "remove" || action == "rm" {
		method = http.MethodDelete
		path = "/containers/" + url.PathEscape(id)
	}
	resp, err := c.do(ctx, method, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return c.readError(resp)
	}
	return nil
}

func (c *dockerAPIClient) removeImage(ctx context.Context, ref string) (string, error) {
	resp, err := c.do(ctx, http.MethodDelete, "/images/"+url.PathEscape(ref), nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", c.readError(resp)
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	return string(data), nil
}

func (c *dockerAPIClient) pruneImages(ctx context.Context, all bool) (string, error) {
	path := "/images/prune"
	if all {
		path += `?filters=` + url.QueryEscape(`{"dangling":["false"]}`)
	}
	resp, err := c.do(ctx, http.MethodPost, path, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", c.readError(resp)
	}
	var res struct {
		ImagesDeleted  []struct{ Untagged, Deleted string }
		SpaceReclaimed int64
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&res); err != nil {
		return "", fmt.Errorf("Docker 已响应清理请求，但无法确认清理结果，请刷新镜像列表：%w", err)
	}
	return fmt.Sprintf("已清理 %d 条镜像记录，释放空间 %d 字节。\n", len(res.ImagesDeleted), res.SpaceReclaimed), nil
}

func (c *dockerAPIClient) createResource(ctx context.Context, kind, name string) error {
	return c.createNetwork(ctx, NetworkCreateRequest{Name: name, Driver: "bridge"}, kind)
}

func (c *dockerAPIClient) createNetwork(ctx context.Context, req NetworkCreateRequest, kind string) error {
	var path string
	var body []byte
	if kind == "network" {
		path = "/networks/create"
		payload := map[string]any{"Name": req.Name}
		driver := strings.TrimSpace(req.Driver)
		if driver == "" {
			driver = "bridge"
		}
		payload["Driver"] = driver
		if driver == "macvlan" {
			payload["Options"] = map[string]string{"parent": req.Parent}
			cfg := map[string]any{}
			if req.Subnet != "" {
				cfg["Subnet"] = req.Subnet
			}
			if req.Gateway != "" {
				cfg["Gateway"] = req.Gateway
			}
			if req.IPRange != "" {
				cfg["IPRange"] = req.IPRange
			}
			if len(req.AuxAddress) > 0 {
				cfg["AuxAddress"] = req.AuxAddress
			}
			if len(cfg) > 0 {
				payload["IPAM"] = map[string]any{"Config": []map[string]any{cfg}}
			}
		} else if req.Subnet != "" || req.Gateway != "" {
			cfg := map[string]any{}
			if req.Subnet != "" {
				cfg["Subnet"] = req.Subnet
			}
			if req.Gateway != "" {
				cfg["Gateway"] = req.Gateway
			}
			payload["IPAM"] = map[string]any{"Config": []map[string]any{cfg}}
		}
		body, _ = json.Marshal(payload)
	} else {
		path = "/volumes/create"
		body, _ = json.Marshal(map[string]string{"Name": req.Name})
	}
	resp, err := c.do(ctx, http.MethodPost, path, bytebuf.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return c.readError(resp)
	}
	return nil
}

func (c *dockerAPIClient) removeResource(ctx context.Context, kind, name string) error {
	path := "/" + kind + "s/" + url.PathEscape(name)
	resp, err := c.do(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return c.readError(resp)
	}
	return nil
}

func (e *Engine) watchEvents() {
	defer e.wg.Done()
	if e.api == nil {
		return
	}
	backoff := time.Second
	for {
		if e.ctx.Err() != nil {
			return
		}
		err := e.streamEventsOnce()
		e.mu.Lock()
		e.eventsConnected = false
		e.mu.Unlock()
		if e.ctx.Err() != nil {
			return
		}
		if err != nil {
			backoff = min(backoff*2, 15*time.Second)
		} else {
			backoff = time.Second
		}
		timer := time.NewTimer(backoff)
		select {
		case <-e.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (e *Engine) streamEventsOnce() error {
	path := `/events?filters=` + url.QueryEscape(`{"type":["container","image","volume","network"]}`)
	resp, err := e.api.do(e.ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return e.api.readError(resp)
	}
	e.mu.Lock()
	e.eventsConnected = true
	e.mu.Unlock()
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 16*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Type   string `json:"Type"`
			Action string `json:"Action"`
			Actor  struct {
				ID         string            `json:"ID"`
				Attributes map[string]string `json:"Attributes"`
			} `json:"Actor"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err == nil {
			e.handleDockerEvent(ev.Type, ev.Action, ev.Actor.ID, ev.Actor.Attributes)
			if strings.HasPrefix(ev.Action, "exec_") || strings.HasPrefix(ev.Action, "health_status") {
				continue
			}
		}
		e.Invalidate()
	}
	return scanner.Err()
}

func (e *Engine) handleDockerEvent(evType, action, actorID string, attrs map[string]string) {
	if evType != "container" || e.OnAlert == nil {
		return
	}
	name := strings.TrimPrefix(strings.TrimSpace(attrs["name"]), "/")
	if name == "" {
		if len(actorID) > 12 {
			name = actorID[:12]
		} else {
			name = actorID
		}
	}
	if name == "" {
		name = "unknown"
	}
	image := strings.TrimSpace(attrs["image"])
	detail := fmt.Sprintf("容器：%s", name)
	if image != "" {
		detail += fmt.Sprintf("\n镜像：%s", image)
	}
	switch {
	case action == "oom":
		e.emitAlert("container", "critical", name+":oom", fmt.Sprintf("容器发生 OOM：%s", name), detail+"\n事件：内存溢出被终止")
	case action == "die":
		exitCode := strings.TrimSpace(attrs["exitCode"])
		if exitCode != "" && exitCode != "0" {
			e.emitAlert("container", "warning", name+":die", fmt.Sprintf("容器异常退出：%s", name), detail+fmt.Sprintf("\n退出码：%s", exitCode))
		}
	case action == "health_status: unhealthy":
		e.emitAlert("container", "warning", name+":unhealthy", fmt.Sprintf("容器健康检查失败：%s", name), detail+"\n状态：unhealthy")
	}
}

func splitRepoTag(ref string) (repo, tag string) {
	if ref == "" || ref == "<none>:<none>" {
		return "<none>", "<none>"
	}
	lastColon := strings.LastIndex(ref, ":")
	lastSlash := strings.LastIndex(ref, "/")
	if lastColon > lastSlash {
		return ref[:lastColon], ref[lastColon+1:]
	}
	return ref, "<none>"
}

func (e *Engine) collectViaAPI(ctx context.Context) (Snapshot, error) {
	started := time.Now()
	var (
		host       dockerAPIInfo
		hostErr    error
		containers []dockerAPIContainer
		contErr    error
		images     []dockerAPIImage
		imgErr     error
		volumes    []dockerAPIVolume
		volErr     error
		networks   []dockerAPINetwork
		netErr     error
		projects   []Project
		projectErr error
	)

	// Host info rarely changes; reuse cached copy within 5 minutes.
	e.mu.Lock()
	cachedHost := e.cachedHost
	hostFresh := cachedHost != nil && e.clock().Sub(e.cachedHostAt) < 5*time.Minute
	e.mu.Unlock()

	var wg sync.WaitGroup
	if !hostFresh {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.Now()
			host, hostErr = e.api.info(ctx)
			e.recordTiming("info", t)
		}()
	} else {
		host = *cachedHost
	}
	wg.Add(5)
	go func() {
		defer wg.Done()
		t := time.Now()
		containers, contErr = e.api.containers(ctx)
		e.recordTiming("ps", t)
	}()
	go func() {
		defer wg.Done()
		t := time.Now()
		images, imgErr = e.api.images(ctx)
		e.recordTiming("image_ls", t)
	}()
	go func() {
		defer wg.Done()
		t := time.Now()
		volumes, volErr = e.api.volumes(ctx, false)
		e.recordTiming("volume_ls", t)
	}()
	go func() {
		defer wg.Done()
		t := time.Now()
		networks, netErr = e.api.networks(ctx)
		e.recordTiming("network_ls", t)
	}()
	go func() {
		defer wg.Done()
		projects, projectErr = e.Projects()
	}()
	wg.Wait()

	for _, err := range []error{hostErr, contErr, imgErr, volErr, netErr} {
		if err != nil {
			return Snapshot{}, err
		}
	}
	if !hostFresh {
		e.mu.Lock()
		h := host
		e.cachedHost = &h
		e.cachedHostAt = e.clock()
		e.mu.Unlock()
	}

	data := emptySnapshot()
	data.Info = Info{Name: host.Name, Version: host.ServerVersion, OS: host.OperatingSystem, Arch: host.Architecture, CPUs: host.NCPU, TotalMemory: host.MemTotal, Connected: true}

	inspected := make([]inspectedContainer, 0, len(containers))
	for _, c := range containers {
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		if name == "" {
			name = c.ID[:min(12, len(c.ID))]
		}
		image := c.Image
		if original := c.Labels[originalImageLabel]; original != "" && strings.HasPrefix(image, "sha256:") {
			image = original
		}
		ports := formatDockerAPIPorts(c.Ports)
		var cNets []ContainerNetwork
		if len(c.NetworkSettings.Networks) > 0 {
			cNets = make([]ContainerNetwork, 0, len(c.NetworkSettings.Networks))
			for netName, info := range c.NetworkSettings.Networks {
				cNets = append(cNets, ContainerNetwork{
					Name:      netName,
					IPAddress: info.IPAddress,
					PrefixLen: info.IPPrefixLen,
					Gateway:   info.Gateway,
				})
			}
			slices.SortFunc(cNets, func(a, b ContainerNetwork) int { return strings.Compare(a.Name, b.Name) })
		}
		data.Containers = append(data.Containers, Container{
			ID: c.ID, Name: name, Image: image,
			Stack:    c.Labels["com.docker.compose.project"],
			Service:  c.Labels["com.docker.compose.service"],
			OneOff:   strings.EqualFold(c.Labels["com.docker.compose.oneoff"], "true"),
			State:    c.State,
			Status:   c.Status,
			Ports:    ports,
			Networks: cNets,
			ImageID:  c.ImageID,
			Mounts:   c.Mounts,
		})
		created := ""
		if c.Created > 0 {
			created = time.Unix(c.Created, 0).UTC().Format(time.RFC3339Nano)
		}
		ic := inspectedContainer{ID: c.ID, Image: c.ImageID, Created: created, Mounts: c.Mounts}
		ic.Config.Image = c.Image
		ic.Config.Labels = c.Labels
		inspected = append(inspected, ic)
	}

	seen := map[string]bool{}
	for _, img := range images {
		tags := img.RepoTags
		if len(tags) == 0 {
			tags = []string{"<none>:<none>"}
		}
		for _, rt := range tags {
			repo, tag := splitRepoTag(rt)
			key := img.ID + "\x00" + repo + "\x00" + tag
			if seen[key] {
				continue
			}
			seen[key] = true
			inUse := slices.ContainsFunc(data.Containers, func(c Container) bool { return c.ImageID == img.ID })
			created := ""
			if img.Created > 0 {
				created = time.Unix(img.Created, 0).UTC().Format(time.RFC3339)
			}
			data.Images = append(data.Images, Image{ID: img.ID, Repository: repo, Tag: tag, Size: float64(max(0, img.Size)), Created: created, InUse: inUse})
		}
	}

	e.buildStacks(ctx, &data, projects, projectErr, inspected)
	netDrivers := map[string]string{}
	for _, n := range networks {
		item := Network{
			ID:         n.ID,
			Name:       n.Name,
			Driver:     n.Driver,
			Scope:      n.Scope,
			Subnet:     "—",
			Parent:     n.Options["parent"],
			Containers: len(n.Containers),
		}
		netDrivers[n.Name] = n.Driver
		var subnets, gateways, ranges []string
		for _, config := range n.IPAM.Config {
			if config.Subnet != "" {
				subnets = append(subnets, config.Subnet)
			}
			if config.Gateway != "" {
				gateways = append(gateways, config.Gateway)
			}
			if config.IPRange != "" {
				ranges = append(ranges, config.IPRange)
			}
		}
		if len(subnets) > 0 {
			item.Subnet = strings.Join(subnets, ", ")
		}
		if len(gateways) > 0 {
			item.Gateway = strings.Join(gateways, ", ")
		}
		if len(ranges) > 0 {
			item.IPRange = strings.Join(ranges, ", ")
		}
		data.Networks = append(data.Networks, item)
	}
	for i := range data.Containers {
		for j := range data.Containers[i].Networks {
			if drv, ok := netDrivers[data.Containers[i].Networks[j].Name]; ok {
				data.Containers[i].Networks[j].Driver = drv
			}
		}
	}
	for _, v := range volumes {
		inUse := slices.ContainsFunc(data.Containers, func(c Container) bool { return containerUses(c, v.Name) })
		data.Volumes = append(data.Volumes, Volume{Name: v.Name, Driver: v.Driver, InUse: inUse})
	}
	e.recordTiming("collect_api", started)
	if projectErr != nil {
		data.Info.Error = projectErr.Error()
	}
	return data, nil
}

func (e *Engine) recordTiming(name string, started time.Time) {
	e.mu.Lock()
	e.timings[name] = float64(time.Since(started).Microseconds()) / 1000
	e.mu.Unlock()
}

// buildProjectCacheKey returns a lightweight stat signature for a managed project folder.
type cachedProject struct {
	composeFile  string
	composeMod   int64
	composeSize  int64
	metaMod      int64
	pinsMod      int64
	serviceCount int
	project      Project
	err          error
}

func fileStatSig(path string) (int64, int64, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, 0, false
	}
	return info.ModTime().UnixNano(), info.Size(), true
}

func hasComposeOverride(folder string) (bool, error) {
	for _, file := range []string{"compose.override.yaml", "compose.override.yml", "docker-compose.override.yaml", "docker-compose.override.yml"} {
		if _, err := os.Lstat(filepath.Join(folder, file)); err == nil {
			return true, fmt.Errorf("发现覆盖文件 %s，暂不支持多文件 Compose 托管，请在宿主机管理此项目", file)
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

func (e *Engine) readManagedProjectCached(name string) (*Project, error) {
	folder, err := stackPath(e.StacksDir, name)
	if err != nil {
		return nil, err
	}
	if _, overrideErr := hasComposeOverride(folder); overrideErr != nil {
		return nil, overrideErr
	}
	var composeFile string
	var composeMod, composeSize int64
	for _, file := range composeFiles {
		candidate := filepath.Join(folder, file)
		if mod, sz, ok := fileStatSig(candidate); ok {
			composeFile, composeMod, composeSize = candidate, mod, sz
			break
		}
	}
	if composeFile == "" {
		return nil, nil
	}
	metaMod, _, _ := fileStatSig(filepath.Join(folder, ".stackpier.json"))
	pinsMod, _, _ := fileStatSig(filepath.Join(folder, imagePinsFile))

	e.mu.Lock()
	cached, ok := e.projectCache[name]
	e.mu.Unlock()
	if ok && cached.composeFile == composeFile && cached.composeMod == composeMod && cached.composeSize == composeSize && cached.metaMod == metaMod && cached.pinsMod == pinsMod {
		if cached.err != nil {
			return nil, cached.err
		}
		p := cached.project
		return &p, nil
	}

	proj, readErr := readManagedProject(e.StacksDir, name)
	e.mu.Lock()
	if e.projectCache == nil {
		e.projectCache = map[string]cachedProject{}
	}
	if readErr != nil {
		e.projectCache[name] = cachedProject{composeFile: composeFile, composeMod: composeMod, composeSize: composeSize, metaMod: metaMod, pinsMod: pinsMod, err: readErr}
	} else if proj != nil {
		cfg, _ := validateCompose(proj.Compose)
		e.projectCache[name] = cachedProject{composeFile: composeFile, composeMod: composeMod, composeSize: composeSize, metaMod: metaMod, pinsMod: pinsMod, serviceCount: len(cfg.Services), project: *proj}
	}
	e.mu.Unlock()
	return proj, readErr
}

func (e *Engine) buildStacks(ctx context.Context, data *Snapshot, projects []Project, projectErr error, inspected []inspectedContainer) {
	names := []string{}
	projectByName := map[string]Project{}
	for _, p := range projects {
		names = append(names, p.Name)
		projectByName[p.Name] = p
	}
	for _, c := range data.Containers {
		if c.Stack != "" && !slices.Contains(names, c.Stack) {
			names = append(names, c.Stack)
		}
	}
	for _, name := range names {
		p, managed := projectByName[name]
		s := p.Stack
		if !managed {
			s = Stack{ID: name, Name: name, Description: "由 Docker Compose 创建的项目", Icon: "layers", Color: "#4385df"}
			var latest time.Time
			for _, c := range inspected {
				if c.Config.Labels["com.docker.compose.project"] != name {
					continue
				}
				if created, err := time.Parse(time.RFC3339Nano, c.Created); err == nil && created.After(latest) {
					latest = created
				}
			}
			if !latest.IsZero() {
				s.UpdatedAt = timestamp(latest)
			}
			external, err := e.externalProject(ctx, name, inspected)
			if message, broken := projectFailure(projectErr, name); broken {
				s.UpdateError = message
			} else if err != nil {
				s.UpdateError = err.Error()
			} else {
				s.CanUpdate = true
				s.ComposeFile = external.ComposeFile
			}
		} else {
			s.CanUpdate = true
			for _, c := range inspected {
				if c.Config.Labels["com.docker.compose.project"] == name {
					files := strings.Split(c.Config.Labels["com.docker.compose.project.config_files"], ",")
					if len(files) <= 1 {
						continue
					}
					pinPath := filepath.Join(filepath.Dir(s.ComposeFile), imagePinsFile)
					allowed := len(files) == 2 && filepath.Clean(files[0]) == filepath.Clean(s.ComposeFile) && filepath.Clean(files[1]) == pinPath && slices.Contains(p.ComposeFiles, pinPath)
					if !allowed {
						s.CanUpdate = false
						s.UpdateError = "容器使用多文件 Compose，暂不支持单文件托管，请在宿主机管理此项目"
					}
				}
			}
			if s.Description == "" {
				s.Description = "由 Docker Compose 创建的项目"
			}
		}
		s.Ports = []string{}
		s.Images = []string{}
		count := 0
		for _, c := range data.Containers {
			if c.Stack != name {
				continue
			}
			count++
			if c.State == "running" {
				s.Running++
			}
			if !slices.Contains(s.Images, c.Image) {
				s.Images = append(s.Images, c.Image)
			}
			if c.Ports != "" {
				s.Ports = append(s.Ports, c.Ports)
			}
		}
		svcCount := 0
		if managed {
			e.mu.Lock()
			if cp, ok := e.projectCache[name]; ok {
				svcCount = cp.serviceCount
			}
			e.mu.Unlock()
		}
		if svcCount == 0 && s.Compose != "" {
			config, _ := validateCompose(s.Compose)
			svcCount = len(config.Services)
		}
		s.Services = max(svcCount, count)
		s.Status = stackStatus(count, s.Running)
		data.Stacks = append(data.Stacks, s)
	}
	if projectErr != nil {
		data.Info.Error = projectErr.Error()
	}
}
