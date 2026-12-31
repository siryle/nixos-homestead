package stackpier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Project struct {
	Stack
	Directory    string
	ComposeFiles []string
	EnvFiles     []string
	External     bool
}

type inspectedContainer struct {
	ID      string `json:"Id"`
	Image   string
	Created string
	Config  struct {
		Image  string
		Labels map[string]string
	}
	Mounts []Mount
}

type sample struct {
	value           []containerStat
	at, attemptedAt time.Time
	pending         bool
	recheck         bool
	err             string
}
type collection struct {
	done chan struct{}
	err  error
}
type Engine struct {
	StacksDir                   string
	DockerConfig                string
	DockerContext               string
	Run                         Runner
	OnAlert                     func(event, severity, dedupKey, title, body string)
	ctx                         context.Context
	cancel                      context.CancelFunc
	mu                          sync.Mutex
	wg                          sync.WaitGroup
	clock                       func() time.Time
	cache                       *Snapshot
	at                          time.Time
	generation, cacheGeneration uint64
	pending                     *collection
	lastAttempt                 time.Time
	lastError                   string
	samples                     map[string]*sample
	timings                     map[string]float64
	httpClient                  *http.Client
	registryScheme              string
	digestCache                 map[string]cachedManifest
	platformCache               map[string][]string
	api                         *dockerAPIClient
	localMemory                 bool
	eventsConnected             bool
	snapshotSeq                 uint64
	cachedHost                  *dockerAPIInfo
	cachedHostAt                time.Time
	projectCache                map[string]cachedProject
}

func NewEngine(stacksDir, dockerConfig string, run Runner) *Engine {
	ctx, cancel := context.WithCancel(context.Background())
	dockerContext := resolveDockerContext(dockerConfig)
	var client *http.Client
	var api *dockerAPIClient
	if run == nil {
		run = runDocker
		client = newRegistryHTTPClient()
		api = newDockerAPIClient(dockerContext)
	}
	host := strings.TrimSpace(os.Getenv("DOCKER_HOST"))
	localMemory := dockerContext == "default" && host == "" || dockerContext == "" && host == "unix:///var/run/docker.sock"
	e := &Engine{localMemory: localMemory, StacksDir: stacksDir, DockerConfig: dockerConfig, DockerContext: dockerContext, Run: run, ctx: ctx, cancel: cancel, clock: time.Now,
		samples: map[string]*sample{"stats": {}}, timings: map[string]float64{},
		httpClient: client, digestCache: map[string]cachedManifest{}, platformCache: map[string][]string{},
		api: api, projectCache: map[string]cachedProject{}}
	if api != nil {
		e.wg.Add(1)
		go e.watchEvents()
	}
	return e
}
func (e *Engine) Close() {
	e.mu.Lock()
	e.cancel()
	api := e.api
	e.mu.Unlock()
	e.wg.Wait()
	if api != nil {
		api.close()
	}
}
func (e *Engine) emitAlert(event, severity, dedupKey, title, body string) {
	if e.OnAlert != nil {
		e.OnAlert(event, severity, dedupKey, title, body)
	}
}

func (e *Engine) Invalidate() { e.mu.Lock(); e.generation++; e.snapshotSeq++; e.mu.Unlock() }

func (e *Engine) exec(ctx context.Context, args []string, opts RunOptions) (string, error) {
	if opts.DockerConfig == "" && e.DockerConfig != "" {
		opts.DockerConfig = e.DockerConfig
	}
	opts.DockerContext = e.DockerContext
	return e.Run(ctx, args, opts)
}

func resolveDockerContext(configDir string) string {
	if name := os.Getenv("DOCKER_CONTEXT"); name != "" {
		return name
	}
	if os.Getenv("DOCKER_HOST") != "" {
		return ""
	}
	var config struct {
		CurrentContext string `json:"currentContext"`
	}
	if err := load(filepath.Join(configDir, "config.json"), &config); err != nil {
		return ""
	}
	if config.CurrentContext != "" {
		return config.CurrentContext
	}
	return "default"
}

func (e *Engine) read(ctx context.Context, args []string, timeout time.Duration) (string, error) {
	started := time.Now()
	result, err := e.exec(ctx, args, RunOptions{Timeout: timeout, FullOutput: true})
	name := args[0]
	if slices.Contains([]string{"network", "image", "volume", "system"}, name) && len(args) > 1 {
		name += "_" + args[1]
	}
	e.mu.Lock()
	e.timings[name] = float64(time.Since(started).Microseconds()) / 1000
	e.mu.Unlock()
	return result, err
}
func (e *Engine) Timings() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	keys := make([]string, 0, len(e.timings))
	for k := range e.timings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf(`docker_%s;dur=%.1f;desc="Last collection"`, k, e.timings[k]))
	}
	return strings.Join(parts, ", ")
}

