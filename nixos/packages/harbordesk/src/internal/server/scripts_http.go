package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

func (s *Server) workspaceScripts(w http.ResponseWriter, r *http.Request) {
	if s.scripts == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "脚本服务未就绪"})
		return
	}
	id := r.PathValue("id")
	action := r.PathValue("action")

	if id == "" {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, s.scripts.list())
		case http.MethodPost:
			var req struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Script      string `json:"script"`
				Schedule    string `json:"schedule"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxScriptBytes*2)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求 JSON 格式错误"})
				return
			}
			view, err := s.scripts.create(req.Name, req.Description, req.Script, req.Schedule)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusCreated, view)
		default:
			w.Header().Set("Allow", "GET, POST")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
		}
		return
	}

	if parsed, err := uuid.Parse(id); err != nil || parsed.String() != id {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "脚本 ID 无效"})
		return
	}

	switch action {
	case "":
		switch r.Method {
		case http.MethodGet:
			s.scripts.mu.Lock()
			item, ok := s.scripts.scripts[id]
			if !ok {
				s.scripts.mu.Unlock()
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "脚本不存在"})
				return
			}
			view := s.scripts.viewLocked(item)
			s.scripts.mu.Unlock()
			writeJSON(w, http.StatusOK, view)
		case http.MethodPut:
			var req struct {
				Name        string  `json:"name"`
				Description string  `json:"description"`
				Script      string  `json:"script"`
				Schedule    *string `json:"schedule"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxScriptBytes*2)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求 JSON 格式错误"})
				return
			}
			scheduleVal := ""
			hasSchedule := false
			if req.Schedule != nil {
				scheduleVal = *req.Schedule
				hasSchedule = true
			}
			view, err := s.scripts.update(id, req.Name, req.Description, req.Script, scheduleVal, hasSchedule)
			if err != nil {
				status := http.StatusBadRequest
				if errors.Is(err, os.ErrNotExist) {
					status = http.StatusNotFound
				} else if strings.Contains(err.Error(), "运行中") {
					status = http.StatusConflict
				}
				writeJSON(w, status, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, view)
		case http.MethodDelete:
			if err := s.scripts.remove(id); err != nil {
				status := http.StatusBadRequest
				if errors.Is(err, os.ErrNotExist) {
					status = http.StatusNotFound
				} else if strings.Contains(err.Error(), "运行中") {
					status = http.StatusConflict
				}
				writeJSON(w, status, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			w.Header().Set("Allow", "GET, PUT, DELETE")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
		}
	case "run":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
			return
		}
		user, ok := s.workspaceUser(w, r)
		if !ok {
			return
		}
		if s.scripts.runRL != nil && !s.scripts.runRL.allow(fmt.Sprintf("%d:%s", user.ID, requestClientIP(r))) {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "脚本触发过于频繁，请稍后重试"})
			return
		}
		taskID, err := s.startUserScript(id, user.ID)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, os.ErrNotExist) {
				status = http.StatusNotFound
			} else if strings.Contains(err.Error(), "正在运行") {
				status = http.StatusConflict
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "taskId": taskID})
	case "stop":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
			return
		}
		if err := s.scripts.stop(id); err != nil {
			status := http.StatusConflict
			if errors.Is(err, os.ErrNotExist) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "schedule":
		if r.Method != http.MethodPut {
			w.Header().Set("Allow", "PUT")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
			return
		}
		var req struct {
			Schedule string `json:"schedule"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求 JSON 格式错误"})
			return
		}
		view, err := s.scripts.setSchedule(id, req.Schedule)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, os.ErrNotExist) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, view)
	case "run-stream":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
			return
		}
		s.handleScriptRunStream(w, r, id)
	case "log":
		s.handleScriptLog(w, r, id)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "接口不存在"})
	}
}

func sanitizeDownloadName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	res := strings.TrimSpace(b.String())
	if res == "" {
		return "script"
	}
	return res
}

func (s *Server) handleScriptLog(w http.ResponseWriter, r *http.Request, id string) {
	s.scripts.mu.Lock()
	item, ok := s.scripts.scripts[id]
	if !ok {
		s.scripts.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "脚本不存在"})
		return
	}
	scriptName := item.Name
	_, running := s.scripts.active[id]
	logPath := s.scripts.logPath(id)
	s.scripts.mu.Unlock()

	if r.Method == http.MethodDelete {
		if running {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "脚本运行中，无法清空日志"})
			return
		}
		if err := os.Remove(logPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}

	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "不支持的操作"})
		return
	}

	if r.URL.Query().Get("download") == "1" {
		file, err := os.Open(logPath)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "暂无日志可下载"})
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "日志文件无效"})
			return
		}
		dlName := sanitizeDownloadName(scriptName) + ".log"
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="script.log"; filename*=UTF-8''%s`, url.PathEscape(dlName)))
		http.ServeContent(w, r, info.Name(), info.ModTime(), file)
		return
	}

	info, err := os.Stat(logPath)
	if errors.Is(err, os.ErrNotExist) {
		writeJSON(w, http.StatusOK, map[string]any{
			"content":   "",
			"size":      0,
			"truncated": false,
			"running":   running,
		})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	f, err := os.Open(logPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer f.Close()

	truncated := false
	size := info.Size()
	if size > maxLogTailBytes {
		truncated = true
		if _, err := f.Seek(size-maxLogTailBytes, io.SeekStart); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLogTailBytes))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"content":   string(data),
		"size":      size,
		"truncated": truncated,
		"running":   running,
		"updatedAt": info.ModTime().UTC().Format(time.RFC3339),
	})
}

