package tasks

import (
	"context"
	"errors"
	"io"
	"path"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

type progressKey struct{}
type itemProgress struct {
	m  *Manager
	id string
}

func Items(ctx context.Context, done, total int) {
	p, ok := ctx.Value(progressKey{}).(*itemProgress)
	if !ok {
		return
	}
	p.m.mu.Lock()
	if t := p.m.tasks[p.id]; t != nil {
		t.DoneItems, t.ItemCount = done, total
	}
	p.m.mu.Unlock()
}

func (m *Manager) Limits() (int, int64) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.concurrency, m.rate
}

func (m *Manager) SetLimits(n int, mb int64) bool {
	if n < 1 || n > maxRunning || mb < 0 || mb > 1024 {
		return false
	}
	m.mu.Lock()
	m.concurrency, m.rate = n, mb<<20
	if m.limiter == nil {
		m.limiter = rate.NewLimiter(rate.Inf, 1<<20)
	}
	if m.rate <= 0 {
		m.limiter.SetLimit(rate.Inf)
		m.limiter.SetBurst(1 << 20)
	} else {
		burst := int(min(max(m.rate/4, 64<<10), 4<<20))
		m.limiter.SetLimit(rate.Limit(m.rate))
		m.limiter.SetBurst(burst)
	}
	m.scheduleLocked()
	m.mu.Unlock()
	m.broadcast()
	return true
}

// WaitRate enforces the shared transfer bandwidth limit in bounded steps so
// dynamic SetLimits increases and context cancellations take effect promptly.
func (m *Manager) WaitRate(ctx context.Context, bytes int64) error {
	if bytes <= 0 {
		return nil
	}
	m.mu.RLock()
	lim := m.limiter
	bps := m.rate
	m.mu.RUnlock()
	if lim == nil || bps <= 0 {
		return nil
	}
	const step int64 = 64 << 10
	for bytes > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.mu.RLock()
		bps = m.rate
		m.mu.RUnlock()
		if bps <= 0 {
			return nil
		}
		n := int(min(bytes, step))
		if b := lim.Burst(); b > 0 && n > b {
			n = b
		}
		if err := lim.WaitN(ctx, n); err != nil {
			return err
		}
		bytes -= int64(n)
	}
	return nil
}

type rateLimitedReader struct {
	ctx context.Context
	m   *Manager
	r   io.Reader
}

func (rr *rateLimitedReader) Read(p []byte) (int, error) {
	n, err := rr.r.Read(p)
	if n > 0 {
		if werr := rr.m.WaitRate(rr.ctx, int64(n)); werr != nil {
			return n, werr
		}
	}
	return n, err
}

func (m *Manager) LimitReader(ctx context.Context, r io.Reader) io.Reader {
	if m == nil {
		return r
	}
	return &rateLimitedReader{ctx: ctx, m: m, r: r}
}

func (m *Manager) Control(id string, user int64, admin bool, action string) (string, error) {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil || (!admin && t.UserID != user) || m.closed {
		m.mu.Unlock()
		return "", errors.New("任务不可用")
	}
	switch {
	case action == "pause" && t.CanPause && t.Status == StatusRunning && !t.Paused:
		t.gate = make(chan struct{})
		t.Paused = true
	case action == "resume" && t.Paused:
		close(t.gate)
		t.gate = nil
		t.Paused = false
	case action == "retry" && t.CanRetry && t.retry != nil:
		fn := t.retry
		t.CanRetry = false
		t.retry = nil
		m.mu.Unlock()
		next := m.StartOnMounts(t.UserID, t.Type, t.Title, t.Detail, t.mountPaths, fn)
		return next.ID, nil
	default:
		m.mu.Unlock()
		return "", errors.New("当前任务不支持此操作")
	}
	m.mu.Unlock()
	m.broadcast()
	return id, nil
}

type uploadProgress struct {
	chunk     int64
	baseBytes int64
	seen      map[int]bool
	timer     *time.Timer
}

