package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"sync"
	"time"

	"harbordesk/internal/cron"
)

func (s *Server) startUserScript(id string, userID int64) (string, error) {
	m := s.scripts
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return "", errors.New("服务正在关闭")
	}
	item, ok := m.scripts[id]
	if !ok {
		m.mu.Unlock()
		return "", os.ErrNotExist
	}
	if _, running := m.active[id]; running {
		m.mu.Unlock()
		return "", errors.New("脚本正在运行中")
	}
	scriptContent := item.Script
	scriptName := item.Name
	scriptFile := m.scriptPath(id)
	logFile := m.logPath(id)
	if err := os.MkdirAll(m.scriptDir(), 0o700); err != nil {
		m.mu.Unlock()
		return "", err
	}
	if err := os.MkdirAll(m.logDir(), 0o700); err != nil {
		m.mu.Unlock()
		return "", err
	}
	if err := os.WriteFile(scriptFile, []byte(scriptContent), 0o700); err != nil {
		m.mu.Unlock()
		return "", err
	}
	timeout := m.timeout
	if timeout <= 0 {
		timeout = defaultScriptTimeout
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	run := &activeScriptRun{cancel: cancel, done: done}
	m.active[id] = run
	m.wg.Add(1)
	m.mu.Unlock()

	var finalizeOnce sync.Once
	markQueuedCanceled := func() {
		finalizeOnce.Do(func() {
			defer m.wg.Done()
			defer close(done)
			defer cancel()
			m.finishRun(id, "canceled", nil, 0)
			s.recordScriptRunLog(scriptName, "后台运行", "canceled", nil, 0)
		})
	}

	executeScript := func(parentCtx context.Context) error {
		var runErr error
		var exitCode *int
		var status string
		finalizeOnce.Do(func() {
			defer m.wg.Done()
			defer close(done)
			defer cancel()

			ctx, tcancel := context.WithTimeout(parentCtx, timeout)
			defer tcancel()

			started := time.Now()
			m.mu.Lock()
			if cur, exists := m.scripts[id]; exists {
				cur.LastRun = started.UTC().Format(time.RFC3339)
				cur.LastStatus = "running"
				cur.LastExitCode = nil
				cur.LastDurationMs = 0
				if err := m.saveScriptLocked(cur); err != nil {
					log.Printf("[scripts] saveScriptLocked failed starting script %s: %v", id, err)
				}
			}
			m.mu.Unlock()

			lf, openErr := os.OpenFile(logFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			if openErr != nil {
				status = "error"
				runErr = openErr
				m.finishRun(id, status, nil, time.Since(started))
				return
			}
			defer lf.Close()
			outWriter := newLimitedLogWriter(lf, maxScriptLogBytes)

			_, _ = fmt.Fprintf(outWriter, "===== [%s] 开始执行：%s =====\n", started.Format("2006-01-02 15:04:05"), scriptName)

			if m.demo {
				_, _ = fmt.Fprintln(outWriter, "[演示模式] 正在模拟后台执行脚本…")
				timer := time.NewTimer(900 * time.Millisecond)
				select {
				case <-timer.C:
					_, _ = fmt.Fprintf(outWriter, "[演示模式] 已完成脚本 %s 的模拟运行。\n", scriptName)
					zero := 0
					exitCode = &zero
				case <-ctx.Done():
					timer.Stop()
					runErr = ctx.Err()
				}
			} else {
				bin, preArgs, err := m.resolveShell(scriptContent)
				if err != nil {
					runErr = err
					_, _ = fmt.Fprintf(outWriter, "[ERROR] %v\n", err)
				} else {
					args := append(preArgs, scriptFile)
					cmd := exec.CommandContext(ctx, bin, args...)
					cmd.Stdout = outWriter
					cmd.Stderr = outWriter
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
			status = "success"
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				status = "error"
				_, _ = fmt.Fprintf(outWriter, "\n===== [%s] 执行超时（超过 %s，耗时 %s） =====\n", time.Now().Format("2006-01-02 15:04:05"), timeout, dur.Round(time.Millisecond))
			} else if errors.Is(ctx.Err(), context.Canceled) {
				status = "canceled"
				_, _ = fmt.Fprintf(outWriter, "\n===== [%s] 已中止（耗时 %s） =====\n", time.Now().Format("2006-01-02 15:04:05"), dur.Round(time.Millisecond))
			} else if runErr != nil {
				status = "error"
				codeStr := "未知"
				if exitCode != nil {
					codeStr = fmt.Sprintf("%d", *exitCode)
				}
				_, _ = fmt.Fprintf(outWriter, "\n===== [%s] 执行失败，退出码 %s（耗时 %s） =====\n", time.Now().Format("2006-01-02 15:04:05"), codeStr, dur.Round(time.Millisecond))
			} else {
				_, _ = fmt.Fprintf(outWriter, "\n===== [%s] 执行成功，退出码 0（耗时 %s） =====\n", time.Now().Format("2006-01-02 15:04:05"), dur.Round(time.Millisecond))
			}
			m.finishRun(id, status, exitCode, dur)
			s.recordScriptRunLog(scriptName, "后台运行", status, exitCode, dur)
		})
		if status == "canceled" {
			return context.Canceled
		}
		if status != "success" {
			if runErr != nil {
				return errors.New("脚本执行失败，请前往用户脚本查看日志")
			}
			return errors.New("脚本执行失败，请前往用户脚本查看日志")
		}
		return nil
	}

	if s.fsServer != nil && s.fsServer.Tasks != nil {
		// Only spawn the subprocess once the task scheduler actually starts the task,
		// so canceling while queued never executes the script.
		t := s.fsServer.Tasks.StartWithDrop(userID, "script", "运行脚本 · "+scriptName, "后台执行用户脚本", markQueuedCanceled, func(tctx context.Context, _ func(int64, int64)) error {
			execCtx, execCancel := context.WithCancel(baseCtx)
			stopBridge := context.AfterFunc(tctx, execCancel)
			defer stopBridge()
			defer execCancel()
			if baseCtx.Err() != nil || tctx.Err() != nil {
				markQueuedCanceled()
				return context.Canceled
			}
			return executeScript(execCtx)
		})
		taskID := "task:" + t.ID
		m.mu.Lock()
		run.taskID = taskID
		if cur, exists := m.scripts[id]; exists {
			cur.LastTaskID = taskID
			if err := m.saveScriptLocked(cur); err != nil {
				log.Printf("[scripts] saveScriptLocked failed storing taskID for script %s: %v", id, err)
			}
		}
		m.mu.Unlock()
		return taskID, nil
	}

	go func() {
		_ = executeScript(baseCtx)
	}()
	return "", nil
}

func (m *scriptManager) finishRun(id, status string, exitCode *int, dur time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.active, id)
	if item, ok := m.scripts[id]; ok {
		item.LastStatus = status
		item.LastExitCode = exitCode
		item.LastDurationMs = dur.Milliseconds()
		if err := m.saveScriptLocked(item); err != nil {
			log.Printf("[scripts] saveScriptLocked failed finishing script %s: %v", id, err)
		}
	}
}

func (s *Server) runScriptScheduler(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.runDueScripts(now)
		}
	}
}

