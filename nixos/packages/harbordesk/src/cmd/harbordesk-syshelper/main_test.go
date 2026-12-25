package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"harbordesk/internal/syshelper"
)

func TestParseProtectPathsPreservesExplicitEmpty(t *testing.T) {
	empty := parseProtectPaths("")
	if empty == nil {
		t.Fatal("expected non-nil empty slice so explicit empty disables defaults")
	}
	if len(empty) != 0 {
		t.Fatalf("expected 0 entries, got %v", empty)
	}

	got := parseProtectPaths(" /srv/storage/appdata/harbordesk , , /srv/data-ssd/docker ")
	if len(got) != 2 || got[0] != "/srv/storage/appdata/harbordesk" || got[1] != "/srv/data-ssd/docker" {
		t.Fatalf("unexpected parsed protect paths: %v", got)
	}
}

func TestExportSyshelperBackup(t *testing.T) {
	stateDir := t.TempDir()
	storageData := []byte(`{"version":1,"mounts":[{"id":"m1","name":"data1","deviceUuid":"uuid-1","fsType":"ext4","mountPoint":"/srv/pools/data1"}]}`)
	if err := os.WriteFile(filepath.Join(stateDir, syshelper.StorageStateRel), storageData, 0o640); err != nil {
		t.Fatal(err)
	}
	smbPath := filepath.Join(stateDir, syshelper.ManagedSMBConfRel)
	if err := os.MkdirAll(filepath.Dir(smbPath), 0o750); err != nil {
		t.Fatal(err)
	}
	smbContent := "[global]\nworkgroup = WORKGROUP\n"
	if err := os.WriteFile(smbPath, []byte(smbContent), 0o644); err != nil {
		t.Fatal(err)
	}

	outFile := filepath.Join(t.TempDir(), "nested", "syshelper-backup.json")
	if err := exportSyshelperBackup(stateDir, outFile); err != nil {
		t.Fatalf("exportSyshelperBackup failed: %v", err)
	}

	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	var bundle syshelperBackupBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("invalid backup json: %v", err)
	}
	if bundle.Format != "harbordesk/syshelper-backup-v1" {
		t.Fatalf("unexpected format: %q", bundle.Format)
	}
	if !strings.Contains(string(bundle.StorageJSON), "uuid-1") {
		t.Fatalf("missing storage.json contents: %s", string(bundle.StorageJSON))
	}
	if bundle.SMBConf != smbContent {
		t.Fatalf("smbConf mismatch: got %q", bundle.SMBConf)
	}

	// Corrupt storage.json must fail closed.
	if err := os.WriteFile(filepath.Join(stateDir, syshelper.StorageStateRel), []byte("{invalid"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := exportSyshelperBackup(stateDir, filepath.Join(t.TempDir(), "bad.json")); err == nil {
		t.Fatal("expected invalid storage.json to fail export")
	}
}
