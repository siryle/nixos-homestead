package tasks

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Status string

const (
	StatusQueued   Status = "queued"
	StatusRunning  Status = "running"
	StatusDone     Status = "done"
	StatusError    Status = "error"
	StatusCanceled Status = "canceled"
)

type Task struct {
	ID         string    `json:"id"`
	UserID     int64     `json:"userId"`
	Type       string    `json:"type"` // copy | move | extract | index
	Title      string    `json:"title"`
	Detail     string    `json:"detail"`
	Status     Status    `json:"status"`
	Progress   float64   `json:"progress"` // 0..100
	DoneBytes  int64     `json:"doneBytes"`
	TotalBytes int64     `json:"totalBytes"`
	SpeedBps   int64     `json:"speedBps"`
	Error      string    `json:"error,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`

	Paused     bool `json:"paused,omitempty"`
	CanRetry   bool `json:"canRetry,omitempty"`
	CanPause   bool `json:"canPause,omitempty"`
	ItemCount  int  `json:"itemCount,omitempty"`
	DoneItems  int  `json:"doneItems,omitempty"`
	gate       chan struct{}
	retry      func(context.Context, func(int64, int64)) error
	stream     *uploadProgress
	mountPaths []string
	cancel     context.CancelFunc
	onDrop     func()
}

const maxRunning = 4
const historyLimit = 40

type job struct {
	id  string
	run func()
}

type Manager struct {
	running     int
	concurrency int
	rate        int64
	queue       []job
	mu          sync.RWMutex
	tasks       map[string]*Task
	order       []string
	subs        map[chan []Task]struct{}
	lastHit     map[string]time.Time
	lastPersist time.Time
	persistence Persistence
	persistMu   sync.Mutex
	closed      bool
	wg          sync.WaitGroup
}

func NewManager() *Manager {
	return &Manager{
		concurrency: maxRunning,
		tasks:       make(map[string]*Task),
		subs:        make(map[chan []Task]struct{}),
		lastHit:     make(map[string]time.Time),
	}
}

func (m *Manager) Start(userID int64, typ, title, detail string, fn func(ctx context.Context, update func(done, total int64)) error) *Task {
	return m.StartOnMountsWithDrop(userID, typ, title, detail, nil, nil, fn)
}

// StartWithDrop behaves like Start and calls onDrop if the task is canceled
// while queued or dropped during Close (or submitted after Close) before fn runs.
func (m *Manager) StartWithDrop(userID int64, typ, title, detail string, onDrop func(), fn func(ctx context.Context, update func(done, total int64)) error) *Task {
	return m.StartOnMountsWithDrop(userID, typ, title, detail, nil, onDrop, fn)
}

// UsesMount includes queued work and gaps between files, when the kernel
// may see no open descriptor even though a transfer is not finished.
func (m *Manager) UsesMount(path string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, task := range m.tasks {
		if (task.Status == StatusRunning || task.Status == StatusQueued) && slices.Contains(task.mountPaths, path) {
			return true
		}
	}
	return false
}

func (m *Manager) StartOnMounts(userID int64, typ, title, detail string, paths []string, fn func(ctx context.Context, update func(done, total int64)) error) *Task {
	return m.StartOnMountsWithDrop(userID, typ, title, detail, paths, nil, fn)
}

