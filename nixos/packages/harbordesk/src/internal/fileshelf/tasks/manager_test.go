package tasks

import (
	"context"
	"testing"
	"time"
)

func TestManagerStartCancelAndClear(t *testing.T) {
	m := NewManager()
	defer m.Close()

	ch, unsub := m.Subscribe()
	defer unsub()

	doneTask := m.Start(1, "copy", "copy file", "a -> b", func(_ context.Context, update func(done, total int64)) error {
		update(10, 10)
		return nil
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var finished bool
		for _, item := range m.ListForUser(1, false) {
			if item.ID == doneTask.ID && item.Status == StatusDone {
				finished = true
			}
		}
		if finished {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Other non-admin users must not see user 1's tasks.
	if len(m.ListForUser(2, false)) != 0 {
		t.Fatal("user 2 should not see user 1 tasks")
	}
	if len(m.ListForUser(2, true)) != 1 {
		t.Fatal("admin should see all tasks")
	}

	// Subscriber should have received at least one broadcast.
	select {
	case <-ch:
	default:
		t.Fatal("expected broadcast event on subscriber channel")
	}

	// Cancel a running task.
	started := make(chan struct{})
	running := m.Start(1, "index", "reindex", "all", func(ctx context.Context, _ func(done, total int64)) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	<-started
	if !m.Cancel(running.ID, 1, false) {
		t.Fatal("expected Cancel to succeed for owner")
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var canceled bool
		for _, item := range m.ListForUser(1, false) {
			if item.ID == running.ID && item.Status == StatusCanceled {
				canceled = true
			}
		}
		if canceled {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	m.ClearFinished(1, false)
	if len(m.ListForUser(1, false)) != 0 {
		t.Fatalf("expected finished tasks cleared, got %+v", m.ListForUser(1, false))
	}
}

func TestManagerQueuedCancelAndCloseInvokeOnDrop(t *testing.T) {
	m := NewManager()
	release := make(chan struct{})
	started := make(chan struct{}, maxRunning)
	for range maxRunning {
		m.Start(1, "copy", "blocker", "", func(ctx context.Context, _ func(int64, int64)) error {
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil
		})
	}
	for range maxRunning {
		<-started
	}

	// 5th task is queued and canceled before ever running.
	dropped5 := make(chan struct{}, 1)
	ran5 := false
	t5 := m.StartWithDrop(1, "data-backup", "queued-cancel", "", func() {
		dropped5 <- struct{}{}
	}, func(_ context.Context, _ func(int64, int64)) error {
		ran5 = true
		return nil
	})
	if t5.Status != StatusQueued {
		t.Fatalf("expected 5th task queued, got %s", t5.Status)
	}
	if !m.Cancel(t5.ID, 1, false) {
		t.Fatal("expected Cancel of queued task to return true")
	}
	select {
	case <-dropped5:
	case <-time.After(time.Second):
		t.Fatal("expected onDrop to fire immediately on queued Cancel")
	}
	if ran5 {
		t.Fatal("canceled queued task must not run")
	}

	// 6th task is queued when Close() is called.
	dropped6 := make(chan struct{}, 1)
	m.StartWithDrop(1, "data-backup", "queued-close", "", func() {
		dropped6 <- struct{}{}
	}, func(_ context.Context, _ func(int64, int64)) error {
		return nil
	})
	close(release)
	m.Close()
	select {
	case <-dropped6:
	default:
		t.Fatal("expected onDrop to fire on queued task during Close")
	}

	// Submitting after Close must also fire onDrop.
	dropped7 := make(chan struct{}, 1)
	t7 := m.StartWithDrop(1, "data-backup", "after-close", "", func() {
		dropped7 <- struct{}{}
	}, func(_ context.Context, _ func(int64, int64)) error {
		return nil
	})
	if t7.Status != StatusError {
		t.Fatalf("expected StatusError after Close, got %s", t7.Status)
	}
	select {
	case <-dropped7:
	default:
		t.Fatal("expected onDrop to fire when submitting after Close")
	}
}
