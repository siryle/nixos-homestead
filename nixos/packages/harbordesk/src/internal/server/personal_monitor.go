package server

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"harbordesk/internal/syshelper"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type personalRule struct {
	Trigger, Action, Target string
	Enabled                 bool
	Minutes                 int
}
type personalEvent struct {
	At           int64
	Kind, Detail string
}
type spaceTrend struct {
	Name       string
	Used, Free int64
	Delta      map[int]*int64
	Days       *int64
	Growth     map[string]int64
}

func (s *Server) initPersonal() error {
	if _, err := s.fsDB.SQL.Exec("CREATE TABLE IF NOT EXISTS personal_usage(day INTEGER PRIMARY KEY,totals TEXT NOT NULL)"); err != nil {
		return err
	}
	_, e := s.fsDB.SQL.Exec("CREATE TABLE IF NOT EXISTS personal_settings(k TEXT PRIMARY KEY,v TEXT);CREATE TABLE IF NOT EXISTS personal_events(at INTEGER,kind TEXT,detail TEXT);CREATE TABLE IF NOT EXISTS personal_space(id INTEGER,day INTEGER,used INTEGER,dirs TEXT,PRIMARY KEY(id,day))")
	if e != nil {
		return e
	}
	if _, e = s.fsDB.SQL.Exec(`CREATE TABLE IF NOT EXISTS ops_incidents(name TEXT PRIMARY KEY,detail TEXT NOT NULL,opened INTEGER,last INTEGER,closed INTEGER DEFAULT 0,muted INTEGER DEFAULT 0,count INTEGER DEFAULT 1,sent INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS ops_baseline(scope TEXT,name TEXT,size INTEGER,mtime INTEGER,hash TEXT,PRIMARY KEY(scope,name));
CREATE TABLE IF NOT EXISTS ops_meta(k TEXT PRIMARY KEY,v TEXT NOT NULL);`); e != nil {
		return e
	}
	s.dataBackups.protected = func(id string) bool {
		var raw string
		if e := s.fsDB.Reader().QueryRow("SELECT v FROM personal_settings WHERE k='ops-plan'").Scan(&raw); e != nil {
			return !errors.Is(e, sql.ErrNoRows)
		}
		var p operationsPlan
		return json.Unmarshal([]byte(raw), &p) != nil || slices.Contains(p.Append, id)
	}
	s.dataBackups.throttle = func() int { return s.plan().Rate }
	origRun := s.dataBackups.runCmd
	s.dataBackups.runCmd = func(ctx context.Context, name string, args []string, extraEnv []string) (string, error) {
		p := s.plan()
		wName, wArgs := wrapThrottledCommand(ThrottlePolicy{BgNice: p.BgNice, BgCPUQuota: p.BgCPUQuota, BgMemMiB: p.BgMemMiB}, name, args)
		return origRun(ctx, wName, wArgs, extraEnv)
	}
	guard := func() bool { return s.pref("hold") == "1" }
	s.dataBackups.guard = guard
	s.unmountQueue = make(chan syshelper.MediaVolume, 32)
	s.usbCopy.afterSuccess = s.afterUSB
	s.usbCopy.guard = guard
	s.usbCopy.preflight = s.syncCheck
	s.dataBackups.preflight = s.syncCheck
	return nil
}

type syncPreflight func(context.Context, []string, []string) error