func (m *Manager) StartOnMountsWithDrop(userID int64, typ, title, detail string, paths []string, onDrop func(), fn func(ctx context.Context, update func(done, total int64)) error) *Task {
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now()
	t := &Task{
		ID:         uuid.NewString(),
		UserID:     userID,
		Type:       typ,
		Title:      title,
		Detail:     detail,
		Status:     StatusQueued,
		CreatedAt:  now,
		UpdatedAt:  now,
		mountPaths: paths,
		cancel:     cancel,
		onDrop:     onDrop,
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		if onDrop != nil {
			onDrop()
		}
		t.Status = StatusError
		t.Error = "工作台正在关闭"
		t.onDrop = nil
		return t
	}
	if (typ == "copy" || typ == "move" || typ == "extract") && onDrop == nil {
		t.retry = fn
		t.CanPause = true
	}
	m.tasks[t.ID] = t
	m.order = append([]string{t.ID}, m.order...)
	m.queue = append(m.queue, job{t.ID, func() {
		defer m.wg.Done()
		defer cancel()
		started := time.Now()
		ctx = context.WithValue(ctx, progressKey{}, &itemProgress{m, t.ID})
		var last int64
		mark := started
		err := fn(ctx, func(done, total int64) {
			if t.CanPause {
				m.mu.RLock()
				gate, rate := t.gate, m.rate
				m.mu.RUnlock()
				if gate != nil {
					select {
					case <-gate:
						mark = time.Now()
					case <-ctx.Done():
						return
					}
				}
				if rate > 0 && done > last && done < total {
					delay := time.Duration(float64(done-last)/float64(rate)*float64(time.Second)) - time.Since(mark)
					if delay > 0 {
						select {
						case <-time.After(delay):
						case <-ctx.Done():
							return
						}
					}
				}
				mark, last = time.Now(), done
			}
			m.mu.Lock()
			if cur, ok := m.tasks[t.ID]; ok {
				now := time.Now()
				if now.Sub(m.lastHit[t.ID]) < 150*time.Millisecond && done < total {
					m.mu.Unlock()
					return
				}
				m.lastHit[t.ID] = now
				cur.DoneBytes = done
				cur.TotalBytes = total
				if total > 0 {
					cur.Progress = float64(done) / float64(total) * 100
					if cur.Progress > 100 {
						cur.Progress = 100
					}
				}
				elapsed := now.Sub(started).Seconds()
				if elapsed > 0.1 {
					cur.SpeedBps = int64(float64(done) / elapsed)
				}
				cur.UpdatedAt = now
			}
			m.mu.Unlock()
			m.broadcastThrottled()
		})

		m.mu.Lock()
		if cur, ok := m.tasks[t.ID]; ok {
			cur.UpdatedAt = time.Now()
			if err != nil {
				if ctx.Err() == context.Canceled {
					cur.Status = StatusCanceled
					cur.Error = "已取消"
				} else {
					cur.Status = StatusError
					cur.Error = err.Error()
				}
			} else {
				cur.Status = StatusDone
				cur.Progress = 100
			}
		}
		t.Paused = false
		t.CanPause = false
		t.CanRetry = t.retry != nil && err != nil
		if !t.CanRetry {
			t.retry = nil
		}
		delete(m.lastHit, t.ID)
		m.running--
		m.scheduleLocked()
		m.trimLocked()
		m.mu.Unlock()
		m.broadcast()
	}})
	m.scheduleLocked()
	snapshot := *t
	snapshot.cancel = nil
	snapshot.onDrop = nil
	m.mu.Unlock()
	m.broadcast()
	return &snapshot
}

func (m *Manager) scheduleLocked() {
	for m.running < m.concurrency && len(m.queue) > 0 {
		j := m.queue[0]
		m.queue[0] = job{}
		m.queue = m.queue[1:]
		t := m.tasks[j.id]
		t.Status = StatusRunning
		t.onDrop = nil
		m.running++
		m.wg.Add(1)
		go j.run()
	}
}

func (m *Manager) trimLocked() {
	kept := m.order[:0]
	finished := 0
	for _, id := range m.order {
		t := m.tasks[id]
		if t.Status != StatusRunning && t.Status != StatusQueued {
			finished++
			if finished > historyLimit {
				delete(m.tasks, id)
				continue
			}
		}
		kept = append(kept, id)
	}
	m.order = kept
}

