package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"harbordesk/internal/fileshelf/fsops"
	"harbordesk/internal/syshelper"
)

type AuditCheckItem struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail"`
}

type DRRehearsalRecord struct {
	At      string `json:"at"`
	Result  int    `json:"result"`
	Step    string `json:"step"`
	Seconds int    `json:"seconds"`
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
	ISOOK   bool   `json:"isoOk,omitempty"`
}

type DeclarativeDriftAudit struct {
	ReadinessScore     int                `json:"readinessScore"`
	PersonalEnvExists  bool               `json:"personalEnvExists"`
	PersonalEnvMode    string             `json:"personalEnvMode,omitempty"`
	PersonalEnvKeys    []string           `json:"personalEnvKeys"`
	PersonalEnvWarning string             `json:"personalEnvWarning,omitempty"`
	ManagedStacks      int                `json:"managedStacks"`
	ExternalStacks     int                `json:"externalStacks"`
	TrackedRevStacks   int                `json:"trackedRevStacks"`
	TotalRevisions     int                `json:"totalRevisions"`
	SQLiteState        map[string]int     `json:"sqliteState"`
	LastDRRehearsal    *DRRehearsalRecord `json:"lastDrRehearsal,omitempty"`
	Checks             []AuditCheckItem   `json:"checks"`
}

func inspectPersonalEnvFile(path string) (exists bool, modeStr string, keys []string, warning string) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, "", []string{}, ""
	}
	if !info.Mode().IsRegular() {
		return true, info.Mode().String(), []string{}, "环境文件不是普通文件"
	}
	perm := info.Mode().Perm()
	modeStr = fmt.Sprintf("%04o", perm)
	if perm&0o027 != 0 {
		warning = fmt.Sprintf("权限过宽（%s），建议收紧至 0600 或 0640", modeStr)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return true, modeStr, []string{}, "当前服务账号无权读取该文件"
	}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		k, _, ok := strings.Cut(t, "=")
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		if ok && k != "" && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return true, modeStr, keys, warning
}

