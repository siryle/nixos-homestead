package stackpier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"harbordesk/internal/httpx"
)

type Options struct {
	PreUpgradeBundle                            func(string) (enabled, sqlDump, images bool, keep BundleRetention)
	Demo                                        bool
	DataDir, StacksDir, HostIP, DockerConfigDir string
	BackupDir, TasksDir, LockPath, PausedPath   string
	CookieSecure                                bool
	TrustedAuth                                 bool
	ValidateTrustedRequest                      func(*http.Request) bool
	StaticFS                                    fs.FS
	Runner                                      Runner
	OnAlert                                     func(event, severity, dedupKey, title, body string)
	MacvlanParents                              func(ctx context.Context) ([]MacvlanParentInfo, error)
	MacvlanStatus                               func(ctx context.Context) (map[string]MacvlanHostInfo, error)
	MacvlanSync                                 func(ctx context.Context, req NetworkCreateRequest) (MacvlanHostInfo, error)
	MacvlanRemove                               func(ctx context.Context, networkName string) error
	StateStore                                  interface {
		Load() ([]byte, error)
		Save([]byte) error
	}
}

type App struct {
	opts                                               Options
	dataDir, stacksDir, backupDir, tasksDir, stateFile string
	dockerConfig                                       string
	dockerConfigPersisted                              bool
	engine                                             *Engine
	mux                                                *http.ServeMux
	ctx                                                context.Context
	cancel                                             context.CancelFunc
	mu                                                 sync.Mutex
	serveMu                                            sync.RWMutex
	pausedMu                                           sync.Mutex
	configMu                                           sync.RWMutex
	opLockMu                                           sync.Mutex
	opReaders                                          int
	opWriter                                           bool
	opWritersWaiting                                   int
	opCondCh                                           chan struct{}
	scheduleTurn                                       int
	pendingSchedules                                   [3]scheduledRun
	manualActive                                       int
	activeKeys                                         map[string]bool
	keyWaiters                                         map[string][]*taskWaiter
	taskHandles                                        map[string]*taskHandle
	taskSubs                                           map[string]map[chan struct{}]struct{}
	taskListSubs                                       map[chan struct{}]struct{}
	stateSeq                                           uint64
	taskListSeq                                        uint64
	schedCh                                            chan struct{}
	backgroundTaskTimeout                              time.Duration
	imageUpdateSeq                                     map[string]uint64
	wg                                                 sync.WaitGroup
	closeOnce                                          sync.Once
	db                                                 database
	consoles                                           map[*consoleSession]struct{}
	lockFile                                           *os.File
	closed                                             bool
}

type apiError struct {
	message string
	status  int
}

func (e *apiError) Error() string           { return e.message }
func fail(message string, status int) error { return &apiError{message, status} }
func bad(message string) error              { return fail(message, http.StatusBadRequest) }

type response struct {
	status int
	body   any
}

func result(status int, body any) response { return response{status, body} }

var okResult = map[string]bool{"ok": true}

