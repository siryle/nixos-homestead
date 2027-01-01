//go:build linux

package syshelper

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

type mediaPolicy struct {
	Name     string
	Auto     bool
	Writable bool
	External bool
	UUID     string
	FS       string
}

func mediaStatePath() string {
	return "/var/lib/harbordesk-media/volumes.json"
}

func blankDisk(n lsblkNode) bool {
	return len(n.Children) == 0 && n.PTType == "" && n.Size > 0 && n.FSType == "" && n.UUID == "" && !n.ReadOnly && primaryMountPoint(n.MountPoints) == ""
}

func mediaDriver(fs string) (string, bool) {
	switch fs {
	case "ntfs":
		return "ntfs3", true
	case "ext2", "ext3", "ext4", "btrfs", "xfs", "exfat", "vfat":
		return fs, true
	case "iso9660", "udf", "hfsplus":
		return fs, false
	default:
		return "", false
	}
}

func sysValue(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func usbParent(name string) string {
	p, _ := filepath.EvalSymlinks("/sys/class/block/" + name)
	for ; strings.HasPrefix(p, "/sys/devices/"); p = filepath.Dir(p) {
		if _, err := os.Stat(p + "/idVendor"); err == nil {
			return p
		}
	}
	return ""
}

func mediaID(fields ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(fields, "\x00")))
	return fmt.Sprintf("%x", sum[:12])
}
func volumePath(id string, external bool) string {
	if external {
		return "/mnt/hd-" + id
	}
	return "/srv/pools/hd-" + id
}

func defaultMediaName(v MediaVolume) string {
	for _, raw := range []string{v.Label, v.Model} {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		var b strings.Builder
		for _, r := range s {
			if unicode.IsControl(r) {
				continue
			}
			if r == '/' || r == '\\' {
				b.WriteRune('-')
			} else {
				b.WriteRune(r)
			}
		}
		clean := strings.TrimSpace(b.String())
		if clean == "" {
			continue
		}
		runes := []rune(clean)
		if len(runes) > 48 {
			clean = strings.TrimSpace(string(runes[:48]))
		}
		if clean != "" {
			return clean
		}
	}
	if v.External {
		return "usb-" + v.ID[:8]
	}
	return "volume-" + v.ID[:8]
}

