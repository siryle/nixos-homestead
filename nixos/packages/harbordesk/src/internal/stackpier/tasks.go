package stackpier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"time"
)

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func (a *App) streamTask(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, err := a.taskStreamContext(r)
	if err != nil {
		writeError(w, err)
		return
	}
	defer cancel()
	r = r.WithContext(ctx)
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, fail("不支持流式推送", 500))
		return
	}
	id := r.PathValue("id")
	ch := make(chan struct{}, 1)
	a.mu.Lock()
	var exists bool
	for _, t := range a.db.Tasks {
		if t.ID == id {
			exists = true
			break
		}
	}
	if !exists {
		a.mu.Unlock()
		writeError(w, fail("任务不存在", 404))
		return
	}
	if a.taskSubs == nil {
		a.taskSubs = map[string]map[chan struct{}]struct{}{}
	}
	if a.taskSubs[id] == nil {
		a.taskSubs[id] = map[chan struct{}]struct{}{}
	}
	a.taskSubs[id][ch] = struct{}{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if subs := a.taskSubs[id]; subs != nil {
			delete(subs, ch)
			if len(subs) == 0 {
				delete(a.taskSubs, id)
			}
		}
		a.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	lastOutLen := -1
	var lastOutputSeq uint64
	lastStatus := ""
	for {
		a.mu.Lock()
		if ctx.Err() != nil {
			a.mu.Unlock()
			return
		}
		var snap Task
		found := false
		for _, t := range a.db.Tasks {
			if t.ID == id {
				if lastOutLen < 0 || t.outputSeq != lastOutputSeq || t.Status != lastStatus {
					a.ensureTaskOutputLocked(t)
				}
				snap = *t
				found = true
				break
			}
		}
		a.mu.Unlock()
		if !found {
			return
		}
		if len(snap.Output) != lastOutLen || snap.outputSeq != lastOutputSeq || snap.Status != lastStatus {
			if err := writeSSE(w, flusher, "task", snap); err != nil {
				return
			}
			lastOutLen = len(snap.Output)
			lastOutputSeq = snap.outputSeq
			lastStatus = snap.Status
		}
		if snap.Status != "running" && snap.Status != "queued" {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-a.ctx.Done():
			return
		case <-keepalive.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-ch:
			// Brief coalesce window to avoid flooding SSE on dense output lines.
			timer := time.NewTimer(60 * time.Millisecond)
			select {
			case <-r.Context().Done():
				timer.Stop()
				return
			case <-a.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

func (a *App) streamTaskList(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, err := a.taskStreamContext(r)
	if err != nil {
		writeError(w, err)
		return
	}
	defer cancel()
	r = r.WithContext(ctx)
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, fail("不支持流式推送", 500))
		return
	}
	ch := make(chan struct{}, 1)
	a.mu.Lock()
	if a.taskListSubs == nil {
		a.taskListSubs = map[chan struct{}]struct{}{}
	}
	a.taskListSubs[ch] = struct{}{}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.taskListSubs, ch)
		a.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	var lastSeq uint64
	sentInitial := false
	for {
		a.mu.Lock()
		if ctx.Err() != nil {
			a.mu.Unlock()
			return
		}
		seq := a.taskListSeq
		var summaries []TaskSummary
		if !sentInitial || seq != lastSeq {
			summaries = a.taskSummariesLocked()
		}
		a.mu.Unlock()
		if summaries != nil {
			if err := writeSSE(w, flusher, "tasks", summaries); err != nil {
				return
			}
			lastSeq = seq
			sentInitial = true
		}
		select {
		case <-r.Context().Done():
			return
		case <-a.ctx.Done():
			return
		case <-keepalive.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-ch:
		}
	}
}

func (a *App) taskSummariesLocked() []TaskSummary {
	result := []TaskSummary{}
	for _, t := range a.db.Tasks {
		result = append(result, TaskSummary{t.ID, t.Title, t.Status, t.CreatedAt, t.FinishedAt})
	}
	return result
}

// Persist the new index before discarding any log referenced by the old index.
func (a *App) saveTasksLocked() error {
	if len(a.db.Tasks) <= 60 {
		return a.saveLocked()
	}
	previous := a.db.Tasks
	a.db.Tasks = slices.Clone(previous)
	var expired []string
	for i := len(a.db.Tasks) - 1; i >= 0 && len(a.db.Tasks) > 60; i-- {
		if t := a.db.Tasks[i]; t.Status != "running" && t.Status != "queued" {
			expired = append(expired, t.ID)
			a.db.Tasks = slices.Delete(a.db.Tasks, i, i+1)
		}
	}
	if err := a.saveLocked(); err != nil {
		a.db.Tasks = previous
		return err
	}
	for _, id := range expired {
		a.removeTaskLog(id)
	}
	return nil
}

type taskPriority uint8

const (
	taskBackground taskPriority = iota
	taskManual
)

type taskWaiter struct {
	key      string
	priority taskPriority
}

type taskHandle struct {
	task     *Task
	lane     taskLane
	waiter   *taskWaiter
	done     chan struct{}
	cancel   context.CancelFunc
	canceled bool
}

type taskLane struct {
	key              string
	priority         taskPriority
	blocksBackground bool
	queue            bool
	busyErr          error
	invalidate       bool
	exclusive        bool
	skipIfBusy       bool
	parentCtx        context.Context
	timeout          time.Duration
}

func (a *App) submitTask(title string, work func(context.Context, func(string)) error, queue bool) (Task, error) {
	return a.submitKeyedTask("", title, work, queue)
}

func (a *App) submitKeyedTask(key, title string, work func(context.Context, func(string)) error, queue bool) (Task, error) {
	return a.enqueueTask(title, work, taskLane{
		key:              key,
		priority:         taskManual,
		blocksBackground: true,
		queue:            queue,
		busyErr:          fail("已有任务正在执行，请等待完成后再操作", 409),
		invalidate:       true,
	})
}

func (a *App) submitUpdateCheck(title string, work func(context.Context, func(string)) error) (Task, error) {
	return a.enqueueTask(title, work, taskLane{
		key:      "update",
		priority: taskManual,
		queue:    true,
	})
}

func (a *App) scheduleBusyLocked() bool {
	return a.manualActive > 0 || len(a.activeKeys) > 0 || len(a.keyWaiters) > 0
}

func (a *App) scheduleBusy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.scheduleBusyLocked()
}

