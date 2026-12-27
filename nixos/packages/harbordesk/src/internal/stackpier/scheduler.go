package stackpier

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"harbordesk/internal/cron"
)

func (a *App) snapshot(ctx context.Context) (Snapshot, error) {
	if a.opts.Demo {
		a.mu.Lock()
		defer a.mu.Unlock()
		return cloneSnapshot(*a.db.Demo), nil
	}
	return a.engine.Snapshot(ctx, true)
}
func (a *App) checkImageUpdates(ctx context.Context, out func(string)) error {
	partialErr, fatalErr := a.checkImageUpdatesWithResult(ctx, out)
	if fatalErr != nil {
		return fatalErr
	}
	return partialErr
}

func (a *App) checkImageUpdatesWithResult(ctx context.Context, out func(string)) (error, error) {
	if a.opts.Demo {
		a.mu.Lock()
		a.db.Updates.CheckedAt = ptr(now())
		a.mu.Unlock()
		out("演示模式：已检查所有应用栈镜像。\n")
		return nil, nil
	}
	a.mu.Lock()
	startSeq := maps.Clone(a.imageUpdateSeq)
	a.mu.Unlock()
	updates, err := a.engine.CheckUpdates(ctx, out)
	if err != nil {
		return nil, err
	}
	checkErrCount := len(updates.Errors)
	a.mu.Lock()
	for image, seq := range a.imageUpdateSeq {
		if seq == startSeq[image] {
			continue
		}
		if val, ok := a.db.Updates.Updates[image]; ok {
			updates.Updates[image] = val
		} else {
			delete(updates.Updates, image)
		}
		if errMsg, ok := a.db.Updates.Errors[image]; ok {
			updates.Errors[image] = errMsg
		} else {
			delete(updates.Errors, image)
		}
	}
	a.db.Updates = updates
	saveErr := a.saveLocked()
	a.mu.Unlock()
	if saveErr != nil {
		return nil, saveErr
	}
	if checkErrCount > 0 {
		return fmt.Errorf("%d 个镜像检查失败，成功结果已保存，请查看任务日志", checkErrCount), nil
	}
	return nil, nil
}

func imageRepository(image string) string {
	ref, _, _ := strings.Cut(image, "@")
	if index := strings.LastIndex(ref, ":"); index > strings.LastIndex(ref, "/") {
		return ref[:index]
	}
	return ref
}