func (s *Service) scanMedia(ctx context.Context, policies map[string]mediaPolicy) ([]MediaVolume, error) {
	nodes, err := s.listBlockDevices(ctx)
	if err != nil {
		return nil, err
	}
	mounts, err := s.activeMounts()
	if err != nil {
		return nil, err
	}
	protected := ProtectedDisksFromMounts(mounts, s.cfg.ExtraProtect)
	st, err := s.loadStorageState()
	if err != nil {
		return nil, err
	}
	managed := map[string]bool{}
	for _, m := range st.Mounts {
		managed[m.DeviceUUID] = true
	}
	counts := map[string]int{}
	for _, d := range nodes {
		counts[d.UUID]++
		for _, p := range d.Children {
			counts[p.UUID]++
		}
	}
	out := []MediaVolume{}
	present := map[string]bool{}
	for _, d := range nodes {
		if d.Type != "disk" && (d.Type != "rom" || d.FSType == "") || d.Size == 0 || strings.HasPrefix(d.Name, "loop") || strings.HasPrefix(d.Name, "zram") || strings.HasPrefix(d.Name, "ram") {
			continue
		}
		var speed string
		if parent := usbParent(d.Name); parent != "" {
			speed = sysValue(parent + "/speed")
		}
		ext := speed != "" || d.Transport == "usb" || d.Removable
		if protected[d.Name] != "" || (blankDisk(d) && !ext) {
			continue
		}
		seq := sysValue("/sys/class/block/" + d.Name + "/diskseq")
		parts := d.Children
		if len(parts) == 0 {
			parts = []lsblkNode{d}
		}
		for _, p := range parts {
			if p.UUID != "" && managed[p.UUID] {
				continue
			}
			id := mediaID(p.UUID, d.Serial, d.WWN, p.PartUUID, p.FSType, fmt.Sprint(p.Size), fmt.Sprint(ext))
			v := MediaVolume{ID: id, Instance: mediaID(d.Path, seq, p.Path, id), Disk: d.Path, Device: p.Path, Model: strings.TrimSpace(d.Model), UUID: p.UUID, Label: p.Label, FS: p.FSType, Size: p.Size, External: ext, Speed: speed, MountPoint: volumePath(id, ext)}
			v.CanTrust = d.Serial != "" || d.WWN != "" || (!ext && p.PartUUID != "")
			driver, rw := mediaDriver(p.FSType)
			v.ReadOnly = !rw || p.ReadOnly || d.ReadOnly
			pref, hasPolicy := policies[id]
			if hasPolicy {
				v.Name = pref.Name
				v.Auto = pref.Auto || ext
				v.Writable = pref.Writable && !v.ReadOnly
			} else if ext {
				v.Auto = true
				v.Writable = !v.ReadOnly
			}
			if v.Name == "" {
				v.Name = defaultMediaName(v)
			}
			switch {
			case p.Type == "disk" && p.PTType != "":
				v.Reason = "分区表未就绪，请刷新"
			case len(p.Children) > 0 || (p.Type != "part" && p.Path != d.Path):
				v.Reason = "复合设备不能直接挂载"
			case p.FSType == "":
				v.Reason = "未识别到文件系统"
			case driver == "":
				v.Reason = "暂不支持该文件系统"
			case p.UUID == "":
				v.Reason = "卷缺少 UUID"
			case seq == "":
				v.Reason = "无法确认设备连接状态"
			}
			for _, m := range mounts {
				src := strings.SplitN(m.Source, "[", 2)[0]
				if m.Target == v.MountPoint {
					if src == p.Path {
						v.Mounted = true
						if m.Options != "" {
							v.Writable = slices.Contains(strings.Split(m.Options, ","), "rw")
						}
					} else {
						v.Reason = "挂载目录已被占用"
					}
				} else if src == p.Path {
					v.Reason = "已挂载至 " + m.Target
				}
			}
			if counts[p.UUID] > 1 && v.Reason == "" {
				if v.Mounted {
					v.Warning = "检测到重复 UUID，请核对设备后卸载"
				} else {
					v.Reason = "检测到重复 UUID，拒绝挂载"
				}
			}
			if v.Mounted && !ext && !hasPolicy {
				v.Reason = "非工作台管理的挂载"
			}
			present[id] = true
			out = append(out, v)
		}
	}
	for id, p := range policies {
		if !present[id] {
			out = append(out, MediaVolume{ID: id, Name: p.Name, FS: p.FS, External: p.External, UUID: p.UUID, Auto: p.Auto, Writable: p.Writable, Offline: true, MountPoint: volumePath(id, p.External)})
		}
	}
	return out, nil
}

var errMediaPending = errors.New("设备尚未就绪")

// Probe the superblock directly because udev can lag behind hotplug.
func verifyVolume(ctx context.Context, v MediaVolume) error {
	dev, err := filepath.EvalSymlinks("/dev/disk/by-uuid/" + v.UUID)
	if os.IsNotExist(err) {
		return errMediaPending
	}
	if err != nil || dev != v.Device || filepath.Base(v.UUID) != v.UUID {
		return errors.New("卷标识已变化，请重新扫描")
	}
	return verifyMediaDevice(ctx, v)
}