func (s *Server) runDueScripts(now time.Time) {
	m := s.scripts
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	var due []string
	for id, item := range m.scripts {
		if item.Schedule == "" || item.Schedule == "off" {
			continue
		}
		if _, running := m.active[id]; running {
			continue
		}
		if cron.Due(item.Schedule, item.LastScheduledAt, now) {
			item.LastScheduledAt = now.UTC().Format(time.RFC3339)
			due = append(due, id)
		}
	}
	for _, id := range due {
		if err := m.saveScriptLocked(m.scripts[id]); err != nil {
			log.Printf("[scripts] saveScriptLocked failed recording scheduled run for %s: %v", id, err)
		}
	}
	m.mu.Unlock()

	for _, id := range due {
		_, _ = s.startUserScript(id, 0)
	}
}

func (s *Server) recordScriptRunLog(name, mode, status string, exitCode *int, dur time.Duration) {
	if s.logs == nil {
		return
	}
	lvl := "INFO"
	text := status
	switch status {
	case "success":
		lvl, text = "SUCCESS", "执行成功"
	case "error":
		lvl, text = "ERROR", "执行失败"
	case "canceled":
		lvl, text = "WARN", "已中断"
	}
	detail := fmt.Sprintf("%s · 耗时 %s", mode, dur.Round(time.Millisecond))
	if exitCode != nil {
		detail += fmt.Sprintf(" · 退出码 %d", *exitCode)
	}
	s.logs.recordLog("scripts", lvl, "script", fmt.Sprintf("用户脚本「%s」%s", name, text), detail)
}
