package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadWorkspace uses HarborDesk's database and key, with no standalone port,
// administrator or FILESHELF_* environment overriding workspace settings.
func LoadWorkspace(root, mounts, autoScan string) (*Config, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	dir := absRoot
	cacheDir := filepath.Join(absRoot, "cache", "thumbnails")
	uploadDir := filepath.Join(absRoot, "cache", "uploads")
	for _, path := range []string{absRoot, cacheDir, uploadDir} {
		if err := os.MkdirAll(path, 0750); err != nil {
			return nil, err
		}
	}
	secret, err := workspaceSecret(absRoot, filepath.Join(absRoot, "fileshelf"))
	if err != nil {
		return nil, err
	}
	return &Config{
		ConfigDir: dir, CacheDir: cacheDir, SearchIndexDBPath: filepath.Join(absRoot, "cache", "search-index.db"),
		UploadTmpDir: uploadDir, DBPath: filepath.Join(absRoot, "harbordesk.db"), Secret: secret,
		Mounts: parseMounts(mounts), AutoScanMnt: autoScan,
	}, nil
}

func workspaceSecret(root, legacyDir string) ([]byte, error) {
	keyPath := filepath.Join(root, "secret.key")
	secret, err := os.ReadFile(keyPath)
	if err == nil {
		if len(secret) == 0 {
			return nil, fmt.Errorf("工作台 secret.key 为空，拒绝覆盖现有密钥")
		}
		return secret, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// The old environment key took precedence over the old disk key. Preserve
	// those exact bytes once so existing sessions and encrypted mounts survive.
	if value := os.Getenv("FILESHELF_JWT_SECRET"); strings.TrimSpace(value) != "" {
		secret = []byte(value)
	} else {
		secret, err = os.ReadFile(filepath.Join(legacyDir, "secret.key"))
		if errors.Is(err, os.ErrNotExist) {
			return loadOrCreateSecret(root, "")
		}
		if err != nil {
			return nil, err
		}
		secret = bytes.TrimSpace(secret)
		if len(secret) < 32 {
			return nil, fmt.Errorf("旧 secret.key 无效，请恢复原密钥后再迁移")
		}
	}
	if err := os.WriteFile(keyPath, secret, 0600); err != nil {
		return nil, err
	}
	return secret, nil
}