// A UUID symlink can point to a newly inserted clone. For removal verify the
// already mounted device directly, never resolve the ambiguous link.
func verifyMediaDevice(ctx context.Context, v MediaVolume) error {
	seq := sysValue("/sys/class/block/" + filepath.Base(v.Disk) + "/diskseq")
	if seq == "" || mediaID(v.Disk, seq, v.Device, v.ID) != v.Instance {
		return errors.New("设备已重新接入，请刷新")
	}
	b, err := runTool(ctx, 5*time.Second, "blkid", "-p", "-o", "export", v.Device)
	if err != nil {
		if os.IsNotExist(err) {
			return errMediaPending
		}
		return err
	}
	fields := strings.Split(string(b), "\n")
	if !slices.Contains(fields, "UUID="+v.UUID) || !slices.Contains(fields, "TYPE="+v.FS) {
		return errors.New("分区 UUID 或文件系统发生变化")
	}
	return nil
}

func mediaOptions(v MediaVolume, admin string) (string, error) {
	opts := "nodev,nosuid,noexec,noatime"
	driver, rw := mediaDriver(v.FS)
	if driver == "" || v.Writable && (!rw || v.ReadOnly) {
		return "", errors.New("该卷不支持所选读写方式")
	}
	if v.Writable {
		opts += ",rw"
	} else {
		opts += ",ro"
		switch v.FS {
		case "ext3", "ext4":
			opts += ",noload"
		case "xfs":
			opts += ",norecovery"
		case "btrfs":
			opts += ",rescue=nologreplay"
		}
	}
	if v.FS == "ntfs" || v.FS == "exfat" || v.FS == "vfat" {
		u, err := user.Lookup(admin)
		if err != nil {
			return "", fmt.Errorf("管理员身份无效: %w", err)
		}
		opts += ",uid=" + u.Uid + ",gid=" + u.Gid + ",fmask=0117,dmask=0007"
		if v.FS == "ntfs" {
			opts += ",windows_names"
		}
		if v.FS == "vfat" {
			opts += ",utf8=1"
		}
	}
	return opts, nil
}

func prepareVolumeDir(mp string) error {
	if err := os.Mkdir(mp, 0000); err != nil && !os.IsExist(err) {
		return err
	}
	fi, err := os.Lstat(mp)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0 {
		return errors.New("挂载目录不安全，请检查目录权限")
	}
	entries, err := os.ReadDir(mp)
	if err != nil || len(entries) != 0 {
		return errors.New("挂载目录非空或不可用")
	}
	return nil
}

type toolRunner func(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error)

// ensureNTFSWritable verifies an NTFS volume is safe for rw mount.
// ntfs-3g.probe exit codes: 14 = Windows hibernated / Fast Startup (never touch),
// 15 = unclean unmount / dirty flag (safe to clear with `ntfsfix -d`).
func ensureNTFSWritable(ctx context.Context, device string, run toolRunner) error {
	out, err := run(ctx, 10*time.Second, "ntfs-3g.probe", "--readwrite", device)
	if err == nil {
		return nil
	}
	low := strings.ToLower(string(out) + " " + err.Error())
	var exit *exec.ExitError
	hasExit := errors.As(err, &exit)
	isHibernated := (hasExit && exit.ExitCode() == 14) ||
		strings.Contains(low, "hibernat") ||
		strings.Contains(low, "fast restart") ||
		strings.Contains(low, "windows cache") ||
		strings.Contains(low, "refused to mount") ||
		strings.Contains(low, "unsafe state")
	isDirty := !isHibernated && hasExit && exit.ExitCode() == 15
	if isDirty {
		if _, fixErr := run(ctx, 20*time.Second, "ntfsfix", "-d", device); fixErr == nil {
			if _, reErr := run(ctx, 10*time.Second, "ntfs-3g.probe", "--readwrite", device); reErr == nil {
				return nil
			}
		}
	}
	if isHibernated {
		return errors.New("NTFS 处于 Windows 休眠或快速启动锁定状态。请尝试只读挂载，或在 Windows 中关闭快速启动后完全关机")
	}
	return errors.New("NTFS 未通过写入检查。请尝试只读挂载，或在 Windows 中检查磁盘后安全弹出")
}