func (s *Server) declarativeAudit(ctx context.Context, envPath string) DeclarativeDriftAudit {
	if envPath == "" {
		envPath = "/etc/homelab/harbordesk-personal.env"
	}
	audit := DeclarativeDriftAudit{
		PersonalEnvKeys: []string{},
		SQLiteState:     map[string]int{},
		Checks:          []AuditCheckItem{},
	}
	audit.PersonalEnvExists, audit.PersonalEnvMode, audit.PersonalEnvKeys, audit.PersonalEnvWarning = inspectPersonalEnvFile(envPath)

	mounts, _ := s.fsDB.ListMounts()
	jobs, _ := s.jobs()
	rules := s.rules()
	var shareCount int
	_ = s.fsDB.Reader().QueryRow("SELECT COUNT(*) FROM shares").Scan(&shareCount)
	audit.SQLiteState["mounts"] = len(mounts)
	audit.SQLiteState["backupJobs"] = len(jobs)
	audit.SQLiteState["automationRules"] = len(rules)
	audit.SQLiteState["shares"] = shareCount

	if s.spApp != nil {
		audit.TrackedRevStacks, audit.TotalRevisions = s.spApp.StackRevisionSummary()
		if snap, err := s.spApp.Snapshot(ctx); err == nil {
			for _, st := range snap.Stacks {
				if st.Managed {
					audit.ManagedStacks++
				} else {
					audit.ExternalStacks++
				}
			}
		}
	}

	if raw := s.pref("ops-dr-rehearsal"); raw != "" {
		var dr DRRehearsalRecord
		if json.Unmarshal([]byte(raw), &dr) == nil && dr.At != "" {
			audit.LastDRRehearsal = &dr
		}
	}

	score := 0
	// Check 1: ISO .release alignment (20 pts)
	var rel map[string]string
	_ = json.Unmarshal([]byte(s.pref("ops-release")), &rel)
	gitRev := currentRevision()
	if rel != nil && rel["version"] != "" && rel["commit"] != "" {
		verMatch := strings.TrimPrefix(Version, "v") == strings.TrimPrefix(rel["version"], "v")
		gitMatch := gitRev == "" || strings.HasPrefix(gitRev, rel["commit"]) || strings.HasPrefix(rel["commit"], gitRev)
		if verMatch && gitMatch {
			score += 20
			audit.Checks = append(audit.Checks, AuditCheckItem{"离线 ISO 版本一致性", "ok", fmt.Sprintf("ISO %s (%s) 与运行版本一致", rel["version"], rel["commit"][:min(7, len(rel["commit"]))])})
		} else {
			score += 8
			audit.Checks = append(audit.Checks, AuditCheckItem{"离线 ISO 版本一致性", "warn", fmt.Sprintf("ISO %s 与运行版本 %s / %s 不一致，建议重新生成 ISO", rel["version"], Version, gitRev)})
		}
	} else {
		audit.Checks = append(audit.Checks, AuditCheckItem{"离线 ISO 版本一致性", "warn", "尚未导入 .release 清单，无法核验离线重装镜像是否最新"})
	}

	// Check 2: Systemd failed units & booted drift (15 pts)
	current, _ := filepath.EvalSymlinks("/run/current-system")
	booted, _ := filepath.EvalSymlinks("/run/booted-system")
	failed, _ := failedUnits(ctx)
	if failed != "" {
		audit.Checks = append(audit.Checks, AuditCheckItem{"NixOS 系统服务健康", "fail", "存在失败单元：" + failed})
	} else if current != "" && booted != "" && current != booted {
		score += 10
		audit.Checks = append(audit.Checks, AuditCheckItem{"NixOS 系统服务健康", "warn", "已切换新世代但尚未重启生效（内核/初始化可能存在差异）"})
	} else {
		score += 15
		audit.Checks = append(audit.Checks, AuditCheckItem{"NixOS 系统服务健康", "ok", "无失败单元，运行世代与启动世代一致"})
	}

	// Check 3: Workspace backup freshness (15 pts)
	wsAgeOK := false
	wsDetail := "未找到工作台归档"
	if entries, err := os.ReadDir(filepath.Join(s.cfg.DataDir, "backups", "workspace")); err == nil {
		var latest time.Time
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".zip") {
				if info, err := e.Info(); err == nil && info.ModTime().After(latest) {
					latest = info.ModTime()
				}
			}
		}
		if !latest.IsZero() {
			days := int(time.Since(latest).Hours() / 24)
			wsDetail = fmt.Sprintf("最近工作台备份距今 %d 天（%s）", days, latest.Format("2006-01-02"))
			if days <= 7 {
				wsAgeOK = true
			}
		}
	}
	if wsAgeOK {
		score += 15
		audit.Checks = append(audit.Checks, AuditCheckItem{"工作台配置备份", "ok", wsDetail})
	} else {
		audit.Checks = append(audit.Checks, AuditCheckItem{"工作台配置备份", "warn", wsDetail})
	}

	// Check 4: Cross-disk hot mirror (20 pts)
	resilience := s.resilienceScorecard(ctx)
	if resilience.CrossDiskMirrorReady {
		score += 20
		audit.Checks = append(audit.Checks, AuditCheckItem{"跨物理盘加密热镜像", "ok", resilience.CrossDiskMirrorDetail})
	} else {
		audit.Checks = append(audit.Checks, AuditCheckItem{"跨物理盘加密热镜像", "warn", resilience.CrossDiskMirrorDetail})
	}

	// Check 5: Unmanaged external stacks & personal env perms (15 pts)
	if audit.ExternalStacks == 0 && audit.PersonalEnvWarning == "" {
		score += 15
		audit.Checks = append(audit.Checks, AuditCheckItem{"非 Git 可变状态边界", "ok", fmt.Sprintf("托管栈 %d 个（已版本化 %d 栈 / %d 版本），环境文件边界清晰", audit.ManagedStacks, audit.TrackedRevStacks, audit.TotalRevisions)})
	} else {
		score += 7
		detail := fmt.Sprintf("外部未纳管栈 %d 个", audit.ExternalStacks)
		if audit.PersonalEnvWarning != "" {
			detail += "；" + audit.PersonalEnvWarning
		}
		audit.Checks = append(audit.Checks, AuditCheckItem{"非 Git 可变状态边界", "warn", detail})
	}

	// Check 6: DR Rehearsal freshness (15 pts)
	if audit.LastDRRehearsal != nil && audit.LastDRRehearsal.Result == 0 {
		t, err := time.Parse(time.RFC3339, audit.LastDRRehearsal.At)
		if err == nil && time.Since(t) <= 35*24*time.Hour {
			score += 15
			audit.Checks = append(audit.Checks, AuditCheckItem{"周期性灾难恢复演练", "ok", fmt.Sprintf("最近演练通过（%s，耗时 %ds）", audit.LastDRRehearsal.At[:min(19, len(audit.LastDRRehearsal.At))], audit.LastDRRehearsal.Seconds)})
		} else {
			score += 5
			audit.Checks = append(audit.Checks, AuditCheckItem{"周期性灾难恢复演练", "warn", "距离上次恢复演练已超过 35 天，建议在 VMware 复跑 test-nas-recovery-vm.sh"})
		}
	} else {
		audit.Checks = append(audit.Checks, AuditCheckItem{"周期性灾难恢复演练", "warn", "尚未导入 VMware 恢复演练结果"})
	}

	audit.ReadinessScore = score
	return audit
}