func (m *Manager) Cancel(id string, userID int64, isAdmin bool) bool {
	m.mu.Lock()
	t, ok := m.tasks[id]
	if ok && (isAdmin || t.UserID == userID) && t.cancel != nil && (t.Status == StatusRunning || t.Status == StatusQueued) {
		var onDrop func()
		t.cancel()
		if t.Status == StatusQueued {
			for i, j := range m.queue {
				if j.id == id {
					copy(m.queue[i:], m.queue[i+1:])
					m.queue[len(m.queue)-1] = job{}
					m.queue = m.queue[:len(m.queue)-1]
					break
				}
			}
			onDrop = t.onDrop
			t.onDrop = nil
			t.Status = StatusCanceled
			t.CanRetry = t.retry != nil
			t.CanPause = false
			t.UpdatedAt = time.Now()
			t.Error = "已取消"
			m.trimLocked()
		}
		m.mu.Unlock()
		if onDrop != nil {
			onDrop()
		}
		m.broadcast()
		return true
	}
	m.mu.Unlock()
	return false
}

func (m *Manager) ClearFinished(userID int64, isAdmin bool) {
	m.mu.Lock()
	kept := make([]string, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			if t.Status == StatusRunning || t.Status == StatusQueued || (!isAdmin && t.UserID != userID) {
				kept = append(kept, id)
			} else {
				delete(m.tasks, id)
			}
		}
	}
	m.order = kept
	m.mu.Unlock()
	m.broadcast()
}

func (m *Manager) List() []Task {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Task, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			cp := *t
			cp.cancel = nil
			cp.onDrop = nil
			out = append(out, cp)
		}
	}
	return out
}

// ListForUser returns only tasks visible to the caller. Administrators can see all tasks.
func (m *Manager) ListForUser(userID int64, isAdmin bool) []Task {
	all := m.List()
	if isAdmin {
		return all
	}
	out := make([]Task, 0, len(all))
	for _, t := range all {
		if t.UserID == userID {
			out = append(out, t)
		}
	}
	return out
}

func (m *Manager) Subscribe() (chan []Task, func()) {
	ch := make(chan []Task, 8)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		m.mu.Unlock()
		close(ch)
	}
}

const persistProgressInterval = 2 * time.Second

func (m *Manager) broadcast() {
	m.broadcastWithPersist(true)
}

func (m *Manager) broadcastThrottled() {
	m.broadcastWithPersist(false)
}

func (m *Manager) broadcastWithPersist(forcePersist bool) {
	m.persistMu.Lock()
	m.mu.RLock()
	p := m.persistence
	snapshot := make([]Task, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			cp := *t
			cp.cancel = nil
			cp.onDrop = nil
			snapshot = append(snapshot, cp)
		}
	}
	shouldPersist := p != nil && (forcePersist || time.Since(m.lastPersist) >= persistProgressInterval)
	m.mu.RUnlock()
	if shouldPersist {
		if data, err := json.Marshal(snapshot); err == nil {
			if err := p.Save(data); err != nil {
				log.Printf("保存工作台任务历史失败：%v", err)
			} else {
				m.mu.Lock()
				m.lastPersist = time.Now()
				m.mu.Unlock()
			}
		}
	}
	m.persistMu.Unlock()
	m.mu.RLock()
	for ch := range m.subs {
		select {
		case ch <- snapshot:
		default:
		}
	}
	m.mu.RUnlock()
}

func (m *Manager) Close() {
	var dropped []func()
	m.mu.Lock()
	m.closed = true
	for _, task := range m.tasks {
		if task.stream != nil {
			task.stream.timer.Stop()
		}
		if task.cancel != nil {
			task.cancel()
		}
		if task.Status == StatusQueued {
			if task.onDrop != nil {
				dropped = append(dropped, task.onDrop)
				task.onDrop = nil
			}
			task.Status = StatusCanceled
			task.Error = "工作台关闭"
		}
	}
	m.queue = nil
	m.mu.Unlock()
	for _, fn := range dropped {
		fn()
	}
	m.wg.Wait()
	m.broadcast()
}