func (s *Service) attachVolume(ctx context.Context, v MediaVolume) error {
	if v.Reason != "" || v.Offline || v.Mounted {
		return errors.New("该分区当前不可挂载")
	}
	if err := verifyVolume(ctx, v); err != nil {
		return err
	}
	if v.FS == "ntfs" && v.Writable {
		if err := ensureNTFSWritable(ctx, v.Device, runTool); err != nil {
			return err
		}
	}
	if v.FS == "btrfs" {
		b, err := runTool(ctx, 6*time.Second, "btrfs", "inspect-internal", "dump-super", v.Device)
		if err != nil || !strings.Contains(" "+strings.Join(strings.Fields(string(b)), " ")+" ", " num_devices 1 ") {
			return errors.New("仅支持单设备 Btrfs 卷")
		}
	}
	opts, err := mediaOptions(v, s.cfg.SocketGroup)
	if err != nil {
		return err
	}
	if err := prepareVolumeDir(v.MountPoint); err != nil {
		return err
	}
	driver, _ := mediaDriver(v.FS)
	_, err = runTool(ctx, 20*time.Second, "systemd-mount", "--collect", "--fsck=no", "--automount=no", "--bind-device", "--type="+driver, "--options="+opts, v.Device, v.MountPoint)
	if err != nil {
		return fmt.Errorf("挂载失败，请检查文件系统状态或尝试只读模式: %w", err)
	}
	out, err := runTool(ctx, 3*time.Second, "findmnt", "-rn", "--first-only", "-M", v.MountPoint, "-o", "SOURCE,OPTIONS")
	fields := strings.Fields(string(out))
	mode := "ro"
	if v.Writable {
		mode = "rw"
	}
	if err != nil || len(fields) != 2 || strings.SplitN(fields[0], "[", 2)[0] != v.Device || !safeMountFlags(fields[1], mode) || verifyVolume(ctx, v) != nil {
		_ = s.umountFS(ctx, v.MountPoint)
		return errors.New("挂载后设备或读写模式校验失败，已请求卸载")
	}
	return nil
}

func safeMountFlags(options, mode string) bool {
	flags := strings.Split(options, ",")
	for _, f := range []string{"nodev", "nosuid", "noexec", mode} {
		if !slices.Contains(flags, f) {
			return false
		}
	}
	return true
}

func verifyMountedMedia(ctx context.Context, v MediaVolume) error {
	if err := verifyMediaDevice(ctx, v); err != nil {
		return err
	}
	out, err := runTool(ctx, 3*time.Second, "findmnt", "-rn", "--first-only", "-M", v.MountPoint, "-o", "SOURCE")
	if err != nil || strings.SplitN(strings.TrimSpace(string(out)), "[", 2)[0] != v.Device {
		return errors.New("挂载来源已变化，请刷新")
	}
	return nil
}

// systemd-mount propagates the host mount to sandboxed systemd services.
// A direct slave follows the host unmount. A private bind, even on the
// same path in a container, can outlive it and must still block ejection.
func mediaPeerGroup(info, dev, mp string) string {
	for line := range strings.SplitSeq(info, "\n") {
		f := strings.Fields(line)
		if len(f) < 7 || f[2] != dev || f[4] != mp {
			continue
		}
		for _, field := range f[6:] {
			if field == "-" {
				break
			}
			if id, ok := strings.CutPrefix(field, "shared:"); ok {
				return id
			}
		}
	}
	return ""
}
func mediaReference(info, dev, mp, group string, sameNS bool) bool {
	seen := false
	for line := range strings.SplitSeq(info, "\n") {
		f := strings.Fields(line)
		if len(f) < 7 || f[2] != dev {
			continue
		}
		if f[4] != mp || (sameNS && seen) {
			return true
		}
		seen = true
		if sameNS {
			continue
		}
		if group == "" || f[3] != "/" {
			return true
		}
		propagated := false
		for _, field := range f[6:] {
			if field == "-" {
				break
			}
			if field == "master:"+group || field == "shared:"+group {
				propagated = true
			}
		}
		if !propagated {
			return true
		}
	}
	return false
}