func (a *App) notifySchedulerLocked() {
	if a.schedCh != nil {
		close(a.schedCh)
		a.schedCh = nil
	}
}

func (a *App) addWaiterLocked(w *taskWaiter) {
	if w.key == "" {
		return
	}
	if a.keyWaiters == nil {
		a.keyWaiters = map[string][]*taskWaiter{}
	}
	list := a.keyWaiters[w.key]
	if w.priority == taskManual {
		idx := 0
		for idx < len(list) && list[idx].priority == taskManual {
			idx++
		}
		list = slices.Insert(list, idx, w)
	} else {
		list = append(list, w)
	}
	a.keyWaiters[w.key] = list
}

func (a *App) removeWaiterLocked(w *taskWaiter) {
	if w.key == "" {
		return
	}
	list := a.keyWaiters[w.key]
	if idx := slices.Index(list, w); idx >= 0 {
		list = slices.Delete(list, idx, idx+1)
		if len(list) == 0 {
			delete(a.keyWaiters, w.key)
		} else {
			a.keyWaiters[w.key] = list
		}
	}
}

func (a *App) canStartNowLocked(key string, priority taskPriority) bool {
	if priority == taskBackground && a.manualActive > 0 {
		return false
	}
	if key != "" {
		if a.activeKeys[key] {
			return false
		}
		for _, w := range a.keyWaiters[key] {
			if w.priority >= priority {
				return false
			}
		}
	}
	return true
}

