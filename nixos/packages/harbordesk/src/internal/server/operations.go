package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/stackpier"
	"harbordesk/internal/syshelper"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type serviceLink struct {
	Name, Host, Mode string
	Port             int
}
type operationsPlan struct {
	Unmount                                             bool
	Start, End, Rate, OfflineDays, QuietStart, QuietEnd int
	Paused, Idle                                        bool
	Append, Rotation                                    []string
	Links                                               []serviceLink
	Checks                                              []checkScope
	Archives                                            []string
	ArchiveImages, ArchiveSQL, Weekly, BeforeUpdate     bool
	ArchiveHot, ArchiveEncrypt                          bool
	ArchiveMaxMountMiB                                  int
	ArchiveExcludes                                     []string
	Keep, KeepDays, KeepGiB                             int
	MirrorEnabled                                       bool
	MirrorTarget                                        string
	MirrorKeep, MirrorMaxMiB                            int
	BgNice                                              bool
	BgCPUQuota, BgMemMiB                                int
}
type checkScope struct {
	Mount int64
	Path  string
}

func (p operationsPlan) retention() stackpier.BundleRetention {
	return stackpier.BundleRetention{Count: p.Keep, Days: p.KeepDays, GiB: p.KeepGiB}
}
func (s *Server) plan() operationsPlan {
	var plan operationsPlan
	_ = json.Unmarshal([]byte(s.pref("ops-plan")), &plan)
	return plan
}
func (s *Server) savePlan(p operationsPlan) error {
	for _, n := range []int{p.Start, p.End, p.QuietStart, p.QuietEnd} {
		if n < 0 || n > 23 {
			return errors.New("时段需为 0 至 23 点")
		}
	}
	if p.KeepDays < 0 || p.KeepDays > 3650 || p.KeepGiB < 0 || p.KeepGiB > 1048576 || p.Keep < 0 || p.Keep > 365 || p.Rate < 0 || p.Rate > 10240 || p.OfflineDays < 0 || p.OfflineDays > 365 || len(p.Links) > 24 || len(p.Checks) > 20 || len(p.Archives) > 16 || len(p.Rotation) > 32 || len(p.Append) > 128 || p.ArchiveMaxMountMiB < 0 || p.ArchiveMaxMountMiB > 1048576 || len(p.ArchiveExcludes) > 32 || p.MirrorKeep < 0 || p.MirrorKeep > 60 || p.MirrorMaxMiB < 0 || p.MirrorMaxMiB > 16384 || (p.BgCPUQuota != 0 && (p.BgCPUQuota < 10 || p.BgCPUQuota > 100)) || (p.BgMemMiB != 0 && (p.BgMemMiB < 256 || p.BgMemMiB > 8192)) {
		return errors.New("计划超出限制")
	}
	for _, v := range p.Links {
		if !dnsName.MatchString(v.Name) || (!dnsName.MatchString(v.Host) && net.ParseIP(v.Host) == nil) || v.Port < 1 || v.Port > 65535 || !slices.Contains([]string{"http", "https", "tcp", "dns"}, v.Mode) {
			return errors.New("连接检查项格式错误")
		}
	}
	for _, name := range p.Archives {
		if !dnsName.MatchString(name) {
			return errors.New("应用栈名无效")
		}
	}
	for _, v := range p.Checks {
		m, e := s.localRoot(v.Mount, false)
		if e != nil {
			return e
		}
		if _, e = s.filePath(m, v.Path); e != nil {
			return e
		}
	}
	raw, e := json.Marshal(p)
	if e != nil {
		return e
	}
	old := s.plan()
	if err := s.setPref("ops-plan", string(raw)); err != nil {
		return err
	}
	if !slices.Equal(old.Links, p.Links) {
		_ = s.setPref("ops-links", "[]")
		_ = s.setPref("ops-links-at", "")
		for _, l := range old.Links {
			if !slices.Contains(p.Links, l) {
				_, _ = s.fsDB.SQL.Exec("UPDATE ops_incidents SET closed=?,detail=? WHERE name=? AND closed=0", time.Now().Unix(), "已移除检查项", l.label())
			}
		}
	}
	return nil
}
func inHours(h, start, end int) bool {
	return start < end && h >= start && h < end || start > end && (h >= start || h < end)
}
func (s *Server) waitReason(p operationsPlan, now time.Time) string {
	if p.Paused {
		return "已暂停自动维护"
	}
	if p.Start != p.End && !inHours(now.Hour(), p.Start, p.End) {
		return "等待维护窗口"
	}
	if s.upsOnLowBattery() {
		return "低电量"
	}
	if s.pref("hold") == "1" {
		return "异常文件活动保护中"
	}
	if s.dataBackups != nil {
		s.dataBackups.mu.Lock()
		busy := len(s.dataBackups.running) > 0
		s.dataBackups.mu.Unlock()
		if busy {
			return "备份任务运行中"
		}
	}
	if s.usbCopy != nil {
		s.usbCopy.mu.Lock()
		busy := len(s.usbCopy.running) > 0
		s.usbCopy.mu.Unlock()
		if busy {
			return "USB 拷贝中"
		}
	}
	if p.Idle {
		if b, err := os.ReadFile("/proc/meminfo"); err == nil {
			for line := range strings.SplitSeq(string(b), "\n") {
				if strings.HasPrefix(line, "MemAvailable:") {
					var kib uint64
					if _, err := fmt.Sscanf(line, "MemAvailable: %d", &kib); err == nil && kib < 1024*1024 {
						return "可用内存不足 1 GiB"
					}
				}
			}
		}
		for _, t := range s.fsServer.Tasks.List() {
			if t.Status == "running" || t.Status == "queued" {
				return "操作中心有任务"
			}
		}
		b, _ := os.ReadFile("/proc/loadavg")
		if f := strings.Fields(string(b)); len(f) > 0 {
			if n, _ := strconv.ParseFloat(f[0], 64); n > 1 {
				return "主机繁忙"
			}
		}
	}
	return ""
}