func mediaBusy(ctx context.Context, v MediaVolume) error {
	if err := verifyMountedMedia(ctx, v); err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, findTool("fuser"), "-mM", v.MountPoint).CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(out) > 0 {
		return fmt.Errorf("%s 正在使用或无法检查占用，请关闭文件、共享连接和容器后重试", v.Name)
	}
	// A container bind mount may keep a disk busy even without open files,
	// including same-path bind mounts inside a different mount namespace.
	dev := sysValue("/sys/class/block/" + filepath.Base(v.Device) + "/dev")
	// PID 1 owns systemd-mount units. The helper itself runs under
	// ProtectSystem=strict and may only see the propagated copy.
	hostNS, _ := os.Readlink("/proc/1/ns/mnt")
	host, err := os.ReadFile("/proc/1/mountinfo")
	if err != nil || dev == "" || hostNS == "" {
		return errors.New("无法核对挂载引用")
	}
	group := mediaPeerGroup(string(host), dev, v.MountPoint)
	checked := map[string]bool{}
	files, _ := filepath.Glob("/proc/[0-9]*/mountinfo")
	for _, p := range files {
		procMntNS, _ := os.Readlink(filepath.Join(filepath.Dir(p), "ns", "mnt"))
		if checked[procMntNS] {
			continue
		}
		b, e := os.ReadFile(p)
		if e != nil {
			continue
		}
		if procMntNS != "" {
			checked[procMntNS] = true
		}
		if mediaReference(string(b), dev, v.MountPoint, group, procMntNS == hostNS) {
			return fmt.Errorf("%s 仍有容器或其他挂载引用", v.Name)
		}
	}
	return nil
}

func hasActiveVolume(node lsblkNode) bool {
	if primaryMountPoint(node.MountPoints) != "" || node.Type == "crypt" || node.Type == "lvm" || strings.HasPrefix(node.Type, "raid") {
		return true
	}
	for _, p := range node.Children {
		if hasActiveVolume(p) {
			return true
		}
	}
	return false
}

func (s *Service) checkMediaSessions(ctx context.Context, targets []MediaVolume) error {
	cfg, conf, _, err := s.loadEffectiveSMBConfig()
	if err == nil && !slices.ContainsFunc(cfg.Shares, func(sh SMBShare) bool {
		return slices.ContainsFunc(targets, func(m MediaVolume) bool { return isSameOrSubpath(sh.Path, m.MountPoint) })
	}) {
		return nil
	}
	state, _ := runTool(ctx, 4*time.Second, "systemctl", "is-active", "samba-smbd.service")
	if strings.TrimSpace(string(state)) == "inactive" {
		return nil
	}
	if err != nil {
		return fmt.Errorf("无法确认 SMB 共享配置，请勿拔出: %w", err)
	}
	sessions, err := s.listSMBSessions(ctx, conf)
	if err != nil {
		return fmt.Errorf("无法确认 SMB 会话，请勿拔出: %w", err)
	}
	countShareSessions(cfg.Shares, sessions)
	for _, sh := range cfg.Shares {
		if sh.Sessions > 0 && slices.ContainsFunc(targets, func(m MediaVolume) bool { return isSameOrSubpath(sh.Path, m.MountPoint) }) {
			return fmt.Errorf("共享 %s 正在使用，请先断开 SMB 连接", sh.Name)
		}
	}
	return nil
}

