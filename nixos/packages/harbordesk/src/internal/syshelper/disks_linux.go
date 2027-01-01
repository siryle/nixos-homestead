//go:build linux

package syshelper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

func (s *Service) storageStatePath() string {
	return filepath.Join(s.cfg.StateDir, StorageStateRel)
}

func (s *Service) loadStorageState() (StorageState, error) {
	raw, err := os.ReadFile(s.storageStatePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return StorageState{Version: 1, Mounts: []ManagedMount{}, MergerFSPools: []MergerFSPool{}}, nil
		}
		return StorageState{}, fmt.Errorf("读取存储状态文件 %s 失败: %w", s.storageStatePath(), err)
	}
	var st StorageState
	if err := json.Unmarshal(raw, &st); err != nil {
		return StorageState{}, fmt.Errorf("解析存储状态文件 %s 失败: %w", s.storageStatePath(), err)
	}
	if st.Mounts == nil {
		st.Mounts = []ManagedMount{}
	}
	if st.MergerFSPools == nil {
		st.MergerFSPools = []MergerFSPool{}
	}
	return st, nil
}

func (s *Service) saveStorageState(st StorageState) error {
	st.Version = 1
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.storageStatePath(), append(b, '\n'), 0o640)
}

func (s *Service) activeMounts() ([]MountEntry, error) {
	out, err := runTool(context.Background(), 5*time.Second, "findmnt", "-rn", "-o", "SOURCE,TARGET,FSTYPE,OPTIONS")
	if err != nil {
		return nil, fmt.Errorf("findmnt 执行失败: %w", err)
	}
	var entries []MountEntry
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 3 {
			opts := ""
			if len(fields) >= 4 {
				opts = fields[3]
			}
			entries = append(entries, MountEntry{
				Source:  fields[0],
				Target:  fields[1],
				FSType:  fields[2],
				Options: opts,
			})
		}
	}
	if raw, err := os.ReadFile("/proc/swaps"); err == nil {
		lines := strings.Split(string(raw), "\n")
		for _, line := range lines[min(1, len(lines)):] {
			fields := strings.Fields(strings.TrimSpace(line))
			if len(fields) >= 1 && strings.HasPrefix(fields[0], "/dev/") {
				entries = append(entries, MountEntry{Source: fields[0], Target: "[SWAP]", FSType: "swap"})
			}
		}
	}
	return entries, nil
}

type lsblkOutput struct {
	BlockDevices []lsblkNode `json:"blockdevices"`
}

type lsblkNode struct {
	PTType      string      `json:"pttype"`
	Transport   string      `json:"tran"`
	Removable   bool        `json:"rm"`
	ReadOnly    bool        `json:"ro"`
	PartUUID    string      `json:"partuuid"`
	WWN         string      `json:"wwn"`
	Name        string      `json:"name"`
	Path        string      `json:"path"`
	Type        string      `json:"type"`
	Size        uint64      `json:"size"`
	Model       string      `json:"model"`
	Serial      string      `json:"serial"`
	Rota        bool        `json:"rota"`
	FSType      string      `json:"fstype"`
	Label       string      `json:"label"`
	UUID        string      `json:"uuid"`
	MountPoints []string    `json:"mountpoints"`
	Children    []lsblkNode `json:"children"`
}

func (s *Service) listBlockDevices(ctx context.Context) ([]lsblkNode, error) {
	out, err := runTool(ctx, 8*time.Second, "lsblk", "-J", "-b", "-o", "NAME,PATH,TYPE,SIZE,MODEL,SERIAL,ROTA,FSTYPE,LABEL,UUID,MOUNTPOINTS,TRAN,RM,RO,PARTUUID,WWN,PTTYPE")
	if err != nil {
		return nil, err
	}
	var parsed lsblkOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, err
	}
	return parsed.BlockDevices, nil
}

const disksOverviewCacheTTL = 20 * time.Second

func (s *Service) invalidateDisksCache() {
	s.disksCacheMu.Lock()
	s.disksCacheAt = time.Time{}
	s.disksCacheGen++
	s.disksCacheMu.Unlock()
}

func (s *Service) disksOverviewCached(ctx context.Context) (DiskOverview, error) {
	for {
		s.disksCacheMu.Lock()
		if !s.disksCacheAt.IsZero() && time.Since(s.disksCacheAt) < disksOverviewCacheTTL {
			ov := s.disksCacheVal
			s.disksCacheMu.Unlock()
			return ov, nil
		}
		if wait := s.disksCacheWait; wait != nil {
			s.disksCacheMu.Unlock()
			select {
			case <-wait:
				s.disksCacheMu.Lock()
				ov, err := s.disksCacheVal, s.disksCacheErr
				valid := !s.disksCacheAt.IsZero()
				s.disksCacheMu.Unlock()
				if err != nil {
					return DiskOverview{}, err
				}
				if valid {
					return ov, nil
				}
				continue
			case <-ctx.Done():
				return DiskOverview{}, ctx.Err()
			}
		}
		done := make(chan struct{})
		gen := s.disksCacheGen
		s.disksCacheWait = done
		s.disksCacheMu.Unlock()

		// Use a detached bounded context so one caller aborting does not cancel coalesced waiters.
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 20*time.Second)
		ov, err := s.disksOverview(probeCtx)
		probeCancel()

		s.disksCacheMu.Lock()
		if s.disksCacheGen == gen {
			s.disksCacheErr = err
			if err == nil {
				s.disksCacheVal = ov
				s.disksCacheAt = time.Now()
			}
		} else {
			// Cache was invalidated mid-probe; clear stale error and let next caller re-probe.
			s.disksCacheErr = nil
		}
		s.disksCacheWait = nil
		close(done)
		s.disksCacheMu.Unlock()
		return ov, err
	}
}

