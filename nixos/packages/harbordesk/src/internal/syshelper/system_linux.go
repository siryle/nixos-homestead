//go:build linux

package syshelper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var allowedUpgradeModes = map[string]bool{
	"pull":              true,
	"update":            true,
	"build":             true,
	"pull_build":        true,
	"pull_switch":       true,
	"update_switch":     true,
	"switch":            true,
	"set_channel_build": true,
	"set_channel":       true,
}

var (
	nixpkgsURLRe   = regexp.MustCompile(`inputs\.nixpkgs\.url\s*=\s*"([^"]+)"`)
	nixosChannelRe = regexp.MustCompile(`^(nixos-[0-9]{2}\.(05|11)|nixos-unstable)$`)
	commitSHARe    = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	stateVersionRe = regexp.MustCompile(`system\.stateVersion\s*=\s*"([^"]+)"`)
)

func validateNixOSChannel(channel string) error {
	c := strings.TrimSpace(channel)
	if !nixosChannelRe.MatchString(c) {
		return fmt.Errorf("不支持的 NixOS 通道名称: %q（仅允许 nixos-YY.MM 或 nixos-unstable）", c)
	}
	return nil
}

func parseFlakeInfo(flakeRoot, flakeAttr string) SystemFlakeInfo {
	info := SystemFlakeInfo{Mode: "unknown"}
	if raw, err := os.ReadFile(filepath.Join(flakeRoot, "nixos", "flake.nix")); err == nil {
		if m := nixpkgsURLRe.FindStringSubmatch(string(raw)); len(m) == 2 {
			info.NixpkgsURL = m[1]
			if strings.HasPrefix(m[1], "github:NixOS/nixpkgs/") {
				ref := strings.TrimPrefix(m[1], "github:NixOS/nixpkgs/")
				if commitSHARe.MatchString(ref) {
					info.Mode = "pinned"
				} else if nixosChannelRe.MatchString(ref) {
					info.Mode = "channel"
					info.Channel = ref
				}
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(flakeRoot, "nixos", "flake.lock")); err == nil {
		var lock struct {
			Nodes struct {
				Nixpkgs struct {
					Locked struct {
						Rev          string `json:"rev"`
						LastModified int64  `json:"lastModified"`
					} `json:"locked"`
				} `json:"nixpkgs"`
			} `json:"nodes"`
		}
		if json.Unmarshal(raw, &lock) == nil {
			rev := lock.Nodes.Nixpkgs.Locked.Rev
			if len(rev) > 7 {
				rev = rev[:7]
			}
			info.LockedRev = rev
			if lock.Nodes.Nixpkgs.Locked.LastModified > 0 {
				info.LockedDate = time.Unix(lock.Nodes.Nixpkgs.Locked.LastModified, 0).UTC().Format(time.RFC3339)
			}
		}
	}
	candidates := []string{
		filepath.Join(flakeRoot, "nixos", "hosts", flakeAttr, "default.nix"),
		filepath.Join(flakeRoot, "nixos", "hosts", "homeserver", "default.nix"),
	}
	for _, p := range candidates {
		if raw, err := os.ReadFile(p); err == nil {
			if m := stateVersionRe.FindStringSubmatch(string(raw)); len(m) == 2 {
				info.StateVersion = m[1]
				break
			}
		}
	}
	return info
}

func (s *Service) flakeRoot() string {
	if strings.TrimSpace(s.cfg.FlakeRoot) != "" {
		return strings.TrimSpace(s.cfg.FlakeRoot)
	}
	return DefaultFlakeRoot
}

func (s *Service) flakeAttr() string {
	if strings.TrimSpace(s.cfg.FlakeAttr) != "" {
		return strings.TrimSpace(s.cfg.FlakeAttr)
	}
	return DefaultFlakeAttr
}

func (s *Service) systemJobStatePath() string {
	return filepath.Join(s.cfg.StateDir, SystemJobStateRel)
}

func (s *Service) systemJobLogPath() string {
	return filepath.Join(s.cfg.StateDir, SystemJobLogRel)
}

func (s *Service) systemPowerStatePath() string {
	return filepath.Join(s.cfg.StateDir, SystemPowerRel)
}

func (s *Service) systemTools() map[string]bool {
	tools := map[string]bool{}
	for _, name := range []string{"nix", "nixos-rebuild", "nvd", "git", "systemctl", "systemd-run", "nix-collect-garbage"} {
		tools[name] = findTool(name) != ""
	}
	return tools
}

func (s *Service) systemActionScript() string {
	p := strings.TrimSpace(s.cfg.SystemAction)
	if p == "" {
		return ""
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return ""
	}
	return p
}

func (s *Service) systemOverview(ctx context.Context) (SystemOverview, error) {
	hostname, _ := os.Hostname()
	ov := SystemOverview{
		Hostname:        hostname,
		KernelVersion:   readSysfs("/proc/sys/kernel/osrelease"),
		FlakeRoot:       s.flakeRoot(),
		FlakeAttr:       s.flakeAttr(),
		Generations:     []SystemGeneration{},
		Tools:           s.systemTools(),
		HelperConnected: true,
		ActionReady:     s.systemActionScript() != "" && findTool("systemd-run") != "",
	}
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) > 0 {
			if sec, err := strconv.ParseFloat(fields[0], 64); err == nil {
				ov.UptimeSec = int64(sec)
			}
		}
	}
	ov.NixOSVersion = readNixOSVersion()
	var fsStat syscall.Statfs_t
	if err := syscall.Statfs("/", &fsStat); err == nil && fsStat.Bsize > 0 {
		ov.RootTotalBytes = fsStat.Blocks * uint64(fsStat.Bsize)
		ov.RootFreeBytes = fsStat.Bavail * uint64(fsStat.Bsize)
		if ov.RootTotalBytes >= ov.RootFreeBytes {
			ov.RootUsedBytes = ov.RootTotalBytes - ov.RootFreeBytes
		}
	}
	ov.Flake = parseFlakeInfo(ov.FlakeRoot, ov.FlakeAttr)
	ov.Git = inspectGitRepo(ctx, ov.FlakeRoot)
	gens, active := s.listSystemGenerations(ctx)
	ov.Generations = gens
	ov.ActiveGen = active
	ov.Job = s.systemJobStatus(ctx)
	ov.Power = s.systemPowerStatus(ctx)
	if !ov.ActionReady {
		ov.Notice = "未配置 harbordesk-nixos-action 包装脚本，系统升级/回滚/GC 功能暂不可用。"
	} else if !ov.Git.IsRepo {
		ov.Notice = fmt.Sprintf("%s 尚不是 Git 仓库，请先初始化后使用 git pull 升级。", ov.FlakeRoot)
	}
	return ov, nil
}