func (s *Server) importDRRehearsal(raw string) (DRRehearsalRecord, error) {
	var rec DRRehearsalRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return rec, errors.New("演练报告 JSON 格式无效")
	}
	if rec.At == "" || rec.Step == "" {
		return rec, errors.New("演练报告缺少时间或阶段信息")
	}
	if _, err := time.Parse(time.RFC3339, rec.At); err != nil {
		return rec, errors.New("演练时间戳须为 RFC3339 格式")
	}
	b, _ := json.Marshal(rec)
	if err := s.setPref("ops-dr-rehearsal", string(b)); err != nil {
		return rec, err
	}
	return rec, nil
}

// SnapRAIDOverview presents read-only status from /etc/snapraid.conf, /var/lib/harbordesk-status/snapraid.json,
// systemd timers, and a ready-to-paste NixOS declarative config snippet for future HDD expansion.
type SnapRAIDOverview struct {
	Installed        bool              `json:"installed"`
	Configured       bool              `json:"configured"`
	ParityFiles      []string          `json:"parityFiles"`
	ContentFiles     []string          `json:"contentFiles"`
	DataDisks        map[string]string `json:"dataDisks"`
	Excludes         []string          `json:"excludes"`
	LastOperation    string            `json:"lastOperation,omitempty"`
	LastOK           *bool             `json:"lastOk,omitempty"`
	LastSummary      string            `json:"lastSummary,omitempty"`
	LastUpdatedAt    string            `json:"lastUpdatedAt,omitempty"`
	Timers           []string          `json:"timers"`
	SuggestedNixExpr string            `json:"suggestedNixExpr"`
}

func parseSnapraidConf(confPath string) (configured bool, parity, content, excludes []string, dataDisks map[string]string) {
	dataDisks = map[string]string{}
	raw, err := os.ReadFile(confPath)
	if err != nil {
		return false, nil, nil, nil, dataDisks
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		f := strings.Fields(t)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "parity", "2-parity", "3-parity", "4-parity", "5-parity", "6-parity":
			parity = append(parity, f[1])
		case "content":
			content = append(content, f[1])
		case "data", "disk":
			if len(f) >= 3 {
				dataDisks[f[1]] = f[2]
			}
		case "exclude":
			excludes = append(excludes, f[1])
		}
	}
	return len(parity) > 0 && len(dataDisks) > 0, parity, content, excludes, dataDisks
}