func (s *Server) syncCheck(ctx context.Context, args, env []string) error {
	if s.pref("hold") == "1" {
		return errors.New("镜像同步已暂停")
	}
	if !slices.ContainsFunc(s.rules(), func(r personalRule) bool { return r.Enabled && r.Trigger == "activity" && r.Action == "hold" }) {
		return nil
	}
	// Report only destination-only files. Listing every unchanged file can
	// exceed the bounded output buffer on a large, healthy mirror.
	dry := append(slices.Clone(args), "--dry-run", "--missing-on-src", "-")
	stdout, _, e := defaultDataBackupRunCmdSplit(ctx, "rclone", dry, env)
	if e != nil {
		return errors.New("镜像预检未完成，已停止本次同步")
	}
	n := 0
	for line := range strings.SplitSeq(stdout, "\n") {
		if line != "" {
			n++
		}
	}
	if n >= 80 {
		_ = s.setPref("hold", "1")
		msg := fmt.Sprintf("镜像预检将删除 %d 项，已暂停同步", n)
		s.event("异常活动", msg)
		s.handleEngineAlert("backup", "warning", "sync-delete", "文件异常活动", msg)
		return errors.New(msg)
	}
	if s.pref("hold") == "1" {
		return errors.New("镜像同步已暂停")
	}
	return nil
}
func (s *Server) pref(k string) string {
	var v string
	_ = s.fsDB.Reader().QueryRow("SELECT v FROM personal_settings WHERE k=?", k).Scan(&v)
	return v
}
func (s *Server) setPref(k, v string) error {
	_, e := s.fsDB.SQL.Exec("INSERT OR REPLACE INTO personal_settings VALUES(?,?)", k, v)
	return e
}
func (s *Server) event(kind, detail string) {
	_, _ = s.fsDB.SQL.Exec("INSERT INTO personal_events VALUES(?,?,?)", time.Now().Unix(), kind, detail)
}
func (s *Server) rules() []personalRule {
	var rs []personalRule
	_ = json.Unmarshal([]byte(s.pref("rules")), &rs)
	return rs
}
func validRule(r personalRule) bool {
	if r.Minutes < 5 || r.Minutes > 43200 || len(r.Target) > 256 || !slices.Contains([]string{"activity", "space", "daily", "usb", "ups", "failure", "container", "weekly", "unprotected"}, r.Trigger) {
		return false
	}
	switch r.Action {
	case "notify":
		return true
	case "hold":
		return r.Trigger == "activity"
	case "verify", "backup":
		return r.Target != ""
	case "eject":
		return r.Trigger == "usb" && r.Target != ""
	case "restart":
		return r.Trigger == "container" && dnsName.MatchString(r.Target) && r.Minutes >= 60
	case "stop":
		names := strings.Split(r.Target, ",")
		if r.Trigger != "ups" || len(names) > 8 || r.Minutes < 60 {
			return false
		}
		for i, name := range names {
			if !dnsName.MatchString(name) || slices.Contains(names[:i], name) {
				return false
			}
		}
		return true
	case "index", "classify":
		return r.Trigger == "daily" && r.Target != ""
	}
	return false
}
func (s *Server) personalControl(ctx context.Context, p personalInput) (any, error) {
	if p.Action == "unlock" {
		return true, s.setPref("hold", "0")
	}
	if p.Action == "report" {
		return s.weekly(ctx), nil
	}
	if len(p.Rules) > 32 {
		return nil, errors.New("最多 32 条规则")
	}
	for _, r := range p.Rules {
		if !validRule(r) {
			return nil, errors.New("规则组合、目标或冷却时间无效")
		}
	}
	if p.Action == "trial" {
		if len(p.Rules) != 1 {
			return nil, errors.New("请选择一条规则")
		}
		r := p.Rules[0]
		return s.runPersonalRule(ctx, r, "试运行", nil, true)
	}
	b, _ := json.Marshal(p.Rules)
	return true, s.setPref("rules", string(b))
}
func (s *Server) trigger(ctx context.Context, kind, detail string, vol *syshelper.MediaVolume) {
	for _, r := range s.rules() {
		if !r.Enabled || r.Trigger != kind || !validRule(r) {
			continue
		}
		if kind == "usb" && r.Action == "eject" && !s.usbMatch(r.Target, vol) {
			continue
		}
		if r.Action == "restart" && r.Target != detail {
			continue
		}
		k := "cool:" + kind + ":" + r.Action + ":" + r.Target
		last, _ := strconv.ParseInt(s.pref(k), 10, 64)
		if time.Now().Unix()-last < int64(r.Minutes)*60 {
			continue
		}
		if s.setPref(k, fmt.Sprint(time.Now().Unix())) != nil {
			continue
		}
		msg, e := s.runPersonalRule(ctx, r, detail, vol, false)
		if e != nil {
			msg = "失败 · " + e.Error()
		}
		s.event("自动化", kind+" → "+r.Action+" · "+msg)
	}
}
func (s *Server) usbMatch(id string, v *syshelper.MediaVolume) bool {
	if v == nil || !v.External || !v.Mounted || v.Instance == "" || v.MountPoint == "" {
		return false
	}
	s.usbCopy.mu.Lock()
	defer s.usbCopy.mu.Unlock()
	for _, t := range s.usbCopy.tasks {
		if t.ID == id && t.SyncMode == "copy" && pathUnder(t.TargetPath, v.MountPoint) {
			return true
		}
	}
	return false
}
func (s *Server) upsOnLowBattery() bool {
	if s.ups == nil {
		return false
	}
	s.ups.mu.Lock()
	defer s.ups.mu.Unlock()
	u, reading := s.ups.settings, s.ups.lastReading
	at, err := time.Parse(time.RFC3339, reading.CheckedAt)
	age := time.Since(at)
	return u.Enabled && err == nil && age >= 0 && age < time.Duration(2*u.PollSeconds+5)*time.Second &&
		reading.State == "low_battery" && slices.Contains(reading.Statuses, "OB") && !slices.Contains(reading.Statuses, "OL")
}

