package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var dockerID = regexp.MustCompile("^[a-f0-9]{64}$")
var dnsName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,252}$")

type limitedBuf struct{ buf bytes.Buffer }

func (b *limitedBuf) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 4<<20 {
		return 0, errors.New("输出过大")
	}
	return b.buf.Write(p)
}
func dockerRead(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var out limitedBuf
	cmd.Stdout = &out
	cmd.Stderr = &out
	e := cmd.Run()
	if e != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		msg := out.buf.String()
		if len(msg) > 512 {
			msg = msg[:512]
		}
		return "", fmt.Errorf("%w %s", e, msg)
	}
	return strings.TrimSpace(out.buf.String()), nil
}
func (s *Server) dockerOverview(w http.ResponseWriter, r *http.Request, action string) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	switch action {
	case "containers", "docker-space":
		args := []string{"stats", "--no-stream", "--format", "{{json .}}"}
		if action == "docker-space" {
			args = []string{"system", "df", "--format", "{{json .}}"}
		}
		raw, e := dockerRead(ctx, args...)
		if e != nil {
			return nil, e
		}
		rows := []map[string]any{}
		for _, line := range strings.Split(raw, "\n") {
			if line == "" {
				continue
			}
			var row map[string]any
			if e = json.Unmarshal([]byte(line), &row); e != nil {
				return nil, e
			}
			rows = append(rows, row)
		}
		if action == "docker-space" {
			var total int64
			size := "不可用"
			if s.hostMgr().helper.Call(ctx, "docker.log-size", s.hostActor(r), nil, &total) == nil {
				size = fmt.Sprintf("%.2f MiB", float64(total)/1048576)
			}
			rows = append(rows, map[string]any{"Type": "容器日志", "Size": size, "Reclaimable": "—"})
		}
		return rows, nil
	case "probe":
		var p struct {
			ID, Host, Mode string
			Port           int
		}
		if nasBody(w, r, &p) != nil || !dockerID.MatchString(p.ID) || (!dnsName.MatchString(p.Host) && net.ParseIP(p.Host) == nil) {
			return nil, errors.New("容器或目标地址无效")
		}
		args := []string{"exec", p.ID}
		start := time.Now()
		if p.Mode == "dns" {
			args = append(args, "getent", "hosts", p.Host)
		} else {
			if p.Port < 1 || p.Port > 65535 {
				return nil, errors.New("端口无效")
			}
			switch p.Mode {
			case "tcp":
				args = append(args, "nc", "-z", "-v", "-w", "5", p.Host, strconv.Itoa(p.Port))
			case "http", "https":
				args = append(args, "curl", "-q", "--noproxy", "*", "-sS", "-o", "/dev/null", "-w", "HTTP %{http_code} · %{remote_ip}", "--max-time", "7", p.Mode+"://"+net.JoinHostPort(p.Host, strconv.Itoa(p.Port))+"/")
			default:
				return nil, errors.New("不支持的测试")
			}
		}
		result, e := dockerRead(ctx, args...)
		if e != nil && strings.Contains(e.Error(), "executable file not found") {
			if p.Mode == "dns" {
				result, e = dockerRead(ctx, "exec", p.ID, "nslookup", p.Host)
			} else if p.Mode == "http" || p.Mode == "https" {
				result, e = dockerRead(ctx, "exec", p.ID, "wget", "-T", "6", "--spider", "-S", p.Mode+"://"+net.JoinHostPort(p.Host, strconv.Itoa(p.Port))+"/")
			}
		}
		if e != nil {
			return nil, fmt.Errorf("%d ms · %w", time.Since(start).Milliseconds(), e)
		}
		if len(result) > 1500 {
			result = result[:1500]
		}
		return fmt.Sprintf("%d ms · 连接成功 %s", time.Since(start).Milliseconds(), result), nil
	}
	ids, e := dockerRead(ctx, "ps", "-aq", "--no-trunc")
	if e != nil {
		return nil, e
	}
	type item struct {
		ID, Name, Mode, Stack, Depends string
		Restarts                       int
		Running                        bool
		Networks                       map[string]struct {
			IPAddress, Gateway string
			IPPrefixLen        int
		}
		Ports map[string][]struct{ HostIp, HostPort string }
	}
	out := []item{}
	if ids != "" {
		args := []string{"inspect", "--type", "container", "--format", `{"Stack":{{json (index .Config.Labels "com.docker.compose.project")}},"Depends":{{json (index .Config.Labels "com.docker.compose.depends_on")}},"Restarts":{{.RestartCount}},"ID":{{json .Id}},"Name":{{json .Name}},"Running":{{.State.Running}},"Mode":{{json .HostConfig.NetworkMode}},"Networks":{{json .NetworkSettings.Networks}},"Ports":{{json .HostConfig.PortBindings}}}`}
		for _, id := range strings.Fields(ids) {
			if !dockerID.MatchString(id) {
				return nil, errors.New("Docker ID 无效")
			}
			args = append(args, id)
		}
		raw, e := dockerRead(ctx, args...)
		if e != nil {
			return nil, e
		}
		for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var it item
			if e = json.Unmarshal([]byte(line), &it); e != nil {
				return nil, e
			}
			it.Name = strings.TrimPrefix(it.Name, "/")
			out = append(out, it)
		}
	}
	fw := map[string]string{}
	for _, unit := range []string{"homelab-docker-published-fw", "homelab-docker-host-fw", "firewall"} {
		b, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit+".service").Output()
		fw[unit] = strings.TrimSpace(string(b))
	}
	rules := map[string]string{}
	if e := s.hostMgr().helper.Call(ctx, "docker.rules", s.hostActor(r), nil, &rules); e != nil {
		rules["防火墙"] = "无法读取规则"
	}
	mac, _ := s.macvlanStatusMap(ctx)
	return map[string]any{"items": out, "firewall": fw, "rules": rules, "macvlan": mac}, nil
}
