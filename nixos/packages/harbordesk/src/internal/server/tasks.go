package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	fsstore "harbordesk/internal/fileshelf/store"
	fstasks "harbordesk/internal/fileshelf/tasks"
)

func validContainerTaskID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		isLower := r >= 'a' && r <= 'z'
		isUpper := r >= 'A' && r <= 'Z'
		isDigit := r >= '0' && r <= '9'
		if !isLower && !isUpper && !isDigit && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

type workspaceTask struct {
	ID         string  `json:"id"`
	Source     string  `json:"source"`
	Type       string  `json:"type,omitempty"`
	Title      string  `json:"title"`
	Status     string  `json:"status"`
	CreatedAt  string  `json:"createdAt"`
	FinishedAt string  `json:"finishedAt,omitempty"`
	Progress   float64 `json:"progress"`
	DoneBytes  int64   `json:"doneBytes,omitempty"`
	TotalBytes int64   `json:"totalBytes,omitempty"`
	SpeedBps   int64   `json:"speedBps,omitempty"`
	Output     string  `json:"output,omitempty"`
	CanPause   bool    `json:"canPause,omitempty"`
	Paused     bool    `json:"paused,omitempty"`
	CanRetry   bool    `json:"canRetry,omitempty"`
	ItemCount  int     `json:"itemCount,omitempty"`
	DoneItems  int     `json:"doneItems,omitempty"`
	CanCancel  bool    `json:"canCancel"`
}

func taskStatus(status string) string {
	switch status {
	case "done", "success":
		return "success"
	case "failed", "error":
		return "error"
	case "cancelled", "canceled":
		return "canceled"
	}
	return status
}

func taskActive(status string) bool { return status == "queued" || status == "running" }

func (s *Server) workspaceUser(w http.ResponseWriter, r *http.Request) (*fsstore.User, bool) {
	if s.fsServer == nil {
		writeJSON(w, 503, map[string]string{"error": "工作台尚未就绪"})
		return nil, false
	}
	if s.cfg.Demo {
		return &fsstore.User{Role: "admin"}, true
	}
	user, _, err := s.resolveUnifiedUser(r)
	if err != nil || user == nil {
		writeJSON(w, 401, map[string]string{"error": "请先登录 HarborDesk"})
		return nil, false
	}
	return user, true
}

func (s *Server) taskSnapshots(user *fsstore.User, detail bool) []workspaceTask {
	items := []workspaceTask{}
	for _, task := range s.fsServer.Tasks.ListForUser(user.ID, user.Role == "admin") {
		source := "files"
		if strings.HasPrefix(task.Type, "workspace") {
			source = "system"
		}
		if task.Type == "script" {
			source = "scripts"
		}
		if task.Type == "data-backup" || task.Type == "usb-copy" {
			source = "backup"
		}
		status := taskStatus(string(task.Status))
		output := ""
		if detail {
			output = task.Detail
			if task.Error != "" {
				output += "\n" + task.Error
			}
		}
		finished := ""
		if !taskActive(status) {
			finished = task.UpdatedAt.UTC().Format(time.RFC3339Nano)
		}
		items = append(items, workspaceTask{
			FinishedAt: finished, Paused: task.Paused, CanPause: task.CanPause && status == "running", CanRetry: task.CanRetry, ItemCount: task.ItemCount, DoneItems: task.DoneItems,
			ID:         "task:" + task.ID,
			Source:     source,
			Type:       task.Type,
			Title:      task.Title,
			Status:     status,
			CreatedAt:  task.CreatedAt.UTC().Format(time.RFC3339Nano),
			Progress:   task.Progress,
			DoneBytes:  task.DoneBytes,
			TotalBytes: task.TotalBytes,
			SpeedBps:   task.SpeedBps,
			Output:     output,
			CanCancel:  taskActive(status) && task.Type != "upload" && (source == "files" || source == "scripts" || source == "backup"),
		})
	}
	if user.Role == "admin" && s.spApp != nil {
		for _, task := range s.spApp.WorkspaceTasks() {
			status := taskStatus(task.Status)
			progress := 0.0
			if status == "success" {
				progress = 100
			}
			items = append(items, workspaceTask{ID: "container:" + task.ID, Source: "containers", Title: task.Title, Status: status, CreatedAt: task.CreatedAt, FinishedAt: task.FinishedAt, Progress: progress, CanCancel: taskActive(status)})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].CreatedAt == items[j].CreatedAt {
			return items[i].ID < items[j].ID
		}
		return items[i].CreatedAt > items[j].CreatedAt
	})
	return items
}