func (s *Server) stopOnBattery(ctx context.Context, target string, trial bool) (string, error) {
	var ids []string
	for _, name := range strings.Split(target, ",") {
		out, err := dockerRead(ctx, "inspect", "--type", "container", "--format", "{{.Name}} {{.Id}} {{.State.Status}}", name)
		f := strings.Fields(out)
		if err != nil || len(f) != 3 || f[0] != "/"+name || !dockerID.MatchString(f[1]) {
			return "", fmt.Errorf("找不到指定容器 %s，请核对完整名称", name)
		}
		if f[2] == "running" {
			ids = append(ids, f[1])
		}
	}
	if trial {
		return fmt.Sprintf("已匹配 %d 个运行容器，未停止", len(ids)), nil
	}
	for _, id := range ids {
		if !s.upsOnLowBattery() {
			return "", errors.New("未确认持续电池供电且电量低，已中止停机顺序")
		}
		stop, cancel := context.WithTimeout(ctx, 30*time.Second)
		// Never force a kill after a timeout. Abort the sequence if a service hangs.
		_, err := dockerRead(stop, "stop", "--time", "-1", id)
		cancel()
		if err != nil {
			return "", fmt.Errorf("停止容器失败，已中止后续动作：%w", err)
		}
	}
	return fmt.Sprintf("已依次停止 %d 个指定容器", len(ids)), nil
}