func (s *Service) detachVolumes(ctx context.Context, all []MediaVolume, v MediaVolume, eject bool) error {
	if eject && !v.External {
		return errors.New("仅可安全弹出外接设备")
	}
	st, err := s.loadStorageState()
	if err != nil {
		return err
	}
	var targets []MediaVolume
	for _, m := range all {
		if m.Offline || m.Disk != v.Disk || (!eject && m.ID != v.ID) {
			continue
		}
		if m.Reason != "" && (m.Mounted || strings.HasPrefix(m.Reason, "已挂载")) {
			return errors.New(m.Reason)
		}
		if !m.Mounted {
			continue
		}
		for _, pool := range st.MergerFSPools {
			for _, br := range pool.Branches {
				if isSameOrSubpath(br, m.MountPoint) {
					return errors.New("请先移除联合存储池引用")
				}
			}
		}
		if err := mediaBusy(ctx, m); err != nil {
			return err
		}
		targets = append(targets, m)
	}
	if len(targets) == 0 {
		return errors.New("没有已挂载的卷")
	}
	if eject {
		nodes, e := s.listBlockDevices(ctx)
		if e != nil {
			return e
		}
		// One cable can carry several LUNs. Never advise unplugging it
		// while a sibling disk still has a mount or a device-mapper user.
		parent := usbParent(filepath.Base(v.Disk))
		for _, d := range nodes {
			if d.Path == v.Disk || (parent != "" && usbParent(d.Name) == parent) {
				if d.Path != v.Disk && hasActiveVolume(d) {
					return fmt.Errorf("同一 USB 设备的 %s 仍在使用，请先卸载该磁盘的分区", d.Path)
				}
				for _, p := range append(d.Children, d) {
					if len(p.Children) > 0 && p.Type == "part" {
						return errors.New("复合分区仍在使用，请勿拔出")
					}
					for _, mp := range p.MountPoints {
						if mp != "" && !slices.ContainsFunc(targets, func(t MediaVolume) bool { return t.MountPoint == mp && t.Device == p.Path }) {
							return fmt.Errorf("请先卸载同一设备的其他分区 %s", mp)
						}
					}
				}
			}
		}
	}
	if err := s.checkMediaSessions(ctx, targets); err != nil {
		return err
	}
	for _, m := range targets {
		if _, err := runTool(ctx, 60*time.Second, "sync", "-f", m.MountPoint); err != nil {
			return err
		}
	}
	for _, m := range targets {
		if err := verifyMountedMedia(ctx, m); err != nil {
			return err
		}
		if err := s.umountFS(ctx, m.MountPoint); err != nil {
			return err
		}
		var exit *exec.ExitError
		if out, err := runTool(ctx, 3*time.Second, "findmnt", "-rn", "-M", m.MountPoint); !errors.As(err, &exit) || exit.ExitCode() != 1 || len(out) > 0 {
			return errors.New("分区仍在挂载，请勿拔出")
		}
	}
	return nil
}

const maxMediaAttempts = 3

// Scans run on hotplug, boot, and once a minute. External USB volumes mount
// automatically without manual trust; manual unmount/eject stays suppressed
// until the disk reconnects with a new instance ID.
func (s *Service) autoMount(ctx context.Context, volumes []MediaVolume, boot bool, attach func(context.Context, MediaVolume) error) {
	_ = boot
	next := map[string]int{}
	for i := range volumes {
		v := &volumes[i]
		if v.Offline || v.Instance == "" {
			continue
		}
		attempts := s.mediaAttempts[v.Instance]
		next[v.Instance] = attempts
		eligible := v.External || (v.Auto && v.CanTrust)
		if !eligible || v.Mounted || attempts >= maxMediaAttempts || v.Reason != "" {
			continue
		}
		err := attach(ctx, *v)
		if err != nil && v.External && v.FS == "ntfs" && v.Writable && !errors.Is(err, errMediaPending) && !errors.Is(err, context.DeadlineExceeded) {
			roVol := *v
			roVol.Writable = false
			if roErr := attach(ctx, roVol); roErr == nil {
				v.Writable = false
				v.Mounted = true
				v.Warning = "NTFS 处于休眠锁定或异常状态，已自动以只读方式挂载"
				next[v.Instance] = maxMediaAttempts
				continue
			}
		}
		if err != nil {
			v.Warning = err.Error()
			if errors.Is(err, errMediaPending) || errors.Is(err, context.DeadlineExceeded) {
				next[v.Instance] = attempts + 1
				if attempts+1 < maxMediaAttempts {
					v.Warning += "，下次扫描时重试"
				}
			} else {
				next[v.Instance] = maxMediaAttempts
			}
		} else {
			v.Mounted = true
			next[v.Instance] = maxMediaAttempts
		}
	}
	s.mediaAttempts = next
}