func readNixOSVersion() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), "\"'\r ")
		}
	}
	return ""
}

func inspectGitRepo(ctx context.Context, root string) SystemGitInfo {
	info := SystemGitInfo{ChangedFiles: []string{}}
	if root == "" {
		return info
	}
	if st, err := os.Stat(filepath.Join(root, ".git")); err != nil || !st.IsDir() {
		return info
	}
	if findTool("git") == "" {
		return info
	}
	info.IsRepo = true
	run := func(args ...string) string {
		full := append([]string{"-c", "safe.directory=" + root, "-C", root}, args...)
		out, err := runTool(ctx, 5*time.Second, "git", full...)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	info.Branch = run("rev-parse", "--abbrev-ref", "HEAD")
	info.Commit = run("rev-parse", "--short", "HEAD")
	info.CommitDate = run("log", "-1", "--format=%cI")
	info.LastMessage = run("log", "-1", "--format=%s")
	info.RemoteURL = run("remote", "get-url", "origin")
	if stOut := run("status", "--porcelain", "-uno"); stOut != "" {
		info.Dirty = true
		for _, line := range strings.Split(stOut, "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				info.ChangedFiles = append(info.ChangedFiles, trimmed)
			}
			if len(info.ChangedFiles) >= 20 {
				break
			}
		}
	}
	return info
}

type rawNixOSGen struct {
	Generation    int    `json:"generation"`
	Date          string `json:"date"`
	NixOSVersion  string `json:"nixosVersion"`
	KernelVersion string `json:"kernelVersion"`
	ConfigRev     string `json:"configurationRevision"`
	Current       bool   `json:"current"`
}