func NewApp(opts Options) (*App, error) {
	opts.TrustedAuth = true
	if !opts.Demo && opts.ValidateTrustedRequest == nil {
		return nil, errors.New("HarborDesk authentication callback is required")
	}
	if opts.HostIP != "" && net.ParseIP(opts.HostIP) == nil {
		return nil, errors.New("STACKPIER_HOST_IP 必须是宿主机的 IPv4 或 IPv6 地址")
	}
	dir := opts.DataDir
	if dir == "" {
		dir = "data"
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	stacks := opts.StacksDir
	if stacks == "" {
		stacks = filepath.Join(dir, "stacks")
	}
	stacks, err = filepath.Abs(stacks)
	if err != nil {
		return nil, err
	}
	backupName, tasksName, stateName := "backups", "tasks", "state.json"
	if opts.Demo {
		backupName, tasksName, stateName = "demo-backups", "demo-tasks", "demo-state.json"
	}
	backupDir := filepath.Join(dir, backupName)
	tasksDir := filepath.Join(dir, tasksName)
	if opts.BackupDir != "" {
		backupDir = opts.BackupDir
	}
	if opts.TasksDir != "" {
		tasksDir = opts.TasksDir
	}
	for _, folder := range []string{dir, stacks, backupDir, tasksDir} {
		if err = os.MkdirAll(folder, 0700); err != nil {
			return nil, err
		}
	}
	lockPath := opts.LockPath
	if lockPath == "" {
		lockPath = filepath.Join(dir, ".stackpier.lock")
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockDataFile(lock); err != nil {
		lock.Close()
		return nil, errors.New("数据目录正在被另一个 StackPier 进程使用")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{opts: opts, dataDir: dir, stacksDir: stacks, backupDir: backupDir, tasksDir: tasksDir, stateFile: filepath.Join(dir, stateName),
		ctx: ctx, cancel: cancel, mux: http.NewServeMux(), consoles: map[*consoleSession]struct{}{}, activeKeys: map[string]bool{}, keyWaiters: map[string][]*taskWaiter{}, taskHandles: map[string]*taskHandle{}, taskSubs: map[string]map[chan struct{}]struct{}{}, taskListSubs: map[chan struct{}]struct{}{}, backgroundTaskTimeout: 10 * time.Minute, imageUpdateSeq: map[string]uint64{}, lockFile: lock}
	a.db = database{Tasks: []*Task{}, Backups: []Backup{}, Events: []Activity{}, Updates: Updates{Updates: map[string]bool{}, Errors: map[string]string{}},
		Settings: Settings{HostLabel: "本地服务器", BackupSchedule: "off", UpdateCheckSchedule: "off", AutoUpdateSchedule: "off", AutoUpdateBlacklist: []string{}}}
	if opts.Demo {
		s := createDemo()
		a.db.Demo = &s
	}
	if opts.StateStore == nil {
		err = load(a.stateFile, &a.db)
	} else {
		var data []byte
		data, err = opts.StateStore.Load()
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		} else if err == nil {
			err = json.Unmarshal(data, &a.db)
		}
	}
	if err != nil {
		cancel()
		lock.Close()
		return nil, fmt.Errorf("读取状态文件失败：%w", err)
	}
	if a.db.Tasks == nil {
		a.db.Tasks = []*Task{}
	}
	if a.db.Backups == nil {
		a.db.Backups = []Backup{}
	}
	if a.db.Events == nil {
		a.db.Events = []Activity{}
	}
	if a.db.Updates.Updates == nil {
		a.db.Updates.Updates = map[string]bool{}
	}
	if a.db.Updates.Errors == nil {
		a.db.Updates.Errors = map[string]string{}
	}
	if a.db.Settings.UpdateCheckSchedule == "" {
		a.db.Settings.UpdateCheckSchedule = "off"
	}
	if a.db.Settings.AutoUpdateSchedule == "" {
		a.db.Settings.AutoUpdateSchedule = "off"
	}
	if a.db.Settings.AutoUpdateBlacklist == nil {
		a.db.Settings.AutoUpdateBlacklist = []string{}
	}
	if opts.Demo && a.db.Demo == nil {
		s := createDemo()
		a.db.Demo = &s
	}
	for _, t := range a.db.Tasks {
		if t.Output != "" {
			a.saveTaskLogLocked(t)
		}
		if t.Status == "running" || t.Status == "queued" {
			a.ensureTaskOutputLocked(t)
			t.Status = "error"
			t.Output += "\n服务已重启，请核实 Docker 当前状态。"
			t.FinishedAt = now()
			a.saveTaskLogLocked(t)
		}
	}
	if opts.Demo && len(a.db.Events) == 0 {
		a.eventLocked("欢迎来到 StackPier", "你的 Docker 工作台已准备就绪。这里展示的是演示数据。", "success")
		a.eventLocked("发现 3 个可用更新", "immich、nginx-proxy-manager、monitoring", "update")
		a.eventLocked("应用栈已启动", "homepage 的所有容器正在正常运行。", "success")
	}
	if err = a.saveLocked(); err != nil {
		cancel()
		lock.Close()
		return nil, err
	}
	a.dockerConfig, a.dockerConfigPersisted = resolveDockerConfigDir(opts, dir)
	a.engine = NewEngine(stacks, a.dockerConfig, opts.Runner)
	a.engine.OnAlert = opts.OnAlert
	if !opts.Demo {
		a.releaseHeldContainers()
	}
	a.routes()
	a.wg.Add(1)
	go a.scheduleLoop()
	return a, nil
}

func (a *App) Close() {
	a.closeOnce.Do(func() {
		a.mu.Lock()
		a.closed = true
		a.cancel()
		a.notifySchedulerLocked()
		for c := range a.consoles {
			c.cancel()
		}
		a.mu.Unlock()
		a.engine.Close()
		a.wg.Wait()
		a.serveMu.Lock()
		defer a.serveMu.Unlock()
		a.mu.Lock()
		for _, t := range a.db.Tasks {
			if t.Output != "" {
				a.saveTaskLogLocked(t)
			}
		}
		if err := a.saveLocked(); err != nil {
			log.Printf("保存状态失败：%v", err)
		}
		a.mu.Unlock()
		a.lockFile.Close()
	})
}

func (a *App) taskLogPath(id string) string {
	if a.tasksDir == "" || id == "" || strings.ContainsAny(id, `/\.`) {
		return ""
	}
	return filepath.Join(a.tasksDir, id+".log")
}

func (a *App) writeTaskLog(id, output string) error {
	file := a.taskLogPath(id)
	if file == "" {
		return nil
	}
	return persistText(file, []byte(output))
}

func (a *App) saveTaskLogLocked(t *Task) {
	if t.outputBuf != nil {
		t.Output = t.outputBuf.String()
	}
	err := a.writeTaskLog(t.ID, t.Output)
	if err != nil {
		log.Printf("写入任务 %s 日志失败：%v", t.ID, err)
		if !t.logFailed {
			t.Output = trimTail(t.Output+"\n日志文件写入失败，输出暂存到任务记录中。", 250000)
			t.outputBuf = nil
			a.eventLocked(t.Title, "日志文件写入失败，输出暂存到任务记录中。", "error")
		}
	}
	t.logFailed = err != nil
}

func (a *App) removeTaskLog(id string) {
	if file := a.taskLogPath(id); file != "" {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("删除过期任务日志失败：%v", err)
		}
	}
}

func (a *App) ensureTaskOutputLocked(t *Task) {
	if t == nil {
		return
	}
	if t.outputBuf != nil {
		t.Output = t.outputBuf.String()
		return
	}
	if t.Output != "" {
		return
	}
	if file := a.taskLogPath(t.ID); file != "" {
		if data, err := os.ReadFile(file); err == nil {
			t.Output = string(data)
		}
	}
}

func (a *App) notifyTaskSubscribersLocked(id string, listChanged bool) {
	if listChanged {
		a.taskListSeq++
		for ch := range a.taskListSubs {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	if id == "" {
		return
	}
	for ch := range a.taskSubs[id] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (a *App) saveLocked() error {
	a.stateSeq++
	snap := a.db
	if len(a.db.Tasks) > 0 {
		tasks := make([]*Task, len(a.db.Tasks))
		for i, t := range a.db.Tasks {
			copyTask := *t
			if !t.logFailed {
				copyTask.Output = ""
			}
			tasks[i] = &copyTask
		}
		snap.Tasks = tasks
	}
	if a.opts.StateStore != nil {
		data, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		return a.opts.StateStore.Save(data)
	}
	return persist(a.stateFile, snap)
}
func (a *App) emitAlert(event, severity, dedupKey, title, body string) {
	if a.opts.OnAlert != nil {
		a.opts.OnAlert(event, severity, dedupKey, title, body)
	}
}

func (a *App) eventLocked(title, detail, kind string) {
	a.db.Events = append([]Activity{{randomID(6), title, detail, kind, now()}}, a.db.Events...)
	if len(a.db.Events) > 100 {
		a.db.Events = a.db.Events[:100]
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	httpx.WriteJSON(w, status, body)
}
func writeError(w http.ResponseWriter, err error) {
	status := 400
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		status = apiErr.status
	}
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		status = 413
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
func decodeBody(r *http.Request, value any) error {
	d := json.NewDecoder(r.Body)
	if err := d.Decode(value); err != nil {
		if err == io.EOF {
			return nil
		}
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return bad("请求 JSON 格式不合法")
	}
	return nil
}
func (a *App) handle(pattern string, handler func(http.ResponseWriter, *http.Request) (any, error)) {
	a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		value, err := handler(w, r)
		if err != nil {
			writeError(w, err)
			return
		}
		if value == nil {
			return
		}
		if reply, ok := value.(response); ok {
			writeJSON(w, reply.status, reply.body)
		} else {
			writeJSON(w, 200, value)
		}
	})
}
func sameOrigin(origin, host string) bool {
	return httpx.SameOriginOK(origin, host)
}

type trustedAuthCtxKey int

const ctxTrustedAuthKey trustedAuthCtxKey = 1

// WithTrustedAuth marks a request as already authorized by HarborDesk's
// unified admin middleware so ordinary REST calls avoid a second DB lookup.
// SSE (/stream) and WebSocket (/console) routes always re-validate live.
func WithTrustedAuth(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxTrustedAuthKey, true))
}

func isTrustedAuth(r *http.Request) bool {
	v, _ := r.Context().Value(ctxTrustedAuthKey).(bool)
	return v
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.serveMu.RLock()
	defer a.serveMu.RUnlock()
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		writeError(w, fail("服务正在关闭", 503))
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(a.ctx, cancel)
	defer func() { stop(); cancel() }()
	r = r.WithContext(ctx)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	if strings.HasPrefix(r.URL.Path, "/api") {
		isLiveStream := strings.HasSuffix(r.URL.Path, "/stream") || strings.HasSuffix(r.URL.Path, "/console")
		if a.opts.TrustedAuth && !a.opts.Demo && (isLiveStream || !isTrustedAuth(r)) && (a.opts.ValidateTrustedRequest == nil || !a.opts.ValidateTrustedRequest(r)) {
			writeError(w, fail("请通过 HarborDesk 管理员账号访问", http.StatusUnauthorized))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		limit := int64(1 << 20)
		if (r.Method == "POST" && r.URL.Path == "/api/stacks") || (r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/stacks/")) {
			// A single source byte can become six bytes in a JSON escape.
			limit = 6*(maxComposeBytes+maxEnvBytes) + 16*1024
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/containers/") && strings.HasSuffix(r.URL.Path, "/console") && !sameOrigin(r.Header.Get("Origin"), r.Host) {
			writeError(w, fail("不允许跨站操作", 403))
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			if r.Header.Get("X-StackPier-Request") != "1" {
				writeError(w, fail("缺少请求验证标识", 403))
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(origin, r.Host) {
				writeError(w, fail("不允许跨站操作", 403))
				return
			}
		}

	}
	a.mux.ServeHTTP(w, r)
}

func (a *App) routes() {
	a.handle("GET /healthz", func(_ http.ResponseWriter, _ *http.Request) (any, error) {
		return map[string]string{"status": "ok"}, nil
	})
	a.authRoutes()
	a.registryRoutes()
	a.stackRoutes()
	a.resourceRoutes()
	a.backupRoutes()
	a.handle("GET /api/schedules/preview", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		runs, err := previewCron(r.Context(), r.URL.Query().Get("cron"), time.Now())
		return map[string]any{"runs": runs}, err
	})
	a.handle("GET /api/bootstrap", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		s := emptySnapshot()
		s.Info = Info{Name: "正在连接", Version: "—"}
		return a.workspace(r, s, true), nil
	})
	a.handle("GET /api/state", func(w http.ResponseWriter, r *http.Request) (any, error) {
		started := time.Now()
		fresh := r.URL.Query().Get("fresh") == "1"
		var s Snapshot
		var err error
		if a.opts.Demo {
			a.mu.Lock()
			s = cloneSnapshot(*a.db.Demo)
			a.mu.Unlock()
		} else if fresh {
			s, err = a.engine.Snapshot(r.Context(), true)
			if err == nil {
				a.engine.RefreshSamplesForce()
				s.Freshness = &Freshness{UpdatedAt: now(), Error: optional(s.Info.Error)}
			}
		} else {
			s, err = a.engine.ReadState(r.Context())
		}
		if err != nil {
			return nil, fail(err.Error(), 503)
		}
		etag := ""
		if !fresh {
			etag = a.stateETag(r, s)
			if etag != "" && r.Header.Get("If-None-Match") == etag {
				w.Header().Set("ETag", etag)
				w.WriteHeader(http.StatusNotModified)
				return nil, nil
			}
		}
		a.mu.Lock()
		for i := range s.Stacks {
			s.Stacks[i].Compose = ""
			s.Stacks[i].Env = ""
			if !a.opts.Demo {
				s.Stacks[i].UpdateAvailable = false
				for _, image := range s.Stacks[i].Images {
					if a.db.Updates.Updates[image] {
						s.Stacks[i].UpdateAvailable = true
					}
				}
			}
		}
		a.mu.Unlock()
		for i := range s.Containers {
			s.Containers[i].PortMappings = portMappings(s.Containers[i].Ports)
		}
		if a.opts.MacvlanStatus != nil && slices.ContainsFunc(s.Networks, func(n Network) bool { return n.Driver == "macvlan" }) {
			if mvMap, err := a.opts.MacvlanStatus(r.Context()); err == nil {
				for i := range s.Networks {
					if info, ok := mvMap[s.Networks[i].Name]; ok {
						s.Networks[i].HostAccess = info.HostAccess
						s.Networks[i].ShimName = info.ShimName
						s.Networks[i].Mode = info.Mode
						s.Networks[i].DynamicCIDRs = info.DynamicCIDRs
						if info.Mode == "dynamic" {
							s.Networks[i].IPRange = ""
						}
						if s.Networks[i].Parent == "" {
							s.Networks[i].Parent = info.Parent
						}
					}
				}
			}
		}
		timings := fmt.Sprintf("state;dur=%.1f", float64(time.Since(started).Microseconds())/1000)
		if docker := a.engine.Timings(); docker != "" {
			timings += ", " + docker
		}
		w.Header().Set("Server-Timing", timings)
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		return a.workspace(r, s, false), nil
	})
	a.handle("GET /api/tasks", func(_ http.ResponseWriter, _ *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.taskSummariesLocked(), nil
	})
	a.mux.HandleFunc("GET /api/tasks/stream", a.streamTaskList)
	a.handle("GET /api/tasks/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, t := range a.db.Tasks {
			if t.ID == r.PathValue("id") {
				a.ensureTaskOutputLocked(t)
				return *t, nil
			}
		}
		return nil, fail("任务不存在", 404)
	})
	a.mux.HandleFunc("GET /api/tasks/{id}/stream", a.streamTask)
	a.handle("POST /api/tasks/{id}/cancel", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return a.cancelTask(r.PathValue("id"))
	})
	a.handle("POST /api/updates/check", func(_ http.ResponseWriter, _ *http.Request) (any, error) {
		t, err := a.submitUpdateCheck("检查镜像更新", a.checkImageUpdates)
		return result(202, t), err
	})
	a.handle("POST /api/updates/auto", func(_ http.ResponseWriter, _ *http.Request) (any, error) {
		t, err := a.submitUpdateCheck("自动更新镜像", func(ctx context.Context, out func(string)) error {
			return a.autoUpdateImages(ctx, out, false, time.Time{})
		})
		return result(202, t), err
	})
	a.handle("POST /api/scan", func(_ http.ResponseWriter, _ *http.Request) (any, error) {
		a.engine.Invalidate()
		a.engine.RefreshSamplesForce()
		a.mu.Lock()
		defer a.mu.Unlock()
		a.eventLocked("已扫描应用栈目录", a.stacksDir, "info")
		return okResult, a.saveLocked()
	})
	a.handle("PUT /api/settings", a.saveSettings)
	a.handle("GET /api/settings", func(_ http.ResponseWriter, _ *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return cloneSettings(a.db.Settings), nil
	})
	a.handle("PATCH /api/settings/blacklist", a.toggleBlacklist)
	a.handle("POST /api/terminal", a.terminal)
	a.mux.HandleFunc("GET /api/containers/{id}/console", a.console)
	a.handle("/api/{rest...}", func(_ http.ResponseWriter, _ *http.Request) (any, error) { return nil, fail("接口不存在", 404) })
	a.mux.HandleFunc("/", a.static)
}