// Serialized by diskMu.
func (s *Service) media(ctx context.Context, req MediaRequest) ([]MediaVolume, error) {
	return s.mediaAt(ctx, req, mediaStatePath())
}

func (s *Service) mediaAt(ctx context.Context, req MediaRequest, policyPath string) ([]MediaVolume, error) {
	prefs := map[string]mediaPolicy{}
	b, err := os.ReadFile(policyPath)
	if err == nil {
		if err = json.Unmarshal(b, &prefs); err != nil || prefs == nil {
			return nil, errors.New("挂载策略文件无效")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	volumes, err := s.scanMedia(ctx, prefs)
	if err != nil {
		return nil, err
	}
	if req.Action == "list" {
		return volumes, nil
	}
	if req.Action == "scan" || req.Action == "boot" {
		s.autoMount(ctx, volumes, req.Action == "boot", s.attachVolume)
		s.invalidateDisksCache()
		return volumes, nil
	}
	i := slices.IndexFunc(volumes, func(v MediaVolume) bool { return v.ID == req.ID && v.Instance == req.Instance })
	if i < 0 {
		return nil, errors.New("磁盘已变化，请刷新后重试")
	}
	v := volumes[i]
	if v.Reason != "" && req.Action != "forget" {
		return nil, errors.New(v.Reason)
	}
	defer s.invalidateDisksCache()
	switch req.Action {
	case "mount":
		if req.Auto && !v.CanTrust {
			return nil, errors.New("缺少稳定的设备标识，不能自动挂载")
		}
		name := strings.TrimSpace(req.Name)
		if name == "" || len([]rune(name)) > 48 || strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, errors.New("卷名称应为 1 至 48 个字符，不能包含路径分隔符")
		}
		v.Name = name
		v.Writable = req.Writable
		v.Auto = req.Auto
		if err := s.attachVolume(ctx, v); err != nil {
			return nil, err
		}
		prefs[v.ID] = mediaPolicy{Name: name, Auto: v.Auto, Writable: v.Writable, External: v.External, UUID: v.UUID, FS: v.FS}
	case "forget":
		if v.Mounted {
			return nil, errors.New("请先卸载该卷")
		}
		delete(prefs, v.ID)
	case "eject", "unmount":
		if v.Offline {
			return nil, errors.New("设备已离线")
		}
		if err := s.detachVolumes(ctx, volumes, v, req.Action == "eject"); err != nil {
			return nil, err
		}
		if s.mediaAttempts == nil {
			s.mediaAttempts = map[string]int{}
		}
		for _, m := range volumes {
			if m.Instance == v.Instance || req.Action == "eject" && m.Disk == v.Disk {
				s.mediaAttempts[m.Instance] = maxMediaAttempts
			}
		}
		return s.scanMedia(ctx, prefs)
	default:
		return nil, errors.New("未知磁盘操作")
	}
	b, err = json.MarshalIndent(prefs, "", "  ")
	if err == nil {
		err = atomicWriteFile(policyPath, b, 0600)
	}
	if err != nil {
		if req.Action == "mount" {
			_ = s.umountFS(ctx, v.MountPoint)
		}
		return nil, err
	}
	return s.scanMedia(ctx, prefs)
}