type incident struct {
	Name, Detail                string
	Opened, Last, Closed, Muted int64
	Count                       int
}

func (s *Server) incidents() []incident {
	rows, e := s.fsDB.Reader().Query("SELECT name,detail,opened,last,closed,muted,count FROM ops_incidents ORDER BY closed=0 DESC,last DESC LIMIT 100")
	if e != nil {
		return nil
	}
	defer rows.Close()
	out := []incident{}
	for rows.Next() {
		var i incident
		if rows.Scan(&i.Name, &i.Detail, &i.Opened, &i.Last, &i.Closed, &i.Muted, &i.Count) == nil {
			out = append(out, i)
		}
	}
	return out
}
func (s *Server) observe(name, detail string, bad bool) {
	now := time.Now()
	t := now.Unix()
	if !bad {
		var sent, muted int64
		if e := s.fsDB.SQL.QueryRow("UPDATE ops_incidents SET closed=?,last=? WHERE name=? AND closed=0 RETURNING sent,muted", t, t, name).Scan(&sent, &muted); e == nil {
			s.event("已恢复", name)
			p := s.plan()
			if sent > 0 && muted <= t && !inHours(now.Hour(), p.QuietStart, p.QuietEnd) {
				s.handleEngineAlert("backup", "resolved", "ops:"+name, name, "检查恢复正常")
			}
		}
		return
	}
	var muted, sent int64
	e := s.fsDB.SQL.QueryRow("INSERT INTO ops_incidents(name,detail,opened,last) VALUES(?,?,?,?) ON CONFLICT(name) DO UPDATE SET detail=excluded.detail,last=excluded.last,opened=CASE WHEN closed=0 THEN opened ELSE excluded.opened END,count=CASE WHEN closed=0 THEN count+1 ELSE 1 END,sent=CASE WHEN closed=0 THEN sent ELSE 0 END,closed=0 RETURNING muted,sent", name, detail, t, t).Scan(&muted, &sent)
	if e != nil || muted > t || sent != 0 {
		return
	}
	p := s.plan()
	if inHours(now.Hour(), p.QuietStart, p.QuietEnd) {
		return
	}
	res, e := s.fsDB.SQL.Exec("UPDATE ops_incidents SET sent=? WHERE name=? AND sent=0 AND closed=0", t, name)
	if e == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			s.event("告警", name+" · "+detail)
			s.handleEngineAlert("backup", "warning", "ops:"+name, name, detail)
		}
	}
}
func (s *Server) privateRestoreDir(ctx context.Context, dir string) error {
	var roots []string
	if raw := os.Getenv("HD_SHARE_PATHS"); raw != "" && json.Unmarshal([]byte(raw), &roots) != nil {
		return errors.New("无法核对共享目录")
	}
	var status syshelper.SMBStatus
	if helper := s.hostMgr().helper; helper.SocketExists() {
		if e := helper.Call(ctx, "smb.status", "system", nil, &status); e != nil {
			return errors.New("无法核对 SMB 共享，请检查系统助手")
		}
	} else {
		status = readOnlySMBStatus()
		if strings.Contains(status.Notice, "无权读取") {
			return errors.New("无法读取托管共享配置")
		}
	}
	for _, sh := range status.Config.Shares {
		roots = append(roots, sh.Path)
	}
	rows, err := s.fsDB.Reader().QueryContext(ctx, "SELECT m.path,s.rel_path FROM shares s JOIN mounts m ON m.id=s.mount_id WHERE m.kind='local' AND s.is_dir=1")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var base, rel string
		if e := rows.Scan(&base, &rel); e != nil {
			return e
		}
		roots = append(roots, filepath.Join(base, rel))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, root := range roots {
		if real, e := filepath.EvalSymlinks(root); e == nil {
			root = real
		}
		if filepath.Clean(root) == "/" || pathUnder(dir, root) {
			return errors.New("目标位于已知共享目录中，请选择未共享的空目录")
		}
	}
	return nil
}