func (s *Service) listSystemGenerations(ctx context.Context) ([]SystemGeneration, int) {
	gens := []SystemGeneration{}
	active := 0
	if out, err := runTool(ctx, 10*time.Second, "nixos-rebuild", "list-generations", "--json"); err == nil {
		var parsed []rawNixOSGen
		if json.Unmarshal(out, &parsed) == nil && len(parsed) > 0 {
			for _, g := range parsed {
				linkPath := fmt.Sprintf("/nix/var/nix/profiles/system-%d-link", g.Generation)
				resolved, _ := os.Readlink(linkPath)
				gens = append(gens, SystemGeneration{
					Number:        g.Generation,
					Date:          g.Date,
					NixOSVersion:  g.NixOSVersion,
					KernelVersion: g.KernelVersion,
					ConfigRev:     g.ConfigRev,
					Current:       g.Current,
					StorePath:     resolved,
				})
				if g.Current {
					active = g.Generation
				}
			}
			sort.Slice(gens, func(i, j int) bool { return gens[i].Number > gens[j].Number })
			return gens, active
		}
	}
	// Fallback: inspect /nix/var/nix/profiles/system-*-link directly.
	curTarget, _ := os.Readlink("/nix/var/nix/profiles/system")
	matches, _ := filepath.Glob("/nix/var/nix/profiles/system-*-link")
	for _, m := range matches {
		base := filepath.Base(m)
		numStr := strings.TrimSuffix(strings.TrimPrefix(base, "system-"), "-link")
		num, err := strconv.Atoi(numStr)
		if err != nil {
			continue
		}
		info, _ := os.Stat(m)
		date := ""
		if info != nil {
			date = info.ModTime().Format(time.RFC3339)
		}
		resolved, _ := os.Readlink(m)
		isCur := base == filepath.Base(curTarget)
		if isCur {
			active = num
		}
		gens = append(gens, SystemGeneration{
			Number:    num,
			Date:      date,
			Current:   isCur,
			StorePath: resolved,
		})
	}
	sort.Slice(gens, func(i, j int) bool { return gens[i].Number > gens[j].Number })
	return gens, active
}

func (s *Service) isUnitActive(ctx context.Context, unit string) bool {
	out, err := runTool(ctx, 5*time.Second, "systemctl", "is-active", unit)
	if err != nil {
		return false
	}
	st := strings.TrimSpace(string(out))
	return st == "active" || st == "activating"
}

