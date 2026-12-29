package syshelper

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	// SyshelperBackupFormat identifies companion syshelper state bundles.
	SyshelperBackupFormat = "harbordesk/syshelper-backup-v1"
	// MaxBackupBundleBytes caps companion backup JSON size to prevent oversized writes.
	MaxBackupBundleBytes = 4 << 20 // 4 MiB
)

// BackupBundle is the JSON payload stored as syshelper-state.json inside workspace backups.
type BackupBundle struct {
	Format      string            `json:"format"`
	ExportedAt  string            `json:"exportedAt"`
	StateDir    string            `json:"stateDir"`
	StorageJSON json.RawMessage   `json:"storageJson,omitempty"`
	SMBConf     string            `json:"smbConf,omitempty"`
	Files       map[string]string `json:"files,omitempty"`
}

func isAllowedBundleKey(key string) bool {
	if key == "" || key != path.Clean(key) || strings.ContainsAny(key, "\\:") || strings.HasPrefix(key, "/") || strings.HasPrefix(key, "../") || strings.Contains(key, "..") {
		return false
	}
	return key == StorageStateRel || key == ManagedSMBConfRel || key == MacvlanStateRel || key == StandbyStateRel
}

// ExportBackupBundle collects root-owned syshelper companion state (storage, SMB and macvlan).
func ExportBackupBundle(stateDir string) (*BackupBundle, []byte, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, nil, fmt.Errorf("状态目录不能为空")
	}
	bundle := &BackupBundle{
		Format:     SyshelperBackupFormat,
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		StateDir:   stateDir,
		Files:      map[string]string{},
	}
	readRegular := func(p string) ([]byte, error) {
		info, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("备份源不是常规文件: %s", p)
		}
		if info.Size() > MaxBackupBundleBytes {
			return nil, fmt.Errorf("%s 超过最大允许大小 (%d 字节)", filepath.Base(p), MaxBackupBundleBytes)
		}
		return os.ReadFile(p)
	}
	storagePath := filepath.Join(stateDir, filepath.FromSlash(StorageStateRel))
	if raw, err := readRegular(storagePath); err == nil {
		if int64(len(raw)) > MaxBackupBundleBytes {
			return nil, nil, fmt.Errorf("storage.json 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		if !json.Valid(raw) {
			return nil, nil, fmt.Errorf("storage.json 不是有效 JSON: %s", storagePath)
		}
		bundle.StorageJSON = json.RawMessage(raw)
		bundle.Files[StorageStateRel] = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", storagePath, err)
	}
	smbPath := filepath.Join(stateDir, filepath.FromSlash(ManagedSMBConfRel))
	if raw, err := readRegular(smbPath); err == nil {
		if int64(len(raw)) > MaxBackupBundleBytes {
			return nil, nil, fmt.Errorf("smb.conf 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		bundle.SMBConf = string(raw)
		bundle.Files[ManagedSMBConfRel] = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", smbPath, err)
	}
	macvlanPath := filepath.Join(stateDir, filepath.FromSlash(MacvlanStateRel))
	if raw, err := readRegular(macvlanPath); err == nil {
		if int64(len(raw)) > MaxBackupBundleBytes {
			return nil, nil, fmt.Errorf("macvlan.json 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		if !json.Valid(raw) {
			return nil, nil, fmt.Errorf("macvlan.json 不是有效 JSON: %s", macvlanPath)
		}
		bundle.Files[MacvlanStateRel] = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", macvlanPath, err)
	}
	standbyPath := filepath.Join(stateDir, filepath.FromSlash(StandbyStateRel))
	if raw, err := readRegular(standbyPath); err == nil {
		if int64(len(raw)) > MaxBackupBundleBytes {
			return nil, nil, fmt.Errorf("standby.json 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		if !json.Valid(raw) {
			return nil, nil, fmt.Errorf("standby.json 不是有效 JSON: %s", standbyPath)
		}
		bundle.Files[StandbyStateRel] = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", standbyPath, err)
	}
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	data = append(data, '\n')
	if len(data) > MaxBackupBundleBytes {
		return nil, nil, fmt.Errorf("syshelper 备份包超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
	}
	return bundle, data, nil
}

// ImportBackupBundle validates every member before changing live state.
// Save originals first, then undo completed writes in reverse order on error.
func ImportBackupBundle(stateDir string, data []byte) error {
	if strings.TrimSpace(stateDir) == "" {
		return fmt.Errorf("状态目录不能为空")
	}
	if len(data) == 0 {
		return fmt.Errorf("syshelper 备份数据为空")
	}
	if len(data) > MaxBackupBundleBytes {
		return fmt.Errorf("syshelper 备份包超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
	}
	var bundle BackupBundle
	if err := json.Unmarshal(data, &bundle); err != nil {
		return fmt.Errorf("syshelper 备份 JSON 无效: %w", err)
	}
	if bundle.Format != SyshelperBackupFormat {
		return fmt.Errorf("不支持的 syshelper 备份格式: %q", bundle.Format)
	}
	for k := range bundle.Files {
		if !isAllowedBundleKey(k) {
			return fmt.Errorf("syshelper 备份包含非法文件路径: %q", k)
		}
	}

	var storageRaw []byte
	if len(bundle.StorageJSON) > 0 {
		storageRaw = []byte(bundle.StorageJSON)
	} else if s, ok := bundle.Files[StorageStateRel]; ok {
		storageRaw = []byte(s)
	}
	if len(storageRaw) > 0 {
		if len(storageRaw) > MaxBackupBundleBytes {
			return fmt.Errorf("storage.json 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		var state *StorageState
		if json.Unmarshal(storageRaw, &state) != nil || state == nil {
			return fmt.Errorf("storage.json 配置无效")
		}
		if err := ValidateStorageState(state); err != nil {
			return err
		}
	}

	var smbRaw []byte
	if bundle.SMBConf != "" {
		smbRaw = []byte(bundle.SMBConf)
	} else if s, ok := bundle.Files[ManagedSMBConfRel]; ok {
		smbRaw = []byte(s)
	}
	if len(smbRaw) > MaxBackupBundleBytes {
		return fmt.Errorf("smb.conf 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
	}
	if len(smbRaw) > 0 {
		if err := ValidateSMBConfRaw(string(smbRaw)); err != nil {
			return err
		}
	}

	mvRaw := []byte(bundle.Files[MacvlanStateRel])
	var mv *MacvlanState
	if len(mvRaw) > 0 {
		if len(mvRaw) > MaxBackupBundleBytes {
			return fmt.Errorf("macvlan.json 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		if json.Unmarshal(mvRaw, &mv) != nil || mv == nil {
			return fmt.Errorf("macvlan.json 配置无效")
		}
		if err := ValidateMacvlanState(mv); err != nil {
			return err
		}
	}

	standbyRaw := []byte(bundle.Files[StandbyStateRel])
	if len(standbyRaw) > 0 {
		if len(standbyRaw) > MaxBackupBundleBytes {
			return fmt.Errorf("standby.json 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		var policies map[string]int
		if json.Unmarshal(standbyRaw, &policies) != nil {
			return fmt.Errorf("standby.json 配置无效")
		}
		if err := ValidateStandbyPolicies(policies); err != nil {
			return err
		}
	}
	type member struct {
		name, backup string
		data         []byte
		perm         os.FileMode
	}
	files := []member{
		{StorageStateRel, StorageStateRel + ".bak", storageRaw, 0600},
		{ManagedSMBConfRel, ManagedSMBBakRel, smbRaw, 0644},
		{MacvlanStateRel, MacvlanStateRel + ".bak", mvRaw, 0600},
		{StandbyStateRel, StandbyStateRel + ".bak", standbyRaw, 0600},
	}
	originals := make([]*member, len(files))
	for i, file := range files {
		if len(file.data) == 0 {
			continue
		}
		name := filepath.Join(stateDir, file.name)
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("恢复目标不是普通文件：%s", name)
		}
		prev, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		originals[i] = &member{data: prev, perm: info.Mode().Perm()}
		if err := writeBundleFileAtomic(filepath.Join(stateDir, file.backup), prev, file.perm); err != nil {
			return err
		}
	}
	for i, file := range files {
		if len(file.data) == 0 {
			continue
		}
		if err := writeBundleFileAtomic(filepath.Join(stateDir, file.name), file.data, file.perm); err != nil {
			failure := fmt.Errorf("恢复 %s 失败: %w", file.name, err)
			for j := i - 1; j >= 0; j-- {
				if len(files[j].data) == 0 {
					continue
				}
				target := filepath.Join(stateDir, files[j].name)
				if old := originals[j]; old != nil {
					err = writeBundleFileAtomic(target, old.data, old.perm)
				} else {
					err = os.Remove(target)
				}
				if err != nil {
					failure = errors.Join(failure, fmt.Errorf("回滚 %s 失败: %w", target, err))
				}
			}
			return failure
		}
	}
	return nil
}

func writeBundleFileAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-bundle-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, target)
}