// Bind confirmation to the preview, including the actual volume and chosen ports.
func restoreConfirmation(id string, vol backupVolume, plan *stackpier.RecoveryPlan) string {
	raw, _ := json.Marshal([]any{id, vol, plan})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func (s *Server) operations(ctx context.Context, p personalInput) (any, error) {
	switch p.Action {
	case "appLiveDrill":
		if s.spApp == nil || p.Job == "" {
			return nil, errors.New("请选择应用迁移包")
		}
		return s.spApp.LiveDrillBundle(ctx, p.Job, p.Password)
	case "resilience":
		return s.resilienceScorecard(ctx), nil
	case "runHotMirror":
		plan := s.plan()
		target := strings.TrimSpace(p.Target)
		if target == "" {
			target = plan.MirrorTarget
		}
		return s.runHotMirror(ctx, target, p.Password, plan.MirrorKeep, plan.MirrorMaxMiB)
	case "verifyHotMirror":
		return s.verifyLatestMirror(p.Password)
	case "verifyAllSamples":
		return s.verifyAllResticSamples(ctx)
	case "governance":
		return s.memoryGovernance(ctx), nil
	case "driftAudit":
		return s.declarativeAudit(ctx, ""), nil
	case "importDR":
		return s.importDRRehearsal(p.Value)
	case "snapraid":
		return s.snapraidOverview(ctx), nil
	case "migratePreflight":
		return s.migratePreflight(ctx, p.Path, p.Target)
	case "migrateCopy":
		return s.migrateCopy(ctx, p.Path, p.Target, p.Query, p.Recursive)
	case "appRestore", "restorePlan":
		m, e := s.localRoot(p.Mount, true)
		if e != nil {
			return nil, e
		}
		dir, e := s.filePath(m, p.Path)
		if e != nil {
			return nil, e
		}
		if s.spApp == nil || p.Path == "" {
			return nil, errors.New("请选择专用的非共享子目录")
		}
		if entries, e := os.ReadDir(dir); e != nil || len(entries) != 0 {
			return nil, errors.New("请使用空目录")
		}
		vol, e := probeBackupVolume(ctx, dir)
		if e != nil {
			return nil, e
		}
		if e := s.privateRestoreDir(ctx, dir); e != nil {
			return nil, e
		}
		plan, err := s.spApp.PlanRecoveryWithPassphrase(ctx, p.Job, p.Password, dir, p.Format, p.Names)
		if err != nil {
			return nil, err
		}
		token := restoreConfirmation(p.Job, vol, plan)
		if p.Action == "restorePlan" {
			return struct {
				*stackpier.RecoveryPlan
				Confirmation string
			}{plan, token}, nil
		}
		if p.Value != "RESTORE" || p.Query != token {
			return nil, errors.New("请先核对恢复清单")
		}
		return true, s.spApp.RestoreBundleWithPassphrase(p.Job, p.Password, dir, plan, func(run context.Context) error {
			current, err := s.localRoot(p.Mount, true)
			if err != nil {
				return err
			}
			path, err := s.filePath(current, p.Path)
			if err != nil || path != dir {
				return errors.New("目标路径已变化，请重新核对")
			}
			after, err := probeBackupVolume(run, path)
			if err != nil || after != vol {
				return errors.New("目标磁盘已变化，请重新核对")
			}
			return s.privateRestoreDir(run, path)
		})
	case "plan":
		if p.Plan == nil {
			return nil, errors.New("缺少配置")
		}
		return true, s.savePlan(*p.Plan)
	case "ack":
		if !slices.Contains([]int64{0, 1, 24}, p.Since) {
			return nil, errors.New("静默时长无效")
		}
		_, e := s.fsDB.SQL.Exec("UPDATE ops_incidents SET muted=?,sent=0 WHERE name=?", time.Now().Unix()+3600*p.Since, p.Name)
		return true, e
	case "incidents":
		return s.incidents(), nil
	case "checkLinks":
		return s.checkLinks(ctx, s.plan().Links, false), nil
	case "systemPlan", "checkRelease":
		return s.systemPlan(ctx, p)
	case "operations":
		plan := s.plan()
		mounts, _ := s.fsDB.ListMounts()
		local := []map[string]any{}
		for _, m := range mounts {
			if m.Kind == "local" {
				local = append(local, map[string]any{"id": m.ID, "name": m.Name})
			}
		}
		var links []string
		_ = json.Unmarshal([]byte(s.pref("ops-links")), &links)
		return map[string]any{
			"plan":           plan,
			"links":          links,
			"checkedAt":      s.pref("ops-links-at"),
			"incidents":      s.incidents(),
			"reason":         s.waitReason(plan, time.Now()),
			"mounts":         local,
			"usb":            s.usbCopy.listTasks(),
			"jobs":           s.versionSources(),
			"last":           s.pref("ops-last"),
			"resilience":     s.resilienceScorecard(ctx),
			"throttleCap":    probeThrottleCapabilities(),
		}, nil
	}
	return nil, errors.New("不支持的操作")
}

// A slow connectivity check must not block the USB eject queue or backup timer.
func (s *Server) linkLoop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var previous [32]byte
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			links := s.plan().Links
			if len(links) == 0 {
				last = time.Time{}
				continue
			}
			fingerprint := linkFingerprint(ctx, links)
			if previous == fingerprint && now.Sub(last) < 5*time.Minute-time.Second {
				continue
			}
			previous = fingerprint
			s.checkLinks(ctx, links, true)
			last = now
		}
	}
}
func linkFingerprint(ctx context.Context, links []serviceLink) [32]byte {
	sub, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	h := sha256.New()
	_ = json.NewEncoder(h).Encode(links)
	if addrs, e := net.InterfaceAddrs(); e == nil {
		for _, a := range addrs {
			fmt.Fprintln(h, a.String())
		}
	}
	// Include target containers too: a host port can belong to a different stack.
	ids, e := dockerRead(sub, "ps", "--no-trunc", "-q")
	if e == nil && ids != "" {
		args := []string{"inspect", "--type", "container", "--format", "{{.Id}} {{.State.StartedAt}} {{json .NetworkSettings.Networks}} {{json .NetworkSettings.Ports}}"}
		for _, id := range strings.Fields(ids) {
			if dockerID.MatchString(id) {
				args = append(args, id)
			}
		}
		if raw, e := dockerRead(sub, args...); e == nil {
			fmt.Fprint(h, raw)
		}
	}
	return [32]byte(h.Sum(nil))
}