type sseLogWriter struct {
	mu      sync.Mutex
	file    *limitedLogWriter
	w       http.ResponseWriter
	flusher http.Flusher
	closed  bool
}

func (sw *sseLogWriter) Write(p []byte) (int, error) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if sw.file != nil {
		_, _ = sw.file.Write(p)
	}
	if !sw.closed && sw.w != nil && sw.flusher != nil {
		if payload, err := json.Marshal(map[string]string{"chunk": string(p)}); err == nil {
			if _, err := fmt.Fprintf(sw.w, "event: output\ndata: %s\n\n", payload); err != nil {
				sw.closed = true
			} else {
				sw.flusher.Flush()
			}
		}
	}
	return len(p), nil
}

func (sw *sseLogWriter) sendEvent(event string, data any) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if sw.closed || sw.w == nil || sw.flusher == nil {
		return
	}
	if payload, err := json.Marshal(data); err == nil {
		if _, err := fmt.Fprintf(sw.w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
			sw.closed = true
		} else {
			sw.flusher.Flush()
		}
	}
}

func (s *Server) handleScriptRunStream(w http.ResponseWriter, r *http.Request, id string) {
	user, ok := s.workspaceUser(w, r)
	if !ok {
		return
	}
	if s.scripts.runRL != nil && !s.scripts.runRL.allow(fmt.Sprintf("%d:%s", user.ID, requestClientIP(r))) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "脚本触发过于频繁，请稍后重试"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "当前连接不支持实时流式输出"})
		return
	}

	m := s.scripts
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "服务正在关闭"})
		return
	}
	item, ok := m.scripts[id]
	if !ok {
		m.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "脚本不存在"})
		return
	}
	if _, running := m.active[id]; running {
		m.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "脚本正在运行中"})
		return
	}
	scriptContent := item.Script
	scriptName := item.Name
	scriptFile := m.scriptPath(id)
	logFile := m.logPath(id)
	if err := os.MkdirAll(m.scriptDir(), 0o700); err != nil {
		m.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := os.MkdirAll(m.logDir(), 0o700); err != nil {
		m.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := os.WriteFile(scriptFile, []byte(scriptContent), 0o700); err != nil {
		m.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	lf, openErr := os.OpenFile(logFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if openErr != nil {
		m.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": openErr.Error()})
		return
	}

	timeout := m.timeout
	if timeout <= 0 {
		timeout = defaultScriptTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	// Periodically re-verify session validity during long-running foreground scripts.
	recheckDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-recheckDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.cfg.Demo && !s.validUnifiedAdmin(r) {
					cancel()
					return
				}
			}
		}
	}()
	done := make(chan struct{})
	started := time.Now()
	item.LastRun = started.UTC().Format(time.RFC3339)
	item.LastStatus = "running"
	item.LastExitCode = nil
	item.LastDurationMs = 0
	m.active[id] = &activeScriptRun{cancel: cancel, done: done}
	m.wg.Add(1)
	if err := m.saveScriptLocked(item); err != nil {
		log.Printf("[scripts] saveScriptLocked failed starting foreground script %s: %v", id, err)
	}
	m.mu.Unlock()

	defer m.wg.Done()
	defer close(done)
	defer close(recheckDone)
	defer cancel()
	defer lf.Close()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	writer := &sseLogWriter{file: newLimitedLogWriter(lf, maxScriptLogBytes), w: w, flusher: flusher}
	writer.sendEvent("start", map[string]any{
		"scriptId":  id,
		"startedAt": started.UTC().Format(time.RFC3339),
	})
	_, _ = fmt.Fprintf(writer, "===== [%s] 前台运行：%s =====\n", started.Format("2006-01-02 15:04:05"), scriptName)

	var runErr error
	var exitCode *int

	if m.demo {
		steps := []string{
			"[演示模式] 正在初始化前台运行环境…",
			"[演示模式] 检查脚本参数与模拟执行步骤 1/3…",
			"[演示模式] 正在执行模拟任务 2/3…",
			"[演示模式] 正在收尾并输出摘要 3/3…",
		}
		for _, line := range steps {
			_, _ = fmt.Fprintln(writer, line)
			timer := time.NewTimer(600 * time.Millisecond)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				runErr = ctx.Err()
			}
			if runErr != nil {
				break
			}
		}
		if runErr == nil {
			_, _ = fmt.Fprintf(writer, "[演示模式] 脚本「%s」模拟执行完成。\n", scriptName)
			zero := 0
			exitCode = &zero
		}
	} else {
		bin, preArgs, err := m.resolveShell(scriptContent)
		if err != nil {
			runErr = err
			_, _ = fmt.Fprintf(writer, "[ERROR] %v\n", err)
		} else {
			args := append(preArgs, scriptFile)
			cmd := exec.CommandContext(ctx, bin, args...)
			cmd.Stdout = writer
			cmd.Stderr = writer
			cmd.Dir = m.scriptDir()
			cmd.Env = currentSanitizedEnv()
			configureScriptProcess(cmd)
			runErr = cmd.Run()
			if cmd.ProcessState != nil {
				code := cmd.ProcessState.ExitCode()
				exitCode = &code
			}
		}
	}

	dur := time.Since(started)
	status := "success"
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		status = "error"
		_, _ = fmt.Fprintf(writer, "\n===== [%s] 执行超时（超过 %s，耗时 %s） =====\n", time.Now().Format("2006-01-02 15:04:05"), timeout, dur.Round(time.Millisecond))
	} else if ctx.Err() != nil {
		status = "canceled"
		_, _ = fmt.Fprintf(writer, "\n===== [%s] 已中断（耗时 %s） =====\n", time.Now().Format("2006-01-02 15:04:05"), dur.Round(time.Millisecond))
	} else if runErr != nil {
		status = "error"
		codeStr := "未知"
		if exitCode != nil {
			codeStr = fmt.Sprintf("%d", *exitCode)
		}
		_, _ = fmt.Fprintf(writer, "\n===== [%s] 执行失败，退出码 %s（耗时 %s） =====\n", time.Now().Format("2006-01-02 15:04:05"), codeStr, dur.Round(time.Millisecond))
	} else {
		_, _ = fmt.Fprintf(writer, "\n===== [%s] 执行成功，退出码 0（耗时 %s） =====\n", time.Now().Format("2006-01-02 15:04:05"), dur.Round(time.Millisecond))
	}
	m.finishRun(id, status, exitCode, dur)
	s.recordScriptRunLog(scriptName, "立即运行", status, exitCode, dur)

	donePayload := map[string]any{
		"status":     status,
		"durationMs": dur.Milliseconds(),
	}
	if exitCode != nil {
		donePayload["exitCode"] = *exitCode
	}
	writer.sendEvent("done", donePayload)
}
