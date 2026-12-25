package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceKeyIsImportedOnceAndIndependentSettingsDoNotOverrideIt(t *testing.T) {
	root := t.TempDir()
	// Legacy environment keys were used as exact bytes, including whitespace.
	legacy := " legacy-key "
	t.Setenv("FILESHELF_JWT_SECRET", legacy)
	t.Setenv("FILESHELF_PORT", "16601")
	t.Setenv("FILESHELF_ADMIN_USER", "module-admin")
	cfg, err := LoadWorkspace(root, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cfg.Secret, []byte(legacy)) || cfg.DBPath != filepath.Join(root, "harbordesk.db") || cfg.AdminUser != "" || cfg.Port != "" {
		t.Fatal("workspace identity/settings were replaced")
	}
	t.Setenv("FILESHELF_JWT_SECRET", "another-old-value")
	reopened, err := LoadWorkspace(root, "", "")
	if err != nil || !bytes.Equal(reopened.Secret, cfg.Secret) {
		t.Fatalf("saved workspace key was replaced: %v", err)
	}
}

func TestWorkspaceImportsLegacyDiskKeyWithoutReplacingInvalidKeys(t *testing.T) {
	t.Setenv("FILESHELF_JWT_SECRET", "")
	for _, valid := range []bool{true, false} {
		t.Run(map[bool]string{true: "valid", false: "invalid"}[valid], func(t *testing.T) {
			root := t.TempDir()
			legacyDir := filepath.Join(root, "fileshelf")
			if err := os.MkdirAll(legacyDir, 0700); err != nil {
				t.Fatal(err)
			}
			key := "invalid"
			if valid {
				key = strings.Repeat("a", 64) + "\n"
			}
			if err := os.WriteFile(filepath.Join(legacyDir, "secret.key"), []byte(key), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadWorkspace(root, "", "")
			if valid {
				if err != nil || string(cfg.Secret) != strings.TrimSpace(key) {
					t.Fatalf("legacy key changed: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("invalid legacy key silently replaced")
				}
				if _, err := os.Stat(filepath.Join(root, "secret.key")); !os.IsNotExist(err) {
					t.Fatal("new key created over invalid legacy state")
				}
			}
		})
	}
}