func (s *Service) disksOverview(ctx context.Context) (DiskOverview, error) {
	ov := DiskOverview{
		Disks:           []DiskDevice{},
		ManagedMounts:   []ManagedMount{},
		MergerFSPools:   []MergerFSPool{},
		SmartctlReady:   findTool("smartctl") != "",
		FormatReady:     findTool("mkfs.ext4") != "" && findTool("mkfs.xfs") != "" && (findTool("sgdisk") != "" || findTool("sfdisk") != ""),
		MergerFSReady:   findTool("mergerfs") != "",
		HelperConnected: true,
		SupportedFS:     []string{"ext4", "xfs"},
	}
	nodes, err := s.listBlockDevices(ctx)
	if err != nil {
		return ov, err
	}
	mounts, err := s.activeMounts()
	if err != nil {
		return ov, err
	}
	protected := ProtectedDisksFromMounts(mounts, s.cfg.ExtraProtect)
	st, err := s.loadStorageState()
	if err != nil {
		return ov, err
	}
	managedByUUID := map[string]ManagedMount{}
	mountedByTarget := map[string]bool{}
	for _, m := range mounts {
		mountedByTarget[m.Target] = true
	}
	for i := range st.Mounts {
		mm := st.Mounts[i]
		mm.Mounted = mountedByTarget[mm.MountPoint]
		if mm.Mounted {
			var fsStat syscall.Statfs_t
			if err := syscall.Statfs(mm.MountPoint, &fsStat); err == nil && fsStat.Bsize > 0 && fsStat.Blocks >= fsStat.Bfree {
				mm.TotalBytes = fsStat.Blocks * uint64(fsStat.Bsize)
				mm.UsedBytes = (fsStat.Blocks - fsStat.Bfree) * uint64(fsStat.Bsize)
			}
		}
		managedByUUID[mm.DeviceUUID] = mm
		ov.ManagedMounts = append(ov.ManagedMounts, mm)
	}
	for i := range st.MergerFSPools {
		pool := st.MergerFSPools[i]
		pool.Mounted = mountedByTarget[pool.MountPoint]
		if pool.Mounted {
			var fsStat syscall.Statfs_t
			if err := syscall.Statfs(pool.MountPoint, &fsStat); err == nil && fsStat.Bsize > 0 && fsStat.Blocks >= fsStat.Bfree {
				pool.TotalBytes = fsStat.Blocks * uint64(fsStat.Bsize)
				pool.UsedBytes = (fsStat.Blocks - fsStat.Bfree) * uint64(fsStat.Bsize)
			}
		}
		ov.MergerFSPools = append(ov.MergerFSPools, pool)
	}

	for _, n := range nodes {
		if n.Type != "disk" {
			continue
		}
		if strings.HasPrefix(n.Name, "loop") || strings.HasPrefix(n.Name, "ram") || strings.HasPrefix(n.Name, "zram") {
			continue
		}
		kind := "HDD"
		if strings.HasPrefix(n.Name, "nvme") {
			kind = "NVMe"
		} else if !n.Rota {
			kind = "SSD"
		}
		dev := DiskDevice{
			Name:       n.Name,
			Path:       n.Path,
			Model:      strings.TrimSpace(n.Model),
			Serial:     strings.TrimSpace(n.Serial),
			Kind:       kind,
			SizeBytes:  n.Size,
			Partitions: []DiskPartition{},
		}
		if reason, ok := protected[n.Name]; ok {
			dev.Protected = true
			dev.ProtectReason = reason
		}
		anyMounted := false
		for _, ch := range n.Children {
			mp := primaryMountPoint(ch.MountPoints)
			anyMounted = anyMounted || mp != ""
			mm, isManaged := managedByUUID[ch.UUID]
			part := DiskPartition{
				Name:       ch.Name,
				Path:       ch.Path,
				SizeBytes:  ch.Size,
				FSType:     ch.FSType,
				Label:      ch.Label,
				UUID:       ch.UUID,
				MountPoint: mp,
				Managed:    isManaged,
				Protected:  dev.Protected,
				ProtectWhy: dev.ProtectReason,
			}
			if isManaged {
				dev.ManagedMountIDs = append(dev.ManagedMountIDs, mm.ID)
			}
			dev.Partitions = append(dev.Partitions, part)
		}
		if !dev.Protected && !anyMounted && len(dev.ManagedMountIDs) == 0 && blankDisk(n) {
			dev.Idle = true
		}
		ov.Disks = append(ov.Disks, dev)
	}
	// Bound concurrent smartctl probes with a shorter per-disk timeout so >5 disks
	// won't exceed the client's 25s RPC timeout.
	policies, _ := s.sleepPolicies()
	for i, d := range ov.Disks {
		if m, ok := policies[d.Serial]; ok {
			ov.Disks[i].SleepMinutes = &m
		}
	}
	if ov.SmartctlReady && len(ov.Disks) > 0 {
		const maxConcurrentSmart = 4
		sem := make(chan struct{}, maxConcurrentSmart)
		var wg sync.WaitGroup
		for i := range ov.Disks {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				smart, _ := s.diskSMARTWithTimeout(ctx, ov.Disks[idx].Path, 3*time.Second)
				ov.Disks[idx].Smart = &smart
				ov.Disks[idx].TempC = smart.TempC
				ov.Disks[idx].Health = smart.Health
				ov.Disks[idx].PowerOnHours = smart.PowerOnHours
				ov.Disks[idx].PercentUsed = smart.PercentUsed
				ov.Disks[idx].Standby = smart.Standby
			}(i)
		}
		wg.Wait()
	}
	return ov, nil
}