func (s *Server) snapraidOverview(ctx context.Context) SnapRAIDOverview {
	ov := SnapRAIDOverview{
		Installed:    cachedSnapraidInstalled(),
		ParityFiles:  []string{},
		ContentFiles: []string{},
		DataDisks:    map[string]string{},
		Excludes:     []string{},
		Timers:       []string{},
	}
	if s.cfg.Demo {
		ok := true
		ov.Installed = true
		ov.Configured = false
		ov.LastOperation = "sync"
		ov.LastOK = &ok
		ov.LastSummary = "演示模式：双 NVMe 当前保持独立 XFS；新增机械硬盘后可启用下方 NixOS 声明式 SnapRAID 配置"
		ov.SuggestedNixExpr = buildSnapraidNixSnippet([]string{"/srv/storage"})
		return ov
	}
	ov.Configured, ov.ParityFiles, ov.ContentFiles, ov.Excludes, ov.DataDisks = parseSnapraidConf("/etc/snapraid.conf")
	if info, err := os.Lstat(snapraidStatusFile); err == nil && info.Mode().IsRegular() && info.Size() <= maxSnapraidJSONSize {
		if raw, err := os.ReadFile(snapraidStatusFile); err == nil {
			var st struct {
				Operation string `json:"operation"`
				OK        bool   `json:"ok"`
				Summary   string `json:"summary"`
				UpdatedAt string `json:"updatedAt"`
			}
			if json.Unmarshal(raw, &st) == nil {
				ov.LastOperation = st.Operation
				okVal := st.OK
				ov.LastOK = &okVal
				ov.LastSummary = st.Summary
				ov.LastUpdatedAt = st.UpdatedAt
			}
		}
	}
	tCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	out, err := exec.CommandContext(tCtx, "systemctl", "list-timers", "harbordesk-snapraid-*", "--no-pager", "--no-legend", "--plain").Output()
	cancel()
	if err == nil {
		for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				ov.Timers = append(ov.Timers, line)
			}
		}
	}
	var mountPaths []string
	if mounts, err := s.fsDB.ListMounts(); err == nil {
		for _, m := range mounts {
			if m.Kind == "local" && strings.HasPrefix(m.Path, "/srv/") {
				mountPaths = append(mountPaths, m.Path)
			}
		}
	}
	ov.SuggestedNixExpr = buildSnapraidNixSnippet(mountPaths)
	return ov
}

func buildSnapraidNixSnippet(dataMounts []string) string {
	if len(dataMounts) == 0 {
		dataMounts = []string{"/srv/storage"}
	}
	var b strings.Builder
	b.WriteString("homestead.snapraid = {\n")
	b.WriteString("  enable = true;\n")
	b.WriteString("  parityFiles = [ \"/srv/pools/parity1/snapraid.parity\" ];\n")
	b.WriteString("  contentFiles = [\n")
	b.WriteString("    \"/var/lib/snapraid/snapraid.content\"\n")
	b.WriteString("    \"/srv/pools/parity1/snapraid.content\"\n")
	b.WriteString("  ];\n")
	b.WriteString("  dataDisks = {\n")
	for i, mp := range dataMounts {
		fmt.Fprintf(&b, "    d%d = %q;\n", i+1, mp)
	}
	b.WriteString("  };\n")
	b.WriteString("  deleteThreshold = 50;\n")
	b.WriteString("};\n")
	return b.String()
}

// MigrationImpact describes every container, stack, SMB share, mount, or backup job referencing a directory.
type MigrationImpact struct {
	Kind    string `json:"kind"` // container | stack | smb | mount | backup
	Name    string `json:"name"`
	Detail  string `json:"detail"`
	Running bool   `json:"running,omitempty"`
}