func readLogTail(path string, maxLines int) []string {
	if maxLines <= 0 {
		maxLines = MaxSystemLogLines
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	const maxRead = 128 * 1024
	offset := int64(0)
	if st.Size() > maxRead {
		offset = st.Size() - maxRead
	}
	buf := make([]byte, st.Size()-offset)
	n, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	buf = buf[:n]
	if len(buf) == 0 {
		return nil
	}
	raw := strings.ReplaceAll(string(buf), "\r\n", "\n")
	lines := strings.Split(raw, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}

const systemJobStartGracePeriod = 10 * time.Second

func (s *Service) systemJobStatus(ctx context.Context) SystemJobState {
	s.sysMu.Lock()
	raw, err := os.ReadFile(s.systemJobStatePath())
	s.sysMu.Unlock()
	st := SystemJobState{Status: "idle"}
	if err != nil {
		return st
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return SystemJobState{Status: "error", Error: "任务状态文件损坏"}
	}
	if (st.Status == "running" || st.Status == "starting") && !s.isUnitActive(ctx, SystemJobUnit+".service") {
		// Allow a short grace period right after systemd-run returns before
		// concluding that an inactive transient unit exited unexpectedly.
		if startedAt, perr := time.Parse(time.RFC3339, st.StartedAt); perr == nil && time.Since(startedAt) < systemJobStartGracePeriod {
			st.LogTail = readLogTail(s.systemJobLogPath(), MaxSystemLogLines)
			return st
		}
		// Re-read state under sysMu in case the wrapper wrote final status right after our check.
		s.sysMu.Lock()
		if raw2, err2 := os.ReadFile(s.systemJobStatePath()); err2 == nil {
			var latest SystemJobState
			if json.Unmarshal(raw2, &latest) == nil && latest.ID == st.ID && latest.Status != "running" && latest.Status != "starting" {
				s.sysMu.Unlock()
				latest.LogTail = readLogTail(s.systemJobLogPath(), MaxSystemLogLines)
				return latest
			}
		}
		s.sysMu.Unlock()
		st.Status = "error"
		if st.Error == "" {
			st.Error = "后台任务进程已意外结束，请检查下方日志。"
		}
		if st.FinishedAt == "" {
			st.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		}
	}
	st.LogTail = readLogTail(s.systemJobLogPath(), MaxSystemLogLines)
	return st
}

func (s *Service) startSystemJob(ctx context.Context, mode string, arg string) (SystemJobState, error) {
	script := s.systemActionScript()
	if script == "" {
		return SystemJobState{}, fmt.Errorf("未配置 harbordesk-nixos-action 包装脚本")
	}
	if findTool("systemd-run") == "" {
		return SystemJobState{}, fmt.Errorf("缺少系统工具 systemd-run")
	}
	if s.isUnitActive(ctx, SystemJobUnit+".service") {
		return SystemJobState{}, fmt.Errorf("已有系统维护任务正在执行，请等待其完成")
	}
	// Reset failed transient unit state if a previous run failed.
	_, _ = runTool(ctx, 5*time.Second, "systemctl", "reset-failed", SystemJobUnit+".service")

	jobID := fmt.Sprintf("job-%d", time.Now().UnixNano())
	initial := SystemJobState{
		ID:        jobID,
		Mode:      mode,
		Status:    "running",
		Stage:     "starting",
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		Unit:      SystemJobUnit + ".service",
	}
	if b, err := json.MarshalIndent(initial, "", "  "); err == nil {
		_ = atomicWriteFile(s.systemJobStatePath(), b, 0o640)
	}
	_ = os.WriteFile(s.systemJobLogPath(), []byte(fmt.Sprintf("[%s] starting %s (%s)\n", initial.StartedAt, mode, jobID)), 0o640)

	args := []string{
		"--unit=" + SystemJobUnit,
		"--collect",
		"--property=Type=exec",
		"--setenv=HARBORDESK_JOB_ID=" + jobID,
		"--setenv=HARBORDESK_STATE_DIR=" + s.cfg.StateDir,
		"--setenv=HARBORDESK_FLAKE_ROOT=" + s.flakeRoot(),
		"--setenv=HARBORDESK_FLAKE_ATTR=" + s.flakeAttr(),
		script,
		mode,
	}
	if arg != "" {
		args = append(args, arg)
	}
	bin := findTool("systemd-run")
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, bin, args...).CombinedOutput()
	if err != nil {
		errMsg := strings.TrimSpace(string(out))
		if errMsg == "" {
			errMsg = err.Error()
		}
		initial.Status = "error"
		initial.Error = fmt.Sprintf("启动后台任务失败: %s", errMsg)
		initial.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		if b, mErr := json.MarshalIndent(initial, "", "  "); mErr == nil {
			_ = atomicWriteFile(s.systemJobStatePath(), b, 0o640)
		}
		return initial, fmt.Errorf("%s", initial.Error)
	}
	initial.LogTail = readLogTail(s.systemJobLogPath(), MaxSystemLogLines)
	return initial, nil
}

func (s *Service) systemUpgrade(ctx context.Context, req SystemUpgradeRequest) (SystemJobState, error) {
	mode := strings.TrimSpace(req.Mode)
	if !allowedUpgradeModes[mode] {
		return SystemJobState{}, fmt.Errorf("不支持的升级模式: %s", mode)
	}
	arg := ""
	if mode == "set_channel" || mode == "set_channel_build" {
		ch := strings.TrimSpace(req.Channel)
		if err := validateNixOSChannel(ch); err != nil {
			return SystemJobState{}, err
		}
		arg = ch
	}
	if (mode == "set_channel" || strings.Contains(mode, "switch")) && req.Confirm != "SWITCH" {
		return SystemJobState{}, fmt.Errorf("切换系统配置需要显式确认 SWITCH")
	}
	return s.startSystemJob(ctx, mode, arg)
}

func (s *Service) systemRollback(ctx context.Context, req SystemRollbackRequest) (SystemJobState, error) {
	if req.Confirm != "ROLLBACK" {
		return SystemJobState{}, fmt.Errorf("回滚系统需要显式确认 ROLLBACK")
	}
	if req.Generation < 0 {
		return SystemJobState{}, fmt.Errorf("世代编号无效")
	}
	if req.Generation == 0 {
		return s.startSystemJob(ctx, "rollback", "")
	}
	linkPath := fmt.Sprintf("/nix/var/nix/profiles/system-%d-link", req.Generation)
	if _, err := os.Stat(linkPath); err != nil {
		return SystemJobState{}, fmt.Errorf("未找到系统世代 #%d", req.Generation)
	}
	return s.startSystemJob(ctx, "switch-gen", strconv.Itoa(req.Generation))
}

func (s *Service) systemGC(ctx context.Context, req SystemGCRequest) (SystemJobState, error) {
	if req.Confirm != "GC" {
		return SystemJobState{}, fmt.Errorf("清理旧世代需要显式确认 GC")
	}
	if req.OlderThanDays < 1 || req.OlderThanDays > 365 {
		return SystemJobState{}, fmt.Errorf("保留天数必须在 1 到 365 之间")
	}
	return s.startSystemJob(ctx, "gc", strconv.Itoa(req.OlderThanDays))
}

func (s *Service) systemDiffGenerations(ctx context.Context, req SystemDiffRequest) (SystemDiffResult, error) {
	if req.From <= 0 {
		return SystemDiffResult{}, fmt.Errorf("请选择要对比的历史世代")
	}
	fromLink := fmt.Sprintf("/nix/var/nix/profiles/system-%d-link", req.From)
	fromPath, err := filepath.EvalSymlinks(fromLink)
	if err != nil {
		return SystemDiffResult{}, fmt.Errorf("未找到世代 #%d", req.From)
	}
	toGen := req.To
	toLink := "/run/current-system"
	if toGen > 0 {
		toLink = fmt.Sprintf("/nix/var/nix/profiles/system-%d-link", toGen)
	}
	toPath, err := filepath.EvalSymlinks(toLink)
	if err != nil {
		return SystemDiffResult{}, fmt.Errorf("未找到目标世代路径")
	}
	tool := "nvd"
	var out []byte
	if findTool("nvd") != "" {
		out, err = runTool(ctx, 30*time.Second, "nvd", "diff", fromPath, toPath)
	} else if findTool("nix") != "" {
		tool = "nix-store-diff"
		out, err = runTool(ctx, 30*time.Second, "nix", "store", "diff-closures", fromPath, toPath)
	} else {
		return SystemDiffResult{}, fmt.Errorf("缺少 nvd 或 nix 工具，无法对比世代差异")
	}
	if err != nil {
		return SystemDiffResult{}, fmt.Errorf("世代对比失败: %w", err)
	}
	if toGen == 0 {
		_, active := s.listSystemGenerations(ctx)
		toGen = active
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		text = "两个世代之间没有软件包版本差异。"
	}
	return SystemDiffResult{
		From:     req.From,
		To:       toGen,
		FromPath: fromPath,
		ToPath:   toPath,
		Tool:     tool,
		Output:   text,
	}, nil
}

func powerUnitActive(ctx context.Context, suffix string) (bool, error) {
	out, err := runTool(ctx, 3*time.Second, "systemctl", "show", "--property=ActiveState", "--value", SystemPowerUnit+suffix)
	if err != nil {
		return false, fmt.Errorf("无法确认电源任务状态：%w", err)
	}
	switch strings.TrimSpace(string(out)) {
	case "inactive", "failed":
		return false, nil
	case "active", "activating", "deactivating", "reloading":
		return true, nil
	default:
		return false, errors.New("电源任务状态未知")
	}
}

func (s *Service) stopPower(ctx context.Context) error {
	for _, suffix := range []string{".timer", ".service"} {
		active, err := powerUnitActive(ctx, suffix)
		if err != nil {
			return err
		}
		if active {
			if suffix == ".service" {
				return errors.New("电源操作已开始，无法保证取消")
			}
			if _, err := runTool(ctx, 3*time.Second, "systemctl", "stop", SystemPowerUnit+suffix); err != nil {
				return fmt.Errorf("停止电源任务失败：%w", err)
			}
			active, err = powerUnitActive(ctx, suffix)
			if err != nil {
				return err
			}
			if active {
				return errors.New("电源定时器仍在运行")
			}
		}
		_, _ = runTool(ctx, 3*time.Second, "systemctl", "reset-failed", SystemPowerUnit+suffix)
	}
	if err := os.Remove(s.systemPowerStatePath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *Service) systemPowerStatus(ctx context.Context) SystemPowerState {
	raw, readErr := os.ReadFile(s.systemPowerStatePath())
	var st SystemPowerState
	valid := readErr == nil && json.Unmarshal(raw, &st) == nil && st.Pending
	timer, te := powerUnitActive(ctx, ".timer")
	service, se := powerUnitActive(ctx, ".service")
	if !timer && !service && te == nil && se == nil {
		if readErr == nil {
			_ = os.Remove(s.systemPowerStatePath())
		}
		return SystemPowerState{}
	}
	if !valid {
		if timer || service {
			return SystemPowerState{Pending: true, Action: "unknown"}
		}
		return SystemPowerState{}
	}
	rem := int(time.Until(time.Unix(st.ExecuteAtUnix, 0)).Seconds())
	if rem < 0 {
		rem = 0
	}
	st.RemainingSec = rem
	return st
}

func (s *Service) systemPower(ctx context.Context, req SystemPowerRequest) (SystemPowerState, error) {
	action := strings.TrimSpace(req.Action)
	switch action {
	case "cancel":
		if err := s.stopPower(ctx); err != nil {
			return SystemPowerState{}, err
		}
		return SystemPowerState{}, nil
	case "reboot":
		if req.Confirm != "REBOOT" {
			return SystemPowerState{}, fmt.Errorf("重启服务器需要显式确认 REBOOT")
		}
	case "poweroff":
		if req.Confirm != "POWEROFF" {
			return SystemPowerState{}, fmt.Errorf("关闭服务器需要显式确认 POWEROFF")
		}
	default:
		return SystemPowerState{}, fmt.Errorf("不支持的电源操作: %s", action)
	}
	forcePoweroff := action == "poweroff" && req.Confirm == "POWEROFF" && req.Force
	if s.isUnitActive(ctx, SystemJobUnit+".service") {
		if forcePoweroff {
			log.Printf("[syshelper] WARN: force poweroff bypassing active %s.service", SystemJobUnit)
		} else {
			return SystemPowerState{}, fmt.Errorf("系统升级/回滚/GC 任务正在执行，已禁止重启或关机")
		}
	}
	if err := s.stopPower(ctx); err != nil {
		return SystemPowerState{}, err
	}
	const delaySec = 5
	execAt := time.Now().Add(delaySec * time.Second).Unix()
	st := SystemPowerState{
		Pending:       true,
		Action:        action,
		ExecuteAtUnix: execAt,
		RemainingSec:  delaySec,
	}
	bin := findTool("systemd-run")
	if bin == "" {
		return SystemPowerState{}, fmt.Errorf("缺少系统工具 systemd-run")
	}
	systemctlBin := findTool("systemctl")
	if systemctlBin == "" {
		return SystemPowerState{}, fmt.Errorf("缺少系统工具 systemctl")
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, bin,
		"--unit="+SystemPowerUnit,
		"--collect",
		"--on-active="+strconv.Itoa(delaySec)+"s",
		"--timer-property=AccuracySec=100ms",
		systemctlBin, action,
	).CombinedOutput()
	if err != nil {
		return SystemPowerState{}, fmt.Errorf("计划电源操作失败: %s", strings.TrimSpace(string(out)))
	}
	b, err := json.Marshal(st)
	if err == nil {
		err = atomicWriteFile(s.systemPowerStatePath(), b, 0o640)
	}
	if err != nil {
		return SystemPowerState{}, errors.Join(fmt.Errorf("保存电源计划失败：%w", err), s.stopPower(context.WithoutCancel(ctx)))
	}
	log.Printf("[syshelper] scheduled power action=%s at=%d", action, execAt)
	return st, nil
}