type workspaceState struct {
	Snapshot
	Demo      bool           `json:"demo"`
	StacksDir string         `json:"stacksDir"`
	HostIP    string         `json:"hostIp"`
	Loading   bool           `json:"loading,omitempty"`
	Tasks     []TaskSummary  `json:"tasks"`
	Backups   []Backup       `json:"backups"`
	Events    []Activity     `json:"events"`
	Settings  Settings       `json:"settings"`
	Updates   Updates        `json:"updates"`
	Registry  RegistryStatus `json:"registry"`
}

func (a *App) WorkspaceEvents() []Activity {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneEvents(a.db.Events)
}

func (a *App) workspace(r *http.Request, s Snapshot, loading bool) workspaceState {
	host := a.opts.HostIP
	if host == "" {
		name := r.Host
		if h, _, err := net.SplitHostPort(name); err == nil {
			name = h
		}
		name = strings.Trim(name, "[]")
		if net.ParseIP(name) != nil {
			host = name
		}
	}
	registry := a.registryStatus()
	a.mu.Lock()
	defer a.mu.Unlock()
	settings := cloneSettings(a.db.Settings)
	return workspaceState{s, a.opts.Demo, a.stacksDir, host, loading, a.taskSummariesLocked(), cloneBackups(a.db.Backups), cloneEvents(a.db.Events), settings, cloneUpdates(a.db.Updates), registry}
}
func (a *App) stateETag(r *http.Request, s Snapshot) string {
	a.mu.Lock()
	stateSeq := a.stateSeq
	a.mu.Unlock()
	if a.opts.Demo {
		return fmt.Sprintf(`W/"demo-%d-%s"`, stateSeq, r.Host)
	}
	a.engine.mu.Lock()
	snapSeq := a.engine.snapshotSeq
	gen := a.engine.generation
	lastErr := a.engine.lastError
	a.engine.mu.Unlock()
	stale, refreshing, freshErr := false, false, ""
	if s.Freshness != nil {
		stale = s.Freshness.Stale
		refreshing = s.Freshness.Refreshing
		if s.Freshness.Error != nil {
			freshErr = *s.Freshness.Error
		}
	}
	statsAt, statsRefreshing, statsErr := "", false, ""
	if st, ok := s.Sampling["stats"]; ok {
		if st.UpdatedAt != nil {
			statsAt = *st.UpdatedAt
		}
		statsRefreshing = st.Refreshing
		if st.Error != nil {
			statsErr = *st.Error
		}
	}
	key := fmt.Sprintf("%d-%d-%d-%t-%t-%q-%s-%t-%q-%q-%s",
		stateSeq, snapSeq, gen, stale, refreshing, freshErr, statsAt, statsRefreshing, statsErr, lastErr, r.Host)
	return `W/"` + hash([]byte(key)) + `"`
}