type MigrationPlan struct {
	Source         string            `json:"source"`
	DestParent     string            `json:"destParent"`
	DestPath       string            `json:"destPath"`
	SourceDisks    []string          `json:"sourceDisks"`
	DestDisks      []string          `json:"destDisks"`
	Files          int               `json:"files"`
	Bytes          int64             `json:"bytes"`
	DestFreeBytes  uint64            `json:"destFreeBytes"`
	ActiveWriters  bool              `json:"activeWriters"`
	Impacts        []MigrationImpact `json:"impacts"`
	Checklist      []string          `json:"checklist"`
	Confirmation   string            `json:"confirmation"`
}

type MigrationResult struct {
	Source       string   `json:"source"`
	DestPath     string   `json:"destPath"`
	CopiedFiles  int      `json:"copiedFiles"`
	CopiedBytes  int64    `json:"copiedBytes"`
	VerifiedHash bool     `json:"verifiedHash"`
	Checklist    []string `json:"checklist"`
}

func (s *Server) validateMigrationPaths(ctx context.Context, srcRaw, dstParentRaw string) (src, dstParent, dstPath string, srcDisks, dstDisks []string, err error) {
	src = filepath.Clean(strings.TrimSpace(srcRaw))
	dstParent = filepath.Clean(strings.TrimSpace(dstParentRaw))
	if !filepath.IsAbs(src) || !filepath.IsAbs(dstParent) || src == "/" || dstParent == "/" {
		return "", "", "", nil, nil, errors.New("请输入有效的源目录与目标父目录绝对路径")
	}
	if !allowSameDiskMirrorForTest {
		if (!strings.HasPrefix(src, "/srv/") && !strings.HasPrefix(src, "/mnt/")) ||
			(!strings.HasPrefix(dstParent, "/srv/") && !strings.HasPrefix(dstParent, "/mnt/")) {
			return "", "", "", nil, nil, errors.New("仅允许在 /srv/ 或 /mnt/ 下的独立数据盘间迁移")
		}
	}
	if isProtectedSystemPath(src, s.cfg.DataDir) || pathUnder(src, s.cfg.DataDir) || pathUnder(s.cfg.DataDir, src) {
		return "", "", "", nil, nil, errors.New("禁止直接迁移 HarborDesk 核心系统目录")
	}
	if pathUnder(dstParent, src) || pathUnder(src, dstParent) {
		return "", "", "", nil, nil, errors.New("目标目录不能与源目录互相嵌套")
	}
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return "", "", "", nil, nil, errors.New("源目录不存在或不是目录")
	}
	pInfo, err := os.Stat(dstParent)
	if err != nil || !pInfo.IsDir() {
		return "", "", "", nil, nil, errors.New("目标父目录不存在或不是目录")
	}
	srcReal, err := filepath.EvalSymlinks(src)
	if err != nil {
		return "", "", "", nil, nil, err
	}
	dstParentReal, err := filepath.EvalSymlinks(dstParent)
	if err != nil {
		return "", "", "", nil, nil, err
	}
	dstPath = filepath.Join(dstParentReal, filepath.Base(srcReal))
	if _, err := os.Lstat(dstPath); err == nil {
		return "", "", "", nil, nil, fmt.Errorf("目标路径 %s 已存在，为防止覆盖已中止", dstPath)
	}
	srcDisks = physicalDisks(ctx, srcReal)
	dstDisks = physicalDisks(ctx, dstParentReal)
	if !allowSameDiskMirrorForTest {
		if len(srcDisks) == 0 || len(dstDisks) == 0 {
			return "", "", "", srcDisks, dstDisks, errors.New("无法识别源盘或目标盘物理设备，已中止")
		}
		if slices.ContainsFunc(srcDisks, func(d string) bool { return slices.Contains(dstDisks, d) }) {
			return "", "", "", srcDisks, dstDisks, fmt.Errorf("源目录与目标目录位于同一块物理盘（%s）", strings.Join(dstDisks, ","))
		}
	}
	return srcReal, dstParentReal, dstPath, srcDisks, dstDisks, nil
}