func parseLines[T any](text string) ([]T, error) {
	result := []T{}
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var value T
		if err := json.Unmarshal([]byte(line), &value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

func (e *Engine) RefreshSamples() {
	e.refreshSamples(false)
}

func (e *Engine) RefreshSamplesForce() {
	e.refreshSamples(true)
}

const carriedContainerStatTTL = 30 * time.Second

func mergeContainerStats(prev, next []containerStat, activeIDs []string, now time.Time) []containerStat {
	for i := range next {
		if next[i].At.IsZero() {
			next[i].At = now
		}
	}
	if len(activeIDs) == 0 {
		return next
	}
	out := make([]containerStat, 0, max(len(next), len(activeIDs)))
	out = append(out, next...)
	matched := func(list []containerStat, fullID string) (containerStat, bool) {
		for _, item := range list {
			if item.ID != "" && (item.ID == fullID || strings.HasPrefix(fullID, item.ID)) {
				return item, true
			}
		}
		return containerStat{}, false
	}
	for _, id := range activeIDs {
		if _, ok := matched(next, id); ok {
			continue
		}
		if old, ok := matched(prev, id); ok {
			if old.At.IsZero() || now.Sub(old.At) <= carriedContainerStatTTL {
				out = append(out, old)
			}
		}
	}
	return out
}

func (e *Engine) refreshSamples(force bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil {
		return
	}
	for _, def := range []struct {
		key          string
		args         []string
		ttl, timeout time.Duration
	}{
		{"stats", []string{"stats", "--no-stream", "--format", "{{json .}}"}, 5 * time.Second, 10 * time.Second},
	} {
		s := e.samples[def.key]
		ttl := def.ttl
		if s.err != "" {
			ttl = 5 * time.Second
		}
		if s.pending {
			if force {
				s.recheck = true
			}
			continue
		}
		if !force && !s.attemptedAt.IsZero() && e.clock().Sub(s.attemptedAt) < ttl {
			continue
		}
		s.pending = true
		s.recheck = false
		s.attemptedAt = e.clock()
		useCache := !force && e.cache != nil && e.cacheGeneration == e.generation
		cached := e.cache
		api := e.api
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			var values []containerStat
			var activeIDs []string
			var err error
			if api != nil {
				started := time.Now()
				if useCache && cached != nil {
					for _, c := range cached.Containers {
						if c.State == "running" || c.State == "paused" {
							activeIDs = append(activeIDs, c.ID)
						}
					}
				} else {
					var list []dockerAPIContainer
					list, err = api.containers(e.ctx)
					if err == nil {
						for _, c := range list {
							if c.State == "running" || c.State == "paused" {
								activeIDs = append(activeIDs, c.ID)
							}
						}
					}
				}
				if err == nil {
					values, err = api.containerStats(e.ctx, activeIDs)
				}
				e.recordTiming("stats", started)
			}
			if api == nil || err != nil {
				var text string
				text, err = e.read(e.ctx, def.args, def.timeout)
				if err == nil {
					var raw []map[string]string
					raw, err = parseLines[map[string]string](text)
					if err == nil {
						values = make([]containerStat, 0, len(raw))
						for _, row := range raw {
							id := row["ID"]
							if id == "" {
								id = row["Container"]
							}
							st := containerStat{ID: id}
							if numberPattern.MatchString(row["CPUPerc"]) {
								st.CPU = number(row["CPUPerc"])
								st.HasCPU = true
							}
							if numberPattern.MatchString(row["MemUsage"]) {
								st.MemMB = bytes(strings.Split(row["MemUsage"], "/")[0]) / (1024 * 1024)
								st.HasMemMB = true
							}
							values = append(values, st)
						}
					}
				}
			}
			e.mu.Lock()
			now := e.clock()
			if err != nil {
				s.err = err.Error()
			} else {
				s.value = mergeContainerStats(s.value, values, activeIDs, now)
				s.at = now
				s.err = ""
			}
			e.snapshotSeq++
			s.pending = false
			recheck := s.recheck
			s.recheck = false
			e.mu.Unlock()
			if recheck {
				e.refreshSamples(true)
			}
		}()
	}
}

func sumContainers(items []Container, field string) *float64 {
	var total float64
	for _, c := range items {
		value := c.CPU
		if field == "memory" {
			value = c.Memory
		}
		if value == nil {
			return nil
		}
		total += *value
	}
	return &total
}

func (e *Engine) withSamplesLocked(data Snapshot) Snapshot {
	data = cloneSnapshot(data)
	stats := e.samples["stats"]
	for i := range data.Containers {
		c := &data.Containers[i]
		var stat *containerStat
		for j := range stats.value {
			id := stats.value[j].ID
			if id != "" && strings.HasPrefix(c.ID, id) {
				stat = &stats.value[j]
				break
			}
		}
		c.CPU, c.Memory = nil, nil
		switch c.State {
		case "running":
			if stat != nil && stat.HasCPU {
				c.CPU = ptr(stat.CPU)
			}
			if stat != nil && stat.HasMemMB {
				c.Memory = ptr(stat.MemMB)
			}
		case "paused":
			c.CPU = ptr(0.0)
			if stat != nil && stat.HasMemMB {
				c.Memory = ptr(stat.MemMB)
			}
		default:
			// restarting and removing are absent from docker stats. A nil sample would blank the host total.
			c.CPU, c.Memory = ptr(0.0), ptr(0.0)
		}
	}
	for i := range data.Stacks {
		var children []Container
		for _, c := range data.Containers {
			if c.Stack == data.Stacks[i].Name {
				children = append(children, c)
			}
		}
		data.Stacks[i].CPU, data.Stacks[i].Memory = sumContainers(children, "cpu"), sumContainers(children, "memory")
	}
	data.Info.CPU = sumContainers(data.Containers, "cpu")
	if data.Info.CPU != nil {
		*data.Info.CPU /= float64(max(1, data.Info.CPUs))
	}
	data.Info.UsedMemory = nil
	if e.localMemory {
		data.Info.UsedMemory = hostUsedMemory()
	}
	data.Sampling = map[string]Sampling{}
	for key, s := range e.samples {
		var at *string
		if !s.at.IsZero() {
			at = ptr(timestamp(s.at))
		}
		data.Sampling[key] = Sampling{at, s.pending, optional(s.err)}
	}
	return data
}

// A collection belongs to a generation. An operation invalidates it before it can publish stale resources.
func (e *Engine) startLocked() *collection {
	if e.pending != nil {
		return e.pending
	}
	p := &collection{done: make(chan struct{})}
	e.pending = p
	e.lastAttempt = e.clock()
	generation := e.generation
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		data, err := e.collect(e.ctx)
		e.mu.Lock()
		defer e.mu.Unlock()
		p.err = err
		if err != nil {
			e.lastError = err.Error()
		} else {
			if generation == e.generation {
				e.cache = &data
				e.cacheGeneration = generation
				e.at = e.clock()
				e.snapshotSeq++
			}
			e.lastError = ""
		}
		e.pending = nil
		close(p.done)
	}()
	return p
}

