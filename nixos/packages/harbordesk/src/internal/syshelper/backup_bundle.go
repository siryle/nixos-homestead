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
	return key == StorageStateRel || key == ManagedSMBConfRel || key == MacvlanStateRel
}

// ExportBackupBundle collects root-owned syshelper companion state (storage.json, samba/smb.conf).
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
	storagePath := filepath.Join(stateDir, filepath.FromSlash(StorageStateRel))
	if raw, err := os.ReadFile(storagePath); err == nil {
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
	if raw, err := os.ReadFile(smbPath); err == nil {
		if int64(len(raw)) > MaxBackupBundleBytes {
			return nil, nil, fmt.Errorf("smb.conf 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		bundle.SMBConf = string(raw)
		bundle.Files[ManagedSMBConfRel] = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", smbPath, err)
	}
	macvlanPath := filepath.Join(stateDir, filepath.FromSlash(MacvlanStateRel))
	if raw, err := os.ReadFile(macvlanPath); err == nil {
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

// ImportBackupBundle validates and atomically restores storage.json and samba/smb.conf
// into stateDir, creating .bak backups of any existing files first.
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
		if !json.Valid(storageRaw) {
			return fmt.Errorf("storage.json 不是有效 JSON")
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

	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		return fmt.Errorf("创建状态目录失败: %w", err)
	}

	if len(storageRaw) > 0 {
		storagePath := filepath.Join(stateDir, filepath.FromSlash(StorageStateRel))
		if prev, err := os.ReadFile(storagePath); err == nil {
			if err := writeBundleFileAtomic(storagePath+".bak", prev, 0o600); err != nil {
				return fmt.Errorf("备份现有 storage.json 失败: %w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("读取现有 storage.json 失败: %w", err)
		}
		if err := writeBundleFileAtomic(storagePath, storageRaw, 0o600); err != nil {
			return fmt.Errorf("恢复 storage.json 失败: %w", err)
		}
	}

	if len(smbRaw) > 0 {
		smbPath := filepath.Join(stateDir, filepath.FromSlash(ManagedSMBConfRel))
		smbBakPath := filepath.Join(stateDir, filepath.FromSlash(ManagedSMBBakRel))
		if prev, err := os.ReadFile(smbPath); err == nil {
			if err := writeBundleFileAtomic(smbBakPath, prev, 0o644); err != nil {
				return fmt.Errorf("备份现有 smb.conf 失败: %w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("读取现有 smb.conf 失败: %w", err)
		}
		if err := writeBundleFileAtomic(smbPath, smbRaw, 0o644); err != nil {
			return fmt.Errorf("恢复 smb.conf 失败: %w", err)
		}
	}
	if mvStr, ok := bundle.Files[MacvlanStateRel]; ok && len(mvStr) > 0 {
		mvRaw := []byte(mvStr)
		if len(mvRaw) > MaxBackupBundleBytes {
			return fmt.Errorf("macvlan.json 超过最大允许大小 (%d 字节)", MaxBackupBundleBytes)
		}
		if !json.Valid(mvRaw) {
			return fmt.Errorf("macvlan.json 不是有效 JSON")
		}
		mvPath := filepath.Join(stateDir, filepath.FromSlash(MacvlanStateRel))
		if prev, err := os.ReadFile(mvPath); err == nil {
			if err := writeBundleFileAtomic(mvPath+".bak", prev, 0o600); err != nil {
				return fmt.Errorf("备份现有 macvlan.json 失败: %w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("读取现有 macvlan.json 失败: %w", err)
		}
		if err := writeBundleFileAtomic(mvPath, mvRaw, 0o600); err != nil {
			return fmt.Errorf("恢复 macvlan.json 失败: %w", err)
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
