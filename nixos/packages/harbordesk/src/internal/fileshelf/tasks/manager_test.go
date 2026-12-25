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
