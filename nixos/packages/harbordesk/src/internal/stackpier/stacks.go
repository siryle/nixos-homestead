package stackpier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

type stackInput struct {
	Name        string          `json:"name"`
	Compose     *string         `json:"compose"`
	Env         json.RawMessage `json:"env"`
	Description json.RawMessage `json:"description"`
}

func defaultString(value json.RawMessage) (string, error) {
	if len(value) == 0 {
		return "", nil
	}
	var s string
	if string(value) == "null" {
		return "", bad("请输入有效的文本")
	}
	err := json.Unmarshal(value, &s)
	return s, err
}
func (input stackInput) validate() (configEntry, error) {
	if input.Compose == nil {
		return configEntry{}, bad("Compose 文件不能为空")
	}
	if _, err := validateCompose(*input.Compose); err != nil {
		return configEntry{}, err
	}
	env, err := defaultString(input.Env)
	if err != nil {
		return configEntry{}, err
	}
	description, err := defaultString(input.Description)
	if err != nil {
		return configEntry{}, err
	}
	if int64(len(env)) > maxEnvBytes || textLen(description) > 300 {
		return configEntry{}, bad("环境变量或描述超出限制")
	}
	return configEntry{input.Name, description, *input.Compose, env}, nil
}
func (a *App) managedStack(name string) (Stack, error) {
	if err := assertName(name); err != nil {
		return Stack{}, err
	}
	if a.opts.Demo {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, s := range a.db.Demo.Stacks {
			if s.Name == name {
				return cloneStack(s), nil
			}
		}
	} else {
		projects, err := a.engine.Projects()
		if projects == nil {
			return Stack{}, err
		}
		for _, p := range projects {
			if p.Name != name {
				continue
			}
			folder, err := stackPath(a.stacksDir, name)
			if err != nil {
				return Stack{}, err
			}
			env, err := readEnv(folder)
			if err != nil {
				return Stack{}, err
			}
			p.Env = env
			return p.Stack, nil
		}
		if message, ok := projectFailure(err, name); ok {
			return Stack{}, errors.New(message)
		}
	}
	return Stack{}, fail("未找到可编辑的 Compose 文件，请将文件放入管理目录后扫描", 404)
}

func (a *App) stackRoutes() {
	a.handle("POST /api/stacks", a.createStack)
	a.handle("GET /api/stacks/{name}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		s, err := a.managedStack(r.PathValue("name"))
		if err != nil {
			return nil, err
		}
		return struct {
			Stack
			Compose string `json:"compose"`
			Env     string `json:"env"`
		}{s, s.Compose, s.Env}, nil
	})
	a.handle("PUT /api/stacks/{name}", a.editStack)
	a.handle("POST /api/stacks/{name}/{action}", a.stackAction)
	a.handle("GET /api/stacks/{name}/revisions", a.listStackRevisions)
	a.handle("GET /api/stacks/{name}/revisions/{id}/diff", a.diffStackRevision)
	a.handle("POST /api/stacks/{name}/revisions/{id}/rollback", a.rollbackStackRevision)
}
func (a *App) createStack(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input stackInput
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if err := assertName(input.Name); err != nil {
		return nil, err
	}
	entry, err := input.validate()
	if err != nil {
		return nil, err
	}
	unlock, err := a.lockOperations(r.Context(), false)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !a.tryClaimKey("stack:" + entry.Name) {
		return nil, fail("请等待当前任务完成后创建", 409)
	}
	defer a.releaseKey("stack:" + entry.Name)
	if a.opts.Demo {
		a.configMu.Lock()
		defer a.configMu.Unlock()
		a.mu.Lock()
		defer a.mu.Unlock()
		if slices.ContainsFunc(a.db.Demo.Stacks, func(s Stack) bool { return s.Name == entry.Name }) {
			return nil, fail("该项目名称已存在", 409)
		}
		config, _ := validateCompose(entry.Compose)
		images := []string{}
		for _, service := range config.Services {
			if image, ok := service["image"].(string); ok && image != "" {
				images = append(images, image)
			}
		}
		a.db.Demo.Stacks = append(a.db.Demo.Stacks, Stack{ID: entry.Name, Name: entry.Name, Compose: entry.Compose, Env: entry.Env, Description: entry.Description, Icon: "layers", Color: "#4385df",
			Services: len(config.Services), Status: "inactive", CPU: ptr(0.0), Memory: ptr(0.0), Ports: []string{}, Images: images, Managed: true, UpdatedAt: now(), ComposeFile: "/opt/stacks/" + entry.Name + "/compose.yaml"})
		_ = a.recordStackRevision(entry.Name, "创建应用栈", entry.Description, entry.Compose, entry.Env)
		a.eventLocked("创建应用栈", entry.Name, "success")
		return result(201, map[string]any{"ok": true, "name": entry.Name}), a.saveLocked()
	}
	folder, err := stackPath(a.stacksDir, entry.Name)
	if err != nil {
		return nil, err
	}
	a.configMu.Lock()
	if err = os.Mkdir(folder, 0700); err != nil {
		a.configMu.Unlock()
		if errors.Is(err, os.ErrExist) {
			return nil, fail("该项目目录已存在", 409)
		}
		return nil, err
	}
	if err = writeStackFiles(folder, filepath.Join(folder, "compose.yaml"), entry); err != nil {
		if removeErr := os.RemoveAll(folder); removeErr != nil {
			a.configMu.Unlock()
			return nil, fmt.Errorf("%v；清理未完成的项目目录失败：%v", err, removeErr)
		}
		a.configMu.Unlock()
		return nil, err
	}
	_ = a.recordStackRevision(entry.Name, "创建应用栈", entry.Description, entry.Compose, entry.Env)
	a.configMu.Unlock()
	a.engine.Invalidate()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.eventLocked("创建应用栈", entry.Name, "success")
	return result(201, map[string]any{"ok": true, "name": entry.Name}), a.saveLocked()
}