func (a *App) canAcquireWaiterLocked(w *taskWaiter) bool {
	if w.priority == taskBackground && a.manualActive > 0 {
		return false
	}
	if w.key == "" {
		return true
	}
	if a.activeKeys[w.key] {
		return false
	}
	list := a.keyWaiters[w.key]
	return len(list) > 0 && list[0] == w
}

func (a *App) tryClaimKey(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.canStartNowLocked(key, taskManual) {
		return false
	}
	if a.activeKeys == nil {
		a.activeKeys = map[string]bool{}
	}
	a.activeKeys[key] = true
	a.manualActive++
	return true
}

func (a *App) releaseKey(key string) {
	a.mu.Lock()
	delete(a.activeKeys, key)
	if a.manualActive > 0 {
		a.manualActive--
	}
	a.notifySchedulerLocked()
	a.mu.Unlock()
}

func (a *App) bgTimeout() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.backgroundTaskTimeout > 0 {
		return a.backgroundTaskTimeout
	}
	return 10 * time.Minute
}

func (a *App) cancelTask(id string) (Task, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var task *Task
	for _, t := range a.db.Tasks {
		if t.ID == id {
			task = t
			break
		}
	}
	if task == nil {
		return Task{}, fail("任务不存在", 404)
	}
	if task.Status != "running" && task.Status != "queued" {
		return Task{}, fail("任务已结束，无法终止", 409)
	}
	handle := a.taskHandles[id]
	if handle == nil {
		a.ensureTaskOutputLocked(task)
		task.Status = "error"
		task.Output = trimTail(task.Output+"\n任务已手动终止。\n", 250000)
		task.FinishedAt = now()
		a.eventLocked(task.Title, "任务已手动终止。", "error")
		a.saveTaskLogLocked(task)
		a.notifyTaskSubscribersLocked(task.ID, true)
		if err := a.saveLocked(); err != nil {
			return Task{}, err
		}
		return *task, nil
	}
	if handle.canceled {
		return *task, nil
	}
	handle.canceled = true
	if handle.waiter != nil {
		a.removeWaiterLocked(handle.waiter)
		handle.waiter = nil
		task.Status = "error"
		task.Output = trimTail(task.Output+"\n任务已手动终止。\n", 250000)
		task.FinishedAt = now()
		a.eventLocked(task.Title, "任务已手动终止。", "error")
		a.saveTaskLogLocked(task)
		if handle.lane.blocksBackground && a.manualActive > 0 {
			a.manualActive--
		}
		delete(a.taskHandles, id)
		a.notifySchedulerLocked()
		a.notifyTaskSubscribersLocked(id, true)
		if err := a.saveTasksLocked(); err != nil {
			log.Printf("保存任务状态失败：%v", err)
		}
		close(handle.done)
		return *task, nil
	}
	if handle.cancel != nil {
		handle.cancel()
	}
	return *task, nil
}

func (a *App) enqueueTask(title string, work func(context.Context, func(string)) error, lane taskLane) (Task, error) {
	t, _, err := a.enqueueTaskDone(title, work, lane)
	return t, err
}

func (a *App) notifyOpLockLocked() {
	if a.opCondCh != nil {
		close(a.opCondCh)
		a.opCondCh = nil
	}
}

