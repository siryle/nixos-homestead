package server

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"harbordesk/internal/stackpier"
	"harbordesk/internal/syshelper"
	"harbordesk/internal/workspace"
)

// HotMirrorRecord records the outcome of a cross-disk encrypted hot mirror run.
type HotMirrorRecord struct {
	At           string   `json:"at"`
	Target       string   `json:"target"`
	File         string   `json:"file"`
	Size         int64    `json:"size"`
	SHA256       string   `json:"sha256"`
	SourceDisks  []string `json:"sourceDisks,omitempty"`
	TargetDisks  []string `json:"targetDisks,omitempty"`
	StacksCount  int      `json:"stacksCount"`
	BundlesCount int      `json:"bundlesCount"`
	Verified     bool     `json:"verified"`
	Error        string   `json:"error,omitempty"`
}

// ResilienceScorecard summarizes the 3-2-1-1-0 personal NAS protection posture.
type ResilienceScorecard struct {
	Score                 int              `json:"score"`
	LocalDataMounts       int              `json:"localDataMounts"`
	CrossDiskMirrorReady  bool             `json:"crossDiskMirrorReady"`
	CrossDiskMirrorDetail string           `json:"crossDiskMirrorDetail"`
	LastMirror            *HotMirrorRecord `json:"lastMirror,omitempty"`
	OffsiteOrUSBJobs      int              `json:"offsiteOrUsbJobs"`
	AppendOnlyJobs        int              `json:"appendOnlyJobs"`
	ResticJobsTotal       int              `json:"resticJobsTotal"`
	ResticVerifiedRecent  int              `json:"resticVerifiedRecent"`
	UnverifiedJobs        []string         `json:"unverifiedJobs"`
	Gaps                  []string         `json:"gaps"`
}

var allowSameDiskMirrorForTest bool