func (s *Server) workspaceTasks(w http.ResponseWriter, r *http.Request) {
	user, ok := s.workspaceUser(w, r)
	if !ok {
		return
	}
	id, action := r.PathValue("id"), r.PathValue("action")
	if id == "limits" && action == "" && user.Role == "admin" && (r.Method == "POST" || r.Method == "GET") {
		if r.Method == "POST" {
			var v struct {
				Concurrent int   `json:"concurrent"`
				Rate       int64 `json:"rate"`
			}
			if !managementOriginOK(r) || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&v) != nil || !s.fsServer.Tasks.SetLimits(v.Concurrent, v.Rate) {
				writeJSON(w, 400, map[string]string{"error": "并发数或限速无效"})
				return
			}
		}
		n, rate := s.fsServer.Tasks.Limits()
		writeJSON(w, 200, map[string]any{"concurrent": n, "rate": rate >> 20})
		return
	}
	if r.Method == "POST" && strings.HasPrefix(id, "task:") && (action == "pause" || action == "resume" || action == "retry") {
		if !managementOriginOK(r) {
			writeJSON(w, 403, map[string]string{"error": "拒绝跨站请求"})
			return
		}
		next, err := s.fsServer.Tasks.Control(strings.TrimPrefix(id, "task:"), user.ID, user.Role == "admin", action)
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]string{"id": "task:" + next})
		return
	}
	if id == "finished" && r.Method == "DELETE" {
		if user.Role == "admin" && s.spApp != nil {
			if err := s.spApp.ClearFinishedTasks(); err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
		}
		s.fsServer.Tasks.ClearFinished(user.ID, user.Role == "admin")
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if r.Method == "POST" && action == "cancel" {
		if strings.HasPrefix(id, "container:") {
			if user.Role != "admin" {
				writeJSON(w, 403, map[string]string{"error": "需要管理员权限"})
				return
			}
			if s.spApp == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "容器引擎未就绪"})
				return
			}
			taskID := strings.TrimPrefix(id, "container:")
			if !validContainerTaskID(taskID) {
				writeJSON(w, 400, map[string]string{"error": "无效的任务 ID"})
				return
			}
			request := r.Clone(r.Context())
			request.URL.Path = "/api/tasks/" + taskID + "/cancel"
			request.URL.RawPath = ""
			request.Header.Set("X-StackPier-Request", "1")
			s.spApp.ServeHTTP(w, request)
			return
		}
		for _, task := range s.taskSnapshots(user, false) {
			if task.ID == id && task.CanCancel && s.fsServer.Tasks.Cancel(strings.TrimPrefix(id, "task:"), user.ID, user.Role == "admin") {
				writeJSON(w, 200, map[string]bool{"ok": true})
				return
			}
		}
		writeJSON(w, 409, map[string]string{"error": "任务已结束或不支持中止"})
		return
	}
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		writeJSON(w, 405, map[string]string{"error": "不支持此操作"})
		return
	}
	if id == "" {
		writeJSON(w, 200, s.taskSnapshots(user, false))
		return
	}
	stream := id == "stream" || action == "stream"
	selected := func() (any, bool) {
		items := s.taskSnapshots(user, id != "stream")
		if id == "stream" {
			return items, true
		}
		for _, task := range items {
			if task.ID != id {
				continue
			}
			if strings.HasPrefix(id, "container:") {
				if s.spApp == nil {
					return nil, false
				}
				full, err := s.spApp.WorkspaceTask(strings.TrimPrefix(id, "container:"))
				if err != nil {
					return nil, false
				}
				task.Output = full.Output
			}
			return task, true
		}
		return nil, false
	}
	initial, found := selected()
	if !found {
		writeJSON(w, 404, map[string]string{"error": "任务不存在"})
		return
	}
	if !stream {
		writeJSON(w, 200, initial)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, 500, map[string]string{"error": "无法建立任务流"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	var subCh chan []fstasks.Task
	var unsub func()
	if s.fsServer != nil && s.fsServer.Tasks != nil {
		subCh, unsub = s.fsServer.Tasks.Subscribe()
		defer unsub()
	}
	// Event-driven for FileShelf/backup tasks; poll slowly for container tasks & keepalive/auth checks.
	pollInterval := 2 * time.Second
	if strings.HasPrefix(id, "container:") {
		pollInterval = 500 * time.Millisecond
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	last := ""
	lastAuthCheck := time.Now()
	lastPing := time.Now()
	for {
		if !s.cfg.Demo && time.Since(lastAuthCheck) >= 10*time.Second {
			current, err := s.fsServer.Auth.AuthenticateRequest(r)
			if err != nil || current == nil || current.ID != user.ID || current.Role != user.Role {
				return
			}
			lastAuthCheck = time.Now()
		}
		value, found := selected()
		if !found {
			return
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return
		}
		if string(encoded) != last {
			event := "tasks"
			if id != "stream" {
				event = "task"
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, encoded); err != nil {
				return
			}
			flusher.Flush()
			last = string(encoded)
			lastPing = time.Now()
		} else if time.Since(lastPing) >= 15*time.Second {
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
			lastPing = time.Now()
		}
		if task, ok := value.(workspaceTask); ok && !taskActive(task.Status) {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case _, ok := <-subCh:
			if !ok {
				subCh = nil
			}
		case <-ticker.C:
		}
	}
}