func (a *App) lockOperations(ctx context.Context, exclusive bool) (func(), error) {
	a.opLockMu.Lock()
	if exclusive {
		a.opWritersWaiting++
		for a.opWriter || a.opReaders > 0 {
			if ctx.Err() != nil {
				a.opWritersWaiting--
				a.notifyOpLockLocked()
				a.opLockMu.Unlock()
				return nil, ctx.Err()
			}
			if a.opCondCh == nil {
				a.opCondCh = make(chan struct{})
			}
			ch := a.opCondCh
			a.opLockMu.Unlock()
			select {
			case <-ctx.Done():
				a.opLockMu.Lock()
				a.opWritersWaiting--
				a.notifyOpLockLocked()
				a.opLockMu.Unlock()
				return nil, ctx.Err()
			case <-ch:
			}
			a.opLockMu.Lock()
		}
		a.opWritersWaiting--
		a.opWriter = true
		a.opLockMu.Unlock()
		return func() {
			a.opLockMu.Lock()
			a.opWriter = false
			a.notifyOpLockLocked()
			a.opLockMu.Unlock()
		}, nil
	}
	for a.opWriter || a.opWritersWaiting > 0 {
		if ctx.Err() != nil {
			a.opLockMu.Unlock()
			return nil, ctx.Err()
		}
		if a.opCondCh == nil {
			a.opCondCh = make(chan struct{})
		}
		ch := a.opCondCh
		a.opLockMu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ch:
		}
		a.opLockMu.Lock()
	}
	a.opReaders++
	a.opLockMu.Unlock()
	return func() {
		a.opLockMu.Lock()
		a.opReaders--
		if a.opReaders == 0 {
			a.notifyOpLockLocked()
		}
		a.opLockMu.Unlock()
	}, nil
}

