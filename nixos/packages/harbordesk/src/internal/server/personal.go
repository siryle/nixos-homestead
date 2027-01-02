package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type personalInput struct {
	Plan                                                                      *operationsPlan
	Recursive                                                                 bool
	Action, Job, Snapshot, Path, Target, Query, Name, Value, Format, Password string
	Mount, Destination, Min, Max, Since                                       int64
	Paths, Names                                                              []string
	Rules                                                                     []personalRule
}

func (s *Server) personal(w http.ResponseWriter, r *http.Request) {
	if !managementOriginOK(r) {
		http.Error(w, "来源无效", 403)
		return
	}
	var p personalInput
	if err := nasBody(w, r, &p); err != nil {
		http.Error(w, "请求无效", 400)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	var data any
	var err error
	switch p.Action {
	case "drillManifest":
		data = s.recoveryManifest(ctx)
		if data.(json.RawMessage) == nil {
			err = errors.New("未配置 NixOS 恢复资料")
		}
	case "operations", "plan", "checkLinks", "systemPlan", "incidents", "ack", "checkRelease", "restorePlan", "appRestore",
		"appLiveDrill", "resilience", "runHotMirror", "verifyHotMirror", "verifyAllSamples",
		"governance", "driftAudit", "importDR", "snapraid", "migratePreflight", "migrateCopy":
		data, err = s.operations(ctx, p)
	case "baseline", "patrol", "results", "manifest", "browse", "metadata", "undoMove", "organize", "smart", "mirror":
		data, err = s.fileTools(ctx, p)
	case "registerPush", "unregisterPush":
		data, err = s.pushDevice(p)
	case "sources":
		data = s.versionSources()
	case "indexSettings":
		data = map[string]any{"exclude": s.pref(fmt.Sprint("exclude:", p.Mount)), "enabled": s.pref("autoIndex") == fmt.Sprint(p.Mount)}
	case "overview":
		data, err = s.overview(ctx)
	case "verifiedRestore":
		data, err = s.verifiedRestore(ctx, p)
	case "versions", "recover", "download", "compare":
		data, err = s.versionFile(ctx, w, p)
		if err == nil && p.Action == "download" {
			return
		}
	case "rules", "trial", "unlock", "report":
		data, err = s.personalControl(ctx, p)
	case "content", "index":
		data, err = s.personalSearch(ctx, p)
	default:
		data, err = s.personalFiles(ctx, w, p)
		if err == nil && p.Action == "member" {
			return
		}
	}
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, data)
}

func (s *Server) jobs() ([]DataBackupJobStored, []DataBackupRunRecord) {
	m := s.dataBackups
	if m == nil {
		return nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.jobs), slices.Clone(m.history)
}
func covers(j DataBackupJobStored, f string) bool {
	if !strings.HasPrefix(f, "/") || path.Clean(f) != f || strings.TrimSpace(f) != f || strings.ContainsAny(f, "\x00\r\n") {
		return false
	}
	for _, src := range j.SourcePaths {
		if pathUnder(f, src) {
			return true
		}
	}
	return false
}

type fileRevision struct {
	ID, Time string
	Size     int64
}