func (e *Engine) stateTTL() time.Duration {
	if e.eventsConnected {
		return 15 * time.Second
	}
	return 10 * time.Second
}

func (e *Engine) Snapshot(ctx context.Context, force bool) (Snapshot, error) {
	for {
		e.mu.Lock()
		if e.ctx.Err() != nil {
			e.mu.Unlock()
			return Snapshot{}, e.ctx.Err()
		}
		if !force && e.cache != nil && e.cacheGeneration == e.generation && e.clock().Sub(e.at) < e.stateTTL() {
			data := e.withSamplesLocked(*e.cache)
			e.mu.Unlock()
			return data, nil
		}
		p := e.startLocked()
		e.mu.Unlock()
		select {
		case <-ctx.Done():
			return Snapshot{}, ctx.Err()
		case <-p.done:
		}
		if p.err != nil {
			return Snapshot{}, p.err
		}
		force = false
	}
}

func (e *Engine) ReadState(ctx context.Context) (Snapshot, error) {
	e.RefreshSamples()
	e.mu.Lock()
	if e.cache == nil {
		e.mu.Unlock()
		if _, err := e.Snapshot(ctx, false); err != nil {
			return Snapshot{}, err
		}
		e.mu.Lock()
	}
	expired := e.cacheGeneration != e.generation || e.clock().Sub(e.at) >= e.stateTTL()
	if expired && e.ctx.Err() == nil && (e.lastError == "" || e.clock().Sub(e.lastAttempt) >= 3*time.Second) {
		e.startLocked()
	}
	result := e.withSamplesLocked(*e.cache)
	note := e.lastError
	if note == "" {
		note = result.Info.Error
	}
	result.Freshness = &Freshness{timestamp(e.at), expired, e.pending != nil, optional(note)}
	e.mu.Unlock()
	return result, nil
}

type projectError struct{ problems []string }

func (e projectError) Error() string { return strings.Join(e.problems, "；") }

func projectFailure(err error, name string) (string, bool) {
	var problems projectError
	if !errors.As(err, &problems) {
		return "", false
	}
	prefix := name + ": "
	for _, item := range problems.problems {
		if strings.HasPrefix(item, prefix) {
			return item, true
		}
	}
	return "", false
}

