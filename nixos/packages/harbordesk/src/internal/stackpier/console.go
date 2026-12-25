package stackpier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type consoleMessage struct {
	Type    string  `json:"type"`
	Command *string `json:"command"`
	User    *string `json:"user"`
	Cols    int     `json:"cols"`
	Rows    int     `json:"rows"`
	Data    *string `json:"data"`
}
type consoleSession struct {
	cancel  context.CancelFunc
	ws      *websocket.Conn
	writeMu sync.Mutex
}

func (c *consoleSession) send(kind int, data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return c.ws.WriteMessage(kind, data)
}
func (c *consoleSession) json(value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.send(websocket.TextMessage, b)
}
func (c *consoleSession) error(err error) {
	_ = c.json(map[string]string{"type": "error", "message": err.Error()})
}
func consoleSize(m consoleMessage) error {
	if m.Cols < 2 || m.Cols > 500 || m.Rows < 1 || m.Rows > 300 {
		return errors.New("终端尺寸不合法")
	}
	return nil
}

var userPattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*(?::[a-zA-Z0-9_][a-zA-Z0-9_.-]*)?$`)

func consoleOptions(m consoleMessage) (dockerExecCreateOptions, error) {
	command, user := "/bin/sh", ""
	if m.Command != nil {
		command = *m.Command
	}
	if m.User != nil {
		user = *m.User
	}
	if strings.TrimSpace(command) == "" || textLen(command) > 8192 {
		return dockerExecCreateOptions{}, errors.New("请输入容器中的 Shell 路径或可执行命令")
	}
	if textLen(user) > 128 || (user != "" && !userPattern.MatchString(user)) {
		return dockerExecCreateOptions{}, errors.New("用户需为用户名或 UID，可附加 :组名或 GID")
	}
	args, err := parseCommand("exec " + command)
	if err != nil {
		return dockerExecCreateOptions{}, err
	}
	args = args[1:]
	if len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return dockerExecCreateOptions{}, errors.New("请输入容器中的 Shell 路径或可执行命令")
	}
	if err := consoleSize(m); err != nil {
		return dockerExecCreateOptions{}, err
	}
	return dockerExecCreateOptions{
		Cmd:          args,
		User:         user,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		Tty:          true,
		Env:          []string{"TERM=xterm-256color"},
		ConsoleSize:  [2]uint{uint(m.Rows), uint(m.Cols)},
	}, nil
}
func (a *App) consoleDocker(ctx context.Context) (*dockerAPIClient, error) {
	if host := strings.TrimSpace(os.Getenv("DOCKER_HOST")); host != "" && a.engine.DockerContext == "" {
		tlsVerify := strings.TrimSpace(os.Getenv("DOCKER_TLS_VERIFY")) != "" && strings.TrimSpace(os.Getenv("DOCKER_TLS_VERIFY")) != "0"
		certPath := strings.TrimSpace(os.Getenv("DOCKER_CERT_PATH"))
		return newDockerAPIClientFromHost(host, tlsVerify, certPath)
	}
	text, err := a.engine.exec(ctx, []string{"context", "inspect"}, RunOptions{Timeout: 15 * time.Second, FullOutput: true})
	if err != nil {
		return nil, err
	}
	var contexts []struct {
		Endpoints   map[string]struct{ Host string }
		TLSMaterial map[string][]string
	}
	if err = json.Unmarshal([]byte(text), &contexts); err != nil {
		return nil, err
	}
	if len(contexts) > 0 {
		endpoint := contexts[0].Endpoints["docker"]
		if strings.HasPrefix(endpoint.Host, "unix://") || (strings.HasPrefix(endpoint.Host, "tcp://") && len(contexts[0].TLSMaterial["docker"]) == 0) {
			return newDockerAPIClientFromHost(endpoint.Host, false, "")
		}
	}
	return nil, errors.New("当前 Docker context 的终端连接暂不支持；请使用本地 Docker socket 或 DOCKER_HOST 与 TLS 证书环境变量")
}
func (a *App) console(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r.Header.Get("Origin"), r.Host) {
		writeError(w, fail("不允许跨站操作", 403))
		return
	}
	id := r.PathValue("id")
	if err := assertResource(id); err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	c := &consoleSession{cancel: cancel}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		cancel()
		writeError(w, fail("服务正在关闭", 503))
		return
	}
	if len(a.consoles) >= 16 {
		a.mu.Unlock()
		cancel()
		writeError(w, fail("终端连接数已达上限", 429))
		return
	}
	a.consoles[c] = struct{}{}
	a.wg.Add(1)
	a.mu.Unlock()
	defer func() { cancel(); a.mu.Lock(); delete(a.consoles, c); a.mu.Unlock(); a.wg.Done() }()
	upgrader := websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 32768, CheckOrigin: func(r *http.Request) bool { return sameOrigin(r.Header.Get("Origin"), r.Host) }, EnableCompression: false}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c.ws = ws
	defer ws.Close()
	ws.SetReadLimit(64 * 1024)
	_ = ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(60 * time.Second)) })
	valid := func() bool {
		if ctx.Err() != nil {
			return false
		}
		if a.opts.Demo {
			return true
		}
		return a.opts.ValidateTrustedRequest != nil && a.opts.ValidateTrustedRequest(r)
	}
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(time.Second)
		nextPing := time.Now().Add(30 * time.Second)
		defer ticker.Stop()
		defer ws.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !valid() {
					cancel()
					return
				}
				if time.Now().Before(nextPing) {
					continue
				}
				nextPing = time.Now().Add(30 * time.Second)
				if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-heartbeatDone }()
	read := func() (consoleMessage, error) {
		var m consoleMessage
		kind, data, err := ws.ReadMessage()
		if err != nil {
			return m, err
		}
		if !valid() {
			return m, errors.New("登录会话已失效")
		}
		if kind != websocket.TextMessage {
			return m, errors.New("终端消息格式不合法")
		}
		if err = json.Unmarshal(data, &m); err != nil {
			return m, errors.New("终端消息格式不合法")
		}
		return m, nil
	}
	first, err := read()
	if err != nil {
		c.error(err)
		return
	}
	if first.Type != "connect" {
		c.error(errors.New("请先连接终端"))
		return
	}
	options, err := consoleOptions(first)
	if err != nil {
		c.error(err)
		return
	}
	if a.opts.Demo {
		a.mu.Lock()
		name, state := "", ""
		for _, container := range a.db.Demo.Containers {
			if container.ID == id {
				name, state = container.Name, container.State
				break
			}
		}
		a.mu.Unlock()
		if name == "" {
			c.error(errors.New("容器不存在"))
			return
		}
		if state != "running" {
			c.error(errors.New("容器未运行，请先启动容器"))
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(60 * time.Second))
		_ = c.json(map[string]string{"type": "ready"})
		user := options.User
		if user == "" {
			user = "root"
		}
		_ = c.json(map[string]string{"type": "output", "data": fmt.Sprintf("StackPier 演示终端 · 未连接真实 Docker\r\n仅模拟 echo、whoami、pwd、Ctrl+C 和 exit。\r\n%s@%s:/# ", user, name)})
		input := []rune{}
		for {
			m, err := read()
			if err != nil {
				return
			}
			if m.Type == "resize" {
				if err := consoleSize(m); err != nil {
					c.error(err)
					return
				}
				continue
			}
			if m.Type != "input" || m.Data == nil || textLen(*m.Data) > 16384 {
				c.error(errors.New("终端输入不合法或过长"))
				return
			}
			for _, char := range *m.Data {
				output := ""
				switch char {
				case '\x03':
					input = nil
					output = "^C\r\n/# "
				case '\x04':
					return
				case '\r', '\n':
					command := strings.TrimSpace(string(input))
					input = nil
					if command == "exit" {
						return
					}
					value := ""
					if strings.HasPrefix(command, "echo ") {
						value = command[5:]
					} else if command == "pwd" {
						value = "/"
					} else if command == "whoami" {
						value = "演示用户"
					} else if command != "" {
						value = "演示模式未执行真实命令"
					}
					output = "\r\n" + value + "\r\n/# "
				case '\x7f':
					if len(input) > 0 {
						input = input[:len(input)-1]
						output = "\b \b"
					}
				default:
					if char >= ' ' && len(input) < 8192 {
						input = append(input, char)
						output = string(char)
					}
				}
				if output != "" {
					if err := c.json(map[string]string{"type": "output", "data": output}); err != nil {
						return
					}
				}
			}
		}
	}
	// Connection setup is bounded separately; the interactive stream has the session lifetime.
	setupCtx, setupCancel := context.WithTimeout(ctx, 20*time.Second)
	defer setupCancel()
	docker, err := a.consoleDocker(setupCtx)
	if err != nil {
		c.error(err)
		return
	}
	defer docker.close()
	state, err := docker.containerState(setupCtx, id)
	if err != nil {
		c.error(err)
		return
	}
	if !state.Running || state.Paused || state.Restarting {
		c.error(errors.New("容器未就绪，请先启动或恢复容器"))
		return
	}
	execID, err := docker.execCreate(setupCtx, id, options)
	if err != nil {
		c.error(err)
		return
	}
	// execAttach uses attachCtx only for connect; caller owns conn lifetime afterward.
	attachCtx, attachCancel := context.WithTimeout(ctx, 20*time.Second)
	stream, err := docker.execAttach(attachCtx, execID, options.ConsoleSize[0], options.ConsoleSize[1])
	attachCancel()
	if err != nil {
		c.error(err)
		return
	}
	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		buffer := make([]byte, 32768)
		for {
			n, err := stream.Reader.Read(buffer)
			if n > 0 {
				if sendErr := c.send(websocket.BinaryMessage, buffer[:n]); sendErr != nil {
					cancel()
					return
				}
			}
			if err != nil {
				_ = c.json(map[string]string{"type": "exit"})
				cancel()
				return
			}
		}
	}()
	defer func() {
		_ = stream.Conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
		_, _ = stream.Conn.Write([]byte{3, 4})
		_ = stream.Close()
		<-outputDone
	}()
	if err = docker.execResize(setupCtx, execID, uint(first.Rows), uint(first.Cols)); err != nil {
		c.error(err)
		return
	}
	_ = ws.SetReadDeadline(time.Now().Add(60 * time.Second))
	if err = c.json(map[string]string{"type": "ready"}); err != nil {
		return
	}
	for {
		m, err := read()
		if err != nil {
			return
		}
		switch m.Type {
		case "resize":
			if err := consoleSize(m); err != nil {
				c.error(err)
				return
			}
			resizeCtx, resizeCancel := context.WithTimeout(ctx, 15*time.Second)
			err = docker.execResize(resizeCtx, execID, uint(m.Rows), uint(m.Cols))
			resizeCancel()
			if err != nil {
				c.error(err)
				return
			}
		case "input":
			if m.Data == nil || textLen(*m.Data) > 16384 {
				c.error(errors.New("输入过长，请分段粘贴"))
				return
			}
			_ = stream.Conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err = stream.Conn.Write([]byte(*m.Data)); err != nil {
				c.error(err)
				return
			}
		default:
			c.error(errors.New("不支持的终端消息"))
			return
		}
	}
}
