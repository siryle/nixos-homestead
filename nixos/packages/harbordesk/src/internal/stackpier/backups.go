package stackpier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Index digest for alpine:3.21 so a moved tag cannot replace the archiver.
const volumeArchiveImage = "alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab"
const restoreOwnerLabel = "io.stackpier.restore-owner"

func validateConfigEntry(s configEntry) error {
	if err := assertName(s.Name); err != nil {
		return err
	}
	if _, err := validateCompose(s.Compose); err != nil {
		return err
	}
	if !utf8.ValidString(s.Env) {
		return errors.New("环境变量文件必须使用 UTF-8 编码")
	}
	if int64(len(s.Env)) > maxEnvBytes || textLen(s.Description) > 300 {
		return errors.New("环境变量或描述超出限制")
	}
	return nil
}

func (a *App) backupConfig(label string, out func(string), required []string) (Backup, error) {
	return a.backupConfigForUpgrade(label, out, required, nil)
}
func (a *App) backupConfigForUpgrade(label string, out func(string), required []string, pins *imagePins) (Backup, error) {
	entries := []configEntry{}
	var skipped []string
	a.configMu.RLock()
	if a.opts.Demo {
		a.mu.Lock()
		for _, s := range a.db.Demo.Stacks {
			if s.Managed {
				entries = append(entries, configEntry{s.Name, s.Description, s.Compose, s.Env})
			}
		}
		a.mu.Unlock()
	} else {
		// Backups must read current contents even when a file's size and mtime are unchanged.
		projects, err := a.engine.listProjects(func(name string) (*Project, error) { return readManagedProject(a.stacksDir, name) })
		if projects == nil {
			a.configMu.RUnlock()
			return Backup{}, err
		}
		var problems projectError
		if errors.As(err, &problems) {
			skipped = append(skipped, problems.problems...)
		} else if err != nil {
			a.configMu.RUnlock()
			return Backup{}, err
		}
		for _, p := range projects {
			folder, pathErr := stackPath(a.stacksDir, p.Name)
			if pathErr != nil {
				skipped = append(skipped, p.Name+": "+pathErr.Error())
				continue
			}
			env, readErr := readEnv(folder)
			if readErr != nil {
				skipped = append(skipped, p.Name+": "+readErr.Error())
				continue
			}
			entries = append(entries, configEntry{p.Name, p.Description, p.Compose, env})
		}
	}
	a.configMu.RUnlock()
	included := make(map[string]bool, len(entries))
	entries = slices.DeleteFunc(entries, func(entry configEntry) bool {
		if err := validateConfigEntry(entry); err != nil {
			skipped = append(skipped, entry.Name+": "+err.Error())
			return true
		}
		included[entry.Name] = true
		return false
	})
	for _, name := range required {
		if !included[name] {
			return Backup{}, fmt.Errorf("未能完整备份 %s，已取消操作。%s", name, strings.Join(skipped, "；"))
		}
	}
	if len(entries) == 0 && len(skipped) > 0 {
		return Backup{}, fmt.Errorf("没有可备份的项目：%s", strings.Join(skipped, "；"))
	}
	content, err := json.MarshalIndent(struct {
		configBackup
		Images *imagePins `json:"images,omitempty"`
	}{configBackup{"stackpier/v1", now(), entries}, pins}, "", "  ")
	if err != nil {
		return Backup{}, err
	}
	id := randomID(12)
	if err = persistText(filepath.Join(a.backupDir, id+".json"), content); err != nil {
		return Backup{}, err
	}
	if label == "" {
		label = "全部应用栈配置"
	}
	if len(skipped) > 0 {
		label += "（部分项目未纳入）"
	}
	b := Backup{ID: id, Name: label, Kind: "config", Size: int64(len(content)), CreatedAt: now(), Stacks: len(entries), SHA256: hash(content), Skipped: skipped}
	a.mu.Lock()
	previous := slices.Clone(a.db.Backups)
	a.db.Backups = append([]Backup{b}, a.db.Backups...)
	err = a.saveLocked()
	if err != nil {
		a.db.Backups = previous
		a.mu.Unlock()
		if removeErr := os.Remove(filepath.Join(a.backupDir, id+".json")); removeErr != nil {
			err = fmt.Errorf("%w；删除未登记的备份失败：%v", err, removeErr)
		}
		return Backup{}, err
	}
	a.mu.Unlock()
	out(fmt.Sprintf("已备份 %d 个项目的 Compose 与 .env 配置。\n", len(entries)))
	if len(skipped) > 0 {
		out("这些项目未能备份：" + strings.Join(skipped, "；") + "\n")
	}
	return b, nil
}
func (a *App) backupRoutes() {
	a.handle("POST /api/backups", a.createBackup)
	a.handle("GET /api/backups/{id}/download", func(w http.ResponseWriter, r *http.Request) (any, error) {
		b, file, err := a.getBackup(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, bad("备份不是普通文件")
		}
		ext := "json"
		if b.Kind == "application" {
			if b.Encrypted {
				ext = "hdb"
			} else {
				ext = "zip"
			}
		}
		if b.Kind == "volume" {
			ext = "tgz"
		}
		date := b.CreatedAt[:min(10, len(b.CreatedAt))]
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="stackpier-%s-%s-%s.%s"`, b.Kind, date, b.ID[:min(6, len(b.ID))], ext))
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, filepath.Base(file), info.ModTime(), f)
		return nil, nil
	})
	a.handle("POST /api/backups/{id}/restore", a.restoreBackup)
	a.handle("DELETE /api/backups", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var input struct {
			Confirm string   `json:"confirm"`
			IDs     []string `json:"ids"`
		}
		if err := decodeBody(r, &input); err != nil {
			return nil, err
		}
		if input.Confirm != "DELETE_BACKUPS" {
			return nil, bad("请确认删除备份")
		}
		return a.deleteBackups(r.Context(), input.IDs)
	})
	a.handle("DELETE /api/backups/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var input struct {
			Confirm string `json:"confirm"`
		}
		if err := decodeBody(r, &input); err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		if input.Confirm != id {
			return nil, bad("请确认删除备份")
		}
		result, err := a.deleteBackups(r.Context(), []string{id})
		if err != nil {
			return nil, err
		}
		if len(result.Failed) > 0 {
			return nil, fail(result.Failed[0].Error, 500)
		}
		return okResult, nil
	})
}
func (a *App) getBackup(id string) (Backup, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.getBackupLocked(id)
}
func (a *App) getBackupLocked(id string) (Backup, string, error) {
	for _, b := range a.db.Backups {
		if b.ID != id {
			continue
		}
		if id == "" || strings.ContainsAny(id, "/\\") || id == "." || id == ".." {
			return Backup{}, "", bad("备份标识不合法")
		}
		ext := ".json"
		if b.Kind == "application" {
			if b.Encrypted {
				ext = ".hdb"
			} else {
				ext = ".zip"
			}
		}
		if b.Kind == "volume" {
			ext = ".tgz"
		}
		return b, filepath.Join(a.backupDir, id+ext), nil
	}
	return Backup{}, "", fail("备份不存在", 404)
}
func containerUses(c Container, volume string) bool {
	return slices.ContainsFunc(c.Mounts, func(m Mount) bool { return m.Type == "volume" && m.Name == volume })
}
func (a *App) pausedFile() string {
	if a.opts.PausedPath != "" {
		return a.opts.PausedPath
	}
	return filepath.Join(a.dataDir, "paused.json")
}

// Keep unresolved pauses from earlier backups, including across restarts.
func (a *App) updatePaused(add, remove []string) error {
	if len(add) == 0 && len(remove) == 0 {
		return nil
	}
	a.pausedMu.Lock()
	defer a.pausedMu.Unlock()
	var ids []string
	if err := load(a.pausedFile(), &ids); err != nil {
		return err
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return slices.Contains(remove, id) })
	for _, id := range add {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		err := os.Remove(a.pausedFile())
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return persist(a.pausedFile(), ids)
}

func (a *App) releaseHeldContainers() {
	var ids []string
	if err := load(a.pausedFile(), &ids); err != nil {
		log.Printf("读取暂停容器记录失败：%v", err)
		return
	}
	if len(ids) == 0 {
		return
	}
	if err := a.releaseVolume(ids); err != nil {
		log.Printf("恢复备份时暂停的容器失败：%v", err)
	}
}

func (a *App) releaseVolume(ids []string) error {
	var left []string
	var errs []error
	for _, id := range ids {
		var err error
		if a.engine.api != nil {
			err = a.engine.api.containerLifecycle(context.Background(), id, "unpause")
		} else {
			_, err = a.engine.exec(context.Background(), []string{"unpause", id}, RunOptions{})
		}
		if err != nil {
			left = append(left, id)
			errs = append(errs, fmt.Errorf("%s：%w", id[:min(12, len(id))], err))
		}
	}
	if err := a.updatePaused(left, ids); err != nil {
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("这些容器没能恢复运行：%v", errors.Join(errs...))
}

// Pause containers that start writing the volume after the caller checked. Already paused containers stay paused.
func (a *App) holdVolume(ctx context.Context, volume string) (func() error, error) {
	var paused []string
	release := func() error { return a.releaseVolume(paused) }
	fail := func(err error) (func() error, error) {
		if uerr := release(); uerr != nil {
			err = fmt.Errorf("%w；%v", err, uerr)
		}
		return nil, err
	}
	for range 2 {
		state, err := a.snapshot(ctx)
		if err != nil {
			return fail(err)
		}
		busy := false
		for _, c := range state.Containers {
			if !containerUses(c, volume) || (c.State != "running" && c.State != "restarting") {
				continue
			}
			busy = true
			if slices.Contains(paused, c.ID) {
				continue
			}
			if err := assertResource(c.ID); err != nil {
				return fail(err)
			}
			var err error
			if a.engine.api != nil {
				err = a.engine.api.containerLifecycle(ctx, c.ID, "pause")
			} else {
				_, err = a.engine.exec(ctx, []string{"pause", c.ID}, RunOptions{})
			}
			if err != nil {
				return fail(err)
			}
			paused = append(paused, c.ID)
			if err := a.updatePaused([]string{c.ID}, nil); err != nil {
				return fail(err)
			}
		}
		if !busy {
			return release, nil
		}
	}
	state, err := a.snapshot(ctx)
	if err != nil {
		return fail(err)
	}
	if slices.ContainsFunc(state.Containers, func(c Container) bool {
		return containerUses(c, volume) && (c.State == "running" || c.State == "restarting")
	}) {
		return fail(errors.New("数据卷仍有容器在运行，已取消操作"))
	}
	return release, nil
}
func activeContainer(c Container) bool {
	return slices.Contains([]string{"running", "paused", "restarting"}, c.State)
}

func (a *App) createBackup(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Volume string `json:"volume"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if input.Volume != "" {
		if err := assertResource(input.Volume); err != nil {
			return nil, err
		}
	}
	title := "备份全部应用栈配置"
	if input.Volume != "" {
		title = "备份数据卷 · " + input.Volume
	}
	t, err := a.enqueueTask(title, func(ctx context.Context, out func(string)) (ret error) {
		if input.Volume == "" {
			_, err := a.backupConfig("", out, nil)
			return err
		}
		state, err := a.snapshot(ctx)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(state.Volumes, func(v Volume) bool { return v.Name == input.Volume }) {
			return errors.New("数据卷不存在")
		}
		if !a.opts.Demo && slices.ContainsFunc(state.Containers, func(c Container) bool { return activeContainer(c) && containerUses(c, input.Volume) }) {
			return errors.New("为保证一致性，请先停止使用此数据卷的容器")
		}
		id := randomID(12)
		file := filepath.Join(a.backupDir, id+".tgz")
		var digest string
		var info os.FileInfo
		if a.opts.Demo {
			if err := persistText(file, []byte("StackPier demo volume backup; no real data.")); err != nil {
				return err
			}
		} else {
			stream, err := os.CreateTemp(a.backupDir, ".volume-*.tmp")
			if err != nil {
				return err
			}
			defer os.Remove(stream.Name())
			defer stream.Close()
			release, holdErr := a.holdVolume(ctx, input.Volume)
			if holdErr != nil {
				return holdErr
			}
			defer func() {
				if uerr := release(); uerr != nil {
					if ret != nil {
						ret = fmt.Errorf("%w；%v", ret, uerr)
					} else {
						ret = uerr
					}
				}
			}()
			_, runErr := a.engine.exec(ctx, []string{"run", "--rm", "--network", "none", "-v", input.Volume + ":/source:ro", volumeArchiveImage, "tar", "-C", "/source", "-czf", "-", "."}, RunOptions{Output: stream, Timeout: 15 * time.Minute})
			if runErr == nil {
				runErr = stream.Sync()
			}
			closeErr := stream.Close()
			if runErr != nil {
				return runErr
			}
			if closeErr != nil {
				return closeErr
			}
			digest, err = hashFile(stream.Name())
			if err != nil {
				return err
			}
			info, err = os.Stat(stream.Name())
			if err != nil {
				return err
			}
			if err = os.Rename(stream.Name(), file); err != nil {
				return err
			}
		}
		if a.opts.Demo {
			digest, err = hashFile(file)
			if err != nil {
				return err
			}
			info, err = os.Stat(file)
			if err != nil {
				return err
			}
		}
		b := Backup{ID: id, Name: input.Volume, Volume: input.Volume, Kind: "volume", Size: info.Size(), CreatedAt: now(), SHA256: digest}
		a.mu.Lock()
		previous := slices.Clone(a.db.Backups)
		a.db.Backups = append([]Backup{b}, a.db.Backups...)
		err = a.saveLocked()
		if err != nil {
			a.db.Backups = previous
			a.mu.Unlock()
			os.Remove(file)
			return err
		}
		a.mu.Unlock()
		out("数据卷归档已保存。\n")
		return nil
	}, taskLane{key: "backup", priority: taskManual, blocksBackground: true,
		busyErr: fail("已有任务正在执行，请等待完成后再操作", 409), invalidate: true, exclusive: input.Volume != ""})
	return result(202, t), err
}
func (a *App) restoreBackup(_ http.ResponseWriter, r *http.Request) (any, error) {
	var input struct {
		Confirm    string `json:"confirm"`
		Passphrase string `json:"passphrase,omitempty"`
	}
	if err := decodeBody(r, &input); err != nil {
		return nil, err
	}
	if input.Confirm != "RESTORE" {
		return nil, bad("请确认恢复操作")
	}
	backup, file, err := a.getBackup(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	key := "backup"
	if backup.Kind == "volume" {
		key = "volume:" + backup.Volume
	}
	t, err := a.enqueueTask("恢复备份 · "+backup.Name, func(ctx context.Context, out func(string)) (ret error) {
		digest, err := hashFile(file)
		if err != nil {
			return err
		}
		if digest != backup.SHA256 {
			return errors.New("备份校验和不匹配，已停止恢复")
		}
		if backup.Kind == "application" {
			return unpackBundleWithPassphrase(ctx, file, input.Passphrase, out, "", nil)
		}
		if backup.Kind == "volume" {
			if a.opts.Demo {
				out("演示数据卷恢复完成。\n")
				return nil
			}
			if err := assertResource(backup.Volume); err != nil {
				return err
			}
			state, err := a.engine.Snapshot(ctx, true)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(state.Containers, func(c Container) bool { return activeContainer(c) && containerUses(c, backup.Volume) }) {
				return errors.New("请先停止使用该数据卷的所有容器")
			}
			if slices.ContainsFunc(state.Volumes, func(v Volume) bool { return v.Name == backup.Volume }) {
				return errors.New("目标数据卷已存在。为避免覆盖数据，请先手动确认并移除旧数据卷，再恢复")
			}
			owner := randomID(16)
			if _, err = a.engine.exec(ctx, []string{"volume", "create", backup.Volume, "--label", restoreOwnerLabel + "=" + owner}, RunOptions{}); err != nil {
				return err
			}
			labelsJSON, err := a.engine.exec(ctx, []string{"volume", "inspect", "--format", "{{json .Labels}}", backup.Volume}, RunOptions{FullOutput: true})
			if err != nil {
				return err
			}
			var labels map[string]string
			if err = json.Unmarshal([]byte(labelsJSON), &labels); err != nil || labels[restoreOwnerLabel] != owner {
				return errors.New("目标数据卷已被其他操作创建，已停止恢复以保护现有数据")
			}
			release, err := a.holdVolume(ctx, backup.Volume)
			if err != nil {
				return err
			}
			defer func() {
				if uerr := release(); uerr != nil {
					if ret != nil {
						ret = fmt.Errorf("%w；%v", ret, uerr)
					} else {
						ret = uerr
					}
				}
			}()
			f, err := os.Open(file)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = a.engine.exec(ctx, []string{"run", "--rm", "-i", "--network", "none", "-v", backup.Volume + ":/restore", volumeArchiveImage, "tar", "-C", "/restore", "-xzf", "-"}, RunOptions{Input: f, OnOutput: out, Timeout: 15 * time.Minute})
			if err != nil {
				out("恢复未完成，目标卷已保留供检查；再次恢复前请核实并手动移除。\n")
			}
			return err
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var content configBackup
		if err = json.Unmarshal(b, &content); err != nil {
			return err
		}
		if content.Format != "stackpier/v1" || content.Stacks == nil {
			return errors.New("备份格式无效")
		}
		// Validate every target and choose its existing Compose file once.
		targets := make(map[string]string, len(content.Stacks))
		var required []string
		for _, entry := range content.Stacks {
			if err := validateConfigEntry(entry); err != nil {
				return fmt.Errorf("%s：%w", entry.Name, err)
			}
			if _, exists := targets[entry.Name]; exists {
				return errors.New("备份中存在重复项目：" + entry.Name)
			}
			targets[entry.Name] = ""
			if !a.opts.Demo {
				p, err := readManagedProject(a.stacksDir, entry.Name)
				if err != nil {
					return err
				}
				if p != nil {
					targets[entry.Name] = p.ComposeFile
					required = append(required, entry.Name)
				}
			}
		}
		state, err := a.snapshot(ctx)
		if err != nil {
			return err
		}
		if a.opts.Demo {
			for _, s := range state.Stacks {
				if _, ok := targets[s.Name]; ok && s.Managed {
					required = append(required, s.Name)
				}
			}
		}
		for _, c := range state.Containers {
			if _, ok := targets[c.Stack]; ok && activeContainer(c) {
				return errors.New("请先停止备份所涉及的所有应用栈，避免配置与运行状态不一致")
			}
		}
		undo, err := a.prepareConfigRestore(content.Stacks)
		if err != nil {
			return err
		}
		if _, err := a.backupConfig("恢复前安全备份", out, required); err != nil {
			return err
		}
		a.configMu.Lock()
		defer a.configMu.Unlock()
		for _, entry := range content.Stacks {
			if err := a.writeConfigEntry(entry, targets[entry.Name]); err != nil {
				out("恢复未完成，正在退回恢复前的配置。\n")
				if undoErr := undo(); undoErr != nil {
					return fmt.Errorf("%w；回滚失败：%v", err, undoErr)
				}
				out("已退回本次恢复涉及的配置。\n")
				return err
			}
			out("已恢复 " + entry.Name + " 的配置；请按需手动启动。\n")
		}
		return nil
	}, taskLane{key: key, priority: taskManual, blocksBackground: true, queue: true, invalidate: true, exclusive: true})
	return result(202, t), err
}

// Capture every target before any write; an ordinary partial backup cannot serve as an undo log.
func (a *App) prepareConfigRestore(entries []configEntry) (func() error, error) {
	if a.opts.Demo {
		a.mu.Lock()
		before := cloneStacks(a.db.Demo.Stacks)
		a.mu.Unlock()
		return func() error {
			a.mu.Lock()
			a.db.Demo.Stacks = before
			a.mu.Unlock()
			return nil
		}, nil
	}
	type savedFile struct {
		path    string
		data    []byte
		existed bool
	}
	var files []savedFile
	var createdDirs []string
	for _, entry := range entries {
		folder, err := stackPath(a.stacksDir, entry.Name)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
			createdDirs = append(createdDirs, folder)
		} else if err != nil {
			return nil, err
		}
		for _, name := range append(slices.Clone(composeFiles), ".env", ".stackpier.json", imagePinsFile) {
			limit := maxComposeBytes
			if name == ".env" {
				limit = maxEnvBytes
			}
			file := filepath.Join(folder, name)
			data, err := readLimited(file, limit)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("无法保存恢复前的 %s：%w", file, err)
			}
			files = append(files, savedFile{file, data, err == nil})
		}
	}
	return func() error {
		var errs []error
		for _, file := range files {
			var err error
			if file.existed {
				err = persistText(file.path, file.data)
			} else {
				err = os.Remove(file.path)
				if errors.Is(err, os.ErrNotExist) {
					err = nil
				}
			}
			errs = append(errs, err)
		}
		for _, dir := range createdDirs {
			if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}, nil
}

func (a *App) writeConfigEntry(entry configEntry, composeFile string) error {
	if a.opts.Demo {
		a.mu.Lock()
		defer a.mu.Unlock()
		idx := slices.IndexFunc(a.db.Demo.Stacks, func(s Stack) bool { return s.Name == entry.Name })
		if idx < 0 {
			config, _ := validateCompose(entry.Compose)
			a.db.Demo.Stacks = append(a.db.Demo.Stacks, Stack{ID: entry.Name, Name: entry.Name, Managed: true, Icon: "layers", Color: "#4385df", Status: "inactive", Services: len(config.Services), CPU: ptr(0.0), Memory: ptr(0.0), Images: []string{}, Ports: []string{}, ComposeFile: "/opt/stacks/" + entry.Name + "/compose.yaml"})
			idx = len(a.db.Demo.Stacks) - 1
		}
		s := &a.db.Demo.Stacks[idx]
		s.Compose = entry.Compose
		s.Env = entry.Env
		s.Description = entry.Description
		s.UpdatedAt = now()
		return nil
	}
	folder, err := stackPath(a.stacksDir, entry.Name)
	if err != nil {
		return err
	}
	if composeFile == "" {
		composeFile = filepath.Join(folder, "compose.yaml")
	}
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	return writeStackFiles(folder, composeFile, entry)
}

type backupDeleteFailure struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}
type backupDeleteResult struct {
	Deleted []string              `json:"deleted"`
	Failed  []backupDeleteFailure `json:"failed"`
}

func (a *App) deleteBackups(ctx context.Context, ids []string) (backupDeleteResult, error) {
	result := backupDeleteResult{Deleted: []string{}, Failed: []backupDeleteFailure{}}
	unlock, err := a.lockOperations(ctx, false)
	if err != nil {
		return result, err
	}
	defer unlock()
	if !a.tryClaimKey("backup") {
		return result, fail("请等待当前任务完成", 409)
	}
	defer a.releaseKey("backup")
	return a.removeBackupFiles(ids)
}

// Caller holds the backup task key. Failed removals remain in the catalog for retry.
func (a *App) removeBackupFiles(ids []string) (backupDeleteResult, error) {
	result := backupDeleteResult{Deleted: []string{}, Failed: []backupDeleteFailure{}}
	if len(ids) == 0 {
		return result, bad("请选择要删除的备份")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	type entry struct {
		backup Backup
		file   string
	}
	entries := []entry{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		b, file, err := a.getBackupLocked(id)
		if err != nil {
			return result, err
		}
		entries = append(entries, entry{b, file})
	}
	for _, entry := range entries {
		info, err := os.Lstat(entry.file)
		if err == nil && !info.Mode().IsRegular() {
			err = errors.New("备份不是普通文件")
		}
		if err == nil {
			err = os.Remove(entry.file)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			result.Failed = append(result.Failed, backupDeleteFailure{entry.backup.ID, err.Error()})
		} else {
			result.Deleted = append(result.Deleted, entry.backup.ID)
		}
	}
	if len(result.Deleted) > 0 {
		a.db.Backups = slices.DeleteFunc(a.db.Backups, func(b Backup) bool { return slices.Contains(result.Deleted, b.ID) })
		if err := a.saveLocked(); err != nil {
			return result, err
		}
	}
	return result, nil
}