func (s *Server) versionFile(ctx context.Context, w http.ResponseWriter, p personalInput) (any, error) {
	m := s.dataBackups
	jobs, _ := s.jobs()
	var j DataBackupJobStored
	for _, job := range jobs {
		if job.ID == p.Job && job.Kind == "restic" {
			j = job
		}
	}
	if j.ID == "" || !covers(j, p.Path) || strings.ContainsAny(p.Path, "*?[]\\") || isProtectedSystemPath(p.Path, m.dataDir) {
		return nil, errors.New("请指定当前任务源范围内的文件绝对路径，不支持通配符")
	}
	m.mu.Lock()
	if m.isBusyLocked(j.ID) {
		m.mu.Unlock()
		return nil, errBackupBusy
	}
	found := false
	for _, current := range m.jobs {
		if current.ID == j.ID && current.UpdatedAt == j.UpdatedAt && covers(current, p.Path) {
			found = true
			j = current
		}
	}
	if !found {
		m.mu.Unlock()
		return nil, errors.New("任务已变更")
	}
	m.running[j.ID] = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.running, j.ID); delete(m.restoreTargets, j.ID); m.mu.Unlock() }()
	snaps, err := m.listResticSnapshots(ctx, j.ID)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(snaps, func(a, b ResticSnapshot) int { return strings.Compare(b.Time, a.Time) })
	env, extra, cleanup, err := m.buildResticEnvAndArgs(ctx, j)
	if err != nil {
		return nil, errors.New("仓库凭据无效")
	}
	defer cleanup()
	revisions := []fileRevision{}
	for i, snap := range snaps {
		if p.Action == "versions" {
			if i >= 30 {
				break
			}
		} else if snap.ID != p.Snapshot {
			continue
		}
		if !reBackupSnapshotID.MatchString(snap.ID) {
			continue
		}
		out, _, err := defaultDataBackupRunCmdSplit(ctx, "restic", prependResticExtraArgs(extra, []string{"ls", "--json", snap.ID, p.Path}), env)
		if err != nil {
			return nil, errors.New("无法读取快照目录")
		}
		for line := range strings.SplitSeq(out, "\n") {
			var node struct {
				Path, Type string
				Size       int64
			}
			if json.Unmarshal([]byte(line), &node) == nil && node.Path == p.Path && node.Type == "file" {
				revisions = append(revisions, fileRevision{snap.ID, snap.Time, node.Size})
				break
			}
		}
	}
	if p.Action == "versions" {
		return revisions, nil
	}
	if len(revisions) != 1 {
		return nil, errors.New("快照不属于此任务或未找到普通文件")
	}
	size := revisions[0].Size
	cmd := exec.CommandContext(ctx, "restic", prependResticExtraArgs(extra, []string{"dump", p.Snapshot, p.Path})...)
	cmd.Env = append(currentSanitizedEnv(), env...)
	if p.Action == "compare" {
		if size > 1<<20 {
			return nil, errors.New("只支持 1 MiB 以内文本比较")
		}
		b, e := cmd.Output()
		if e != nil || int64(len(b)) != size || slices.Contains(b, byte(0)) {
			return nil, errors.New("版本无法读取或不是文本")
		}
		return string(b), nil
	}
	var f *os.File
	var saved string
	if p.Action == "recover" {
		target, e := validateRestoreTargetDirWithDataDir(p.Target, m.dataDir)
		if p.Target == "/srv/storage" || p.Target == "/srv/data-ssd" || strings.HasPrefix(p.Target, "/srv/data-ssd/") {
			target, e = isAllowedBackupSourcePath(p.Target)
			if e == nil && isProtectedSystemPath(path.Join(target, "恢复-预检"), m.dataDir) {
				return nil, errors.New("禁止恢复到系统目录")
			}
		}
		if e != nil {
			return nil, e
		}
		if e = m.checkRestoreVolumes(ctx, j, target); e != nil {
			return nil, e
		}
		resolved, e := resolveBackupPathWithAncestor(target)
		if e != nil || resolved != target || pathUnder(target, j.Target) {
			return nil, errors.New("请选择仓库以外的非链接目录")
		}
		m.mu.Lock()
		m.restoreTargets[j.ID] = target
		m.mu.Unlock()
		root, e := os.OpenRoot(target)
		if e != nil {
			return nil, errors.New("请选择已存在的恢复目录")
		}
		defer root.Close()
		sub := "恢复-" + newDataBackupID()
		if e = root.Mkdir(sub, 0700); e != nil {
			return nil, e
		}
		name := path.Join(sub, path.Base(p.Path))
		saved = path.Join(target, name)
		f, e = root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, e
		}
		ok := false
		defer func() {
			if !ok {
				_ = root.Remove(name)
				_ = root.Remove(sub)
			}
		}()
		cmd.Stdout = f
		e = cmd.Run()
		info, statErr := f.Stat()
		closeErr := f.Close()
		if e != nil || statErr != nil || closeErr != nil || info.Size() != size {
			return nil, errors.New("恢复未完成")
		}
		if p.Value != "" {
			sum, err := fileDigest(ctx, saved)
			if err != nil || sum != p.Value {
				return nil, errDigestMismatch
			}
		}
		ok = true
		return saved, nil
	}
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(p.Path)}))
	w.Header().Set("Content-Length", fmt.Sprint(size))
	w.WriteHeader(200)
	_, copyErr := io.Copy(w, pipe)
	_ = pipe.Close()
	if cmd.Wait() != nil || copyErr != nil {
		panic(http.ErrAbortHandler)
	}
	return nil, nil
}

type protection struct {
	Path, Kind, Job, Status, Last, Verified, Sample string
	Risks                                           []string
}

