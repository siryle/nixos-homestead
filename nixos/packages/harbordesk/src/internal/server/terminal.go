package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"

	"harbordesk/internal/httpx"
)

type localTermMessage struct {
	Type  string `json:"type"`
	Shell string `json:"shell,omitempty"`
	Cols  int    `json:"cols,omitempty"`
	Rows  int    `json:"rows,omitempty"`
	Data  string `json:"data,omitempty"`
}

const (
	localTermMaxMessageBytes = 64 * 1024
	localTermMaxSessions     = 8
	localTermPongWait        = 60 * time.Second
	localTermPingPeriod      = 25 * time.Second
)

func terminalOriginOK(r *http.Request) bool {
	return httpx.SameOriginOK(r.Header.Get("Origin"), r.Host)
}

func deleteLastUTF8Rune(s string) string {
	if s == "" {
		return ""
	}
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}

func (s *Server) handleLocalTerminalWS(w http.ResponseWriter, r *http.Request) {
	s.terminalsMu.Lock()
	if len(s.terminals) >= localTermMaxSessions {
		s.terminalsMu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "并发终端会话数已达上限"})
		return
	}
	s.terminalsMu.Unlock()

	upgrader := websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin:     terminalOriginOK,
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(localTermMaxMessageBytes)

	s.terminalsMu.Lock()
	if len(s.terminals) >= localTermMaxSessions {
		s.terminalsMu.Unlock()
		_ = conn.WriteJSON(map[string]string{"type": "error", "message": "并发终端会话数已达上限"})
		return
	}
	if s.terminals == nil {
		s.terminals = make(map[*websocket.Conn]struct{})
	}
	s.terminals[conn] = struct{}{}
	s.terminalsMu.Unlock()
	defer func() {
		s.terminalsMu.Lock()
		delete(s.terminals, conn)
		s.terminalsMu.Unlock()
	}()

	var writeMu sync.Mutex
	sendJSON := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteMessage(websocket.TextMessage, b)
	}
	sendBin := func(p []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteMessage(websocket.BinaryMessage, p)
	}
	sendPing := func() error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteMessage(websocket.PingMessage, nil)
	}

	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, firstRaw, err := conn.ReadMessage()
	if err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(localTermPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(localTermPongWait))
	})

	pingStop := make(chan struct{})
	defer close(pingStop)
	go func() {
		ticker := time.NewTicker(localTermPingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if !s.cfg.Demo && !s.validUnifiedAdmin(r) {
					_ = sendJSON(map[string]string{"type": "error", "message": "登录会话已失效，终端连接已断开"})
					_ = conn.Close()
					return
				}
				if err := sendPing(); err != nil {
					_ = conn.Close()
					return
				}
			case <-pingStop:
				return
			}
		}
	}()

	var initMsg localTermMessage
	if err := json.Unmarshal(firstRaw, &initMsg); err != nil || initMsg.Type != "connect" {
		_ = sendJSON(map[string]string{"type": "error", "message": "终端握手消息无效"})
		return
	}

	cols := initMsg.Cols
	rows := initMsg.Rows
	if cols < 2 || cols > 500 {
		cols = 80
	}
	if rows < 1 || rows > 300 {
		rows = 24
	}

	if s.cfg.Demo {
		_ = sendJSON(map[string]string{"type": "ready", "shell": "demo-shell"})
		_ = sendBin([]byte("HarborDesk 演示终端（不执行真实宿主机命令）\r\n输入 help 查看演示命令，输入 exit 结束。\r\nharbordesk-demo$ "))
		s.serveDemoTerminal(conn, sendBin, sendJSON)
		return
	}

	workDir := os.Getenv("HOME")
	if workDir == "" {
		workDir = s.cfg.DataDir
	}
	if workDir == "" {
		workDir = "/"
	}

	pty, shellPath, err := openLocalPTY(initMsg.Shell, workDir, cols, rows)
	if err != nil {
		_ = sendJSON(map[string]string{"type": "error", "message": err.Error()})
		return
	}
	defer pty.Close()

	clientIP := requestClientIP(r)
	if s.logs != nil {
		s.logs.recordLog("system", "INFO", "terminal", "管理员打开本地终端", fmt.Sprintf("shell=%s · 来源 %s", shellPath, clientIP))
	}
	defer func() {
		if s.logs != nil {
			s.logs.recordLog("system", "INFO", "terminal", "本地终端会话结束", fmt.Sprintf("shell=%s · 来源 %s", shellPath, clientIP))
		}
	}()

	if err := sendJSON(map[string]string{"type": "ready", "shell": shellPath}); err != nil {
		return
	}

	done := make(chan struct{})
	stopCh := make(chan struct{})
	go func() {
		select {
		case <-r.Context().Done():
			_ = conn.Close()
			pty.Close()
		case <-stopCh:
		}
	}()
	defer close(stopCh)
	go func() {
		defer close(done)
		buf := make([]byte, 8192)
		for {
			n, readErr := pty.Read(buf)
			if n > 0 {
				if err := sendBin(buf[:n]); err != nil {
					return
				}
			}
			if readErr != nil {
				_ = sendJSON(map[string]string{"type": "exit"})
				_ = conn.Close()
				return
			}
		}
	}()

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var msg localTermMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "input":
			if msg.Data != "" {
				if _, err := pty.Write([]byte(msg.Data)); err != nil {
					return
				}
			}
		case "resize":
			_ = pty.Resize(msg.Cols, msg.Rows)
		}
	}
	pty.Close()
	<-done
}

func (s *Server) serveDemoTerminal(conn *websocket.Conn, sendBin func([]byte) error, sendJSON func(any) error) {
	var line strings.Builder
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg localTermMessage
		if err := json.Unmarshal(raw, &msg); err != nil || msg.Type != "input" {
			continue
		}
		for _, r := range msg.Data {
			switch r {
			case '\r', '\n':
				cmd := strings.TrimSpace(line.String())
				line.Reset()
				_ = sendBin([]byte("\r\n"))
				switch cmd {
				case "":
				case "help":
					_ = sendBin([]byte("可用演示命令：help, ls, uname -a, pwd, clear, exit\r\n"))
				case "ls":
					_ = sendBin([]byte("appdata  backups  data  media  stacks\r\n"))
				case "pwd":
					_ = sendBin([]byte("/var/lib/harbordesk\r\n"))
				case "uname -a":
					_ = sendBin([]byte("Linux harbordesk-demo 6.12 x86_64 GNU/Linux (simulated)\r\n"))
				case "clear":
					_ = sendBin([]byte("\x1b[2J\x1b[H"))
				case "exit":
					_ = sendJSON(map[string]string{"type": "exit"})
					return
				default:
					_ = sendBin([]byte(fmt.Sprintf("demo: %s: 演示模式不执行真实命令\r\n", cmd)))
				}
				_ = sendBin([]byte("harbordesk-demo$ "))
			case 127, 8:
				if line.Len() > 0 {
					cur := deleteLastUTF8Rune(line.String())
					line.Reset()
					line.WriteString(cur)
					_ = sendBin([]byte("\b \b"))
				}
			default:
				if r >= 32 {
					line.WriteRune(r)
					_ = sendBin([]byte(string(r)))
				}
			}
		}
	}
}