func matchWildcard(pattern, text string) bool {
	p, t := []rune(pattern), []rune(text)
	pi, ti, star, match := 0, 0, -1, 0
	for ti < len(t) {
		if pi < len(p) && (p[pi] == '?' || p[pi] == t[ti]) {
			pi++
			ti++
		} else if pi < len(p) && p[pi] == '*' {
			star = pi
			match = ti
			pi++
		} else if star >= 0 {
			pi = star + 1
			match++
			ti = match
		} else {
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

func matchAutoUpdatePattern(pattern, target string) bool {
	if strings.ContainsAny(pattern, "*?") {
		return matchWildcard(pattern, target)
	}
	return pattern == target
}

func matchAutoUpdateBlacklist(blacklist []string, stack Stack) (string, string, bool) {
	for _, rule := range blacklist {
		if matchAutoUpdatePattern(rule, stack.Name) {
			return rule, "", true
		}
		for _, img := range stack.Images {
			if matchAutoUpdatePattern(rule, img) {
				return rule, img, true
			}
			if repo := imageRepository(img); repo != "" && matchAutoUpdatePattern(rule, repo) {
				return rule, img, true
			}
		}
	}
	return "", "", false
}

func autoUpdateTargets(rules []string, stack string, containers []Container, updates map[string]bool, demo bool) ([]string, []Container) {
	var excluded []string
	protected := map[string]bool{}
	for _, c := range containers {
		if c.Stack == stack && containerIsExcluded(rules, c) {
			excluded = append(excluded, c.Name)
			if c.Service != "" {
				protected[c.Service] = true
			}
		}
	}
	if len(excluded) == 0 {
		return nil, nil
	}
	var eligible []Container
	for _, c := range containers {
		if c.Stack == stack && !containerIsExcluded(rules, c) && !protected[c.Service] && (demo || updates[c.Image]) {
			eligible = append(eligible, c)
		}
	}
	return excluded, eligible
}

func (a *App) autoUpdateImages(ctx context.Context, out func(string), scheduled bool, at time.Time) error {
	partialErr, fatalErr := a.checkImageUpdatesWithResult(ctx, out)
	if fatalErr != nil {
		return fatalErr
	}
	if partialErr != nil {
		out("部分镜像检查失败，将继续更新已完成检查的可用项目：" + partialErr.Error() + "\n")
	}
	if scheduled && partialErr == nil {
		a.mu.Lock()
		if a.db.Settings.UpdateCheckSchedule != "off" {
			a.db.Settings.LastScheduledUpdateCheck = timestamp(at)
			_ = a.saveLocked()
		}
		a.mu.Unlock()
	}
	state, err := a.engine.Snapshot(ctx, false)
	if a.opts.Demo {
		a.mu.Lock()
		state = cloneSnapshot(*a.db.Demo)
		a.mu.Unlock()
		err = nil
	}
	if err != nil {
		return err
	}
	a.mu.Lock()
	blacklist := slices.Clone(a.db.Settings.AutoUpdateBlacklist)
	updatesMap := maps.Clone(a.db.Updates.Updates)
	a.mu.Unlock()

	var targets []Stack
	skippedBlacklist, skippedInactive, skippedUnsupported := 0, 0, 0
	for _, s := range state.Stacks {
		hasUpdate := s.UpdateAvailable
		if !a.opts.Demo {
			hasUpdate = slices.ContainsFunc(s.Images, func(img string) bool { return updatesMap[img] })
		}
		if !hasUpdate {
			continue
		}
		if rule, img, blocked := matchAutoUpdateBlacklist(blacklist, s); blocked {
			skippedBlacklist++
			if img == "" {
				out(fmt.Sprintf("跳过 %s：命中黑名单规则 %q。\n", s.Name, rule))
			} else {
				out(fmt.Sprintf("跳过 %s：镜像 %s 命中黑名单规则 %q。\n", s.Name, img, rule))
			}
			continue
		}
		excluded, eligible := autoUpdateTargets(blacklist, s.Name, state.Containers, updatesMap, a.opts.Demo)
		if len(excluded) > 0 {
			available := false
			for _, container := range eligible {
				if a.opts.Demo {
					available = true
					break
				}
				if updatesMap[container.Image] {
					// A shared tag may report an update only because a protected
					// container still runs the old ID. Check this consumer alone.
					hasUpdate, err := a.engine.checkImage(ctx, container.Image, []Container{container})
					if errors.Is(err, errLocalImage) {
						continue
					}
					if err != nil {
						partialErr = errors.Join(partialErr, fmt.Errorf("容器 %s 更新检查失败：%w", container.Name, err))
						out(fmt.Sprintf("容器 %s 更新检查失败：%v。\n", container.Name, err))
						continue
					}
					if hasUpdate {
						available = true
						break
					}
				}
			}
			if !available {
				skippedBlacklist++
				out(fmt.Sprintf("跳过 %s：可更新的容器均在黑名单中。\n", s.Name))
				continue
			}
		}
		if s.Status != "running" && s.Status != "partial" {
			skippedInactive++
			out(fmt.Sprintf("跳过 %s：应用栈未在运行（%s）。\n", s.Name, s.Status))
			continue
		}
		if s.UpdateError != "" || (!s.Managed && !s.CanUpdate) {
			skippedUnsupported++
			reason := s.UpdateError
			if reason == "" {
				reason = "请先导入此项目的 Compose 文件"
			}
			out(fmt.Sprintf("跳过 %s：%s。\n", s.Name, reason))
			continue
		}
		targets = append(targets, s)
	}
	if len(targets) == 0 {
		out(fmt.Sprintf("没有需要自动更新的应用栈（跳过黑名单 %d 个，未运行 %d 个，不可自动升级 %d 个）。\n", skippedBlacklist, skippedInactive, skippedUnsupported))
		return partialErr
	}
	upgraded, failed := 0, 0
	pulledImages := map[string]bool{}
	for _, s := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		out(fmt.Sprintf("开始自动更新应用栈：%s\n", s.Name))
		stack := s
		skipped, blocked := false, false
		subTask, done, err := a.enqueueTaskDone("自动更新应用栈 · "+stack.Name, func(ctx context.Context, taskOut func(string)) error {
			current, err := a.snapshot(ctx)
			if err != nil {
				return err
			}
			for _, latest := range current.Stacks {
				if latest.Name == stack.Name && (latest.Status == "running" || latest.Status == "partial") {
					a.mu.Lock()
					rules := slices.Clone(a.db.Settings.AutoUpdateBlacklist)
					a.mu.Unlock()
					if rule, _, match := matchAutoUpdateBlacklist(rules, latest); match {
						blocked = true
						taskOut("跳过更新，命中最新黑名单规则 " + rule + "。\n")
						return nil
					}
					excluded, eligible := autoUpdateTargets(rules, latest.Name, current.Containers, updatesMap, a.opts.Demo)
					if len(excluded) > 0 && len(eligible) == 0 {
						blocked = true
						taskOut("可更新的容器均已加入黑名单。\n")
						return nil
					}
					for _, name := range excluded {
						msg := "保留黑名单容器 " + name + " 的当前镜像，继续更新栈内其他服务。\n"
						taskOut(msg)
						out(msg)
					}
					return a.upgradeStackImages(ctx, taskOut, latest, "", excluded, updatesMap, pulledImages)
				}
			}
			skipped = true
			taskOut("应用栈已停止或已移除，跳过自动更新。\n")
			return nil
		}, taskLane{
			key:        "stack:" + stack.Name,
			priority:   taskBackground,
			queue:      true,
			invalidate: true,
			parentCtx:  ctx,
			timeout:    a.bgTimeout(),
		})
		if err != nil {
			failed++
			out(fmt.Sprintf("提交自动更新任务失败（%s）：%v\n", stack.Name, err))
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
		a.mu.Lock()
		status := "error"
		for _, task := range a.db.Tasks {
			if task.ID == subTask.ID {
				status = task.Status
				break
			}
		}
		a.mu.Unlock()
		if status == "success" {
			if blocked {
				skippedBlacklist++
				out(fmt.Sprintf("跳过 %s：最新黑名单已排除更新目标。\n", stack.Name))
			} else if skipped {
				skippedInactive++
				out(fmt.Sprintf("跳过 %s：应用栈已停止或已移除。\n", stack.Name))
			} else {
				upgraded++
				out(fmt.Sprintf("自动更新成功：%s。\n", stack.Name))
			}
		} else {
			failed++
			out(fmt.Sprintf("自动更新失败：%s，详情请查看子任务「%s」。\n", stack.Name, subTask.Title))
		}
	}
	out(fmt.Sprintf("自动更新汇总：成功 %d 个，失败 %d 个，跳过黑名单 %d 个。\n", upgraded, failed, skippedBlacklist))
	if failed > 0 && partialErr != nil {
		return fmt.Errorf("%d 个应用栈自动更新失败，且 %v", failed, partialErr)
	}
	if failed > 0 {
		return fmt.Errorf("%d 个应用栈自动更新失败，请查看任务日志", failed)
	}
	return partialErr
}

func scheduleDue(schedule, last string, at time.Time) bool {
	return cron.Due(schedule, last, at)
}

func ScheduleDue(schedule, last string, at time.Time) bool {
	return scheduleDue(schedule, last, at)
}
func (a *App) scheduleLoop() {
	defer a.wg.Done()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case at := <-ticker.C:
			a.runSchedules(at)
		}
	}
}

type scheduledRun struct {
	expression string
	dueAt      time.Time
}

func (a *App) runSchedules(at time.Time) {
	a.mu.Lock()
	settings := a.db.Settings
	turn := a.scheduleTurn
	if a.closed {
		a.mu.Unlock()
		return
	}
	schedules := []string{settings.AutoUpdateSchedule, settings.UpdateCheckSchedule, settings.BackupSchedule}
	previous := []string{settings.LastScheduledAutoUpdate, settings.LastScheduledUpdateCheck, settings.LastScheduledBackup}
	for i, expression := range schedules {
		pending := &a.pendingSchedules[i]
		last, _ := time.Parse(time.RFC3339, previous[i])
		if pending.expression != expression || !last.Before(pending.dueAt) {
			*pending = scheduledRun{}
		}
		if pending.dueAt.IsZero() && scheduleDue(expression, previous[i], at) {
			*pending = scheduledRun{expression, at.Truncate(time.Millisecond)}
		}
	}
	// Remember due runs before checking busy, including schedules with no execution history.
	if a.scheduleBusyLocked() {
		a.mu.Unlock()
		return
	}
	selected := -1
	for offset := range schedules {
		index := (turn + offset) % len(schedules)
		if !a.pendingSchedules[index].dueAt.IsZero() {
			selected = index
			break
		}
	}
	a.mu.Unlock()
	if selected < 0 {
		return
	}
	var err error
	switch selected {
	case 0:
		_, err = a.enqueueTask("定时自动更新镜像", func(ctx context.Context, out func(string)) error {
			a.mu.Lock()
			a.db.Settings.LastScheduledAutoUpdate = timestamp(at)
			err := a.saveLocked()
			a.mu.Unlock()
			if err != nil {
				return err
			}
			err = a.autoUpdateImages(ctx, out, true, at)
			if err != nil {
				a.emitAlert("imageUpdate", "warning", "scheduled-auto-update", "定时自动更新镜像失败", err.Error())
			}
			return err
		}, taskLane{
			key:        "update",
			priority:   taskBackground,
			busyErr:    fail("已有任务正在执行，请等待完成后再操作", 409),
			skipIfBusy: true,
			timeout:    max(3*a.bgTimeout(), 30*time.Minute),
		})
	case 1:
		_, err = a.enqueueTask("定时检查镜像更新", func(ctx context.Context, out func(string)) error {
			a.mu.Lock()
			a.db.Settings.LastScheduledUpdateCheck = timestamp(at)
			err := a.saveLocked()
			a.mu.Unlock()
			if err != nil {
				return err
			}
			return a.checkImageUpdates(ctx, out)
		}, taskLane{
			key:        "update",
			priority:   taskBackground,
			busyErr:    fail("已有任务正在执行，请等待完成后再操作", 409),
			skipIfBusy: true,
			timeout:    a.bgTimeout(),
		})
	case 2:
		_, err = a.enqueueTask("定时配置备份", func(ctx context.Context, out func(string)) error {
			a.mu.Lock()
			previous := a.db.Settings.LastScheduledBackup
			a.db.Settings.LastScheduledBackup = timestamp(at)
			err := a.saveLocked()
			if err != nil {
				a.db.Settings.LastScheduledBackup = previous
				a.mu.Unlock()
				return err
			}
			a.mu.Unlock()
			_, err = a.backupConfig("定时配置备份", out, nil)
			if err != nil {
				a.emitAlert("backup", "warning", "scheduled-backup", "定时配置备份失败", err.Error())
			}
			return err
		}, taskLane{
			key:        "scheduled-backup",
			priority:   taskBackground,
			busyErr:    fail("已有任务正在执行，请等待完成后再操作", 409),
			skipIfBusy: true,
			timeout:    a.bgTimeout(),
		})
	}
	if err == nil {
		a.mu.Lock()
		if a.pendingSchedules[selected].expression == schedules[selected] {
			a.pendingSchedules[selected] = scheduledRun{}
		}
		a.scheduleTurn = (selected + 1) % len(schedules)
		a.mu.Unlock()
	}
}