var saveStackFile = persistText

func writeStackFiles(folder, composeFile string, entry configEntry) error {
	meta, err := json.MarshalIndent(map[string]string{"description": entry.Description, "updatedAt": now()}, "", "  ")
	if err != nil {
		return err
	}
	files := []struct {
		path string
		data []byte
	}{
		{composeFile, []byte(entry.Compose)},
		{filepath.Join(folder, ".env"), []byte(entry.Env)},
		{filepath.Join(folder, ".stackpier.json"), meta},
	}
	pinFile := filepath.Join(folder, imagePinsFile)
	var pins imagePins
	if data, readErr := readLimited(pinFile, maxComposeBytes); readErr == nil {
		if err := json.Unmarshal(data, &pins); err != nil || pins.Services == nil {
			return errors.New("镜像版本锁定文件无效，无法安全保存配置")
		}
		previousCompose, err := os.ReadFile(composeFile)
		if err != nil {
			return err
		}
		previousEnv, err := readEnv(folder)
		if err != nil {
			return err
		}
		before, _ := validateCompose(string(previousCompose))
		after, _ := validateCompose(entry.Compose)
		for service := range pins.Services {
			oldService, newService := before.Services[service], after.Services[service]
			if previousEnv != entry.Env || oldService == nil || newService == nil ||
				!reflect.DeepEqual(oldService["image"], newService["image"]) || !reflect.DeepEqual(oldService["build"], newService["build"]) {
				delete(pins.Services, service)
			}
		}
		data, err = json.MarshalIndent(pins, "", "  ")
		if err != nil {
			return err
		}
		files = append(files, struct {
			path string
			data []byte
		}{pinFile, data})
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return readErr
	}
	type previous struct {
		path    string
		data    []byte
		existed bool
	}
	var saved []previous
	restore := func() error {
		var first error
		for i := len(saved) - 1; i >= 0; i-- {
			item := saved[i]
			var restoreErr error
			if item.existed {
				restoreErr = persistText(item.path, item.data)
			} else if restoreErr = os.Remove(item.path); errors.Is(restoreErr, os.ErrNotExist) {
				restoreErr = nil
			}
			if restoreErr != nil && first == nil {
				first = restoreErr
			}
		}
		return first
	}
	for _, file := range files {
		data, readErr := os.ReadFile(file.path)
		existed := readErr == nil
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			if restoreErr := restore(); restoreErr != nil {
				return fmt.Errorf("%w；恢复原文件失败：%v", readErr, restoreErr)
			}
			return readErr
		}
		if writeErr := saveStackFile(file.path, file.data); writeErr != nil {
			if restoreErr := restore(); restoreErr != nil {
				return fmt.Errorf("%w；恢复原文件失败：%v", writeErr, restoreErr)
			}
			return writeErr
		}
		saved = append(saved, previous{file.path, data, existed})
	}
	return nil
}
func (a *App) editStack(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input stackInput
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	name := r.PathValue("name")
	if err := assertName(name); err != nil {
		return nil, err
	}
	input.Name = name
	entry, err := input.validate()
	if err != nil {
		return nil, err
	}
	unlock, err := a.lockOperations(r.Context(), false)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if !a.tryClaimKey("stack:" + name) {
		return nil, fail("请等待当前任务完成后编辑", 409)
	}
	defer a.releaseKey("stack:" + name)
	stack, err := a.managedStack(name)
	if err != nil {
		return nil, err
	}
	if _, err = a.backupConfig("编辑前 · "+name, func(string) {}, []string{name}); err != nil {
		return nil, err
	}
	a.configMu.Lock()
	_ = a.recordStackRevision(name, "编辑前快照", stack.Description, stack.Compose, stack.Env)
	if a.opts.Demo {
		a.mu.Lock()
		for i := range a.db.Demo.Stacks {
			if a.db.Demo.Stacks[i].Name == name {
				s := &a.db.Demo.Stacks[i]
				s.Compose = entry.Compose
				s.Env = entry.Env
				s.Description = entry.Description
				s.UpdatedAt = now()
			}
		}
		a.mu.Unlock()
	} else {
		folder, err := stackPath(a.stacksDir, name)
		if err != nil {
			a.configMu.Unlock()
			return nil, err
		}
		if err = writeStackFiles(folder, stack.ComposeFile, entry); err != nil {
			a.configMu.Unlock()
			return nil, err
		}
	}
	_ = a.recordStackRevision(name, "编辑保存", entry.Description, entry.Compose, entry.Env)
	a.configMu.Unlock()
	a.engine.Invalidate()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.eventLocked("保存应用栈配置", name, "success")
	return okResult, a.saveLocked()
}
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func (a *App) stackAction(_ http.ResponseWriter, r *http.Request) (any, error) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if err := assertName(name); err != nil {
		return nil, err
	}
	titles := map[string]string{"portable": "归档数据库与镜像", "export": "导出迁移包", "start": "启动", "stop": "停止", "deactivate": "停止并置于非活动状态", "restart": "重启", "update": "升级", "delete": "移除", "validate": "校验"}
	title, valid := titles[action]
	if !valid {
		return nil, bad("不支持的项目操作")
	}
	var input struct {
		Confirm      string   `json:"confirm"`
		Hot          bool     `json:"hot,omitempty"`
		SQLDump      bool     `json:"sqlDump,omitempty"`
		Images       bool     `json:"images,omitempty"`
		ExcludePaths []string `json:"excludePaths,omitempty"`
		MaxMountMiB  int      `json:"maxMountMiB,omitempty"`
		Passphrase   string   `json:"passphrase,omitempty"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if slices.Contains([]string{"delete", "stop", "deactivate", "export", "portable"}, action) && input.Confirm != name {
		return nil, bad("请确认应用栈名称")
	}
	state, err := a.snapshot(r.Context())
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(state.Stacks, func(s Stack) bool { return s.Name == name })
	if index < 0 {
		return nil, fail("应用栈不存在", 404)
	}
	stack := state.Stacks[index]
	if stack.Managed && stack.UpdateError != "" {
		return nil, bad(stack.UpdateError)
	}
	if !stack.Managed && action != "update" {
		return nil, bad("请先导入此项目的 Compose 文件")
	}
	if !stack.Managed && !stack.CanUpdate {
		message := stack.UpdateError
		if message == "" {
			message = "请先导入此项目的 Compose 文件"
		}
		return nil, bad(message)
	}
	t, err := a.submitKeyedTask("stack:"+name, title+"应用栈 · "+name, func(ctx context.Context, out func(string)) error {
		if action == "portable" {
			return a.createBundleOpts(ctx, name, out, BundleOptions{
				SQLDump:      true,
				Images:       input.Images || !input.Hot,
				Hot:          input.Hot,
				ExcludePaths: input.ExcludePaths,
				MaxMountMiB:  input.MaxMountMiB,
				Passphrase:   input.Passphrase,
			})
		}
		if action == "export" {
			return a.createBundleOpts(ctx, name, out, BundleOptions{
				SQLDump:      input.SQLDump,
				Images:       input.Images,
				Hot:          input.Hot,
				ExcludePaths: input.ExcludePaths,
				MaxMountMiB:  input.MaxMountMiB,
				Passphrase:   input.Passphrase,
			})
		}
		if action == "update" {
			return a.upgradeStack(ctx, out, stack)
		}
		if action == "delete" {
			if _, err := a.backupConfig(title+"前 · "+name, out, []string{name}); err != nil {
				return err
			}
		}
		if a.opts.Demo {
			if err := sleepContext(ctx, 650*time.Millisecond); err != nil {
				return err
			}
			out("正在模拟 Docker Compose 操作…\n")
			return a.demoStackAction(name, action, out)
		}
		opts := RunOptions{Timeout: 15 * time.Minute, OnOutput: out}
		switch action {
		case "delete":
			if _, err := a.engine.Compose(ctx, name, []string{"down"}, opts, nil); err != nil {
				return err
			}
			folder, err := stackPath(a.stacksDir, name)
			if err != nil {
				return err
			}
			a.configMu.Lock()
			for _, file := range []string{stack.ComposeFile, filepath.Join(folder, ".env"), filepath.Join(folder, ".stackpier.json"), filepath.Join(folder, imagePinsFile)} {
				if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
					a.configMu.Unlock()
					return err
				}
			}
			if err := os.Remove(folder); err != nil && !errors.Is(err, os.ErrNotExist) {
				entries, readErr := os.ReadDir(folder)
				if readErr != nil || len(entries) == 0 {
					a.configMu.Unlock()
					return err
				}
			}
			a.configMu.Unlock()
			out("项目配置已移除；绑定目录中的应用数据和命名数据卷已保留。\n")
		default:
			args := map[string][]string{"start": {"up", "-d"}, "stop": {"stop"}, "deactivate": {"down", "--remove-orphans"}, "restart": {"restart"}, "validate": {"config", "--quiet"}}[action]
			if _, err := a.engine.Compose(ctx, name, args, opts, nil); err != nil {
				return err
			}
			if action == "deactivate" {
				out("项目已置于非活动状态，Compose 配置、镜像与数据卷保留。\n")
			}
		}
		return nil
	}, true)
	return result(202, t), err
}

func (a *App) upgradeStack(ctx context.Context, out func(string), stack Stack) error {
	var updatedImages map[string]bool
	if stack.UpdateAvailable {
		a.mu.Lock()
		updatedImages = maps.Clone(a.db.Updates.Updates)
		a.mu.Unlock()
	}
	return a.upgradeStackImages(ctx, out, stack, "", nil, updatedImages, nil)
}

func (a *App) upgradeStackImages(ctx context.Context, out func(string), stack Stack, onlyContainer string, excluded []string, updatedImages map[string]bool, alreadyPulled map[string]bool) error {
	name := stack.Name
	var resolved Project
	if !a.opts.Demo {
		p, err := a.engine.ResolveProject(ctx, name)
		if err != nil {
			return err
		}
		resolved = p
	}
	if a.opts.Demo {
		if err := sleepContext(ctx, 650*time.Millisecond); err != nil {
			return err
		}
		out("正在模拟拉取目标镜像并重新部署整个应用栈…\n")
		for _, container := range excluded {
			out("保留黑名单容器 " + container + " 的当前镜像版本。\n")
		}
		if err := a.demoStackAction(name, "update", out); err != nil {
			return err
		}
		if len(excluded) > 0 || onlyContainer != "" {
			a.mu.Lock()
			for i := range a.db.Demo.Stacks {
				if a.db.Demo.Stacks[i].Name == name {
					a.db.Demo.Stacks[i].UpdateAvailable = len(excluded) > 0 || onlyContainer != ""
				}
			}
			a.mu.Unlock()
		}
		return nil
	}
	if stack.Managed && a.opts.PreUpgradeBundle != nil {
		if enabled, dumps, images, keep := a.opts.PreUpgradeBundle(name); enabled {
			if err := a.autoBundle(ctx, name, out, dumps, images, keep); err != nil {
				return fmt.Errorf("升级前归档失败，已取消升级：%w", err)
			}
		}
	}
	if err := a.composeImageUpdate(ctx, out, stack, resolved, onlyContainer, excluded, updatedImages, alreadyPulled); err != nil {
		return err
	}
	a.engine.Invalidate()
	current, err := a.engine.Snapshot(ctx, true)
	if err != nil {
		return fmt.Errorf("升级已完成，但刷新镜像状态失败：%w", err)
	}
	for _, image := range stack.Images {
		if strings.Contains(image, "@sha256:") {
			continue
		}
		if updatedImages != nil && onlyContainer == "" && len(excluded) == 0 {
			if hasUpdate, known := updatedImages[image]; known && !hasUpdate {
				continue
			}
		}
		available, checkErr := a.engine.checkImage(ctx, image, current.Containers)
		if errors.Is(checkErr, errLocalImage) {
			continue
		}
		a.mu.Lock()
		if a.imageUpdateSeq == nil {
			a.imageUpdateSeq = map[string]uint64{}
		}
		a.imageUpdateSeq[image]++
		if checkErr == nil {
			a.db.Updates.Updates[image] = available
			delete(a.db.Updates.Errors, image)
		} else {
			a.db.Updates.Errors[image] = checkErr.Error()
		}
		a.mu.Unlock()
		if checkErr != nil {
			out("升级已完成，镜像状态检查失败：" + image + "：" + checkErr.Error() + "\n")
		}
	}
	return nil
}
func (a *App) syncDemoStackLocked(name string) {
	idx := slices.IndexFunc(a.db.Demo.Stacks, func(s Stack) bool { return s.Name == name })
	if idx < 0 {
		return
	}
	s := &a.db.Demo.Stacks[idx]
	children := []Container{}
	for _, c := range a.db.Demo.Containers {
		if c.Stack == name {
			children = append(children, c)
		}
	}
	config, _ := validateCompose(s.Compose)
	s.Services = max(len(config.Services), len(children))
	s.Running = 0
	var cpu, memory float64
	for _, c := range children {
		if c.State == "running" {
			s.Running++
			if c.CPU != nil {
				cpu += *c.CPU
			}
			if c.Memory != nil {
				memory += *c.Memory
			}
		}
	}
	s.Status = stackStatus(len(children), s.Running)
	s.CPU = &cpu
	s.Memory = &memory
	s.UpdatedAt = now()
}
func (a *App) demoStackAction(name, action string, out func(string)) error {
	a.mu.Lock()
	idx := slices.IndexFunc(a.db.Demo.Stacks, func(s Stack) bool { return s.Name == name })
	if idx < 0 {
		a.mu.Unlock()
		return errors.New("应用栈不存在")
	}
	s := &a.db.Demo.Stacks[idx]
	message := ""
	switch action {
	case "delete":
		a.db.Demo.Stacks = slices.DeleteFunc(a.db.Demo.Stacks, func(s Stack) bool { return s.Name == name })
		a.db.Demo.Containers = slices.DeleteFunc(a.db.Demo.Containers, func(c Container) bool { return c.Stack == name })
	case "deactivate":
		a.db.Demo.Containers = slices.DeleteFunc(a.db.Demo.Containers, func(c Container) bool { return c.Stack == name })
		a.db.Demo.Networks = slices.DeleteFunc(a.db.Demo.Networks, func(n Network) bool { return n.Name == name+"_default" })
		a.syncDemoStackLocked(name)
		message = "容器和项目网络已移除，Compose 配置及数据卷已保留，可再次启动部署。\n"
	case "validate":
	default:
		if !slices.ContainsFunc(a.db.Demo.Containers, func(c Container) bool { return c.Stack == name }) {
			config, err := validateCompose(s.Compose)
			if err != nil {
				a.mu.Unlock()
				return err
			}
			for service, config := range config.Services {
				image, _ := config["image"].(string)
				if image == "" {
					image = "local-build"
				}
				id := fmt.Sprintf("%s-%s-1", name, service)
				a.db.Demo.Containers = append(a.db.Demo.Containers, Container{ID: id, Name: id, Image: image, Stack: name, Service: service, State: "exited", Status: "Created", CPU: ptr(0.0), Memory: ptr(0.0)})
			}
		}
		if action != "stop" && !slices.ContainsFunc(a.db.Demo.Networks, func(n Network) bool { return n.Name == name+"_default" }) {
			a.db.Demo.Networks = append(a.db.Demo.Networks, Network{ID: name + "_default", Name: name + "_default", Driver: "bridge", Scope: "local", Containers: s.Services})
		}
		for i := range a.db.Demo.Containers {
			c := &a.db.Demo.Containers[i]
			if c.Stack == name {
				c.State = "running"
				c.Status = "Up 1 second"
				if action == "stop" {
					c.State = "exited"
					c.Status = "Exited (0)"
				}
			}
		}
		a.syncDemoStackLocked(name)
		if action == "update" {
			s.UpdateAvailable = false
		}
	}
	a.mu.Unlock()
	if message != "" {
		out(message)
	}
	return nil
}
