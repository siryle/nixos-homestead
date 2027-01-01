package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"harbordesk/internal/syshelper"
)

// Persist filesystem identity, never transient /dev/sdX numbering.
type backupVolume struct {
	Path       string `json:"path"`
	MountPoint string `json:"mountPoint"`
	Identity   string `json:"identity"`
}

func probeBackupVolume(ctx context.Context, target string) (backupVolume, error) {
	ancestor := filepath.Clean(target)
	for {
		if _, err := os.Stat(ancestor); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return backupVolume{}, err
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return backupVolume{}, errors.New("无法确定备份路径所属磁盘")
		}
		ancestor = parent
	}
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(query, "findmnt", "--json", "--target", ancestor, "--output", "TARGET,UUID,SOURCE,FSTYPE").Output()
	if err != nil {
		return backupVolume{}, fmt.Errorf("无法确认 %s 的挂载状态：%w", target, err)
	}
	var result struct {
		Filesystems []struct{ Target, UUID, Source, FSType string }
	}
	// Multiple namespace views are safe only if every mount field agrees.
	if err := json.Unmarshal(raw, &result); err != nil || len(slices.Compact(result.Filesystems)) != 1 {
		return backupVolume{}, fmt.Errorf("挂载信息无效：%s", target)
	}
	volume := result.Filesystems[0]
	if volume.Target == "" || volume.Target == "/" || volume.Source == "" {
		return backupVolume{}, fmt.Errorf("%s 未挂载独立数据卷，已拒绝备份操作", target)
	}
	identity := "uuid:" + strings.ToLower(volume.UUID)
	if volume.UUID == "" {
		if !strings.HasPrefix(volume.FSType, "fuse.") && volume.FSType != "nfs" && volume.FSType != "nfs4" && volume.FSType != "cifs" {
			return backupVolume{}, fmt.Errorf("无法确定 %s 的文件系统身份", target)
		}
		identity = volume.FSType + ":" + volume.Source
	}
	return backupVolume{Path: target, MountPoint: volume.Target, Identity: identity}, nil
}

func defaultBackupProbe() func(context.Context, string) (backupVolume, error) {
	if runtime.GOOS != "linux" {
		return nil
	}
	return probeBackupVolume
}

func localBackupPaths(job DataBackupJobStored) []string {
	paths := append([]string(nil), job.SourcePaths...)
	if strings.HasPrefix(job.Target, "/") {
		paths = append(paths, job.Target)
	}
	return paths
}

func (m *dataBackupManager) captureVolumes(ctx context.Context, paths []string) ([]backupVolume, error) {
	var volumes []backupVolume
	if m.probeVolume == nil {
		return volumes, nil
	}
	for _, target := range paths {
		if !strings.HasPrefix(target, "/") {
			continue
		}
		current, err := m.probeVolume(ctx, target)
		if err != nil {
			return nil, err
		}
		current.Path = target
		volumes = append(volumes, current)
	}
	return volumes, nil
}

func checkBackupVolumeIdentities(expected, current []backupVolume) error {
	for _, now := range current {
		for _, old := range expected {
			if old.Path == now.Path && (old.MountPoint != now.MountPoint || old.Identity != now.Identity) {
				return fmt.Errorf("%s 所属磁盘已变化，请检查挂载后重新选择备份路径", now.Path)
			}
		}
	}
	return nil
}

func (m *dataBackupManager) ensureBackupVolumes(ctx context.Context, job DataBackupJobStored) error {
	// Recheck historical jobs and paths that may have changed since saving.
	sources, err := normalizeBackupPaths(job.SourcePaths)
	if err != nil {
		return err
	}
	target, err := validateBackupTargetWithDataDir(job.Kind, job.Target, m.dataDir)
	if err != nil {
		return err
	}
	if err := checkNoSourceTargetOverlap(sources, target); err != nil {
		return err
	}
	current, err := m.captureVolumes(ctx, localBackupPaths(job))
	if err != nil {
		return err
	}
	if err := checkBackupVolumeIdentities(job.Volumes, current); err != nil {
		return err
	}
	if len(current) == 0 || slices.Equal(job.Volumes, current) {
		return nil
	}
	// Upgrade existing tasks on the first verified run. Never persist rootfs fallback.
	m.mu.Lock()
	defer m.mu.Unlock()
	for j := range m.jobs {
		if m.jobs[j].ID == job.ID {
			old := m.jobs[j].Volumes
			m.jobs[j].Volumes = current
			if err := m.saveJobsLocked(); err != nil {
				m.jobs[j].Volumes = old
				return err
			}
			break
		}
	}
	return nil
}

func (m *dataBackupManager) checkRestoreVolumes(ctx context.Context, job DataBackupJobStored, target string) error {
	// Recovery may deliberately target a replacement disk. Pin the repository,
	// while requiring the destination to be mounted without matching the lost source.
	if _, err := m.captureVolumes(ctx, []string{target}); err != nil {
		return err
	}
	if !strings.HasPrefix(job.Target, "/") {
		return nil
	}
	current, err := m.captureVolumes(ctx, []string{job.Target})
	if err != nil {
		return err
	}
	return checkBackupVolumeIdentities(job.Volumes, current)
}

func (m *dataBackupManager) taskMounts(ctx context.Context, paths []string) []string {
	var roots []string
	for _, target := range paths {
		root := syshelper.MediaRoot(target)
		if root == "" && m.probeVolume != nil {
			if volume, err := m.probeVolume(ctx, target); err == nil {
				root = volume.MountPoint
			}
		}
		if root != "" && !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return roots
}

// Also cover scheduled and synchronous backups, which do not use Task Center.
func (m *dataBackupManager) usesMount(mount string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isBusyLocked("usb:" + mount) {
		return true
	}
	for _, target := range m.restoreTargets {
		if target == mount || strings.HasPrefix(target, mount+"/") {
			return true
		}
	}
	for _, job := range m.jobs {
		if !m.isBusyLocked(job.ID) {
			continue
		}
		for _, p := range localBackupPaths(job) {
			if p == mount || strings.HasPrefix(p, mount+"/") || strings.HasPrefix(mount, path.Clean(p)+"/") {
				return true
			}
		}
	}
	return false
}