func (m *Manager) BeginUpload(id string, user int64, rel string, size, chunk int64, uploaded []int) {
	now := time.Now()
	p := &uploadProgress{chunk: chunk, seen: map[int]bool{}}
	t := &Task{ID: id, UserID: user, Type: "upload", Title: "上传 " + path.Base(rel), Detail: "目的路径：" + rel, Status: StatusRunning, CreatedAt: now, UpdatedAt: now, TotalBytes: size, stream: p}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if prev := m.tasks[id]; prev == nil {
		m.order = append([]string{id}, m.order...)
	} else if prev.stream != nil {
		prev.stream.timer.Stop()
	}
	m.tasks[id] = t
	p.timer = time.AfterFunc(30*time.Minute, func() { m.finishStream(id, errors.New("上传已中断，可从原设备续传"), p) })
	for _, idx := range uploaded {
		t.addChunk(idx)
	}
	p.baseBytes = t.DoneBytes
	t.SpeedBps = 0
	m.mu.Unlock()
	m.broadcast()
}

func (t *Task) addChunk(i int) {
	p := t.stream
	if i < 0 || !p.seen[i] {
		if i < 0 || int64(i)*p.chunk >= t.TotalBytes && t.TotalBytes > 0 {
			return
		}
		p.seen[i] = true
		rem := t.TotalBytes - int64(i)*p.chunk
		if rem > 0 {
			t.DoneBytes += min(p.chunk, rem)
		}
		t.progress(t.DoneBytes)
	}
}

func (m *Manager) UploadRunning(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t := m.tasks[id]
	return t != nil && t.stream != nil && t.Status == StatusRunning
}

func (m *Manager) UploadChunk(id string, index int) {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil || t.stream == nil || m.closed {
		m.mu.Unlock()
		return
	}
	t.stream.timer.Reset(30 * time.Minute)
	t.addChunk(index)
	m.mu.Unlock()
	m.broadcastThrottled()
}

func (m *Manager) BeginDownload(user int64, rel string, size int64, cancel context.CancelFunc) string {
	now := time.Now()
	t := &Task{ID: uuid.NewString(), UserID: user, Type: "download", Title: "下载 " + path.Base(rel), Detail: "源路径：" + rel, Status: StatusRunning, CreatedAt: now, UpdatedAt: now, TotalBytes: size, cancel: cancel}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return ""
	}
	m.tasks[t.ID] = t
	m.order = append([]string{t.ID}, m.order...)
	m.mu.Unlock()
	m.broadcast()
	return t.ID
}

func (t *Task) progress(n int64) {
	t.UpdatedAt = time.Now()
	t.DoneBytes = n
	if t.TotalBytes > 0 {
		t.Progress = min(99, float64(n)*100/float64(t.TotalBytes))
	}
	transferred := n
	if t.stream != nil && transferred >= t.stream.baseBytes {
		transferred -= t.stream.baseBytes
	}
	if dt := t.UpdatedAt.Sub(t.CreatedAt).Seconds(); dt > 0.1 {
		t.SpeedBps = int64(float64(transferred) / dt)
	}
}

func (m *Manager) DownloadProgress(id string, n int64) {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil || t.Status != StatusRunning {
		m.mu.Unlock()
		return
	}
	// Keep the exact byte count even when small ZIP downloads finish between broadcasts.
	t.DoneBytes = n
	if time.Since(t.UpdatedAt) < 200*time.Millisecond && n != t.TotalBytes {
		m.mu.Unlock()
		return
	}
	t.progress(n)
	m.mu.Unlock()
	m.broadcastThrottled()
}

func (m *Manager) FinishStream(id string, err error) { m.finishStream(id, err, nil) }
func (m *Manager) finishStream(id string, err error, expected *uploadProgress) {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil || expected != nil && t.stream != expected || t.Status != StatusRunning {
		m.mu.Unlock()
		return
	}
	if t.stream != nil {
		t.stream.timer.Stop()
		t.stream = nil
	}
	t.UpdatedAt = time.Now()
	if err != nil {
		t.Status = StatusError
		t.Error = err.Error()
		if errors.Is(err, context.Canceled) {
			t.Status = StatusCanceled
			t.Error = "已取消"
		}
	} else {
		t.Status = StatusDone
		t.Progress = 100
		if t.TotalBytes > 0 {
			t.DoneBytes = t.TotalBytes
		}
	}
	m.trimLocked()
	m.mu.Unlock()
	m.broadcast()
}