func readManagedProject(root, name string) (*Project, error) {
	folder, err := stackPath(root, name)
	if err != nil {
		return nil, err
	}
	if _, err := hasComposeOverride(folder); err != nil {
		return nil, err
	}
	for _, file := range composeFiles {
		source, err := readLimited(filepath.Join(folder, file), maxComposeBytes)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		meta := struct{ Description, Icon, Color, UpdatedAt string }{}
		_ = load(filepath.Join(folder, ".stackpier.json"), &meta)
		if meta.Icon == "" {
			meta.Icon = "layers"
		}
		if meta.Color == "" {
			meta.Color = "#4385df"
		}
		if meta.UpdatedAt == "" {
			info, err := os.Stat(filepath.Join(folder, file))
			if err != nil {
				return nil, err
			}
			meta.UpdatedAt = timestamp(info.ModTime())
		}
		project, err := projectWithImagePins(Project{Stack: Stack{ID: name, Name: name, ComposeFile: filepath.Join(folder, file), Compose: string(source),
			Description: meta.Description, Icon: meta.Icon, Color: meta.Color, UpdatedAt: meta.UpdatedAt, Managed: true, Ports: []string{}, Images: []string{}}})
		return &project, err
	}
	return nil, nil
}

func (e *Engine) Projects() ([]Project, error) {
	return e.listProjects(e.readManagedProjectCached)
}

func (e *Engine) listProjects(read func(string) (*Project, error)) ([]Project, error) {
	entries, err := os.ReadDir(e.StacksDir)
	if err != nil {
		return nil, err
	}
	projects := []Project{}
	var problems []string
	seen := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if !namePattern.MatchString(name) {
			continue
		}
		seen[name] = true
		if !entry.IsDir() {
			info, infoErr := entry.Info()
			if infoErr != nil {
				problems = append(problems, name+": "+infoErr.Error())
				continue
			}
			if info.Mode()&os.ModeSymlink == 0 {
				continue
			}
		}
		project, readErr := read(name)
		if readErr != nil {
			problems = append(problems, name+": "+readErr.Error())
			continue
		}
		if project != nil {
			projects = append(projects, *project)
		}
	}
	e.mu.Lock()
	for name := range e.projectCache {
		if !seen[name] {
			delete(e.projectCache, name)
		}
	}
	e.mu.Unlock()
	if len(problems) > 0 {
		return projects, projectError{problems}
	}
	return projects, nil
}

func (e *Engine) collect(ctx context.Context) (Snapshot, error) {
	if e.api != nil {
		data, apiErr := e.collectViaAPI(ctx)
		if apiErr == nil {
			return data, nil
		}
		if ctx.Err() != nil {
			return Snapshot{}, ctx.Err()
		}
		// The CLI resolves Docker's host/context and API compatibility itself.
		// A failed direct read must not hide resources the host CLI can list.
		data, cliErr := e.collectViaCLI(ctx)
		if cliErr != nil {
			return Snapshot{}, fmt.Errorf("Docker API 采集失败：%v；Docker CLI 采集失败：%w", apiErr, cliErr)
		}
		warning := "Docker API 采集失败，已通过 Docker CLI 读取：" + apiErr.Error()
		if data.Info.Error != "" {
			warning += "；" + data.Info.Error
		}
		data.Info.Error = warning
		return data, nil
	}
	return e.collectViaCLI(ctx)
}