func migrationConfirmToken(src, dst string, files int, bytes int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("migrate:%s->%s:%d:%d", src, dst, files, bytes)))
	return hex.EncodeToString(sum[:16])
}

func (s *Server) migratePreflight(ctx context.Context, srcRaw, dstParentRaw string) (MigrationPlan, error) {
	src, dstParent, dstPath, srcDisks, dstDisks, err := s.validateMigrationPaths(ctx, srcRaw, dstParentRaw)
	if err != nil {
		return MigrationPlan{}, err
	}
	var files int
	var totalBytes int64
	err = filepath.WalkDir(src, func(_ string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type().IsRegular() {
			files++
			if files > 200000 {
				return errors.New("目录文件超过 20 万，请拆分目录或使用命令行 rsync 迁移")
			}
			if info, ie := d.Info(); ie == nil {
				totalBytes += info.Size()
			}
		}
		return nil
	})
	if err != nil {
		return MigrationPlan{}, err
	}
	disk := fsops.StatDisk(dstParent)
	if disk.Total > 0 && uint64(totalBytes)+uint64(totalBytes/10) > disk.Free {
		return MigrationPlan{}, fmt.Errorf("目标盘可用空间不足（需要约 %d MiB，剩余 %d MiB）", (totalBytes+totalBytes/10)>>20, disk.Free>>20)
	}

	impacts := []MigrationImpact{}
	activeWriters := false

	// 1. Running & stopped Docker containers.
	if s.spApp != nil {
		if snap, err := s.spApp.Snapshot(ctx); err == nil {
			for _, c := range snap.Containers {
				for _, m := range c.Mounts {
					if m.Type == "bind" && (pathUnder(m.Source, src) || pathUnder(src, m.Source)) {
						running := c.State == "running" || c.State == "restarting"
						if running {
							activeWriters = true
						}
						impacts = append(impacts, MigrationImpact{
							Kind:    "container",
							Name:    c.Name,
							Detail:  fmt.Sprintf("绑定挂载 %s → %s（状态 %s）", m.Source, m.Destination, c.State),
							Running: running,
						})
					}
				}
			}
		}
		// 2. Managed Compose YAML text scan.
		if cfgs, err := s.spApp.ExportStackConfigs(); err == nil {
			for _, cfg := range cfgs {
				if strings.Contains(cfg.Compose, src) || strings.Contains(cfg.Env, src) {
					impacts = append(impacts, MigrationImpact{
						Kind:   "stack",
						Name:   cfg.Name,
						Detail: fmt.Sprintf("Compose/.env 引用路径 %s（需替换为 %s）", src, dstPath),
					})
				}
			}
		}
	}

	// 3. Samba shares.
	var smb syshelper.SMBStatus
	if hm := s.hostMgr(); hm != nil && hm.helper != nil && hm.helper.SocketExists() {
		_ = hm.helper.Call(ctx, "smb.status", "system", nil, &smb)
	} else {
		smb = readOnlySMBStatus()
	}
	for _, sh := range smb.Config.Shares {
		if pathUnder(sh.Path, src) || pathUnder(src, sh.Path) {
			impacts = append(impacts, MigrationImpact{Kind: "smb", Name: sh.Name, Detail: "SMB 共享路径 " + sh.Path})
		}
	}

	// 4. FileShelf local mounts.
	if mounts, err := s.fsDB.ListMounts(); err == nil {
		for _, m := range mounts {
			if m.Kind == "local" && (pathUnder(m.Path, src) || pathUnder(src, m.Path)) {
				impacts = append(impacts, MigrationImpact{Kind: "mount", Name: m.Name, Detail: "文件空间挂载 " + m.Path})
			}
		}
	}

	// 5. DataBackup jobs.
	jobs, _ := s.jobs()
	for _, j := range jobs {
		hit := false
		for _, sp := range j.SourcePaths {
			if pathUnder(sp, src) || pathUnder(src, sp) {
				hit = true
			}
		}
		if hit || (strings.HasPrefix(j.Target, "/") && (pathUnder(j.Target, src) || pathUnder(src, j.Target))) {
			impacts = append(impacts, MigrationImpact{Kind: "backup", Name: j.Name, Detail: "数据备份任务引用该路径"})
		}
	}

	checklist := []string{
		fmt.Sprintf("1. 停止所有写入 %s 的关联容器（当前检测到 %v 个活跃写入状态）。", src, activeWriters),
		fmt.Sprintf("2. 执行逐文件 SHA-256 校验拷贝：%s → %s（原目录保持只读不动）。", src, dstPath),
		fmt.Sprintf("3. 更新受影响的 %d 处配置引用，将 %s 替换为 %s 并重启服务验证。", len(impacts), src, dstPath),
		"4. 验证新路径服务运行正常后再手动清理旧目录，保留可随时回退余地。",
	}

	return MigrationPlan{
		Source:        src,
		DestParent:    dstParent,
		DestPath:      dstPath,
		SourceDisks:   srcDisks,
		DestDisks:     dstDisks,
		Files:         files,
		Bytes:         totalBytes,
		DestFreeBytes: disk.Free,
		ActiveWriters: activeWriters,
		Impacts:       impacts,
		Checklist:     checklist,
		Confirmation:  migrationConfirmToken(src, dstPath, files, totalBytes),
	}, nil
}