func (s *Server) hotMirrorPassphrase(custom string) (string, error) {
	if strings.TrimSpace(custom) != "" {
		if len(custom) < 6 {
			return "", errors.New("热镜像加密口令至少需要 6 个字符")
		}
		return custom, nil
	}
	keyPath := filepath.Join(s.cfg.DataDir, "secret.key")
	raw, err := os.ReadFile(keyPath)
	if err != nil || len(bytesTrimSpace(raw)) == 0 {
		return "", errors.New("未找到工作台密钥 secret.key，请先完成初始化或指定独立口令")
	}
	sum := sha256.Sum256(append([]byte("harbordesk-hot-mirror-v1:"), bytesTrimSpace(raw)...))
	return hex.EncodeToString(sum[:]), nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func (s *Server) validateHotMirrorTarget(ctx context.Context, target string) (string, []string, []string, error) {
	clean := filepath.Clean(strings.TrimSpace(target))
	if clean == "" || !filepath.IsAbs(clean) || clean == "/" {
		return "", nil, nil, errors.New("请输入有效的跨盘热镜像目标目录绝对路径")
	}
	if !allowSameDiskMirrorForTest {
		if !strings.HasPrefix(clean, "/srv/") && !strings.HasPrefix(clean, "/mnt/") {
			return "", nil, nil, errors.New("跨盘热镜像目标须位于 /srv/ 或 /mnt/ 下的独立数据盘")
		}
	}
	if pathUnder(clean, s.cfg.DataDir) || pathUnder(s.cfg.DataDir, clean) {
		return "", nil, nil, errors.New("目标目录不能与 HarborDesk 数据目录重叠")
	}
	if err := os.MkdirAll(clean, 0700); err != nil {
		return "", nil, nil, fmt.Errorf("无法创建目标目录：%w", err)
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", nil, nil, err
	}
	if !allowSameDiskMirrorForTest {
		if err := s.privateRestoreDir(ctx, resolved); err != nil {
			return "", nil, nil, fmt.Errorf("目标目录安全检查未通过：%w", err)
		}
	}
	srcDisks := physicalDisks(ctx, s.cfg.DataDir)
	dstDisks := physicalDisks(ctx, resolved)
	if !allowSameDiskMirrorForTest {
		if len(srcDisks) == 0 || len(dstDisks) == 0 {
			return "", srcDisks, dstDisks, errors.New("无法确认源盘与目标盘的物理磁盘归属，已中止同盘风险写入")
		}
		if slices.ContainsFunc(srcDisks, func(d string) bool { return slices.Contains(dstDisks, d) }) {
			return "", srcDisks, dstDisks, fmt.Errorf("目标目录与工作台位于同一块物理磁盘（%s），请选择另一块物理盘", strings.Join(dstDisks, ","))
		}
	}
	return resolved, srcDisks, dstDisks, nil
}

// RunHotMirror creates an authenticated encrypted cross-disk archive containing:
// 1. A consistent HarborDesk workspace backup (SQLite + secret.key + syshelper bundle + recovery manifest),
// 2. All managed Docker Compose + .env stack definitions,
// 3. Recent lightweight application migration bundles (up to maxMiB).
func (s *Server) runHotMirror(ctx context.Context, target, customPass string, keep, maxMiB int) (HotMirrorRecord, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	rec := HotMirrorRecord{At: nowStr, Target: target}
	if keep <= 0 {
		keep = 5
	}
	if maxMiB <= 0 {
		maxMiB = 256
	}
	resolved, srcDisks, dstDisks, err := s.validateHotMirrorTarget(ctx, target)
	if err != nil {
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}
	rec.Target = resolved
	rec.SourceDisks = srcDisks
	rec.TargetDisks = dstDisks

	pass, err := s.hotMirrorPassphrase(customPass)
	if err != nil {
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}

	tmpDir, err := os.MkdirTemp(resolved, ".hd-mirror-stage-")
	if err != nil {
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}
	defer os.RemoveAll(tmpDir)

	plainZip := filepath.Join(tmpDir, "mirror-plain.zip")
	zf, err := os.OpenFile(plainZip, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}
	zw := zip.NewWriter(zf)
	manifestItems := map[string]string{}

	// 1. Fresh consistent HarborDesk workspace backup.
	wsZip := filepath.Join(tmpDir, "workspace-backup.zip")
	var sysBundle []byte
	if hm := s.hostMgr(); hm != nil && hm.helper != nil && hm.helper.SocketExists() {
		var raw json.RawMessage
		if err := hm.helper.Call(ctx, "backup.export", "system", nil, &raw); err == nil {
			var b syshelper.BackupBundle
			if json.Unmarshal(raw, &b) == nil && b.Format == syshelper.SyshelperBackupFormat {
				sysBundle = raw
			}
		}
	}
	wsOpts := workspace.BackupOptions{
		SyshelperBundle: sysBundle,
		Recovery:        s.recoveryManifest(ctx),
	}
	var wsErr error
	if s.spApp != nil {
		wsErr = s.spApp.WithWorkspaceSnapshot(func() error {
			return workspace.CreateBackupWithOptions(ctx, s.fsDB.SQL, s.cfg.DataDir, s.cfg.StacksDir, wsZip, wsOpts)
		})
	} else {
		wsErr = workspace.CreateBackupWithOptions(ctx, s.fsDB.SQL, s.cfg.DataDir, s.cfg.StacksDir, wsZip, wsOpts)
	}
	if wsErr != nil {
		_ = zw.Close()
		_ = zf.Close()
		rec.Error = "生成工作台快照失败：" + wsErr.Error()
		s.saveMirrorRecord(rec)
		return rec, errors.New(rec.Error)
	}
	if digest, err := addFileToZip(zw, "workspace-backup.zip", wsZip); err != nil {
		_ = zw.Close()
		_ = zf.Close()
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	} else {
		manifestItems["workspace-backup.zip"] = digest
	}

	// 2. Managed Docker Compose + .env stack configs.
	if s.spApp != nil {
		if cfgs, err := s.spApp.ExportStackConfigs(); err == nil {
			rec.StacksCount = len(cfgs)
			raw, _ := json.MarshalIndent(cfgs, "", "  ")
			if w, err := zw.Create("stacks-config.json"); err == nil {
				_, _ = w.Write(raw)
				sum := sha256.Sum256(raw)
				manifestItems["stacks-config.json"] = hex.EncodeToString(sum[:])
			}
		}
		// 3. Recent lightweight application migration bundles up to maxMiB.
		bundles := s.spApp.RecentApplicationBundles(int64(maxMiB) << 20)
		for _, b := range bundles {
			name := "bundles/" + filepath.Base(b.FilePath)
			if digest, err := addFileToZip(zw, name, b.FilePath); err == nil {
				manifestItems[name] = digest
				rec.BundlesCount++
			}
		}
	}

	// 4. Manifest.
	manRaw, _ := json.MarshalIndent(map[string]any{
		"format":       "harbordesk/hot-mirror-v1",
		"createdAt":    nowStr,
		"version":      Version,
		"git":          currentRevision(),
		"stacksCount":  rec.StacksCount,
		"bundlesCount": rec.BundlesCount,
		"items":        manifestItems,
	}, "", "  ")
	if w, err := zw.Create("mirror-manifest.json"); err != nil {
		_ = zw.Close()
		_ = zf.Close()
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	} else if _, err := w.Write(manRaw); err != nil {
		_ = zw.Close()
		_ = zf.Close()
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}
	if err := zw.Close(); err != nil {
		_ = zf.Close()
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}
	if err := zf.Close(); err != nil {
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}

	fileName := "mirror-" + time.Now().UTC().Format("20060102-150405") + ".hdm"
	tmpEnc := filepath.Join(tmpDir, fileName)
	if err := stackpier.EncryptFile(plainZip, tmpEnc, pass); err != nil {
		rec.Error = "加密热镜像失败：" + err.Error()
		s.saveMirrorRecord(rec)
		return rec, errors.New(rec.Error)
	}
	if err := stackpier.VerifyEncryptedFile(tmpEnc, pass); err != nil {
		rec.Error = "热镜像回读校验失败：" + err.Error()
		s.saveMirrorRecord(rec)
		return rec, errors.New(rec.Error)
	}
	finalPath := filepath.Join(resolved, fileName)
	if err := os.Rename(tmpEnc, finalPath); err != nil {
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}
	info, err := os.Stat(finalPath)
	if err != nil {
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}
	digest, err := hashRegularFile(finalPath)
	if err != nil {
		rec.Error = err.Error()
		s.saveMirrorRecord(rec)
		return rec, err
	}
	rec.File = finalPath
	rec.Size = info.Size()
	rec.SHA256 = digest
	rec.Verified = true
	s.saveMirrorRecord(rec)
	rotateMirrors(resolved, keep)
	s.event("跨盘热镜像", fmt.Sprintf("已加密写入 %s（%d 栈 · %d 应用包 · 已验证）", fileName, rec.StacksCount, rec.BundlesCount))
	return rec, nil
}

func (s *Server) verifyLatestMirror(customPass string) (map[string]any, error) {
	rec := s.lastMirrorRecord()
	if rec == nil || rec.File == "" {
		return nil, errors.New("尚未生成跨盘热镜像")
	}
	pass, err := s.hotMirrorPassphrase(customPass)
	if err != nil {
		return nil, err
	}
	digest, err := hashRegularFile(rec.File)
	if err != nil {
		return nil, fmt.Errorf("无法读取镜像文件：%w", err)
	}
	if rec.SHA256 != "" && digest != rec.SHA256 {
		return nil, errors.New("热镜像文件 SHA-256 与记录不一致")
	}
	if err := stackpier.VerifyEncryptedFile(rec.File, pass); err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":       true,
		"file":     rec.File,
		"sha256":   digest,
		"size":     rec.Size,
		"verified": true,
		"at":       time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func addFileToZip(zw *zip.Writer, name, srcPath string) (string, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	w, err := zw.Create(name)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, h), f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func rotateMirrors(dir string, keep int) {
	if keep < 1 {
		keep = 1
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "mirror-") && strings.HasSuffix(e.Name(), ".hdm") {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for i := keep; i < len(names); i++ {
		_ = os.Remove(filepath.Join(dir, names[i]))
	}
}

func (s *Server) saveMirrorRecord(rec HotMirrorRecord) {
	if raw, err := json.Marshal(rec); err == nil {
		_ = s.setPref("ops-mirror-last", string(raw))
	}
}

func (s *Server) lastMirrorRecord() *HotMirrorRecord {
	raw := s.pref("ops-mirror-last")
	if raw == "" {
		return nil
	}
	var rec HotMirrorRecord
	if json.Unmarshal([]byte(raw), &rec) != nil {
		return nil
	}
	return &rec
}

func (s *Server) resilienceScorecard(ctx context.Context) ResilienceScorecard {
	p := s.plan()
	card := ResilienceScorecard{
		UnverifiedJobs: []string{},
		Gaps:           []string{},
	}
	mounts, _ := s.fsDB.ListMounts()
	for _, m := range mounts {
		if m.Kind == "local" {
			card.LocalDataMounts++
		}
	}
	// Copy 1 (20 pts)
	if card.LocalDataMounts > 0 {
		card.Score += 20
	}
	// Copy 2: Cross-disk encrypted hot mirror (30 pts)
	last := s.lastMirrorRecord()
	card.LastMirror = last
	if last != nil && last.Verified && last.Error == "" {
		t, err := time.Parse(time.RFC3339, last.At)
		if err == nil && time.Since(t) <= 7*24*time.Hour {
			if _, stErr := os.Stat(last.File); stErr == nil {
				card.CrossDiskMirrorReady = true
				card.CrossDiskMirrorDetail = fmt.Sprintf("已写入独立物理盘 %s（%s）", last.Target, last.At[:min(19, len(last.At))])
				card.Score += 30
			} else {
				card.CrossDiskMirrorDetail = "最近镜像文件已缺失，请立即重跑"
				card.Gaps = append(card.Gaps, "跨盘热镜像文件缺失")
			}
		} else {
			card.CrossDiskMirrorDetail = "跨盘热镜像超过 7 天未更新"
			card.Gaps = append(card.Gaps, "跨盘热镜像超过 7 天未更新")
		}
	} else if p.MirrorEnabled && p.MirrorTarget != "" {
		card.CrossDiskMirrorDetail = "已配置目标 " + p.MirrorTarget + "，待首次执行"
		card.Gaps = append(card.Gaps, "跨盘热镜像尚未完成首次校验")
	} else {
		card.CrossDiskMirrorDetail = "尚未配置跨物理盘加密热镜像（双 NVMe 单副本存在单盘故障风险）"
		card.Gaps = append(card.Gaps, "未配置跨物理盘核心资产热镜像")
	}

	// Copy 3 + Immutable (25 pts)
	jobs, _ := s.jobs()
	now := time.Now()
	for _, j := range jobs {
		if j.Enabled && !strings.HasPrefix(j.Target, "/") {
			card.OffsiteOrUSBJobs++
		}
		if slices.Contains(p.Append, j.ID) {
			card.AppendOnlyJobs++
		}
		if j.Kind == "restic" && j.Enabled {
			card.ResticJobsTotal++
			vt, err := time.Parse(time.RFC3339, j.LastSampleAt)
			if err == nil && !j.VerifyFailed && now.Sub(vt) <= 14*24*time.Hour {
				card.ResticVerifiedRecent++
			} else {
				card.UnverifiedJobs = append(card.UnverifiedJobs, j.Name)
			}
		}
	}
	card.OffsiteOrUSBJobs += len(p.Rotation)
	if card.OffsiteOrUSBJobs > 0 {
		card.Score += 15
	} else {
		card.Gaps = append(card.Gaps, "缺少远程异地或 USB 轮换离线副本")
	}
	if card.AppendOnlyJobs > 0 {
		card.Score += 10
	} else {
		card.Gaps = append(card.Gaps, "未启用仅追加（防删除）保护任务")
	}

	// 0 Unverified backups (25 pts)
	if card.ResticJobsTotal > 0 {
		if len(card.UnverifiedJobs) == 0 {
			card.Score += 25
		} else {
			card.Score += int(25 * card.ResticVerifiedRecent / card.ResticJobsTotal)
			card.Gaps = append(card.Gaps, fmt.Sprintf("%d 个 Restic 任务近 14 天未通过抽样真恢复验证：%s", len(card.UnverifiedJobs), strings.Join(card.UnverifiedJobs, "、")))
		}
	} else {
		card.Gaps = append(card.Gaps, "尚未配置启用的 Restic 版本化备份任务")
	}
	return card
}

func (s *Server) verifyAllResticSamples(ctx context.Context) (map[string]any, error) {
	if s.dataBackups == nil {
		return nil, errors.New("备份引擎未就绪")
	}
	jobs, _ := s.jobs()
	results := []map[string]any{}
	failed := 0
	for _, j := range jobs {
		if !j.Enabled || j.Kind != "restic" {
			continue
		}
		report, err := s.dataBackups.verifyRestic(ctx, j.ID, true)
		item := map[string]any{"id": j.ID, "name": j.Name, "ok": err == nil, "report": report}
		if err != nil {
			item["error"] = err.Error()
			failed++
		}
		results = append(results, item)
	}
	return map[string]any{
		"checked": len(results),
		"failed":  failed,
		"results": results,
	}, nil
}
