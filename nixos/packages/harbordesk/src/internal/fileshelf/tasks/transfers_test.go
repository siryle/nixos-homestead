package tasks

import (
	"context"
	"errors"
	"testing"
	"time"
)

func waitTask(t *testing.T, m *Manager, id string, status Status) Task {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, task := range m.List() {
			if task.ID == id && task.Status == status {
				return task
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("task %s never became %s", id, status)
	return Task{}
}

func TestPauseRetryAndLimit(t *testing.T) {
	m := NewManager()
	defer m.Close()
	if m.SetLimits(0, 1) || m.SetLimits(2, -1) || !m.SetLimits(1, 0) {
		t.Fatal("limits validation")
	}
	ready, run, passed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	attempts := 0
	task := m.Start(7, "copy", "copy", "from → to", func(ctx context.Context, update func(int64, int64)) error {
		attempts++
		if attempts == 1 {
			close(ready)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-run:
			}
			Items(ctx, 1, 2)
			update(4, 8)
			close(passed)
			return errors.New("temporary read failure")
		}
		Items(ctx, 2, 2)
		update(8, 8)
		return nil
	})
	<-ready
	if _, err := m.Control(task.ID, 8, false, "pause"); err == nil {
		t.Fatal("non-owner paused a task")
	}
	if _, err := m.Control(task.ID, 7, false, "pause"); err != nil {
		t.Fatal(err)
	}
	close(run)
	next := m.Start(7, "index", "index", "", func(context.Context, func(int64, int64)) error { return nil })
	if next.Status != StatusQueued {
		t.Fatal("queue limit bypassed")
	}
	select {
	case <-passed:
		t.Fatal("paused work continued")
	case <-time.After(25 * time.Millisecond):
	}
	if _, err := m.Control(task.ID, 7, false, "resume"); err != nil {
		t.Fatal(err)
	}
	failed := waitTask(t, m, task.ID, StatusError)
	if failed.DoneItems != 1 || !failed.CanRetry {
		t.Fatal(failed)
	}
	retry, err := m.Control(task.ID, 7, false, "retry")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Control(task.ID, 7, false, "retry"); err == nil {
		t.Fatal("duplicate retry accepted")
	}
	if item := waitTask(t, m, retry, StatusDone); item.DoneItems != 2 || item.CanRetry {
		t.Fatal(item)
	}
}

func TestStreamAccounting(t *testing.T) {
	m := NewManager()
	defer m.Close()
	m.BeginUpload("u", 7, "docs/file", 10, 4, []int{0})
	m.UploadChunk("u", 0)
	m.UploadChunk("u", 2)
	if got := m.List()[0].DoneBytes; got != 6 {
		t.Fatalf("duplicate chunk counted: %d", got)
	}
	m.FinishStream("u", context.Canceled)
	if m.List()[0].Status != StatusCanceled {
		t.Fatal("canceled upload marked successful")
	}
	m.BeginUpload("u", 7, "docs/file", 10, 4, []int{0, 2})
	m.UploadChunk("u", 1)
	m.FinishStream("u", nil)
	if tasks := m.List(); len(tasks) != 1 || tasks[0].Status != StatusDone || tasks[0].DoneBytes != 10 {
		t.Fatal(tasks)
	}
}

func TestShortZipTransfer(t *testing.T) {
	m := NewManager()
	defer m.Close()
	id := m.BeginDownload(1, "test.zip", 0, func() {})
	m.DownloadProgress(id, 68)
	m.FinishStream(id, nil)
	if got := m.List()[0]; got.Status != StatusDone || got.DoneBytes != 68 {
		t.Fatal(got)
	}
}
