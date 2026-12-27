//go:build linux

package syshelper

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSystemValidationGuards(t *testing.T) {
	s := &Service{cfg: Config{StateDir: t.TempDir()}}
	ctx := context.Background()

	if _, err := s.systemUpgrade(ctx, SystemUpgradeRequest{Mode: "rm-rf"}); err == nil {
		t.Fatal("expected unsupported upgrade mode to be rejected")
	}
	if _, err := s.systemUpgrade(ctx, SystemUpgradeRequest{Mode: "pull_switch"}); err == nil {
		t.Fatal("expected switch mode without confirm=SWITCH to be rejected")
	}
	if _, err := s.systemRollback(ctx, SystemRollbackRequest{Generation: 1}); err == nil {
		t.Fatal("expected rollback without confirm=ROLLBACK to be rejected")
	}
	if _, err := s.systemRollback(ctx, SystemRollbackRequest{Generation: 999999, Confirm: "ROLLBACK"}); err == nil {
		t.Fatal("expected rollback to nonexistent generation to be rejected")
	}
	if _, err := s.systemGC(ctx, SystemGCRequest{OlderThanDays: 30}); err == nil {
		t.Fatal("expected gc without confirm=GC to be rejected")
	}
	if _, err := s.systemGC(ctx, SystemGCRequest{OlderThanDays: 0, Confirm: "GC"}); err == nil {
		t.Fatal("expected gc with 0 days to be rejected")
	}
	if _, err := s.systemGC(ctx, SystemGCRequest{OlderThanDays: 400, Confirm: "GC"}); err == nil {
		t.Fatal("expected gc with >365 days to be rejected")
	}
	if _, err := s.systemPower(ctx, SystemPowerRequest{Action: "reboot"}); err == nil {
		t.Fatal("expected reboot without confirm=REBOOT to be rejected")
	}
	if _, err := s.systemPower(ctx, SystemPowerRequest{Action: "poweroff"}); err == nil {
		t.Fatal("expected poweroff without confirm=POWEROFF to be rejected")
	}
	if _, err := s.systemPower(ctx, SystemPowerRequest{Action: "hibernate"}); err == nil {
		t.Fatal("expected unsupported power action to be rejected")
	}
	if _, err := s.systemUpgrade(ctx, SystemUpgradeRequest{Mode: "set_channel", Channel: "nixos-26.11;id", Confirm: "SWITCH"}); err == nil {
		t.Fatal("expected invalid channel name to be rejected")
	}
	if _, err := s.systemUpgrade(ctx, SystemUpgradeRequest{Mode: "set_channel", Channel: "nixos-27.05"}); err == nil {
		t.Fatal("expected set_channel without confirm=SWITCH to be rejected")
	}
	if _, err := s.systemDiffGenerations(ctx, SystemDiffRequest{From: 0}); err == nil {
		t.Fatal("expected diff with from=0 to be rejected")
	}
}

func TestParseFlakeInfoAndChannelValidation(t *testing.T) {
	if err := validateNixOSChannel("nixos-26.11"); err != nil {
		t.Fatalf("valid channel rejected: %v", err)
	}
	if err := validateNixOSChannel("nixos-27.05"); err != nil {
		t.Fatalf("valid major channel rejected: %v", err)
	}
	if err := validateNixOSChannel("nixos-unstable"); err != nil {
		t.Fatalf("unstable channel rejected: %v", err)
	}
	for _, bad := range []string{"", "main", "nixos-26.03", "nixos-26.11;rm -rf /", "github:foo/bar"} {
		if err := validateNixOSChannel(bad); err == nil {
			t.Fatalf("expected channel %q to be rejected", bad)
		}
	}

	root := t.TempDir()
	hostDir := filepath.Join(root, "nixos", "hosts", "homeserver-prod")
	if err := os.MkdirAll(hostDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "nixos", "flake.nix"), []byte(`{ inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11"; }`), 0o644)
	_ = os.WriteFile(filepath.Join(root, "nixos", "flake.lock"), []byte(`{"nodes":{"nixpkgs":{"locked":{"rev":"1fbe61b5b2777efca71359c92e61e1a638760997","lastModified":1797808816}}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(hostDir, "default.nix"), []byte(`{ system.stateVersion = "26.11"; }`), 0o644)

	info := parseFlakeInfo(root, "homeserver-prod")
	if info.Mode != "channel" || info.Channel != "nixos-26.11" || info.LockedRev != "1fbe61b" || info.StateVersion != "26.11" || info.LockedDate == "" {
		t.Fatalf("unexpected flake info: %+v", info)
	}

	_ = os.WriteFile(filepath.Join(root, "nixos", "flake.nix"), []byte(`{ inputs.nixpkgs.url = "github:NixOS/nixpkgs/1fbe61b5b2777efca71359c92e61e1a638760997"; }`), 0o644)
	pinned := parseFlakeInfo(root, "homeserver-prod")
	if pinned.Mode != "pinned" || pinned.Channel != "" {
		t.Fatalf("expected pinned mode, got %+v", pinned)
	}
}

func TestSystemJobStatusDetectsDeadUnit(t *testing.T) {
	dir := t.TempDir()
	s := &Service{cfg: Config{StateDir: dir}}
	raw, _ := json.Marshal(SystemJobState{
		ID:        "job-dead",
		Mode:      "build",
		Status:    "running",
		Stage:     "build",
		StartedAt: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
	})
	if err := os.WriteFile(s.systemJobStatePath(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// With no active harbordesk-nixos-job.service, status must flip to error.
	got := s.systemJobStatus(context.Background())
	if got.Status != "error" {
		t.Fatalf("expected dead running job to report error, got %q", got.Status)
	}

	// Within the startup grace period, a freshly launched job must NOT be marked error yet.
	freshRaw, _ := json.Marshal(SystemJobState{
		ID:        "job-fresh",
		Mode:      "build",
		Status:    "running",
		Stage:     "starting",
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	})
	if err := os.WriteFile(s.systemJobStatePath(), freshRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := s.systemJobStatus(context.Background())
	if fresh.Status != "running" {
		t.Fatalf("expected fresh job inside grace period to stay running, got %q (err=%q)", fresh.Status, fresh.Error)
	}
}