func (a *App) enqueueTaskDone(title string, work func(context.Context, func(string)) error, lane taskLane) (Task, chan struct{}, error) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return Task{}, nil, fail("服务正在关闭", 503)
	}
	if lane.skipIfBusy && a.scheduleBusyLocked() {
		a.mu.Unlock()
		return Task{}, nil, lane.busyErr
	}
	startNow := a.canStartNowLocked(lane.key, lane.priority)
	if !startNow && !lane.queue {
		a.mu.Unlock()
		return Task{}, nil, lane.busyErr
	}
	parentCtx := lane.parentCtx
	if parentCtx == nil {
		parentCtx = a.ctx
	}
	t := &Task{ID: randomID(8), Title: title, Status: "running", CreatedAt: now()}
	var waiter *taskWaiter
	if !startNow {
		t.Status = "queued"
		t.Output = "已加入队列，等待前面的操作完成。\n"
		waiter = &taskWaiter{key: lane.key, priority: lane.priority}
	}
	previous := a.db.Tasks
	a.db.Tasks = append([]*Task{t}, previous...)
	if err := a.saveTasksLocked(); err != nil {
		a.db.Tasks = previous
		a.mu.Unlock()
		return Task{}, nil, err
	}
	if lane.blocksBackground {
		a.manualActive++
	}
	heldKey := false
	if startNow {
		if lane.key != "" {
			if a.activeKeys == nil {
				a.activeKeys = map[string]bool{}
			}
			a.activeKeys[lane.key] = true
			heldKey = true
		}
	} else {
		a.addWaiterLocked(waiter)
	}
	initial := *t
	done := make(chan struct{})
	handle := &taskHandle{task: t, lane: lane, waiter: waiter, done: done}
	if a.taskHandles == nil {
		a.taskHandles = map[string]*taskHandle{}
	}
	a.taskHandles[t.ID] = handle
	a.notifyTaskSubscribersLocked(t.ID, true)
	a.wg.Add(1)
	a.mu.Unlock()
	go func() {
		defer a.wg.Done()
		if waiter != nil {
			for {
				a.mu.Lock()
				if handle.canceled {
					a.mu.Unlock()
					return
				}
				if parentCtx.Err() != nil {
					a.removeWaiterLocked(waiter)
					handle.waiter = nil
					a.mu.Unlock()
					break
				}
				if a.canAcquireWaiterLocked(waiter) {
					if waiter.key != "" {
						if a.activeKeys == nil {
							a.activeKeys = map[string]bool{}
						}
						a.activeKeys[waiter.key] = true
						heldKey = true
					}
					a.removeWaiterLocked(waiter)
					handle.waiter = nil
					a.mu.Unlock()
					break
				}
				if a.schedCh == nil {
					a.schedCh = make(chan struct{})
				}
				ch := a.schedCh
				a.mu.Unlock()
				select {
				case <-parentCtx.Done():
				case <-ch:
				}
			}
		}
		buf := &tailWriter{limit: 250000}
		a.mu.Lock()
		if t.Output != "" {
			_, _ = buf.Write([]byte(t.Output))
		}
		t.outputBuf = buf
		a.mu.Unlock()
		out := func(chunk string) {
			_, _ = buf.Write([]byte(chunk))
			a.mu.Lock()
			t.outputSeq++
			a.notifyTaskSubscribersLocked(t.ID, false)
			a.mu.Unlock()
		}
		var runCtx context.Context
		var cancelRun context.CancelFunc
		a.mu.Lock()
		if lane.timeout > 0 {
			runCtx, cancelRun = context.WithTimeout(parentCtx, lane.timeout)
		} else {
			runCtx, cancelRun = context.WithCancel(parentCtx)
		}
		handle.cancel = cancelRun
		alreadyCanceled := handle.canceled
		a.mu.Unlock()
		defer cancelRun()
		if alreadyCanceled {
			cancelRun()
		}

		var lockErr error
		if lane.invalidate {
			var unlock func()
			unlock, lockErr = a.lockOperations(runCtx, lane.exclusive)
			if unlock != nil {
				defer unlock()
			}
		}
		err := errors.Join(runCtx.Err(), lockErr)
		if alreadyCanceled {
			err = context.Canceled
		}
		if err == nil {
			if waiter != nil {
				a.mu.Lock()
				t.Status = "running"
				a.notifyTaskSubscribersLocked(t.ID, true)
				err = a.saveLocked()
				a.mu.Unlock()
			}
			if err == nil {
				out("▶ " + title + "\n")
				err = work(runCtx, out)
			}
		}
		if lane.invalidate {
			a.engine.Invalidate()
			a.engine.RefreshSamplesForce()
		}
		a.mu.Lock()
		t.Output = buf.String()
		t.outputBuf = nil
		canceled := handle.canceled
		timedOut := !canceled && lane.timeout > 0 && errors.Is(runCtx.Err(), context.DeadlineExceeded) && parentCtx.Err() == nil
		if err == nil && !canceled {
			t.Status = "success"
			t.Output = trimTail(t.Output+"\n操作已完成。\n", 250000)
			detail := "操作已完成。"
			if a.opts.Demo {
				detail = "演示操作已完成，未连接真实 Docker。"
			}
			a.eventLocked(title, detail, "success")
		} else if canceled {
			t.Status = "error"
			t.Output = trimTail(t.Output+"\n任务已手动终止。\n", 250000)
			a.eventLocked(title, "任务已手动终止。", "error")
		} else if timedOut {
			t.Status = "error"
			t.Output = trimTail(t.Output+"\n任务执行超时，已自动终止。\n", 250000)
			a.eventLocked(title, "任务执行超时，已自动终止。", "error")
		} else {
			t.Status = "error"
			t.Output = trimTail(t.Output+"\n错误："+err.Error()+"\n", 250000)
			a.eventLocked(title, err.Error(), "error")
		}
		t.FinishedAt = now()
		a.saveTaskLogLocked(t)
		if err := a.saveTasksLocked(); err != nil {
			t.Status = "error"
			t.Output += "\n保存任务状态失败：" + err.Error()
			a.saveTaskLogLocked(t)
			log.Printf("保存任务状态失败：%v", err)
		}
		delete(a.taskHandles, t.ID)
		if heldKey && lane.key != "" {
			delete(a.activeKeys, lane.key)
		}
		if lane.blocksBackground && a.manualActive > 0 {
			a.manualActive--
		}
		a.notifySchedulerLocked()
		a.notifyTaskSubscribersLocked(t.ID, true)
		a.mu.Unlock()
		close(done)
	}()
	return initial, done, nil
}