func (s *Server) migrateCopy(ctx context.Context, srcRaw, dstParentRaw, confirmToken string, allowActive bool) (MigrationResult, error) {
	plan, err := s.migratePreflight(ctx, srcRaw, dstParentRaw)
	if err != nil {
		return MigrationResult{}, err
	}
	if confirmToken == "" || confirmToken != plan.Confirmation {
		return MigrationResult{}, errors.New("目录内容或预检令牌已变更，请重新预检后再拷贝")
	}
	if plan.ActiveWriters && !allowActive {
		return MigrationResult{}, errors.New("仍有运行中的容器绑定挂载源目录，请先停止相关容器后再迁移")
	}
	if err := os.MkdirAll(plan.DestPath, 0750); err != nil {
		return MigrationResult{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(plan.DestPath)
		}
	}()

	copiedFiles := 0
	var copiedBytes int64
	err = filepath.WalkDir(plan.Source, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, err := filepath.Rel(plan.Source, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(plan.DestPath, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if d.Type()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		n, err := copyAndVerifyFile(p, target, info.Mode().Perm())
		if err != nil {
			return fmt.Errorf("校验拷贝 %s 失败：%w", rel, err)
		}
		copiedFiles++
		copiedBytes += n
		return nil
	})
	if err != nil {
		return MigrationResult{}, err
	}
	ok = true
	s.event("跨盘迁移", fmt.Sprintf("已校验拷贝 %s → %s（%d 文件，%d 字节，原目录已保留）", plan.Source, plan.DestPath, copiedFiles, copiedBytes))
	return MigrationResult{
		Source:       plan.Source,
		DestPath:     plan.DestPath,
		CopiedFiles:  copiedFiles,
		CopiedBytes:  copiedBytes,
		VerifiedHash: true,
		Checklist:    plan.Checklist,
	}, nil
}

func copyAndVerifyFile(src, dst string, perm fs.FileMode) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return 0, err
	}
	srcHash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, srcHash), in)
	if syncErr := out.Sync(); err == nil {
		err = syncErr
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return 0, err
	}
	dstDigest, err := hashRegularFile(dst)
	if err != nil {
		return 0, err
	}
	if dstDigest != hex.EncodeToString(srcHash.Sum(nil)) {
		return 0, errors.New("目标文件 SHA-256 校验不匹配")
	}
	return n, nil
}