func (s *Service) diskSMART(ctx context.Context, device string) (SMARTDetail, error) {
	return s.diskSMARTWithTimeout(ctx, device, 5*time.Second)
}

func (s *Service) diskSMARTWithTimeout(ctx context.Context, device string, timeout time.Duration) (SMARTDetail, error) {
	if err := ValidateBlockDevicePath(device); err != nil {
		return SMARTDetail{Device: device, Error: err.Error()}, err
	}
	bin := findTool("smartctl")
	if bin == "" {
		return SMARTDetail{Device: device, Error: "未安装 smartmontools"}, nil
	}
	subCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(subCtx, bin, "-j", "-n", "standby", "-a", device)
	out, err := cmd.Output()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		}
	}
	return ParseSmartctlFull(device, out, exitCode), nil
}

func (s *Service) diskSelfTest(ctx context.Context, req DiskSelfTestRequest) (map[string]any, error) {
	if err := ValidateBlockDevicePath(req.Device); err != nil {
		return nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "short" && mode != "long" {
		return nil, fmt.Errorf("自检模式仅支持 short 或 long")
	}
	out, err := runTool(ctx, 10*time.Second, "smartctl", "-t", mode, req.Device)
	if err != nil {
		return nil, err
	}
	return map[string]any{"device": req.Device, "mode": mode, "output": strings.TrimSpace(string(out))}, nil
}

func diskInstance(d lsblkNode, seq string) string {
	if seq == "" {
		return ""
	}
	return mediaID(d.Path, seq, d.Serial, d.WWN, d.Model, strconv.FormatUint(d.Size, 10))
}
func currentDiskInstance(d lsblkNode) string {
	return diskInstance(d, sysValue("/sys/class/block/"+d.Name+"/diskseq"))
}
func requireInitDisk(d lsblkNode, instance, part string) error {
	if instance == "" || currentDiskInstance(d) != instance {
		return errors.New("磁盘已变化，请重新预览初始化方案")
	}
	if part == "" && blankDisk(d) {
		return nil
	}
	if part != "" && !d.ReadOnly && d.PTType == "gpt" && len(d.Children) == 1 && primaryMountPoint(d.MountPoints) == "" {
		p := d.Children[0]
		if p.Path == part && p.Type == "part" && len(p.Children) == 0 && !p.ReadOnly && primaryMountPoint(p.MountPoints) == "" {
			return nil
		}
	}
	return errors.New("分区状态与初始化方案不符，已停止操作")
}

func (s *Service) validateTargetDiskForInit(ctx context.Context, device string) (lsblkNode, error) {
	if err := ValidateBlockDevicePath(device); err != nil {
		return lsblkNode{}, err
	}
	nodes, err := s.listBlockDevices(ctx)
	if err != nil {
		return lsblkNode{}, err
	}
	var target *lsblkNode
	for i := range nodes {
		if nodes[i].Path == device && nodes[i].Type == "disk" {
			target = &nodes[i]
			break
		}
	}
	if target == nil {
		return lsblkNode{}, fmt.Errorf("未找到物理磁盘 %s", device)
	}
	mounts, err := s.activeMounts()
	if err != nil {
		return lsblkNode{}, fmt.Errorf("无法读取当前挂载信息，拒绝初始化磁盘: %w", err)
	}
	protected := ProtectedDisksFromMounts(mounts, s.cfg.ExtraProtect)
	if reason, ok := protected[target.Name]; ok {
		return lsblkNode{}, fmt.Errorf("硬保护拦截：%s 属于受保护磁盘（%s），禁止分区或格式化", device, reason)
	}
	for _, m := range target.MountPoints {
		if m != "" {
			return lsblkNode{}, fmt.Errorf("磁盘 %s 存在活跃挂载 %s，禁止初始化", device, m)
		}
	}
	if !blankDisk(*target) {
		return lsblkNode{}, errors.New("仅允许初始化无分区、无文件系统且未挂载的空盘。已有数据请使用挂载已有分区")
	}
	return *target, nil
}

func (s *Service) diskInit(ctx context.Context, req DiskInitRequest) (any, error) {
	if err := ValidateFSType(req.FSType); err != nil {
		return nil, err
	}
	if err := ValidateFSLabel(req.Label); err != nil {
		return nil, err
	}
	if err := ValidateMountPoint(req.MountPoint); err != nil {
		return nil, err
	}
	target, err := s.validateTargetDiskForInit(ctx, req.Device)
	if err != nil {
		return nil, err
	}
	fsType := strings.ToLower(strings.TrimSpace(req.FSType))
	mp := filepath.Clean(strings.TrimSpace(req.MountPoint))
	partPath := target.Path + "1"
	if strings.HasPrefix(target.Name, "nvme") || strings.HasPrefix(target.Name, "mmcblk") {
		partPath = target.Path + "p1"
	}
	plan := DiskInitPlan{
		Instance:   currentDiskInstance(target),
		Device:     target.Path,
		Model:      strings.TrimSpace(target.Model),
		Serial:     strings.TrimSpace(target.Serial),
		SizeBytes:  target.Size,
		FSType:     fsType,
		Label:      strings.TrimSpace(req.Label),
		MountPoint: mp,
		Steps: []string{
			fmt.Sprintf("清除 %s 现有分区表并创建单一 GPT 分区", target.Path),
			fmt.Sprintf("使用 %s 格式化 %s", fsType, partPath),
			fmt.Sprintf("读取新分区 UUID 并写入 %s", s.storageStatePath()),
			fmt.Sprintf("挂载到 %s（nofail,noatime）", mp),
		},
	}
	if plan.Instance == "" {
		return nil, errors.New("无法确认磁盘连接身份")
	}
	if req.DryRun {
		return plan, nil
	}
	if strings.TrimSpace(req.ConfirmName) != target.Path {
		return nil, fmt.Errorf("二次确认失败：请准确输入设备路径 %s", target.Path)
	}
	st, err := s.loadStorageState()
	if err != nil {
		return nil, err
	}
	for _, existing := range st.Mounts {
		if existing.MountPoint == mp {
			return nil, fmt.Errorf("挂载点 %s 已被 %s 占用", mp, existing.Name)
		}
	}
	for _, pool := range st.MergerFSPools {
		if pool.MountPoint == mp {
			return nil, fmt.Errorf("挂载点 %s 已被 mergerfs 联合池 %s 占用", mp, pool.Name)
		}
	}
	mounts, err := s.activeMounts()
	if err != nil {
		return nil, fmt.Errorf("无法检查挂载点占用: %w", err)
	}
	for _, m := range mounts {
		if m.Target == mp {
			return nil, fmt.Errorf("挂载点 %s 当前已被活跃挂载（%s）占用", mp, m.Source)
		}
	}

	target, err = s.validateTargetDiskForInit(ctx, req.Device)
	if err != nil {
		return nil, err
	}
	if err := requireInitDisk(target, req.Instance, ""); err != nil {
		return nil, err
	}
	var logBuf strings.Builder
	// 1. Partition with GPT (prefer sgdisk, fallback to sfdisk).
	if findTool("sgdisk") != "" {
		out, err := runTool(ctx, 20*time.Second, "sgdisk", "-Z", "-o", "-n", "1:0:0", "-t", "1:8300", target.Path)
		logBuf.Write(out)
		if err != nil {
			return nil, err
		}
	} else {
		subCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		cmd := exec.CommandContext(subCtx, findTool("sfdisk"), "--wipe", "always", target.Path)
		cmd.Stdin = strings.NewReader("label: gpt\n, , linux\n")
		out, err := cmd.CombinedOutput()
		cancel()
		logBuf.Write(out)
		if err != nil {
			return nil, fmt.Errorf("sfdisk 分区失败: %s", strings.TrimSpace(string(out)))
		}
	}
	if _, err := runTool(ctx, 10*time.Second, "udevadm", "settle", "--timeout=5"); err != nil {
		return nil, err
	}
	nodes, err := s.listBlockDevices(ctx)
	if err != nil {
		return nil, err
	}
	var fresh lsblkNode
	for _, d := range nodes {
		if d.Path == target.Path && d.Type == "disk" {
			fresh = d
			break
		}
	}
	if err := requireInitDisk(fresh, req.Instance, partPath); err != nil {
		return nil, err
	}

	// 2. Format as ext4 or xfs.
	var mkfsArgs []string
	if fsType == "ext4" {
		mkfsArgs = []string{"-F"}
		if plan.Label != "" {
			mkfsArgs = append(mkfsArgs, "-L", plan.Label)
		}
		mkfsArgs = append(mkfsArgs, partPath)
	} else {
		mkfsArgs = []string{"-f"}
		if plan.Label != "" {
			mkfsArgs = append(mkfsArgs, "-L", plan.Label)
		}
		mkfsArgs = append(mkfsArgs, partPath)
	}
	out, err := runTool(ctx, 5*time.Minute, "mkfs."+fsType, mkfsArgs...)
	logBuf.Write(out)
	if err != nil {
		return nil, err
	}
	_, _ = runTool(ctx, 10*time.Second, "udevadm", "settle", "--timeout=5")

	// 3. Read UUID via blkid.
	uuidOut, err := runTool(ctx, 5*time.Second, "blkid", "-s", "UUID", "-o", "value", partPath)
	if err != nil {
		return nil, fmt.Errorf("获取分区 UUID 失败: %w", err)
	}
	uuid := strings.TrimSpace(string(uuidOut))
	if uuid == "" {
		return nil, fmt.Errorf("分区 %s 未返回有效 UUID", partPath)
	}

	// 4. Create mountpoint and mount via PID 1 systemd-mount so the mount is
	// visible on the host namespace even when harbordesk-syshelper runs under
	// ProtectSystem=strict (slave mount namespace).
	if err := os.MkdirAll(mp, 0o775); err != nil {
		return nil, fmt.Errorf("创建挂载目录失败: %w", err)
	}
	if err := s.mountFS(ctx, fsType, uuid, partPath, mp, true); err != nil {
		return nil, err
	}
	// Make the freshly formatted pool root writable by the configured NAS admin/group.
	if s.cfg.SocketGroup != "" {
		if u, err := user.Lookup(s.cfg.SocketGroup); err == nil {
			uid, uErr := strconv.Atoi(u.Uid)
			gid, gErr := strconv.Atoi(u.Gid)
			if uErr == nil && gErr == nil {
				if err := os.Chown(mp, uid, gid); err != nil {
					log.Printf("[syshelper] warning: chown %s -> %d:%d failed: %v", mp, uid, gid, err)
				}
			}
		} else if grp, err := user.LookupGroup(s.cfg.SocketGroup); err == nil {
			if gid, err := strconv.Atoi(grp.Gid); err == nil {
				if err := os.Chown(mp, 0, gid); err != nil {
					log.Printf("[syshelper] warning: chown %s -> 0:%d failed: %v", mp, gid, err)
				}
			}
		} else {
			log.Printf("[syshelper] warning: user/group %q not found for chown %s", s.cfg.SocketGroup, mp)
		}
	}
	if err := os.Chmod(mp, 0o775); err != nil {
		log.Printf("[syshelper] warning: chmod %s -> 0775 failed: %v", mp, err)
	}

	name := filepath.Base(mp)
	mm := ManagedMount{
		ID:         "pool-" + name + "-" + fmt.Sprintf("%d", time.Now().Unix()),
		Name:       name,
		DeviceUUID: uuid,
		PartPath:   partPath,
		DiskName:   target.Name,
		FSType:     fsType,
		Label:      plan.Label,
		MountPoint: mp,
		Options:    "noatime,nofail",
		Mounted:    true,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	st.Mounts = append(st.Mounts, mm)
	if err := s.saveStorageState(st); err != nil {
		log.Printf("[syshelper] error: saveStorageState failed after diskInit(%s): %v; rolling back mount %s", target.Path, err, mp)
		if rbErr := s.umountFS(ctx, mp); rbErr != nil {
			log.Printf("[syshelper] error: rollback unmount %s failed: %v", mp, rbErr)
			return nil, fmt.Errorf("保存存储状态失败（且回滚卸载 %s 失败: %v）: %w", mp, rbErr, err)
		}
		return nil, fmt.Errorf("保存存储状态失败（已回滚卸载 %s）: %w", mp, err)
	}
	s.invalidateDisksCache()
	return DiskInitResult{Mount: mm, Output: strings.TrimSpace(logBuf.String())}, nil
}

func (s *Service) mountFS(ctx context.Context, fsType, uuid, fallbackPart, mp string, useSystemd bool) error {
	if err := ValidateFSType(fsType); err != nil {
		return err
	}
	if err := ValidateDeviceUUID(uuid); err != nil {
		return err
	}
	if err := ValidateMountPoint(mp); err != nil {
		return err
	}
	if strings.TrimSpace(fallbackPart) != "" {
		if err := ValidatePartitionPath(fallbackPart); err != nil {
			return err
		}
	}
	if useSystemd && findTool("systemd-mount") != "" {
		src := "/dev/disk/by-uuid/" + uuid
		if _, err := os.Stat(src); err != nil {
			// Device names may be reused after hot removal.
			actual, probeErr := runTool(ctx, 5*time.Second, "blkid", "-p", "-s", "UUID", "-o", "value", fallbackPart)
			if fallbackPart == "" || probeErr != nil || strings.TrimSpace(string(actual)) != uuid {
				return errors.New("设备 UUID 不匹配，已拒绝挂载")
			}
			src = fallbackPart
		}
		_, err := runTool(ctx, 20*time.Second, "systemd-mount", "--no-ask-password", "--options=noatime,nofail", "--type="+fsType, src, mp)
		return err
	}
	_, err := runTool(ctx, 15*time.Second, "mount", "-t", fsType, "-o", "noatime,nofail", "UUID="+uuid, mp)
	return err
}

func (s *Service) umountFS(ctx context.Context, mp string) error {
	if findTool("systemd-mount") != "" {
		_, err := runTool(ctx, 20*time.Second, "systemd-mount", "--umount", mp)
		return err
	}
	_, err := runTool(ctx, 15*time.Second, "umount", mp)
	return err
}

func (s *Service) diskMountByID(ctx context.Context, id string) (ManagedMount, error) {
	st, err := s.loadStorageState()
	if err != nil {
		return ManagedMount{}, err
	}
	for i := range st.Mounts {
		if st.Mounts[i].ID == id {
			mm := st.Mounts[i]
			if err := ValidateMountPoint(mm.MountPoint); err != nil {
				return mm, err
			}
			if err := os.MkdirAll(mm.MountPoint, 0o775); err != nil {
				return mm, err
			}
			if err := s.mountFS(ctx, mm.FSType, mm.DeviceUUID, mm.PartPath, mm.MountPoint, true); err != nil {
				return mm, err
			}
			mm.Mounted = true
			s.invalidateDisksCache()
			return mm, nil
		}
	}
	return ManagedMount{}, fmt.Errorf("未找到托管挂载记录 %q", id)
}

func (s *Service) diskUnmount(ctx context.Context, req DiskUnmountRequest) (map[string]any, error) {
	st, err := s.loadStorageState()
	if err != nil {
		return nil, err
	}
	idx := -1
	for i := range st.Mounts {
		if st.Mounts[i].ID == req.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("未找到托管挂载记录 %q", req.ID)
	}
	mm := st.Mounts[idx]
	mounts, err := s.activeMounts()
	if err != nil {
		return nil, fmt.Errorf("无法检查当前挂载状态: %w", err)
	}
	mountedTargets := map[string]bool{}
	for _, m := range mounts {
		mountedTargets[m.Target] = true
	}
	for _, pool := range st.MergerFSPools {
		if !mountedTargets[pool.MountPoint] {
			continue
		}
		for _, br := range pool.Branches {
			if br == mm.MountPoint || strings.HasPrefix(br, mm.MountPoint+"/") {
				return nil, fmt.Errorf("请先卸载引用了 %s 的 mergerfs 联合池 %s", mm.MountPoint, pool.MountPoint)
			}
		}
	}
	if err := s.checkMediaSessions(ctx, []MediaVolume{{MountPoint: mm.MountPoint, Name: mm.Name}}); err != nil {
		return nil, err
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, 5*time.Second)
	out, ferr := exec.CommandContext(probeCtx, findTool("fuser"), "-mM", mm.MountPoint).CombinedOutput()
	cancelProbe()
	var exitErr *exec.ExitError
	if !errors.As(ferr, &exitErr) || exitErr.ExitCode() != 1 || len(out) > 0 {
		return nil, fmt.Errorf("%s 正在使用或无法检查占用，请关闭文件、共享连接和容器后重试", mm.Name)
	}
	if err := s.umountFS(ctx, mm.MountPoint); err != nil {
		return nil, err
	}
	if req.Remove {
		st.Mounts = append(st.Mounts[:idx], st.Mounts[idx+1:]...)
		if err := s.saveStorageState(st); err != nil {
			// Best-effort remount via systemd-mount so state and live host mount stay consistent.
			if rbErr := s.mountFS(ctx, mm.FSType, mm.DeviceUUID, mm.PartPath, mm.MountPoint, true); rbErr != nil {
				log.Printf("[syshelper] error: rollback remount %s failed after saveStorageState error: %v", mm.MountPoint, rbErr)
			}
			return nil, err
		}
	}
	s.invalidateDisksCache()
	return map[string]any{"id": req.ID, "unmounted": true, "removed": req.Remove}, nil
}

// MountAll mounts every managed UUID entry recorded in storage.json (for boot unit).
func (s *Service) MountAll(ctx context.Context) error {
	st, err := s.loadStorageState()
	if err != nil {
		return err
	}
	mounts, err := s.activeMounts()
	if err != nil {
		return fmt.Errorf("无法读取当前挂载信息: %w", err)
	}
	mounted := map[string]bool{}
	for _, m := range mounts {
		mounted[m.Target] = true
	}
	var errs []string
	for _, mm := range st.Mounts {
		if err := ValidateFSType(mm.FSType); err != nil {
			errs = append(errs, mm.Name+": "+err.Error())
			continue
		}
		if err := ValidateMountPoint(mm.MountPoint); err != nil {
			errs = append(errs, mm.Name+": "+err.Error())
			continue
		}
		if mounted[mm.MountPoint] {
			continue
		}
		if err := os.MkdirAll(mm.MountPoint, 0o775); err != nil {
			errs = append(errs, mm.Name+": "+err.Error())
			continue
		}
		if err := s.mountFS(ctx, mm.FSType, mm.DeviceUUID, mm.PartPath, mm.MountPoint, false); err != nil {
			errs = append(errs, mm.Name+": "+err.Error())
		} else {
			mounted[mm.MountPoint] = true
		}
	}
	for _, pool := range st.MergerFSPools {
		if err := ValidateMountPoint(pool.MountPoint); err != nil {
			errs = append(errs, pool.Name+": "+err.Error())
			continue
		}
		if mounted[pool.MountPoint] {
			continue
		}
		if err := s.mountMergerFS(ctx, pool); err != nil {
			errs = append(errs, pool.Name+": "+err.Error())
		}
	}
	// Restore trusted fixed volumes before Samba and Docker start. Missing
	// volumes are optional. Hotplug reconciliation retries after startup.
	if _, err := os.Stat(mediaStatePath()); err == nil {
		media, e := s.media(ctx, MediaRequest{Action: "boot"})
		if e != nil {
			log.Printf("读取已有分区策略失败: %v", e)
		}
		for _, v := range media {
			if v.Warning != "" {
				log.Printf("自动挂载 %s: %s", v.Device, v.Warning)
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("部分托管挂载失败: %s", strings.Join(errs, "; "))
	}
	return nil
}

func mergerfsUnitName(poolName string) string {
	return "harbordesk-mergerfs-" + poolName + ".service"
}

func (s *Service) isTargetMounted(mp string) bool {
	mounts, err := s.activeMounts()
	if err != nil {
		return false
	}
	for _, m := range mounts {
		if m.Target == mp {
			return true
		}
	}
	return false
}

// The empty directory under an absent branch belongs to the system disk.
// Check the filesystem actually covering each path, including nested mounts.
func (s *Service) branchUUIDs(ctx context.Context, branches []string, recorded map[string]string) (map[string]string, error) {
	st, err := s.loadStorageState()
	if err != nil {
		return nil, err
	}
	ids := make(map[string]string, len(branches))
	for _, br := range branches {
		if info, e := os.Stat(br); e != nil || !info.IsDir() {
			return nil, fmt.Errorf("分支目录 %s 不可用", br)
		}
		b, e := runTool(ctx, 5*time.Second, "findmnt", "-J", "-T", br, "-o", "TARGET,UUID,SOURCE,FSTYPE")
		if e != nil {
			return nil, fmt.Errorf("无法确认分支 %s 挂载状态: %w", br, e)
		}
		var result struct {
			Filesystems []struct{ Target, UUID, Source, FSType string }
		}
		// ProtectSystem may propagate identical rows. Never accept distinct sources.
		if json.Unmarshal(b, &result) != nil || len(slices.Compact(result.Filesystems)) != 1 {
			return nil, fmt.Errorf("分支 %s 挂载状态不明确", br)
		}
		fs := result.Filesystems[0]
		if err := checkBranch(br, fs.Target, fs.UUID, recorded[br], st.Mounts, os.Getenv("HD_STORAGE_UUID")); err != nil {
			return nil, err
		}
		ids[br] = fs.UUID
	}
	return ids, nil
}

func checkBranch(br, target, uuid, recorded string, mounts []ManagedMount, primary string) error {
	expected, base := recorded, ""
	if isSameOrSubpath(br, "/srv/storage") {
		base, expected = "/srv/storage", strings.ToLower(primary)
	}
	for _, m := range mounts {
		if isSameOrSubpath(br, m.MountPoint) && len(m.MountPoint) > len(base) {
			base, expected = m.MountPoint, m.DeviceUUID
		}
	}
	// Never accept a parent such as /, /srv, /mnt or /srv/pools as a data branch.
	dataMount := strings.HasPrefix(target, "/srv/pools/") || strings.HasPrefix(target, "/mnt/") || target == "/srv/storage"
	if !dataMount || !isSameOrSubpath(br, target) || uuid == "" || (base != "" && (target != base || expected == "")) || (expected != "" && uuid != expected) || (recorded != "" && uuid != recorded) {
		return fmt.Errorf("分支 %s 未挂载在预期数据盘上或 UUID 不符，已阻止启动联合存储池", br)
	}
	return nil
}

func (s *Service) mountMergerFS(ctx context.Context, pool MergerFSPool) error {
	bin := findTool("mergerfs")
	if bin == "" {
		return fmt.Errorf("缺少系统工具: mergerfs（请在 NixOS 模块中启用 mergerfs）")
	}
	branches, err := ValidateMergerFSBranches(pool.Branches, pool.MountPoint)
	if err != nil {
		return err
	}
	if _, err = s.branchUUIDs(ctx, branches, pool.BranchUUIDs); err != nil {
		return err
	}
	if err := os.MkdirAll(pool.MountPoint, 0o775); err != nil {
		return fmt.Errorf("创建 mergerfs 挂载目录失败: %w", err)
	}
	opts := BuildMergerFSOptions(pool.Name, pool.CreatePolicy, pool.MinFreeSpace)
	src := strings.Join(branches, ":")
	unit := mergerfsUnitName(pool.Name)

	// Launch mergerfs as a transient PID 1 unit in foreground mode (-f) so the FUSE
	// mount lives in the host mount namespace even when harbordesk-syshelper runs
	// under ProtectSystem=strict, and survives service restarts cleanly.
	if findTool("systemd-run") != "" {
		_, _ = runTool(ctx, 10*time.Second, "systemctl", "reset-failed", unit)
		if _, err := runTool(ctx, 20*time.Second, "systemd-run",
			"--unit="+unit,
			"--description=HarborDesk mergerfs pool "+pool.Name,
			"--property=Type=simple",
			"--property=Restart=no",
			"--property=KillMode=mixed",
			"--", bin, "-f", "-o", opts, src, pool.MountPoint,
		); err != nil {
			return err
		}
	} else {
		if _, err := runTool(ctx, 20*time.Second, "mergerfs", "-o", opts, src, pool.MountPoint); err != nil {
			return err
		}
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s.isTargetMounted(pool.MountPoint) {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	detail := ""
	if out, err := runTool(ctx, 5*time.Second, "journalctl", "-u", unit, "-n", "10", "--no-pager"); err == nil {
		detail = strings.TrimSpace(string(out))
	}
	if detail != "" {
		return fmt.Errorf("mergerfs 挂载 %s 超时未就绪: %s", pool.MountPoint, detail)
	}
	return fmt.Errorf("mergerfs 挂载 %s 超时未就绪", pool.MountPoint)
}

func (s *Service) umountMergerFS(ctx context.Context, pool MergerFSPool) error {
	unit := mergerfsUnitName(pool.Name)
	var firstErr error
	if s.isTargetMounted(pool.MountPoint) {
		if err := s.umountFS(ctx, pool.MountPoint); err != nil {
			firstErr = err
			if findTool("fusermount3") != "" {
				if _, err2 := runTool(ctx, 10*time.Second, "fusermount3", "-u", pool.MountPoint); err2 == nil {
					firstErr = nil
				}
			}
		}
		if firstErr != nil && s.isTargetMounted(pool.MountPoint) {
			// Do not kill the mergerfs daemon while the filesystem is still mounted.
			return firstErr
		}
	}
	if findTool("systemctl") != "" {
		_, _ = runTool(ctx, 10*time.Second, "systemctl", "stop", unit)
		_, _ = runTool(ctx, 5*time.Second, "systemctl", "reset-failed", unit)
	}
	return nil
}

func (s *Service) mergerfsSave(ctx context.Context, req MergerFSSaveRequest) (MergerFSPool, error) {
	if err := ValidateMountPoint(req.MountPoint); err != nil {
		return MergerFSPool{}, err
	}
	if err := ValidateMergerFSPolicy(req.CreatePolicy); err != nil {
		return MergerFSPool{}, err
	}
	if err := ValidateMergerFSMinFree(req.MinFreeSpace); err != nil {
		return MergerFSPool{}, err
	}
	mp := filepath.Clean(strings.TrimSpace(req.MountPoint))
	branches, err := ValidateMergerFSBranches(req.Branches, mp)
	if err != nil {
		return MergerFSPool{}, err
	}
	st, err := s.loadStorageState()
	if err != nil {
		return MergerFSPool{}, err
	}
	for _, mm := range st.Mounts {
		if mm.MountPoint == mp {
			return MergerFSPool{}, fmt.Errorf("挂载点 %s 已被单盘挂载 %s 占用", mp, mm.Name)
		}
	}

	idx := -1
	for i := range st.MergerFSPools {
		if req.ID != "" && st.MergerFSPools[i].ID == req.ID {
			idx = i
			continue
		}
		if st.MergerFSPools[i].MountPoint == mp {
			return MergerFSPool{}, fmt.Errorf("挂载点 %s 已被其他 mergerfs 池占用", mp)
		}
	}

	var recorded map[string]string
	if idx >= 0 {
		recorded = st.MergerFSPools[idx].BranchUUIDs
	}
	ids, err := s.branchUUIDs(ctx, branches, recorded)
	if err != nil {
		return MergerFSPool{}, err
	}

	name := filepath.Base(mp)
	policy := NormalizeMergerFSPolicy(req.CreatePolicy)
	minFree := NormalizeMergerFSMinFree(req.MinFreeSpace)
	opts := BuildMergerFSOptions(name, policy, minFree)

	pool := MergerFSPool{
		BranchUUIDs:  ids,
		ID:           req.ID,
		Name:         name,
		Branches:     branches,
		MountPoint:   mp,
		CreatePolicy: policy,
		MinFreeSpace: minFree,
		Options:      opts,
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	wasMounted := false
	var prevPool MergerFSPool
	if idx >= 0 {
		prevPool = st.MergerFSPools[idx]
		pool.CreatedAt = prevPool.CreatedAt
		wasMounted = s.isTargetMounted(prevPool.MountPoint)
		if wasMounted {
			if err := s.checkMediaSessions(ctx, []MediaVolume{{MountPoint: prevPool.MountPoint, Name: prevPool.Name}}); err != nil {
				return MergerFSPool{}, err
			}
			probeCtx, cancelProbe := context.WithTimeout(ctx, 5*time.Second)
			out, ferr := exec.CommandContext(probeCtx, findTool("fuser"), "-mM", prevPool.MountPoint).CombinedOutput()
			cancelProbe()
			var exitErr *exec.ExitError
			if !errors.As(ferr, &exitErr) || exitErr.ExitCode() != 1 || len(out) > 0 {
				return MergerFSPool{}, fmt.Errorf("%s 正在使用或无法检查占用，请关闭文件、共享连接和容器后重试", prevPool.Name)
			}
			if err := s.umountMergerFS(ctx, prevPool); err != nil {
				return MergerFSPool{}, fmt.Errorf("更新前卸载旧池失败: %w", err)
			}
		}
	} else {
		pool.ID = "mergerfs-" + name + "-" + fmt.Sprintf("%d", time.Now().Unix())
	}

	shouldMount := req.MountNow || wasMounted
	if shouldMount {
		if err := s.mountMergerFS(ctx, pool); err != nil {
			if wasMounted {
				if rbErr := s.mountMergerFS(ctx, prevPool); rbErr != nil {
					log.Printf("[syshelper] error: rollback remount mergerfs %s failed: %v", prevPool.MountPoint, rbErr)
					return MergerFSPool{}, fmt.Errorf("%w（且回滚旧池 %s 失败: %v）", err, prevPool.MountPoint, rbErr)
				}
			}
			return MergerFSPool{}, err
		}
		pool.Mounted = true
	}

	if idx >= 0 {
		st.MergerFSPools[idx] = pool
	} else {
		st.MergerFSPools = append(st.MergerFSPools, pool)
	}
	if err := s.saveStorageState(st); err != nil {
		log.Printf("[syshelper] error: saveStorageState failed for mergerfs %s: %v", pool.MountPoint, err)
		if shouldMount {
			if rbErr := s.umountMergerFS(ctx, pool); rbErr != nil {
				log.Printf("[syshelper] error: rollback unmount mergerfs %s failed: %v", pool.MountPoint, rbErr)
			}
			if wasMounted {
				if rbErr := s.mountMergerFS(ctx, prevPool); rbErr != nil {
					log.Printf("[syshelper] error: rollback remount previous mergerfs %s failed: %v", prevPool.MountPoint, rbErr)
				}
			}
		}
		return MergerFSPool{}, fmt.Errorf("保存 mergerfs 状态失败: %w", err)
	}
	s.invalidateDisksCache()
	return pool, nil
}

func (s *Service) mergerfsMountByID(ctx context.Context, id string) (MergerFSPool, error) {
	st, err := s.loadStorageState()
	if err != nil {
		return MergerFSPool{}, err
	}
	for i := range st.MergerFSPools {
		if st.MergerFSPools[i].ID == id {
			pool := st.MergerFSPools[i]
			if !s.isTargetMounted(pool.MountPoint) {
				if err := s.mountMergerFS(ctx, pool); err != nil {
					return pool, err
				}
			}
			pool.Mounted = true
			s.invalidateDisksCache()
			return pool, nil
		}
	}
	return MergerFSPool{}, fmt.Errorf("未找到 mergerfs 联合池 %q", id)
}

func (s *Service) mergerfsUnmount(ctx context.Context, req MergerFSUnmountRequest) (map[string]any, error) {
	st, err := s.loadStorageState()
	if err != nil {
		return nil, err
	}
	idx := -1
	for i := range st.MergerFSPools {
		if st.MergerFSPools[i].ID == req.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("未找到 mergerfs 联合池 %q", req.ID)
	}
	pool := st.MergerFSPools[idx]
	if s.isTargetMounted(pool.MountPoint) {
		if err := s.checkMediaSessions(ctx, []MediaVolume{{MountPoint: pool.MountPoint, Name: pool.Name}}); err != nil {
			return nil, err
		}
		probeCtx, cancelProbe := context.WithTimeout(ctx, 5*time.Second)
		out, ferr := exec.CommandContext(probeCtx, findTool("fuser"), "-mM", pool.MountPoint).CombinedOutput()
		cancelProbe()
		var exitErr *exec.ExitError
		if !errors.As(ferr, &exitErr) || exitErr.ExitCode() != 1 || len(out) > 0 {
			return nil, fmt.Errorf("%s 正在使用或无法检查占用，请关闭文件、共享连接和容器后重试", pool.Name)
		}
	}
	if err := s.umountMergerFS(ctx, pool); err != nil {
		return nil, err
	}
	if req.Remove {
		st.MergerFSPools = append(st.MergerFSPools[:idx], st.MergerFSPools[idx+1:]...)
		if err := s.saveStorageState(st); err != nil {
			if rbErr := s.mountMergerFS(ctx, pool); rbErr != nil {
				log.Printf("[syshelper] error: rollback remount mergerfs %s failed: %v", pool.MountPoint, rbErr)
			}
			return nil, err
		}
	}
	s.invalidateDisksCache()
	return map[string]any{"id": req.ID, "unmounted": true, "removed": req.Remove}, nil
}
