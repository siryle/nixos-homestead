package tasks

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Persistence interface {
	Load() ([]byte, error)
	Save([]byte) error
}

func (m *Manager) UsePersistence(store Persistence) error {
	data, err := store.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var saved []Task
	if err == nil {
		if err := json.Unmarshal(data, &saved); err != nil {
			return err
		}
	}
	m.mu.Lock()
	seen := make(map[string]bool, len(saved))
	for _, task := range saved {
		if task.ID == "" || seen[task.ID] {
			continue
		}
		seen[task.ID] = true
		task.CanPause, task.Paused, task.CanRetry = false, false, false
		if task.Status == StatusRunning || task.Status == StatusQueued {
			task.Status = StatusError
			task.Error = "工作台已重启，请检查操作结果"
		}
		copy := task
		m.tasks[task.ID] = &copy
		m.order = append(m.order, task.ID)
	}
	m.trimLocked()
	m.persistence = store
	m.mu.Unlock()
	return nil
}

// Track records background operations run by engines with their own resource
// locks. They share history/visibility without pretending to support cancel.
func (m *Manager) Track(typ, title, detail string) func(error) {
	now := time.Now()
	task := &Task{ID: uuid.NewString(), UserID: 0, Type: typ, Title: title, Detail: detail, Status: StatusRunning, CreatedAt: now, UpdatedAt: now}
	m.mu.Lock()
	m.tasks[task.ID] = task
	m.order = append([]string{task.ID}, m.order...)
	m.mu.Unlock()
	m.broadcast()
	var once sync.Once
	return func(err error) {
		once.Do(func() {
			m.mu.Lock()
			task.UpdatedAt = time.Now()
			task.Status = StatusDone
			task.Progress = 100
			if err != nil {
				task.Status = StatusError
				task.Error = err.Error()
			}
			m.trimLocked()
			m.mu.Unlock()
			m.broadcast()
		})
	}
}
