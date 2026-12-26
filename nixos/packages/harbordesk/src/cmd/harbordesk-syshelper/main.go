package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"harbordesk/internal/syshelper"
)

const defaultProtectPaths = "/srv/storage/appdata/harbordesk,/srv/data-ssd/docker"

// syshelperBackupBundle is the JSON format emitted by -export-backup for companion backups.
type syshelperBackupBundle struct {
	Format      string            `json:"format"`
	ExportedAt  string            `json:"exportedAt"`
	StateDir    string            `json:"stateDir"`
	StorageJSON json.RawMessage   `json:"storageJson,omitempty"`
	SMBConf     string            `json:"smbConf,omitempty"`
	Files       map[string]string `json:"files,omitempty"`
}

func main() {
	socketPath := flag.String("socket", envOr("HARBORDESK_SYSHELPER_SOCKET", syshelper.DefaultSocketPath), "Unix socket path")
	socketGroup := flag.String("group", envOr("HARBORDESK_SYSHELPER_GROUP", ""), "Unix socket group allowed to connect (empty keeps root/default group)")
	stateDir := flag.String("state-dir", envOr("HARBORDESK_SYSHELPER_STATE_DIR", syshelper.DefaultStateDir), "Persistent state directory (root-owned)")
	extraProtect := flag.String("protect-paths", envOr("HARBORDESK_SYSHELPER_PROTECT_PATHS", defaultProtectPaths), "Comma-separated critical paths whose backing disks cannot be wiped (explicit empty string disables extra paths)")
	flakeRoot := flag.String("flake-root", envOr("HARBORDESK_FLAKE_ROOT", syshelper.DefaultFlakeRoot), "Absolute path to the NixOS git flake repository root")
	flakeAttr := flag.String("flake-attr", envOr("HARBORDESK_FLAKE_ATTR", syshelper.DefaultFlakeAttr), "NixOS configuration attribute name inside flake-root/nixos")
	systemAction := flag.String("system-action", envOr("HARBORDESK_SYSTEM_ACTION", ""), "Absolute path to fixed allowlisted harbordesk-nixos-action wrapper script")
	mountAll := flag.Bool("mount-all", false, "Mount all UUID entries recorded in storage.json and exit")
	exportBackup := flag.String("export-backup", "", "Export root-owned syshelper state (storage.json, smb.conf) as JSON to path or '-' for stdout")
	flag.Parse()

	if *exportBackup != "" {
		if err := exportSyshelperBackup(*stateDir, *exportBackup); err != nil {
			log.Fatalf("[syshelper] export-backup failed: %v", err)
		}
		return
	}

	protectList := parseProtectPaths(*extraProtect)

	svc, err := syshelper.NewService(syshelper.Config{
		SocketPath:   *socketPath,
		SocketGroup:  *socketGroup,
		StateDir:     *stateDir,
		FlakeRoot:    *flakeRoot,
		FlakeAttr:    *flakeAttr,
		SystemAction: *systemAction,
		ExtraProtect: protectList,
	})
	if err != nil {
		log.Fatalf("[syshelper] init failed: %v", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if *mountAll {
		if err := svc.MountAll(ctx); err != nil {
			log.Fatalf("[syshelper] mount-all failed: %v", err)
		}
		return
	}

	if err := svc.Serve(ctx); err != nil {
		log.Fatalf("[syshelper] serve failed: %v", err)
	}
}

// parseProtectPaths always returns a non-nil slice so explicitly passing ""
// disables built-in defaults instead of falling back to nil defaults in NewService.
func parseProtectPaths(raw string) []string {
	out := []string{}
	for _, p := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func exportSyshelperBackup(stateDir, outPath string) error {
	bundle := syshelperBackupBundle{
		Format:     "harbordesk/syshelper-backup-v1",
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		StateDir:   stateDir,
		Files:      map[string]string{},
	}
	storagePath := filepath.Join(stateDir, syshelper.StorageStateRel)
	if raw, err := os.ReadFile(storagePath); err == nil {
		if !json.Valid(raw) {
			return fmt.Errorf("storage.json 不是有效 JSON: %s", storagePath)
		}
		bundle.StorageJSON = json.RawMessage(raw)
		bundle.Files[syshelper.StorageStateRel] = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("读取 %s 失败: %w", storagePath, err)
	}
	smbPath := filepath.Join(stateDir, syshelper.ManagedSMBConfRel)
	if raw, err := os.ReadFile(smbPath); err == nil {
		bundle.SMBConf = string(raw)
		bundle.Files[syshelper.ManagedSMBConfRel] = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("读取 %s 失败: %w", smbPath, err)
	}
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if outPath == "-" {
		_, err = os.Stdout.Write(data)
		return err
	}
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".syshelper-backup-*")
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
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, outPath)
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}