func (l serviceLink) label() string {
	return fmt.Sprintf("%s → %s %s:%d", l.Name, l.Mode, l.Host, l.Port)
}
func (s *Server) checkLinks(ctx context.Context, links []serviceLink, record bool) []string {
	results := []string{}
	for _, l := range links {
		if ctx.Err() != nil {
			break
		}
		name := l.label()
		sub, cancel := context.WithTimeout(ctx, 10*time.Second)
		status := probeLink(sub, l)
		cancel()
		results = append(results, name+" · "+status)
		if record && ctx.Err() == nil && slices.Contains(s.plan().Links, l) {
			s.observe(name, status, !strings.HasPrefix(status, "正常"))
		}
	}
	if record && ctx.Err() == nil && slices.Equal(s.plan().Links, links) {
		_ = s.setPref("ops-links-at", time.Now().Format(time.DateTime))
		raw, _ := json.Marshal(results)
		_ = s.setPref("ops-links", string(raw))
	}
	return results
}
func probeLink(ctx context.Context, l serviceLink) string {
	raw, e := dockerRead(ctx, "inspect", "--type", "container", "--format", "{{.Name}} {{.Id}} {{.State.Status}}", l.Name)
	f := strings.Fields(raw)
	if e != nil || len(f) != 3 || f[0] != "/"+l.Name || !dockerID.MatchString(f[1]) {
		return "容器不存在或 Docker 不可用"
	}
	if f[2] != "running" {
		return "容器未运行"
	}
	id := f[1]
	port := strconv.Itoa(l.Port)
	switch l.Mode {
	case "dns":
		_, e = dockerRead(ctx, "exec", id, "getent", "hosts", l.Host)
		if e != nil {
			_, e = dockerRead(ctx, "exec", id, "nslookup", l.Host)
		}
	case "tcp":
		_, e = dockerRead(ctx, "exec", id, "nc", "-z", "-w", "5", l.Host, port)
	case "http", "https":
		url := l.Mode + "://" + net.JoinHostPort(l.Host, port) + "/"
		var result string
		result, e = dockerRead(ctx, "exec", id, "curl", "-q", "--noproxy", "*", "-s", "-o", "/dev/null", "-w", "%{http_code}", "--max-time", "6", url)
		if e == nil {
			n, _ := strconv.Atoi(result)
			if n >= 200 && n < 400 {
				return "正常 HTTP " + result
			}
			return fmt.Sprintf("HTTP %d", n)
		}
		if strings.Contains(e.Error(), "executable file not found") {
			_, e = dockerRead(ctx, "exec", id, "wget", "-T", "6", "--spider", url)
		}
	default:
		return "无效协议"
	}
	if e != nil {
		if strings.Contains(e.Error(), "executable file not found") {
			return "容器缺少探测工具"
		}
		return "连接失败，检查解析、端口、路由及防火墙"
	}
	return "正常"
}

