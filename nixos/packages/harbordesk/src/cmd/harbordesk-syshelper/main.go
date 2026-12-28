package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"harbordesk/internal/syshelper"
)

const defaultProtectPaths = "/srv/storage/system,/srv/storage/system/harbordesk,/srv/storage/appdata/harbordesk,/srv/data-ssd/docker"

type syshelperBackupBundle = syshelper.BackupBundle

func main() {
	socketPath := flag.String("socket", envOr("HARBORDESK_SYSHELPER_SOCKET", syshelper.DefaultSocketPath), "Unix socket path")
	socketGroup := flag.String("group", envOr("HARBORDESK_SYSHELPER_GROUP", ""), "Unix socket group allowed to connect (empty keeps root/default group)")
	stateDir := flag.String("state-dir", envOr("HARBORDESK_SYSHELPER_STATE_DIR", syshelper.DefaultStateDir), "Persistent state directory (root-owned)")
	dataDir := flag.String("data-dir", envOr("HARBORDESK_DATA_DIR", ""), "HarborDesk data directory to block from SMB export")
	extraProtect := flag.String("protect-paths", envOr("HARBORDESK_SYSHELPER_PROTECT_PATHS", defaultProtectPaths), "Comma-separated critical paths whose backing disks cannot be wiped (explicit empty string disables extra paths)")
	flakeRoot := flag.String("flake-root", envOr("HARBORDESK_FLAKE_ROOT", syshelper.DefaultFlakeRoot), "Absolute path to the NixOS git flake repository root")
	flakeAttr := flag.String("flake-attr", envOr("HARBORDESK_FLAKE_ATTR", syshelper.DefaultFlakeAttr), "NixOS configuration attribute name inside flake-root/nixos")
	systemAction := flag.String("system-action", envOr("HARBORDESK_SYSTEM_ACTION", ""), "Absolute path to fixed allowlisted harbordesk-nixos-action wrapper script")
	mountAll := flag.Bool("mount-all", false, "Mount all UUID entries recorded in storage.json and exit")
	macvlanSync := flag.Bool("macvlan-sync", false, "Restore all macvlan host-access shim interfaces and routes from macvlan.json and exit")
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
		DataDir:      *dataDir,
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

	if *macvlanSync {
		if err := svc.SyncAllMacvlan(ctx); err != nil {
			log.Fatalf("[syshelper] macvlan-sync failed: %v", err)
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
	_, data, err := syshelper.ExportBackupBundle(stateDir)
	if err != nil {
		return err
	}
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