func physicalDisks(ctx context.Context, f string) []string {
	for {
		if _, err := os.Stat(f); err == nil {
			break
		}
		parent := filepath.Dir(f)
		if parent == f {
			return nil
		}
		f = parent
	}
	src, e := exec.CommandContext(ctx, "findmnt", "-nro", "SOURCE", "-T", f).Output()
	if e != nil {
		return nil
	}
	dev, _, _ := strings.Cut(strings.TrimSpace(string(src)), "[")
	if !strings.HasPrefix(dev, "/dev/") {
		return nil
	}
	raw, e := exec.CommandContext(ctx, "lsblk", "-snro", "NAME,TYPE", dev).Output()
	if e != nil {
		return nil
	}
	var disks []string
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == "disk" {
			disks = append(disks, fields[0])
		}
	}
	return disks
}
func dockerPaths(ctx context.Context) (map[string]string, error) {
	ids, e := dockerRead(ctx, "ps", "-aq", "--no-trunc")
	if e != nil {
		return nil, e
	}
	args := []string{"inspect", "--type", "container", "--format", "{{json .Mounts}}"}
	for _, id := range strings.Fields(ids) {
		if dockerID.MatchString(id) {
			args = append(args, id)
		}
	}
	paths := map[string]string{}
	if len(args) == 5 {
		return paths, nil
	}
	out, e := dockerRead(ctx, args...)
	if e != nil {
		return nil, e
	}
	for line := range strings.SplitSeq(out, "\n") {
		var mounts []struct {
			Type, Source, Name string
			RW                 bool
		}
		if json.Unmarshal([]byte(line), &mounts) != nil {
			continue
		}
		for _, m := range mounts {
			if m.RW && strings.HasPrefix(m.Source, "/") {
				if m.Type == "volume" {
					paths[m.Source] = "命名卷 " + m.Name
				} else if m.Type == "bind" {
					paths[m.Source] = "绑定目录"
				}
			}
		}
	}
	return paths, nil
}
func (s *Server) coverage(ctx context.Context) ([]protection, []string) {
	jobs, _ := s.jobs()
	paths, e := dockerPaths(ctx)
	var warnings []string
	if e != nil {
		paths = map[string]string{}
		warnings = append(warnings, "Docker 挂载清单不可用")
	}
	mounts, e := s.fsDB.ListMounts()
	if e != nil {
		warnings = append(warnings, "挂载清单不可用")
	}
	for _, mount := range mounts {
		if mount.Kind == "local" {
			if paths[mount.Path] == "" {
				paths[mount.Path] = "文件空间"
			}
		}
	}
	for _, j := range jobs {
		for _, src := range j.SourcePaths {
			if paths[src] == "" {
				paths[src] = "备份源"
			}
		}
	}
	var rows []protection
	cache := map[string][]string{}
	disks := func(f string) []string {
		if d, ok := cache[f]; ok {
			return d
		}
		cache[f] = physicalDisks(ctx, f)
		return cache[f]
	}
	for f, k := range paths {
		matched := false
		for _, j := range jobs {
			if !covers(j, f) {
				continue
			}
			matched = true
			r := protection{f, k, j.Name, "已配置", j.LastSuccessAt, j.VerifiedAt, j.LastSampleAt, nil}
			if !j.Enabled || j.Schedule == "off" {
				r.Risks = append(r.Risks, "无自动计划")
			}
			if j.LastSuccessAt == "" {
				r.Risks = append(r.Risks, "尚未成功")
			}
			if len(j.Excludes) > 0 {
				r.Risks = append(r.Risks, "有排除规则，需核对")
			}
			if j.credentialError() != "" {
				r.Risks = append(r.Risks, "凭据异常")
			}
			if j.LastStatus == "error" || j.VerifyFailed {
				r.Risks = append(r.Risks, "备份或校验失败")
			}
			if j.RcloneMode == "sync" {
				r.Risks = append(r.Risks, "镜像会传播删除")
			}
			if strings.HasPrefix(j.Target, "/") {
				a, b := disks(f), disks(j.Target)
				if len(a)*len(b) == 0 {
					r.Risks = append(r.Risks, "磁盘归属未知")
				} else if slices.ContainsFunc(a, func(d string) bool { return slices.Contains(b, d) }) {
					r.Risks = append(r.Risks, "同物理盘")
				} else {
					r.Status = "跨盘计划"
				}
				if total, free := diskRoom(ctx, j.Target); total > 0 && free < total/10 {
					r.Risks = append(r.Risks, "目标剩余不足 10%")
				}
			} else {
				r.Status = "远程计划 · 需确认异地"
			}
			rows = append(rows, r)
		}
		if !matched {
			rows = append(rows, protection{Path: f, Kind: k, Status: "未覆盖", Risks: []string{"未配置整目录备份"}})
		}
	}
	slices.SortFunc(rows, func(a, b protection) int { return strings.Compare(a.Path+a.Job, b.Path+b.Job) })
	return rows, warnings
}