// Capture the exact media generation before the copy, and never unmount a replacement.
func (s *Server) afterUSB(task USBCopyTaskStored) func() {
	p := s.plan()
	if !p.Unmount || task.SyncMode != "copy" || !slices.Contains(p.Rotation, task.ID) {
		return nil
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	for _, v := range s.mediaLast {
		if v.External && v.Mounted && v.Instance != "" && v.MountPoint != "" && pathUnder(task.TargetPath, v.MountPoint) {
			return func() {
				select {
				case s.unmountQueue <- v:
				default:
					s.event("USB", "卸载队列忙，请手动卸载 "+v.Name)
				}
			}
		}
	}
	return nil
}
func (s *Server) monitorLoop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case v := <-s.unmountQueue:
			// Wait for the completing file task to release its mount reservation.
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			p := s.plan()
			if !p.Unmount || !slices.ContainsFunc(p.Rotation, func(id string) bool { return s.usbMatch(id, &v) }) {
				continue
			}
			s.mediaMu.Lock()
			stillAttached := s.mediaLast[v.ID].Mounted && s.mediaLast[v.ID].Instance == v.Instance
			s.mediaMu.Unlock()
			if !stillAttached {
				continue
			}
			_, err := s.refreshMedia(ctx, "system", syshelper.MediaRequest{Action: "unmount", ID: v.ID, Instance: v.Instance})
			if err != nil {
				s.event("USB", "未自动卸载 "+v.Name+" · "+err.Error())
			} else {
				s.event("USB", "已卸载 "+v.Name)
			}
		case now := <-tick.C:
			p := s.plan()
			if now.Minute()%5 == 0 {
				if p.OfflineDays > 0 {
					for _, u := range s.usbCopy.listTasks() {
						if slices.Contains(p.Rotation, u.ID) {
							last, e := time.Parse(time.RFC3339, u.LastSuccessAt)
							s.observe("离线副本 · "+u.Name, "请连接对应轮换盘并完成拷贝", e != nil || now.Sub(last) > time.Duration(p.OfflineDays)*24*time.Hour)
						}
					}
				}
				bad, err := failedUnits(ctx)
				if ctx.Err() != nil {
					return
				}
				s.observe("主机服务检查不可用", "无法读取 systemd 状态，请核对系统服务", err != nil)
				if err == nil {
					s.observe("主机服务异常", "检查 systemd 单元 "+bad, bad != "")
				}
				s.restartCheck(ctx)
			}
		}
	}
}
func (s *Server) restartCheck(ctx context.Context) {
	child, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	raw, e := dockerRead(child, "ps", "-aq", "--no-trunc")
	if e != nil || raw == "" {
		return
	}
	ids := strings.Fields(raw)
	for _, id := range ids {
		if !dockerID.MatchString(id) {
			return
		}
	}
	raw, e = dockerRead(child, append([]string{"inspect", "--type", "container", "--format", "{{.Name}} {{.Id}} {{.RestartCount}}"}, ids...)...)
	if e != nil {
		return
	}
	var previous map[string]int
	_ = json.Unmarshal([]byte(s.pref("ops-restarts")), &previous)
	next := map[string]int{}
	disk := fsops.StatDisk(s.cfg.DataDir)
	for line := range strings.SplitSeq(raw, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		n, e := strconv.Atoi(f[2])
		if e != nil {
			continue
		}
		next[f[1]] = n
		if last, ok := previous[f[1]]; ok {
			detail := fmt.Sprintf("连续两次采样间重启 %d 次，请查看容器日志", n-last)
			if disk.Total > 0 && disk.Free < disk.Total/20 {
				detail += "；工作台所在盘可用空间不足 5%，请优先检查存储"
			}
			s.observe("容器频繁重启 · "+strings.TrimPrefix(f[0], "/"), detail, n-last >= 3)
		}
	}
	if data, e := json.Marshal(next); e == nil {
		_ = s.setPref("ops-restarts", string(data))
	}
}
func (s *Server) operationsLoop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			p := s.plan()
			if s.waitReason(p, now) != "" {
				continue
			}
			today := now.Format("2006-01-02")
			for _, v := range p.Checks {
				k := fmt.Sprintf("patrol:%d:%s", v.Mount, v.Path)
				if s.pref(k) == today {
					continue
				}
				if slices.ContainsFunc(s.sleepingMounts(ctx), func(root string) bool {
					m, _ := s.fsDB.GetMountByID(v.Mount)
					return m == nil || pathUnder(m.Path, root)
				}) {
					continue
				}
				_, e := s.inspectFiles(ctx, personalInput{Action: "patrol", Mount: v.Mount, Path: v.Path}, true)
				if ctx.Err() != nil {
					return
				}
				if e == nil {
					_ = s.setPref(k, today)
				} else if !errors.Is(e, errPostpone) {
					s.observe("巡检失败 · "+k, e.Error(), true)
					_ = s.setPref(k, today)
				}
				break
			}
			if (!p.Weekly || now.Weekday() == time.Sunday) && s.spApp != nil && s.waitReason(p, time.Now()) == "" {
				s.scheduleArchive(ctx, p, today)
			}
			if p.MirrorEnabled && strings.TrimSpace(p.MirrorTarget) != "" && s.pref("mirror:day") != today && s.waitReason(p, time.Now()) == "" {
				_ = s.setPref("mirror:day", today)
				_, mErr := s.runHotMirror(ctx, p.MirrorTarget, "", p.MirrorKeep, p.MirrorMaxMiB)
				if mErr != nil {
					s.observe("跨盘热镜像失败", mErr.Error(), true)
				} else {
					s.observe("跨盘热镜像失败", "", false)
				}
			}
		}
	}
}