func (s *Server) runPersonalRule(ctx context.Context, r personalRule, detail string, vol *syshelper.MediaVolume, trial bool) (string, error) {
	jobs, _ := s.jobs()
	switch r.Action {
	case "stop":
		return s.stopOnBattery(ctx, r.Target, trial)
	case "backup", "verify":
		for _, j := range jobs {
			if j.ID == r.Target && j.Enabled && j.Kind == "restic" {
				if trial {
					return "已匹配 Restic 任务 " + j.Name + "，未执行", nil
				}
				if r.Action == "verify" {
					_, e := s.dataBackups.verifyRestic(ctx, j.ID, true)
					return "已抽样恢复", e
				}
				_, e := s.dataBackups.runJob(ctx, j.ID, "automation", false)
				return "已备份", e
			}
		}
		return "", errors.New("需指定已启用的 Restic 任务 ID")
	case "restart":
		status, e := dockerRead(ctx, "inspect", "--type", "container", "--format", "{{.State.Status}} {{.State.ExitCode}} {{.Id}}", r.Target)
		fields := strings.Fields(status)
		if e != nil || len(fields) != 3 || fields[0] != "exited" || fields[1] == "0" || !dockerID.MatchString(fields[2]) {
			return "", errors.New("仅对异常退出的指定容器生效")
		}
		if !trial {
			_, e = dockerRead(ctx, "start", fields[2])
		}
		return "匹配异常退出容器 " + r.Target, e
	case "eject":
		if trial {
			for _, t := range s.usbCopy.listTasks() {
				if t.ID == r.Target && t.SyncMode == "copy" {
					return "已匹配单向 USB 任务，实际执行时复核设备", nil
				}
			}
			return "", errors.New("请指定单向 USB 拷贝任务 ID")
		}
		if !s.usbMatch(r.Target, vol) {
			return "", errors.New("设备不匹配")
		}
		if _, e := s.usbCopy.runTask(ctx, r.Target, false); e != nil {
			return "", e
		}
		_, e := s.refreshMedia(ctx, "automation", syshelper.MediaRequest{Action: "eject", ID: vol.ID, Instance: vol.Instance})
		return "拷贝后安全弹出", e
	case "index", "classify":
		id, e := strconv.ParseInt(r.Target, 10, 64)
		if e != nil {
			return "", errors.New("需指定本地挂载 ID")
		}
		if trial {
			_, e := s.localRoot(id, r.Action == "classify")
			if e != nil {
				return "", e
			}
			return "本地挂载已匹配，未执行", nil
		}
		if r.Action == "index" {
			_, e = s.personalSearch(ctx, personalInput{Action: "index", Mount: id})
		} else {
			_, e = s.personalFiles(ctx, nil, personalInput{Action: "classify", Mount: id, Path: "Downloads"})
		}
		return "处理完成", e
	case "notify":
		if !trial {
			s.handleEngineAlert("backup", "warning", "automation-"+r.Trigger, "NAS 自动化", detail)
		}
	case "hold":
		if !trial {
			return "已暂停新镜像同步与快照自动清理", s.setPref("hold", "1")
		}
	}
	if trial {
		return "条件及动作有效，未执行", nil
	}
	return "已执行", nil
}
func diskRoom(ctx context.Context, p string) (int64, int64) {
	raw, e := exec.CommandContext(ctx, "df", "-B1", "--output=size,avail", "--", p).Output()
	a := strings.Fields(string(raw))
	if e != nil || len(a) < 4 {
		return 0, 0
	}
	t, _ := strconv.ParseInt(a[len(a)-2], 10, 64)
	f, _ := strconv.ParseInt(a[len(a)-1], 10, 64)
	return t, f
}
func (s *Server) space(ctx context.Context, save bool) []spaceTrend {
	mounts, _ := s.fsDB.ListMounts()
	today := time.Now().Unix() / 86400
	var result []spaceTrend
	for _, m := range mounts {
		if m.Kind != "local" {
			continue
		}
		if _, e := probeBackupVolume(ctx, m.Path); e != nil {
			continue
		}
		total, free := diskRoom(ctx, m.Path)
		if total == 0 {
			continue
		}
		row := spaceTrend{m.Name, total - free, free, map[int]*int64{}, nil, map[string]int64{}}
		dirs := map[string]int64{}
		db := s.fsServer.Indexer.SearchDB()
		if db != nil {
			rows, e := db.Reader().QueryContext(ctx, "SELECT substr(rel_path,1,instr(rel_path||'/', '/')-1),sum(size) FROM file_entries WHERE mount_id=? AND is_dir=0 GROUP BY 1 ORDER BY 2 DESC LIMIT 100", m.ID)
			if e == nil {
				for rows.Next() {
					var k string
					var n int64
					if rows.Scan(&k, &n) == nil {
						dirs[k] = n
					}
				}
				rows.Close()
			}
		}
		for _, days := range []int{7, 30, 90} {
			var old, day int64
			var raw string
			if s.fsDB.Reader().QueryRowContext(ctx, "SELECT day,used,dirs FROM personal_space WHERE id=? AND day BETWEEN ? AND ? ORDER BY day DESC LIMIT 1", m.ID, today-int64(days)-2, today-int64(days)).Scan(&day, &old, &raw) == nil {
				diff := row.Used - old
				row.Delta[days] = &diff
				if days != 90 && diff > 0 {
					estimate := int64(float64(row.Free) * float64(today-day) / float64(diff))
					row.Days = &estimate
				}
				if days == 7 {
					prev := map[string]int64{}
					if json.Unmarshal([]byte(raw), &prev) == nil {
						for k, n := range dirs {
							if last, ok := prev[k]; ok && n > last {
								row.Growth[k] = n - last
							}
						}
					}
				}
			}
		}
		if save {
			b, _ := json.Marshal(dirs)
			_, _ = s.fsDB.SQL.ExecContext(ctx, "INSERT OR REPLACE INTO personal_space VALUES(?,?,?,?)", m.ID, today, row.Used, string(b))
		}
		result = append(result, row)
	}
	return result
}
func (s *Server) health(ctx context.Context) []string {
	var alerts []string
	var bad int
	if s.fsDB.Reader().QueryRowContext(ctx, "SELECT count(*) FROM system_metrics_history WHERE ts>? AND (cpu_temp_c>=85 OR disk_temp_c>=55 OR fan1_rpm=0 OR fan2_rpm=0)", time.Now().Unix()-300).Scan(&bad) == nil && bad >= 2 {
		alerts = append(alerts, "近 5 分钟温度或风扇异常，请检查散热")
	}
	jobs, hist := s.jobs()
	for _, j := range jobs {
		n := 0
		for _, h := range hist {
			if h.JobID == j.ID && !h.DryRun && h.Kind == j.Kind {
				if h.Status != "error" {
					break
				}
				n++
			}
		}
		if n >= 2 {
			alerts = append(alerts, fmt.Sprintf("%s 连续失败 %d 次", j.Name, n))
		}
	}
	if s.ups != nil {
		s.ups.mu.Lock()
		low := s.ups.lastReading.State == "low_battery"
		s.ups.mu.Unlock()
		if low {
			alerts = append(alerts, "UPS 电量低")
		}
	}
	return alerts
}
func (s *Server) weekly(ctx context.Context) string {
	var count, fail int
	var cpu, disk float64
	since := time.Now().Add(-7 * 24 * time.Hour).Unix()
	_ = s.fsDB.Reader().QueryRowContext(ctx, "SELECT count(*),coalesce(max(cpu_temp_c),0),coalesce(max(disk_temp_c),0) FROM system_metrics_history WHERE ts>?", since).Scan(&count, &cpu, &disk)
	_ = s.fsDB.Reader().QueryRowContext(ctx, "SELECT count(*) FROM personal_events WHERE at>? AND kind='容器退出'", since).Scan(&fail)
	var activity int
	_ = s.fsDB.Reader().QueryRowContext(ctx, "SELECT count(*) FROM personal_events WHERE at>? AND kind='异常活动'", since).Scan(&activity)
	return fmt.Sprintf("近 7 天 · %d 个采样 · CPU / 磁盘峰值 %.0f / %.0f °C（0 表示无读数） · 异常容器退出 %d · 文件告警 %d · 当前健康提醒 %d", count, cpu, disk, fail, activity, len(s.health(ctx)))
}
func (s *Server) versionSources() []map[string]any {
	jobs, _ := s.jobs()
	var sources []map[string]any
	for _, j := range jobs {
		if j.Kind == "restic" {
			sources = append(sources, map[string]any{"id": j.ID, "name": j.Name, "sources": j.SourcePaths})
		}
	}
	return sources
}
func (s *Server) overview(ctx context.Context) (any, error) {
	cov, warnings := s.coverage(ctx)
	var events []personalEvent
	rows, e := s.fsDB.Reader().QueryContext(ctx, "SELECT at,kind,detail FROM personal_events ORDER BY rowid DESC LIMIT 80")
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		var ev personalEvent
		if rows.Scan(&ev.At, &ev.Kind, &ev.Detail) == nil {
			events = append(events, ev)
		}
	}
	rows.Close()
	key, e := os.Lstat(filepath.Join(s.cfg.DataDir, "secret.key"))
	keyOK := e == nil && key.Mode().IsRegular() && key.Size() > 0
	var backup int64
	var backupKey bool
	archives, _ := filepath.Glob(filepath.Join(s.cfg.DataDir, "backups/workspace/*.zip"))
	for _, name := range archives {
		info, e := os.Lstat(name)
		if e != nil || !info.Mode().IsRegular() || info.ModTime().Unix() <= backup {
			continue
		}
		backup = info.ModTime().Unix()
		backupKey = false
		z, e := zip.OpenReader(name)
		if e == nil {
			for _, f := range z.File {
				if f.Name == "data/secret.key" && f.UncompressedSize64 > 0 {
					backupKey = true
				}
			}
			z.Close()
		}
	}
	var smart []map[string]any
	rows, e = s.fsDB.Reader().QueryContext(ctx, "SELECT sample FROM disk_samples WHERE ts=(SELECT max(ts) FROM disk_samples)")
	if e == nil {
		for rows.Next() {
			var raw string
			var v map[string]any
			if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &v) == nil {
				smart = append(smart, map[string]any{"used": v["percentUsed"], "written": v["written"], "temperature": v["tempC"]})
			}
		}
		rows.Close()
	}
	usage := s.managedUsage(ctx)
	changes := s.usageHistory(ctx, usage)
	return map[string]any{
		"coverage": cov, "warnings": warnings, "health": s.health(ctx), "space": s.space(ctx, false),
		"smart": smart, "events": events, "rules": s.rules(), "hold": s.pref("hold") == "1",
		"weekly": s.weekly(ctx), "jobs": s.versionSources(), "usage": usage, "usageDelta": changes,
		"system": systemRelease(), "version": Version, "git": currentRevision(), "iso": os.Getenv("HD_ISO_VERSION"),
		"key": keyOK, "backup": backup, "backupKey": backupKey, "usb": s.usbCopy.listTasks(),
	}, nil
}
func (s *Server) personalMonitor(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	seen := map[string]string{}
	initialContainers, initialMedia := true, true
	var network = map[string]int64{}
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if len(boot) > 0 && s.pref("boot") != string(boot) {
		s.event("主机启动", "检测到新的系统启动，请结合关机日志确认原因")
		_ = s.setPref("boot", string(boot))
	}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			today := now.Format("2006-01-02")
			if s.pref("day") != today {
				s.sampleUsage(ctx)
				_, _ = s.fsDB.SQL.Exec("DELETE FROM personal_usage WHERE day<?", now.Unix()/86400-93)
				for _, v := range s.space(ctx, true) {
					if v.Free < (v.Free+v.Used)/10 {
						s.trigger(ctx, "space", v.Name+" 可用空间不足 10%", nil)
					}
				}
				cov, _ := s.coverage(ctx)
				if slices.ContainsFunc(cov, func(c protection) bool { return c.Status == "未覆盖" }) {
					s.trigger(ctx, "unprotected", "存在未覆盖的业务路径", nil)
				}
				s.trigger(ctx, "daily", "每日检查", nil)
				if now.Weekday() == time.Monday {
					s.trigger(ctx, "weekly", s.weekly(ctx), nil)
				}
				_, _ = s.fsDB.SQL.Exec("DELETE FROM personal_space WHERE day<?", now.Unix()/86400-93)
				_, _ = s.fsDB.SQL.Exec("DELETE FROM personal_events WHERE at<? OR rowid <= (SELECT max(rowid)-5000 FROM personal_events)", now.Unix()-93*86400)
				_ = s.setPref("day", today)
			}
			for _, a := range s.health(ctx) {
				if strings.HasPrefix(a, "UPS") {
					s.trigger(ctx, "ups", a, nil)
				} else if strings.Contains(a, "连续失败") {
					s.trigger(ctx, "failure", a, nil)
				}
			}
			out, e := dockerRead(ctx, "ps", "-a", "--filter", "status=exited", "--format", "{{.Names}} {{.Status}}")
			if e == nil {
				next := map[string]string{}
				for l := range strings.SplitSeq(out, "\n") {
					f := strings.Fields(l)
					if len(f) < 3 || f[2] == "(0)" {
						continue
					}
					next[f[0]] = f[2]
					if !initialContainers && seen[f[0]] == "" {
						s.event("容器退出", f[0]+" "+f[2])
						if !s.upsOnLowBattery() {
							s.trigger(ctx, "container", f[0], nil)
						}
					}
				}
				seen = next
				initialContainers = false
			}
			links, _ := net.Interfaces()
			for _, link := range links {
				base := "/sys/class/net/" + link.Name
				if _, e := os.Stat(base + "/device"); e != nil {
					continue
				}
				for _, key := range []string{"carrier_down_count", "statistics/rx_dropped", "statistics/tx_dropped"} {
					b, e := os.ReadFile(base + "/" + key)
					if e != nil {
						continue
					}
					n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
					k := link.Name + "/" + key
					if old, ok := network[k]; ok && n > old {
						s.event("网络", fmt.Sprintf("%s +%d", k, n-old))
					}
					network[k] = n
				}
			}
			s.mediaMu.Lock()
			vols := make([]syshelper.MediaVolume, 0, len(s.mediaLast))
			for _, v := range s.mediaLast {
				vols = append(vols, v)
			}
			s.mediaMu.Unlock()
			for _, v := range vols {
				if v.Mounted && v.External && v.Instance != "" && s.pref("usb:"+v.ID) != v.Instance {
					_ = s.setPref("usb:"+v.ID, v.Instance)
					if !initialMedia {
						s.trigger(ctx, "usb", "外接盘已挂载", &v)
					}
				}
			}
			initialMedia = false
			if s.pref("autoIndex") != "" && s.waitReason(s.plan(), time.Now()) == "" {
				s.autoIndex(ctx)
			}
		}
	}
}