func normalizeBlacklist(raw json.RawMessage) ([]string, error) {
	if string(raw) == "null" {
		return nil, bad("设置不合法")
	}
	var items []string
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, bad("设置不合法")
	}
	result := []string{}
	seen := map[string]bool{}
	for _, item := range items {
		rule := strings.TrimSpace(item)
		if rule == "" {
			continue
		}
		if textLen(rule) > 256 || strings.ContainsAny(rule, " \t\r\n") {
			return nil, bad("黑名单规则不能包含空白字符或超过 256 个字符")
		}
		if !seen[rule] {
			seen[rule] = true
			result = append(result, rule)
		}
	}
	if len(result) > 200 {
		return nil, bad("黑名单规则不能超过 200 条")
	}
	return result, nil
}

func (a *App) toggleBlacklist(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Name string `json:"name"`
		Add  *bool  `json:"add"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if err := assertName(input.Name); err != nil {
		return nil, err
	}
	if input.Add == nil {
		return nil, bad("请选择添加或移除")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.db.Settings.AutoUpdateBlacklist
	if slices.Contains(old, input.Name) == *input.Add {
		return okResult, nil
	}
	next := slices.Clone(old)
	if *input.Add {
		if len(next) >= 200 {
			return nil, bad("黑名单规则不能超过 200 条")
		}
		next = append(next, input.Name)
	} else {
		next = slices.DeleteFunc(next, func(v string) bool { return v == input.Name })
	}
	a.db.Settings.AutoUpdateBlacklist = next
	if err := a.saveLocked(); err != nil {
		a.db.Settings.AutoUpdateBlacklist = old
		return nil, err
	}
	return okResult, nil
}

func (a *App) saveSettings(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Expected            *Settings       `json:"expected"`
		HostLabel           string          `json:"hostLabel"`
		BackupSchedule      string          `json:"backupSchedule"`
		UpdateCheckSchedule json.RawMessage `json:"updateCheckSchedule"`
		AutoUpdateSchedule  json.RawMessage `json:"autoUpdateSchedule"`
		AutoUpdateBlacklist json.RawMessage `json:"autoUpdateBlacklist"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if prev := input.Expected; prev != nil {
		s := a.db.Settings
		if prev.HostLabel != s.HostLabel || prev.BackupSchedule != s.BackupSchedule || prev.UpdateCheckSchedule != s.UpdateCheckSchedule || prev.AutoUpdateSchedule != s.AutoUpdateSchedule || !slices.Equal(prev.AutoUpdateBlacklist, s.AutoUpdateBlacklist) {
			return nil, fail("设置已在其他页面更改。请撤销本页改动并根据最新设置重新编辑。", http.StatusConflict)
		}
	}
	update := a.db.Settings.UpdateCheckSchedule
	if len(input.UpdateCheckSchedule) != 0 {
		value, err := defaultString(input.UpdateCheckSchedule)
		if err != nil {
			return nil, bad("设置不合法")
		}
		update = value
	}
	autoUpdate := a.db.Settings.AutoUpdateSchedule
	if len(input.AutoUpdateSchedule) != 0 {
		value, err := defaultString(input.AutoUpdateSchedule)
		if err != nil {
			return nil, bad("设置不合法")
		}
		autoUpdate = value
	}
	blacklist := slices.Clone(a.db.Settings.AutoUpdateBlacklist)
	if len(input.AutoUpdateBlacklist) != 0 {
		items, err := normalizeBlacklist(input.AutoUpdateBlacklist)
		if err != nil {
			return nil, err
		}
		blacklist = items
	}
	backup, err := normalizeSchedule(input.BackupSchedule)
	if err != nil {
		return nil, err
	}
	update, err = normalizeSchedule(update)
	if err != nil {
		return nil, err
	}
	autoUpdate, err = normalizeSchedule(autoUpdate)
	if err != nil {
		return nil, err
	}
	if textLen(input.HostLabel) < 1 || textLen(input.HostLabel) > 64 {
		return nil, bad("设置不合法")
	}
	old := a.db.Settings
	a.db.Settings.HostLabel = input.HostLabel
	a.db.Settings.BackupSchedule = backup
	a.db.Settings.UpdateCheckSchedule = update
	a.db.Settings.AutoUpdateSchedule = autoUpdate
	a.db.Settings.AutoUpdateBlacklist = blacklist
	if err := a.saveLocked(); err != nil {
		a.db.Settings = old
		return nil, err
	}
	before := []string{old.AutoUpdateSchedule, old.UpdateCheckSchedule, old.BackupSchedule}
	after := []string{autoUpdate, update, backup}
	for i := range before {
		if before[i] != after[i] {
			a.pendingSchedules[i] = scheduledRun{}
		}
	}
	return okResult, nil
}