func (e *Engine) collectViaCLI(ctx context.Context) (Snapshot, error) {
	defs := [][]string{
		{"info", "--format", "{{json .}}"}, {"ps", "-a", "--no-trunc", "--format", "{{json .}}"},
		{"image", "ls", "--no-trunc", "--format", "{{json .}}"}, {"volume", "ls", "--format", "{{json .}}"}, {"network", "ls", "--no-trunc", "--format", "{{json .}}"},
	}
	results := make([]string, len(defs))
	errs := make([]error, len(defs))
	var projects []Project
	var projectErr error
	var wg sync.WaitGroup
	for i, args := range defs {
		wg.Add(1)
		go func() { defer wg.Done(); results[i], errs[i] = e.read(ctx, args, 5*time.Second) }()
	}
	wg.Add(1)
	go func() { defer wg.Done(); projects, projectErr = e.Projects() }()
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return Snapshot{}, err
		}
	}
	host := struct {
		Name, ServerVersion, OperatingSystem, Architecture string
		NCPU                                               int
		MemTotal                                           float64
	}{}
	if err := json.Unmarshal([]byte(results[0]), &host); err != nil {
		return Snapshot{}, err
	}
	containers, err := parseLines[struct{ ID, Names, Image, State, Status, Ports string }](results[1])
	if err != nil {
		return Snapshot{}, err
	}
	inspected := []inspectedContainer{}
	if len(containers) > 0 {
		args := []string{"inspect"}
		for _, c := range containers {
			if err := assertResource(c.ID); err != nil {
				return Snapshot{}, err
			}
			args = append(args, c.ID)
		}
		text, err := e.read(ctx, args, 5*time.Second)
		if err != nil {
			return Snapshot{}, err
		}
		if err = json.Unmarshal([]byte(text), &inspected); err != nil {
			return Snapshot{}, err
		}
	}
	details := map[string]inspectedContainer{}
	for _, d := range inspected {
		details[d.ID] = d
	}
	data := emptySnapshot()
	data.Info = Info{Name: host.Name, Version: host.ServerVersion, OS: host.OperatingSystem, Arch: host.Architecture, CPUs: host.NCPU, TotalMemory: host.MemTotal, Connected: true}
	for _, c := range containers {
		d := details[c.ID]
		image := d.Config.Image
		if image == "" {
			image = c.Image
		}
		if original := d.Config.Labels[originalImageLabel]; original != "" && strings.HasPrefix(image, "sha256:") {
			image = original
		}
		data.Containers = append(data.Containers, Container{ID: c.ID, Name: c.Names, Image: image, Stack: d.Config.Labels["com.docker.compose.project"], Service: d.Config.Labels["com.docker.compose.service"], OneOff: strings.EqualFold(d.Config.Labels["com.docker.compose.oneoff"], "true"), State: c.State, Status: c.Status, Ports: c.Ports, ImageID: d.Image, Mounts: d.Mounts})
	}
	images, err := parseLines[struct{ ID, Repository, Tag, Size, CreatedAt string }](results[2])
	if err != nil {
		return Snapshot{}, err
	}
	seen := map[string]bool{}
	for _, i := range images {
		key := i.ID + "\x00" + i.Repository + "\x00" + i.Tag
		if seen[key] {
			continue
		}
		seen[key] = true
		inUse := slices.ContainsFunc(data.Containers, func(c Container) bool { return c.ImageID == i.ID })
		data.Images = append(data.Images, Image{i.ID, i.Repository, i.Tag, bytes(i.Size), i.CreatedAt, inUse})
	}
	e.buildStacks(ctx, &data, projects, projectErr, inspected)
	networks, err := parseLines[struct{ ID, Name, Driver, Scope string }](results[4])
	if err != nil {
		return Snapshot{}, err
	}
	if len(networks) > 0 {
		args := []string{"network", "inspect"}
		for _, n := range networks {
			if err := assertResource(n.ID); err != nil {
				return Snapshot{}, err
			}
			args = append(args, n.ID)
		}
		text, err := e.read(ctx, args, 5*time.Second)
		if err != nil {
			return Snapshot{}, err
		}
		var details []struct {
			ID      string `json:"Id"`
			Options map[string]string
			IPAM    struct {
				Config []struct {
					Subnet  string
					Gateway string
					IPRange string
				}
			}
			Containers map[string]json.RawMessage
		}
		if err = json.Unmarshal([]byte(text), &details); err != nil {
			return Snapshot{}, err
		}
		for _, n := range networks {
			item := Network{ID: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope, Subnet: "—"}
			for _, d := range details {
				if d.ID != n.ID {
					continue
				}
				item.Parent = d.Options["parent"]
				subnets, gateways, ranges := []string{}, []string{}, []string{}
				for _, c := range d.IPAM.Config {
					if c.Subnet != "" {
						subnets = append(subnets, c.Subnet)
					}
					if c.Gateway != "" {
						gateways = append(gateways, c.Gateway)
					}
					if c.IPRange != "" {
						ranges = append(ranges, c.IPRange)
					}
				}
				if len(subnets) > 0 {
					item.Subnet = strings.Join(subnets, ", ")
				}
				if len(gateways) > 0 {
					item.Gateway = strings.Join(gateways, ", ")
				}
				if len(ranges) > 0 {
					item.IPRange = strings.Join(ranges, ", ")
				}
				item.Containers = len(d.Containers)
			}
			data.Networks = append(data.Networks, item)
		}
	}
	volumes, err := parseLines[struct{ Name, Driver string }](results[3])
	if err != nil {
		return Snapshot{}, err
	}
	for _, v := range volumes {
		inUse := slices.ContainsFunc(data.Containers, func(c Container) bool {
			return slices.ContainsFunc(c.Mounts, func(m Mount) bool { return m.Type == "volume" && m.Name == v.Name })
		})
		data.Volumes = append(data.Volumes, Volume{Name: v.Name, Driver: v.Driver, InUse: inUse})
	}
	if projectErr != nil {
		data.Info.Error = projectErr.Error()
	}
	return data, nil
}

func stackStatus(count, running int) string {
	if count == 0 {
		return "inactive"
	}
	if running == count {
		return "running"
	}
	if running > 0 {
		return "partial"
	}
	return "stopped"
}

