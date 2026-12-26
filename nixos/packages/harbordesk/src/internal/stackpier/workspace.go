package stackpier

import "slices"

func (a *App) WithWorkspaceSnapshot(fn func() error) error {
	a.configMu.RLock()
	defer a.configMu.RUnlock()
	return fn()
}

func (a *App) WorkspaceTasks() []TaskSummary {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.taskSummariesLocked()
}

func (a *App) WorkspaceTask(id string) (Task, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, task := range a.db.Tasks {
		if task.ID == id {
			a.ensureTaskOutputLocked(task)
			return *task, nil
		}
	}
	return Task{}, fail("任务不存在", 404)
}

func (a *App) ClearWorkspaceEvents() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	previous := a.db.Events
	a.db.Events = nil
	if err := a.saveLocked(); err != nil {
		a.db.Events = previous
		return err
	}
	return nil
}

func (a *App) ClearFinishedTasks() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	previous := a.db.Tasks
	var removed []string
	a.db.Tasks = slices.DeleteFunc(slices.Clone(previous), func(task *Task) bool {
		if task.Status == "running" || task.Status == "queued" {
			return false
		}
		removed = append(removed, task.ID)
		return true
	})
	if err := a.saveLocked(); err != nil {
		a.db.Tasks = previous
		return err
	}
	for _, id := range removed {
		a.removeTaskLog(id)
	}
	a.taskListSeq++
	for ch := range a.taskListSubs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return nil
}