func (a *App) terminal(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Command string `json:"command"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	args, err := parseCommand(input.Command)
	if err != nil {
		return nil, err
	}
	if err := streamingCommand(args); err != nil {
		return nil, err
	}
	t, err := a.submitTask("Docker CLI · "+strings.Join(args[:min(3, len(args))], " "), func(ctx context.Context, out func(string)) error {
		if !a.opts.Demo {
			_, err := a.engine.exec(ctx, args, RunOptions{OnOutput: out, Timeout: 15 * time.Minute})
			return err
		}
		out("$ docker " + strings.Join(args, " ") + "\n\n")
		a.mu.Lock()
		containers := cloneContainers(a.db.Demo.Containers)
		a.mu.Unlock()
		if args[0] == "ps" {
			outText := "CONTAINER ID       NAME                           STATUS\n"
			for _, c := range containers {
				outText += fmt.Sprintf("%-19s%-31s%s\n", c.ID[:min(16, len(c.ID))], c.Name, c.Status)
			}
			out(outText)
		} else {
			message := "演示模式不会执行真实命令。连接 Docker 后，命令将以管理员权限运行。\n"
			if args[0] == "version" {
				message = "Docker Engine 27.5.1 · Compose v2.32.4\n"
			}
			out(message)
		}
		return nil
	}, true)
	return result(202, t), err
}

func (a *App) static(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api") {
		writeError(w, fail("接口不存在", 404))
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		http.NotFound(w, r)
		return
	}
	if a.opts.StaticFS == nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if _, err := fs.Stat(a.opts.StaticFS, name); err != nil {
		name = "index.html"
	}
	if _, err := fs.Stat(a.opts.StaticFS, name); err != nil {
		http.NotFound(w, r)
		return
	}
	if name == "index.html" {
		b, err := fs.ReadFile(a.opts.StaticFS, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if r.Method != "HEAD" {
			_, _ = w.Write(b)
		}
		return
	}
	http.FileServer(http.FS(a.opts.StaticFS)).ServeHTTP(w, r)
}