func (e *Engine) externalProject(ctx context.Context, name string, inspected []inspectedContainer) (Project, error) {
	if err := assertName(name); err != nil {
		return Project{}, err
	}
	if inspected == nil {
		text, err := e.exec(ctx, []string{"ps", "-a", "--filter", "label=com.docker.compose.project=" + name, "--format", "{{.ID}}"}, RunOptions{FullOutput: true})
		if err != nil {
			return Project{}, err
		}
		ids := strings.Fields(text)
		if len(ids) > 0 {
			for _, id := range ids {
				if err := assertResource(id); err != nil {
					return Project{}, err
				}
			}
			text, err = e.exec(ctx, append([]string{"inspect"}, ids...), RunOptions{FullOutput: true})
			if err != nil {
				return Project{}, err
			}
			if err = json.Unmarshal([]byte(text), &inspected); err != nil {
				return Project{}, err
			}
		}
	}
	prefix := "com.docker.compose.project."
	var labels map[string]string
	for _, c := range inspected {
		l := c.Config.Labels
		if l["com.docker.compose.project"] != name || l[prefix+"config_files"] == "" || l[prefix+"working_dir"] == "" {
			continue
		}
		if labels == nil {
			labels = l
			continue
		}
		for _, key := range []string{"working_dir", "config_files", "environment_file"} {
			if labels[prefix+key] != l[prefix+key] {
				return Project{}, errors.New("容器记录的 Compose 配置路径不一致，请核实并导入配置")
			}
		}
	}
	if labels == nil {
		return Project{}, errors.New("未找到原始 Compose 路径，请导入配置后升级")
	}
	dir := labels[prefix+"working_dir"]
	if !filepath.IsAbs(dir) {
		return Project{}, errors.New("Compose 工作目录不是绝对路径，请导入配置")
	}
	resolve := func(value string) []string {
		result := []string{}
		if value == "" {
			return result
		}
		for _, file := range strings.Split(value, ",") {
			if !filepath.IsAbs(file) {
				file = filepath.Join(dir, file)
			}
			result = append(result, filepath.Clean(file))
		}
		return result
	}
	files, env := resolve(labels[prefix+"config_files"]), resolve(labels[prefix+"environment_file"])
	for _, file := range append(slices.Clone(files), env...) {
		limit := maxComposeBytes
		if slices.Contains(env, file) {
			limit = maxEnvBytes
		}
		info, err := os.Lstat(file)
		if err == nil && !info.Mode().IsRegular() {
			err = errors.New("不是普通文件")
		}
		if err == nil && info.Size() > limit {
			err = fmt.Errorf("超过 %d KB", limit/1000)
		}
		if err == nil {
			_, err = os.ReadFile(file)
		}
		if err != nil {
			return Project{}, fmt.Errorf("无法读取原始配置 %s，请将原目录以相同绝对路径挂载到 StackPier，或导入配置", file)
		}
	}
	return projectWithImagePins(Project{Stack: Stack{Name: name, ComposeFile: files[0]}, Directory: dir, ComposeFiles: files, EnvFiles: env, External: true})
}

func (e *Engine) ResolveProject(ctx context.Context, name string) (Project, error) {
	if err := assertName(name); err != nil {
		return Project{}, err
	}
	projects, err := e.Projects()
	if projects == nil {
		return Project{}, err
	}
	for _, p := range projects {
		if p.Name == name {
			state, err := e.Snapshot(ctx, true)
			if err != nil {
				return Project{}, err
			}
			for _, s := range state.Stacks {
				if s.Name == name && s.UpdateError != "" {
					return Project{}, errors.New(s.UpdateError)
				}
			}
			return p, nil
		}
	}
	if message, ok := projectFailure(err, name); ok {
		return Project{}, errors.New(message)
	}
	return e.externalProject(ctx, name, nil)
}
func (e *Engine) Compose(ctx context.Context, name string, args []string, opts RunOptions, resolved *Project) (string, error) {
	var p Project
	var err error
	if resolved != nil {
		p = *resolved
	} else {
		p, err = e.ResolveProject(ctx, name)
		if err != nil {
			return "", err
		}
	}
	dir := p.Directory
	if dir == "" {
		dir = filepath.Dir(p.ComposeFile)
	}
	files := p.ComposeFiles
	if len(files) == 0 {
		files = []string{p.ComposeFile}
	}
	cmd := []string{"compose", "--project-directory", dir, "-p", name}
	for _, file := range files {
		cmd = append(cmd, "-f", file)
	}
	for _, file := range p.EnvFiles {
		cmd = append(cmd, "--env-file", file)
	}
	return e.exec(ctx, append(cmd, args...), opts)
}

var errLocalImage = errors.New("本地镜像不检查远端更新")

func isLocalOnlyImage(locals []localImageInfo, strict bool) bool {
	if len(locals) == 0 {
		return false
	}
	for _, local := range locals {
		// docker compose build stamps com.docker.compose.project onto image config labels;
		// pulled registry images do not carry this label (even under containerd image store).
		if strings.TrimSpace(local.Config.Labels["com.docker.compose.project"]) != "" {
			continue
		}
		if local.RepoDigests == nil {
			if !strict {
				return false
			}
		} else if len(local.RepoDigests) > 0 {
			return false
		}
	}
	return true
}