// Persist the attempt before stopping containers. Only a busy queue is retried
// this day. A process restart or failed export must not repeatedly stop a stack.
func (s *Server) scheduleArchive(ctx context.Context, p operationsPlan, today string) {
	for _, name := range p.Archives {
		k := "archive:" + name
		previous := s.pref(k)
		if previous == today {
			continue
		}
		if err := s.setPref(k, today); err != nil {
			s.observe("归档提交失败 · "+name, "无法保存计划执行状态", true)
			return
		}
		var pass string
		if p.ArchiveEncrypt {
			var pErr error
			pass, pErr = s.hotMirrorPassphrase("")
			if pErr != nil {
				s.observe("归档提交失败 · "+name, pErr.Error(), true)
				continue
			}
		}
		opts := stackpier.BundleOptions{
			SQLDump:      p.ArchiveSQL,
			Images:       p.ArchiveImages,
			Hot:          p.ArchiveHot,
			ExcludePaths: p.ArchiveExcludes,
			MaxMountMiB:  p.ArchiveMaxMountMiB,
			Passphrase:   pass,
			Automatic:    true,
		}
		started, err := s.spApp.ScheduleBundleOpts(ctx, name, opts, p.retention())
		if ctx.Err() != nil {
			return
		}
		if !started {
			if err == nil {
				if err = s.setPref(k, previous); err == nil {
					continue
				}
			}
			s.observe("归档提交失败 · "+name, err.Error(), true)
			continue
		}
		s.observe("归档提交失败 · "+name, "", false)
		summary := "归档完成 · " + name
		if err != nil {
			summary = "归档失败 · " + name + " · " + err.Error()
		}
		s.observe("定时归档失败 · "+name, summary, err != nil)
		_ = s.setPref("ops-last", time.Now().Format(time.DateTime)+" "+summary)
		s.event("应用归档", summary)
		return
	}
}
func failedUnits(ctx context.Context) (string, error) {
	sub, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	b, e := exec.CommandContext(sub, "systemctl", "--failed", "--no-legend", "--plain", "--no-pager").Output()
	if e != nil {
		return "无法读取", e
	}
	var units []string
	for l := range strings.SplitSeq(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			units = append(units, f[0])
		}
	}
	return strings.Join(units, ", "), nil
}