func (e *Engine) CheckUpdates(ctx context.Context, out func(string)) (Updates, error) {
	state, err := e.Snapshot(ctx, false)
	result := Updates{Updates: map[string]bool{}, Errors: map[string]string{}, CheckedAt: ptr(now())}
	if err != nil {
		return result, err
	}
	buildServices := map[string]bool{}
	for _, s := range state.Stacks {
		if s.Compose == "" {
			continue
		}
		if cfg, cfgErr := validateCompose(s.Compose); cfgErr == nil {
			for svcName, svc := range cfg.Services {
				pullPolicy, _ := svc["pull_policy"].(string)
				if svc["build"] != nil || strings.EqualFold(strings.TrimSpace(pullPolicy), "never") {
					buildServices[s.Name+"\x00"+svcName] = true
				}
			}
		}
	}
	images := []string{}
	skippedLocal := map[string]bool{}
	for _, c := range state.Containers {
		if c.Image == "" || c.Image == "<none>" || c.Image == "local-build" || strings.HasPrefix(c.Image, "sha256:") || strings.Contains(c.Image, "@sha256:") {
			continue
		}
		if isBareImageTagLocal(c.Image) {
			if !skippedLocal[c.Image] {
				skippedLocal[c.Image] = true
				out(c.Image + ": 本地镜像，已跳过检查\n")
			}
			continue
		}
		if c.Stack != "" && c.Service != "" && buildServices[c.Stack+"\x00"+c.Service] {
			if !skippedLocal[c.Image] {
				skippedLocal[c.Image] = true
				out(c.Image + ": 本地构建镜像，已跳过检查\n")
			}
			continue
		}
		if slices.Contains(images, c.Image) {
			continue
		}
		images = append(images, c.Image)
	}
	if len(images) == 0 {
		return result, nil
	}
	var mu sync.Mutex
	var rateLimited bool
	safeOut := func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		out(msg)
	}
	checkOne := func(checkCtx context.Context, image string) bool {
		safeOut("检查 " + image + "\n")
		available, err := e.checkImage(checkCtx, image, state.Containers)
		mu.Lock()
		defer mu.Unlock()
		if errors.Is(err, errLocalImage) {
			out(image + ": 本地镜像，已跳过检查\n")
			return false
		}
		if err != nil {
			if rateLimited && checkCtx.Err() != nil {
				return false
			}
			result.Errors[image] = err.Error()
			out(image + ": 检查失败 " + err.Error() + "\n")
			if isRegistryRateLimitError(err.Error()) {
				if !rateLimited {
					rateLimited = true
					out("已触发镜像仓库拉取频率限制，已提前终止本轮剩余镜像检查，避免继续消耗配额。\n")
				}
				return true
			}
			return false
		}
		result.Updates[image] = available
		message := "已是最新"
		if available {
			message = "有新镜像"
		}
		out(image + ": " + message + "\n")
		return false
	}

	// Probe the first image before fanning out so an immediate rate-limit trips without extra calls.
	if checkOne(ctx, images[0]) || len(images) == 1 {
		return result, nil
	}
	checkCtx, cancelCheck := context.WithCancel(ctx)
	defer cancelCheck()
	workers := min(4, len(images)-1)
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for image := range jobs {
				if checkCtx.Err() != nil {
					return
				}
				if checkOne(checkCtx, image) {
					cancelCheck()
					return
				}
			}
		}()
	}
	for _, image := range images[1:] {
		select {
		case <-checkCtx.Done():
		case jobs <- image:
		}
		if checkCtx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	return result, nil
}
func (e *Engine) checkImage(ctx context.Context, image string, containers []Container) (bool, error) {
	if isBareImageTagLocal(image) {
		return false, errLocalImage
	}
	locals := []localImageInfo{}
	seen := map[string]bool{}
	for _, c := range containers {
		if c.Image != image {
			continue
		}
		ref := c.ImageID
		if ref == "" {
			ref = image
		}
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if e.api != nil {
			item, apiErr := e.api.inspectImage(ctx, ref)
			if apiErr != nil {
				return false, apiErr
			}
			locals = append(locals, item)
			continue
		}
		text, err := e.exec(ctx, []string{"image", "inspect", ref}, RunOptions{FullOutput: true})
		if err != nil {
			return false, err
		}
		var items []localImageInfo
		if err = json.Unmarshal([]byte(text), &items); err != nil {
			return false, err
		}
		if len(items) == 0 {
			return false, errors.New("无法读取本地镜像")
		}
		locals = append(locals, items[0])
	}
	if isLocalOnlyImage(locals, e.httpClient != nil || e.api != nil) {
		return false, errLocalImage
	}
	var headDigest string
	if e.httpClient != nil {
		digest, etag, cacheHit, headErr := e.headManifestDigest(ctx, image)
		if headErr != nil {
			if isRegistryRateLimitError(headErr.Error()) {
				return false, headErr
			}
			if isBareDockerHubImage(image) && isRegistryMissingOrDenied(headErr.Error()) {
				return false, errLocalImage
			}
		} else if digest != "" {
			headDigest = digest
			if !cacheHit {
				e.mu.Lock()
				if e.digestCache == nil {
					e.digestCache = map[string]cachedManifest{}
				}
				e.digestCache[image] = cachedManifest{etag: etag, digest: digest}
				e.mu.Unlock()
			}
			allMatched := len(locals) > 0
			for _, local := range locals {
				if !local.matchesDigest(digest) {
					allMatched = false
					break
				}
			}
			if allMatched {
				return false, nil
			}
			e.mu.Lock()
			allCached := len(locals) > 0
			cachedUpdate := false
			for _, local := range locals {
				digests, ok := e.platformCache[platformCacheKey(digest, local)]
				if !ok || len(digests) == 0 {
					allCached = false
					break
				}
				matched := false
				for _, d := range digests {
					if local.matchesDigest(d) {
						matched = true
						break
					}
				}
				if !matched {
					cachedUpdate = true
				}
			}
			e.mu.Unlock()
			if allCached {
				return cachedUpdate, nil
			}
		}
	}
	text, err := e.exec(ctx, []string{"manifest", "inspect", "--verbose", image}, RunOptions{Timeout: time.Minute, FullOutput: true})
	if err != nil {
		if isBareDockerHubImage(image) && isRegistryMissingOrDenied(err.Error()) {
			return false, errLocalImage
		}
		return false, err
	}
	type manifest struct {
		Descriptor struct {
			Digest   string                                     `json:"digest"`
			Platform struct{ Architecture, OS, Variant string } `json:"platform"`
		} `json:"Descriptor"`
		SchemaV2Manifest struct {
			Config struct{ Digest string } `json:"config"`
		} `json:"SchemaV2Manifest"`
		OCIManifest struct {
			Config struct{ Digest string } `json:"config"`
		} `json:"OCIManifest"`
	}
	candidates := []manifest{}
	array := strings.HasPrefix(strings.TrimSpace(text), "[")
	if array {
		err = json.Unmarshal([]byte(text), &candidates)
	} else {
		var item manifest
		err = json.Unmarshal([]byte(text), &item)
		candidates = append(candidates, item)
	}
	if err != nil {
		return false, err
	}
	hasUpdate := false
	for _, local := range locals {
		selected := []manifest{}
		for _, item := range candidates {
			platform := item.Descriptor.Platform
			if platform.Architecture != "" && platform.Architecture == local.Architecture && platform.OS == local.Os && (local.Variant == "" || platform.Variant == local.Variant) {
				selected = append(selected, item)
				break
			}
		}
		remoteBlank := len(candidates) > 0
		for _, item := range candidates {
			if item.Descriptor.Platform.Architecture != "" || item.Descriptor.Platform.OS != "" {
				remoteBlank = false
				break
			}
		}
		localBlank := local.Architecture == "" && local.Os == ""
		if len(selected) == 0 && !array && len(candidates) > 0 {
			selected = candidates[:1]
		} else if len(selected) == 0 && (localBlank || remoteBlank) {
			selected = candidates
		}
		remote := map[string]bool{}
		var resolved []string
		for _, item := range selected {
			for _, digest := range []string{item.SchemaV2Manifest.Config.Digest, item.OCIManifest.Config.Digest, item.Descriptor.Digest} {
				if digest != "" && !remote[digest] {
					remote[digest] = true
					resolved = append(resolved, digest)
				}
			}
		}
		if len(remote) == 0 {
			return false, errors.New("镜像仓库未返回可比较的平台摘要")
		}
		if headDigest != "" {
			e.mu.Lock()
			if e.platformCache == nil {
				e.platformCache = map[string][]string{}
			}
			e.platformCache[platformCacheKey(headDigest, local)] = resolved
			e.mu.Unlock()
		}
		matched := false
		for _, digest := range resolved {
			if local.matchesDigest(digest) {
				matched = true
				break
			}
		}
		if !matched {
			hasUpdate = true
		}
	}
	return hasUpdate, nil
}

// /proc/meminfo reports kB. Nil when the host has no MemAvailable, instead of summing containers.
func hostUsedMemory() *float64 {
	text, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil
	}
	return usedMemoryFrom(string(text))
}

func usedMemoryFrom(text string) *float64 {
	var total, available int64
	var sawTotal, sawAvailable bool
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSuffix(fields[0], ":") {
		case "MemTotal":
			total, sawTotal = value, true
		case "MemAvailable":
			available, sawAvailable = value, true
		}
	}
	if !sawTotal || !sawAvailable || available > total {
		return nil
	}
	used := float64(total-available) * 1024
	return &used
}