func changedLinks(a, b, rel, suffix string) []string {
	files := func(base string) map[string]string {
		dir := filepath.Join(base, rel)
		result := map[string]string{}
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), suffix) {
				target, err := filepath.EvalSymlinks(filepath.Join(dir, entry.Name()))
				if err == nil {
					result[entry.Name()] = target
				}
			}
		}
		return result
	}
	old, next := files(a), files(b)
	var changes []string
	for k, v := range old {
		if next[k] == "" {
			changes = append(changes, "− "+k)
		} else if next[k] != v {
			changes = append(changes, "~ "+k)
		}
	}
	for k := range next {
		if old[k] == "" {
			changes = append(changes, "+ "+k)
		}
	}
	slices.Sort(changes)
	return changes
}

var releaseHash = regexp.MustCompile("^[a-f0-9]{64}$")

func (s *Server) systemPlan(ctx context.Context, p personalInput) (any, error) {
	if p.Action == "checkRelease" {
		v := map[string]string{}
		for l := range strings.SplitSeq(strings.TrimSpace(p.Value), "\n") {
			k, val, ok := strings.Cut(strings.TrimSpace(l), "=")
			if !ok || v[k] != "" {
				return nil, errors.New("无效的 .release 清单")
			}
			v[k] = val
		}
		if len(v) != 3 || !releaseHash.MatchString(v["sha256"]) || !regexp.MustCompile("^[0-9a-f]{7,64}$").MatchString(v["commit"]) || !regexp.MustCompile("^[v]?[0-9]+[.][0-9]+[.][0-9]+([-+][a-zA-Z0-9.]+)?$").MatchString(v["version"]) {
			return nil, errors.New("请导入发布脚本生成的 .release 清单")
		}
		if p.Query != "" && p.Query != v["sha256"] {
			return nil, errors.New("ISO 摘要不匹配")
		}
		b, _ := json.Marshal(v)
		if e := s.setPref("ops-release", string(b)); e != nil {
			return nil, e
		}
	}
	var release map[string]string
	_ = json.Unmarshal([]byte(s.pref("ops-release")), &release)
	current, _ := filepath.EvalSymlinks("/run/current-system")
	booted, _ := filepath.EvalSymlinks("/run/booted-system")
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	var drift []string
	if current != "" && booted != "" && current != booted {
		for _, key := range []string{"kernel", "kernel-modules", "initrd", "sw/bin"} {
			a, _ := filepath.EvalSymlinks(filepath.Join(current, key))
			b, _ := filepath.EvalSymlinks(filepath.Join(booted, key))
			if a != b {
				drift = append(drift, key)
			}
		}
	}
	var units, commands []string
	if booted != "" && current != "" && current != booted {
		units = changedLinks(booted, current, "etc/systemd/system", ".service")
		commands = changedLinks(booted, current, "sw/bin", "")
	}
	var space string
	if d := fsops.StatDisk("/nix/store"); d.Total > 0 {
		space = fmt.Sprintf("Nix Store 所在分区可用 %.1f GiB / %.1f GiB", float64(d.Free)/(1<<30), float64(d.Total)/(1<<30))
	}
	failed, _ := failedUnits(ctx)
	audit := s.declarativeAudit(ctx, "")
	return map[string]any{"units": units, "packages": commands, "store": space, "current": current, "booted": booted, "kernel": strings.TrimSpace(string(kernel)), "drift": drift, "failed": failed, "version": Version, "git": currentRevision(), "release": release, "iso": os.Getenv("HD_ISO_VERSION"), "audit": audit}, nil
}
